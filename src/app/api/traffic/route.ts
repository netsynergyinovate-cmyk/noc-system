import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getTrafficTrendData } from "@/services/traffic.service";
import { parseTrafficTrendQuery } from "@/validators/traffic";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("traffic"))
      return proxyFase1(session.user.id, "traffic", request);
    const query = parseTrafficTrendQuery(new URL(request.url).searchParams);
    const data = await getTrafficTrendData(query);
    return Response.json({ data });
  });
}
