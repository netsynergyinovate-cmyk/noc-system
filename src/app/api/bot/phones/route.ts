import { ApiError, readJson, withApiPermission } from "@/lib/api";
import {
  addBotPhoneAny,
  findCustomerByCodeAny,
  listBotPhonesAny,
  removeBotPhoneByPhoneAny,
} from "@/services/bot.service";
import {
  botCodeParamSchema,
  botPhoneAddSchema,
  botPhoneParamSchema,
} from "@/validators/bot";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
const query = (request: Request, key: string) => new URL(request.url).searchParams.get(key);

async function customerOf(code: string) {
  const customer = await findCustomerByCodeAny(code);
  if (!customer)
    throw new ApiError(404, "CUSTOMER_NOT_FOUND", `ID pelanggan ${code} tidak ditemukan (atau ambigu).`);
  return customer;
}

// Kelola nomor bot berdasarkan ID pelanggan; dipakai menu Telegram pemilik di Hermes (API key).
// GET ?code=ID -> nama + nomor terhubung
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-admin"))
    return proxyGo(request, "bot-read-admin", "/api/bot/phones");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { code } = botCodeParamSchema.parse({ code: query(request, "code") });
    const customer = await customerOf(code);
    return Response.json({ data: { name: customer.name, phones: await listBotPhonesAny(customer.id) } });
  });
}

// POST {code, phone}: tambah langsung tanpa persetujuan (nomor pertama jadi utama).
export function POST(request: Request) {
  // Batch 29: sisipan POST saja; GET Batch 28 utuh.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-phones"))
    return proxyGo(request, "bot-write-phones", "/api/bot/phones");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const input = botPhoneAddSchema.parse(await readJson(request));
    const customer = await customerOf(input.code);
    const added = await addBotPhoneAny(customer.id, input.phone);
    if (!added.ok)
      throw new ApiError(
        409,
        added.reason === "full" ? "QUOTA_FULL" : "PHONE_TAKEN",
        added.reason === "full" ? "Akun ini sudah punya 3 nomor." : "Nomor ini sudah terhubung ke akun lain.",
      );
    return Response.json({ data: { name: customer.name, role: added.role } }, { status: 201 });
  });
}

// DELETE ?phone=628xxx: lepas nomor dari akun mana pun.
export function DELETE(request: Request) {
  // Batch 29: sisipan DELETE saja; GET Batch 28 utuh, body dibuang.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-phones"))
    return proxyGo(request, "bot-write-phones", "/api/bot/phones");
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const { phone } = botPhoneParamSchema.parse({ phone: query(request, "phone") });
    if (!(await removeBotPhoneByPhoneAny(phone, session.user.id)))
      throw new ApiError(404, "PHONE_NOT_FOUND", "Nomor tidak terdaftar di akun mana pun.");
    return Response.json({ ok: true });
  });
}
