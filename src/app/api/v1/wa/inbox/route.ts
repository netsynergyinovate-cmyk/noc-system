import { withApiPermission } from "@/lib/api";
import { listWaInboxAny } from "@/services/wa-messages.service";
import { waInboxQuerySchema } from "@/validators/wa-messages";


import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Pesan WhatsApp masuk setelah kursor `after` (simpan `next` lalu kirim lagi sebagai after). Media diambil terpisah
// di /api/v1/wa/inbox/{id}/media bila hasMedia.
export function GET(request: Request) {
  // Batch 30: sisipan GET saja; 502 tanpa fallback.
  if (goFlag("v1-wa-read"))
    return proxyGo(request, "v1-wa-read", "/api/v1/wa/inbox");
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const q = Object.fromEntries(new URL(request.url).searchParams);
    const { after, limit } = waInboxQuerySchema.parse(q);
    const data = await listWaInboxAny(after, limit);
    return Response.json({ data, next: data.at(-1)?.id ?? after });
  });
}
