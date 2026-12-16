import { z } from "zod";
import { ApiError, withApiPermission } from "@/lib/api";
import { listBotPhonesAny, removeBotPhoneAny } from "@/services/bot.service";
import { botPhoneParamSchema } from "@/validators/bot";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };
const idOf = async (c: Context) => z.string().uuid().parse((await c.params).id);

// Nomor WhatsApp yang terhubung ke bot untuk satu pelanggan.
export async function GET(request: Request, context: Context) {
  if (goFlag("customers-read"))
    return proxyGo(
      request,
      "customers-read",
      `/api/customers/${encodeGoTextPathSegment((await context.params).id)}/bot-access`,
    );
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json(
      { data: { phones: await listBotPhonesAny(await idOf(context)) } },
      { headers: { "Cache-Control": "no-store" } },
    ),
  );
}

// Hapus satu nomor (mis. nomor utama yang ternyata bukan pemilik): DELETE ?phone=628xxx
export async function DELETE(request: Request, context: Context) {
  if (goFlag("customers-write"))
    return proxyGo(
      request,
      "customers-write",
      `/api/customers/${encodeGoTextPathSegment((await context.params).id)}/bot-access`,
    );
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const { phone } = botPhoneParamSchema.parse({
      phone: new URL(request.url).searchParams.get("phone"),
    });
    const ok = await removeBotPhoneAny(await idOf(context), phone, session.user.id);
    if (!ok) throw new ApiError(404, "PHONE_NOT_FOUND", "Nomor tidak terdaftar di pelanggan ini.");
    return Response.json({ ok: true });
  });
}
