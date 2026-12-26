import { withApiPermission } from "@/lib/api";
import { outboxStatsAny } from "@/services/bot-admin.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Menu Telegram pemilik: antrean WhatsApp (24 jam) + 5 pesan gagal terbaru.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-queue"))
    return proxyGo(request, "bot-read-queue", "/api/bot/outbox/stats");
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await outboxStatsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
