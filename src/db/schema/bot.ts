import { sql } from "drizzle-orm";
import {
  check,
  index,
  integer,
  jsonb,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uuid,
} from "drizzle-orm/pg-core";
import { customers } from "./customers";

// Bot WhatsApp pelanggan (PRD "bot pelanggan.md"). Nomor WA yang boleh memakai bot atas nama satu
// pelanggan: 1 primary (pendaftar pertama) + maks 2 member (disetujui primary lewat IZINKAN).
// Batas 3 dijaga aplikasi di dalam advisory lock. Satu nomor hanya untuk satu rumah.
export const botPhones = pgTable(
  "bot_phones",
  {
    phone: text("phone").primaryKey(),
    customerId: uuid("customer_id")
      .notNull()
      .references(() => customers.id, { onDelete: "cascade" }),
    role: text("role").$type<"primary" | "member">().notNull(),
    createdAt: timestamp("created_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (table) => [
    index("bot_phones_customer_idx").on(table.customerId),
    check("bot_phones_role_check", sql`${table.role} in ('primary', 'member')`),
  ],
);

// Invoice WhatsApp yang sudah terkirim (pengingat H-3 / bukti lunas): satu kali per invoice, jenis, dan nomor.
export const botInvoiceNotices = pgTable(
  "bot_invoice_notices",
  {
    invoiceCode: text("invoice_code").notNull(),
    kind: text("kind").$type<"reminder" | "paid">().notNull(),
    phone: text("phone").notNull(),
    sentAt: timestamp("sent_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (table) => [
    primaryKey({ columns: [table.invoiceCode, table.kind, table.phone] }),
    check("bot_invoice_notices_kind_check", sql`${table.kind} in ('reminder', 'paid')`),
  ],
);

// Status percakapan per nomor (state machine, permintaan akses bind_wait, kunci salah ID,
// jeda saat admin mengambil alih). pin_* = nama kolom lama, kini untuk salah ID pelanggan.
export const botSessions = pgTable("bot_sessions", {
  phone: text("phone").primaryKey(),
  state: text("state").default("idle").notNull(),
  data: jsonb("data").$type<Record<string, string>>().default({}).notNull(),
  // Riwayat percakapan terakhir (pelanggan/bot/petugas) agar maksud pesan singkat dipahami dari konteks.
  // Dibatasi di aplikasi (12 pesan, 24 jam); sandi WiFi tidak pernah dicatat.
  history: jsonb("history").$type<{ r: "u" | "b" | "a"; t: string; at: string }[]>().default([]).notNull(),
  pinFailed: integer("pin_failed").default(0).notNull(),
  pinLockedUntil: timestamp("pin_locked_until", { withTimezone: true }),
  pausedUntil: timestamp("paused_until", { withTimezone: true }),
  updatedAt: timestamp("updated_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
});
