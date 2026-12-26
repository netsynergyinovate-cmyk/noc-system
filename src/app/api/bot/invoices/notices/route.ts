import { readJson, withApiPermission } from "@/lib/api";
import { markInvoiceNoticeSentAny, pendingInvoiceNoticesAny } from "@/services/bot-invoice.service";
import { botInvoiceSentSchema } from "@/validators/bot";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Dipanggil plugin Hermes berkala: GET = invoice WhatsApp yang harus dikirim sekarang (pengingat H-3 /
// bukti lunas, jam 08-20 WIB); POST {invoiceCode, kind, phone, caption} = tandai terkirim (sekali saja).
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-queue"))
    return proxyGo(request, "bot-read-queue", "/api/bot/invoices/notices");
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json({ data: await pendingInvoiceNoticesAny() }, { headers: { "Cache-Control": "no-store" } }),
  );
}

export function POST(request: Request) {
  // Batch 29: sisipan POST saja; GET Batch 28 utuh.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-notices"))
    return proxyGo(request, "bot-write-notices", "/api/bot/invoices/notices");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { invoiceCode, kind, phone, caption } = botInvoiceSentSchema.parse(await readJson(request));
    return Response.json({ ok: await markInvoiceNoticeSentAny(invoiceCode, kind, phone, caption) });
  });
}
