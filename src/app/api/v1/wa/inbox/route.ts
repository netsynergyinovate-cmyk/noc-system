import { withApiPermission } from "@/lib/api";
import { listWaInboxAny } from "@/services/wa-messages.service";
import { waInboxQuerySchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Pesan WhatsApp masuk setelah kursor `after` (simpan `next` lalu kirim lagi sebagai after). Media diambil terpisah
// di /api/v1/wa/inbox/{id}/media bila hasMedia.
export function GET(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const q = Object.fromEntries(new URL(request.url).searchParams);
    const { after, limit } = waInboxQuerySchema.parse(q);
    const data = await listWaInboxAny(after, limit);
    return Response.json({ data, next: data.at(-1)?.id ?? after });
  });
}
