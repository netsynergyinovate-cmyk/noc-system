CREATE TABLE "bot_payment_claims" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"phone" text NOT NULL,
	"customer_id" uuid,
	"status" text NOT NULL,
	"amount" integer,
	"bank_ref" text,
	"image_hash" text NOT NULL,
	"read" jsonb NOT NULL,
	"reasons" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"invoice_codes" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"paid_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "bot_payment_claims_bank_ref_unique" UNIQUE("bank_ref"),
	CONSTRAINT "bot_payment_claims_image_hash_unique" UNIQUE("image_hash"),
	CONSTRAINT "bot_payment_claims_status_check" CHECK ("bot_payment_claims"."status" in ('verified', 'review', 'waiting_name'))
);
--> statement-breakpoint
ALTER TABLE "bot_payment_claims" ADD CONSTRAINT "bot_payment_claims_customer_id_customers_id_fk" FOREIGN KEY ("customer_id") REFERENCES "public"."customers"("id") ON DELETE set null ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "bot_payment_claims_customer_idx" ON "bot_payment_claims" USING btree ("customer_id");