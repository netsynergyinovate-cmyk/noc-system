import { ApiError, withApiPermission } from "@/lib/api";
import { deletePaymentMethodAny } from "@/services/payment-methods.service";
import { paymentMethodIdSchema } from "@/validators/payment-methods";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoPathSegment } from "@/lib/go-proxy-core";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export async function DELETE(request: Request, context: Context) {
  if (goFlag("payment-methods-write")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "payment-methods-write",
      `/api/payment-methods/${encodeGoPathSegment(id)}`,
    );
  }
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const id = paymentMethodIdSchema.parse((await context.params).id);
    if (!(await deletePaymentMethodAny(id))) throw new ApiError(404, "NOT_FOUND", "Metode pembayaran tidak ditemukan.");
    return new Response(null, { status: 204 });
  });
}
