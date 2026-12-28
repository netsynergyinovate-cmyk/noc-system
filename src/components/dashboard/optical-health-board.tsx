"use client";

// Kesehatan Optik OLT (ACC Revisi B pengguna 28 Des 2026).
// Frontend Next HANYA tampilan: collector optical-diag, snapshot,
// rollup, dan API GET /api/v1/optical/health semuanya backend Go
// (backend/internal/optical/health.go). Satu sumber data yang sama
// untuk halaman ini dan bagian Kesehatan Optik di detail pelanggan
// (CustomerOpticalHealthPanel di bawah, parameter customer).
// FEC/BIP, jarak, rogue, dying gasp tampil status belum terbukti —
// tidak pernah angka karangan. Ambang suhu/arus belum ada dasar
// datasheet; status hanya dari Rx existing (lemah ≤-26, kritis ≤-30).

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { backendGet } from "@/lib/dashboard/backend-api";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { cn } from "@/lib/utils";

export interface HealthRow {
  onuId: string;
  customerId: string | null;
  customerName: string;
  pon: number;
  onuIndex: number;
  rx: number | null;
  tx: number | null;
  attenuation: number | null;
  tempC: number | null;
  voltageV: number | null;
  currentMa: number | null;
  status: string;
  level: "sehat" | "pantau" | "perlu-cek" | "belum-terbaca";
  fresh: boolean;
  capturedAt: number;
}

interface HealthData {
  generatedAt: number;
  ponList: number[];
  kpi: {
    readable: number;
    total: number;
    maxTempC: number | null;
    maxCurrentMa: number | null;
    critical: number;
    weak: number;
  };
  rows: HealthRow[];
  selected: HealthRow | null;
  trend: { at: number; rx: number | null; tempC: number | null; currentMa: number | null }[];
  trendDays: number;
  proof: { key: string; label: string; status: string; note: string }[];
  source: string;
}

const RANGES = [
  { days: 1, label: "Hari ini" },
  { days: 7, label: "7 hari" },
  { days: 30, label: "30 hari" },
];

const LEVEL = {
  sehat: { label: "Sehat", cls: "bg-success/15 text-success" },
  pantau: { label: "Pantau", cls: "bg-warning/15 text-warning" },
  "perlu-cek": { label: "Perlu cek", cls: "bg-destructive/15 text-destructive" },
  "belum-terbaca": { label: "Belum terbaca", cls: "bg-secondary text-muted-foreground" },
} as const;

function fmt(v: number | null | undefined, digits = 2): string {
  if (v === null || v === undefined) return "—";
  return v.toLocaleString("id-ID", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
}

function jamWib(unix: number): string {
  return new Date(unix * 1000).toLocaleTimeString("id-ID", {
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Asia/Jakarta",
  });
}

function LevelPill({ level }: { level: HealthRow["level"] }) {
  const l = LEVEL[level];
  return (
    <span className={cn("rounded-full px-2 py-0.5 text-[11px] font-semibold whitespace-nowrap", l.cls)}>
      {l.label}
    </span>
  );
}

// ⓘ penjelasan tiap detail: arti, sumber, tindakan.
function Info({ text }: { text: string }) {
  return (
    <span
      title={text}
      aria-label={text}
      className="ml-1 cursor-help text-muted-foreground"
      role="img"
    >
      ⓘ
    </span>
  );
}

function ProofList({ proof }: { proof: HealthData["proof"] }) {
  return (
    <div className="grid gap-1.5 text-xs">
      {proof.map((p) => (
        <div key={p.key} className="flex items-center justify-between gap-2 border-b border-border/60 pb-1.5 last:border-b-0">
          <span>
            {p.label}
            <Info text={`${p.note}. Tindakan: hanya tampil angka bila perintah/kiriman OLT terbukti.`} />
          </span>
          <span className="rounded-full bg-secondary px-2 py-0.5 text-[11px] font-semibold whitespace-nowrap text-muted-foreground">
            {p.status === "live-belum-terbukti" ? "Live belum terbukti" : "Belum terbukti"}
          </span>
        </div>
      ))}
    </div>
  );
}

// Tren suhu (°C, kiri) + arus bias (mA, kanan) bersumbu.
function HealthTrend({ data }: { data: HealthData }) {
  const pts = data.trend.filter((p) => p.tempC !== null || p.currentMa !== null);
  const W = 640;
  const H = 180;
  const pad = { l: 38, r: 44, t: 10, b: 14 };
  const temps = pts.map((p) => p.tempC).filter((v): v is number => v !== null);
  const curs = pts.map((p) => p.currentMa).filter((v): v is number => v !== null);
  const tMax = Math.max(60, ...temps);
  const tMin = Math.min(40, ...temps);
  const cMax = Math.max(20, ...curs);
  const cMin = Math.min(10, ...curs);
  const atMin = pts.length ? pts[0].at : 0;
  const atMax = pts.length ? pts[pts.length - 1].at : 1;
  const x = (at: number) => pad.l + ((at - atMin) / Math.max(1, atMax - atMin)) * (W - pad.l - pad.r);
  const yT = (v: number) => pad.t + ((tMax - v) / Math.max(1, tMax - tMin)) * (H - pad.t - pad.b);
  const yC = (v: number) => pad.t + ((cMax - v) / Math.max(1, cMax - cMin)) * (H - pad.t - pad.b);
  const line = (pick: (p: (typeof pts)[number]) => number | null, y: (v: number) => number) =>
    pts
      .filter((p) => pick(p) !== null)
      .map((p) => `${x(p.at).toFixed(1)},${y(pick(p) as number).toFixed(1)}`)
      .join(" ");
  return (
    <div>
      <svg viewBox={`0 0 ${W} ${H}`} className="w-full" role="img" aria-label="Grafik tren suhu dan arus bias laser">
        {[0, 0.5, 1].map((f) => {
          const y = pad.t + f * (H - pad.t - pad.b);
          return (
            <g key={f}>
              <line x1={pad.l} x2={W - pad.r} y1={y} y2={y} stroke="var(--border)" strokeWidth="1" />
              <text x={pad.l - 4} y={y + 3} textAnchor="end" fontSize="10" fill="var(--muted-foreground)">
                {fmt(tMax - f * (tMax - tMin), 0)}°C
              </text>
              <text x={W - pad.r + 4} y={y + 3} fontSize="10" fill="var(--muted-foreground)">
                {fmt(cMax - f * (cMax - cMin), 0)}mA
              </text>
            </g>
          );
        })}
        {temps.length > 1 ? (
          <polyline points={line((p) => p.tempC, yT)} fill="none" stroke="var(--primary)" strokeWidth="2.5" strokeLinejoin="round" />
        ) : null}
        {curs.length > 1 ? (
          <polyline points={line((p) => p.currentMa, yC)} fill="none" stroke="var(--success)" strokeWidth="2.5" strokeLinejoin="round" />
        ) : null}
      </svg>
      <div className="flex flex-wrap gap-x-4 text-[11px] text-muted-foreground">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full bg-primary" aria-hidden="true" /> Suhu °C
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2 rounded-full bg-success" aria-hidden="true" /> Arus bias mA
        </span>
        {pts.length <= 1 ? <span>Snapshot pertama tersimpan, tren terbentuk tiap 5 menit</span> : null}
      </div>
    </div>
  );
}

function ValueCards({ r }: { r: HealthRow }) {
  const cards = [
    { label: "RX TERIMA", value: `${fmt(r.rx)} dBm`, sub: "Kritis ≤ -30, lemah ≤ -26", info: "Arti: daya cahaya diterima ONU. Sumber: optical-diag OLT. Tindakan: ≤-30 cek feeder/ODP/konektor." },
    { label: "TX PANCAR", value: `${fmt(r.tx)} dBm`, sub: "Daya pancar ONU", info: "Arti: daya laser ONU memancar ke OLT. Sumber: optical-diag. Tindakan: turun jauh dari biasanya = laser/ONU melemah." },
    { label: "REDAMAN TOTAL", value: `${fmt(r.attenuation, 1)} dB`, sub: "Tx − Rx", info: "Arti: total redaman jalur. Sumber: dihitung Go dari Tx−Rx. Tindakan: naik bertahap = jalur memburuk." },
    { label: "🌡️ SUHU LASER", value: `${fmt(r.tempC, 0)} °C`, sub: "Ambang belum dikunci", info: "Arti: suhu laser ONU. Sumber: optical-diag. Ambang belum ada dasar datasheet, pantau trennya. Tindakan: naik terus bersama arus = laser menua." },
    { label: "⚡ TEGANGAN", value: `${fmt(r.voltageV)} V`, sub: "Tegangan laser", info: "Arti: tegangan kerja laser ONU. Sumber: optical-diag. Tindakan: menyimpang jauh = catu daya ONU bermasalah." },
    { label: "🔌 ARUS BIAS", value: `${fmt(r.currentMa, 0)} mA`, sub: "Ambang belum dikunci", info: "Arti: arus bias laser. Sumber: optical-diag. Tindakan: naik terus untuk Rx sama = laser menua, siapkan ganti ONU." },
  ];
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
      {cards.map((c) => (
        <Card key={c.label} className="gap-0 rounded-lg py-2 shadow-xs">
          <CardContent className="px-3">
            <div className="text-[11px] font-medium tracking-wide text-muted-foreground">
              {c.label}
              <Info text={c.info} />
            </div>
            <div className="text-lg leading-6 font-bold">{c.value}</div>
            <div className="text-[11px] text-muted-foreground">{c.sub}</div>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}

function useHealth(params: Record<string, string | number>) {
  const [data, setData] = useState<HealthData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const inflight = useRef(false);
  const paramsKey = JSON.stringify(params);
  const load = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    try {
      const res = await backendGet<HealthData>(
        "/api/v1/optical/health",
        JSON.parse(paramsKey) as Record<string, string | number>,
      );
      setData(res);
      setError(null);
    } catch {
      setError("Data kesehatan optik belum masuk dari backend Go.");
    } finally {
      inflight.current = false;
    }
  }, [paramsKey]);
  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 60_000);
    return () => clearInterval(t);
  }, [load]);
  return { data, error, load };
}

function Skeleton() {
  return (
    <div role="status" aria-busy="true" aria-label="Memuat kesehatan optik" className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
      <span className="sr-only">Memuat kesehatan optik…</span>
      <div className="skeleton-glossy h-8 shrink-0 rounded-lg" aria-hidden="true" />
      <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4" aria-hidden="true">
        {Array.from({ length: 4 }, (_, i) => (
          <Card key={i} className="gap-0 rounded-lg py-2 shadow-xs">
            <CardContent className="space-y-1.5 px-3">
              <span className="skeleton-glossy block h-3 w-2/3 rounded" />
              <span className="skeleton-glossy block h-5 w-1/2 rounded" />
            </CardContent>
          </Card>
        ))}
      </div>
      <Card className="min-h-0 flex-1 gap-0 rounded-lg py-2 shadow-xs" aria-hidden="true">
        <CardContent className="space-y-2 px-3">
          {Array.from({ length: 8 }, (_, i) => (
            <span key={i} className="skeleton-glossy block h-4 w-full rounded" />
          ))}
        </CardContent>
      </Card>
    </div>
  );
}

export function OpticalHealthBoard() {
  const [pon, setPon] = useState(0);
  const [q, setQ] = useState("");
  const [days, setDays] = useState(7);
  const [onu, setOnu] = useState("");
  const [popupOpen, setPopupOpen] = useState(false);
  const { data, error, load } = useHealth({
    pon,
    days,
    ...(q.trim() ? { q: q.trim() } : {}),
    ...(onu ? { onu } : {}),
  });

  if (!data) {
    return error ? (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 text-sm text-muted-foreground">
        <p>{error}</p>
        <button type="button" onClick={() => void load()} className="rounded-md border px-3 py-1 font-medium text-foreground hover:bg-secondary">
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
    { label: "📡 ONU TERBACA OPTIK", value: `${kpi.readable}/${kpi.total}`, cls: "text-foreground", sub: "Sisanya offline / belum terbaca", info: "Arti: ONU dengan bacaan optik segar <10 menit. Sumber: olt_onus Go. Tindakan: turun mendadak = cek OLT/jalur." },
    { label: "🌡️ SUHU TERTINGGI", value: kpi.maxTempC === null ? "—" : `${fmt(kpi.maxTempC, 0)} °C`, cls: "text-warning", sub: "Ambang belum dikunci", info: "Arti: suhu laser tertinggi semua ONU tampil. Sumber: optical-diag. Ambang belum ada dasar datasheet." },
    { label: "🔌 ARUS BIAS TERTINGGI", value: kpi.maxCurrentMa === null ? "—" : `${fmt(kpi.maxCurrentMa, 0)} mA`, cls: "text-primary", sub: "Naik terus = laser menua", info: "Arti: arus bias tertinggi. Sumber: optical-diag. Tindakan: tren naik = siapkan ganti ONU." },
    { label: "🚨 PERLU CEK", value: String(kpi.critical), cls: "text-destructive", sub: "Rx kritis ≤ -30 dBm", info: "Arti: pelanggan Rx kritis. Sumber: ambang Rx existing. Tindakan: cek feeder/ODP/konektor pelanggan teratas tabel." },
  ];

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
      <div className="shrink-0 rounded-lg border bg-card px-3 py-1.5 text-[11px] text-muted-foreground">
        ⓘ <span className="font-semibold text-foreground">Sumber:</span> {data.source} · suhu/tegangan/arus dari optical-diag ·{" "}
        {data.proof.map((p) => `${p.label} ${p.status === "live-belum-terbukti" ? "live belum terbukti" : "belum terbukti"}`).join(" · ")}
      </div>

      <div className="flex shrink-0 flex-wrap gap-2">
        <div role="tablist" aria-label="Filter PON" className="flex min-w-0 flex-1 gap-1 overflow-x-auto rounded-lg border bg-card p-1">
          {[0, ...data.ponList].map((p) => (
            <button
              key={p}
              type="button"
              role="tab"
              aria-selected={pon === p}
              onClick={() => setPon(p)}
              className={cn(
                "min-w-0 flex-1 shrink-0 rounded-md px-2 py-1.5 text-xs font-medium whitespace-nowrap text-muted-foreground hover:text-foreground",
                pon === p && "bg-primary/15 font-semibold text-primary",
              )}
            >
              {p === 0 ? "Semua PON" : `PON${p}`}
            </button>
          ))}
        </div>
        <input
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="🔎 Cari nama pelanggan…"
          aria-label="Cari nama pelanggan"
          className="w-44 shrink-0 rounded-lg border bg-card px-3 py-1.5 text-xs outline-none placeholder:text-muted-foreground focus:border-primary max-sm:order-3 max-sm:w-full"
        />
        <div className="flex shrink-0 gap-1 rounded-lg border bg-card p-1" aria-label="Rentang tren">
          {RANGES.map((r) => (
            <button
              key={r.days}
              type="button"
              aria-pressed={days === r.days}
              onClick={() => setDays(r.days)}
              className={cn(
                "rounded-md px-2 py-1.5 text-xs whitespace-nowrap text-muted-foreground hover:text-foreground",
                days === r.days && "bg-secondary font-semibold text-foreground",
              )}
            >
              {r.label}
            </button>
          ))}
        </div>
      </div>

      <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
        {kpiCards.map((c) => (
          <Card key={c.label} className="gap-0 rounded-lg py-2 shadow-xs">
            <CardHeader className="gap-0 px-3 pb-0">
              <span className="text-[11px] font-medium tracking-wide text-muted-foreground">
                {c.label}
                <Info text={c.info} />
              </span>
            </CardHeader>
            <CardContent className="px-3 pt-0.5">
              <div className={cn("text-xl leading-6 font-bold", c.cls)}>{c.value}</div>
              <div className="truncate text-[11px] text-muted-foreground">{c.sub}</div>
            </CardContent>
          </Card>
        ))}
      </div>

      <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-2 shadow-xs">
        <CardHeader className="shrink-0 gap-0 px-3 pb-0">
          <h2 className="text-sm font-semibold">Semua pelanggan — urutan terburuk</h2>
          <p className="text-[11px] text-muted-foreground">
            Klik baris = pop-up rincian · scroll di dalam card · bacaan {jamWib(data.generatedAt)} WIB
          </p>
        </CardHeader>
        <CardContent className="min-h-0 flex-1 px-3 pt-1">
          <div className="h-full overflow-y-auto">
            <table className="w-full text-xs">
              <thead className="sticky top-0 bg-card">
                <tr className="border-b text-left text-muted-foreground">
                  <th className="py-1 pr-2 font-medium">Pelanggan</th>
                  <th className="py-1 pr-2 font-medium max-md:hidden">PON/ONU</th>
                  <th className="py-1 pr-2 text-right font-medium">Rx</th>
                  <th className="py-1 pr-2 text-right font-medium max-md:hidden">Tx</th>
                  <th className="py-1 pr-2 text-right font-medium">Suhu</th>
                  <th className="py-1 pr-2 text-right font-medium max-md:hidden">Tegangan</th>
                  <th className="py-1 pr-2 text-right font-medium max-md:hidden">Arus</th>
                  <th className="py-1 text-right font-medium">Status</th>
                </tr>
              </thead>
              <tbody>
                {data.rows.map((r) => (
                  <tr
                    key={r.onuId}
                    onClick={() => {
                      setOnu(r.onuId);
                      setPopupOpen(true);
                    }}
                    className={cn(
                      "cursor-pointer border-b border-border/60 last:border-b-0 hover:bg-secondary/60",
                      r.level === "perlu-cek" && "bg-destructive/5",
                    )}
                  >
                    <td className="max-w-0 py-1.5 pr-2">
                      <span className="block truncate font-medium" title={r.customerName}>{r.customerName}</span>
                      <span className="block text-[10px] text-muted-foreground">PON{r.pon} · ONU {r.onuIndex}</span>
                    </td>
                    <td className="py-1.5 pr-2 text-muted-foreground max-md:hidden">PON{r.pon}/{r.onuIndex}</td>
                    <td className={cn("py-1.5 pr-2 text-right font-semibold tabular-nums", r.level === "perlu-cek" ? "text-destructive" : r.level === "pantau" ? "text-warning" : "")}>
                      {fmt(r.rx)} dBm
                    </td>
                    <td className="py-1.5 pr-2 text-right tabular-nums max-md:hidden">{fmt(r.tx)} dBm</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums">{fmt(r.tempC, 0)} °C</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums max-md:hidden">{fmt(r.voltageV)} V</td>
                    <td className="py-1.5 pr-2 text-right tabular-nums max-md:hidden">{fmt(r.currentMa, 0)} mA</td>
                    <td className="py-1.5 text-right"><LevelPill level={r.level} /></td>
                  </tr>
                ))}
                {data.rows.length === 0 ? (
                  <tr>
                    <td colSpan={8} className="py-3 text-center text-muted-foreground">
                      Tidak ada pelanggan cocok dengan saringan ini
                    </td>
                  </tr>
                ) : null}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>
      {error ? <p className="shrink-0 text-[11px] text-warning">{error} Menampilkan data terakhir.</p> : null}

      <Dialog open={popupOpen} onOpenChange={setPopupOpen}>
        <DialogContent className="max-h-[94vh] overflow-y-auto sm:max-w-2xl">
          {sel ? (
            <>
              <DialogHeader>
                <DialogTitle className="flex flex-wrap items-center gap-2">
                  {sel.customerName} <LevelPill level={sel.level} />
                </DialogTitle>
                <DialogDescription>
                  PON{sel.pon} · ONU {sel.onuIndex} · bacaan terakhir {jamWib(sel.capturedAt)} WIB
                  {sel.fresh ? "" : " · belum segar"}
                </DialogDescription>
              </DialogHeader>
              <ValueCards r={sel} />
              <div>
                <h3 className="text-sm font-semibold">
                  Tren {days === 1 ? "hari ini" : `${days} hari`} — suhu &amp; arus
                  <Info text="Arti: perubahan suhu/arus laser pelanggan ini. Sumber: snapshot Go 5 menit, rollup per jam untuk 30 hari. Tindakan: dua garis naik terus = laser menua." />
                </h3>
                <HealthTrend data={data} />
              </div>
              <ProofList proof={data.proof} />
              <div className="flex gap-2">
                <button type="button" onClick={() => setPopupOpen(false)} className="flex-1 rounded-md border px-3 py-2 text-sm font-medium hover:bg-secondary">
                  Tutup
                </button>
                <Link href="/app/redaman" className="flex-1 rounded-md bg-primary/15 px-3 py-2 text-center text-sm font-semibold text-primary hover:bg-primary/25">
                  Lihat Riwayat Redaman
                </Link>
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

// Bagian Kesehatan Optik di detail setiap pelanggan: sumber Go yang
// sama (parameter customer), bukan collector/API kedua.
export function CustomerOpticalHealthPanel({ customerId }: { customerId: string }) {
  const [days, setDays] = useState(7);
  const { data, error } = useHealth({ customer: customerId, days });
  const sel = data?.selected ?? null;
  return (
    <Card className="gap-2 py-3 shadow-2xs">
      <CardHeader className="px-3 pb-1 sm:px-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-semibold">
            Kesehatan Optik
            <Info text="Arti: kesehatan laser ONU pelanggan ini. Sumber: optical-diag HSGQ lewat backend Go, sama dengan halaman Kesehatan Optik. Tindakan: Rx kritis cek jalur, suhu/arus naik terus siapkan ganti ONU." />
          </h2>
          <div className="flex gap-1" aria-label="Rentang tren kesehatan optik">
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
          {sel
            ? `PON${sel.pon} · ONU ${sel.onuIndex} · bacaan terakhir ${jamWib(sel.capturedAt)} WIB${sel.fresh ? "" : " · belum segar"}`
            : "Suhu, tegangan, arus laser ONU pelanggan ini"}
        </p>
      </CardHeader>
      <CardContent className="flex flex-col gap-2 px-3 sm:px-4">
        {!data ? (
          error ? (
            <p className="text-xs text-muted-foreground">{error}</p>
          ) : (
            <div role="status" aria-busy="true" aria-label="Memuat kesehatan optik" className="space-y-2">
              <span className="skeleton-glossy block h-16 rounded-lg" aria-hidden="true" />
              <span className="skeleton-glossy block h-24 rounded-lg" aria-hidden="true" />
            </div>
          )
        ) : !sel ? (
          <p className="text-xs text-muted-foreground">
            Pelanggan ini belum terpetakan ke ONU OLT, jadi kesehatan optiknya belum terbaca.
          </p>
        ) : (
          <>
            <div className="flex items-center gap-2 text-xs">
              <LevelPill level={sel.level} />
              <span className="text-muted-foreground">Status dari Rx existing, ambang suhu/arus belum dikunci</span>
            </div>
            <ValueCards r={sel} />
            <HealthTrend data={data} />
            <ProofList proof={data.proof} />
            <Link href="/app/optik" className="text-xs font-semibold text-primary hover:underline">
              Buka halaman Kesehatan Optik semua pelanggan →
            </Link>
          </>
        )}
      </CardContent>
    </Card>
  );
}
