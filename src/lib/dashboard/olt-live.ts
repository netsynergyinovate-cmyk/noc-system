import { apiOltToDashboard, type ApiOlt, type DashboardOlt } from "./olts.ts";
import {
  apiOnuToDashboard,
  type DashboardOnu,
  type LiveOnuItem,
} from "./onus.ts";
import type { OnuNamePlanItem, OnuNameSyncSummary } from "./onu-name-sync.ts";
import type { BillingInfo, OnuChangesData } from "./onu-change.ts";

// KLIEN DATA OLT NYATA. Semua dari database yang diisi polling OLT oleh backend
// Go (olt_pon_ports, olt_onus), lewat API Next.js. Tidak ada data tiruan di sini:
// gagal dilaporkan sebagai galat, kosong tetap kosong.

export class OltLoadError extends Error {
  constructor(message = "Data OLT belum bisa dimuat.") {
    super(message);
    this.name = "OltLoadError";
  }
}

async function getJson<T>(url: string): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url);
  } catch {
    throw new OltLoadError("Server aplikasi tidak terjangkau.");
  }
  if (!res.ok) throw new OltLoadError(`Server menjawab HTTP ${res.status}.`);
  return (await res.json()) as T;
}

export async function fetchLiveOlts(): Promise<DashboardOlt[]> {
  const json = await getJson<{ data?: { olts?: ApiOlt[] } }>("/api/devices");
  return (json.data?.olts ?? []).map(apiOltToDashboard);
}

const PAGE = 200; // batas ONU_MAX_LIMIT di server
const MAX_PAGES = 25; // 5.000 ONU; lebih dari itu dipotong, bukan diulang tanpa batas

export interface LiveOnuResult {
  onus: DashboardOnu[];
  total: number;
  // true bila ada ONU yang tidak dimuat karena melewati batas halaman.
  truncated: boolean;
}

export async function fetchLiveOnus(): Promise<LiveOnuResult> {
  const onus: DashboardOnu[] = [];
  let total = 0;
  for (let page = 0; page < MAX_PAGES; page += 1) {
    const json = await getJson<{
      data?: { items?: LiveOnuItem[]; total?: number };
    }>(`/api/onus?limit=${PAGE}&offset=${page * PAGE}`);
    const items = json.data?.items ?? [];
    total = json.data?.total ?? onus.length + items.length;
    onus.push(...items.map(apiOnuToDashboard));
    if (items.length < PAGE || onus.length >= total) break;
  }
  return { onus, total, truncated: onus.length < total };
}

// Satu ONU milik satu pelanggan (null bila belum ada ONU yang dipetakan).
export async function fetchCustomerOnu(
  customerId: string,
): Promise<LiveOnuItem | null> {
  const json = await getJson<{ data?: { items?: LiveOnuItem[] } }>(
    `/api/onus?customerId=${encodeURIComponent(customerId)}&limit=1`,
  );
  return json.data?.items?.[0] ?? null;
}

export type MapResult = { ok: true } | { ok: false; message: string };

// Memetakan ONU ke pelanggan (atau melepasnya dengan null). Server mencatat audit.
export async function mapOnuLive(
  onuId: string,
  customerId: string | null,
): Promise<MapResult> {
  let res: Response;
  try {
    res = await fetch(`/api/onus/${encodeURIComponent(onuId)}/map`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ customerId }),
    });
  } catch {
    return {
      ok: false,
      message: "Server aplikasi tidak terjangkau. Pemetaan belum tersimpan.",
    };
  }
  if (res.ok) return { ok: true };
  if (res.status === 403)
    return {
      ok: false,
      message: "Akun Anda tidak punya izin mengubah pemetaan ONU.",
    };
  if (res.status === 409)
    return {
      ok: false,
      message:
        "Pelanggan ini sudah punya ONU lain. Lepas dulu pemetaan yang lama.",
    };
  if (res.status === 404)
    return {
      ok: false,
      message: "ONU tidak ditemukan; mungkin sudah dihapus dari OLT.",
    };
  return {
    ok: false,
    message: `Server gagal menyimpan pemetaan (HTTP ${res.status}).`,
  };
}

export type OnuNamePlanRow = OnuNamePlanItem & {
  billing: BillingInfo | null;
};

// Pratinjau nama OLT vs aplikasi untuk satu OLT (tidak menyentuh OLT).
export async function fetchOnuNamePlanLive(
  oltId: string,
): Promise<OnuNamePlanRow[]> {
  const json = await getJson<{ data?: OnuNamePlanRow[] }>(
    `/api/olts/${encodeURIComponent(oltId)}/sync-names`,
  );
  return json.data ?? [];
}

// Tulis nama aplikasi ke OLT (onuIds kosong = semua yang beda) lalu OLT menyimpan konfigurasi.
export async function syncOnuNamesLive(
  oltId: string,
  onuIds?: string[],
): Promise<{ ok: boolean; message: string }> {
  let res: Response;
  try {
    res = await fetch(`/api/olts/${encodeURIComponent(oltId)}/sync-names`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(onuIds ? { onuIds } : {}),
    });
  } catch {
    return { ok: false, message: "Server aplikasi tidak terjangkau." };
  }
  const json = (await res.json().catch(() => null)) as {
    data?: OnuNameSyncSummary;
    error?: { message?: string };
  } | null;
  if (res.status === 403)
    return {
      ok: false,
      message: "Akun Anda tidak punya izin menamai ONU (butuh cpe:manage).",
    };
  if (!res.ok || !json?.data)
    return {
      ok: false,
      message:
        json?.error?.message ??
        `Gagal menamai ONU di OLT (HTTP ${res.status}).`,
    };
  const s = json.data;
  if (s.attempted === 0)
    return { ok: true, message: "Tidak ada nama yang perlu diubah." };
  return {
    ok: s.failed === 0 && s.saved,
    message:
      `${s.updated} dari ${s.attempted} ONU dinamai di OLT` +
      (s.failed > 0 ? `, ${s.failed} gagal` : "") +
      (s.updated > 0
        ? s.saved
          ? ". Konfigurasi OLT tersimpan."
          : ". PERINGATAN: konfigurasi OLT belum tersimpan, nama hilang bila OLT mati."
        : "."),
  };
}

// ONU belum terpetakan: pelanggan baru / ONT diganti / perlu dicek, plus riwayat 7 hari.
export async function fetchOnuChangesLive(
  oltId: string,
): Promise<OnuChangesData> {
  const json = await getJson<{ data?: OnuChangesData }>(
    `/api/olts/${encodeURIComponent(oltId)}/onu-changes`,
  );
  return (
    json.data ?? {
      rows: [],
      recent: [],
      billingSyncedAt: null,
      sessionsRead: false,
    }
  );
}

// Konfirmasi satu dugaan; server menghitung ulang bukti sebelum memetakan.
export async function applyOnuChangeLive(
  oltId: string,
  onuId: string,
): Promise<{ ok: boolean; message: string }> {
  let res: Response;
  try {
    res = await fetch(`/api/olts/${encodeURIComponent(oltId)}/onu-changes`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ onuId }),
    });
  } catch {
    return { ok: false, message: "Server aplikasi tidak terjangkau." };
  }
  const json = (await res.json().catch(() => null)) as {
    error?: { message?: string };
  } | null;
  if (res.ok)
    return {
      ok: true,
      message:
        "ONU dipetakan ke pelanggan. Nama di OLT disamakan pada sinkron berikutnya (maks 5 menit).",
    };
  return {
    ok: false,
    message:
      json?.error?.message ?? `Gagal memetakan ONU (HTTP ${res.status}).`,
  };
}

// Jalankan pencocokan ONU -> pelanggan sekarang (sama dengan tick otomatis 5 menit).
export async function runOnuMatchLive(
  oltId: string,
): Promise<{ ok: boolean; message: string }> {
  let res: Response;
  try {
    res = await fetch(`/api/olts/${encodeURIComponent(oltId)}/match`, {
      method: "POST",
    });
  } catch {
    return { ok: false, message: "Server aplikasi tidak terjangkau." };
  }
  const json = (await res.json().catch(() => null)) as {
    data?: { matched?: number; ambiguous?: number; unmatched?: number };
    error?: { message?: string };
  } | null;
  if (!res.ok || !json?.data)
    return {
      ok: false,
      message:
        res.status === 403
          ? "Akun Anda tidak punya izin menjalankan pencocokan (butuh router:manage)."
          : (json?.error?.message ?? `Pencocokan gagal (HTTP ${res.status}).`),
    };
  const d = json.data;
  return {
    ok: true,
    message: `${d.matched ?? 0} ONU dipetakan, ${d.ambiguous ?? 0} ambigu, ${d.unmatched ?? 0} tanpa bukti.`,
  };
}
