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
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { code } = botCodeParamSchema.parse({ code: query(request, "code") });
    const customer = await customerOf(code);
    return Response.json({ data: { name: customer.name, phones: await listBotPhonesAny(customer.id) } });
  });
}

// POST {code, phone}: tambah langsung tanpa persetujuan (nomor pertama jadi utama).
export function POST(request: Request) {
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
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const { phone } = botPhoneParamSchema.parse({ phone: query(request, "phone") });
    if (!(await removeBotPhoneByPhoneAny(phone, session.user.id)))
      throw new ApiError(404, "PHONE_NOT_FOUND", "Nomor tidak terdaftar di akun mana pun.");
    return Response.json({ ok: true });
  });
}
