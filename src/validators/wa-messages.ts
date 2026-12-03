import { z } from "zod";
import { normalizePhone } from "@/lib/dashboard/whatsapp";
import { invoiceCodeSchema } from "./bot";

// Batas WhatsApp untuk gambar ~5 MB; PDF dibatasi sama supaya satu baris antrean tetap kecil.
export const WA_MEDIA_MAX_BYTES = 5 * 1024 * 1024;
export const WA_MEDIA_MIMES = ["image/jpeg", "image/png", "image/webp", "application/pdf"] as const;

const base64 = z
  .string()
  .regex(/^[A-Za-z0-9+/]+={0,2}$/, "Bukan base64 (tanpa awalan data:)")
  .refine((s) => Math.floor((s.length * 3) / 4) <= WA_MEDIA_MAX_BYTES, "Media maksimal 5 MB");
const media = z
  .object({ base64, mime: z.enum(WA_MEDIA_MIMES), fileName: z.string().trim().min(1).max(120).optional() })
  .strict();

// Gambar invoice NOC yang ikut dikirim (pesan kedua setelah teks). custId boleh berakhiran @domain (username PPPoE).
const invoice = z
  .object({
    code: invoiceCodeSchema.optional(),
    custId: z
      .string()
      .trim()
      .transform((v) => v.split("@")[0])
      .pipe(z.string().regex(/^[A-Za-z0-9_-]{1,32}$/, "ID pelanggan tidak valid"))
      .optional(),
    expect: z.enum(["paid", "unpaid"]).optional(),
  })
  .strict()
  .refine((v) => v.code || v.custId, { message: "Isi invoice.code atau invoice.custId" });

// Aplikasi luar (Kasir) -> antrean. Nomor 08xx/62xx/+62xx dinormalkan ke 62xx.
export const waSendSchema = z
  .object({
    to: z.string().transform((v, ctx) => normalizePhone(v) || (ctx.addIssue({ code: "custom", message: "Nomor HP tidak valid" }), z.NEVER)),
    text: z.string().trim().max(4000).optional(),
    media: media.optional(),
    invoice: invoice.optional(),
    ref: z.string().trim().min(1).max(100).optional(),
  })
  .strict()
  .refine((v) => v.text || v.media || v.invoice, { message: "Isi text, media, atau invoice", path: ["text"] })
  .refine((v) => !(v.media && v.invoice), { message: "Pilih media ATAU invoice", path: ["invoice"] });
export type WaSendInput = z.infer<typeof waSendSchema>;

export const waIdSchema = z.string().uuid();
export const waInboxQuerySchema = z.object({
  after: z.coerce.number().int().min(0).default(0),
  limit: z.coerce.number().int().min(1).max(100).default(50),
});
export const waInboxIdSchema = z.coerce.number().int().positive();

// Hermes -> NOC.
const phone = z.string().regex(/^\d{8,15}$/, "Nomor tidak valid");
export const waOutboxResultSchema = z
  .object({ id: waIdSchema, ok: z.boolean(), error: z.string().max(500).optional() })
  .strict();
export const waInboxCreateSchema = z
  .object({
    phone,
    name: z.string().max(100).optional(),
    text: z.string().max(4000),
    mediaBase64: base64.optional(),
    mediaMime: z.string().max(100).optional(),
    fileName: z.string().max(120).optional(),
  })
  .strict();
