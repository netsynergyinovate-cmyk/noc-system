import { readJson, withApiPermission } from "@/lib/api";
import { getRunsnetSettingsAny, saveRunsnetSettingsAny } from "@/services/runsnet-settings.service";
import { runsnetSettingsSchema } from "@/validators/billing-ops";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Akun RunsNet yang dipakai sinkron. Kata sandi tidak pernah dikirim balik.
export function GET(request: Request) {
  if (goFlag("billing-runsnet-settings"))
    return proxyGo(
      request,
      "billing-runsnet-settings",
      "/api/billing/runsnet/settings",
    );
  return withApiPermission(request, { billing: ["manage"] }, async () => Response.json({ data: await getRunsnetSettingsAny() }));
}

export function PUT(request: Request) {
  if (goFlag("billing-runsnet-settings-write"))
    return proxyGo(
      request,
      "billing-runsnet-settings-write",
      "/api/billing/runsnet/settings",
    );
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    await saveRunsnetSettingsAny(runsnetSettingsSchema.parse(await readJson(request)));
    return Response.json({ data: await getRunsnetSettingsAny() });
  });
}
