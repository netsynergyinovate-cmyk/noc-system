import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import type { QueueStatusFilter } from "@/lib/dashboard/routers";
import { getRouterQueues } from "@/services/router-queues.service";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

const STATUSES: readonly QueueStatusFilter[] = ["all", "active", "disabled"];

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
      `/api/routers/${encodeGoPathSegment(id)}/queues`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await params;
    const sp = new URL(request.url).searchParams;
    const q = (sp.get("q") ?? "").slice(0, 100);
    const s = sp.get("status") as QueueStatusFilter | null;
    const queues = await getRouterQueues(
      id,
      q,
      s && STATUSES.includes(s) ? s : "all",
    );
    return NextResponse.json({ data: queues });
  });
}
