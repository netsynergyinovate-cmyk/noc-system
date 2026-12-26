import { z } from "zod";
import { withApiPermission } from "@/lib/api";
import { syncVerifiedClaimsToKasirAny } from "@/services/bot-payment.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

const schema = z.object({
  claimId: z.string().uuid().optional(),
});

// Trigger sinkronisasi pembayaran terverifikasi dari NOC Billing ke Aplikasi Kasir -> RunsNet.
// Tanpa claimId = memproses semua klaim verified yang invoicenya masih belum lunas di NOC.
export function POST(request: Request) {
  if (goFlag("kasir-sync"))
    return proxyGo(request, "kasir-sync", "/api/bot/payment-proof/sync-kasir");
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const raw = await request.text();
    const parsed = schema.parse(raw ? JSON.parse(raw) : {});
    const data = await syncVerifiedClaimsToKasirAny(parsed.claimId);
    return Response.json({ ok: true, count: data.length, data }, { headers: { "Cache-Control": "no-store" } });
  });
}
