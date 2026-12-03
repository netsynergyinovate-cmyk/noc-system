import { withApiPermission } from "@/lib/api";
import { botPhoneCandidatesAny } from "@/services/bot.service";

export const runtime = "nodejs";

// Menu Telegram pemilik: pelanggan tanpa nomor bot + nomor HP RunsNet-nya. Disetujui lewat POST /api/bot/phones.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await botPhoneCandidatesAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}
