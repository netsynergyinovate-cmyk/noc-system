import { check, pgTable, text, timestamp, uuid } from "drizzle-orm/pg-core";
import { sql } from "drizzle-orm";

// Keputusan pengguna 2026-12-03: pembayaran hanya transfer rekening (BRI) dan tunai.
export const paymentMethodKinds = ["bank", "tunai"] as const;
export type PaymentMethodKind = (typeof paymentMethodKinds)[number];

// Cara bayar yang ditampilkan di invoice WhatsApp pelanggan. Dikelola di halaman Billing aplikasi NOC
// (bukan RunsNet / env Coolify). Nomor rekening bukan rahasia: memang dikirim ke pelanggan.
export const paymentMethods = pgTable(
  "payment_methods",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    kind: text("kind").$type<PaymentMethodKind>().notNull(),
    name: text("name").notNull(), // "BRI", "Kantor Net Synergy"
    accountNumber: text("account_number"),
    accountName: text("account_name"),
    createdAt: timestamp("created_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (table) => [check("payment_methods_kind_check", sql`${table.kind} in ('bank', 'tunai')`)],
);
