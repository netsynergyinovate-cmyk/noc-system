import { withApiSession } from "@/lib/api";
import { listOnus } from "@/services/devices.service";
import { parseListOnusParams } from "@/validators/devices";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("onus-read")) {
    return proxyGo(request, "onus-read", "/api/onus");
  }
  return withApiSession(request, async () =>
    Response.json({
      data: await listOnus(
        parseListOnusParams(new URL(request.url).searchParams),
      ),
    }),
  );
}
