import type { Metadata } from "next";
import { HeartPulse } from "lucide-react";
import { SlaBoard } from "@/components/dashboard/sla-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "SLA & Riwayat Gangguan" };

// SLA & Riwayat Gangguan FTTH tahap 2 (contoh ACC pengguna 28 Des
// 2026). Halaman ini hanya tampilan: agregat uptime/flap/MTTR dan
// API semuanya backend Go (GET /api/v1/sla), tanpa route handler
// Next baru.
export default async function SlaPage() {
  await requireSession();
  return (
    <div className="noc-page gap-2 overflow-hidden">
      <div className="shrink-0 border-b pb-1.5">
        <h1 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight uppercase">
          <HeartPulse className="size-4 text-success" strokeWidth={1.75} aria-hidden="true" />
          SLA &amp; Riwayat Gangguan
        </h1>
        <p className="text-xs text-muted-foreground">
          Uptime, putus-nyambung, dan lama perbaikan per pelanggan/PON
        </p>
      </div>
      <SlaBoard />
    </div>
  );
}
