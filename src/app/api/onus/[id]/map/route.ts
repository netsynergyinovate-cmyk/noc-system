import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { getOnu, mapOnuToCustomer } from "@/services/devices.service";
import { mapOnuSchema, oltIdSchema } from "@/validators/devices";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Audit `onu-mapped`/`onu-unmapped` ditulis service (satu transaksi dengan update).
async function handle(request: Request, context: Context) {
  // Batch 20 sisipan POST/PUT saja; GET tetap Batch 16.
  if (goFlag("onu-map")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "onu-map",
      `/api/onus/${encodeGoPathSegment(id)}/map`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const id = oltIdSchema.parse((await context.params).id);
    const { customerId } = mapOnuSchema.parse(await readJson(request));
    const data = await mapOnuToCustomer(id, customerId, session.user.id);
    if (!data) throw new ApiError(404, "NOT_FOUND", "ONU tidak ditemukan.");
    return Response.json({ data });
  });
}

export const POST = handle;
export const PUT = handle;

export async function GET(request: Request, context: Context) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("onus-read")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "onus-read",
      `/api/onus/${encodeGoPathSegment(id)}/map`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const id = oltIdSchema.parse((await context.params).id);
    const data = await getOnu(id);
    if (!data) throw new ApiError(404, "NOT_FOUND", "ONU tidak ditemukan.");
    return Response.json({
      data: {
        onuId: data.id,
        oltId: data.oltId,
        oltName: data.oltName,
        ponIndex: data.ponIndex,
        onuIndex: data.onuIndex,
        customerId: data.customerId,
        customerName: data.customerName,
        pppoeUsername: data.pppoeUsername,
        serialNumber: data.serialNumber,
        status: data.status,
      },
    });
  });
}

export async function DELETE(request: Request, context: Context) {
  if (goFlag("onu-map")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "onu-map",
      `/api/onus/${encodeGoPathSegment(id)}/map`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const id = oltIdSchema.parse((await context.params).id);
    const data = await mapOnuToCustomer(id, null, session.user.id);
    if (!data) throw new ApiError(404, "NOT_FOUND", "ONU tidak ditemukan.");
    return Response.json({ data });
  });
}
