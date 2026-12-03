import { ApiError, withApiPermission } from "@/lib/api";
import { getWaMessage } from "@/services/wa-messages.service";
import { waIdSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Status pesan: pending | sent | failed (+ error). Hanya pesan yang diantre akun pemanggil.
export function GET(request: Request, context: Context) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const row = await getWaMessage(session.user.id, waIdSchema.parse((await context.params).id));
    if (!row) throw new ApiError(404, "NOT_FOUND", "Pesan tidak ditemukan.");
    return Response.json({ data: row });
  });
}
