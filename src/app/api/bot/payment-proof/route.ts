import { readJson, withApiPermission } from "@/lib/api";
import { handlePaymentProofAny } from "@/services/bot-payment.service";
import { botPaymentProofSchema } from "@/validators/bot";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Dipanggil plugin Hermes (bot-pelanggan) saat pelanggan mengirim foto bukti transfer yang sudah dibaca model vision.
// Jawaban: { text, adminNotice?, done } — text dibalas ke pelanggan, adminNotice diteruskan ke petugas.
export function POST(request: Request) {
  if (goFlag("bot-payment-proof"))
    return proxyGo(request, "bot-payment-proof", "/api/bot/payment-proof");
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const input = botPaymentProofSchema.parse(await readJson(request));
    return Response.json(await handlePaymentProofAny(input, session.user.id), { headers: { "Cache-Control": "no-store" } });
  });
}
