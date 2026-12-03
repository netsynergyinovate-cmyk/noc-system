import { withApiPermission } from "@/lib/api";
import { botReportAny, botReportCsvAny } from "@/services/bot-admin.service";
import { botReportQuerySchema } from "@/validators/bot-admin";

export const runtime = "nodejs";

// Laporan Telegram pemilik: ?range=day (kemarin, WIB) | week (7 hari sampai kemarin); &format=csv = pembayaran RunsNet.
export function GET(request: Request) {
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
