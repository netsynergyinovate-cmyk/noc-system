// Tanda tangan digital invoice: QR di gambar invoice berisi /verifikasi/<kode>.<sig>, sig = HMAC rahasia server.
// Tanpa rahasia, kode verifikasi tidak bisa dibuat/ditebak, jadi invoice palsu tampil "tidak dikenali".
import { createHmac, timingSafeEqual } from "node:crypto";

const SIG_LEN = 16; // 96 bit base64url
const TOKEN = /^([A-Za-z0-9_-]{3,64})\.([A-Za-z0-9_-]{16})$/;

export const invoiceSignature = (code: string, secret: string) =>
  createHmac("sha256", secret).update(`invoice-verify:${code}`).digest("base64url").slice(0, SIG_LEN);

export const invoiceToken = (code: string, secret: string) => `${code}.${invoiceSignature(code, secret)}`;

/** Kode invoice bila tanda tangan token cocok, selain itu null. */
export function verifyInvoiceToken(token: string, secret: string): string | null {
  const m = TOKEN.exec(token);
  if (!m || !secret) return null;
  return timingSafeEqual(Buffer.from(invoiceSignature(m[1], secret)), Buffer.from(m[2])) ? m[1] : null;
}

/** Struk Kasir (tidak ada di tabel RunsNet): isinya ikut ditandatangani, token = r.<payload>.<sig>. */
export interface SignedReceipt {
  code: string;
  custName: string; // sudah disamarkan sebelum masuk token (token terbaca siapa pun yang memindai)
  amount: number;
  payDate: string; // YYYY-MM-DD
  method: string;
}
const RECEIPT = /^r\.([A-Za-z0-9_-]{8,400})\.([A-Za-z0-9_-]{16})$/;

export function receiptToken(r: SignedReceipt, secret: string) {
  const p = `r.${Buffer.from(JSON.stringify([r.code, r.custName, r.amount, r.payDate, r.method])).toString("base64url")}`;
  return `${p}.${invoiceSignature(p, secret)}`; // "r." tidak pernah muncul di kode RunsNet: tanda tangan tidak bisa ditukar
}

export function verifyReceiptToken(token: string, secret: string): SignedReceipt | null {
  const m = RECEIPT.exec(token);
  if (!m || !secret) return null;
  if (!timingSafeEqual(Buffer.from(invoiceSignature(`r.${m[1]}`, secret)), Buffer.from(m[2]))) return null;
  const [code, custName, amount, payDate, method] = JSON.parse(Buffer.from(m[1], "base64url").toString("utf8"));
  return { code, custName, amount, payDate, method };
}
