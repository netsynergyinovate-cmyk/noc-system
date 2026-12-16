import { withApiPermission } from "@/lib/api";
import { db } from "@/db";
import { cpeTasks } from "@/db/schema";
import { eq, desc } from "drizzle-orm";

import { goFlag, proxyGo } from "@/lib/go-proxy";
import { encodeGoTextPathSegment } from "@/lib/go-proxy-core";
export const runtime = "nodejs";

export async function GET(
  request: Request,
  { params }: { params: Promise<{ id: string }> },
) {
  if (goFlag("customers-read"))
    return proxyGo(
      request,
      "customers-read",
      `/api/customers/${encodeGoTextPathSegment((await params).id)}/cpe/tasks`,
    );
  return withApiPermission(request, { cpe: ["manage"] }, async () => {
    const { id } = await params;

    const tasks = await db
      .select({
        id: cpeTasks.id,
        action: cpeTasks.action,
        status: cpeTasks.status,
        createdAt: cpeTasks.createdAt,
        updatedAt: cpeTasks.updatedAt,
      })
      .from(cpeTasks)
      .where(eq(cpeTasks.customerId, id))
      .orderBy(desc(cpeTasks.createdAt))
      .limit(10);

    return Response.json({ data: tasks });
  });
}
