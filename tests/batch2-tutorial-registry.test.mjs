import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const { PAGE_TIPS_REGISTRY } =
  await import("../src/lib/dashboard/page-tips-data.ts");
const embedded = JSON.parse(
  readFileSync(
    new URL(
      "../backend/internal/httpapi/tutorial_registry.json",
      import.meta.url,
    ),
    "utf8",
  ),
);

test("registry JSON embed Go identik PAGE_TIPS_REGISTRY TS (anti-drift)", () => {
  const fromTs = Object.values(PAGE_TIPS_REGISTRY);
  assert.equal(fromTs.length, 16);
  assert.equal(embedded.length, 16);
  // Urutan deklarasi + isi persis.
  assert.deepEqual(
    embedded.map((tip) => tip.pagePath),
    fromTs.map((tip) => tip.pagePath),
  );
  assert.deepEqual(embedded, JSON.parse(JSON.stringify(fromTs)));
});
