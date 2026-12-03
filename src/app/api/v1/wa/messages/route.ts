import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { invoiceImageForWaAny, receiptImageForWa } from "@/services/bot-invoice.service";
import { queueWaMessage } from "@/services/wa-messages.service";
import { waSendSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Batas caption WhatsApp; teks lebih panjang dikirim sebagai pesan terpisah sebelum gambar.
const CAPTION_MAX = 1024;

// Aplikasi luar (Kasir) mengantre pesan WhatsApp: teks, atau gambar/PDF base64 + caption. Dikirim Hermes ±10 dtk
// kemudian; status lewat GET /api/v1/wa/messages/{id}. Butuh API key read-write milik akun ber-izin billing:manage.
// Gambar bukti lunas NOC ikut terkirim, dengan teks sebagai caption (satu pesan):
// - `receipt` (struk Kasir): digambar langsung dari data struk, tanpa menunggu RunsNet;
// - `invoice` {code|custId, expect}: dari data RunsNet; status tidak cocok = gambar dilewati, teks tetap terkirim.
// `data.image` = id pesan bergambar, atau alasan bila gambar tidak dilampirkan.
export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const { invoice, receipt, ...input } = waSendSchema.parse(await readJson(request));
    const img = receipt
      ? await receiptImageForWa(receipt).catch((err: Error) => {
          console.error("Gambar struk Kasir gagal dibuat:", err);
          return { skip: `gambar gagal dibuat: ${err.message}` };
        })
      : invoice
        ? await invoiceImageForWaAny(invoice)
        : null;
    if (img && "skip" in img && !input.text) throw new ApiError(422, "INVOICE_IMAGE_SKIPPED", img.skip);
    const media = img && !("skip" in img) ? { base64: img.base64, mime: "image/png" as const, fileName: `invoice-${img.code.replace(/\//g, "-")}.png` } : undefined;
    const together = media && [...(input.text ?? "")].length <= CAPTION_MAX;
    const data = input.text || input.media || together ? await queueWaMessage(session.user.id, together ? { ...input, media } : input) : null;
    const image = !img
      ? null
      : "skip" in img
        ? img.skip
        : together
          ? data!.id
          : (await queueWaMessage(session.user.id, { to: input.to, ref: input.ref, media })).id;
    return Response.json({ data: { ...(data ?? {}), id: data?.id ?? image, image } }, { status: 202 });
  });
}
