import { Search } from "lucide-react";
import { Card, CardContent, CardHeader } from "@/components/ui/card";

// Skeleton lazy-loading NetFlow: ukuran mengikuti card asli (filter,
// tab, KPI 4, grafik, tabel) supaya layout tidak melompat saat data
// masuk. Memakai kelas .skeleton-glossy existing (token --muted,
// reduced-motion aman). Dipakai fallback Suspense halaman DAN keadaan
// muat di dalam board, jadi tidak ada layar teks polos "Memuat…".

const RANGE_LABELS = ["1 Jam", "6 Jam", "12 Jam", "1 Hari", "3 Hari", "7 Hari"];
const TAB_LABELS = [
  "Ringkas", "Flow", "Klien", "Situs", "Proto", "Router", "Top",
  "Sesi", "Pakai", "Torch", "Export", "Anomali", "Audit",
];

export function NetflowTableSkeleton({ rows = 6 }: { rows?: number }) {
  return (
    <div
      className="grid h-full min-h-0 overflow-hidden py-1"
      style={{ gridTemplateRows: `repeat(${rows}, minmax(0, 1fr))` }}
      aria-hidden="true"
    >
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex min-h-0 items-center gap-2 border-b border-border/60 last:border-b-0">
          <span className="skeleton-glossy h-3.5 w-[26%] shrink-0 rounded" />
          <span className="skeleton-glossy h-3.5 min-w-0 flex-1 rounded" />
          <span className="skeleton-glossy h-3.5 w-[13%] shrink-0 rounded max-sm:hidden" />
          <span className="skeleton-glossy h-3.5 w-[13%] shrink-0 rounded" />
          <span className="skeleton-glossy h-3.5 w-[13%] shrink-0 rounded" />
        </div>
      ))}
    </div>
  );
}

// Isi tab saat muat: KPI + grafik + tabel, ukuran card asli.
export function NetflowSkeleton() {
  return (
    <div
      data-testid="netflow-skeleton"
      role="status"
      aria-busy="true"
      aria-label="Memuat aliran NetFlow"
      className="flex min-h-0 min-w-0 max-w-full flex-1 flex-col gap-1.5 overflow-hidden"
    >
      <span className="sr-only">Memuat aliran NetFlow…</span>
      <div className="grid shrink-0 grid-cols-2 gap-1.5 lg:grid-cols-4" aria-hidden="true">
        {Array.from({ length: 4 }, (_, i) => (
          <Card key={i} className="gap-0 rounded-lg py-1 shadow-xs">
            <CardHeader className="gap-0 px-2 pb-0">
              <span className="skeleton-glossy block h-3 w-2/3 rounded" />
            </CardHeader>
            <CardContent className="space-y-1 px-2 pt-1">
              <span className="skeleton-glossy block h-4 w-1/2 rounded" />
              <span className="skeleton-glossy block h-2.5 w-full rounded" />
            </CardContent>
          </Card>
        ))}
      </div>
      <Card className="shrink-0 gap-0 rounded-lg py-1.5" aria-hidden="true">
        <CardHeader className="flex flex-row items-center justify-between gap-2 px-2.5 pb-1">
          <span className="skeleton-glossy block h-3.5 w-32 max-w-[45%] rounded" />
          <span className="skeleton-glossy block h-3.5 w-44 max-w-[50%] rounded" />
        </CardHeader>
        <CardContent className="px-2.5">
          <span className="skeleton-glossy block h-28 rounded-md sm:h-32" />
        </CardContent>
      </Card>
      <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-1.5" aria-hidden="true">
        <CardHeader className="shrink-0 px-2.5 pb-1">
          <span className="skeleton-glossy block h-3.5 w-48 max-w-[70%] rounded" />
        </CardHeader>
        <CardContent className="min-h-0 flex-1 overflow-hidden px-2.5">
          <NetflowTableSkeleton rows={8} />
        </CardContent>
      </Card>
    </div>
  );
}

// Fallback halaman utuh sebelum board termuat: bar filter (cari +
// rentang 1j/6j/12j/1h/3h/7h + select) dan bar tab 13 tetap terlihat
// dengan label asli, isi di bawahnya skeleton glossy ukuran card asli.
export function NetflowBoardSkeleton() {
  return (
    <div
      data-testid="netflow-board-skeleton"
      role="status"
      aria-busy="true"
      aria-label="Memuat aliran NetFlow"
      className="flex min-h-0 min-w-0 max-w-full flex-1 flex-col gap-1.5 overflow-hidden"
    >
      <span className="sr-only">Memuat aliran NetFlow…</span>
      <Card className="relative min-w-0 max-w-full shrink-0 gap-0 p-1.5 shadow-2xs" aria-hidden="true">
        <div className="grid grid-cols-2 items-center gap-1.5 sm:flex sm:flex-wrap">
          <div className="relative col-span-2 min-w-0 sm:col-auto sm:max-w-64 sm:flex-1">
            <Search className="absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <div className="flex h-8 w-full items-center rounded-md border bg-background pl-8.5 pr-2.5 text-xs text-muted-foreground sm:text-[13px]">
              Cari pelanggan / PPPoE…
            </div>
          </div>
          <div className="col-span-2 grid h-8 min-w-0 grid-cols-6 overflow-hidden rounded-md border bg-muted/40 p-0.5 sm:col-auto sm:inline-flex sm:flex-none">
            {RANGE_LABELS.map((label, i) => (
              <span
                key={label}
                className={`flex min-w-0 items-center justify-center whitespace-nowrap rounded-sm px-0.5 text-[11px] font-medium sm:px-2.5 sm:text-xs ${
                  i === 0 ? "bg-background font-semibold text-foreground shadow-xs" : "text-muted-foreground"
                }`}
              >
                {label}
              </span>
            ))}
          </div>
          {["Semua router", "Semua protokol", "Ukuran Data (Terbesar)", "Filter Lanjut"].map((label) => (
            <span
              key={label}
              className="flex h-8 min-w-0 items-center whitespace-nowrap rounded-md border bg-background px-2.5 text-xs text-muted-foreground"
            >
              <span className="truncate">{label}</span>
            </span>
          ))}
        </div>
      </Card>
      <div
        className="grid w-full max-w-full shrink-0 grid-cols-7 gap-0.5 overflow-hidden rounded-xl bg-muted/60 p-0.5 lg:grid-cols-[repeat(13,minmax(0,1fr))]"
        aria-hidden="true"
      >
        {TAB_LABELS.map((label, i) => (
          <span
            key={label}
            className={`flex min-w-0 items-center justify-center whitespace-nowrap rounded-lg px-0.5 py-1 text-[10px] leading-tight sm:text-[11px] lg:text-xs ${
              i === 0 ? "bg-background font-semibold text-foreground shadow-xs" : "text-muted-foreground"
            }`}
          >
            <span className="max-w-full truncate">{label}</span>
          </span>
        ))}
      </div>
      <NetflowSkeleton />
    </div>
  );
}
