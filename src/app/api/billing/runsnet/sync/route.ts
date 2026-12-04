import { withApiSession } from "@/lib/api";
import type { RunsnetSyncStreamLine } from "@/lib/dashboard/runsnet-sync-steps";
import { runRunsnetSync } from "@/services/runsnet-billing.service";

export const runtime = "nodejs";

// Sinkron manual. Jawaban berupa stream NDJSON: satu baris per tahap nyata (mulai/selesai/gagal), lalu satu baris
// "done" atau "error". Stream juga menjaga koneksi tetap hidup selama sinkron panjang.
export function POST(request: Request) {
  return withApiSession(request, async () => {
    const enc = new TextEncoder();
    const stream = new ReadableStream<Uint8Array>({
      async start(controller) {
        const send = (line: RunsnetSyncStreamLine) => {
          try {
            controller.enqueue(enc.encode(`${JSON.stringify(line)}\n`));
          } catch {
            // Klien sudah menutup halaman: sinkron tetap diteruskan sampai selesai dan tercatat di riwayat.
          }
        };
        try {
          const summary = await runRunsnetSync((e) => send({ type: "step", ...e }));
          send({
            type: "done",
            message: `Berhasil menyinkronkan ${summary.customersCount} pelanggan, ${summary.invoicesCount} invoice, dan ${summary.paymentsCount} riwayat pembayaran dari RunsNet ke database. IP/MAC terbaca ${summary.sessionRead} dari ${summary.sessionTotal} pelanggan.`,
          });
        } catch (err) {
          console.error("[RUNSNET SYNC ERROR]", err);
          send({ type: "error", error: err instanceof Error ? err.message : String(err) });
        } finally {
          try {
            controller.close();
          } catch {
            // Sudah ditutup oleh klien.
          }
        }
      },
    });
    return new Response(stream, {
      headers: {
        "Content-Type": "application/x-ndjson; charset=utf-8",
        "Cache-Control": "no-store",
        "X-Accel-Buffering": "no",
      },
    });
  });
}
