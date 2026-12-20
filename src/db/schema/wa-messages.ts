import { sql } from "drizzle-orm";
import { bigserial, check, index, integer, pgTable, text, timestamp, uniqueIndex, uuid } from "drizzle-orm/pg-core";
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
    // Anti-dobel log/antrean kirim: satu referensi hanya boleh tercatat sekali.
    uniqueIndex("wa_outbox_ref_unique").on(table.ref).where(sql`${table.ref} is not null`),
    check("wa_outbox_status_check", sql`${table.status} in ('pending', 'sent', 'failed')`),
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
