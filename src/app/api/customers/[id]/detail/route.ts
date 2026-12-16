import { NextResponse } from "next/server";
import { withApiSession } from "@/lib/api";
import { customerDetailQuerySchema } from "@/validators/customer-location";
import { getCustomerMapDetail } from "@/services/customer-location.service";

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
      `/api/customers/${encodeGoTextPathSegment((await params).id)}/detail`,
    );
  return withApiSession(request, async () => {
    try {
      const { id } = await params;
      if (!id || id.trim().length === 0) {
        return NextResponse.json(
          { ok: false, error: "ID pelanggan wajib disertakan." },
          { status: 400 },
        );
      }

      const url = new URL(request.url);
      const rawParams = {
        forceMock:
          url.searchParams.get("forceMock") ??
          (url.searchParams.get("mode") === "mock" ? "true" : undefined),
      };

      const parsed = customerDetailQuerySchema.safeParse(rawParams);
      const data = await getCustomerMapDetail(id.trim(), {
        forceMock: parsed.success ? parsed.data.forceMock : false,
      });

      if (!data) {
        return NextResponse.json(
          {
            ok: false,
            error: `Pelanggan dengan identifikasi '${id}' tidak ditemukan di sistem.`,
          },
          { status: 404 },
        );
      }

      return NextResponse.json({
        ok: true,
        success: true,
        data,
        dataSource: data.dataSource,
      });
    } catch (err) {
      console.error("[GET CUSTOMER DETAIL ERROR]", err);
      const msg = err instanceof Error ? err.message : String(err);
      return NextResponse.json({ ok: false, error: msg }, { status: 500 });
    }
  });
}
