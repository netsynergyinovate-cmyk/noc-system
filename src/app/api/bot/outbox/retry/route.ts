import { withApiPermission } from "@/lib/api";
import { retryFailedOutboxAny } from "@/services/bot-admin.service";

export const runtime = "nodejs";

// Menu Telegram pemilik: antre ulang pesan WhatsApp gagal (7 hari terakhir).
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) =>
    Response.json({ data: { count: await retryFailedOutboxAny(session.user.id) } }),
  );
}
