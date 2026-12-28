-- Arsip Trafik PON rollup 1 menit (ACC pengguna 28 Des 2026):
-- bucket 1 menit per VLAN PON dari delta counter MikroTik, upsert
-- aditif oleh collector Go traffic-vlans; live per detik tetap di
-- memori, tidak ditulis per detik lagi. Retensi rollup 90 hari.
-- Backend Go juga membuat tabel ini bila belum ada
-- (store/vlan_rollup.go) + backfill idempoten dari
-- vlan_traffic_samples, jadi migrasi idempoten terhadap urutan
-- deploy mana pun. Tabel sampel lama tidak dihapus.
CREATE TABLE IF NOT EXISTS "vlan_traffic_rollup_1m" (
	"bucket_start" timestamp with time zone NOT NULL,
	"vlan_name" text NOT NULL,
	"pon_index" integer NOT NULL,
	"dl_bytes" bigint DEFAULT 0 NOT NULL,
	"ul_bytes" bigint DEFAULT 0 NOT NULL,
	"dl_peak_mbps" double precision DEFAULT 0 NOT NULL,
	"ul_peak_mbps" double precision DEFAULT 0 NOT NULL,
	"sample_count" integer DEFAULT 0 NOT NULL,
	"covered_seconds" double precision DEFAULT 0 NOT NULL,
	CONSTRAINT "vlan_traffic_rollup_1m_bucket_start_vlan_name_pk" PRIMARY KEY("bucket_start","vlan_name")
);
--> statement-breakpoint
CREATE INDEX IF NOT EXISTS "vlan_traffic_rollup_1m_vlan_bucket_idx" ON "vlan_traffic_rollup_1m" USING btree ("vlan_name","bucket_start" DESC NULLS LAST);
