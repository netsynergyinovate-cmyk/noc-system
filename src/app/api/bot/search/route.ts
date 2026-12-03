import { withApiPermission } from "@/lib/api";
import { botSearchAny } from "@/services/bot-admin.service";
import { botSearchQuerySchema } from "@/validators/bot-admin";

export const runtime = "nodejs";

// Cari cepat dari Telegram: ?q= nama / ID PPPoE / no. invoice struk.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { q } = botSearchQuerySchema.parse({ q: new URL(request.url).searchParams.get("q") ?? "" });
    return Response.json({ data: await botSearchAny(q) }, { headers: { "Cache-Control": "no-store" } });
  });
}
