import { ApiError, withApiSession } from "@/lib/api";
import { compareDiagnosticRuns } from "@/services/diagnostics.service";
import { compareDiagnosticQuerySchema } from "@/validators/diagnostics";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 22: grup sendiri, jangan tumpang GO_DIAGNOSTICS_READ.
  if (goFlag("diagnostics-compare"))
    return proxyGo(
      request,
      "diagnostics-compare",
      "/api/anomalies/diagnostics/compare",
    );
  return withApiSession(request, async () => {
    const { before, after } = compareDiagnosticQuerySchema.parse(
      Object.fromEntries(new URL(request.url).searchParams),
    );
    const comparison = await compareDiagnosticRuns(before, after);
    if (!comparison) {
      throw new ApiError(404, "NOT_FOUND", "Diagnosa tidak ditemukan.");
    }
    return Response.json({ data: comparison });
  });
}
