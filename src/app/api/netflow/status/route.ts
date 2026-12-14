import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getNetflowStatus } from "@/services/netflow.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("netflow"))
      return proxyFase1(session.user.id, "netflowStatus", request);
    return Response.json({ data: await getNetflowStatus() });
  });
}
