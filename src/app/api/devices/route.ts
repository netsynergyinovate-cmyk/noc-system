import { withApiSession } from "@/lib/api";
import { listDevices } from "@/services/devices.service";
import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

export function GET(request: Request) {
  if (goFlag("devices")) return proxyGo(request, "devices", "/api/devices");
  return withApiSession(request, async () =>
    Response.json({ data: await listDevices() }),
  );
}
