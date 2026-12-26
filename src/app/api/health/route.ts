import { goFlag, proxyGo } from "@/lib/go-proxy";

// Liveness check untuk container Next.js. Sengaja tanpa auth dan tanpa akses
// database: hanya membuktikan proses web hidup. Tidak membocorkan data apa pun.
export const dynamic = "force-dynamic";

export function GET(request: Request) {
  // Batch 38: sisipan proxy per-method; flag mati = legacy utuh
  // di bawah, flag menyala = readiness gabungan Next+Go (Q1).
  if (goFlag("health")) return proxyGo(request, "health", "/api/health");
  return Response.json(
    { status: "ok", timestamp: new Date().toISOString() },
    { headers: { "Cache-Control": "no-store" } },
  );
}
