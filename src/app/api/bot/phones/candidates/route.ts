import { withApiPermission } from "@/lib/api";
import { botPhoneCandidatesAny } from "@/services/bot.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Menu Telegram pemilik: pelanggan tanpa nomor bot + nomor HP RunsNet-nya. Disetujui lewat POST /api/bot/phones.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-admin"))
    return proxyGo(request, "bot-read-admin", "/api/bot/phones/candidates");
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await botPhoneCandidatesAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
