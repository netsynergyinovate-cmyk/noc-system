import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { updateInfrastructureParent } from "@/services/map-infrastructure.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";

export const runtime = "nodejs";

export async function PATCH(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  if (goFlag("map-infrastructure-write"))
    return proxyGo(
      request,
      "map-infrastructure-write",
      `/api/map/infrastructure/${encodeGoTextPathSegment((await params).id)}/parent`,
    );
  return withApiSession(request, async () => {
    try {
      const { id } = await params;
      const body = await request.json().catch(() => null);
      const parentId = body?.parentId ?? null;
      if (parentId !== null && typeof parentId !== "string") {
        return NextResponse.json(
          { ok: false, error: "parentId harus string atau null." },
          { status: 400 },
        );
      }
      const result = await updateInfrastructureParent(id, parentId);
      return NextResponse.json({
        ok: true,
        data: result,
        message: "Parent perangkat berhasil diperbarui.",
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      return NextResponse.json({ ok: false, error: msg }, { status: 500 });
    }
  });
}
