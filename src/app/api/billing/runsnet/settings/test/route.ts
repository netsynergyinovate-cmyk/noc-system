import { ApiError, withApiPermission } from "@/lib/api";
import { testRunsnetConnection } from "@/services/runsnet-billing.service";

export const runtime = "nodejs";

// Uji akun tersimpan: login + baca 1 baris menu Invoice RunsNet.
export function POST(request: Request) {
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    try {
      return Response.json({ data: await testRunsnetConnection() });
    } catch (e) {
      throw new ApiError(502, "RUNSNET_FAILED", e instanceof Error ? e.message : "Koneksi RunsNet gagal.");
    }
  });
}
