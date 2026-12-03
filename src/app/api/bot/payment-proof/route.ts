import { readJson, withApiPermission } from "@/lib/api";
import { handlePaymentProofAny } from "@/services/bot-payment.service";
import { botPaymentProofSchema } from "@/validators/bot";

export const runtime = "nodejs";

// Dipanggil plugin Hermes (bot-pelanggan) saat pelanggan mengirim foto bukti transfer yang sudah dibaca model vision.
// Jawaban: { text, adminNotice?, done } — text dibalas ke pelanggan, adminNotice diteruskan ke petugas.
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const input = botPaymentProofSchema.parse(await readJson(request));
    return Response.json(await handlePaymentProofAny(input, session.user.id), { headers: { "Cache-Control": "no-store" } });
  });
}
