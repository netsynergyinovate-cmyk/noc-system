ALTER TABLE "olt_onus" ADD COLUMN "offline_since" timestamp with time zone;--> statement-breakpoint
-- ONU yang sudah offline: lama putus sebelum migrasi tidak diketahui, jadi dihitung mulai sekarang (batas bawah).
UPDATE "olt_onus" SET "offline_since" = now() WHERE "status" <> 'online';
