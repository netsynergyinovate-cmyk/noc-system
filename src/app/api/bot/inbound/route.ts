import { readJson, withApiPermission } from "@/lib/api";
import { handleInbound } from "@/services/bot.service";
import { botInboundSchema } from "@/validators/bot";

export const runtime = "nodejs";

// Dipanggil plugin Hermes (noc-pelanggan) untuk setiap pesan WhatsApp masuk, memakai API key
// milik akun layanan ber-izin cpe:manage (bot bisa ganti WiFi & restart modem pelanggan).
// Jawaban: reply (bot membalas langsung), mute (diam), llm (teruskan ke model + konteks).
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const input = botInboundSchema.parse(await readJson(request));
    const result = await handleInbound(input, session.user.id);
    return Response.json(result, { headers: { "Cache-Control": "no-store" } });
  });
}
