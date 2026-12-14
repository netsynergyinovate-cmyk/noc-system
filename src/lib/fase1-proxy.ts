import "server-only";
import { env } from "@/lib/env";
import { issueRealtimeTicket } from "@/lib/realtime-ticket";
import {
  buildFase1Url,
  FASE1_ENDPOINTS,
  fase1BackendUnreachableBody,
  fase1FlagEnabled,
  fase1ProxyFailureLogLine,
  filterFase1Headers,
  isFase1ProxyFailureStatus,
  type Fase1Endpoint,
  type Fase1Group,
} from "@/lib/fase1-proxy-core";

// Proxy tipis Fase 1: dipanggil HANYA dari handler route lama yang sudah
// lolos guard (withApiSession/withApiPermission). Tiket internal membawa
// perm khusus "fase1:proxy" yang tidak ada di REALTIME_PERMS, jadi tiket
// browser tidak pernah bisa memanggil endpoint internal langsung.
// Kegagalan proxy (fetch/timeout/konfigurasi kosong/401/403/404/405/3xx
// internal) = 502 eksplisit tercatat di log; tidak ada fallback diam-diam ke service
// legacy/mock. Flag mati adalah satu-satunya jalan kembali ke legacy.

// Flag per grup dibaca literal agar tidak ter-inline saat build; hanya
// nilai persis "1" yang menyalakan (fail-closed, patch inert tanpa flag).
export function fase1Flag(group: Fase1Group): boolean {
  switch (group) {
    case "setup":
      return fase1FlagEnabled(process.env.FASE1_GO_SETUP);
    case "audit":
      return fase1FlagEnabled(process.env.FASE1_GO_AUDIT);
    case "netflow":
      return fase1FlagEnabled(process.env.FASE1_GO_NETFLOW);
    case "latency":
      return fase1FlagEnabled(process.env.FASE1_GO_LATENCY);
    case "metrics":
      return fase1FlagEnabled(process.env.FASE1_GO_METRICS);
    case "traffic":
      return fase1FlagEnabled(process.env.FASE1_GO_TRAFFIC);
  }
}

// Semua 502 proxy dicatat satu baris (grup + path konstanta +
// status/kelas saja, tanpa query/tiket/secret) agar tingkat 502 per
// grup bisa dipantau dari log app.
function backendUnreachable(
  endpoint: Fase1Endpoint,
  failure: number | string,
): Response {
  console.error(fase1ProxyFailureLogLine(endpoint, failure));
  return Response.json(fase1BackendUnreachableBody(), { status: 502 });
}

export async function proxyFase1(
  userId: string,
  endpoint: Fase1Endpoint,
  request: Request,
): Promise<Response> {
  const spec = FASE1_ENDPOINTS[endpoint];
  if (!env.BACKEND_INTERNAL_URL || !env.REALTIME_TOKEN_SECRET) {
    return backendUnreachable(endpoint, "konfigurasi");
  }
  const { token } = issueRealtimeTicket({
    userId,
    secret: env.REALTIME_TOKEN_SECRET,
    perms: ["fase1:proxy"],
  });
  let res: Response;
  try {
    res = await fetch(
      buildFase1Url(env.BACKEND_INTERNAL_URL, endpoint, request.url),
      {
        method: "GET",
        headers: {
          Authorization: `Bearer ${token}`,
          // Mode demo/live yang sudah ter-resolve di Next (termasuk alias
          // DATA_MODE/nyata/dummy); hanya bisa disetel pemegang tiket ini.
          "X-Dashboard-Mode": env.DASHBOARD_DATA,
          Accept: spec.accept,
        },
        cache: "no-store",
        // Path internal konstanta tidak pernah me-redirect; 3xx berarti
        // alamat backend salah konfigurasi dan dipetakan ke 502, bukan
        // diikuti (Authorization tidak diteruskan ke tujuan redirect).
        redirect: "manual",
        signal: AbortSignal.timeout(spec.timeoutMs),
      },
    );
  } catch (err) {
    // Hanya kelas kegagalan yang dicatat; pesan error bisa memuat URL.
    const kelas =
      err instanceof Error && err.name === "TimeoutError" ? "timeout" : "fetch";
    return backendUnreachable(endpoint, kelas);
  }
  if (isFase1ProxyFailureStatus(res.status)) {
    return backendUnreachable(endpoint, res.status);
  }
  // Status + body diteruskan apa adanya (byte-per-byte) agar CSV BOM,
  // urutan field, dan format angka tidak berubah. Tanpa cap ukuran:
  // audit/export sah (5000 baris, detail tak berbatas) tidak boleh
  // terpotong; legacy pun membangun CSV utuh di memori.
  let body: ArrayBuffer;
  try {
    body = await res.arrayBuffer();
  } catch {
    return backendUnreachable(endpoint, "body");
  }
  return new Response(body, {
    status: res.status,
    headers: filterFase1Headers(res.headers),
  });
}
