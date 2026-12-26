import { withApiPermission } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import { retryFailedWhatsappLogs } from "@/services/whatsapp.service";


import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function POST(request: Request) {
  // Batch 30: body dibuang proxy persis legacy; 502
  // tanpa fallback/retry (WA dobel), flag terakhir.
  if (goFlag("whatsapp-retry"))
    return proxyGo(request, "whatsapp-retry", "/api/whatsapp/logs/retry");
  const audit = withAudit({
    action: "whatsapp-logs-retried",
    getTarget: () => "/api/whatsapp/logs/retry",
  });
  return withApiPermission(
    request,
    { threshold: ["manage"] },
    audit(request, async () =>
      Response.json({ data: await retryFailedWhatsappLogs() }),
    ),
  );
}
