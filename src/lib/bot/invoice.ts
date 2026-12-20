// Invoice WhatsApp pelanggan: pengingat H-3 sebelum jatuh tempo dan bukti lunas setelah RunsNet mencatat
// pembayaran. Murni (tanpa DB) supaya aturan kirim bisa diuji; data dari runsnet_invoices/runsnet_payments.
// "Lunas" hanya dari catatan pembayaran RunsNet, bukan dari pengakuan pelanggan (SUDAH BAYAR tetap ke petugas).

import { normalizePhone } from "../dashboard/whatsapp.ts";

export const REMINDER_DAYS = 3;
// Bukti lunas hanya untuk pembayaran yang baru tercatat (hari ini s.d. 2 hari lalu), bukan riwayat lama.
export const PAID_LOOKBACK_DAYS = 2;
// Jam kirim WIB [mulai, selesai): pelanggan tidak dikirimi invoice tengah malam.
export const SEND_HOURS: [number, number] = [8, 20];

export type NoticeKind = "reminder" | "paid";

export interface NoticeInvoice {
  invoiceCode: string;
  custId: string;
  custName: string;
  periode: string | null; // awal periode layanan yang ditagih (lihat billingCycle)
  activeDate?: string | null; // tanggal aktif RunsNet, dasar siklus tagihan
  periodEnd?: string | null; // akhir periode layanan; kosong = periode ditampilkan per bulan
  dueDate: string | null; // YYYY-MM-DD
  amount: number;
  remainingAmount: number;
  status: string; // unpaid | partial | paid
  customerStatus: string | null; // status RunsNet: Active, Isolir, Cuti, Terminate
  serviceProfile?: string | null; // paket RunsNet, untuk baris tagihan di gambar
  payDate: string | null; // pembayaran terbaru invoice ini (YYYY-MM-DD)
  payMethod: string | null;
  phones: string[]; // mentah: kontak RunsNet + nomor DAFTAR NOMOR
}

// Cara bayar dari tabel payment_methods (dikelola di halaman Billing). Label dipakai UI dan gambar invoice.
export const PAYMENT_KIND_LABEL = { bank: "Transfer Rekening", tunai: "Tunai" } as const;
export interface PaymentMethod {
  kind: keyof typeof PAYMENT_KIND_LABEL;
  name: string;
  accountNumber: string | null;
  accountName: string | null;
}

/** Cara bayar sebagai teks chat (jawaban "TAGIHAN"/cara bayar bot), sumbernya sama dengan tabel di gambar invoice. */
export const paymentMethodsText = (methods: PaymentMethod[]) =>
  methods
    .map((m) => `• ${m.name} (${PAYMENT_KIND_LABEL[m.kind]})${m.accountNumber ? ` ${m.accountNumber}` : ""}${m.accountName ? ` a.n. ${m.accountName}` : ""}`)
    .join("\n");

export interface InvoiceNotice {
  invoiceCode: string;
  kind: NoticeKind;
  phone: string;
  caption: string;
}

const WIB_MS = 7 * 3600_000;
const DAY_MS = 86_400_000;
const ISO_DATE = /^\d{4}-\d{2}-\d{2}/;
const MONTHS = ["Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"];

export const wibDate = (now: Date, addDays = 0) => new Date(now.getTime() + WIB_MS + addDays * DAY_MS).toISOString().slice(0, 10);
export const rupiah = (n: number) => `Rp${Math.round(n).toLocaleString("id-ID")}`;
export const noticeKey = (invoiceCode: string, kind: NoticeKind, phone: string) => `${invoiceCode}|${kind}|${phone}`;
const day = (v: string | null) => (v && ISO_DATE.test(v) ? v.slice(0, 10) : null);

/** "2026-12-25" -> "25 Desember 2026"; teks lain apa adanya. */
export function dateLabel(v: string | null): string {
  const d = day(v);
  return d ? `${Number(d.slice(8, 10))} ${MONTHS[Number(d.slice(5, 7)) - 1]} ${d.slice(0, 4)}` : (v ?? "-");
}

/** "2026-11-20" -> "November 2026". */
export function monthLabel(v: string | null): string {
  const d = day(v);
  return d ? `${MONTHS[Number(d.slice(5, 7)) - 1]} ${d.slice(0, 4)}` : (v ?? "-");
}

const ymd = (y: number, m: number, d: number) => {
  const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate(); // aktif tgl 31 -> 30/28 di bulan pendek
  return new Date(Date.UTC(y, m, Math.min(d, last))).toISOString().slice(0, 10);
};

/**
 * Siklus tagihan dari hari aktif pelanggan (keputusan pengguna 2026-12-03): aktif 12 Januari -> bayar pertama 12 Februari.
 * Jatuh tempo = hari aktif di bulan invoice RunsNet (paling cepat sebulan setelah aktif), periode layanan yang dibayar =
 * sebulan sebelum jatuh tempo s.d. sehari sebelumnya. Tanpa tanggal aktif / bulan invoice valid = null (pakai tanggal RunsNet).
 */
export function billingCycle(activeDate: string | null, periode: string | null): { due: string; start: string; end: string } | null {
  const a = day(activeDate);
  const p = day(periode);
  if (!a || !p) return null;
  const d = Number(a.slice(8, 10));
  // Bulan ke-n sejak aktif; minimal 1 (invoice di bulan aktif tetap jatuh tempo sebulan setelah aktif).
  const ay = Number(a.slice(0, 4)), am = Number(a.slice(5, 7)) - 1;
  const n = Math.max(1, (Number(p.slice(0, 4)) - ay) * 12 + Number(p.slice(5, 7)) - 1 - am);
  const due = ymd(ay, am + n, d);
  return { due, start: ymd(ay, am + n - 1, d), end: new Date(Date.parse(due) - DAY_MS).toISOString().slice(0, 10) };
}

const shortDate = (v: string) => dateLabel(v).replace(/^(\d+ \S{3})\S*/, "$1"); // "20 Desember 2026" -> "20 Des 2026"

/** "20 Des 2026 – 19 Jan 2027", atau nama bulan bila akhir periode tidak diketahui. */
export const periodLabel = (inv: Pick<NoticeInvoice, "periode" | "periodEnd">) =>
  inv.periode && inv.periodEnd && day(inv.periode) ? `${shortDate(inv.periode)} – ${shortDate(inv.periodEnd)}` : monthLabel(inv.periode);

// Label kontak di detail RunsNet ("No HP", "Telepon", "WhatsApp", ...). NIK/sandi tidak pernah cocok.
const CONTACT_LABEL = /\b(hp|handphone|telp|telepon|phone|whatsapp|wa|kontak|contact)\b/i;

/**
 * Pasangan [label, nilai HTML] di detail RunsNet. Tiga bentuk: lama "<b>label</b></div><div>: nilai</div>",
 * kartu (sejak ±Nov 2026) "<dt>label</dt><dd>nilai</dd>", dan statistik "<span>label</span><b>nilai</b>".
 */
export function detailFields(html: string): [string, string][] {
  const rows = html.matchAll(/<(b|dt)>([^<]+)<\/\1>\s*(?:<\/div>\s*<div[^>]*>|<dd[^>]*>)([\s\S]*?)<\/(?:div|dd)>/g);
  const stats = html.matchAll(/<span>([^<]+)<\/span>\s*<b>([^<]*)<\/b>/g);
  return [...[...rows].map((m): [string, string] => [m[2].trim(), m[3]]), ...[...stats].map((m): [string, string] => [m[1].trim(), m[2]])];
}

/**
 * Nomor HP pelanggan (62xxx) dari HTML detail RunsNet ("label: nilai"), atau null.
 * Hanya label kontak DAN nilai berbentuk nomor HP Indonesia; nilai lain di halaman itu dibuang.
 */
export function contactPhoneFromDetail(html: string): string | null {
  for (const [label, raw] of detailFields(html)) {
    if (!CONTACT_LABEL.test(label)) continue;
    const value = raw.replace(/<[^>]+>/g, " ").replace(/^\s*:\s*/, "");
    for (const part of value.split(/[,/;]|\s{2,}/)) {
      const phone = normalizePhone(part.trim());
      if (phone) return phone;
    }
  }
  return null;
}

/** Label di HTML detail (tanpa nilainya), untuk diagnosis bila tidak ada nomor yang terbaca. */
export const detailLabels = (html: string) => detailFields(html).map(([label]) => label);

/** Jenis invoice yang layak dikirim sekarang, atau null. */
export function noticeKind(inv: NoticeInvoice, now: Date): NoticeKind | null {
  const today = wibDate(now);
  if (inv.status === "paid") {
    const paid = day(inv.payDate);
    return paid && paid >= wibDate(now, -PAID_LOOKBACK_DAYS) && paid <= today ? "paid" : null;
  }
  const due = day(inv.dueDate);
  // Pelanggan Cuti/Terminate tidak ditagih lewat WhatsApp.
  if (!due || inv.remainingAmount <= 0 || !/^(active|isolir)$/i.test(inv.customerStatus ?? "")) return null;
  if (due >= today && due <= wibDate(now, REMINDER_DAYS)) return "reminder";
  // Isolir yang sudah lewat jatuh tempo tetap diingatkan sekali per invoice
  // (dedup bot_invoice_notices); tanpa ini mereka tidak pernah masuk daftar
  // karena jendela H-3 sudah lewat (audit 20 Des 2026: Dewi tempo 7 Des,
  // Gino tempo 18 Des). Batas 45 hari sama dengan saringan loadInvoices.
  const isolir = /^isolir$/i.test(inv.customerStatus ?? "");
  return isolir && due < today && due >= wibDate(now, -45) ? "reminder" : null;
}

export function noticeCaption(inv: NoticeInvoice, kind: NoticeKind, hasPaymentInfo: boolean): string {
  const name = inv.custName.trim().split(/\s+/)[0] ?? "";
  const hi = `Halo Kak ${name ? name.charAt(0).toUpperCase() + name.slice(1).toLowerCase() : ""}`.trim();
  if (kind === "paid")
    return (
      `✅ *Pembayaran Diterima*\n${hi}, terima kasih! 🙏 Tagihan internet periode *${periodLabel(inv)}* ` +
      `sebesar *${rupiah(inv.amount)}* sudah *LUNAS*` +
      (inv.payMethod ? ` (dibayar ${dateLabel(inv.payDate)} via *${inv.payMethod}*)` : "") +
      ".\nBukti lunasnya ada di gambar ya. 😊"
    );
  const isolir = /^isolir$/i.test(inv.customerStatus ?? "");
  return (
    `🧾 *Pengingat Tagihan${isolir ? " Isolir" : ""}*\n${hi}, tagihan internet periode *${periodLabel(inv)}* sebesar *${rupiah(inv.remainingAmount)}* ` +
    `jatuh tempo *${dateLabel(inv.dueDate)}*.` +
    (isolir ? " Internet Kakak sedang terisolir, akan dibuka kembali setelah tagihan lunas ya." : "") +
    "\n" +
    (hasPaymentInfo ? "Rincian dan cara bayar ada di gambar ya. " : "Rincian ada di gambar; untuk cara bayar ketik *ADMIN* ya. ") +
    "\n\nSudah bayar? Balas *SUDAH BAYAR* ya, Kak. Terima kasih 🙏"
  );
}

/** Invoice yang harus dikirim sekarang ke tiap nomor, tanpa yang sudah terkirim (`sent` berisi noticeKey). */
export function planNotices(
  invoices: NoticeInvoice[],
  sent: Set<string>,
  now: Date,
  hasPaymentInfo: boolean,
  hours: [number, number] = SEND_HOURS,
): InvoiceNotice[] {
  const hour = new Date(now.getTime() + WIB_MS).getUTCHours();
  if (hour < hours[0] || hour >= hours[1]) return [];
  const out: InvoiceNotice[] = [];
  for (const inv of invoices) {
    const kind = noticeKind(inv, now);
    if (!kind) continue;
    for (const phone of new Set(inv.phones.map(normalizePhone).filter(Boolean))) {
      if (sent.has(noticeKey(inv.invoiceCode, kind, phone))) continue;
      out.push({ invoiceCode: inv.invoiceCode, kind, phone, caption: noticeCaption(inv, kind, hasPaymentInfo) });
    }
  }
  return out;
}
