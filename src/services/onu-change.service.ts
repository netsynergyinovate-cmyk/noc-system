import "server-only";
import { and, desc, eq, gt, inArray, isNull, sql } from "drizzle-orm";
import { db } from "@/db";
import { auditLog, customers, oltOnus, runsnetCustomers } from "@/db/schema";
import { ApiError } from "@/lib/api";
import {
  classifyOnuChange,
  type BillingInfo,
  type OnuChangeHistoryItem,
  type OnuChangeRow,
} from "@/lib/dashboard/onu-change";
import { sessionNameForOnu } from "@/lib/dashboard/onu-caller-id";
import { onuNameCode } from "@/lib/dashboard/onu-matcher";

export type PppSession = { name: string; callerId: string; address: string };

const local = (u: string) => u.trim().toLowerCase().split("@")[0];

/** Data billing RunsNet per cust_id (= nomor PPPoE tanpa @domain), dan waktu sinkron terakhir. */
export async function loadBilling() {
  const rows = await db
    .select({
      custId: runsnetCustomers.custId,
      name: runsnetCustomers.name,
      status: runsnetCustomers.status,
      connectivity: runsnetCustomers.connectivity,
      syncedAt: runsnetCustomers.syncedAt,
    })
    .from(runsnetCustomers);
  const byId = new Map<string, BillingInfo>();
  let syncedAt: Date | null = null;
  for (const r of rows) {
    byId.set(r.custId.trim().toLowerCase(), {
      custId: r.custId,
      name: r.name,
      status: r.status,
      connectivity: r.connectivity,
    });
    if (!syncedAt || r.syncedAt > syncedAt) syncedAt = r.syncedAt;
  }
  return { byId, list: [...byId.values()], syncedAt };
}

/** Pelanggan billing yang nomornya berekor kode label ONU ("1569-OJAN"); null bila tidak tunggal. */
export function billingForCode(code: string | null, list: BillingInfo[]) {
  if (!code) return null;
  const hits = list.filter(
    (b) => /^\d{8,}$/.test(b.custId) && b.custId.endsWith(code),
  );
  return hits.length === 1 ? hits[0] : null;
}

// ONU online yang belum terpetakan di satu OLT, beserta dugaan pelanggan baru / ONT diganti.
// sessions null = sesi PPPoE router tidak terbaca: semua "tanpa_bukti", tidak menebak.
export async function classifyUnmappedOnus(
  oltId: string,
  sessions: readonly PppSession[] | null,
): Promise<{ rows: OnuChangeRow[]; billingSyncedAt: Date | null }> {
  const [onus, custs, billing] = await Promise.all([
    db
      .select({
        id: oltOnus.id,
        pon: oltOnus.ponIndex,
        onu: oltOnus.onuIndex,
        description: oltOnus.description,
        model: oltOnus.model,
        mac: oltOnus.serialNumber,
      })
      .from(oltOnus)
      .where(
        and(
          eq(oltOnus.oltId, oltId),
          isNull(oltOnus.customerId),
          eq(oltOnus.status, "online"),
        ),
      ),
    db
      .select({
        id: customers.id,
        name: customers.name,
        pppoeUsername: customers.pppoeUsername,
        onuId: oltOnus.id,
        onuPon: oltOnus.ponIndex,
        onuIdx: oltOnus.onuIndex,
        onuStatus: oltOnus.status,
      })
      .from(customers)
      .leftJoin(oltOnus, eq(oltOnus.customerId, customers.id)),
    loadBilling(),
  ]);
  const byUser = new Map(
    custs.map((c) => [c.pppoeUsername.trim().toLowerCase(), c]),
  );
  const rows = onus.map((o): OnuChangeRow => {
    const user = sessions ? sessionNameForOnu(o.mac, sessions) : null;
    const c = user ? byUser.get(user.trim().toLowerCase()) : undefined;
    const oldOnu =
      c?.onuId && c.onuPon !== null && c.onuIdx !== null && c.onuStatus
        ? { id: c.onuId, pon: c.onuPon, onu: c.onuIdx, status: c.onuStatus }
        : null;
    const labelOwner = billingForCode(onuNameCode(o.description), billing.list);
    const verdict = sessions
      ? classifyOnuChange(
          o,
          user,
          c
            ? {
                id: c.id,
                name: c.name,
                pppoeUsername: c.pppoeUsername,
                currentOnu: oldOnu,
              }
            : null,
          labelOwner?.status ?? null,
        )
      : {
          kind: "tanpa_bukti" as const,
          autoSafe: false,
          reason: "Sesi PPPoE router tidak terbaca; tidak menebak.",
        };
    return {
      onuId: o.id,
      pon: o.pon,
      onu: o.onu,
      currentName: o.description,
      model: o.model,
      mac: o.mac,
      verdict,
      customer: c
        ? { id: c.id, name: c.name, pppoeUsername: c.pppoeUsername }
        : null,
      oldOnu: verdict.kind === "ont_diganti" ? oldOnu : null,
      billing: c ? (billing.byId.get(local(c.pppoeUsername)) ?? null) : null,
      labelOwner,
    };
  });
  rows.sort((a, b) => a.pon - b.pon || a.onu - b.onu);
  return { rows, billingSyncedAt: billing.syncedAt };
}

// Operator mengonfirmasi satu dugaan (model yang belum terukur aman). Bukti dihitung ulang di
// server; hanya pelanggan_baru / ont_diganti yang diterapkan, ONU lama dilepas dalam satu transaksi.
export async function applyOnuChange(
  oltId: string,
  onuId: string,
  userId: string,
  sessions: readonly PppSession[] | null,
) {
  const { rows } = await classifyUnmappedOnus(oltId, sessions);
  const row = rows.find((r) => r.onuId === onuId);
  if (!row)
    throw new ApiError(
      404,
      "NOT_FOUND",
      "ONU tidak ada, offline, atau sudah terpetakan.",
    );
  const { kind } = row.verdict;
  if (!row.customer || (kind !== "pelanggan_baru" && kind !== "ont_diganti"))
    throw new ApiError(409, "NO_EVIDENCE", row.verdict.reason);
  const { id: customerId, pppoeUsername } = row.customer;
  await db.transaction(async (tx) => {
    if (row.oldOnu)
      await tx
        .update(oltOnus)
        .set({ customerId: null })
        .where(
          and(
            eq(oltOnus.id, row.oldOnu.id),
            eq(oltOnus.customerId, customerId),
          ),
        );
    await tx.update(oltOnus).set({ customerId }).where(eq(oltOnus.id, onuId));
    await tx.insert(auditLog).values({
      userId,
      action: "onu-change-applied",
      target: `/api/olts/${oltId}`,
      detail: {
        kind,
        onu: `${row.pon}/${row.onu}`,
        customerId,
        pppoeUsername,
        oldOnu: row.oldOnu ? `${row.oldOnu.pon}/${row.oldOnu.onu}` : null,
      },
    });
  });
  return { kind, customerId };
}

// Pemetaan baru 7 hari terakhir (otomatis dan konfirmasi operator), supaya pelanggan baru dan
// ONT yang diganti tetap terlihat setelah diterapkan.
export async function recentOnuChanges(
  oltId: string,
): Promise<OnuChangeHistoryItem[]> {
  const logs = await db
    .select({
      at: auditLog.createdAt,
      action: auditLog.action,
      detail: auditLog.detail,
    })
    .from(auditLog)
    .where(
      and(
        eq(auditLog.target, `/api/olts/${oltId}`),
        inArray(auditLog.action, ["onu-auto-matched", "onu-change-applied"]),
        gt(auditLog.createdAt, sql`now() - interval '7 days'`),
      ),
    )
    .orderBy(desc(auditLog.createdAt))
    .limit(100);
  const [onus, custs] = await Promise.all([
    db
      .select({ id: oltOnus.id, pon: oltOnus.ponIndex, onu: oltOnus.onuIndex })
      .from(oltOnus)
      .where(eq(oltOnus.oltId, oltId)),
    db
      .select({
        id: customers.id,
        name: customers.name,
        pppoeUsername: customers.pppoeUsername,
      })
      .from(customers),
  ]);
  const ref = new Map(onus.map((o) => [o.id, `${o.pon}/${o.onu}`]));
  const cust = new Map(custs.map((c) => [c.id, c]));
  const out: OnuChangeHistoryItem[] = [];
  for (const l of logs) {
    const at = l.at.toISOString();
    const d = (l.detail ?? {}) as Record<string, unknown>;
    if (l.action === "onu-change-applied") {
      const c = cust.get(String(d.customerId));
      out.push({
        at,
        kind: d.kind === "ont_diganti" ? "ont_diganti" : "pelanggan_baru",
        auto: false,
        onu: typeof d.onu === "string" ? d.onu : null,
        oldOnu: typeof d.oldOnu === "string" ? d.oldOnu : null,
        customerName: c?.name ?? null,
        pppoeUsername: c?.pppoeUsername ?? null,
      });
      continue;
    }
    const pairs = Array.isArray(d.pairs) ? d.pairs : [];
    for (const p of pairs as Record<string, unknown>[]) {
      const c = cust.get(String(p.customerId));
      const released =
        typeof p.releasedOnuId === "string" ? p.releasedOnuId : null;
      out.push({
        at,
        kind: released ? "ont_diganti" : "pelanggan_baru",
        auto: true,
        onu: ref.get(String(p.onuId)) ?? null,
        oldOnu: released ? (ref.get(released) ?? null) : null,
        customerName: c?.name ?? null,
        pppoeUsername: c?.pppoeUsername ?? null,
      });
    }
  }
  return out;
}
