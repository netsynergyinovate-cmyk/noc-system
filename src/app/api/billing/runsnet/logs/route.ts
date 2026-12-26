import { withApiSession } from "@/lib/api";
import { getRunsnetSyncLogs } from "@/services/runsnet-billing.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("billing-read"))
    return proxyGo(request, "billing-read", "/api/billing/runsnet/logs");
  return withApiSession(request, async () => Response.json({ data: await getRunsnetSyncLogs() }), { readsOnly: true });
}
