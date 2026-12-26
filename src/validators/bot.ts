import { z } from "zod";

// Nomor = digit saja (plugin sudah membuang @s.whatsapp.net / +), panjang E.164.
const phone = z.string().regex(/^\d{8,15}$/, "Nomor tidak valid");

export const botInboundSchema = z
  .object({
    phone,
    text: z.string().max(4000),
    name: z.string().max(100).optional(),
    fromOwner: z.boolean().optional(),
    // Batch 27: id pesan gateway opsional aditif (dedupe berflag GO_BOT_DEDUPE;
    // flag mati = diterima lalu diabaikan, perilaku lama persis).
    messageId: z.string().min(1).max(255).optional(),
  })
  .strict();

export const botPhoneParamSchema = z.object({ phone });

// ID pelanggan = username PPPoE tanpa @domain.
const code = z.string().trim().min(2).max(64);
export const botCodeParamSchema = z.object({ code });
export const botPhoneAddSchema = z.object({ code, phone }).strict();
export const botHistorySchema = z.object({ phone, text: z.string().min(1).max(4000) }).strict();
// Kode invoice RunsNet, mis. INVRT202412000123.
export const invoiceCodeSchema = z.string().regex(/^[A-Za-z0-9_-]{3,64}$/, "Kode invoice tidak valid");
export const botInvoiceSentSchema = z
  .object({ invoiceCode: invoiceCodeSchema, kind: z.enum(["reminder", "paid"]), phone, caption: z.string().min(1).max(2000) })
  .strict();
export const botSessionActionSchema = z.object({ phone, action: z.enum(["pause", "resume"]) }).strict();

// Bukti transfer: isi struk dibaca model vision di Hermes. Field tak terbaca = "" / null, bukan tebakan.
const short = (max: number) => z.string().trim().max(max).default("");
export const botPaymentProofSchema = z
  .object({
    phone,
    name: z.string().max(100).optional(),
    imageHash: z.string().regex(/^[a-f0-9]{64}$/, "Sidik gambar harus sha256 hex"),
    read: z
      .object({
        success: z.boolean(),
        amount: z.number().int().min(0).max(100_000_000).nullable(),
        recipientName: short(80),
        recipientAccount: short(40),
        senderName: short(80),
        bank: short(40),
        reference: short(80),
        paidAt: z.string().regex(/^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?$/).nullable(),
      })
      .strict(),
  })
  .strict();
