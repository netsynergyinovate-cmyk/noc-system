import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { classifyOnuChange } =
  await import("../src/lib/dashboard/onu-change.ts");

const cust = (over = {}) => ({
  id: "c1",
  name: "SLAMET JEGUL",
  pppoeUsername: "17060001883@runsnet.id",
  currentOnu: null,
  ...over,
});
const onu = (over = {}) => ({
  id: "o1",
  description: "ONU05/12",
  model: "CDTC 15CR",
  ...over,
});

test("tanpa sesi atau tanpa pelanggan: tidak menebak", () => {
  assert.equal(classifyOnuChange(onu(), null, null).kind, "tanpa_bukti");
  assert.equal(classifyOnuChange(onu(), "x@y", null).kind, "tanpa_bukti");
});

test("pelanggan tanpa ONU = pelanggan baru; autoSafe ikut model", () => {
  const v = classifyOnuChange(onu(), "17060001883@runsnet.id", cust());
  assert.equal(v.kind, "pelanggan_baru");
  assert.equal(v.autoSafe, true);
  const h = classifyOnuChange(
    onu({ model: "HSGQ 130W" }),
    "17060001883@runsnet.id",
    cust(),
  );
  assert.equal(h.kind, "pelanggan_baru");
  assert.equal(h.autoSafe, false);
});

test("ONU lama pelanggan offline = ONT diganti", () => {
  const v = classifyOnuChange(
    onu({ id: "new" }),
    "17060001609@runsnet.id",
    cust({
      pppoeUsername: "17060001609@runsnet.id",
      currentOnu: { id: "old", pon: 4, onu: 11, status: "offline" },
    }),
  );
  assert.equal(v.kind, "ont_diganti");
  assert.equal(v.autoSafe, true);
  assert.match(v.reason, /4\/11/);
});

test("konflik: kode nama milik PPPoE lain, atau ONU lama masih online", () => {
  const reused = classifyOnuChange(
    onu({ description: "1569-OJAN", model: "HWTC H113" }),
    "17060001813@runsnet.id",
    cust({ name: "FEBRIANTO", pppoeUsername: "17060001813@runsnet.id" }),
  );
  assert.equal(reused.kind, "konflik");
  assert.equal(reused.autoSafe, false);
  const twoOnline = classifyOnuChange(
    onu({ id: "new" }),
    "17060001883@runsnet.id",
    cust({ currentOnu: { id: "old", pon: 1, onu: 2, status: "online" } }),
  );
  assert.equal(twoOnline.kind, "konflik");
});

test("modem bekas pelanggan Terminate dipakai pelanggan baru: bukan konflik", () => {
  const v = classifyOnuChange(
    onu({ description: "1569-OJAN", model: "HWTC H113" }),
    "17060001813@runsnet.id",
    cust({ name: "FEBRIANTO", pppoeUsername: "17060001813@runsnet.id" }),
    "Terminate",
  );
  assert.equal(v.kind, "pelanggan_baru");
  assert.equal(v.autoSafe, true);
  assert.match(v.reason, /Terminate/);
  const active = classifyOnuChange(
    onu({ description: "1569-OJAN", model: "HWTC H113" }),
    "17060001813@runsnet.id",
    cust({ name: "FEBRIANTO", pppoeUsername: "17060001813@runsnet.id" }),
    "Active",
  );
  assert.equal(active.kind, "konflik");
});
