import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const core = await import("../src/lib/fase1-proxy-core.ts");
const read = (p) => readFileSync(new URL(p, import.meta.url), "utf8");

test('flag hanya menyala untuk nilai persis "1" (fail-closed)', () => {
  assert.equal(core.fase1FlagEnabled("1"), true);
  for (const v of [undefined, "", "0", "true", "yes", " 1", "1 ", "01"])
    assert.equal(core.fase1FlagEnabled(v), false, JSON.stringify(v));
});

test("peta grup -> nama flag env", () => {
  assert.deepEqual(core.FASE1_GROUPS, {
    setup: "FASE1_GO_SETUP",
    audit: "FASE1_GO_AUDIT",
    netflow: "FASE1_GO_NETFLOW",
    latency: "FASE1_GO_LATENCY",
    metrics: "FASE1_GO_METRICS",
    traffic: "FASE1_GO_TRAFFIC",
  });
});

test("peta endpoint -> path internal persis + timeout proxy", () => {
  const paths = Object.fromEntries(
    Object.entries(core.FASE1_ENDPOINTS).map(([k, v]) => [k, v.path]),
  );
  assert.deepEqual(paths, {
    setup: "/internal/fase1/setup/status",
    audit: "/internal/fase1/audit",
    auditExport: "/internal/fase1/audit/export",
    netflowFlows: "/internal/fase1/netflow/flows",
    netflowHistory: "/internal/fase1/netflow/history",
    netflowStatus: "/internal/fase1/netflow/status",
    latency: "/internal/fase1/network/latency",
    metrics: "/internal/fase1/dashboard/metrics",
    traffic: "/internal/fase1/traffic/trend",
  });
  assert.equal(core.FASE1_ENDPOINTS.setup.timeoutMs, 5000);
  assert.equal(core.FASE1_ENDPOINTS.audit.timeoutMs, 12000);
  assert.equal(core.FASE1_ENDPOINTS.auditExport.timeoutMs, 25000);
  assert.equal(core.FASE1_ENDPOINTS.netflowFlows.timeoutMs, 12000);
  assert.equal(core.FASE1_ENDPOINTS.latency.timeoutMs, 5000);
  assert.equal(core.FASE1_ENDPOINTS.metrics.timeoutMs, 12000);
  assert.equal(core.FASE1_ENDPOINTS.traffic.timeoutMs, 60000);
  assert.equal(core.FASE1_ENDPOINTS.auditExport.accept, "text/csv");
  assert.equal(core.FASE1_ENDPOINTS.audit.accept, "application/json");
  // Setiap endpoint menunjuk grup flag yang sah.
  for (const spec of Object.values(core.FASE1_ENDPOINTS))
    assert.ok(spec.group in core.FASE1_GROUPS, spec.group);
});

test("URL tujuan tidak bisa dibelokkan query pengguna", () => {
  const base = "http://backend:8080";
  assert.equal(
    core.buildFase1Url(base, "audit", "http://app/api/audit?limit=10&q=a%23b"),
    "http://backend:8080/internal/fase1/audit?limit=10&q=a%23b",
  );
  assert.equal(
    core.buildFase1Url(
      base + "/",
      "netflowFlows",
      "http://app/api/netflow?x=../admin",
    ),
    "http://backend:8080/internal/fase1/netflow/flows?x=../admin",
  );
  assert.equal(
    core.buildFase1Url(
      base,
      "traffic",
      "http://app/api/traffic?next=https://evil.example/",
    ),
    "http://backend:8080/internal/fase1/traffic/trend?next=https://evil.example/",
  );
  // Fragment tidak diteruskan; tanpa query tidak ada tanda tanya.
  assert.equal(
    core.buildFase1Url(base, "setup", "http://app/api/setup/status#frag"),
    "http://backend:8080/internal/fase1/setup/status",
  );
  assert.equal(
    core.buildFase1Url(base, "setup", "http://app/api/setup/status?a=1#frag"),
    "http://backend:8080/internal/fase1/setup/status?a=1",
  );
  // Query mentah dipertahankan apa adanya (duplikat, encoding).
  assert.equal(
    core.buildFase1Url(
      base,
      "audit",
      "http://app/api/audit?limit=1&limit=2&q=a+b%20c",
    ),
    "http://backend:8080/internal/fase1/audit?limit=1&limit=2&q=a+b%20c",
  );
});

test("allowlist header respons membuang hop-by-hop dan kredensial", () => {
  const filtered = core.filterFase1Headers([
    ["content-type", "text/csv; charset=utf-8"],
    ["Content-Disposition", 'attachment; filename="audit-log-x.csv"'],
    ["x-content-type-options", "nosniff"],
    ["x-row-count", "3"],
    ["x-is-empty", "false"],
    ["allow", "GET, HEAD"],
    ["retry-after", "5"],
    ["set-cookie", "noc_token=rahasia"],
    ["www-authenticate", "Bearer"],
    ["connection", "keep-alive"],
    ["cache-control", "private, no-store"],
    ["authorization", "Bearer tiket"],
  ]);
  assert.deepEqual(filtered, {
    "content-type": "text/csv; charset=utf-8",
    "content-disposition": 'attachment; filename="audit-log-x.csv"',
    "x-content-type-options": "nosniff",
    "x-row-count": "3",
    "x-is-empty": "false",
    allow: "GET, HEAD",
    "retry-after": "5",
  });
});

test("401/403/404/405/3xx internal adalah kegagalan proxy (502)", () => {
  // Tiket ditolak, rute internal tidak terdaftar, atau redirect internal:
  // semuanya salah konfigurasi server, bukan jawaban pengguna.
  for (const s of [401, 403, 404, 405, 301, 302, 307, 308])
    assert.equal(core.isFase1ProxyFailureStatus(s), true, String(s));
  // Status sah endpoint gelombang ini diteruskan apa adanya.
  for (const s of [200, 400, 409, 422, 500, 502])
    assert.equal(core.isFase1ProxyFailureStatus(s), false, String(s));
  assert.deepEqual(core.fase1BackendUnreachableBody(), {
    error: {
      code: "BACKEND_UNREACHABLE",
      message: "Backend Go tidak dapat dihubungi.",
    },
  });
});

const ROUTES = [
  ["../src/app/api/setup/status/route.ts", "setup", "setup", "withApiSession"],
  ["../src/app/api/audit/route.ts", "audit", "audit", "withApiSession"],
  [
    "../src/app/api/audit/export/route.ts",
    "audit",
    "auditExport",
    "withApiPermission",
  ],
  [
    "../src/app/api/netflow/route.ts",
    "netflow",
    "netflowFlows",
    "withApiSession",
  ],
  [
    "../src/app/api/netflow/flows/route.ts",
    "netflow",
    "netflowFlows",
    "withApiSession",
  ],
  [
    "../src/app/api/netflow/history/route.ts",
    "netflow",
    "netflowHistory",
    "withApiSession",
  ],
  [
    "../src/app/api/netflow/status/route.ts",
    "netflow",
    "netflowStatus",
    "withApiSession",
  ],
  [
    "../src/app/api/network/latency/route.ts",
    "latency",
    "latency",
    "withApiSession",
  ],
  [
    "../src/app/api/dashboard/metrics/route.ts",
    "metrics",
    "metrics",
    "withApiSession",
  ],
  ["../src/app/api/traffic/route.ts", "traffic", "traffic", "withApiSession"],
  [
    "../src/app/api/traffic/trend/route.ts",
    "traffic",
    "traffic",
    "withApiSession",
  ],
];

test("route gelombang ini: guard lama utuh, cabang flag di dalam guard", () => {
  for (const [path, group, endpoint, guard] of ROUTES) {
    const src = read(path);
    assert.ok(src.includes(guard), `${path} guard ${guard} hilang`);
    assert.ok(
      src.includes(`fase1Flag("${group}")`),
      `${path} cabang flag ${group} hilang`,
    );
    assert.ok(
      src.includes(`proxyFase1(session.user.id, "${endpoint}", request)`),
      `${path} proxy ${endpoint} hilang`,
    );
    // Cabang flag sesudah guard dibuka, bukan sebelum auth.
    assert.ok(
      src.indexOf(guard) < src.indexOf(`fase1Flag("${group}")`),
      `${path} flag harus di dalam guard`,
    );
  }
  // audit tetap session-only; audit/export tetap audit:read.
  const audit = read("../src/app/api/audit/route.ts");
  assert.ok(
    !audit.includes("withApiPermission"),
    "audit tidak boleh diperketat",
  );
  const auditExport = read("../src/app/api/audit/export/route.ts");
  assert.ok(
    auditExport.includes('withApiPermission(request, { audit: ["read"] }'),
    "audit/export harus tetap audit:read",
  );
});

test("perm internal tidak bocor ke tiket browser", () => {
  const ticket = read("../src/lib/realtime-ticket.ts");
  assert.ok(
    !ticket.includes("fase1:proxy"),
    "REALTIME_PERMS tidak boleh memuat fase1:proxy",
  );
  const proxy = read("../src/lib/fase1-proxy.ts");
  assert.ok(proxy.includes('perms: ["fase1:proxy"]'));
  assert.ok(proxy.includes("BACKEND_INTERNAL_URL"));
  assert.ok(proxy.includes("X-Dashboard-Mode"));
  assert.ok(proxy.includes("502"));
});

test("endpoint ditunda tidak disentuh proxy fase1", () => {
  for (const path of [
    "../src/app/api/traffic/vlans/route.ts",
    "../src/app/api/health/route.ts",
    "../src/app/api/config/status/route.ts",
    "../src/app/api/export/route.ts",
    "../src/app/api/reports/route.ts",
    "../src/app/api/v1/audit/route.ts",
    "../src/app/api/v1/export/route.ts",
  ]) {
    assert.ok(!read(path).includes("fase1"), `${path} tidak boleh disentuh`);
  }
});

test("log 502 hanya grup/path konstanta/status, tanpa query/tiket/secret", () => {
  assert.equal(
    core.fase1ProxyFailureLogLine("auditExport", 404),
    "[fase1-proxy] 502 grup=audit path=/internal/fase1/audit/export status=404",
  );
  assert.equal(
    core.fase1ProxyFailureLogLine("traffic", "timeout"),
    "[fase1-proxy] 502 grup=traffic path=/internal/fase1/traffic/trend kelas=timeout",
  );
  const proxy = read("../src/lib/fase1-proxy.ts");
  // Setiap jalur 502 lewat backendUnreachable yang mencatat satu baris.
  assert.ok(proxy.includes("console.error(fase1ProxyFailureLogLine("));
  assert.ok(!proxy.includes("console.error(request"));
  assert.ok(!proxy.includes("console.error(token"));
  assert.ok(!proxy.includes("console.error(err"));
});

test("fetch proxy redirect manual: 3xx internal tidak diikuti", () => {
  const proxy = read("../src/lib/fase1-proxy.ts");
  assert.ok(proxy.includes('redirect: "manual"'));
  assert.ok(!proxy.includes('redirect: "follow"'));
});
