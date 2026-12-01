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
