"use client";

import React, { useEffect, useState, useRef, useCallback } from "react";
import { Layers } from "lucide-react";
import type {
  VlanPonTrafficItem,
  VlanPonTrafficSummary,
} from "@/services/vlan-traffic.service";
import { RangePicker } from "@/components/dashboard/range-picker";
import type { TrafficRangeId } from "@/lib/dashboard/ranges";
import { useDashboardStore } from "@/lib/dashboard/store";
import {
  buildLiveVlanSummary,
  seedVlanBuffer,
} from "@/lib/dashboard/vlan-live";
import { backendGet } from "@/lib/dashboard/backend-api";
import type { VlanHistory } from "@/lib/dashboard/telemetry";
import {
  evaluateTrafficStaleness,
  staleMessage,
  staleShortLabel,
} from "@/lib/dashboard/staleness";
interface VlanPonTrafficBoardProps {
  onSelectPon?: (vlan: VlanPonTrafficItem) => void;
  selectedVlanName?: string;
}

// Live: laju per detik didorong backend Go lewat telemetri (tanpa polling). Rentang
// histori: dibaca sekali dari arsip saat rentang dipilih.
export function VlanPonTrafficBoard({
  onSelectPon,
  selectedVlanName,
}: VlanPonTrafficBoardProps) {
  const [live, setLive] = useState<VlanPonTrafficSummary | null>(null);
  // Cadangan API: telemetri WebSocket bisa belum tersambung (kartu PON kosong
  // padahal /api/traffic/vlans punya 6 PON real). API dipakai sampai telemetri masuk.
  const [fallback, setFallback] = useState<VlanPonTrafficSummary | null>(null);
  const [archive, setArchive] = useState<{
    range: TrafficRangeId;
    data: VlanPonTrafficSummary;
  } | null>(null);
  const [range, setRange] = useState<TrafficRangeId>("live");
  const router = useDashboardStore((s) => s.telemetry?.routers[0]);
  const connection = useDashboardStore((s) => s.connection);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [lastVlanReceivedAt, setLastVlanReceivedAt] = useState<number | null>(
    null,
  );

  useEffect(() => {
    if (range !== "live") return;
    const interval = setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 1000);
    return () => clearInterval(interval);
  }, [range]);

  const latestVlanTime =
    live?.items.reduce(
      (max, item) => Math.max(max, item.series.at(-1)?.timestamp ?? 0),
      0,
    ) ?? 0;

  useEffect(() => {
    if (latestVlanTime > 0) {
      setLastVlanReceivedAt(Math.floor(Date.now() / 1000));
    }
  }, [latestVlanTime]);

  const staleness = evaluateTrafficStaleness({
    isLive: range === "live",
    lastDataReceivedAt: lastVlanReceivedAt,
    routerReachable: router?.reachable ?? true,
    feedLive: connection === "live",
    nowSec,
  });
  const isTrafficDown = staleness.isStale;
  const downLabel = staleness.cause ? staleShortLabel[staleness.cause] : "";
  const downMessage = staleness.cause
    ? staleMessage(
        staleness.cause,
        staleness.secondsSinceLastData,
        router?.lastError,
      )
    : "";
  const secondsSinceLastSample = staleness.secondsSinceLastData;
  useEffect(() => {
    const buffer = new Map<
      string,
      VlanPonTrafficSummary["items"][number]["series"]
    >();
    const apply = (
      telemetry: ReturnType<typeof useDashboardStore.getState>["telemetry"],
    ) => {
      if (telemetry)
        setLive(buildLiveVlanSummary(telemetry, buffer, Date.now()));
    };
    let cancelled = false;
    let unsubscribe = () => {};
    let seeded = false;
    let retryTimer: ReturnType<typeof setTimeout> | null = null;
    // Riwayat 5 menit dari backend; gagal sekali tidak boleh
    // skeleton selamanya: coba lagi tiap 10 detik sampai masuk.
    const seed = () => {
      backendGet<VlanHistory[]>("/api/v1/dashboard/vlans/history")
        .then((history) => {
          if (cancelled) return;
          seedVlanBuffer(buffer, history);
          seeded = true;
          apply(useDashboardStore.getState().telemetry);
        })
        .catch(() => {
          if (!cancelled && !seeded) retryTimer = setTimeout(seed, 10_000);
        });
    };
    seed();
    apply(useDashboardStore.getState().telemetry);
    unsubscribe = useDashboardStore.subscribe((state, previous) => {
      if (state.telemetry !== previous.telemetry) apply(state.telemetry);
    });
    return () => {
      cancelled = true;
      if (retryTimer) clearTimeout(retryTimer);
      unsubscribe();
    };
  }, []);

  useEffect(() => {
    let cancelled = false;
    const load = () => {
      fetch("/api/traffic/vlans?range=live", {
        signal: AbortSignal.timeout(8000),
      })
        .then((res) => (res.ok ? res.json() : null))
        .then((body: { ok?: boolean; data?: VlanPonTrafficSummary } | null) => {
          if (!cancelled && body?.ok && body.data?.items?.length)
            setFallback(body.data);
        })
        .catch(() => {});
    };
    load();
    const timer = setInterval(load, 5000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    if (range === "live") return;
    let cancelled = false;
    // Arsip dipoll berkala + timeout: gagal sekali tidak skeleton
    // selamanya, titik baru collector ikut masuk.
    const load = () => {
      fetch(`/api/traffic/vlans?range=${range}`, {
        signal: AbortSignal.timeout(8000),
      })
        .then((res) => (res.ok ? res.json() : null))
        .then((body: { ok?: boolean; data?: VlanPonTrafficSummary } | null) => {
          if (!cancelled && body?.ok && body.data)
            setArchive({ range, data: body.data });
        })
        .catch(() => {});
    };
    load();
    const timer = setInterval(load, 15_000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [range]);

  const hasRate = (d: VlanPonTrafficSummary | null) =>
    Boolean(d?.items?.some((i) => i.currentDownloadMbps !== null));
  const data =
    range === "live"
      ? hasRate(live)
        ? live
        : hasRate(fallback)
          ? fallback
          : live?.items?.length
            ? live
            : fallback
      : archive?.range === range
        ? archive.data
        : null;
  const loading = data === null;
  const handleRangeChange = (newRange: TrafficRangeId) => setRange(newRange);

  const items = data?.items ?? [];

  return (
    <div className="mt-1.5 pt-1.5 border-t border-border">
      {/* HEADER SECTION: SINKRON DENGAN TEMA UTAMA DASHBOARD */}
      <div className="flex flex-col gap-1 mb-1.5">
        <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
          {/* Judul & Badge */}
          <div className="flex items-center gap-2">
            <Layers className="w-2.5 h-2.5 text-emerald-500 shrink-0" />
            <div className="flex flex-wrap items-center gap-2">
              <div>
                <h2 className="text-[11px] sm:text-xs font-bold text-foreground leading-tight">
                  Trafik Jalur
                </h2>
                <p className="text-[9px] text-muted-foreground leading-tight">
                  Per jalur PON · Mbps per detik
                </p>
              </div>
              {range === "live" &&
                (isTrafficDown ? (
                  <span
                    data-testid="vlan-rto-badge"
                    className="flex items-center gap-1 px-2 py-0.5 rounded bg-rose-950/80 border border-rose-500/50 text-[9px] font-mono text-rose-300 font-semibold animate-pulse"
                    title={downMessage}
                  >
                    <span className="w-1.5 h-1.5 rounded-full bg-rose-400 animate-ping" />
                    {downLabel} ({secondsSinceLastSample}s)
                  </span>
                ) : null)}
            </div>
          </div>

          {/* RangePicker & Refresh */}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 shrink-0 self-start sm:self-auto">
            <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
              <span aria-hidden="true" className="w-4 border-t-[2.5px] border-solid rounded-full border-emerald-500" />
              Download
            </span>
            <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
              <span aria-hidden="true" className="w-4 border-t-[2.5px] border-solid rounded-full border-amber-400" />
              Upload
            </span>
            <RangePicker value={range} onChange={handleRangeChange} />
          </div>
        </div>

        {/* Baris Ringkasan Status */}
        <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 px-2 py-1 rounded bg-muted/40 border border-border text-[9px] sm:text-[10px] font-mono [&_span]:whitespace-nowrap">
          {isTrafficDown ? (
            <div className="flex items-center gap-1.5 text-rose-400 font-medium">
              <span className="w-2 h-2 rounded-full bg-rose-500 animate-ping shrink-0" />
              <span>Trafik terhenti: {downMessage}</span>
            </div>
          ) : null}
          <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-muted-foreground">
            <span>
              Aktif:{" "}
              <strong className="text-foreground">
                {data ? `${data.totalActivePon}/${items.length}` : "—"} PON
              </strong>
            </span>
            <span className="text-zinc-700">•</span>
            <span>
              ONU:{" "}
              <strong className="text-foreground">
                {data?.totalOnuOnline ?? "—"}
              </strong>
            </span>
            <span className="text-zinc-700">•</span>
            <span>
              Total DL:{" "}
              <strong className="text-emerald-500 font-bold font-mono">
                {data?.totalDownloadMbps != null
                  ? `${data.totalDownloadMbps.toFixed(1).replace(".", ",")} Mbps`
                  : "—"}
              </strong>
            </span>
            <span className="text-zinc-700">•</span>
            <span>
              UL:{" "}
              <strong className="text-amber-400 font-bold font-mono">
                {data?.totalUploadMbps != null
                  ? `${data.totalUploadMbps.toFixed(1).replace(".", ",")} Mbps`
                  : "—"}
              </strong>
            </span>
          </div>
        </div>
      </div>

      {/* GRID KARTU TRAFIK VLAN PER PON DENGAN PALET TENANG (SUBDUED) */}
      <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2 xl:grid-cols-3">
        {!loading && items.length === 0 ? (
          <p className="col-span-full py-4 text-center font-mono text-[10px] text-muted-foreground">
            {range === "live"
              ? "Belum ada PON terbaca dari router."
              : "Belum ada histori PON untuk rentang ini."}
          </p>
        ) : loading ? (
          Array.from({ length: 6 }).map((_, i) => (
            <div
              key={i}
              className="rounded-lg bg-muted/40 border border-border p-1.5 flex flex-col justify-between"
              aria-label={`Memuat trafik PON${i + 1}`}
            >
              <div className="mb-2 flex items-center justify-between">
                <span className="font-mono text-xs font-bold text-foreground">
                  PON{i + 1}
                </span>
              </div>
              <p className="mb-2 text-[11px] text-muted-foreground">
                Memuat data trafik PON{i + 1}…
              </p>
              <div className="h-4 bg-muted rounded w-1/3 mb-2 animate-pulse" />
              <div className="h-12 bg-muted rounded w-full mb-2" />
              <div className="h-28 bg-muted rounded w-full" />
            </div>
          ))
        ) : (
          items.map((item) => {
            const isSelected = selectedVlanName === item.vlanName;

            return (
              <VlanPonCard
                key={item.vlanName}
                item={item}
                range={range}
                isSelected={isSelected}
                isTrafficDown={isTrafficDown}
                downLabel={downLabel}
                onClick={() => onSelectPon?.(item)}
              />
            );
          })
        )}
      </div>
    </div>
  );
}

interface VlanPonCardProps {
  item: VlanPonTrafficItem;
  range: TrafficRangeId;
  isSelected?: boolean;
  isTrafficDown?: boolean;
  downLabel?: string;
  onClick?: () => void;
}

function VlanPonCard({
  item,
  isSelected,
  isTrafficDown = false,
  downLabel = "RTO",
  onClick,
}: VlanPonCardProps) {
  const isOnline = !isTrafficDown && item.running;
  // Data hover tidak ditampilkan di card: angka selalu nilai sekarang,
  // tanda titik+garis hover hanya di grafik.
  const currentDl = item.currentDownloadMbps;
  const currentUl = item.currentUploadMbps;

  return (
    <div
      onClick={onClick}
      className={`rounded-lg border p-1.5 flex flex-col justify-between transition-all cursor-pointer relative overflow-hidden group ${
        isSelected
          ? "border-primary/60 bg-card ring-1 ring-primary/40 shadow-xs"
          : "border-border bg-card hover:border-border/80 hover:bg-muted/30"
      }`}
    >
      {/* HEADER CARD: PON, VLAN ID, STATUS & OLT ONU COUNT */}
      <div className="flex flex-wrap items-center justify-between gap-1 mb-2">
        <div className="flex items-center gap-1.5">
          {isTrafficDown ? (
            <span
              className="w-1.5 h-1.5 rounded-full bg-rose-500 animate-pulse shrink-0"
              title={downLabel}
            />
          ) : isOnline ? (
            <span className="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse shrink-0" />
          ) : (
            <span className="w-1.5 h-1.5 rounded-full bg-zinc-600 shrink-0" />
          )}
          <span className="font-bold text-foreground text-xs font-mono tracking-tight">
            {item.ponName}
          </span>
          {isTrafficDown && (
            <span className="px-1.5 py-0.2 rounded bg-rose-950/80 border border-rose-500/50 text-[8.5px] font-mono text-rose-300 font-semibold animate-pulse">
              {downLabel}
            </span>
          )}
          {isSelected && (
            <span className="px-1.5 py-0.5 rounded bg-emerald-950/60 border border-emerald-500/50 text-[8.5px] font-mono text-emerald-500 font-semibold">
              Fokus
            </span>
          )}
        </div>

        <div className="flex items-center gap-1.5 font-mono text-[9px]">
          <span className="px-1.5 py-0.5 rounded bg-muted border border-border text-foreground">
            {item.onuCount} ONU
          </span>
          {item.rxPowerDbm !== null && (
            <span className="px-1.5 py-0.5 rounded bg-muted border border-border text-muted-foreground">
              {item.rxPowerDbm.toFixed(1).replace(".", ",")} dBm
            </span>
          )}
        </div>
      </div>

      {/* ANGKA KECEPATAN: SINKRON DENGAN STATSGRID & TRAFFICCHART (--chart-1: SKY BLUE, --chart-2: ORANGE) */}
      <div className="grid grid-cols-2 gap-1 mb-1">
        {/* Download */}
        <div className="rounded p-1 border bg-muted/40 border-border">
          <div className="flex items-center justify-between text-[9px]">
            <span className="flex items-center gap-1.5 text-muted-foreground font-medium">
              <span
                aria-hidden="true"
                className={`w-3 border-t-[2.5px] border-solid rounded-full ${isTrafficDown ? "border-rose-400" : "border-emerald-500"}`}
              />
              {isTrafficDown ? `Download (${downLabel})` : "Download"}
            </span>
            <span className="font-mono text-muted-foreground text-[8.5px]">
              WIB
            </span>
          </div>
          <div className="mt-0.5 text-sm font-bold text-foreground font-mono tabular-nums leading-tight">
            {currentDl !== null ? (
              <>
                {currentDl.toFixed(1).replace(".", ",")}{" "}
                <span className="text-[10px] text-muted-foreground font-normal">
                  Mbps
                </span>
              </>
            ) : (
              "—"
            )}
          </div>
          <div className="flex items-center justify-between gap-1 whitespace-nowrap text-[8px] font-mono text-muted-foreground mt-1 pt-0.5 border-t border-border">
            <span>
              Puncak:{" "}
              <strong className="text-foreground/90 font-mono">
                {item.peakDownloadMbps !== null
                  ? item.peakDownloadMbps.toFixed(1).replace(".", ",")
                  : "—"}
              </strong>
            </span>
            <span>
              Rata:{" "}
              <strong className="text-muted-foreground font-mono">
                {item.avgDownloadMbps !== null
                  ? item.avgDownloadMbps.toFixed(1).replace(".", ",")
                  : "—"}
              </strong>
            </span>
          </div>
        </div>

        {/* Upload */}
        <div className="rounded p-1 border bg-muted/40 border-border">
          <div className="flex items-center justify-between text-[9px]">
            <span className="flex items-center gap-1.5 text-muted-foreground font-medium">
              <span
                aria-hidden="true"
                className={`w-3 border-t-[2.5px] border-solid rounded-full ${isTrafficDown ? "border-rose-400" : "border-amber-400"}`}
              />
              {isTrafficDown ? `Upload (${downLabel})` : "Upload"}
            </span>
            <span className="font-mono text-muted-foreground text-[8.5px]">
              WIB
            </span>
          </div>
          <div className="mt-0.5 text-sm font-bold text-foreground font-mono tabular-nums leading-tight">
            {currentUl !== null ? (
              <>
                {currentUl.toFixed(1).replace(".", ",")}{" "}
                <span className="text-[10px] text-muted-foreground font-normal">
                  Mbps
                </span>
              </>
            ) : (
              "—"
            )}
          </div>
          <div className="flex items-center justify-between gap-1 whitespace-nowrap text-[8px] font-mono text-muted-foreground mt-1 pt-0.5 border-t border-border">
            <span>
              Puncak:{" "}
              <strong className="text-foreground/90 font-mono">
                {item.peakUploadMbps !== null
                  ? item.peakUploadMbps.toFixed(1).replace(".", ",")
                  : "—"}
              </strong>
            </span>
            <span>
              Rata:{" "}
              <strong className="text-muted-foreground font-mono">
                {item.avgUploadMbps !== null
                  ? item.avgUploadMbps.toFixed(1).replace(".", ",")
                  : "—"}
              </strong>
            </span>
          </div>
        </div>
      </div>

      {/* GRAFIK CANVAS AREA TRAFIK (BERSIH DENGAN BG #0c0e12 IDENTIK TRAFFICCHART) */}
      <div className="relative w-full h-[88px] bg-muted/20 rounded border border-border overflow-hidden">
        <VlanRichChart series={item.series} />
        {isTrafficDown && (
          <div className="absolute inset-0 bg-black/40 backdrop-blur-[1px] flex items-center justify-center pointer-events-none">
            <span className="px-2 py-0.5 rounded bg-rose-950/85 border border-rose-500/50 text-[8.5px] font-mono text-rose-300 font-semibold animate-pulse">
              {downLabel}
            </span>
          </div>
        )}
      </div>

      {/* FOOTER BAR: KETERANGAN BYTE & STATUS AKTIF */}
      <div className="mt-1.5 pt-1 border-t border-border flex items-center justify-between text-[9px] font-mono text-muted-foreground">
        <span className="truncate" title={item.rateReason || undefined}>
          {item.currentDownloadMbps === null && item.rateReason
            ? item.rateReason
            : item.txTotalBytes + item.rxTotalBytes > 0
              ? `Total: DL ${formatBytes(item.txTotalBytes)} • UL ${formatBytes(item.rxTotalBytes)}`
              : `${item.oltName || "OLT"}`}
        </span>
        <span
          className={
            isOnline
              ? "text-emerald-400 font-semibold uppercase"
              : "text-zinc-600 uppercase"
          }
        >
          {isOnline ? "Aktif" : "Standby"}
        </span>
      </div>
    </div>
  );
}

interface VlanRichChartProps {
  series: VlanPonTrafficItem["series"];
}

function VlanRichChart({ series }: VlanRichChartProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const containerRef = useRef<HTMLDivElement>(null);
  const hoveredIdxRef = useRef<number | null>(null);
  const [hovered, setHovered] = useState<{
    idx: number;
    x: number;
    w: number;
  } | null>(null);

  // Gambar kanvas berfitur lengkap sama dengan grafik uPlot halaman utama
  const renderCanvas = useCallback(() => {
    const canvas = canvasRef.current;
    if (!canvas || series.length === 0) return;

    const ctx = canvas.getContext("2d");
    if (!ctx) return;

    const dpr =
      typeof window !== "undefined" ? window.devicePixelRatio || 1 : 1;
    const width = canvas.clientWidth || 280;
    const height = canvas.clientHeight || 110;

    canvas.width = width * dpr;
    canvas.height = height * dpr;
    ctx.scale(dpr, dpr);

    // Bersihkan kanvas
    ctx.clearRect(0, 0, width, height);

    // Padding agar angka sumbu Y (kiri) dan label waktu sumbu X (bawah) terlihat jelas
    const padLeft = 24;
    const padRight = 8;
    const padTop = 8;
    const padBottom = 16;
    const plotW = width - padLeft - padRight;
    const plotH = height - padTop - padBottom;

    // Hitung batas nilai skala Y (dibatasi wajar tanpa spike)
    const maxDl = Math.max(...series.map((s) => s.downloadMbps), 0);
    const maxUl = Math.max(...series.map((s) => s.uploadMbps), 0);
    const peakVal = Math.max(maxDl, maxUl);
    const maxY = Math.max(15, Math.ceil((peakVal * 1.2) / 5) * 5);

    // 1. Grid Sumbu Y & Label Angka Mbps (Kiri): mulai dari 5, kelipatan rapi.
    const yStep = maxY <= 25 ? 5 : 10;
    const ySteps: number[] = [];
    for (let v = 5; v <= maxY; v += yStep) ySteps.push(v);
    ctx.strokeStyle = "#1e222a";
    ctx.fillStyle = "#71717a";
    ctx.font = "8px 'JetBrains Mono', Consolas, monospace";
    ctx.textAlign = "right";
    ctx.textBaseline = "middle";
    ctx.lineWidth = 1;

    ySteps.forEach((val) => {
      const y = padTop + plotH - (val / maxY) * plotH;
      ctx.beginPath();
      ctx.moveTo(padLeft, y);
      ctx.lineTo(width - padRight, y);
      ctx.stroke();
      ctx.fillText(val.toString(), padLeft - 4, y);
    });

    const n = series.length;
    if (n < 2) return;

    const getX = (i: number) => padLeft + (i / (n - 1)) * plotW;
    const getY = (val: number) => padTop + plotH - (val / maxY) * plotH;

    // 2. Grid Sumbu X & Label Waktu (Bawah) - Sinkron dengan tema uPlot
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    ctx.strokeStyle = "#1e222a";

    const labelIndices = [0, Math.floor(n / 2), n - 1];
    labelIndices.forEach((idx) => {
      const pt = series[idx];
      if (!pt) return;
      const x = getX(idx);
      const labelText = idx === n - 1 ? "Sekarang" : pt.timeLabel;
      const lx = Math.max(padLeft + 22, Math.min(width - padRight - 22, x));
      ctx.fillText(labelText, lx, padTop + plotH + 3);
    });

    // Jalur halus ala referensi: kurva kuadrat lewat titik tengah antar-sampel.
    const smoothPath = (value: (i: number) => number) => {
      ctx.beginPath();
      ctx.moveTo(getX(0), getY(value(0)));
      for (let i = 1; i < n; i++) {
        const mx = (getX(i - 1) + getX(i)) / 2;
        const my = (getY(value(i - 1)) + getY(value(i))) / 2;
        ctx.quadraticCurveTo(getX(i - 1), getY(value(i - 1)), mx, my);
      }
      ctx.lineTo(getX(n - 1), getY(value(n - 1)));
    };

    // 3. Download solid hijau + area bawah sangat tipis (tanpa gradasi)
    smoothPath((i) => series[i].downloadMbps);
    ctx.strokeStyle = "#10b981";
    ctx.lineWidth = 1.75;
    ctx.lineJoin = "round";
    ctx.stroke();
    ctx.lineTo(getX(n - 1), padTop + plotH);
    ctx.lineTo(getX(0), padTop + plotH);
    ctx.closePath();
    ctx.fillStyle = "rgba(16, 185, 129, 0.08)";
    ctx.fill();

    // 4. Upload garis solid utuh amber, tanpa area, tidak putus-putus
    smoothPath((i) => series[i].uploadMbps);
    ctx.save();
    ctx.setLineDash([]);
    ctx.strokeStyle = "#fbbf24";
    ctx.lineWidth = 2;
    ctx.lineJoin = "round";
    ctx.stroke();
    ctx.restore();

    // 5. Garis Crosshair & Titik Indikator saat Kursor Melayang (Hover)
    const hIdx = hoveredIdxRef.current;
    if (hIdx !== null && hIdx >= 0 && hIdx < n) {
      const hX = getX(hIdx);
      const hDlY = getY(series[hIdx].downloadMbps);
      const hUlY = getY(series[hIdx].uploadMbps);

      // Garis vertikal tipis solid ala referensi
      ctx.save();
      ctx.strokeStyle = "rgba(212, 212, 216, 0.55)";
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(hX, padTop);
      ctx.lineTo(hX, padTop + plotH);
      ctx.stroke();
      ctx.restore();

      // Titik penanda hover: lingkaran warna garis + ring putih, terlihat jelas.
      for (const [y, color] of [
        [hDlY, "#10b981"],
        [hUlY, "#fbbf24"],
      ] as const) {
        ctx.beginPath();
        ctx.arc(hX, y, 4.5, 0, Math.PI * 2);
        ctx.fillStyle = color;
        ctx.fill();
        ctx.lineWidth = 2;
        ctx.strokeStyle = "#fafafa";
        ctx.stroke();
      }
    }
  }, [series]);

  useEffect(() => {
    renderCanvas();
  }, [renderCanvas]);

  // Handle interaksi hover / pointer move untuk inspeksi titik
  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    if (!containerRef.current || series.length < 2) return;
    const rect = containerRef.current.getBoundingClientRect();
    const x = e.clientX - rect.left - 24; // offset padLeft
    const plotW = rect.width - 24 - 8;
    const ratio = Math.max(0, Math.min(1, x / plotW));
    const idx = Math.round(ratio * (series.length - 1));
    hoveredIdxRef.current = idx;
    setHovered({ idx, x: e.clientX - rect.left, w: rect.width });
    renderCanvas();
  };

  const handleMouseLeave = (e: React.PointerEvent<HTMLDivElement>) => {
    // Sentuh-tahan (HP): tooltip tetap sesudah jari diangkat sampai
    // titik lain dipilih; mouse keluar = hilang.
    if (e.pointerType !== "mouse") return;
    hoveredIdxRef.current = null;
    setHovered(null);
    renderCanvas();
  };
  const hoverPoint = hovered ? series[hovered.idx] : undefined;

  return (
    <div
      ref={containerRef}
      onPointerDown={handleMouseMove}
      onPointerMove={handleMouseMove}
      onPointerLeave={handleMouseLeave}
      className="relative w-full h-full cursor-crosshair touch-pan-y select-none"
      data-testid="pon-chart"
    >
      <canvas ref={canvasRef} className="w-full h-full block" />
      {hoverPoint && hovered && (
        <div
          data-testid="pon-tooltip"
          className="traffic-tip traffic-tip-sm"
          style={{
            top: 2,
            left: hovered.x > hovered.w / 2 ? undefined : hovered.x + 10,
            right:
              hovered.x > hovered.w / 2
                ? hovered.w - hovered.x + 10
                : undefined,
          }}
        >
          <div>Hari ini · {hoverPoint.timeLabel} WIB</div>
          <div className="traffic-tip-row">
            <span className="traffic-tip-dot" style={{ background: "#10b981" }} />
            <span>Download</span>
            <span className="traffic-tip-val">
              {hoverPoint.downloadMbps.toFixed(1).replace(".", ",")} Mbps
            </span>
          </div>
          <div className="traffic-tip-row">
            <span className="traffic-tip-dot" style={{ background: "#fbbf24" }} />
            <span>Upload</span>
            <span className="traffic-tip-val">
              {hoverPoint.uploadMbps.toFixed(1).replace(".", ",")} Mbps
            </span>
          </div>
        </div>
      )}
    </div>
  );
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  if (bytes >= 1e12) return `${(bytes / 1e12).toFixed(1).replace(".", ",")} TB`;
  if (bytes >= 1e9) return `${(bytes / 1e9).toFixed(1).replace(".", ",")} GB`;
  if (bytes >= 1e6) return `${(bytes / 1e6).toFixed(1).replace(".", ",")} MB`;
  if (bytes >= 1e3) return `${(bytes / 1e3).toFixed(1).replace(".", ",")} KB`;
  return `${bytes} B`;
}
