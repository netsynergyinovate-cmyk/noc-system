import { withApiPermission } from "@/lib/api";
import { botSearchAny } from "@/services/bot-admin.service";
import { botSearchQuerySchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Cari cepat dari Telegram: ?q= nama / ID PPPoE / no. invoice struk.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-admin"))
    return proxyGo(request, "bot-read-admin", "/api/bot/search");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { q } = botSearchQuerySchema.parse({ q: new URL(request.url).searchParams.get("q") ?? "" });
    return Response.json({ data: await botSearchAny(q) }, { headers: { "Cache-Control": "no-store" } });
  });
}
