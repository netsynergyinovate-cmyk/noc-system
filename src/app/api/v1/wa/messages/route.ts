import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { findRecentDuplicateReceiptAny, invoiceImageForWaAny, receiptMessageForWa } from "@/services/bot-invoice.service";
import { queueWaMessage } from "@/services/wa-messages.service";
import { waSendSchema } from "@/validators/wa-messages";


import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Batas caption WhatsApp; teks lebih panjang dikirim sebagai pesan terpisah sebelum gambar.
const CAPTION_MAX = 1024;

// Aplikasi luar (Kasir) mengantre pesan WhatsApp: teks, atau gambar/PDF base64 + caption. Dikirim Hermes ±10 dtk
// kemudian; status lewat GET /api/v1/wa/messages/{id}. Butuh API key read-write milik akun ber-izin billing:manage.
// Gambar bukti lunas NOC ikut terkirim, dengan teks sebagai caption (satu pesan):
// - `receipt` (struk Kasir = pemicu): NOC menyusun teks format Kasir (bila `text` kosong) dan menggambar bukti lunas;
// - `invoice` {code|custId, expect}: dari data RunsNet; status tidak cocok = gambar dilewati, teks tetap terkirim.
// `data.image` = id pesan bergambar, atau alasan bila gambar tidak dilampirkan.
export function POST(request: Request) {
  // Batch 30: 502 tanpa fallback/retry (antre WA
  // dobel / dedupe receipt mengunci, Q2/Q3).
  if (goFlag("v1-wa-send"))
    return proxyGo(request, "v1-wa-send", "/api/v1/wa/messages");
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const { invoice, receipt, ...parsed } = waSendSchema.parse(await readJson(request));
    if (receipt) {
      const dup = await findRecentDuplicateReceiptAny(receipt, parsed.to);
      if (dup) {
        return Response.json(
          { data: { id: dup.id, deduplicated: true, image: `bukti lunas sudah terkirim sebelumnya (${dup.code})` } },
          { status: 202 },
        );
      }
    }
    const fromReceipt = receipt ? await receiptMessageForWa(receipt, parsed.to, session.user.id) : null;
    const img = fromReceipt ?? (invoice ? await invoiceImageForWaAny(invoice) : null);
    const input = { ...parsed, text: parsed.text || fromReceipt?.caption };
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
