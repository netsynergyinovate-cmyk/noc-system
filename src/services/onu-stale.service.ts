import "server-only";
import { eq } from "drizzle-orm";
import { db } from "@/db";
import { customers, oltOnus } from "@/db/schema";
import { recordAuditSafe } from "@/lib/audit-middleware";
import { findStaleOnus, type StaleOnu } from "@/lib/dashboard/onu-stale";
import { env } from "@/lib/env";
import { issueRealtimeTicket } from "@/lib/realtime-ticket";

const UNBIND_TIMEOUT_MS = 25_000; // sesi telnet backend dibatasi 20 dtk + jalan jaringan

/** Kandidat ONU basi di semua OLT. Lintas akun: panggil hanya dari entrypoint berizin cpe:manage. */
export async function listStaleOnusAny(
  offlineDays: number,
  now = new Date(),
): Promise<StaleOnu[]> {
  const rows = await db
    .select({
      id: oltOnus.id,
      oltId: oltOnus.oltId,
      ponIndex: oltOnus.ponIndex,
      onuIndex: oltOnus.onuIndex,
      description: oltOnus.description,
      serialNumber: oltOnus.serialNumber,
      status: oltOnus.status,
      offlineSince: oltOnus.offlineSince,
      customerPppoe: customers.pppoeUsername,
    })
    .from(oltOnus)
    .leftJoin(customers, eq(customers.id, oltOnus.customerId));
  return findStaleOnus(rows, { now, offlineDays });
}

export type UnbindOutcome =
  | { ok: true; message: string }
  | { ok: false; status: number; code: string; message: string };

/**
 * Hapus binding SATU ONU basi di OLT lewat backend Go, lalu buang barisnya dari olt_onus. Kandidat dihitung
 * ulang di server (data klien tidak dipercaya); Go mengecek ulang MAC dan status di OLT sebelum menghapus.
 */
export async function unbindStaleOnuAny(
  onuId: string,
  offlineDays: number,
  userId: string,
): Promise<UnbindOutcome> {
  const target = (await listStaleOnusAny(offlineDays)).find(
    (s) => s.id === onuId,
  );
  if (!target)
    return {
      ok: false,
      status: 409,
      code: "NOT_STALE",
      message:
        "ONU ini bukan kandidat basi lagi (mungkin sudah online). Muat ulang daftar.",
    };
  if (!env.BACKEND_INTERNAL_URL || !env.REALTIME_TOKEN_SECRET)
    return {
      ok: false,
      status: 503,
      code: "BACKEND_UNAVAILABLE",
      message: "Backend belum dikonfigurasi (REALTIME_TOKEN_SECRET kosong).",
    };

  const { token } = issueRealtimeTicket({
    userId,
    secret: env.REALTIME_TOKEN_SECRET,
    perms: ["cpe:manage"],
  });
  let status = 0;
  let body: { error?: string; message?: string } | null = null;
  try {
    const res = await fetch(
      `${env.BACKEND_INTERNAL_URL}/api/v1/olts/${encodeURIComponent(target.oltId)}/onus/${target.pon}/${target.onu}/unbind`,
      {
        method: "POST",
        headers: {
          Authorization: `Bearer ${token}`,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({ mac: target.mac }),
        cache: "no-store",
        signal: AbortSignal.timeout(UNBIND_TIMEOUT_MS),
      },
    );
    status = res.status;
    body = await res.json().catch(() => null);
  } catch {
    status = 502;
    body = { error: "unreachable", message: "Backend tidak dapat dihubungi." };
  }

  // Slot sudah kosong di OLT (juga "not_saved": hilang dari running-config) berarti baris DB basi;
  // bila binding kembali setelah OLT restart, poller membuat barisnya lagi.
  const gone =
    status === 200 ||
    body?.error === "not_bound" ||
    body?.error === "not_saved";
  if (gone) await db.delete(oltOnus).where(eq(oltOnus.id, target.id));

  await recordAuditSafe(
    userId,
    "cpe-changed",
    `olt:${target.oltId} onu:${target.pon}/${target.onu} unbind`,
    {
      mac: target.mac,
      description: target.description,
      customerPppoe: target.customerPppoe,
      reasons: target.reasons.map((r) => r.kind),
      offlineDays,
      outcome: gone ? "removed" : (body?.error ?? `http_${status}`),
    },
  );

  if (gone && body?.error !== "not_saved")
    return {
      ok: true,
      message:
        status === 200
          ? `Binding ONU ${target.pon}/${target.onu} dihapus dan disimpan di OLT.`
          : `Slot ${target.pon}/${target.onu} sudah kosong di OLT; data aplikasi dibersihkan.`,
    };
  return {
    ok: false,
    status: status === 409 || status === 404 || status === 400 ? status : 502,
    code: (body?.error ?? "UNBIND_FAILED").toUpperCase(),
    message:
      body?.message ?? "OLT menolak atau gagal menghapus binding ONU ini.",
  };
}
