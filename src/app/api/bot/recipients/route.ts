import { withApiPermission } from "@/lib/api";
import { announceRecipientsAny } from "@/services/bot-admin.service";
import { botRecipientsQuerySchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Penerima pengumuman gangguan (?routerId= atau ?odp=): nomor utama bot pelanggan terdampak.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-admin"))
    return proxyGo(request, "bot-read-admin", "/api/bot/recipients");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const where = botRecipientsQuerySchema.parse(Object.fromEntries(new URL(request.url).searchParams));
    return Response.json({ data: await announceRecipientsAny(where) }, { headers: { "Cache-Control": "no-store" } });
  });
}
