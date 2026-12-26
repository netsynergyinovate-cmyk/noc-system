import { readJson, withApiPermission } from "@/lib/api";
import { getBotSettingsAny, setBotSettingAny } from "@/services/bot-admin.service";
import { botSettingSchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Menu Telegram pemilik: brand invoice & jam kirim invoice (tabel bot_settings, berlaku tanpa redeploy).
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-settings"))
    return proxyGo(request, "bot-read-settings", "/api/bot/settings");
  return withApiPermission(request, { billing: ["manage"] }, async () =>
    Response.json({ data: await getBotSettingsAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}

// PUT {key: "brand" | "send_hours", value}
export function PUT(request: Request) {
  // Batch 29: sisipan PUT saja; GET Batch 28 utuh.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-settings"))
    return proxyGo(request, "bot-write-settings", "/api/bot/settings");
  return withApiPermission(request, { billing: ["manage"] }, async (session) =>
    Response.json({ data: await setBotSettingAny(botSettingSchema.parse(await readJson(request)), session.user.id) }),
  );
}
