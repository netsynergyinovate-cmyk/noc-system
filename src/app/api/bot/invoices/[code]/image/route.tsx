import { withApiPermission } from "@/lib/api";
import { invoiceImage } from "@/lib/bot/invoice-image";
import { invoiceBranding, invoiceForImageAny, invoiceVerifyUrl } from "@/services/bot-invoice.service";
import { invoiceCodeSchema } from "@/validators/bot";

export const runtime = "nodejs";
type Context = { params: Promise<{ code: string }> };

// GET: gambar PNG invoice (belum lunas = pengingat, lunas = bukti lunas) untuk dikirim plugin Hermes ke WhatsApp.
export function GET(request: Request, context: Context) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const code = invoiceCodeSchema.parse((await context.params).code);
    const inv = await invoiceForImageAny(code);
    if (!inv) return Response.json({ error: "not_found", message: "Invoice tidak ditemukan." }, { status: 404 });
    return invoiceImage(inv, { ...(await invoiceBranding()), verifyUrl: invoiceVerifyUrl(code) });
  });
}
