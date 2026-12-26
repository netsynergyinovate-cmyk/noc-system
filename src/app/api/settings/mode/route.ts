import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiSession } from "@/lib/api";
import { getRuntimeModeStatus } from "@/services/runtime-mode.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("settings-read"))
    return proxyGo(request, "settings-read", "/api/settings/mode", {
      forwardHost: true,
    });
  return withApiSession(request, async () => {
    const hostHeader = request.headers.get("host");
    const status = await getRuntimeModeStatus(hostHeader);

    return Response.json({
      data: status,
    });
  });
}
