import { ApiError, withApiPermission } from "@/lib/api";
import { getWaInboxMediaAny } from "@/services/wa-messages.service";
import { waInboxIdSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Isi media pesan masuk (gambar/dokumen) sebagai file biner.
export function GET(request: Request, context: Context) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const m = await getWaInboxMediaAny(waInboxIdSchema.parse((await context.params).id));
    if (!m) throw new ApiError(404, "NOT_FOUND", "Media tidak ditemukan.");
    const headers: Record<string, string> = { "Content-Type": m.mime || "application/octet-stream" };
    if (m.fileName) headers["Content-Disposition"] = `inline; filename*=UTF-8''${encodeURIComponent(m.fileName)}`;
    return new Response(Buffer.from(m.base64!, "base64"), { headers });
  });
}
