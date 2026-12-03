import { ApiError, withApiPermission } from "@/lib/api";
import { reminderForCustomerAny } from "@/services/bot-invoice.service";
import { botCustomerCodeSchema } from "@/validators/bot-admin";

export const runtime = "nodejs";
type Context = { params: Promise<{ code: string }> };

// Pengingat tagihan manual (tombol kartu pelanggan Telegram): Hermes mengirim gambar invoice + teks ini lewat WA.
export function GET(request: Request, context: Context) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const code = botCustomerCodeSchema.parse((await context.params).code);
    const r = await reminderForCustomerAny(code);
    if (!r) throw new ApiError(404, "NO_UNPAID", "Pelanggan ini tidak punya tagihan belum lunas.");
    if (!r.phone) throw new ApiError(422, "NO_PHONE", "Pelanggan ini belum punya nomor WhatsApp.");
    return Response.json({ data: r }, { headers: { "Cache-Control": "no-store" } });
  });
}
