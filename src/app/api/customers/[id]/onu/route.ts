import { withApiSession } from "@/lib/api";
import { getCustomerOnu } from "@/services/devices.service";
import { oltIdSchema } from "@/validators/devices";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
export const runtime = "nodejs";
type Context = { params: Promise<{ id: string }> };

export async function GET(request: Request, context: Context) {
  if (goFlag("customers-read"))
    return proxyGo(
      request,
      "customers-read",
      `/api/customers/${encodeGoTextPathSegment((await context.params).id)}/onu`,
    );
  return withApiSession(request, async () => {
    const customerId = oltIdSchema.parse((await context.params).id);
    const data = await getCustomerOnu(customerId);
    return Response.json({ data });
  });
}
