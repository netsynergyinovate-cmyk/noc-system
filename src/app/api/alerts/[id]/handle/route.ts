import { NextResponse } from "next/server";
import { withApiPermission } from "@/lib/api";
import { markAlertHandled } from "@/services/alerts.service";
import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Menandai alert ditangani mengubah data bersama: butuh izin alert:handle
// (peran hanya-lihat mendapat 403), bukan sekadar login.
export async function POST(request: Request, context: Context) {
  // Batch 23: body handle tidak dibaca legacy = dibuang
  // proxy; gagal Go = 502 tanpa fallback.
  if (goFlag("alerts-handle")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "alerts-handle",
      `/api/alerts/${encodeGoPathSegment(id)}/handle`,
      { discardBody: true },
    );
  }
  return withApiPermission(request, { alert: ["handle"] }, async (session) => {
    const { id } = await context.params;
    const result = await markAlertHandled(
      id,
      session.user.name || session.user.email,
      session.user.id,
    );
    if (!result.ok) {
      if (result.error === "not_found")
        return NextResponse.json(
          { error: "not_found", message: "Alert tidak ditemukan." },
          { status: 404 },
        );
      return NextResponse.json(
        { error: "not_active", message: "Alert sudah tidak aktif." },
        { status: 409 },
      );
    }
    return NextResponse.json({ data: result.data });
  });
}
