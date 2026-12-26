import { withApiPermission } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import { retryFailedWhatsappLogs } from "@/services/whatsapp.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function POST(request: Request) {
  // Batch 23: resend massal grup notify terakhir; 502
  // tanpa fallback (dobel kirim log gagal).
  if (goFlag("alerts-notify"))
    return proxyGo(
      request,
      "alerts-notify",
      "/api/alerts/whatsapp/resend",
    );
  const audit = withAudit({
    action: "whatsapp-logs-retried",
    getTarget: () => "/api/alerts/whatsapp/resend",
  });
  return withApiPermission(
    request,
    { threshold: ["manage"] },
    audit(request, async () => {
      const data = await retryFailedWhatsappLogs();
      return Response.json({ ok: true, data });
    }),
  );
}
