import { ApiError, withApiSession } from "@/lib/api";
import { MapDataAdapter } from "@/services/map/adapter";
import { ClassifiedCentralApiError } from "@/services/map/types";

import { goFlag, proxyGo } from "@/lib/go-proxy";
export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("peta-read"))
    return proxyGo(
      request,
      "peta-read",
      "/api/peta/data",
    );
  return withApiSession(request, async () => {
    try {
      const data = await MapDataAdapter.getMapData();
      return Response.json({ data }, { status: 200 });
    } catch (err: unknown) {
      if (err instanceof ClassifiedCentralApiError) {
        throw new ApiError(err.status, err.code, err.message);
      }
      throw err;
    }
  });
}
