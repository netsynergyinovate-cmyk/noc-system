import { withApiPermission } from "@/lib/api";
import { invoiceNoticeLogAny, pendingInvoiceNoticesAny } from "@/services/bot-invoice.service";

export const runtime = "nodejs";

// Log invoice WhatsApp terkirim + antrian yang akan dikirim plugin Hermes. Berisi nomor HP: billing:manage.
export function GET(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const [sent, pending] = await Promise.all([invoiceNoticeLogAny(), pendingInvoiceNoticesAny()]);
    return Response.json({ data: { sent, pending: pending.map(({ invoiceCode, kind, phone }) => ({ invoiceCode, kind, phone })) } });
  });
}
