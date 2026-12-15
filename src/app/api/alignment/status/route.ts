import { withApiSession } from "@/lib/api";
import { getAlignmentStatusAndHistory } from "@/services/data-alignment.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("alignment"))
    return proxyGo(request, "alignment", "/api/alignment/status");
  return withApiSession(request, async () => {
    const status = await getAlignmentStatusAndHistory();
    return Response.json({ data: status });
  });
}
