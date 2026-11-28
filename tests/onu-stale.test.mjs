import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { findStaleOnus } = await import("../src/lib/dashboard/onu-stale.ts");

const now = new Date("2026-12-31T00:00:00Z");
const onu = (pon, n, description, status, extra = {}) => ({
  id: `${pon}/${n}`,
  oltId: "olt-1",
  ponIndex: pon,
  onuIndex: n,
  description,
  serialNumber: `AA:00:00:00:${String(pon).padStart(2, "0")}:${String(n).padStart(2, "0")}`,
  status,
  offlineSince: status === "online" ? null : "2026-12-30T00:00:00Z",
  customerPppoe: null,
  ...extra,
});
const run = (rows, offlineDays = 30) =>
  findStaleOnus(rows, { now, offlineDays });

test("ONU offline yang kodenya dipakai ONU online terpetakan = diganti (confirmed)", () => {
  const res = run([
    onu(2, 8, "1717-PPPoE Cust 17060001717", "offline"),
    onu(2, 17, "1717-PPPoE Cust 17060001717", "online", {
      customerPppoe: "17060001717@runsnet.id",
    }),
  ]);
  assert.equal(res.length, 1);
  assert.equal(res[0].id, "2/8");
  assert.deepEqual(
    { ...res[0].reasons[0] },
    {
      kind: "replaced",
      code: "1717",
      byPon: 2,
      byOnu: 17,
      byDescription: "1717-PPPoE Cust 17060001717",
      byCustomerPppoe: "17060001717@runsnet.id",
      confirmed: true,
    },
  );
});

test("nama kembar tanpa pemetaan = diganti, belum confirmed", () => {
  const res = run([
    onu(3, 10, "1396-MOHAMMAD TOHID", "offline"),
    onu(1, 1, "1396-MOHAMMAD TOHID", "online"),
  ]);
  assert.equal(res.length, 1);
  assert.equal(res[0].reasons[0].confirmed, false);
  assert.equal(res[0].reasons[0].byPon, 1);
});

test("ONU online, tanpa MAC, atau OLT lain tidak pernah jadi kandidat", () => {
  const res = run([
    onu(1, 1, "1396-A", "online"),
    onu(1, 2, "1396-A", "online"),
    onu(1, 3, "1396-A", "offline", {
      serialNumber: null,
      offlineSince: "2020-01-01T00:00:00Z",
    }),
    onu(1, 4, "1396-A", "offline", { oltId: "olt-2" }),
  ]);
  assert.deepEqual(res, []);
});

test("dua ONU offline berkode sama tanpa yang online bukan 'diganti'", () => {
  assert.deepEqual(
    run([onu(1, 1, "1500-X", "offline"), onu(1, 2, "1500-X", "los")]),
    [],
  );
});

test("offline >= N hari = tidak aktif; kurang dari N atau tanpa offline_since bukan", () => {
  const res = run(
    [
      onu(4, 7, "ONU04/07", "offline", {
        offlineSince: "2026-11-01T00:00:00Z",
      }),
      onu(4, 8, "ONU04/08", "los", { offlineSince: "2026-12-20T00:00:00Z" }),
      onu(4, 9, "ONU04/09", "offline", { offlineSince: null }),
    ],
    30,
  );
  assert.equal(res.length, 1);
  assert.equal(res[0].id, "4/7");
  assert.deepEqual(res[0].reasons, [{ kind: "inactive", days: 60 }]);
});

test("kedua alasan bisa muncul bersama; urut PON/ONU", () => {
  const res = run([
    onu(5, 9, "1642-SUCI", "offline", { offlineSince: "2026-10-01T00:00:00Z" }),
    onu(5, 20, "1642-SUCI", "online"),
    onu(1, 2, "ONU", "offline", { offlineSince: "2026-10-01T00:00:00Z" }),
  ]);
  assert.deepEqual(
    res.map((r) => r.id),
    ["1/2", "5/9"],
  );
  assert.deepEqual(
    res[1].reasons.map((r) => r.kind),
    ["replaced", "inactive"],
  );
});
