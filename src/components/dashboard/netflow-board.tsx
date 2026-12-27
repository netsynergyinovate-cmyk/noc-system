"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import {
  Activity,
  ArrowDown,
  ArrowDownUp,
  ArrowUp,
  Cable,
  Clock,
  ArrowRightLeft,
  Download,
  Filter,
  Gauge,
  Globe,
  Info,
  Network,
  Radio,
  RefreshCw,
  Router,
  Search,
  Server,
  ShieldAlert,
  ShieldCheck,
  Trophy,
  User,
  Users,
  X,
} from "lucide-react";
import { CustomerLiveCapturePanel } from "./customer-live-capture-panel";
import { TrafficEmptyState } from "@/components/dashboard/traffic-empty-state";
import {
  formatBandwidthRate,
  formatDataVolume,
  formatPacketCount,
  formatTrafficDuration,
} from "@/lib/dashboard/traffic-format-helpers";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { formatAlertTime } from "@/lib/dashboard/alerts";
import { formatInteger } from "@/lib/dashboard/format";
import { TrafficChart } from "@/components/dashboard/traffic-chart";
import { backendGet } from "@/lib/dashboard/backend-api";
import { useSession } from "@/components/session-provider";
import { selectPreviewEnabled } from "@/lib/session-store";
import { useDashboardStore } from "@/lib/dashboard/store";
import {
  buildCustomerFupUsage,
  buildNetflowTimeSeries,
  defaultFlowFilter,
  exportFlowsToCsv,
  exportFupToCsv,
  filterFlows,
  flowPonPort,
  getMockExporters,
  getTopTalkers,
  loadNetflow,
  mapGoExporterToView,
  resolveCustomerForIp,
  summarizeDirectionalNetflow,
  summarizeNetflow,
  type FlowFilter,
  type FlowProtocol,
  type FlowRange,
  type GoCustomerUsageRecord,
  type GoExporterStatus,
  type GoSummaryData,
  type GoTopTalkerRecord,
  type ReceiverHealth,
  type NetflowDirectionalSummary,
  type NetflowRecord,
  type TopTalker,
  type CustomerFupUsage,
  type FupStatus,
} from "@/lib/dashboard/netflow";
import {
  evaluateFlowAnomaly,
  sortFlows,
  type FlowSortOption,
} from "@/lib/dashboard/netflow-filter-sort";
import { NetflowDetailDialog } from "@/components/dashboard/netflow-detail-dialog";
import { usePolled } from "@/lib/dashboard/use-polled";

const REFRESH_MS = 4_000;
const ranges: { value: FlowRange; label: string }[] = [
  { value: "1h", label: "1 Jam" },
  { value: "6h", label: "6 Jam" },
  { value: "12h", label: "12 Jam" },
  { value: "24h", label: "1 Hari" },
  { value: "3d", label: "3 Hari" },
  { value: "7d", label: "7 Hari" },
];
const protocols: FlowProtocol[] = ["TCP", "UDP", "ICMP"];
const ponPorts = [
  "PON-1",
  "PON-2",
  "PON-3",
  "PON-4",
  "PON-5",
  "PON-6",
  "PON-7",
  "PON-8",
];

const sortOptions: { value: string; label: string; sort: FlowSortOption }[] = [
  {
    value: "bytes-desc",
    label: "Ukuran Data (Terbesar)",
    sort: { field: "bytes", direction: "desc" },
  },
  {
    value: "bytes-asc",
    label: "Ukuran Data (Terkecil)",
    sort: { field: "bytes", direction: "asc" },
  },
  {
    value: "packets-desc",
    label: "Paket (Terbanyak)",
    sort: { field: "packets", direction: "desc" },
  },
  {
    value: "throughput-desc",
    label: "Laju Throughput (Tertinggi)",
    sort: { field: "throughput", direction: "desc" },
  },
  {
    value: "duration-desc",
    label: "Durasi (Terlama)",
    sort: { field: "duration", direction: "desc" },
  },
  {
    value: "startedAt-desc",
    label: "Waktu Terbaru",
    sort: { field: "startedAt", direction: "desc" },
  },
];

const selectClass =
  "h-8 min-w-0 max-w-full rounded-md border bg-background px-2 text-xs sm:px-2.5 sm:text-[13px] focus-visible:outline-2 focus-visible:outline-ring";

type NetflowTab =
  | "ringkasan" | "flow" | "pelanggan" | "situs" | "protokol" | "router"
  | "top" | "sesi" | "fup" | "capture" | "exporter" | "anomali" | "audit";

const NETFLOW_TABS: { value: NetflowTab; label: string; short: string; icon: typeof Activity; info: string }[] = [
  { value: "ringkasan", short: "Ringkas", label: "Ringkasan", icon: Activity, info: "KPI Rx/Tx, pemakaian uplink, tren throughput, dan top talkers ringkas pada rentang terpilih." },
  { value: "flow", short: "Flow", label: "Flow", icon: ArrowRightLeft, info: "Flow searah teragregasi per IP asal ke IP tujuan:port dan protokol, dengan download/upload dan terakhir terlihat." },
  { value: "pelanggan", short: "Klien", label: "Pelanggan", icon: Users, info: "Agregat trafik per pelanggan/IP klien dari flow: sesi, download, upload, total, dan terakhir terlihat." },
  { value: "situs", short: "Situs", label: "Situs/Aplikasi", icon: Globe, info: "Perkiraan kategori situs/aplikasi (YouTube, TikTok, Facebook, Instagram, WhatsApp, Telegram, X, Threads, Snapchat, Discord, Gaming, Streaming, Situs 18+, Lainnya) dari prefix IP tujuan yang dikenal, port, dan nama aplikasi flow. Bukan DPI/isi trafik; CDN bersama bisa membuat perkiraan meleset." },
  { value: "protokol", short: "Proto", label: "Protokol", icon: Network, info: "Porsi TCP, UDP, dan ICMP: sesi, download, upload, total volume, dan paket." },
  { value: "router", short: "Router", label: "Router", icon: Router, info: "Agregat flow per router pengirim: sesi, volume, paket, dan terakhir terlihat." },
  { value: "top", short: "Top", label: "Top Talkers", icon: Trophy, info: "Pemakai trafik terbesar yang dipetakan ke pelanggan, sama dengan data Ringkasan." },
  { value: "sesi", short: "Sesi", label: "Sesi", icon: ArrowDownUp, info: "Daftar sesi/percakapan jaringan per flow dengan tombol Detail dan ekspor CSV." },
  { value: "fup", short: "Pakai", label: "Pemakaian", icon: Gauge, info: "Pemakaian pelanggan bahan penilaian FUP: unduh, unggah, total, puncak lonjakan, dan status batas." },
  { value: "capture", short: "Torch", label: "Torch", icon: Radio, info: "Tangkapan akses real-time (Torch) per pelanggan langsung ke router." },
  { value: "exporter", short: "Export", label: "Exporter", icon: Server, info: "Kesehatan penerima NetFlow Go UDP 2055 dan router exporter: format, sampling, flow, paket, terakhir terlihat." },
  { value: "anomali", short: "Anomali", label: "Anomali/DDoS", icon: ShieldAlert, info: "Flow anomali dari evaluateFlowAnomaly, volume besar, laju paket tinggi, ICMP besar, dan terduga target flood/DDoS yang mendominasi paket." },
  { value: "audit", short: "Audit", label: "Audit Keamanan", icon: ShieldCheck, info: "Sesi port sensitif (SSH/Telnet/SMB/RDP/database dan lain-lain), volume sangat besar, kategori Situs 18+, sumber tak dikenal yang ditolak, dan exporter tidak aktif." },
];

function Kpi({
  label,
  value,
  sub,
  tone = "text-primary",
}: {
  label: React.ReactNode;
  value: string;
  sub?: string;
  tone?: string;
}) {
  return (
    <Card className="gap-0 rounded-lg py-1 shadow-xs">
      <CardHeader className={`gap-0 px-2 pb-0 text-[11px] font-semibold leading-tight ${tone}`}>
        <span className="flex min-w-0 items-center gap-1 truncate">{label}</span>
      </CardHeader>
      <CardContent className="space-y-0 px-2">
        <div className="truncate text-[13px] font-bold leading-tight tracking-tight tabular-nums sm:text-[15px]" title={value}>
          {value}
        </div>
        {sub && (
          <p className="line-clamp-2 text-[10px] leading-tight text-muted-foreground" title={sub}>{sub}</p>
        )}
      </CardContent>
    </Card>
  );
}

// Nama pelanggan tampilan utama; PPPoE/IP hanya pendamping kecil.
function CustomerCell({ name, sub }: { name: string; sub?: string }) {
  return (
    <span className="flex min-w-0 flex-1 flex-col">
      <span className="block truncate font-medium leading-tight text-foreground" title={name}>{name}</span>
      {sub && (
        <span className="block truncate text-[11px] leading-tight text-muted-foreground" title={sub}>{sub}</span>
      )}
    </span>
  );
}

// --- Klasifikasi Situs/Aplikasi & agregasi tab tambahan (data existing) ---
export type SiteCategory =
  | "YouTube" | "TikTok" | "Facebook" | "Instagram" | "WhatsApp"
  | "Telegram" | "X" | "Threads" | "Snapchat" | "Discord"
  | "Gaming" | "Streaming" | "CDN Cache" | "Google Cloud" | "Situs 18+" | "Lainnya";

const SITE_PREFIXES: { category: SiteCategory; prefixes: string[] }[] = [
  { category: "YouTube", prefixes: ["142.250.", "142.251.", "172.217.", "216.58.", "74.125.", "108.177.", "209.85.", "64.233.", "66.102.", "72.14.", "173.194.", "216.239.", "64.18.", "35.191.", "130.211.", "172.253.", "203.29.27."] },
  // ByteDance (71.18. AS396986) + Alibaba CDN yang dipakai TikTok.
  { category: "TikTok", prefixes: ["71.18.", "161.117.", "110.242.", "111.225.", "183.232.", "103.136."] },
  // WhatsApp edge Meta (57.144.0.0/14, PTR edgeray-wa-*): dicek sebelum
  // rentang Meta umum supaya tidak tertelan Facebook.
  { category: "WhatsApp", prefixes: ["57.144.", "57.145.", "57.146.", "57.147."] },
  // Cache/CDN lokal & regional yang terbukti dari data live (ASN dicek
  // Team Cymru 20 Des 2026): Java Digital (120.89.91./203.29.27.),
  // Jala Lintas Media (203.161.21.), Edgenext (103.137.169./148.222.160./
  // 156.251.75.), Zenlayer (64.205.204.), Akamai (23.49./23.54./23.55./
  // 23.58./2.17.). Isi CDN bersama tidak bisa dibuktikan dari flow.
  { category: "CDN Cache", prefixes: ["203.161.21.", "103.137.169.", "148.222.160.", "156.251.75.", "64.205.204.", "23.49.", "23.54.", "23.55.", "23.58.", "2.17."] },
  { category: "Google Cloud", prefixes: ["34.101.", "34.160.", "35.190.", "35.191."] },
  // ACE/Tencent (43.159./43.146. AS139341) = infrastruktur game Tencent;
  // Roblox (128.116. AS22697).
  { category: "Gaming", prefixes: ["43.159.", "43.146.", "128.116."] },
  { category: "Telegram", prefixes: ["149.154.16", "149.154.17", "91.108.4.", "91.108.5.", "91.108.56.", "95.161.64."] },
  { category: "X", prefixes: ["104.244.42.", "192.133.76.", "199.16.156.", "199.59.148."] },
  { category: "Discord", prefixes: ["162.159.128.", "162.159.129.", "162.159.130.", "162.159.131.", "162.159.132.", "162.159.133.", "162.159.134.", "162.159.135.", "162.159.136.", "162.159.137.", "66.22."] },
  { category: "Streaming", prefixes: ["45.57.", "198.38.", "198.45.", "185.2.220.", "23.246.", "52.89.", "54.239."] },
  // Meta (Facebook/Instagram/WhatsApp/Threads berbagi rentang): tanpa nama
  // aplikasi dari flow, perkiraan awal Facebook; nama aplikasi menang.
  { category: "Facebook", prefixes: ["31.13.", "157.240.", "179.60.", "185.60.", "69.63.", "69.171.", "173.252.", "204.15.20.", "129.134.", "102.132.", "45.64.40.", "163.70.", "120.89.91."] },
];

const GAMING_PORTS = new Set([3074, 3724, 5055, 5056, 5057, 5058, 6112, 7777, 25565, 27015, 27016, 27017, 27018, 27019, 27020]);

function isPrivateIp(ip: string): boolean {
  const p = ip.split(".").map(Number);
  if (p.length !== 4 || p.some(Number.isNaN)) return false;
  return p[0] === 10 || p[0] === 127 || (p[0] === 172 && p[1] >= 16 && p[1] <= 31) ||
    (p[0] === 192 && p[1] === 168) || (p[0] === 100 && p[1] >= 64 && p[1] <= 127) ||
    (p[0] === 169 && p[1] === 254);
}

interface FlowSides { customer: string; customerSub: string; clientIp: string; remoteIp: string; remotePort: number; download: number; upload: number }
// Nama tampilan/cocok filter: hasil resolusi IP klien menang; customerName
// mentah dari flow hanya cadangan bila IP belum terpetakan.
function resolvedCustomerName(f: NetflowRecord): string {
  const down = f.direction === "down" || (isPrivateIp(f.dstIp) && !isPrivateIp(f.srcIp));
  const clientIp = down ? f.dstIp : f.srcIp;
  return resolveCustomerForIp(clientIp)?.name?.trim() || f.customerName?.trim() || "Belum terpetakan";
}
function flowSides(f: NetflowRecord): FlowSides {
  const srcPrivate = isPrivateIp(f.srcIp);
  const dstPrivate = isPrivateIp(f.dstIp);
  const down = f.direction === "down" || (dstPrivate && !srcPrivate);
  const clientIp = down ? f.dstIp : f.srcIp;
  const name = resolvedCustomerName(f);
  return {
    customer: name,
    customerSub: [f.pppoeUsername, clientIp].filter(Boolean).join(" · "),
    clientIp,
    remoteIp: down ? f.srcIp : f.dstIp,
    remotePort: down ? (f.srcPort || f.dstPort) : f.dstPort,
    download: down ? f.bytes : 0,
    upload: down ? 0 : f.bytes,
  };
}

function classifySite(f: NetflowRecord, remoteIp: string, remotePort: number): { category: SiteCategory; basis: string } {
  if (remoteIp === "0.0.0.0")
    return { category: "Lainnya", basis: "sisa lawan di luar Top 10 per pelanggan (IP tidak dirinci)" };
  const app = (f.app || "").toLowerCase();
  const byApp: [string[], SiteCategory][] = [
    [["youtube", "googlevideo"], "YouTube"], [["tiktok", "musical.ly", "bytedance"], "TikTok"],
    [["instagram"], "Instagram"], [["whatsapp"], "WhatsApp"], [["telegram"], "Telegram"],
    [["threads"], "Threads"], [["snapchat"], "Snapchat"], [["discord"], "Discord"],
    [["facebook", "fbcdn", "meta"], "Facebook"], [["twitter"], "X"],
    [["porn", "adult", "xvideos", "pornhub", "xnxx", "xxx"], "Situs 18+"],
    [["netflix", "twitch", "spotify", "disney", "hbo", "viu", "iflix", "stream"], "Streaming"],
    [["steam", "game", "gaming", "roblox", "minecraft", "valorant", "mobile legends", "free fire", "pubg"], "Gaming"],
  ];
  for (const [keys, category] of byApp)
    if (keys.some((k) => app.includes(k))) return { category, basis: `nama aplikasi flow: ${f.app}` };
  if (app === "x" || app.startsWith("x ")) return { category: "X", basis: `nama aplikasi flow: ${f.app}` };
  for (const { category, prefixes } of SITE_PREFIXES)
    if (prefixes.some((p) => remoteIp.startsWith(p)))
      return { category, basis: `prefix IP tujuan dikenal: ${remoteIp}` };
  if (GAMING_PORTS.has(remotePort) || (remotePort >= 27015 && remotePort <= 27050))
    return { category: "Gaming", basis: `port gaming: ${remotePort}` };
  if (remotePort === 5222) return { category: "WhatsApp", basis: "port XMPP/WhatsApp 5222" };
  if (remotePort === 3478) return { category: "WhatsApp", basis: "port STUN 3478 (panggilan WhatsApp/WebRTC, perkiraan)" };
  return { category: "Lainnya", basis: `IP tujuan ${remoteIp}:${remotePort} belum dikenal` };
}

const SENSITIVE_PORTS: Record<number, string> = {
  21: "FTP", 22: "SSH", 23: "Telnet", 25: "SMTP", 53: "DNS", 111: "RPC", 123: "NTP",
  135: "RPC Windows", 139: "NetBIOS", 161: "SNMP", 445: "SMB", 1900: "SSDP/UPnP",
  3306: "MySQL", 3389: "RDP", 5432: "PostgreSQL", 5900: "VNC", 6379: "Redis",
  9200: "Elasticsearch", 11211: "Memcached", 27017: "MongoDB",
};

interface GenericDetail { title: string; rows: [string, string][] }

function SectionCard({ title, desc, icon: Icon, className = "", children }: { title: string; desc?: string; icon?: typeof Activity; className?: string; children: React.ReactNode }) {
  return (
    <Card className={`flex h-full flex-1 flex-col gap-0 rounded-lg py-1.5 ${className.includes("min-h-") ? "" : "min-h-0 "}${className}`}>
      <CardHeader className="flex shrink-0 flex-row items-baseline gap-2 px-2.5 pb-1">
        <h3 className="flex min-w-0 shrink items-center gap-1.5 truncate text-xs font-semibold leading-tight text-foreground" title={title}>
          {Icon && <Icon className="size-3.5 shrink-0 text-primary" aria-hidden="true" />}
          <span className="truncate">{title}</span>
        </h3>
        {desc && <p className="min-w-0 flex-1 truncate text-[11px] leading-tight text-muted-foreground" title={desc}>{desc}</p>}
      </CardHeader>
      <CardContent className="min-h-0 flex-1 overflow-hidden px-2.5">{children}</CardContent>
    </Card>
  );
}

// Kolom sekunder disembunyikan di HP supaya tabel muat tanpa geser kanan;
// rincian lengkap tetap ada di pop-up klik baris.
const HP_HIDDEN_COLS = new Set([
  "Sesi", "Flow", "Paket", "Terakhir", "Terakhir Terlihat", "PPPoE · IP Klien",
  "ID Router", "Aplikasi Contoh", "Aplikasi Dominan",
  "Dasar Perkiraan Terbesar", "Flow · Protokol · Situs",
]);
// Lebar kolom HP: nama/IP dapat porsi terbesar, angka cukup untuk satu
// baris (tidak wrap di tengah). Di web kolom nama menyempit, sisanya bebas.
const HP_COL_W: Record<string, string> = {
  Pelanggan: "w-[27%] sm:w-[20%]", Kategori: "w-[34%] sm:w-[16%]",
  Protokol: "w-[28%] sm:w-[14%]", Router: "w-[34%] sm:w-[18%]",
  "IP Tujuan": "w-[36%] sm:w-[20%]", Alasan: "w-[30%] sm:w-[26%]",
  Temuan: "w-[32%] sm:w-[30%]", "Situs/Aplikasi": "w-[22%] sm:w-[24%]",
  "Flow · Protokol · Situs": "sm:w-[34%]",
  "PPPoE · IP Klien": "sm:w-[18%]", "ID Router": "sm:w-[16%]",
  "Dasar Perkiraan Terbesar": "sm:w-[30%]",
  "Aplikasi Contoh": "sm:w-[30%]", "Aplikasi Dominan": "sm:w-[26%]",
  Sesi: "sm:w-[5%]", Paket: "sm:w-[7%]",
  Terakhir: "sm:w-[10%]", "Terakhir Terlihat": "sm:w-[10%]",
  Download: "w-[16%] sm:w-[9%]", Upload: "w-[16%] sm:w-[9%]",
  Total: "w-[17%] sm:w-[9%]", Volume: "w-[18%] sm:w-[11%]",
  Throughput: "w-[20%] sm:w-[13%]",
};
// Judul pendek khusus HP supaya kepala kolom angka muat satu baris.
const HP_HEAD_SHORT: Record<string, string> = {
  Download: "Unduh", Upload: "Unggah", Throughput: "Laju",
  "Situs/Aplikasi": "Situs",
};
function SimpleTable({ head, rows, onRow, empty }: {
  head: string[]; rows: React.ReactNode[][]; onRow?: (i: number) => void; empty: string;
}) {
  if (rows.length === 0) return <p className="py-4 text-center text-xs text-muted-foreground">{empty}</p>;
  const colCls = (h: string) => (HP_HIDDEN_COLS.has(h) ? "max-sm:hidden " : "");
  const toneCls = (h: string) =>
    h === "Download" ? "text-success" : h === "Upload" ? "text-primary" : "";
  return (
    <div className="h-full min-h-0 max-w-full overflow-y-auto overflow-x-hidden overscroll-contain" tabIndex={0} role="region" aria-label="Tabel data NetFlow">
      <table className="w-full max-w-full table-fixed text-left text-sm">
        <thead className="text-[10px] uppercase tracking-wide text-muted-foreground sm:text-[11px]">
          <tr>{head.map((h, i) => (
            <th key={i} className={`${colCls(h)}${HP_COL_W[h] ?? ""} sticky top-0 z-10 border-b bg-card py-1 pr-1.5 font-medium leading-tight last:pr-0 sm:pr-2.5 ${i >= 2 ? `whitespace-nowrap text-right ${toneCls(h)}` : "truncate"}`}>
              {HP_HEAD_SHORT[h] ? (<><span className="sm:hidden">{HP_HEAD_SHORT[h]}</span><span className="max-sm:hidden">{h}</span></>) : h}
            </th>
          ))}</tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((r, i) => (
            <tr key={i} onClick={onRow ? () => onRow(i) : undefined}
              className={`align-top transition-colors hover:bg-muted/40 ${onRow ? "cursor-pointer" : ""}`}
              title={onRow ? "Klik untuk rincian" : undefined}>
              {r.map((c, j) => <td key={j} className={`${colCls(head[j] ?? "")}min-w-0 py-1 pr-1.5 last:pr-0 sm:pr-2.5 ${j >= 2 ? `whitespace-nowrap text-right text-[11px] leading-tight tabular-nums sm:text-[13px] ${toneCls(head[j] ?? "")}` : "break-words text-[13px] leading-tight"}`}>{c}</td>)}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

interface GoSiteCategory { category: string; basis: string; download: number; upload: number; bytes: number; sessions: number; packets: number; customers: number; peers: number; lastSeen: number }
interface GoCustomerSite { customerId?: string; customerName: string; pppoe: string; clientIp: string; category: string; domain: string; peerIp: string; peerPort: number; app: string; basis: string; download: number; upload: number; bytes: number; sessions: number; flows?: number; packets: number; lastSeen: number; customers?: number }
interface GoSitesData { range: string; totalBytes: number; download: number; upload: number; totalSessions: number; totalFlows?: number; from?: number; generatedAt?: number; customers: number; groupedRows: number; customerId?: string; liveBucketAt?: number; categories: GoSiteCategory[]; customerSites: GoCustomerSite[]; liveSites?: GoCustomerSite[]; lainnya: GoCustomerSite[] }

// Label satu baris peer situs: domain PTR asli bila ada, selain itu
// IP:port lawan (belum terpetakan untuk Lainnya), sisa lama jujur.
function sitePeerLabel(c: GoCustomerSite): string {
  if (c.peerIp === "0.0.0.0") return "Sisa lawan lama di luar Top 10 (IP tidak dirinci)";
  if (c.domain) return c.basis?.startsWith("domain PTR") ? `PTR ${c.domain} · ${c.peerIp}:${c.peerPort}` : `${c.domain} · ${c.peerIp}:${c.peerPort}`;
  if (c.category === "Lainnya") return `Belum terbaca · ${c.peerIp}:${c.peerPort} · ${c.app}`;
  if (c.category === "CDN Cache") return `CDN belum terbaca · ${c.peerIp}:${c.peerPort}`;
  return `${c.peerIp}:${c.peerPort}`;
}

// Placeholder muat NetFlow: ukuran mengikuti card asli (KPI 4, grafik,
// tabel) supaya layout tidak melompat saat data masuk. Memakai kelas
// .skeleton-glossy existing (token --muted, reduced-motion aman).
function NetflowTableSkeleton({ rows = 6 }: { rows?: number }) {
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

function NetflowSkeleton() {
  return (
    <div
      data-testid="netflow-skeleton"
      role="status"
      aria-busy="true"
      aria-label="Memuat aliran NetFlow"
      className="flex min-h-0 min-w-0 max-w-full flex-1 flex-col gap-1.5 overflow-hidden"
    >
      <span className="sr-only">Memuat aliran NetFlow…</span>
      {/* Baris KPI: sama seperti grid KPI Ringkasan */}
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
      {/* Card grafik: tinggi sama area TrafficChart (h-28 / sm:h-32) */}
      <Card className="shrink-0 gap-0 rounded-lg py-1.5" aria-hidden="true">
        <CardHeader className="flex flex-row items-center justify-between gap-2 px-2.5 pb-1">
          <span className="skeleton-glossy block h-3.5 w-32 max-w-[45%] rounded" />
          <span className="skeleton-glossy block h-3.5 w-44 max-w-[50%] rounded" />
        </CardHeader>
        <CardContent className="px-2.5">
          <span className="skeleton-glossy block h-28 rounded-md sm:h-32" />
        </CardContent>
      </Card>
      {/* Card tabel: mengisi sisa tinggi, baris tidak keluar card */}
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

export function NetflowBoard() {
  const isDemoMode = useSession(selectPreviewEnabled);
  const storeRouters = useDashboardStore((state) => state.routers);
  const storeCustomers = useDashboardStore((state) => state.customers);
  const [selectedCaptureCustomer, setSelectedCaptureCustomer] = useState<{
    id: string;
    name: string;
    pppoeUsername: string;
  } | null>(null);
  const routersList = storeRouters;

  const [filter, setFilter] = useState<FlowFilter>(defaultFlowFilter);
  const [selectedCustomer, setSelectedCustomer] = useState<{ name: string; sub?: string; id?: string } | null>(null);
  // Anti-blank: hasil kosong sesaat (polling gagal/bucket belum masuk)
  // tidak mengosongkan layar; data terakhir dipertahankan + indikator basi.
  const lastRowsRef = useRef<NetflowRecord[]>([]);
  const [staleEmpty, setStaleEmpty] = useState(false);
  // Rentang terakhir yang datanya benar-benar sudah masuk. Awal = rentang
  // bawaan supaya muat awal tetap diatur !view (KPI Go tampil duluan);
  // ganti rentang membuat loadedRange != filter.range -> skeleton sampai
  // loadFn rentang baru sukses. Polling rentang sama tidak memicunya.
  const [loadedRange, setLoadedRange] = useState<FlowRange>(defaultFlowFilter.range);
  const filterRangeRef = useRef(filter.range);
  useEffect(() => { filterRangeRef.current = filter.range; }, [filter.range]);
  const loadFn = useCallback(
    async (now: number) => {
      const range = filter.range;
      const rows = await loadNetflow(now, isDemoMode, range, selectedCustomer?.id);
      // Hasil rentang lama yang selesai belakangan tidak boleh menandai
      // rentang terkini sebagai termuat (atau membalikkan loadedRange).
      if (filterRangeRef.current === range) setLoadedRange(range);
      if (rows.length > 0) {
        lastRowsRef.current = rows;
        setStaleEmpty(false);
        return rows;
      }
      if (lastRowsRef.current.length > 0) {
        setStaleEmpty(true);
        return lastRowsRef.current;
      }
      return rows;
    },
    [isDemoMode, filter.range, selectedCustomer?.id],
  );
  // Sesi agregat berat: 30 detik. KPI/grafik sekarang tetap 4 detik
  // lewat data Go di bawah, jadi angka tidak beku.
  const { state, failed, retry } = usePolled(loadFn, 30_000);
  const [sortValue, setSortValue] = useState(sortOptions[0].value);
  const [selected, setSelected] = useState<NetflowRecord | null>(null);
  const [infoTab, setInfoTab] = useState<(typeof NETFLOW_TABS)[number] | null>(null);
  const [detail, setDetail] = useState<GenericDetail | null>(null);
  const detailReqRef = useRef(0);
  const [activeTab, setActiveTab] = useState<NetflowTab>("ringkasan");
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [headerSearch, setHeaderSearch] = useState("");
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [goSummary, setGoSummary] = useState<GoSummaryData | null>(null);
  const [goTopTalkers, setGoTopTalkers] = useState<GoTopTalkerRecord[] | null>(
    null,
  );
  const [goCustomerUsage, setGoCustomerUsage] = useState<
    GoCustomerUsageRecord[] | null
  >(null);
  const [goExporters, setGoExporters] = useState<GoExporterStatus[] | null>(
    null,
  );
  const [goHealth, setGoHealth] = useState<ReceiverHealth | null>(null);
  const [goSites, setGoSites] = useState<GoSitesData | null>(null);
  const [goStale, setGoStale] = useState(false);
  const searchParams = useSearchParams();
  const linkedAlertId = searchParams.get("alertId");
  const linkedFrom = searchParams.get("from");

  useEffect(() => {
    const rId = searchParams.get("routerId");
    if (rId) setFilter((cur) => ({ ...cur, routerId: rId }));
  }, [searchParams]);
  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let consecutiveFailures = 0;
    // Jadwal berikutnya sesudah putaran ini selesai (bukan setInterval):
    // permintaan gantung dibatasi timeout backendGet, tidak menumpuk
    // sampai polling beku. Semua gagal beruntun: jeda 4, 8, 16, maks 30 dtk.
    const schedule = (delayMs: number) => {
      if (!cancelled) timer = setTimeout(fetchGoData, delayMs);
    };
    const fetchGoData = () => {
      const params: Record<string, string | number> = { range: filter.range };
      if (filter.routerId) params.router_id = filter.routerId;

      Promise.allSettled([
        backendGet<GoSummaryData>("/api/v1/netflow/summary", params),
        backendGet<GoTopTalkerRecord[]>("/api/v1/netflow/top-talkers", {
          ...params,
          limit: 10,
        }),
        backendGet<GoCustomerUsageRecord[]>("/api/v1/netflow/customers/usage", {
          range: "30d",
          limit: 50,
        }),
        backendGet<GoExporterStatus[]>("/api/v1/netflow/exporters"),
        backendGet<ReceiverHealth>("/api/v1/netflow/status"),
      ])
        .then(([resSum, resTalkers, resUsage, resExp, resHealth]) => {
          if (cancelled) return;
          // Anti-blank: gagal/kosong sesaat tidak menimpa data terakhir.
          let stale = false;
          if (resSum.status === "fulfilled" && resSum.value) {
            if (resSum.value.totalBytes > 0) setGoSummary(resSum.value);
            else {
              stale = true;
              setGoSummary((prev) => prev ?? resSum.value);
            }
          } else stale = true;
          const keepList = <T,>(
            res: PromiseSettledResult<T[]>,
            set: React.Dispatch<React.SetStateAction<T[] | null>>,
          ) => {
            if (res.status === "fulfilled" && Array.isArray(res.value)) {
              if (res.value.length > 0) set(res.value);
              else { stale = true; set((prev) => prev ?? res.value); }
            } else stale = true;
          };
          keepList(resTalkers, setGoTopTalkers);
          keepList(resUsage, setGoCustomerUsage);
          keepList(resExp, setGoExporters);
          if (resHealth.status === "fulfilled" && resHealth.value)
            setGoHealth(resHealth.value);
          // Banner basi hanya bila ringkasan gagal/kosong; daftar kosong
          // sesaat (top/usage/exporter) bukan alasan membekukan cap waktu.
          setGoStale(stale && !(resSum.status === "fulfilled" && resSum.value && resSum.value.totalBytes > 0));
          if (resSum.status === "fulfilled" && resSum.value) setLastUpdated(new Date());
          const anyOk = [resSum, resTalkers, resUsage, resExp, resHealth].some(
            (r) => r.status === "fulfilled",
          );
          if (anyOk) {
            consecutiveFailures = 0;
            schedule(REFRESH_MS);
          } else {
            consecutiveFailures += 1;
            schedule(
              Math.min(REFRESH_MS * 2 ** (consecutiveFailures - 1), 30_000),
            );
          }
        })
        .catch(() => {
          if (cancelled) return;
          consecutiveFailures += 1;
          setGoStale(true);
          schedule(
            Math.min(REFRESH_MS * 2 ** (consecutiveFailures - 1), 30_000),
          );
        });
    };

    // Trafik Ringkasan real-time: polling 4 detik khusus data Go.
    fetchGoData();

    return () => {
      cancelled = true;
      if (timer !== undefined) clearTimeout(timer);
    };
  }, [filter.range, filter.routerId]);
  useEffect(() => {
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const fetchSites = () => {
      const params: Record<string, string | number> = { range: filter.range };
      if (filter.routerId) params.router_id = filter.routerId;
      backendGet<GoSitesData>("/api/v1/netflow/sites", params)
        .then((res) => { if (!cancelled && res) setGoSites(res); })
        .catch(() => {})
        .finally(() => { if (!cancelled) timer = setTimeout(fetchSites, 30_000); });
    };
    fetchSites();
    return () => { cancelled = true; if (timer !== undefined) clearTimeout(timer); };
  }, [filter.range, filter.routerId]);
  const set = (patch: Partial<FlowFilter>) =>
    setFilter((current) => ({ ...current, ...patch }));

  const sort = (
    sortOptions.find((o) => o.value === sortValue) ?? sortOptions[0]
  ).sort;

  const hasActiveFilter =
    filter.routerId !== null ||
    filter.protocol !== null ||
    filter.query !== "" ||
    filter.clientIp !== "" ||
    filter.dstPort !== "" ||
    Boolean(filter.ponPort);

  const view = useMemo(() => {
    // Muat awal: KPI/grafik dari ringkasan Go tampil dulu, sesi agregat
    // menyusul; layar tidak kosong menunggu sesi selesai.
    if (!state && !goSummary) return null;
    const nowSec = state?.now ?? Math.floor(Date.now() / 1000);
    const flows = filterFlows(state?.data ?? [], filter, nowSec).filter(
      (f) => !selectedCustomer || resolvedCustomerName(f) === selectedCustomer.name,
    );
    const sorted = sortFlows(flows, sort.field, sort.direction);
    return {
      summary: summarizeNetflow(flows, filter.range),
      directional: selectedCustomer
        ? summarizeDirectionalNetflow(flows, filter.range)
        : goSummary
        ? {
            rxBytes: goSummary.rxBytes,
            txBytes: goSummary.txBytes,
            rxBps: goSummary.rxBps,
            txBps: goSummary.txBps,
            totalBytes: goSummary.totalBytes,
            totalBps: goSummary.totalBps,
            uplinkCapacityBps: goSummary.uplinkCapacityBps,
            uplinkUsagePercent: goSummary.uplinkUsagePercent,
            uplinkRemainingBps: goSummary.uplinkRemainingBps,
            busyInterface: goSummary.busyInterfaceName || goSummary.busyRouterName
              ? {
                  name: goSummary.busyInterfaceName ?? goSummary.busyRouterName ?? "Router",
                  routerName: goSummary.busyRouterName ?? "Router",
                  bps: goSummary.busyThroughputBps ?? 0,
                }
              : null,
          }
        : isDemoMode
          ? summarizeDirectionalNetflow(flows, filter.range)
          : {
              rxBytes: 0,
              txBytes: 0,
              rxBps: 0,
              txBps: 0,
              totalBytes: 0,
              totalBps: 0,
              uplinkCapacityBps: null,
              uplinkUsagePercent: null,
              uplinkRemainingBps: null,
              busyInterface: null,
            },
      top: sorted.slice(0, 30),
      allFlows: sorted,
      count: flows.length,
      trend: buildNetflowTimeSeries(flows, filter.range, nowSec),
      topTalkers:
        goTopTalkers && goTopTalkers.length > 0
          ? goTopTalkers
              .filter((t) => !selectedCustomer || (resolveCustomerForIp(t.ip)?.name?.trim() || t.customerName?.trim() || "Belum terpetakan") === selectedCustomer.name)
              .map((t) => ({
              ip: t.ip,
              customer: t.customerId
                ? {
                    id: t.customerId,
                    name: t.customerName ?? "Pelanggan",
                    pppoeUsername: t.pppoeUsername ?? "",
                    planMbps: t.planMbps ?? undefined,
                    odpName: t.odpName ?? undefined,
                  }
                : null,
              bytes: t.totalBytes,
              packets: t.packets,
              throughputBps: t.throughputBps,
              topApp: t.topProtocol,
              flowCount: t.flows,
            }))
          : isDemoMode
            ? getTopTalkers(flows, 10)
            : [],
      customerFup:
        goCustomerUsage && goCustomerUsage.length > 0
          ? goCustomerUsage
              .filter((u) => !selectedCustomer || u.customerName === selectedCustomer.name)
              .map((u) => {
              const statusVal: FupStatus =
                u.status === "exceeded" ||
                u.status === "warning" ||
                u.status === "normal"
                  ? u.status
                  : "untracked";
              return {
                customerId: u.customerId,
                customerName: u.customerName,
                pppoeUsername: u.pppoeUsername,
                planMbps: u.planMbps,
                odpName: u.odpName ?? "-",
                rxBytes: u.rxBytes,
                txBytes: u.txBytes,
                totalBytes: u.totalBytes,
                peakThroughputBps: u.peakThroughputBps,
                peakTime: u.peakTime,
                fupLimitBytes: u.fupLimitBytes,
                fupPercent: u.fupUsagePercent,
                status: statusVal,
                flowCount: u.flows,
              };
            })
          : isDemoMode
            ? buildCustomerFupUsage(flows)
            : [],
      exporters:
        goExporters && goExporters.length > 0
          ? goExporters.map((e) =>
              mapGoExporterToView(e, routersList, nowSec * 1000),
            )
          : isDemoMode
            ? getMockExporters(flows)
            : [],
    };
  }, [
    state,
    filter,
    sort,
    goSummary,
    goTopTalkers,
    goCustomerUsage,
    goExporters,
    isDemoMode,
    routersList,
    selectedCustomer,
  ]);

  // Satu cari pelanggan utama di header memfilter semua tab, termasuk Pemakaian.
  const filteredFupList = view?.customerFup ?? [];

  const extra = useMemo(() => {
    const flows = view?.allFlows ?? [];
    const enriched = flows.map((f) => {
      const sides = flowSides(f);
      const site = classifySite(f, sides.remoteIp, sides.remotePort);
      // Domain hanya bila terbaca dari data flow; selain itu jujur
      // "belum terpetakan" + IP tujuan + aplikasi/port, jangan karang domain.
      const domain = f.domain?.trim();
      const siteLabel = domain
        ? domain
        : sides.remoteIp === "0.0.0.0"
          ? "Sisa lawan di luar Top 10 per pelanggan (IP tidak dirinci)"
          : site.category !== "Lainnya"
          ? `${site.category} · ${sides.remoteIp}`
          : `Belum terpetakan · ${sides.remoteIp}:${sides.remotePort} · ${f.app}`;
      return { f, ...sides, ...site, siteLabel };
    });
    type Agg = { key: string; label: string; sub: string; bytes: number; packets: number; sessions: number; download: number; upload: number; last: number; sample: NetflowRecord };
    const aggregate = (keyOf: (e: (typeof enriched)[number]) => [string, string, string]): Agg[] => {
      const map = new Map<string, Agg>();
      for (const e of enriched) {
        const [key, label, sub] = keyOf(e);
        const cur = map.get(key) ?? { key, label, sub, bytes: 0, packets: 0, sessions: 0, download: 0, upload: 0, last: 0, sample: e.f };
        cur.bytes += e.f.bytes; cur.packets += e.f.packets; cur.sessions += 1;
        cur.download += e.download; cur.upload += e.upload;
        cur.last = Math.max(cur.last, e.f.endedAt);
        if (e.f.bytes > cur.sample.bytes) { cur.sample = e.f; cur.sub = sub; }
        map.set(key, cur);
      }
      return [...map.values()].sort((a, b) => b.bytes - a.bytes);
    };
    const flowAgg = aggregate((e) => [
      `${e.customer}|${e.f.srcIp}|${e.f.dstIp}|${e.f.dstPort}|${e.f.protocol}`,
      e.customer, `${e.customerSub} · ${e.f.srcIp} → ${e.f.dstIp}:${e.f.dstPort} · ${e.f.protocol} · ${e.siteLabel}`,
    ]);
    const customerAgg = aggregate((e) => [`${e.customer}|${e.clientIp}`, e.customer, e.customerSub]);
    const siteAgg = aggregate((e) => [e.category, e.category, e.basis]);
    // "Lainnya" dirinci per IP tujuan/app per pelanggan, bukan label saja.
    const customerSite = aggregate((e) => [
      `${e.customer}|${e.siteLabel}`, e.customer, e.siteLabel,
    ]);
    const siteDetail = aggregate((e) => [
      `${e.category}|${e.siteLabel}`, e.siteLabel, e.category,
    ]);
    const protocolAgg = aggregate((e) => [e.f.protocol, String(e.f.protocol) === "lainnya" ? "Sisa di luar Top 10 lawan" : e.f.protocol, String(e.f.protocol) === "lainnya" ? "gabungan lawan kecil per pelanggan, bukan protokol" : e.f.app]);
    const ponAgg = aggregate((e) => [e.f.ponPort || "", e.f.ponPort || "Belum ada data PON", "jalur PON"]);
    const hourAgg = aggregate((e) => {
      const h = (new Date(e.f.endedAt * 1000).getUTCHours() + 7) % 24; // WIB
      const label = `${String(h).padStart(2, "0")}.00–${String((h + 1) % 24).padStart(2, "0")}.00`;
      return [label, label, "jam sibuk"];
    });
    const routerAgg = aggregate((e) => [e.f.routerId || e.f.routerName, e.f.routerName, e.f.routerId]);
    const anomalies = enriched.flatMap((e) => {
      const a = evaluateFlowAnomaly(e.f);
      const reasons: string[] = [];
      if (a.isAnomaly && a.reason) reasons.push(a.reason);
      if (e.f.bytes >= 100 * 1024 * 1024 && !a.isAnomaly) reasons.push("Volume besar (≥ 100 MB)");
      if (e.f.packets / (e.f.durationSec > 0 ? e.f.durationSec : 300) >= 5000) reasons.push("Laju paket sangat tinggi (≥ 5.000 paket/detik, indikasi flood/DDoS)");
      if (e.f.protocol === "ICMP" && e.f.bytes >= 10 * 1024 * 1024) reasons.push("ICMP volume besar (indikasi ICMP flood)");
      return reasons.map((reason) => ({ ...e, reason, severity: a.severity }));
    }).sort((x, y) => y.f.bytes - x.f.bytes);
    // Indikasi DDoS: tujuan publik yang menerima porsi paket dominan.
    const byDst = aggregate((e) => [e.f.dstIp, e.f.dstIp, e.category]);
    const totalPackets = flows.reduce((n, f) => n + f.packets, 0);
    const ddosSuspects = byDst.filter((d) => totalPackets > 0 && d.packets / totalPackets >= 0.5 && d.sessions >= 20);
    const audit = enriched.flatMap((e) => {
      const findings: (typeof e & { reason: string; severity: string; advice: string })[] = [];
      const port = SENSITIVE_PORTS[e.remotePort] ? e.remotePort : SENSITIVE_PORTS[e.f.dstPort] ? e.f.dstPort : 0;
      if (port) findings.push({ ...e, reason: `Port sensitif ${port} (${SENSITIVE_PORTS[port]})`, severity: [23, 445, 3389, 6379, 27017].includes(port) ? "Tinggi" : "Sedang", advice: "Pastikan layanan memang perlu, batasi sumber, dan periksa login gagal." });
      if (e.f.bytes >= 500 * 1024 * 1024) findings.push({ ...e, reason: "Volume aliran sangat besar (> 500 MB)", severity: "Sedang", advice: "Periksa apakah unduhan/unggahan sah atau eksfiltrasi data." });
      if (e.category === "Situs 18+") findings.push({ ...e, reason: "Kategori Situs 18+ (perkiraan dari IP/nama aplikasi)", severity: "Info", advice: "Terapkan kebijakan pemblokiran DNS/filter bila sesuai aturan layanan." });
      return findings;
    }).sort((x, y) => y.f.bytes - x.f.bytes);
    // Hanya pakai hasil backend bila rentangnya sama dengan pilihan UI;
    // hasil rentang lama tidak boleh tampil seolah rentang baru.
    const sitesFresh = goSites && goSites.range === filter.range ? goSites : null;
    // Filter pelanggan header berlaku juga di tab Situs: saring baris
    // backend PENUH per customerId (nama hanya cadangan), lalu kategori
    // dihitung ulang dari baris penuh itu, bukan dari sesi terpotong.
    const siteRows = sitesFresh
      ? sitesFresh.customerSites.filter((c) =>
          !selectedCustomer ||
          (selectedCustomer.id ? c.customerId === selectedCustomer.id : c.customerName === selectedCustomer.name))
      : null;
    const siteLabelOf = sitePeerLabel;
    const backendCustomerSite = siteRows
      ? siteRows.map((c) => ({
          key: `${c.customerId || c.customerName}|${c.category}|${c.peerIp}:${c.peerPort}`,
          customerId: c.customerId,
          label: c.customerName,
          sub: `${c.category} · ${siteLabelOf(c)}`,
          bytes: c.bytes, packets: c.packets, sessions: c.sessions,
          download: c.download, upload: c.upload, last: c.lastSeen,
          sample: enriched[0]?.f,
        }))
      : null;
    const backendSiteAgg = sitesFresh && !selectedCustomer
      ? sitesFresh.categories.map((c) => ({
          key: c.category, label: c.category,
          sub: `${c.basis} · ${c.customers} pelanggan · ${c.peers} IP lawan`,
          bytes: c.bytes, packets: c.packets, sessions: c.sessions,
          download: c.download, upload: c.upload, last: c.lastSeen,
          sample: enriched[0]?.f,
        }))
      : siteRows
        ? (() => {
            const map = new Map<string, { key: string; label: string; sub: string; bytes: number; packets: number; sessions: number; download: number; upload: number; last: number; sample: NetflowRecord; peers: Set<string> }>();
            for (const c of siteRows) {
              const cur = map.get(c.category) ?? { key: c.category, label: c.category, sub: c.basis, bytes: 0, packets: 0, sessions: 0, download: 0, upload: 0, last: 0, sample: enriched[0]?.f, peers: new Set<string>() };
              cur.bytes += c.bytes; cur.packets += c.packets; cur.sessions += c.sessions;
              cur.download += c.download; cur.upload += c.upload;
              cur.last = Math.max(cur.last, c.lastSeen); cur.peers.add(c.peerIp);
              map.set(c.category, cur);
            }
            return [...map.values()].sort((a, b) => b.bytes - a.bytes).map((a) => ({
              ...a, sub: `${a.sub} · 1 pelanggan · ${a.peers.size} IP lawan`,
            }));
          })()
        : null;
    // Rincian pop-up kategori juga dari baris backend penuh.
    const backendSiteDetail = siteRows
      ? (() => {
          const map = new Map<string, { key: string; label: string; sub: string; bytes: number; packets: number; sessions: number; download: number; upload: number; last: number; sample: NetflowRecord }>();
          for (const c of siteRows) {
            const label = siteLabelOf(c);
            const key = `${c.category}|${label}`;
            const cur = map.get(key) ?? { key, label, sub: c.category, bytes: 0, packets: 0, sessions: 0, download: 0, upload: 0, last: 0, sample: enriched[0]?.f };
            cur.bytes += c.bytes; cur.packets += c.packets; cur.sessions += c.sessions;
            cur.download += c.download; cur.upload += c.upload;
            cur.last = Math.max(cur.last, c.lastSeen);
            map.set(key, cur);
          }
          return [...map.values()].sort((a, b) => b.bytes - a.bytes);
        })()
      : null;
    return { enriched, flowAgg, customerAgg,
      // Cadangan sesi terpotong diberi label jujur, bukan seolah penuh.
      siteAgg: backendSiteAgg ?? siteAgg.map((a) => ({ ...a, sub: `${a.sub} · cadangan sesi terpotong` })),
      customerSite: backendCustomerSite ?? customerSite,
      siteDetail: backendSiteDetail ?? siteDetail,
      protocolAgg, routerAgg, ponAgg, hourAgg, anomalies, ddosSuspects, totalPackets, audit };
  }, [view, goSites, filter.range, selectedCustomer]);

  const trafficWindow = useMemo(() => {
    const now = Math.floor(Date.now() / 1000);
    // Seri bucket backend (termasuk bucket berjalan) = grafik garis
    // rentang penuh; titik live 4 detik ditambah di ujung.
    if (goSummary?.series?.length && !selectedCustomer) {
      const rangeSec0 = { "1h": 3600, "6h": 21600, "12h": 43200, "24h": 86400, "3d": 259200, "7d": 604800 }[filter.range];
      const pts = goSummary.series.filter((pt) => pt.at >= now - rangeSec0);
      const times = pts.map((pt) => pt.at);
      const rx = pts.map((pt) => pt.rxBps / 1e6);
      const tx = pts.map((pt) => pt.txBps / 1e6);
      times.push(now);
      rx.push((goSummary.currentRxBps ?? goSummary.rxBps) / 1e6);
      tx.push((goSummary.currentTxBps ?? goSummary.txBps) / 1e6);
      return { series: { times, rx, tx }, from: now - rangeSec0, to: now };
    }
    const rangeSec = { "1h": 3600, "6h": 21600, "12h": 43200, "24h": 86400, "3d": 259200, "7d": 604800 }[filter.range];
    const step = Math.max(60, Math.floor(rangeSec / 72));
    const from = now - rangeSec;
    const buckets = new Map<number, { rx: number; tx: number }>();
    for (const e of extra.enriched) {
      const t = Math.floor(e.f.endedAt / step) * step;
      const b = buckets.get(t) ?? { rx: 0, tx: 0 };
      b.rx += e.download; b.tx += e.upload;
      buckets.set(t, b);
    }
    const times: number[] = [], rx: number[] = [], tx: number[] = [];
    for (let t = Math.floor(from / step) * step; t <= now; t += step) {
      const b = buckets.get(t);
      times.push(t);
      rx.push(b ? (b.rx * 8) / step / 1e6 : 0);
      tx.push(b ? (b.tx * 8) / step / 1e6 : 0);
    }
    // Titik live terbaru (update 4 detik) supaya grafik bergerak/geser.
    if (goSummary && !selectedCustomer) {
      times.push(now);
      rx.push((goSummary.currentRxBps ?? goSummary.rxBps) / 1e6);
      tx.push((goSummary.currentTxBps ?? goSummary.txBps) / 1e6);
    }
    return { series: { times, rx, tx }, from, to: now };
  }, [extra.enriched, filter.range, state?.now, goSummary, selectedCustomer, lastUpdated]);

  const openAgg = (title: string, a: { label: string; sub: string; bytes: number; packets: number; sessions: number; download: number; upload: number; last: number }) =>
    setDetail({ title, rows: [
      ["Nama", a.label], ["Rincian", a.sub], ["Sesi/flow", formatInteger(a.sessions)],
      ["Download", formatDataVolume(a.download)], ["Upload", formatDataVolume(a.upload)],
      ["Total", formatDataVolume(a.bytes)], ["Paket", formatPacketCount(a.packets)],
      ["Terakhir terlihat", a.last ? formatAlertTime(a.last, state?.now ?? a.last) : "-"],
    ] });

  // Pop-up pelanggan: SEMUA situs pelanggan itu dari backend
  // (agregasi SQL penuh per pelanggan, tersimpan di PostgreSQL),
  // dua bagian: (1) sedang dibuka saat scan terakhir (bucket
  // 5 menit terakhir), (2) riwayat rentang terpilih (1/6/24 jam)
  // semua kategori/domain + jam terakhir terlihat. Bukan top saja.
  const openCustomerSites = (name: string, sub?: string, customerId?: string) => {
    const found = (storeCustomers || []).find(
      (c) => c.name === name || (sub !== undefined && c.pppoeUsername !== "" && sub.includes(c.pppoeUsername)),
    );
    const id = customerId || (selectedCustomer?.name === name ? selectedCustomer.id : undefined) || found?.id;
    const rangeLabel = { "1h": "1 jam", "6h": "6 jam", "12h": "12 jam", "24h": "24 jam", "3d": "3 hari", "7d": "7 hari" }[filter.range];
    const req = ++detailReqRef.current;
    setDetail({
      title: `Situs Dibuka — ${name}`,
      rows: [
        ["Pelanggan", name],
        ...(sub ? [["PPPoE / IP", sub] as [string, string]] : []),
        ["Memuat", `Mengambil semua situs pelanggan dari database (live + riwayat ${rangeLabel})…`],
      ],
    });
    const params: Record<string, string | number> = { range: filter.range };
    if (filter.routerId) params.router_id = filter.routerId;
    if (id) params.customer_id = id;
    else params.customer_name = name;
    const siteRow = (c: GoCustomerSite): [string, string] => [
      `${c.category} · ${sitePeerLabel(c)}`,
      `Download ${formatDataVolume(c.download)} · Upload ${formatDataVolume(c.upload)} · Total ${formatDataVolume(c.bytes)} · ${c.flows ?? c.sessions} flow · terakhir ${formatAlertTime(c.lastSeen, state?.now ?? c.lastSeen)}`,
    ];
    backendGet<GoSitesData>("/api/v1/netflow/sites", params)
      .then((res) => {
        if (detailReqRef.current !== req || !res) return;
        const live = res.liveSites ?? [];
        const history = res.customerSites ?? [];
        setDetail({
          title: `Situs Dibuka — ${name}`,
          rows: [
            ["Pelanggan", name],
            ...(sub ? [["PPPoE / IP", sub] as [string, string]] : []),
            [
              "① Sedang dibuka saat scan terakhir",
              res.liveBucketAt
                ? `Bucket terakhir ${formatAlertTime(res.liveBucketAt, state?.now ?? res.liveBucketAt)} · ${live.length} situs`
                : "Belum ada bucket live pada rentang ini",
            ],
            ...(live.length ? live.map(siteRow) : [["Situs live", "Tidak ada situs pada bucket terakhir"] as [string, string]]),
            [
              `② Riwayat ${rangeLabel} terakhir`,
              `${history.length} situs · semua kategori · total ${formatDataVolume(res.totalBytes)} (Download ${formatDataVolume(res.download)} · Upload ${formatDataVolume(res.upload)})`,
            ],
            ...(history.length ? history.map(siteRow) : [["Situs", "Belum ada situs pada rentang ini"] as [string, string]]),
          ],
        });
      })
      .catch(() => {
        if (detailReqRef.current !== req) return;
        // Cadangan jujur: baris yang sudah termuat saja, diberi label.
        const sites = extra.customerSite.filter((a) => a.label === name);
        setDetail({
          title: `Situs Dibuka — ${name}`,
          rows: [
            ["Pelanggan", name],
            ...(sub ? [["PPPoE / IP", sub] as [string, string]] : []),
            ["Catatan", "Backend per pelanggan gagal dimuat; berikut cadangan dari data yang sudah termuat (belum tentu semua situs)."],
            ...(sites.length
              ? sites.map((a) => [
                  a.sub,
                  `Download ${formatDataVolume(a.download)} · Upload ${formatDataVolume(a.upload)} · Total ${formatDataVolume(a.bytes)} · ${a.sessions} flow · terakhir ${formatAlertTime(a.last, state?.now ?? a.last)}`,
                ] as [string, string])
              : [["Situs", "Belum ada sesi pada rentang/saringan ini"] as [string, string]]),
          ],
        });
      });
  };
  const openCategorySites = (category: string) => {
    // Lainnya: rincian semua IP lawan + domain PTR asli dari backend.
    if (category === "Lainnya" && goSites && goSites.lainnya.length > 0) {
      setDetail({
        title: `Rincian Lainnya — ${goSites.lainnya.length} IP lawan`,
        rows: goSites.lainnya.map((a) => [
          `${a.domain || "domain belum terbaca"} · ${a.peerIp}:${a.peerPort} · ${a.app}`,
          `${a.customerName} + ${Math.max(0, (a.customers ?? 1) - 1)} pelanggan lain · Download ${formatDataVolume(a.download)} · Upload ${formatDataVolume(a.upload)} · Total ${formatDataVolume(a.bytes)} · terakhir ${formatAlertTime(a.lastSeen, state?.now ?? a.lastSeen)}`,
        ] as [string, string]),
      });
      return;
    }
    const sites = extra.siteDetail.filter((a) => a.sub === category);
    setDetail({
      title: `Rincian Kategori ${category}`,
      rows: sites.length
        ? sites.map((a) => [
            a.label,
            `Download ${formatDataVolume(a.download)} · Upload ${formatDataVolume(a.upload)} · Total ${formatDataVolume(a.bytes)} · ${a.sessions} sesi · terakhir ${formatAlertTime(a.last, state?.now ?? a.last)}`,
          ] as [string, string])
        : [["Situs", "Belum ada sesi pada rentang/saringan ini"]],
    });
  };

  // Pilih pelanggan dari header/Top Pelanggan: semua tab terfilter dan
  // pilihan Torch ikut sinkron ke pelanggan yang sama.
  const selectCustomer = (name: string, sub?: string) => {
    const found = (storeCustomers || []).find(
      (c) => c.name === name || (sub !== undefined && c.pppoeUsername !== "" && sub.includes(c.pppoeUsername)),
    );
    setSelectedCustomer({ name, sub, id: found?.id });
    if (found) setSelectedCaptureCustomer({ id: found.id, name: found.name, pppoeUsername: found.pppoeUsername });
  };
  const clearCustomer = () => {
    setSelectedCustomer(null);
    setSelectedCaptureCustomer(null);
  };

  const downloadSessionCsv = () => {
    if (!view) return;
    const csv = exportFlowsToCsv(view.allFlows);
    const blob = new Blob([csv], { type: "text/csv;charset=utf-8;" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `netflow-sesi-${filter.range}-${Date.now()}.csv`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
  };

  const downloadFupCsv = () => {
    if (!view) return;
    const csv = exportFupToCsv(view.customerFup);
    const blob = new Blob([csv], { type: "text/csv;charset=utf-8;" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `rekap-fup-pelanggan-${Date.now()}.csv`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
  };

  // Tab Situs: data backend rentang lama/belum masuk -> skeleton baris,
  // bukan tabel kosong atau angka rentang sebelumnya.
  const sitesStale = !goSites || goSites.range !== filter.range;
  const showSkeleton = !view || loadedRange !== filter.range;
  const curRxBps = selectedCustomer ? view?.directional.rxBps ?? 0 : goSummary?.currentRxBps ?? view?.directional.rxBps ?? 0;
  const curTxBps = selectedCustomer ? view?.directional.txBps ?? 0 : goSummary?.currentTxBps ?? view?.directional.txBps ?? 0;

  return (
    <div className="flex min-h-0 w-full min-w-0 max-w-full flex-1 flex-col gap-1.5 overflow-x-clip overflow-y-hidden">
      {/* Top Banner Notice & Receiver Status */}
      <div className="flex min-w-0 max-w-full shrink-0 flex-wrap items-center gap-x-2 gap-y-0.5">
        {isDemoMode && (
          <Badge
            variant="outline"
            className="h-auto w-fit max-w-full gap-1.5 truncate py-0.5 text-[11px] font-normal leading-tight border-warning/50 bg-warning/10 text-warning"
            data-testid="netflow-mock-badge"
          >
            Data Tiruan NetFlow (Fase 2) · Wajib beralih ke Kolektor UDP 2055
            nyata di Fase 5
          </Badge>
        )}
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] leading-tight text-muted-foreground">
          <span
            className={`inline-flex size-2 rounded-full ${
              goHealth?.active ? "bg-success" : "bg-warning"
            }`}
          />
          <span className="min-w-0 break-words">
            {goHealth?.active
              ? `Penerima UDP 2055 Aktif (v5, v9, IPFIX) · ${formatInteger(goHealth.totalPackets)} Paket`
              : "Penerima UDP 2055 Belum Terhubung / Mode Demo"}
          </span>
          {view && view.directional.txBytes > 0 && view.directional.rxBytes < view.directional.txBytes * 0.05 && (
            <Badge variant="outline" className="max-w-full truncate border-warning/50 bg-warning/10 text-warning text-[11px] leading-tight">
              Download NetFlow jauh di bawah upload: titik export/NAT MikroTik belum menangkap arah download, angka download belum klop counter interface
            </Badge>
          )}
          <span className="text-[11px] max-xl:hidden" title="Download = trafik ke pelanggan, Upload = dari pelanggan. Tab selain KPI Ringkasan dihitung dari baris bucket agregat 5 menit yang dimuat; KPI Ringkasan dari agregasi penuh backend. Volume NetFlow hanya flow pelanggan terpetakan, jadi tidak sama persis dengan counter interface uplink.">
            Download = ke pelanggan · Upload = dari pelanggan · {state ? `${formatInteger(state.data.length)} baris agregat rentang ${ranges.find((r) => r.value === filter.range)?.label}${state.data.length >= 2000 ? " (2.000 terbesar)" : ""}` : "memuat baris…"}
          </span>
        </div>
      </div>

      {/* PRD §3.4 Fase 4: Banner Bukti Trafik Alert dengan Tautan Dua Arah */}
      {linkedAlertId && (
        <Card className="shrink-0 border-primary/40 bg-primary/5 p-2 shadow-2xs">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex items-center gap-2">
              <span className="font-semibold text-foreground">
                Bukti Trafik Jam Kejadian (Alert #{linkedAlertId.slice(0, 8)})
              </span>
              {linkedFrom && (
                <span className="text-muted-foreground">
                  · Sekitar{" "}
                  {new Date(Number(linkedFrom) * 1000).toLocaleTimeString("id-ID", { timeZone: "Asia/Jakarta" })}
                </span>
              )}
            </div>
            <Button
              asChild
              variant="outline"
              size="sm"
              className="h-7 gap-1 text-xs font-medium"
            >
              <Link href="/app/alert">
                <span>Kembali ke Alert</span>
                <span aria-hidden="true">&rarr;</span>
              </Link>
            </Button>
          </div>
        </Card>
      )}

      {(failed || staleEmpty || goStale) && state && state.data.length > 0 && (
        <Card className="shrink-0 border-warning/50 bg-warning/10 p-2">
          <div
            className="flex min-w-0 flex-wrap items-center justify-between gap-2 text-xs text-warning sm:text-sm"
            role="status"
          >
            <span className="min-w-0 break-words">
              Pembaruan terakhir belum masuk; data terakhir dipertahankan
              {lastUpdated ? ` (update ${lastUpdated.toLocaleTimeString("id-ID", { timeZone: "Asia/Jakarta" })})` : ""}.
            </span>
            <button
              type="button"
              className="inline-flex shrink-0 items-center gap-1 font-medium underline"
              onClick={retry}
            >
              <RefreshCw className="size-3.5" />
              Coba lagi
            </button>
          </div>
        </Card>
      )}

      {/* Streamlined Modern Filter Bar */}
      <Card className="relative min-w-0 max-w-full shrink-0 gap-0 p-1.5 shadow-2xs">
        <form
          className="flex flex-col gap-1.5"
          onSubmit={(e) => e.preventDefault()}
          aria-label="Saring flow"
        >
          <div className="grid grid-cols-2 items-center gap-1.5 sm:flex sm:flex-wrap">
            {/* Satu cari pelanggan utama: memfilter semua tab */}
            <div className="col-span-2 flex min-w-0 items-center gap-1.5 sm:col-auto sm:flex-1">
            <div className="relative min-w-0 flex-1 sm:max-w-64">
              <Search className="absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
              <input
                type="text"
                className="h-8 w-full rounded-md border bg-background pl-8.5 pr-2.5 text-xs sm:text-[13px] focus-visible:outline-2 focus-visible:outline-ring"
                placeholder="Cari pelanggan / PPPoE…"
                aria-label="Cari nama pelanggan"
                value={headerSearch}
                onChange={(e) => setHeaderSearch(e.target.value)}
              />
              {headerSearch.trim() && (
                <div className="absolute left-0 right-0 top-full z-30 mt-1 max-h-56 overflow-y-auto rounded-lg border bg-popover p-1 shadow-lg">
                  {(storeCustomers || [])
                    .filter((c) => `${c.name} ${c.pppoeUsername}`.toLowerCase().includes(headerSearch.trim().toLowerCase()))
                    .slice(0, 8)
                    .map((c) => (
                      <button key={c.id} type="button"
                        onClick={() => { selectCustomer(c.name, c.pppoeUsername); setHeaderSearch(""); }}
                        className="flex w-full flex-col rounded-md px-2 py-1.5 text-left hover:bg-muted/60 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="break-words text-xs font-semibold" title={c.name}>{c.name}</span>
                        <span className="break-words text-[11px] text-muted-foreground">{c.pppoeUsername} · {c.isOnline ? "online" : "offline"}</span>
                      </button>
                    ))}
                  {(storeCustomers || []).filter((c) => `${c.name} ${c.pppoeUsername}`.toLowerCase().includes(headerSearch.trim().toLowerCase())).length === 0 && (
                    <p className="px-2 py-1.5 text-xs text-muted-foreground">Nama tidak ditemukan.</p>
                  )}
                </div>
              )}
            </div>
            <span className="flex shrink-0 items-center gap-1.5 whitespace-nowrap text-[11px] text-muted-foreground sm:ml-auto" title="Trafik diperbarui tiap 4 detik">
              <span className="relative flex size-2">
                <span className="absolute inline-flex size-full animate-ping rounded-full bg-success opacity-60" />
                <span className="relative inline-flex size-2 rounded-full bg-success" />
              </span>
              {lastUpdated ? (<><span className="max-sm:hidden">Update </span>{lastUpdated.toLocaleTimeString("id-ID", { timeZone: "Asia/Jakarta" })}<span className="max-sm:hidden"> · 4 dtk</span></>) : "Menghubungkan…"}
            </span>
            </div>

            {/* Time Window Buttons */}
            <div
              role="group"
              aria-label="Rentang Waktu"
              className="col-span-2 grid h-8 min-w-0 grid-cols-6 overflow-hidden rounded-md border bg-muted/40 p-0.5 sm:col-auto sm:inline-flex sm:flex-none"
            >
              {ranges.map((r) => (
                <button
                  key={r.value}
                  type="button"
                  aria-pressed={filter.range === r.value}
                  onClick={() => set({ range: r.value })}
                  className="flex min-w-0 items-center justify-center whitespace-nowrap rounded-sm px-0.5 text-[11px] font-medium transition-colors sm:px-2.5 sm:text-xs hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring aria-pressed:bg-background aria-pressed:font-semibold aria-pressed:text-foreground aria-pressed:shadow-xs"
                >
                  {r.label}
                </button>
              ))}
            </div>

            {/* Router Select */}
            <select
              className={`${selectClass} w-full min-w-0 sm:w-auto sm:max-w-36 sm:flex-none`}
              value={filter.routerId ?? ""}
              onChange={(e) => set({ routerId: e.target.value || null })}
              aria-label="Saring menurut Router"
              title="Saring menurut Router"
            >
              <option value="">Semua router</option>
              {routersList.map((r: { id: string; name: string }) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>

            {/* Protocol Select */}
            <select
              className={`${selectClass} w-full min-w-0 sm:w-auto sm:max-w-32 sm:flex-none`}
              value={filter.protocol ?? ""}
              onChange={(e) =>
                set({
                  protocol: (e.target.value || null) as FlowProtocol | null,
                })
              }
              aria-label="Saring menurut Protokol"
              title="Saring menurut Protokol"
            >
              <option value="">Semua protokol</option>
              {protocols.map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </select>

            {/* Sort Select */}
            <select
              className={`${selectClass} w-full min-w-0 sm:w-auto sm:max-w-44 sm:flex-none`}
              data-testid="netflow-sort-select"
              value={sortValue}
              onChange={(e) => setSortValue(e.target.value)}
              aria-label="Urutkan aliran trafik"
              title="Urutkan aliran trafik"
            >
              {sortOptions.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>

            {/* Advanced Filters Toggle */}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-8 w-full min-w-0 gap-1.5 px-2 text-xs sm:w-auto sm:flex-none"
              onClick={() => setShowAdvanced((v) => !v)}
            >
              <Filter className="size-3.5" />
              <span>Filter Lanjut</span>
            </Button>

            {/* Reset Filter Button */}
            {hasActiveFilter && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="col-span-2 h-8 px-2 text-xs text-muted-foreground hover:text-foreground sm:col-auto"
                onClick={() =>
                  setFilter((current) => ({
                    ...defaultFlowFilter,
                    range: current.range,
                  }))
                }
              >
                Reset
              </Button>
            )}
          </div>

          {/* Advanced Collapsible Row: PON Port, Client IP, Destination Port */}
          {showAdvanced && (
            <div className="flex flex-wrap items-center gap-2 border-t pt-1.5 text-xs">
              <label className="flex items-center gap-1.5">
                <span className="text-muted-foreground">IP/port/aplikasi:</span>
                <input type="text" className={selectClass} placeholder="Mis. YouTube, 443"
                  aria-label="Cari IP, port, aplikasi" autoComplete="off"
                  value={filter.query} onChange={(e) => set({ query: e.target.value })} />
              </label>
              <label className="flex items-center gap-1.5">
                <span className="text-muted-foreground">Port PON:</span>
                <select
                  className={selectClass}
                  value={filter.ponPort ?? ""}
                  onChange={(e) => set({ ponPort: e.target.value || null })}
                >
                  <option value="">Semua PON</option>
                  {ponPorts.map((pon) => (
                    <option key={pon} value={pon}>
                      {pon}
                    </option>
                  ))}
                </select>
              </label>

              <label className="flex min-w-0 flex-1 basis-32 flex-col items-stretch gap-1 sm:w-auto sm:flex-none sm:flex-row sm:items-center sm:gap-1.5">
                <span className="text-muted-foreground">IP Pelanggan:</span>
                <input
                  type="text"
                  className={`${selectClass} w-full sm:w-auto`}
                  placeholder="Mis. 10.10.x.x"
                  aria-label="IP Pelanggan atau IP Asal"
                  autoComplete="off"
                  value={filter.clientIp}
                  onChange={(e) => set({ clientIp: e.target.value })}
                />
              </label>

              <label className="flex min-w-0 flex-1 basis-32 flex-col items-stretch gap-1 sm:w-auto sm:flex-none sm:flex-row sm:items-center sm:gap-1.5">
                <span className="text-muted-foreground">Port Tujuan:</span>
                <input
                  type="text"
                  inputMode="numeric"
                  className={`${selectClass} w-full sm:w-auto`}
                  placeholder="Mis. 443, 80, 53"
                  aria-label="Port Tujuan"
                  autoComplete="off"
                  value={filter.dstPort}
                  onChange={(e) => set({ dstPort: e.target.value })}
                />
              </label>
            </div>
          )}
        </form>
      </Card>

      {selectedCustomer && (
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          <span className="flex min-w-0 flex-wrap items-center gap-1.5 rounded-full border border-primary/40 bg-primary/5 py-0.5 pl-2.5 pr-1 text-xs">
            <User className="size-3.5 shrink-0 text-primary" aria-hidden="true" />
            <span className="break-words font-semibold" title={selectedCustomer.name}>{selectedCustomer.name}</span>
            {selectedCustomer.sub && <span className="break-words text-[11px] text-muted-foreground">{selectedCustomer.sub}</span>}
            <button type="button" onClick={() => openCustomerSites(selectedCustomer.name, selectedCustomer.sub, selectedCustomer.id)}
              className="min-h-6 rounded-full border bg-background px-2 py-0 text-[11px] font-medium leading-tight hover:bg-muted/60 focus-visible:outline-2 focus-visible:outline-ring">
              Situs dibuka
            </button>
            <button type="button" onClick={clearCustomer} aria-label="Reset filter pelanggan"
              className="flex min-h-6 items-center gap-1 rounded-full bg-primary px-2 py-0 text-[11px] font-semibold leading-tight text-primary-foreground focus-visible:outline-2 focus-visible:outline-ring">
              Reset filter <X className="size-3" aria-hidden="true" />
            </button>
          </span>
          <span className="text-[11px] text-muted-foreground">Semua tab + Torch terfilter pelanggan ini</span>
        </div>
      )}

      {/* Tabs Navigation */}
      <Tabs
        value={activeTab}
        onValueChange={(v) => setActiveTab(v as NetflowTab)}
        className="flex min-h-0 w-full flex-1 flex-col gap-1.5"
      >
        <TabsList className="grid w-full max-w-full shrink-0 grid-cols-7 gap-0.5 overflow-hidden rounded-xl bg-muted/60 p-0.5 group-data-[orientation=horizontal]/tabs:h-auto lg:grid-cols-[repeat(13,minmax(0,1fr))]">
          {NETFLOW_TABS.map((t) => (
            <div key={t.value} className="relative min-w-0">
              <TabsTrigger
                value={t.value}
                className="flex h-full w-full min-w-0 flex-col items-center justify-center gap-0.5 whitespace-nowrap rounded-lg px-0.5 py-0.5 text-[10px] leading-tight data-[state=active]:[&_svg]:text-success sm:text-[11px] lg:flex-row lg:gap-1 lg:py-1 lg:pr-4 lg:text-xs"
              >
                <t.icon className="size-3.5 shrink-0 lg:size-4" />
                <span className="max-w-full truncate 2xl:hidden" title={t.label}>{t.short}</span>
                <span className="hidden max-w-full truncate 2xl:inline" title={t.label}>{t.label}</span>
              </TabsTrigger>
              <button
                type="button"
                aria-label={`Penjelasan tab ${t.label}`}
                title={`Penjelasan tab ${t.label}`}
                className="absolute -right-0.5 -top-0.5 grid size-5 place-items-center rounded-full text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring lg:right-0 lg:top-0 lg:size-7"
                onClick={(e) => { e.stopPropagation(); setInfoTab(t); }}
              >
                <Info className="size-3 lg:size-3.5" />
              </button>
            </div>
          ))}
        </TabsList>

        {showSkeleton ? (
          <NetflowSkeleton />
        ) : state && state.data.length === 0 && !(goSummary && goSummary.totalBytes > 0) ? (
          <Card data-testid="netflow-empty-state">
            <CardContent className="py-2">
              <TrafficEmptyState
                variant="no_data"
                title="Belum Ada Data Aliran NetFlow"
                description="Server belum menerima paket NetFlow UDP pada port 2055 dari router. Pastikan fitur Traffic Flow di MikroTik sudah diaktifkan dan diarahkan ke port 2055."
                cliHint={
                  "/ip traffic-flow set enabled=yes\n/ip traffic-flow target add dst-address=<IP_SERVER> port=2055 version=9"
                }
                onRetry={retry}
              />
            </CardContent>
          </Card>
        ) : (
          <>
            {/* TAB 1: RINGKASAN & TREN */}
            <TabsContent
              value="ringkasan"
              className="data-[state=inactive]:hidden flex min-h-0 min-w-0 max-w-full flex-1 flex-col gap-1.5 overflow-hidden outline-none"
            >
              {/* Clean Rx/Tx & Uplink KPI Row */}
              <div
                className="grid shrink-0 grid-cols-2 gap-1.5 lg:grid-cols-4"
                data-testid="netflow-kpi"
              >
                <Kpi
                  label={<><ArrowDown className="size-3.5" aria-hidden="true" /> Download {selectedCustomer ? "Pelanggan" : "Sekarang"}</>}
                  tone="text-success"
                  value={
                    !view
                      ? "tidak dapat dibaca"
                      : formatBandwidthRate(curRxBps)
                  }
                  sub={
                    !view
                      ? "tidak dapat dibaca"
                      : `Rata-rata rentang ${formatBandwidthRate(view.directional.rxBps)} · total unduh ${formatDataVolume(view.directional.rxBytes)}`
                  }
                />
                <Kpi
                  label={<><ArrowUp className="size-3.5" aria-hidden="true" /> Upload {selectedCustomer ? "Pelanggan" : "Sekarang"}</>}
                  tone="text-primary"
                  value={
                    !view
                      ? "tidak dapat dibaca"
                      : formatBandwidthRate(curTxBps)
                  }
                  sub={
                    !view
                      ? "tidak dapat dibaca"
                      : `Rata-rata rentang ${formatBandwidthRate(view.directional.txBps)} · total unggah ${formatDataVolume(view.directional.txBytes)}`
                  }
                />
                <Kpi
                  label="Kapasitas Uplink"
                  value={
                    !view ||
                    view.directional.uplinkUsagePercent === null
                      ? "tidak dapat dibaca"
                      : `${view.directional.uplinkUsagePercent.toFixed(1)}% kapasitas`
                  }
                  sub={
                    !view ||
                    view.directional.uplinkRemainingBps === null
                      ? "Kapasitas uplink belum diset"
                      : `Sisa ruang: ${formatBandwidthRate(view.directional.uplinkRemainingBps)}`
                  }
                />
                <Kpi
                  label="Router Tersibuk"
                  value={
                    !view || !view.directional.busyInterface
                      ? "tidak dapat dibaca"
                      : view.directional.busyInterface.name
                  }
                  sub={
                    !view || !view.directional.busyInterface
                      ? "tidak dapat dibaca"
                      : `${view.directional.busyInterface.routerName} · ${formatBandwidthRate(view.directional.busyInterface.bps)}`
                  }
                />
              </div>

              {/* Secondary Metric Bar: hari ini, puncak, rata-rata, anomali */}
              <div className="grid shrink-0 grid-cols-3 gap-1.5 lg:grid-cols-5">
                <Kpi label="Total Trafik" tone="text-primary"
                  value={formatBandwidthRate(curRxBps + curTxBps)}
                  sub={`Download ${formatDataVolume(view.directional.rxBytes)} · Upload ${formatDataVolume(view.directional.txBytes)}`} />
                <Kpi label="Total Hari Ini (WIB)" tone="text-primary"
                  value={!selectedCustomer && goSummary?.todayTotalBytes !== undefined ? formatDataVolume(goSummary.todayTotalBytes) : formatDataVolume(view.directional.totalBytes)}
                  sub={!selectedCustomer && goSummary?.todayRxBytes !== undefined ? `Download ${formatDataVolume(goSummary.todayRxBytes)} · Upload ${formatDataVolume(goSummary.todayTxBytes ?? 0)}` : "Dari flow terfilter rentang terpilih"} />
                <Kpi label="Puncak Trafik" tone="text-warning"
                  value={!selectedCustomer && goSummary?.peakBps ? formatBandwidthRate(goSummary.peakBps) : formatBandwidthRate(view.summary.throughputBps)}
                  sub={!selectedCustomer && goSummary?.peakAt ? `Bucket 5 menit ${formatAlertTime(goSummary.peakAt, state?.now ?? goSummary.peakAt)}` : "Dari flow terfilter rentang terpilih"} />
                <Kpi label="Rata-rata Trafik" tone="text-warning"
                  value={formatBandwidthRate(selectedCustomer ? view.directional.totalBps : goSummary?.avgBps ?? view.directional.totalBps)}
                  sub={`${formatInteger(view.count)} sesi · ${view.summary.flowsPerSec.toFixed(3)} flow/detik`} />
                <Kpi label="Anomali Ringkas" tone="text-destructive"
                  value={`${formatInteger(extra.anomalies.length)} flow`}
                  sub={`${formatInteger(extra.ddosSuspects.length)} terduga target DDoS · protokol teratas ${view.summary.topProtocol ?? "-"} · aplikasi ${view.summary.topApp ?? "-"}`} />
              </div>

              {/* Grafik trafik gaya dashboard NOC (uPlot, Unduh/Unggah), live geser */}
              <Card className="shrink-0 gap-0 rounded-lg py-1.5">
                <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-1 px-2.5 pb-0.5">
                  <span className="text-xs font-semibold text-foreground">
                    Traffic jaringan
                  </span>
                  <span className="flex items-center gap-3 text-[11px] text-muted-foreground">
                    <span className="flex items-center gap-1"><span className="inline-block h-0.5 w-4 rounded bg-success" />Unduh {formatBandwidthRate(curRxBps)}</span>
                    <span className="flex items-center gap-1"><span className="inline-block h-0.5 w-4 rounded bg-primary" />Unggah {formatBandwidthRate(curTxBps)}</span>
                    <span>Rentang {ranges.find((r) => r.value === filter.range)?.label}</span>
                  </span>
                </CardHeader>
                <CardContent className="px-2.5">
                  <div className="flex h-28 flex-col sm:h-32 [&>div]:min-h-0">
                    <TrafficChart rangeId={filter.range} history={trafficWindow} incidents={[]} followLive={false} lineOnly />
                  </div>
                </CardContent>
              </Card>

              {/* Top aplikasi, pelanggan, protokol (nama utama) */}
              <div className="grid min-h-[15rem] shrink-0 grid-cols-1 gap-1.5 min-[480px]:grid-cols-2 lg:min-h-[13rem] lg:grid-cols-3">
                <SectionCard icon={Globe} title="Top Aplikasi/Situs" desc="Klik kategori untuk rincian situs/IP per pelanggan.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.siteAgg.slice(0, 5).map((a) => (
                      <button key={a.key} type="button" onClick={() => openCategorySites(a.label)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <span className="break-words text-[13px] font-semibold" title={a.label}>{a.label}</span>
                          <span className="whitespace-nowrap text-[13px] font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-1 block h-1.5 overflow-hidden rounded-full bg-muted">
                          <span className="block h-full rounded-full bg-success" style={{ width: `${Math.max(4, (a.bytes / Math.max(1, extra.siteAgg[0]?.bytes ?? 1)) * 100)}%` }} />
                        </span>
                        <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">Download {formatDataVolume(a.download)} · Upload {formatDataVolume(a.upload)}</span>
                      </button>
                    ))}
                    {extra.siteAgg.length === 0 && <p className="text-xs text-muted-foreground">Belum ada data situs.</p>}
                  </div>
                </SectionCard>
                <SectionCard icon={Users} title="Top Pelanggan" desc="Nama pelanggan utama; klik nama = filter semua tab + Torch.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.customerAgg.slice(0, 5).map((a) => (
                      <button key={a.key} type="button" onClick={() => selectCustomer(a.label, a.sub)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <CustomerCell name={a.label} sub={a.sub} />
                          <span className="whitespace-nowrap text-[13px] font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-1 block h-1.5 overflow-hidden rounded-full bg-muted">
                          <span className="block h-full rounded-full bg-primary" style={{ width: `${Math.max(4, (a.bytes / Math.max(1, extra.customerAgg[0]?.bytes ?? 1)) * 100)}%` }} />
                        </span>
                      </button>
                    ))}
                    {extra.customerAgg.length === 0 && <p className="text-xs text-muted-foreground">Belum ada pelanggan terpetakan.</p>}
                  </div>
                </SectionCard>
                <SectionCard icon={Network} title="Protokol" desc="Porsi protokol; klik baris untuk pop-up rincian.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.protocolAgg.slice(0, 5).map((a) => (
                      <button key={a.key} type="button" onClick={() => openAgg(`Rincian Protokol ${a.label}`, a)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <Badge variant="secondary">{a.label}</Badge>
                          <span className="whitespace-nowrap text-[13px] font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-1 block h-1.5 overflow-hidden rounded-full bg-muted">
                          <span className="block h-full rounded-full bg-warning" style={{ width: `${Math.max(4, (a.bytes / Math.max(1, extra.protocolAgg[0]?.bytes ?? 1)) * 100)}%` }} />
                        </span>
                        <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">{a.sessions} sesi · {formatPacketCount(a.packets)} paket</span>
                      </button>
                    ))}
                    {extra.protocolAgg.length === 0 && <p className="text-xs text-muted-foreground">Belum ada data protokol.</p>}
                  </div>
                </SectionCard>
              </div>

              {/* Trafik per router, PON/jalur, jam sibuk */}
              <div className="grid min-h-[10.5rem] shrink-0 grid-cols-1 gap-1.5 min-[480px]:grid-cols-2 lg:h-44 lg:grid-cols-4">
                <SectionCard icon={Router} title="Trafik per Router" desc="Klik baris untuk pop-up rincian.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.routerAgg.slice(0, 4).map((a) => (
                      <button key={a.key} type="button" onClick={() => openAgg(`Rincian Router ${a.label}`, a)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <span className="break-words text-xs font-semibold" title={a.label}>{a.label}</span>
                          <span className="whitespace-nowrap text-xs font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-1 block h-1.5 overflow-hidden rounded-full bg-muted">
                          <span className="block h-full rounded-full bg-primary" style={{ width: `${Math.max(4, (a.bytes / Math.max(1, extra.routerAgg[0]?.bytes ?? 1)) * 100)}%` }} />
                        </span>
                        <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">Download {formatDataVolume(a.download)} · Upload {formatDataVolume(a.upload)} · {a.sessions} sesi</span>
                      </button>
                    ))}
                    {extra.routerAgg.length === 0 && <p className="text-xs text-muted-foreground">Belum ada data router.</p>}
                  </div>
                </SectionCard>
                <SectionCard icon={Cable} title="Trafik per PON/Jalur" desc="Klik baris untuk pop-up rincian.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.ponAgg.filter((a) => a.key).slice(0, 4).map((a) => (
                      <button key={a.key} type="button" onClick={() => openAgg(`Rincian PON/Jalur ${a.label}`, a)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <Badge variant="secondary">{a.label}</Badge>
                          <span className="whitespace-nowrap text-xs font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">Download {formatDataVolume(a.download)} · Upload {formatDataVolume(a.upload)} · {a.sessions} sesi</span>
                      </button>
                    ))}
                    {extra.ponAgg.every((a) => !a.key) && <p className="text-xs text-muted-foreground">Belum ada data PON pada flow ini.</p>}
                  </div>
                </SectionCard>
                <SectionCard icon={Clock} title="Jam Sibuk" desc="Klik baris untuk pop-up rincian.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {extra.hourAgg.slice(0, 4).map((a) => (
                      <button key={a.key} type="button" onClick={() => openAgg(`Rincian Jam Sibuk ${a.label}`, a)}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <span className="text-xs font-semibold">{a.label}</span>
                          <span className="whitespace-nowrap text-xs font-bold tabular-nums">{formatDataVolume(a.bytes)}</span>
                        </span>
                        <span className="mt-1 block h-1.5 overflow-hidden rounded-full bg-muted">
                          <span className="block h-full rounded-full bg-warning" style={{ width: `${Math.max(4, (a.bytes / Math.max(1, extra.hourAgg[0]?.bytes ?? 1)) * 100)}%` }} />
                        </span>
                      </button>
                    ))}
                    {extra.hourAgg.length === 0 && <p className="text-xs text-muted-foreground">Belum ada data jam sibuk.</p>}
                  </div>
                </SectionCard>
                <SectionCard icon={Trophy} title="Top Talkers" desc="Klik baris untuk pop-up; daftar penuh di tab Top.">
                  <div className="flex h-full min-h-0 flex-col gap-1 overflow-y-auto overscroll-contain pr-0.5 [&>*]:shrink-0">
                    {view.topTalkers.slice(0, 4).map((t) => (
                      <button key={t.ip} type="button"
                        onClick={() => setDetail({ title: "Rincian Top Talker", rows: [
                          ["Pelanggan", t.customer?.name ?? "Belum terpetakan"],
                          ["PPPoE / IP", [t.customer?.pppoeUsername, t.ip].filter(Boolean).join(" · ")],
                          ["ODP", t.customer?.odpName ?? "-"],
                          ["Aplikasi dominan", String(t.topApp)],
                          ["Volume", formatDataVolume(t.bytes)],
                          ["Throughput", formatBandwidthRate(t.throughputBps)],
                          ["Sesi", formatInteger(t.flowCount)],
                        ] })}
                        className="rounded-md border p-1 text-left transition-colors hover:bg-muted/40 focus-visible:outline-2 focus-visible:outline-ring">
                        <span className="flex items-baseline justify-between gap-2">
                          <CustomerCell name={t.customer?.name || "Belum terpetakan"} sub={[t.customer?.pppoeUsername, t.ip].filter(Boolean).join(" · ")} />
                          <span className="whitespace-nowrap text-xs font-bold tabular-nums">{formatDataVolume(t.bytes)}</span>
                        </span>
                        <span className="mt-0.5 block truncate text-[11px] leading-tight text-muted-foreground">{String(t.topApp)} · {formatBandwidthRate(t.throughputBps)} · {t.flowCount} sesi</span>
                      </button>
                    ))}
                    {view.topTalkers.length === 0 && <p className="text-xs text-muted-foreground">Belum ada top talker.</p>}
                  </div>
                </SectionCard>
              </div>
            </TabsContent>

            {/* TAB 2: SESI & PERCAKAPAN */}
            <TabsContent
              value="sesi"
              className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none"
            >
              <Card className="flex min-h-0 flex-1 flex-col gap-0 py-1.5">
                <CardHeader className="flex shrink-0 flex-row items-center justify-between gap-2 px-2.5 pb-1">
                  <div className="min-w-0 flex-1">
                    <h3 className="truncate text-[13px] font-semibold leading-tight text-foreground">
                      Daftar Sesi & Percakapan Jaringan
                    </h3>
                    <p className="truncate text-[11px] leading-tight text-muted-foreground">
                      Menampilkan {view.top.length} flow dari total{" "}
                      {formatInteger(view.count)} flow aktif (
                      {sortOptions.find((o) => o.value === sortValue)?.label})
                    </p>
                  </div>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-8 gap-1.5 text-xs"
                      onClick={downloadSessionCsv}
                    >
                      <Download className="size-3.5 text-success" />
                      <span className="max-sm:hidden">Ekspor CSV Sesi</span><span className="sm:hidden">CSV</span>
                    </Button>
                  </div>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 overflow-hidden px-2.5">
                  {view.top.length === 0 ? (
                    <div data-testid="netflow-no-match">
                      <TrafficEmptyState
                        variant="no_match"
                        title="Tidak Ada Flow yang Cocok"
                        description="Tidak ditemukan aliran trafik dengan kriteria saringan saat ini. Periksa kembali IP, port, atau rentang waktu."
                        onResetFilter={() => setFilter(defaultFlowFilter)}
                      />
                    </div>
                  ) : (
                    <div
                      role="region"
                      aria-label="Tabel flow teratas"
                      tabIndex={0}
                      className="h-full min-h-0 max-w-full overflow-y-auto overflow-x-hidden overscroll-contain"
                    >
                      <table
                        className="w-full max-w-full table-fixed text-left text-sm"
                        data-testid="netflow-table"
                      >
                        <thead className="text-[11px] uppercase text-muted-foreground sm:text-[11px]">
                          <tr>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">No</th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">
                              Waktu Mulai
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">Router</th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[38%] py-1 pr-1.5 font-medium sm:w-[22%] sm:pr-3">
                              Pelanggan
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">
                              IP Asal:Port → IP Tujuan:Port
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">Protokol</th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[24%] py-1 pr-1.5 font-medium sm:w-[12%] sm:pr-3">Aplikasi</th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[18%] whitespace-nowrap py-1 pr-1.5 text-right font-medium sm:w-[10%] sm:pr-3">
                              Data
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 text-right font-medium">
                              Paket
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[20%] whitespace-nowrap py-1 text-right font-medium sm:w-[12%] sm:pr-3">
                              <span className="sm:hidden">Laju</span>
                              <span className="max-sm:hidden">Throughput</span>
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 font-medium sm:w-[8%]">Aksi</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-border">
                          {view.top.map((f, i) => {
                            const custName = resolvedCustomerName(f);
                            const anomaly = evaluateFlowAnomaly(f);
                            return (
                              <tr
                                key={f.id}
                                onClick={() => setSelected(f)}
                                className="cursor-pointer hover:bg-muted/30 transition-colors"
                                data-testid="netflow-row"
                              >
                                <td className="max-sm:hidden py-1 pr-3 tabular-nums">
                                  {i + 1}
                                </td>
                                <td className="max-sm:hidden py-1 pr-3 whitespace-nowrap">
                                  {formatAlertTime(
                                    f.startedAt,
                                    state?.now ?? f.startedAt,
                                  )}
                                </td>
                                <td className="max-sm:hidden py-1 pr-3 whitespace-nowrap">
                                  <div className="truncate font-medium text-xs leading-tight" title={f.routerName}>
                                    {f.routerName}
                                  </div>
                                  <div className="line-clamp-2 text-[10px] leading-tight text-muted-foreground">
                                    {flowPonPort(f.srcIp)}
                                  </div>
                                </td>
                                <td className="min-w-0 py-1 pr-2 sm:pr-3">
                                  <CustomerCell name={custName || "Belum terpetakan"}
                                    sub={[f.pppoeUsername, f.direction === "down" ? f.dstIp : f.srcIp].filter(Boolean).join(" · ")} />
                                </td>
                                <td className="max-sm:hidden py-1 pr-3 font-mono text-xs">
                                  <div className="truncate leading-tight text-foreground" title={`${f.srcIp}:${f.srcPort} → ${f.dstIp}:${f.dstPort}`}>
                                    {f.srcIp}:{f.srcPort} → {f.dstIp}:{f.dstPort}
                                  </div>
                                  <div className="truncate font-sans text-[11px] leading-tight text-muted-foreground" title={f.domain?.trim() || f.app}>
                                    {f.domain?.trim() || f.app}
                                  </div>
                                </td>
                                <td className="max-sm:hidden py-1 pr-3">
                                  <span className="rounded border px-1.5 py-0.5 text-xs font-medium">
                                    {f.protocol}
                                  </span>
                                </td>
                                <td className="min-w-0 py-1 pr-1.5 sm:pr-3">
                                  <div className="flex flex-wrap items-center gap-1">
                                    <span className="break-words text-[13px] leading-tight">{f.app}</span>
                                    {anomaly.isAnomaly && (
                                      <Badge
                                        variant="outline"
                                        className="whitespace-normal border-warning/50 bg-warning/10 text-warning text-[11px]"
                                        data-testid="flow-anomaly-badge"
                                        title={anomaly.reason}
                                      >
                                        Anomali
                                      </Badge>
                                    )}
                                  </div>
                                </td>
                                <td className="whitespace-nowrap py-1 pr-1.5 text-right text-[12px] tabular-nums sm:pr-3 sm:text-sm">
                                  {formatDataVolume(f.bytes)}
                                </td>
                                <td className="max-sm:hidden py-1 pr-3 text-right tabular-nums">
                                  {formatPacketCount(f.packets)}
                                </td>
                                <td
                                  className="whitespace-nowrap py-2 text-right text-[12px] tabular-nums sm:pr-3 sm:text-sm"
                                  title={`Durasi ${formatTrafficDuration(f.durationSec)}`}
                                >
                                  {formatBandwidthRate(
                                    (f.bytes * 8) / (f.durationSec > 0 ? f.durationSec : 300),
                                  )}
                                </td>
                                <td className="max-sm:hidden py-1">
                                  <button
                                    type="button"
                                    data-testid="view-flow-detail-btn"
                                    className="h-7 rounded-md border px-2 text-xs hover:bg-secondary focus-visible:outline-2 focus-visible:outline-ring"
                                    onClick={() => setSelected(f)}
                                  >
                                    Detail
                                  </button>
                                </td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                  )}
                </CardContent>
              </Card>
            </TabsContent>

            {/* TAB 3: PEMAKAIAN PELANGGAN (FUP) */}
            <TabsContent
              value="fup"
              className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none"
            >
              <Card className="flex min-h-0 flex-1 flex-col gap-0 py-1.5">
                <CardHeader className="flex shrink-0 flex-row items-center justify-between gap-2 px-2.5 pb-1">
                  <div className="min-w-0 flex-1">
                    <h3 className="truncate text-[13px] font-semibold leading-tight text-foreground">
                      Pemakaian Pelanggan (Bahan Penilaian FUP)
                    </h3>
                    <p className="truncate text-[11px] leading-tight text-muted-foreground">
                      Akumulasi kuota trafik nyata per pelanggan sesuai jendela
                      retensi (mentah 48 jam, agregat per jam 8 hari) dengan deteksi lonjakan puncak
                    </p>
                  </div>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-8 gap-1.5 text-xs"
                      onClick={downloadFupCsv}
                    >
                      <Download className="size-3.5 text-success" />
                      <span className="max-sm:hidden">Ekspor Rekap FUP</span><span className="sm:hidden">CSV</span>
                    </Button>
                  </div>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 overflow-hidden px-2.5">
                  <div className="h-full min-h-0 max-w-full overflow-y-auto overflow-x-hidden overscroll-contain" tabIndex={0} role="region" aria-label="Tabel pemakaian pelanggan">
                    <table className="w-full max-w-full table-fixed text-left text-sm">
                      <thead className="text-[11px] uppercase text-muted-foreground sm:text-[11px]">
                        <tr>
                          <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">No</th>
                          <th className="sticky top-0 z-10 border-b bg-card w-[34%] py-1 pr-1.5 font-medium sm:w-[24%] sm:pr-3">
                            Pelanggan
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">
                            Username PPPoE
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">Paket</th>
                          <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 font-medium">Lokasi ODP</th>
                          <th className="sticky top-0 z-10 border-b bg-card w-[16%] whitespace-nowrap py-1 pr-1.5 text-right font-medium text-success sm:w-[11%] sm:pr-3">
                            <span className="sm:hidden">Unduh</span>
                            <span className="max-sm:hidden">Unduh (Rx)</span>
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card w-[16%] whitespace-nowrap py-1 pr-1.5 text-right font-medium text-primary sm:w-[11%] sm:pr-3">
                            <span className="sm:hidden">Unggah</span>
                            <span className="max-sm:hidden">Unggah (Tx)</span>
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card w-[16%] whitespace-nowrap py-1 pr-1.5 text-right font-medium sm:w-[11%] sm:pr-3">
                            <span className="sm:hidden">Total</span>
                            <span className="max-sm:hidden">Total Pemakaian</span>
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 pr-3 text-right font-medium">
                            Puncak Lonjakan
                          </th>
                          <th className="sticky top-0 z-10 border-b bg-card w-[18%] py-1 text-right font-medium leading-tight sm:w-[14%]">
                            <span className="sm:hidden">Status</span>
                            <span className="max-sm:hidden">Status FUP</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border">
                        {filteredFupList.slice(0, 25).map((cust, i) => (
                          <tr
                            key={cust.customerId}
                            onClick={() => setDetail({ title: "Rincian Pemakaian Pelanggan", rows: [
                              ["Pelanggan", cust.customerName], ["PPPoE", cust.pppoeUsername],
                              ["Paket", `${cust.planMbps} Mbps`], ["ODP", cust.odpName],
                              ["Download (Rx)", formatDataVolume(cust.rxBytes)],
                              ["Upload (Tx)", formatDataVolume(cust.txBytes)],
                              ["Total", formatDataVolume(cust.totalBytes)],
                              ["Status FUP", cust.status],
                              ["Sesi/flow", formatInteger(cust.flowCount)],
                            ] })}
                            className="cursor-pointer hover:bg-muted/30 transition-colors"
                          >
                            <td className="max-sm:hidden py-1 pr-3 tabular-nums">
                              {i + 1}
                            </td>
                            <td className="min-w-0 py-1 pr-2 sm:pr-3">
                              <CustomerCell name={cust.customerName || "Belum terpetakan"} sub={cust.pppoeUsername} />
                            </td>
                            <td className="max-sm:hidden break-words py-1 pr-3 font-mono text-xs text-muted-foreground" title={cust.pppoeUsername}>
                              {cust.pppoeUsername || "-"}
                            </td>
                            <td className="max-sm:hidden py-1 pr-3">
                              <Badge variant="secondary" className="text-xs">
                                {cust.planMbps} Mbps
                              </Badge>
                            </td>
                            <td className="max-sm:hidden py-1 pr-3 text-xs text-muted-foreground">
                              {cust.odpName}
                            </td>
                            <td className="whitespace-nowrap py-1 pr-1.5 text-right tabular-nums text-[12px] text-success sm:pr-3 sm:text-xs">
                              {formatDataVolume(cust.rxBytes)}
                            </td>
                            <td className="whitespace-nowrap py-1 pr-1.5 text-right tabular-nums text-[12px] text-primary sm:pr-3 sm:text-xs">
                              {formatDataVolume(cust.txBytes)}
                            </td>
                            <td className="whitespace-nowrap py-1 pr-1.5 text-right tabular-nums text-[12px] font-semibold sm:pr-3 sm:text-sm">
                              {formatDataVolume(cust.totalBytes)}
                            </td>
                            <td className="max-sm:hidden py-1 pr-3 text-right tabular-nums text-xs">
                              {cust.peakThroughputBps !== null ? (
                                <>
                                  <div className="font-medium text-foreground">
                                    {formatBandwidthRate(
                                      cust.peakThroughputBps,
                                    )}
                                  </div>
                                  {cust.peakTime && (
                                    <div className="line-clamp-2 text-[10px] leading-tight text-muted-foreground">
                                      {formatAlertTime(
                                        cust.peakTime,
                                        state?.now ?? cust.peakTime,
                                      )}
                                    </div>
                                  )}
                                </>
                              ) : (
                                <span className="text-muted-foreground">
                                  tidak dapat dibaca
                                </span>
                              )}
                            </td>
                            <td className="py-1 text-right">
                              {cust.fupPercent !== null ? (
                                cust.status === "exceeded" ? (
                                  <Badge
                                    variant="destructive"
                                    className="whitespace-normal text-center text-[11px] leading-tight"
                                  >
                                    Melewati<span className="max-sm:hidden"> Batas</span> ({cust.fupPercent.toFixed(0)}%)
                                  </Badge>
                                ) : cust.status === "warning" ? (
                                  <Badge
                                    variant="outline"
                                    className="whitespace-normal border-warning/50 bg-warning/10 text-center text-warning text-[11px] leading-tight"
                                  >
                                    Mendekati<span className="max-sm:hidden"> Batas</span> ({cust.fupPercent.toFixed(0)}%)
                                  </Badge>
                                ) : (
                                  <Badge
                                    variant="outline"
                                    className="whitespace-normal text-center text-[11px] leading-tight text-success"
                                  >
                                    Aman ({cust.fupPercent.toFixed(0)}%)
                                  </Badge>
                                )
                              ) : cust.status === "untracked" ? (
                                <Badge
                                  variant="outline"
                                  className="text-[11px] text-muted-foreground"
                                >
                                  Paket/FUP belum ditetapkan
                                </Badge>
                              ) : (
                                <span className="text-xs text-muted-foreground">
                                  Tidak ditetapkan
                                </span>
                              )}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>

            {/* TAB 4: EXPORTER & KESEHATAN */}
            <TabsContent
              value="exporter"
              className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none"
            >
              {/* Receiver Health Overview Card */}
              <Card className="flex min-h-0 flex-1 flex-col gap-0 py-1.5">
                <CardHeader className="shrink-0 px-2.5 pb-1">
                  <div className="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate text-[13px] font-semibold leading-tight text-foreground">
                        Status Kesehatan Penerima NetFlow Backend Go
                      </h3>
                      <p className="truncate text-[11px] leading-tight text-muted-foreground">
                        Penerima multi-format v5, v9, dan IPFIX pada port UDP
                        2055 dengan pelacak router aktif
                      </p>
                    </div>
                    {goHealth ? (
                      goHealth.active ? (
                        <Badge
                          variant="outline"
                          className="w-fit text-success"
                        >
                          Penerima Aktif · Port {goHealth.addr}
                        </Badge>
                      ) : (
                        <Badge
                          variant="outline"
                          className="w-fit border-warning/50 text-warning"
                        >
                          Penerima Tidak Aktif
                        </Badge>
                      )
                    ) : (
                      <Badge
                        variant="outline"
                        className="w-fit max-w-full whitespace-normal break-words text-left text-muted-foreground"
                      >
                        Menghubungkan ke Backend...
                      </Badge>
                    )}
                  </div>
                </CardHeader>
                <CardContent className="flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden px-2.5">
                  <div className="grid shrink-0 grid-cols-3 gap-1.5">
                    <div className="min-w-0 rounded-md border p-2">
                      <div className="truncate text-[11px] leading-tight text-muted-foreground">
                        Port & Multi-Format
                      </div>
                      <div className="mt-0.5 truncate text-sm font-semibold leading-tight">
                        UDP 2055 (v5, v9, IPFIX)
                      </div>
                      <div className="line-clamp-2 text-[10px] leading-tight text-muted-foreground">
                        Penerimaan paket aliran UDP non-blocking
                      </div>
                    </div>
                    <div className="min-w-0 rounded-md border p-2">
                      <div className="truncate text-[11px] leading-tight text-muted-foreground">
                        Pengali Sampling Rate
                      </div>
                      <div className="mt-0.5 truncate text-sm font-semibold leading-tight text-primary">
                        Terapkan Otomatis
                      </div>
                      <div className="line-clamp-2 text-[10px] leading-tight text-muted-foreground">
                        Angka trafik diskalakan sebelum masuk analisis
                      </div>
                    </div>
                    <div className="min-w-0 rounded-md border p-2">
                      <div className="truncate text-[11px] leading-tight text-muted-foreground">
                        Ketahanan Aliran
                      </div>
                      <div className="mt-0.5 truncate text-sm font-semibold leading-tight">
                        {goHealth
                          ? goHealth.totalPackets > 0
                            ? `${formatInteger(goHealth.totalPackets)} Paket Diterima`
                            : "Menunggu Paket Masuk"
                          : "Status Tidak Diketahui"}
                      </div>
                      <div className="line-clamp-2 text-[10px] leading-tight text-muted-foreground">
                        {goHealth && goHealth.unknownTemplates > 0
                          ? `${goHealth.unknownTemplates} template belum terdaftar`
                          : "Template aliran sinkron"}
                      </div>
                    </div>
                  </div>

                  {/* Router Exporters Table */}
                  <div className="flex min-h-0 flex-1 flex-col">
                    <h4 className="mb-1 shrink-0 text-[11px] font-semibold uppercase leading-tight text-muted-foreground">
                      Router Pengirim (Exporters)
                    </h4>
                    {view.exporters.length === 0 && (
                      <p className="mb-1 shrink-0 text-[11px] leading-tight text-warning">
                        Tabel exporter kosong dari collector{goHealth ? ` (template belum dikenal: ${goHealth.unknownTemplates})` : ""}; status penerima di atas tetap dari health collector.
                      </p>
                    )}
                    <div className="min-h-0 max-w-full flex-1 overflow-y-auto overflow-x-hidden overscroll-contain rounded-md border" tabIndex={0} role="region" aria-label="Tabel exporter">
                      <table className="w-full max-w-full table-fixed text-left text-sm">
                        <thead className="text-[11px] text-muted-foreground sm:text-[11px]">
                          <tr>
                            <th className="sticky top-0 z-10 border-b bg-card w-[34%] py-1 px-2 font-medium sm:w-[22%] sm:px-3">
                              Router
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 px-3 font-medium">Host IP</th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 px-3 font-medium">
                              Format NetFlow
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 px-3 font-medium">
                              Sampling Rate
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[20%] whitespace-nowrap py-1 px-2 text-right font-medium sm:w-[12%] sm:px-3">
                              <span className="sm:hidden">Flow</span>
                              <span className="max-sm:hidden">Total Flow</span>
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card max-sm:hidden py-1 px-3 text-right font-medium">
                              Total Paket
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[26%] py-1 px-2 font-medium leading-tight sm:w-[16%] sm:px-3">
                              <span className="sm:hidden">Terakhir</span>
                              <span className="max-sm:hidden">Terakhir Terlihat</span>
                            </th>
                            <th className="sticky top-0 z-10 border-b bg-card w-[20%] py-1 px-2 text-right font-medium sm:w-[12%] sm:px-3">
                              Status
                            </th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-border">
                          {view.exporters.map((exp) => (
                            <tr
                              key={exp.routerId}
                              onClick={() => setDetail({ title: "Rincian Exporter", rows: [
                                ["Router", exp.routerName], ["Host", exp.host],
                                ["Format", exp.version], ["Sampling", `${exp.samplingRate} (${exp.multiplier}x)`],
                                ["Total flow", formatInteger(exp.totalFlows)],
                                ["Total paket", formatInteger(exp.totalPackets)],
                                ["Terakhir terlihat", exp.lastSeenText], ["Status", exp.status],
                              ] })}
                              className="cursor-pointer hover:bg-muted/20"
                            >
                              <td className="break-words py-1 px-2 font-medium leading-snug sm:px-3">
                                {exp.routerName}
                              </td>
                              <td className="max-sm:hidden py-1 px-3 font-mono text-xs">
                                {exp.host}
                              </td>
                              <td className="max-sm:hidden py-1 px-3">
                                <Badge variant="secondary" className="text-xs">
                                  {exp.version}
                                </Badge>
                              </td>
                              <td className="max-sm:hidden py-1 px-3">
                                <span className="font-mono text-xs font-medium">
                                  {exp.samplingRate} ({exp.multiplier}x)
                                </span>
                              </td>
                              <td className="whitespace-nowrap py-1 px-2 text-right text-[12px] tabular-nums sm:px-3 sm:text-sm">
                                {formatInteger(exp.totalFlows)}
                              </td>
                              <td className="max-sm:hidden py-1 px-3 text-right tabular-nums">
                                {formatInteger(exp.totalPackets)}
                              </td>
                              <td className="break-words py-1 px-2 text-xs leading-snug text-muted-foreground sm:px-3">
                                {exp.lastSeenText}
                              </td>
                              <td className="py-1 px-2 text-right sm:px-3">
                                {exp.status === "active" ? (
                                  <span className="inline-flex items-center gap-1.5 text-xs text-success font-medium">
                                    <span className="size-2 rounded-full bg-success" />
                                    Aktif
                                  </span>
                                ) : (
                                  <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground font-medium">
                                    <span className="size-2 rounded-full bg-muted-foreground/40" />
                                    Tidak aktif
                                  </span>
                                )}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                </CardContent>
              </Card>
            </TabsContent>
            {/* TAB 5: TANGKAPAN AKSES (TORCH) */}
            <TabsContent
              value="capture"
              className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none"
            >
              <Card className="shrink-0 gap-0 border py-1.5 shadow-xs">
                <CardHeader className="px-2.5 pb-1">
                  <div className="flex flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <h3 className="truncate text-[13px] font-semibold leading-tight text-foreground">
                        Pilih Pelanggan untuk Perekaman Torch
                      </h3>
                      <p className="truncate text-[11px] leading-tight text-muted-foreground">
                        Pilih akun pelanggan untuk menjalankan inspeksi aliran
                        paket real-time (15s / 30s / 1m) langsung ke router
                      </p>
                    </div>
                  </div>
                </CardHeader>
                <CardContent className="px-2.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <select
                      className={`${selectClass} w-full max-w-full sm:w-auto`}
                      value={selectedCaptureCustomer?.id ?? ""}
                      onChange={(e) => {
                        const found = (storeCustomers || []).find(
                          (c) => c.id === e.target.value,
                        );
                        if (found) {
                          setSelectedCaptureCustomer({
                            id: found.id,
                            name: found.name,
                            pppoeUsername: found.pppoeUsername,
                          });
                          setSelectedCustomer({ name: found.name, sub: found.pppoeUsername });
                        }
                      }}
                      aria-label="Pilih Pelanggan untuk Rekam Akses"
                    >
                      <option value="">-- Pilih Akun Pelanggan PPPoE --</option>
                      {(storeCustomers || []).map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.isOnline ? "Online — " : "Offline — "}
                          {c.name} ({c.pppoeUsername})
                        </option>
                      ))}
                    </select>
                    {selectedCaptureCustomer && (
                      <>
                        <span className="text-xs text-muted-foreground">
                          Terpilih:{" "}
                          <strong>{selectedCaptureCustomer.name}</strong> (
                          {selectedCaptureCustomer.pppoeUsername})
                        </span>
                        <Button type="button" variant="outline" size="sm" className="h-8 text-xs"
                          onClick={() => openCustomerSites(selectedCaptureCustomer.name, selectedCaptureCustomer.pppoeUsername, selectedCaptureCustomer.id)}>
                          Detail situs pelanggan
                        </Button>
                      </>
                    )}
                  </div>
                </CardContent>
              </Card>

              {selectedCaptureCustomer ? (
                <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
                <CustomerLiveCapturePanel
                  customerId={selectedCaptureCustomer.id}
                  customerName={selectedCaptureCustomer.name}
                  pppoeUsername={selectedCaptureCustomer.pppoeUsername}
                />
                </div>
              ) : (
                <Card className="grid min-h-0 flex-1 place-items-center p-4 text-center text-xs text-muted-foreground border-dashed">
                  Silakan pilih salah satu pelanggan di atas untuk memulai sesi inspeksi aliran paket (Torch). Hasil capture belum terbukti sampai ada baris sesi tampil.
                </Card>
              )}
            </TabsContent>
            {/* TAB BARU: FLOW */}
            <TabsContent value="flow" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <SectionCard title="Flow Teragregasi (5-Tuple)" desc="Flow searah digabung per IP asal → IP tujuan:port + protokol. Klik baris untuk pop-up detail flow terbesarnya.">
                <SimpleTable empty="Belum ada flow pada rentang/saringan ini."
                  head={["Pelanggan", "Flow · Protokol · Situs", "Sesi", "Download", "Upload", "Total", "Paket", "Terakhir"]}
                  rows={extra.flowAgg.slice(0, 50).map((a) => [
                    <CustomerCell key="l" name={a.label} />, <span key="s" className="line-clamp-2 text-[11px] leading-tight text-muted-foreground" title={a.sub}>{a.sub.split(" · ").map((part, i) => (<span key={i} className="mr-1 inline-block whitespace-nowrap">{i > 0 ? `· ${part}` : part}</span>))}</span>,
                    a.sessions, formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes), formatPacketCount(a.packets),
                    formatAlertTime(a.last, state?.now ?? a.last),
                  ])}
                  onRow={(i) => setSelected(extra.flowAgg[i].sample)} />
              </SectionCard>
            </TabsContent>

            {/* TAB BARU: PELANGGAN */}
            <TabsContent value="pelanggan" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <SectionCard icon={Users} title="Pelanggan dari Flow" desc="Agregat per pelanggan. Klik baris = pop-up list situs yang dibuka pelanggan itu.">
                <SimpleTable empty="Belum ada pelanggan terpetakan dari flow."
                  head={["Pelanggan", "PPPoE · IP Klien", "Sesi", "Download", "Upload", "Total", "Paket", "Terakhir"]}
                  rows={extra.customerAgg.slice(0, 50).map((a) => [
                    <CustomerCell key="l" name={a.label} sub={a.sub} />, <span key="s" className="block truncate font-mono text-xs leading-tight" title={a.sub}>{a.sub}</span>,
                    a.sessions, formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes), formatPacketCount(a.packets),
                    formatAlertTime(a.last, state?.now ?? a.last),
                  ])}
                  onRow={(i) => openCustomerSites(extra.customerAgg[i].label, extra.customerAgg[i].sub)} />
              </SectionCard>
            </TabsContent>

            {/* TAB BARU: SITUS/APLIKASI */}
            <TabsContent value="situs" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <div className="flex min-h-0 flex-1"><SectionCard icon={Globe} title="Situs/Aplikasi (Perkiraan dari IP Tujuan)" desc="Klasifikasi perkiraan dari prefix IP publik yang dikenal + port + nama aplikasi flow; bukan isi trafik/DPI dan bisa meleset di CDN bersama. Klik kategori/pelanggan untuk rincian.">
                {sitesStale ? <NetflowTableSkeleton rows={6} /> : <SimpleTable empty="Belum ada sesi untuk diklasifikasikan."
                  head={["Kategori", "Dasar Perkiraan Terbesar", "Flow", "Download", "Upload", "Total", "Terakhir"]}
                  rows={extra.siteAgg.map((a) => [
                    <Badge key="l" variant="secondary" className="block max-w-full truncate text-left leading-tight" title={a.label}>{a.label}</Badge>, <span key="s" className="line-clamp-2 text-[11px] leading-tight text-muted-foreground" title={a.sub}>{a.sub}</span>,
                    a.sessions, formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes),
                    formatAlertTime(a.last, state?.now ?? a.last),
                  ])}
                  onRow={(i) => openCategorySites(extra.siteAgg[i].label)} />}
              </SectionCard></div>
              <div className="flex min-h-0 flex-1"><SectionCard icon={Users} title="Situs/Aplikasi Dibuka per Pelanggan" desc="Per pelanggan: kategori situs/aplikasi, download/upload, dan terakhir terlihat (perkiraan dari IP tujuan).">
                {sitesStale ? <NetflowTableSkeleton rows={6} /> : <SimpleTable empty="Belum ada data situs per pelanggan."
                  head={["Pelanggan", "Situs/Aplikasi", "Flow", "Download", "Upload", "Total", "Terakhir Terlihat"]}
                  rows={extra.customerSite.map((a) => [
                    <CustomerCell key="l" name={a.label} />, <Badge key="s" variant="outline" className="block max-w-full truncate text-left text-xs leading-tight" title={a.sub}>{a.sub}</Badge>,
                    a.sessions, formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes),
                    formatAlertTime(a.last, state?.now ?? a.last),
                  ])}
                  onRow={(i) => openCustomerSites(extra.customerSite[i].label, undefined, (extra.customerSite[i] as { customerId?: string }).customerId)} />}
              </SectionCard></div>
            </TabsContent>

            {/* TAB BARU: PROTOKOL */}
            <TabsContent value="protokol" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <SectionCard title="Protokol" desc="Porsi TCP/UDP/ICMP dari flow terpilih. Klik baris untuk rincian.">
                <SimpleTable empty="Belum ada data protokol."
                  head={["Protokol", "Aplikasi Contoh", "Sesi", "Download", "Upload", "Total", "Paket"]}
                  rows={extra.protocolAgg.map((a) => [
                    <Badge key="l" variant="secondary">{a.label}</Badge>, a.sub, a.sessions,
                    formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes), formatPacketCount(a.packets),
                  ])}
                  onRow={(i) => openAgg(`Rincian Protokol ${extra.protocolAgg[i].label}`, extra.protocolAgg[i])} />
              </SectionCard>
            </TabsContent>

            {/* TAB BARU: ROUTER */}
            <TabsContent value="router" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <SectionCard title="Router Pengirim Flow" desc="Agregat flow per router; status exporter rinci ada di tab Exporter. Klik baris untuk rincian.">
                <SimpleTable empty="Belum ada flow dari router mana pun."
                  head={["Router", "ID Router", "Sesi", "Download", "Upload", "Total", "Paket", "Terakhir"]}
                  rows={extra.routerAgg.map((a) => [
                    <span key="l" className="font-medium">{a.label}</span>, <span key="s" className="block truncate font-mono text-xs leading-tight" title={a.sub || "-"}>{a.sub || "-"}</span>,
                    a.sessions, formatDataVolume(a.download), formatDataVolume(a.upload), formatDataVolume(a.bytes), formatPacketCount(a.packets),
                    formatAlertTime(a.last, state?.now ?? a.last),
                  ])}
                  onRow={(i) => openAgg(`Rincian Router ${extra.routerAgg[i].label}`, extra.routerAgg[i])} />
              </SectionCard>
            </TabsContent>

            {/* TAB BARU: TOP TALKERS */}
            <TabsContent value="top" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <SectionCard title="Top Talkers" desc="Pemakai trafik terbesar (data yang sama dengan Ringkasan). Klik baris untuk rincian.">
                <SimpleTable empty="Belum ada top talker."
                  head={["Pelanggan", "Aplikasi Dominan", "Volume", "Throughput", "Sesi"]}
                  rows={view.topTalkers.map((t) => [
                    <CustomerCell key="l" name={t.customer?.name || "Belum terpetakan"} sub={[t.customer?.pppoeUsername, t.ip].filter(Boolean).join(" · ")} />,
                    t.topApp, formatDataVolume(t.bytes), formatBandwidthRate(t.throughputBps), t.flowCount,
                  ])}
                  onRow={(i) => { const t = view.topTalkers[i]; setDetail({ title: "Rincian Top Talker", rows: [
                    ["IP klien", t.ip], ["Pelanggan", t.customer?.name ?? "Belum terpetakan"],
                    ["PPPoE", t.customer?.pppoeUsername || "-"], ["ODP", t.customer?.odpName ?? "-"],
                    ["Aplikasi dominan", String(t.topApp)], ["Volume", formatDataVolume(t.bytes)],
                    ["Throughput", formatBandwidthRate(t.throughputBps)], ["Sesi", formatInteger(t.flowCount)],
                  ] }); }} />
              </SectionCard>
            </TabsContent>

            {/* TAB BARU: ANOMALI/DDoS */}
            <TabsContent value="anomali" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <div className="grid shrink-0 grid-cols-3 gap-1.5">
                <Kpi label="Flow Anomali" value={formatInteger(extra.anomalies.length)} sub="Dari evaluateFlowAnomaly + volume/laju paket" />
                <Kpi label="Terduga Target DDoS/Flood" value={formatInteger(extra.ddosSuspects.length)} sub="Tujuan menerima ≥50% paket dari ≥20 sesi" />
                <Kpi label="Sumber Tak Dikenal Ditolak" value={goHealth ? formatInteger(goHealth.unknownSources) : "tidak dapat dibaca"} sub="unknownSources collector Go" />
              </div>
              {extra.ddosSuspects.length > 0 && (
                <div className="h-40 shrink-0 sm:h-44"><SectionCard title="Terduga Target Flood/DDoS" desc="Satu IP tujuan mendominasi paket; verifikasi di MikroTik sebelum mitigasi. Klik untuk rincian.">
                  <SimpleTable empty="-" head={["IP Tujuan", "Kategori", "Sesi", "Total", "Paket"]}
                    rows={extra.ddosSuspects.map((a) => [<span key="l" className="font-mono text-xs">{a.label}</span>, a.sub, a.sessions, formatDataVolume(a.bytes), formatPacketCount(a.packets)])}
                    onRow={(i) => openAgg("Rincian Terduga Target DDoS", extra.ddosSuspects[i])} />
                </SectionCard></div>
              )}
              <div className="min-h-[25rem] flex-1"><SectionCard icon={ShieldAlert} title="Anomali Flow" desc="Klik baris untuk pop-up detail flow.">
                <SimpleTable empty="Tidak ada anomali pada rentang/saringan ini."
                  head={["Pelanggan", "Alasan", "Sesi", "Total", "Paket", "Terakhir"]}
                  rows={extra.anomalies.slice(0, 50).map((a) => [
                    <CustomerCell key="l" name={a.customer} sub={`${a.customerSub} · ${a.siteLabel}`} />,
                    <Badge key="s" variant="outline" className="line-clamp-2 break-words border-warning/50 bg-warning/10 text-left leading-tight text-warning" title={a.reason}>{a.reason}</Badge>,
                    1, formatDataVolume(a.f.bytes), formatPacketCount(a.f.packets), formatAlertTime(a.f.endedAt, state?.now ?? a.f.endedAt),
                  ])}
                  onRow={(i) => setSelected(extra.anomalies[i].f)} />
              </SectionCard></div>
            </TabsContent>

            {/* TAB BARU: AUDIT KEAMANAN */}
            <TabsContent value="audit" className="data-[state=inactive]:hidden flex min-h-0 flex-1 flex-col gap-1.5 overflow-hidden outline-none">
              <div className="grid shrink-0 grid-cols-3 gap-1.5">
                <Kpi label="Temuan Audit" value={formatInteger(extra.audit.length)} sub="Port sensitif, volume besar, Situs 18+" />
                <Kpi label="Sumber Tak Dikenal Ditolak" value={goHealth ? formatInteger(goHealth.unknownSources) : "tidak dapat dibaca"} sub="IP publik asing tetap ditolak collector" />
                <Kpi label="Exporter Tidak Aktif" value={formatInteger(view.exporters.filter((e) => e.status !== "active").length)} sub={`Dari ${view.exporters.length} exporter terdaftar`} />
              </div>
              <div className="min-h-[25rem] flex-1"><SectionCard icon={ShieldCheck} title="Audit Keamanan Flow" desc="Sesi port sensitif/volume besar dari data flow existing. Klik baris untuk pop-up detail flow.">
                <SimpleTable empty="Tidak ada temuan audit pada rentang/saringan ini."
                  head={["Pelanggan", "Temuan", "Sesi", "Total", "Paket", "Terakhir"]}
                  rows={extra.audit.slice(0, 50).map((a) => [
                    <CustomerCell key="l" name={a.customer} sub={`${a.customerSub} · ${a.siteLabel}`} />,
                    <span key="s" className="line-clamp-2 text-xs leading-tight" title={`${a.reason} — ${a.advice}`}><Badge variant="outline" className="mr-1">{a.severity}</Badge>{a.reason} — {a.advice}</span>,
                    1, formatDataVolume(a.f.bytes), formatPacketCount(a.f.packets), formatAlertTime(a.f.endedAt, state?.now ?? a.f.endedAt),
                  ])}
                  onRow={(i) => setSelected(extra.audit[i].f)} />
              </SectionCard></div>
            </TabsContent>
          </>
        )}
      </Tabs>

      <Dialog open={infoTab !== null} onOpenChange={(open) => !open && setInfoTab(null)}>
        <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto rounded-2xl sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{infoTab ? `Tab ${infoTab.label}` : ""}</DialogTitle>
            <DialogDescription>Rincian penjelasan tab NetFlow ini.</DialogDescription>
          </DialogHeader>
          <p className="text-sm leading-relaxed text-muted-foreground">{infoTab?.info}</p>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setInfoTab(null)}>Tutup</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={detail !== null} onOpenChange={(open) => !open && setDetail(null)}>
        <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto rounded-2xl sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{detail?.title}</DialogTitle>
            <DialogDescription>Rincian dari data flow yang sudah dimuat.</DialogDescription>
          </DialogHeader>
          <dl className="max-h-[60vh] overflow-y-auto">
            {detail?.rows.map(([label, value], i) => (
              <div key={`${label}-${i}`} className="grid grid-cols-[7rem_minmax(0,1fr)] gap-2 border-t py-1.5 text-sm first:border-t-0 sm:grid-cols-[10rem_minmax(0,1fr)]">
                <dt className="break-words text-muted-foreground" title={label}>{label}</dt>
                <dd className="min-w-0 break-words" title={value}>{value}</dd>
              </div>
            ))}
          </dl>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setDetail(null)}>Tutup</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <NetflowDetailDialog
        flow={selected}
        now={state?.now ?? 0}
        onClose={() => setSelected(null)}
      />
    </div>
  );
}
