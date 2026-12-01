import { readJson, withApiPermission } from "@/lib/api";
import { appendBotReplyAny } from "@/services/bot.service";
import { botHistorySchema } from "@/validators/bot";

export const runtime = "nodejs";

// POST {phone, text}: plugin Hermes mencatat jawaban model ke riwayat percakapan, supaya pesan
// berikutnya dipahami dalam konteks (riwayat bertahan walau Hermes restart).
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { phone, text } = botHistorySchema.parse(await readJson(request));
    await appendBotReplyAny(phone, text);
    return Response.json({ ok: true });
  });
}
