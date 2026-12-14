import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getTopFlows } from "@/services/netflow.service";
import { parseNetflowQuery } from "@/validators/netflow";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("netflow"))
      return proxyFase1(session.user.id, "netflowFlows", request);
    const parsed = parseNetflowQuery(new URL(request.url).searchParams);
    return Response.json({ data: await getTopFlows(parsed) });
  });
}
