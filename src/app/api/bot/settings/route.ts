import { readJson, withApiPermission } from "@/lib/api";
import { getBotSettingsAny, setBotSettingAny } from "@/services/bot-admin.service";
import { botSettingSchema } from "@/validators/bot-admin";

export const runtime = "nodejs";

// Menu Telegram pemilik: brand invoice & jam kirim invoice (tabel bot_settings, berlaku tanpa redeploy).
export function GET(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () =>
    Response.json({ data: await getBotSettingsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}

// PUT {key: "brand" | "send_hours", value}
export function PUT(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) =>
    Response.json({ data: await setBotSettingAny(botSettingSchema.parse(await readJson(request)), session.user.id) }),
  );
}
