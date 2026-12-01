import { z } from "zod";
import { ApiError, withApiPermission } from "@/lib/api";
import {
  botAccessAny,
  removeBotPhoneAny,
  resetBotPinAny,
} from "@/services/bot.service";
import { botPhoneParamSchema } from "@/validators/bot";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };
const idOf = async (c: Context) => z.string().uuid().parse((await c.params).id);
const noStore = { "Cache-Control": "no-store" };

// Akses bot WhatsApp satu pelanggan: status PIN + nomor terhubung.
export function GET(request: Request, context: Context) {
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await botAccessAny(await idOf(context)) }, { headers: noStore }),
  );
}

// Buat/ganti PIN aktivasi. PIN asli hanya ada di respons ini.
export function POST(request: Request, context: Context) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const pin = await resetBotPinAny(await idOf(context), session.user.id);
    if (!pin) throw new ApiError(404, "CUSTOMER_NOT_FOUND", "Pelanggan tidak ditemukan.");
    return Response.json({ data: { pin } }, { headers: noStore });
  });
}

// Hapus satu nomor: DELETE ?phone=628xxx
export function DELETE(request: Request, context: Context) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const { phone } = botPhoneParamSchema.parse({
      phone: new URL(request.url).searchParams.get("phone"),
    });
    const ok = await removeBotPhoneAny(await idOf(context), phone, session.user.id);
    if (!ok) throw new ApiError(404, "PHONE_NOT_FOUND", "Nomor tidak terdaftar di pelanggan ini.");
    return Response.json({ ok: true });
  });
}
