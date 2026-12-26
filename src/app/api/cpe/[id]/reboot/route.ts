import { withApiPermission } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import { enqueueDiagnosticTask } from "@/services/cpe.service";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function POST(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  // Batch 18: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy (reboot tak ter-retry).
  if (goFlag("cpe-reboot")) {
    const { id } = await params;
    return proxyGo(
      request,
      "cpe-reboot",
      `/api/cpe/${encodeGoPathSegment(id)}/reboot`,
    );
  }
  let target = "";
  const audit = withAudit({
    action: "cpe-changed",
    getTarget: () => target || new URL(request.url).pathname,
  });

  return withApiPermission(
    request,
    { cpe: ["manage"] },
    audit(request, async (session) => {
      const { id } = await params;
      target = `/api/cpe/${id}/reboot`;
      const task = await enqueueDiagnosticTask(
        { customerId: id, action: "reboot_device", parameters: {} },
        session.user.id,
      );

      const ok =
        task.status === "success" ||
        task.status === "pending" ||
        task.status === "queued";
      return Response.json(
        {
          ok,
          message: ok
            ? "Perintah reboot berhasil dikirim ke GenieACS."
            : (task.payload?.errorReason ??
              "GenieACS gagal menjalankan perintah reboot."),
          data: task,
        },
        { status: ok ? 200 : 400 },
      );
    }),
  );
}
