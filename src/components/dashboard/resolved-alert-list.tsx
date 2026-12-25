"use client";

import { useMemo, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Clock,
  FileText,
  History,
  ListOrdered,
  MapPin,
  MousePointerClick,
  SearchX,
  TriangleAlert,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { describeAnomaly } from "@/lib/dashboard/anomalies";
import {
  ALERT_HISTORY_PAGE_SIZE,
  ALERT_HISTORY_SECONDS,
  type ResolvedAlert,
} from "@/lib/dashboard/alerts";
import {
  formatElapsed,
  formatInteger,
  isoDuration,
} from "@/lib/dashboard/format";
import { alertKindLabel } from "@/lib/dashboard/incidents";
import { paginate } from "@/lib/dashboard/paging";
import {
  defaultResolvedFilters,
  filterResolvedAlerts,
  hasActiveResolvedFilters,
  resolvedFacetCounts,
  type ResolvedFilters,
  type SubjectDirectory,
} from "@/lib/dashboard/resolved-filter";
import { useDashboardStore } from "@/lib/dashboard/store";
import { AlertPlace } from "./alert-place";
import { AlertInfo } from "./alert-info";
import { alertPanelClass } from "./active-alert-list";
import { AlertEndTime, AlertTime } from "./alert-time";
import { AnomalySubject, useSubjectLookup } from "./anomaly-subject";
import { HighlightOnMap } from "./highlight-on-map";
import { AlertTrafficEvidence } from "./alert-traffic-evidence";
import { ResolvedFilterBar } from "./resolved-filters";
import {
  ALERT_CATEGORY_MAP,
  classifyAlertCategory,
} from "@/lib/dashboard/alert-categories";
import { incidentSeverityLabels } from "@/lib/dashboard/incidents";
import { AlertKindIcon } from "./alert-kind-icon";

const days = ALERT_HISTORY_SECONDS / 86_400;

// Panel riwayat kanan 45% (koreksi pengguna 25 Des 2026 13.31 WIB): bentuknya
// TABEL 5 kolom seperti gambar tanda — MULAI-SELESAI | ALERT | SUBJEK-LOKASI |
// KETERANGAN | AKSI, kepala kolom berikon minimalis, kolom ALERT paling lebar
// dengan ikon minimalis per jenis. Grid kanan DIRINGANKAN (pengguna: "masih
// berat yg grid kanannya"): font 11px, padding rapat, garis pemisah sangat
// tipis, kategori/tingkat teks kecil berwarna token tanpa kotak badge,
// waktu mulai-selesai satu baris ringkas, aksi ikon minimalis saja, teks
// sekunder redup — hanya nama alert + tingkat yang menonjol, panel Alert
// kiri tetap yang utama. Di HP tabel yang sama ditumpuk per baris.
// Lebar kolom (13.31 WIB, teks live patah per suku kata di panel sempit):
// Waktu 16% | Alert 30% (paling lebar, "Router tidak terjangkau" utuh
// per kata) | Subjek-Lokasi 22% ("BELAKANG PASAR SABTU" per kata) |
// Keterangan 22% | Aksi 10% (hanya ikon peta/trafik, tanpa teks).
// Patahan kata normal: overflow-wrap break-word hanya mematah kata yang
// sendirian lebih lebar dari kolomnya, word-break normal, tanpa hyphen.
const resolvedHeadClass =
  "hidden px-1 py-0.5 text-left align-bottom font-mono text-[9px] leading-[1.15] font-medium tracking-normal whitespace-normal text-muted-foreground/70 uppercase [overflow-wrap:normal] [word-break:normal] hyphens-none lg:table-cell";
const resolvedCellClass =
  "col-start-1 block px-0 py-0 align-top [overflow-wrap:break-word] [word-break:normal] hyphens-none lg:table-cell lg:px-1.5 lg:py-1";

// Warna teks kategori/tingkat tanpa kotak badge (token aplikasi saja).
const categoryTextClass = {
  core: "text-destructive/80",
  optical: "text-warning",
  customer: "text-primary",
  other: "text-muted-foreground",
} as const;
const severityTextClass = {
  critical: "font-medium text-destructive",
  warning: "text-warning",
  info: "text-muted-foreground",
} as const;

function ResolvedAlertTable({
  alerts,
  now,
}: {
  alerts: ResolvedAlert[];
  now: number;
}) {
  const lookup = useSubjectLookup();
  const heads = [
    { label: "Mulai–Selesai", Icon: Clock },
    { label: "Alert", Icon: TriangleAlert },
    { label: "Subjek–Lokasi", Icon: MapPin },
    { label: "Keterangan", Icon: FileText },
    { label: "Aksi", Icon: MousePointerClick },
  ];
  return (
    <div
      // relative: teks sr-only di dalam baris bersifat absolute; tanpa
      // penampung berposisi ia lolos dari overflow dan melebarkan halaman.
      className="relative min-h-0 flex-1 overflow-y-auto rounded border border-border/50"
      tabIndex={0}
      role="region"
      aria-label="Riwayat alert selesai"
    >
      <table className="block w-full border-collapse text-[11px] leading-tight text-muted-foreground lg:table lg:table-fixed">
        <colgroup className="hidden lg:table-column-group">
          <col className="w-[16%]" />
          <col className="w-[30%]" />
          <col className="w-[22%]" />
          <col className="w-[22%]" />
          <col className="w-[10%]" />
        </colgroup>
        <thead className="sticky top-0 z-10 hidden bg-card shadow-[0_1px_0_color-mix(in_oklab,var(--border)_45%,transparent)] lg:table-header-group">
          <tr>
            {heads.map(({ label, Icon }) => (
              <th key={label} scope="col" className={resolvedHeadClass}>
                <Icon
                  className="mr-0.5 inline size-3 align-[-2px]"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="block lg:table-row-group">
          {alerts.map((alert) => {
            const lasted = alert.endedAt - alert.startedAt;
            return (
              <tr
                key={alert.id}
                data-testid="resolved-alert-row"
                data-alert-id={alert.id}
                data-severity={alert.severity}
                data-category={classifyAlertCategory(alert)}
                data-handled={alert.handledBy !== null}
                className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-2 border-b border-border/35 px-2 py-1 last:border-b-0 lg:table-row lg:px-0 lg:py-0"
              >
                <td className={resolvedCellClass}>
                  <span className="flex flex-wrap items-baseline gap-x-1 text-[11px]">
                    <AlertTime alert={alert} now={now} compact />
                    <span aria-hidden="true" className="text-muted-foreground/60">
                      →
                    </span>
                    <AlertEndTime alert={alert} now={now} compact />
                    <span className="text-[10px] text-muted-foreground/80">
                      ·{" "}
                      <time
                        dateTime={isoDuration(lasted)}
                        data-testid="resolved-lasted"
                        className="tabular-nums"
                      >
                        {formatElapsed(lasted)}
                      </time>
                    </span>
                  </span>
                </td>
                <td className={resolvedCellClass}>
                  <div className="flex items-start gap-1">
                    <AlertKindIcon
                      alert={alert}
                      className="size-4 border-transparent bg-transparent"
                    />
                    <span className="min-w-0 flex-1 text-[11px] font-medium text-foreground/90 [overflow-wrap:break-word] [word-break:normal] hyphens-none">
                      {alertKindLabel(alert)}
                    </span>
                  </div>
                  <div className="mt-0.5 pl-5 text-[9.5px] whitespace-nowrap">
                    <span
                      className={
                        categoryTextClass[classifyAlertCategory(alert)]
                      }
                    >
                      {
                        ALERT_CATEGORY_MAP[classifyAlertCategory(alert)]
                          .shortLabel
                      }
                    </span>
                    <span aria-hidden="true" className="text-muted-foreground/50">
                      {" · "}
                    </span>
                    <span className={severityTextClass[alert.severity]}>
                      {incidentSeverityLabels[alert.severity]}
                    </span>
                  </div>
                </td>
                <td className={resolvedCellClass}>
                  <AnomalySubject anomaly={alert} lookup={lookup} compact />
                  <AlertPlace location={alert.location} compact />
                </td>
                <td
                  className={`${resolvedCellClass} text-[10.5px] leading-snug text-muted-foreground/85`}
                >
                  {describeAnomaly(alert)}
                </td>
                <td
                  className={`${resolvedCellClass} col-start-2 row-span-2 row-start-1 lg:col-auto lg:row-auto`}
                >
                  <div className="flex flex-nowrap gap-0.5 lg:flex-row lg:items-center">
                    <HighlightOnMap alert={alert} compact />
                    <AlertTrafficEvidence alert={alert} compact />
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

// Tombol halaman memakai aria-disabled, bukan disabled: tombol yang menjadi
// nonaktif sesudah ditekan membuang fokus papan ketik.
function PageButton({
  direction,
  enabled,
  onPress,
}: {
  direction: "previous" | "next";
  enabled: boolean;
  onPress: () => void;
}) {
  const Icon = direction === "previous" ? ChevronLeft : ChevronRight;
  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      aria-disabled={!enabled}
      className="aria-disabled:pointer-events-none aria-disabled:opacity-50"
      onClick={() => {
        if (enabled) onPress();
      }}
    >
      {direction === "previous" && (
        <Icon className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
      )}
      {direction === "previous" ? "Sebelumnya" : "Berikutnya"}
      {direction === "next" && (
        <Icon className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
      )}
    </Button>
  );
}

// Daftar kosong yang sama setiap render, supaya memo tidak dihitung ulang.
const noAlerts: ResolvedAlert[] = [];

// Daftar kedua di halaman Alert: yang sudah selesai, paling akhir selesai di
// atas, dengan pencarian dan saringan. Datanya dibaca dari store yang sama dengan
// daftar aktif (AlertBoard); `alerts` null berarti belum termuat. `now` (awal
// menit sekarang) menentukan "selesai dalam 1 jam" dan seterusnya.
export function ResolvedAlertList({
  alerts,
  now,
}: {
  alerts: ResolvedAlert[] | null;
  now: number;
}) {
  const lookup = useSubjectLookup();
  const routers = useDashboardStore((state) => state.routers);
  const directory = useMemo<SubjectDirectory>(
    () => ({
      routerName: (routerId) => lookup.routerNames.get(routerId),
      customer: (customerId) => lookup.customerById.get(customerId),
    }),
    [lookup],
  );
  // Saringan dan halaman yang dipilih adalah satu keadaan: mengubah saringan
  // selalu kembali ke halaman pertama, bukan ke halaman yang mungkin tak ada lagi.
  const [view, setView] = useState({
    filters: defaultResolvedFilters,
    page: 1,
  });
  const all = alerts ?? noAlerts;
  const visible = useMemo(
    () => filterResolvedAlerts(all, view.filters, now, directory),
    [all, view.filters, now, directory],
  );
  const counts = useMemo(
    () =>
      resolvedFacetCounts(
        all,
        view.filters,
        now,
        directory,
        routers.map((router) => router.id),
      ),
    [all, view.filters, now, directory, routers],
  );
  const filtered = hasActiveResolvedFilters(view.filters);
  const shown = paginate(visible, view.page, ALERT_HISTORY_PAGE_SIZE);
  const setFilters = (filters: ResolvedFilters) =>
    setView({ filters, page: 1 });
  const setPage = (page: number) =>
    setView((current) => ({ ...current, page }));
  const resetFilters = () => setFilters(defaultResolvedFilters);

  return (
    <Card
      className={alertPanelClass}
      data-testid="resolved-alerts"
      data-total={alerts?.length}
      data-visible={alerts ? visible.length : undefined}
    >
      <CardHeader className="flex flex-row flex-wrap items-center gap-x-2 gap-y-1">
        <CardTitle className="inline-flex items-center gap-1.5">
          <History className="size-3.5 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
          Riwayat alert selesai
        </CardTitle>
        <CardDescription role="status" className="max-sm:hidden">
          {alerts
            ? filtered
              ? `Menampilkan ${formatInteger(visible.length)} dari ${formatInteger(alerts.length)} alert selesai dalam ${days} hari terakhir`
              : `${formatInteger(alerts.length)} alert selesai dalam ${days} hari terakhir`
            : "Memuat riwayat…"}
        </CardDescription>
        <div className="ml-auto">
          <AlertInfo label="Penjelasan riwayat alert selesai">
            Alert yang sudah tidak berjalan lagi. Waktu mulai dan waktu selesai
            sama-sama ditulis sampai detik, masing-masing dengan penanda sumber
            waktunya seperti di daftar aktif (sumber keduanya bisa berbeda). Di
            bawah waktu selesai tertulis <strong>lamanya</strong>, dihitung dari
            waktu mulai sampai selesai. <strong>ditangani oleh N</strong>: alert
            ditutup petugas dengan &quot;Tandai ditangani&quot;; waktu
            selesainya adalah saat petugas mengonfirmasi, bukan saat jaringan
            terbukti pulih.
          </AlertInfo>
        </div>
      </CardHeader>
      <CardContent className="flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden">
        {alerts === null ? (
          <div
            role="status"
            aria-label="Memuat riwayat alert"
            className="min-h-0 flex-1 animate-pulse rounded bg-muted motion-reduce:animate-none"
          />
        ) : alerts.length === 0 ? (
          <div className="rounded border px-3 py-4 text-center text-xs text-muted-foreground">
            <History className="mx-auto mb-2 size-6" aria-hidden="true" />
            Belum ada alert yang selesai dalam {days} hari terakhir.
          </div>
        ) : (
          <>
            <ResolvedFilterBar
              filters={view.filters}
              counts={counts}
              routers={routers}
              onChange={setFilters}
            />
            {visible.length === 0 ? (
              <div
                data-testid="resolved-no-match"
                className="rounded border px-3 py-4 text-center text-xs text-muted-foreground"
              >
                <SearchX className="mx-auto mb-2 size-6" aria-hidden="true" />
                <p>Tidak ada alert selesai yang cocok dengan filter.</p>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="mt-3"
                  onClick={resetFilters}
                >
                  Tampilkan semua alert selesai
                </Button>
              </div>
            ) : (
              <>
                <ResolvedAlertTable alerts={shown.items} now={now} />
                <nav
                  aria-label="Halaman riwayat alert"
                  className="flex shrink-0 flex-wrap items-center justify-between gap-2"
                >
                  <p
                    role="status"
                    data-testid="resolved-page-status"
                    className="inline-flex items-center gap-1 text-[10.5px] text-muted-foreground/80"
                  >
                    <ListOrdered className="size-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
                    {`Halaman ${formatInteger(shown.page)} dari ${formatInteger(shown.pageCount)}, alert ${formatInteger(shown.from)}–${formatInteger(shown.to)} dari ${formatInteger(shown.total)}`}
                  </p>
                  <div className="flex gap-1.5">
                    <PageButton
                      direction="previous"
                      enabled={shown.page > 1}
                      onPress={() => setPage(shown.page - 1)}
                    />
                    <PageButton
                      direction="next"
                      enabled={shown.page < shown.pageCount}
                      onPress={() => setPage(shown.page + 1)}
                    />
                  </div>
                </nav>
              </>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
