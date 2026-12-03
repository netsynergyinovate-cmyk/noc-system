import "server-only";
import { and, asc, desc, eq, gte, inArray, ne, or, sql } from "drizzle-orm";
import { db } from "@/db";
import {
  botInvoiceNotices,
  botPhones,
  botSessions,
  customers,
  runsnetCustomers,
  runsnetInvoices,
  runsnetPayments,
} from "@/db/schema";
import {
  billingCycle,
  noticeKey,
  PAID_LOOKBACK_DAYS,
  planNotices,
  wibDate,
  type InvoiceNotice,
  type NoticeInvoice,
  type NoticeKind,
} from "@/lib/bot/invoice";
import { invoiceImage } from "@/lib/bot/invoice-image";
import { invoiceToken, receiptToken, verifyInvoiceToken, verifyReceiptToken } from "@/lib/bot/invoice-verify";
import { receiptCaption } from "@/lib/bot/receipt-text";
import type { WaReceipt } from "@/validators/wa-messages";
import { appendBotReplyAny } from "./bot.service";
import { listPaymentMethods } from "./payment-methods.service";
import { refreshRunsnetInvoicesAny } from "./runsnet-billing.service";

const env = (k: string) => (process.env[k] ?? "").replace(/\\n/g, "\n").trim();
// Rahasia tanda tangan QR: diturunkan dari rahasia auth (selalu ada di produksi), dipisah domainnya di invoice-verify.
const verifySecret = () => env("BETTER_AUTH_SECRET");

// Cara bayar dibaca dari tabel payment_methods (halaman Billing), bukan env/RunsNet.
export const invoiceBranding = async () => ({ brand: env("BOT_BRAND"), paymentMethods: await listPaymentMethods() });

/** Alamat verifikasi untuk QR. INVOICE_PUBLIC_URL = domain yang bisa dibuka pelanggan dari HP. */
const verifyUrl = (token: string) =>
  `${(env("INVOICE_PUBLIC_URL") || env("BETTER_AUTH_URL")).replace(/\/+$/, "")}/verifikasi/${token}`;
export const invoiceVerifyUrl = (invoiceCode: string) => verifyUrl(invoiceToken(invoiceCode, verifySecret()));

// Halaman verifikasi tanpa login: "Budi Santoso" -> "Budi S."
const maskName = (name: string) => {
  const words = name.trim().split(/\s+/);
  return [words[0], ...words.slice(1).map((w) => `${w[0]}.`)].join(" ");
};

/**
 * Data invoice untuk halaman verifikasi publik, atau null bila tanda tangan tidak cocok / invoice tidak ada.
 * Status dibaca saat dipindai (bukan saat gambar dibuat), nama disamarkan karena halaman tanpa login.
 */
export async function verifyInvoiceAny(token: string) {
  const r = verifyReceiptToken(token, verifySecret());
  if (r)
    return {
      invoiceCode: r.code,
      custName: r.custName,
      periode: null,
      periodEnd: null,
      dueDate: null,
      amount: r.amount,
      remainingAmount: 0,
      paid: true,
      payDate: r.payDate,
      payMethod: r.method || null,
      source: "kasir" as const,
      brand: env("BOT_BRAND"),
    };
  const code = verifyInvoiceToken(token, verifySecret());
  if (!code) return null;
  const [inv] = await loadInvoices(new Date(), [code]);
  if (!inv) return null;
  return {
    invoiceCode: inv.invoiceCode,
    custName: maskName(inv.custName),
    periode: inv.periode,
    periodEnd: inv.periodEnd ?? null,
    dueDate: inv.dueDate,
    amount: inv.amount,
    remainingAmount: inv.remainingAmount,
    paid: inv.status === "paid",
    payDate: inv.payDate,
    payMethod: inv.payMethod,
    source: "billing" as const,
    brand: env("BOT_BRAND"),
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
  const invoices = await loadInvoices(now);
  if (!invoices.length) return [];
  const sent = await db
    .select({ code: botInvoiceNotices.invoiceCode, kind: botInvoiceNotices.kind, phone: botInvoiceNotices.phone })
    .from(botInvoiceNotices)
    .where(inArray(botInvoiceNotices.invoiceCode, invoices.map((i) => i.invoiceCode)));
  const { paymentMethods } = await invoiceBranding();
  return planNotices(invoices, new Set(sent.map((s) => noticeKey(s.code, s.kind, s.phone))), now, paymentMethods.length > 0);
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

/** Invoice WhatsApp yang sudah terkirim (terbaru dulu), untuk halaman Billing > Invoice WhatsApp. */
export const invoiceNoticeLogAny = (limit = 200) =>
  db
    .select({
      invoiceCode: botInvoiceNotices.invoiceCode,
      kind: botInvoiceNotices.kind,
      phone: botInvoiceNotices.phone,
      sentAt: botInvoiceNotices.sentAt,
      custName: runsnetInvoices.custName,
      amount: runsnetInvoices.amount,
    })
    .from(botInvoiceNotices)
    .leftJoin(runsnetInvoices, eq(runsnetInvoices.invoiceCode, botInvoiceNotices.invoiceCode))
    .orderBy(desc(botInvoiceNotices.sentAt))
    .limit(limit);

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
 * Pesan bukti lunas dari struk Kasir (tanpa menunggu RunsNet mencatat bayarnya): teks format Kasir + gambar yang QR-nya
 * membawa isi struk bertanda tangan. Nominal/tanggal/metode dari Kasir; paket, periode, jatuh tempo dari RunsNet.
 * Gambar gagal = `skip` berisi alasannya, teks tetap ada.
 */
export async function receiptMessageForWa(
  r: WaReceipt,
): Promise<{ caption: string } & ({ code: string; base64: string } | { skip: string })> {
  const rn = r.custId ? await runsnetInvoiceForReceipt(r.custId) : undefined;
  const caption = receiptCaption({ ...r, packageName: rn?.serviceProfile || r.packageName }, env("BOT_BRAND"));
  try {
    return { caption, ...(await receiptImage(r, rn)) };
  } catch (err) {
    console.error("Gambar struk Kasir gagal dibuat:", err);
    return { caption, skip: `gambar gagal dibuat: ${err instanceof Error ? err.message : err}` };
  }
}

async function receiptImage(r: WaReceipt, rn: NoticeInvoice | undefined) {
  const payDate = wibDate(new Date(r.paidAt));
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
    serviceProfile: rn?.serviceProfile || r.packageName || null,
    payDate,
    payMethod: r.method || null,
    phones: [],
  };
  const token = receiptToken(
    { code: r.code, custName: maskName(r.custName), amount: r.amount, payDate, method: r.method ?? "" },
    verifySecret(),
  );
  const png = await invoiceImage(inv, { ...(await invoiceBranding()), verifyUrl: verifyUrl(token) });
  return { code: r.code, base64: Buffer.from(await png.arrayBuffer()).toString("base64") };
}
