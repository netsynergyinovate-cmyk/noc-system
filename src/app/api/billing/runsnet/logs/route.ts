import { withApiSession } from "@/lib/api";
import { getRunsnetSyncLogs } from "@/services/runsnet-billing.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  return withApiSession(request, async () => Response.json({ data: await getRunsnetSyncLogs() }), { readsOnly: true });
}
