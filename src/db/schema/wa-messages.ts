import { sql } from "drizzle-orm";
import { bigserial, check, index, integer, pgTable, text, timestamp, uuid } from "drizzle-orm/pg-core";
import { user } from "./user";

// Pesan WhatsApp dari aplikasi luar (Aplikasi Kasir, pengganti Watbiz) yang menunggu dikirim Hermes.
// Media disimpan base64 (≤ 5 MB) supaya Hermes cukup sekali GET; baris tetap ada sebagai riwayat status.
export const waOutbox = pgTable(
  "wa_outbox",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    phone: text("phone").notNull(),
    text: text("text"), // isi pesan, atau caption bila ada media
    mediaBase64: text("media_base64"),
    mediaMime: text("media_mime"),
    fileName: text("file_name"),
    ref: text("ref"), // nomor referensi milik pengirim (mis. nomor nota kasir)
    // Pesan invoice/bukti bayar (diisi pengirim di NOC): sumber Log Pengiriman di halaman Billing. Null = pesan biasa.
    invoiceCode: text("invoice_code"),
    invoiceKind: text("invoice_kind").$type<"reminder" | "paid" | "cashier" | "transfer">(),
    status: text("status").$type<"pending" | "sent" | "failed">().default("pending").notNull(),
    attempts: integer("attempts").default(0).notNull(),
    error: text("error"),
    createdBy: text("created_by")
      .notNull()
      .references(() => user.id, { onDelete: "cascade" }),
    createdAt: timestamp("created_at", { withTimezone: true }).defaultNow().notNull(),
    sentAt: timestamp("sent_at", { withTimezone: true }),
  },
  (table) => [
    index("wa_outbox_pending_idx").on(table.status, table.createdAt),
    check("wa_outbox_status_check", sql`${table.status} in ('pending', 'sent', 'failed')`),
    check("wa_outbox_invoice_kind_check", sql`${table.invoiceKind} is null or ${table.invoiceKind} in ('reminder', 'paid', 'cashier', 'transfer')`),
  ],
);

// Salinan DM WhatsApp masuk (bukan operator) untuk diambil Aplikasi Kasir lewat GET /api/v1/wa/inbox?after=<id>.
// shortcut: tanpa pembersihan otomatis; tambah purge berkala bila tabel membesar.
export const waInbox = pgTable("wa_inbox", {
  id: bigserial("id", { mode: "number" }).primaryKey(),
  phone: text("phone").notNull(),
  name: text("name"),
  text: text("text").default("").notNull(),
  mediaBase64: text("media_base64"),
  mediaMime: text("media_mime"),
  fileName: text("file_name"),
  receivedAt: timestamp("received_at", { withTimezone: true }).defaultNow().notNull(),
});
