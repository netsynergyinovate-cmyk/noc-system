import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getFlowHistory } from "@/services/netflow.service";
import { parseNetflowQuery } from "@/validators/netflow";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("netflow"))
      return proxyFase1(session.user.id, "netflowHistory", request);
    const { range, routerId, protocol } = parseNetflowQuery(
      new URL(request.url).searchParams,
    );
    return Response.json({
      data: await getFlowHistory({ range, routerId, protocol }),
    });
  });
}
