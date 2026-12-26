import { ApiError, withApiPermission } from "@/lib/api";
import { getWaMessage } from "@/services/wa-messages.service";
import { waIdSchema } from "@/validators/wa-messages";


import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Status pesan: pending | sent | failed (+ error). Hanya pesan yang diantre akun pemanggil.
export async function GET(request: Request, context: Context) {
  // Batch 30: sisipan GET saja grup v1-wa-read.
  if (goFlag("v1-wa-read")) {
    const { id } = await context.params;
    return proxyGo(request, "v1-wa-read", `/api/v1/wa/messages/${encodeGoPathSegment(id)}`);
  }
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const row = await getWaMessage(session.user.id, waIdSchema.parse((await context.params).id));
    if (!row) throw new ApiError(404, "NOT_FOUND", "Pesan tidak ditemukan.");
    return Response.json({ data: row });
  });
}
