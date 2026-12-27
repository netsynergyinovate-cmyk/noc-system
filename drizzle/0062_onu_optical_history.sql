-- Riwayat Redaman FTTH tahap 1 (ACC pengguna 28 Des 2026): snapshot
-- Rx/Tx ONU tiap 5 menit dari pembacaan OLT existing (olt_onus),
-- mentah 7 hari, rollup per jam 90 hari, rollup per hari 1 tahun.
-- Collector, rollup, retensi, dan API semuanya backend Go
-- (backend/internal/optical); backend juga membuat tabel ini bila
-- belum ada, jadi migrasi idempoten terhadap urutan deploy mana pun.
CREATE TABLE IF NOT EXISTS "onu_optical_history" (
	"onu_id" uuid NOT NULL,
	"customer_id" uuid,
	"pon_index" integer NOT NULL,
	"rx_power" numeric(6, 2) NOT NULL,
	"tx_power" numeric(6, 2),
	"status" text DEFAULT 'online' NOT NULL,
	"captured_at" timestamp with time zone NOT NULL,
	CONSTRAINT "onu_optical_history_onu_id_captured_at_pk" PRIMARY KEY("onu_id","captured_at")
);
--> statement-breakpoint
DO $$ BEGIN
	ALTER TABLE "onu_optical_history" ADD CONSTRAINT "onu_optical_history_onu_id_olt_onus_id_fk" FOREIGN KEY ("onu_id") REFERENCES "public"."olt_onus"("id") ON DELETE cascade ON UPDATE no action;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;--> statement-breakpoint
CREATE INDEX IF NOT EXISTS "onu_optical_history_captured_idx" ON "onu_optical_history" USING btree ("captured_at");--> statement-breakpoint
CREATE INDEX IF NOT EXISTS "onu_optical_history_customer_idx" ON "onu_optical_history" USING btree ("customer_id","captured_at");--> statement-breakpoint
CREATE TABLE IF NOT EXISTS "onu_optical_hourly" (
	"onu_id" uuid NOT NULL,
	"bucket_hour" timestamp with time zone NOT NULL,
	"customer_id" uuid,
	"pon_index" integer NOT NULL,
	"rx_avg" numeric(6, 2) NOT NULL,
	"rx_min" numeric(6, 2) NOT NULL,
	"rx_max" numeric(6, 2) NOT NULL,
	"tx_avg" numeric(6, 2),
	"samples" integer NOT NULL,
	CONSTRAINT "onu_optical_hourly_onu_id_bucket_hour_pk" PRIMARY KEY("onu_id","bucket_hour")
);
--> statement-breakpoint
DO $$ BEGIN
	ALTER TABLE "onu_optical_hourly" ADD CONSTRAINT "onu_optical_hourly_onu_id_olt_onus_id_fk" FOREIGN KEY ("onu_id") REFERENCES "public"."olt_onus"("id") ON DELETE cascade ON UPDATE no action;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;--> statement-breakpoint
CREATE INDEX IF NOT EXISTS "onu_optical_hourly_bucket_idx" ON "onu_optical_hourly" USING btree ("bucket_hour");--> statement-breakpoint
CREATE TABLE IF NOT EXISTS "onu_optical_daily" (
	"onu_id" uuid NOT NULL,
	"bucket_day" date NOT NULL,
	"customer_id" uuid,
	"pon_index" integer NOT NULL,
	"rx_avg" numeric(6, 2) NOT NULL,
	"rx_min" numeric(6, 2) NOT NULL,
	"rx_max" numeric(6, 2) NOT NULL,
	"tx_avg" numeric(6, 2),
	"samples" integer NOT NULL,
	CONSTRAINT "onu_optical_daily_onu_id_bucket_day_pk" PRIMARY KEY("onu_id","bucket_day")
);
--> statement-breakpoint
DO $$ BEGIN
	ALTER TABLE "onu_optical_daily" ADD CONSTRAINT "onu_optical_daily_onu_id_olt_onus_id_fk" FOREIGN KEY ("onu_id") REFERENCES "public"."olt_onus"("id") ON DELETE cascade ON UPDATE no action;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;
