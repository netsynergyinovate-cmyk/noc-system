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

