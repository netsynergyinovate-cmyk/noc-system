import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { invoiceImageForWaAny } from "@/services/bot-invoice.service";
import { queueWaMessage } from "@/services/wa-messages.service";
import { waSendSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Aplikasi luar (Kasir) mengantre pesan WhatsApp: teks, atau gambar/PDF base64 + caption. Dikirim Hermes ±10 dtk
// kemudian; status lewat GET /api/v1/wa/messages/{id}. Butuh API key read-write milik akun ber-izin billing:manage.
// `invoice` {code|custId, expect}: gambar invoice NOC (merah/hijau) ikut terkirim sebagai pesan kedua setelah teks;
// `data.image` = id pesan gambar, atau alasan bila tidak dilampirkan (teks tetap terkirim).
export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const { invoice, ...input } = waSendSchema.parse(await readJson(request));
    const img = invoice ? await invoiceImageForWaAny(invoice) : null;
    if (img && "skip" in img && !input.text) throw new ApiError(422, "INVOICE_IMAGE_SKIPPED", img.skip);
    const data = input.text || input.media ? await queueWaMessage(session.user.id, input) : null;
    let image: string | null = null;
    if (img && "skip" in img) image = img.skip;
    else if (img) {
      const row = await queueWaMessage(session.user.id, {
        to: input.to,
        ref: input.ref,
        media: { base64: img.base64, mime: "image/png", fileName: `invoice-${img.code}.png` },
      });
      image = row.id;
    }
    return Response.json({ data: { ...(data ?? {}), id: data?.id ?? image, image } }, { status: 202 });
  });
}
