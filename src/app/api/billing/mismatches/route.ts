import { withApiSession } from "@/lib/api";
import {
  getMismatchResolutions,
  updateMismatchResolution,
} from "@/services/billing.service";
import { updateMismatchSchema } from "@/validators/billing";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  if (goFlag("billing-mismatch-read"))
    return proxyGo(request, "billing-mismatch-read", "/api/billing/mismatches");
  return withApiSession(request, async () => {
    const data = await getMismatchResolutions();
    return Response.json({ ok: true, data });
  });
}

export async function POST(request: Request) {
  // Batch 25 mutasi: flag mati = legacy utuh di bawah.
  if (goFlag("billing-mismatch-write"))
    return proxyGo(request, "billing-mismatch-write", "/api/billing/mismatches");
  return withApiSession(request, async (session) => {
    let body: unknown;
    try {
      body = await request.json();
    } catch {
      return Response.json(
        { error: { code: "BAD_REQUEST", message: "Body JSON tidak valid" } },
        { status: 400 },
      );
    }

    const parsed = updateMismatchSchema.safeParse(body);
    if (!parsed.success) {
      return Response.json(
        {
          error: {
            code: "VALIDATION_ERROR",
            message: parsed.error.issues[0]?.message ?? "Data tidak valid",
            issues: parsed.error.issues,
          },
        },
        { status: 422 },
      );
    }

    const operatorName = session.user.name || session.user.email || "Petugas";
    const data = await updateMismatchResolution(
      parsed.data,
      operatorName,
      session.user.id,
    );

    return Response.json({ ok: true, data });
  });
}

export async function PATCH(request: Request) {
  if (goFlag("billing-mismatch-write"))
    return proxyGo(request, "billing-mismatch-write", "/api/billing/mismatches");
  return POST(request);
}

export async function PUT(request: Request) {
  if (goFlag("billing-mismatch-write"))
    return proxyGo(request, "billing-mismatch-write", "/api/billing/mismatches");
  return POST(request);
}
