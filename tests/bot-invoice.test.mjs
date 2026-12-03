import test from "node:test";
import assert from "node:assert/strict";
import {
  contactPhoneFromDetail,
  dateLabel,
  monthLabel,
  noticeKey,
  noticeKind,
  planNotices,
} from "../src/lib/bot/invoice.ts";

// 2026-12-17 10:00 WIB = 03:00 UTC.
const NOW = new Date("2026-12-17T03:00:00Z");
const inv = (o = {}) => ({
  invoiceCode: "INV1",
  custId: "budi01",
  custName: "BUDI SANTOSO",
  periode: "2026-11-20",
  dueDate: "2026-12-20",
  amount: 150000,
  remainingAmount: 150000,
  status: "unpaid",
  customerStatus: "Active",
  payDate: null,
  payMethod: null,
  phones: ["081234567890"],
  ...o,
});

test("pengingat: H-3 s.d. hari jatuh tempo, sekali per nomor", () => {
  assert.equal(noticeKind(inv(), NOW), "reminder", "jatuh tempo 3 hari lagi");
  assert.equal(noticeKind(inv({ dueDate: "2026-12-17" }), NOW), "reminder", "hari ini (H-3 terlewat) tetap diingatkan");
  assert.equal(noticeKind(inv({ dueDate: "2026-12-21" }), NOW), null, "4 hari lagi: belum");
  assert.equal(noticeKind(inv({ dueDate: "2026-12-16" }), NOW), null, "lewat jatuh tempo: bukan pengingat H-3");
  assert.equal(noticeKind(inv({ remainingAmount: 0 }), NOW), null);
  assert.equal(noticeKind(inv({ customerStatus: "Cuti" }), NOW), null, "pelanggan cuti tidak ditagih");
  assert.equal(noticeKind(inv({ customerStatus: "Terminate" }), NOW), null);
  assert.equal(noticeKind(inv({ customerStatus: "Isolir" }), NOW), "reminder");
  assert.equal(noticeKind(inv({ dueDate: "20/12/2026" }), NOW), null, "format tanggal asing: tidak ditebak");
});

test("bukti lunas hanya untuk pembayaran baru (≤ 2 hari), bukan riwayat lama", () => {
  assert.equal(noticeKind(inv({ status: "paid", payDate: "2026-12-17" }), NOW), "paid");
  assert.equal(noticeKind(inv({ status: "paid", payDate: "2026-12-15" }), NOW), "paid");
  assert.equal(noticeKind(inv({ status: "paid", payDate: "2026-12-14" }), NOW), null);
  assert.equal(noticeKind(inv({ status: "paid", payDate: null }), NOW), null);
  assert.equal(noticeKind(inv({ status: "partial", remainingAmount: 50000 }), NOW), "reminder", "bayar sebagian: sisa diingatkan");
});

test("planNotices: nomor dinormalisasi & digabung, yang sudah terkirim dilewati, hanya jam 08-20 WIB", () => {
  const list = [inv({ phones: ["081234567890", "6281234567890", "+62 812-3456-7890", "", "12345", "6289999999999"] })];
  const out = planNotices(list, new Set(), NOW, true);
  assert.deepEqual(out.map((n) => n.phone), ["6281234567890", "6289999999999"]);
  assert.match(out[0].caption, /Halo Kak Budi[\s\S]*November 2026[\s\S]*Rp150\.000[\s\S]*20 Desember 2026[\s\S]*SUDAH BAYAR/);
  assert.match(out[0].caption, /cara bayar ada di gambar/);
  assert.match(planNotices(list, new Set(), NOW, false)[0].caption, /cara bayar ketik \*ADMIN\*/);
  const sent = new Set([noticeKey("INV1", "reminder", "6281234567890")]);
  assert.deepEqual(planNotices(list, sent, NOW, true).map((n) => n.phone), ["6289999999999"]);
  assert.deepEqual(planNotices(list, new Set(), new Date("2026-12-17T13:30:00Z"), true), [], "20.30 WIB: tunggu besok pagi");
  assert.deepEqual(planNotices(list, new Set(), new Date("2026-12-17T00:30:00Z"), true), [], "07.30 WIB");
  const paid = planNotices([inv({ status: "paid", payDate: "2026-12-17", remainingAmount: 0 })], new Set(), NOW, true);
  assert.equal(paid[0].kind, "paid");
  assert.match(paid[0].caption, /Pembayaran Diterima[\s\S]*Rp150\.000[\s\S]*LUNAS/);
});

test("nomor HP dari detail RunsNet: hanya label kontak, NIK tidak pernah terambil", () => {
  const row = (label, value) => `<div class="col"><b>${label}</b></div><div class="col">: ${value}</div>`;
  const html = row("NIK", "6271012345678901") + row("Password PPPoE", "081299998888") + row("No. HP", "0812-3456-7890 / 0813 1111 2222");
  assert.equal(contactPhoneFromDetail(html), "6281234567890");
  assert.equal(contactPhoneFromDetail(row("NIK", "6281234567890")), null, "nilai mirip nomor di label NIK diabaikan");
  assert.equal(contactPhoneFromDetail(row("WhatsApp", "<a href='#'>+62 813 1111 2222</a>")), "6281311112222");
  assert.equal(contactPhoneFromDetail(row("Telepon", "-")), null);
});

test("label tanggal & bulan Indonesia", () => {
  assert.equal(dateLabel("2026-12-05"), "5 Desember 2026");
  assert.equal(monthLabel("2026-01-20"), "Januari 2026");
  assert.equal(dateLabel(null), "-");
});
