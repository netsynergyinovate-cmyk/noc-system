import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiSession } from "@/lib/api";
import { getOnboardingStepsWithPrerequisites } from "@/services/onboarding.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("onboarding-read"))
    return proxyGo(request, "onboarding-read", "/api/onboarding/steps");
  return withApiSession(request, async (session) => {
    const data = await getOnboardingStepsWithPrerequisites(session?.user?.id);

    return Response.json({
      data,
    });
  });
}
