import "server-only";
import { withApiPermission } from "@/lib/api";
import { withAudit } from "@/lib/audit-middleware";
import {
  getOntWebSettings,
  saveOntWebSettings,
} from "@/services/ont-web-settings.service";
import { ontWebSettingsSchema } from "@/validators/devices";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Pengaturan "Pasang GenieACS lewat web ONT" (alamat ACS + kredensial admin modem).
// Izin sama dengan aksi tulis ke modem: cpe:manage. Kata sandi hanya diterima,
// tidak pernah dikembalikan (hanya penanda "sudah ada").
export async function GET(request: Request) {
  // Batch 16: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy.
  if (goFlag("ont-web-settings-read")) {
    return proxyGo(request, "ont-web-settings-read", "/api/ont-web/settings");
  }
  return withApiPermission(request, { cpe: ["manage"] }, async () =>
    Response.json(await getOntWebSettings(), {
      headers: { "Cache-Control": "no-store" },
    }),
  );
}

export function PUT(request: Request) {
  // Batch 20 sisipan PUT saja; GET tetap Batch 16.
  if (goFlag("ont-web-settings")) {
    return proxyGo(request, "ont-web-settings", "/api/ont-web/settings");
  }
  // Audit mencatat metode dan target saja, tidak pernah isi body (ada kata sandi).
  const audit = withAudit({
    action: "cpe-changed",
    getTarget: () => "ont-web-settings",
  });
  return withApiPermission(
    request,
    { cpe: ["manage"] },
    audit(request, async (session) => {
      const raw = await request.json().catch(() => null);
      const input = ontWebSettingsSchema.parse(raw);
      const saved = await saveOntWebSettings(input, session.user.id);
      return Response.json(saved, { headers: { "Cache-Control": "no-store" } });
    }),
  );
}
