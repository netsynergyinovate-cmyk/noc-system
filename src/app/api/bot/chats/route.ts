import { withApiPermission } from "@/lib/api";
import { recentChatsAny } from "@/services/bot-admin.service";

export const runtime = "nodejs";

// Kotak masuk Telegram: chat pelanggan 24 jam terakhir + pesan terakhirnya.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await recentChatsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
