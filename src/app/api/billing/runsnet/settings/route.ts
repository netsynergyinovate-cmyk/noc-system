import { readJson, withApiPermission } from "@/lib/api";
import { getRunsnetSettingsAny, saveRunsnetSettingsAny } from "@/services/runsnet-settings.service";
import { runsnetSettingsSchema } from "@/validators/billing-ops";

export const runtime = "nodejs";

// Akun RunsNet yang dipakai sinkron. Kata sandi tidak pernah dikirim balik.
export function GET(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => Response.json({ data: await getRunsnetSettingsAny() }));
}

export function PUT(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    await saveRunsnetSettingsAny(runsnetSettingsSchema.parse(await readJson(request)));
    return Response.json({ data: await getRunsnetSettingsAny() });
  });
}
