import { NextResponse } from "next/server";
import { env } from "@/lib/env";

export const runtime = "nodejs";

// Proxy tipis ingest dashboard: VPS (Hermes/gateway WA/Telegram)
// -> WireGuard -> app ini -> backend Go (loopback/internal).
// Auth token DASHBOARD_INGEST_TOKEN diperiksa backend Go; di sini
// hanya diteruskan, tidak dicatat. Tanpa token env: 503.
export async function POST(request: Request) {
  const token = request.headers.get("x-ingest-token");
  if (!token || !env.BACKEND_INTERNAL_URL) {
    return NextResponse.json(
      { error: "ingest_not_configured" },
      { status: 503 },
    );
  }
  const body = await request.text();
  if (body.length > 256 * 1024) {
    return NextResponse.json({ error: "too_large" }, { status: 413 });
  }
  try {
    const res = await fetch(
      `${env.BACKEND_INTERNAL_URL}/api/v1/dashboard/ingest`,
      {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Ingest-Token": token,
        },
        body,
        signal: AbortSignal.timeout(10_000),
      },
    );
    const text = await res.text();
    return new NextResponse(text, {
      status: res.status,
      headers: { "Content-Type": "application/json" },
    });
  } catch {
    return NextResponse.json({ error: "backend_unreachable" }, { status: 502 });
  }
}
