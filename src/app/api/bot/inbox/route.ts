import { readJson, withApiPermission } from "@/lib/api";
import { saveWaInboxAny } from "@/services/wa-messages.service";
import { waInboxCreateSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Plugin Hermes (NOC_KASIR=on): salinan DM WhatsApp masuk (teks + media) untuk diambil Aplikasi Kasir.
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const input = waInboxCreateSchema.parse(await readJson(request));
    return Response.json({ id: await saveWaInboxAny(input) }, { status: 201 });
  });
}
