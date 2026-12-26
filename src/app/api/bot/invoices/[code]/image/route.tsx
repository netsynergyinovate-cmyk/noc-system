import { withApiPermission } from "@/lib/api";
import { invoiceImage } from "@/lib/bot/invoice-image";
import { invoiceBranding, invoiceForImageAny, invoiceVerifyUrl } from "@/services/bot-invoice.service";
import { invoiceCodeSchema } from "@/validators/bot";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";

export const runtime = "nodejs";
type Context = { params: Promise<{ code: string }> };

// GET: gambar PNG invoice (belum lunas = pengingat, lunas = bukti lunas) untuk dikirim plugin Hermes ke WhatsApp.
export async function GET(request: Request, context: Context) {
  // Batch 28: sisipan GET saja, 502 tanpa fallback.
  if (goFlag("bot-invoice-image")) {
    const { code } = await context.params;
    return proxyGo(request, "bot-invoice-image", `/api/bot/invoices/${encodeGoTextPathSegment(code)}/image`);
  }
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const code = invoiceCodeSchema.parse((await context.params).code);
    const inv = await invoiceForImageAny(code);
    if (!inv) return Response.json({ error: "not_found", message: "Invoice tidak ditemukan." }, { status: 404 });
    return invoiceImage(inv, { ...(await invoiceBranding()), verifyUrl: invoiceVerifyUrl(code) });
  });
}
