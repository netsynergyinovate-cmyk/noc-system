import { withApiSession } from "@/lib/api";
import { getMapLayersData } from "@/services/map-layers.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";
export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("map-read"))
    return proxyGo(
      request,
      "map-read",
      "/api/map/layers",
    );
  return withApiSession(request, async () => {
    const url = new URL(request.url);
    const layer = url.searchParams.get("layer");

    const data = await getMapLayersData({ layer });
    return Response.json({
      success: true,
      data,
    });
  });
}
