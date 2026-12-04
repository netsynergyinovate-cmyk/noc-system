import "server-only";
import { and, asc, eq, gt, lt, sql } from "drizzle-orm";
import { db } from "@/db";
import { waInbox, waOutbox } from "@/db/schema";
import type { WaSendInput } from "@/validators/wa-messages";

// Gagal kirim (selain bridge belum tersambung) dicoba ulang sampai 3 kali, lalu berstatus failed.
export const WA_MAX_ATTEMPTS = 3;
const OUTBOX_BATCH = 5; // media sampai 5 MB per baris: ambil sedikit per putaran

const statusColumns = {
  id: waOutbox.id,
  to: waOutbox.phone,
  ref: waOutbox.ref,
  status: waOutbox.status,
  error: waOutbox.error,
  createdAt: waOutbox.createdAt,
  sentAt: waOutbox.sentAt,
};

// `invoice` menandai pesan sebagai invoice/bukti bayar agar muncul di Log Pengiriman (Billing).
export type WaInvoiceTag = { invoiceCode: string; invoiceKind: NonNullable<typeof waOutbox.$inferInsert.invoiceKind> };

export async function queueWaMessage(userId: string, input: WaSendInput, invoice?: WaInvoiceTag) {
  const [row] = await db
    .insert(waOutbox)
    .values({
      phone: input.to,
      text: input.text || null,
      mediaBase64: input.media?.base64 ?? null,
      mediaMime: input.media?.mime ?? null,
      fileName: input.media?.fileName ?? null,
      ref: input.ref ?? null,
      invoiceCode: invoice?.invoiceCode ?? null,
      invoiceKind: invoice?.invoiceKind ?? null,
      createdBy: userId,
    })
    .returning(statusColumns);
  return row;
}

/** Status pesan milik pemanggil saja (API key pemilik yang sama). */
export async function getWaMessage(userId: string, id: string) {
  const [row] = await db
    .select(statusColumns)
    .from(waOutbox)
    .where(and(eq(waOutbox.id, id), eq(waOutbox.createdBy, userId)))
    .limit(1);
  return row ?? null;
}

/** Antrean untuk Hermes, terlama dulu, lengkap dengan media. */
export const pendingWaOutboxAny = () =>
  db
    .select({
      id: waOutbox.id,
      phone: waOutbox.phone,
      text: waOutbox.text,
      mediaBase64: waOutbox.mediaBase64,
      mediaMime: waOutbox.mediaMime,
      fileName: waOutbox.fileName,
    })
    .from(waOutbox)
    .where(eq(waOutbox.status, "pending"))
    .orderBy(asc(waOutbox.createdAt))
    .limit(OUTBOX_BATCH);

/** Hasil kirim dari Hermes. Gagal ke-3 = failed; media dibuang setelah final agar tabel tidak membengkak. */
export async function markWaOutboxAny(id: string, ok: boolean, error?: string) {
  const [row] = await db
    .update(waOutbox)
    .set(
      ok
        ? { status: "sent", sentAt: new Date(), error: null, mediaBase64: null }
        : {
            attempts: sql`${waOutbox.attempts} + 1`,
            error: error ?? "gagal kirim",
            status: sql`case when ${waOutbox.attempts} + 1 >= ${WA_MAX_ATTEMPTS} then 'failed' else 'pending' end`,
            mediaBase64: sql`case when ${waOutbox.attempts} + 1 >= ${WA_MAX_ATTEMPTS} then null else ${waOutbox.mediaBase64} end`,
          },
    )
    .where(and(eq(waOutbox.id, id), eq(waOutbox.status, "pending"), lt(waOutbox.attempts, WA_MAX_ATTEMPTS)))
    .returning({ status: waOutbox.status });
  return row?.status ?? null;
}

export async function saveWaInboxAny(input: {
  phone: string;
  name?: string;
  text: string;
  mediaBase64?: string;
  mediaMime?: string;
  fileName?: string;
}) {
  const [row] = await db.insert(waInbox).values(input).returning({ id: waInbox.id });
  return row.id;
}

/** Pesan masuk setelah `after` (kursor = id terakhir yang sudah diambil), tanpa isi media. */
export const listWaInboxAny = (after: number, limit: number) =>
  db
    .select({
      id: waInbox.id,
      phone: waInbox.phone,
      name: waInbox.name,
      text: waInbox.text,
      mediaMime: waInbox.mediaMime,
      fileName: waInbox.fileName,
      hasMedia: sql<boolean>`${waInbox.mediaBase64} is not null`,
      receivedAt: waInbox.receivedAt,
    })
    .from(waInbox)
    .where(gt(waInbox.id, after))
    .orderBy(asc(waInbox.id))
    .limit(limit);

export async function getWaInboxMediaAny(id: number) {
  const [row] = await db
    .select({ base64: waInbox.mediaBase64, mime: waInbox.mediaMime, fileName: waInbox.fileName })
    .from(waInbox)
    .where(eq(waInbox.id, id))
    .limit(1);
  return row?.base64 ? row : null;
}
