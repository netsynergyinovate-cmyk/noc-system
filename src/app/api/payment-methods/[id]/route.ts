import { ApiError, withApiPermission } from "@/lib/api";
import { deletePaymentMethodAny } from "@/services/payment-methods.service";
import { paymentMethodIdSchema } from "@/validators/payment-methods";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export function DELETE(request: Request, context: Context) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const id = paymentMethodIdSchema.parse((await context.params).id);
    if (!(await deletePaymentMethodAny(id))) throw new ApiError(404, "NOT_FOUND", "Metode pembayaran tidak ditemukan.");
    return new Response(null, { status: 204 });
  });
}
