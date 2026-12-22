import "server-only";
import { env } from "@/lib/env";
import {
  buildGoUrl,
  contentLengthExceedsCap,
  filterGoRequestHeaders,
  filterGoResponseHeaders,
  GO_BODY_CAPS,
  GO_DELETE_BODY_GROUPS,
  GO_BODY_READ_TIMEOUT_MS,
  GO_PROXY_TIMEOUTS_MS,
  goBackendUnreachableBody,
  goFlagEnabled,
  goPayloadTooLargeBody,
  goProxyFailureLogLine,
  readBodyCapped,
  type GoGroup,
} from "@/lib/go-proxy-core";

// Proxy mutasi Batch 2: dipanggil dari route lama SEBELUM guard Next
// bila flag grup menyala. Kredensial asli diteruskan allowlist ke Go
// Jalur A path sama dan guard Go yang memutuskan auth (api-key, sesi,
// origin, permission, banned/role dari DB). Status sah Go diteruskan
// apa adanya; 502 hanya gagal backend/konfigurasi, tanpa fallback ke
// legacy. Flag mati = handler legacy utuh (rollback: matikan + restart).

// Flag per grup dibaca literal agar tidak ter-inline saat build; hanya
// nilai persis "1" yang menyalakan (fail-closed, patch inert tanpa flag).
export function goFlag(group: GoGroup): boolean {
  switch (group) {
    case "notes":
      return goFlagEnabled(process.env.GO_NOTES);
    case "tutorial":
      return goFlagEnabled(process.env.GO_TUTORIAL);
    case "thresholds":
      return goFlagEnabled(process.env.GO_THRESHOLDS);
    case "feature-markers":
      return goFlagEnabled(process.env.GO_FEATURE_MARKERS);
    case "devices":
      return goFlagEnabled(process.env.GO_DEVICES);
    case "alignment":
      return goFlagEnabled(process.env.GO_ALIGNMENT);
    case "infrastructure":
      return goFlagEnabled(process.env.GO_INFRASTRUCTURE);
    case "customers-read":
      return goFlagEnabled(process.env.GO_CUSTOMERS_READ);
    case "customers-write":
      return goFlagEnabled(process.env.GO_CUSTOMERS_WRITE);
    case "map-drawing-write":
      return goFlagEnabled(process.env.GO_MAP_DRAWING_WRITE);
    case "peta-layers-write":
      return goFlagEnabled(process.env.GO_PETA_LAYERS_WRITE);
    case "map-location-write":
      return goFlagEnabled(process.env.GO_MAP_LOCATION_WRITE);
    case "peta-location-write":
      return goFlagEnabled(process.env.GO_PETA_LOCATION_WRITE);
    case "map-infrastructure-write":
      return goFlagEnabled(process.env.GO_MAP_INFRASTRUCTURE_WRITE);
    case "peta-devices-write":
      return goFlagEnabled(process.env.GO_PETA_DEVICES_WRITE);
    case "map-cables-routes-write":
      return goFlagEnabled(process.env.GO_MAP_CABLES_ROUTES_WRITE);
    case "peta-routes-write":
      return goFlagEnabled(process.env.GO_PETA_ROUTES_WRITE);
    case "export-reports":
      return goFlagEnabled(process.env.GO_EXPORT_REPORTS);
    case "v1-audit":
      return goFlagEnabled(process.env.GO_V1_AUDIT);
    case "v1-data":
      return goFlagEnabled(process.env.GO_V1_DATA);
    case "config-status":
      return goFlagEnabled(process.env.GO_CONFIG_STATUS);
    case "traffic-vlans":
      return goFlagEnabled(process.env.GO_TRAFFIC_VLANS);
    case "diagnostics-read":
      return goFlagEnabled(process.env.GO_DIAGNOSTICS_READ);
    case "diagnostics-run":
      return goFlagEnabled(process.env.GO_DIAGNOSTICS_RUN);
    case "diagnostics-attach":
      return goFlagEnabled(process.env.GO_DIAGNOSTICS_ATTACH);
    case "diagnostics-policy":
      return goFlagEnabled(process.env.GO_DIAGNOSTICS_POLICY);
    case "onus-read":
      return goFlagEnabled(process.env.GO_ONUS_READ);
    case "olts-db-read":
      return goFlagEnabled(process.env.GO_OLTS_DB_READ);
    case "routers-read":
      return goFlagEnabled(process.env.GO_ROUTERS_READ);
    case "ont-web-settings-read":
      return goFlagEnabled(process.env.GO_ONT_WEB_SETTINGS_READ);
    case "cpe-read":
      return goFlagEnabled(process.env.GO_CPE_READ);
    case "routers-live-read":
      return goFlagEnabled(process.env.GO_ROUTERS_LIVE_READ);
    case "olts-live-read":
      return goFlagEnabled(process.env.GO_OLTS_LIVE_READ);
    case "cpe-detail-read":
      return goFlagEnabled(process.env.GO_CPE_DETAIL_READ);
    case "olt-sync-names-read":
      return goFlagEnabled(process.env.GO_OLT_SYNC_NAMES_READ);
    case "olt-probe":
      return goFlagEnabled(process.env.GO_OLT_PROBE);
    case "olt-probe-adhoc":
      return goFlagEnabled(process.env.GO_OLT_PROBE_ADHOC);
    case "onu-description":
      return goFlagEnabled(process.env.GO_ONU_DESCRIPTION);
    case "tr069-provision":
      return goFlagEnabled(process.env.GO_TR069_PROVISION);
    case "olt-sync-names-write":
      return goFlagEnabled(process.env.GO_OLT_SYNC_NAMES_WRITE);
    case "onu-reboot":
      return goFlagEnabled(process.env.GO_ONU_REBOOT);
    case "onu-unbind":
      return goFlagEnabled(process.env.GO_ONU_UNBIND);
    case "map-read":
      return goFlagEnabled(process.env.GO_MAP_READ);
    case "peta-read":
      return goFlagEnabled(process.env.GO_PETA_READ);
    case "billing-wa":
      return goFlagEnabled(process.env.GO_BILLING_WA);
  }
}

function backendUnreachable(
  group: GoGroup,
  path: string,
  failure: number | string,
): Response {
  // customers-read/write + map/peta Batch 8: segmen {id} bisa
  // PPPoE username/nama perangkat (PII); log hanya templat path,
  // bukan nilai id/query search. Query tidak pernah dilog.
  let logPath = path;
  if (group === "customers-read" || group === "customers-write") {
    logPath = path.replace(
      /^\/api\/customers\/(?!geocoded$|live-status$|sync-billing-names$)[^/]+/,
      "/api/customers/{id}",
    );
  } else if (group === "map-read") {
    logPath = path
      .replace(
        /^\/api\/map\/customers\/(?!viewport(?:\/|$))[^/]+/,
        "/api/map/customers/{id}",
      )
      .replace(/^\/api\/map\/(drawing-layers|infrastructure|routes)\/[^/]+/, "/api/map/$1/{id}");
  } else if (group === "peta-read") {
    logPath = path.replace(
      /^\/api\/peta\/(customers|devices)\/[^/]+/,
      "/api/peta/$1/{id}",
    );
  } else if (group === "map-drawing-write") {
    // Id drawing teks bebas diredaksi; literal reorder tetap
    // informatif (pola pengecualian viewport customers).
    logPath = path.replace(
      /^\/api\/map\/drawing-layers\/(?!reorder(?:\/|$))[^/]+/,
      "/api/map/drawing-layers/{id}",
    );
  } else if (group === "peta-layers-write") {
    logPath = path.replace(
      /^\/api\/peta\/layers\/[^/]+/,
      "/api/peta/layers/{id}",
    );
  } else if (group === "map-location-write") {
    // Id bisa PPPoE username (PII); hierarchy tanpa id di path.
    logPath = path.replace(
      /^\/api\/map\/customers\/[^/]+/,
      "/api/map/customers/{id}",
    );
  } else if (group === "peta-location-write") {
    logPath = path.replace(
      /^\/api\/peta\/customers\/[^/]+/,
      "/api/peta/customers/{id}",
    );
  } else if (group === "map-infrastructure-write") {
    // Id bisa nama perangkat (PII); koleksi tanpa id di path.
    logPath = path.replace(
      /^\/api\/map\/infrastructure\/[^/]+/,
      "/api/map/infrastructure/{id}",
    );
  } else if (group === "peta-devices-write") {
    logPath = path.replace(
      /^\/api\/peta\/devices\/[^/]+/,
      "/api/peta/devices/{id}",
    );
  } else if (group === "map-cables-routes-write") {
    // Id kabel teks bebas diredaksi; literal waypoints/connect
    // tetap informatif.
    logPath = path
      .replace(
        /^\/api\/map\/cables\/(?!waypoints(?:\/|$))[^/]+/,
        "/api/map/cables/{id}",
      )
      .replace(
        /^\/api\/map\/routes\/(?!connect(?:\/|$))[^/]+/,
        "/api/map/routes/{id}",
      );
  } else if (group === "peta-routes-write") {
    // Literal snap jangan teredaksi jadi {id}; segmen bersarang
    // diredaksi penuh.
    logPath = path
      .replace(
        /^\/api\/peta\/routes\/(?!snap(?:\/|$))[^/]+\/segments\/[^/]+/,
        "/api/peta/routes/{id}/segments/{segmentId}",
      )
      .replace(
        /^\/api\/peta\/routes\/(?!snap(?:\/|$))[^/]+/,
        "/api/peta/routes/{id}",
      )
      .replace(/^\/api\/peta\/undo\/[^/]+/, "/api/peta/undo/{id}");
  } else if (
    group === "diagnostics-read" ||
    group === "diagnostics-attach"
  ) {
    // Batch 15: segmen {runId} diredaksi; literal policy tetap.
    logPath = path.replace(
      /^\/api\/anomalies\/diagnostics\/(?!policy(?:\/|$))[^/]+/,
      "/api/anomalies/diagnostics/{runId}",
    );
  } else if (
    group === "onus-read" ||
    group === "olts-db-read" ||
    group === "routers-read" ||
    group === "ont-web-settings-read" ||
    group === "cpe-read" ||
    group === "routers-live-read" ||
    group === "olts-live-read" ||
    group === "cpe-detail-read" ||
    group === "olt-sync-names-read" ||
    group === "olt-probe" ||
    group === "olt-probe-adhoc" ||
    group === "onu-description" ||
    group === "tr069-provision" ||
    group === "olt-sync-names-write" ||
    group === "onu-reboot" ||
    group === "onu-unbind"
  ) {
    // Batch 16+17: segmen {id} perangkat/CPE diredaksi
    // (PII); literal resources/critical-optics/stale/
    // config/tasks/discover-port/test tetap informatif,
    // query tidak pernah dilog.
    logPath = path
      .replace(
        /^\/api\/routers\/(?!resources(?:\/|$))[^/]+/,
        "/api/routers/{id}",
      )
      .replace(
        /^\/api\/olts\/(?!critical-optics(?:\/|$)|discover-port(?:\/|$)|test(?:\/|$))[^/]+/,
        "/api/olts/{id}",
      )
      .replace(
        /^(\/api\/olts\/\{id\}\/onus\/)[^/]+\/[^/]+/,
        "$1{pon}/{onu}",
      )
      .replace(/^\/api\/onus\/(?!stale(?:\/|$))[^/]+/, "/api/onus/{id}")
      .replace(
        /^\/api\/cpe\/(?!config(?:\/|$)|tasks(?:\/|$))[^/]+/,
        "/api/cpe/{id}",
      );
  }
  console.error(goProxyFailureLogLine(group, logPath, failure));
  return Response.json(goBackendUnreachableBody(), {
    status: 502,
    headers: { "Cache-Control": "private, no-store" },
  });
}

export async function proxyGo(
  request: Request,
  group: GoGroup,
  path: string,
): Promise<Response> {
  if (!env.BACKEND_INTERNAL_URL) {
    return backendUnreachable(group, path, "konfigurasi");
  }
  // Body untuk POST/PATCH/PUT; DELETE hanya grup opt-in
  // (infrastructure membaca {id}); GET body selalu dibuang
  // (fetch GET berbody melempar).
  let body: Uint8Array<ArrayBuffer> | undefined;
  if (
    request.method === "POST" ||
    request.method === "PATCH" ||
    request.method === "PUT" ||
    (request.method === "DELETE" && GO_DELETE_BODY_GROUPS.has(group))
  ) {
    const payloadTooLarge = () =>
      Response.json(goPayloadTooLargeBody(group), {
        status: 413,
        headers: { "Cache-Control": "private, no-store" },
      });
    // Tolak dini dari deklarasi; chunked tetap dijaga cap streaming.
    if (
      contentLengthExceedsCap(
        request.headers.get("content-length"),
        GO_BODY_CAPS[group],
      )
    ) {
      return payloadTooLarge();
    }
    // Baca body selalu 12 detik (sebelum guard); timeout per grup
    // (alignment 30 detik) hanya untuk fetch ke Go di bawah.
    const read = await readBodyCapped(
      request.body,
      GO_BODY_CAPS[group],
      GO_BODY_READ_TIMEOUT_MS,
    ).catch(() => undefined);
    if (read === undefined) return backendUnreachable(group, path, "body");
    if (read === null) return payloadTooLarge();
    if (read.byteLength > 0) body = read;
  }
  let res: Response;
  try {
    res = await fetch(buildGoUrl(env.BACKEND_INTERNAL_URL, path, request.url), {
      method: request.method,
      headers: filterGoRequestHeaders(request.headers),
      body,
      cache: "no-store",
      // Path konstanta yang benar tidak pernah me-redirect; 3xx berarti
      // alamat backend salah konfigurasi dan dipetakan ke 502, bukan
      // diikuti (kredensial tidak diteruskan ke tujuan redirect).
      redirect: "manual",
      signal: AbortSignal.timeout(GO_PROXY_TIMEOUTS_MS[group]),
    });
  } catch (err) {
    // Hanya kelas kegagalan yang dicatat; pesan error bisa memuat URL.
    const kelas =
      err instanceof Error && err.name === "TimeoutError" ? "timeout" : "fetch";
    return backendUnreachable(group, path, kelas);
  }
  if (res.status >= 300 && res.status < 400) {
    return backendUnreachable(group, path, res.status);
  }
  const headers = filterGoResponseHeaders(res.headers);
  // Status null-body dan HEAD: body harus null agar Response tidak
  // melempar. Status lain diteruskan byte-per-byte apa adanya,
  // termasuk 401/403/404/405/413/415/422/500 sah dari guard/handler Go.
  if (request.method === "HEAD" || res.status === 204 || res.status === 304) {
    return new Response(null, { status: res.status, headers });
  }
  let responseBody: ArrayBuffer;
  try {
    responseBody = await res.arrayBuffer();
  } catch {
    return backendUnreachable(group, path, "body");
  }
  return new Response(responseBody, { status: res.status, headers });
}
