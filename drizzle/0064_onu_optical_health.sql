-- Kesehatan Optik OLT (ACC Revisi B pengguna 28 Des 2026): suhu,
-- tegangan, arus bias laser ONU dari "show optical-diag" HSGQ.
-- Collector/API/rollup semuanya backend Go; backend juga menambah
-- kolom ini idempoten (optical.EnsureSchema), jadi urutan deploy
-- backend/app mana pun aman. CATATAN ANTRE: Ping Klien dan Arsip
-- Trafik PON sama-sama memakai 0063 di branch antre; bila keduanya
-- merge lebih dulu, nomor file+jurnal ini wajib digeser mengikuti
-- urutan merge sebelum deploy.
ALTER TABLE "olt_onus" ADD COLUMN IF NOT EXISTS "laser_temp_c" numeric(5, 1);--> statement-breakpoint
ALTER TABLE "olt_onus" ADD COLUMN IF NOT EXISTS "laser_voltage_v" numeric(4, 2);--> statement-breakpoint
ALTER TABLE "olt_onus" ADD COLUMN IF NOT EXISTS "laser_current_ma" numeric(6, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_history" ADD COLUMN IF NOT EXISTS "laser_temp_c" numeric(5, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_history" ADD COLUMN IF NOT EXISTS "laser_voltage_v" numeric(4, 2);--> statement-breakpoint
ALTER TABLE "onu_optical_history" ADD COLUMN IF NOT EXISTS "laser_current_ma" numeric(6, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_hourly" ADD COLUMN IF NOT EXISTS "temp_avg" numeric(5, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_hourly" ADD COLUMN IF NOT EXISTS "temp_max" numeric(5, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_hourly" ADD COLUMN IF NOT EXISTS "voltage_avg" numeric(4, 2);--> statement-breakpoint
ALTER TABLE "onu_optical_hourly" ADD COLUMN IF NOT EXISTS "current_avg" numeric(6, 1);--> statement-breakpoint
ALTER TABLE "onu_optical_hourly" ADD COLUMN IF NOT EXISTS "current_max" numeric(6, 1);
