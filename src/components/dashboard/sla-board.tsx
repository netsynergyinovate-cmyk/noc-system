"use client";

// SLA & Riwayat Gangguan FTTH tahap 2 (contoh ACC pengguna 28 Des
// 2026). Frontend Next HANYA tampilan: seluruh backend Go — agregat
// customer_connection_events + alerts existing di
// backend/internal/sla, API GET /api/v1/sla. Tidak ada route
// handler/API Next baru; browser memanggil Go langsung lewat
// backendGet (tiket realtime existing, pola Riwayat Redaman).

import { useCallback, useEffect, useRef, useState } from "react";
import { backendGet } from "@/lib/dashboard/backend-api";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { cn } from "@/lib/utils";

interface PonRow {
  pon: number;
  label: string;
  customers: number;
  uptimePct: number | null;
  gangguan: number;
  downtimeSec: number;
}

interface CustomerRow {
  name: string;
  pon: number | null;
  online: boolean;
  putus: number;
  gangguan: number;
  uptimePct: number | null;
  downtimeSec: number;
  lastDownAt: number | null;
}

interface IncidentRow {
  name: string;
  pon: number | null;
  startedAt: number;
  endedAt: number | null;
  durationSec: number;
  flaps: number;
}

interface PageData {
  generatedAt: number;
  days: number;
  from: number;
  effectiveFrom: number;
  coverageFrom: number | null;
  reliableFrom: number | null;
  windowSec: number;
  kpi: {
    uptimePct: number | null;
    gangguanAsli: number;
    kedipan: number;
    flapCustomers: number;
    mttrSeconds: number | null;
    ongoing: number;
    eligible: number;
    excludedIsolir: number;
    alertOffline: number;
    alertActive: number;
    downtimeSec: number;
  };
  perPon: PonRow[];
  topCustomers: CustomerRow[];
  customersDown: number;
  incidents: IncidentRow[];
}

type View = "ringkas" | "pon" | "pelanggan";

const TABS: { key: string; label: string; days?: number; view: View }[] = [
  { key: "30", label: "30 hari", days: 30, view: "ringkas" },
  { key: "0", label: "Hari ini", days: 0, view: "ringkas" },
  { key: "7", label: "7 hari", days: 7, view: "ringkas" },
  { key: "pon", label: "Per PON", view: "pon" },
  { key: "pelanggan", label: "Per pelanggan", view: "pelanggan" },
];

function fmtPct(v: number | null, digits = 2): string {
  if (v === null) return "—";
  return `${v.toLocaleString("id-ID", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  })}%`;
}

function fmtPctTrim(v: number | null): string {
  if (v === null) return "—";
  return `${v.toLocaleString("id-ID", {
    minimumFractionDigits: 1,
    maximumFractionDigits: 2,
  })}%`;
}

function pctClass(v: number | null): string {
  if (v === null) return "text-muted-foreground";
  if (v < 98.5) return "text-destructive";
  if (v < 99.5) return "text-warning";
  return "text-success";
}

function putusClass(n: number): string {
  if (n >= 10) return "text-destructive";
  if (n >= 5) return "text-warning";
  return "text-foreground";
}

function fmtDurasi(sec: number | null): string {
  if (sec === null) return "—";
  if (sec < 60) return `${sec} dtk`;
  const m = Math.round(sec / 60);
  if (m < 60) return `${m}m`;
  const j = Math.floor(m / 60);
  const sisa = m % 60;
  if (j < 24) return sisa ? `${j}j ${sisa}m` : `${j}j`;
  const h = Math.floor(j / 24);
  return `${h} hari ${j % 24}j`;
}

function tglJamWib(unix: number): string {
  return new Date(unix * 1000).toLocaleString("id-ID", {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Asia/Jakarta",
  });
}

function rentangLabel(days: number): string {
  if (days === 0) return "hari ini";
  return `${days} hari`;
}

function Skeleton() {
  return (
    <div
      role="status"
      aria-busy="true"
      aria-label="Memuat SLA dan riwayat gangguan"
      className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
    >
      <span className="sr-only">Memuat SLA dan riwayat gangguan…</span>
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

function PonChart({ rows }: { rows: PonRow[] }) {
  const pts = rows.filter((r) => r.pon > 0 && r.uptimePct !== null);
  const W = 720;
  const H = 260;
  const pad = { l: 14, r: 14, t: 16, b: 14 };
  const values = pts.map((r) => r.uptimePct as number);
  const yMin = values.length ? Math.min(99, Math.floor((Math.min(...values) - 0.3) * 2) / 2) : 98;
  const yMax = 100;
  const x = (i: number) =>
    pts.length <= 1
      ? W / 2
      : pad.l + (i / (pts.length - 1)) * (W - pad.l - pad.r);
  const y = (v: number) =>
    pad.t + ((yMax - v) / Math.max(0.1, yMax - yMin)) * (H - pad.t - pad.b);
  const line = pts
    .map((r, i) => `${x(i).toFixed(1)},${y(r.uptimePct as number).toFixed(1)}`)
    .join(" ");
  const worst = pts.length
    ? pts.reduce((a, b) => ((a.uptimePct as number) <= (b.uptimePct as number) ? a : b))
    : null;
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className="min-h-0 w-full flex-1"
        role="img"
        aria-label={
          worst
            ? `Grafik uptime per PON, terendah ${worst.label} ${fmtPctTrim(worst.uptimePct)}`
            : "Grafik uptime per PON"
        }
      >
        {[0.25, 0.5, 0.75].map((f) => (
          <line
            key={f}
            x1={pad.l}
            x2={W - pad.r}
            y1={pad.t + f * (H - pad.t - pad.b)}
            y2={pad.t + f * (H - pad.t - pad.b)}
            stroke="var(--border)"
            strokeWidth="1"
            opacity="0.6"
          />
        ))}
        {pts.length > 1 ? (
          <polyline
            points={line}
            fill="none"
            stroke="var(--success)"
            strokeWidth="2.5"
            strokeLinejoin="round"
            strokeLinecap="round"
            vectorEffect="non-scaling-stroke"
          />
        ) : null}
        {pts.map((r, i) => (
          <circle
            key={r.pon}
            cx={x(i)}
            cy={y(r.uptimePct as number)}
            r="4"
            fill={
              worst && r.pon === worst.pon && (r.uptimePct as number) < 99.5
                ? "var(--destructive)"
                : "var(--success)"
            }
          >
            <title>{`${r.label} · uptime ${fmtPctTrim(r.uptimePct)} · ${r.customers} pelanggan · ${r.gangguan} gangguan`}</title>
          </circle>
        ))}
      </svg>
      <div className="flex shrink-0 flex-wrap gap-x-4 gap-y-0.5 pt-1 text-[11px]">
        {rows.map((r) => (
          <span key={r.pon} className="whitespace-nowrap">
            <span className="text-muted-foreground">{r.label} </span>
            <span className={cn("font-semibold tabular-nums", pctClass(r.uptimePct))}>
              {fmtPctTrim(r.uptimePct)}
            </span>
          </span>
        ))}
        {rows.length === 0 ? (
          <span className="text-muted-foreground">Belum ada pelanggan terpetakan ke PON</span>
        ) : null}
      </div>
    </div>
  );
}

function TopCustomersCard({ data }: { data: PageData }) {
  return (
    <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
      <CardHeader className="shrink-0 gap-0 px-3 pb-0">
        <h2 className="text-sm font-semibold">Pelanggan paling sering putus</h2>
        <p className="text-[11px] text-muted-foreground">
          {rentangLabel(data.days)} terakhir · {data.customersDown} pelanggan pernah putus
        </p>
      </CardHeader>
      <CardContent className="min-h-0 flex-1 px-3 pt-1">
        <div className="h-full overflow-y-auto">
          <table className="w-full text-xs">
            <thead className="sticky top-0 bg-card">
              <tr className="border-b text-left text-muted-foreground">
                <th className="py-1 pr-2 font-medium">Pelanggan</th>
                <th className="py-1 pr-2 text-right font-medium">Putus</th>
                <th className="py-1 text-right font-medium">Uptime</th>
              </tr>
            </thead>
            <tbody>
              {data.topCustomers.map((r) => (
                <tr key={r.name} className="border-b border-border/60 last:border-b-0">
                  <td className="max-w-0 py-1.5 pr-2">
                    <span className="block truncate font-medium" title={r.name}>
                      {r.name}
                      {r.pon ? (
                        <span className="font-normal text-muted-foreground"> · PON{r.pon}</span>
                      ) : null}
                      {!r.online ? (
                        <span className="font-normal text-destructive"> · putus sekarang</span>
                      ) : null}
                    </span>
                  </td>
                  <td
                    className={cn(
                      "py-1.5 pr-2 text-right font-semibold tabular-nums",
                      putusClass(r.putus),
                    )}
                  >
                    {r.putus}x
                  </td>
                  <td
                    className={cn(
                      "py-1.5 text-right font-semibold tabular-nums",
                      pctClass(r.uptimePct),
                    )}
                  >
                    {fmtPctTrim(r.uptimePct)}
                  </td>
                </tr>
              ))}
              {data.topCustomers.length === 0 ? (
                <tr>
                  <td colSpan={3} className="py-3 text-center text-muted-foreground">
                    Tidak ada pelanggan putus pada rentang ini
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </CardContent>
    </Card>
  );
}

function PonTableCard({ data }: { data: PageData }) {
  return (
    <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
      <CardHeader className="shrink-0 gap-0 px-3 pb-0">
        <h2 className="text-sm font-semibold">Detail per PON</h2>
        <p className="text-[11px] text-muted-foreground">
          {rentangLabel(data.days)} · isolir dipisah
        </p>
      </CardHeader>
      <CardContent className="min-h-0 flex-1 px-3 pt-1">
        <div className="h-full overflow-y-auto">
          <table className="w-full text-xs">
            <thead className="sticky top-0 bg-card">
              <tr className="border-b text-left text-muted-foreground">
                <th className="py-1 pr-2 font-medium">PON</th>
                <th className="py-1 pr-2 text-right font-medium">Pelanggan</th>
                <th className="py-1 pr-2 text-right font-medium">Gangguan</th>
                <th className="py-1 pr-2 text-right font-medium">Total putus</th>
                <th className="py-1 text-right font-medium">Uptime</th>
              </tr>
            </thead>
            <tbody>
              {data.perPon.map((r) => (
                <tr key={r.pon} className="border-b border-border/60 last:border-b-0">
                  <td className="py-1.5 pr-2 font-medium">{r.label}</td>
                  <td className="py-1.5 pr-2 text-right tabular-nums">{r.customers}</td>
                  <td className="py-1.5 pr-2 text-right tabular-nums">{r.gangguan}</td>
                  <td className="py-1.5 pr-2 text-right tabular-nums">
                    {fmtDurasi(r.downtimeSec)}
                  </td>
                  <td
                    className={cn(
                      "py-1.5 text-right font-semibold tabular-nums",
                      pctClass(r.uptimePct),
                    )}
                  >
                    {fmtPctTrim(r.uptimePct)}
                  </td>
                </tr>
              ))}
              {data.perPon.length === 0 ? (
                <tr>
                  <td colSpan={5} className="py-3 text-center text-muted-foreground">
                    Belum ada data PON
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </CardContent>
    </Card>
  );
}

function IncidentsCard({ data }: { data: PageData }) {
  return (
    <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
      <CardHeader className="shrink-0 gap-0 px-3 pb-0">
        <h2 className="text-sm font-semibold">Riwayat gangguan</h2>
        <p className="text-[11px] text-muted-foreground">
          Gangguan asli terbaru · kedipan di bawah 5 menit tidak dihitung
        </p>
      </CardHeader>
      <CardContent className="min-h-0 flex-1 px-3 pt-1">
        <div className="h-full overflow-y-auto">
          <table className="w-full text-xs">
            <thead className="sticky top-0 bg-card">
              <tr className="border-b text-left text-muted-foreground">
                <th className="py-1 pr-2 font-medium">Pelanggan</th>
                <th className="py-1 pr-2 font-medium">Mulai</th>
                <th className="py-1 pr-2 text-right font-medium">Putus</th>
                <th className="py-1 text-right font-medium">Lama</th>
              </tr>
            </thead>
            <tbody>
              {data.incidents.map((r, i) => (
                <tr
                  key={`${r.name}-${r.startedAt}-${i}`}
                  className="border-b border-border/60 last:border-b-0"
                >
                  <td className="max-w-0 py-1.5 pr-2">
                    <span className="block truncate font-medium" title={r.name}>
                      {r.name}
                      {r.pon ? (
                        <span className="font-normal text-muted-foreground"> · PON{r.pon}</span>
                      ) : null}
                      {r.endedAt === null ? (
                        <span className="font-normal text-destructive"> · berlangsung</span>
                      ) : null}
                    </span>
                  </td>
                  <td className="py-1.5 pr-2 whitespace-nowrap text-muted-foreground">
                    {tglJamWib(r.startedAt)}
                  </td>
                  <td
                    className={cn(
                      "py-1.5 pr-2 text-right font-semibold tabular-nums",
                      putusClass(r.flaps),
                    )}
                  >
                    {r.flaps}x
                  </td>
                  <td className="py-1.5 text-right tabular-nums">{fmtDurasi(r.durationSec)}</td>
                </tr>
              ))}
              {data.incidents.length === 0 ? (
                <tr>
                  <td colSpan={4} className="py-3 text-center text-muted-foreground">
                    Tidak ada gangguan asli pada rentang ini
                  </td>
                </tr>
              ) : null}
            </tbody>
          </table>
        </div>
      </CardContent>
    </Card>
  );
}

export function SlaBoard() {
  const [days, setDays] = useState(30);
  const [view, setView] = useState<View>("ringkas");
  const [activeTab, setActiveTab] = useState("30");
  const [data, setData] = useState<PageData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const inflight = useRef(false);

  const load = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    try {
      const res = await backendGet<PageData>("/api/v1/sla", { days });
      setData(res);
      setError(null);
    } catch {
      setError("Data SLA belum masuk dari backend Go.");
    } finally {
      inflight.current = false;
    }
  }, [days]);

  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 60_000);
    return () => clearInterval(t);
  }, [load, days]);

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
  const coverageNote =
    data.reliableFrom !== null && data.effectiveFrom >= data.reliableFrom && data.reliableFrom > data.from
      ? `Pencatatan sebelum ${tglJamWib(data.reliableFrom)} WIB kedipan tidak andal, SLA dihitung sejak itu`
      : data.coverageFrom !== null && data.effectiveFrom > data.from
        ? `Data tercatat sejak ${tglJamWib(data.coverageFrom)} WIB, uptime dihitung dari situ`
        : null;
  const kpiCards = [
    {
      label: "UPTIME JARINGAN",
      value: fmtPct(kpi.uptimePct),
      valueClass: pctClass(kpi.uptimePct),
      sub: `${rentangLabel(data.days)}, isolir tidak dihitung`,
      subClass: "text-muted-foreground",
    },
    {
      label: "GANGGUAN ASLI",
      value: String(kpi.gangguanAsli),
      valueClass: "text-foreground",
      sub:
        `kejadian ${rentangLabel(data.days)}` +
        (kpi.ongoing > 0 ? ` · ${kpi.ongoing} aktif` : ""),
      subClass: kpi.ongoing > 0 ? "text-destructive" : "text-muted-foreground",
    },
    {
      label: "PUTUS-NYAMBUNG",
      value: String(kpi.flapCustomers),
      valueClass: kpi.flapCustomers > 0 ? "text-warning" : "text-foreground",
      sub: "pelanggan flap ≥ 5x",
      subClass: "text-muted-foreground",
    },
    {
      label: "MTTR",
      value: fmtDurasi(kpi.mttrSeconds),
      valueClass: "text-foreground",
      sub: "rata-rata pulih",
      subClass: "text-muted-foreground",
    },
  ];

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
      {/* Tab satu bar berwarna, persis contoh ACC */}
      <div
        role="tablist"
        aria-label="Rentang dan tampilan SLA"
        className="flex shrink-0 gap-1 overflow-x-auto rounded-lg border bg-card p-1"
      >
        {TABS.map((t) => (
          <button
            key={t.key}
            type="button"
            role="tab"
            aria-selected={activeTab === t.key}
            onClick={() => {
              setActiveTab(t.key);
              setView(t.view);
              if (t.days !== undefined) setDays(t.days);
            }}
            className={cn(
              "min-w-0 flex-1 shrink-0 rounded-md px-1 py-1.5 text-[11px] font-medium whitespace-nowrap text-muted-foreground hover:text-foreground sm:px-2 sm:text-xs",
              activeTab === t.key && "bg-primary/15 font-semibold text-primary",
            )}
          >
            {t.label}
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

      {view === "pelanggan" ? (
        <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1fr_1.2fr]">
          <TopCustomersCard data={data} />
          <IncidentsCard data={data} />
        </div>
      ) : (
        <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.7fr_1fr]">
          <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
            <CardHeader className="shrink-0 gap-0 px-3 pb-0">
              <h2 className="text-sm font-semibold">Uptime per PON</h2>
              <p className="text-[11px] text-muted-foreground">
                Dari event putus/nyambung, isolir &amp; cuti dipisah
                {coverageNote ? ` · ${coverageNote}` : ""}
              </p>
            </CardHeader>
            <CardContent className="flex min-h-0 flex-1 flex-col px-3 pt-1">
              <PonChart rows={data.perPon} />
            </CardContent>
          </Card>
          {view === "pon" ? <PonTableCard data={data} /> : <TopCustomersCard data={data} />}
        </div>
      )}
      <p className="shrink-0 text-[11px] leading-4 text-muted-foreground lg:truncate">
        {kpi.eligible} pelanggan dihitung · {kpi.excludedIsolir} isolir dipisah · alert offline{" "}
        {kpi.alertOffline} ({kpi.alertActive} aktif) · kedipan {kpi.kedipan} tidak dihitung
        gangguan
        {error ? <span className="text-warning"> · {error} Menampilkan data terakhir.</span> : null}
      </p>
    </div>
  );
}
