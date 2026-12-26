import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { markWaOutboxAny, pendingWaOutboxAny } from "@/services/wa-messages.service";
import { waOutboxResultSchema } from "@/validators/wa-messages";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Plugin Hermes (NOC_KASIR=on): GET = pesan aplikasi luar yang menunggu dikirim; POST {id, ok, error?} = hasil kirim.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-queue"))
    return proxyGo(request, "bot-read-queue", "/api/bot/outbox");
  return withApiPermission(request, { cpe: ["manage"] }, async () => Response.json({ data: await pendingWaOutboxAny() }));
}

export function POST(request: Request) {
  // Batch 29: sisipan POST saja; GET Batch 28 utuh.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-outbox"))
    return proxyGo(request, "bot-write-outbox", "/api/bot/outbox");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { id, ok, error } = waOutboxResultSchema.parse(await readJson(request));
    const status = await markWaOutboxAny(id, ok, error);
    if (!status) throw new ApiError(404, "NOT_FOUND", "Pesan tidak ada di antrean.");
    return Response.json({ status });
  });
}
