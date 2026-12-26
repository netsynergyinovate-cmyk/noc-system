import { readJson, withApiPermission, withApiSession } from "@/lib/api";
import { createPaymentMethodAny, listPaymentMethods } from "@/services/payment-methods.service";
import { createPaymentMethodSchema } from "@/validators/payment-methods";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Cara bayar untuk invoice WhatsApp pelanggan.
export function GET(request: Request) {
  if (goFlag("payment-methods-read"))
    return proxyGo(request, "payment-methods-read", "/api/payment-methods");
  return withApiSession(request, async () => Response.json({ data: await listPaymentMethods() }), { readsOnly: true });
}

export function POST(request: Request) {
  if (goFlag("payment-methods-write"))
    return proxyGo(request, "payment-methods-write", "/api/payment-methods");
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const input = createPaymentMethodSchema.parse(await readJson(request));
    return Response.json({ data: await createPaymentMethodAny(input) }, { status: 201 });
  });
}
