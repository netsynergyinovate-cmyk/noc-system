import { z } from "zod";
import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { getOlt, loadPppSessions } from "@/services/devices.service";
import {
  applyOnuChange,
  classifyUnmappedOnus,
  recentOnuChanges,
} from "@/services/onu-change.service";
import { oltIdSchema } from "@/validators/devices";

import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

type Context = { params: Promise<{ id: string }> };

const applySchema = z.object({ onuId: z.string().uuid() }).strict();

async function requireOlt(rawId: string) {
  const id = oltIdSchema.parse(rawId);
  if (!(await getOlt(id)))
    throw new ApiError(404, "NOT_FOUND", "OLT tidak ditemukan.");
  return id;
}

// ONU online belum terpetakan: pelanggan baru, ONT diganti, atau perlu dicek (+ status billing).
export async function GET(request: Request, context: Context) {
  const { id: rawId } = await context.params;
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("olts-live-read")) {
    return proxyGo(
      request,
      "olts-live-read",
      `/api/olts/${encodeGoPathSegment(rawId)}/onu-changes`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const id = await requireOlt(rawId);
    const sessions = await loadPppSessions();
    const [{ rows, billingSyncedAt }, recent] = await Promise.all([
      classifyUnmappedOnus(id, sessions),
      recentOnuChanges(id),
    ]);
    return Response.json({
      data: { rows, recent, billingSyncedAt, sessionsRead: sessions !== null },
    });
  });
}

// Konfirmasi satu dugaan; bukti dihitung ulang di server, audit `onu-change-applied`.
export async function POST(request: Request, context: Context) {
  const { id: rawId } = await context.params;
  // Batch 20 sisipan POST saja; GET tetap Batch 16.
  if (goFlag("olt-match-changes")) {
    return proxyGo(
      request,
      "olt-match-changes",
      `/api/olts/${encodeGoPathSegment(rawId)}/onu-changes`,
    );
  }
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    const id = await requireOlt(rawId);
    const { onuId } = applySchema.parse(await readJson(request));
    const sessions = await loadPppSessions();
    return Response.json({
      data: await applyOnuChange(id, onuId, session.user.id, sessions),
    });
  });
}
