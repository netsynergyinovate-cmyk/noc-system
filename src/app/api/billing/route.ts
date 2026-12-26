import { proxyBilling } from "@/lib/billing-proxy";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import {
  mockBillingOverview,
  overviewWithSource,
} from "@/lib/dashboard/billing";
import { getBillingOverview } from "@/services/billing.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 24: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy di proxy (fallback
  // demo/mock/source hidup di handler Go persis legacy).
  if (goFlag("billing-read"))
    return proxyGo(request, "billing-read", "/api/billing");
  return proxyBilling(
    request,
    "/api/v1/billing",
    mockBillingOverview,
    (data, source) => overviewWithSource(data, source),
    getBillingOverview,
  );
}
