import "server-only";
import { and, count, desc, eq, gt, gte, ilike, inArray, lt, ne, or, sql, sum } from "drizzle-orm";
import { db } from "@/db";
import {
  alerts,
  auditLog,
  botPhones,
  botSessions,
  botSettings,
  customers,
  runsnetInvoices,
  runsnetPayments,
  waOutbox,
  waReceipts,
} from "@/db/schema";
import { SEND_HOURS } from "@/lib/bot/invoice";
import type { BotSettingInput } from "@/validators/bot-admin";
import { effectiveBillingStatusSql } from "./customer-isolir";

// Fitur menu Telegram pemilik (Hermes, API key). Semua fungsi lintas akun: panggil hanya dari route ber-izin.

const WIB_MS = 7 * 3600_000;
const env = (k: string) => (process.env[k] ?? "").trim();

/** Pengaturan bot: nilai tersimpan menang atas bawaan (env BOT_BRAND, jam kirim 8-20 WIB). */
export async function getBotSettingsAny() {
  const rows = await db.select({ key: botSettings.key, value: botSettings.value }).from(botSettings);
  const get = (k: string) => rows.find((r) => r.key === k)?.value;
  const hours = get("send_hours")?.split("-").map(Number);
  return {
    brand: get("brand") ?? env("BOT_BRAND"),
    sendHours: (hours?.length === 2 ? hours : SEND_HOURS) as [number, number],
  };
}

/** Brand invoice/struk (dipakai teks & gambar). */
export const botBrand = async () => (await getBotSettingsAny()).brand;

export async function setBotSettingAny(input: BotSettingInput, userId: string) {
  await db
    .insert(botSettings)
    .values({ ...input, updatedBy: userId })
    .onConflictDoUpdate({ target: botSettings.key, set: { value: input.value, updatedBy: userId, updatedAt: new Date() } });
  await db.insert(auditLog).values({ userId, action: "bot_setting_changed", target: input.key, detail: { value: input.value } });
  return getBotSettingsAny();
}

/** Antrean WhatsApp 24 jam terakhir + pesan gagal terbaru. */
export async function outboxStatsAny(now = new Date()) {
  const since = new Date(now.getTime() - 24 * 3600_000);
  const rows = await db
    .select({ status: waOutbox.status, n: count() })
    .from(waOutbox)
    .where(gte(waOutbox.createdAt, since))
    .groupBy(waOutbox.status);
  const [pending] = await db.select({ n: count() }).from(waOutbox).where(eq(waOutbox.status, "pending"));
  const failed = await db
    .select({ id: waOutbox.id, phone: waOutbox.phone, ref: waOutbox.ref, error: waOutbox.error, createdAt: waOutbox.createdAt })
    .from(waOutbox)
    .where(eq(waOutbox.status, "failed"))
    .orderBy(desc(waOutbox.createdAt))
    .limit(5);
  const by = Object.fromEntries(rows.map((r) => [r.status, r.n]));
  return { last24h: { sent: by.sent ?? 0, failed: by.failed ?? 0, pending: by.pending ?? 0 }, pendingTotal: pending.n, failed };
}

/** Pesan gagal 7 hari terakhir diantre ulang (attempts dari nol). Jumlah yang diantre ulang. */
export async function retryFailedOutboxAny(userId: string, now = new Date()) {
  const rows = await db
    .update(waOutbox)
    .set({ status: "pending", attempts: 0, error: null })
    .where(and(eq(waOutbox.status, "failed"), gte(waOutbox.createdAt, new Date(now.getTime() - 7 * 86400_000))))
    .returning({ id: waOutbox.id });
  await db.insert(auditLog).values({ userId, action: "wa_outbox_retry", target: "wa_outbox", detail: { count: rows.length } });
  return rows.length;
}

/** Rentang laporan dalam WIB: day = kemarin, week = 7 hari sampai kemarin. */
export function reportRange(range: "day" | "week", now = new Date()) {
  const today = new Date(now.getTime() + WIB_MS).toISOString().slice(0, 10);
  const toMs = Date.parse(`${today}T00:00:00Z`) - WIB_MS; // 00:00 WIB hari ini
  const fromMs = toMs - (range === "day" ? 1 : 7) * 86400_000;
  const day = (ms: number) => new Date(ms + WIB_MS).toISOString().slice(0, 10);
  return { from: new Date(fromMs), to: new Date(toMs), fromDay: day(fromMs), lastDay: day(toMs - 1) };
}

export async function botReportAny(range: "day" | "week", now = new Date()) {
  const r = reportRange(range, now);
  const payWhere = and(gte(runsnetPayments.payDate, r.fromDay), sql`${runsnetPayments.payDate} <= ${r.lastDay}`);
  const [[cust], [alertsActive], [alertsNew], [receipts], [payments], [unpaid], [phones], outbox] = await Promise.all([
    db
      .select({ total: count(), offline: sql<number>`count(*) filter (where not ${customers.isOnline})::int` })
      .from(customers),
    db.select({ n: count() }).from(alerts).where(eq(alerts.status, "active")),
    db.select({ n: count() }).from(alerts).where(and(gte(alerts.startedAt, r.from), lt(alerts.startedAt, r.to))),
    db
      .select({ n: count(), total: sum(waReceipts.amount).mapWith(Number) })
      .from(waReceipts)
      .where(and(gte(waReceipts.paidAt, r.from), lt(waReceipts.paidAt, r.to))),
    db.select({ n: count(), total: sum(runsnetPayments.amount).mapWith(Number) }).from(runsnetPayments).where(payWhere),
    db
      .select({ n: count(), total: sum(runsnetInvoices.remainingAmount).mapWith(Number) })
      .from(runsnetInvoices)
      .where(ne(runsnetInvoices.status, "paid")),
    db.select({ n: count() }).from(botPhones),
    db
      .select({ status: waOutbox.status, n: count() })
      .from(waOutbox)
      .where(and(gte(waOutbox.createdAt, r.from), lt(waOutbox.createdAt, r.to)))
      .groupBy(waOutbox.status),
  ]);
  const wa = Object.fromEntries(outbox.map((o) => [o.status, o.n]));
  return {
    range,
    fromDay: r.fromDay,
    lastDay: r.lastDay,
    customers: { total: cust.total, offline: Number(cust.offline) },
    alerts: { active: alertsActive.n, started: alertsNew.n },
    kasir: { count: receipts.n, total: receipts.total ?? 0 },
    runsnetPayments: { count: payments.n, total: payments.total ?? 0 },
    unpaid: { count: unpaid.n, total: unpaid.total ?? 0 },
    botPhones: phones.n,
    whatsapp: { sent: wa.sent ?? 0, failed: wa.failed ?? 0 },
  };
}

const csvCell = (v: unknown) => {
  const s = v == null ? "" : String(v);
  return /[",\n\r]/.test(s) || /^[=+\-@]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s; // juga cegah formula spreadsheet
};

/** CSV pembayaran RunsNet dalam rentang laporan (lampiran rekap mingguan). */
export async function botReportCsvAny(range: "day" | "week", now = new Date()) {
  const r = reportRange(range, now);
  const rows = await db
    .select({
      payDate: runsnetPayments.payDate,
      paymentCode: runsnetPayments.paymentCode,
      invoiceCode: runsnetPayments.invoiceCode,
      custId: runsnetPayments.custId,
      custName: runsnetPayments.custName,
      amount: runsnetPayments.amount,
      method: runsnetPayments.method,
    })
    .from(runsnetPayments)
    .where(and(gte(runsnetPayments.payDate, r.fromDay), sql`${runsnetPayments.payDate} <= ${r.lastDay}`))
    .orderBy(runsnetPayments.payDate, runsnetPayments.custName);
  const head = "tanggal,kode_bayar,invoice,id_pelanggan,nama,nominal,metode";
  const lines = rows.map((x) =>
    [x.payDate, x.paymentCode, x.invoiceCode, x.custId, x.custName, x.amount, x.method].map(csvCell).join(","),
  );
  return { fileName: `pembayaran-${r.fromDay}_${r.lastDay}.csv`, csv: [head, ...lines].join("\n") + "\n" };
}

/** Cari pelanggan (nama / ID PPPoE) dan struk Kasir (no. invoice / nama). */
export async function botSearchAny(q: string) {
  const like = `%${q.replace(/[\\%_]/g, (c) => `\\${c}`)}%`;
  const code = sql<string>`split_part(${customers.pppoeUsername}, '@', 1)`;
  const found = await db
    .select({ id: customers.id, code, name: customers.name, online: customers.isOnline, billing: effectiveBillingStatusSql })
    .from(customers)
    .where(or(ilike(customers.name, like), ilike(customers.pppoeUsername, like)))
    .orderBy(customers.name)
    .limit(10);
  const ids = found.map((c) => c.id);
  const codes = found.map((c) => c.code.toLowerCase());
  const [phones, unpaid, receipts] = await Promise.all([
    ids.length
      ? db.select({ customerId: botPhones.customerId, n: count() }).from(botPhones).where(inArray(botPhones.customerId, ids)).groupBy(botPhones.customerId)
      : [],
    codes.length
      ? db
          .select({ custId: sql<string>`lower(${runsnetInvoices.custId})`, n: count(), total: sum(runsnetInvoices.remainingAmount).mapWith(Number) })
          .from(runsnetInvoices)
          .where(and(ne(runsnetInvoices.status, "paid"), inArray(sql`lower(${runsnetInvoices.custId})`, codes)))
          .groupBy(sql`lower(${runsnetInvoices.custId})`)
      : [],
    db
      .select({ code: waReceipts.code, custName: waReceipts.custName, amount: waReceipts.amount, paidAt: waReceipts.paidAt })
      .from(waReceipts)
      .where(or(ilike(waReceipts.code, like), ilike(waReceipts.custName, like), ilike(waReceipts.custId, like)))
      .orderBy(desc(waReceipts.paidAt))
      .limit(5),
  ]);
  return {
    customers: found.map((c) => ({
      ...c,
      botPhones: phones.find((p) => p.customerId === c.id)?.n ?? 0,
      unpaid: unpaid.find((u) => u.custId === c.code.toLowerCase()) ?? { n: 0, total: 0 },
    })),
    receipts,
  };
}

export async function botAuditAny(userId: string, input: { action: string; target: string; detail: Record<string, unknown> }) {
  await db.insert(auditLog).values({ userId, ...input });
}

/** Chat WhatsApp pelanggan 24 jam terakhir (terbaru dulu) dengan pesan terakhirnya, untuk kotak masuk Telegram. */
export async function recentChatsAny(now = new Date()) {
  const rows = await db
    .select({ phone: botSessions.phone, name: customers.name, history: botSessions.history, pausedUntil: botSessions.pausedUntil })
    .from(botSessions)
    .leftJoin(botPhones, eq(botPhones.phone, botSessions.phone))
    .leftJoin(customers, eq(customers.id, botPhones.customerId))
    .where(gt(botSessions.updatedAt, new Date(now.getTime() - 24 * 3600_000)))
    .orderBy(desc(botSessions.updatedAt))
    .limit(20);
  return rows.map(({ history, pausedUntil, ...r }) => {
    const last = history.at(-1) ?? null;
    return { ...r, last, waiting: last?.r === "u", paused: !!pausedUntil && pausedUntil > now };
  });
}

/** Penerima pengumuman gangguan: nomor utama bot pelanggan di satu router atau ODP (satu nomor per pelanggan). */
export async function announceRecipientsAny(where: { routerId: string } | { odp: string }) {
  return db
    .select({ phone: botPhones.phone, name: customers.name })
    .from(botPhones)
    .innerJoin(customers, eq(customers.id, botPhones.customerId))
    .where(and(eq(botPhones.role, "primary"), "routerId" in where ? eq(customers.routerId, where.routerId) : eq(customers.odpName, where.odp)))
    .orderBy(customers.name);
}
