import { withApiPermission } from "@/lib/api";
import { listStaleOnusAny } from "@/services/onu-stale.service";
import { staleOfflineDaysSchema } from "@/validators/onu-stale";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Pratinjau kandidat ONU basi (diganti / offline >= N hari). Hanya membaca DB; tidak menyentuh OLT.
export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("onus-read")) {
    return proxyGo(request, "onus-read", "/api/onus/stale");
  }
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const days = staleOfflineDaysSchema.parse(
      new URL(request.url).searchParams.get("days") ?? undefined,
    );
    return Response.json({
      data: await listStaleOnusAny(days),
      offlineDays: days,
    });
  });
}
