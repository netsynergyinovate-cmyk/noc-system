import { readJson, withApiPermission } from "@/lib/api";
import { unbindStaleOnuAny } from "@/services/onu-stale.service";
import { oltIdSchema } from "@/validators/devices";
import { unbindStaleOnuSchema } from "@/validators/onu-stale";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Hapus binding SATU ONU basi di OLT (no bind-onu onu-id N + save). Per ONU, atas klik operator; audit
// (berhasil maupun gagal) ditulis service.
export async function POST(request: Request, context: Context) {
  // Batch 17: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy (aksi tak ter-retry).
  if (goFlag("onu-unbind")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "onu-unbind",
      `/api/onus/${encodeGoPathSegment(id)}/unbind`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const id = oltIdSchema.parse((await context.params).id);
    const { offlineDays } = unbindStaleOnuSchema.parse(await readJson(request));
    const res = await unbindStaleOnuAny(id, offlineDays, session.user.id);
    if (res.ok) return Response.json({ ok: true, message: res.message });
    return Response.json(
      { error: { code: res.code, message: res.message } },
      { status: res.status },
    );
  });
}
