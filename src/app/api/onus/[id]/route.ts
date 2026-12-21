import { ApiError, withApiSession } from "@/lib/api";
import { getOnu } from "@/services/devices.service";
import { oltIdSchema } from "@/validators/devices";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export async function GET(request: Request, context: Context) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("onus-read")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "onus-read",
      `/api/onus/${encodeGoPathSegment(id)}`,
    );
  }
  return withApiSession(request, async () => {
    const id = oltIdSchema.parse((await context.params).id);
    const data = await getOnu(id);
    if (!data) throw new ApiError(404, "NOT_FOUND", "ONU tidak ditemukan.");
    return Response.json({ data });
  });
}
