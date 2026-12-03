import { withApiPermission } from "@/lib/api";
import { announceRecipientsAny } from "@/services/bot-admin.service";
import { botRecipientsQuerySchema } from "@/validators/bot-admin";

export const runtime = "nodejs";

// Penerima pengumuman gangguan (?routerId= atau ?odp=): nomor utama bot pelanggan terdampak.
export function GET(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const where = botRecipientsQuerySchema.parse(Object.fromEntries(new URL(request.url).searchParams));
    return Response.json({ data: await announceRecipientsAny(where) }, { headers: { "Cache-Control": "no-store" } });
  });
}
