"use client";

import { WifiOff } from "lucide-react";
import { useAlertStore } from "@/lib/dashboard/alert-store";
import { useDashboardStore } from "@/lib/dashboard/store";
import { useNowMinute } from "@/lib/dashboard/use-now";
import { ActiveAlertList } from "./active-alert-list";
import { AlertAutoRefreshControl } from "./alert-auto-refresh-control";
import { AlertMetricSummary } from "./alert-metric-summary";
import { ResolvedAlertList } from "./resolved-alert-list";

// Halaman Alert: daftar aktif dan riwayat selesai dibaca dari satu store yang
// diisi hub (lihat alert-sync.ts), bukan ditarik sendiri. Keduanya berubah dalam
// satu pembaruan store, jadi alert yang baru selesai berpindah dari satu daftar
// ke yang lain sekaligus, bukan hilang dulu atau tampil di keduanya. Berpindah
// halaman tidak memuat ulang apa pun: store sudah terisi.
// `operator` adalah nama petugas yang masuk, untuk "tandai ditangani".
export function AlertBoard({ operator }: { operator: string }) {
  const active = useAlertStore((state) => state.active);
  const resolved = useAlertStore((state) => state.resolved);
  const connection = useDashboardStore((state) => state.connection);
  // Hanya untuk menentukan "hari ini atau bukan" pada jam yang ditulis; berubah
  // sekali semenit.
  const now = useNowMinute();
  const disconnected = connection === "disconnected";

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-2 overflow-hidden">
      {disconnected && (
        <div
          role="alert"
          className="flex shrink-0 items-center gap-1.5 rounded border border-destructive/40 bg-destructive/10 px-2.5 py-1.5 text-xs text-destructive"
        >
          <WifiOff className="size-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
          Koneksi data terputus.
          {active
            ? " Yang tampil adalah alert terakhir yang diterima."
            : " Alert belum bisa dimuat."}
        </div>
      )}
      <AlertAutoRefreshControl />
      {(active !== null || !disconnected) && (
        <>
          <AlertMetricSummary active={active} resolved={resolved} />
          {/* Ukuran sesuai coretan pengguna pada screenshot (25 Des 2026):
              kiri "Alert" 55% lebar, kanan Riwayat 45% (koreksi
              pengguna 25 Des 2026 13.31 WIB: riwayat live masih sempit,
              teks patah per suku kata, jadi riwayat diperbesar lagi).
              HP tinggi alert 55% vs riwayat 45%, scroll di dalam
              masing-masing panel. */}
          <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-[minmax(0,55fr)_minmax(0,45fr)] gap-2 lg:grid-cols-[minmax(0,55fr)_minmax(0,45fr)] lg:grid-rows-1">
            <div className="flex min-h-0 min-w-0 flex-col">
              <ActiveAlertList alerts={active} now={now} operator={operator} />
            </div>
            <div className="flex min-h-0 min-w-0 flex-col">
              <ResolvedAlertList alerts={resolved} now={now} />
            </div>
          </div>
        </>
      )}
    </div>
  );
}
