import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiPermission } from "@/lib/api";
import {
  evaluateDeployAccess,
  deployGuardResponse,
} from "@/lib/deploy/role-guard";
import {
  getDeployRuns,
  getDeployRunDetail,
  cancelDeployRun,
} from "@/services/deploy-runner.service";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 36: sisipan proxy per-method sebelum guard legacy;
  // flag mati = legacy utuh, mutasi Batch 37 tidak ikut.
  if (goFlag("deploy-read-manage"))
    return proxyGo(request, "deploy-read-manage", "/api/deploy/history", { forwardDeployHost: true });
  const guard = evaluateDeployAccess(request);
  const denied = deployGuardResponse(guard);
  if (denied) return denied;

  return withApiPermission(request, { system: ["manage"] }, async () => {
    const url = new URL(request.url);
    const runId = url.searchParams.get("runId");

    if (runId) {
      const detail = await getDeployRunDetail(runId);
      if (!detail) {
        return Response.json(
          { error: "Deploy run tidak ditemukan" },
          { status: 404 },
        );
      }
      return Response.json({ data: detail });
    }

    const status = url.searchParams.get("status") || undefined;
    const jenis = url.searchParams.get("jenis") || undefined;

    let runs = await getDeployRuns({ limit: 50 });

    if (status && status !== "all") {
      runs = runs.filter((r) => r.status === status);
    }
    if (jenis && jenis !== "all") {
      runs = runs.filter((r) => r.jenis === jenis);
    }

    return Response.json({
      data: {
        runs,
        total: runs.length,
      },
    });
  });
}
export async function POST(request: Request) {
  // Batch 37: sisipan proxy per-method sebelum guard legacy;
  // flag mati = legacy utuh, method lain tidak ikut.
  if (goFlag("deploy-history-write"))
    return proxyGo(request, "deploy-history-write", "/api/deploy/history", { forwardDeployHost: true });
  const guard = evaluateDeployAccess(request);
  const denied = deployGuardResponse(guard);
  if (denied) return denied;

  return withApiPermission(request, { system: ["manage"] }, async (session) => {
    if ("apiKeyId" in session && session.apiKeyId) {
      return Response.json(
        { error: "API Key tidak diizinkan untuk operasi deploy." },
        { status: 403 },
      );
    }

    const body = await request.json().catch(() => ({}));
    const runId = body.runId;
    if (!runId || typeof runId !== "string") {
      return Response.json({ error: "runId wajib diisi" }, { status: 400 });
    }

    await cancelDeployRun(runId);
    return Response.json({
      ok: true,
      message: "Deploy run berhasil ditandai gagal / dihentikan.",
    });
  });
}
