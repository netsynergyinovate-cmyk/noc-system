CREATE TABLE "bot_inbound_dedupe" (
	"dedupe_hash" text PRIMARY KEY NOT NULL,
	"owner_token" text NOT NULL,
	"status" text NOT NULL,
	"action" text,
	"claimed_at" timestamp with time zone DEFAULT now() NOT NULL,
	"completed_at" timestamp with time zone,
	CONSTRAINT "bot_inbound_dedupe_status_check" CHECK ("bot_inbound_dedupe"."status" in ('processing', 'done')),
	CONSTRAINT "bot_inbound_dedupe_action_check" CHECK ("bot_inbound_dedupe"."action" is null or "bot_inbound_dedupe"."action" in ('reply', 'mute', 'llm')),
	CONSTRAINT "bot_inbound_dedupe_hash_check" CHECK ("bot_inbound_dedupe"."dedupe_hash" ~ '^[a-f0-9]{64}$'),
	CONSTRAINT "bot_inbound_dedupe_owner_check" CHECK ("bot_inbound_dedupe"."owner_token" ~ '^[a-f0-9]{32}$')
);
--> statement-breakpoint
CREATE INDEX "bot_inbound_dedupe_claimed_idx" ON "bot_inbound_dedupe" USING btree ("claimed_at");