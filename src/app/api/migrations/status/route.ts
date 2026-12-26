import { goFlag, proxyGo } from "@/lib/go-proxy";
import { withApiSession } from "@/lib/api";
import { getSchemaMigrationStatus } from "@/services/schema-migration-runner.service";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("migrations-status"))
    return proxyGo(request, "migrations-status", "/api/migrations/status");
  return withApiSession(request, async () => {
    const status = await getSchemaMigrationStatus();
    return Response.json({ data: status });
  });
}
