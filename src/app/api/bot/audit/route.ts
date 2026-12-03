import { readJson, withApiPermission } from "@/lib/api";
import { botAuditAny } from "@/services/bot-admin.service";
import { botAuditSchema } from "@/validators/bot-admin";

export const runtime = "nodejs";

// Jejak aksi menu Telegram (restart, deploy, ubah pengaturan, kelola admin) ke audit_log atas nama pemilik API key;
// ID Telegram & peran pelaku ada di detail.
export function POST(request: Request) {
  return withApiPermission(request, { cpe: ["manage"] }, async (session) => {
    await botAuditAny(session.user.id, botAuditSchema.parse(await readJson(request)));
    return Response.json({ ok: true }, { status: 201 });
  });
}
