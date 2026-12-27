"use client";

import { useEffect, useMemo, useState } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import {
  Activity,
  AlertOctagon,
  AlertTriangle,
  ArrowUpFromLine,
  Ban,
  BellRing,
  Bot,
  CheckCheck,
  CircleCheck,
  Clock3,
  Headset,
  Hourglass,
  Inbox,
  MessagesSquare,
  ReceiptText,
  Reply,
  Send,
  ShieldAlert,
  Timer,
  TriangleAlert,
  Wallet,
  Cable,
  CheckCircle2,
  Cpu,
  DatabaseBackup,
  EthernetPort,
  Globe,
  MessageCircle,
  Radar,
  MapPin,
  Network,
  RadioTower,
  Receipt,
  Router,
  Server,
  Signal,
  User,
  Users,
  Wifi,
  WifiOff,
  XCircle,
  Zap,
} from "lucide-react";

import { useDashboardStore } from "@/lib/dashboard/store";
import { formatInteger, formatMbps } from "@/lib/dashboard/format";
import { incidentLabels } from "@/lib/dashboard/incidents";
import { classifyAlertCategory } from "@/lib/dashboard/alert-categories";
import { AlertCategoryBadge } from "./alert-category-badge";
import { Button } from "@/components/ui/button";
import { WeakSignalDialog } from "@/components/dashboard/weak-signal-dialog";
import { TrafficChart } from "@/components/dashboard/traffic-chart";
import { RangePicker } from "@/components/dashboard/range-picker";
import { IncidentList } from "@/components/dashboard/incident-list";
import {
  LiveStats,
  StatsGrid,
  useLiveIncidents,
  useTrafficHistory,
} from "@/components/dashboard/traffic-panel";
import {
  DEFAULT_RANGE,
  getRange,
  type TrafficRangeId,
} from "@/lib/dashboard/ranges";
import {
  evaluateTrafficStaleness,
  staleMessage,
} from "@/lib/dashboard/staleness";
import { VlanPonTrafficBoard } from "@/components/dashboard/vlan-pon-traffic-board";
import { useDashboardPanels, useRunsnetTagihan } from "@/lib/dashboard/panels";

// Peta Leaflet interaktif asli untuk sebaran pelanggan & ODP riil
const CustomerMap = dynamic(
  () => import("./customer-map").then((module) => module.CustomerMap),
  {
    ssr: false,
    loading: () => (
      <div
        className="h-[132px] skeleton-glossy sm:h-[150px] rounded-lg border border-border flex items-center justify-center text-muted-foreground font-mono text-[10px]"
        aria-hidden="true"
      >
        Memuat Peta Pelanggan &amp; ODP Riil...
      </div>
    ),
  },
);

const wibClock = new Intl.DateTimeFormat("id-ID", {
  hour12: false,
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  timeZone: "Asia/Jakarta",
});

const card =
  "min-w-0 overflow-hidden rounded-lg border border-border bg-card p-1.5 text-card-foreground shadow-xs";
const stat = "bg-muted/50 p-1 rounded border border-border text-foreground";
const dash = (value: number | null | undefined, suffix = "") =>
  value === null || value === undefined ? "—" : `${value}${suffix}`;

// Logo platform digambar vektor mengikuti logo aslinya (bentuk + warna merek),
// bukan chip huruf. Dipakai card Ping Platform & Downdetector.
function PlatformLogo({ id, name }: { id: string; name: string }) {
  const common = {
    viewBox: "0 0 24 24",
    className: "h-4 w-4 shrink-0",
    role: "img" as const,
    "aria-label": name,
  };
  switch (id) {
    case "google":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#fff" />
          <circle
            cx="12"
            cy="12"
            r="6.6"
            fill="none"
            strokeWidth="3.4"
            strokeDasharray="10.4 31.1"
            stroke="#ea4335"
            transform="rotate(-38 12 12)"
          />
          <circle
            cx="12"
            cy="12"
            r="6.6"
            fill="none"
            strokeWidth="3.4"
            strokeDasharray="10.4 31.1"
            stroke="#fbbc05"
            transform="rotate(52 12 12)"
          />
          <circle
            cx="12"
            cy="12"
            r="6.6"
            fill="none"
            strokeWidth="3.4"
            strokeDasharray="10.4 31.1"
            stroke="#34a853"
            transform="rotate(142 12 12)"
          />
          <circle
            cx="12"
            cy="12"
            r="6.6"
            fill="none"
            strokeWidth="3.4"
            strokeDasharray="10.4 31.1"
            stroke="#4285f4"
            transform="rotate(232 12 12)"
          />
          <rect x="11.6" y="10.6" width="7.6" height="3" fill="#4285f4" />
        </svg>
      );
    case "youtube":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#ff0033" />
          <polygon points="9.8,7.8 16.8,12 9.8,16.2" fill="#fff" />
        </svg>
      );
    case "facebook":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#1877f2" />
          <path
            d="M15.6 21v-7.2h2.4l.4-2.9h-2.8V9c0-.8.3-1.4 1.5-1.4h1.4V5c-.3 0-1.1-.1-2.1-.1-2.1 0-3.5 1.3-3.5 3.6v2.4H10.4v2.9h2.5V21h2.7z"
            fill="#fff"
          />
        </svg>
      );
    case "instagram":
      return (
        <svg {...common}>
          <defs>
            <linearGradient id="ig-grad" x1="0" y1="1" x2="1" y2="0">
              <stop offset="0" stopColor="#feda75" />
              <stop offset=".45" stopColor="#d62976" />
              <stop offset="1" stopColor="#4f5bd5" />
            </linearGradient>
          </defs>
          <rect width="24" height="24" rx="6" fill="url(#ig-grad)" />
          <rect
            x="5.2"
            y="5.2"
            width="13.6"
            height="13.6"
            rx="4"
            fill="none"
            stroke="#fff"
            strokeWidth="1.8"
          />
          <circle
            cx="12"
            cy="12"
            r="3.1"
            fill="none"
            stroke="#fff"
            strokeWidth="1.8"
          />
          <circle cx="16.6" cy="7.4" r="1.15" fill="#fff" />
        </svg>
      );
    case "tiktok": {
      const note =
        "M15.2 3c.4 2.4 2 4 4.3 4.4v2.7c-1.6 0-3-.5-4.3-1.4v6.1a5.3 5.3 0 1 1-5.3-5.3c.5 0 1 .1 1.5.2v2.8a2.5 2.5 0 1 0 1.8 2.3V3h2z";
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#000" />
          <path d={note} fill="#25f4ee" transform="translate(-.8 .5)" />
          <path d={note} fill="#fe2c55" transform="translate(.8 -.5)" />
          <path d={note} fill="#fff" />
        </svg>
      );
    }
    case "whatsapp":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#25d366" />
          <path
            d="M12 3.4a8.6 8.6 0 0 0-7.4 12.9L3.4 20.6l4.4-1.1A8.6 8.6 0 1 0 12 3.4z"
            fill="#fff"
          />
          <path
            d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6A19.79 19.79 0 0 1 2.08 4.18 2 2 0 0 1 4.06 2h3a2 2 0 0 1 2 1.72c.13.96.37 1.9.72 2.81a2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45c.91.35 1.85.59 2.81.72A2 2 0 0 1 22 16.92z"
            fill="#25d366"
            transform="translate(6.4 6.4) scale(.47)"
          />
        </svg>
      );
    case "telegram":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="12" fill="#229ed9" />
          <path
            d="M19.6 5.2 4.3 11.1c-.7.3-.7 1.4.1 1.6l3.9 1.2 1.5 4.7c.2.6 1 .8 1.5.3l2.2-2.1 4 3c.6.4 1.4.1 1.6-.6l2.4-12.4c.2-.9-.7-1.6-1.9-1.6zM9.4 13.2l8.7-5.5c.2-.1.4.2.2.3l-7.4 6.7-.3 3-1.2-4.5z"
            fill="#fff"
          />
        </svg>
      );
    case "x":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#000" />
          <path
            d="M4.2 3.5h3.3l4 5.5 4.7-5.5h3.4l-6.5 7.7 6.9 9.3h-3.3l-4.4-5.9-5.1 5.9H3.8l7-8.2-6.6-8.8z"
            fill="#fff"
          />
        </svg>
      );
    case "netflix":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#000" />
          <path d="M6 3.5h3.2v17H6zM14.8 3.5H18v17h-3.2z" fill="#b00610" />
          <path d="M6 3.5h3.2L18 20.5h-3.2z" fill="#e50914" />
        </svg>
      );
    case "spotify":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="12" fill="#1db954" />
          <g fill="none" stroke="#000" strokeLinecap="round">
            <path d="M5.4 9.4c4.4-1.3 9.2-1 13.2.9" strokeWidth="2" />
            <path d="M6.2 12.6c3.7-1.1 7.6-.8 11 .8" strokeWidth="1.8" />
            <path d="M7 15.6c3-.9 6.1-.7 8.9.6" strokeWidth="1.6" />
          </g>
        </svg>
      );
    case "discord":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#5865f2" />
          <path
            d="M6.2 5.6c3.9-1.8 7.7-1.8 11.6 0l1.6 10.2c-1.7 1.3-3.4 2.1-5 2.6l-.9-1.7c2-.6 2.9-1.2 2.9-1.2l-.7-.5c-2.6 1.2-5.2 1.2-7.8 0l-.7.5s.9.6 2.9 1.2l-.9 1.7c-1.6-.5-3.3-1.3-5-2.6L6.2 5.6z"
            fill="#fff"
          />
          <circle cx="9.3" cy="12.2" r="1.35" fill="#5865f2" />
          <circle cx="14.7" cy="12.2" r="1.35" fill="#5865f2" />
        </svg>
      );
    case "twitch":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#9146ff" />
          <path
            d="M6.5 3.5h12.5v9.7l-4.2 4.2h-3.9l-2.4 2.4H6v-3.4h.5V3.5z"
            fill="#fff"
          />
          <rect x="10.2" y="7" width="1.8" height="4.4" fill="#9146ff" />
          <rect x="14.4" y="7" width="1.8" height="4.4" fill="#9146ff" />
        </svg>
      );
    case "threads":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="6" fill="#000" />
          <circle
            cx="12"
            cy="12"
            r="6.8"
            fill="none"
            stroke="#fff"
            strokeWidth="1.9"
          />
          <path
            d="M15.8 9.2a4 4 0 1 0 1.2 4.6c.9-.6 1.4-1.7 1.3-3"
            fill="none"
            stroke="#fff"
            strokeWidth="1.9"
            strokeLinecap="round"
          />
          <circle cx="12" cy="12" r="1.7" fill="#fff" />
        </svg>
      );
    case "messenger":
      return (
        <svg {...common}>
          <defs>
            <linearGradient id="msg-grad" x1="0" y1="1" x2="1" y2="0">
              <stop offset="0" stopColor="#0099ff" />
              <stop offset="1" stopColor="#a033ff" />
            </linearGradient>
          </defs>
          <rect width="24" height="24" rx="6" fill="url(#msg-grad)" />
          <path
            d="M12 4.2a7.8 7.8 0 0 0-7.8 7.8c0 2.5 1.2 4.8 3.1 6.2v2.6l2.8-1.5c.6.2 1.2.3 1.9.3a7.8 7.8 0 1 0 0-15.4z"
            fill="#fff"
          />
          <polygon
            points="13.6,7.6 9.2,13 12.1,13 10.6,16.6 15.2,11 12.3,11"
            fill="#7b3ff2"
          />
        </svg>
      );
    case "zoom":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="6" fill="#2d8cff" />
          <rect x="3" y="8" width="11.5" height="8" rx="2.2" fill="#fff" />
          <polygon points="14.5,10.8 21,7.4 21,16.6 14.5,13.2" fill="#fff" />
        </svg>
      );
    case "shopee":
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#ee4d2d" />
          <path
            d="M8.8 8a3.2 3.2 0 0 1 6.4 0"
            fill="none"
            stroke="#fff"
            strokeWidth="1.8"
          />
          <path d="M5.8 8.2h12.4l-1 11.3H6.8z" fill="#fff" />
          <text
            x="12"
            y="17.4"
            textAnchor="middle"
            fontSize="8.5"
            fontWeight="800"
            fill="#ee4d2d"
          >
            S
          </text>
        </svg>
      );
    default:
      return (
        <svg {...common}>
          <rect width="24" height="24" rx="5" fill="#334155" />
          <circle cx="12" cy="12" r="4" fill="#fff" />
        </svg>
      );
  }
}

// Ikon latensi sesuai konteks perangkatnya, bukan centang semua.
function LatencyIcon({ name }: { name: string }) {
  const cls = "w-3 h-3 shrink-0";
  const n = name.toLowerCase();
  if (n.includes("genieacs"))
    return <Router className={`${cls} text-teal-300`} />;
  if (n.includes("mikrotik"))
    return <EthernetPort className={`${cls} text-orange-400`} />;
  if (n.includes("backup"))
    return <DatabaseBackup className={`${cls} text-amber-400`} />;
  if (n.includes("wa ") || n.includes("whatsapp"))
    return <MessageCircle className={`${cls} text-emerald-400`} />;
  if (n.includes("server"))
    return <Server className={`${cls} text-emerald-400`} />;
  if (n.includes("gateway") || n.includes("core"))
    return <Network className={`${cls} text-emerald-300`} />;
  if (n.includes("olt"))
    return <RadioTower className={`${cls} text-rose-300`} />;
  if (n.includes("onu") || n.includes("perangkat"))
    return <Wifi className={`${cls} text-teal-300`} />;
  if (n.includes("dns")) return <Globe className={`${cls} text-lime-300`} />;
  if (n.includes("upstream"))
    return <ArrowUpFromLine className={`${cls} text-lime-400`} />;
  if (n.includes("switch") || n.includes("distribusi"))
    return <Cable className={`${cls} text-amber-300`} />;
  return <Activity className={`${cls} text-emerald-400`} />;
}

// Semua angka datang dari backend Go lewat WebSocket (snapshot, delta, telemetri);
// tidak ada polling dan tidak ada nilai bawaan yang tampil sebagai data: yang belum
// diterima ditulis "—". Daftar pelanggan lengkap ada di /app/pelanggan.
export function NocDenseDashboard() {
  const customers = useDashboardStore((s) => s.customers);
  const routers = useDashboardStore((s) => s.routers);
  const traffic = useDashboardStore((s) => s.traffic);
  const onlineCount = useDashboardStore((s) => s.onlineCount);
  const offlineCount = useDashboardStore((s) => s.offlineCount);
  const weakSignalCount = useDashboardStore((s) => s.weakSignalCount);
  const activeRouterCount = useDashboardStore((s) => s.activeRouterCount);
  const telemetry = useDashboardStore((s) => s.telemetry);
  const lastUpdateAt = useDashboardStore((s) => s.lastUpdateAt);
  // Sebelum pesan pertama backend, store masih kosong.
  const hasData = lastUpdateAt !== null;

  const [weakOpen, setWeakOpen] = useState(false);
  const [donutActive, setDonutActive] = useState<string | null>(null);
  const [range, setRange] = useState<TrafficRangeId>(DEFAULT_RANGE);
  // Histori dimuat sekali per rentang; ujung grafik digerakkan titik live WebSocket.
  const history = useTrafficHistory(range, false, false);
  const live = useLiveIncidents(range === DEFAULT_RANGE, false);

  const historyWindow = useMemo(
    () =>
      history.data && {
        series: history.data.series,
        from: history.data.from,
        to: history.data.to,
      },
    [history.data],
  );

  const isLive = range === DEFAULT_RANGE;
  const incidents = isLive ? live.incidents : (history.data?.incidents ?? []);
  const now = isLive ? live.now : (history.data?.to ?? 0);
  const lastTrafficTime = useDashboardStore((s) => s.traffic.times.at(-1));
  const connection = useDashboardStore((s) => s.connection);
  const [lastTrafficReceivedAt, setLastTrafficReceivedAt] = useState<
    number | null
  >(null);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  // Cap waktu card bergerak per detik seperti demo, rentang apa pun.
  useEffect(() => {
    const timer = setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 1000);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    if (lastTrafficTime !== undefined && lastTrafficTime > 0) {
      setLastTrafficReceivedAt(Math.floor(Date.now() / 1000));
    }
  }, [lastTrafficTime]);

  const t = telemetry;
  // Panel BOT/WA/aktivitas/ping: agregat Go /api/v1/dashboard/panels
  // (polling 20 detik). Tagihan/menunggak: RunsNet (polling 60 detik).
  const {
    data: panelsData,
    error: panelsError,
    loading: panelsLoading,
  } = useDashboardPanels();
  const {
    tagihan: runsnetTagihan,
    menunggak,
    error: runsnetError,
    loading: runsnetLoading,
  } = useRunsnetTagihan();
  // Alasan jujur saat panels belum masuk: loading / error backend /
  // sectionErrors dari Go. Angka tidak dikarang.
  const panelsReason = panelsData
    ? (Object.values(panelsData.sectionErrors ?? {})[0] ?? null)
    : panelsLoading
      ? "memuat data panel dari backend…"
      : (panelsError ?? "data panel belum masuk");
  const router = t?.routers[0];
  const olt = t?.olts[0];
  const optics = t?.criticalOptics ?? [];
  const latencyItems = t?.latency.items ?? [];
  // Latensi nyata telemetri Go (router/OLT/DNS + GenieACS/env target).
  // Target env yang belum diisi tampil —, bukan angka karangan.
  // Daftar+urutan persis demo rev1325 (10 baris). Nilai dari telemetri Go:
  // router CORE (REST) = Gateway CORE, port API MikroTik = MikroTik,
  // OLT, GenieACS, DNS publik, Upstream; target env Server NOC/Backup/
  // WA Gateway/Perangkat ONU yang belum diisi tampil — jujur.
  const latPick = (...names: (string | undefined)[]) => {
    for (const name of names) {
      if (!name) continue;
      const hit = [...latencyItems].reverse().find((x) => x.name === name);
      if (hit) return hit;
    }
    return undefined;
  };
  const latRow = (name: string, item: ReturnType<typeof latPick>) => ({
    name,
    ms: item?.latencyMs ?? null,
    online: item?.status === "online",
  });
  const latencyRows = [
    latRow("Server NOC", latPick("Server NOC")),
    latRow("Gateway CORE", latPick(router?.name, "Gateway CORE")),
    latRow("MikroTik", latPick("MikroTik")),
    latRow("OLT", latPick(olt?.name, "OLT")),
    latRow("GenieACS", latPick("GenieACS")),
    latRow("Perangkat ONU", latPick("Perangkat ONU")),
    latRow("DNS", latPick("DNS", "Cloudflare DNS")),
    latRow("Upstream", latPick("Upstream", "Google DNS")),
    latRow("Server Backup", latPick("Server Backup")),
    latRow("WA Gateway", latPick("WA Gateway")),
  ];
  const pingRows = panelsData?.pingPlatform ?? [];
  const num = (v: number | null | undefined) =>
    v === null || v === undefined ? "—" : formatInteger(v);
  const detik = (v: number | null | undefined) =>
    v === null || v === undefined
      ? "—"
      : `${v < 10 ? v.toFixed(1).replace(".", ",") : Math.round(v)} detik`;
  const lalu = (at: number | null | undefined) => {
    if (!at) return "—";
    const d = Math.max(0, nowSec - at);
    if (d < 60) return `${d} dtk lalu`;
    if (d < 3600) return `${Math.floor(d / 60)} mnt lalu`;
    if (d < 86400) return `${Math.floor(d / 3600)} jam lalu`;
    return `${Math.floor(d / 86400)} hari lalu`;
  };
  // Penyebut 0/belum ada data = null (tampil —), bukan 0% palsu.
  const persen = (a: number, b: number): number | null =>
    b > 0 ? Math.min(100, Math.round((a / b) * 100)) : null;
  const pctText = (v: number | null) => (v === null ? "—" : `${v}%`);
  const staleness = evaluateTrafficStaleness({
    isLive,
    lastDataReceivedAt: lastTrafficReceivedAt,
    routerReachable: router?.reachable ?? true,
    feedLive: connection === "live",
    nowSec,
  });
  const isTrafficStale = staleness.isStale;
  const secondsSinceTraffic = staleness.secondsSinceLastData;
  const displayAlerts = useMemo(
    () =>
      (t?.alerts.items ?? []).map((a) => {
        const title =
          a.title ||
          incidentLabels[a.type as keyof typeof incidentLabels] ||
          a.type;
        const category = classifyAlertCategory({
          type: a.type,
          title,
        });
        return {
          id: a.id,
          title,
          category,
          location: a.location,
          timeWib: wibClock.format(new Date(a.detectedAt * 1000)),
        };
      }),
    [t?.alerts.items],
  );

  const totalCust = customers.length;
  const onlinePct =
    totalCust > 0 ? ((onlineCount / totalCust) * 100).toFixed(1) : "0";
  const offlinePct =
    totalCust > 0 ? ((offlineCount / totalCust) * 100).toFixed(1) : "0";
  const pctLabel = (v: string) => v.replace(".", ",");
  const normalCount = Math.max(0, onlineCount - weakSignalCount);
  // Hitungan peta real terpisah: isolir != putus/offline != lemah.
  const isolirMapCount = customers.filter(
    (c) => c.billingStatus === "isolir",
  ).length;
  const putusMapCount = customers.filter(
    (c) => c.billingStatus !== "isolir" && (c.isLos || !c.isOnline),
  ).length;

  // Beban: rata-rata terhadap puncak dari titik live (5 menit) di store; kosong = belum ada data.
  const traffic5 = useMemo(() => {
    const rx = traffic?.rx ?? [];
    if (rx.length === 0) return null;
    const peak = Math.max(...rx);
    if (peak <= 0) return null;
    const avg = rx.reduce((a, b) => a + b, 0) / rx.length;
    return {
      peak,
      load: Math.min(100, Math.max(1, Math.round((avg / peak) * 100))),
    };
  }, [traffic?.rx]);

  const kpi = (value: number) => (hasData ? formatInteger(value) : "—");
  const isolirCount = customers.filter(
    (c) => c.billingStatus === "isolir",
  ).length;
  // ACC pengguna 26 Des: 2 card tambahan = Tagihan (belum + sudah lunas dalam
  // 1 card) dan Rata-rata Redaman semua pelanggan yang Rx-nya terbaca.
  // Tagihan dari RunsNet (unpaid/paid), bukan turunan isolir pelanggan.
  const lunasCount = runsnetTagihan?.paidCount ?? null;
  const belumLunasCount = runsnetTagihan?.unpaidCount ?? null;
  const tagihanTotal =
    lunasCount !== null && belumLunasCount !== null
      ? lunasCount + belumLunasCount
      : 0;
  const rxTerbaca = customers.filter(
    (c) =>
      c.isOnline &&
      !c.isLos &&
      c.opticalPowerDbm !== null &&
      c.opticalPowerDbm > -40,
  );
  const rataRedaman =
    rxTerbaca.length > 0
      ? rxTerbaca.reduce((a, c) => a + (c.opticalPowerDbm ?? 0), 0) /
        rxTerbaca.length
      : null;

  return (
    <div className="dashboard-dense w-full min-w-0 flex flex-col gap-1.5 overflow-x-clip font-sans text-[11px] selection:bg-primary/20 selection:text-foreground">
      {/* 1. KPI PELANGGAN + TELEMETRI HARDWARE MIKROTIK & OLT */}
      {/* 6 card utama (Online, Offline, Sinyal Lemah, Tagihan, Isolir, Rata-rata Redaman) + 2 card perangkat kanan tetap
          selebar lama (1,5fr dari 9fr = 1/6 lebar baris, sama seperti grid 6 lama) */}
      <section
        className="grid grid-cols-2 sm:grid-cols-4 xl:grid-cols-[repeat(6,minmax(0,1fr))_repeat(2,minmax(0,1.5fr))] gap-2 shrink-0"
        data-testid="kpi-row"
      >
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="kpi-online"
        >
          <div className="flex items-center justify-between gap-1 min-w-0">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Pelanggan online
            </span>
            <Wifi className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {kpi(onlineCount)}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              {hasData
                ? `${pctLabel(onlinePct)}% / ${formatInteger(totalCust)}`
                : ""}
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-emerald-500 h-1 rounded-full"
              style={{ width: `${onlinePct}%` }}
            ></div>
          </div>
        </div>

        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="kpi-offline"
        >
          <div className="flex items-center justify-between gap-1 min-w-0">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Pelanggan offline
            </span>
            <WifiOff className="w-3.5 h-3.5 text-rose-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {kpi(offlineCount)}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              {hasData ? `${pctLabel(offlinePct)}% total` : ""}
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-rose-500 h-1 rounded-full"
              style={{ width: `${Math.min(100, Number(offlinePct) * 10)}%` }}
            ></div>
          </div>
        </div>

        <button
          type="button"
          data-testid="kpi-weak"
          onClick={() => setWeakOpen(true)}
          className={`${card} flex flex-col justify-between text-left cursor-pointer hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring`}
          aria-label="Lihat pelanggan sinyal lemah"
        >
          <div className="flex items-center justify-between gap-1 min-w-0 w-full">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Sinyal Lemah
            </span>
            <AlertTriangle className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {kpi(weakSignalCount)}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              Rx ≤ -26 dBm
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-amber-500 h-1 rounded-full"
              style={{ width: `${Math.min(100, weakSignalCount * 5)}%` }}
            ></div>
          </div>
        </button>
        <WeakSignalDialog open={weakOpen} onOpenChange={setWeakOpen} />

        {/* Card utama ke-4: Tagihan, belum + sudah lunas dalam 1 card (ACC pengguna) */}
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="kpi-tagihan"
        >
          <div className="flex items-center justify-between gap-1 min-w-0">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Tagihan
            </span>
            <Receipt className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {belumLunasCount !== null ? formatInteger(belumLunasCount) : "—"}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              {lunasCount !== null
                ? `belum · ${formatInteger(lunasCount)} lunas`
                : "RunsNet"}
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-emerald-500 h-1 rounded-full"
              style={{
                width: `${tagihanTotal > 0 && lunasCount !== null ? Math.min(100, (lunasCount / tagihanTotal) * 100) : 0}%`,
              }}
            ></div>
          </div>
        </div>

        {/* Card utama ke-5: Isolir (makna beda dari Offline = koneksi putus) */}
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="kpi-isolir"
        >
          <div className="flex items-center justify-between gap-1 min-w-0">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Isolir
            </span>
            <Ban className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {hasData ? formatInteger(isolirCount) : "—"}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              {hasData && totalCust > 0
                ? `${((isolirCount / totalCust) * 100).toFixed(1).replace(".", ",")}% total`
                : ""}
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-amber-500 h-1 rounded-full"
              style={{
                width: `${totalCust > 0 ? Math.min(100, (isolirCount / totalCust) * 100) : 0}%`,
              }}
            ></div>
          </div>
        </div>

        {/* Card utama ke-6: Rata-rata Redaman (ACC pengguna) */}
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="kpi-rata-redaman"
        >
          <div className="flex items-center justify-between gap-1 min-w-0">
            <span className="min-w-0 whitespace-normal break-words text-[8.5px] xl:text-[9.5px] uppercase font-semibold leading-[1.15] text-muted-foreground">
              Rata-rata redaman
            </span>
            <Signal className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          </div>
          <div className="my-1.5 flex items-baseline justify-between gap-1 min-w-0">
            <div className="shrink-0 whitespace-nowrap text-lg font-bold text-foreground tracking-tight">
              {hasData && rataRedaman !== null
                ? rataRedaman.toFixed(1).replace(".", ",")
                : "—"}
            </div>
            <div className="min-w-0 whitespace-normal break-words text-right text-[9px] xl:text-[10px] leading-[1.15] text-muted-foreground font-mono">
              {hasData
                ? `dBm · ${formatInteger(rxTerbaca.length)} terbaca`
                : ""}
            </div>
          </div>
          <div className="w-full bg-muted h-1 rounded-full overflow-hidden">
            <div
              className="bg-emerald-500 h-1 rounded-full"
              style={{
                width: `${rataRedaman !== null ? Math.min(100, Math.max(0, ((rataRedaman + 30) / 15) * 100)) : 0}%`,
              }}
            ></div>
          </div>
        </div>

        {/* MikroTik: CPU/RAM/uptime dari /system/resource, didorong backend Go */}
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="router-status"
        >
          <div className="flex items-center justify-between pb-1 border-b border-border">
            <span
              className={`text-[10px] font-bold font-mono truncate ${router && !router.reachable ? "text-rose-500" : "text-foreground"}`}
            >
              {router?.name ?? "—"}
            </span>
            <Cpu className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          </div>
          <div className="grid grid-cols-3 gap-1 mt-1 text-center font-mono">
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                CPU
              </span>
              <span className="block whitespace-nowrap text-[10px] font-bold text-foreground">
                {dash(router?.cpuLoad, "%")}
              </span>
            </div>
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                RAM
              </span>
              <span className="block whitespace-nowrap text-[10px] font-bold text-foreground">
                {dash(router?.memoryUsage, "%")}
              </span>
            </div>
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                Status
              </span>
              <span
                className={`text-[10px] font-bold ${router?.reachable ? "text-emerald-500" : "text-rose-500"}`}
              >
                {router ? (router.reachable ? "UP" : "DOWN") : "—"}
              </span>
            </div>
          </div>
        </div>

        {/* OLT: status, port PON, ONU dari polling backend (olt_pon_ports, olt_onus) */}
        <div
          className={`${card} flex flex-col justify-between`}
          data-testid="olt-status"
        >
          <div className="flex items-center justify-between pb-1 border-b border-border">
            <span className="text-[10px] font-bold text-foreground font-mono truncate">
              {olt?.name ?? "—"}
            </span>
            <Network className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          </div>
          <div className="grid grid-cols-3 gap-1 mt-1 text-center font-mono">
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                PON
              </span>
              <span className="block whitespace-nowrap text-[10px] font-bold text-foreground">
                {olt ? `${olt.ponPortCount} Port` : "—"}
              </span>
            </div>
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                Status
              </span>
              <span className="block whitespace-nowrap text-[10px] font-bold text-emerald-500 uppercase">
                {olt?.status ?? "—"}
              </span>
            </div>
            <div className={stat}>
              <span className="text-[8px] text-muted-foreground block">
                ONT
              </span>
              <span className="block whitespace-nowrap text-[10px] font-bold text-foreground">
                {olt ? `${olt.onuOnline}/${olt.onuTotal}` : "—"}
              </span>
            </div>
          </div>
        </div>
      </section>

      {/* 2. KONTEN UTAMA (8 kolom kiri, 4 kolom kanan) */}
      <div className="grid min-h-0 min-w-0 flex-1 grid-cols-1 grid-rows-[minmax(0,1.35fr)_minmax(0,1fr)] gap-1.5 lg:grid-cols-12 lg:grid-rows-1 [&>*]:min-w-0">
        <section className="flex min-h-0 flex-col gap-1.5 overflow-y-auto pr-0.5 lg:col-span-8 [&>*]:shrink-0">
          <div className={card} data-testid="traffic-card">
            <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-1 mb-1">
              <div className="flex items-center gap-2">
                <Activity className="w-2.5 h-2.5 text-emerald-400 shrink-0" />
                <div>
                  <h2 className="text-[11px] sm:text-xs font-bold text-foreground leading-tight">
                    Trafik Utama
                  </h2>
                  <p className="text-[9px] text-muted-foreground leading-tight">
                    Mbps per detik
                  </p>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
                  <span aria-hidden="true" className="w-4 border-t-[2.5px] border-solid rounded-full border-emerald-500" />
                  Download
                </span>
                <span className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
                  <span aria-hidden="true" className="w-4 border-t-[2.5px] border-solid rounded-full border-amber-400" />
                  Upload
                </span>
                <RangePicker value={range} onChange={setRange} />
              </div>
            </div>

            <div className="mb-1">
              {isLive ? (
                <LiveStats />
              ) : (
                <StatsGrid
                  rx={history.data?.series.rx ?? []}
                  tx={history.data?.series.tx ?? []}
                  times={history.data?.series.times}
                  latestLabel="terakhir"
                />
              )}
            </div>

            <div className="relative w-full min-h-[132px] sm:min-h-[148px] bg-muted/20 rounded p-1 border border-border overflow-hidden flex flex-col justify-center">
              {isTrafficStale && (
                <div
                  data-testid="traffic-rto-alert"
                  className="absolute top-2 right-2 z-20 flex items-center gap-1.5 px-2.5 py-1 rounded bg-rose-950/90 border border-rose-500/60 text-[10px] text-rose-200 font-mono shadow-md backdrop-blur-sm animate-pulse"
                >
                  <span className="w-2 h-2 rounded-full bg-rose-500 shrink-0 animate-ping" />
                  <span className="font-semibold">
                    {staleness.cause &&
                      staleMessage(
                        staleness.cause,
                        secondsSinceTraffic,
                        router?.lastError,
                      )}
                  </span>
                </div>
              )}
              {history.failed ? (
                <div
                  role="alert"
                  className="flex min-h-[120px] flex-col items-center justify-center gap-2 p-4 text-center"
                >
                  <p className="text-xs text-muted-foreground">
                    Histori traffic belum bisa dimuat.
                  </p>
                  <Button variant="outline" size="sm" onClick={history.retry}>
                    Coba lagi
                  </Button>
                </div>
              ) : history.loading ? (
                <div
                  role="status"
                  aria-label="Memuat histori traffic"
                  className="min-h-[120px] skeleton-glossy rounded flex items-center justify-center text-muted-foreground font-mono text-[10px]"
                >
                  Memuat histori traffic dari database...
                </div>
              ) : !isLive &&
                history.data &&
                history.data.series.times.length === 0 ? (
                <div
                  role="status"
                  data-testid="traffic-history-empty"
                  className="flex min-h-[120px] flex-col items-center justify-center gap-1 p-4 text-center"
                >
                  <p className="text-xs font-medium text-foreground">
                    Belum ada histori untuk rentang ini
                  </p>
                  <p className="text-[10px] text-muted-foreground">
                    Backend merekam traffic setiap detik sejak router terhubung.
                    Grafik terisi bertahap; coba rentang yang lebih pendek.
                  </p>
                </div>
              ) : (
                <TrafficChart
                  compact
                  rangeId={range}
                  history={historyWindow ?? undefined}
                  incidents={incidents}
                />
              )}
            </div>

            {incidents.length > 0 && (
              <div className="mt-1 pt-1 border-t border-border">
                <IncidentList
                  incidents={incidents}
                  now={now}
                  multiDay={getRange(range).seconds > 24 * 3600}
                />
              </div>
            )}

            {/* TRAFIK VLAN PER PON OLT: live dari telemetri backend Go */}
            <VlanPonTrafficBoard />
          </div>

          {
            <div className="flex flex-col gap-1.5">
              {(() => {
                const bp = panelsData?.botPelanggan;
                const bo = panelsData?.botOperator;
                const wa = panelsData?.whatsapp;
                const tg = panelsData?.telegram ?? null;
                const tgDetail = tg
                  ? "log Telegram operator"
                  : "menunggu log Telegram masuk";
                const waTerkirim = wa
                  ? wa.outboxTerkirimHariIni + wa.alertOperatorHariIni
                  : null;
                const waAntre = wa
                  ? wa.outboxAntre + wa.alertOperatorAntre
                  : null;
                const waGagal = wa
                  ? wa.outboxGagalHariIni + wa.alertOperatorGagalHariIni
                  : null;
                const panels = [
                  {
                    title: "BOT Pelanggan",
                    theme: "border-border bg-background/40",
                    chip: "text-foreground",
                    testid: "bot-pelanggan-panel",
                    logo: null,
                    accent: "text-emerald-400",
                    bar: "bg-emerald-500",
                    pct: bp
                      ? persen(
                          bp.dibalasHariIni + bp.dibalasAdminHariIni,
                          bp.masukHariIni,
                        )
                      : null,
                    rows: [
                      [
                        Inbox,
                        "Chat masuk hari ini",
                        num(bp?.masukHariIni),
                        "text-teal-300",
                        "dari pelanggan WA",
                      ],
                      [
                        Reply,
                        "Sudah dibalas",
                        num(bp?.dibalasHariIni),
                        "text-emerald-400",
                        "oleh bot otomatis",
                      ],
                      [
                        Hourglass,
                        "Menunggu balasan",
                        num(bp?.menungguBalasan),
                        "text-amber-400",
                        "pesan terakhir pelanggan",
                      ],
                      [
                        Headset,
                        "Dibalas admin",
                        num(bp?.dibalasAdminHariIni),
                        "text-orange-400",
                        "diambil alih manusia",
                      ],
                      [
                        Timer,
                        "Rata-rata respons",
                        detik(bp?.rataResponsDetik),
                        "text-teal-300",
                        "chat ke balasan",
                      ],
                      [
                        CircleCheck,
                        "Sumber data",
                        bp ? "Terhubung" : "—",
                        "text-emerald-400",
                        "riwayat bot pelanggan",
                      ],
                      [
                        MessagesSquare,
                        "Chat aktif 15 menit",
                        num(bp?.chatAktif15Menit),
                        "text-lime-300",
                        "sedang berlangsung",
                      ],
                      [
                        Clock3,
                        "Balasan terakhir",
                        lalu(bp?.balasanTerakhirAt),
                        "text-amber-300",
                        "terkirim ke pelanggan",
                      ],
                      [
                        ShieldAlert,
                        "Gangguan terdeteksi",
                        num(bp?.gangguanHariIni),
                        "text-rose-400",
                        "alert jaringan hari ini",
                      ],
                    ],
                  },
                  {
                    title: "BOT Operator",
                    theme: "border-border bg-background/40",
                    chip: "text-foreground",
                    testid: "bot-operator-panel",
                    logo: null,
                    accent: "text-emerald-400",
                    bar: "bg-emerald-500",
                    pct: bo
                      ? persen(
                          bo.alertDiteruskanHariIni,
                          bo.alertDiteruskanHariIni + bo.alertGagalHariIni,
                        )
                      : null,
                    rows: [
                      [
                        Inbox,
                        "Perintah masuk hari ini",
                        num(bo?.perintahMasukHariIni),
                        "text-teal-300",
                        bo?.sumberTerhubung
                          ? "log perintah Hermes"
                          : "menunggu log perintah masuk",
                      ],
                      [
                        Reply,
                        "Sudah dijawab",
                        num(bo?.sudahDijawabHariIni),
                        "text-emerald-400",
                        bo?.sumberTerhubung
                          ? "log perintah Hermes"
                          : "menunggu log perintah masuk",
                      ],
                      [
                        Hourglass,
                        "Alert masih antre",
                        num(bo?.alertAntre),
                        "text-amber-400",
                        "menunggu giliran WA",
                      ],
                      [
                        BellRing,
                        "Alert diteruskan",
                        num(bo?.alertDiteruskanHariIni),
                        "text-orange-400",
                        "WA ke operator hari ini",
                      ],
                      [
                        Timer,
                        "Rata-rata respons",
                        detik(bo?.rataResponsDetik),
                        "text-teal-300",
                        bo?.sumberTerhubung
                          ? "perintah ke jawaban"
                          : "menunggu log perintah masuk",
                      ],
                      [
                        CircleCheck,
                        "Sumber perintah",
                        bo?.sumberTerhubung ? "Terhubung" : "—",
                        "text-emerald-400",
                        bo?.sumberTerhubung
                          ? "Hermes/gateway VPS"
                          : "menunggu log perintah masuk",
                      ],
                      [
                        Users,
                        "Operator aktif",
                        num(bo?.operatorAktif),
                        "text-lime-300",
                        "penerima alert WA aktif",
                      ],
                      [
                        Clock3,
                        "Alert terakhir",
                        lalu(bo?.alertTerakhirAt),
                        "text-amber-300",
                        "terkirim ke operator",
                      ],
                      [
                        ShieldAlert,
                        "Alert gagal",
                        num(bo?.alertGagalHariIni),
                        "text-rose-400",
                        "perlu dicek ulang",
                      ],
                    ],
                  },
                  {
                    title: "Pengiriman WhatsApp",
                    theme: "border-border bg-background/40",
                    chip: "text-foreground",
                    testid: "whatsapp-panel",
                    logo: "whatsapp",
                    accent: "text-emerald-400",
                    bar: "bg-emerald-500",
                    pct:
                      waTerkirim !== null && waGagal !== null
                        ? persen(waTerkirim, waTerkirim + waGagal)
                        : null,
                    rows: [
                      [
                        Send,
                        "Terkirim hari ini",
                        num(waTerkirim),
                        "text-emerald-400",
                        "outbox + alert operator",
                      ],
                      [
                        Hourglass,
                        "Masih antre",
                        num(waAntre),
                        "text-amber-400",
                        "menunggu giliran",
                      ],
                      [
                        TriangleAlert,
                        "Gagal kirim",
                        num(waGagal),
                        "text-rose-400",
                        "perlu dicek ulang",
                      ],
                      [
                        ReceiptText,
                        "Tagihan terkirim",
                        num(wa?.tagihanTerkirimHariIni),
                        "text-teal-300",
                        "pengingat tagihan",
                      ],
                      [
                        Wallet,
                        "Bukti lunas terkirim",
                        num(wa?.buktiLunasHariIni),
                        "text-lime-300",
                        "sesudah payment",
                      ],
                      [
                        BellRing,
                        "Notifikasi operator",
                        num(wa?.alertOperatorHariIni),
                        "text-orange-400",
                        "alert WA operator",
                      ],
                      [
                        CheckCheck,
                        "Sudah dibaca",
                        num(wa?.dibacaHariIni),
                        "text-teal-300",
                        wa?.dibacaHariIni != null
                          ? "tanda baca gateway WA"
                          : "menunggu tanda baca gateway",
                      ],
                      [
                        Clock3,
                        "Kirim terakhir",
                        lalu(wa?.kirimTerakhirAt),
                        "text-amber-300",
                        "pesan WA terakhir",
                      ],
                      [
                        Timer,
                        "Rata-rata kirim",
                        detik(wa?.rataKirimDetik),
                        "text-emerald-300",
                        "antre outbox ke terkirim",
                      ],
                    ],
                  },
                  {
                    title: "Telegram Operator",
                    theme: "border-border bg-background/40",
                    chip: "text-foreground",
                    testid: "telegram-panel",
                    logo: "telegram",
                    accent: "text-emerald-400",
                    bar: "bg-emerald-500",
                    pct:
                      tg?.terkirimHariIni != null && tg?.gagalHariIni != null
                        ? persen(
                            tg.terkirimHariIni,
                            tg.terkirimHariIni + tg.gagalHariIni,
                          )
                        : null,
                    rows: [
                      [
                        Send,
                        "Telegram terkirim",
                        num(tg?.terkirimHariIni),
                        "text-teal-300",
                        tgDetail,
                      ],
                      [
                        Hourglass,
                        "Masih antre",
                        num(tg?.antre),
                        "text-amber-400",
                        tgDetail,
                      ],
                      [
                        TriangleAlert,
                        "Gagal kirim",
                        num(tg?.gagalHariIni),
                        "text-rose-400",
                        tgDetail,
                      ],
                      [
                        BellRing,
                        "Alert operator terkirim",
                        num(tg?.alertTerkirimHariIni),
                        "text-orange-400",
                        tgDetail,
                      ],
                      [
                        Wallet,
                        "Payment tertahan",
                        num(tg?.paymentTertahan),
                        "text-rose-400",
                        tgDetail,
                      ],
                      [
                        Users,
                        "Operator menerima",
                        num(tg?.operatorMenerima),
                        "text-teal-300",
                        tgDetail,
                      ],
                      [
                        CheckCheck,
                        "Sudah dibaca operator",
                        num(tg?.sudahDibacaHariIni),
                        "text-lime-300",
                        tgDetail,
                      ],
                      [
                        Clock3,
                        "Alert terakhir",
                        lalu(tg?.alertTerakhirAt),
                        "text-amber-300",
                        tgDetail,
                      ],
                      [
                        Timer,
                        "Rata-rata kirim",
                        detik(tg?.rataKirimDetik),
                        "text-teal-300",
                        tgDetail,
                      ],
                    ],
                  },
                ];
                const botSections = panels.filter(
                  (x) => x.testid !== "whatsapp-panel",
                );
                const waPanel = panels.find(
                  (x) => x.testid === "whatsapp-panel",
                )!;
                const renderRows = (
                  panel: (typeof panels)[number],
                  compact = false,
                ) => (
                  <div className="grid grid-cols-2 gap-1 sm:grid-cols-3">
                    {panel.rows.map(([Icon, label, value, color, detail]) => {
                      const RowIcon = Icon as typeof Inbox;
                      return (
                        <div
                          key={label as string}
                          className="flex min-w-0 flex-col justify-center rounded border border-border bg-background/40 px-1.5 py-0.5"
                        >
                          <span className="flex min-w-0 items-center gap-1 truncate text-[9px] text-muted-foreground">
                            <RowIcon className={`h-3 w-3 shrink-0 ${color}`} />
                            <span className="truncate">{label as string}</span>
                          </span>
                          <span
                            className={`truncate font-mono ${compact ? "text-[13px]" : "text-[15px]"} font-bold leading-tight ${color}`}
                          >
                            {value as string}
                          </span>
                          <span className="truncate text-[8.5px] text-muted-foreground">
                            {detail as string}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                );
                const botChart = (panel: (typeof panels)[number]) => {
                  if (panel.testid === "bot-pelanggan-panel") {
                    const buckets = bp?.buckets24Menit?.length
                      ? bp.buckets24Menit
                      : (bp?.buckets24Jam ?? []);
                    const perMenit = Boolean(bp?.buckets24Menit?.length);
                    const masuk = buckets.map((b) => b.masuk);
                    const dibalas = buckets.map((b) => b.dibalas);
                    const maks = Math.max(1, ...masuk, ...dibalas);
                    const pts = (arr: number[]) =>
                      arr
                        .map(
                          (v, i) =>
                            `${arr.length > 1 ? (i / (arr.length - 1)) * 100 : 0},${34 - (v / maks) * 30}`,
                        )
                        .join(" ");
                    return (
                      <div
                        className="mt-1 rounded border border-border bg-background/40 p-1.5"
                        data-testid="bot-chart-garis"
                      >
                        <div className="mb-0.5 flex items-center justify-between gap-2 text-[8.5px] text-muted-foreground">
                          <span className="font-bold uppercase tracking-wider text-foreground">
                            {perMenit
                              ? "Grafik Chat per Menit"
                              : "Grafik Chat per Jam"}
                          </span>
                          <span className="flex items-center gap-2 font-mono">
                            <span className="flex items-center gap-1">
                              <span className="h-1.5 w-3 rounded bg-emerald-400" />
                              Masuk{" "}
                              <b className="text-emerald-400">
                                {masuk.at(-1) ?? "—"}/
                                {perMenit ? "menit" : "jam"}
                              </b>
                            </span>
                            <span className="flex items-center gap-1">
                              <span className="h-1.5 w-3 rounded bg-teal-300" />
                              Dibalas{" "}
                              <b className="text-teal-300">
                                {dibalas.at(-1) ?? "—"}/
                                {perMenit ? "menit" : "jam"}
                              </b>
                            </span>
                          </span>
                        </div>
                        <svg
                          viewBox="0 0 100 36"
                          preserveAspectRatio="none"
                          className="h-[52px] w-full"
                          role="img"
                          aria-label={
                            perMenit
                              ? "Grafik garis chat masuk dan dibalas per menit"
                              : "Grafik garis chat masuk dan dibalas per jam"
                          }
                        >
                          {[9, 18, 27].map((y) => (
                            <line
                              key={y}
                              x1="0"
                              x2="100"
                              y1={y}
                              y2={y}
                              stroke="currentColor"
                              strokeWidth="0.3"
                              className="text-border"
                            />
                          ))}
                          <polyline
                            points={pts(masuk)}
                            fill="none"
                            stroke="#34d399"
                            strokeWidth="1.6"
                            vectorEffect="non-scaling-stroke"
                          />
                          <polyline
                            points={pts(dibalas)}
                            fill="none"
                            stroke="#5eead4"
                            strokeWidth="1.4"
                            vectorEffect="non-scaling-stroke"
                          />
                        </svg>
                        <div className="flex justify-between font-mono text-[8px] text-muted-foreground">
                          <span>
                            {perMenit ? "24 menit lalu" : "24 jam lalu"}
                          </span>
                          <span>{perMenit ? "menit ini" : "jam ini"}</span>
                        </div>
                      </div>
                    );
                  }
                  if (panel.testid === "bot-operator-panel") {
                    const bars = (bo?.buckets12Jam ?? []).map((b) => ({
                      alert: b.alert,
                      terkirim: b.terkirim,
                    }));
                    const maksBar = Math.max(
                      1,
                      ...bars.map((b) => Math.max(b.alert, b.terkirim)),
                    );
                    return (
                      <div
                        className="mt-1 rounded border border-border bg-background/40 p-1.5"
                        data-testid="bot-chart-batang"
                      >
                        <div className="mb-0.5 flex items-center justify-between gap-2 text-[8.5px] text-muted-foreground">
                          <span className="font-bold uppercase tracking-wider text-foreground">
                            Grafik Batang Alert per Jam
                          </span>
                          <span className="flex items-center gap-2 font-mono">
                            <span className="flex items-center gap-1">
                              <span className="h-2 w-2 rounded-sm bg-emerald-500" />
                              Terkirim{" "}
                              <b className="text-emerald-400">
                                {bars.at(-1)?.terkirim ?? "—"}
                              </b>
                            </span>
                            <span className="flex items-center gap-1">
                              <span className="h-2 w-2 rounded-sm bg-orange-400" />
                              Alert{" "}
                              <b className="text-orange-400">
                                {bars.at(-1)?.alert ?? "—"}
                              </b>
                            </span>
                          </span>
                        </div>
                        <svg
                          viewBox="0 0 100 36"
                          preserveAspectRatio="none"
                          className="h-[52px] w-full"
                          role="img"
                          aria-label="Grafik batang notifikasi terkirim dan alert per jam"
                        >
                          {[9, 18, 27].map((y) => (
                            <line
                              key={y}
                              x1="0"
                              x2="100"
                              y1={y}
                              y2={y}
                              stroke="currentColor"
                              strokeWidth="0.3"
                              className="text-border"
                            />
                          ))}
                          {bars.map((b, i) => (
                            <g key={i} className="transition-all duration-700">
                              <rect
                                x={i * 8.33 + 1.2}
                                y={34 - (b.terkirim / maksBar) * 30}
                                width="3.4"
                                height={(b.terkirim / maksBar) * 30}
                                rx="0.6"
                                fill="#10b981"
                              />
                              <rect
                                x={i * 8.33 + 5}
                                y={34 - (b.alert / maksBar) * 30}
                                width="2.2"
                                height={(b.alert / maksBar) * 30}
                                rx="0.6"
                                fill="#fb923c"
                              />
                            </g>
                          ))}
                        </svg>
                        <div className="flex justify-between font-mono text-[8px] text-muted-foreground">
                          <span>12 jam lalu</span>
                          <span>jam ini</span>
                        </div>
                      </div>
                    );
                  }
                  const seg = [
                    {
                      label: "Terkirim",
                      value: tg?.terkirimHariIni ?? null,
                      color: "#34d399",
                      cls: "text-emerald-400",
                      Icon: Send,
                      detail: tgDetail,
                    },
                    {
                      label: "Alert",
                      value: tg?.alertTerkirimHariIni ?? null,
                      color: "#fb923c",
                      cls: "text-orange-400",
                      Icon: BellRing,
                      detail: tgDetail,
                    },
                    {
                      label: "Dibaca",
                      value: tg?.sudahDibacaHariIni ?? null,
                      color: "#5eead4",
                      cls: "text-teal-300",
                      Icon: CheckCheck,
                      detail: tgDetail,
                    },
                  ];
                  const total = seg.reduce((sum, x) => sum + (x.value ?? 0), 0);
                  let acc = 0;
                  const arcs = seg.map((x) => {
                    const frac =
                      total > 0 && x.value !== null ? x.value / total : 0;
                    const arc = { ...x, frac, start: acc };
                    acc += frac;
                    return arc;
                  });
                  const aktif =
                    arcs.find((a) => a.label === donutActive) ?? null;
                  const bawah = [
                    ...arcs.map((a) => ({
                      label: a.label,
                      value: num(a.value),
                      pct: a.value === null ? null : Math.round(a.frac * 100),
                      color: a.color,
                      cls: a.cls,
                      Icon: a.Icon,
                      detail: a.detail,
                    })),
                    {
                      label: "Masih antre",
                      value: num(tg?.antre),
                      pct: null,
                      color: "#fbbf24",
                      cls: "text-amber-400",
                      Icon: Hourglass,
                      detail: tgDetail,
                    },
                    {
                      label: "Gagal kirim",
                      value: num(tg?.gagalHariIni),
                      pct: null,
                      color: "#fb7185",
                      cls: "text-rose-400",
                      Icon: TriangleAlert,
                      detail: tgDetail,
                    },
                    {
                      label: "Payment tertahan",
                      value: num(tg?.paymentTertahan),
                      pct: null,
                      color: "#fb7185",
                      cls: "text-rose-400",
                      Icon: Wallet,
                      detail: tgDetail,
                    },
                    {
                      label: "Operator menerima",
                      value: num(tg?.operatorMenerima),
                      pct: null,
                      color: "#5eead4",
                      cls: "text-teal-300",
                      Icon: Users,
                      detail: tgDetail,
                    },
                    {
                      label: "Alert terakhir",
                      value: lalu(tg?.alertTerakhirAt),
                      pct: null,
                      color: "#fcd34d",
                      cls: "text-amber-300",
                      Icon: Clock3,
                      detail: tgDetail,
                    },
                    {
                      label: "Rata-rata kirim",
                      value: detik(tg?.rataKirimDetik),
                      pct: null,
                      color: "#34d399",
                      cls: "text-emerald-400",
                      Icon: Timer,
                      detail: tgDetail,
                    },
                  ];
                  return (
                    <div
                      className="mt-1 rounded border border-border bg-background/40 p-1.5"
                      data-testid="bot-chart-lingkaran"
                    >
                      <div className="mb-1 flex items-center justify-between gap-2">
                        <span className="text-[8.5px] font-bold uppercase tracking-wider text-foreground">
                          {tg
                            ? "Grafik Lingkaran Telegram"
                            : "Grafik Lingkaran Telegram — Menunggu Log"}
                        </span>
                        <span className="flex items-center gap-1 font-mono text-[8.5px] text-muted-foreground">
                          <span className="relative flex h-1.5 w-1.5">
                            <span className="absolute h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60" />
                            <span className="relative h-1.5 w-1.5 rounded-full bg-emerald-400" />
                          </span>
                          {wibClock.format(new Date(nowSec * 1000))} WIB
                        </span>
                      </div>
                      <div className="flex items-center gap-3">
                        <div className="donut-masuk relative h-[112px] w-[112px] shrink-0">
                          <svg
                            viewBox="-3 -3 48 48"
                            className="h-full w-full"
                            role="img"
                            aria-label="Grafik lingkaran telegram terkirim alert dan dibaca"
                          >
                            <circle
                              cx="21"
                              cy="21"
                              r="20.2"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="0.7"
                              strokeDasharray="2.2 2.2"
                              className="donut-ring text-emerald-500/50"
                            />
                            <circle
                              cx="21"
                              cy="21"
                              r="15.9"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="6.5"
                              className="text-muted"
                            />
                            {arcs.map((a) => (
                              <circle
                                key={a.label}
                                cx="21"
                                cy="21"
                                r="15.9"
                                fill="none"
                                stroke={a.color}
                                strokeWidth={
                                  aktif?.label === a.label ? 8.6 : 6.5
                                }
                                strokeDasharray={`${Math.max(0, a.frac * 100 - 1.2)} ${100 - Math.max(0, a.frac * 100 - 1.2)}`}
                                strokeDashoffset={25 - a.start * 100}
                                opacity={
                                  aktif && aktif.label !== a.label ? 0.35 : 1
                                }
                                className="cursor-pointer transition-all duration-1000 ease-out"
                                onMouseEnter={() => setDonutActive(a.label)}
                                onMouseLeave={() => setDonutActive(null)}
                                onClick={() =>
                                  setDonutActive(
                                    donutActive === a.label ? null : a.label,
                                  )
                                }
                              >
                                <title>
                                  {a.label}: {a.value} (
                                  {Math.round(a.frac * 100)}%)
                                </title>
                              </circle>
                            ))}
                            {arcs.map((a) => {
                              const ang =
                                ((a.start + a.frac / 2) * 360 - 90) *
                                (Math.PI / 180);
                              return (
                                <text
                                  key={`pct-${a.label}`}
                                  x={21 + 15.9 * Math.cos(ang)}
                                  y={21 + 15.9 * Math.sin(ang)}
                                  textAnchor="middle"
                                  dominantBaseline="central"
                                  fontSize="3.4"
                                  fontWeight="800"
                                  fill="#0a0f0d"
                                  className="pointer-events-none transition-all duration-1000"
                                >
                                  {Math.round(a.frac * 100)}%
                                </text>
                              );
                            })}
                          </svg>
                          <span
                            key={aktif ? aktif.label : `total-${total}`}
                            className="donut-pop pointer-events-none absolute inset-0 flex flex-col items-center justify-center leading-none"
                          >
                            <b
                              className={`font-mono text-[16px] ${aktif ? aktif.cls : "text-foreground"}`}
                            >
                              {aktif ? num(aktif.value) : tg ? total : "—"}
                            </b>
                            <span className="mt-0.5 text-[7.5px] uppercase tracking-wide text-muted-foreground">
                              {aktif ? aktif.label : "total"}
                            </span>
                          </span>
                        </div>
                        <ul className="min-w-0 flex-1 space-y-1.5 text-[9.5px] text-muted-foreground">
                          {arcs.map((a) => (
                            <li
                              key={a.label}
                              className={`flex cursor-pointer items-center gap-1.5 rounded px-1 py-0.5 transition-all duration-300 ${aktif?.label === a.label ? "bg-muted/70" : ""}`}
                              onMouseEnter={() => setDonutActive(a.label)}
                              onMouseLeave={() => setDonutActive(null)}
                              onClick={() =>
                                setDonutActive(
                                  donutActive === a.label ? null : a.label,
                                )
                              }
                            >
                              <span
                                className="h-2.5 w-2.5 shrink-0 rounded-sm transition-transform duration-300"
                                style={{
                                  background: a.color,
                                  transform:
                                    aktif?.label === a.label
                                      ? "scale(1.35)"
                                      : "scale(1)",
                                }}
                              />
                              <a.Icon className={`h-3 w-3 shrink-0 ${a.cls}`} />
                              <span className="flex-1 truncate">{a.label}</span>
                              <b className={`font-mono text-[11px] ${a.cls}`}>
                                {num(a.value)}
                              </b>
                              <span className="w-9 text-right font-mono">
                                {a.value === null
                                  ? "—"
                                  : `${Math.round(a.frac * 100)}%`}
                              </span>
                            </li>
                          ))}
                          <li className="border-t border-border pt-1 text-[8.5px]">
                            Sentuh / arahkan ke segmen untuk menonjolkan
                          </li>
                        </ul>
                      </div>
                      <div
                        className="mt-1.5 grid grid-cols-2 gap-1 border-t border-border pt-1.5 sm:grid-cols-3"
                        data-testid="bot-lingkaran-data-bawah"
                      >
                        {bawah.map((b) => (
                          <div
                            key={b.label}
                            className="min-w-0 rounded border border-border bg-background/40 px-1.5 py-1"
                          >
                            <span className="flex min-w-0 items-center gap-1 text-[8.5px] text-muted-foreground">
                              <b.Icon className={`h-3 w-3 shrink-0 ${b.cls}`} />
                              <span className="flex-1 truncate">{b.label}</span>
                              <span className="shrink-0 font-mono">
                                {pctText(b.pct)}
                              </span>
                            </span>
                            <span
                              className={`block truncate font-mono text-[12px] font-bold leading-tight ${b.cls}`}
                            >
                              {b.value}
                            </span>
                            <span className="block truncate text-[8px] text-muted-foreground">
                              {b.detail}
                            </span>
                            <span className="mt-0.5 block h-1 overflow-hidden rounded bg-muted">
                              <span
                                className="block h-full rounded transition-all duration-1000 ease-out"
                                style={{
                                  width: `${b.pct ?? 0}%`,
                                  background: b.color,
                                }}
                              />
                            </span>
                          </div>
                        ))}
                      </div>
                    </div>
                  );
                };
                const activity = (panel: (typeof panels)[number]) => (
                  <div className="mt-1 flex items-center gap-1.5">
                    <span className="font-mono text-[8.5px] text-muted-foreground">
                      AKTIVITAS
                    </span>
                    <div className="h-1.5 flex-1 overflow-hidden rounded bg-muted">
                      <div
                        className={`h-full rounded ${panel.bar} transition-all duration-1000`}
                        style={{ width: `${panel.pct ?? 0}%` }}
                      />
                    </div>
                    <span
                      className={`font-mono text-[9px] font-bold ${panel.accent}`}
                    >
                      {pctText(panel.pct)}
                    </span>
                  </div>
                );
                return (
                  <>
                    <div
                      className={`${card} flex flex-col`}
                      data-testid="bot-panel"
                    >
                      <div className="mb-1 flex items-center justify-between gap-2 border-b border-border pb-1">
                        <h3 className="flex min-w-0 items-center gap-1.5 truncate text-[11px] font-bold uppercase tracking-wider text-foreground">
                          <Bot className="h-4 w-4 shrink-0 text-emerald-400" />
                          <span className="truncate">
                            BOT — Pelanggan · Operator · Telegram Operator
                          </span>
                          <span className="relative flex h-2 w-2 shrink-0">
                            <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60" />
                            <span className="relative inline-flex h-2 w-2 rounded-full bg-emerald-400" />
                          </span>
                        </h3>
                        <span className="shrink-0 font-mono text-[9px] text-muted-foreground">{`${wibClock.format(new Date(nowSec * 1000))} WIB`}</span>
                      </div>
                      {panelsReason && (
                        <p
                          data-testid="bot-panels-reason"
                          className="mb-1.5 rounded border border-amber-800/60 bg-amber-950/40 px-1.5 py-1 font-mono text-[9px] text-amber-200"
                        >
                          — {panelsReason}; angka tampil sesudah sumber masuk,
                          dicoba lagi otomatis.
                        </p>
                      )}
                      <div className="flex flex-col gap-1.5">
                        {botSections.map((panel) => (
                          <section
                            key={panel.testid}
                            data-testid={panel.testid}
                            className={`flex flex-col rounded-md border p-1.5 ${panel.theme}`}
                          >
                            <div className="mb-1 flex items-center justify-between gap-2">
                              <h4
                                className={`flex items-center gap-1.5 rounded px-1.5 py-0.5 text-[10px] font-bold uppercase tracking-wider ${panel.chip}`}
                              >
                                {panel.logo ? (
                                  <PlatformLogo
                                    id={panel.logo}
                                    name={panel.title}
                                  />
                                ) : (
                                  <Bot
                                    className={`h-3.5 w-3.5 shrink-0 ${panel.accent}`}
                                  />
                                )}
                                {panel.title}
                              </h4>
                              <span
                                className={`font-mono text-[9px] font-bold ${panel.accent}`}
                              >
                                {pctText(panel.pct)}
                              </span>
                            </div>
                            {renderRows(panel, true)}
                            {botChart(panel)}
                          </section>
                        ))}
                      </div>
                    </div>
                    <div
                      className={`${card} flex flex-col`}
                      data-testid={waPanel.testid}
                    >
                      <div className="mb-1 flex items-center justify-between gap-2 border-b border-border pb-1">
                        <h3 className="flex min-w-0 items-center gap-1.5 truncate text-[10.5px] font-bold uppercase tracking-wider text-foreground">
                          <PlatformLogo id="whatsapp" name={waPanel.title} />
                          <span className="truncate">{waPanel.title}</span>
                          <span className="relative flex h-2 w-2 shrink-0">
                            <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60" />
                            <span className="relative inline-flex h-2 w-2 rounded-full bg-emerald-400" />
                          </span>
                        </h3>
                        <span className="shrink-0 font-mono text-[9px] text-muted-foreground">{`${wibClock.format(new Date(nowSec * 1000))} WIB`}</span>
                      </div>
                      {renderRows(waPanel)}
                      {activity(waPanel)}
                      <div
                        className="mt-1.5 grid grid-cols-2 gap-1.5"
                        data-testid="wa-variasi"
                      >
                        <div className="rounded border border-border bg-background/40 p-1.5 text-center">
                          <svg
                            viewBox="0 0 100 54"
                            className="mx-auto h-11 w-full"
                            role="img"
                            aria-label="Gauge terkirim WhatsApp"
                          >
                            <path
                              d="M8 50 A42 42 0 0 1 92 50"
                              fill="none"
                              stroke="currentColor"
                              strokeWidth="9"
                              strokeLinecap="round"
                              className="text-muted"
                            />
                            <path
                              d="M8 50 A42 42 0 0 1 92 50"
                              fill="none"
                              stroke="#10b981"
                              strokeWidth="9"
                              strokeLinecap="round"
                              strokeDasharray={`${((waPanel.pct ?? 0) / 100) * 132} 132`}
                              className="transition-all duration-1000"
                            />
                            <text
                              x="50"
                              y="46"
                              textAnchor="middle"
                              fill="currentColor"
                              fontSize="15"
                              fontWeight="bold"
                              className="text-foreground"
                            >
                              {pctText(waPanel.pct)}
                            </text>
                          </svg>
                          <div className="font-mono text-[8.5px] text-muted-foreground">
                            Terkirim berhasil
                          </div>
                        </div>
                        <div className="rounded border border-border bg-background/40 p-1.5 font-mono text-[8.5px]">
                          <div className="flex justify-between text-muted-foreground">
                            <span>Antrean</span>
                            <b className="text-amber-300">{num(waAntre)}</b>
                          </div>
                          <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
                            <div
                              className="h-full rounded-full bg-amber-400 transition-all duration-1000"
                              style={{
                                width: `${Math.min(100, ((waAntre ?? 0) / 5) * 100)}%`,
                              }}
                            />
                          </div>
                          <div className="mt-1.5 flex justify-between text-muted-foreground">
                            <span>Dibaca</span>
                            <b className="text-teal-300">
                              {num(wa?.dibacaHariIni)}
                            </b>
                          </div>
                          <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-muted">
                            <div
                              className="h-full rounded-full bg-teal-400 transition-all duration-1000"
                              style={{
                                width: `${wa?.dibacaHariIni != null && waTerkirim ? Math.min(100, (wa.dibacaHariIni / Math.max(1, waTerkirim)) * 100) : 0}%`,
                              }}
                            />
                          </div>
                        </div>
                      </div>
                    </div>
                  </>
                );
              })()}
            </div>
          }
        </section>

        {/* KOLOM KANAN */}
        <section className="flex min-h-0 flex-col gap-1.5 overflow-y-auto pr-0.5 lg:col-span-4 [&>*]:shrink-0">
          <div
            className={`${card} flex shrink-0 flex-col justify-between`}
            data-testid="map-card"
          >
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
              <h2 className="text-xs font-bold text-foreground flex items-center gap-1.5">
                <MapPin className="w-2.5 h-2.5 text-emerald-500 shrink-0" />
                Sebaran Pelanggan &amp; ODP
              </h2>
            </div>

            <div className="relative w-full h-[132px] shrink-0 rounded sm:h-[150px] overflow-hidden border border-border bg-muted/20">
              <CustomerMap fill />
            </div>

            <div
              className="mt-1 pt-1 border-t border-border flex flex-wrap items-center justify-between gap-x-2 text-[10px] text-muted-foreground"
              data-testid="map-status-counts"
            >
              <span className="flex items-center gap-1">
                <CheckCircle2 className="w-2.5 h-2.5 text-emerald-500 shrink-0" />
                Normal{" "}
                <b className="font-mono text-foreground">
                  {hasData ? normalCount : "—"}
                </b>
              </span>
              <span className="flex items-center gap-1">
                <AlertTriangle className="w-2.5 h-2.5 text-amber-500 shrink-0" />
                Lemah{" "}
                <b className="font-mono text-foreground">
                  {hasData ? weakSignalCount : "—"}
                </b>
              </span>
              <span className="flex items-center gap-1">
                <Ban className="w-2.5 h-2.5 text-yellow-500 shrink-0" />
                Isolir{" "}
                <b className="font-mono text-foreground">
                  {hasData ? isolirMapCount : "—"}
                </b>
              </span>
              <span className="flex items-center gap-1">
                <XCircle className="w-2.5 h-2.5 text-rose-500 shrink-0" />
                Putus/LOS{" "}
                <b className="font-mono text-foreground">
                  {hasData ? putusMapCount : "—"}
                </b>
              </span>
            </div>
          </div>

          {/* Latensi TCP round-trip nyata dari backend ke router, OLT, dan DNS publik */}
          <div className={card} data-testid="latency-panel">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
              <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                <Activity className="w-2.5 h-2.5 text-emerald-500 shrink-0" />
                Latensi Gateway &amp; Perangkat
              </h3>
              <span className="text-[9px] text-muted-foreground font-mono">
                {t?.latency.avgLatencyMs != null
                  ? `Rata-rata: ${t.latency.avgLatencyMs} ms`
                  : t?.latency.measuredAt
                    ? "Tidak terjangkau"
                    : "Mengukur..."}
              </span>
            </div>
            <div className="grid grid-cols-2 gap-1.5 font-mono">
              {latencyRows.map((gw) => (
                <div
                  key={gw.name}
                  className="p-1 px-1.5 rounded bg-muted/50 border border-border"
                >
                  <div className="flex items-center justify-between">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <LatencyIcon name={gw.name} />
                      <span className="text-[9.5px] text-foreground/90 truncate">
                        {gw.name}
                      </span>
                      <span
                        className={`h-1.5 w-1.5 shrink-0 rounded-full ${gw.online ? "bg-emerald-400" : "bg-amber-400"}`}
                      />
                    </div>
                    <span className="text-[10px] text-foreground font-semibold shrink-0 ml-1.5">
                      {gw.ms !== null ? `${gw.ms} ms` : "—"}
                    </span>
                  </div>
                  <div className="mt-1 h-1 overflow-hidden rounded-full bg-muted">
                    <div
                      className={`h-full rounded-full transition-all duration-1000 ${gw.ms !== null && gw.ms > 18 ? "bg-amber-400" : "bg-emerald-400"}`}
                      style={{
                        width: `${gw.ms !== null ? Math.min(100, (gw.ms / 30) * 100) : 0}%`,
                      }}
                    />
                  </div>
                </div>
              ))}
            </div>
          </div>

          {
            <>
              {/* Ping platform: TCP 443 dari server NOC (prober Go, cache 45 dtk) */}
              <div className={card} data-testid="ping-platform-panel">
                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
                  <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                    <Globe className="w-2.5 h-2.5 text-emerald-500 shrink-0" />
                    Ping Platform
                  </h3>
                  <span className="text-[9px] text-muted-foreground font-mono">
                    {panelsData?.pingLabel ?? "TCP 443"}
                  </span>
                </div>
                {pingRows.length === 0 && (
                  <p className="p-1.5 text-center font-mono text-[10px] text-muted-foreground">
                    — {panelsReason ?? "ping platform belum masuk"}
                  </p>
                )}
                <div className="grid grid-cols-2 gap-1 font-mono">
                  {pingRows.map((pl) => (
                    <div
                      key={pl.name}
                      className="p-1 px-1.5 rounded bg-muted/50 border border-border min-w-0"
                    >
                      <div className="flex items-center gap-1.5">
                        <PlatformLogo id={pl.id} name={pl.name} />
                        <span className="min-w-0 flex-1 truncate text-[9.5px] text-foreground/90">
                          {pl.name}
                        </span>
                        <span
                          className={`h-1.5 w-1.5 shrink-0 rounded-full ${pl.status === "online" ? "bg-emerald-400" : "bg-rose-400"}`}
                        />
                        <span className="shrink-0 text-[10px] font-semibold text-foreground">
                          {pl.latencyMs !== null ? `${pl.latencyMs} ms` : "—"}
                        </span>
                      </div>
                      <div className="mt-1 h-1 overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all duration-1000 ${pl.latencyMs !== null && pl.latencyMs > 35 ? "bg-amber-400" : "bg-teal-400"}`}
                          style={{
                            width: `${pl.latencyMs !== null ? Math.min(100, (pl.latencyMs / 55) * 100) : 0}%`,
                          }}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              {/* Status Platform: gangguan turunan ping TCP platform di
                  atas. Bukan laporan pengguna Downdetector. */}
              <div className={card} data-testid="status-platform-panel">
                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
                  <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                    <Radar className="w-2.5 h-2.5 text-amber-500 shrink-0" />
                    Status Platform
                  </h3>
                  <span className="text-[9px] text-muted-foreground font-mono">
                    turunan ping TCP
                  </span>
                </div>
                <div
                  className="mb-1 flex items-center gap-2 rounded border border-border bg-background/40 px-1.5 py-1 font-mono text-[8.5px]"
                  data-testid="status-platform-ringkas"
                >
                  <svg
                    viewBox="0 0 36 36"
                    className="h-9 w-9 shrink-0 -rotate-90"
                    role="img"
                    aria-label="Lingkaran status platform"
                  >
                    <circle
                      cx="18"
                      cy="18"
                      r="14"
                      fill="none"
                      stroke="#fb7185"
                      strokeWidth="6"
                    />
                    <circle
                      cx="18"
                      cy="18"
                      r="14"
                      fill="none"
                      stroke="#10b981"
                      strokeWidth="6"
                      strokeDasharray={`${pingRows.length > 0 ? (pingRows.filter((x) => !x.gangguan).length / pingRows.length) * 87.96 : 0} 87.96`}
                      className="transition-all duration-1000"
                    />
                  </svg>
                  <span className="text-emerald-400">
                    <b>
                      {pingRows.length
                        ? pingRows.filter((x) => !x.gangguan).length
                        : "—"}
                    </b>{" "}
                    normal
                  </span>
                  <span className="text-rose-400">
                    <b>
                      {pingRows.length
                        ? pingRows.filter((x) => x.gangguan).length
                        : "—"}
                    </b>{" "}
                    gangguan
                  </span>
                  <span className="ml-auto text-muted-foreground">
                    bukan laporan pengguna
                  </span>
                </div>
                <div className="grid grid-cols-2 gap-1 font-mono">
                  {pingRows.map((pl) => (
                    <div
                      key={pl.name}
                      className="p-1 px-1.5 rounded bg-muted/50 border border-border min-w-0"
                    >
                      <div className="flex items-center gap-1.5">
                        <PlatformLogo id={pl.id} name={pl.name} />
                        <span className="min-w-0 flex-1 truncate text-[9.5px] text-foreground/90">
                          {pl.name}
                        </span>
                        <span
                          className={`shrink-0 rounded border px-1 text-[8px] font-bold ${pl.gangguan ? "bg-rose-950/60 text-rose-300 border-rose-800" : "bg-emerald-950/60 text-emerald-300 border-emerald-800"}`}
                        >
                          {pl.gangguan ? "Gangguan" : "Normal"}
                        </span>
                        <span className="shrink-0 text-[9px] text-muted-foreground">
                          {pl.latencyMs !== null
                            ? `${pl.latencyMs} ms`
                            : "gagal"}
                        </span>
                      </div>
                      <div className="mt-1 h-1 overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all duration-1000 ${pl.gangguan ? "bg-rose-400" : "bg-emerald-400"}`}
                          style={{
                            width: `${pl.latencyMs !== null ? Math.min(100, (pl.latencyMs / 380) * 100) : 100}%`,
                          }}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            </>
          }

          {/* Redaman optik kritis dari database OLT (olt_onus + customers) */}
          <div className={card} data-testid="optics-panel">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
              <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                <AlertTriangle className="w-2.5 h-2.5 text-amber-500 shrink-0" />
                Redaman Optik Kritis
              </h3>
              <span className="text-[9px] px-1.5 rounded bg-muted text-foreground border border-border font-mono">
                {t ? `Batas: ${t.criticalOpticalDbm} dBm` : "—"}
              </span>
            </div>
            <div className="max-h-28 space-y-1 overflow-y-auto pr-0.5">
              {optics.length > 0 ? (
                optics.map((onu) => (
                  <div
                    key={onu.id}
                    className="p-1 rounded bg-muted/50 border border-border flex items-center justify-between"
                  >
                    <div className="min-w-0">
                      <div className="font-semibold text-foreground text-[10.5px] flex items-center gap-1.5">
                        <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-rose-800 bg-rose-950/60">
                          <User className="h-2.5 w-2.5 text-rose-300" />
                        </span>
                        <span className="truncate max-w-[150px]">
                          {onu.user}
                        </span>
                        <span className="text-[9px] text-muted-foreground font-mono font-normal">
                          {onu.pon}
                        </span>
                      </div>
                      <div className="text-[9px] text-muted-foreground mt-0.5 truncate max-w-[200px]">
                        {onu.odp}
                      </div>
                      <div className="mt-1 h-1 w-28 overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all duration-1000 ${onu.rx <= -28 ? "bg-rose-400" : "bg-amber-400"}`}
                          style={{
                            width: `${Math.max(4, Math.min(100, ((onu.rx + 34) / 12) * 100))}%`,
                          }}
                        />
                      </div>
                    </div>
                    <div className="text-right shrink-0">
                      <div className="text-foreground font-bold font-mono text-[10.5px]">
                        {onu.rx.toFixed(1)} dBm
                      </div>
                      <span
                        className={`text-[8px] px-1 rounded border ${
                          onu.badge === "Critical"
                            ? "bg-rose-950/60 text-rose-300 border-rose-800"
                            : "bg-amber-950/60 text-amber-300 border-amber-800"
                        }`}
                      >
                        {onu.badge}
                      </span>
                    </div>
                  </div>
                ))
              ) : (
                <div className="p-1.5 text-center text-muted-foreground font-mono text-[10px]">
                  {t
                    ? `Semua sinyal optik ONT dalam batas normal (> ${t.criticalOpticalDbm} dBm).`
                    : "—"}
                </div>
              )}
            </div>
          </div>

          {/* Pelanggan menunggak dari RunsNet (tab=delinquent) */}
          {(() => {
            const rows = menunggak ?? [];
            const isIsolir = (status: string) =>
              status.toLowerCase().includes("isolir");
            const isolirRows = rows.filter((c) => isIsolir(c.status));
            const totalDebt = rows.reduce((a, c) => a + c.totalDebt, 0);
            const maksDebt = Math.max(1, ...rows.map((c) => c.totalDebt));
            const rupiah = (n: number) => `Rp${formatInteger(Math.round(n))}`;
            return (
              <div className={card} data-testid="arrears-panel">
                <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
                  <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                    <Receipt className="w-2.5 h-2.5 text-amber-500 shrink-0" />
                    Pelanggan Menunggak
                  </h3>
                  <span className="text-[9px] text-muted-foreground font-mono">
                    RunsNet
                  </span>
                </div>
                <div
                  className="mb-1 flex items-center gap-2 rounded border border-border bg-background/40 px-1.5 py-1 font-mono text-[8.5px]"
                  data-testid="menunggak-ringkas"
                >
                  <svg
                    viewBox="0 0 36 36"
                    className="h-9 w-9 shrink-0 -rotate-90"
                    role="img"
                    aria-label="Lingkaran isolir menunggak"
                  >
                    <circle
                      cx="18"
                      cy="18"
                      r="14"
                      fill="none"
                      stroke="#facc15"
                      strokeWidth="6"
                    />
                    <circle
                      cx="18"
                      cy="18"
                      r="14"
                      fill="none"
                      stroke="#fb7185"
                      strokeWidth="6"
                      strokeDasharray={`${rows.length > 0 ? (isolirRows.length / rows.length) * 87.96 : 0} 87.96`}
                      className="transition-all duration-1000"
                    />
                  </svg>
                  <span className="text-rose-400">
                    <b>{menunggak ? isolirRows.length : "—"}</b> isolir
                  </span>
                  <span className="text-yellow-300">
                    <b>{menunggak ? rows.length - isolirRows.length : "—"}</b>{" "}
                    belum isolir
                  </span>
                  <span className="ml-auto text-muted-foreground">
                    total{" "}
                    <b className="text-foreground">
                      {menunggak ? rupiah(totalDebt) : "—"}
                    </b>
                  </span>
                </div>
                <div className="max-h-28 space-y-1 overflow-y-auto pr-0.5">
                  {menunggak === null ? (
                    <div className="p-1.5 text-center text-muted-foreground font-mono text-[10px]">
                      —{" "}
                      {runsnetLoading
                        ? "memuat RunsNet…"
                        : (runsnetError ?? "RunsNet belum terbaca")}
                    </div>
                  ) : rows.length === 0 ? (
                    <div className="p-1.5 text-center text-muted-foreground font-mono text-[10px]">
                      Tidak ada pelanggan menunggak.
                    </div>
                  ) : (
                    rows.map((c) => {
                      const isolir = isIsolir(c.status);
                      return (
                        <div
                          key={`${c.custName}-${c.oldestDueDate ?? ""}`}
                          className="p-1 rounded bg-muted/50 border border-border flex items-center justify-between gap-1.5"
                        >
                          <div className="flex min-w-0 items-center gap-1.5">
                            <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-full border border-amber-800 bg-amber-950/60">
                              <User className="h-2.5 w-2.5 text-amber-300" />
                            </span>
                            <div className="min-w-0">
                              <div className="truncate text-[10.5px] font-semibold text-foreground">
                                {c.custName}
                              </div>
                              <div className="text-[9px] text-muted-foreground">
                                {c.unpaidCount} tagihan
                                {c.oldestDueDate
                                  ? ` · jatuh tempo ${c.oldestDueDate}`
                                  : ""}
                              </div>
                              <div className="mt-1 h-1 w-24 overflow-hidden rounded-full bg-muted">
                                <div
                                  className={`h-full rounded-full transition-all duration-1000 ${isolir ? "bg-rose-400" : "bg-amber-400"}`}
                                  style={{
                                    width: `${(c.totalDebt / maksDebt) * 100}%`,
                                  }}
                                />
                              </div>
                            </div>
                          </div>
                          <div className="shrink-0 text-right">
                            <div className="font-mono text-[10.5px] font-bold text-foreground">
                              {rupiah(c.totalDebt)}
                            </div>
                            <span
                              className={`text-[8px] px-1 rounded border ${isolir ? "bg-rose-950/60 text-rose-300 border-rose-800" : "bg-amber-950/60 text-amber-300 border-amber-800"}`}
                            >
                              {isolir ? "Isolir" : "Belum isolir"}
                            </span>
                          </div>
                        </div>
                      );
                    })
                  )}
                </div>
              </div>
            );
          })()}

          {/* Status pelanggan, minimal (tabel lengkap ada di /app/pelanggan) */}
          <div className={card} data-testid="customer-status">
            <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 mb-1 min-w-0">
              <h3 className="text-[10.5px] font-bold uppercase tracking-wider text-foreground flex items-center gap-1.5">
                <Users className="w-2.5 h-2.5 text-emerald-400 shrink-0" />
                Status Pelanggan
              </h3>
              <Link
                prefetch={false}
                href="/app/pelanggan"
                className="text-[10px] text-emerald-500 hover:underline"
              >
                Daftar pelanggan →
              </Link>
            </div>
            <div className="flex items-center gap-4 font-mono">
              {
                <svg
                  viewBox="0 0 36 36"
                  className="h-11 w-11 shrink-0 -rotate-90"
                  role="img"
                  aria-label="Lingkaran status pelanggan"
                >
                  <circle
                    cx="18"
                    cy="18"
                    r="14"
                    fill="none"
                    stroke="#fb7185"
                    strokeWidth="6"
                  />
                  <circle
                    cx="18"
                    cy="18"
                    r="14"
                    fill="none"
                    stroke="#10b981"
                    strokeWidth="6"
                    strokeDasharray={`${(Number(onlinePct) / 100) * 87.96} 87.96`}
                    className="transition-all duration-1000"
                  />
                </svg>
              }
              <span className="text-emerald-400">
                <b className="text-base text-foreground">{kpi(onlineCount)}</b>{" "}
                online
              </span>
              <span className="text-rose-400">
                <b className="text-base text-foreground">{kpi(offlineCount)}</b>{" "}
                offline
              </span>
              <span className="text-amber-400">
                <b className="text-base text-foreground">
                  {kpi(weakSignalCount)}
                </b>{" "}
                lemah
              </span>
              <span className="ml-auto text-[10px] text-muted-foreground">
                {hasData
                  ? `${pctLabel(onlinePct)}% dari ${formatInteger(totalCust)}`
                  : ""}
              </span>
            </div>
            <div className="mt-1.5 flex h-1 overflow-hidden rounded-full bg-muted">
              <div
                className="bg-emerald-400"
                style={{ width: `${onlinePct}%` }}
              />
              <div
                className="bg-rose-500"
                style={{ width: `${offlinePct}%` }}
              />
            </div>
          </div>

          {/* Aktivitas notifikasi per jam: bucket 12 jam wa_outbox +
              whatsapp_logs (terkirim) dan alerts (alert), polling 20 detik. */}
          {(() => {
            const akt = panelsData?.aktivitas;
            const bars = akt?.buckets12Jam ?? [];
            const maksBar = Math.max(
              1,
              ...bars.map((b) => Math.max(b.terkirim, b.alert)),
            );
            const jamWib =
              Number(
                new Intl.DateTimeFormat("id-ID", {
                  hour: "2-digit",
                  hour12: false,
                  timeZone: "Asia/Jakarta",
                }).format(new Date(nowSec * 1000)),
              ) % 24;
            const jamLabel = (i: number) =>
              `${String((jamWib + 24 - (11 - i)) % 24).padStart(2, "0")}.00`;
            const tersibuk =
              bars.length > 0
                ? bars.reduce(
                    (best, b, i) =>
                      b.terkirim + b.alert >
                      bars[best].terkirim + bars[best].alert
                        ? i
                        : best,
                    0,
                  )
                : -1;
            const jenis = [
              {
                label: "Alert",
                value: akt?.alertHariIni ?? 0,
                color: "#fb923c",
                cls: "text-orange-400",
              },
              {
                label: "Tagihan",
                value: akt?.tagihanHariIni ?? 0,
                color: "#2dd4bf",
                cls: "text-teal-300",
              },
              {
                label: "Gangguan aktif",
                value: akt?.alertAktif ?? 0,
                color: "#facc15",
                cls: "text-yellow-300",
              },
              {
                label: "Info",
                value: akt?.infoHariIni ?? 0,
                color: "#10b981",
                cls: "text-emerald-400",
              },
            ];
            const jenisTotal = jenis.reduce((s, j) => s + j.value, 0);
            let donutAcc = 0;
            const donutSegs = jenis.map((j) => {
              const frac = jenisTotal > 0 ? j.value / jenisTotal : 0;
              const seg = { ...j, frac, start: donutAcc };
              donutAcc += frac;
              return seg;
            });
            const terkirimPct = akt
              ? persen(
                  akt.terkirimHariIni,
                  akt.terkirimHariIni + akt.gagalHariIni,
                )
              : null;
            const antre = akt?.antreSekarang ?? 0;
            const antrePct = akt
              ? persen(akt.terkirimHariIni, akt.terkirimHariIni + antre)
              : null;
            const terbaru = (akt?.terbaru ?? []).map((n) => ({
              Icon:
                n.jenis === "alert"
                  ? ShieldAlert
                  : n.jenis === "info"
                    ? BellRing
                    : ReceiptText,
              teks: n.label,
              status:
                n.status === "sent"
                  ? "Terkirim"
                  : n.status === "failed"
                    ? "Gagal"
                    : n.status === "pending"
                      ? "Antre"
                      : n.status === "active"
                        ? "Aktif"
                        : n.status,
              at: n.at,
              cls:
                n.jenis === "alert"
                  ? "text-orange-400"
                  : n.jenis === "info"
                    ? "text-emerald-400"
                    : "text-teal-300",
              badge:
                n.jenis === "alert"
                  ? "bg-orange-400/15 text-orange-300"
                  : n.jenis === "info"
                    ? "bg-emerald-400/15 text-emerald-300"
                    : "bg-teal-400/15 text-teal-300",
            }));
            const rows = [
              {
                Icon: Zap,
                label: "Jam tersibuk",
                value: tersibuk >= 0 ? jamLabel(tersibuk) : "—",
                cls: "text-amber-300",
                detail:
                  tersibuk >= 0
                    ? `${bars[tersibuk].terkirim + bars[tersibuk].alert} notifikasi`
                    : "12 jam terakhir",
              },
              {
                Icon: Activity,
                label: "Rata-rata per jam",
                value:
                  bars.length > 0
                    ? String(
                        Math.round(
                          bars.reduce((s, b) => s + b.terkirim + b.alert, 0) /
                            bars.length,
                        ),
                      )
                    : "—",
                cls: "text-teal-300",
                detail: "12 jam terakhir",
              },
              {
                Icon: ShieldAlert,
                label: "Prioritas tinggi",
                value: num(akt?.alertKritisHariIni),
                cls: "text-orange-400",
                detail: "alert kritis hari ini",
              },
              {
                Icon: BellRing,
                label: "Alert aktif",
                value: num(akt?.alertAktif),
                cls: "text-amber-400",
                detail: "belum selesai",
              },
              {
                Icon: TriangleAlert,
                label: "Gagal kirim",
                value: num(akt?.gagalHariIni),
                cls: "text-rose-400",
                detail: "hari ini, semua jalur",
              },
              {
                Icon: Hourglass,
                label: "Antre sekarang",
                value: num(akt?.antreSekarang),
                cls: "text-emerald-400",
                detail: "menunggu giliran kirim",
              },
            ];
            return (
              <div
                className={`${card} flex min-h-[220px] flex-1 flex-col`}
                data-testid="aktivitas-notifikasi-card"
              >
                <div className="mb-1 flex items-center justify-between gap-2">
                  <h3 className="flex min-w-0 items-center gap-1.5 truncate text-[10.5px] font-bold uppercase tracking-wider text-foreground">
                    <Activity className="h-3 w-3 shrink-0 text-emerald-400" />
                    <span className="truncate">
                      Aktivitas Notifikasi per Jam
                    </span>
                    <span className="relative flex h-1.5 w-1.5 shrink-0">
                      <span className="absolute h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60" />
                      <span className="relative h-1.5 w-1.5 rounded-full bg-emerald-400" />
                    </span>
                  </h3>
                  <span className="shrink-0 font-mono text-[9px] text-muted-foreground">{`${wibClock.format(new Date(nowSec * 1000))} WIB`}</span>
                </div>
                <div className="mb-0.5 flex items-center justify-end gap-2 font-mono text-[8.5px] text-muted-foreground">
                  <span className="flex items-center gap-1">
                    <span className="h-2 w-2 rounded-sm bg-emerald-500" />
                    Terkirim{" "}
                    <b className="text-emerald-400">
                      {bars.at(-1)?.terkirim ?? "—"}
                    </b>
                  </span>
                  <span className="flex items-center gap-1">
                    <span className="h-2 w-2 rounded-sm bg-orange-400" />
                    Alert{" "}
                    <b className="text-orange-400">
                      {bars.at(-1)?.alert ?? "—"}
                    </b>
                  </span>
                </div>
                <svg
                  viewBox="0 0 100 36"
                  preserveAspectRatio="none"
                  className="min-h-[72px] w-full flex-1"
                  role="img"
                  aria-label="Grafik batang aktivitas notifikasi per jam"
                >
                  {[9, 18, 27].map((y) => (
                    <line
                      key={y}
                      x1="0"
                      x2="100"
                      y1={y}
                      y2={y}
                      stroke="currentColor"
                      strokeWidth="0.3"
                      className="text-border"
                    />
                  ))}
                  {bars.map((b, i) => (
                    <g key={i}>
                      <rect
                        x={i * 8.33 + 1.2}
                        y={34 - (b.terkirim / maksBar) * 30}
                        width="3.4"
                        height={(b.terkirim / maksBar) * 30}
                        rx="0.6"
                        fill="#10b981"
                        className="transition-all duration-1000"
                      />
                      <rect
                        x={i * 8.33 + 5}
                        y={34 - (b.alert / maksBar) * 30}
                        width="2.2"
                        height={(b.alert / maksBar) * 30}
                        rx="0.6"
                        fill="#fb923c"
                        className="transition-all duration-1000"
                      />
                    </g>
                  ))}
                </svg>
                <div className="flex justify-between font-mono text-[8px] text-muted-foreground">
                  <span>{jamLabel(0)}</span>
                  <span>jam ini {jamLabel(11)}</span>
                </div>
                <div
                  className="mt-1.5 grid grid-cols-2 gap-1.5"
                  data-testid="aktivitas-variasi"
                >
                  <div className="flex items-center gap-2 rounded border border-border bg-background/40 p-1.5">
                    <svg
                      viewBox="0 0 36 36"
                      className="h-14 w-14 shrink-0 -rotate-90"
                      role="img"
                      aria-label="Lingkaran jenis notifikasi"
                    >
                      <circle
                        cx="18"
                        cy="18"
                        r="14"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="5"
                        className="text-muted"
                      />
                      {donutSegs.map((j) => (
                        <circle
                          key={j.label}
                          cx="18"
                          cy="18"
                          r="14"
                          fill="none"
                          stroke={j.color}
                          strokeWidth="5"
                          strokeDasharray={`${j.frac * 87.96} 87.96`}
                          strokeDashoffset={-j.start * 87.96}
                          className="transition-all duration-1000"
                        />
                      ))}
                    </svg>
                    <div className="min-w-0 font-mono text-[8.5px] leading-relaxed">
                      <div className="font-bold text-foreground">
                        {akt ? `${jenisTotal} notifikasi` : "—"}
                      </div>
                      {jenis.map((j) => (
                        <div key={j.label} className="flex items-center gap-1">
                          <span
                            className="h-1.5 w-1.5 shrink-0 rounded-full"
                            style={{ background: j.color }}
                          />
                          <span className="truncate text-muted-foreground">
                            {j.label}
                          </span>
                          <b className={j.cls}>{j.value}</b>
                        </div>
                      ))}
                    </div>
                  </div>
                  <div className="rounded border border-border bg-background/40 p-1.5">
                    <div className="flex items-center justify-between font-mono text-[8.5px] text-muted-foreground">
                      <span>Terkirim berhasil</span>
                      <b className="text-emerald-400">{pctText(terkirimPct)}</b>
                    </div>
                    <svg
                      viewBox="0 0 100 54"
                      className="mx-auto h-12 w-full"
                      role="img"
                      aria-label="Gauge persen terkirim berhasil"
                    >
                      <path
                        d="M8 50 A42 42 0 0 1 92 50"
                        fill="none"
                        stroke="currentColor"
                        strokeWidth="9"
                        strokeLinecap="round"
                        className="text-muted"
                      />
                      <path
                        d="M8 50 A42 42 0 0 1 92 50"
                        fill="none"
                        stroke="#10b981"
                        strokeWidth="9"
                        strokeLinecap="round"
                        strokeDasharray={`${((terkirimPct ?? 0) / 100) * 132} 132`}
                        className="transition-all duration-1000"
                      />
                      <text
                        x="50"
                        y="46"
                        textAnchor="middle"
                        fill="currentColor"
                        fontSize="15"
                        fontWeight="bold"
                        className="text-foreground"
                      >
                        {pctText(terkirimPct)}
                      </text>
                    </svg>
                    <div className="flex items-center justify-between font-mono text-[8.5px] text-muted-foreground">
                      <span>Antrean terkirim</span>
                      <b className="text-teal-300">{pctText(antrePct)}</b>
                    </div>
                    <div className="mt-0.5 h-1.5 overflow-hidden rounded-full bg-muted">
                      <div
                        className="h-full rounded-full bg-teal-400 transition-all duration-1000"
                        style={{ width: `${antrePct ?? 0}%` }}
                      />
                    </div>
                    <div className="mt-0.5 font-mono text-[8px] text-muted-foreground">
                      {akt ? `${antre} menunggu giliran kirim` : "—"}
                    </div>
                  </div>
                </div>
                <div
                  className="mt-1.5 rounded border border-border bg-background/40 p-1.5"
                  data-testid="aktivitas-terbaru"
                >
                  <div className="mb-1 font-mono text-[8.5px] font-bold uppercase tracking-wider text-muted-foreground">
                    Notifikasi terbaru
                  </div>
                  {terbaru.length === 0 ? (
                    <div className="py-0.5 font-mono text-[9px] text-muted-foreground">
                      —
                    </div>
                  ) : (
                    terbaru.map((n) => (
                      <div
                        key={`${n.teks}-${n.at}`}
                        className="flex items-center gap-1.5 py-0.5 font-mono text-[9px]"
                      >
                        <n.Icon className={`h-3 w-3 shrink-0 ${n.cls}`} />
                        <span className="min-w-0 flex-1 truncate text-foreground/90">
                          {n.teks}
                        </span>
                        <span className="shrink-0 text-[8px] text-muted-foreground">
                          {lalu(n.at)}
                        </span>
                        <span
                          className={`shrink-0 rounded px-1 text-[8px] font-bold ${n.badge}`}
                        >
                          {n.status}
                        </span>
                      </div>
                    ))
                  )}
                </div>
                <div className="mt-1 grid grid-cols-2 gap-1 sm:grid-cols-3">
                  {rows.map((r) => (
                    <div
                      key={r.label}
                      className="min-w-0 rounded border border-border bg-background/40 px-1.5 py-0.5"
                    >
                      <span className="flex min-w-0 items-center gap-1 text-[8.5px] text-muted-foreground">
                        <r.Icon className={`h-3 w-3 shrink-0 ${r.cls}`} />
                        <span className="truncate">{r.label}</span>
                      </span>
                      <span
                        className={`block truncate font-mono text-[13px] font-bold leading-tight ${r.cls}`}
                      >
                        {r.value}
                      </span>
                      <span className="block truncate text-[8px] text-muted-foreground">
                        {r.detail}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            );
          })()}
        </section>
      </div>
    </div>
  );
}
