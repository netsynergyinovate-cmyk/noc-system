import { sql } from "drizzle-orm";
import {
  check,
  index,
  integer,
  jsonb,
  pgTable,
  text,
  timestamp,
  uuid,
} from "drizzle-orm/pg-core";
import { customers } from "./customers";

// Bot WhatsApp pelanggan (PRD "bot pelanggan.md"). PIN aktivasi rumah, disimpan hash scrypt;
// PIN asli hanya ditampilkan sekali ke admin saat dibuat.
export const botPins = pgTable("bot_pins", {
  customerId: uuid("customer_id")
    .primaryKey()
    .references(() => customers.id, { onDelete: "cascade" }),
  pinHash: text("pin_hash").notNull(),
  createdAt: timestamp("created_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
});

// Nomor WA yang boleh memakai bot atas nama satu pelanggan: 1 primary + maks 2 member
// (batas 3 dijaga aplikasi di dalam advisory lock). Satu nomor hanya untuk satu rumah.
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

// Status percakapan per nomor (state machine, kunci PIN, jeda saat admin mengambil alih).
export const botSessions = pgTable("bot_sessions", {
  phone: text("phone").primaryKey(),
  state: text("state").default("idle").notNull(),
  data: jsonb("data").$type<Record<string, string>>().default({}).notNull(),
  pinFailed: integer("pin_failed").default(0).notNull(),
  pinLockedUntil: timestamp("pin_locked_until", { withTimezone: true }),
  pausedUntil: timestamp("paused_until", { withTimezone: true }),
  updatedAt: timestamp("updated_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
});
