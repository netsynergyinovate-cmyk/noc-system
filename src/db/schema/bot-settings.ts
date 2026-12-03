import { pgTable, text, timestamp } from "drizzle-orm/pg-core";
import { user } from "./user";

// Pengaturan bot yang diubah pemilik dari menu Telegram (tanpa redeploy): brand invoice & jam kirim invoice.
// Kunci yang dikenal ada di validators/bot-admin.ts; baris tidak ada = nilai bawaan (env / kode).
export const botSettings = pgTable("bot_settings", {
  key: text("key").primaryKey(),
  value: text("value").notNull(),
  updatedBy: text("updated_by").references(() => user.id, { onDelete: "set null" }),
  updatedAt: timestamp("updated_at", { withTimezone: true }).defaultNow().notNull(),
});
