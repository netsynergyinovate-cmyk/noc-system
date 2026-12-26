import { ApiError, withApiPermission } from "@/lib/api";
import { reminderForCustomerAny } from "@/services/bot-invoice.service";
import { botCustomerCodeSchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";

export const runtime = "nodejs";
type Context = { params: Promise<{ code: string }> };

// Pengingat tagihan manual (tombol kartu pelanggan Telegram): Hermes mengirim gambar invoice + teks ini lewat WA.
export async function GET(request: Request, context: Context) {
  // Batch 28: sisipan GET saja, 502 tanpa fallback.
  if (goFlag("bot-read-reminder")) {
    const { code } = await context.params;
    return proxyGo(request, "bot-read-reminder", `/api/bot/customers/${encodeGoTextPathSegment(code)}/reminder`);
  }
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const code = botCustomerCodeSchema.parse((await context.params).code);
    const r = await reminderForCustomerAny(code);
    if (!r) throw new ApiError(404, "NO_UNPAID", "Pelanggan ini tidak punya tagihan belum lunas.");
    if (!r.phone) throw new ApiError(422, "NO_PHONE", "Pelanggan ini belum punya nomor WhatsApp.");
    return Response.json({ data: r }, { headers: { "Cache-Control": "no-store" } });
  });
}
