import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { fase1Flag, proxyFase1 } from "@/lib/fase1-proxy";
import { getNetworkLatencyOverview } from "@/services/network-latency.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async (session) => {
    if (fase1Flag("latency"))
      return proxyFase1(session.user.id, "latency", request);
    const summary = await getNetworkLatencyOverview();
    return NextResponse.json({ ok: true, data: summary });
  });
}
