import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiSession } from "@/lib/api";
import {
  getRealSystemHealthChecks,
  getRealDeploySafetyOverview,
} from "@/services/deploy-safety.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 36: sisipan proxy per-method sebelum guard legacy;
  // flag mati = legacy utuh, mutasi Batch 37 tidak ikut.
  if (goFlag("deploy-read-session"))
    return proxyGo(request, "deploy-read-session", "/api/deploy/status");
  return withApiSession(request, async () => {
    const [overview, healthChecks] = await Promise.all([
      getRealDeploySafetyOverview(),
      getRealSystemHealthChecks(),
    ]);

    return Response.json({
      data: {
        overview,
        healthChecks,
        checkedAt: new Date().toISOString(),
      },
    });
  });
}
