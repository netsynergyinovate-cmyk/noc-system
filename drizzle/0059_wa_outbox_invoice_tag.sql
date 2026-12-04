ALTER TABLE "wa_outbox" ADD COLUMN "invoice_code" text;--> statement-breakpoint
ALTER TABLE "wa_outbox" ADD COLUMN "invoice_kind" text;--> statement-breakpoint
ALTER TABLE "wa_outbox" ADD CONSTRAINT "wa_outbox_invoice_kind_check" CHECK ("wa_outbox"."invoice_kind" is null or "wa_outbox"."invoice_kind" in ('reminder', 'paid', 'cashier', 'transfer'));--> statement-breakpoint
-- Pesan lama: struk Kasir (ref = kode struk) dan bukti transfer bot (ref = proof:<id klaim>) ikut tampil di log.
UPDATE "wa_outbox" o SET "invoice_code" = r."code", "invoice_kind" = r."kind" FROM "wa_receipts" r WHERE o."ref" = r."code" AND o."invoice_code" IS NULL;--> statement-breakpoint
UPDATE "wa_outbox" o SET "invoice_code" = r."code", "invoice_kind" = 'transfer' FROM "bot_payment_claims" c JOIN "wa_receipts" r ON r."code" = c."invoice_codes" ->> 0 WHERE o."ref" = 'proof:' || c."id"::text AND o."invoice_code" IS NULL;
