import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { getOlt } from "@/services/devices.service";
import { getOnuNamePlan, syncOnuNames } from "@/services/onu-name-sync.service";
import { oltIdSchema, onuNameSyncSchema } from "@/validators/devices";

export const runtime = "nodejs";

type Context = { params: Promise<{ id: string }> };

async function requireOlt(rawId: string) {
  const id = oltIdSchema.parse(rawId);
  if (!(await getOlt(id)))
    throw new ApiError(404, "NOT_FOUND", "OLT tidak ditemukan.");
  return id;
}

// Pratinjau (dry-run): nama OLT vs nama aplikasi per ONU terpetakan, tanpa menyentuh OLT.
export async function GET(request: Request, context: Context) {
  const { id: rawId } = await context.params;
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const id = await requireOlt(rawId);
    return Response.json({ data: await getOnuNamePlan(id) });
  });
}

// Tulis nama aplikasi ke OLT (semua yang beda, atau onuIds) lalu simpan konfigurasi OLT.
// Audit `onu-name-synced` ditulis service bersama perubahan database.
export async function POST(request: Request, context: Context) {
  const { id: rawId } = await context.params;
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const id = await requireOlt(rawId);
    const { onuIds } = onuNameSyncSchema.parse(await readJson(request));
    return Response.json({
      data: await syncOnuNames(id, { userId: session.user.id, onuIds }),
    });
  });
}
