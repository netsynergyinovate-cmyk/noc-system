import "server-only";
import { and, desc, eq, gte, inArray, lte, ne, or, sql } from "drizzle-orm";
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
  noticeKey,
  PAID_LOOKBACK_DAYS,
  planNotices,
  REMINDER_DAYS,
  wibDate,
  type InvoiceNotice,
  type NoticeInvoice,
  type NoticeKind,
} from "@/lib/bot/invoice";
import { appendBotReplyAny } from "./bot.service";

const env = (k: string) => (process.env[k] ?? "").replace(/\\n/g, "\n").trim();

export const invoiceBranding = () => ({ brand: env("BOT_BRAND"), paymentInfo: env("BOT_PAYMENT_INFO") });

/** Invoice beserta kontak & pembayaran terbaru. `codes` = invoice tertentu, selain itu kandidat kirim hari ini. */
async function loadInvoices(now: Date, codes?: string[]): Promise<NoticeInvoice[]> {
  const today = wibDate(now);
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
      runsnetPhone: runsnetCustomers.phone,
    })
    .from(runsnetInvoices)
    .leftJoin(runsnetCustomers, eq(runsnetCustomers.custId, runsnetInvoices.custId))
    .where(
      codes
        ? inArray(runsnetInvoices.invoiceCode, codes)
        : or(
            and(ne(runsnetInvoices.status, "paid"), gte(runsnetInvoices.dueDate, today), lte(runsnetInvoices.dueDate, wibDate(now, REMINDER_DAYS))),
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
    return {
      ...r,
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
  return planNotices(invoices, new Set(sent.map((s) => noticeKey(s.code, s.kind, s.phone))), now, !!invoiceBranding().paymentInfo);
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
