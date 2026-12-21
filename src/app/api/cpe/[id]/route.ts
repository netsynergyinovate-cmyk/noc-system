import { withApiSession } from "@/lib/api";
import { getCpeDevice } from "@/services/cpe-devices.service";

import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export async function GET(request: Request, context: Context) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("cpe-read")) {
    const { id } = await context.params;
    return proxyGo(request, "cpe-read", `/api/cpe/${encodeGoTextPathSegment(id)}`);
  }
  return withApiSession(request, async () => {
    const { id } = await context.params;
    const data = await getCpeDevice(id);
    if (!data)
      return Response.json(
        { error: "Perangkat CPE tidak ditemukan" },
        { status: 404 },
      );
    return Response.json({ data });
  });
}
