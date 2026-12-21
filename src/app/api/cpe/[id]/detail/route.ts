import { withApiSession, ApiError } from "@/lib/api";
import { GenieAcsError } from "@/lib/genieacs/client";
import {
  getCpeDetail,
  refreshCpeRealtime,
} from "@/services/cpe-detail.service";

import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

// Rincian lengkap satu modem (tanpa sandi). Semua pengguna yang login boleh membaca,
// sama seperti daftar CPE. Sandi ada di ../secrets dengan izin dan jejak audit sendiri.
export async function GET(request: Request, context: Context) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("cpe-detail-read")) {
    const { id } = await context.params;
    return proxyGo(
      request,
      "cpe-detail-read",
      `/api/cpe/${encodeGoTextPathSegment(id)}/detail`,
    );
  }
  return withApiSession(request, async () => {
    const { id } = await context.params;
    const url = new URL(request.url);
    const forceRefresh =
      url.searchParams.get("refresh") === "true" ||
      url.searchParams.get("refresh") === "1";
    try {
      let refreshed = false;
      if (forceRefresh) {
        const res = await refreshCpeRealtime(id).catch(() => null);
        refreshed = res?.refreshed ?? false;
      }
      const data = await getCpeDetail(id);
      if (!data)
        return Response.json(
          { error: "Perangkat CPE tidak ditemukan" },
          { status: 404 },
        );
      return Response.json(
        { data, refreshed },
        { headers: { "Cache-Control": "no-store" } },
      );
    } catch (err) {
      if (err instanceof GenieAcsError)
        throw new ApiError(
          502,
          "GENIEACS_UNAVAILABLE",
          "GenieACS tidak dapat dihubungi.",
        );
      throw err;
    }
  });
}
