import { readJson, withApiPermission } from "@/lib/api";
import { goDiagnostics } from "@/lib/diagnostics/go-backend";
import {
  attachDiagnosticSchema,
  diagnosticRunIdSchema,
} from "@/validators/diagnostics";
import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ runId: string }> };

export async function POST(request: Request, context: Context) {
  // Batch 15: attach tak idempoten; gagal Go = 502 eksplisit
  // tanpa fallback (fallback bisa menempel catatan dua kali).
  if (goFlag("diagnostics-attach")) {
    const { runId } = await context.params;
    return proxyGo(
      request,
      "diagnostics-attach",
      `/api/anomalies/diagnostics/${encodeGoPathSegment(runId)}/attach`,
    );
  }
  return withApiPermission(request, { alert: ["handle"] }, async (session) => {
    const runId = diagnosticRunIdSchema.parse((await context.params).runId);
    const { alertId } = attachDiagnosticSchema.parse(await readJson(request));
    const data = await goDiagnostics<{ ticketNotes: string }>(
      session.user.id,
      `/api/v1/diagnostics/${runId}/attach`,
      { method: "POST", body: JSON.stringify({ alertId }) },
      ["alert:handle"],
    );
    return Response.json({ data, ticketNotes: data.ticketNotes });
  });
}
