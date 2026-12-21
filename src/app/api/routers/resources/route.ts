import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { getRouterResourcesSummary } from "@/services/router-resources.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("routers-live-read")) {
    return proxyGo(request, "routers-live-read", "/api/routers/resources");
  }
  return withApiSession(request, async () => {
    const result = await getRouterResourcesSummary();
    return NextResponse.json({ data: result });
  });
}
