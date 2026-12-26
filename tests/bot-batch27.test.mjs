import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const shadow = await import("../src/lib/bot-shadow.ts");
const { botInboundSchema } = await import("../src/validators/bot.ts");
const read = (p) => readFileSync(new URL(p, import.meta.url), "utf8");

test("validator messageId opsional aditif, strict tetap", () => {
  assert.equal(botInboundSchema.parse({ phone: "6282222222222", text: "halo" }).messageId, undefined);
  assert.equal(
    botInboundSchema.parse({ phone: "6282222222222", text: "halo", messageId: "abc123" }).messageId,
    "abc123",
  );
  for (const bad of [
    { phone: "6282222222222", text: "halo", messageId: "" },
    { phone: "6282222222222", text: "halo", messageId: "x".repeat(256) },
    { phone: "6282222222222", text: "halo", messageId: 123 },
    { phone: "6282222222222", text: "halo", asing: true },
  ])
    assert.throws(() => botInboundSchema.parse(bad));
});

test('flag hanya literal "1" fail-closed', () => {
  assert.equal(shadow.botFlagEnabled("1"), true);
  for (const v of [undefined, "", "0", "true", " 1", "1 ", "01"])
    assert.equal(shadow.botFlagEnabled(v), false, JSON.stringify(v));
});

test("dedupeHash deterministik per phone+messageId, bukan hash teks", () => {
  const a = shadow.dedupeHash("6282222222222", "mid-1");
  assert.match(a, /^[a-f0-9]{64}$/);
  assert.equal(a, shadow.dedupeHash("6282222222222", "mid-1"));
  assert.notEqual(a, shadow.dedupeHash("6283333333333", "mid-1"));
  assert.notEqual(a, shadow.dedupeHash("6282222222222", "mid-2"));
});

test("sendBotShadow sukses sekali, gagal ditelan tanpa retry, cap dilewati", async () => {
  let calls = 0;
  const okFetch = async (url, init) => {
    calls++;
    assert.equal(new URL(url).pathname, "/internal/bot/shadow");
    assert.equal(init.headers.authorization, "Bearer kunci-sintetis");
    return new Response("{}", { status: 200 });
  };
  assert.equal(await shadow.sendBotShadow({
    baseUrl: "http://backend:8080", authorization: "Bearer kunci-sintetis",
    payload: { a: 1 }, fetchImpl: okFetch,
  }), true);
  assert.equal(calls, 1);

  calls = 0;
  const failFetch = async () => { calls++; throw new Error("backend mati"); };
  assert.equal(await shadow.sendBotShadow({
    baseUrl: "http://backend:8080", authorization: "Bearer x",
    payload: { a: 1 }, fetchImpl: failFetch,
  }), false);
  assert.equal(calls, 1, "tanpa retry");

  calls = 0;
  assert.equal(await shadow.sendBotShadow({
    baseUrl: "http://backend:8080", authorization: "Bearer x",
    payload: { big: "x".repeat(shadow.BOT_SHADOW_CAP_BYTES) },
    fetchImpl: async () => { calls++; return new Response("{}"); },
  }), false);
  assert.equal(calls, 0, "payload di atas cap tidak dikirim");
});

test("tap hanya api-key + BACKEND_INTERNAL_URL eksplisit + bukan state rahasia", () => {
  const base = {
    flag: "1",
    authorization: "Bearer noc_sintetis27",
    internalUrl: "http://backend:8080",
    sessionState: "idle",
  };
  assert.equal(shadow.botShadowTapTarget(base), "http://backend:8080");
  assert.equal(shadow.isApiKeyAuthorization("Bearer noc_abc"), true);
  for (const bad of [
    { ...base, flag: "" },
    { ...base, flag: "true" },
    { ...base, authorization: "Bearer eyJhbGciOiJIUzI1NiJ9.sesi-admin" },
    { ...base, authorization: "noc_abc" },
    { ...base, authorization: "Bearer noc_" },
    { ...base, authorization: null },
    { ...base, authorization: undefined },
    { ...base, internalUrl: undefined },
    { ...base, internalUrl: "" },
    { ...base, internalUrl: "   " },
    { ...base, sessionState: "wifi_pass" },
    { ...base, sessionState: "wifi_confirm" },
  ])
    assert.equal(shadow.botShadowTapTarget(bad), null, JSON.stringify(bad));
});

test("sendBotShadow mempertahankan prefix path baseUrl", async () => {
  let seen = "";
  const ok = await shadow.sendBotShadow({
    baseUrl: "http://backend:8080/prefix/",
    authorization: "Bearer noc_sintetis27",
    payload: { a: 1 },
    fetchImpl: async (url) => { seen = String(url); return new Response("{}"); },
  });
  assert.equal(ok, true);
  assert.equal(seen, "http://backend:8080/prefix/internal/bot/shadow");
});

test("sisipan service: dedupe klaim sebelum runBot, shadow fire-and-forget sesudah hasil", () => {
  const svc = read("../src/services/bot.service.ts");
  assert.match(svc, /botFlagEnabled\(process\.env\.GO_BOT_DEDUPE\) && input\.messageId/);
  assert.match(svc, /botShadowTapTarget\(\{/);
  assert.match(svc, /internalUrl: process\.env\.BACKEND_INTERNAL_URL/);
  assert.ok(!svc.includes("appEnv.BACKEND_INTERNAL_URL"), "tap tidak jatuh ke fallback BACKEND_URL");
  assert.ok(svc.indexOf("claimDedupe(claimHash") < svc.indexOf("await runBot"), "klaim sebelum runBot");
  // M1 fencing: complete/release bersyarat owner_token pemilik klaim.
  assert.equal(svc.match(/eq\(botInboundDedupe\.ownerToken, claimToken\)/g)?.length, 2);
  assert.match(svc, /ownerToken, action: null/);
  // M2 preReads pra-keputusan + payload tanpa messageId.
  assert.match(svc, /preReads: \{/);
  assert.match(svc, /prePhones\.set\(customerId/);
  assert.match(svc, /prePending\.set\(phone/);
  assert.ok(!svc.includes("messageId: input.messageId"), "messageId tidak ikut payload shadow");
  assert.match(svc, /return \{ action: "mute" \}/);
  assert.match(svc, /void sendBotShadow\(/);
  assert.ok(svc.indexOf("void sendBotShadow") > svc.indexOf("await runBot"), "tap sesudah legacy");
  // Tanpa messageId / flag mati nol cabang dedupe: syarat gabungan di atas.
  const route = read("../src/app/api/bot/inbound/route.ts");
  assert.match(route, /cpe: \["manage"\]/);
  assert.match(route, /authorization: request\.headers\.get\("authorization"\)/);
});

test("compose whitelist: dedupe app-saja, shadow app+backend, kosong bawaan", () => {
  for (const file of ["../compose.yaml", "../compose.coolify.yaml"]) {
    const s = read(file);
    assert.equal(s.match(/GO_BOT_DEDUPE: \$\{GO_BOT_DEDUPE:-\}/g)?.length, 1, file);
    assert.equal(s.match(/GO_BOT_SHADOW: \$\{GO_BOT_SHADOW:-\}/g)?.length, 2, file);
  }
  // 0 endpoint publik: tidak ada grup proxy baru untuk bot inbound/shadow.
  const core = read("../src/lib/go-proxy-core.ts");
  assert.ok(!core.includes("GO_BOT_DEDUPE") && !core.includes("GO_BOT_SHADOW"));
});
