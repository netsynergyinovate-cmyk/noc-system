import { readJson, withApiPermission } from "@/lib/api";
import { queueWaMessage } from "@/services/wa-messages.service";
import { waSendSchema } from "@/validators/wa-messages";

export const runtime = "nodejs";

// Aplikasi luar (Kasir) mengantre pesan WhatsApp: teks, atau gambar/PDF base64 + caption. Dikirim Hermes ±10 dtk
// kemudian; status lewat GET /api/v1/wa/messages/{id}. Butuh API key read-write milik akun ber-izin billing:manage.
export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const input = waSendSchema.parse(await readJson(request));
    return Response.json({ data: await queueWaMessage(session.user.id, input) }, { status: 202 });
  });
}
