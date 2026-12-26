import { ApiError, withApiPermission } from "@/lib/api";
import { getWaInboxMediaAny } from "@/services/wa-messages.service";
import { waInboxIdSchema } from "@/validators/wa-messages";


import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Isi media pesan masuk (gambar/dokumen) sebagai file biner.
export async function GET(request: Request, context: Context) {
  // Batch 30: biner+header diteruskan proxy persis.
  if (goFlag("v1-wa-read")) {
    const { id } = await context.params;
    return proxyGo(request, "v1-wa-read", `/api/v1/wa/inbox/${encodeGoTextPathSegment(id)}/media`);
  }
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const m = await getWaInboxMediaAny(waInboxIdSchema.parse((await context.params).id));
    if (!m) throw new ApiError(404, "NOT_FOUND", "Media tidak ditemukan.");
    const headers: Record<string, string> = { "Content-Type": m.mime || "application/octet-stream" };
    if (m.fileName) headers["Content-Disposition"] = `inline; filename*=UTF-8''${encodeURIComponent(m.fileName)}`;
    return new Response(Buffer.from(m.base64!, "base64"), { headers });
  });
}
