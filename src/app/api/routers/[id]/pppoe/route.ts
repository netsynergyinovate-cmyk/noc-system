import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { getRouterPppoeSessions } from "@/services/router-pppoe.service";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("routers-live-read")) {
    const { id } = await params;
    return proxyGo(
      request,
      "routers-live-read",
      `/api/routers/${encodeGoPathSegment(id)}/pppoe`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await params;
    const sp = new URL(request.url).searchParams;
    const q = (sp.get("q") ?? "").slice(0, 100);
    const sessions = await getRouterPppoeSessions(id, q);
    return NextResponse.json({ data: sessions });
  });
}
