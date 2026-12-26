import "server-only";
import { env } from "@/lib/env";
import {
  buildGoUrl,
  contentLengthExceedsCap,
  filterGoRequestHeaders,
  filterGoResponseHeaders,
  GO_BODY_CAPS,
  GO_BODY_DISCARD_GROUPS,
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
    case "cpe-test":
      return goFlagEnabled(process.env.GO_CPE_TEST);
    case "router-discover":
      return goFlagEnabled(process.env.GO_ROUTER_DISCOVER);
    case "router-test":
      return goFlagEnabled(process.env.GO_ROUTER_TEST);
    case "router-ping":
      return goFlagEnabled(process.env.GO_ROUTER_PING);
    case "cpe-wifi":
      return goFlagEnabled(process.env.GO_CPE_WIFI);
    case "cpe-reboot":
      return goFlagEnabled(process.env.GO_CPE_REBOOT);
    case "onu-map":
      return goFlagEnabled(process.env.GO_ONU_MAP);
    case "olt-match-changes":
      return goFlagEnabled(process.env.GO_OLT_MATCH_CHANGES);
    case "cpe-tasks":
      return goFlagEnabled(process.env.GO_CPE_TASKS);
    case "olt-crud":
      return goFlagEnabled(process.env.GO_OLT_CRUD);
    case "ont-web-settings":
      return goFlagEnabled(process.env.GO_ONT_WEB_SETTINGS);
    case "cpe-secrets":
      return goFlagEnabled(process.env.GO_CPE_SECRETS);
    case "router-source-ip":
      return goFlagEnabled(process.env.GO_ROUTER_SOURCE_IP);
    case "routers-crud":
      return goFlagEnabled(process.env.GO_ROUTERS_CRUD);
    case "router-bootstrap":
      return goFlagEnabled(process.env.GO_ROUTER_BOOTSTRAP);
    case "anomalies-read":
      return goFlagEnabled(process.env.GO_ANOMALIES_READ);
    case "diagnostics-compare":
      return goFlagEnabled(process.env.GO_DIAGNOSTICS_COMPARE);
    case "anomalies-detect":
      return goFlagEnabled(process.env.GO_ANOMALIES_DETECT);
    case "customer-incidents":
      return goFlagEnabled(process.env.GO_CUSTOMER_INCIDENTS);
    case "anomalies-write":
      return goFlagEnabled(process.env.GO_ANOMALIES_WRITE);
    case "alerts-read":
      return goFlagEnabled(process.env.GO_ALERTS_READ);
    case "alerts-ticket":
      return goFlagEnabled(process.env.GO_ALERTS_TICKET);
    case "alerts-handle":
      return goFlagEnabled(process.env.GO_ALERTS_HANDLE);
    case "alerts-notify":
      return goFlagEnabled(process.env.GO_ALERTS_NOTIFY);
    case "billing-read":
      return goFlagEnabled(process.env.GO_BILLING_READ);
    case "billing-runsnet-read":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_READ);
    case "billing-invoice-wa":
      return goFlagEnabled(process.env.GO_BILLING_INVOICE_WA);
    case "billing-runsnet-settings":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_SETTINGS);
    case "billing-mismatch-read":
      return goFlagEnabled(process.env.GO_BILLING_MISMATCH_READ);
    case "billing-runsnet-live":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_LIVE);
    case "billing-mismatch-write":
      return goFlagEnabled(process.env.GO_BILLING_MISMATCH_WRITE);
    case "billing-sync":
      return goFlagEnabled(process.env.GO_BILLING_SYNC);
    case "billing-runsnet-settings-write":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_SETTINGS_WRITE);
    case "billing-test":
      return goFlagEnabled(process.env.GO_BILLING_TEST);
    case "billing-runsnet-settings-test":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_SETTINGS_TEST);
    case "billing-runsnet-sync":
      return goFlagEnabled(process.env.GO_BILLING_RUNSNET_SYNC);
    case "payment-methods-read":
      return goFlagEnabled(process.env.GO_PAYMENT_METHODS_READ);
    case "payment-methods-write":
      return goFlagEnabled(process.env.GO_PAYMENT_METHODS_WRITE);
    case "kasir-customers-put":
      return goFlagEnabled(process.env.GO_KASIR_CUSTOMERS_PUT);
    case "kasir-sync":
      return goFlagEnabled(process.env.GO_KASIR_SYNC);
    case "bot-payment-proof":
      return goFlagEnabled(process.env.GO_BOT_PAYMENT_PROOF);
    case "bot-read-billing":
      return goFlagEnabled(process.env.GO_BOT_READ_BILLING);
    case "bot-read-admin":
      return goFlagEnabled(process.env.GO_BOT_READ_ADMIN);
    case "bot-read-queue":
      return goFlagEnabled(process.env.GO_BOT_READ_QUEUE);
    case "bot-read-reminder":
      return goFlagEnabled(process.env.GO_BOT_READ_REMINDER);
    case "bot-read-settings":
      return goFlagEnabled(process.env.GO_BOT_READ_SETTINGS);
    case "bot-invoice-image":
      return goFlagEnabled(process.env.GO_BOT_INVOICE_IMAGE);
    case "bot-write-sessions":
      return goFlagEnabled(process.env.GO_BOT_WRITE_SESSIONS);
    case "bot-write-phones":
      return goFlagEnabled(process.env.GO_BOT_WRITE_PHONES);
    case "bot-write-settings":
      return goFlagEnabled(process.env.GO_BOT_WRITE_SETTINGS);
    case "bot-write-query":
      return goFlagEnabled(process.env.GO_BOT_WRITE_QUERY);
    case "bot-write-notices":
      return goFlagEnabled(process.env.GO_BOT_WRITE_NOTICES);
    case "bot-write-outbox":
      return goFlagEnabled(process.env.GO_BOT_WRITE_OUTBOX);
    case "whatsapp-read":
      return goFlagEnabled(process.env.GO_WHATSAPP_READ);
    case "whatsapp-recipients":
      return goFlagEnabled(process.env.GO_WHATSAPP_RECIPIENTS);
    case "v1-wa-read":
      return goFlagEnabled(process.env.GO_V1_WA_READ);
    case "v1-wa-send":
      return goFlagEnabled(process.env.GO_V1_WA_SEND);
    case "whatsapp-send":
      return goFlagEnabled(process.env.GO_WHATSAPP_SEND);
    case "whatsapp-retry":
      return goFlagEnabled(process.env.GO_WHATSAPP_RETRY);
    case "bot-inbound":
      return goFlagEnabled(process.env.GO_BOT_INBOUND);
    case "onboarding-read":
      return goFlagEnabled(process.env.GO_ONBOARDING_READ);
    case "onboarding-write":
      return goFlagEnabled(process.env.GO_ONBOARDING_WRITE);
    case "onboarding-mikrotik":
      return goFlagEnabled(process.env.GO_ONBOARDING_MIKROTIK);
    case "settings-read":
      return goFlagEnabled(process.env.GO_SETTINGS_READ);
    case "realtime-ticket":
      return goFlagEnabled(process.env.GO_REALTIME_TICKET);
    case "api-keys-read":
      return goFlagEnabled(process.env.GO_API_KEYS_READ);
    case "settings-write":
      return goFlagEnabled(process.env.GO_SETTINGS_WRITE);
    case "api-keys-write":
      return goFlagEnabled(process.env.GO_API_KEYS_WRITE);
    case "migrations-status":
      return goFlagEnabled(process.env.GO_MIGRATIONS_STATUS);
    case "migrations-read":
      return goFlagEnabled(process.env.GO_MIGRATIONS_READ);
    case "migrations-version-read":
      return goFlagEnabled(process.env.GO_MIGRATIONS_VERSION_READ);
    case "migrations-verify":
      return goFlagEnabled(process.env.GO_MIGRATIONS_VERIFY);
    case "migrations-version-apply":
      return goFlagEnabled(process.env.GO_MIGRATIONS_VERSION_APPLY);
    case "migrations-run":
      return goFlagEnabled(process.env.GO_MIGRATIONS_RUN);
    case "transfer-read":
      return goFlagEnabled(process.env.GO_TRANSFER_READ);
    case "transfer-run":
      return goFlagEnabled(process.env.GO_TRANSFER_RUN);
    case "sheets-agent":
      return goFlagEnabled(process.env.GO_SHEETS_AGENT);
    case "deploy-read-public":
      return goFlagEnabled(process.env.GO_DEPLOY_READ_PUBLIC);
    case "deploy-read-session":
      return goFlagEnabled(process.env.GO_DEPLOY_READ_SESSION);
    case "deploy-read-manage":
      return goFlagEnabled(process.env.GO_DEPLOY_READ_MANAGE);
    case "deploy-monitor":
      return goFlagEnabled(process.env.GO_DEPLOY_MONITOR);
    case "deploy-access-info":
      return goFlagEnabled(process.env.GO_DEPLOY_ACCESS_INFO);
    case "deploy-write-session":
      return goFlagEnabled(process.env.GO_DEPLOY_WRITE_SESSION);
    case "deploy-markers-write":
      return goFlagEnabled(process.env.GO_DEPLOY_MARKERS_WRITE);
    case "deploy-config-write":
      return goFlagEnabled(process.env.GO_DEPLOY_CONFIG_WRITE);
    case "deploy-history-write":
      return goFlagEnabled(process.env.GO_DEPLOY_HISTORY_WRITE);
    case "deploy-ssh-credentials-write":
      return goFlagEnabled(process.env.GO_DEPLOY_SSH_CREDENTIALS_WRITE);
    case "deploy-ssh-probe":
      return goFlagEnabled(process.env.GO_DEPLOY_SSH_PROBE);
    case "deploy-ssh-exec":
      return goFlagEnabled(process.env.GO_DEPLOY_SSH_EXEC);
    case "deploy-rollback":
      return goFlagEnabled(process.env.GO_DEPLOY_ROLLBACK);
    case "deploy-execute":
      return goFlagEnabled(process.env.GO_DEPLOY_EXECUTE);
    case "health":
      return goFlagEnabled(process.env.GO_HEALTH);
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
    group === "onu-unbind" ||
    group === "cpe-test" ||
    group === "router-discover" ||
    group === "router-test" ||
    group === "router-ping" ||
    group === "cpe-wifi" ||
    group === "cpe-reboot" ||
    group === "onu-map" ||
    group === "olt-match-changes" ||
    group === "cpe-tasks" ||
    group === "olt-crud" ||
    group === "ont-web-settings" ||
    group === "cpe-secrets" ||
    group === "router-source-ip" ||
    group === "routers-crud" ||
    group === "router-bootstrap"
  ) {
    // Batch 16+17+18: segmen {id} perangkat/CPE diredaksi
    // (PII); literal resources/discover/test/critical-
    // optics/stale/config/tasks/discover-port tetap
    // informatif, query tidak pernah dilog.
    logPath = path
      .replace(
        /^\/api\/routers\/(?!resources(?:\/|$)|discover(?:\/|$)|test(?:\/|$)|source-ip(?:\/|$)|bootstrap(?:\/|$))[^/]+/,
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
        /^\/api\/cpe\/(?!config(?:\/|$)|tasks(?:\/|$)|test(?:\/|$))[^/]+/,
        "/api/cpe/{id}",
      );
  } else if (
    group === "anomalies-read" ||
    group === "anomalies-write" ||
    group === "anomalies-detect" ||
    group === "customer-incidents" ||
    group === "diagnostics-compare"
  ) {
    // Batch 22: segmen {id} anomali diredaksi; literal
    // detect/customer-incidents/diagnostics tetap.
    logPath = path.replace(
      /^\/api\/anomalies\/(?!detect(?:\/|$)|customer-incidents(?:\/|$)|diagnostics(?:\/|$))[^/]+/,
      "/api/anomalies/{id}",
    );
  } else if (
    group === "alerts-read" ||
    group === "alerts-ticket" ||
    group === "alerts-handle" ||
    group === "alerts-notify"
  ) {
    // Batch 23: segmen {id} alert diredaksi; literal
    // whatsapp/resend tetap informatif.
    logPath = path.replace(
      /^\/api\/alerts\/(?!whatsapp\/resend(?:\/|$))[^/]+/,
      "/api/alerts/{id}",
    );
  } else if (group === "payment-methods-write") {
    // Batch 26: segmen {id} metode bayar diredaksi.
    logPath = path.replace(
      /^\/api\/payment-methods\/[^/]+/,
      "/api/payment-methods/{id}",
    );
  } else if (
    group === "bot-read-reminder" ||
    group === "bot-invoice-image"
  ) {
    // Batch 28: segmen {code} pelanggan/invoice
    // diredaksi; query tidak pernah dilog.
    logPath = path
      .replace(
        /^\/api\/bot\/customers\/[^/]+/,
        "/api/bot/customers/{code}",
      )
      .replace(
        /^\/api\/bot\/invoices\/(?!notices(?:\/|$))[^/]+/,
        "/api/bot/invoices/{code}",
      );
  } else if (
    group === "whatsapp-recipients" ||
    group === "v1-wa-read"
  ) {
    // Batch 30: segmen {id} recipients/inbox/messages
    // diredaksi; literal logs/retry/inbox/messages
    // tetap informatif, query tidak pernah dilog.
    logPath = path
      .replace(
        /^\/api\/whatsapp\/recipients\/[^/]+/,
        "/api/whatsapp/recipients/{id}",
      )
      .replace(
        /^\/api\/v1\/wa\/inbox\/[^/]+\/media/,
        "/api/v1/wa/inbox/{id}/media",
      )
      .replace(
        /^\/api\/v1\/wa\/messages\/[^/]+/,
        "/api/v1/wa/messages/{id}",
      );
  } else if (group === "api-keys-write") {
    // Batch 33: segmen {id} api-key diredaksi log.
    logPath = path.replace(
      /^\/api\/api-keys\/[^/]+/,
      "/api/api-keys/{id}",
    );
  } else if (
    group === "billing-mismatch-read" ||
    group === "billing-mismatch-write"
  ) {
    // Batch 24+25: segmen {key} mismatch bisa mengkode
    // pelanggan/invoice; diredaksi, query tidak dilog.
    logPath = path.replace(
      /^\/api\/billing\/mismatches\/[^/]+/,
      "/api/billing/mismatches/{key}",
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
  // Batch 23 handle: endpoint tanpa-body di grup campuran
  // (create berbody satu flag) membuang body persis legacy
  // tanpa cap, pola GO_BODY_DISCARD_GROUPS per-endpoint.
  // Batch 37 discardBodyCap (execute/dry-run, P2-3
  // Galang): body tetap dibuang, tetapi dibaca
  // ber-cap grup dulu (413 lewat cap, 502 galat
  // baca) supaya unggahan tidak ditahan tanpa batas
  // di lapisan Next.
  opts?: { discardBody?: boolean; discardBodyCap?: boolean; forwardHost?: boolean; forwardDeployHost?: boolean; forwardMonitorToken?: boolean },
): Promise<Response> {
  if (!env.BACKEND_INTERNAL_URL) {
    return backendUnreachable(group, path, "konfigurasi");
  }
  // Body untuk POST/PATCH/PUT; DELETE hanya grup opt-in
  // (infrastructure membaca {id}); GET body selalu dibuang
  // (fetch GET berbody melempar).
  let body: Uint8Array<ArrayBuffer> | undefined;
  if (
    (!opts?.discardBody || opts?.discardBodyCap) &&
    !GO_BODY_DISCARD_GROUPS.has(group) &&
    (request.method === "POST" ||
      request.method === "PATCH" ||
      request.method === "PUT" ||
      (request.method === "DELETE" && GO_DELETE_BODY_GROUPS.has(group)))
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
    if (!opts?.discardBodyCap && read.byteLength > 0) body = read;
  }
  const requestHeaders = filterGoRequestHeaders(request.headers);
  if (opts?.forwardDeployHost) {
    // Batch 36 gerbang loopback kelas A: legacy
    // membaca x-forwarded-host lebih dulu baru
    // host. Keduanya diteruskan lewat header yang
    // SELALU ditimpa/dihapus proxy ini (nilai
    // klien x-go-* tidak pernah lolos apa adanya);
    // pemanggil langsung port backend tetap bisa
    // memalsukan (Q3, bukti port terbatas wajib).
    delete requestHeaders["x-go-forwarded-host"];
    delete requestHeaders["x-go-original-host"];
    const forwarded = request.headers.get("x-forwarded-host");
    if (forwarded) requestHeaders["x-go-forwarded-host"] = forwarded;
    const host = request.headers.get("host");
    if (host) requestHeaders["x-go-original-host"] = host;
  }
  if (opts?.forwardMonitorToken) {
    // Batch 36 monitor-token: diteruskan sadar
    // hanya grup deploy-monitor, selalu ditimpa
    // dari header asli (absen = dihapus). Token
    // tidak pernah masuk log proxy (path konstanta).
    delete requestHeaders["x-monitor-token"];
    const monitor = request.headers.get("x-monitor-token");
    if (monitor) requestHeaders["x-monitor-token"] = monitor;
  }
  if (opts?.forwardHost) {
    // Batch 33 mode: fetch menimpa header Host ke alamat
    // backend internal, jadi host asli browser diteruskan
    // lewat header yang SELALU ditimpa proxy ini (nilai
    // dari klien tidak pernah lolos apa adanya).
    const host = request.headers.get("host");
    if (host) requestHeaders["x-go-original-host"] = host;
  }
  let res: Response;
  try {
    res = await fetch(buildGoUrl(env.BACKEND_INTERNAL_URL, path, request.url), {
      method: request.method,
      headers: requestHeaders,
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

// Proxy streaming NDJSON khusus billing-runsnet-sync:
// proxyGo mem-buffer respons utuh, baris tahap sync
// tidak akan mengalir. Di sini body Go diteruskan apa
// adanya tanpa buffering; 502 eksplisit hanya sebelum
// header/byte pertama (fetch gagal/redirect/konfigurasi),
// tanpa fallback ke legacy dan tanpa retry (sync dobel).
// Putus di tengah stream = stream terpotong persis
// legacy; sync Go tetap diteruskan + tercatat, hasil
// akhir dibaca dari Riwayat Sinkron. Body permintaan
// dibuang persis legacy (grup discard).
export async function proxyGoStream(
  request: Request,
  group: GoGroup,
  path: string,
): Promise<Response> {
  if (!env.BACKEND_INTERNAL_URL) {
    return backendUnreachable(group, path, "konfigurasi");
  }
  let res: Response;
  try {
    res = await fetch(buildGoUrl(env.BACKEND_INTERNAL_URL, path, request.url), {
      method: request.method,
      headers: filterGoRequestHeaders(request.headers),
      cache: "no-store",
      redirect: "manual",
      signal: AbortSignal.timeout(GO_PROXY_TIMEOUTS_MS[group]),
    });
  } catch (err) {
    const kelas =
      err instanceof Error && err.name === "TimeoutError" ? "timeout" : "fetch";
    return backendUnreachable(group, path, kelas);
  }
  if (res.status >= 300 && res.status < 400) {
    return backendUnreachable(group, path, res.status);
  }
  const headers = filterGoResponseHeaders(res.headers);
  if (request.method === "HEAD" || res.status === 204 || res.status === 304) {
    return new Response(null, { status: res.status, headers });
  }
  return new Response(res.body, { status: res.status, headers });
}

// Proxy streaming SSE berbody Batch 35 sheets-agent:
// proxyGo mem-buffer respons utuh (trace/ping tidak
// mengalir) dan proxyGoStream membuang body. Varian
// ini meneruskan body ber-cap persis proxyGo lalu
// mengalirkan respons Go per frame tanpa buffering;
// 502 eksplisit hanya sebelum byte pertama (fetch
// gagal/redirect/konfigurasi/body), tanpa fallback
// ke legacy dan tanpa retry (tulisan sheet dobel).
// Putus di tengah stream = SSE terpotong tanpa
// event error; agent Go tetap menyelesaikan efek
// persis legacy (Q5). Status sah Go termasuk 400/
// 413/500 diteruskan apa adanya.
export async function proxyGoStreamWithBody(
  request: Request,
  group: GoGroup,
  path: string,
): Promise<Response> {
  if (!env.BACKEND_INTERNAL_URL) {
    return backendUnreachable(group, path, "konfigurasi");
  }
  let body: Uint8Array<ArrayBuffer> | undefined;
  if (
    request.method === "POST" ||
    request.method === "PATCH" ||
    request.method === "PUT"
  ) {
    const payloadTooLarge = () =>
      Response.json(goPayloadTooLargeBody(group), {
        status: 413,
        headers: { "Cache-Control": "private, no-store" },
      });
    if (
      contentLengthExceedsCap(
        request.headers.get("content-length"),
        GO_BODY_CAPS[group],
      )
    ) {
      return payloadTooLarge();
    }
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
      redirect: "manual",
      signal: AbortSignal.timeout(GO_PROXY_TIMEOUTS_MS[group]),
    });
  } catch (err) {
    const kelas =
      err instanceof Error && err.name === "TimeoutError" ? "timeout" : "fetch";
    return backendUnreachable(group, path, kelas);
  }
  if (res.status >= 300 && res.status < 400) {
    return backendUnreachable(group, path, res.status);
  }
  const headers = filterGoResponseHeaders(res.headers);
  if (request.method === "HEAD" || res.status === 204 || res.status === 304) {
    return new Response(null, { status: res.status, headers });
  }
  return new Response(res.body, { status: res.status, headers });
}
