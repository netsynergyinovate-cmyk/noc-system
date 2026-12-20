import "server-only";
import { and, asc, desc, eq, gte, inArray, ne, or, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  botInvoiceNotices,
  botPaymentClaims,
  botPhones,
  botSessions,
  customers,
  runsnetCustomers,
  runsnetInvoices,
  runsnetPayments,
  waOutbox,
  waReceipts,
} from "@/db/schema";
import {
  billingCycle,
  noticeCaption,
  noticeKey,
  PAID_LOOKBACK_DAYS,
  planNotices,
  wibDate,
  type InvoiceNotice,
  type NoticeInvoice,
  type NoticeKind,
} from "@/lib/bot/invoice";
import { invoiceImage } from "@/lib/bot/invoice-image";
import { normalizePhone } from "@/lib/dashboard/whatsapp";
import { invoiceToken, verifyInvoiceToken } from "@/lib/bot/invoice-verify";
import { receiptCaption } from "@/lib/bot/receipt-text";
import type { WaReceipt } from "@/validators/wa-messages";
import { botBrand, getBotSettingsAny } from "./bot-admin.service";
import { appendBotReplyAny } from "./bot.service";
import { queueWaMessage } from "./wa-messages.service";
import { listPaymentMethods } from "./payment-methods.service";
import { refreshRunsnetInvoicesAny } from "./runsnet-billing.service";
import { verifiedProofInvoicesAny } from "./bot-payment.service";

const env = (k: string) => (process.env[k] ?? "").replace(/\\n/g, "\n").trim();
// Rahasia tanda tangan QR: diturunkan dari rahasia auth (selalu ada di produksi), dipisah domainnya di invoice-verify.
const verifySecret = () => env("BETTER_AUTH_SECRET");

// Cara bayar dibaca dari tabel payment_methods (halaman Billing), bukan env/RunsNet.
// Brand dari pengaturan Telegram (bot_settings), bawaan env BOT_BRAND.
export const invoiceBranding = async () => ({ brand: await botBrand(), paymentMethods: await listPaymentMethods() });

/** Alamat verifikasi untuk QR. INVOICE_PUBLIC_URL = domain yang bisa dibuka pelanggan dari HP. */
export const invoiceVerifyUrl = (invoiceCode: string) =>
  `${(env("INVOICE_PUBLIC_URL") || env("BETTER_AUTH_URL")).replace(/\/+$/, "")}/verifikasi/${invoiceToken(invoiceCode, verifySecret())}`;

// QR struk Kasir: kode "kr-<id wa_receipts>" bertanda tangan (lihat waReceipts).
const RECEIPT_PREFIX = "kr-";

/**
 * Data invoice lengkap untuk halaman verifikasi publik, atau null bila tanda tangan tidak cocok / invoice tidak ada.
 * Token tidak bisa ditebak (HMAC), jadi hanya pemegang gambar invoice yang bisa membukanya.
 * Struk Kasir dibaca dari wa_receipts; invoice RunsNet dibaca statusnya saat dipindai.
 */
export async function verifyInvoiceAny(token: string) {
  const code = verifyInvoiceToken(token, verifySecret());
  if (!code) return null;
  const brand = await botBrand();
  if (code.startsWith(RECEIPT_PREFIX)) {
    const id = code.slice(RECEIPT_PREFIX.length);
    if (!/^[0-9a-f-]{36}$/.test(id)) return null;
    const [r] = await db.select().from(waReceipts).where(eq(waReceipts.id, id)).limit(1);
    if (!r) return null;
    return {
      invoiceCode: r.code,
      custName: r.custName,
      custId: r.custId,
      packageName: r.packageName,
      periode: r.periode,
      periodEnd: r.periodEnd,
      dueDate: r.dueDate,
      amount: r.amount,
      remainingAmount: 0,
      paid: true,
      payDate: wibDate(r.paidAt),
      paidAt: r.paidAt,
      payMethod: r.method,
      cashier: r.cashier,
      source: "kasir" as const,
      brand,
    };
  }
  const [inv] = await loadInvoices(new Date(), [code]);
  if (!inv) return null;
  return {
    invoiceCode: inv.invoiceCode,
    custName: inv.custName,
    custId: inv.custId,
    packageName: inv.serviceProfile ?? null,
    periode: inv.periode,
    periodEnd: inv.periodEnd ?? null,
    dueDate: inv.dueDate,
    amount: inv.amount,
    remainingAmount: inv.remainingAmount,
    paid: inv.status === "paid",
    payDate: inv.payDate,
    paidAt: null,
    payMethod: inv.payMethod,
    cashier: null,
    source: "billing" as const,
    brand,
  };
}

/** Invoice beserta kontak & pembayaran terbaru. `codes` = invoice tertentu, selain itu kandidat kirim hari ini. */
async function loadInvoices(now: Date, codes?: string[]): Promise<NoticeInvoice[]> {
  const recentPaid = db
    .select({ code: runsnetPayments.invoiceCode })
    .from(runsnetPayments)
    .where(gte(runsnetPayments.payDate, wibDate(now, -PAID_LOOKBACK_DAYS)));
  const rows = await db
    .select({
      invoiceCode: runsnetInvoices.invoiceCode,
      custId: runsnetInvoices.custId,
      custName: runsnetInvoices.custName,
      periode: runsnetInvoices.periode,
      dueDate: runsnetInvoices.dueDate,
      amount: runsnetInvoices.amount,
      remainingAmount: runsnetInvoices.remainingAmount,
      status: runsnetInvoices.status,
      customerStatus: runsnetCustomers.status,
      serviceProfile: runsnetCustomers.serviceProfile,
      activeDate: runsnetCustomers.activeDate,
      runsnetPhone: runsnetCustomers.phone,
    })
    .from(runsnetInvoices)
    .leftJoin(runsnetCustomers, eq(runsnetCustomers.custId, runsnetInvoices.custId))
    .where(
      codes
        ? inArray(runsnetInvoices.invoiceCode, codes)
        : or(
            // Jatuh tempo dihitung dari hari aktif (billingCycle), jadi saring di noticeKind; 45 hari cukup untuk satu siklus.
            and(ne(runsnetInvoices.status, "paid"), gte(runsnetInvoices.periode, wibDate(now, -45))),
            and(eq(runsnetInvoices.status, "paid"), inArray(runsnetInvoices.invoiceCode, recentPaid)),
          ),
    );
  if (!rows.length) return [];

  const custIds = [...new Set(rows.map((r) => r.custId.toLowerCase()))];
  // Nomor DAFTAR NOMOR: pelanggan NOC yang username PPPoE-nya (tanpa @domain) = ID RunsNet.
  const linked = await db
    .select({ custId: sql<string>`lower(split_part(${customers.pppoeUsername}, '@', 1))`, phone: botPhones.phone })
    .from(botPhones)
    .innerJoin(customers, eq(customers.id, botPhones.customerId))
    .where(inArray(sql`lower(split_part(${customers.pppoeUsername}, '@', 1))`, custIds));
  const pays = await db
    .select({ code: runsnetPayments.invoiceCode, payDate: runsnetPayments.payDate, method: runsnetPayments.method })
    .from(runsnetPayments)
    .where(inArray(runsnetPayments.invoiceCode, rows.map((r) => r.invoiceCode)))
    .orderBy(desc(runsnetPayments.payDate));

  return rows.map((r) => {
    const pay = pays.find((p) => p.code === r.invoiceCode);
    const cycle = billingCycle(r.activeDate, r.periode);
    return {
      ...r,
      periode: cycle?.start ?? r.periode,
      periodEnd: cycle?.end ?? null,
      dueDate: cycle?.due ?? r.dueDate,
      payDate: pay?.payDate ?? null,
      payMethod: pay?.method ?? null,
      phones: [r.runsnetPhone ?? "", ...linked.filter((l) => l.custId === r.custId.toLowerCase()).map((l) => l.phone)],
    };
  });
}

/** Invoice WhatsApp yang harus dikirim sekarang (pengingat H-3 / bukti lunas), belum termasuk yang sudah terkirim. */
export async function pendingInvoiceNoticesAny(now = new Date()): Promise<InvoiceNotice[]> {
  // Sudah dilunasi bukti transfer terverifikasi: pengingat & bukti lunas RunsNet tidak dikirim lagi (dobel).
  const proved = await verifiedProofInvoicesAny();
  const invoices = (await loadInvoices(now)).filter((i) => !proved.has(i.invoiceCode));
  if (!invoices.length) return [];
  const sent = await db
    .select({ code: botInvoiceNotices.invoiceCode, kind: botInvoiceNotices.kind, phone: botInvoiceNotices.phone })
    .from(botInvoiceNotices)
    .where(inArray(botInvoiceNotices.invoiceCode, invoices.map((i) => i.invoiceCode)));
  const [{ paymentMethods }, { sendHours }] = await Promise.all([invoiceBranding(), getBotSettingsAny()]);
  return planNotices(invoices, new Set(sent.map((s) => noticeKey(s.code, s.kind, s.phone))), now, paymentMethods.length > 0, sendHours);
}

/** Catat invoice terkirim (sekali saja) dan masukkan keterangannya ke riwayat chat agar balasan pelanggan nyambung. */
export async function markInvoiceNoticeSentAny(invoiceCode: string, kind: NoticeKind, phone: string, caption: string) {
  const [row] = await db.insert(botInvoiceNotices).values({ invoiceCode, kind, phone }).onConflictDoNothing().returning();
  if (!row) return false;
  await db.insert(botSessions).values({ phone }).onConflictDoNothing();
  await appendBotReplyAny(phone, caption);
  return true;
}

/** Data satu invoice untuk digambar, atau null. */
export async function invoiceForImageAny(invoiceCode: string) {
  const [inv] = await loadInvoices(new Date(), [invoiceCode]);
  return inv ? { ...inv, phones: [] } : null;
}

export type BillingActivityKind = "reminder" | "paid" | "proof" | "receipt" | "message";
export interface BillingActivity {
  id: string;
  invoiceCode: string;
  kind: BillingActivityKind;
  phone: string;
  sentAt?: Date | null;
  createdAt?: Date | null;
  custId?: string | null;
  custName?: string | null;
  amount?: number | null;
  status?: string;
  detail?: string | null;
  invoiceStatus?: string | null;
  // Khusus bukti pembayaran masuk (claims).
  claimStatus?: string | null;
  reasons?: string[];
  invoiceCodes?: string[];
  paidAt?: Date | null;
  bankRef?: string | null;
}

// Nama/ID/nominal/status invoice untuk baris yang sumbernya hanya kode
// (wa_outbox): RunsNet dulu, struk Kasir bila kode tidak ada di RunsNet.
async function invoiceInfoAny(codes: string[]) {
  const uniq = [...new Set(codes.filter(Boolean))];
  const out = new Map<string, { custId: string | null; custName: string | null; amount: number | null; invoiceStatus: string | null }>();
  if (!uniq.length) return out;
  const inv = await db
    .select({ code: runsnetInvoices.invoiceCode, custId: runsnetInvoices.custId, custName: runsnetInvoices.custName, amount: runsnetInvoices.amount, invoiceStatus: runsnetInvoices.status })
    .from(runsnetInvoices)
    .where(inArray(runsnetInvoices.invoiceCode, uniq));
  for (const r of inv) out.set(r.code, r);
  const missing = uniq.filter((c) => !out.has(c));
  if (missing.length) {
    const rec = await db
      .select({ code: waReceipts.code, custId: waReceipts.custId, custName: waReceipts.custName, amount: waReceipts.amount })
      .from(waReceipts)
      .where(inArray(waReceipts.code, missing));
    for (const r of rec) out.set(r.code, { ...r, invoiceStatus: "paid" });
  }
  return out;
}

const enrichActivity = (row: BillingActivity, info: Map<string, { custId: string | null; custName: string | null; amount: number | null; invoiceStatus: string | null }>) => {
  const hit = info.get(row.invoiceCode);
  if (!hit) return row;
  return {
    ...row,
    custId: row.custId ?? hit.custId,
    custName: row.custName ?? hit.custName,
    amount: row.amount ?? hit.amount,
    invoiceStatus: row.invoiceStatus ?? hit.invoiceStatus,
  };
};

const activityKind = (text: string | null, ref: string | null): BillingActivityKind => {
  const body = (text ?? "").toLowerCase();
  if ((ref ?? "").startsWith("proof:") || body.includes("pembayaran otomatis diverifikasi")) return "proof";
  if (body.includes("bukti pembayaran resmi")) return "receipt";
  if (body.includes("pengingat tagihan") || body.includes("pengingat tagihan isolir")) return "reminder";
  if (body.includes("pembayaran diterima") || body.includes("bukti lunas")) return "paid";
  return "message";
};

const activityCode = (text: string | null, ref: string | null, fallback: string) => {
  const fromRef = (ref ?? "").replace(/^(proof|isolir):/, "");
  if (/^INV[A-Z0-9/-]{5,}$/i.test(fromRef)) return fromRef;
  return text?.match(/INV[A-Z0-9/-]{5,}/i)?.[0] ?? fallback;
};

/**
 * Antrean kirim Billing: pesan WhatsApp billing pending/failed + invoice siap
 * kirim (pengingat H-3 / bukti lunas jam kirim). Bukti pembayaran masuk ada di
 * paymentClaimsAny (tab Terima Bukti Pembayaran). Satu invoice|jenis|nomor
 * hanya tampil sekali: baris wa_outbox nyata menang atas rencana kirim.
 */
export async function billingQueueAny(): Promise<BillingActivity[]> {
  const [notices, outbox] = await Promise.all([
    pendingInvoiceNoticesAny(),
    db
      .select({
        id: waOutbox.id,
        phone: waOutbox.phone,
        text: waOutbox.text,
        ref: waOutbox.ref,
        status: waOutbox.status,
        attempts: waOutbox.attempts,
        error: waOutbox.error,
        createdAt: waOutbox.createdAt,
      })
      .from(waOutbox)
      .where(inArray(waOutbox.status, ["pending", "failed"]))
      .orderBy(desc(waOutbox.createdAt))
      .limit(200),
  ]);

  const rows: BillingActivity[] = [
    ...outbox
      .map((o) => ({ ...o, kind: activityKind(o.text, o.ref) }))
      .filter((o) => o.kind !== "message")
      .map((o) => ({
        id: `outbox:${o.id}`,
        invoiceCode: activityCode(o.text, o.ref, "WhatsApp billing"),
        kind: o.kind,
        phone: o.phone,
        createdAt: o.createdAt,
        status: o.status === "failed" ? "Gagal kirim" : "Menunggu kirim",
        detail: o.error ?? (o.attempts ? `Percobaan ${o.attempts}` : null),
      })),
    ...notices.map((n) => ({
      id: `notice:${n.invoiceCode}|${n.kind}|${n.phone}`,
      invoiceCode: n.invoiceCode,
      kind: n.kind,
      phone: n.phone,
      status: "Siap kirim",
      detail: "Jam kirim 08.00–20.00 WIB",
    })),
  ];
  const seen = new Set<string>();
  const deduped = rows.filter((r) => {
    const key = `${r.invoiceCode}|${r.kind === "proof" || r.kind === "receipt" ? "paid" : r.kind}|${r.phone}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  const info = await invoiceInfoAny(deduped.map((r) => r.invoiceCode));
  return deduped
    .map((r) => enrichActivity(r, info))
    .sort((a, b) => (b.createdAt?.getTime() ?? 0) - (a.createdAt?.getTime() ?? 0));
}

/**
 * Bukti pembayaran pelanggan yang masuk (tab Terima Bukti Pembayaran): semua
 * status verified/review/waiting_name, nama + ID pelanggan dari customers
 * (PPPoE username sebelum @), dilengkapi data invoice RunsNet bila ada.
 */
export async function paymentClaimsAny(limit = 200): Promise<BillingActivity[]> {
  const claims = await db
    .select({
      id: botPaymentClaims.id,
      phone: botPaymentClaims.phone,
      status: botPaymentClaims.status,
      amount: botPaymentClaims.amount,
      reasons: botPaymentClaims.reasons,
      invoiceCodes: botPaymentClaims.invoiceCodes,
      paidAt: botPaymentClaims.paidAt,
      bankRef: botPaymentClaims.bankRef,
      createdAt: botPaymentClaims.createdAt,
      custName: customers.name,
      custId: sql<string | null>`nullif(split_part(${customers.pppoeUsername}, '@', 1), '')`,
    })
    .from(botPaymentClaims)
    .leftJoin(customers, eq(customers.id, botPaymentClaims.customerId))
    .orderBy(desc(botPaymentClaims.createdAt))
    .limit(limit);
  const info = await invoiceInfoAny(claims.map((c) => c.invoiceCodes[0] ?? ""));
  return claims.map((c) =>
    enrichActivity(
      {
        id: `claim:${c.id}`,
        invoiceCode: c.invoiceCodes[0] ?? "Bukti transfer",
        kind: "proof" as const,
        phone: c.phone,
        createdAt: c.createdAt,
        custId: c.custId,
        custName: c.custName,
        amount: c.amount,
        status: c.status === "verified" ? "Terverifikasi" : c.status === "waiting_name" ? "Menunggu nama" : "Perlu dicek",
        detail: c.reasons.join("; ") || "Bukti pembayaran pelanggan masuk",
        claimStatus: c.status,
        reasons: c.reasons,
        invoiceCodes: c.invoiceCodes,
        paidAt: c.paidAt,
        bankRef: c.bankRef,
      },
      info,
    ),
  );
}

/**
 * Log pengiriman Billing terpadu. Pengiriman nyata tersebar di bot_invoice_notices,
 * wa_outbox (bukti transfer/Kasir/pengingat), dan wa_receipts; halaman lama hanya membaca
 * bot_invoice_notices sehingga log tampak kosong. Baris dobel invoice+jenis+nomor disatukan.
 */
export async function invoiceNoticeLogAny(limit = 200): Promise<BillingActivity[]> {
  const [notices, outbox, receipts] = await Promise.all([
    db
      .select({
        invoiceCode: botInvoiceNotices.invoiceCode,
        kind: botInvoiceNotices.kind,
        phone: botInvoiceNotices.phone,
        sentAt: botInvoiceNotices.sentAt,
        custId: runsnetInvoices.custId,
        custName: runsnetInvoices.custName,
        amount: runsnetInvoices.amount,
        invoiceStatus: runsnetInvoices.status,
      })
      .from(botInvoiceNotices)
      .leftJoin(runsnetInvoices, eq(runsnetInvoices.invoiceCode, botInvoiceNotices.invoiceCode))
      .orderBy(desc(botInvoiceNotices.sentAt))
      .limit(limit),
    db
      .select({
        id: waOutbox.id,
        phone: waOutbox.phone,
        text: waOutbox.text,
        ref: waOutbox.ref,
        createdAt: waOutbox.createdAt,
        sentAt: waOutbox.sentAt,
      })
      .from(waOutbox)
      .where(eq(waOutbox.status, "sent"))
      .orderBy(desc(waOutbox.sentAt))
      .limit(limit),
    db
      .select({
        id: waReceipts.id,
        code: waReceipts.code,
        kind: waReceipts.kind,
        phone: waReceipts.phone,
        custId: waReceipts.custId,
        custName: waReceipts.custName,
        amount: waReceipts.amount,
        createdAt: waReceipts.createdAt,
      })
      .from(waReceipts)
      .orderBy(desc(waReceipts.createdAt))
      .limit(limit),
  ]);

  const byKey = new Map<string, BillingActivity>();
  const put = (row: BillingActivity) => {
    const key = `${row.invoiceCode}|${row.kind === "proof" || row.kind === "receipt" ? "paid" : row.kind}|${row.phone}`;
    const old = byKey.get(key);
    if (!old) return void byKey.set(key, row);
    // Anti-dobel: yang terkirim paling baru menang, field kosong dilengkapi.
    const [win, lose] = (row.sentAt?.getTime() ?? 0) > (old.sentAt?.getTime() ?? 0) ? [row, old] : [old, row];
    byKey.set(key, {
      ...win,
      custId: win.custId ?? lose.custId,
      custName: win.custName ?? lose.custName,
      amount: win.amount ?? lose.amount,
      detail: win.detail ?? lose.detail,
      invoiceStatus: win.invoiceStatus ?? lose.invoiceStatus,
      createdAt: win.createdAt ?? lose.createdAt,
    });
  };

  for (const n of notices)
    put({ id: `notice:${n.invoiceCode}|${n.kind}|${n.phone}`, ...n, status: "Terkirim" });
  for (const r of receipts)
    put({
      id: `receipt:${r.id}`,
      invoiceCode: r.code,
      kind: r.kind === "transfer" ? "proof" : "receipt",
      phone: r.phone,
      sentAt: r.createdAt,
      createdAt: r.createdAt,
      custId: r.custId,
      custName: r.custName,
      amount: r.amount,
      invoiceStatus: "paid",
      status: "Terkirim",
      detail: r.kind === "transfer" ? "Bukti transfer terverifikasi" : "Bukti pembayaran Kasir",
    });
  for (const o of outbox) {
    const kind = activityKind(o.text, o.ref);
    if (kind === "message") continue;
    put({
      id: `outbox:${o.id}`,
      invoiceCode: activityCode(o.text, o.ref, "WhatsApp billing"),
      kind,
      phone: o.phone,
      sentAt: o.sentAt ?? o.createdAt,
      createdAt: o.createdAt,
      status: "Terkirim",
    });
  }

  const info = await invoiceInfoAny([...byKey.values()].map((r) => r.invoiceCode));
  return [...byKey.values()]
    .map((r) => enrichActivity(r, info))
    .sort((a, b) => (b.sentAt?.getTime() ?? 0) - (a.sentAt?.getTime() ?? 0))
    .slice(0, limit);
}

export interface WaInvoiceRef {
  code?: string; // kode invoice RunsNet (runsnet_ref di Kasir)
  custId?: string; // ID pelanggan RunsNet / PPPoE tanpa @domain
  expect?: "paid" | "unpaid"; // klaim Kasir: lunas (konfirmasi bayar) atau belum (tagihan/pengingat)
}

/**
 * Gambar invoice PNG (base64) untuk pesan Aplikasi Kasir, sama dengan invoice bot: merah belum lunas, hijau lunas.
 * Tanpa kode: lunas = invoice yang dibayar 2 hari terakhir, belum = tagihan tertua yang belum lunas, lainnya = terbaru.
 * Status disegarkan dari RunsNet dulu; bila tidak cocok dengan klaim Kasir, gambar tidak dibuat (skip + alasan)
 * supaya pelanggan tidak menerima teks "LUNAS" dengan gambar merah, atau sebaliknya.
 */
export async function invoiceImageForWaAny(ref: WaInvoiceRef): Promise<{ code: string; base64: string } | { skip: string }> {
  try {
    if (!(await refreshRunsnetInvoicesAny((ref.code ?? ref.custId)!)))
      console.warn("[WA INVOICE] sinkron RunsNet sedang berjalan; status invoice dari sinkron terakhir");
  } catch (err) {
    console.warn("[WA INVOICE] gagal menyegarkan invoice dari RunsNet:", err instanceof Error ? err.message : err);
  }
  let code = ref.code;
  if (!code && ref.custId) {
    const cust = sql`lower(${runsnetInvoices.custId}) = ${ref.custId.toLowerCase()}`;
    if (ref.expect === "paid") {
      const [p] = await db
        .select({ code: runsnetPayments.invoiceCode })
        .from(runsnetPayments)
        // Hanya pembayaran baru (aturan bukti lunas bot): bulan lalu yang lunas bukan bukti untuk bayar hari ini.
        .where(
          sql`lower(${runsnetPayments.custId}) = ${ref.custId.toLowerCase()} and ${runsnetPayments.invoiceCode} is not null
            and ${runsnetPayments.payDate} >= ${wibDate(new Date(), -PAID_LOOKBACK_DAYS)}`,
        )
        .orderBy(desc(runsnetPayments.payDate))
        .limit(1);
      code = p?.code ?? undefined;
    } else {
      const [i] = await db
        .select({ code: runsnetInvoices.invoiceCode })
        .from(runsnetInvoices)
        .where(ref.expect === "unpaid" ? and(cust, ne(runsnetInvoices.status, "paid")) : cust)
        .orderBy(ref.expect === "unpaid" ? asc(runsnetInvoices.periode) : desc(runsnetInvoices.periode))
        .limit(1);
      code = i?.code;
    }
  }
  const inv = code ? await invoiceForImageAny(code) : null;
  if (!inv) return { skip: ref.expect === "paid" && !ref.code ? "RunsNet belum mencatat pembayaran baru pelanggan ini" : "invoice RunsNet tidak ditemukan" };
  if (ref.expect === "paid" && inv.status !== "paid") return { skip: `RunsNet belum mencatat ${inv.invoiceCode} lunas` };
  if (ref.expect === "unpaid" && inv.status === "paid") return { skip: `${inv.invoiceCode} sudah lunas di RunsNet` };
  const png = await invoiceImage(inv, { ...(await invoiceBranding()), verifyUrl: invoiceVerifyUrl(inv.invoiceCode) });
  return { code: inv.invoiceCode, base64: Buffer.from(await png.arrayBuffer()).toString("base64") };
}

/** Tagihan RunsNet yang dibayar di Kasir: tertua yang belum lunas, selain itu yang terbaru (data sinkron terakhir). */
async function runsnetInvoiceForReceipt(custId: string) {
  const byCust = sql`lower(${runsnetInvoices.custId}) = ${custId.toLowerCase()}`;
  const pick = async (where: typeof byCust | undefined, order: ReturnType<typeof asc>) =>
    (await db.select({ code: runsnetInvoices.invoiceCode }).from(runsnetInvoices).where(where).orderBy(order).limit(1))[0]?.code;
  const code = (await pick(and(byCust, ne(runsnetInvoices.status, "paid")), asc(runsnetInvoices.periode))) ?? (await pick(byCust, desc(runsnetInvoices.periode)));
  return code ? (await loadInvoices(new Date(), [code]))[0] : undefined;
}

/**
 * Cek apakah bukti pembayaran untuk pelanggan & nominal (atau kode invoice) yang sama sudah pernah
 * dikirim lewat WhatsApp dalam 24 jam terakhir — mencegah pengiriman bukti bayar 2x saat NOC sudah
 * melunasi otomatis lalu Kasir ikut memicu kirim struk.
 */
export async function findRecentDuplicateReceiptAny(
  r: { code: string; custId?: string | null; amount: number },
  phone: string,
  windowHours = 24,
): Promise<{ id: string; code: string } | null> {
  const since = new Date(Date.now() - windowHours * 3600_000);
  const custId = String(r.custId || "").trim().toLowerCase();
  const cleanPhone = String(phone || "").replace(/\D+/g, "");
  const conds = [eq(waReceipts.code, r.code)];
  if (custId && r.amount > 0) {
    conds.push(and(sql`lower(coalesce(${waReceipts.custId}, '')) = ${custId}`, eq(waReceipts.amount, r.amount))!);
  }
  if (cleanPhone && r.amount > 0) {
    conds.push(and(eq(waReceipts.phone, cleanPhone), eq(waReceipts.amount, r.amount))!);
  }
  const [hit] = await db
    .select({ id: waReceipts.id, code: waReceipts.code })
    .from(waReceipts)
    .where(and(gte(waReceipts.createdAt, since), or(...conds)))
    .orderBy(desc(waReceipts.createdAt))
    .limit(1);
  return hit ?? null;
}

/**
 * Pesan bukti lunas dari struk Kasir (tanpa menunggu RunsNet mencatat bayarnya): teks format Kasir + gambar.
 * Nominal/tanggal/metode dari Kasir; paket, periode, jatuh tempo dari RunsNet. Struk disimpan di wa_receipts (QR =
 * id-nya). Gambar gagal = `skip` berisi alasannya, teks tetap ada.
 */
export async function receiptMessageForWa(
  r: WaReceipt,
  phone: string,
  userId: string,
): Promise<{ caption: string } & ({ code: string; base64: string } | { skip: string })> {
  const rn = r.custId ? await runsnetInvoiceForReceipt(r.custId) : undefined;
  const packageName = rn?.serviceProfile || r.packageName || null;
  const caption = receiptCaption({ ...r, packageName }, await botBrand());
  const row = {
    kind: r.kind,
    phone,
    custId: r.custId || null,
    custName: r.custName,
    packageName,
    amount: r.amount,
    paidAt: new Date(r.paidAt),
    method: r.method || null,
    cashier: r.cashier || null,
    periode: rn?.periode ?? null,
    periodEnd: rn?.periodEnd ?? null,
    dueDate: rn?.dueDate ?? null,
    createdBy: userId,
  };
  const [saved] = await db
    .insert(waReceipts)
    .values({ code: r.code, ...row })
    .onConflictDoUpdate({ target: waReceipts.code, set: row })
    .returning({ id: waReceipts.id });
  try {
    return { caption, ...(await receiptImage(r, rn, packageName, saved.id)) };
  } catch (err) {
    console.error("Gambar struk Kasir gagal dibuat:", err);
    return { caption, skip: `gambar gagal dibuat: ${err instanceof Error ? err.message : err}` };
  }
}

async function receiptImage(r: WaReceipt, rn: NoticeInvoice | undefined, packageName: string | null, id: string) {
  const inv: NoticeInvoice = {
    invoiceCode: r.code,
    custId: r.custId || "-",
    custName: r.custName,
    periode: rn?.periode ?? null,
    periodEnd: rn?.periodEnd ?? null,
    activeDate: rn?.activeDate ?? null,
    dueDate: rn?.dueDate ?? null,
    amount: r.amount,
    remainingAmount: 0,
    status: "paid",
    customerStatus: null,
    serviceProfile: packageName,
    payDate: wibDate(new Date(r.paidAt)),
    payMethod: r.method || null,
    phones: [],
  };
  const png = await invoiceImage(inv, { ...(await invoiceBranding()), verifyUrl: invoiceVerifyUrl(`${RECEIPT_PREFIX}${id}`) });
  return { code: r.code, base64: Buffer.from(await png.arrayBuffer()).toString("base64") };
}

// --- Menu Telegram pemilik (route ber-izin billing:manage) ---

/** Struk Kasir yang sudah dikirim lewat WhatsApp, terbaru dulu. */
export async function listReceiptsAny(limit: number, offset = 0) {
  const rows = await db
    .select({
      id: waReceipts.id,
      code: waReceipts.code,
      kind: waReceipts.kind,
      custName: waReceipts.custName,
      custId: waReceipts.custId,
      amount: waReceipts.amount,
      paidAt: waReceipts.paidAt,
      phone: waReceipts.phone,
    })
    .from(waReceipts)
    .orderBy(desc(waReceipts.paidAt), desc(waReceipts.createdAt))
    .limit(limit)
    .offset(offset);
  return rows.map((r) => ({ ...r, verifyUrl: invoiceVerifyUrl(`${RECEIPT_PREFIX}${r.id}`) }));
}

/**
 * Kirim ulang struk tersimpan ke nomor yang sama (teks + gambar, satu pesan). Null bila kode tidak ada.
 * shortcut: alamat & telepon perusahaan dari Kasir tidak disimpan, jadi teks kirim ulang tanpa keduanya; simpan
 * kolom company bila itu dibutuhkan.
 */
export async function resendReceiptAny(code: string, userId: string) {
  const [row] = await db.select().from(waReceipts).where(eq(waReceipts.code, code));
  if (!row) return null;
  const r: WaReceipt = {
    kind: row.kind,
    code: row.code,
    custName: row.custName,
    custId: row.custId ?? undefined,
    packageName: row.packageName ?? undefined,
    amount: row.amount,
    paidAt: row.paidAt.toISOString(),
    method: row.method ?? undefined,
    cashier: row.cashier ?? undefined,
  };
  const msg = await receiptMessageForWa(r, row.phone, userId);
  const media = "skip" in msg ? undefined : { base64: msg.base64, mime: "image/png" as const, fileName: `invoice-${row.code.replace(/\//g, "-")}.png` };
  const queued = await queueWaMessage(userId, { to: row.phone, text: msg.caption, media, ref: row.code });
  return { ...queued, image: "skip" in msg ? msg.skip : null };
}

/** Pengingat tagihan manual dari Telegram: invoice belum lunas terbaru pelanggan `code` (ID RunsNet) + nomor tujuan. */
export async function reminderForCustomerAny(code: string) {
  const [row] = await db
    .select({ code: runsnetInvoices.invoiceCode })
    .from(runsnetInvoices)
    .where(and(sql`lower(${runsnetInvoices.custId}) = ${code.toLowerCase()}`, ne(runsnetInvoices.status, "paid"), sql`${runsnetInvoices.remainingAmount} > 0`))
    .orderBy(desc(runsnetInvoices.periode))
    .limit(1);
  const [inv] = row ? await loadInvoices(new Date(), [row.code]) : [];
  if (!inv) return null;
  // Nomor bot terhubung didahulukan, baru nomor HP RunsNet.
  const phone = [...inv.phones.slice(1), inv.phones[0]].map((p) => normalizePhone(p ?? "")).find(Boolean) ?? "";
  const { paymentMethods } = await invoiceBranding();
  return { invoiceCode: inv.invoiceCode, phone, caption: noticeCaption(inv, "reminder", paymentMethods.length > 0) };
}
