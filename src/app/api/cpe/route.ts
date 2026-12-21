import { withApiSession } from "@/lib/api";
import {
  listCpeDevices,
  type CpeStatusFilter,
} from "@/services/cpe-devices.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

const STATUSES: readonly string[] = ["all", "online", "offline"];

function intParam(value: string | null): number | undefined {
  return value !== null && /^\d+$/.test(value) ? Number(value) : undefined;
}

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("cpe-read")) {
    return proxyGo(request, "cpe-read", "/api/cpe");
  }
  return withApiSession(request, async () => {
    const params = new URL(request.url).searchParams;
    const status = params.get("status") ?? "all";
    const result = await listCpeDevices({
      search: params.get("search") ?? undefined,
      status: (STATUSES.includes(status) ? status : "all") as CpeStatusFilter,
      page: intParam(params.get("page")),
      limit: intParam(params.get("limit")),
    });
    return Response.json(result);
  });
}
