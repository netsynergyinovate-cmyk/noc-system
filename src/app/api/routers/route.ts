import { readJson, withApiPermission, withApiSession } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import { listRoutersWithStatus } from "@/services/devices.service";
import { createRouter } from "@/services/routers.service";
import { createRouterSchema } from "@/validators/routers";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("routers-read")) {
    return proxyGo(request, "routers-read", "/api/routers");
  }
  return withApiSession(request, async () =>
    Response.json({ data: await listRoutersWithStatus() }),
  );
}

// Menambah router mengubah data jaringan, jadi hanya peran dengan
// router:manage. Izin diperiksa sebelum isi permintaan dibaca: akun hanya-lihat
// mendapat 403 bahkan untuk body yang rusak.
export function POST(request: Request) {
  // Batch 21: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("routers-crud")) {
    return proxyGo(request, "routers-crud", "/api/routers");
  }
  const audit = withAudit({
    action: "router-added",
    getTarget: (_req, res) => res.headers.get("Location") ?? "/api/routers",
  });
  return withApiPermission(
    request,
    { router: ["manage"] },
    audit(request, async () => {
      const input = createRouterSchema.parse(await readJson(request));
      const router = await createRouter(input);
      return Response.json(
        { data: router },
        { status: 201, headers: { Location: `/api/routers/${router.id}` } },
      );
    }),
  );
}
