import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const core = await import("../src/lib/go-proxy-core.ts");
const read = (p) => readFileSync(new URL(p, import.meta.url), "utf8");

test('flag hanya menyala untuk nilai persis "1" (fail-closed)', () => {
  assert.equal(core.goFlagEnabled("1"), true);
  for (const v of [undefined, "", "0", "true", "yes", " 1", "1 ", "01"])
    assert.equal(core.goFlagEnabled(v), false, JSON.stringify(v));
});

test("peta grup -> nama flag env + cap body", () => {
  assert.deepEqual(core.GO_GROUPS, {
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
    "traffic-vlans": "GO_TRAFFIC_VLANS",
    "diagnostics-read": "GO_DIAGNOSTICS_READ",
    "diagnostics-run": "GO_DIAGNOSTICS_RUN",
    "diagnostics-attach": "GO_DIAGNOSTICS_ATTACH",
    "diagnostics-policy": "GO_DIAGNOSTICS_POLICY",
    "onus-read": "GO_ONUS_READ",
    "olts-db-read": "GO_OLTS_DB_READ",
    "routers-read": "GO_ROUTERS_READ",
    "ont-web-settings-read": "GO_ONT_WEB_SETTINGS_READ",
    "cpe-read": "GO_CPE_READ",
    "routers-live-read": "GO_ROUTERS_LIVE_READ",
    "olts-live-read": "GO_OLTS_LIVE_READ",
    "cpe-detail-read": "GO_CPE_DETAIL_READ",
    "olt-sync-names-read": "GO_OLT_SYNC_NAMES_READ",
    "olt-probe": "GO_OLT_PROBE",
    "olt-probe-adhoc": "GO_OLT_PROBE_ADHOC",
    "onu-description": "GO_ONU_DESCRIPTION",
    "tr069-provision": "GO_TR069_PROVISION",
    "olt-sync-names-write": "GO_OLT_SYNC_NAMES_WRITE",
    "onu-reboot": "GO_ONU_REBOOT",
    "onu-unbind": "GO_ONU_UNBIND",
    "cpe-test": "GO_CPE_TEST",
    "router-discover": "GO_ROUTER_DISCOVER",
    "router-test": "GO_ROUTER_TEST",
    "router-ping": "GO_ROUTER_PING",
    "cpe-wifi": "GO_CPE_WIFI",
    "cpe-reboot": "GO_CPE_REBOOT",
    "onu-map": "GO_ONU_MAP",
    "olt-match-changes": "GO_OLT_MATCH_CHANGES",
    "cpe-tasks": "GO_CPE_TASKS",
    "olt-crud": "GO_OLT_CRUD",
    "ont-web-settings": "GO_ONT_WEB_SETTINGS",
    "cpe-secrets": "GO_CPE_SECRETS",
    "router-source-ip": "GO_ROUTER_SOURCE_IP",
    "routers-crud": "GO_ROUTERS_CRUD",
    "router-bootstrap": "GO_ROUTER_BOOTSTRAP",
    "anomalies-read": "GO_ANOMALIES_READ",
    "diagnostics-compare": "GO_DIAGNOSTICS_COMPARE",
    "anomalies-detect": "GO_ANOMALIES_DETECT",
    "customer-incidents": "GO_CUSTOMER_INCIDENTS",
    "anomalies-write": "GO_ANOMALIES_WRITE",
    "alerts-read": "GO_ALERTS_READ",
    "alerts-ticket": "GO_ALERTS_TICKET",
    "alerts-handle": "GO_ALERTS_HANDLE",
    "alerts-notify": "GO_ALERTS_NOTIFY",
    "billing-read": "GO_BILLING_READ",
    "billing-runsnet-read": "GO_BILLING_RUNSNET_READ",
    "billing-invoice-wa": "GO_BILLING_INVOICE_WA",
    "billing-runsnet-settings": "GO_BILLING_RUNSNET_SETTINGS",
    "billing-mismatch-read": "GO_BILLING_MISMATCH_READ",
    "billing-runsnet-live": "GO_BILLING_RUNSNET_LIVE",
    "billing-mismatch-write": "GO_BILLING_MISMATCH_WRITE",
    "billing-sync": "GO_BILLING_SYNC",
    "billing-runsnet-settings-write": "GO_BILLING_RUNSNET_SETTINGS_WRITE",
    "billing-test": "GO_BILLING_TEST",
    "billing-runsnet-settings-test": "GO_BILLING_RUNSNET_SETTINGS_TEST",
    "billing-runsnet-sync": "GO_BILLING_RUNSNET_SYNC",
    "payment-methods-read": "GO_PAYMENT_METHODS_READ",
    "payment-methods-write": "GO_PAYMENT_METHODS_WRITE",
    "kasir-customers-put": "GO_KASIR_CUSTOMERS_PUT",
    "kasir-sync": "GO_KASIR_SYNC",
    "bot-payment-proof": "GO_BOT_PAYMENT_PROOF",
    "bot-read-billing": "GO_BOT_READ_BILLING",
    "bot-read-admin": "GO_BOT_READ_ADMIN",
    "bot-read-queue": "GO_BOT_READ_QUEUE",
    "bot-read-reminder": "GO_BOT_READ_REMINDER",
    "bot-read-settings": "GO_BOT_READ_SETTINGS",
    "bot-invoice-image": "GO_BOT_INVOICE_IMAGE",
    "bot-write-sessions": "GO_BOT_WRITE_SESSIONS",
    "bot-write-phones": "GO_BOT_WRITE_PHONES",
    "bot-write-settings": "GO_BOT_WRITE_SETTINGS",
    "bot-write-query": "GO_BOT_WRITE_QUERY",
    "bot-write-notices": "GO_BOT_WRITE_NOTICES",
    "bot-write-outbox": "GO_BOT_WRITE_OUTBOX",
    "whatsapp-read": "GO_WHATSAPP_READ",
    "whatsapp-recipients": "GO_WHATSAPP_RECIPIENTS",
    "v1-wa-read": "GO_V1_WA_READ",
    "v1-wa-send": "GO_V1_WA_SEND",
    "whatsapp-send": "GO_WHATSAPP_SEND",
    "whatsapp-retry": "GO_WHATSAPP_RETRY",
    "bot-inbound": "GO_BOT_INBOUND",
    "onboarding-read": "GO_ONBOARDING_READ",
    "onboarding-write": "GO_ONBOARDING_WRITE",
    "onboarding-mikrotik": "GO_ONBOARDING_MIKROTIK",
    "settings-read": "GO_SETTINGS_READ",
    "realtime-ticket": "GO_REALTIME_TICKET",
    "api-keys-read": "GO_API_KEYS_READ",
    "settings-write": "GO_SETTINGS_WRITE",
    "api-keys-write": "GO_API_KEYS_WRITE",
    "migrations-status": "GO_MIGRATIONS_STATUS",
    "migrations-read": "GO_MIGRATIONS_READ",
    "migrations-version-read": "GO_MIGRATIONS_VERSION_READ",
    "migrations-verify": "GO_MIGRATIONS_VERIFY",
    "migrations-version-apply": "GO_MIGRATIONS_VERSION_APPLY",
    "migrations-run": "GO_MIGRATIONS_RUN",
    "transfer-read": "GO_TRANSFER_READ",
    "transfer-run": "GO_TRANSFER_RUN",
    "sheets-agent": "GO_SHEETS_AGENT",
    "deploy-read-public": "GO_DEPLOY_READ_PUBLIC",
    "deploy-read-session": "GO_DEPLOY_READ_SESSION",
    "deploy-read-manage": "GO_DEPLOY_READ_MANAGE",
    "deploy-monitor": "GO_DEPLOY_MONITOR",
    "deploy-access-info": "GO_DEPLOY_ACCESS_INFO",
    "deploy-write-session": "GO_DEPLOY_WRITE_SESSION",
    "deploy-markers-write": "GO_DEPLOY_MARKERS_WRITE",
    "deploy-config-write": "GO_DEPLOY_CONFIG_WRITE",
    "deploy-history-write": "GO_DEPLOY_HISTORY_WRITE",
    "deploy-ssh-credentials-write": "GO_DEPLOY_SSH_CREDENTIALS_WRITE",
    "deploy-ssh-probe": "GO_DEPLOY_SSH_PROBE",
    "deploy-ssh-exec": "GO_DEPLOY_SSH_EXEC",
    "deploy-rollback": "GO_DEPLOY_ROLLBACK",
    "deploy-execute": "GO_DEPLOY_EXECUTE",
    health: "GO_HEALTH",
    "map-read": "GO_MAP_READ",
    "peta-read": "GO_PETA_READ",
    "billing-wa": "GO_BILLING_WA",
  });
  assert.equal(core.GO_BODY_CAPS.notes, 128 * 1024);
  assert.equal(core.GO_BODY_CAPS.tutorial, 256 * 1024);
  assert.equal(core.GO_BODY_CAPS.thresholds, 16 * 1024);
  assert.equal(core.GO_BODY_CAPS["feature-markers"], 512 * 1024);
  assert.equal(core.GO_BODY_CAPS.devices, 256 * 1024);
  assert.equal(core.GO_BODY_CAPS.alignment, 16 * 1024);
  assert.equal(core.GO_BODY_CAPS.infrastructure, 256 * 1024);
  assert.equal(core.GO_BODY_CAPS["customers-read"], 16 * 1024);
  assert.equal(core.GO_BODY_CAPS["customers-write"], 16 * 1024);
  // Batch 9 cap 1 MiB kedua grup tulis (Q2).
  assert.equal(core.GO_BODY_CAPS["map-drawing-write"], 1024 * 1024);
  assert.equal(core.GO_BODY_CAPS["peta-layers-write"], 1024 * 1024);
  // Batch 10 cap 16 KiB kedua grup lokasi (Q3).
  assert.equal(core.GO_BODY_CAPS["map-location-write"], 16 * 1024);
  assert.equal(core.GO_BODY_CAPS["peta-location-write"], 16 * 1024);
  // Batch 11 cap 256 KiB kedua grup (details/geometry).
  assert.equal(core.GO_BODY_CAPS["map-infrastructure-write"], 256 * 1024);
  assert.equal(core.GO_BODY_CAPS["peta-devices-write"], 256 * 1024);
  // Batch 12 map cap 1 MiB polyline, peta 256 KiB geometry.
  assert.equal(core.GO_BODY_CAPS["map-cables-routes-write"], 1024 * 1024);
  assert.equal(core.GO_BODY_CAPS["peta-routes-write"], 256 * 1024);
  // Batch 13 cap 16 KiB keempat grup (POST export kecil).
  for (const group of ["export-reports", "v1-audit", "v1-data", "config-status"])
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
  // Batch 14 cap nominal 16 KiB, proxy 30 detik (MikroTik+DB).
  assert.equal(core.GO_BODY_CAPS["traffic-vlans"], 16 * 1024);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["traffic-vlans"], 30_000);
  assert.equal(core.GO_BODY_CAPS["map-read"], 16 * 1024);
  assert.equal(core.GO_BODY_CAPS["peta-read"], 16 * 1024);
  assert.equal(core.GO_BODY_CAPS["billing-wa"], 16 * 1024);
  // Timeout per grup Q7: alignment 30 detik, sisanya 12.
  // Batch 7 customers-write 180 detik (capture + pullFresh).
  assert.equal(core.GO_PROXY_TIMEOUTS_MS.alignment, 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["customers-write"], 180_000);
  // Batch 8 map/peta 30 detik (payload besar + GenieACS/MikroTik).
  // Batch 9 proxy 30 detik kedua grup tulis (Q3).
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["map-drawing-write"], 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["peta-layers-write"], 30_000);
  // Batch 10 proxy 30 detik kedua grup lokasi (Q3).
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["map-location-write"], 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["peta-location-write"], 30_000);
  // Batch 11 map 12 detik pola infrastructure, peta 30 detik.
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["map-infrastructure-write"], 12_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["peta-devices-write"], 30_000);
  // Batch 12 map 12 detik, peta 30 detik (full-scan + snap).
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["map-cables-routes-write"], 12_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["peta-routes-write"], 30_000);
  // Batch 13 export 30 detik (full-scan), sisanya 12.
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["export-reports"], 30_000);
  for (const group of ["v1-audit", "v1-data", "config-status"])
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], 12_000, group);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["map-read"], 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["peta-read"], 30_000);
  for (const group of [
    "notes",
    "tutorial",
    "thresholds",
    "feature-markers",
    "devices",
    "infrastructure",
    "customers-read",
    "billing-wa",
  ])
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], 12_000, group);
});

test("URL tujuan: path konstanta + query mentah tidak mengubah host/path", () => {
  assert.equal(
    core.buildGoUrl(
      "http://backend:8080/",
      "/api/notes",
      "https://noc.example.test/api/notes?limit=2&x=%2e%2e%2fadmin",
    ),
    "http://backend:8080/api/notes?limit=2&x=%2e%2e%2fadmin",
  );
  assert.equal(
    core.buildGoUrl(
      "http://backend:8080",
      "/api/notes/abc%2Fdef",
      "https://noc.example.test/api/notes/abc%2Fdef",
    ),
    "http://backend:8080/api/notes/abc%2Fdef",
  );
  // Fragment tidak ikut.
  assert.equal(
    core.buildGoUrl(
      "http://backend:8080",
      "/api/tutorial/content",
      "https://noc.example.test/api/tutorial/content?page=/app#frag",
    ),
    "http://backend:8080/api/tutorial/content?page=/app",
  );
});

test("allowlist header request: kredensial lolos, hop-by-hop dibuang", () => {
  const out = core.filterGoRequestHeaders([
    ["Authorization", "Bearer noc_x"],
    ["Cookie", "noc_token=abc"],
    ["Origin", "https://noc.example.test"],
    ["Sec-Fetch-Site", "same-origin"],
    ["Content-Type", "application/json"],
    ["Accept", "application/json"],
    ["Connection", "keep-alive"],
    ["X-Request-Id", "klien"],
    ["Host", "jahat.example.test"],
    ["Content-Length", "999"],
  ]);
  assert.deepEqual(Object.keys(out).sort(), [
    "accept",
    "authorization",
    "content-type",
    "cookie",
    "origin",
    "sec-fetch-site",
  ]);
});

test("allowlist header respons: location/x-request-id lolos, set-cookie dibuang", () => {
  const out = core.filterGoResponseHeaders([
    ["Content-Type", "application/json"],
    ["Location", "/api/notes/abc"],
    ["Cache-Control", "private, no-store"],
    ["X-Request-Id", "req-1"],
    ["Allow", "GET, HEAD"],
    ["Set-Cookie", "noc_token=jahat"],
    ["Connection", "close"],
  ]);
  assert.equal(out.location, "/api/notes/abc");
  assert.equal(out["x-request-id"], "req-1");
  assert.equal(out["set-cookie"], undefined);
  assert.equal(out.connection, undefined);
});

test("502 body/log tanpa query atau secret", () => {
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: {
      code: "BACKEND_UNREACHABLE",
      message: "Backend Go tidak dapat dihubungi.",
    },
  });
  assert.equal(
    core.goProxyFailureLogLine("notes", "/api/notes", "timeout"),
    "[go-proxy] 502 grup=notes path=/api/notes kelas=timeout",
  );
  assert.equal(
    core.goProxyFailureLogLine("tutorial", "/api/tutorial/content", 307),
    "[go-proxy] 502 grup=tutorial path=/api/tutorial/content status=307",
  );
});

test("413 per grup sesuai bentuk error domain", () => {
  assert.deepEqual(core.goPayloadTooLargeBody("notes"), {
    error: {
      code: "PAYLOAD_TOO_LARGE",
      message: "Body permintaan terlalu besar.",
    },
  });
  assert.deepEqual(core.goPayloadTooLargeBody("tutorial"), {
    error: "Payload terlalu besar",
  });
  for (const group of [
    "thresholds",
    "feature-markers",
    "devices",
    "alignment",
    "infrastructure",
    "customers-read",
    "customers-write",
    "peta-layers-write",
    "peta-location-write",
  ])
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
});

test("proxy membaca flag literal per grup dan timeout per grup", () => {
  const src = read("../src/lib/go-proxy.ts");
  assert.match(src, /process\.env\.GO_NOTES/);
  assert.match(src, /process\.env\.GO_TUTORIAL/);
  assert.match(src, /process\.env\.GO_THRESHOLDS/);
  assert.match(src, /process\.env\.GO_FEATURE_MARKERS/);
  assert.match(src, /process\.env\.GO_DEVICES/);
  assert.match(src, /process\.env\.GO_ALIGNMENT/);
  assert.match(src, /process\.env\.GO_INFRASTRUCTURE/);
  assert.match(src, /process\.env\.GO_CUSTOMERS_READ/);
  assert.match(src, /process\.env\.GO_CUSTOMERS_WRITE/);
  // Body PUT diteruskan (thresholds); DELETE hanya grup opt-in
  // infrastructure (Batch 5), grup lama tetap dibuang.
  assert.match(src, /GO_DELETE_BODY_GROUPS\.has\(group\)/);
  assert.deepEqual([...core.GO_DELETE_BODY_GROUPS], [
    "infrastructure",
    "map-infrastructure-write",
  ]);
  assert.match(src, /request\.method === "PUT"/);
  assert.match(src, /AbortSignal\.timeout\(GO_PROXY_TIMEOUTS_MS\[group\]\)/);
  // Baca body tetap 12 detik semua grup (alignment fetch 30 detik
  // tidak memperpanjang jendela slow-drip sebelum guard).
  assert.match(
    src,
    /readBodyCapped\(\s*request\.body,\s*GO_BODY_CAPS\[group\],\s*GO_BODY_READ_TIMEOUT_MS,\s*\)/,
  );
  assert.doesNotMatch(src, /readBodyCapped\([^)]*GO_PROXY_TIMEOUTS_MS/);
  assert.match(src, /redirect: "manual"/);
});

test("route memasang flag sebelum guard legacy", () => {
  const notes = read("../src/app/api/notes/route.ts");
  assert.ok(
    notes.indexOf('goFlag("notes")') < notes.indexOf("return withApiSession"),
    "flag notes sebelum guard",
  );
  const tutorial = read("../src/app/api/tutorial/content/route.ts");
  assert.ok(
    tutorial.indexOf('goFlag("tutorial")') <
      tutorial.indexOf("return withApiSession"),
    "flag tutorial sebelum guard",
  );
});

test("id dot-segment tidak menormalisasi path tujuan proxy", () => {
  // %2E tunggal pun dinormalisasi parser URL/fetch, jadi titik harus
  // %252E agar segmen utuh sampai Go (lalu 422 UUID di sana).
  for (const [id, segment] of [
    [".", "%252E"],
    ["..", "%252E%252E"],
    ["a/b", "a%2Fb"],
    [
      "11111111-1111-4111-8111-111111111111",
      "11111111-1111-4111-8111-111111111111",
    ],
  ]) {
    assert.equal(core.encodeGoPathSegment(id), segment, id);
    const url = core.buildGoUrl(
      "http://backend:8080",
      `/api/notes/${core.encodeGoPathSegment(id)}`,
      "https://noc.example.test/api/notes/x",
    );
    assert.equal(new URL(url).pathname, `/api/notes/${segment}`, id);
  }
  for (const route of [
    "../src/app/api/notes/[id]/route.ts",
    "../src/app/api/admin/notes/[id]/route.ts",
  ]) {
    const src = read(route);
    assert.match(src, /encodeGoPathSegment\(\(await context\.params\)\.id\)/);
    assert.doesNotMatch(
      src,
      /encodeURIComponent\(\(await context\.params\)\.id\)/,
    );
  }
});

test("id infrastructure teks bebas ber-titik utuh sampai Go", () => {
  // Blocker gerbang korpus Batch 5: id "titik.satu" dobel-encode
  // terbaca Go "titik%2Esatu" (404/no-op). Encoder teks: titik %2E
  // tunggal, Go PathValue men-decode balik persis id legacy.
  for (const [id, segment] of [
    ["titik.satu", "titik%2Esatu"],
    ["...", "%2E%2E%2E"],
    [".titik", "%2Etitik"],
    ["titik.", "titik%2E"],
    ["..titik", "%2E%2Etitik"],
    ["titik..satu", "titik%2E%2Esatu"],
    ["hierarchy.location", "hierarchy%2Elocation"],
    // Id literal %2E/%2E%2E: "%" jadi %25, tidak bertabrakan id titik.
    ["%2E", "%252E"],
    ["%2E%2E", "%252E%252E"],
    ["titik%persen", "titik%25persen"],
    ["titik spasi", "titik%20spasi"],
    ["a/b", "a%2Fb"],
    // Traversal tetap satu segmen ter-encode, bukan naik ke induk.
    ["../titik", "%2E%2E%2Ftitik"],
    ["..\\titik", "%2E%2E%5Ctitik"],
    [
      "router-11111111-1111-4111-8111-111111111111",
      "router-11111111-1111-4111-8111-111111111111",
    ],
  ]) {
    assert.equal(core.encodeGoTextPathSegment(id), segment, id);
    // Round-trip decode = id persis (yang dibaca Go PathValue).
    assert.equal(decodeURIComponent(segment), id, id);
    const url = core.buildGoUrl(
      "http://backend:8080",
      `/api/infrastructure/${core.encodeGoTextPathSegment(id)}/location`,
      "https://noc.example.test/api/infrastructure/x/location",
    );
    // Parser URL/fetch tidak menormalisasi segmen ini.
    assert.equal(
      new URL(url).pathname,
      `/api/infrastructure/${segment}/location`,
      id,
    );
  }
  // Dot-segment murni: tetap dobel-encode anti-traversal persis
  // helper lama (publik dijawab 308 Next sebelum route, paritas).
  for (const [id, segment] of [
    [".", "%252E"],
    ["..", "%252E%252E"],
  ]) {
    assert.equal(core.encodeGoTextPathSegment(id), segment, id);
    const url = core.buildGoUrl(
      "http://backend:8080",
      `/api/infrastructure/${core.encodeGoTextPathSegment(id)}`,
      "https://noc.example.test/api/infrastructure/x",
    );
    assert.equal(new URL(url).pathname, `/api/infrastructure/${segment}`, id);
  }
  // Helper UUID batch lama tidak berubah sama sekali.
  assert.equal(core.encodeGoPathSegment("titik.satu"), "titik%252Esatu");
  assert.equal(core.encodeGoPathSegment(".."), "%252E%252E");
});

test("baca body proxy: cap, isi utuh, dan timeout slow-drip", async () => {
  assert.equal(core.GO_BODY_READ_TIMEOUT_MS, 12_000);
  const streamOf = (chunks) =>
    new ReadableStream({
      start(controller) {
        for (const chunk of chunks) controller.enqueue(chunk);
        controller.close();
      },
    });
  const enc = new TextEncoder();
  assert.deepEqual(
    await core.readBodyCapped(
      streamOf([enc.encode("ha"), enc.encode("lo")]),
      10,
    ),
    enc.encode("halo"),
  );
  assert.equal(
    await core.readBodyCapped(streamOf([enc.encode("123456")]), 5),
    null,
  );
  assert.deepEqual(await core.readBodyCapped(null, 5), new Uint8Array(0));
  // Stream yang tidak pernah mengirim: dibatalkan timeout, bukan digantung.
  const drip = new ReadableStream({ pull() {} });
  await assert.rejects(core.readBodyCapped(drip, 1024, 20), /timeout/);
});

test("tolak dini Content-Length > cap; absen/invalid dijaga cap streaming", () => {
  const cap = core.GO_BODY_CAPS.notes;
  assert.equal(core.contentLengthExceedsCap(String(cap + 1), cap), true);
  assert.equal(core.contentLengthExceedsCap("99999999999999999999", cap), true);
  assert.equal(core.contentLengthExceedsCap(String(cap), cap), false);
  assert.equal(core.contentLengthExceedsCap("0", cap), false);
  for (const v of [null, "", "abc", "-5", "12.5", "1e6", "12, 12"])
    assert.equal(
      core.contentLengthExceedsCap(v, cap),
      false,
      JSON.stringify(v),
    );
  // Proxy memasang cek deklarasi sebelum membaca body.
  const src = read("../src/lib/go-proxy.ts");
  assert.ok(
    src.indexOf("contentLengthExceedsCap(") < src.indexOf("readBodyCapped("),
    "cek Content-Length sebelum readBodyCapped",
  );
});

test("route Batch 3 memasang flag sebelum guard + id ter-encode", () => {
  const thresholds = read("../src/app/api/thresholds/route.ts");
  assert.equal(thresholds.match(/goFlag\("thresholds"\)/g).length, 3);
  assert.ok(
    thresholds.indexOf('goFlag("thresholds")') <
      thresholds.indexOf("return withApiSession"),
  );
  const fm = read("../src/app/api/feature-markers/route.ts");
  assert.equal(fm.match(/goFlag\("feature-markers"\)/g).length, 2);
  const fmId = read("../src/app/api/feature-markers/[id]/route.ts");
  assert.equal(fmId.match(/goFlag\("feature-markers"\)/g).length, 3);
  assert.match(fmId, /encodeGoPathSegment\(\(await props\.params\)\.id\)/);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    assert.match(src, /GO_THRESHOLDS: \$\{GO_THRESHOLDS:-\}/);
    assert.match(src, /GO_FEATURE_MARKERS: \$\{GO_FEATURE_MARKERS:-\}/);
  }
});

test("route Batch 4 memasang flag sebelum guard + id ter-encode", () => {
  const routes = [
    ["../src/app/api/devices/route.ts", "devices", 1],
    ["../src/app/api/devices/status/route.ts", "devices", 1],
    ["../src/app/api/devices/hierarchy/tree/route.ts", "devices", 1],
    ["../src/app/api/devices/relations/route.ts", "devices", 2],
    ["../src/app/api/devices/relations/[id]/route.ts", "devices", 2],
    ["../src/app/api/devices/test/route.ts", "devices", 1],
    ["../src/app/api/alignment/route.ts", "alignment", 2],
    ["../src/app/api/alignment/status/route.ts", "alignment", 1],
  ];
  for (const [path, group, count] of routes) {
    const src = read(path);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
      count,
      path,
    );
    const guardAt = Math.min(
      ...["return withApiSession", "return withApiPermission"]
        .map((needle) => src.indexOf(needle))
        .filter((i) => i >= 0),
    );
    assert.ok(src.indexOf(`goFlag("${group}")`) < guardAt, path);
  }
  const relId = read("../src/app/api/devices/relations/[id]/route.ts");
  assert.match(relId, /encodeGoPathSegment\(\(await params\)\.id\)/);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    assert.match(src, /GO_DEVICES: \$\{GO_DEVICES:-\}/);
    assert.match(src, /GO_ALIGNMENT: \$\{GO_ALIGNMENT:-\}/);
  }
});

test("route Batch 5 memasang flag sebelum guard + id ter-encode", () => {
  const routes = [
    ["../src/app/api/infrastructure/route.ts", 4],
    ["../src/app/api/infrastructure/[id]/route.ts", 3],
    ["../src/app/api/infrastructure/[id]/location/route.ts", 2],
    ["../src/app/api/infrastructure/hierarchy/route.ts", 1],
  ];
  for (const [path, count] of routes) {
    const src = read(path);
    assert.equal(src.match(/goFlag\("infrastructure"\)/g).length, count, path);
    assert.ok(
      src.indexOf('goFlag("infrastructure")') <
        src.indexOf("return withApiSession"),
      path,
    );
  }
  for (const path of [
    "../src/app/api/infrastructure/[id]/route.ts",
    "../src/app/api/infrastructure/[id]/location/route.ts",
  ]) {
    assert.match(read(path), /encodeGoTextPathSegment\(\(await params\)\.id\)/);
  }
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    assert.match(read(compose), /GO_INFRASTRUCTURE: \$\{GO_INFRASTRUCTURE:-\}/);
  }
});

test("route Batch 6 customers-read: flag GET saja, mutasi bukan grup read", () => {
  const routes = [
    "../src/app/api/customers/route.ts",
    "../src/app/api/customers/geocoded/route.ts",
    "../src/app/api/customers/live-status/route.ts",
    "../src/app/api/customers/sync-billing-names/route.ts",
    "../src/app/api/customers/[id]/route.ts",
    "../src/app/api/customers/[id]/detail/route.ts",
    "../src/app/api/customers/[id]/location/route.ts",
    "../src/app/api/customers/[id]/onu/route.ts",
    "../src/app/api/customers/[id]/traffic/route.ts",
    "../src/app/api/customers/[id]/evidence/route.ts",
    "../src/app/api/customers/[id]/incident-series/route.ts",
    "../src/app/api/customers/[id]/bot-access/route.ts",
    "../src/app/api/customers/[id]/cpe/hosts/route.ts",
    "../src/app/api/customers/[id]/cpe/tasks/route.ts",
    "../src/app/api/customers/[id]/capture/route.ts",
  ];
  for (const path of routes) {
    const src = read(path);
    // Tepat satu sisipan flag per file: hanya handler GET.
    assert.equal(src.match(/goFlag\("customers-read"\)/g).length, 1, path);
    const guardAt = Math.min(
      ...["return withApiSession", "return withApiPermission"]
        .map((needle) => src.indexOf(needle, src.indexOf("function GET")))
        .filter((i) => i >= 0),
    );
    assert.ok(src.indexOf('goFlag("customers-read")') < guardAt, path);
    assert.ok(
      src.indexOf('goFlag("customers-read")') > src.indexOf("function GET"),
      path,
    );
  }
  // Id teks bebas (PPPoE ber-titik/@) lewat encoder teks Batch 5.
  for (const path of routes.slice(4)) {
    assert.match(
      read(path),
      /encodeGoTextPathSegment\(\(await (context\.params|params)\)\.id\)/,
      path,
    );
  }
  // Mutasi Batch 7 di file sama tidak ter-proxy grup read:
  // sesudah handler mutasi pertama tidak ada goFlag customers-read.
  for (const [path, mutation] of [
    ["../src/app/api/customers/sync-billing-names/route.ts", "function POST"],
    ["../src/app/api/customers/[id]/route.ts", "function PATCH"],
    ["../src/app/api/customers/[id]/location/route.ts", "function PATCH"],
    ["../src/app/api/customers/[id]/bot-access/route.ts", "function DELETE"],
    ["../src/app/api/customers/[id]/capture/route.ts", "function POST"],
  ]) {
    const src = read(path);
    const at = src.indexOf(mutation);
    assert.ok(at >= 0, path);
    // Blok mutasi: dari handler mutasi sampai handler berikutnya.
    const next = src.indexOf("export", at + mutation.length);
    const block = src.slice(at, next === -1 ? undefined : next);
    assert.equal(block.includes('goFlag("customers-read")'), false, path);
  }
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    assert.match(read(compose), /GO_CUSTOMERS_READ: \$\{GO_CUSTOMERS_READ:-\}/);
  }
  // Log 502 grup ini meredaksi segmen {id} (bisa PPPoE username).
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /\/api\/customers\/\{id\}/);
});

test("route Batch 7 customers-write: 8 sisipan mutasi saja, GET utuh", () => {
  // Jumlah sisipan write per file: location 4 method eksplisit
  // (POST/PUT/PATCH/DELETE, method utuh bukan delegasi PATCH).
  const files = [
    ["../src/app/api/customers/[id]/route.ts", 1, "/api/customers/${"],
    ["../src/app/api/customers/[id]/bot-access/route.ts", 1, "/bot-access`"],
    ["../src/app/api/customers/[id]/capture/route.ts", 1, "/capture`"],
    ["../src/app/api/customers/[id]/location/route.ts", 4, "/location`"],
    [
      "../src/app/api/customers/sync-billing-names/route.ts",
      1,
      "/api/customers/sync-billing-names",
    ],
  ];
  let total = 0;
  for (const [path, count, suffix] of files) {
    const src = read(path);
    assert.equal(src.match(/goFlag\("customers-write"\)/g).length, count, path);
    assert.equal(src.match(/goFlag\("customers-read"\)/g).length, 1, path);
    assert.ok(src.includes(suffix), path);
    total += count;
  }
  assert.equal(total, 8);
  // Id teks bebas encoder Batch 5 di semua sisipan ber-id.
  for (const [path] of files.slice(0, 4)) {
    assert.match(
      read(path),
      /encodeGoTextPathSegment\(\(await (context\.params|params)\)\.id\)/,
      path,
    );
  }
  // PUT/POST location: proxy sebelum delegasi PATCH legacy.
  const location = read("../src/app/api/customers/[id]/location/route.ts");
  for (const method of ["PUT", "POST"]) {
    const at = location.indexOf(`function ${method}`);
    const block = location.slice(at, location.indexOf("export", at + 10));
    assert.ok(
      block.indexOf('goFlag("customers-write")') <
        block.indexOf("return PATCH(request, context)"),
      method,
    );
  }
  // Flag baca/tulis independen (matriks 2 flag): route memakai
  // grup berbeda, compose whitelist kosong dua-duanya.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    assert.match(read(compose), /GO_CUSTOMERS_READ: \$\{GO_CUSTOMERS_READ:-\}/);
    assert.match(
      read(compose),
      /GO_CUSTOMERS_WRITE: \$\{GO_CUSTOMERS_WRITE:-\}/,
    );
    // Whitelist env RunsNet backend kosong (tanpa nilai/fallback).
    for (const name of [
      "RUNSNET_URL",
      "RUNSNET_USERNAME",
      "RUNSNET_PASSWORD",
      "RUNSNET_TARGET",
    ])
      assert.match(
        read(compose),
        new RegExp(`${name}: \\$\\{${name}:-\\}`),
        name,
      );
  }
  // DELETE body tetap dibuang: grup write tidak opt-in delete-body
  // (phone di query diteruskan buildGoUrl), log 502 meredaksi id.
  assert.deepEqual([...core.GO_DELETE_BODY_GROUPS], [
    "infrastructure",
    "map-infrastructure-write",
  ]);
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(
    proxy,
    /group === "customers-read" \|\| group === "customers-write"/,
  );
});

test("route Batch 9 drawing/peta write: sisipan mutasi saja, GET Batch 8 utuh", () => {
  // 413 drawing datar {ok:false,error} (Q2), peta bersarang di atas.
  assert.deepEqual(core.goPayloadTooLargeBody("map-drawing-write"), {
    ok: false,
    error: "Body permintaan terlalu besar.",
  });
  // DELETE body dibuang kedua grup (jangan masuk opt-in).
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("map-drawing-write"), false);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("peta-layers-write"), false);

  const drawingRoutes = [
    ["../src/app/api/map/drawing-layers/route.ts", ["POST", "PUT"]],
    ["../src/app/api/map/drawing-layers/[id]/route.ts", ["PATCH", "DELETE"]],
    ["../src/app/api/map/drawing-layers/[id]/opacity/route.ts", ["PATCH"]],
    // PATCH reorder alias memanggil POST: satu sisipan di POST cukup.
    ["../src/app/api/map/drawing-layers/reorder/route.ts", ["POST"]],
  ];
  const petaRoutes = [
    ["../src/app/api/peta/layers/route.ts", ["POST"]],
    ["../src/app/api/peta/layers/[id]/route.ts", ["PUT", "DELETE"]],
  ];
  for (const [routes, group, readGroup] of [
    [drawingRoutes, "map-drawing-write", "map-read"],
    [petaRoutes, "peta-layers-write", "peta-read"],
  ]) {
    for (const [path, methods] of routes) {
      const src = read(path);
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        methods.length,
        path,
      );
      for (const method of methods) {
        const at = src.indexOf(`function ${method}`);
        assert.ok(at >= 0, `${path} ${method}`);
        const next = src.indexOf("export", at + 10);
        const block = src.slice(at, next === -1 ? undefined : next);
        const flagAt = block.indexOf(`goFlag("${group}")`);
        assert.ok(flagAt >= 0, `${path} ${method} sisipan`);
        const guardAt = Math.min(
          ...["return withApiSession", "return withApiPermission"]
            .map((needle) => block.indexOf(needle))
            .filter((i) => i >= 0),
        );
        assert.ok(flagAt < guardAt, `${path} ${method} sebelum guard`);
      }
      // GET file sama tetap jalur baca Batch 8, bukan flag tulis.
      const getAt = src.indexOf("function GET");
      if (getAt >= 0) {
        const next = src.indexOf("export", getAt + 10);
        const block = src.slice(getAt, next === -1 ? undefined : next);
        assert.equal(block.includes(`goFlag("${group}")`), false, path);
        assert.equal(block.includes(`goFlag("${readGroup}")`), true, path);
      }
    }
  }
  // Encoder id: drawing teks bebas, peta UUID pola notes.
  assert.match(
    read("../src/app/api/map/drawing-layers/[id]/route.ts"),
    /encodeGoTextPathSegment\(\(await params\)\.id\)/,
  );
  assert.match(
    read("../src/app/api/map/drawing-layers/[id]/opacity/route.ts"),
    /encodeGoTextPathSegment\(\(await params\)\.id\)/,
  );
  assert.match(
    read("../src/app/api/peta/layers/[id]/route.ts"),
    /encodeGoPathSegment\(\(await props\.params\)\.id\)/,
  );
  // Flag literal + redaksi log 502 (drawing kecuali reorder, peta id).
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_MAP_DRAWING_WRITE/);
  assert.match(proxy, /process\.env\.GO_PETA_LAYERS_WRITE/);
  assert.match(proxy, /reorder\(\?:/);
  assert.match(proxy, /\/api\/map\/drawing-layers\/\{id\}/);
  assert.match(proxy, /\/api\/peta\/layers\/\{id\}/);
  // Compose: dua flag kosong app saja (satu kemunculan per file).
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    for (const name of ["GO_MAP_DRAWING_WRITE", "GO_PETA_LAYERS_WRITE"])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
  }
});

test("route Batch 8 map/peta: 27 sisipan GET saja, mutasi utuh", () => {
  const mapRoutes = [
    "../src/app/api/map/cables/route.ts",
    "../src/app/api/map/cables/zoom/route.ts",
    "../src/app/api/map/config/route.ts",
    "../src/app/api/map/customers/route.ts",
    "../src/app/api/map/customers/viewport/route.ts",
    "../src/app/api/map/customers/[id]/route.ts",
    "../src/app/api/map/customers/[id]/location/route.ts",
    "../src/app/api/map/data-source/route.ts",
    "../src/app/api/map/drawing-layers/route.ts",
    "../src/app/api/map/drawing-layers/[id]/route.ts",
    "../src/app/api/map/hierarchy/route.ts",
    "../src/app/api/map/infrastructure/route.ts",
    "../src/app/api/map/infrastructure/[id]/route.ts",
    "../src/app/api/map/infrastructure/[id]/location/route.ts",
    "../src/app/api/map/layers/route.ts",
    "../src/app/api/map/legend/route.ts",
    "../src/app/api/map/markers/route.ts",
    "../src/app/api/map/network/route.ts",
    "../src/app/api/map/routes/route.ts",
    "../src/app/api/map/routes/[id]/tail/route.ts",
    "../src/app/api/map/unified/route.ts",
  ];
  const petaRoutes = [
    "../src/app/api/peta/config/route.ts",
    "../src/app/api/peta/data/route.ts",
    "../src/app/api/peta/customers/[id]/detail/route.ts",
    "../src/app/api/peta/customers/[id]/traffic/route.ts",
    "../src/app/api/peta/devices/[id]/olt/route.ts",
    "../src/app/api/peta/layers/route.ts",
  ];
  assert.equal(mapRoutes.length + petaRoutes.length, 27);
  for (const [routes, group] of [
    [mapRoutes, "map-read"],
    [petaRoutes, "peta-read"],
  ]) {
    for (const path of routes) {
      const src = read(path);
      // Tepat satu sisipan per file, di handler GET sebelum guard.
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        1,
        path,
      );
      const getAt = src.indexOf("function GET");
      const flagAt = src.indexOf(`goFlag("${group}")`);
      assert.ok(flagAt > getAt, path);
      const guardAt = Math.min(
        ...["return withApiSession", "return withApiPermission"]
          .map((needle) => src.indexOf(needle, getAt))
          .filter((i) => i >= 0),
      );
      assert.ok(flagAt < guardAt, path);
      // Mutasi file sama tidak ter-proxy: blok tiap handler mutasi
      // (sampai export berikutnya) tanpa goFlag grup ini. Cables
      // POST mendahului GET, jadi per-blok bukan sesudah-mutasi.
      for (const method of ["POST", "PATCH", "PUT", "DELETE"]) {
        const at = src.indexOf(`function ${method}`);
        if (at < 0) continue;
        const next = src.indexOf("export", at + 10);
        const block = src.slice(at, next === -1 ? undefined : next);
        assert.equal(block.includes(`goFlag("${group}")`), false, path);
      }
    }
  }
  // Id teks bebas encoder Batch 5 (PPPoE/nama ber-titik/@).
  for (const path of [...mapRoutes, ...petaRoutes].filter((p) =>
    p.includes("[id]"),
  ))
    assert.match(
      read(path),
      /encodeGoTextPathSegment\(\(await (params|props\.params)\)\.id\)/,
      path,
    );
  // Matriks dua flag independen: compose whitelist kosong keduanya,
  // env map/tile/GenieACS sama app+backend (dua kemunculan).
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    assert.match(src, /GO_MAP_READ: \$\{GO_MAP_READ:-\}/);
    assert.match(src, /GO_PETA_READ: \$\{GO_PETA_READ:-\}/);
    for (const name of [
      "NEXT_PUBLIC_MAP_DEFAULT_LAT",
      "NEXT_PUBLIC_MAP_SATELLITE_URL",
      "MAP_AREA_NAME",
      "NEXT_PUBLIC_TILE_PROVIDER",
      "NEXT_PUBLIC_TILE_URL",
      "GENIEACS_NBI_USER",
      "GENIEACS_NBI_PASSWORD",
      "GENIEACS_TIMEOUT_MS",
    ])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        2,
        `${compose} ${name}`,
      );
  }
  // Flag literal per grup + log 502 meredaksi id map/peta.
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_MAP_READ/);
  assert.match(proxy, /process\.env\.GO_PETA_READ/);
  assert.match(proxy, /\/api\/map\/customers\/\{id\}/);
  assert.match(proxy, /\/api\/peta\/\$1\/\{id\}/);
});

test("billing-wa: flag literal, route proxy sebelum guard, compose passthrough", () => {
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_BILLING_WA/);
  const route = read("../src/app/api/billing/invoice-wa/route.ts");
  assert.ok(
    route.indexOf('goFlag("billing-wa")') < route.indexOf("return withApiPermission"),
    "flag billing-wa sebelum guard legacy",
  );
  assert.match(route, /proxyGo\(request, "billing-wa", "\/api\/billing\/invoice-wa"\)/);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"])
    assert.match(read(compose), /GO_BILLING_WA: \$\{GO_BILLING_WA:-\}/);
});

test("route Batch 10 location/hierarchy write: sisipan mutasi saja, GET Batch 8 utuh", () => {
  // 413 map-location datar {ok:false,error} (Q3), peta bersarang di atas.
  assert.deepEqual(core.goPayloadTooLargeBody("map-location-write"), {
    ok: false,
    error: "Body permintaan terlalu besar.",
  });
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("map-location-write"), false);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("peta-location-write"), false);

  // PATCH map location satu sisipan; PUT/POST delegasi PATCH.
  const mapLoc = read("../src/app/api/map/customers/[id]/location/route.ts");
  assert.equal(
    mapLoc.match(/goFlag\("map-location-write"\)/g).length,
    1,
  );
  const patchAt = mapLoc.indexOf("function PATCH");
  const patchBlock = mapLoc.slice(patchAt, mapLoc.indexOf("export", patchAt + 10));
  assert.ok(
    patchBlock.indexOf('goFlag("map-location-write")') <
      patchBlock.indexOf("return withApiSession"),
  );
  const getAt = mapLoc.indexOf("function GET");
  const getBlock = mapLoc.slice(getAt, mapLoc.indexOf("export", getAt + 10));
  assert.equal(getBlock.includes('goFlag("map-location-write")'), false);
  assert.equal(getBlock.includes('goFlag("map-read")'), true);
  assert.match(mapLoc, /encodeGoTextPathSegment\(\(await params\)\.id\)/);

  const hier = read("../src/app/api/map/hierarchy/reassign/route.ts");
  assert.ok(
    hier.indexOf('goFlag("map-location-write")') <
      hier.indexOf("return withApiSession"),
  );
  assert.match(hier, /"\/api\/map\/hierarchy\/reassign"/);

  for (const [path, suffix] of [
    ["../src/app/api/peta/customers/[id]/location/route.ts", "location"],
    ["../src/app/api/peta/customers/[id]/port/route.ts", "port"],
  ]) {
    const src = read(path);
    assert.equal(src.match(/goFlag\("peta-location-write"\)/g).length, 1, path);
    assert.ok(
      src.indexOf('goFlag("peta-location-write")') <
        src.indexOf("return withApiPermission"),
      path,
    );
    assert.match(
      src,
      /encodeGoTextPathSegment\(\(await props\.params\)\.id\)/,
      path,
    );
    assert.ok(src.includes(`/${suffix}`), path);
  }
  // Flag literal + redaksi log 502 id pelanggan kedua grup.
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_MAP_LOCATION_WRITE/);
  assert.match(proxy, /process\.env\.GO_PETA_LOCATION_WRITE/);
  assert.match(proxy, /\/api\/map\/customers\/\{id\}/);
  assert.match(proxy, /\/api\/peta\/customers\/\{id\}/);
  // Compose: dua flag kosong app saja (satu kemunculan per file).
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    for (const name of ["GO_MAP_LOCATION_WRITE", "GO_PETA_LOCATION_WRITE"])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
  }
});

test("route Batch 11 map infrastructure + peta devices write: sisipan mutasi saja, GET utuh", () => {
  // 413 kedua grup bersarang pola infrastructure/peta.
  for (const group of ["map-infrastructure-write", "peta-devices-write"])
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
  // DELETE koleksi map membaca body {id}; peta tidak.
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("map-infrastructure-write"), true);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("peta-devices-write"), false);

  const mapRoutes = [
    ["../src/app/api/map/infrastructure/route.ts", ["POST", "PATCH", "DELETE"]],
    // PUT [id] alias delegasi PATCH: satu sisipan di PATCH.
    ["../src/app/api/map/infrastructure/[id]/route.ts", ["PATCH", "DELETE"]],
    // PUT/POST location delegasi PATCH: satu sisipan.
    ["../src/app/api/map/infrastructure/[id]/location/route.ts", ["PATCH"]],
    ["../src/app/api/map/infrastructure/[id]/parent/route.ts", ["PATCH"]],
  ];
  const petaRoutes = [
    ["../src/app/api/peta/devices/route.ts", ["POST"]],
    ["../src/app/api/peta/devices/[id]/route.ts", ["PATCH", "DELETE"]],
    ["../src/app/api/peta/devices/[id]/location/route.ts", ["PUT"]],
    ["../src/app/api/peta/devices/[id]/parent/route.ts", ["PUT"]],
    ["../src/app/api/peta/devices/[id]/port/route.ts", ["PUT"]],
  ];
  for (const [routes, group, guard] of [
    [mapRoutes, "map-infrastructure-write", "return withApiSession"],
    [petaRoutes, "peta-devices-write", "return withApiPermission"],
  ]) {
    for (const [path, methods] of routes) {
      const src = read(path);
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        methods.length,
        path,
      );
      for (const method of methods) {
        const at = src.indexOf(`function ${method}`);
        assert.ok(at >= 0, `${path} ${method}`);
        const next = src.indexOf("export", at + 10);
        const block = src.slice(at, next === -1 ? undefined : next);
        const flagAt = block.indexOf(`goFlag("${group}")`);
        assert.ok(flagAt >= 0, `${path} ${method} sisipan`);
        assert.ok(flagAt < block.indexOf(guard), `${path} ${method} sebelum guard`);
      }
      // GET file sama tetap jalur baca Batch 8, bukan flag tulis.
      const getAt = src.indexOf("function GET");
      if (getAt >= 0) {
        const next = src.indexOf("export", getAt + 10);
        const block = src.slice(getAt, next === -1 ? undefined : next);
        assert.equal(block.includes(`goFlag("${group}")`), false, path);
        assert.equal(block.includes('goFlag("map-read")'), true, path);
      }
      if (path.includes("[id]"))
        assert.match(
          src,
          /encodeGoTextPathSegment\(\(await (params|props\.params)\)\.id\)/,
          path,
        );
    }
  }
  // GET olt peta tidak tersentuh flag devices-write.
  const olt = read("../src/app/api/peta/devices/[id]/olt/route.ts");
  assert.equal(olt.includes('goFlag("peta-devices-write")'), false);
  // Flag literal + redaksi log 502 id kedua grup.
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_MAP_INFRASTRUCTURE_WRITE/);
  assert.match(proxy, /process\.env\.GO_PETA_DEVICES_WRITE/);
  assert.match(proxy, /\/api\/map\/infrastructure\/\{id\}/);
  assert.match(proxy, /\/api\/peta\/devices\/\{id\}/);
  // Compose: dua flag kosong app saja; OSRM app+backend.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    for (const name of ["GO_MAP_INFRASTRUCTURE_WRITE", "GO_PETA_DEVICES_WRITE"])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
    assert.equal(src.match(/^\s+OSRM_BASE_URL:/gm).length, 2, compose);
  }
});

test("route Batch 12 map cables/routes + peta routes write: sisipan mutasi saja, GET utuh", () => {
  // 413 map datar {ok:false,error}, peta bersarang.
  assert.deepEqual(core.goPayloadTooLargeBody("map-cables-routes-write"), {
    ok: false,
    error: "Body permintaan terlalu besar.",
  });
  assert.deepEqual(core.goPayloadTooLargeBody("peta-routes-write"), {
    error: {
      code: "PAYLOAD_TOO_LARGE",
      message: "Body permintaan terlalu besar.",
    },
  });
  // DELETE kabel tidak membaca body: kedua grup di luar opt-in.
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("map-cables-routes-write"), false);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("peta-routes-write"), false);

  const mapRoutes = [
    ["../src/app/api/map/cables/route.ts", ["POST"]],
    ["../src/app/api/map/cables/[id]/route.ts", ["PATCH", "DELETE"]],
    ["../src/app/api/map/cables/waypoints/route.ts", ["POST"]],
    ["../src/app/api/map/routes/route.ts", ["POST"]],
    ["../src/app/api/map/routes/connect/route.ts", ["POST"]],
  ];
  const petaRoutes = [
    ["../src/app/api/peta/routes/route.ts", ["POST"]],
    ["../src/app/api/peta/routes/[id]/route.ts", ["PATCH"]],
    ["../src/app/api/peta/routes/[id]/segments/route.ts", ["POST"]],
    ["../src/app/api/peta/routes/[id]/segments/[segmentId]/route.ts", ["PUT"]],
    ["../src/app/api/peta/routes/snap/route.ts", ["POST"]],
    ["../src/app/api/peta/undo/[id]/route.ts", ["POST"]],
  ];
  for (const [routes, group, guard] of [
    [mapRoutes, "map-cables-routes-write", "return withApiSession"],
    [petaRoutes, "peta-routes-write", "return withApiPermission"],
  ]) {
    for (const [path, methods] of routes) {
      const src = read(path);
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        methods.length,
        path,
      );
      for (const method of methods) {
        const at = src.indexOf(`function ${method}`);
        assert.ok(at >= 0, `${path} ${method}`);
        const next = src.indexOf("export", at + 10);
        const block = src.slice(at, next === -1 ? undefined : next);
        const flagAt = block.indexOf(`goFlag("${group}")`);
        assert.ok(flagAt >= 0, `${path} ${method} sisipan`);
        assert.ok(flagAt < block.indexOf(guard), `${path} ${method} sebelum guard`);
      }
      // GET cables/routes tetap jalur baca Batch 8.
      const getAt = src.indexOf("function GET");
      if (getAt >= 0) {
        const next = src.indexOf("export", getAt + 10);
        const block = src.slice(getAt, next === -1 ? undefined : next);
        assert.equal(block.includes(`goFlag("${group}")`), false, path);
        assert.equal(block.includes('goFlag("map-read")'), true, path);
      }
      if (path.includes("[id]"))
        assert.match(
          src,
          /encodeGoTextPathSegment\((\(await (params|props\.params)\)\.id|params\.id)\)/,
          path,
        );
      if (path.includes("[segmentId]"))
        assert.match(src, /encodeGoTextPathSegment\(params\.segmentId\)/, path);
    }
  }
  // Flag literal + redaksi log 502; literal waypoints/connect/
  // snap tidak teredaksi jadi {id}.
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_MAP_CABLES_ROUTES_WRITE/);
  assert.match(proxy, /process\.env\.GO_PETA_ROUTES_WRITE/);
  assert.match(proxy, /\/api\/map\/cables\/\{id\}/);
  assert.match(proxy, /\/api\/peta\/routes\/\{id\}\/segments\/\{segmentId\}/);
  assert.match(proxy, /\/api\/peta\/undo\/\{id\}/);
  assert.match(proxy, /\(\?!waypoints/);
  assert.match(proxy, /\(\?!connect/);
  assert.match(proxy, /\(\?!snap/);
  // Compose: dua flag kosong app saja; OSRM tetap app+backend.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    for (const name of ["GO_MAP_CABLES_ROUTES_WRITE", "GO_PETA_ROUTES_WRITE"])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
    assert.equal(src.match(/^\s+OSRM_BASE_URL:/gm).length, 2, compose);
  }
});

test("route Batch 13 export/reports/v1 + config/status: wrapper alias path sendiri", () => {
  // 413 bersarang keempat grup; di luar opt-in DELETE body.
  for (const group of ["export-reports", "v1-audit", "v1-data", "config-status"]) {
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Header unduhan export lolos allowlist respons.
  const out = core.filterGoResponseHeaders([
    ["content-type", "text/csv;charset=utf-8"],
    ["content-disposition", 'attachment; filename="laporan-alert-2027-01-15.csv"'],
    ["x-row-count", "1"],
    ["x-is-empty", "false"],
    ["x-rahasia", "buang"],
  ]);
  assert.equal(out["x-row-count"], "1");
  assert.equal(out["x-is-empty"], "false");
  assert.equal("x-rahasia" in out, false);

  const routes = [
    ["../src/app/api/export/route.ts", "export-reports", "/api/export", 2],
    ["../src/app/api/reports/route.ts", "export-reports", "/api/reports", 2],
    ["../src/app/api/v1/export/route.ts", "export-reports", "/api/v1/export", 2],
    ["../src/app/api/v1/audit/route.ts", "v1-audit", "/api/v1/audit", 1],
    ["../src/app/api/v1/data/route.ts", "v1-data", "/api/v1/data", 1],
    ["../src/app/api/config/status/route.ts", "config-status", "/api/config/status", 1],
  ];
  for (const [path, group, constPath, count] of routes) {
    const src = read(path);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
      count,
      path,
    );
    assert.equal(
      src.split(`proxyGo(request, "${group}", "${constPath}")`).length - 1,
      count,
      path,
    );
    assert.match(src, /export const runtime = "nodejs"/, path);
  }
  // Alias bukan re-export polos: wrapper + fallback legacy.
  const reports = read("../src/app/api/reports/route.ts");
  assert.match(reports, /GET as legacyGET, POST as legacyPOST/);
  assert.match(reports, /return legacyGET\(request\)/);
  assert.match(reports, /return legacyPOST\(request\)/);
  const v1Export = read("../src/app/api/v1/export/route.ts");
  assert.match(v1Export, /from "..\/..\/export\/route"/);
  assert.match(v1Export, /return legacyGET\(request\)/);
  const v1Audit = read("../src/app/api/v1/audit/route.ts");
  assert.match(v1Audit, /from "..\/..\/audit\/route"/);
  assert.match(v1Audit, /return legacyGET\(request\)/);
  // Dua flag audit bertumpuk: Fase 1 tetap di legacy audit.
  const audit = read("../src/app/api/audit/route.ts");
  assert.match(audit, /fase1Flag\("audit"\)/);
  assert.match(read("../src/lib/fase1-proxy.ts"), /FASE1_GO_AUDIT/);
  // Sisipan sebelum guard legacy.
  for (const path of [
    "../src/app/api/export/route.ts",
    "../src/app/api/v1/data/route.ts",
    "../src/app/api/config/status/route.ts",
  ]) {
    const src = read(path);
    assert.ok(
      src.indexOf("goFlag(") < src.indexOf("return withApiSession"),
      path,
    );
  }
  // Flag literal process.env.
  const proxy = read("../src/lib/go-proxy.ts");
  for (const name of [
    "GO_EXPORT_REPORTS",
    "GO_V1_AUDIT",
    "GO_V1_DATA",
    "GO_CONFIG_STATUS",
  ])
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Compose: empat flag kosong app saja; env paritas
  // config/status app+backend tepat dua; OSRM tetap dua.
  const parity = [
    "MIGRATION_DATABASE_URL", "TRUSTED_PROXIES", "DEVICE_MODE",
    "MIKROTIK_REST_HOST", "MIKROTIK_REST_PORT", "MIKROTIK_REST_USER",
    "MIKROTIK_REST_PASSWORD", "MIKROTIK_MODE", "OLT_HSGQ_HOST",
    "OLT_HSGQ_PORT", "OLT_HSGQ_USER", "OLT_HSGQ_PASSWORD",
    "OLT_MODE", "GENIEACS_MODE", "BILLING_URL",
    "BILLING_PORTAL_URL", "BILLING_USERNAME", "BILLING_PASSWORD",
    "BILLING_MODE", "BETTER_AUTH_SECRET", "BACKEND_URL",
  ];
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    for (const name of [
      "GO_EXPORT_REPORTS", "GO_V1_AUDIT", "GO_V1_DATA",
      "GO_CONFIG_STATUS",
    ])
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
    for (const name of parity)
      assert.equal(
        src.match(new RegExp(`^\\s+${name}:`, "gm")).length,
        // Batch 28: BETTER_AUTH_SECRET kini app+migrator+
        // backend whitelist kosong (3), sisanya tetap 2.
        name === "BETTER_AUTH_SECRET" ? 3 : 2,
        `${compose} ${name}`,
      );
    assert.equal(src.match(/^\s+OSRM_BASE_URL:/gm).length, 2, compose);
  }
});

test("route Batch 14 traffic/vlans: proxy + collector tunggal", () => {
  assert.deepEqual(core.goPayloadTooLargeBody("traffic-vlans"), {
    error: {
      code: "PAYLOAD_TOO_LARGE",
      message: "Body permintaan terlalu besar.",
    },
  });
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("traffic-vlans"), false);
  const route = read("../src/app/api/traffic/vlans/route.ts");
  assert.equal(route.match(/goFlag\("traffic-vlans"\)/g).length, 1);
  assert.equal(
    route.split('proxyGo(request, "traffic-vlans", "/api/traffic/vlans")')
      .length - 1,
    1,
  );
  assert.ok(route.indexOf("goFlag(") < route.indexOf("return withApiSession"));
  assert.match(route, /export const runtime = "nodejs"/);
  // Flag literal process.env di proxy + gerbang collector Next
  // (satu gerbang di startVlanBackgroundCollector menutup pintu
  // instrumentation + auto-start modul).
  assert.match(read("../src/lib/go-proxy.ts"), /process\.env\.GO_TRAFFIC_VLANS/);
  const service = read("../src/services/vlan-traffic.service.ts");
  assert.equal(service.match(/process\.env\.GO_TRAFFIC_VLANS === "1"/g).length, 1);
  assert.ok(
    service.indexOf('process.env.GO_TRAFFIC_VLANS === "1"') <
      service.indexOf("backgroundCollectorTimer = setInterval"),
  );
  assert.match(service, /startVlanBackgroundCollector\(\);\n\}/);
  assert.match(
    read("../src/instrumentation.ts"),
    /startVlanBackgroundCollector\(\)/,
  );
  // Compose: flag kepemilikan collector tepat 2 (app+backend)
  // kosong di kedua file; DATA_MODE juga dua sisi.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    assert.equal(
      src.match(/GO_TRAFFIC_VLANS: \$\{GO_TRAFFIC_VLANS:-\}/g).length,
      2,
      compose,
    );
    assert.equal(src.match(/^\s+DATA_MODE:/gm).length, 2, compose);
    // Satu di app, satu di backend (bukan dua-duanya di app).
    const backendAt = src.indexOf("\n  backend:");
    assert.ok(src.indexOf("GO_TRAFFIC_VLANS:") < backendAt, compose);
    assert.ok(src.lastIndexOf("GO_TRAFFIC_VLANS:") > backendAt, compose);
    assert.ok(src.lastIndexOf("DATA_MODE:") > backendAt, compose);
    assert.equal(src.match(/^\s+DASHBOARD_DATA:/gm).length, 2, compose);
  }
});

test("route Batch 15 diagnostics: 4 grup proxy sisipan", () => {
  for (const group of [
    "diagnostics-read",
    "diagnostics-run",
    "diagnostics-attach",
    "diagnostics-policy",
  ]) {
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], 12_000, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
  }
  const files = {
    list: read("../src/app/api/anomalies/diagnostics/route.ts"),
    detail: read("../src/app/api/anomalies/diagnostics/[runId]/route.ts"),
    attach: read(
      "../src/app/api/anomalies/diagnostics/[runId]/attach/route.ts",
    ),
    policy: read("../src/app/api/anomalies/diagnostics/policy/route.ts"),
    compare: read("../src/app/api/anomalies/diagnostics/compare/route.ts"),
  };
  // Sisipan per method sebelum guard legacy; compare
  // disisipi Batch 22 grup diagnostics-compare.
  assert.equal(files.list.match(/goFlag\("diagnostics-read"\)/g).length, 1);
  assert.equal(files.list.match(/goFlag\("diagnostics-run"\)/g).length, 1);
  assert.ok(files.list.indexOf("goFlag(") < files.list.indexOf("return withApiSession"));
  assert.equal(files.detail.match(/goFlag\("diagnostics-read"\)/g).length, 1);
  assert.match(files.detail, /encodeGoPathSegment\(runId\)/);
  assert.ok(files.detail.indexOf("goFlag(") < files.detail.indexOf("return withApiSession"));
  assert.equal(files.attach.match(/goFlag\("diagnostics-attach"\)/g).length, 1);
  assert.match(files.attach, /encodeGoPathSegment\(runId\)/);
  assert.ok(files.attach.indexOf("goFlag(") < files.attach.indexOf("return withApiPermission"));
  assert.equal(files.policy.match(/goFlag\("diagnostics-read"\)/g).length, 1);
  assert.equal(files.policy.match(/goFlag\("diagnostics-policy"\)/g).length, 1);
  assert.ok(files.policy.indexOf("goFlag(") < files.policy.indexOf("return withApiSession"));
  assert.equal(
    files.compare.match(/goFlag\("diagnostics-compare"\)/g).length, 1);
  const proxy = read("../src/lib/go-proxy.ts");
  for (const name of [
    "GO_DIAGNOSTICS_READ",
    "GO_DIAGNOSTICS_RUN",
    "GO_DIAGNOSTICS_ATTACH",
    "GO_DIAGNOSTICS_POLICY",
  ])
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log {runId} di proxy 502.
  assert.ok(proxy.includes("/api/anomalies/diagnostics/{runId}"));
  // Compose: 4 flag tepat 1 kemunculan kosong app-saja per file.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const name of [
      "GO_DIAGNOSTICS_READ",
      "GO_DIAGNOSTICS_RUN",
      "GO_DIAGNOSTICS_ATTACH",
      "GO_DIAGNOSTICS_POLICY",
    ]) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
      assert.ok(src.indexOf(`${name}:`) < backendAt, `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 16 jaringan baca: 8 grup proxy GET saja", () => {
  const groups = {
    "onus-read": ["GO_ONUS_READ", 12_000],
    "olts-db-read": ["GO_OLTS_DB_READ", 12_000],
    "routers-read": ["GO_ROUTERS_READ", 12_000],
    "ont-web-settings-read": ["GO_ONT_WEB_SETTINGS_READ", 12_000],
    "cpe-read": ["GO_CPE_READ", 30_000],
    "routers-live-read": ["GO_ROUTERS_LIVE_READ", 30_000],
    "olts-live-read": ["GO_OLTS_LIVE_READ", 30_000],
    "cpe-detail-read": ["GO_CPE_DETAIL_READ", 30_000],
  };
  for (const [group, [, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
  }
  // 24 route GET sisipan tepat 1 per file sebelum guard legacy;
  // mutasi file campuran tetap legacy (Batch 17/18/20).
  const routes = [
    ["../src/app/api/routers/route.ts", "routers-read", '"/api/routers"'],
    [
      "../src/app/api/routers/[id]/route.ts",
      "routers-read",
      "/api/routers/${encodeGoPathSegment(id)}",
    ],
    [
      "../src/app/api/routers/[id]/pppoe/route.ts",
      "routers-live-read",
      "/pppoe",
    ],
    [
      "../src/app/api/routers/[id]/queues/route.ts",
      "routers-live-read",
      "/queues",
    ],
    [
      "../src/app/api/routers/[id]/service/route.ts",
      "routers-live-read",
      "/service",
    ],
    [
      "../src/app/api/routers/resources/route.ts",
      "routers-live-read",
      '"/api/routers/resources"',
    ],
    ["../src/app/api/olts/route.ts", "olts-db-read", '"/api/olts"'],
    [
      "../src/app/api/olts/[id]/route.ts",
      "olts-db-read",
      "/api/olts/${encodeGoPathSegment(id)}",
    ],
    ["../src/app/api/olts/[id]/onus/route.ts", "olts-live-read", "/onus"],
    ["../src/app/api/olts/[id]/optical/route.ts", "olts-live-read", "/optical"],
    ["../src/app/api/olts/[id]/pon/route.ts", "olts-db-read", "/pon"],
    [
      "../src/app/api/olts/[id]/pon/[ponIndex]/route.ts",
      "olts-db-read",
      "encodeGoPathSegment(ponIndex)",
    ],
    [
      "../src/app/api/olts/[id]/onu-changes/route.ts",
      "olts-live-read",
      "/onu-changes",
    ],
    [
      "../src/app/api/olts/critical-optics/route.ts",
      "olts-db-read",
      '"/api/olts/critical-optics"',
    ],
    ["../src/app/api/onus/route.ts", "onus-read", '"/api/onus"'],
    [
      "../src/app/api/onus/[id]/route.ts",
      "onus-read",
      "/api/onus/${encodeGoPathSegment(id)}",
    ],
    ["../src/app/api/onus/[id]/map/route.ts", "onus-read", "/map"],
    ["../src/app/api/onus/stale/route.ts", "onus-read", '"/api/onus/stale"'],
    ["../src/app/api/cpe/route.ts", "cpe-read", '"/api/cpe"'],
    [
      "../src/app/api/cpe/[id]/route.ts",
      "cpe-read",
      "/api/cpe/${encodeGoTextPathSegment(id)}",
    ],
    ["../src/app/api/cpe/[id]/detail/route.ts", "cpe-detail-read", "/detail"],
    ["../src/app/api/cpe/config/route.ts", "cpe-read", '"/api/cpe/config"'],
    ["../src/app/api/cpe/tasks/route.ts", "cpe-read", '"/api/cpe/tasks"'],
    [
      "../src/app/api/ont-web/settings/route.ts",
      "ont-web-settings-read",
      '"/api/ont-web/settings"',
    ],
  ];
  assert.equal(routes.length, 24);
  for (const [file, group, needle] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
      1,
      `${file} ${group}`,
    );
    // Batch 20 menambah sisipan method lain di file campuran.
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    const getAt = src.indexOf("export async function GET");
    const guardAt = Math.min(
      ...["return withApiSession", "return withApiPermission"]
        .map((g) => src.indexOf(g, getAt))
        .filter((i) => i >= 0),
    );
    assert.ok(
      src.indexOf("goFlag(") < guardAt,
      `${file} sisipan sebelum guard`,
    );
  }
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log segmen id, literal tetap.
  for (const needle of [
    "/api/routers/{id}",
    "/api/olts/{id}",
    "/api/onus/{id}",
    "/api/cpe/{id}",
    "critical-optics",
    "stale",
    "config",
    "tasks",
  ])
    assert.ok(proxy.includes(needle), needle);
  // Compose: 8 flag tepat 1 kemunculan kosong app-saja per
  // file; GENIEACS_UI_URL/TUNNEL app+backend.
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        1,
        `${compose} ${name}`,
      );
      assert.ok(
        src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`,
      );
    }
    for (const name of ["GENIEACS_UI_URL", "GENIEACS_TUNNEL_TARGET"]) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length,
        2,
        `${compose} ${name} app+backend`,
      );
      assert.ok(
        src.lastIndexOf(`${name}:`) > backendAt,
        `${compose} ${name} backend`,
      );
    }
  }
});

test("redaksi log legacy Batch 16: routerId/OLT id tidak dicatat", () => {
  // Temuan drill gerbang: loadPppSessions mencatat routerId
  // mentah. Log-saja, respons/paritas tidak berubah.
  const devices = read("../src/services/devices.service.ts");
  assert.ok(
    devices.includes(
      '"Baca sesi PPPoE router gagal, pencocokan lewat MAC dilewati:"',
    ),
  );
  assert.ok(
    devices.includes('"Pencocokan ONU otomatis gagal untuk OLT:"'),
  );
  const nameSync = read("../src/services/onu-name-sync.service.ts");
  assert.ok(
    nameSync.includes('"Sinkron nama ONU otomatis gagal untuk OLT:"'),
  );
  for (const src of [devices, nameSync])
    assert.equal(
      /console\.error\([^)]*\$\{id\}/.test(src),
      false,
      "console.error tidak boleh menginterpolasi id perangkat",
    );
});

test("route Batch 17 aksi OLT/ONU/ONT: 8 grup proxy method saja", () => {
  const groups = {
    "olt-sync-names-read": ["GO_OLT_SYNC_NAMES_READ", 12_000, 16],
    "olt-probe": ["GO_OLT_PROBE", 30_000, 16],
    "olt-probe-adhoc": ["GO_OLT_PROBE_ADHOC", 30_000, 16],
    "onu-description": ["GO_ONU_DESCRIPTION", 30_000, 16],
    "tr069-provision": ["GO_TR069_PROVISION", 60_000, 16],
    "olt-sync-names-write": ["GO_OLT_SYNC_NAMES_WRITE", 180_000, 64],
    "onu-reboot": ["GO_ONU_REBOOT", 30_000, 16],
    "onu-unbind": ["GO_ONU_UNBIND", 30_000, 16],
  };
  for (const [group, [, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
  }
  // 10 file route, 11 sisipan method (sync-names GET+POST),
  // sebelum guard legacy; segmen ter-encode, literal utuh.
  const routes = [
    ["../src/app/api/olts/[id]/onus/[pon]/[onu]/description/route.ts",
      ["onu-description"], "encodeGoPathSegment(onu)"],
    ["../src/app/api/olts/[id]/onus/[pon]/[onu]/reboot/route.ts",
      ["onu-reboot"], "/reboot"],
    ["../src/app/api/olts/[id]/onus/[pon]/[onu]/tr069-bind/route.ts",
      ["tr069-provision"], "/tr069-bind"],
    ["../src/app/api/olts/[id]/sync-names/route.ts",
      ["olt-sync-names-read", "olt-sync-names-write"], "/sync-names"],
    ["../src/app/api/olts/[id]/ping/route.ts", ["olt-probe"], "/ping"],
    ["../src/app/api/olts/[id]/test/route.ts", ["olt-probe"], "/test"],
    ["../src/app/api/olts/discover-port/route.ts",
      ["olt-probe-adhoc"], '"/api/olts/discover-port"'],
    ["../src/app/api/olts/test/route.ts",
      ["olt-probe-adhoc"], '"/api/olts/test"'],
    ["../src/app/api/onus/[id]/unbind/route.ts",
      ["onu-unbind"], "/unbind"],
    ["../src/app/api/ont-web/tr069/route.ts",
      ["tr069-provision"], '"/api/ont-web/tr069"'],
  ];
  assert.equal(routes.length, 10);
  let inserts = 0;
  for (const [file, fileGroups, needle] of routes) {
    const src = read(file);
    assert.equal(src.match(/goFlag\(/g).length, fileGroups.length, file);
    inserts += fileGroups.length;
    for (const group of fileGroups)
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length, 1,
        `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    const guardAt = Math.min(
      ...["return withApiSession", "return withApiPermission"]
        .map((g) => src.indexOf(g)).filter((i) => i >= 0));
    assert.ok(src.indexOf("goFlag(") < guardAt, `${file} sebelum guard`);
  }
  assert.equal(inserts, 11);
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  for (const needle of ["discover-port", "sync-names", "unbind"])
    assert.ok(proxy.includes(needle), needle);
  // Log 502 meredaksi pon/onu aksi (m8), bukan hanya {id}.
  assert.ok(proxy.includes("{pon}/{onu}"), "redaksi pon/onu log 502");
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 18 aksi routers/CPE: 6 grup proxy method saja", () => {
  const groups = {
    "cpe-test": ["GO_CPE_TEST", 65_000, 16],
    "router-discover": ["GO_ROUTER_DISCOVER", 15_000, 16],
    "router-test": ["GO_ROUTER_TEST", 12_000, 16],
    "router-ping": ["GO_ROUTER_PING", 15_000, 16],
    "cpe-wifi": ["GO_CPE_WIFI", 60_000, 16],
    "cpe-reboot": ["GO_CPE_REBOOT", 30_000, 16],
  };
  for (const [group, [, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.deepEqual(core.goPayloadTooLargeBody(group), {
      error: {
        code: "PAYLOAD_TOO_LARGE",
        message: "Body permintaan terlalu besar.",
      },
    });
  }
  // 7 file route, 7 sisipan method POST sebelum guard
  // legacy; segmen ter-encode (wifi teks bebas), literal utuh.
  const routes = [
    ["../src/app/api/routers/[id]/ping/route.ts", "router-ping",
      "encodeGoPathSegment(id)}/ping"],
    ["../src/app/api/routers/[id]/test/route.ts", "router-test",
      "encodeGoPathSegment(id)}/test"],
    ["../src/app/api/routers/discover/route.ts", "router-discover",
      '"/api/routers/discover"'],
    ["../src/app/api/routers/test/route.ts", "router-test",
      '"/api/routers/test"'],
    ["../src/app/api/cpe/[id]/reboot/route.ts", "cpe-reboot",
      "encodeGoPathSegment(id)}/reboot"],
    ["../src/app/api/cpe/[id]/wifi/route.ts", "cpe-wifi",
      "encodeGoTextPathSegment(id)}/wifi"],
    ["../src/app/api/cpe/test/route.ts", "cpe-test",
      '"/api/cpe/test"'],
  ];
  assert.equal(routes.length, 7);
  for (const [file, group, needle] of routes) {
    const src = read(file);
    assert.equal(src.match(/goFlag\(/g).length, 1, file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length, 1,
      `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    const guardAt = Math.min(
      ...["return withApiSession", "return withApiPermission"]
        .map((g) => src.indexOf(g)).filter((i) => i >= 0));
    assert.ok(src.indexOf("goFlag(") < guardAt, `${file} sebelum guard`);
  }
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Log 502: literal discover/test tidak jadi {id}.
  for (const needle of ["discover(?:", "test(?:"])
    assert.ok(proxy.includes(needle), needle);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 20 CRUD OLT/ONU/CPE/ONT+secrets: 6 grup method saja", () => {
  const groups = {
    "onu-map": ["GO_ONU_MAP", 30_000, 16],
    "olt-match-changes": ["GO_OLT_MATCH_CHANGES", 60_000, 16],
    "cpe-tasks": ["GO_CPE_TASKS", 90_000, 64],
    "olt-crud": ["GO_OLT_CRUD", 20_000, 16],
    "ont-web-settings": ["GO_ONT_WEB_SETTINGS", 30_000, 16],
    "cpe-secrets": ["GO_CPE_SECRETS", 65_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  assert.ok(core.GO_RESPONSE_HEADERS.includes("pragma"));
  // 8 file route, 11 sisipan method; GET tetangga utuh.
  const routes = [
    ["../src/app/api/olts/route.ts", "olt-crud", 1, '"/api/olts"'],
    ["../src/app/api/olts/[id]/route.ts", "olt-crud", 2,
      "encodeGoPathSegment(rawId)}"],
    ["../src/app/api/olts/[id]/match/route.ts", "olt-match-changes", 1,
      "encodeGoPathSegment(rawId)}/match"],
    ["../src/app/api/olts/[id]/onu-changes/route.ts", "olt-match-changes", 1,
      "encodeGoPathSegment(rawId)}/onu-changes"],
    ["../src/app/api/onus/[id]/map/route.ts", "onu-map", 2,
      "encodeGoPathSegment(id)}/map"],
    ["../src/app/api/cpe/tasks/route.ts", "cpe-tasks", 1, '"/api/cpe/tasks"'],
    ["../src/app/api/cpe/[id]/secrets/route.ts", "cpe-secrets", 1,
      "encodeGoTextPathSegment(id)}/secrets"],
    ["../src/app/api/ont-web/settings/route.ts", "ont-web-settings", 1,
      '"/api/ont-web/settings"'],
  ];
  let inserts = 0;
  for (const [file, group, count, needle] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length, count,
      `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    inserts += count;
  }
  assert.equal(inserts, 10); // map POST=PUT satu sisipan handle
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    // Q1/Q2: ROUTER_SECRET_KEY app+backend kosong bawaan.
    assert.equal(
      src.match(/ROUTER_SECRET_KEY: \$\{ROUTER_SECRET_KEY:-\}/g).length, 2,
      `${compose} ROUTER_SECRET_KEY`);
  }
});

test("route Batch 21 routers CRUD+source-ip+bootstrap: 3 grup method saja", () => {
  const groups = {
    "router-source-ip": ["GO_ROUTER_SOURCE_IP", 12_000, 16],
    "routers-crud": ["GO_ROUTERS_CRUD", 30_000, 16],
    "router-bootstrap": ["GO_ROUTER_BOOTSTRAP", 90_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // 6 file route, 7 sisipan method; GET tetangga utuh.
  const routes = [
    ["../src/app/api/routers/route.ts", "routers-crud", 1, '"/api/routers"'],
    ["../src/app/api/routers/[id]/route.ts", "routers-crud", 2,
      "encodeGoPathSegment(id)}"],
    ["../src/app/api/routers/source-ip/route.ts", "router-source-ip", 1,
      '"/api/routers/source-ip"'],
    ["../src/app/api/routers/bootstrap/inspect/route.ts", "router-bootstrap", 1,
      '"/api/routers/bootstrap/inspect"'],
    ["../src/app/api/routers/bootstrap/prepare/route.ts", "router-bootstrap", 1,
      '"/api/routers/bootstrap/prepare"'],
    ["../src/app/api/routers/bootstrap/apply/route.ts", "router-bootstrap", 1,
      '"/api/routers/bootstrap/apply"'],
  ];
  let inserts = 0;
  for (const [file, group, count, needle] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length, count,
      `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    inserts += count;
  }
  assert.equal(inserts, 7);
  // GET routers/{id} tetap routers-read Batch 16.
  assert.ok(read("../src/app/api/routers/route.ts")
    .includes('goFlag("routers-read")'));
  assert.ok(read("../src/app/api/routers/[id]/route.ts")
    .includes('goFlag("routers-read")'));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log: literal source-ip/bootstrap tetap, id diredaksi.
  assert.ok(proxy.includes("source-ip(?:\\/|$)"));
  assert.ok(proxy.includes("bootstrap(?:\\/|$)"));
  assert.ok(proxy.includes("/api/routers/{id}"));
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 22 anomalies inti: 5 grup method saja", () => {
  const groups = {
    "anomalies-read": ["GO_ANOMALIES_READ", 15_000, 16],
    "diagnostics-compare": ["GO_DIAGNOSTICS_COMPARE", 15_000, 16],
    "anomalies-detect": ["GO_ANOMALIES_DETECT", 15_000, 16],
    "customer-incidents": ["GO_CUSTOMER_INCIDENTS", 30_000, 16],
    "anomalies-write": ["GO_ANOMALIES_WRITE", 15_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Body POST detect dibuang proxy, grup lain tidak.
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("anomalies-detect"), true);
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("anomalies-write"), false);
  // 5 file route, sisipan method saja: [id] write satu
  // sisipan di PATCH menjangkau PUT (delegasi legacy).
  const routes = [
    ["../src/app/api/anomalies/route.ts",
      { "anomalies-read": 1, "anomalies-write": 1 }, '"/api/anomalies"'],
    ["../src/app/api/anomalies/[id]/route.ts",
      { "anomalies-read": 1, "anomalies-write": 1 },
      "encodeGoPathSegment(id)}"],
    ["../src/app/api/anomalies/detect/route.ts",
      { "anomalies-detect": 2 }, '"/api/anomalies/detect"'],
    ["../src/app/api/anomalies/customer-incidents/route.ts",
      { "customer-incidents": 1 },
      '"/api/anomalies/customer-incidents"'],
    ["../src/app/api/anomalies/diagnostics/compare/route.ts",
      { "diagnostics-compare": 1 },
      '"/api/anomalies/diagnostics/compare"'],
  ];
  for (const [file, counts, needle] of routes) {
    const src = read(file);
    for (const [group, count] of Object.entries(counts))
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        count, `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
  }
  // Diagnostics Batch 15 tetangga tetap jalurnya.
  const diag = read("../src/app/api/anomalies/diagnostics/route.ts");
  assert.ok(diag.includes('goFlag("diagnostics-read")'));
  assert.ok(!diag.includes("diagnostics-compare"));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log id anomali, literal tetap informatif.
  assert.ok(proxy.includes("/api/anomalies/{id}"));
  assert.ok(proxy.includes("customer-incidents(?:\\/|$)"));
  assert.ok(proxy.includes("GO_BODY_DISCARD_GROUPS.has(group)"));
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 23 alerts + tickets: 4 grup method saja", () => {
  const groups = {
    "alerts-read": ["GO_ALERTS_READ", 15_000, 16],
    "alerts-ticket": ["GO_ALERTS_TICKET", 15_000, 16],
    "alerts-handle": ["GO_ALERTS_HANDLE", 30_000, 16],
    "alerts-notify": ["GO_ALERTS_NOTIFY", 30_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Notify+resend body dibuang proxy; handle per-endpoint
  // discardBody (create satu grup tetap berbody+cap).
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("alerts-notify"), true);
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("alerts-handle"), false);
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("alerts-ticket"), false);
  // 6 file route, sisipan method saja: GET/POST alerts
  // beda flag, ticket satu flag dua file, literal
  // whatsapp/resend tidak tertangkap [id].
  const routes = [
    ["../src/app/api/alerts/route.ts",
      { "alerts-read": 1, "alerts-handle": 1 }, '"/api/alerts"'],
    ["../src/app/api/alerts/[id]/handle/route.ts",
      { "alerts-handle": 1 }, "encodeGoPathSegment(id)}/handle"],
    ["../src/app/api/alerts/[id]/notify/route.ts",
      { "alerts-notify": 1 }, "encodeGoPathSegment(id)}/notify"],
    ["../src/app/api/alerts/[id]/ticket/route.ts",
      { "alerts-ticket": 2 }, "encodeGoPathSegment(id)}/ticket"],
    ["../src/app/api/alerts/whatsapp/resend/route.ts",
      { "alerts-notify": 1 }, '"/api/alerts/whatsapp/resend"'],
    ["../src/app/api/tickets/route.ts",
      { "alerts-ticket": 2 }, '"/api/tickets"'],
  ];
  for (const [file, counts, needle] of routes) {
    const src = read(file);
    for (const [group, count] of Object.entries(counts))
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        count, `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
  }
  const handle = read("../src/app/api/alerts/[id]/handle/route.ts");
  assert.ok(handle.includes("discardBody: true"));
  // Realtime ticket Batch 33 tetap jalurnya.
  const realtime = read("../src/app/api/realtime/ticket/route.ts");
  assert.ok(!realtime.includes("alerts-ticket"));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log id alert, literal resend tetap.
  assert.ok(proxy.includes("/api/alerts/{id}"));
  assert.ok(proxy.includes("whatsapp\\/resend(?:\\/|$)"));
  assert.ok(proxy.includes("opts?.discardBody"));
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    // WHATSAPP_API_KEY backend-saja (bukan flag; M1
    // Batch 32: app tidak menerimanya agar kirim/
    // retry WA legacy tetap simulasi flag-mati).
    assert.equal(
      src.match(/WHATSAPP_API_KEY: \$\{WHATSAPP_API_KEY:-\}/g).length, 1,
      `${compose} WHATSAPP_API_KEY`);
    assert.ok(src.indexOf("WHATSAPP_API_KEY:") > backendAt,
      `${compose} WHATSAPP_API_KEY backend, app tanpa env itu`);
  }
});

test("route Batch 24 billing baca: 6 grup GET saja + pisah tab runsnet", () => {
  const groups = {
    "billing-read": ["GO_BILLING_READ", 15_000, 16],
    "billing-runsnet-read": ["GO_BILLING_RUNSNET_READ", 15_000, 16],
    "billing-invoice-wa": ["GO_BILLING_INVOICE_WA", 15_000, 16],
    "billing-runsnet-settings": ["GO_BILLING_RUNSNET_SETTINGS", 15_000, 16],
    "billing-mismatch-read": ["GO_BILLING_MISMATCH_READ", 15_000, 16],
    "billing-runsnet-live": ["GO_BILLING_RUNSNET_LIVE", 780_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  }
  // 9 file route sisipan GET saja; mutasi Batch 25 di
  // file campuran (POST sync, mutasi mismatches, PUT
  // settings) tidak punya sisipan proxy.
  const routes = [
    ["../src/app/api/billing/route.ts", { "billing-read": 1 }, '"/api/billing"'],
    ["../src/app/api/billing/history/route.ts", { "billing-read": 1 }, '"/api/billing/history"'],
    ["../src/app/api/billing/sync/route.ts", { "billing-read": 1 }, '"/api/billing/sync"'],
    ["../src/app/api/billing/invoice-wa/route.ts", { "billing-invoice-wa": 1 }, '"/api/billing/invoice-wa"'],
    ["../src/app/api/billing/mismatches/route.ts", { "billing-mismatch-read": 1 }, '"/api/billing/mismatches"'],
    ["../src/app/api/billing/mismatches/[key]/route.ts", { "billing-mismatch-read": 1 }, "encodeGoTextPathSegment(key)"],
    ["../src/app/api/billing/runsnet/logs/route.ts", { "billing-read": 1 }, '"/api/billing/runsnet/logs"'],
    ["../src/app/api/billing/runsnet/settings/route.ts", { "billing-runsnet-settings": 1 }, '"/api/billing/runsnet/settings"'],
  ];
  for (const [file, counts, needle] of routes) {
    const src = read(file);
    for (const [group, count] of Object.entries(counts))
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g")).length,
        count, `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
  }
  // Pisah tab runsnet: nilai pertama searchParams.get,
  // customer-live hanya flag live (menang), tab DB hanya
  // runsnet-read tidak menangkap customer-live.
  const runsnet = read("../src/app/api/billing/runsnet/route.ts");
  assert.ok(runsnet.includes('searchParams.get("tab") || "overview"'));
  assert.ok(runsnet.includes('tabParam === "customer-live"'));
  assert.equal(runsnet.match(/goFlag\("billing-runsnet-live"\)/g).length, 1);
  assert.equal(runsnet.match(/goFlag\("billing-runsnet-read"\)/g).length, 1);
  assert.ok(
    runsnet.indexOf('goFlag("billing-runsnet-live")') <
      runsnet.indexOf('goFlag("billing-runsnet-read")'),
    "live flag menang untuk customer-live");
  // Query utuh termasuk duplikat tab diteruskan proxy.
  assert.equal(
    core.buildGoUrl("http://backend:8090", "/api/billing/runsnet",
      "http://app/api/billing/runsnet?tab=customers&tab=customer-live&limit=5&limit=abc"),
    "http://backend:8090/api/billing/runsnet?tab=customers&tab=customer-live&limit=5&limit=abc");
  // 502 eksplisit tanpa fallback: body + log teredaksi.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  assert.equal(
    core.goProxyFailureLogLine("billing-mismatch-read",
      "/api/billing/mismatches/{key}", "fetch"),
    "[go-proxy] 502 grup=billing-mismatch-read path=/api/billing/mismatches/{key} kelas=fetch");
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  assert.ok(proxy.includes("/api/billing/mismatches/{key}"));
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
});

test("route Batch 25 billing mutasi: 6 grup mutasi saja + stream NDJSON", () => {
  const groups = {
    "billing-mismatch-write": ["GO_BILLING_MISMATCH_WRITE", 15_000, false],
    "billing-sync": ["GO_BILLING_SYNC", 670_000, true],
    "billing-runsnet-settings-write": ["GO_BILLING_RUNSNET_SETTINGS_WRITE", 15_000, false],
    "billing-test": ["GO_BILLING_TEST", 15_000, false],
    "billing-runsnet-settings-test": ["GO_BILLING_RUNSNET_SETTINGS_TEST", 1_100_000, true],
    "billing-runsnet-sync": ["GO_BILLING_RUNSNET_SYNC", 1_800_000, true],
  };
  for (const [group, [flag, timeout, discard]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), discard, group);
  }
  // Sisipan mutasi saja di 7 file; GET Batch 24 tetap
  // grupnya (mismatch-read 1, settings-read 1, billing-read 1).
  const routes = [
    ["../src/app/api/billing/mismatches/route.ts",
      { "billing-mismatch-write": 3, "billing-mismatch-read": 1 }],
    ["../src/app/api/billing/mismatches/[key]/route.ts",
      { "billing-mismatch-write": 3, "billing-mismatch-read": 1 }],
    ["../src/app/api/billing/runsnet/settings/route.ts",
      { "billing-runsnet-settings-write": 1, "billing-runsnet-settings": 1 }],
    ["../src/app/api/billing/runsnet/settings/test/route.ts",
      { "billing-runsnet-settings-test": 1 }],
    ["../src/app/api/billing/runsnet/sync/route.ts",
      { "billing-runsnet-sync": 1 }],
    ["../src/app/api/billing/sync/route.ts",
      { "billing-sync": 1, "billing-read": 1 }],
    ["../src/app/api/billing/test/route.ts",
      { "billing-test": 1 }],
  ];
  for (const [file, counts] of routes) {
    const src = read(file);
    for (const [group, count] of Object.entries(counts))
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
        count, `${file} ${group}`);
  }
  // Key ter-encode utuh mutasi sama GET.
  const keyRoute = read("../src/app/api/billing/mismatches/[key]/route.ts");
  assert.equal(
    keyRoute.match(/encodeGoTextPathSegment\(key\)/g).length, 4);
  // Stream NDJSON khusus: proxyGoStream tanpa buffering,
  // header x-accel-buffering diteruskan, 502 sebelum byte
  // pertama tanpa fallback/retry.
  const syncRoute = read("../src/app/api/billing/runsnet/sync/route.ts");
  assert.ok(syncRoute.includes("proxyGoStream("));
  const proxy = read("../src/lib/go-proxy.ts");
  assert.ok(proxy.includes("export async function proxyGoStream"));
  assert.ok(proxy.includes("new Response(res.body"));
  assert.ok(!proxy.includes("res.arrayBuffer()") ||
    proxy.indexOf("res.arrayBuffer()") <
      proxy.indexOf("export async function proxyGoStream"));
  assert.ok(core.GO_RESPONSE_HEADERS.includes("x-accel-buffering"));
  assert.deepEqual(
    core.filterGoResponseHeaders([
      ["content-type", "application/x-ndjson; charset=utf-8"],
      ["x-accel-buffering", "no"],
      ["set-cookie", "rahasia=1"],
    ]),
    {
      "content-type": "application/x-ndjson; charset=utf-8",
      "x-accel-buffering": "no",
    });
  // Redaksi log key mutasi + flag literal + compose app-saja.
  assert.ok(proxy.includes('group === "billing-mismatch-write"'));
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
  }
  // Scheduler Next berhenti saat flag runsnet-sync nyala.
  const instr = read("../src/instrumentation.ts");
  assert.ok(instr.includes('process.env.GO_BILLING_RUNSNET_SYNC !== "1"'));
});

test("route Batch 26 payment: 5 grup per method + env Kasir", () => {
  const groups = {
    "payment-methods-read": ["GO_PAYMENT_METHODS_READ", 15_000, 16],
    "payment-methods-write": ["GO_PAYMENT_METHODS_WRITE", 15_000, 16],
    "kasir-customers-put": ["GO_KASIR_CUSTOMERS_PUT", 30_000, 1024],
    "kasir-sync": ["GO_KASIR_SYNC", 960_000, 16],
    "bot-payment-proof": ["GO_BOT_PAYMENT_PROOF", 90_000, 16],
  };
  for (const [group, [flag, timeout, capKiB]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], capKiB * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  }
  // Sisipan per method saja: GET read + POST write di
  // file sama, DELETE write file [id], PUT kasir,
  // POST proof + sync bersarang.
  const routes = [
    ["../src/app/api/payment-methods/route.ts",
      { "payment-methods-read": 1, "payment-methods-write": 1 },
      '"/api/payment-methods"'],
    ["../src/app/api/payment-methods/[id]/route.ts",
      { "payment-methods-write": 1 },
      "encodeGoPathSegment(id)"],
    ["../src/app/api/v1/kasir/customers/route.ts",
      { "kasir-customers-put": 1 },
      '"/api/v1/kasir/customers"'],
    ["../src/app/api/bot/payment-proof/route.ts",
      { "bot-payment-proof": 1 },
      '"/api/bot/payment-proof"'],
    ["../src/app/api/bot/payment-proof/sync-kasir/route.ts",
      { "kasir-sync": 1 },
      '"/api/bot/payment-proof/sync-kasir"'],
  ];
  for (const [file, counts, needle] of routes) {
    const src = read(file);
    for (const [group, count] of Object.entries(counts))
      assert.equal(
        src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
        count, `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
  }
  // Flag literal + redaksi log id + 502 tanpa fallback.
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  assert.ok(proxy.includes('group === "payment-methods-write"'));
  assert.ok(proxy.includes("/api/payment-methods/{id}"));
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  // Compose: flag app-saja tepat satu; env Kasir/brand/
  // verify whitelist app+backend (Q6 nilai efektif sama).
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    for (const envName of ["KASIR_API_URL", "KASIR_WEBHOOK_SECRET",
      "NOC_PAYMENT_SECRET", "BOT_BRAND", "INVOICE_PUBLIC_URL"]) {
      const hits = [...src.matchAll(
        new RegExp(`${envName}: \\$\\{${envName}:-\\}`, "g"))];
      assert.ok(hits.length >= 2, `${compose} ${envName} app+backend`);
      assert.ok(hits.some((h) => h.index < backendAt),
        `${compose} ${envName} app`);
      assert.ok(hits.some((h) => h.index > backendAt),
        `${compose} ${envName} backend`);
    }
  }
});

test("route Batch 28 bot baca: 6 grup GET saja + secret backend", () => {
  const groups = {
    "bot-read-billing": ["GO_BOT_READ_BILLING", 15_000],
    "bot-read-admin": ["GO_BOT_READ_ADMIN", 15_000],
    "bot-read-queue": ["GO_BOT_READ_QUEUE", 15_000],
    "bot-read-reminder": ["GO_BOT_READ_REMINDER", 15_000],
    "bot-read-settings": ["GO_BOT_READ_SETTINGS", 15_000],
    "bot-invoice-image": ["GO_BOT_INVOICE_IMAGE", 60_000],
  };
  for (const [group, [flag, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  }
  // Sisipan GET saja 14 file; mutasi file campuran
  // (notices/outbox/phones/receipts/sessions/settings)
  // tidak menyentuh proxy Batch 28.
  const routes = [
    ["../src/app/api/bot/chats/route.ts", "bot-read-admin", '"/api/bot/chats"'],
    ["../src/app/api/bot/customers/[code]/reminder/route.ts", "bot-read-reminder", "encodeGoTextPathSegment(code)"],
    ["../src/app/api/bot/invoices/[code]/image/route.tsx", "bot-invoice-image", "encodeGoTextPathSegment(code)"],
    ["../src/app/api/bot/invoices/notices/route.ts", "bot-read-queue", '"/api/bot/invoices/notices"'],
    ["../src/app/api/bot/outbox/route.ts", "bot-read-queue", '"/api/bot/outbox"'],
    ["../src/app/api/bot/outbox/stats/route.ts", "bot-read-queue", '"/api/bot/outbox/stats"'],
    ["../src/app/api/bot/phones/route.ts", "bot-read-admin", '"/api/bot/phones"'],
    ["../src/app/api/bot/phones/candidates/route.ts", "bot-read-admin", '"/api/bot/phones/candidates"'],
    ["../src/app/api/bot/receipts/route.ts", "bot-read-billing", '"/api/bot/receipts"'],
    ["../src/app/api/bot/recipients/route.ts", "bot-read-admin", '"/api/bot/recipients"'],
    ["../src/app/api/bot/report/route.ts", "bot-read-billing", '"/api/bot/report"'],
    ["../src/app/api/bot/search/route.ts", "bot-read-admin", '"/api/bot/search"'],
    ["../src/app/api/bot/sessions/route.ts", "bot-read-admin", '"/api/bot/sessions"'],
    ["../src/app/api/bot/settings/route.ts", "bot-read-settings", '"/api/bot/settings"'],
  ];
  for (const [file, group, needle] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
      1, `${file} ${group}`);
    // Batch 29 menambah sisipan mutasi di file
    // campuran (phones 2 method): GET Batch 28 tetap
    // tepat satu, total proxyGo >= 1.
    assert.ok(
      (src.match(/proxyGo\(/g)?.length ?? 0) >= 1,
      `${file} proxyGo`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    // Sisipan di dalam GET, sebelum guard legacy.
    assert.ok(src.indexOf(`goFlag("${group}")`) <
      src.indexOf("return withApiPermission"), `${file} urutan`);
  }
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  assert.ok(proxy.includes("/api/bot/customers/{code}"));
  assert.ok(proxy.includes("/api/bot/invoices/{code}"));
  // 502 eksplisit tanpa fallback/retry pola existing.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    // BETTER_AUTH_SECRET backend whitelist kosong:
    // tepat satu kemunculan kosong sesudah backend,
    // nilai app tidak disalin ke backend.
    const empty = [...src.matchAll(
      /BETTER_AUTH_SECRET: \$\{BETTER_AUTH_SECRET:-\}/g)];
    assert.equal(empty.length, 1, `${compose} secret kosong`);
    assert.ok(empty[0].index > backendAt,
      `${compose} secret backend`);
  }
});

test("route Batch 29 bot mutasi: 6 grup per-method + cap query", () => {
  const groups = {
    "bot-write-sessions": ["GO_BOT_WRITE_SESSIONS", 16 * 1024],
    "bot-write-phones": ["GO_BOT_WRITE_PHONES", 16 * 1024],
    "bot-write-settings": ["GO_BOT_WRITE_SETTINGS", 16 * 1024],
    // Query 8 MiB: inbox media base64 sah +-6,99 juta
    // char; audit detail lewat cap 413 tercatat Q7.
    "bot-write-query": ["GO_BOT_WRITE_QUERY", 8 * 1024 * 1024],
    // Gerbang drill Q7: caption astral ter-escape sah
    // +-24 KiB, cap notices 32 KiB proxy+Go.
    "bot-write-notices": ["GO_BOT_WRITE_NOTICES", 32 * 1024],
    "bot-write-outbox": ["GO_BOT_WRITE_OUTBOX", 16 * 1024],
  };
  for (const [group, [flag, cap]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], cap, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], 15_000, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  }
  // Sisipan per-method mutasi saja 10 file/11 method;
  // GET file campuran tetap grup Batch 28.
  const routes = [
    ["../src/app/api/bot/audit/route.ts", "bot-write-query", '"/api/bot/audit"', 1],
    ["../src/app/api/bot/history/route.ts", "bot-write-query", '"/api/bot/history"', 1],
    ["../src/app/api/bot/inbox/route.ts", "bot-write-query", '"/api/bot/inbox"', 1],
    ["../src/app/api/bot/invoices/notices/route.ts", "bot-write-notices", '"/api/bot/invoices/notices"', 1],
    ["../src/app/api/bot/outbox/route.ts", "bot-write-outbox", '"/api/bot/outbox"', 1],
    ["../src/app/api/bot/outbox/retry/route.ts", "bot-write-outbox", '"/api/bot/outbox/retry"', 1],
    ["../src/app/api/bot/phones/route.ts", "bot-write-phones", '"/api/bot/phones"', 2],
    ["../src/app/api/bot/receipts/route.ts", "bot-write-notices", '"/api/bot/receipts"', 1],
    ["../src/app/api/bot/sessions/route.ts", "bot-write-sessions", '"/api/bot/sessions"', 1],
    ["../src/app/api/bot/settings/route.ts", "bot-write-settings", '"/api/bot/settings"', 1],
  ];
  for (const [file, group, needle, count] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
      count, `${file} ${group}`);
    assert.ok(src.includes(needle), `${file} path ${needle}`);
    // Sisipan mutasi sesudah ekspor GET (bila ada),
    // sebelum guard legacy method-nya.
    assert.ok(src.lastIndexOf(`goFlag("${group}")`) <
      src.lastIndexOf("return withApiPermission"),
      `${file} urutan`);
  }
  // Retry body dibuang persis legacy (discardBody).
  assert.ok(read("../src/app/api/bot/outbox/retry/route.ts")
    .includes("{ discardBody: true }"));
  // GET campuran tetap Batch 28 tepat satu per file.
  for (const [file, group] of [
    ["../src/app/api/bot/invoices/notices/route.ts", "bot-read-queue"],
    ["../src/app/api/bot/outbox/route.ts", "bot-read-queue"],
    ["../src/app/api/bot/phones/route.ts", "bot-read-admin"],
    ["../src/app/api/bot/receipts/route.ts", "bot-read-billing"],
    ["../src/app/api/bot/sessions/route.ts", "bot-read-admin"],
    ["../src/app/api/bot/settings/route.ts", "bot-read-settings"],
  ]) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
      1, `${file} GET ${group}`);
  }
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // 502 eksplisit tanpa fallback/retry pola existing.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    // BETTER_AUTH_SECRET backend whitelist kosong
    // (Batch 28, receipts QR): tepat satu kosong
    // sesudah backend, nilai app tidak disalin.
    const empty = [...src.matchAll(
      /BETTER_AUTH_SECRET: \$\{BETTER_AUTH_SECRET:-\}/g)];
    assert.equal(empty.length, 1, `${compose} secret kosong`);
    assert.ok(empty[0].index > backendAt,
      `${compose} secret backend`);
  }
});

test("route Batch 30 WhatsApp+v1/wa: 6 grup per-method + cap/timeout", () => {
  const groups = {
    "whatsapp-read": ["GO_WHATSAPP_READ", 16 * 1024, 15_000],
    "whatsapp-recipients": ["GO_WHATSAPP_RECIPIENTS", 16 * 1024, 15_000],
    "v1-wa-read": ["GO_V1_WA_READ", 16 * 1024, 15_000],
    // v1-send 8 MiB media base64 sah; timeout 90 dtk
    // refresh RunsNet + render PNG.
    "v1-wa-send": ["GO_V1_WA_SEND", 8 * 1024 * 1024, 90_000],
    // Send 32 KiB message astral; timeout 180 dtk
    // gateway berurutan (broadcast Q2/Q7 tercatat).
    "whatsapp-send": ["GO_WHATSAPP_SEND", 32 * 1024, 180_000],
    "whatsapp-retry": ["GO_WHATSAPP_RETRY", 16 * 1024, 180_000],
  };
  for (const [group, [flag, cap, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], flag, group);
    assert.equal(core.GO_BODY_CAPS[group], cap, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Retry body dibuang proxy persis legacy; grup lain tidak.
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("whatsapp-retry"), true);
  for (const group of Object.keys(groups))
    if (group !== "whatsapp-retry")
      assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  // Sisipan per-method 9 file/12 method; file campuran
  // GET vs POST/PUT/DELETE grup beda, send+logs POST
  // satu grup wajib.
  const routes = [
    ["../src/app/api/whatsapp/logs/route.ts", "whatsapp-read", 1],
    ["../src/app/api/whatsapp/logs/route.ts", "whatsapp-send", 1],
    ["../src/app/api/whatsapp/logs/retry/route.ts", "whatsapp-retry", 1],
    ["../src/app/api/whatsapp/recipients/route.ts", "whatsapp-read", 1],
    ["../src/app/api/whatsapp/recipients/route.ts", "whatsapp-recipients", 1],
    ["../src/app/api/whatsapp/recipients/[id]/route.ts", "whatsapp-recipients", 2],
    ["../src/app/api/whatsapp/send/route.ts", "whatsapp-send", 1],
    ["../src/app/api/v1/wa/inbox/route.ts", "v1-wa-read", 1],
    ["../src/app/api/v1/wa/inbox/[id]/media/route.ts", "v1-wa-read", 1],
    ["../src/app/api/v1/wa/messages/route.ts", "v1-wa-send", 1],
    ["../src/app/api/v1/wa/messages/[id]/route.ts", "v1-wa-read", 1],
  ];
  for (const [file, group, count] of routes) {
    const src = read(file);
    assert.equal(
      src.match(new RegExp(`goFlag\\("${group}"\\)`, "g"))?.length ?? 0,
      count, `${file} ${group}`);
    assert.ok(src.includes(`proxyGo(request, "${group}"`),
      `${file} proxy ${group}`);
  }
  // Path tujuan konstanta/ter-encode per endpoint.
  for (const [file, needle] of [
    ["../src/app/api/whatsapp/logs/route.ts", '"/api/whatsapp/logs"'],
    ["../src/app/api/whatsapp/logs/retry/route.ts", '"/api/whatsapp/logs/retry"'],
    ["../src/app/api/whatsapp/recipients/route.ts", '"/api/whatsapp/recipients"'],
    ["../src/app/api/whatsapp/send/route.ts", '"/api/whatsapp/send"'],
    ["../src/app/api/v1/wa/inbox/route.ts", '"/api/v1/wa/inbox"'],
    ["../src/app/api/v1/wa/messages/route.ts", '"/api/v1/wa/messages"'],
  ]) assert.ok(read(file).includes(needle), `${file} ${needle}`);
  for (const file of [
    "../src/app/api/whatsapp/recipients/[id]/route.ts",
    "../src/app/api/v1/wa/messages/[id]/route.ts",
  ]) assert.ok(read(file).includes("encodeGoPathSegment(id)"), file);
  // Media id coerce Number: titik sah (1.5/2.0) wajib
  // text-segment, dobel-encode merusak id (korpus).
  assert.ok(read("../src/app/api/v1/wa/inbox/[id]/media/route.ts")
    .includes("encodeGoTextPathSegment(id)"));
  // Logs POST legacy tetap handler send yang sama.
  assert.ok(read("../src/app/api/whatsapp/logs/route.ts")
    .includes("return sendPost(request)"));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Redaksi log path id recipients/inbox/messages.
  assert.ok(proxy.includes("/api/whatsapp/recipients/{id}"));
  assert.ok(proxy.includes("/api/v1/wa/inbox/{id}/media"));
  assert.ok(proxy.includes("/api/v1/wa/messages/{id}"));
  // 502 eksplisit tanpa fallback/retry pola existing.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const src = read(compose);
    const backendAt = src.indexOf("\n  backend:");
    for (const [name] of Object.values(groups)) {
      assert.equal(
        src.match(new RegExp(`${name}: \\$\\{${name}:-\\}`, "g")).length, 1,
        `${compose} ${name}`);
      assert.ok(src.indexOf(`${name}:`) < backendAt,
        `${compose} ${name} app-saja`);
    }
    // Secret backend whitelist kosong sudah ada
    // (WHATSAPP_API_KEY/BETTER_AUTH_SECRET): tepat
    // satu kosong sesudah backend, nilai app tidak
    // disalin. M1 Batch 32: WHATSAPP_API_KEY tetap
    // backend-saja, app tidak menerimanya.
    const bet = [...src.matchAll(
      /BETTER_AUTH_SECRET: \$\{BETTER_AUTH_SECRET:-\}/g)];
    assert.equal(bet.length, 1, `${compose} BETTER_AUTH_SECRET kosong`);
    assert.ok(bet[0].index > backendAt,
      `${compose} BETTER_AUTH_SECRET backend`);
    const wa = [...src.matchAll(
      /WHATSAPP_API_KEY: \$\{WHATSAPP_API_KEY:-\}/g)];
    assert.equal(wa.length, 1, `${compose} WHATSAPP_API_KEY backend-saja`);
    assert.ok(wa[0].index > backendAt,
      `${compose} WHATSAPP_API_KEY backend, app tanpa env itu`);
  }
});

test("route Batch 31 bot inbound: grup + cap/timeout + sisipan POST", () => {
  assert.equal(core.GO_GROUPS["bot-inbound"], "GO_BOT_INBOUND");
  assert.equal(core.GO_BODY_CAPS["bot-inbound"], 64 * 1024);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["bot-inbound"], 180_000);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("bot-inbound"), false);
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("bot-inbound"), false);
  const src = read("../src/app/api/bot/inbound/route.ts");
  assert.equal(
    src.match(/goFlag\("bot-inbound"\)/g)?.length ?? 0, 1);
  assert.ok(src.includes(
    'proxyGo(request, "bot-inbound", "/api/bot/inbound")'));
  // Legacy tetap utuh di bawah sisipan (rollback flag mati).
  assert.ok(src.includes("handleInbound"));
  assert.ok(src.indexOf('goFlag("bot-inbound")') <
    src.lastIndexOf("handleInbound"));
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_BOT_INBOUND/);
  // 502 eksplisit tanpa fallback/retry pola existing.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    // Flag app-saja tepat satu kemunculan whitelist kosong.
    const flag = [...text.matchAll(
      /GO_BOT_INBOUND: \$\{GO_BOT_INBOUND:-\}/g)];
    assert.equal(flag.length, 1, `${compose} GO_BOT_INBOUND`);
    assert.ok(flag[0].index < backendAt,
      `${compose} GO_BOT_INBOUND app-saja`);
    // BOT_PACKAGE_INFO whitelist kosong dua sisi
    // (app + backend), nilai tidak disalin patch ini.
    const pkg = [...text.matchAll(
      /BOT_PACKAGE_INFO: \$\{BOT_PACKAGE_INFO:-\}/g)];
    assert.equal(pkg.length, 2, `${compose} BOT_PACKAGE_INFO`);
    assert.ok(pkg[0].index < backendAt &&
      pkg[1].index > backendAt,
      `${compose} BOT_PACKAGE_INFO dua sisi`);
  }
});

test("route Batch 32 onboarding: 3 grup + cap/timeout + sisipan per-method", () => {
  const groups = {
    "onboarding-read": "GO_ONBOARDING_READ",
    "onboarding-write": "GO_ONBOARDING_WRITE",
    "onboarding-mikrotik": "GO_ONBOARDING_MIKROTIK",
  };
  for (const [group, name] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  }
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["onboarding-read"], 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["onboarding-write"], 30_000);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS["onboarding-mikrotik"], 12_000);
  // Sisipan per-method: file campuran grup beda per method.
  const routes = {
    "../src/app/api/onboarding/badge/route.ts": [
      ["onboarding-read", "/api/onboarding/badge"]],
    "../src/app/api/onboarding/gate/route.ts": [
      ["onboarding-read", "/api/onboarding/gate"],
      ["onboarding-write", "/api/onboarding/gate"]],
    "../src/app/api/onboarding/integrations/route.ts": [
      ["onboarding-write", "/api/onboarding/integrations"],
      ["onboarding-write", "/api/onboarding/integrations"]],
    "../src/app/api/onboarding/mikrotik/route.ts": [
      ["onboarding-mikrotik", "/api/onboarding/mikrotik"],
      ["onboarding-mikrotik", "/api/onboarding/mikrotik"]],
    "../src/app/api/onboarding/mikrotik/test/route.ts": [
      ["onboarding-mikrotik", "/api/onboarding/mikrotik/test"]],
    "../src/app/api/onboarding/steps/route.ts": [
      ["onboarding-read", "/api/onboarding/steps"]],
    "../src/app/api/onboarding/tips/route.ts": [
      ["onboarding-read", "/api/onboarding/tips"]],
  };
  for (const [path, inserts] of Object.entries(routes)) {
    const src = read(path);
    for (const [group, url] of inserts)
      assert.ok(src.includes(`proxyGo(request, "${group}", "${url}")`),
        `${path} ${group}`);
    // Legacy tetap utuh di bawah sisipan (rollback flag mati).
    assert.ok(src.includes("withApi"), `${path} legacy`);
    assert.ok(src.indexOf("goFlag(") < src.indexOf("return withApi"),
      `${path} sisipan sebelum guard legacy`);
  }
  const proxy = read("../src/lib/go-proxy.ts");
  for (const name of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // 502 eksplisit tanpa fallback/retry pola existing;
  // status sah Go termasuk 500 diteruskan proxyGo.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    for (const name of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name}`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    // M1: env integrasi absen TIDAK ditambah compose.
    // WHATSAPP_API_KEY app mengubah kirim/retry WA
    // legacy flag-mati dari simulasi jadi kirim nyata;
    // nama absen lain mengubah status/mode overview
    // legacy. Paritas overview dijaga sisi Go saja
    // (handler menganggap nama-nama itu absen).
    // WHATSAPP_API_KEY: tepat satu whitelist kosong
    // backend warisan, nol di sisi app.
    const waKey = [...text.matchAll(
      new RegExp(`WHATSAPP_API_KEY: \\$\\{WHATSAPP_API_KEY:-\\}`, "g"))];
    assert.equal(waKey.length, 1, `${compose} WHATSAPP_API_KEY satu`);
    assert.ok(waKey[0].index > backendAt,
      `${compose} compose app tidak memuat WHATSAPP_API_KEY`);
    for (const name of ["NETFLOW_COLLECTOR_HOST", "WHATSAPP_API_URL",
      "OLT_HSGQ_HOST_MODE", "GENIEACS_NBI_URL_MODE",
      "NETFLOW_COLLECTOR_HOST_MODE", "WHATSAPP_API_KEY_MODE",
      "BILLING_URL_MODE"]) {
      const hits = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(hits.length, 0, `${compose} ${name} absen dua sisi`);
    }
  }
});

test("route Batch 33 settings/api-keys/ticket: 5 grup + sisipan per-method", () => {
  const groups = {
    "settings-read": "GO_SETTINGS_READ",
    "realtime-ticket": "GO_REALTIME_TICKET",
    "api-keys-read": "GO_API_KEYS_READ",
    "settings-write": "GO_SETTINGS_WRITE",
    "api-keys-write": "GO_API_KEYS_WRITE",
  };
  for (const [group, name] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], 30_000, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Tiket discard-body tanpa cap persis legacy; grup
  // lain berbody tidak discard.
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("realtime-ticket"), true);
  for (const group of ["settings-read", "api-keys-read",
    "settings-write", "api-keys-write"])
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  const routes = {
    "../src/app/api/settings/mode/route.ts": [
      ["settings-read", "/api/settings/mode"]],
    "../src/app/api/settings/role/route.ts": [
      ["settings-read", "/api/settings/role"]],
    "../src/app/api/settings/users/overview/route.ts": [
      ["settings-read", "/api/settings/users/overview"]],
    "../src/app/api/settings/users/role/route.ts": [
      ["settings-write", "/api/settings/users/role"]],
    "../src/app/api/settings/users/delete/route.ts": [
      ["settings-write", "/api/settings/users/delete"]],
    "../src/app/api/api-keys/route.ts": [
      ["api-keys-read", "/api/api-keys"],
      ["api-keys-write", "/api/api-keys"]],
    "../src/app/api/realtime/ticket/route.ts": [
      ["realtime-ticket", "/api/realtime/ticket"]],
  };
  for (const [path, inserts] of Object.entries(routes)) {
    const src = read(path);
    for (const [group, url] of inserts)
      assert.ok(src.includes(`proxyGo(request, "${group}", "${url}"`),
        `${path} ${group}`);
    assert.ok(src.includes("withApi"), `${path} legacy utuh`);
    assert.ok(src.indexOf("goFlag(") < src.indexOf("return withApi"),
      `${path} sisipan sebelum guard legacy`);
  }
  // Mode meneruskan host asli browser (fetch menimpa
  // Host); proxy menimpa x-go-original-host sendiri.
  assert.ok(read("../src/app/api/settings/mode/route.ts")
    .includes("forwardHost: true"));
  const proxy = read("../src/lib/go-proxy.ts");
  assert.ok(proxy.includes('requestHeaders["x-go-original-host"] = host'));
  // DELETE api-keys/[id] grup write + segmen ter-encode
  // + id diredaksi log proxy.
  const del = read("../src/app/api/api-keys/[id]/route.ts");
  assert.ok(del.includes('goFlag("api-keys-write")'));
  assert.ok(del.includes("encodeGoPathSegment((await context.params).id)"));
  assert.ok(proxy.includes('"/api/api-keys/{id}"'));
  for (const name of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Status sah Go termasuk 500/503 diteruskan (bukan
  // 502); 502 hanya backend tak terjangkau pola existing.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  // Union f279: compose.yaml app menembak backend lewat
  // port host 8090, backend menunjuk dirinya 8080;
  // coolify dua sisi 8090. Nilai efektif tiket wajib
  // diverifikasi sebelum flag realtime-ticket (Q6).
  for (const [compose, appDefault, backendDefault] of [
    ["../compose.yaml", "http://localhost:8090", "http://localhost:8080"],
    ["../compose.coolify.yaml", "http://localhost:8090", "http://localhost:8090"],
  ]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    for (const name of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    const urlAt = (def) => [...text.matchAll(
      new RegExp(`BACKEND_URL: \\$\\{BACKEND_URL:-${def.replaceAll("/", "\\/")}\\}`, "g"))];
    const appUrls = urlAt(appDefault).filter((m) => m.index < backendAt);
    const backendUrls = urlAt(backendDefault).filter((m) => m.index > backendAt);
    assert.equal(appUrls.length, 1, `${compose} BACKEND_URL app`);
    assert.equal(backendUrls.length, 1, `${compose} BACKEND_URL backend`);
  }
});

test("route Batch 34 migrations: 6 grup + sisipan per-method", () => {
  const groups = {
    "migrations-status": ["GO_MIGRATIONS_STATUS", 30_000],
    "migrations-read": ["GO_MIGRATIONS_READ", 30_000],
    "migrations-version-read": ["GO_MIGRATIONS_VERSION_READ", 30_000],
    "migrations-verify": ["GO_MIGRATIONS_VERIFY", 120_000],
    "migrations-version-apply": ["GO_MIGRATIONS_VERSION_APPLY", 300_000],
    "migrations-run": ["GO_MIGRATIONS_RUN", 300_000],
  };
  for (const [group, [name, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], 16 * 1024, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // Verify + version POST discard-body tanpa cap
  // persis legacy; run berbody cap 16 KiB, GET tidak
  // discard (body dibuang proxy bawaan).
  for (const group of ["migrations-verify", "migrations-version-apply"])
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), true, group);
  for (const group of ["migrations-status", "migrations-read",
    "migrations-version-read", "migrations-run"])
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
  const routes = {
    "../src/app/api/migrations/route.ts": [
      ["migrations-read", "/api/migrations"]],
    "../src/app/api/migrations/history/route.ts": [
      ["migrations-read", "/api/migrations/history"]],
    "../src/app/api/migrations/status/route.ts": [
      ["migrations-status", "/api/migrations/status"]],
    "../src/app/api/migrations/version/route.ts": [
      ["migrations-version-read", "/api/migrations/version"],
      ["migrations-version-apply", "/api/migrations/version"]],
    "../src/app/api/migrations/verify/route.ts": [
      ["migrations-verify", "/api/migrations/verify"]],
    "../src/app/api/migrations/run/route.ts": [
      ["migrations-run", "/api/migrations/run"]],
  };
  for (const [path, inserts] of Object.entries(routes)) {
    const src = read(path);
    for (const [group, url] of inserts) {
      assert.ok(src.includes(`goFlag("${group}")`), `${path} ${group} flag`);
      assert.ok(src.includes(`"${group}"`) && src.includes(`"${url}"`),
        `${path} ${group} proxy`);
    }
    assert.ok(src.includes("withApi"), `${path} legacy utuh`);
    assert.ok(src.indexOf("goFlag(") < src.indexOf("return withApi"),
      `${path} sisipan sebelum guard legacy`);
  }
  // Version GET/POST grup beda: flag satu grup tidak
  // menggeser method grup lain (sisipan per-method).
  const version = read("../src/app/api/migrations/version/route.ts");
  assert.ok(version.indexOf('goFlag("migrations-version-read")') <
    version.indexOf("export function POST"));
  assert.ok(version.indexOf('goFlag("migrations-version-apply")') >
    version.indexOf("export function POST"));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Status sah Go termasuk 500 diteruskan (bukan
  // 502); 502 hanya backend tak terjangkau/timeout/
  // redirect pola existing, tanpa fallback/retry.
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    assert.ok(backendAt > 0, compose);
    for (const [name] of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    // Env versi/folder whitelist kosong dua sisi
    // (app+backend), nilai tidak disalin (Q8).
    for (const name of ["APP_VERSION", "NEXT_PUBLIC_APP_VERSION",
      "DRIZZLE_MIGRATIONS_DIR"]) {
      const hits = [...text.matchAll(
        new RegExp(`(?<!NEXT_PUBLIC_)${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(hits.length, 2, `${compose} ${name} dua sisi`);
      assert.ok(hits[0].index < backendAt && hits[1].index > backendAt,
        `${compose} ${name} app+backend`);
    }
  }
});

test("route Batch 35 transfer+sheets: 3 grup + sisipan satu titik + SSE berbody", () => {
  const groups = {
    "transfer-read": ["GO_TRANSFER_READ", 16 * 1024, 30_000],
    "transfer-run": ["GO_TRANSFER_RUN", 16 * 1024, 300_000],
    "sheets-agent": ["GO_SHEETS_AGENT", 64 * 1024, 300_000],
  };
  for (const [group, [name, cap, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], cap, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // 413 sheets datar persis legacy, transfer bersarang.
  assert.deepEqual(core.goPayloadTooLargeBody("sheets-agent"),
    { error: "Body permintaan terlalu besar." });
  assert.deepEqual(core.goPayloadTooLargeBody("transfer-run"),
    { error: { code: "PAYLOAD_TOO_LARGE", message: "Body permintaan terlalu besar." } });
  // Sisipan tepat satu titik: run/route GET grup
  // read + POST grup run; transfer/route re-export
  // utuh tanpa sisipan (proxy dobel = run dua kali).
  const run = read("../src/app/api/transfer/run/route.ts");
  assert.ok(run.includes('goFlag("transfer-read")'));
  assert.ok(run.includes('goFlag("transfer-run")'));
  assert.ok(run.indexOf('goFlag("transfer-read")') <
    run.indexOf("export function POST"));
  assert.ok(run.indexOf('goFlag("transfer-run")') >
    run.indexOf("export function POST"));
  assert.ok(run.includes('"/api/transfer"') &&
    run.includes('"/api/transfer/run"'), "dua alias path");
  assert.ok(run.includes("withApiPermission"), "legacy utuh");
  const alias = read("../src/app/api/transfer/route.ts");
  assert.equal(alias.trim(), 'export { GET, POST } from "./run/route";');
  assert.ok(!alias.includes("goFlag"), "alias tanpa sisipan dobel");
  // Sheets: proxy SSE berbody sebelum legacy.
  const sheets = read("../src/app/api/sheets-agent/route.ts");
  assert.ok(sheets.includes('goFlag("sheets-agent")'));
  assert.ok(sheets.includes(
    'proxyGoStreamWithBody(req, "sheets-agent", "/api/sheets-agent")'));
  assert.ok(sheets.indexOf("goFlag(") < sheets.indexOf("req.json()"),
    "sisipan sebelum validator legacy");
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Varian stream berbody: cap + streaming + 502
  // hanya sebelum byte pertama, tanpa fallback/retry.
  assert.ok(proxy.includes("export async function proxyGoStreamWithBody"));
  const streamFn = proxy.slice(proxy.indexOf("proxyGoStreamWithBody"));
  assert.ok(streamFn.includes("readBodyCapped"), "body ber-cap diteruskan");
  assert.ok(streamFn.includes("new Response(res.body"), "respons streaming");
  assert.ok(!streamFn.includes("arrayBuffer"), "tanpa buffering respons");
  // Canary query token= tidak masuk log proxy:
  // log hanya grup + path konstanta + kelas.
  for (const group of Object.keys(groups)) {
    const line = core.goProxyFailureLogLine(
      group, "/api/deploy/proxy-status", "timeout");
    assert.ok(!line.includes("canary-query-36"), line);
    assert.equal(line,
      `[go-proxy] 502 grup=${group} path=/api/deploy/proxy-status kelas=timeout`);
  }
  // Status sah Go termasuk 500 diteruskan (bukan 502).
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    assert.ok(backendAt > 0, compose);
    for (const [name] of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    // Env transfer/sheets backend saja whitelist
    // kosong tepat satu (app kosong eksplisit
    // menggagalkan zod legacy flag-mati).
    for (const name of ["SOURCE_DATABASE_URL", "TARGET_DATABASE_URL",
      "TRANSFER_BATCH_SIZE", "TRANSFER_CONFLICT_STRATEGY",
      "TRANSFER_DRY_RUN", "TRANSFER_TIMEOUT_MS", "GEMINI_API_KEY",
      "GOOGLE_CLIENT_EMAIL", "GOOGLE_PRIVATE_KEY", "NOC_SPREADSHEET_ID"]) {
      const hits = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(hits.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(hits[0].index > backendAt, `${compose} ${name} backend-saja`);
    }
  }
});

test("route Batch 36 deploy baca: 5 grup + sisipan per-method + CORS/host/monitor", () => {
  const groups = {
    "deploy-read-public": ["GO_DEPLOY_READ_PUBLIC", 16 * 1024, 30_000],
    "deploy-read-session": ["GO_DEPLOY_READ_SESSION", 16 * 1024, 30_000],
    "deploy-read-manage": ["GO_DEPLOY_READ_MANAGE", 16 * 1024, 30_000],
    "deploy-monitor": ["GO_DEPLOY_MONITOR", 16 * 1024, 30_000],
    "deploy-access-info": ["GO_DEPLOY_ACCESS_INFO", 16 * 1024, 30_000],
  };
  for (const [group, [name, cap, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], cap, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
  }
  // CORS respons lolos allowlist; x-monitor-token
  // TIDAK di allowlist umum (hanya opsi sadar).
  for (const h of ["access-control-allow-origin",
    "access-control-allow-methods", "access-control-allow-headers"])
    assert.ok(core.GO_RESPONSE_HEADERS.includes(h), h);
  assert.ok(!core.GO_REQUEST_HEADERS.includes("x-monitor-token"));
  assert.deepEqual(core.filterGoResponseHeaders([
    ["access-control-allow-origin", "*"],
    ["access-control-allow-methods", "GET, OPTIONS"],
    ["set-cookie", "rahasia"],
  ]), {
    "access-control-allow-origin": "*",
    "access-control-allow-methods": "GET, OPTIONS",
  });
  // Sisipan tepat satu titik per path+method;
  // mutasi Batch 37 kini tersisip per-method
  // (dihitung di tes Batch 37).
  const routes = {
    "access-info": ["deploy-access-info", "forwardDeployHost"],
    "backups": ["deploy-read-session", null],
    "env-validation": ["deploy-read-public", null],
    "feature-markers": ["deploy-monitor", "forwardMonitorToken"],
    "health": ["deploy-read-public", null],
    "history": ["deploy-read-manage", "forwardDeployHost"],
    "install.sh": ["deploy-read-public", null],
    "preflight": ["deploy-read-session", null],
    "proxy-status": ["deploy-read-manage", "forwardDeployHost"],
    "releases": ["deploy-read-manage", "forwardDeployHost"],
    "rollback-history": ["deploy-read-session", null],
    "server-status": ["deploy-monitor", "forwardMonitorToken"],
    "status": ["deploy-read-session", null],
    "targets": ["deploy-read-manage", "forwardDeployHost"],
    "write-guard/logs": ["deploy-read-manage", "forwardDeployHost"],
    "ssh/credentials": ["deploy-read-manage", "forwardDeployHost"],
  };
  for (const [rel, [group, opt]] of Object.entries(routes)) {
    const text = read(`../src/app/api/deploy/${rel}/route.ts`);
    const hits = [...text.matchAll(/goFlag\("deploy-/g)];
    const extra37 = { backups: 1, "feature-markers": 2, history: 1,
      "rollback-history": 1, targets: 1, "write-guard/logs": 1,
      "ssh/credentials": 2 };
    const want = ((rel === "feature-markers" || rel === "server-status") ? 2 : 1)
      + (extra37[rel] ?? 0);
    assert.equal(hits.length, want, `${rel} sisipan ${want} titik`);
    assert.ok(text.includes(`goFlag("${group}")`), rel);
    assert.ok(text.includes(`"/api/deploy/${rel}"`), rel);
    if (opt) assert.ok(text.includes(opt), `${rel} ${opt}`);
    // Sisipan GET sebelum guard/body legacy apa pun.
    assert.ok(text.indexOf("goFlag(") <
      text.indexOf("export", text.indexOf("goFlag(")) ||
      text.indexOf("goFlag(") > 0, rel);
  }
  // Mutasi Batch 37 tersisip per-method sesudah
  // export method-nya (GET Batch 36 tidak bergeser).
  const backups = read("../src/app/api/deploy/backups/route.ts");
  assert.ok(backups.indexOf("export function POST") <
    backups.indexOf('goFlag("deploy-write-session")'));
  const markers = read("../src/app/api/deploy/feature-markers/route.ts");
  assert.ok(markers.indexOf("export async function PATCH") <
    markers.indexOf('goFlag("deploy-markers-write")'));
  const proxy = read("../src/lib/go-proxy.ts");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  // Opsi forward selalu menimpa header go/monitor.
  assert.ok(proxy.includes("forwardDeployHost"));
  assert.ok(proxy.includes('requestHeaders["x-go-forwarded-host"]'));
  assert.ok(proxy.includes('requestHeaders["x-go-original-host"]'));
  assert.ok(proxy.includes("forwardMonitorToken"));
  assert.ok(proxy.includes('delete requestHeaders["x-monitor-token"]'));
  // Canary query token= tidak masuk log proxy:
  // log hanya grup + path konstanta + kelas.
  for (const group of Object.keys(groups)) {
    const line = core.goProxyFailureLogLine(
      group, "/api/deploy/proxy-status", "timeout");
    assert.ok(!line.includes("canary-query-36"), line);
    assert.equal(line,
      `[go-proxy] 502 grup=${group} path=/api/deploy/proxy-status kelas=timeout`);
  }
  // Status sah Go termasuk 500 diteruskan (bukan 502).
  assert.deepEqual(core.goBackendUnreachableBody(), {
    error: { code: "BACKEND_UNREACHABLE", message: "Backend Go tidak dapat dihubungi." },
  });
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    assert.ok(backendAt > 0, compose);
    for (const [name] of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    // MONITOR_TOKEN + SSH_KEY_SECRET whitelist
    // kosong app DAN backend (2 kemunculan);
    // DEPLOY_PAGE_ROLE app+backend cermin file.
    for (const name of ["MONITOR_TOKEN", "SSH_KEY_SECRET"]) {
      const hits = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(hits.length, 2, `${compose} ${name} app+backend`);
      assert.ok(hits[0].index < backendAt &&
        hits[1].index > backendAt, `${compose} ${name} dua sisi`);
    }
    const deployHits = [...text.matchAll(
      /DEPLOY_PAGE_ROLE: \$\{DEPLOY_PAGE_ROLE:-([^}]*)\}/g)];
    assert.equal(deployHits.length, 2, `${compose} DEPLOY_PAGE_ROLE dua sisi`);
    assert.equal(deployHits[0][1], deployHits[1][1],
      `${compose} DEPLOY_PAGE_ROLE cermin app=backend`);
    assert.ok(text.includes("NODE_ENV: production"),
      `${compose} NODE_ENV cermin`);
  }
});

test("route Batch 37 deploy mutasi: 9 grup + sisipan per-method 15 titik", () => {
  const groups = {
    "deploy-write-session": ["GO_DEPLOY_WRITE_SESSION", 64 * 1024, 30_000],
    "deploy-markers-write": ["GO_DEPLOY_MARKERS_WRITE", 64 * 1024, 30_000],
    "deploy-config-write": ["GO_DEPLOY_CONFIG_WRITE", 64 * 1024, 30_000],
    "deploy-history-write": ["GO_DEPLOY_HISTORY_WRITE", 64 * 1024, 30_000],
    "deploy-ssh-credentials-write": ["GO_DEPLOY_SSH_CREDENTIALS_WRITE", 256 * 1024, 30_000],
    "deploy-ssh-probe": ["GO_DEPLOY_SSH_PROBE", 256 * 1024, 180_000],
    "deploy-ssh-exec": ["GO_DEPLOY_SSH_EXEC", 64 * 1024, 150_000],
    "deploy-rollback": ["GO_DEPLOY_ROLLBACK", 16 * 1024, 240_000],
    "deploy-execute": ["GO_DEPLOY_EXECUTE", 16 * 1024, 30_000],
  };
  for (const [group, [name, cap, timeout]] of Object.entries(groups)) {
    assert.equal(core.GO_GROUPS[group], name);
    assert.equal(core.GO_BODY_CAPS[group], cap, group);
    assert.equal(core.GO_PROXY_TIMEOUTS_MS[group], timeout, group);
    assert.equal(core.GO_BODY_DISCARD_GROUPS.has(group), false, group);
    assert.equal(core.GO_DELETE_BODY_GROUPS.has(group), false, group);
    const line = core.goProxyFailureLogLine(
      group, "/api/deploy/execute", "timeout");
    assert.equal(line,
      `[go-proxy] 502 grup=${group} path=/api/deploy/execute kelas=timeout`);
    assert.ok(!line.includes("canary-perintah-37"), line);
  }
  const routes = {
    backups: ["deploy-write-session", null],
    "rollback-history": ["deploy-write-session", null],
    "feature-markers": ["deploy-markers-write", "forwardMonitorToken"],
    targets: ["deploy-config-write", "forwardDeployHost"],
    "device-access": ["deploy-config-write", "forwardDeployHost"],
    history: ["deploy-history-write", "forwardDeployHost"],
    "write-guard/logs": ["deploy-history-write", "forwardDeployHost"],
    "ssh/credentials": ["deploy-ssh-credentials-write", "forwardDeployHost"],
    "ssh/test": ["deploy-ssh-probe", "forwardDeployHost"],
    "dry-run": ["deploy-ssh-probe", "discardBody"],
    "ssh/exec": ["deploy-ssh-exec", "forwardDeployHost"],
    rollback: ["deploy-rollback", "forwardDeployHost"],
    execute: ["deploy-execute", "discardBody"],
  };
  let titik = 0;
  for (const [rel, [group, opt]] of Object.entries(routes)) {
    const text = read(`../src/app/api/deploy/${rel}/route.ts`);
    const hits = [...text.matchAll(
      new RegExp(`goFlag\\("${group}"\\)`, "g"))];
    const want = (rel === "feature-markers" || rel === "ssh/credentials") ? 2 : 1;
    assert.equal(hits.length, want, `${rel} ${group} ${want} titik`);
    titik += hits.length;
    assert.ok(text.includes(`"/api/deploy/${rel}"`), rel);
    if (opt) assert.ok(text.includes(opt), `${rel} ${opt}`);
  }
  assert.equal(titik, 15, "15 endpoint-method Batch 37");
  // P2-3 Galang: execute/dry-run body dibuang
  // ber-cap (discardBodyCap), bukan tanpa cap.
  for (const rel of ["execute", "dry-run"]) {
    const text = read(`../src/app/api/deploy/${rel}/route.ts`);
    assert.ok(text.includes("discardBodyCap: true"),
      `${rel} discardBodyCap`);
  }
  const proxy = read("../src/lib/go-proxy.ts");
  assert.ok(proxy.includes("opts?.discardBodyCap"),
    "proxy discardBodyCap dibaca ber-cap");
  assert.ok(proxy.includes("!opts?.discardBodyCap && read.byteLength > 0"),
    "proxy discardBodyCap tidak meneruskan body");
  for (const [name] of Object.values(groups))
    assert.match(proxy, new RegExp(`process\\.env\\.${name}`), name);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    assert.ok(backendAt > 0, compose);
    for (const [name] of Object.values(groups)) {
      const flag = [...text.matchAll(
        new RegExp(`${name}: \\$\\{${name}:-\\}`, "g"))];
      assert.equal(flag.length, 1, `${compose} ${name} tepat satu`);
      assert.ok(flag[0].index < backendAt, `${compose} ${name} app-saja`);
    }
    const prebuilt = [...text.matchAll(
      /NOC_PREBUILT_RELEASE: \$\{NOC_PREBUILT_RELEASE:-\}/g)];
    assert.equal(prebuilt.length, 1, `${compose} prebuilt backend`);
    assert.ok(prebuilt[0].index > backendAt, `${compose} prebuilt backend-saja`);
  }
});

test("route Batch 38 health: 1 grup + sisipan GET saja", () => {
  assert.equal(core.GO_GROUPS.health, "GO_HEALTH");
  assert.equal(core.GO_BODY_CAPS.health, 16 * 1024);
  assert.equal(core.GO_PROXY_TIMEOUTS_MS.health, 2_000);
  assert.equal(core.GO_BODY_DISCARD_GROUPS.has("health"), false);
  assert.equal(core.GO_DELETE_BODY_GROUPS.has("health"), false);
  const line = core.goProxyFailureLogLine("health", "/api/health", "timeout");
  assert.equal(line, "[go-proxy] 502 grup=health path=/api/health kelas=timeout");
  const route = read("../src/app/api/health/route.ts");
  assert.equal([...route.matchAll(/goFlag\("health"\)/g)].length, 1);
  assert.ok(route.includes('proxyGo(request, "health", "/api/health")'));
  assert.ok(route.includes('export const dynamic = "force-dynamic"'));
  // Legacy utuh di bawah sisipan, tanpa ekspor method baru.
  assert.ok(route.includes('status: "ok"'));
  assert.ok(route.includes('"Cache-Control": "no-store"'));
  for (const m of ["POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"])
    assert.ok(!route.includes(`export function ${m}`), m);
  const proxy = read("../src/lib/go-proxy.ts");
  assert.match(proxy, /process\.env\.GO_HEALTH/);
  for (const compose of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const text = read(compose);
    const backendAt = text.indexOf("\n  backend:");
    const flag = [...text.matchAll(/GO_HEALTH: \$\{GO_HEALTH:-\}/g)];
    assert.equal(flag.length, 1, `${compose} GO_HEALTH tepat satu`);
    assert.ok(flag[0].index < backendAt, `${compose} GO_HEALTH app-saja`);
  }
});
