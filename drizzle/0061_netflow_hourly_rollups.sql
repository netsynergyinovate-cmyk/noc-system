-- Agregat NetFlow per jam persisten (retensi 8 hari) untuk rentang
-- 3/7 hari; mentah netflow_samples terkunci 48 jam. Backend Go juga
-- membuat tabel ini bila belum ada (netflow/rollup.go), jadi migrasi
-- idempoten terhadap urutan deploy mana pun.
CREATE TABLE IF NOT EXISTS "netflow_hourly_rollups" (
	"bucket_hour" timestamp with time zone NOT NULL,
	"router_id" uuid,
	"customer_id" uuid,
	"router_key" text DEFAULT '' NOT NULL,
	"customer_key" text DEFAULT '' NOT NULL,
	"direction" text DEFAULT '' NOT NULL,
	"src_ip" text NOT NULL,
	"dst_ip" text NOT NULL,
	"src_port" integer NOT NULL,
	"dst_port" integer NOT NULL,
	"protocol" text NOT NULL,
	"bytes" bigint NOT NULL,
	"packets" bigint NOT NULL,
	"flows" bigint NOT NULL,
	CONSTRAINT "netflow_hourly_rollups_bucket_hour_router_key_customer_key_direction_src_ip_dst_ip_src_port_dst_port_protocol_pk" PRIMARY KEY("bucket_hour","router_key","customer_key","direction","src_ip","dst_ip","src_port","dst_port","protocol")
);
--> statement-breakpoint
DO $$ BEGIN
	ALTER TABLE "netflow_hourly_rollups" ADD CONSTRAINT "netflow_hourly_rollups_router_id_routers_id_fk" FOREIGN KEY ("router_id") REFERENCES "public"."routers"("id") ON DELETE set null ON UPDATE no action;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;--> statement-breakpoint
DO $$ BEGIN
	ALTER TABLE "netflow_hourly_rollups" ADD CONSTRAINT "netflow_hourly_rollups_customer_id_customers_id_fk" FOREIGN KEY ("customer_id") REFERENCES "public"."customers"("id") ON DELETE set null ON UPDATE no action;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;--> statement-breakpoint
CREATE INDEX IF NOT EXISTS "netflow_hourly_rollups_customer_idx" ON "netflow_hourly_rollups" USING btree ("customer_id","bucket_hour");