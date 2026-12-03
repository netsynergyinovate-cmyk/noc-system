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
  periode: string | null;
  dueDate: string | null; // YYYY-MM-DD
  amount: number;
  remainingAmount: number;
  status: string; // unpaid | partial | paid
  customerStatus: string | null; // status RunsNet: Active, Isolir, Cuti, Terminate
  payDate: string | null; // pembayaran terbaru invoice ini (YYYY-MM-DD)
  payMethod: string | null;
  phones: string[]; // mentah: kontak RunsNet + nomor DAFTAR NOMOR
}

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

// Label kontak di detail RunsNet ("No HP", "Telepon", "WhatsApp", ...). NIK/sandi tidak pernah cocok.
const CONTACT_LABEL = /\b(hp|handphone|telp|telepon|phone|whatsapp|wa|kontak|contact)\b/i;

/**
 * Nomor HP pelanggan (62xxx) dari HTML detail RunsNet ("label: nilai"), atau null.
 * Hanya label kontak DAN nilai berbentuk nomor HP Indonesia; nilai lain di halaman itu dibuang.
 */
export function contactPhoneFromDetail(html: string): string | null {
  for (const m of html.matchAll(/<b>([^<]+)<\/b>\s*<\/div>\s*<div[^>]*>\s*:?\s*([\s\S]*?)<\/div>/g)) {
    if (!CONTACT_LABEL.test(m[1])) continue;
    const value = m[2].replace(/<[^>]+>/g, " ").replace(/^\s*:\s*/, "");
    for (const part of value.split(/[,/;]|\s{2,}/)) {
      const phone = normalizePhone(part.trim());
      if (phone) return phone;
    }
  }
  return null;
}

/** Label "<b>...</b>" di HTML detail (tanpa nilainya), untuk diagnosis bila tidak ada nomor yang terbaca. */
export const detailLabels = (html: string) =>
  [...html.matchAll(/<b>([^<]+)<\/b>\s*<\/div>/g)].map((m) => m[1].trim());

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
  return due >= today && due <= wibDate(now, REMINDER_DAYS) ? "reminder" : null;
}

export function noticeCaption(inv: NoticeInvoice, kind: NoticeKind, hasPaymentInfo: boolean): string {
  const name = inv.custName.trim().split(/\s+/)[0] ?? "";
  const hi = `Halo Kak ${name ? name.charAt(0).toUpperCase() + name.slice(1).toLowerCase() : ""}`.trim();
  if (kind === "paid")
    return (
      `✅ *Pembayaran Diterima*\n${hi}, terima kasih! 🙏 Tagihan internet periode *${monthLabel(inv.periode)}* ` +
      `sebesar *${rupiah(inv.amount)}* sudah *LUNAS*.\nBukti lunasnya ada di gambar ya. 😊`
    );
  return (
    `🧾 *Pengingat Tagihan*\n${hi}, tagihan internet periode *${monthLabel(inv.periode)}* sebesar *${rupiah(inv.remainingAmount)}* ` +
    `jatuh tempo *${dateLabel(inv.dueDate)}*.\n` +
    (hasPaymentInfo ? "Rincian dan cara bayar ada di gambar ya. " : "Rincian ada di gambar; untuk cara bayar ketik *ADMIN* ya. ") +
    "\n\nSudah bayar? Balas *SUDAH BAYAR* ya, Kak. Terima kasih 🙏"
  );
}

/** Invoice yang harus dikirim sekarang ke tiap nomor, tanpa yang sudah terkirim (`sent` berisi noticeKey). */
export function planNotices(invoices: NoticeInvoice[], sent: Set<string>, now: Date, hasPaymentInfo: boolean): InvoiceNotice[] {
  const hour = new Date(now.getTime() + WIB_MS).getUTCHours();
  if (hour < SEND_HOURS[0] || hour >= SEND_HOURS[1]) return [];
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
