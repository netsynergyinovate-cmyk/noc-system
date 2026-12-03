import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { botSettingSchema, botAuditSchema, botSearchQuerySchema, botReportQuerySchema } = await import("../src/validators/bot-admin.ts");
const { planNotices } = await import("../src/lib/bot/invoice.ts");

test("pengaturan bot dari Telegram: brand & jam kirim divalidasi", () => {
  assert.equal(botSettingSchema.parse({ key: "brand", value: "  NET.SI  " }).value, "NET.SI");
  assert.equal(botSettingSchema.parse({ key: "send_hours", value: "7-21" }).value, "7-21");
  assert.throws(() => botSettingSchema.parse({ key: "send_hours", value: "20-8" }), /lebih kecil/);
  assert.throws(() => botSettingSchema.parse({ key: "send_hours", value: "8-25" }));
  assert.throws(() => botSettingSchema.parse({ key: "send_hours", value: "pagi" }), /Format jam/);
  assert.throws(() => botSettingSchema.parse({ key: "DATABASE_URL", value: "x" }), "kunci lain ditolak");
  assert.throws(() => botSettingSchema.parse({ key: "brand", value: "x".repeat(61) }));
});

test("audit Telegram: aksi berawalan tg_, detail tanpa objek bersarang", () => {
  assert.equal(botAuditSchema.parse({ action: "tg_restart_app", target: "app", detail: { telegram: "1", ok: true } }).action, "tg_restart_app");
  assert.throws(() => botAuditSchema.parse({ action: "restart_app", target: "app" }), /Aksi tidak valid/);
  assert.throws(() => botAuditSchema.parse({ action: "tg_x_y", target: "a", detail: { nested: { a: 1 } } }));
  assert.throws(() => botSearchQuerySchema.parse({ q: "a" }), /Minimal 2/);
  assert.deepEqual(botReportQuerySchema.parse({}), { range: "day", format: "json" });
});

test("jam kirim invoice dari pengaturan menggantikan 08-20 WIB", () => {
  const inv = {
    invoiceCode: "INV1", custId: "1", custName: "A", periode: "2026-12-01", periodEnd: null, activeDate: null,
    dueDate: "2026-12-20", amount: 100000, remainingAmount: 100000, status: "unpaid", customerStatus: "Active",
    serviceProfile: null, payDate: null, payMethod: null, phones: ["081234567890"],
  };
  const at0730 = new Date("2026-12-17T00:30:00Z"); // 07.30 WIB, H-3
  assert.equal(planNotices([inv], new Set(), at0730, true).length, 0, "bawaan 08-20: belum");
  assert.equal(planNotices([inv], new Set(), at0730, true, [7, 20]).length, 1, "7-20: sudah boleh");
});
