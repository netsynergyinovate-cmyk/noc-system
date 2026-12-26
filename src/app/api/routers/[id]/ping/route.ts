import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { pingFromRouter } from "@/services/router-ping.service";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function POST(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  // Batch 18: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy (ping tak ter-retry).
  if (goFlag("router-ping")) {
    const { id } = await params;
    return proxyGo(
      request,
      "router-ping",
      `/api/routers/${encodeGoPathSegment(id)}/ping`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await params;
    const body = (await request.json().catch(() => ({}))) as {
      host?: string;
      target?: string;
      count?: number;
    };
    const target = body.host || body.target || "8.8.8.8";
    const count = Number(body.count) || 4;

    try {
      const result = await pingFromRouter(id, target, count);
      return NextResponse.json({
        data: result,
        packetLoss: result.stats.packetLossPct,
        minRtt: result.stats.minRtt,
        avgRtt: result.stats.avgRtt,
        maxRtt: result.stats.maxRtt,
      });
    } catch (e) {
      return NextResponse.json(
        {
          error: {
            message:
              e instanceof Error
                ? e.message
                : "Gagal mengeksekusi ping dari router.",
          },
        },
        { status: 400 },
      );
    }
  });
}
