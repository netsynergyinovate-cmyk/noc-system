import { readJson, withApiPermission, withApiSession } from "@/lib/api";
import { goDiagnostics } from "@/lib/diagnostics/go-backend";
import type { DiagnosticPolicyDto } from "@/lib/diagnostics";
import { diagnosticPolicySchema } from "@/validators/diagnostics";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  // Batch 15: GET policy grup read, PUT grup policy sendiri.
  if (goFlag("diagnostics-read"))
    return proxyGo(
      request,
      "diagnostics-read",
      "/api/anomalies/diagnostics/policy",
    );
  return withApiSession(request, async (session) => {
    const data = await goDiagnostics<DiagnosticPolicyDto>(
      session.user.id,
      "/api/v1/diagnostics/policy",
    );
    return Response.json({ data });
  });
}

export function PUT(request: Request) {
  if (goFlag("diagnostics-policy"))
    return proxyGo(
      request,
      "diagnostics-policy",
      "/api/anomalies/diagnostics/policy",
    );
  return withApiPermission(
    request,
    { threshold: ["manage"] },
    async (session) => {
      const input = diagnosticPolicySchema.parse(await readJson(request));
      const data = await goDiagnostics<DiagnosticPolicyDto>(
        session.user.id,
        "/api/v1/diagnostics/policy",
        { method: "PUT", body: JSON.stringify(input) },
        ["threshold:manage"],
      );
      return Response.json({ data });
    },
  );
}
