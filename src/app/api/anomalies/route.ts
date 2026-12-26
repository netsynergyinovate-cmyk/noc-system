import { readJson, withApiSession } from "@/lib/api";
import { createAnomaly, getAnomaliesList } from "@/services/anomalies.service";
import {
  createAnomalyInputSchema,
  parseAnomalyQuery,
} from "@/validators/anomalies";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 22: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("anomalies-read"))
    return proxyGo(request, "anomalies-read", "/api/anomalies");
  return withApiSession(request, async () => {
    const query = parseAnomalyQuery(new URL(request.url).searchParams);
    const data = await getAnomaliesList(query);
    return Response.json({ data });
  });
}

export function POST(request: Request) {
  if (goFlag("anomalies-write"))
    return proxyGo(request, "anomalies-write", "/api/anomalies");
  return withApiSession(request, async () => {
    const raw = await readJson(request);
    const validated = createAnomalyInputSchema.parse(raw);
    const data = await createAnomaly(validated);
    return Response.json({ success: true, data }, { status: 201 });
  });
}
