import { doublePrecision, index, integer, pgTable, text, timestamp } from "drizzle-orm/pg-core";

// Salinan pelanggan dari Aplikasi Kasir (PUT /api/v1/kasir/customers), termasuk yang PPPoE-nya belum ada di router.
// Tersambung ke `customers` lewat pppoe_username saat dibaca; tidak ada FK karena pelanggan router bisa muncul belakangan.
export const kasirRegistrations = pgTable(
  "kasir_registrations",
  {
    kasirId: text("kasir_id").primaryKey(),
    name: text("name").notNull(),
    phone: text("phone"),
    address: text("address"),
    packageName: text("package_name"),
    price: integer("price"),
    pppoeUsername: text("pppoe_username"),
    latitude: doublePrecision("latitude"),
    longitude: doublePrecision("longitude"),
    kasirStatus: text("kasir_status"),
    receivedAt: timestamp("received_at", { withTimezone: true }).defaultNow().notNull(),
    updatedAt: timestamp("updated_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (table) => [index("kasir_registrations_pppoe_idx").on(table.pppoeUsername)],
);
