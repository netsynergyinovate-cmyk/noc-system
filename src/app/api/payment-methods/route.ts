import { readJson, withApiPermission, withApiSession } from "@/lib/api";
import { createPaymentMethodAny, listPaymentMethods } from "@/services/payment-methods.service";
import { createPaymentMethodSchema } from "@/validators/payment-methods";

export const runtime = "nodejs";

// Cara bayar untuk invoice WhatsApp pelanggan.
export function GET(request: Request) {
  return withApiSession(request, async () => Response.json({ data: await listPaymentMethods() }), { readsOnly: true });
}

export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const input = createPaymentMethodSchema.parse(await readJson(request));
    return Response.json({ data: await createPaymentMethodAny(input) }, { status: 201 });
  });
}
