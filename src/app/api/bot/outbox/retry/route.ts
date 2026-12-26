import { withApiPermission } from "@/lib/api";
import { retryFailedOutboxAny } from "@/services/bot-admin.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Menu Telegram pemilik: antre ulang pesan WhatsApp gagal (7 hari terakhir).
export function POST(request: Request) {
  // Batch 29: sisipan POST saja; body dibuang persis legacy.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-outbox"))
    return proxyGo(request, "bot-write-outbox", "/api/bot/outbox/retry", { discardBody: true });
  return withApiPermission(request, { cpe: ["manage"] }, async (session) =>
    Response.json({ data: { count: await retryFailedOutboxAny(session.user.id) } }),
  );
}
