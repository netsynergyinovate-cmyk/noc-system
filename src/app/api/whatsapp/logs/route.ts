import { withApiSession } from "@/lib/api";
import {
  getWhatsappLogSummary,
  listWhatsappLogs,
} from "@/services/whatsapp.service";
import { listWhatsappLogsSchema } from "@/validators/whatsapp";

import { POST as sendPost } from "../send/route";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// POST = kirim + catat log baru; sama persis dengan /api/whatsapp/send.
export function POST(request: Request) {
  // Batch 30: sisipan POST saja satu grup dengan
  // whatsapp/send; GET grup baca terpisah. 502 tanpa
  // fallback/retry (broadcast dobel).
  if (goFlag("whatsapp-send"))
    return proxyGo(request, "whatsapp-send", "/api/whatsapp/logs");
  return sendPost(request);
}

export function GET(request: Request) {
  // Batch 30: sisipan GET saja; POST kirim utuh.
  if (goFlag("whatsapp-read"))
    return proxyGo(request, "whatsapp-read", "/api/whatsapp/logs");
  return withApiSession(request, async () => {
    const params = listWhatsappLogsSchema.parse(
      Object.fromEntries(new URL(request.url).searchParams),
    );
    const [{ logs, total }, summary] = await Promise.all([
      listWhatsappLogs(params),
      getWhatsappLogSummary(),
    ]);
    return Response.json({ data: { logs, total, summary } });
  });
}
