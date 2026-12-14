import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { evaluateSetupGate } from "@/lib/dashboard/setup-gate";
import { env } from "@/lib/env";
import { countConnectedDevices } from "@/services/devices.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("setup"))
      return proxyFase1(session.user.id, "setup", request);
    const connected = await countConnectedDevices();
    const isDemo = env.DASHBOARD_DATA === "demo";
    const gate = evaluateSetupGate({ isDemo, connected });
    return Response.json({ data: { isDemo, connected, ...gate } });
  });
}
