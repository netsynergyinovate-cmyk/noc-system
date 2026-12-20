CREATE UNIQUE INDEX IF NOT EXISTS "wa_outbox_ref_unique" ON "wa_outbox" USING btree ("ref") WHERE "wa_outbox"."ref" is not null;
