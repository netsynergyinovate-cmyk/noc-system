import "server-only";
import { and, asc, desc, eq, gt, ne, sql } from "drizzle-orm";
import { db } from "@/db";
import { botPaymentClaims, botPhones, botSessions, customers, runsnetCustomers, runsnetInvoices } from "@/db/schema";
import { amountGap, amountOnly, checkProof, gapText, invoicesForAmount, PROOF_MAX_AGE_DAYS, type ReceiptRead } from "@/lib/bot/payment-proof";
import { rupiah } from "@/lib/bot/invoice";
import { listPaymentMethods } from "./payment-methods.service";
import { receiptMessageForWa } from "./bot-invoice.service";
import { queueWaMessage } from "./wa-messages.service";
import { findCustomerByCodeAny } from "./bot.service";

// Bukti transfer dari WhatsApp (dibaca model vision di Hermes). Lolos cek = bukti lunas langsung diantrekan ke
// wa_outbox (keputusan pemilik: otomatis penuh); gagal = diteruskan ke petugas. Nomor belum terdaftar = bot
// menanyakan nama pendaftaran WiFi, dicari di database, lalu nomornya diusulkan ke daftar Verifikasi nomor.

export interface ProofReply {
  text: string;
  adminNotice?: string;
  done: boolean; // false = masih menunggu nama (state proof_name)
}

type Customer = { id: string; name: string; code: string };

const MAX_NAME_TRIES = 3;
// Kata pengantar jawaban ("atas nama pak Suyono") bukan bagian nama pendaftaran.
const NAME_FILLER = new Set(["ATAS", "NAMA", "NAMANYA", "PAK", "BAPAK", "IBU", "KAK", "MAS", "MBAK", "SAYA", "DAFTAR", "WIFI", "YANG", "DULU", "PEMASANGAN"]);
const cleanRef = (s: string) => s.toUpperCase().replace(/[^A-Z0-9]/g, "");

const customerById = async (id: string): Promise<Customer | undefined> =>
  (
    await db
      .select({ id: customers.id, name: customers.name, code: sql<string>`split_part(${customers.pppoeUsername}, '@', 1)` })
      .from(customers)
      .where(eq(customers.id, id))
  )[0];

/** Tagihan belum lunas tertua dulu, tanpa yang sudah dilunasi bukti transfer terverifikasi (RunsNet belum mencatat). */
async function unpaidOf(code: string) {
  const done = await verifiedProofInvoicesAny();
  const rows = await db
    .select({ code: runsnetInvoices.invoiceCode, remaining: runsnetInvoices.remainingAmount })
    .from(runsnetInvoices)
    .where(and(sql`lower(${runsnetInvoices.custId}) = ${code.toLowerCase()}`, ne(runsnetInvoices.status, "paid")))
    .orderBy(asc(runsnetInvoices.dueDate));
  return rows.filter((r) => r.remaining > 0 && !done.has(r.code));
}

/** Kode invoice yang sudah dilunasi bukti transfer terverifikasi: pengingat & bukti lunas RunsNet tidak dikirim lagi. */
export async function verifiedProofInvoicesAny(): Promise<Set<string>> {
  const rows = await db
    .select({ codes: botPaymentClaims.invoiceCodes })
    .from(botPaymentClaims)
    .where(eq(botPaymentClaims.status, "verified"));
  return new Set(rows.flatMap((r) => r.codes));
}

/** Bukti transfer terbaru pelanggan sejak `since` beserta statusnya dalam kalimat untuk pelanggan, atau null. */
export async function lastProofAny(customerId: string, since: Date): Promise<{ at: Date; amount: number | null; note: string } | null> {
  const [p] = await db
    .select({ at: botPaymentClaims.createdAt, amount: botPaymentClaims.amount, status: botPaymentClaims.status, reasons: botPaymentClaims.reasons, code: customers.pppoeUsername })
    .from(botPaymentClaims)
    .innerJoin(customers, eq(customers.id, botPaymentClaims.customerId))
    .where(and(eq(botPaymentClaims.customerId, customerId), gt(botPaymentClaims.createdAt, since)))
    .orderBy(desc(botPaymentClaims.createdAt))
    .limit(1);
  if (!p) return null;
  if (p.status === "verified") return { ...p, note: "Bukti itu sudah *terverifikasi* dan bukti lunasnya sudah kami kirim di chat ini. ✅" };
  const gap = amountOnly(p.reasons) ? amountGap(p.amount, await unpaidOf(p.code.split("@")[0])) : null;
  return { ...p, note: gap === null || !p.amount ? "Bukti itu sedang dicek petugas, nanti kami kabari di chat ini." : gapText(p.amount, gap) };
}

/** Periksa klaim untuk pelanggan tertentu, simpan hasilnya, dan antrekan bukti lunas bila lolos. */
async function settle(claimId: string, c: Customer, phone: string, r: ReceiptRead, userId: string, note = ""): Promise<ProofReply> {
  const ref = cleanRef(r.reference);
  const [used] = ref
    ? await db
        .select({ id: botPaymentClaims.id })
        .from(botPaymentClaims)
        .where(and(eq(botPaymentClaims.bankRef, ref), ne(botPaymentClaims.id, claimId)))
    : [];
  const accounts = (await listPaymentMethods()).filter((m) => m.kind === "bank");
  const unpaid = await unpaidOf(c.code);
  const ctx = { accounts, unpaid, now: new Date(), referenceUsed: Boolean(used) };
  let check = checkProof(r, ctx);
  // Transfer sebelumnya yang sah tapi nominalnya kurang (mis. Rp200.000 dari Rp250.000) digabung dengan bukti susulan ini.
  let merged: { id: string; amount: number | null }[] = [];
  if (!check.ok && amountOnly(check.reasons)) {
    const partials = (
      await db
        .select({ id: botPaymentClaims.id, amount: botPaymentClaims.amount, reasons: botPaymentClaims.reasons })
        .from(botPaymentClaims)
        .where(
          and(
            eq(botPaymentClaims.customerId, c.id),
            eq(botPaymentClaims.status, "review"),
            ne(botPaymentClaims.id, claimId),
            gt(botPaymentClaims.createdAt, new Date(Date.now() - PROOF_MAX_AGE_DAYS * 86_400_000)),
          ),
        )
    ).filter((p) => p.amount && amountOnly(p.reasons));
    const earlier = partials.reduce((s, p) => s + (p.amount ?? 0), 0);
    if (earlier) {
      const both = checkProof({ ...r, amount: (r.amount ?? 0) + earlier }, ctx);
      if (both.ok || amountOnly(both.reasons)) [check, merged] = [both, partials];
    }
  }
  const paid = (r.amount ?? 0) + merged.reduce((s, p) => s + (p.amount ?? 0), 0);
  const who = `${c.name} (ID ${c.code}, ${phone})`;
  const amount = r.amount ? rupiah(r.amount) : "nominal tak terbaca";
  const joined = merged.length ? ` (digabung dengan ${merged.length} bukti sebelumnya, total ${rupiah(paid)})` : "";

  if (!check.ok) {
    await db
      .update(botPaymentClaims)
      .set({ customerId: c.id, status: "review", reasons: check.reasons, bankRef: used ? null : ref || null })
      .where(eq(botPaymentClaims.id, claimId));
    // Hanya selisih nominal yang dijelaskan ke pelanggan; alasan lain (rekening, no. transaksi) urusan petugas.
    const gap = amountOnly(check.reasons) ? amountGap(paid, unpaid) : null;
    return {
      done: true,
      text: `🙏 Terima kasih, Kak ${c.name}! Bukti transfernya sudah kami terima.\n${gap === null ? "Petugas kami cek dulu sebentar ya, nanti kami kabari lewat WhatsApp ini." : gapText(paid, gap)} 😊`,
      adminNotice: `🧾 BUKTI TRANSFER perlu dicek — ${who}, ${amount} via ${r.bank || "?"}${joined}: ${check.reasons.join("; ")}.${note}`,
    };
  }

  await db
    .update(botPaymentClaims)
    .set({ customerId: c.id, status: "verified", reasons: [], bankRef: ref, invoiceCodes: check.invoices, paidAt: check.paidAt })
    .where(eq(botPaymentClaims.id, claimId));
  for (const p of merged)
    await db
      .update(botPaymentClaims)
      .set({ status: "verified", reasons: [], invoiceCodes: check.invoices, paidAt: check.paidAt })
      .where(eq(botPaymentClaims.id, p.id));
  const receipt = await receiptMessageForWa(
    {
      kind: "transfer",
      code: check.invoices[0],
      custName: c.name,
      custId: c.code,
      amount: paid,
      paidAt: check.paidAt.toISOString(),
      method: `Transfer ${r.bank}`.slice(0, 40),
      cashier: "Verifikasi otomatis",
    },
    phone,
    userId,
  );
  await queueWaMessage(userId, {
    to: phone,
    text: receipt.caption,
    media: "base64" in receipt ? { base64: receipt.base64, mime: "image/png", fileName: `bukti-lunas-${receipt.code}.png` } : undefined,
    ref: `proof:${claimId}`,
  }, { invoiceCode: check.invoices[0], invoiceKind: "transfer" });
  return {
    done: true,
    text: `✅ Terima kasih banyak, Kak ${c.name}! Pembayaran ${rupiah(paid)} sudah kami cek dan *cocok*.\n🧾 Bukti lunasnya kami kirim sebentar lagi ya. 🙏`,
    adminNotice: `✅ BUKTI TRANSFER terverifikasi otomatis — ${who}, ${amount} via ${r.bank || "?"} (no. ${ref})${joined} untuk ${check.invoices.join(", ")}. Mohon catat pembayarannya di RunsNet (isolir baru terbuka setelah tercatat).${"skip" in receipt ? ` Gambar bukti lunas gagal: ${receipt.skip}.` : ""}${note}`,
  };
}

/** Bukti transfer masuk dari WhatsApp. */
export async function handlePaymentProofAny(
  input: { phone: string; name?: string; imageHash: string; read: ReceiptRead },
  userId: string,
): Promise<ProofReply> {
  const [bound] = await db.select({ customerId: botPhones.customerId }).from(botPhones).where(eq(botPhones.phone, input.phone));
  const [claim] = await db
    .insert(botPaymentClaims)
    .values({
      phone: input.phone,
      status: bound ? "review" : "waiting_name",
      amount: input.read.amount,
      imageHash: input.imageHash,
      read: { ...input.read },
    })
    .onConflictDoNothing({ target: botPaymentClaims.imageHash })
    .returning({ id: botPaymentClaims.id });
  if (!claim) {
    const [old] = await db
      .select({ customerId: botPaymentClaims.customerId })
      .from(botPaymentClaims)
      .where(eq(botPaymentClaims.imageHash, input.imageHash));
    const p = old?.customerId ? await lastProofAny(old.customerId, new Date(0)) : null;
    return { done: true, text: `🙏 Bukti transfer ini sudah kami terima sebelumnya, Kak.${p ? `
${p.note}` : ""}
Kalau ada yang belum beres, ketik *ADMIN* ya.` };
  }

  const c = bound && (await customerById(bound.customerId));
  if (c) return settle(claim.id, c, input.phone, input.read, userId);

  const session = { phone: input.phone, state: "proof_name", data: { claimId: claim.id, tries: "0" }, updatedAt: new Date() };
  await db.insert(botSessions).values(session).onConflictDoUpdate({ target: botSessions.phone, set: session });
  return {
    done: false,
    text: `🙏 Terima kasih${input.name ? `, Kak ${input.name.slice(0, 40)}` : ", Kak"}! Bukti transfernya sudah kami terima.\nNomor ini belum terdaftar di sistem kami. Boleh tahu *nama yang didaftarkan untuk WiFi* waktu pemasangan dulu? (atau *ID pelanggan* kalau Kakak tahu) 😊`,
  };
}

/** Cari pelanggan dari nama pendaftaran: semua kata (>= 3 huruf) ada di nama NOC atau nama RunsNet. */
async function customersByName(text: string): Promise<Customer[]> {
  const words = text
    .toUpperCase()
    .replace(/[^A-Z ]+/g, " ")
    .split(/\s+/)
    .filter((w) => w.length >= 3 && !NAME_FILLER.has(w))
    .slice(0, 5);
  if (!words.length) return [];
  const each = words.map((w) => sql`(upper(${customers.name}) like ${`%${w}%`} or upper(coalesce(${runsnetCustomers.name}, '')) like ${`%${w}%`})`);
  return db
    .select({ id: customers.id, name: customers.name, code: sql<string>`split_part(${customers.pppoeUsername}, '@', 1)` })
    .from(customers)
    .leftJoin(runsnetCustomers, sql`lower(${runsnetCustomers.custId}) = lower(split_part(${customers.pppoeUsername}, '@', 1))`)
    .where(sql.join(each, sql` and `))
    .limit(10);
}

/** Jawaban pelanggan (nomor belum terdaftar) atas pertanyaan nama pendaftaran WiFi. */
export async function proofByNameAny(phone: string, text: string, claimId: string, tries: number, userId: string): Promise<ProofReply> {
  const [claim] = await db
    .select({ read: botPaymentClaims.read, status: botPaymentClaims.status })
    .from(botPaymentClaims)
    .where(and(eq(botPaymentClaims.id, claimId), eq(botPaymentClaims.phone, phone)));
  if (!claim || claim.status !== "waiting_name") return { done: true, text: "🙏 Baik, Kak. Ada lagi yang bisa kami bantu? Ketik *MENU* ya." };
  const read = claim.read as unknown as ReceiptRead;

  const byCode = await findCustomerByCodeAny(text);
  let found: Customer[] = byCode ? [{ ...byCode, code: text.trim().toLowerCase() }] : await customersByName(text);
  // Nama kembar: pilih yang tagihannya pas dengan nominal transfer.
  if (found.length > 1 && read.amount) {
    const fits: Customer[] = [];
    for (const c of found) if (invoicesForAmount(read.amount, await unpaidOf(c.code))) fits.push(c);
    found = fits;
  }
  if (found.length === 1) {
    const c = found[0];
    return settle(
      claimId,
      c,
      phone,
      read,
      userId,
      `\n📱 Nomor ${phone} belum terdaftar, mengaku "${text.slice(0, 60)}" → ${c.name} (ID ${c.code}). Diusulkan di Telegram: Verifikasi nomor.`,
    );
  }
  if (tries + 1 < MAX_NAME_TRIES)
    return {
      done: false,
      text: `🙏 Maaf Kak, nama itu ${found.length ? "cocok dengan beberapa pelanggan" : "belum ketemu"} di data kami.\nBoleh tulis *nama lengkap* sesuai pendaftaran WiFi, atau *ID pelanggan* (ada di invoice)?`,
    };
  await db.update(botPaymentClaims).set({ status: "review", reasons: ["nama pendaftaran tidak ditemukan"] }).where(eq(botPaymentClaims.id, claimId));
  return {
    done: true,
    text: "🙏 Terima kasih, Kak. Datanya kami teruskan ke *petugas* untuk dicek manual ya, nanti kami kabari lewat WhatsApp ini. 😊",
    adminNotice: `🧾 BUKTI TRANSFER dari nomor belum terdaftar ${phone} (${read.amount ? rupiah(read.amount) : "nominal tak terbaca"} via ${read.bank || "?"}, pengirim "${read.senderName || "?"}"): nama "${text.slice(0, 60)}" tidak ditemukan / kembar. Mohon cek manual.`,
  };
}
