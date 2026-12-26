import { readJson, withApiSession } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import {
  getAnomalyById,
  updateAnomalyStatus,
} from "@/services/anomalies.service";
import { updateAnomalyStatusSchema } from "@/validators/anomalies";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  // Batch 22: GET read, PATCH/PUT write (PUT delegasi
  // PATCH legacy; sisipan di PATCH menjangkau PUT).
  if (goFlag("anomalies-read")) {
    const { id } = await params;
    return proxyGo(
      request,
      "anomalies-read",
      `/api/anomalies/${encodeGoPathSegment(id)}`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await params;
    const data = await getAnomalyById(id);
    return Response.json({ data });
  });
}

export async function PATCH(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  if (goFlag("anomalies-write")) {
    const { id } = await params;
    return proxyGo(
      request,
      "anomalies-write",
      `/api/anomalies/${encodeGoPathSegment(id)}`,
    );
  }
  const audit = withAudit({
    action: "alert-handled",
    getTarget: () => "/api/anomalies",
  });
  return withApiSession(
    request,
    audit(request, async (session) => {
      const { id } = await params;
      const raw = await readJson(request);
      const validated = updateAnomalyStatusSchema.parse(raw);
      const operator =
        validated.operator ||
        session.user.name ||
        session.user.email ||
        "Operator";
      const data = await updateAnomalyStatus(id, { ...validated, operator });
      return Response.json({ success: true, data });
    }),
  );
}

export function PUT(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  return PATCH(request, { params });
}
