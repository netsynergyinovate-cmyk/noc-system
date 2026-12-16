import { ApiError, withApiSession } from "@/lib/api";
import { MapDataAdapter } from "@/services/map/adapter";
import { ClassifiedCentralApiError } from "@/services/map/types";
import { z } from "zod";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
export const runtime = "nodejs";

const idSchema = z.string().min(1, "ID pelanggan wajib diisi");

export async function GET(
  request: Request,
  props: { params: Promise<{ id: string }> },
) {
  if (goFlag("peta-read"))
    return proxyGo(
      request,
      "peta-read",
      `/api/peta/customers/${encodeGoTextPathSegment((await props.params).id)}/traffic`,
    );
  return withApiSession(request, async () => {
    const id = idSchema.parse((await props.params).id);
    try {
      const data = await MapDataAdapter.getCustomerTraffic(id);
      return Response.json(
        { data },
        { headers: { "Cache-Control": "no-store" } },
      );
    } catch (err: unknown) {
      if (err instanceof ClassifiedCentralApiError) {
        throw new ApiError(err.status, err.code, err.message);
      }
      throw err;
    }
  });
}
