import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getDashboardKpiMetrics } from "@/services/dashboard-metrics.service";

export const runtime = "nodejs";

export const GET = (request: Request) =>
  withApiSession(request, async (session) => {
    if (fase1Flag("metrics"))
      return proxyFase1(session.user.id, "metrics", request);
    const metrics = await getDashboardKpiMetrics();
    return NextResponse.json({ data: metrics });
  });
