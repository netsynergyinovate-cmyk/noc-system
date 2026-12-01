import { readJson, withApiPermission } from "@/lib/api";
import { listPausedSessionsAny, setSessionPauseAny } from "@/services/bot.service";
import { botSessionActionSchema } from "@/validators/bot";

export const runtime = "nodejs";

// Sesi chat yang sedang ditangani petugas (bot diam); dipakai menu Telegram pemilik di Hermes (API key).
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await listPausedSessionsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}

// POST {phone, action: "pause"|"resume"}: ambil alih chat (bot diam 60 menit) atau tutup sesi (bot aktif lagi).
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const { phone, action } = botSessionActionSchema.parse(await readJson(request));
    return Response.json({ data: await setSessionPauseAny(phone, action, session.user.id) });
  });
}
