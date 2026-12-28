import type { Metadata } from "next";
import { Thermometer } from "lucide-react";
import { OpticalHealthBoard } from "@/components/dashboard/optical-health-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Kesehatan Optik" };

// Kesehatan Optik OLT (ACC Revisi B pengguna 28 Des 2026). Halaman
// ini hanya tampilan: collector optical-diag, snapshot, rollup, dan
// API semuanya backend Go (GET /api/v1/optical/health), tanpa route
// handler Next baru. Data yang sama tampil di detail pelanggan.
export default async function OptikPage() {
  await requireSession();
  return (
    <div className="noc-page gap-2 overflow-hidden">
      <div className="shrink-0 border-b pb-1.5">
        <h1 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight uppercase">
          <Thermometer className="size-4 text-warning" strokeWidth={1.75} aria-hidden="true" />
          Kesehatan Optik OLT
        </h1>
        <p className="text-xs text-muted-foreground">
          Suhu, tegangan, arus laser ONU per pelanggan, terburuk di atas · klik baris = pop-up rincian
        </p>
      </div>
      <OpticalHealthBoard />
    </div>
  );
}
