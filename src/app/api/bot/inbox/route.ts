import { readJson, withApiPermission } from "@/lib/api";
import { saveWaInboxAny } from "@/services/wa-messages.service";
import { waInboxCreateSchema } from "@/validators/wa-messages";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Plugin Hermes (NOC_KASIR=on): salinan DM WhatsApp masuk (teks + media) untuk diambil Aplikasi Kasir.
export function POST(request: Request) {
  // Batch 29: sisipan POST saja.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-query"))
    return proxyGo(request, "bot-write-query", "/api/bot/inbox");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const input = waInboxCreateSchema.parse(await readJson(request));
    return Response.json({ id: await saveWaInboxAny(input) }, { status: 201 });
  });
}
