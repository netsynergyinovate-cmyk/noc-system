import { withApiPermission } from "@/lib/api";
import { listStaleOnusAny } from "@/services/onu-stale.service";
import { staleOfflineDaysSchema } from "@/validators/onu-stale";

export const runtime = "nodejs";

// Pratinjau kandidat ONU basi (diganti / offline >= N hari). Hanya membaca DB; tidak menyentuh OLT.
export function GET(request: Request) {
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
