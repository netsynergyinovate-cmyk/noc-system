import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { MapDataAdapter } from "@/services/map/adapter";
import { ClassifiedCentralApiError } from "@/services/map/types";
import { z } from "zod";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";

export const runtime = "nodejs";

const idSchema = z.string().min(1, "ID perangkat wajib diisi");

// port null = lepas ODP dari port ODC; odcId = pasang di ODC itu sekaligus jadikan induknya
const portSchema = z.object({
  port: z.number().int().min(1, "Nomor port mulai dari 1").max(512).nullable(),
  odcId: z.string().min(1).optional(),
});

export async function PUT(
  request: Request,
  props: { params: Promise<{ id: string }> },
) {
  if (goFlag("peta-devices-write"))
    return proxyGo(
      request,
      "peta-devices-write",
      `/api/peta/devices/${encodeGoTextPathSegment((await props.params).id)}/port`,
    );
  return withApiPermission(request, { map: ["manage"] }, async () => {
    const id = idSchema.parse((await props.params).id);
    const { port, odcId } = portSchema.parse(await readJson(request));
    try {
      const undoId = await MapDataAdapter.setParentPort(
        "device",
        id,
        port,
        odcId,
      );
      return Response.json({ success: true, undoId }, { status: 200 });
    } catch (err: unknown) {
      if (err instanceof ClassifiedCentralApiError) {
        throw new ApiError(err.status, err.code, err.message);
      }
      throw err;
    }
  });
}
