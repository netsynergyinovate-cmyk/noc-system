// Pemeriksaan bukti transfer pelanggan (hasil baca model vision di Hermes). Murni & relatif agar bisa diuji
// node --test. Lolos = bukti lunas langsung dikirim (keputusan pemilik 2026-12-04: otomatis penuh); gagal satu cek =
// diteruskan ke petugas. Bank tidak dicek langsung: yang dijaga adalah rekening tujuan, nominal pas tagihan, waktu,
// dan no. transaksi / gambar yang tidak boleh dipakai dua kali.

export const PROOF_MAX_AGE_DAYS = 7;

/** Isi struk yang dibaca model. Field yang tidak terbaca = null/"" (bukan tebakan). */
export interface ReceiptRead {
  success: boolean;
  amount: number | null;
  recipientName: string;
  recipientAccount: string;
  senderName: string;
  bank: string;
  reference: string;
  paidAt: string | null; // "YYYY-MM-DDTHH:MM" jam WIB
}

export interface BankAccount {
  accountName: string | null;
  accountNumber: string | null;
}

export interface UnpaidInvoice {
  code: string;
  remaining: number;
}

export type ProofCheck = { ok: true; invoices: string[]; paidAt: Date } | { ok: false; reasons: string[] };

const words = (s: string) => s.toUpperCase().replace(/[^A-Z]+/g, " ").trim();
const digits = (s: string) => s.replace(/\D+/g, "");

/** Waktu struk (jam WIB tanpa zona) -> Date; null bila tidak terbaca. */
export function wibToDate(v: string | null): Date | null {
  const m = v?.match(/^(\d{4}-\d{2}-\d{2})(?:[T ](\d{2}:\d{2}))?/);
  if (!m) return null;
  const d = new Date(`${m[1]}T${m[2] ?? "12:00"}:00+07:00`);
  return Number.isNaN(d.getTime()) ? null : d;
}

/** Penerima cocok bila nama (boleh terpotong, mis. "Jefri Afriansyah Mau") DAN 4 digit akhir rekening (bila terbaca) sama. */
export function recipientMatches(r: ReceiptRead, a: BankAccount): boolean {
  const name = words(r.recipientName);
  const own = words(a.accountName ?? "");
  const tail = digits(r.recipientAccount).slice(-4);
  const nameOk = name.length >= 8 && own !== "" && (own.startsWith(name) || name.startsWith(own));
  const numberOk = tail.length < 4 || (digits(a.accountNumber ?? "").endsWith(tail) && digits(a.accountNumber ?? "") !== "");
  return nameOk && numberOk;
}

/** Tagihan tertua yang jumlahnya pas dengan nominal transfer (1 bulan, 2 bulan, ...), atau null. */
export function invoicesForAmount(amount: number, unpaid: UnpaidInvoice[]): string[] | null {
  let sum = 0;
  for (let i = 0; i < unpaid.length; i++) {
    sum += unpaid[i].remaining;
    if (sum === amount) return unpaid.slice(0, i + 1).map((u) => u.code);
    if (sum > amount) return null;
  }
  return null;
}

export function checkProof(
  r: ReceiptRead,
  ctx: { accounts: BankAccount[]; unpaid: UnpaidInvoice[]; now: Date; referenceUsed: boolean },
): ProofCheck {
  const reasons: string[] = [];
  if (!r.success) reasons.push("struk tidak menyatakan transaksi berhasil");
  if (ctx.accounts.length === 0) reasons.push("rekening tujuan belum diatur di Metode bayar");
  else if (!ctx.accounts.some((a) => recipientMatches(r, a)))
    reasons.push(`penerima "${r.recipientName || "-"}" ${r.recipientAccount || ""} bukan rekening kita`.trim());
  const paidAt = wibToDate(r.paidAt);
  if (!paidAt) reasons.push("tanggal transfer tidak terbaca");
  else if (paidAt.getTime() > ctx.now.getTime() + 10 * 60_000) reasons.push("tanggal transfer di masa depan");
  else if (ctx.now.getTime() - paidAt.getTime() > PROOF_MAX_AGE_DAYS * 86_400_000)
    reasons.push(`transfer lebih dari ${PROOF_MAX_AGE_DAYS} hari lalu`);
  if (digits(r.reference).length < 6) reasons.push("no. transaksi tidak terbaca");
  else if (ctx.referenceUsed) reasons.push("no. transaksi sudah pernah dipakai");
  let invoices: string[] | null = null;
  if (!r.amount || r.amount <= 0) reasons.push("nominal tidak terbaca");
  else if (ctx.unpaid.length === 0) reasons.push("tidak ada tagihan yang belum dibayar");
  else if (!(invoices = invoicesForAmount(r.amount, ctx.unpaid)))
    reasons.push(`nominal Rp${r.amount.toLocaleString("id-ID")} tidak sama dengan tagihan`);
  return reasons.length === 0 && invoices && paidAt ? { ok: true, invoices, paidAt } : { ok: false, reasons };
}

const rp = (n: number) => `Rp${Math.round(n).toLocaleString("id-ID")}`;

/** Gagal HANYA karena nominal: bukti sah lainnya, jadi boleh digabung dengan transfer susulan / dijelaskan ke pelanggan. */
export const amountOnly = (reasons: string[]) => reasons.length > 0 && reasons.every((r) => r.startsWith("nominal Rp"));

/** Selisih ke tagihan: > 0 kurang dari tagihan tertua, < 0 lebih dari 1..n bulan yang tercakup, null = pas / tak terbaca / tanpa tagihan. */
export function amountGap(amount: number | null, unpaid: UnpaidInvoice[]): number | null {
  if (!amount || unpaid.length === 0) return null;
  if (amount < unpaid[0].remaining) return unpaid[0].remaining - amount;
  let sum = 0;
  for (const u of unpaid) {
    if (sum + u.remaining > amount) break;
    sum += u.remaining;
  }
  return sum === amount ? null : sum - amount;
}

/** Kalimat untuk pelanggan tentang selisih nominal (angka saja, tanpa alasan internal). */
export function gapText(paid: number, gap: number): string {
  return gap > 0
    ? `Transfer yang kami terima ${rp(paid)}, tagihannya ${rp(paid + gap)}, jadi masih *kurang ${rp(gap)}*. Silakan transfer kekurangannya lalu kirim buktinya di sini ya, nanti kami gabungkan otomatis.`
    : `Transfer yang kami terima ${rp(paid)}, *lebih ${rp(-gap)}* dari tagihan ${rp(paid + gap)}. Petugas kami cek dulu ya.`;
}
