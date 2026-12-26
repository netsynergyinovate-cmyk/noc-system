import { withApiSession } from "@/lib/api";
import { detectAnomalies } from "@/services/anomalies.service";
import { detectAnomaliesQuerySchema } from "@/validators/anomalies";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 22: GET+POST detect satu grup; body POST
  // dibuang proxy persis legacy (query saja).
  if (goFlag("anomalies-detect"))
    return proxyGo(request, "anomalies-detect", "/api/anomalies/detect");
  return withApiSession(request, async () => {
    const rawParams = Object.fromEntries(
      new URL(request.url).searchParams.entries(),
    );
    const query = detectAnomaliesQuerySchema.parse(rawParams);
    const data = await detectAnomalies(query);
    return Response.json({ success: true, data });
  });
}

export function POST(request: Request) {
  if (goFlag("anomalies-detect"))
    return proxyGo(request, "anomalies-detect", "/api/anomalies/detect");
  return withApiSession(request, async () => {
    const rawParams = Object.fromEntries(
      new URL(request.url).searchParams.entries(),
    );
    const query = detectAnomaliesQuerySchema.parse(rawParams);
    const data = await detectAnomalies(query);
    return Response.json({ success: true, data });
  });
}
