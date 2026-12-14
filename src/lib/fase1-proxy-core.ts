// Inti murni proxy tipis Fase 1 (migrasi backend Next -> Go): tanpa
// server-only/env supaya bisa diuji langsung `node --test`.
// Route lama tetap pintu eksternal dengan guard yang sama; bila flag grup
// menyala, handler meneruskan ke endpoint internal Go bertiket khusus
// "fase1:proxy". Flag bawaan mati: hanya nilai persis "1" yang menyalakan.

export type Fase1Group =
  "setup" | "audit" | "netflow" | "latency" | "metrics" | "traffic";

export type Fase1Endpoint =
  | "setup"
  | "audit"
  | "auditExport"
  | "netflowFlows"
  | "netflowHistory"
  | "netflowStatus"
  | "latency"
  | "metrics"
  | "traffic";

// Nama flag env per grup (di Next saja; Go tidak membaca flag).
export const FASE1_GROUPS: Record<Fase1Group, string> = {
  setup: "FASE1_GO_SETUP",
  audit: "FASE1_GO_AUDIT",
  netflow: "FASE1_GO_NETFLOW",
  latency: "FASE1_GO_LATENCY",
  metrics: "FASE1_GO_METRICS",
  traffic: "FASE1_GO_TRAFFIC",
};

export interface Fase1EndpointSpec {
  group: Fase1Group;
  // Path internal Go adalah konstanta per endpoint, tidak pernah dibangun
  // dari input pengguna (anti-SSRF).
  path: string;
  // Timeout proxy sedikit lebih longgar dari timeout handler Go.
  timeoutMs: number;
  accept: string;
}

export const FASE1_ENDPOINTS: Record<Fase1Endpoint, Fase1EndpointSpec> = {
  setup: {
    group: "setup",
    path: "/internal/fase1/setup/status",
    timeoutMs: 5000,
    accept: "application/json",
  },
  audit: {
    group: "audit",
    path: "/internal/fase1/audit",
    timeoutMs: 12000,
    accept: "application/json",
  },
  auditExport: {
    group: "audit",
    path: "/internal/fase1/audit/export",
    timeoutMs: 25000,
    accept: "text/csv",
  },
  netflowFlows: {
    group: "netflow",
    path: "/internal/fase1/netflow/flows",
    timeoutMs: 12000,
    accept: "application/json",
  },
  netflowHistory: {
    group: "netflow",
    path: "/internal/fase1/netflow/history",
    timeoutMs: 12000,
    accept: "application/json",
  },
  netflowStatus: {
    group: "netflow",
    path: "/internal/fase1/netflow/status",
    timeoutMs: 12000,
    accept: "application/json",
  },
  latency: {
    group: "latency",
    path: "/internal/fase1/network/latency",
    timeoutMs: 5000,
    accept: "application/json",
  },
  metrics: {
    group: "metrics",
    path: "/internal/fase1/dashboard/metrics",
    timeoutMs: 12000,
    accept: "application/json",
  },
  traffic: {
    group: "traffic",
    path: "/internal/fase1/traffic/trend",
    timeoutMs: 60000,
    accept: "application/json",
  },
};

// Fail-closed: hanya "1" menyalakan; nilai lain/typo = jalur legacy.
export function fase1FlagEnabled(value: string | undefined): boolean {
  return value === "1";
}

// Query string mentah dari URL permintaan (termasuk "?"), tanpa fragment.
export function extractSearch(requestUrl: string): string {
  const q = requestUrl.indexOf("?");
  if (q < 0) return "";
  const hash = requestUrl.indexOf("#", q);
  return hash < 0 ? requestUrl.slice(q) : requestUrl.slice(q, hash);
}

// URL tujuan = alamat backend dari env + path konstanta + query mentah.
// Query pengguna hanya menempel sebagai query string; tidak bisa mengubah
// host/path tujuan.
export function buildFase1Url(
  baseUrl: string,
  endpoint: Fase1Endpoint,
  requestUrl: string,
): string {
  const base = baseUrl.replace(/\/+$/, "");
  return base + FASE1_ENDPOINTS[endpoint].path + extractSearch(requestUrl);
}

// Header respons Go yang diteruskan apa adanya. Set-Cookie,
// WWW-Authenticate, dan header hop-by-hop dibuang; Cache-Control ditimpa
// guard Next menjadi private, no-store di akhir.
export const FASE1_RESPONSE_HEADERS: readonly string[] = [
  "content-type",
  "content-disposition",
  "x-row-count",
  "x-is-empty",
  "allow",
  "retry-after",
  "x-content-type-options",
];

export function filterFase1Headers(
  headers: Iterable<readonly [string, string]>,
): Record<string, string> {
  const allowed = new Set(FASE1_RESPONSE_HEADERS);
  const out: Record<string, string> = {};
  for (const [name, value] of headers) {
    const lower = name.toLowerCase();
    if (allowed.has(lower)) out[lower] = value;
  }
  return out;
}

// Jawaban ini di path internal berarti salah konfigurasi server, bukan
// salah pengguna: 401/403 tiket ditolak, 404/405 rute internal tidak
// terdaftar/metode tidak dikenal (endpoint gelombang ini tidak punya
// 404/405 sah dari Go untuk GET eksternal), 3xx redirect internal (fetch
// memakai redirect:"manual", path konstanta yang benar tidak pernah
// me-redirect). Proxy memetakannya ke 502 eksplisit, tidak meneruskannya
// sebagai jawaban pengguna.
export function isFase1ProxyFailureStatus(status: number): boolean {
  return (
    status === 401 ||
    status === 403 ||
    status === 404 ||
    status === 405 ||
    (status >= 300 && status < 400)
  );
}

// Satu baris log tingkat 502 proxy untuk memantau kegagalan per grup.
// Hanya grup + path internal konstanta + status/kelas kegagalan: tidak
// pernah query pengguna, tiket, header, atau secret.
export function fase1ProxyFailureLogLine(
  endpoint: Fase1Endpoint,
  failure: number | string,
): string {
  const spec = FASE1_ENDPOINTS[endpoint];
  const detail =
    typeof failure === "number" ? `status=${failure}` : `kelas=${failure}`;
  return `[fase1-proxy] 502 grup=${spec.group} path=${spec.path} ${detail}`;
}

export function fase1BackendUnreachableBody(): {
  error: { code: string; message: string };
} {
  return {
    error: {
      code: "BACKEND_UNREACHABLE",
      message: "Backend Go tidak dapat dihubungi.",
    },
  };
}
