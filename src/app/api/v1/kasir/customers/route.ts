import { readJson, withApiPermission } from "@/lib/api";
import { upsertKasirCustomers } from "@/services/kasir-registrations.service";
import { kasirCustomersSchema } from "@/validators/kasir-registrations";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Aplikasi Kasir mengirim pelanggannya (maks 500 per panggilan). Disimpan di kasir_registrations; titik/alamat
// pelanggan router yang masih kosong ikut diisi. Butuh API key read-write milik akun ber-izin billing:manage.
export function PUT(request: Request) {
  if (goFlag("kasir-customers-put"))
    return proxyGo(request, "kasir-customers-put", "/api/v1/kasir/customers");
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const { customers } = kasirCustomersSchema.parse(await readJson(request));
    return Response.json({ data: await upsertKasirCustomers(customers) });
  });
}
