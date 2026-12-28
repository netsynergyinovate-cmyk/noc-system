import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";

// Perintah pengguna 28 Des 2026: trafik PON milik OLT, hanya di tab
// Trafik PON halaman OLT & Optik (/app/cpe), tidak di dashboard,
// bukan menu sendiri.
const read = (p) => readFileSync(new URL(`../${p}`, import.meta.url), "utf8");

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) walk(p, out);
    else if (/\.(tsx|ts)$/.test(name)) out.push(p);
  }
  return out;
}

test("board trafik PON hanya dipakai di cpe-board (halaman OLT)", () => {
  const srcDir = new URL("../src", import.meta.url).pathname;
  const users = walk(srcDir).filter((p) =>
    readFileSync(p, "utf8").includes("<VlanPonTrafficBoard"),
  );
  assert.deepEqual(
    users.map((p) => p.split("/src/")[1]),
    ["components/dashboard/cpe-board.tsx"],
  );
});

test("tab trafik-pon terdaftar di halaman OLT dan dashboard bersih", () => {
  const cpe = read("src/components/dashboard/cpe-board.tsx");
  assert.match(cpe, /"trafik-pon"/);
  assert.match(cpe, />\s*Trafik PON\s*</);
  const dashboard = read("src/components/dashboard/noc-dense-dashboard.tsx");
  assert.doesNotMatch(dashboard, /VlanPonTrafficBoard/);
});

test("tidak ada menu sendiri Arsip/Trafik PON di navigasi", () => {
  const nav = read("src/components/dashboard/app-nav.tsx");
  assert.doesNotMatch(nav, /Arsip Trafik|Trafik PON/);
  assert.match(nav, /OLT & Optik/);
});
