import { withApiPermission } from "@/lib/api";
import { recentChatsAny } from "@/services/bot-admin.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Kotak masuk Telegram: chat pelanggan 24 jam terakhir + pesan terakhirnya.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-admin"))
    return proxyGo(request, "bot-read-admin", "/api/bot/chats");
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await recentChatsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
