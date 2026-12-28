import { withApiSession } from "@/lib/api";
import { goFlag, proxyGo } from "@/lib/go-proxy";
import {
  getVlanPonTraffic,
  type VlanTrafficRange,
} from "@/services/vlan-traffic.service";

export const runtime = "nodejs";

const VALID_RANGES = new Set<VlanTrafficRange>([
  "live",
  "1h",
  "6h",
  "12h",
  "24h",
  "3d",
  "7d",
]);

export function GET(request: Request) {
  // Batch 14: flag menyala = Go pemilik endpoint + collector;
  // gagal Go = 502 eksplisit tanpa fallback (fallback =
  // collector Next hidup lagi = dual-write).
  if (goFlag("traffic-vlans"))
    return proxyGo(request, "traffic-vlans", "/api/traffic/vlans");
  return withApiSession(request, async () => {
    const { searchParams } = new URL(request.url);
    const rawRange = searchParams.get("range") ?? "live";
    const normalizedRange: VlanTrafficRange =
      rawRange === "5m"
        ? "live"
        : VALID_RANGES.has(rawRange as VlanTrafficRange)
          ? (rawRange as VlanTrafficRange)
          : "live";

    const data = await getVlanPonTraffic({ range: normalizedRange });
    return Response.json({ ok: true, data });
  });
}
