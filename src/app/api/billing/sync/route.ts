import { withApiPermission, withApiSession } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import { postBillingSync } from "@/lib/billing-proxy";
import { withBillingSource } from "@/lib/dashboard/billing";
import { getBillingSyncState } from "@/services/billing.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("billing-read"))
    return proxyGo(request, "billing-read", "/api/billing/sync");
  return withApiSession(request, async () => {
    const sync = await getBillingSyncState();
    return Response.json(withBillingSource(sync, "live"));
  });
}

// Sinkron manual. Hanya peran dengan billing:manage (admin); anonim 401.
export function POST(request: Request) {
  if (goFlag("billing-sync"))
    return proxyGo(request, "billing-sync", "/api/billing/sync");
  const audit = withAudit({
    action: "billing-sync",
    getTarget: () => "/api/billing/sync",
  });
  return withApiPermission(
    request,
    { billing: ["manage"] },
    audit(request, async (session) => postBillingSync(session.user.id)),
  );
}
