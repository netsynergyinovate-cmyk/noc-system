import { withApiSession } from "@/lib/api";
import { getCustomerLiveStatus } from "@/services/customer-live-status.service";

import { goFlag, proxyGo } from "@/lib/go-proxy";
export const runtime = "nodejs";

// Data langsung per pelanggan (IP, uptime, Wi-Fi, redaman) untuk tabel Pelanggan; kunci = id pelanggan.
export function GET(request: Request) {
  if (goFlag("customers-read"))
    return proxyGo(request, "customers-read", "/api/customers/live-status");
  return withApiSession(request, async (session) =>
    Response.json({
      ok: true,
      data: await getCustomerLiveStatus(session.user.id),
    }),
  );
}
