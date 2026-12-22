import { NextResponse } from "next/server";
import { ApiError, readJson, withApiPermission } from "@/lib/api";
import { DeviceConnectionError } from "@/lib/device-connection";
import { HsgqClient } from "@/lib/olt/hsgq-client";
import { HSGQ_TELNET_DRIVER, testHsgqTelnetLogin } from "@/lib/olt/hsgq-telnet";
import { redactSecrets } from "@/services/device-connection-tester";
import { recordClientTestResult } from "@/services/device-test-results.service";
import { testOltSchema } from "@/validators/devices";

import { goFlag, proxyGo } from "@/lib/go-proxy";

export const runtime = "nodejs";

// Server menghubungi host pemanggil: izin diperiksa sebelum body dibaca.
export function POST(request: Request) {
  // Batch 17: flag menyala = Go Jalur A; gagal = 502
  // eksplisit tanpa fallback legacy (aksi tak ter-retry).
  if (goFlag("olt-probe-adhoc")) {
    return proxyGo(request, "olt-probe-adhoc", "/api/olts/test");
  }
  return withApiPermission(request, { router: ["manage"] }, async (session) => {
    const parsed = testOltSchema.safeParse(await readJson(request));
    if (!parsed.success) {
      throw new ApiError(
        422,
        "VALIDATION_ERROR",
        "Periksa kembali data yang dikirim.",
      );
    }

    // OLT yang hanya punya CLI telnet: uji login CLI, bukan HTTP.
    if (parsed.data.driver === HSGQ_TELNET_DRIVER) {
      const t = await testHsgqTelnetLogin({
        host: parsed.data.host,
        username: parsed.data.username,
        password: parsed.data.password,
      });
      const redacted = {
        ok: t.ok,
        message: redactSecrets(t.message, {
          username: parsed.data.username,
          password: parsed.data.password,
        }),
        code: t.code,
        latencyMs: t.latencyMs,
        endpointTested: `TELNET ${parsed.data.host}`,
      };
      await recordClientTestResult({
        type: "olt",
        mode: "real",
        raw: redacted,
        host: parsed.data.host,
        port: parsed.data.port,
        username: parsed.data.username,
        password: parsed.data.password,
        testedBy: session.user.name || session.user.email,
      });
      return NextResponse.json({
        success: true,
        data: {
          ...redacted,
          status: t.ok ? "connected" : "error",
          timestamp: Math.floor(Date.now() / 1000),
        },
        result: redacted,
      });
    }

    let client: HsgqClient;
    try {
      client = new HsgqClient(parsed.data);
    } catch (err) {
      // Host gagal sanitasi anti-SSRF (path, kredensial, skema, dst).
      if (err instanceof DeviceConnectionError && err.code === "INVALID_HOST") {
        throw new ApiError(422, "INVALID_HOST", err.message);
      }
      throw err;
    }

    // Kegagalan koneksi bukan galat permintaan: HTTP 200 dengan ok=false.
    const raw = await client.testConnection();
    const result = {
      ...raw,
      message: redactSecrets(raw.message, {
        username: parsed.data.username,
        password: parsed.data.password,
      }),
    };

    // Riwayat uji disimpan walau gagal; password sudah disaring (recordClientTestResult).
    await recordClientTestResult({
      type: "olt",
      mode: parsed.data.mode,
      raw: result,
      host: parsed.data.host,
      port: parsed.data.port,
      username: parsed.data.username,
      password: parsed.data.password,
      testedBy: session.user.name || session.user.email,
    });

    return NextResponse.json({
      success: true,
      data: {
        ok: result.ok,
        status: result.status ?? (result.ok ? "connected" : "error"),
        code: result.code ?? (result.ok ? "OK" : "HTTP_ERROR"),
        statusCode: result.statusCode,
        message: result.message,
        latencyMs: result.latencyMs,
        endpointTested:
          result.endpointTested ??
          `GET http://${parsed.data.host}:${parsed.data.port}/api/v1/system`,
        timestamp: result.timestamp ?? Math.floor(Date.now() / 1000),
        model: result.data?.model ?? "HSGQ-XPON-8",
        firmware: result.data?.firmware ?? "V2.1.5",
        uptime: result.data?.uptime,
        ponPortCount: result.data?.ponPortCount ?? 8,
      },
      result,
    });
  });
}
