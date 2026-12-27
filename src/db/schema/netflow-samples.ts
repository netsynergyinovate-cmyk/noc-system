import {
  bigint,
  check,
  index,
  integer,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uuid,
} from "drizzle-orm/pg-core";
import { sql } from "drizzle-orm";
import { customers } from "./customers";
import { routers } from "./routers";

// Aliran NetFlow. Backend Go (netflow/aggregate.go) menulis agregat per
// pelanggan per 5 menit: satu baris per arah per lawan (IP + port layanan +
// protokol), hanya 10 lawan terbesar per pelanggan per arah per bucket plus
// satu baris "lainnya" (IP lawan 0.0.0.0). `captured_at` = awal bucket.
//
// `dst_port` adalah port layanan lawan untuk KEDUA arah (unduh juga), supaya
// pengelompokan per layanan (443 = HTTPS) berlaku sama; `src_port` = 0.
// `src_ip`/`dst_ip` tetap arah sebenarnya.
export const netflowSamples = pgTable(
  "netflow_samples",
  {
    id: uuid("id").defaultRandom().primaryKey(),
    routerId: uuid("router_id").references(() => routers.id, {
      onDelete: "set null",
    }),
    // Pelanggan pemilik IP sesi saat aliran diterima; kosong = bukan pelanggan.
    customerId: uuid("customer_id").references(() => customers.id, {
      onDelete: "set null",
    }),
    // up = dari pelanggan (unggah), down = ke pelanggan (unduh).
    direction: text("direction").$type<"up" | "down">(),
    srcIp: text("src_ip").notNull(),
    dstIp: text("dst_ip").notNull(),
    srcPort: integer("src_port").notNull(),
    dstPort: integer("dst_port").notNull(),
    protocol: text("protocol").notNull(),
    bytes: bigint("bytes", { mode: "number" }).notNull(),
    packets: integer("packets").default(1).notNull(),
    // Jumlah flow yang digabung ke baris ini.
    flows: integer("flows").default(1).notNull(),
    capturedAt: timestamp("captured_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (table) => [
    index("netflow_captured_idx").on(table.capturedAt.desc()),
    index("netflow_src_ip_idx").on(table.srcIp, table.capturedAt.desc()),
    index("netflow_dst_port_idx").on(table.dstPort, table.capturedAt.desc()),
    index("netflow_customer_idx").on(table.customerId, table.capturedAt.desc()),
    check(
      "netflow_direction_check",
      sql`${table.direction} is null or ${table.direction} in ('up', 'down')`,
    ),
  ],
);

// Agregat NetFlow per jam persisten (retensi 8 hari) untuk rentang
// 3/7 hari; mentah netflow_samples terkunci 48 jam. Backend Go
// (netflow/rollup.go) mengisi ulang jam-jam selesai tiap purge dan
// membacanya UNION ALL dengan mentah sesudah cutoff 48 jam.
// router_key/customer_key = '' bila id NULL supaya PK grain utuh;
// direction '' berarti NULL di mentah.
export const netflowHourlyRollups = pgTable(
  "netflow_hourly_rollups",
  {
    bucketHour: timestamp("bucket_hour", { withTimezone: true }).notNull(),
    routerId: uuid("router_id").references(() => routers.id, {
      onDelete: "set null",
    }),
    customerId: uuid("customer_id").references(() => customers.id, {
      onDelete: "set null",
    }),
    routerKey: text("router_key").default("").notNull(),
    customerKey: text("customer_key").default("").notNull(),
    direction: text("direction").default("").notNull(),
    srcIp: text("src_ip").notNull(),
    dstIp: text("dst_ip").notNull(),
    srcPort: integer("src_port").notNull(),
    dstPort: integer("dst_port").notNull(),
    protocol: text("protocol").notNull(),
    bytes: bigint("bytes", { mode: "number" }).notNull(),
    packets: bigint("packets", { mode: "number" }).notNull(),
    flows: bigint("flows", { mode: "number" }).notNull(),
  },
  (table) => [
    primaryKey({
      columns: [
        table.bucketHour,
        table.routerKey,
        table.customerKey,
        table.direction,
        table.srcIp,
        table.dstIp,
        table.srcPort,
        table.dstPort,
        table.protocol,
      ],
    }),
    index("netflow_hourly_rollups_customer_idx").on(
      table.customerId,
      table.bucketHour,
    ),
  ],
);
