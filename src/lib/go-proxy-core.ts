// Inti murni proxy mutasi Batch 2 (notes/admin/tutorial Next -> Go
// Jalur A): tanpa server-only/env supaya bisa diuji langsung
// `node --test`. Berbeda dari proxy Fase 1: kredensial asli diteruskan
// dan guard Go yang memutuskan auth; status sah Go (401/403/404/422/...)
// diteruskan apa adanya, 502 hanya gagal backend/konfigurasi.

import { extractSearch } from "./fase1-proxy-core.ts";

export type GoGroup =
  | "notes"
  | "tutorial"
  | "thresholds"
  | "feature-markers"
  | "devices"
  | "alignment"
  | "infrastructure"
  | "customers-read"
  | "customers-write"
  | "map-drawing-write"
  | "peta-layers-write"
  | "map-read"
  | "peta-read"
  | "map-location-write"
  | "peta-location-write"
  | "map-infrastructure-write"
  | "peta-devices-write"
  | "map-cables-routes-write"
  | "peta-routes-write"
  | "export-reports"
  | "v1-audit"
  | "v1-data"
  | "config-status"
  | "traffic-vlans"
  | "diagnostics-read"
  | "diagnostics-run"
  | "diagnostics-attach"
  | "diagnostics-policy"
  | "onus-read"
  | "olts-db-read"
  | "routers-read"
  | "ont-web-settings-read"
  | "cpe-read"
  | "routers-live-read"
  | "olts-live-read"
  | "cpe-detail-read"
  | "olt-sync-names-read"
  | "olt-probe"
  | "olt-probe-adhoc"
  | "onu-description"
  | "tr069-provision"
  | "olt-sync-names-write"
  | "onu-reboot"
  | "onu-unbind"
  | "billing-wa";

// Nama flag env per grup (di Next; pengecualian Batch 14
// traffic-vlans juga dibaca backend untuk kepemilikan collector).
export const GO_GROUPS: Record<GoGroup, string> = {
  notes: "GO_NOTES",
  tutorial: "GO_TUTORIAL",
  thresholds: "GO_THRESHOLDS",
  "feature-markers": "GO_FEATURE_MARKERS",
  devices: "GO_DEVICES",
  alignment: "GO_ALIGNMENT",
  infrastructure: "GO_INFRASTRUCTURE",
  "customers-read": "GO_CUSTOMERS_READ",
  "customers-write": "GO_CUSTOMERS_WRITE",
  "map-drawing-write": "GO_MAP_DRAWING_WRITE",
  "peta-layers-write": "GO_PETA_LAYERS_WRITE",
  "map-location-write": "GO_MAP_LOCATION_WRITE",
  "peta-location-write": "GO_PETA_LOCATION_WRITE",
  "map-infrastructure-write": "GO_MAP_INFRASTRUCTURE_WRITE",
  "peta-devices-write": "GO_PETA_DEVICES_WRITE",
  "map-cables-routes-write": "GO_MAP_CABLES_ROUTES_WRITE",
  "peta-routes-write": "GO_PETA_ROUTES_WRITE",
  "export-reports": "GO_EXPORT_REPORTS",
  "v1-audit": "GO_V1_AUDIT",
  "v1-data": "GO_V1_DATA",
  "config-status": "GO_CONFIG_STATUS",
  // Batch 14: flag juga dibaca backend (pemilik collector).
  "traffic-vlans": "GO_TRAFFIC_VLANS",
  // Batch 15 diagnostics pecah 4 grup app-saja (Go tidak
  // membaca flag; mesin existing sama di kedua keadaan).
  "diagnostics-read": "GO_DIAGNOSTICS_READ",
  "diagnostics-run": "GO_DIAGNOSTICS_RUN",
  "diagnostics-attach": "GO_DIAGNOSTICS_ATTACH",
  "diagnostics-policy": "GO_DIAGNOSTICS_POLICY",
  // Batch 16 jaringan baca 24 GET pecah 8 grup app-saja,
  // urutan nyala ini (sisa 207->183); cpe-read Q1 payload
  // sandi Wi-Fi pending + cpe-detail-read Q2 GET-menulis
  // refresh ditahan penegasan, detail terakhir.
  "onus-read": "GO_ONUS_READ",
  "olts-db-read": "GO_OLTS_DB_READ",
  "routers-read": "GO_ROUTERS_READ",
  "ont-web-settings-read": "GO_ONT_WEB_SETTINGS_READ",
  "cpe-read": "GO_CPE_READ",
  "routers-live-read": "GO_ROUTERS_LIVE_READ",
  "olts-live-read": "GO_OLTS_LIVE_READ",
  "cpe-detail-read": "GO_CPE_DETAIL_READ",
  // Batch 17 aksi OLT/ONU/ONT 11 endpoint pecah 8 grup
  // app-saja, urutan nyala ini (sisa 183->172); reboot/
  // unbind destruktif terakhir, unbind paling akhir.
  "olt-sync-names-read": "GO_OLT_SYNC_NAMES_READ",
  "olt-probe": "GO_OLT_PROBE",
  "olt-probe-adhoc": "GO_OLT_PROBE_ADHOC",
  "onu-description": "GO_ONU_DESCRIPTION",
  "tr069-provision": "GO_TR069_PROVISION",
  "olt-sync-names-write": "GO_OLT_SYNC_NAMES_WRITE",
  "onu-reboot": "GO_ONU_REBOOT",
  "onu-unbind": "GO_ONU_UNBIND",
  "map-read": "GO_MAP_READ",
  "peta-read": "GO_PETA_READ",
  "billing-wa": "GO_BILLING_WA",
};

// Cap body per grup, ditegakkan di proxy sebelum buffering (proxy jalan
// sebelum guard) dan di Go. Lewat cap = 413 perbedaan tercatat.
export const GO_BODY_CAPS: Record<GoGroup, number> = {
  notes: 128 * 1024,
  tutorial: 256 * 1024,
  thresholds: 16 * 1024,
  "feature-markers": 512 * 1024,
  devices: 256 * 1024,
  alignment: 16 * 1024,
  infrastructure: 256 * 1024,
  // GET tanpa body (body dibuang proxy): cap nominal pelengkap peta.
  "customers-read": 16 * 1024,
  // Mutasi customers body kecil semua (koordinat/durasi/pullFresh).
  "customers-write": 16 * 1024,
  // Batch 9 shapes/batch tanpa batas legacy; cap 1 MiB tercatat
  // (Q2), DELETE body dibuang proxy kedua grup.
  "map-drawing-write": 1024 * 1024,
  "peta-layers-write": 1024 * 1024,
  // Batch 10 body koordinat/port/hierarchy kecil; cap 16 KiB
  // tercatat (Q3).
  "map-location-write": 16 * 1024,
  "peta-location-write": 16 * 1024,
  // Batch 11 map details record tanpa batas legacy; cap 256 KiB
  // pola infrastructure. Peta geometry maks 2000 tuple; cap
  // 256 KiB tercatat.
  "map-infrastructure-write": 256 * 1024,
  "peta-devices-write": 256 * 1024,
  // Batch 12 map polyline/waypoints tanpa batas legacy; cap
  // 1 MiB pola drawing tercatat. Peta geometry maks 2000
  // tuple; cap 256 KiB tercatat (berlaku juga undo).
  "map-cables-routes-write": 1024 * 1024,
  "peta-routes-write": 256 * 1024,
  // Batch 13 body POST export kecil (dataset/format/range);
  // grup GET cap nominal pelengkap peta.
  "export-reports": 16 * 1024,
  "v1-audit": 16 * 1024,
  "v1-data": 16 * 1024,
  "config-status": 16 * 1024,
  // Batch 14 GET tanpa body: cap nominal pelengkap peta.
  "traffic-vlans": 16 * 1024,
  // Batch 15 body sah <1 KiB; cap 16 KiB pola thresholds.
  "diagnostics-read": 16 * 1024,
  "diagnostics-run": 16 * 1024,
  "diagnostics-attach": 16 * 1024,
  "diagnostics-policy": 16 * 1024,
  // Batch 16 GET tanpa body (body dibuang proxy; handler Go
  // cap 16 KiB 413 tercatat): cap nominal pelengkap peta.
  "onus-read": 16 * 1024,
  "olts-db-read": 16 * 1024,
  "routers-read": 16 * 1024,
  "ont-web-settings-read": 16 * 1024,
  "cpe-read": 16 * 1024,
  "routers-live-read": 16 * 1024,
  "olts-live-read": 16 * 1024,
  "cpe-detail-read": 16 * 1024,
  // Batch 17 cap 16 KiB; sync-names-write 64 KiB (onuIds
  // 512 UUID sah ~20 KiB). Body tanpa-body-sah legacy
  // ditolak 413 tercatat Q8.
  "olt-sync-names-read": 16 * 1024,
  "olt-probe": 16 * 1024,
  "olt-probe-adhoc": 16 * 1024,
  "onu-description": 16 * 1024,
  "tr069-provision": 16 * 1024,
  "olt-sync-names-write": 64 * 1024,
  "onu-reboot": 16 * 1024,
  "onu-unbind": 16 * 1024,
  // Batch 8 GET tanpa body (body dibuang proxy): cap nominal.
  "map-read": 16 * 1024,
  "peta-read": 16 * 1024,
  // GET tanpa body (body dibuang proxy): cap nominal.
  "billing-wa": 16 * 1024,
};

// Fail-closed: hanya "1" menyalakan; nilai lain/typo = jalur legacy.
export function goFlagEnabled(value: string | undefined): boolean {
  return value === "1";
}

// Batas waktu membaca body permintaan di proxy (sebelum guard/auth):
// slow-drip tanpa kredensial tidak boleh menahan koneksi+memori Next
// tanpa batas. Tetap 12 detik untuk SEMUA grup, termasuk alignment:
// timeout fetch 30 detik di bawah hanya untuk menunggu Go, bukan
// untuk membaca body dari klien yang belum terauth.
export const GO_BODY_READ_TIMEOUT_MS = 12_000;

// Timeout fetch proxy->Go per grup (Q7 Batch 4): alignment
// insert-select bisa lewat 12 detik, legacy tanpa timeout; grup
// lain tetap 12 detik. Baca body klien tidak ikut peta ini.
// Batch 7 customers-write 180 detik (Q3): capture torch maks
// durasi+15 dan scrape RunsNet pullFresh lambat; lewat batas 502
// proxy dan tulisan parsial mungkin sudah terjadi (tercatat).
export const GO_PROXY_TIMEOUTS_MS: Record<GoGroup, number> = {
  notes: 12_000,
  tutorial: 12_000,
  thresholds: 12_000,
  "feature-markers": 12_000,
  devices: 12_000,
  alignment: 30_000,
  infrastructure: 12_000,
  "customers-read": 12_000,
  "customers-write": 180_000,
  // Batch 9 loop batch/reorder + transaksi undo: proxy 30 detik,
  // handler Go ctx 25 detik (Q3; timeout tengah = commit parsial
  // drawing tercatat, peta rollback utuh).
  "map-drawing-write": 30_000,
  "peta-layers-write": 30_000,
  // Batch 10 peta getMapData full-scan per mutasi: proxy 30
  // detik, handler Go ctx 25 detik (Q3/Q7).
  "map-location-write": 30_000,
  "peta-location-write": 30_000,
  // Batch 11 map pola infrastructure 12 detik; peta
  // getMapData full-scan + snap OSRM: proxy 30 detik, handler
  // Go ctx 25 detik.
  "map-infrastructure-write": 12_000,
  "peta-devices-write": 30_000,
  // Batch 12 map pola infrastructure 12 detik; peta
  // getMapData full-scan + snap OSRM: proxy 30 detik, handler
  // Go ctx 25 detik.
  "map-cables-routes-write": 12_000,
  "peta-routes-write": 30_000,
  // Batch 13 export full-scan proxy 30 detik/handler Go ctx
  // 25 detik pola map-read; v1-audit/v1-data/config-status
  // 12 detik pola infrastructure.
  "export-reports": 30_000,
  "v1-audit": 12_000,
  "v1-data": 12_000,
  "config-status": 12_000,
  // Batch 14 handler menunggu MikroTik + tulis DB: proxy 30
  // detik/handler Go ctx 25 detik pola map-read.
  "traffic-vlans": 30_000,
  // Batch 15 handler hanya DB + enqueue (run asinkron):
  // proxy 12 detik/handler Go ctx 10 detik pola infrastructure.
  "diagnostics-read": 12_000,
  "diagnostics-run": 12_000,
  "diagnostics-attach": 12_000,
  "diagnostics-policy": 12_000,
  // Batch 16 grup DB/config proxy 12 detik/handler Go ctx
  // 10 detik; grup hidup (MikroTik/HSGQ/GenieACS/refresh)
  // proxy 30 detik/ctx 25 detik pola map-read (Q5: legacy
  // tanpa batas aplikasi, onu-changes/resources bisa lama).
  "onus-read": 12_000,
  "olts-db-read": 12_000,
  "routers-read": 12_000,
  "ont-web-settings-read": 12_000,
  "cpe-read": 30_000,
  "routers-live-read": 30_000,
  "olts-live-read": 30_000,
  "cpe-detail-read": 30_000,
  // Batch 17: sync-read DB 12 dtk; probe/description/
  // reboot/unbind 30 dtk (legacy 25); tr069-provision
  // 60 dtk (ont-web legacy 50); sync-names-write 180 dtk
  // vs formula legacy 25+3/item tanpa batas (Q2 blocker).
  "olt-sync-names-read": 12_000,
  "olt-probe": 30_000,
  "olt-probe-adhoc": 30_000,
  "onu-description": 30_000,
  "tr069-provision": 60_000,
  "olt-sync-names-write": 180_000,
  "onu-reboot": 30_000,
  "onu-unbind": 30_000,
  // Batch 8 payload full-scan besar + GenieACS/MikroTik/seed VLAN:
  // proxy 30 detik, handler Go ctx 25 detik (Q tercatat).
  "map-read": 30_000,
  "peta-read": 30_000,
  "billing-wa": 12_000,
};

// Grup yang DELETE-nya membaca body (Batch 5 infrastructure:
// DELETE koleksi {id}). Grup lain body DELETE tetap dibuang
// persis perilaku lama; opt-in per grup, jangan digeneralisasi.
export const GO_DELETE_BODY_GROUPS: ReadonlySet<GoGroup> = new Set([
  "infrastructure",
  // Batch 11 DELETE koleksi map membaca {id} sama.
  "map-infrastructure-write",
]);

// Content-Length terdeklarasi > cap: tolak dini 413 tanpa membaca body.
// Nilai absen/bukan angka utuh = false; cap streaming readBodyCapped
// tetap penjaga untuk chunked/deklarasi berbohong.
export function contentLengthExceedsCap(
  value: string | null,
  cap: number,
): boolean {
  if (!value || !/^\d+$/.test(value.trim())) return false;
  return Number(value) > cap;
}

// Baca body stream dengan batas cap+1 agar body raksasa tanpa auth
// tidak menumpuk di memori Next, dan batas waktu keseluruhan agar
// slow-drip dibatalkan. null = melewati cap; timeout = throw (proxy
// memetakannya ke 502 kelas body, sama seperti gagal baca lain).
export async function readBodyCapped(
  body: ReadableStream<Uint8Array> | null,
  cap: number,
  timeoutMs: number = GO_BODY_READ_TIMEOUT_MS,
): Promise<Uint8Array<ArrayBuffer> | null> {
  if (!body) return new Uint8Array(0);
  const reader = body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  let timedOut = false;
  const timer = setTimeout(() => {
    timedOut = true;
    reader.cancel().catch(() => {});
  }, timeoutMs);
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (timedOut) throw new Error("body read timeout");
      if (done) break;
      total += value.byteLength;
      if (total > cap) {
        await reader.cancel().catch(() => {});
        return null;
      }
      chunks.push(value);
    }
  } finally {
    clearTimeout(timer);
  }
  const out = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    out.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return out;
}

// Encode satu segmen path dari pengguna (id notes). Titik di-encode
// ganda (%252E): encodeURIComponent membiarkan titik, dan %2E tunggal
// pun masih dianggap dot-segment oleh parser URL/fetch sehingga
// id ".." menormalisasi path tujuan ke induknya. Dengan %252E segmen
// utuh sampai Go, id terbaca "%2E%2E" dan ditolak 422 UUID. Id sah
// (UUID) tidak ber-titik, jadi tidak terpengaruh.
export function encodeGoPathSegment(value: string): string {
  return encodeURIComponent(value).replaceAll(".", "%252E");
}

// Encode segmen id teks bebas (infrastructure: id bukan UUID, titik
// sah, mis. "titik.satu"). Titik tunggal %2E: segmen yang bukan
// dot-segment murni tidak dinormalisasi parser URL/fetch, dan Go
// PathValue men-decode-nya kembali jadi titik persis id legacy.
// Dobel-encode ala encodeGoPathSegment di sini justru merusak id:
// Go membaca "titik%2Esatu" dan baris asli tidak ketemu (blocker
// gerbang korpus Batch 5). Dot-segment murni "."/".." tetap
// dobel-encode persis helper lama: %2E tunggal akan dinormalisasi
// parser URL ke induknya (traversal), sedangkan %252E sampai Go
// sebagai "%2E"/"%2E%2E" tanpa mengubah path tujuan. Di permukaan
// publik Next pun menjawab 308 untuk %2E/%2E%2E sebelum route ini
// jalan, jadi id "."/".." memang tidak terjangkau handler legacy
// maupun proxy. Id literal "%2E" tidak bertabrakan dengan id
// ber-titik: "%" di-encode %25 oleh encodeURIComponent, jadi
// "%2E" -> "%252E" (Go membaca "%2E"), sedangkan "titik.satu" ->
// "titik%2Esatu" (Go membaca "titik.satu").
export function encodeGoTextPathSegment(value: string): string {
  if (value === "." || value === "..") return encodeGoPathSegment(value);
  return encodeURIComponent(value).replaceAll(".", "%2E");
}

// URL tujuan = alamat backend dari env + path konstanta/ter-encode dari
// route + query mentah. Query pengguna hanya menempel sebagai query
// string; tidak bisa mengubah host/path tujuan.
export function buildGoUrl(
  baseUrl: string,
  path: string,
  requestUrl: string,
): string {
  const base = baseUrl.replace(/\/+$/, "");
  return base + path + extractSearch(requestUrl);
}

// Header permintaan yang diteruskan ke Go: kredensial + konteks origin
// untuk guard Go. Sisanya (hop-by-hop, x-request-id klien, dll) dibuang.
export const GO_REQUEST_HEADERS: readonly string[] = [
  "authorization",
  "cookie",
  "origin",
  "sec-fetch-site",
  "content-type",
  "accept",
];

// Header respons Go yang diteruskan apa adanya. Set-Cookie dan
// hop-by-hop dibuang.
export const GO_RESPONSE_HEADERS: readonly string[] = [
  "content-type",
  "location",
  "cache-control",
  "x-request-id",
  "allow",
  "retry-after",
  "x-content-type-options",
  "content-disposition",
  // Batch 13 unduhan export: tanpa ini header hilang
  // diam-diam saat flag menyala.
  "x-row-count",
  "x-is-empty",
];

function filterHeaders(
  headers: Iterable<readonly [string, string]>,
  allowedList: readonly string[],
): Record<string, string> {
  const allowed = new Set(allowedList);
  const out: Record<string, string> = {};
  for (const [name, value] of headers) {
    const lower = name.toLowerCase();
    if (allowed.has(lower)) out[lower] = value;
  }
  return out;
}

export function filterGoRequestHeaders(
  headers: Iterable<readonly [string, string]>,
): Record<string, string> {
  return filterHeaders(headers, GO_REQUEST_HEADERS);
}

export function filterGoResponseHeaders(
  headers: Iterable<readonly [string, string]>,
): Record<string, string> {
  return filterHeaders(headers, GO_RESPONSE_HEADERS);
}

// Satu baris log tingkat 502 proxy. Hanya grup + path konstanta +
// status/kelas kegagalan: tidak pernah query, kredensial, atau secret.
export function goProxyFailureLogLine(
  group: GoGroup,
  path: string,
  failure: number | string,
): string {
  const detail =
    typeof failure === "number" ? `status=${failure}` : `kelas=${failure}`;
  return `[go-proxy] 502 grup=${group} path=${path} ${detail}`;
}

export function goBackendUnreachableBody(): {
  error: { code: string; message: string };
} {
  return {
    error: {
      code: "BACKEND_UNREACHABLE",
      message: "Backend Go tidak dapat dihubungi.",
    },
  };
}

// Body 413 per grup sesuai bentuk error domainnya: tutorial
// datar {error}, drawing/map-location datar {ok:false,error}
// (Q2 Batch 9 / Q3 Batch 10),
// grup lain (termasuk infrastructure/peta) bersarang.
export function goPayloadTooLargeBody(
  group: GoGroup,
):
  | { error: { code: string; message: string } }
  | { error: string }
  | { ok: false; error: string } {
  if (group === "tutorial") return { error: "Payload terlalu besar" };
  if (
    group === "map-drawing-write" ||
    group === "map-location-write" ||
    group === "map-cables-routes-write"
  )
    return { ok: false, error: "Body permintaan terlalu besar." };
  return {
    error: {
      code: "PAYLOAD_TOO_LARGE",
      message: "Body permintaan terlalu besar.",
    },
  };
}
