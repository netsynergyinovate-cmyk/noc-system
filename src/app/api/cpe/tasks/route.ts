import { readJson, withApiPermission, withApiSession } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import {
  enqueueChangeWifi,
  enqueueDiagnosticTask,
  listCpeDiagnosticTasks,
} from "@/services/cpe.service";
import {
  changeWifiSchema,
  createDiagnosticTaskSchema,
  listCpeTasksParamsSchema,
} from "@/validators/cpe";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("cpe-read")) {
    return proxyGo(request, "cpe-read", "/api/cpe/tasks");
  }
  return withApiSession(request, async () => {
    const url = new URL(request.url);
    const parsed = listCpeTasksParamsSchema.parse(
      Object.fromEntries(url.searchParams.entries()),
    );
    const data = await listCpeDiagnosticTasks(parsed);
    return Response.json({ data });
  });
}

export function POST(request: Request) {
  // Batch 20 sisipan POST saja; GET tetap Batch 16.
  if (goFlag("cpe-tasks")) {
    return proxyGo(request, "cpe-tasks", "/api/cpe/tasks");
  }
  const audit = withAudit({
    action: "cpe-changed",
    getTarget: () => "/api/cpe/tasks",
  });
  return withApiPermission(
    request,
    { cpe: ["manage"] },
    audit(request, async (session) => {
      const body = await readJson(request);

      if (
        body &&
        typeof body === "object" &&
        "deviceId" in body &&
        "taskName" in body
      ) {
        const { deviceId, taskName, parameterValues } = body as {
          deviceId: string;
          taskName: string;
          parameterValues?: [string, unknown, string?][];
        };
        const nbiUrl =
          process.env.GENIEACS_NBI_URL ||
          process.env.GENIEACS_URL ||
          "http://localhost:7557";
        const res = await fetch(
          `${nbiUrl}/devices/${encodeURIComponent(deviceId)}/tasks?timeout=5000&connection_request`,
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              name: taskName,
              parameterValues: parameterValues ?? [],
            }),
          },
        );
        const json = await res.json().catch(() => ({}));
        return Response.json(
          { ok: res.ok, status: res.status, data: json },
          { status: res.status },
        );
      }

      // Cek apakah request berupa changeWifi atau diagnostic task
      if (body && typeof body === "object" && "ssid" in body) {
        const input = changeWifiSchema.parse(body);
        await enqueueChangeWifi(input, session.user.id);
        return Response.json(
          { message: "Perintah perubahan WiFi telah masuk antrean." },
          { status: 202 },
        );
      }

      const input = createDiagnosticTaskSchema.parse(body);
      const task = await enqueueDiagnosticTask(input, session.user.id);
      return Response.json(
        {
          message: `Tugas diagnostik ${input.action} telah dibuat.`,
          data: task,
        },
        { status: 201 },
      );
    }),
  );
}
