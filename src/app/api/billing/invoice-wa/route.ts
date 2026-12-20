import { withApiPermission } from "@/lib/api";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import { billingQueueAny, invoiceNoticeLogAny, paymentClaimsAny } from "@/services/bot-invoice.service";

export const runtime = "nodejs";

// Log pengiriman Billing terpadu + antrean invoice/bukti pembayaran. Berisi nomor HP: billing:manage.
// Flag GO_BILLING_WA=1: backend Go yang melayani (guard billing:manage di Go);
// mati: legacy Next di bawah, bentuk jawaban sama {sent, pending, claims}.
export function GET(request: Request) {
  if (goFlag("billing-wa")) return proxyGo(request, "billing-wa", "/api/billing/invoice-wa");
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const [sent, pending, claims] = await Promise.all([invoiceNoticeLogAny(), billingQueueAny(), paymentClaimsAny()]);
    return Response.json({ data: { sent, pending, claims } });
  });
}
