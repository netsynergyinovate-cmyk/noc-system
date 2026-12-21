import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { getCriticalOpticalOnus } from "@/services/critical-optics.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("olts-db-read")) {
    return proxyGo(request, "olts-db-read", "/api/olts/critical-optics");
  }
  return withApiSession(request, async () => {
    const url = new URL(request.url);
    const limit = Math.max(
      1,
      Math.min(20, Number(url.searchParams.get("limit") || 6)),
    );
    const items = await getCriticalOpticalOnus(limit);
    return NextResponse.json({ ok: true, data: items });
  });
}
