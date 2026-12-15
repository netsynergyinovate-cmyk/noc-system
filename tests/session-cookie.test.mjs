import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

// session.ts menarik server-only/next/db, jadi helper murni diekstrak
// dari sumbernya dan dijalankan langsung; getSession wajib memakainya.
const src = readFileSync(
  new URL("../src/lib/session.ts", import.meta.url),
  "utf8",
);
const match = src.match(
  /export function decodeSessionCookieValue[\s\S]*?\n}\n/,
);
assert.ok(match, "decodeSessionCookieValue ada di session.ts");
const decodeSessionCookieValue = new Function(
  `${match[0].replace("export function", "function").replace(": string", "").replace(": string | null", "")}; return decodeSessionCookieValue;`,
)();

test("cookie persen-malformed -> null, bukan URIError/500", () => {
  for (const value of ["%", "%zz", "%E0%A4%A", "abc%2", "%u1234"])
    assert.equal(decodeSessionCookieValue(value), null, value);
});

test("nilai sah ter-decode, + tetap +", () => {
  assert.equal(decodeSessionCookieValue("abc.def.ghi"), "abc.def.ghi");
  assert.equal(decodeSessionCookieValue("a%20b"), "a b");
  assert.equal(decodeSessionCookieValue("a+b"), "a+b");
  assert.equal(decodeSessionCookieValue("%E2%9C%93"), "✓");
});

test("getSession memakai helper (match pertama, Bearer melewati cookie)", () => {
  assert.match(src, /token = decodeSessionCookieValue\(match\[1\]\)/);
  assert.doesNotMatch(src, /token = decodeURIComponent\(match\[1\]\)/);
});
