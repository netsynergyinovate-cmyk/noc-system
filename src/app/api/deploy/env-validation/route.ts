import { goFlag, proxyGo } from "@/lib/go-proxy";
import { validateRequiredEnv } from "@/lib/required-env-validator";

export const dynamic = "force-dynamic";
export const runtime = "nodejs";

/**
 * Endpoint validasi kunci variabel lingkungan wajib untuk automation deploy & pre-flight checklist.
 */
export function GET(request: Request) {
  // Batch 36: sisipan proxy per-method sebelum guard legacy;
  // flag mati = legacy utuh, mutasi Batch 37 tidak ikut.
  if (goFlag("deploy-read-public"))
    return proxyGo(request, "deploy-read-public", "/api/deploy/env-validation");
  const result = validateRequiredEnv(process.env);

  return Response.json(
    {
      data: result,
      status: result.valid ? "ok" : "incomplete",
    },
    {
      status: result.valid ? 200 : 422,
      headers: {
        "Cache-Control": "no-store, no-cache, must-revalidate",
        "Content-Type": "application/json",
      },
    },
  );
}
