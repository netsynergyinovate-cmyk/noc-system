import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { sanitizeOnuName, targetOnuName, planOnuName } =
  await import("../src/lib/dashboard/onu-name-sync.ts");

test("sanitizeOnuName sama dengan kasus Go SanitizeDescription", () => {
  // Kasus disalin dari TestSanitizeDescription (backend/internal/olt/hsgq_desc_test.go).
  const cases = [
    [`BUDI" ` + "\r\nreboot", "BUDI reboot"],
    [`a\\b`, "ab"],
    ["Ctrl\x00\x1fChars", "CtrlChars"],
    ["   Multiple    Spaces   ", "Multiple Spaces"],
    ["Valid-Name_01.Ok", "Valid-Name_01.Ok"],
    [
      "ThisNameIsWayTooLongAndExceedsThirtyTwoCharsLimit",
      "ThisNameIsWayTooLongAndExceedsTh",
    ],
    ["!@#$%^&*()", ""],
    ["TARIYO (RIYAN)", "TARIYO RIYAN"],
    ["JOSÉ", "JOS"],
  ];
  for (const [input, want] of cases) assert.equal(sanitizeOnuName(input), want);
});

test("targetOnuName: KODE-NAMA dari 4 digit terakhir PPPoE", () => {
  assert.equal(
    targetOnuName("WIDODO", "17060001115@runsnet.id"),
    "1115-WIDODO",
  );
  assert.equal(
    targetOnuName("SITI ROMITA (MAS EKO)", "17060001565@runsnet.id"),
    "1565-SITI ROMITA MAS EKO",
  );
  // dipotong 32 karakter seperti di OLT
  assert.equal(
    targetOnuName("KANTOR DESA KARANG JAYA FREE", "17060001542@runsnet.id"),
    "1542-KANTOR DESA KARANG JAYA FRE",
  );
  // username bukan angka: nama saja
  assert.equal(targetOnuName("Budi", "budi01"), "Budi");
});

test("targetOnuName: tidak menulis nama yang bukan nama orang", () => {
  assert.equal(
    targetOnuName("17060001609@runsnet.id", "17060001609@runsnet.id"),
    null,
  );
  assert.equal(targetOnuName("17060001609", "17060001609@runsnet.id"), null);
  assert.equal(targetOnuName("  ", "17060001609@runsnet.id"), null);
  assert.equal(targetOnuName("(!!)", "17060001609@runsnet.id"), null);
});

const row = (over) => ({
  onuId: "o1",
  pon: 1,
  onu: 13,
  currentName: "1103-ALDI FAREZI",
  serialNumber: "D0:5F:AF:D3:7B:9B",
  status: "online",
  customerId: "c1",
  customerName: "ALDI FAREZI",
  pppoeUsername: "17060001103@runsnet.id",
  ...over,
});

test("planOnuName: sesuai, beda, dan dasar pencocokan", () => {
  const ok = planOnuName(row({}));
  assert.equal(ok.state, "sesuai");
  assert.equal(ok.basis, "exact_name");

  const generic = planOnuName(
    row({
      currentName: "1861-PPPoE Cust 17060001861",
      customerName: "FATMAH",
      pppoeUsername: "17060001861@runsnet.id",
    }),
  );
  assert.equal(generic.state, "beda");
  assert.equal(generic.target, "1861-FATMAH");
  assert.equal(generic.basis, "name_pppoe");

  const viaMac = planOnuName(
    row({
      currentName: "ONU03/05",
      customerName: "DEDIIRAWAN",
      pppoeUsername: "17060001934@runsnet.id",
    }),
  );
  assert.equal(viaMac.state, "beda");
  assert.equal(viaMac.basis, "stored");
  assert.equal(viaMac.target, "1934-DEDIIRAWAN");

  const codeOnly = planOnuName(
    row({
      currentName: "1798",
      customerName: "SIMUN",
      pppoeUsername: "17060001798@runsnet.id",
    }),
  );
  assert.equal(codeOnly.basis, "code_suffix");
  assert.equal(codeOnly.target, "1798-SIMUN");
});

test("planOnuName: lewati bila bukti bertentangan atau nama belum ada", () => {
  const conflict = planOnuName(
    row({ currentName: "1396-MOHAMMAD TOHID", customerName: "ALDI FAREZI" }),
  );
  assert.equal(conflict.state, "lewati");
  assert.match(conflict.reason, /1396/);

  const noName = planOnuName(
    row({
      currentName: "1609-PPPoE Cust 17060001609",
      customerName: "17060001609@runsnet.id",
      pppoeUsername: "17060001609@runsnet.id",
    }),
  );
  assert.equal(noName.state, "lewati");
  assert.equal(noName.target, null);
});

test("planOnuName: label milik pelanggan Terminate boleh ditimpa", () => {
  const r = row({
    currentName: "1569-OJAN",
    customerName: "FEBRIANTO",
    pppoeUsername: "17060001813@runsnet.id",
  });
  assert.equal(planOnuName(r).state, "lewati");
  const t = planOnuName(r, "Terminate");
  assert.equal(t.state, "beda");
  assert.equal(t.target, "1813-FEBRIANTO");
});
