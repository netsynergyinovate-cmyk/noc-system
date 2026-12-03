import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { markWaOutboxAny, pendingWaOutboxAny } from "@/services/wa-messages.service";
import { waOutboxResultSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Plugin Hermes (NOC_KASIR=on): GET = pesan aplikasi luar yang menunggu dikirim; POST {id, ok, error?} = hasil kirim.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => Response.json({ data: await pendingWaOutboxAny() }));
}

export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { id, ok, error } = waOutboxResultSchema.parse(await readJson(request));
    const status = await markWaOutboxAny(id, ok, error);
    if (!status) throw new ApiError(404, "NOT_FOUND", "Pesan tidak ada di antrean.");
    return Response.json({ status });
  });
}
