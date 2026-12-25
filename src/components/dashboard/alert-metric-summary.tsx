"use client";

import { useMemo } from "react";
import { CheckCircle2, Flame, History, TriangleAlert } from "lucide-react";
import { computeAlertKpi } from "@/lib/dashboard/alert-board-mock";
import { formatInteger } from "@/lib/dashboard/format";
import { useNowMinute } from "@/lib/dashboard/use-now";

interface Props {
  active: readonly { severity?: string }[] | null;
  resolved: readonly { endedAt?: number }[] | null;
}

// Ringkasan alert sebagai strip kecil satu baris (bukan 4 kartu besar):
// ikon + label + angka; keterangan panjang hanya di title/layar lebar.
// Angka dihitung dari dua daftar di store; yang belum tiba dihitung kosong.
export function AlertMetricSummary({ active, resolved }: Props) {
  const now = useNowMinute();
  const kpi = useMemo(
    () => computeAlertKpi(active ?? [], resolved ?? [], now),
    [active, resolved, now],
  );
  const items = [
    {
      label: "Alert Kritis Aktif",
      value: kpi.criticalCount,
      hint: `dari ${formatInteger(kpi.totalActive)} alert aktif`,
      Icon: Flame,
      tone: "text-destructive",
    },
    {
      label: "Peringatan Berjalan",
      value: kpi.warningCount,
      hint: "Alert tingkat peringatan yang masih aktif",
      Icon: TriangleAlert,
      tone: "text-warning",
    },
    {
      label: "Selesai 24 Jam Terakhir",
      value: kpi.resolvedPast24h,
      hint: "Alert yang berhenti dalam 24 jam",
      Icon: CheckCircle2,
      tone: "text-success",
    },
    {
      label: "Total Riwayat 7 Hari",
      value: kpi.resolvedPast7d,
      hint: "Alert selesai dalam 7 hari",
      Icon: History,
      tone: "text-muted-foreground",
    },
  ];
  return (
    <section
      aria-label="Ringkasan alert"
      className="grid shrink-0 grid-cols-4 gap-px overflow-hidden rounded border bg-border"
    >
      {items.map(({ label, value, hint, Icon, tone }) => (
        <div
          key={label}
          title={hint}
          className="flex min-w-0 items-center gap-1 bg-card px-2 py-1.5 sm:gap-1.5 sm:px-2.5"
        >
          <Icon className={`size-3.5 shrink-0 ${tone}`} strokeWidth={1.75} aria-hidden="true" />
          <span className="min-w-0 text-[10px] leading-tight text-muted-foreground sm:text-[11px]">
            {label}
            <span className="hidden xl:inline"> · {hint}</span>
          </span>
          <span className="ml-auto font-mono text-sm leading-none font-bold tabular-nums sm:text-base">
            {formatInteger(value)}
          </span>
        </div>
      ))}
    </section>
  );
}
