import { z } from "zod";

// Pengaturan yang boleh diubah dari menu Telegram (tabel bot_settings).
export const botSettingSchema = z.discriminatedUnion("key", [
  z.object({ key: z.literal("brand"), value: z.string().trim().max(60) }).strict(),
  z
    .object({
      key: z.literal("send_hours"),
      value: z
        .string()
        .trim()
        .regex(/^\d{1,2}-\d{1,2}$/, "Format jam: mulai-selesai, mis. 8-20")
        .refine((v) => {
          const [a, b] = v.split("-").map(Number);
          return a >= 0 && b <= 24 && a < b;
        }, "Jam mulai harus lebih kecil dari jam selesai (0-24)"),
    })
    .strict(),
]);
export type BotSettingInput = z.infer<typeof botSettingSchema>;

export const botReportQuerySchema = z.object({
  range: z.enum(["day", "week"]).default("day"),
  format: z.enum(["json", "csv"]).default("json"),
});

export const botSearchQuerySchema = z.object({ q: z.string().trim().min(2, "Minimal 2 huruf").max(60) });

// Jejak aksi menu Telegram di audit_log: siapa (ID Telegram + peran), apa, ke mana. Tanpa rahasia.
export const botAuditSchema = z
  .object({
    action: z.string().regex(/^tg_[a-z_]{2,40}$/, "Aksi tidak valid"),
    target: z.string().trim().min(1).max(120),
    detail: z.record(z.string(), z.union([z.string().max(300), z.number(), z.boolean()])).default({}),
  })
  .strict();

export const botRecipientsQuerySchema = z.union([
  z.object({ routerId: z.string().uuid() }).strict(),
  z.object({ odp: z.string().trim().min(1).max(100) }).strict(),
]);

export const botCustomerCodeSchema = z.string().trim().regex(/^[A-Za-z0-9._-]{1,60}$/, "ID pelanggan tidak valid");
