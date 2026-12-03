import test from "node:test";
import assert from "node:assert/strict";
import {
  billingCycle,
  contactPhoneFromDetail,
  dateLabel,
  monthLabel,
  noticeKey,
  noticeCaption,
  noticeKind,
  paymentMethodsText,
  periodLabel,
  planNotices,
} from "../src/lib/bot/invoice.ts";
import { invoiceToken, receiptToken, verifyInvoiceToken, verifyReceiptToken } from "../src/lib/bot/invoice-verify.ts";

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

test("tanda tangan QR: hanya token dari rahasia server yang lolos verifikasi", () => {
  const t = invoiceToken("INVRT202612000123", "rahasia-a");
  assert.equal(verifyInvoiceToken(t, "rahasia-a"), "INVRT202612000123");
  assert.equal(verifyInvoiceToken(t, "rahasia-b"), null, "rahasia lain = palsu");
  assert.equal(verifyInvoiceToken(t.replace("INVRT202612000123", "INVRT202612000124"), "rahasia-a"), null, "kode diganti = palsu");
  assert.equal(verifyInvoiceToken(t.slice(0, -1) + (t.endsWith("A") ? "B" : "A"), "rahasia-a"), null, "sig diubah = palsu");
  assert.equal(verifyInvoiceToken("INVRT202612000123", "rahasia-a"), null, "tanpa sig");
  assert.equal(verifyInvoiceToken(t, ""), null, "rahasia kosong tidak pernah lolos");
});

test("label tanggal & bulan Indonesia", () => {
  assert.equal(dateLabel("2026-12-05"), "5 Desember 2026");
  assert.equal(monthLabel("2026-01-20"), "Januari 2026");
  assert.equal(dateLabel(null), "-");
});

test("siklus tagihan dari hari aktif: aktif 12 Jan -> bayar 12 Feb untuk 12 Jan s.d. 11 Feb", () => {
  assert.deepEqual(billingCycle("2026-01-12", "2026-02-01"), { due: "2026-02-12", start: "2026-01-12", end: "2026-02-11" });
  assert.deepEqual(billingCycle("2026-01-12", "2026-01-15"), { due: "2026-02-12", start: "2026-01-12", end: "2026-02-11" }, "invoice di bulan aktif: tetap sebulan setelah aktif");
  assert.deepEqual(billingCycle("2025-10-20", "2027-01-01"), { due: "2027-01-20", start: "2026-12-20", end: "2027-01-19" }, "lintas tahun");
  assert.deepEqual(billingCycle("2026-01-31", "2026-03-01"), { due: "2026-03-31", start: "2026-02-28", end: "2026-03-30" }, "aktif tgl 31 melewati Februari");
  assert.deepEqual(billingCycle("2026-01-31", "2026-02-01"), { due: "2026-02-28", start: "2026-01-31", end: "2026-02-27" });
  assert.equal(billingCycle(null, "2026-12-01"), null, "tanpa tanggal aktif: pakai tanggal RunsNet");
  assert.equal(billingCycle("Tanggal 20", "2026-12-01"), null, "format asing: tidak ditebak");
  assert.equal(periodLabel({ periode: "2026-12-20", periodEnd: "2027-01-19" }), "20 Des 2026 – 19 Jan 2027");
  assert.equal(periodLabel({ periode: "2026-12-01", periodEnd: null }), "Desember 2026");
});

test("cara bayar jadi teks chat dari tabel yang sama dengan invoice", () => {
  assert.equal(
    paymentMethodsText([
      { kind: "bank", name: "BCA", accountNumber: "1234567890", accountName: "Net Synergy Inovate" },
      { kind: "tunai", name: "Kantor", accountNumber: null, accountName: null },
    ]),
    "• BCA (Transfer Rekening) 1234567890 a.n. Net Synergy Inovate\n• Kantor (Tunai)",
  );
  assert.equal(paymentMethodsText([]), "");
});

test("bukti lunas menyebut metode pembayaran dari RunsNet", () => {
  const c = noticeCaption(inv({ status: "paid", remainingAmount: 0, payDate: "2026-12-16", payMethod: "Transfer ke Bank BRI" }), "paid", true);
  assert.match(c, /dibayar 16 Desember 2026 via \*Transfer ke Bank BRI\*/);
  assert.doesNotMatch(noticeCaption(inv({ status: "paid", payMethod: null }), "paid", true), /via/);
});

test("token struk Kasir: isi ditandatangani, diubah/rahasia lain = palsu, tidak tertukar dengan token invoice", () => {
  const r = { code: "INV/2026/001", custName: "Budi S.", amount: 250000, payDate: "2026-12-03", method: "Cash" };
  const t = receiptToken(r, "rahasia-a");
  assert.deepEqual(verifyReceiptToken(t, "rahasia-a"), r);
  assert.equal(verifyReceiptToken(t, "rahasia-b"), null);
  const [, p, sig] = t.split(".");
  const forged = Buffer.from(JSON.stringify(["INV/2026/001", "Budi S.", 1, "2026-12-03", "Cash"])).toString("base64url");
  assert.equal(verifyReceiptToken(`r.${forged}.${sig}`, "rahasia-a"), null, "nominal diubah = palsu");
  assert.equal(verifyInvoiceToken(`${p}.${sig}`, "rahasia-a"), null);
  assert.equal(verifyReceiptToken(invoiceToken("INVRT202612000123", "rahasia-a"), "rahasia-a"), null);
});
