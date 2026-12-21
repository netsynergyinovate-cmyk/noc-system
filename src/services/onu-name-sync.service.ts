import "server-only";
import { asc, eq, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  auditLog,
  customers,
  oltOnus,
  olts,
  runsnetCustomers,
} from "@/db/schema";
import { ApiError } from "@/lib/api";
import { env } from "@/lib/env";
import { issueRealtimeTicket } from "@/lib/realtime-ticket";
import type { BillingInfo } from "@/lib/dashboard/onu-change";
import { onuNameCode } from "@/lib/dashboard/onu-matcher";
import { billingForCode, loadBilling } from "@/services/onu-change.service";
import {
  planOnuName,
  type OnuNamePlanItem,
  type OnuNameSyncSummary,
} from "@/lib/dashboard/onu-name-sync";

// Daftar ONU terpetakan satu OLT beserta nama yang seharusnya (pratinjau/dry-run).
export async function getOnuNamePlan(
  oltId: string,
): Promise<(OnuNamePlanItem & { billing: BillingInfo | null })[]> {
  const { byId, list } = await loadBilling();
  const rows = await db
    .select({
      onuId: oltOnus.id,
      pon: oltOnus.ponIndex,
      onu: oltOnus.onuIndex,
      currentName: oltOnus.description,
      serialNumber: oltOnus.serialNumber,
      status: oltOnus.status,
      customerId: customers.id,
      customerName: customers.name,
      pppoeUsername: customers.pppoeUsername,
    })
    .from(oltOnus)
    .innerJoin(customers, eq(oltOnus.customerId, customers.id))
    .where(eq(oltOnus.oltId, oltId))
    .orderBy(asc(oltOnus.ponIndex), asc(oltOnus.onuIndex));
  return rows.map((r) => ({
    ...planOnuName(
      r,
      billingForCode(onuNameCode(r.currentName), list)?.status ?? null,
    ),
    billing:
      byId.get(r.pppoeUsername.trim().toLowerCase().split("@")[0]) ?? null,
  }));
}

// Pelanggan hasil impor router bernama sama dengan username PPPoE. Nama dari billing
// RunsNet menggantikannya, tetapi tidak pernah menimpa nama yang sudah diisi orang.
export async function fillNamesFromBilling() {
  const filled = await db.execute<{ id: string; name: string }>(sql`
    update ${customers} c set name = trim(r.name)
    from ${runsnetCustomers} r
    where c.name = c.pppoe_username
      and r.cust_id = split_part(c.pppoe_username, '@', 1)
      and trim(r.name) <> ''
    returning c.id, c.name`);
  if (filled.rows.length > 0)
    await db.insert(auditLog).values({
      userId: null,
      action: "customer-name-from-billing",
      target: "/api/customers",
      detail: { customers: filled.rows },
    });
  return filled.rows.length;
}

type GoNameResult = {
  pon: number;
  onu: number;
  name: string;
  ok: boolean;
  error?: string;
};

async function writeNamesToOlt(
  oltId: string,
  userId: string,
  items: { pon: number; onu: number; name: string }[],
): Promise<{ results: GoNameResult[]; saved: boolean }> {
  if (!env.BACKEND_INTERNAL_URL || !env.REALTIME_TOKEN_SECRET)
    throw new ApiError(
      503,
      "BACKEND_UNAVAILABLE",
      "Backend belum dikonfigurasi.",
    );
  const { token } = issueRealtimeTicket({
    userId,
    secret: env.REALTIME_TOKEN_SECRET,
    perms: ["cpe:manage"],
  });
  let res: Response;
  try {
    res = await fetch(
      `${env.BACKEND_INTERNAL_URL}/api/v1/olts/${encodeURIComponent(oltId)}/onu-names`,
      {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({ items }),
        cache: "no-store",
        // Sama dengan batas Go (20 dtk + 3 dtk per ONU) ditambah cadangan.
        signal: AbortSignal.timeout(25_000 + items.length * 3_000),
      },
    );
  } catch {
    throw new ApiError(
      502,
      "BACKEND_DOWN",
      "Backend Go tidak dapat dihubungi.",
    );
  }
  const json = (await res.json().catch(() => null)) as {
    results?: GoNameResult[];
    saved?: boolean;
    message?: string;
  } | null;
  if (!res.ok || !json?.results)
    throw new ApiError(
      502,
      "OLT_NAME_FAILED",
      json?.message ?? `Backend Go menjawab HTTP ${res.status}.`,
    );
  return { results: json.results, saved: json.saved === true };
}

// Menulis nama aplikasi ke OLT untuk ONU yang "beda" (opsional dibatasi onuIds),
// satu sesi telnet, lalu konfigurasi OLT disimpan. Hanya baris "beda" yang dikirim:
// "lewati" (nama belum ada / bukti bertentangan) tidak pernah ditulis.
export async function syncOnuNames(
  oltId: string,
  opts: {
    userId: string | null;
    onuIds?: readonly string[];
    auto?: boolean;
    filter?: (p: OnuNamePlanItem) => boolean;
  },
): Promise<OnuNameSyncSummary> {
  const plan = await getOnuNamePlan(oltId);
  const mismatched = plan.filter((p) => p.state === "beda");
  const wanted = opts.onuIds ? new Set(opts.onuIds) : null;
  const todo = mismatched.filter(
    (p) => (!wanted || wanted.has(p.onuId)) && (opts.filter?.(p) ?? true),
  );
  const summary: OnuNameSyncSummary = {
    total: plan.length,
    mismatched: mismatched.length,
    attempted: todo.length,
    updated: 0,
    failed: 0,
    skipped: plan.filter((p) => p.state === "lewati").length,
    saved: false,
  };
  if (todo.length === 0) return summary;

  const { results, saved } = await writeNamesToOlt(
    oltId,
    opts.userId ?? "system:onu-name-sync",
    todo.map((p) => ({ pon: p.pon, onu: p.onu, name: p.target! })),
  );
  summary.saved = saved;
  const byRef = new Map(results.map((r) => [`${r.pon}/${r.onu}`, r]));
  const items = todo.map((p) => {
    const r = byRef.get(`${p.pon}/${p.onu}`);
    return {
      onuId: p.onuId,
      pon: p.pon,
      onu: p.onu,
      from: p.currentName,
      to: r?.name ?? p.target,
      ok: r?.ok === true,
      error: r?.ok ? undefined : (r?.error ?? "no_result"),
    };
  });
  await db.transaction(async (tx) => {
    for (const it of items) {
      if (!it.ok) continue;
      // Poller OLT berikutnya menimpa dengan nama yang benar-benar terbaca (konfirmasi).
      await tx
        .update(oltOnus)
        .set({ description: it.to })
        .where(eq(oltOnus.id, it.onuId));
    }
    await tx.insert(auditLog).values({
      userId: opts.userId,
      action: "onu-name-synced",
      target: `/api/olts/${oltId}`,
      detail: { auto: opts.auto === true, saved, items },
    });
  });
  summary.updated = items.filter((i) => i.ok).length;
  summary.failed = items.length - summary.updated;
  return summary;
}

// Penulisan otomatis tidak mengulang target yang sama terus-menerus bila OLT
// menolak atau membaca balik nama lain: coba lagi paling cepat 6 jam kemudian.
// shortcut: memori proses (hilang saat restart, satu instance saja); pindah ke tabel bila app diskalakan.
const RETRY_MS = 6 * 60 * 60_000;
const autoState = globalThis as typeof globalThis & {
  nocOnuNameAttempts?: Map<string, { target: string; at: number }>;
};

export async function autoSyncAllOnuNames(now = Date.now()) {
  const attempts = (autoState.nocOnuNameAttempts ??= new Map());
  try {
    await fillNamesFromBilling();
  } catch (err) {
    console.error("Isi nama pelanggan dari billing gagal:", err);
  }
  const active = await db
    .select({ id: olts.id })
    .from(olts)
    .where(eq(olts.status, "aktif"));
  for (const { id } of active) {
    try {
      await syncOnuNames(id, {
        userId: null,
        auto: true,
        filter: (p) => {
          const last = attempts.get(p.onuId);
          if (last && last.target === p.target && now - last.at < RETRY_MS)
            return false;
          attempts.set(p.onuId, { target: p.target!, at: now });
          return true;
        },
      });
    } catch (err) {
      // Log-saja: id OLT tidak dicatat (redaksi Batch 16).
      console.error("Sinkron nama ONU otomatis gagal untuk OLT:", err);
    }
  }
}
