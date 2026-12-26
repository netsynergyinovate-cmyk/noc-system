CREATE TABLE "wa_receipts" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"code" text NOT NULL,
	"kind" text NOT NULL,
	"phone" text NOT NULL,
	"cust_id" text,
	"cust_name" text NOT NULL,
	"package_name" text,
	"amount" integer NOT NULL,
	"paid_at" timestamp with time zone NOT NULL,
	"method" text,
	"cashier" text,
	"periode" text,
	"period_end" text,
	"due_date" text,
	"created_by" text NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "wa_receipts_code_unique" UNIQUE("code"),
	CONSTRAINT "wa_receipts_kind_check" CHECK ("wa_receipts"."kind" in ('cashier', 'transfer'))
);
--> statement-breakpoint
ALTER TABLE "wa_receipts" ADD CONSTRAINT "wa_receipts_created_by_user_id_fk" FOREIGN KEY ("created_by") REFERENCES "public"."user"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "wa_receipts_paid_idx" ON "wa_receipts" USING btree ("paid_at");