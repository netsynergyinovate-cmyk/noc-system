import { withApiSession } from "@/lib/api";
import {
  getAppConfigValidation,
  getRedactedAppConfig,
} from "@/services/config-loader.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("config-status"))
    return proxyGo(request, "config-status", "/api/config/status");
  return withApiSession(request, async () =>
    Response.json({
      success: true,
      data: {
        config: getRedactedAppConfig(),
        validation: getAppConfigValidation(),
      },
    }),
  );
}
