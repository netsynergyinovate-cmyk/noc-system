import { readJson, withApiPermission } from "@/lib/api";
import { handleInbound } from "@/services/bot.service";
import { botInboundSchema } from "@/validators/bot";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Dipanggil plugin Hermes (noc-pelanggan) untuk setiap pesan WhatsApp masuk, memakai API key
// milik akun layanan ber-izin cpe:manage (bot bisa ganti WiFi & restart modem pelanggan).
// Jawaban: reply (bot membalas langsung), mute (diam), llm (teruskan ke model + konteks).
export function POST(request: Request) {
  // Batch 31: cutover inbound paling akhir sesudah shadow
  // selisih-nol + dedupe terbukti; 502 tanpa fallback/retry
  // (fallback = balasan/efek dobel). Dedupe messageId
  // ditegakkan handler Go atas tabel yang sama.
  if (goFlag("bot-inbound"))
    return proxyGo(request, "bot-inbound", "/api/bot/inbound");
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const input = botInboundSchema.parse(await readJson(request));
    const result = await handleInbound(input, session.user.id, { authorization: request.headers.get("authorization") });
    return Response.json(result, { headers: { "Cache-Control": "no-store" } });
  });
}
