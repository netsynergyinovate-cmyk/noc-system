CREATE TABLE "kasir_registrations" (
	"kasir_id" text PRIMARY KEY NOT NULL,
	"name" text NOT NULL,
	"phone" text,
	"address" text,
	"package_name" text,
	"price" integer,
	"pppoe_username" text,
	"latitude" double precision,
	"longitude" double precision,
	"kasir_status" text,
	"received_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
--> statement-breakpoint
CREATE INDEX "kasir_registrations_pppoe_idx" ON "kasir_registrations" USING btree ("pppoe_username");