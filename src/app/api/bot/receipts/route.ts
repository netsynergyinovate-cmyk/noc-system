import { z } from "zod";
import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { listReceiptsAny, resendReceiptAny } from "@/services/bot-invoice.service";

export const runtime = "nodejs";

const limitSchema = z.coerce.number().int().min(1).max(50).default(10);
const offsetSchema = z.coerce.number().int().min(0).max(100_000).default(0);
const resendSchema = z.object({ code: z.string().regex(/^[A-Za-z0-9/_.-]{1,40}$/, "No. invoice tidak valid") }).strict();

// Menu Telegram pemilik (Hermes, API key): GET ?limit=&offset= = struk Kasir terkirim terbaru; POST {code} = kirim ulang ke
// nomor yang sama (teks + gambar bukti lunas, satu pesan WhatsApp).
export function GET(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const p = new URL(request.url).searchParams;
    const limit = limitSchema.parse(p.get("limit") ?? undefined);
    const offset = offsetSchema.parse(p.get("offset") ?? undefined);
    return Response.json({ data: await listReceiptsAny(limit, offset) }, { headers: { "Cache-Control": "no-store" } });
  });
}

export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async (session) => {
    const { code } = resendSchema.parse(await readJson(request));
    const data = await resendReceiptAny(code, session.user.id);
    if (!data) throw new ApiError(404, "RECEIPT_NOT_FOUND", "Struk tidak ditemukan.");
    return Response.json({ data }, { status: 202 });
  });
}
