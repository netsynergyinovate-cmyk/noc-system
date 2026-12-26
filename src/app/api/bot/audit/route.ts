import { readJson, withApiPermission } from "@/lib/api";
import { botAuditAny } from "@/services/bot-admin.service";
import { botAuditSchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Jejak aksi menu Telegram (restart, deploy, ubah pengaturan, kelola admin) ke audit_log atas nama pemilik API key;
// ID Telegram & peran pelaku ada di detail.
export function POST(request: Request) {
  // Batch 29: sisipan POST saja.
  // 502 tanpa fallback/retry.
  if (goFlag("bot-write-query"))
    return proxyGo(request, "bot-write-query", "/api/bot/audit");
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    await botAuditAny(session.user.id, botAuditSchema.parse(await readJson(request)));
    return Response.json({ ok: true }, { status: 201 });
  });
}
