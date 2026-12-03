import { withApiPermission } from "@/lib/api";
import { outboxStatsAny } from "@/services/bot-admin.service";

export const runtime = "nodejs";

// Menu Telegram pemilik: antrean WhatsApp (24 jam) + 5 pesan gagal terbaru.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await outboxStatsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
