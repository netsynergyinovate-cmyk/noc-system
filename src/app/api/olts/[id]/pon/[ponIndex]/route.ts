import { ApiError, withApiSession } from "@/lib/api";
import { getOltPonPort } from "@/services/devices.service";
import { oltIdSchema, ponIndexSchema } from "@/validators/devices";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string; ponIndex: string }> };

export async function GET(request: Request, context: Context) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("olts-db-read")) {
    const { id, ponIndex } = await context.params;
    return proxyGo(
      request,
      "olts-db-read",
      `/api/olts/${encodeGoPathSegment(id)}/pon/${encodeGoPathSegment(ponIndex)}`,
    );
  }
  return withApiSession(request, async () => {
    const params = await context.params;
    const id = oltIdSchema.parse(params.id);
    const ponIndex = ponIndexSchema.parse(params.ponIndex);
    const result = await getOltPonPort(id, ponIndex);
    if (!result)
      throw new ApiError(404, "NOT_FOUND", "Port PON tidak ditemukan.");
    return Response.json({ data: result });
  });
}
