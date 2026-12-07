// Pemicu pembayaran otomatis dari NOC Billing ke Aplikasi Kasir setelah bukti transfer
// pelanggan lolos verifikasi. Murni & dapat diuji langsung dengan node --test.

export interface KasirPaymentInvoice {
  code: string;
  amount: number;
}

export interface KasirPaymentPayload {
  claimId: string;
  customerCode: string;
  customerName: string;
  nocCustomerId: string;
  phone: string;
  invoices: KasirPaymentInvoice[];
  amount: number;
  bank: string;
  bankRef: string;
  paidAt: string;
}

export interface KasirInvoiceSyncItem {
  invoiceCode: string;
  transactionId?: string | null;
  created?: boolean;
  runsnetStatus: string;
  runsnetRef?: string | null;
  message?: string | null;
}

export interface KasirPaymentTriggerResult {
  configured: boolean;
  ok: boolean;
  allPaid: boolean;
  results: KasirInvoiceSyncItem[];
  message: string;
}

export interface KasirTriggerConfig {
  url?: string;
  secret?: string;
  timeoutMs?: number;
}

const trimSlash = (u: string) => u.trim().replace(/\/+$/, "");

export function readKasirConfig(env: Record<string, string | undefined> = process.env): KasirTriggerConfig {
  return {
    url: (env.KASIR_API_URL || "").trim(),
    secret: (env.KASIR_WEBHOOK_SECRET || env.NOC_PAYMENT_SECRET || "").trim(),
  };
}

/**
 * Mengirim pembayaran terverifikasi ke endpoint Kasir (`POST /api/whatsapp`, action `noc-verified-payment`)
 * agar Kasir mencatat transaksi LUNAS dan langsung melunasi invoice di billing RunsNet (membuka isolir).
 */
export async function triggerKasirPayment(
  payload: KasirPaymentPayload,
  config: KasirTriggerConfig = readKasirConfig(),
  fetchImpl: typeof fetch = fetch,
): Promise<KasirPaymentTriggerResult> {
  const baseUrl = trimSlash(config.url || "");
  const secret = (config.secret || "").trim();
  if (!baseUrl || !secret) {
    return {
      configured: false,
      ok: false,
      allPaid: false,
      results: [],
      message: "KASIR_API_URL / KASIR_WEBHOOK_SECRET belum diatur di NOC",
    };
  }

  const endpoint = baseUrl.endsWith("/api/whatsapp") ? baseUrl : `${baseUrl}/api/whatsapp`;
  const timeoutMs = config.timeoutMs ?? 45_000;

  try {
    const res = await fetchImpl(endpoint, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "x-noc-secret": secret,
      },
      body: JSON.stringify({
        action: "noc-verified-payment",
        claimId: payload.claimId,
        customerCode: payload.customerCode,
        customerName: payload.customerName,
        nocCustomerId: payload.nocCustomerId,
        phone: payload.phone,
        invoices: payload.invoices,
        invoiceCodes: payload.invoices.map((i) => i.code),
        amount: payload.amount,
        bank: payload.bank,
        bankRef: payload.bankRef,
        paidAt: payload.paidAt,
      }),
      signal: typeof AbortSignal !== "undefined" && "timeout" in AbortSignal ? AbortSignal.timeout(timeoutMs) : undefined,
    });

    const raw = await res.text();
    let data: Record<string, unknown> = {};
    try {
      data = raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
    } catch {
      return {
        configured: true,
        ok: false,
        allPaid: false,
        results: [],
        message: `Kasir membalas HTTP ${res.status} non-JSON`,
      };
    }

    if (!res.ok || data.ok === false) {
      const errMsg = typeof data.error === "string" ? data.error : `HTTP ${res.status}`;
      return {
        configured: true,
        ok: false,
        allPaid: false,
        results: [],
        message: `Kasir menolak permintaan (${errMsg})`,
      };
    }

    const results = Array.isArray(data.results) ? (data.results as KasirInvoiceSyncItem[]) : [];
    const allPaid = data.allPaid === true && results.length > 0 && results.every((r) => r.runsnetStatus === "success");
    const firstErr = results.find((r) => r.runsnetStatus !== "success")?.message;

    return {
      configured: true,
      ok: true,
      allPaid,
      results,
      message: allPaid
        ? `Tercatat LUNAS di Kasir & PAID di RunsNet (${results.map((r) => r.runsnetRef || r.invoiceCode).join(", ")})`
        : firstErr || "Tercatat di Kasir, tetapi status RunsNet belum PAID",
    };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    return {
      configured: true,
      ok: false,
      allPaid: false,
      results: [],
      message: `Gagal menghubungi API Kasir: ${msg}`,
    };
  }
}

export function formatKasirSyncNotice(res: KasirPaymentTriggerResult): string {
  if (res.allPaid) return "LUNAS otomatis di Kasir + RunsNet (isolir/billing otomatis diperbarui).";
  if (!res.configured) return "Sinkron otomatis ke Kasir belum aktif (KASIR_API_URL/KASIR_WEBHOOK_SECRET kosong); mohon catat di RunsNet.";
  return `Sinkron otomatis ke Kasir/RunsNet belum selesai (${res.message}); mohon cek di Kasir/RunsNet.`;
}
