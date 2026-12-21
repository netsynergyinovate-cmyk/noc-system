import { ApiError, withApiSession } from "@/lib/api";
import { getOltPonPorts } from "@/services/devices.service";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("olts-db-read")) {
    const { id } = await params;
    return proxyGo(
      request,
      "olts-db-read",
      `/api/olts/${encodeGoPathSegment(id)}/pon`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await params;
    const ports = await getOltPonPorts(id);
    if (!ports) throw new ApiError(404, "NOT_FOUND", "OLT tidak ditemukan.");
    return Response.json({ success: true, data: ports });
  });
}
