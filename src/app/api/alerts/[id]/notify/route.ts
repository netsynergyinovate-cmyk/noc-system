import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { notifyAlertWhatsapp } from "@/services/alerts.service";
import { encodeGoPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export async function POST(request: Request, context: Context) {
  // Batch 23: notify WA grup terakhir; 502 tanpa
  // fallback/retry (kirim dobel tidak bisa ditarik).
  if (goFlag("alerts-notify")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "alerts-notify",
      `/api/alerts/${encodeGoPathSegment(id)}/notify`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await context.params;
    const result = await notifyAlertWhatsapp(id);
    if (!result.ok)
      return NextResponse.json(
        { error: "not_found", message: "Alert tidak ditemukan." },
        { status: 404 },
      );
    return NextResponse.json({
      ok: true,
      sent: result.sent,
      failed: result.failed,
    });
  });
}
