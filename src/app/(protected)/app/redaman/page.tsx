import type { Metadata } from "next";
import { Gauge } from "lucide-react";
import { RedamanBoard } from "@/components/dashboard/redaman-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Riwayat Redaman" };

// Riwayat Redaman FTTH tahap 1 (contoh ACC pengguna 28 Des 2026).
// Halaman ini hanya tampilan: collector, rollup, dan API semuanya
// backend Go (GET /api/v1/optical/history), tanpa route handler
// Next baru.
export default async function RedamanPage() {
  await requireSession();
  return (
    <div className="noc-page gap-2 overflow-hidden">
      <div className="shrink-0 border-b pb-1.5">
        <h1 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight uppercase">
          <Gauge className="size-4 text-warning" strokeWidth={1.75} aria-hidden="true" />
          Riwayat Redaman
        </h1>
        <p className="text-xs text-muted-foreground">
          Rx/Tx tiap pelanggan, tren memburuk terlihat sebelum putus
        </p>
      </div>
      <RedamanBoard />
    </div>
  );
}
