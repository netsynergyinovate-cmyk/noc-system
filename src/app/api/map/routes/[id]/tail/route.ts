import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { getLastOdpInRoute } from "@/services/route.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
export const runtime = "nodejs";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  if (goFlag("map-read"))
    return proxyGo(
      request,
      "map-read",
      `/api/map/routes/${encodeGoTextPathSegment((await params).id)}/tail`,
    );
  return withApiSession(request, async () => {
    try {
      const { id } = await params;
      if (!id) {
        return NextResponse.json(
          { ok: false, error: "Route ID wajib ditentukan." },
          { status: 400 },
        );
      }
      const tail = await getLastOdpInRoute(id);
      return NextResponse.json({ ok: true, data: tail });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      return NextResponse.json({ ok: false, error: msg }, { status: 500 });
    }
  });
}
