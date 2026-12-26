import { withApiPermission } from "@/lib/api";
import { botReportAny, botReportCsvAny } from "@/services/bot-admin.service";
import { botReportQuerySchema } from "@/validators/bot-admin";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Laporan Telegram pemilik: ?range=day (kemarin, WIB) | week (7 hari sampai kemarin); &format=csv = pembayaran RunsNet.
export function GET(request: Request) {
  // Batch 28: sisipan GET saja; method lain di file
  // ini tetap legacy. 502 tanpa fallback/retry.
  if (goFlag("bot-read-billing"))
    return proxyGo(request, "bot-read-billing", "/api/bot/report");
  return withApiPermission(request, { billing: ["manage"] }, async () => {
    const p = new URL(request.url).searchParams;
    const { range, format } = botReportQuerySchema.parse({ range: p.get("range") ?? undefined, format: p.get("format") ?? undefined });
    if (format === "json") return Response.json({ data: await botReportAny(range) }, { headers: { "Cache-Control": "no-store" } });
    const { fileName, csv } = await botReportCsvAny(range);
    return new Response(csv, {
      headers: { "Content-Type": "text/csv; charset=utf-8", "Content-Disposition": `attachment; filename="${fileName}"`, "Cache-Control": "no-store" },
    });
  });
}
