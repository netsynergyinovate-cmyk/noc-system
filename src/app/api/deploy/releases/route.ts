import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiPermission } from "@/lib/api";
import {
  evaluateDeployAccess,
  deployGuardResponse,
} from "@/lib/deploy/role-guard";
import { db } from "@/db";
import { deployReleases } from "@/db/schema/deploy-runs";
import { desc } from "drizzle-orm";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 36: sisipan proxy per-method sebelum guard legacy;
  // flag mati = legacy utuh, mutasi Batch 37 tidak ikut.
  if (goFlag("deploy-read-manage"))
    return proxyGo(request, "deploy-read-manage", "/api/deploy/releases", { forwardDeployHost: true });
  const guard = evaluateDeployAccess(request);
  const denied = deployGuardResponse(guard);
  if (denied) return denied;

  return withApiPermission(request, { system: ["manage"] }, async () => {
    const releases = await db
      .select()
      .from(deployReleases)
      .orderBy(desc(deployReleases.dipasangPada));

    return Response.json({
      data: {
        releases,
        total: releases.length,
      },
    });
  });
}
