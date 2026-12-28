"use client";

// Cuaca header dashboard varian B (ACC pengguna 28 Des 2026):
// segmented 3 sel di kiri anomali+Live, klik membuka popover
// detail lengkap + radar zoom daerah Tunggal Jaya. Seluruh data
// real dari backend Go GET /api/v1/cuaca (BMKG adm4
// 17.06.03.2014 + frame radar RainViewer); Next hanya tampilan.
// Tidak ada polling loop di dashboard: ambil sekali saat tampil,
// ambil ulang saat popover dibuka bila data >5 menit, atau tombol
// segarkan. Data basi ditandai jamnya, gagal tampil gagal.

import dynamic from "next/dynamic";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { ChevronDown, ChevronUp, Droplets, Pause, Play, RefreshCw, X } from "lucide-react";
import { backendGet } from "@/lib/dashboard/backend-api";
import { cn } from "@/lib/utils";
import { RadarSweepIcon, WeatherIcon } from "./weather-icon";

const WeatherRadarMap = dynamic(
  () => import("./weather-radar-map").then((m) => m.WeatherRadarMap),
  { ssr: false, loading: () => <div className="h-[420px] animate-pulse rounded-xl bg-muted sm:h-[500px]" /> },
);
const WeatherRadarInset = dynamic(
  () => import("./weather-radar-map").then((m) => m.WeatherRadarInset),
  { ssr: false, loading: () => <div className="h-[150px] animate-pulse rounded-xl bg-muted" /> },
);

interface Point {
  localDatetime: string;
  unix: number;
  tempC: number;
  cloudCoverPct: number | null;
  weatherCode: number;
  weatherDesc: string;
  weatherDescEn: string;
  windDirDeg: number | null;
  windFrom: string;
  windTo: string;
  windKmh: number | null;
  humidityPct: number | null;
  visibilityM: number | null;
  visibilityText: string | null;
}

interface CuacaData {
  generatedAt: number;
  fetchedAt: number;
  stale: boolean;
  source: string;
  analysisDate: string;
  location: {
    adm4: string;
    desa: string;
    kecamatan: string;
    kotkab: string;
    provinsi: string;
    lat: number;
    lon: number;
    timezone: string;
  };
  points: Point[];
  nearestIndex: number;
  radar: {
    generatedAt: number;
    host: string;
    frames: { unix: number; path: string }[];
    stale: boolean;
    error?: string;
  };
}

const jam = (unix: number) =>
  new Intl.DateTimeFormat("id-ID", {
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Asia/Jakarta",
  })
    .format(new Date(unix * 1000))
    .replace(":", ".");
const jamPenuh = (unix: number) =>
  new Intl.DateTimeFormat("id-ID", {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Asia/Jakarta",
  }).format(new Date(unix * 1000));
const angka = (v: number | null | undefined, satuan = "") =>
  v === null || v === undefined
    ? "—"
    : `${String(Math.round(v * 10) / 10).replace(".", ",")}${satuan}`;
const arahId: Record<string, string> = {
  N: "Utara", NE: "Timur Laut", E: "Timur", SE: "Tenggara",
  S: "Selatan", SW: "Barat Daya", W: "Barat", NW: "Barat Laut",
};
const hourOf = (p: Point) => Number(p.localDatetime.slice(11, 13));

export function WeatherHeader() {
  const [data, setData] = useState<CuacaData | null>(null);
  const [error, setError] = useState(false);
  const [open, setOpen] = useState(false);
  const [frameIdx, setFrameIdx] = useState<number | null>(null);
  const [playing, setPlaying] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const loadingRef = useRef(false);

  const load = useCallback(async () => {
    if (loadingRef.current) return;
    loadingRef.current = true;
    try {
      const d = await backendGet<CuacaData>("/api/v1/cuaca");
      setData(d);
      setError(false);
      setFrameIdx(d.radar.frames.length > 0 ? d.radar.frames.length - 1 : null);
    } catch {
      setError(true);
    } finally {
      loadingRef.current = false;
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    const onClick = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("mousedown", onClick);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("mousedown", onClick);
    };
  }, [open]);

  const frames = data?.radar.frames ?? [];
  useEffect(() => {
    if (!open || !playing || frames.length < 2) return;
    const id = setInterval(
      () => setFrameIdx((i) => ((i ?? frames.length - 1) + 1) % frames.length),
      700,
    );
    return () => clearInterval(id);
  }, [open, playing, frames.length]);

  const toggle = () => {
    const next = !open;
    setOpen(next);
    if (next && data && Date.now() / 1000 - data.fetchedAt > 300) void load();
    if (next && !data) void load();
  };

  if (!data) {
    return error ? (
      <button
        type="button"
        onClick={() => void load()}
        className="inline-flex items-center gap-1.5 rounded-full border border-border/60 bg-muted/20 px-2 py-0.5 text-[11px] whitespace-nowrap text-muted-foreground hover:underline"
      >
        Cuaca gagal dimuat · coba lagi
      </button>
    ) : (
      <span
        role="status"
        aria-label="Memuat cuaca Tunggal Jaya"
        className="inline-block h-[22px] w-56 animate-pulse rounded-full bg-muted"
      />
    );
  }

  const near = data.points[data.nearestIndex] ?? data.points[0];
  const next = data.points[data.nearestIndex + 1];
  const frame = frameIdx !== null ? frames[frameIdx] : undefined;
  const lastFrame = frames[frames.length - 1];

  return (
    <div ref={rootRef} className="relative">
      <button
        type="button"
        onClick={toggle}
        aria-expanded={open}
        aria-haspopup="dialog"
        data-testid="weather-header"
        aria-label={`Cuaca Tunggal Jaya ${Math.round(near.tempC)} derajat ${near.weatherDesc}. Buka detail cuaca dan radar`}
        className={cn(
          "inline-flex items-stretch overflow-hidden rounded-xl border bg-muted/20 text-[11px] whitespace-nowrap backdrop-blur-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50",
          open ? "border-success shadow-[0_0_0_3px] shadow-success/15" : "border-border/60",
        )}
      >
        <span className="flex items-center gap-1.5 px-2 py-0.5">
          <WeatherIcon code={near.weatherCode} hour={hourOf(near)} size={20} />
          <b className="text-[13px]">{Math.round(near.tempC)}°C</b>
          <span>{near.weatherDesc}</span>
          {data.stale && (
            <span className="rounded border border-warning/50 bg-warning/10 px-1 text-[10px] text-warning">
              basi {jam(data.fetchedAt)}
            </span>
          )}
        </span>
        <span className="hidden items-center gap-1.5 border-l border-border/60 px-2 py-0.5 md:flex">
          <Droplets className="size-3.5 text-success" aria-hidden="true" />
          {angka(near.humidityPct, "%")}
          <span className="text-muted-foreground">
            · angin {angka(near.windKmh)} km/jam {near.windFrom}
          </span>
        </span>
        <span className="hidden items-center gap-1.5 border-l border-border/60 px-2 py-0.5 lg:flex">
          <RadarSweepIcon size={18} />
          Radar <b>{lastFrame ? jam(lastFrame.unix) : "—"}</b>
          {next && (
            <>
              <span className="text-muted-foreground">·</span>
              <WeatherIcon code={next.weatherCode} hour={hourOf(next)} size={18} />
              <span className="text-muted-foreground">
                {jam(next.unix)} {next.weatherDesc}
              </span>
            </>
          )}
          {open ? (
            <ChevronUp className="size-3.5 text-muted-foreground" aria-hidden="true" />
          ) : (
            <ChevronDown className="size-3.5 text-muted-foreground" aria-hidden="true" />
          )}
        </span>
        <span className="flex items-center px-1.5 lg:hidden">
          {open ? (
            <ChevronUp className="size-3.5 text-muted-foreground" aria-hidden="true" />
          ) : (
            <ChevronDown className="size-3.5 text-muted-foreground" aria-hidden="true" />
          )}
        </span>
      </button>

      {open && (
        <WeatherPopover
          data={data}
          frameIdx={frameIdx}
          setFrameIdx={setFrameIdx}
          playing={playing}
          setPlaying={setPlaying}
          frameLabel={frame ? jam(frame.unix) : "—"}
          onClose={() => setOpen(false)}
          onRefresh={() => void load()}
        />
      )}
    </div>
  );
}

function WeatherPopover({
  data,
  frameIdx,
  setFrameIdx,
  playing,
  setPlaying,
  frameLabel,
  onClose,
  onRefresh,
}: {
  data: CuacaData;
  frameIdx: number | null;
  setFrameIdx: (i: number) => void;
  playing: boolean;
  setPlaying: (b: boolean) => void;
  frameLabel: string;
  onClose: () => void;
  onRefresh: () => void;
}) {
  const near = data.points[data.nearestIndex] ?? data.points[0];
  const next = data.points[data.nearestIndex + 1];
  const frames = data.radar.frames;
  const frame = frameIdx !== null ? frames[frameIdx] : undefined;
  const chartPoints = data.points.slice(data.nearestIndex, data.nearestIndex + 9);

  const days = useMemo(() => {
    const map = new Map<string, Point[]>();
    for (const p of data.points.slice(data.nearestIndex)) {
      const key = p.localDatetime.slice(0, 10);
      map.set(key, [...(map.get(key) ?? []), p]);
    }
    return [...map.entries()].slice(0, 3);
  }, [data]);

  const impact = useMemo(() => {
    const pts = data.points.slice(data.nearestIndex);
    const maxWind = Math.max(...pts.map((p) => p.windKmh ?? 0));
    const maxHu = Math.max(...pts.map((p) => p.humidityPct ?? 0));
    const thunder = pts.some((p) => [17, 95, 99].includes(p.weatherCode));
    const heavy = pts.some((p) => p.weatherCode === 65);
    const rain = pts.filter((p) => [60, 61, 63, 65, 95, 99].includes(p.weatherCode)).length;
    return { maxWind, maxHu, thunder, heavy, rain, total: pts.length };
  }, [data]);

  const tiles: [string, string, string][] = [
    ["Suhu", `${Math.round(near.tempC)}°C`, next ? `titik berikut ${jam(next.unix)} ${Math.round(next.tempC)}°C` : "—"],
    ["Kelembapan", angka(near.humidityPct, "%"), next ? `berikutnya ${angka(next.humidityPct, "%")}` : "—"],
    ["Tutupan awan", angka(near.cloudCoverPct, "%"), "bagian langit tertutup awan"],
    [
      "Angin",
      `${angka(near.windKmh)} km/jam`,
      `dari ${arahId[near.windFrom] ?? near.windFrom}${near.windDirDeg !== null ? ` ${Math.round(near.windDirDeg)}°` : ""} → ${arahId[near.windTo] ?? near.windTo}`,
    ],
    [
      "Jarak pandang",
      near.visibilityM === null ? "—" : angka(near.visibilityM, " m"),
      near.visibilityText ?? "tidak dikirim BMKG untuk titik ini, tidak dikarang",
    ],
    ["Kode cuaca", String(near.weatherCode), `${near.weatherDesc} · ${near.weatherDescEn}`],
    [
      "Titik berikutnya",
      next ? `${jam(next.unix)} · ${Math.round(next.tempC)}°C` : "—",
      next ? `${next.weatherDesc} · kelembapan ${angka(next.humidityPct, "%")}` : "—",
    ],
    [
      "Radar terakhir",
      frames.length ? `${jam(frames[frames.length - 1].unix)} WIB` : "—",
      data.radar.error ?? "frame baru tiap ±10 menit",
    ],
  ];

  return (
    <div
      role="dialog"
      aria-label="Detail cuaca dan radar Tunggal Jaya"
      data-testid="weather-popover"
      className="fixed inset-2 z-[1300] overflow-y-auto rounded-2xl border border-border bg-popover p-4 text-popover-foreground shadow-2xl sm:inset-auto sm:top-[76px] sm:right-4 sm:max-h-[calc(100vh-92px)] sm:w-[min(880px,calc(100vw-2rem))] sm:p-5"
    >
      <div className="flex items-start gap-4">
        <div>
          <h2 className="text-xl font-bold sm:text-2xl">Cuaca {data.location.desa}</h2>
          <p className="mt-1 text-sm text-muted-foreground">
            {data.location.kecamatan} · {data.location.kotkab} · {data.location.provinsi}
            <br />
            Koordinat BMKG {data.location.lat.toFixed(5).replace(".", ",")} ·{" "}
            {data.location.lon.toFixed(5).replace(".", ",")} · kode wilayah {data.location.adm4}
          </p>
        </div>
        <div className="ml-auto text-right text-[13px] leading-relaxed text-muted-foreground">
          <b className="text-success">Sumber prakiraan: {data.source}</b>
          <br />
          Analisis {data.analysisDate.replace("T", " ").slice(0, 16)} WIB
          <br />
          Diambil {jamPenuh(data.fetchedAt)} WIB{data.stale ? " · DATA BASI" : ""}
        </div>
        <button
          type="button"
          onClick={onRefresh}
          aria-label="Segarkan cuaca"
          title="Segarkan"
          className="grid size-[34px] shrink-0 place-items-center rounded-full border border-border"
        >
          <RefreshCw className="size-4" aria-hidden="true" />
        </button>
        <button
          type="button"
          onClick={onClose}
          aria-label="Tutup detail cuaca"
          className="grid size-[34px] shrink-0 place-items-center rounded-full border border-border"
        >
          <X className="size-4" aria-hidden="true" />
        </button>
      </div>

      <h3 className="mt-5 mb-2.5 text-sm font-bold tracking-[0.14em] text-success uppercase">
        Kondisi titik terdekat{" "}
        <span className="font-normal tracking-normal text-muted-foreground normal-case">
          — titik BMKG {jam(near.unix)} WIB
        </span>
      </h3>
      <div className="grid gap-3 lg:grid-cols-[280px_1fr]">
        <div className="flex flex-col items-center rounded-xl border border-border bg-muted/20 p-4 text-center">
          <WeatherIcon code={near.weatherCode} hour={hourOf(near)} size={92} label={near.weatherDesc} />
          <div className="text-[56px] leading-none font-extrabold">{Math.round(near.tempC)}°C</div>
          <div className="mt-1 text-xl font-bold">{near.weatherDesc}</div>
          <div className="mt-2 text-[13px] text-muted-foreground">
            Titik BMKG {near.localDatetime.slice(0, 16)} WIB
            <br />
            kode cuaca {near.weatherCode} · {near.weatherDescEn}
          </div>
        </div>
        <div className="grid grid-cols-2 gap-2.5 xl:grid-cols-4">
          {tiles.map(([k, v, d]) => (
            <div key={k} className="rounded-xl border border-border bg-muted/20 px-3.5 py-3">
              <div className="text-xs tracking-wide text-muted-foreground uppercase">{k}</div>
              <div className="mt-1 text-xl font-bold">{v}</div>
              <div className="mt-0.5 text-[13px] text-muted-foreground">{d}</div>
            </div>
          ))}
        </div>
      </div>

      <div className="mt-3 flex items-center gap-3 rounded-xl border border-warning/50 bg-warning/10 px-4 py-2.5 text-[15px] text-warning">
        <WeatherIcon code={near.weatherCode} hour={hourOf(near)} size={34} />
        <span>
          <b>
            {impact.rain} dari {impact.total} titik prakiraan berikutnya hujan
          </b>{" "}
          — kelembapan maksimum {angka(impact.maxHu, "%")}, angin maksimum{" "}
          {angka(impact.maxWind)} km/jam
          {impact.thunder ? ", ada petir di prakiraan" : ", tidak ada petir di prakiraan"}
          {impact.heavy ? ", ada hujan lebat" : ""}.
        </span>
      </div>

      <h3 className="mt-5 mb-2.5 text-sm font-bold tracking-[0.14em] text-success uppercase">
        Grafik 24 jam{" "}
        <span className="font-normal tracking-normal text-muted-foreground normal-case">
          — titik BMKG apa adanya
        </span>
      </h3>
      <WeatherChart points={chartPoints} />

      <h3 className="mt-5 mb-2.5 text-sm font-bold tracking-[0.14em] text-success uppercase">
        Prakiraan 3 hari{" "}
        <span className="font-normal tracking-normal text-muted-foreground normal-case">
          — semua titik BMKG, ikon bergerak per kondisi
        </span>
      </h3>
      <div className="grid gap-3 lg:grid-cols-3">
        {days.map(([date, pts]) => {
          const temps = pts.map((p) => p.tempC);
          const hus = pts.map((p) => p.humidityPct ?? 0);
          const label = new Intl.DateTimeFormat("id-ID", {
            weekday: "long",
            day: "numeric",
            month: "short",
            timeZone: "Asia/Jakarta",
          }).format(new Date(pts[0].unix * 1000));
          return (
            <div key={date} className="rounded-xl border border-border bg-muted/20 p-4">
              <h4 className="font-bold">{label}</h4>
              <p className="mt-1 mb-2 text-[13px] text-muted-foreground">
                Suhu{" "}
                <b className="text-foreground">
                  {Math.round(Math.min(...temps))}–{Math.round(Math.max(...temps))}°C
                </b>{" "}
                · kelembapan {Math.round(Math.min(...hus))}–{Math.round(Math.max(...hus))}% ·
                angin maks {angka(Math.max(...pts.map((p) => p.windKmh ?? 0)))} km/jam
              </p>
              {pts.map((p) => (
                <div
                  key={p.unix}
                  className="flex items-center gap-2 border-t border-border/50 py-1 text-[13px]"
                >
                  <span className="w-12 text-muted-foreground">{jam(p.unix)}</span>
                  <WeatherIcon code={p.weatherCode} hour={hourOf(p)} size={28} />
                  <span className="flex-1">{p.weatherDesc}</span>
                  <b className="w-10 text-right">{Math.round(p.tempC)}°</b>
                  <span className="w-14 text-right text-muted-foreground">
                    💧 {angka(p.humidityPct, "%")}
                  </span>
                </div>
              ))}
            </div>
          );
        })}
      </div>

      <h3 className="mt-5 mb-2.5 text-sm font-bold tracking-[0.14em] text-success uppercase">
        Radar hujan — zoom daerah Tunggal Jaya{" "}
        <span className="font-normal tracking-normal text-muted-foreground normal-case">
          — cincin jarak 2,5 / 5 / 10 km dari desa
        </span>
      </h3>
      <div className="grid gap-4 xl:grid-cols-[1fr_420px]">
        <WeatherRadarMap
          lat={data.location.lat}
          lon={data.location.lon}
          radarHost={data.radar.host}
          framePath={frame?.path ?? null}
          frameLabel={frameLabel}
        />
        <div className="rounded-xl border border-border bg-muted/20 p-4">
          <h4 className="flex items-center gap-2.5 font-bold">
            <RadarSweepIcon size={30} /> Bacaan radar zoom desa
          </h4>
          <p className="mt-2.5 text-sm leading-relaxed text-muted-foreground">
            Frame{" "}
            <b className="text-foreground">
              {frames.length ? `${jam(frames[0].unix)}–${jam(frames[frames.length - 1].unix)} WIB` : "—"}
            </b>
            {data.radar.stale ? " (frame terakhir, gagal memuat yang baru)" : ""}. Warna di peta
            adalah sel hujan asli dari frame itu; putar untuk melihat sel mendekat atau menjauh
            dari cincin 10 km Tunggal Jaya.
          </p>
          <p className="mt-2 text-sm leading-relaxed text-muted-foreground">
            Prakiraan BMKG titik terdekat <b className="text-foreground">{near.weatherDesc}</b>{" "}
            {jam(near.unix)} WIB — bandingkan dengan sel radar pada frame {frameLabel} WIB.
          </p>
          <div className="mt-4 flex items-center gap-3">
            <button
              type="button"
              aria-label={playing ? "Jeda putar radar" : "Putar frame radar"}
              onClick={() => setPlaying(!playing)}
              className="grid size-[42px] shrink-0 place-items-center rounded-full bg-success font-black text-black"
            >
              {playing ? (
                <Pause className="size-4" aria-hidden="true" />
              ) : (
                <Play className="size-4" aria-hidden="true" />
              )}
            </button>
            <div className="flex-1">
              <input
                type="range"
                aria-label="Frame radar"
                min={0}
                max={Math.max(frames.length - 1, 0)}
                value={frameIdx ?? 0}
                onChange={(e) => {
                  setPlaying(false);
                  setFrameIdx(Number(e.target.value));
                }}
                className="w-full accent-success"
              />
              <div className="flex justify-between text-[11px] text-muted-foreground">
                <span>{frames.length ? jam(frames[0].unix) : "—"}</span>
                <span>{frameLabel} WIB</span>
                <span>{frames.length ? jam(frames[frames.length - 1].unix) : "—"}</span>
              </div>
            </div>
          </div>
          <div className="mt-4">
            <div
              className="h-[11px] rounded-full"
              style={{
                background:
                  "linear-gradient(90deg,#35d05a,#a3d635,#f5c04e,#f08c2e,#e5484d,#b45ce0)",
              }}
            />
            <div className="mt-1.5 flex justify-between text-xs text-muted-foreground">
              <span>Ringan</span>
              <span>Sedang</span>
              <span>Lebat</span>
              <span>Ekstrem</span>
            </div>
          </div>
          <div className="mt-4">
            <WeatherRadarInset
              lat={data.location.lat}
              lon={data.location.lon}
              radarHost={data.radar.host}
              framePath={frame?.path ?? null}
              frameLabel={frameLabel}
            />
          </div>
          <p className="mt-3 text-[13px] text-muted-foreground">
            Zoom + memperbesar peta desa, − kembali ke konteks kabupaten. Resolusi sel radar
            terbatas, zoom dekat tidak mengarang detail hujan per rumah.
          </p>
        </div>
      </div>

      <div className="mt-3 rounded-xl border border-success/40 bg-success/10 px-4 py-3 text-sm leading-relaxed">
        <b className="text-success">Dampak operasional NOC:</b>{" "}
        {impact.rain > 0
          ? `hujan di ${impact.rain} titik prakiraan + kelembapan maks ${angka(impact.maxHu, "%")} — pantau redaman feeder/ODP dan pelanggan putus-nyambung, terutama jalur yang sudah lemah.`
          : "tidak ada hujan di titik prakiraan berikutnya — pantauan redaman feeder/ODP seperti biasa."}{" "}
        Angin maksimum {angka(impact.maxWind)} km/jam
        {impact.thunder
          ? " dan ada petir: siaga gangguan listrik/spaneng."
          : ", tidak ada petir di prakiraan."}{" "}
        <span className="text-muted-foreground">[Fakta BMKG + penilaian operasional]</span>
      </div>

      <p className="mt-4 border-t border-border pt-3 text-[13px] leading-relaxed text-muted-foreground">
        <b className="text-foreground">Data basi/gagal:</b> tampil data terakhir + jam
        analisis/frame, tidak mengarang kondisi. <b className="text-foreground">Di HP:</b>{" "}
        popover layar penuh, urutan sama, peta bisa digeser + cubit zoom.{" "}
        <b className="text-foreground">Atribusi:</b> prakiraan BMKG, peta OpenStreetMap, tile
        radar RainViewer.
      </p>
    </div>
  );
}

function WeatherChart({ points }: { points: Point[] }) {
  const W = 1196;
  const H = 190;
  const P = 44;
  const series = [
    { data: points.map((p) => p.tempC), color: "#f5c04e", min: 20, max: 34, unit: "°", dy: 22 },
    {
      data: points.map((p) => p.humidityPct ?? 0),
      color: "#2dd4bf",
      min: 60,
      max: 105,
      unit: "%",
      dy: -10,
    },
    {
      data: points.map((p) => p.cloudCoverPct ?? 0),
      color: "#aeb8ae",
      min: 0,
      max: 105,
      unit: "%",
      dy: -10,
    },
  ];
  const x = (i: number) => P + (i * (W - 2 * P)) / Math.max(points.length - 1, 1);
  return (
    <div className="overflow-x-auto rounded-xl border border-border bg-muted/20 px-4 pt-3 pb-1">
      <div className="mb-1 flex gap-5 text-[13px]">
        <span>
          <i className="mr-1.5 inline-block h-1 w-5 rounded bg-[#f5c04e] align-middle" />
          Suhu °C
        </span>
        <span>
          <i className="mr-1.5 inline-block h-1 w-5 rounded bg-[#2dd4bf] align-middle" />
          Kelembapan %
        </span>
        <span>
          <i className="mr-1.5 inline-block h-1 w-5 rounded bg-[#aeb8ae] align-middle" />
          Tutupan awan %
        </span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="min-w-[720px] w-full" role="img" aria-label="Grafik suhu, kelembapan, dan tutupan awan 24 jam">
        {[0, 1, 2, 3].map((i) => (
          <line key={i} x1={P} y1={18 + i * 42} x2={W - P} y2={18 + i * 42} stroke="#2a322a" />
        ))}
        {series.map((s) => {
          const pts = s.data.map(
            (v, i) => [x(i), 18 + ((s.max - v) / (s.max - s.min)) * 126] as const,
          );
          return (
            <g key={s.color}>
              <polyline
                points={pts.map((p) => p.join(",")).join(" ")}
                fill="none"
                stroke={s.color}
                strokeWidth="3"
                strokeLinejoin="round"
                strokeLinecap="round"
              />
              {pts.map((p, i) => (
                <g key={i}>
                  <circle cx={p[0]} cy={p[1]} r="4" fill={s.color} />
                  <text
                    x={p[0]}
                    y={p[1] + s.dy}
                    fill={s.color}
                    fontSize="13"
                    fontWeight="700"
                    textAnchor="middle"
                  >
                    {Math.round(s.data[i])}
                    {s.unit}
                  </text>
                </g>
              ))}
            </g>
          );
        })}
        {points.map((p, i) => (
          <text key={p.unix} x={x(i)} y="176" fill="#9aa79c" fontSize="13" textAnchor="middle">
            {jam(p.unix)}
          </text>
        ))}
      </svg>
    </div>
  );
}
