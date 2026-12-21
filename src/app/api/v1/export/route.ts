import {
  GET as legacyGET,
  POST as legacyPOST,
} from "../../export/route";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Alias export: wrapper per file agar proxy Batch 13 memakai
// path konstanta /api/v1/export sendiri (bukan /api/export);
// flag mati = handler legacy bersama utuh.
export async function GET(request: Request) {
  if (goFlag("export-reports"))
    return proxyGo(request, "export-reports", "/api/v1/export");
  return legacyGET(request);
}

export async function POST(request: Request) {
  if (goFlag("export-reports"))
    return proxyGo(request, "export-reports", "/api/v1/export");
  return legacyPOST(request);
}
