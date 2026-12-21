import { GET as legacyGET } from "../../audit/route";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Alias audit: wrapper per file agar proxy Batch 13 memakai
// path konstanta /api/v1/audit sendiri. Flag GO_V1_AUDIT
// menyala = Jalur A guard Go; mati = legacy audit utuh yang
// di dalamnya masih berflag FASE1_GO_AUDIT (dua flag
// bertumpuk, urutan ini disengaja).
export async function GET(request: Request) {
  if (goFlag("v1-audit"))
    return proxyGo(request, "v1-audit", "/api/v1/audit");
  return legacyGET(request);
}
