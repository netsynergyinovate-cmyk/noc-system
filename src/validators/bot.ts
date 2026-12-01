import { z } from "zod";

// Nomor = digit saja (plugin sudah membuang @s.whatsapp.net / +), panjang E.164.
const phone = z.string().regex(/^\d{8,15}$/, "Nomor tidak valid");

export const botInboundSchema = z
  .object({
    phone,
    text: z.string().max(4000),
    name: z.string().max(100).optional(),
    fromOwner: z.boolean().optional(),
  })
  .strict();

export const botPhoneParamSchema = z.object({ phone });

// ID pelanggan = username PPPoE tanpa @domain.
const code = z.string().trim().min(2).max(64);
export const botCodeParamSchema = z.object({ code });
export const botPhoneAddSchema = z.object({ code, phone }).strict();
export const botHistorySchema = z.object({ phone, text: z.string().min(1).max(4000) }).strict();
export const botSessionActionSchema = z.object({ phone, action: z.enum(["pause", "resume"]) }).strict();
