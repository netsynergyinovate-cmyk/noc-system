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
        2,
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
  // Sisipan per method sebelum guard legacy; compare Batch 22
  // tidak disisipi.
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
  assert.equal(files.compare.includes("goFlag("), false);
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
    assert.equal(src.match(/goFlag\(/g).length, 1, `${file} satu sisipan`);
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
