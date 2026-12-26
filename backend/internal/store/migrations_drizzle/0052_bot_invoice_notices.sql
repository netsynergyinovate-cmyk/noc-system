CREATE TABLE "bot_invoice_notices" (
	"invoice_code" text NOT NULL,
	"kind" text NOT NULL,
	"phone" text NOT NULL,
	"sent_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "bot_invoice_notices_invoice_code_kind_phone_pk" PRIMARY KEY("invoice_code","kind","phone"),
	CONSTRAINT "bot_invoice_notices_kind_check" CHECK ("bot_invoice_notices"."kind" in ('reminder', 'paid'))
);
--> statement-breakpoint
ALTER TABLE "runsnet_customers" ADD COLUMN "phone" text;