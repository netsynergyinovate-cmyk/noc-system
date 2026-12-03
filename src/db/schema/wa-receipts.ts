import { sql } from "drizzle-orm";
import { check, index, integer, pgTable, text, timestamp, uuid } from "drizzle-orm/pg-core";
import { user } from "./user";

// Bukti bayar dari struk Aplikasi Kasir yang dikirim NOC lewat WhatsApp. QR di gambar hanya membawa id baris ini
// (bertanda tangan), jadi halaman /verifikasi bisa menampilkan detail lengkap dan QR tetap pendek. Paket/periode/jatuh
// tempo = salinan data RunsNet saat struk dikirim. Kode invoice unik: kirim ulang struk yang sama memperbarui barisnya.
export const waReceipts = pgTable(
  "wa_receipts",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    code: text("code").notNull().unique(),
    kind: text("kind").$type<"cashier" | "transfer">().notNull(),
    phone: text("phone").notNull(),
    custId: text("cust_id"),
    custName: text("cust_name").notNull(),
    packageName: text("package_name"),
    amount: integer("amount").notNull(),
    paidAt: timestamp("paid_at", { withTimezone: true }).notNull(),
    method: text("method"),
    cashier: text("cashier"),
    periode: text("periode"),
    periodEnd: text("period_end"),
    dueDate: text("due_date"),
    createdBy: text("created_by")
      .notNull()
      .references(() => user.id, { onDelete: "cascade" }),
    createdAt: timestamp("created_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (table) => [
    index("wa_receipts_paid_idx").on(table.paidAt),
    check("wa_receipts_kind_check", sql`${table.kind} in ('cashier', 'transfer')`),
  ],
);
