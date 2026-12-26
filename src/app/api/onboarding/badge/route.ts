import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiSession } from "@/lib/api";
import { getConfigurationBadgeSummary } from "@/services/configuration-badge.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("onboarding-read"))
    return proxyGo(request, "onboarding-read", "/api/onboarding/badge");
  return withApiSession(request, async () => {
    const summary = await getConfigurationBadgeSummary();

    return Response.json({
      data: summary,
    });
  });
}
