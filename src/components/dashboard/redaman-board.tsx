"use client";

// Riwayat Redaman FTTH tahap 1 (contoh ACC pengguna 28 Des 2026).
// Frontend Next HANYA tampilan: seluruh backend Go — collector
// snapshot Rx/Tx 5 menit, rollup jam/hari, dan API
// GET /api/v1/optical/history (backend/internal/optical +
// httpapi/optical_history.go). Tidak ada route handler/API Next baru;
// browser memanggil Go langsung lewat backendGet (tiket realtime
// existing, pola yang sama dengan dashboard panels/NetFlow).

import { useCallback, useEffect, useRef, useState } from "react";
import { backendGet } from "@/lib/dashboard/backend-api";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { cn } from "@/lib/utils";

interface Row {
  onuId: string;
  customerName: string;
  pon: number;
  rx: number;
  tx: number | null;
  status: string;
  delta7d: number | null;
}

interface PageData {
  generatedAt: number;
  ponList: number[];
  kpi: {
    avgRx: number | null;
    avgDeltaYesterday: number | null;
    weak: number;
    critical: number;
    worsening: number;
    total: number;
    fresh: number;
  };
  worst: Row[];
  selected: Row | null;
  trend: { at: number; rx: number; tx: number | null }[];
  trendDays: number;
  snapshot: { latestAt: number | null; count24h: number; intervalMinutes: number };
}

const RANGES = [
  { days: 1, label: "1 hari" },
  { days: 7, label: "7 hari" },
  { days: 30, label: "30 hari" },
  { days: 90, label: "90 hari" },
];

function fmt(v: number | null | undefined, digits = 2): string {
  if (v === null || v === undefined) return "—";
  return v.toLocaleString("id-ID", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
}

function fmtDelta(v: number | null): string {
  if (v === null) return "—";
  return `${v > 0 ? "+" : ""}${fmt(v, 1)} dB`;
}

function rxClass(rx: number): string {
  if (rx <= -30) return "text-destructive";
  if (rx <= -26) return "text-warning";
  return "text-foreground";
}

function jamWib(unix: number | null): string {
  if (!unix) return "belum ada snapshot";
  return new Date(unix * 1000).toLocaleTimeString("id-ID", {
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Asia/Jakarta",
  });
}

function Skeleton() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label="Memuat riwayat redaman"
      className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
    >
      <span className="sr-only">Memuat riwayat redaman…</span>
      <div className="skeleton-glossy h-9 shrink-0 rounded-lg" aria-hidden="true" />
      <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4" aria-hidden="true">
        {Array.from({ length: 4 }, (_, i) => (
          <Card key={i} className="gap-0 rounded-lg py-2 shadow-xs">
            <CardContent className="space-y-1.5 px-3">
              <span className="skeleton-glossy block h-3 w-2/3 rounded" />
              <span className="skeleton-glossy block h-5 w-1/2 rounded" />
              <span className="skeleton-glossy block h-3 w-full rounded" />
            </CardContent>
          </Card>
        ))}
      </div>
      <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.7fr_1fr]" aria-hidden="true">
        <Card className="min-h-0 gap-0 rounded-lg py-2 shadow-xs">
          <CardContent className="flex h-full flex-col gap-2 px-3">
            <span className="skeleton-glossy block h-4 w-1/2 rounded" />
            <span className="skeleton-glossy block min-h-0 flex-1 rounded" />
          </CardContent>
        </Card>
        <Card className="min-h-0 gap-0 rounded-lg py-2 shadow-xs max-lg:hidden">
          <CardContent className="space-y-2 px-3">
            {Array.from({ length: 6 }, (_, i) => (
              <span key={i} className="skeleton-glossy block h-4 w-full rounded" />
            ))}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function TrendChart({ data }: { data: PageData }) {
  const pts = data.trend;
  const W = 720;
  const H = 260;
  const pad = { l: 8, r: 8, t: 12, b: 12 };
  const values = pts.map((p) => p.rx);
  const yMax = Math.max(-18, ...values) + 1;
  const yMin = Math.min(-32, ...values) - 1;
  const tMin = pts.length ? pts[0].at : 0;
  const tMax = pts.length ? pts[pts.length - 1].at : 1;
  const x = (at: number) =>
    pad.l + ((at - tMin) / Math.max(1, tMax - tMin)) * (W - pad.l - pad.r);
  const y = (rx: number) =>
    pad.t + ((yMax - rx) / (yMax - yMin)) * (H - pad.t - pad.b);
  const line = pts.map((p) => `${x(p.at).toFixed(1)},${y(p.rx).toFixed(1)}`).join(" ");
  const sel = data.selected;
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className="min-h-0 w-full flex-1"
        role="img"
        aria-label={
          sel
            ? `Grafik tren Rx ${sel.customerName} PON${sel.pon}, sekarang ${fmt(sel.rx)} dBm`
            : "Grafik tren Rx"
        }
      >
        {[-26, -30].map((th) => (
          <g key={th}>
            <line
              x1={pad.l}
              x2={W - pad.r}
              y1={y(th)}
              y2={y(th)}
              stroke="var(--border)"
              strokeDasharray="5 5"
              strokeWidth="1"
            />
            <text x={W - pad.r} y={y(th) - 4} textAnchor="end" fontSize="11" fill="var(--muted-foreground)">
              {th}
            </text>
          </g>
        ))}
        {pts.length > 1 ? (
          <polyline
            points={line}
            fill="none"
            stroke={sel && sel.rx <= -30 ? "var(--destructive)" : sel && sel.rx <= -26 ? "var(--warning)" : "var(--success)"}
            strokeWidth="2.5"
            strokeLinejoin="round"
            strokeLinecap="round"
            vectorEffect="non-scaling-stroke"
          />
        ) : null}
        {pts.map((p, i) =>
          i === pts.length - 1 || pts.length <= 2 ? (
            <circle key={p.at} cx={x(p.at)} cy={y(p.rx)} r="4" fill="var(--destructive)">
              <title>{`${jamWib(p.at)} WIB · Rx ${fmt(p.rx)} dBm${p.tx !== null ? ` · Tx ${fmt(p.tx)} dBm` : ""}`}</title>
            </circle>
          ) : null,
        )}
      </svg>
      <div className="flex shrink-0 flex-wrap gap-x-4 gap-y-0.5 pt-1 text-[11px] text-muted-foreground">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full bg-destructive" aria-hidden="true" />
          Rx sekarang {sel ? `${fmt(sel.rx)} dBm` : "—"}
        </span>
        <span>Ambang lemah -26</span>
        <span>Ambang kritis -30</span>
        {pts.length <= 1 ? (
          <span>Snapshot pertama tersimpan, tren terbentuk tiap 5 menit</span>
        ) : null}
      </div>
    </div>
  );
}

export function RedamanBoard() {
  const [pon, setPon] = useState(0);
  const [onu, setOnu] = useState("");
  const [days, setDays] = useState(7);
  const [data, setData] = useState<PageData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const inflight = useRef(false);

  const load = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    try {
      const res = await backendGet<PageData>("/api/v1/optical/history", {
        pon,
        ...(onu ? { onu } : {}),
        days,
      });
      setData(res);
      setError(null);
    } catch {
      setError("Data riwayat redaman belum masuk dari backend Go.");
    } finally {
      inflight.current = false;
    }
  }, [pon, onu, days]);

  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 60_000);
    return () => clearInterval(t);
  }, [load]);

  if (!data) {
    return error ? (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 text-sm text-muted-foreground">
        <p>{error}</p>
        <button
          type="button"
          onClick={() => void load()}
          className="rounded-md border px-3 py-1 font-medium text-foreground hover:bg-secondary"
        >
          Coba lagi
        </button>
      </div>
    ) : (
      <Skeleton />
    );
  }

  const kpi = data.kpi;
  const sel = data.selected;
  const kpiCards = [
    {
      label: "RATA-RATA RX",
      value: kpi.avgRx === null ? "—" : `${fmt(kpi.avgRx, 1)} dBm`,
      valueClass: "text-foreground",
      sub:
        kpi.avgDeltaYesterday === null
          ? `${kpi.fresh}/${kpi.total} ONU segar`
          : `${kpi.avgDeltaYesterday >= 0 ? "▲" : "▼"} ${fmt(Math.abs(kpi.avgDeltaYesterday), 1)} dB dari kemarin`,
      subClass: kpi.avgDeltaYesterday !== null && kpi.avgDeltaYesterday < 0 ? "text-warning" : "text-success",
    },
    {
      label: "LEMAH ≤ -26",
      value: String(kpi.weak),
      valueClass: "text-warning",
      sub: "pelanggan dipantau",
      subClass: "text-muted-foreground",
    },
    {
      label: "KRITIS ≤ -30",
      value: String(kpi.critical),
      valueClass: "text-destructive",
      sub: "perlu dicek teknisi",
      subClass: "text-muted-foreground",
    },
    {
      label: "MEMBURUK 7 HARI",
      value: String(kpi.worsening),
      valueClass: "text-destructive",
      sub: "turun ≥ 1,5 dB",
      subClass: "text-muted-foreground",
    },
  ];

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
      {/* Tab PON satu bar berwarna */}
      <div
        role="tablist"
        aria-label="Filter PON"
        className="flex shrink-0 gap-1 overflow-x-auto rounded-lg border bg-card p-1"
      >
        {[0, ...data.ponList].map((p) => (
          <button
            key={p}
            type="button"
            role="tab"
            aria-selected={pon === p}
            onClick={() => {
              setPon(p);
              setOnu("");
            }}
            className={cn(
              "min-w-0 flex-1 shrink-0 rounded-md px-2 py-1.5 text-xs font-medium whitespace-nowrap text-muted-foreground hover:text-foreground",
              pon === p && "bg-primary/15 font-semibold text-primary",
            )}
          >
            {p === 0 ? "Semua PON" : `PON${p}`}
          </button>
        ))}
      </div>

      <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
        {kpiCards.map((c) => (
          <Card key={c.label} className="gap-0 rounded-lg py-2 shadow-xs">
            <CardHeader className="gap-0 px-3 pb-0">
              <span className="text-[11px] font-medium tracking-wide text-muted-foreground">
                {c.label}
              </span>
            </CardHeader>
            <CardContent className="px-3 pt-0.5">
              <div className={cn("text-xl leading-6 font-bold", c.valueClass)}>{c.value}</div>
              <div className={cn("truncate text-[11px]", c.subClass)}>{c.sub}</div>
            </CardContent>
          </Card>
        ))}
      </div>

      <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.7fr_1fr]">
        <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
          <CardHeader className="shrink-0 gap-0 px-3 pb-0">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
              <h2 className="min-w-0 truncate text-sm font-semibold">
                Tren Rx{sel ? ` — ${sel.customerName} · PON${sel.pon}` : ""}
              </h2>
              <div className="flex shrink-0 gap-1" aria-label="Rentang tren">
                {RANGES.map((r) => (
                  <button
                    key={r.days}
                    type="button"
                    aria-pressed={days === r.days}
                    onClick={() => setDays(r.days)}
                    className={cn(
                      "rounded border px-1.5 py-0.5 text-[11px] text-muted-foreground hover:text-foreground",
                      days === r.days && "bg-secondary font-semibold text-foreground",
                    )}
                  >
                    {r.label}
                  </button>
                ))}
              </div>
            </div>
            <p className="text-[11px] text-muted-foreground">
              Snapshot {data.snapshot.intervalMinutes} menit · rollup per jam · snapshot
              terakhir {jamWib(data.snapshot.latestAt)} WIB · {data.snapshot.count24h} baris
              24 jam
            </p>
          </CardHeader>
          <CardContent className="flex min-h-0 flex-1 flex-col px-3 pt-1">
            <TrendChart data={data} />
          </CardContent>
        </Card>

        <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
          <CardHeader className="shrink-0 gap-0 px-3 pb-0">
            <h2 className="text-sm font-semibold">Paling memburuk</h2>
            <p className="text-[11px] text-muted-foreground">Klik nama = grafik pelanggan itu</p>
          </CardHeader>
          <CardContent className="min-h-0 flex-1 px-3 pt-1">
            <div className="h-full overflow-y-auto">
              <table className="w-full text-xs">
                <thead className="sticky top-0 bg-card">
                  <tr className="border-b text-left text-muted-foreground">
                    <th className="py-1 pr-2 font-medium">Pelanggan</th>
                    <th className="py-1 pr-2 font-medium">PON</th>
                    <th className="py-1 pr-2 text-right font-medium">Rx</th>
                    <th className="py-1 text-right font-medium">7 hari</th>
                  </tr>
                </thead>
                <tbody>
                  {data.worst.map((r) => (
                    <tr
                      key={r.onuId}
                      className={cn(
                        "border-b border-border/60 last:border-b-0",
                        sel?.onuId === r.onuId && "bg-secondary/60",
                      )}
                    >
                      <td className="max-w-0 py-1.5 pr-2">
                        <button
                          type="button"
                          onClick={() => setOnu(r.onuId)}
                          className="block w-full truncate text-left font-medium hover:underline"
                          title={r.customerName}
                        >
                          {r.customerName}
                        </button>
                      </td>
                      <td className="py-1.5 pr-2 text-muted-foreground">{r.pon}</td>
                      <td className={cn("py-1.5 pr-2 text-right font-semibold tabular-nums", rxClass(r.rx))}>
                        {fmt(r.rx)}
                      </td>
                      <td
                        className={cn(
                          "py-1.5 text-right tabular-nums",
                          r.delta7d === null
                            ? "text-muted-foreground"
                            : r.delta7d <= -1.5
                              ? "text-destructive"
                              : r.delta7d < 0
                                ? "text-warning"
                                : "text-success",
                        )}
                      >
                        {fmtDelta(r.delta7d)}
                      </td>
                    </tr>
                  ))}
                  {data.worst.length === 0 ? (
                    <tr>
                      <td colSpan={4} className="py-3 text-center text-muted-foreground">
                        Belum ada pembacaan Rx pada PON ini
                      </td>
                    </tr>
                  ) : null}
                </tbody>
              </table>
            </div>
          </CardContent>
        </Card>
      </div>
      {error ? <p className="shrink-0 text-[11px] text-warning">{error} Menampilkan data terakhir.</p> : null}
    </div>
  );
}
