import {
  check,
  index,
  integer,
  numeric,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
  uuid,
} from "drizzle-orm/pg-core";
import { sql } from "drizzle-orm";
import { customers } from "./customers";
import { olts } from "./olts";

export const onuStatuses = ["online", "offline", "los"] as const;
export type OnuStatus = (typeof onuStatuses)[number];

// Alasan putus yang DILAPORKAN OLT (riwayat alarm HSGQ, bukan tebakan):
// dying_gasp = ONU melapor kehilangan daya sebelum putus (listrik mati);
// laser_out = ONU berhenti memancar tanpa dying gasp (cahaya hilang: kabel/konektor).
export const onuDownCauses = ["dying_gasp", "laser_out"] as const;
export type OnuDownCause = (typeof onuDownCauses)[number];

// Kondisi optik terakhir tiap ONU. Satu baris per ONU (di-upsert). Satu
// pelanggan paling banyak punya satu ONU; ONU yang belum dipetakan ke pelanggan
// tetap disimpan dengan customer_id kosong.
export const oltOnus = pgTable(
  "olt_onus",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    oltId: uuid("olt_id")
      .notNull()
      .references(() => olts.id, { onDelete: "cascade" }),
    ponIndex: integer("pon_index").notNull(),
    onuIndex: integer("onu_index").notNull(),
    // Deskripsi/nama ONU di OLT dan SN/MAC; bahan pencocokan otomatis ke pelanggan.
    description: text("description"),
    // "Vendor tipe" ONU dari OLT (mis. "ZICG GM22"); kosong bila OLT tidak melaporkannya.
    model: text("model"),
    serialNumber: text("serial_number"),
    customerId: uuid("customer_id").references(() => customers.id, {
      onDelete: "set null",
    }),
    rxPower: numeric("rx_power", { precision: 6, scale: 2, mode: "number" }),
    txPower: numeric("tx_power", { precision: 6, scale: 2, mode: "number" }),
    attenuation: numeric("attenuation", {
      precision: 6,
      scale: 2,
      mode: "number",
    }),
    status: text("status").$type<OnuStatus>().default("offline").notNull(),
    capturedAt: timestamp("captured_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    // Pertama kali backend melihat ONU ini (diganti bila slot yang sama dipakai
    // ONU lain). Penentu "ONU baru" untuk pengikatan profil TR-069 otomatis.
    firstSeenAt: timestamp("first_seen_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    // Awal putus yang sedang berlangsung (diisi poller Go); NULL selama online.
    // Bahan kandidat ONU basi. Baris yang sudah offline saat migrasi 0048 diisi
    // waktu migrasi, jadi lama offline sebelum itu tidak diketahui (batas bawah).
    offlineSince: timestamp("offline_since", { withTimezone: true }),
    // Kapan backend mengikat profil TR-069 ke ONU ini; kosong = belum.
    tr069BoundAt: timestamp("tr069_bound_at", { withTimezone: true }),
    // Alasan putus dari OLT untuk putus yang sedang berlangsung; NULL selama
    // online atau bila OLT tidak melaporkan alasannya (diisi poller Go).
    lastDownCause: text("last_down_cause").$type<OnuDownCause>(),
  },
  (table) => [
    unique("olt_onus_olt_pon_onu_unique").on(
      table.oltId,
      table.ponIndex,
      table.onuIndex,
    ),
    uniqueIndex("olt_onus_customer_unique").on(table.customerId),
    index("olt_onus_olt_pon_idx").on(table.oltId, table.ponIndex),
    check(
      "olt_onus_status_check",
      sql`${table.status} in ('online', 'offline', 'los')`,
    ),
    check(
      "olt_onus_last_down_cause_check",
      sql`${table.lastDownCause} in ('dying_gasp', 'laser_out')`,
    ),
  ],
);
