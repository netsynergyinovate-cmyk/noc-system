import { sql } from "drizzle-orm";
import { check, index, integer, jsonb, pgTable, text, timestamp, uuid } from "drizzle-orm/pg-core";
import { customers } from "./customers";

// Bukti transfer yang dikirim pelanggan lewat WhatsApp, dibaca model vision di Hermes lalu diperiksa NOC
// (src/lib/bot/payment-proof.ts). verified = lolos semua cek, bukti lunas langsung dikirim (kasir tetap mencatat di
// RunsNet); review = ada cek gagal, diteruskan ke petugas; waiting_name = nomor belum terdaftar, bot menanyakan nama.
// No. transaksi dan sidik gambar unik: struk yang sama tidak bisa dipakai dua kali.
export const botPaymentClaims = pgTable(
  "bot_payment_claims",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    phone: text("phone").notNull(),
    customerId: uuid("customer_id").references(() => customers.id, { onDelete: "set null" }),
    status: text("status").$type<"verified" | "review" | "waiting_name">().notNull(),
    amount: integer("amount"),
    bankRef: text("bank_ref").unique(),
    imageHash: text("image_hash").notNull().unique(),
    read: jsonb("read").$type<Record<string, unknown>>().notNull(),
    reasons: jsonb("reasons").$type<string[]>().default([]).notNull(),
    invoiceCodes: jsonb("invoice_codes").$type<string[]>().default([]).notNull(),
    paidAt: timestamp("paid_at", { withTimezone: true }),
    createdAt: timestamp("created_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (table) => [
    index("bot_payment_claims_customer_idx").on(table.customerId),
    check("bot_payment_claims_status_check", sql`${table.status} in ('verified', 'review', 'waiting_name')`),
  ],
);
