"use client";

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import {
  ArrowLeftRight,
  ArrowRight,
  Check,
  Circle,
  CircleAlert,
  Database,
  FileText,
  History,
  Info,
  Pencil,
  Receipt,
  RefreshCw,
  Scale,
  Target,
  TrendingDown,
  TrendingUp,
  Trophy,
  Plus,
  Trash2,
  Wrench,
  TriangleAlert,
  Upload,
  Users,
  Wallet,
  type LucideIcon,
} from "lucide-react";
import { backendGet } from "@/lib/dashboard/backend-api";
import { MetricCard, type MetricTone } from "@/components/dashboard/metric-card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";

type Row = {
  no: number;
  kodeInvoice: string;
  idPelanggan: string;
  nama: string;
  tagihan: number;
  dpp: number;
  ppn: number;
  bhpUso: number;
  status?: string;
  terkumpul?: number;
  sisa?: number;
  kasirTagihan?: number;
  selisih?: number;
  diSistem?: boolean;
};
type Audit = {
  month: string;
  version: number;
  note: string;
  by: string;
  at: string;
  rows: Row[];
  rowCount: number;
  gross: number;
  ppn: number;
  bhpUso: number;
  otherTax: number;
  netMitra: number;
  collected: number;
  uncollected: number;
  activeMatched: number;
  activeUnbilled: string[];
  kasirGross: number;
  kasirDiff: number;
  activeTotal?: number;
  invoiceNoActive?: string[];
  nominalDiffCount?: number;
  nominalDiffTotal?: number;
  systemGross?: number;
  systemCount?: number;
  fileName?: string;
  fileSize?: number;
};
type Expense = { id: number; month: string; category: string; name: string; amount: number; recurring: boolean; note: string; active: boolean; source: string };
type KasirSync = { month: string; source: string; syncedAt: string; kasirGross: number; kasirCount: number; kasirCollected: number; kasirUncollected: number; scannerGross: number; overlapGross: number; addedGross: number; addedCount: number; addedCollected: number; totalGrossAfter: number; totalCollectedAfter: number; kasirPajak: number; kasirBhpUso: number; kasirExpenseTotal: number; kasirAlat: number; kasirLainnya: number; diffGross: number };
type ExpenseSummary = { month: string; items: Expense[]; autoItems: Expense[]; pajak: number; bhp: number; uso: number; alat: number; lainnya: number; total: number; extraDeduct: number; netFixed: number; gross: number; netMitra: number; marginFixed: number; kasir?: KasirSync };
const EXP_CATS: { key: string; label: string; cls: string }[] = [
  { key: "pajak", label: "Pajak", cls: "bg-warning" },
  { key: "bhp", label: "BHP", cls: "bg-primary" },
  { key: "uso", label: "USO", cls: "bg-chart-2" },
  { key: "alat", label: "Alat", cls: "bg-destructive" },
  { key: "lainnya", label: "Lainnya", cls: "bg-muted-foreground" },
];
const catLabel = (k: string) => EXP_CATS.find((c) => c.key === k)?.label || k;
type ImportStage = "mengunggah" | "membaca" | "mencocokkan" | "menyimpan" | "selesai" | "gagal";
type ImportJob = {
  jobId?: string;
  stage: ImportStage;
  percent: number;
  rowsRead: number;
  fileName: string;
  fileSize: number;
  message: string;
  error?: string;
  audit?: Audit;
};
const STAGES: { key: ImportStage; label: string }[] = [
  { key: "mengunggah", label: "Mengunggah" },
  { key: "membaca", label: "Membaca PDF" },
  { key: "mencocokkan", label: "Mencocokkan Kasir" },
  { key: "menyimpan", label: "Simpan database" },
  { key: "selesai", label: "Selesai" },
];
const fmtSize = (n: number) =>
  n >= 1024 * 1024 ? `${(n / 1024 / 1024).toFixed(1).replace(".", ",")} MB` : `${Math.max(1, Math.round(n / 1024))} KB`;
type Acc = { month: string; gross: number; net: number; collected?: number; ppn?: number; bhpUso?: number; kasirGross?: number; rowCount?: number };

const rp = (n: number) => "Rp" + Math.round(n || 0).toLocaleString("id-ID");
const rpShort = (n: number) => {
  const v = Math.abs(n || 0);
  const sign = n < 0 ? "−" : "";
  if (v >= 1_000_000) return `${sign}Rp${(v / 1_000_000).toFixed(1).replace(".", ",")} jt`;
  if (v >= 1_000) return `${sign}Rp${Math.round(v / 1_000)} rb`;
  return sign + rp(v);
};
const pct1 = (n: number) => `${n.toFixed(1).replace(".", ",")}%`;
const monthShort = (m: string) => {
  const names = ["Jan","Feb","Mar","Apr","Mei","Jun","Jul","Agu","Sep","Okt","Nov","Des"];
  const mm = Number(m.slice(5, 7));
  return `${names[mm - 1] || m} ${m.slice(2, 4)}`;
};

// Audit kosong: kartu + grafik tetap tampil (Rp0) sebelum ada hasil impor.
const emptyAudit = (month: string): Audit => ({
  month,
  version: 0,
  note: "",
  by: "",
  at: "",
  rows: [],
  rowCount: 0,
  gross: 0,
  ppn: 0,
  bhpUso: 0,
  otherTax: 0,
  netMitra: 0,
  collected: 0,
  uncollected: 0,
  activeMatched: 0,
  activeUnbilled: [],
  kasirGross: 0,
  kasirDiff: 0,
});

// Tab berwarna satu bar: tiap tab ikon + warna aksen sendiri, aktif terisi.
// Warna tab 100% token aplikasi. Teks di atas warna terisi memakai
// text-background: di terang token semantik gelap, di gelap token semantik
// terang, jadi kontrasnya sinkron dua mode tanpa warna hard-coded.
const TABS: { label: string; short: string; icon: LucideIcon; active: string; idleIcon: string }[] = [
  { label: "Hasil Scanner", short: "Hasil", icon: FileText, active: "data-[state=active]:bg-primary data-[state=active]:text-primary-foreground", idleIcon: "text-primary" },
  { label: "Impor PDF", short: "Impor", icon: Upload, active: "data-[state=active]:bg-chart-2 data-[state=active]:text-background", idleIcon: "text-chart-2" },
  { label: "Perbandingan", short: "Banding", icon: ArrowLeftRight, active: "data-[state=active]:bg-chart-2 data-[state=active]:text-background", idleIcon: "text-chart-2" },
  { label: "Selisih & Potongan", short: "Selisih", icon: Scale, active: "data-[state=active]:bg-warning data-[state=active]:text-background", idleIcon: "text-warning" },
  { label: "Pendapatan", short: "Pendapatan", icon: TrendingUp, active: "data-[state=active]:bg-success data-[state=active]:text-background", idleIcon: "text-success" },
  { label: "Pengeluaran Tetap", short: "Pengeluaran", icon: Wallet, active: "data-[state=active]:bg-destructive data-[state=active]:text-background", idleIcon: "text-destructive" },
  { label: "Revisi CS", short: "Revisi", icon: History, active: "data-[state=active]:bg-destructive data-[state=active]:text-background", idleIcon: "text-destructive" },
];

// Kartu angka memakai MetricCard aplikasi (sama Dashboard), bukan kartu
// buatan sendiri: token warna, radius, bayangan, dan transisi hover persis.
function StatCard({
  label,
  value,
  sub,
  icon,
  tone = "neutral",
  onClick,
}: {
  label: string;
  value: string;
  sub: string;
  icon: LucideIcon;
  tone?: MetricTone;
  onClick?: () => void;
}) {
  return (
    <MetricCard
      label={label}
      value={value}
      hint={sub}
      Icon={icon}
      tone={tone}
      onClick={onClick}
      role={onClick ? "button" : undefined}
      tabIndex={onClick ? 0 : undefined}
      onKeyDown={
        onClick
          ? (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                onClick();
              }
            }
          : undefined
      }
      className={`min-w-0 w-full px-3 max-sm:[&_p:nth-of-type(2)]:text-[15px] max-sm:[&_p:nth-of-type(2)]:leading-tight sm:px-4 ${onClick ? "cursor-pointer" : ""}`}
    />
  );
}

// Kartu grafik memakai Card aplikasi.
function ChartCard({
  title,
  info,
  onInfo,
  children,
  className = "",
}: {
  title: string;
  info: string;
  onInfo: (title: string, body: string) => void;
  children: ReactNode;
  className?: string;
}) {
  return (
    <Card className={`flex min-h-0 min-w-0 flex-col py-3 shadow-2xs ${className}`}>
      <CardContent className="flex min-h-0 flex-1 flex-col px-4">
        <div className="flex items-center justify-between gap-2">
          <b className="text-sm">{title}</b>
          <button
            type="button"
            aria-label={`Penjelasan ${title}`}
            onClick={() => onInfo(title, info)}
            className="rounded-full p-1 text-muted-foreground transition hover:bg-muted hover:text-foreground"
          >
            <Info className="size-4" aria-hidden />
          </button>
        </div>
        {children}
      </CardContent>
    </Card>
  );
}

export default function ScannerAuditInvoicePage() {
  const [tab, setTab] = useState(0);
  const [month, setMonth] = useState(() => new Date().toISOString().slice(0, 7));
  const [audit, setAudit] = useState<Audit | null>(null);
  const [history, setHistory] = useState<Audit[]>([]);
  const [acc, setAcc] = useState<Acc[]>([]);
  const [exp, setExp] = useState<ExpenseSummary | null>(null);
  const [expForm, setExpForm] = useState<{ id: number; category: string; name: string; amount: string; recurring: boolean; note: string }>({ id: 0, category: "alat", name: "", amount: "", recurring: true, note: "" });
  const [expBusy, setExpBusy] = useState(false);
  const [popup, setPopup] = useState<{ title: string; body: string } | null>(null);
  const [msg, setMsg] = useState<{ text: string; ok: boolean } | null>(null);
  const [loading, setLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [job, setJob] = useState<ImportJob | null>(null);
  const [dragging, setDragging] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);

  // Auth pola aplikasi: backendGet memakai tiket realtime (POST
  // /api/realtime/ticket) ke backend Go, bukan token manual.
  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [a, h, ac, ex] = await Promise.all([
        backendGet<Audit | null>("/api/v1/scanner", { month }),
        backendGet<Audit[] | null>("/api/v1/scanner/history", { month }),
        backendGet<Acc[] | null>("/api/v1/scanner/accumulation"),
        backendGet<ExpenseSummary | null>("/api/v1/scanner/expenses", { month }).catch(() => null),
      ]);
      setAudit(a);
      setHistory(h || []);
      setAcc(ac || []);
      setExp(ex);
    } catch (e) {
      setMsg({ text: e instanceof Error ? e.message : "Gagal memuat", ok: false });
    } finally {
      setLoading(false);
    }
  }, [month]);
  useEffect(() => {
    load();
  }, [load]);

  async function expenseMutate(method: string, path: string, body?: unknown) {
    const attempt = async () => {
      const t = await fetch("/api/realtime/ticket", { method: "POST" });
      const tj = await t.json().catch(() => ({}));
      const ticket = tj?.data as { token?: string; apiUrl?: string } | undefined;
      if (!t.ok || !ticket?.token || !ticket?.apiUrl) throw new Error("Tiket backend tidak bisa diterbitkan. Masuk ulang lalu coba lagi.");
      return fetch(`${ticket.apiUrl}${path}`, {
        method,
        headers: { Authorization: `Bearer ${ticket.token}`, "Content-Type": "application/json" },
        body: body ? JSON.stringify(body) : undefined,
      });
    };
    let res = await attempt();
    if (res.status === 401) res = await attempt();
    const json = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(json?.error || `Server menjawab HTTP ${res.status}.`);
    return json?.data;
  }
  async function saveExpense() {
    const amount = Number(expForm.amount.replace(/[^0-9]/g, ""));
    if (!expForm.name.trim() || !(amount > 0)) {
      setMsg({ text: "Isi nama pengeluaran dan nominal lebih dari Rp0 dulu.", ok: false });
      return;
    }
    setExpBusy(true);
    try {
      const body = { month, category: expForm.category, name: expForm.name.trim(), amount, recurring: expForm.recurring, note: expForm.note.trim(), active: true };
      if (expForm.id) await expenseMutate("PUT", `/api/v1/scanner/expenses/${expForm.id}`, body);
      else await expenseMutate("POST", "/api/v1/scanner/expenses", body);
      setExpForm({ id: 0, category: "alat", name: "", amount: "", recurring: true, note: "" });
      setMsg({ text: "Pengeluaran tersimpan di database.", ok: true });
      load();
    } catch (e) {
      setMsg({ text: e instanceof Error ? e.message : "Gagal menyimpan pengeluaran", ok: false });
    } finally {
      setExpBusy(false);
    }
  }
  async function deleteExpense(e: Expense) {
    if (!window.confirm(`Hapus pengeluaran "${e.name}" ${rp(e.amount)}?`)) return;
    setExpBusy(true);
    try {
      await expenseMutate("DELETE", `/api/v1/scanner/expenses/${e.id}`);
      setMsg({ text: "Pengeluaran dihapus dari database.", ok: true });
      load();
    } catch (err) {
      setMsg({ text: err instanceof Error ? err.message : "Gagal menghapus", ok: false });
    } finally {
      setExpBusy(false);
    }
  }

  async function syncKasir() {
    setExpBusy(true);
    try {
      const sum = await expenseMutate("POST", `/api/v1/scanner/kasir-sync?month=${month}`);
      if (sum) setExp(sum as ExpenseSummary);
      setMsg({ text: "Data Kasir sudah ditambahkan ke Pendapatan + Pengeluaran, anti-dobel.", ok: true });
    } catch (e) {
      setMsg({ text: e instanceof Error ? e.message : "Gagal menyamakan Kasir", ok: false });
    } finally { setExpBusy(false); }
  }
  async function importPdf(file: File, note: string) {
    const failLocal = (text: string) => {
      setJob({ stage: "gagal", percent: 0, rowsRead: 0, fileName: file.name, fileSize: file.size, message: text, error: text });
      setMsg({ text, ok: false });
    };
    if (file.size === 0) return failLocal("File kosong, tidak ada isi PDF yang bisa dibaca. Pilih file PDF invoice CS/Admin yang benar.");
    if (file.size > 20 * 1024 * 1024)
      return failLocal(`File ${file.name} terlalu besar (${fmtSize(file.size)}), maksimal 20 MB. Kompres/ekspor ulang PDF invoice lalu coba lagi.`);
    if (!/\.pdf$/i.test(file.name) && file.type !== "application/pdf")
      return failLocal("File ini bukan PDF. Impor PDF invoice CS/Admin, bukan foto/Excel/Word.");
    setImporting(true);
    setMsg(null);
    setJob({ stage: "mengunggah", percent: 0, rowsRead: 0, fileName: file.name, fileSize: file.size, message: "Mengunggah file ke server…" });
    try {
      const fd = new FormData();
      fd.append("file", file);
      fd.append("month", month);
      fd.append("note", note);
      fd.append("by", "CS");
      fd.append("filename", file.name);
      // Unggah multipart pakai XHR supaya persen mengunggah nyata dari
      // browser; tiket realtime sama pola backendGet, coba ulang bila 401.
      const attempt = async (): Promise<{ status: number; json: { data?: { jobId?: string }; error?: string } }> => {
        const t = await fetch("/api/realtime/ticket", { method: "POST" });
        const tj = await t.json().catch(() => ({}));
        const ticket = tj?.data as { token?: string; apiUrl?: string } | undefined;
        if (!t.ok || !ticket?.token || !ticket?.apiUrl) throw new Error("Tiket backend tidak bisa diterbitkan. Masuk ulang lalu coba lagi.");
        return new Promise((resolve, reject) => {
          const xhr = new XMLHttpRequest();
          xhr.open("POST", `${ticket.apiUrl}/api/v1/scanner/import`);
          xhr.setRequestHeader("Authorization", `Bearer ${ticket.token}`);
          xhr.upload.onprogress = (e) => {
            if (e.lengthComputable)
              setJob((j) => (j ? { ...j, stage: "mengunggah", percent: Math.min(10, Math.round((e.loaded / e.total) * 10)), message: `Mengunggah file ke server… ${fmtSize(e.loaded)} dari ${fmtSize(e.total)}` } : j));
          };
          xhr.onload = () => {
            let json = {};
            try { json = JSON.parse(xhr.responseText); } catch { /* kosong */ }
            resolve({ status: xhr.status, json });
          };
          xhr.onerror = () => reject(new Error("Unggahan putus di tengah jalan. Cek koneksi lalu unggah ulang."));
          xhr.send(fd);
        });
      };
      let res = await attempt();
      if (res.status === 401) res = await attempt();
      if (res.status === 401) throw new Error("Sesi/tiket backend ditolak (401). Masuk ulang lalu impor lagi.");
      if (res.status < 200 || res.status >= 300 || !res.json.data?.jobId) {
        failLocal(res.json.error || `Impor ditolak server (HTTP ${res.status}).`);
        return;
      }
      const jobId = res.json.data.jobId;
      setJob((j) => (j ? { ...j, jobId, stage: "membaca", percent: Math.max(j.percent, 10), message: "File diterima server, mulai membaca isi PDF" } : j));
      // Polling progres nyata dari backend sampai selesai/gagal.
      let misses = 0;
      for (let i = 0; i < 450; i++) {
        await new Promise((r) => setTimeout(r, 400));
        let st: ImportJob;
        try {
          st = await backendGet<ImportJob>("/api/v1/scanner/import/status", { id: jobId });
          misses = 0;
        } catch {
          if (++misses >= 8) throw new Error("Status impor tidak bisa dibaca dari server. Hasil yang sudah tersimpan tetap ada; muat ulang halaman untuk melihatnya.");
          continue;
        }
        setJob(st);
        if (st.stage === "gagal") {
          setMsg({ text: st.error || st.message || "Impor gagal", ok: false });
          return;
        }
        if (st.stage === "selesai" && st.audit) {
          setAudit(st.audit);
          setMsg({ text: `Terbaca ${st.audit.rowCount} baris · tersimpan database versi v${st.audit.version}`, ok: true });
          load();
          return;
        }
      }
      throw new Error("Impor terlalu lama tanpa kabar dari server. Muat ulang halaman; hasil tersimpan tetap tampil dari database.");
    } catch (e) {
      failLocal(e instanceof Error ? e.message : "Impor gagal");
    } finally {
      setImporting(false);
      if (fileRef.current) fileRef.current.value = "";
    }
  }

  const has = audit !== null;
  const a = audit ?? emptyAudit(month);
  const pct = a.gross ? Math.round((a.collected / a.gross) * 100) : 0;
  const maxAcc = Math.max(1, ...acc.map((x) => x.gross));
  // Laba bersih & untung/rugi: semua turunan angka real audit + akumulasi
  // scanner_audits (versi terakhir tiap bulan), tanpa angka karangan.
  const margin = a.gross ? (a.netMitra / a.gross) * 100 : 0;
  const sortedAcc = [...acc].sort((x, y) => x.month.localeCompare(y.month));
  const prevAcc = [...sortedAcc].reverse().find((x) => x.month < a.month) || null;
  const deltaNet = prevAcc ? a.netMitra - prevAcc.net : 0;
  const deltaNetPct = prevAcc?.net ? (deltaNet / prevAcc.net) * 100 : 0;
  const pusatLain = Math.max(0, a.gross - a.ppn - a.bhpUso - a.otherTax - a.netMitra);
  const expTotal = exp?.total ?? a.ppn + a.bhpUso;
  const netFixed = exp?.netFixed ?? a.netMitra;
  const marginFixed = exp?.marginFixed ?? margin;
  const expParts: [string, number, string][] = [
    ["Pajak", exp?.pajak ?? a.ppn, "bg-warning"],
    ["BHP", exp?.bhp ?? a.bhpUso, "bg-primary"],
    ["USO", exp?.uso ?? 0, "bg-chart-2"],
    ["Alat", exp?.alat ?? 0, "bg-destructive"],
    ["Lainnya", exp?.lainnya ?? 0, "bg-muted-foreground"],
  ];
  const diffRows = a.rows.filter((r) => (r.selisih ?? 0) !== 0);
  const topRows = [...a.rows].sort((x, y) => y.tagihan - x.tagihan).slice(0, 5);
  const maxTop = Math.max(1, ...topRows.map((r) => r.tagihan));
  let cumGross = 0;
  let cumNet = 0;
  const cumAcc = sortedAcc.map((x) => ({ month: x.month, gross: (cumGross += x.gross), net: (cumNet += x.net) }));
  const maxCum = Math.max(1, ...cumAcc.map((x) => x.gross));
  const trendPts = (key: "gross" | "net") =>
    sortedAcc
      .map((x, i) => `${sortedAcc.length === 1 ? 50 : 6 + (i * 88) / (sortedAcc.length - 1)},${52 - (x[key] / maxAcc) * 44}`)
      .join(" ");
  const showPopup = (title: string, body: string) => setPopup({ title, body });
  const emptyNote = has ? null : (
    <div className="flex flex-wrap items-center gap-3 rounded-lg border border-primary/30 bg-primary/5 p-3 text-sm">
      <span className="rounded-md bg-primary p-2 text-primary-foreground">
        <FileText className="size-4" aria-hidden />
      </span>
      <span className="min-w-0 flex-1">
        <b>Belum ada hasil scanner bulan ini.</b>{" "}
        <span className="text-muted-foreground">Angka di bawah masih Rp0 — impor PDF invoice CS/Admin untuk mulai audit.</span>
      </span>
      <button
        type="button"
        onClick={() => setTab(1)}
        className="inline-flex items-center gap-1.5 rounded-md bg-primary px-3.5 py-2 font-bold text-primary-foreground shadow-xs transition hover:opacity-90"
      >
        <Upload className="size-4" aria-hidden /> Impor PDF
      </button>
    </div>
  );

  // No scroller halaman: tinggi dikunci satu layar (HP dikurangi header
  // aplikasi + padding main, lg hanya padding main). Daftar panjang
  // scroll di dalam kartunya sendiri.
  return (
    <div className="noc-page gap-3 overflow-hidden text-foreground">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight sm:text-2xl">Scanner Audit Invoice</h1>
          <p className="hidden text-sm text-muted-foreground sm:block">
            Audit invoice Mitra dari PDF CS/Admin, dicocokkan ke Kasir dan pendapatan bersih mitra.
          </p>
        </div>
        <Button type="button" onClick={() => setTab(1)} className="hidden sm:inline-flex">
          <Upload className="size-4" aria-hidden /> Impor PDF CS/Admin
        </Button>
      </div>

      <Tabs value={String(tab)} onValueChange={(v) => setTab(Number(v))}>
        <TabsList className="grid w-full grid-cols-4 gap-1 max-sm:group-data-[orientation=horizontal]/tabs:h-auto sm:flex sm:justify-start">
          {TABS.map((t, i) => {
            const Icon = t.icon;
            return (
              <TabsTrigger key={t.label} value={String(i)} className={`min-w-0 gap-1 px-1.5 text-xs max-sm:h-9 sm:shrink-0 sm:gap-1.5 sm:px-3 sm:text-sm ${t.active}`}>
                <Icon className={`size-3.5 shrink-0 sm:size-4 ${tab === i ? "" : t.idleIcon}`} aria-hidden />
                <span className="truncate sm:hidden">{t.short}</span>
                <span className="hidden sm:inline">{t.label}</span>
              </TabsTrigger>
            );
          })}
        </TabsList>
      </Tabs>

      <div className="flex shrink-0 flex-wrap items-center gap-2 sm:gap-3">
        <label className="flex items-center gap-2 text-sm">
          Bulan
          <input
            type="month"
            value={month}
            onChange={(e) => setMonth(e.target.value)}
            className="rounded-md border bg-card px-2.5 py-1.5 text-foreground dark:[color-scheme:dark]"
          />
        </label>
        <span className="hidden text-xs text-muted-foreground sm:inline">Backend Go · sinkron Kasir super admin</span>
        {loading && (
          <span className="inline-flex items-center gap-1.5 text-sm text-muted-foreground">
            <RefreshCw className="size-4 animate-spin" aria-hidden /> Memuat…
          </span>
        )}
        {msg && (
          <span
            className={`inline-flex items-center gap-1.5 text-sm font-semibold ${
              msg.ok ? "text-success" : "text-destructive"
            }`}
          >
            {msg.ok ? <Check className="size-4" aria-hidden /> : <TriangleAlert className="size-4" aria-hidden />}
            {msg.text}
          </span>
        )}
      </div>

      {tab === 0 && (
        <div key="tab-hasil" className="flex min-h-0 flex-1 flex-col gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none">
          {emptyNote}
          {has && (
            <div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1 font-semibold text-success">
                <Database className="size-3.5" aria-hidden /> Tersimpan di database · versi v{a.version}
              </span>
              {a.fileName && <span className="min-w-0 truncate">{a.fileName}{a.fileSize ? ` · ${fmtSize(a.fileSize)}` : ""}</span>}
              <span>oleh {a.by || "CS"}{a.at ? ` · ${new Date(a.at).toLocaleString("id-ID")}` : ""}</span>
            </div>
          )}
          <div className="grid shrink-0 grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
            <StatCard label="Invoice admin" value={rp(a.gross)} sub={has ? `${a.rowCount} baris terbaca` : "belum ada impor"} icon={FileText} tone="neutral" onClick={() => showPopup("Invoice admin", has ? `${a.rowCount} baris · ${rp(a.gross)} · versi v${a.version}` : "Belum ada hasil scanner bulan ini. Impor PDF invoice CS/Admin dulu.")} />
            <StatCard label="Terkumpul real" value={rp(a.collected)} sub="masuk rekening" icon={Wallet} tone="success" onClick={() => showPopup("Terkumpul real", rp(a.collected))} />
            <StatCard label="Belum terkumpul" value={rp(a.uncollected)} sub={a.month} icon={CircleAlert} tone="danger" onClick={() => showPopup("Belum terkumpul", rp(a.uncollected))} />
            <StatCard label="Bersih Mitra Jefri" value={rp(a.netMitra)} sub="hak mitra" icon={TrendingUp} tone="neutral" onClick={() => showPopup("Bersih Mitra Jefri", `Kotor ${rp(a.gross)} → bersih ${rp(a.netMitra)}`)} />
          </div>
          <div className="grid min-h-0 flex-1 gap-3 lg:grid-cols-2">
            <ChartCard title="Terkumpul vs belum" info="Donat menunjukkan porsi tagihan invoice admin yang sudah terkumpul real masuk rekening dibanding yang belum terkumpul bulan ini." onInfo={showPopup}>
              <div className="mt-2 flex items-center gap-5">
                <svg viewBox="0 0 42 42" role="img" aria-label={`Terkumpul ${pct}%`} className="size-20 shrink-0 sm:size-36">
                  <circle cx="21" cy="21" r="15.9" fill="none" stroke="var(--destructive)" strokeOpacity="0.35" strokeWidth="7" />
                  <circle cx="21" cy="21" r="15.9" fill="none" stroke="var(--success)" strokeWidth="7" strokeLinecap="round" strokeDasharray={`${pct} ${100 - pct}`} strokeDashoffset="25" className="transition-all duration-700 motion-reduce:transition-none" />
                  <text x="21" y="23.5" textAnchor="middle" fontSize="8" fontWeight="800" fill="var(--success)">{pct}%</text>
                </svg>
                <div className="space-y-2 text-sm">
                  <div className="flex items-center gap-2">
                    <span className="size-3 rounded-full bg-success" aria-hidden />
                    <span>Terkumpul</span>
                    <b className="tabular-nums">{rp(a.collected)}</b>
                  </div>
                  <div className="flex items-center gap-2">
                    <span className="size-3 rounded-full bg-destructive" aria-hidden />
                    <span>Belum</span>
                    <b className="tabular-nums">{rp(a.uncollected)}</b>
                  </div>
                  {!has && <p className="text-muted-foreground">Impor PDF untuk mengisi grafik ini.</p>}
                </div>
              </div>
              {has && (
                <div className="mt-3 flex min-h-0 flex-1 flex-col border-t pt-3">
                  <div className="mb-2 flex max-w-full flex-wrap gap-2">
                    <Badge className="bg-success text-background">
                      Terkumpul {a.rows.filter((r) => r.status === "terkumpul").length} baris ·{" "}
                      {rp(a.rows.filter((r) => r.status === "terkumpul").reduce((t, r) => t + (r.terkumpul || r.tagihan || 0), 0))}
                    </Badge>
                    {a.rows.some((r) => r.status === "sebagian") && (
                      <Badge className="bg-warning text-background">
                        Sebagian {a.rows.filter((r) => r.status === "sebagian").length} baris ·{" "}
                        {rp(a.rows.filter((r) => r.status === "sebagian").reduce((t, r) => t + (r.terkumpul || 0), 0))}
                      </Badge>
                    )}
                    <Badge variant="destructive" className="text-background">
                      Belum {a.rows.filter((r) => r.status !== "terkumpul" && r.status !== "sebagian").length} baris ·{" "}
                      {rp(a.rows.filter((r) => r.status !== "terkumpul" && r.status !== "sebagian").reduce((t, r) => t + (r.sisa ?? r.tagihan ?? 0), 0))}
                    </Badge>
                  </div>
                  {a.collected !==
                    a.rows
                      .filter((r) => r.status === "terkumpul" || r.status === "sebagian")
                      .reduce((t, r) => t + (r.terkumpul || 0), 0) && (
                    <p className="mb-2 text-xs text-muted-foreground">
                      Total terkumpul real Kasir {rp(a.collected)} · belum {rp(a.uncollected)}. Badge
                      per baris baru memetakan{" "}
                      {rp(
                        a.rows
                          .filter((r) => r.status === "terkumpul" || r.status === "sebagian")
                          .reduce((t, r) => t + (r.terkumpul || 0), 0),
                      )}{" "}
                      ke baris invoice; sisanya belum cocok ID/nama baris dengan Kasir.
                    </p>
                  )}
                  <div className="flex min-h-0 flex-1 flex-col overflow-auto">
                    {a.rows.map((r) => (
                      <div key={r.kodeInvoice} className="flex items-center gap-2.5 border-b py-2 text-sm last:border-0">
                        <b className="min-w-0 flex-1 truncate" title={`${r.nama} · ${r.kodeInvoice}`}>{r.nama}</b>
                        <span className="shrink-0 tabular-nums">{rp(r.tagihan)}</span>
                        <Badge className={r.status === "terkumpul" ? "bg-success text-background" : r.status === "sebagian" ? "bg-warning text-background" : "bg-destructive text-background"}>
                          {r.status === "terkumpul" ? "Terkumpul" : r.status === "sebagian" ? `Sebagian ${rp(r.terkumpul || 0)}` : "Belum"}
                        </Badge>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </ChartCard>
            <ChartCard title="Baris invoice" info="Semua baris invoice terbaca dari PDF CS/Admin, scroll di dalam kartu ini. Klik nama pelanggan untuk rincian DPP, PPN, dan BHP/USO per baris." onInfo={showPopup} className="hidden lg:flex">
              <div className="min-h-0 flex-1 overflow-auto">
              {a.rows.map((r) => (
                <button
                  key={r.kodeInvoice}
                  type="button"
                  onClick={() => showPopup(r.nama, `${r.kodeInvoice} · ID ${r.idPelanggan} · ${rp(r.tagihan)} · DPP ${rp(r.dpp)} · PPN ${rp(r.ppn)} · BHP/USO ${rp(r.bhpUso)}`)}
                  className="block w-full border-b py-2 text-left last:border-0"
                >
                  <div className="flex justify-between gap-2 text-sm">
                    <b className="min-w-0 truncate">{r.nama}</b>
                    <span className="shrink-0 tabular-nums">{rp(r.tagihan)}</span>
                  </div>
                  <div className="mt-1 h-2.5 rounded-full bg-muted">
                    <div className={`h-2.5 rounded-full transition-all duration-500 motion-reduce:transition-none ${r.status === "terkumpul" ? "bg-success" : r.status === "sebagian" ? "bg-warning" : "bg-destructive"}`} style={{ width: `${Math.min(100, (r.tagihan / 500000) * 100)}%` }} />
                  </div>
                </button>
              ))}
              {!a.rows.length && (
                <p className="mt-2 text-sm text-muted-foreground">
                  Belum ada baris invoice. Impor PDF di tab Impor PDF, baris terbaca tampil di sini.
                </p>
              )}
              </div>
            </ChartCard>
          </div>
        </div>
      )}

      {tab === 1 && (
        <div className="grid min-h-0 flex-1 gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none lg:grid-cols-2">
          <div className="flex min-h-0 flex-col gap-3">
            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragging(true);
              }}
              onDragLeave={() => setDragging(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragging(false);
                const f = e.dataTransfer.files[0];
                if (f) importPdf(f, "Impor PDF Invoice Mitra");
              }}
              className={`flex min-h-0 flex-1 flex-col items-center justify-center rounded-lg border-2 border-dashed p-4 text-center shadow-xs transition sm:p-6 ${
                dragging ? "border-primary bg-primary/10" : "border-primary/50 bg-card"
              }`}
            >
              <span className="mx-auto inline-flex rounded-lg bg-primary p-3 text-primary-foreground shadow-xs sm:p-4">
                <FileText className="size-8 sm:size-10" aria-hidden />
              </span>
              <p className="mt-3 font-bold">Tarik PDF invoice CS/Admin ke sini</p>
              <p className="text-sm text-muted-foreground">atau klik untuk pilih file · maks 20 MB · backend Go membaca kolom + tabel</p>
              <input
                ref={fileRef}
                type="file"
                accept="application/pdf"
                className="hidden"
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  if (f) importPdf(f, "Impor PDF Invoice Mitra");
                }}
              />
              <button
                type="button"
                disabled={importing}
                onClick={() => fileRef.current?.click()}
                className="mt-4 inline-flex items-center gap-2 rounded-md bg-primary px-5 py-2.5 font-bold text-primary-foreground shadow-xs transition hover:opacity-90 disabled:opacity-60"
              >
                {importing ? <RefreshCw className="size-4 animate-spin" aria-hidden /> : <Upload className="size-4" aria-hidden />}
                {importing ? "Memproses…" : "Impor & Scan"}
              </button>
            </div>
            {job && (
              <div className="shrink-0 rounded-lg border bg-card p-3 text-card-foreground shadow-xs sm:p-4" aria-live="polite">
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <b className="block truncate text-sm" title={job.fileName}>{job.fileName}</b>
                    <span className="text-xs text-muted-foreground">
                      {fmtSize(job.fileSize)} · {job.rowsRead} baris terbaca
                    </span>
                  </div>
                  <b className={`shrink-0 text-2xl tabular-nums ${job.stage === "gagal" ? "text-destructive" : job.stage === "selesai" ? "text-success" : "text-chart-2"}`}>
                    {job.percent}%
                  </b>
                </div>
                <div className="mt-2 h-3 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuenow={job.percent} aria-valuemin={0} aria-valuemax={100} aria-label="Progres membaca file">
                  <div
                    className={`h-full rounded-full transition-all duration-500 motion-reduce:transition-none ${job.stage === "gagal" ? "bg-destructive" : job.stage === "selesai" ? "bg-success" : "bg-chart-2"}`}
                    style={{ width: `${job.percent}%` }}
                  />
                </div>
                <ol className="mt-3 flex flex-wrap gap-x-3 gap-y-1.5 text-xs">
                  {STAGES.map((st, i) => {
                    const cur = STAGES.findIndex((x) => x.key === job.stage);
                    const done = job.stage === "selesai" || (cur >= 0 && i < cur);
                    const active = job.stage === st.key && job.stage !== "selesai";
                    return (
                      <li key={st.key} className={`inline-flex items-center gap-1 ${done ? "font-semibold text-success" : active ? "font-semibold text-chart-2" : "text-muted-foreground"}`}>
                        {done ? (
                          <Check className="size-3.5" aria-hidden />
                        ) : active ? (
                          <RefreshCw className="size-3.5 animate-spin" aria-hidden />
                        ) : (
                          <Circle className="size-3.5" aria-hidden />
                        )}
                        {st.label}
                      </li>
                    );
                  })}
                </ol>
                {job.stage === "gagal" ? (
                  <p className="mt-2 flex items-start gap-1.5 text-sm font-semibold text-destructive">
                    <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden /> {job.error || job.message}
                  </p>
                ) : job.stage === "selesai" && job.audit ? (
                  <div className="mt-2 flex flex-wrap items-center gap-2 text-sm">
                    <span className="inline-flex items-center gap-1.5 font-semibold text-success">
                      <Database className="size-4" aria-hidden />
                      {job.audit.rowCount} baris · {rp(job.audit.gross)} · tersimpan database versi v{job.audit.version}
                    </span>
                    <button type="button" onClick={() => setTab(0)} className="inline-flex items-center gap-1 rounded-md bg-success px-3 py-1.5 font-bold text-background shadow-xs transition hover:opacity-90">
                      Lihat hasil <ArrowRight className="size-4" aria-hidden />
                    </button>
                  </div>
                ) : (
                  <p className="mt-2 text-sm text-muted-foreground">{job.message}</p>
                )}
              </div>
            )}
          </div>
          <div className="min-h-0 overflow-auto rounded-lg border bg-card p-4 text-card-foreground shadow-xs max-lg:hidden">
            <b className="flex items-center gap-2 text-sm">
              <History className="size-4 text-destructive" aria-hidden /> Riwayat impor bulan ini
            </b>
            {history.map((h) => (
              <div key={h.version} className="border-b py-2 text-sm last:border-0">
                <div className="flex justify-between gap-2">
                  <span className="min-w-0 truncate">v{h.version} · {h.note || "impor"}</span>
                  <b className="shrink-0 text-success">{h.rowCount} baris</b>
                </div>
                <div className="truncate text-xs text-muted-foreground">
                  {h.fileName ? `${h.fileName}${h.fileSize ? ` · ${fmtSize(h.fileSize)}` : ""} · ` : ""}
                  {h.by || "CS"}{h.at ? ` · ${new Date(h.at).toLocaleString("id-ID")}` : ""}
                </div>
              </div>
            ))}
            {!history.length && <p className="mt-2 text-sm text-muted-foreground">Belum ada impor bulan ini.</p>}
          </div>
        </div>
      )}

      {tab === 2 && (
        <div key="tab-banding" className="flex min-h-0 flex-1 flex-col gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none">
          {emptyNote}
          <div className="grid shrink-0 grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
            <StatCard label="CS/Admin" value={rp(a.gross)} sub={`${a.rowCount} invoice`} icon={FileText} tone="neutral" />
            <StatCard label="Kasir Netsi" value={rp(a.kasirGross)} sub="disamakan" icon={Receipt} tone="success" />
            <StatCard label="Selisih" value={rp(a.kasirDiff)} sub={a.kasirDiff === 0 ? "cocok" : "perlu dicek"} icon={Scale} tone={a.kasirDiff === 0 ? "success" : "warning"} />
            <StatCard label="Sistem (RunsNet)" value={rp(a.systemGross || 0)} sub={`${a.systemCount || 0} invoice periode ini`} icon={Database} tone="neutral" onClick={() => showPopup("Sistem vs CS/Admin", `CS/Admin ${rp(a.gross)} (${a.rowCount} baris)\nKasir kode sama ${rp(a.kasirGross)}\nSistem semua invoice periode ${rp(a.systemGross || 0)} (${a.systemCount || 0} invoice)\nSelisih CS-Kasir ${rp(a.kasirDiff)}`)} />
            <StatCard label="Aktif terinvoice" value={`${a.activeMatched}/${a.activeTotal || a.activeMatched}`} sub={`${a.activeUnbilled?.length || 0} aktif belum invoice`} icon={Users} tone="neutral" onClick={() => showPopup("Aktif belum terinvoice", (a.activeUnbilled || []).join("\n") || "Tidak ada")} />
          </div>
          <div className="flex flex-wrap items-center gap-3 rounded-lg border bg-card p-3 text-card-foreground shadow-xs">
            <div className="rounded-lg bg-primary/10 p-4">
              <div className="text-xs font-bold text-primary">CS / ADMIN</div>
              <div className="text-2xl font-extrabold tabular-nums">{rp(a.gross)}</div>
            </div>
            <div className="flex items-center gap-2 font-extrabold text-success">
              disamakan <ArrowRight className="size-6" aria-hidden />
            </div>
            <div className="rounded-lg bg-success/10 p-4">
              <div className="text-xs font-bold text-success">KASIR NETSI</div>
              <div className="text-2xl font-extrabold tabular-nums">{rp(a.kasirGross)}</div>
            </div>
            <span className={`rounded-full px-3 py-1 font-bold text-background ${a.kasirDiff === 0 ? "bg-success" : "bg-warning"}`}>
              selisih {rp(a.kasirDiff)}
            </span>
          </div>
          <div className="grid shrink-0 grid-cols-2 gap-2 text-sm sm:grid-cols-4 sm:gap-3">
            <button type="button" onClick={() => showPopup("Aktif belum invoice", (a.activeUnbilled || []).join("\n") || "Tidak ada")} className="rounded-lg border bg-card p-3 text-left shadow-xs">
              <span className="text-xs text-muted-foreground">Aktif belum invoice</span>
              <b className="block text-lg tabular-nums text-warning">{a.activeUnbilled?.length || 0} pelanggan</b>
            </button>
            <button type="button" onClick={() => showPopup("Invoice tanpa pelanggan aktif", (a.invoiceNoActive || []).join("\n") || "Tidak ada")} className="rounded-lg border bg-card p-3 text-left shadow-xs">
              <span className="text-xs text-muted-foreground">Invoice tanpa aktif</span>
              <b className="block text-lg tabular-nums text-destructive">{a.invoiceNoActive?.length || 0} baris</b>
            </button>
            <button type="button" onClick={() => showPopup("Nominal beda CS vs Kasir", diffRows.slice(0, 30).map((r) => `${r.nama}: CS ${rp(r.tagihan)} vs Kasir ${rp(r.kasirTagihan || 0)} (selisih ${rp(r.selisih || 0)})`).join("\n") || "Tidak ada nominal beda")} className="rounded-lg border bg-card p-3 text-left shadow-xs">
              <span className="text-xs text-muted-foreground">Nominal beda</span>
              <b className="block text-lg tabular-nums text-warning">{a.nominalDiffCount || 0} baris · {rpShort(a.nominalDiffTotal || 0)}</b>
            </button>
            <button type="button" onClick={() => setTab(5)} className="rounded-lg border bg-card p-3 text-left shadow-xs">
              <span className="text-xs text-muted-foreground">Bersih sesudah pengeluaran</span>
              <b className="block text-lg tabular-nums text-success">{rpShort(netFixed)}</b>
              <span className="text-xs text-muted-foreground">potongan {rpShort(expTotal)} · margin {pct1(marginFixed)}</span>
            </button>
          </div>
          <div className="grid min-h-0 flex-1 gap-3 lg:grid-cols-2">
          <ChartCard title="Batang CS vs Kasir vs Sistem" info="Tiga sumber dibandingkan: total PDF CS/Admin, total Kasir berkode invoice sama, dan total semua invoice sistem periode ini. Selisih per kategori ada di kartu atas." onInfo={showPopup}>
            <div className="mt-2 flex h-36 shrink-0 items-end gap-4">
              {([["CS/Admin", a.gross, "bg-primary"], ["Kasir", a.kasirGross, "bg-success"], ["Sistem", a.systemGross || 0, "bg-chart-2"]] as [string, number, string][]).map(([n, v, c]) => (
                <div key={n} className="flex h-full min-w-0 flex-1 flex-col justify-end text-center">
                  <div className="truncate text-xs tabular-nums text-muted-foreground">{rpShort(v)}</div>
                  <div className="flex min-h-0 flex-1 items-end justify-center"><div style={{ height: `${Math.max(3, (v / Math.max(1, a.gross, a.kasirGross, a.systemGross || 0)) * 100)}%` }} className={`w-full max-w-16 rounded-t-lg transition-all duration-500 motion-reduce:transition-none ${c}`} /></div>
                  <div className="mt-1 text-xs font-bold">{n}</div>
                </div>
              ))}
            </div>
            <div className="mt-1 text-xs text-muted-foreground">Terkumpul {rp(a.collected)} ({pct}%) · belum {rp(a.uncollected)} · klik pelanggan di daftar Hasil untuk detail.</div>
          </ChartCard>
          <ChartCard title="Akumulasi pendapatan" info="Akumulasi kotor vs bersih mitra per bulan dari hasil scanner versi terakhir tiap bulan." onInfo={showPopup}>
            {acc.length ? (
              <>
                <div className="mt-2 flex h-36 shrink-0 items-end gap-3 sm:gap-6">
                  {acc.map((x) => (
                    <div key={x.month} className="flex h-full shrink-0 flex-col justify-end text-center">
                      <div className="flex min-h-0 flex-1 items-end justify-center gap-1">
                        <div style={{ height: `${Math.max(3, (x.gross / maxAcc) * 100)}%` }} className="w-9 rounded-t-lg bg-chart-2 transition-all duration-500 motion-reduce:transition-none" />
                        <div style={{ height: `${Math.max(3, (x.net / maxAcc) * 100)}%` }} className="w-9 rounded-t-lg bg-success transition-all duration-500 motion-reduce:transition-none" />
                      </div>
                      <div className="mt-1 text-xs text-muted-foreground">{x.month}</div>
                    </div>
                  ))}
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                  <span className="inline-flex items-center gap-1.5"><span className="size-3 rounded bg-chart-2" aria-hidden /> Kotor</span>
                  <span className="inline-flex items-center gap-1.5"><span className="size-3 rounded bg-success" aria-hidden /> Bersih</span>
                  <span className="tabular-nums">
                    Akumulasi kotor {rp(acc.reduce((s, x) => s + x.gross, 0))} · bersih {rp(acc.reduce((s, x) => s + x.net, 0))}
                  </span>
                </div>
              </>
            ) : (
              <p className="mt-2 text-sm text-muted-foreground">
                Belum ada akumulasi. Sesudah impor pertama, grafik kotor vs bersih per bulan tampil di sini.
              </p>
            )}
          </ChartCard>
          </div>
        </div>
      )}

      {tab === 3 && (
        <div key={`tab-${tab}`} className="flex min-h-0 flex-1 flex-col gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none">
          {emptyNote}
          <div className="grid shrink-0 grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
            <StatCard label="Kotor" value={rp(a.gross)} sub={a.month} icon={Wallet} tone="neutral" />
            <StatCard label="PPN 11%" value={"−" + rp(a.ppn)} sub="dari DPP" icon={Receipt} tone="warning" onClick={() => showPopup("PPN 11%", `Pajak pertambahan nilai 11% dari DPP: ${rp(a.ppn)}`)} />
            <StatCard label="BHP/USO 1,75%" value={"−" + rp(a.bhpUso)} sub="pungutan negara" icon={Scale} tone="neutral" onClick={() => showPopup("BHP/USO", `BHP = Biaya Hak Penyelenggaraan telekomunikasi. USO = Universal Service Obligation (layanan universal). Gabungan 1,75% dari kotor: ${rp(a.bhpUso)}, dipotong sebelum bersih mitra.`)} />
            <StatCard label="Bersih tetap" value={rp(netFixed)} sub="sesudah semua pengeluaran" icon={TrendingUp} tone="success" onClick={() => setTab(5)} />
          </div>
          <div className="grid shrink-0 grid-cols-3 gap-2 text-sm sm:gap-3">
            <button type="button" onClick={() => setTab(5)} className="rounded-lg border bg-card p-3 text-left shadow-xs"><span className="text-xs text-muted-foreground">Alat</span><b className="block tabular-nums text-destructive">−{rp(exp?.alat ?? 0)}</b></button>
            <button type="button" onClick={() => setTab(5)} className="rounded-lg border bg-card p-3 text-left shadow-xs"><span className="text-xs text-muted-foreground">Lainnya</span><b className="block tabular-nums">−{rp(exp?.lainnya ?? 0)}</b></button>
            <button type="button" onClick={() => showPopup("Penyebab selisih", [
              a.kasirDiff === 0 ? "CS/Admin dan Kasir cocok, tidak ada selisih total." : `Total CS/Admin beda ${rp(a.kasirDiff)} dari Kasir: biasanya ada invoice di PDF yang belum masuk Kasir, atau nominalnya beda.`,
              (a.activeUnbilled?.length || 0) > 0 ? `${a.activeUnbilled?.length} pelanggan aktif belum ada invoice-nya di PDF: CS belum menerbitkan atau PDF belum lengkap.` : "Semua pelanggan aktif sudah terinvoice.",
              (a.invoiceNoActive?.length || 0) > 0 ? `${a.invoiceNoActive?.length} baris invoice tidak cocok pelanggan aktif: bisa pelanggan berhenti/cuti atau ID salah ketik.` : "Tidak ada invoice tanpa pelanggan aktif.",
              (a.nominalDiffCount || 0) > 0 ? `${a.nominalDiffCount} baris nominalnya beda antara PDF dan Kasir, total selisih ${rp(a.nominalDiffTotal || 0)}.` : "Nominal per baris cocok dengan Kasir.",
            ].join("\n"))} className="rounded-lg border bg-card p-3 text-left shadow-xs"><span className="text-xs text-muted-foreground">Penyebab selisih</span><b className="block text-warning">Klik penjelasan awam</b></button>
          </div>
          <div className="grid min-h-0 flex-1 gap-3 lg:grid-cols-2">
          <ChartCard title="Kotor → potongan → bersih tetap" info="Alur pendapatan: kotor dikurangi PPN, BHP/USO, dan pajak lain menjadi bersih hak Mitra Jefri." onInfo={showPopup}>
            <div className="mt-2 flex h-40 shrink-0 items-end gap-3 sm:gap-5">
              {(
                [
                  ["Kotor", a.gross, "var(--foreground)"],
                  ["PPN", a.ppn, "var(--warning)"],
                  ["BHP/USO", a.bhpUso, "var(--primary)"],
                  ["Pajak lain", a.otherTax, "var(--chart-2)"],
                  ["Bersih Mitra", a.netMitra, "var(--success)"],
                ] as [string, number, string][]
              ).map(([n, v, c]) => (
                <div key={n} className="flex h-full min-w-0 flex-1 flex-col justify-end text-center">
                  <div className="text-xs tabular-nums text-muted-foreground">{rp(v)}</div>
                  <div className="flex min-h-0 flex-1 items-end justify-center">
                    <div
                      style={{ height: `${Math.max(4, (v / Math.max(1, a.gross)) * 100)}%`, background: c }}
                      className="w-20 rounded-t-xl transition-all duration-500 motion-reduce:transition-none"
                    />
                  </div>
                  <div className="mt-1 text-sm font-bold">{n}</div>
                </div>
              ))}
            </div>
            <p className="mt-3 text-sm text-muted-foreground">
              Potongan dari tab Pengeluaran Tetap ikut dihitung. Pajak/BHP/USO otomatis dari invoice, manual mengganti otomatis supaya tidak dobel.
            </p>
          </ChartCard>
          <ChartCard title="Selisih per baris CS vs Kasir" info="Baris yang nominal PDF-nya beda dari Kasir, atau belum ada di Kasir. Klik baris untuk detail pelanggan." onInfo={showPopup}>
            <div className="min-h-0 flex-1 overflow-auto">
              {diffRows.map((r) => (
                <button key={r.kodeInvoice} type="button" onClick={() => showPopup(r.nama, `${r.kodeInvoice} · ID ${r.idPelanggan}\nCS/Admin ${rp(r.tagihan)}\nKasir ${rp(r.kasirTagihan || 0)}\nSelisih ${rp(r.selisih || 0)}\n${r.diSistem ? "Ada di sistem, nominal beda." : "Belum ada di Kasir/sistem."}\nStatus ${r.status || "belum"} · terkumpul ${rp(r.terkumpul || 0)} · sisa ${rp(r.sisa ?? r.tagihan)}`)} className="block w-full border-b py-2 text-left text-sm last:border-0">
                  <span className="flex justify-between gap-2"><b className="min-w-0 truncate">{r.nama}</b><span className="shrink-0 tabular-nums text-warning">{rp(r.selisih || 0)}</span></span>
                  <span className="text-xs text-muted-foreground">CS {rp(r.tagihan)} vs Kasir {rp(r.kasirTagihan || 0)}{r.diSistem ? "" : " · belum di Kasir"}</span>
                </button>
              ))}
              {!diffRows.length && <p className="mt-2 text-sm text-success">Tidak ada selisih per baris. CS/Admin cocok Kasir.</p>}
            </div>
          </ChartCard>
          </div>
        </div>
      )}

      {tab === 4 && (
        <div key="tab-pendapatan" className="flex min-h-0 flex-1 flex-col gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none">
          {emptyNote}
          {exp?.kasir && (
            <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border bg-card p-3 text-sm shadow-xs">
              <Badge className="shrink-0">Sumber Kasir</Badge>
              <span className="tabular-nums">Kasir kotor <b>{rp(exp.kasir.kasirGross)}</b> ({exp.kasir.kasirCount} invoice) · terkumpul {rp(exp.kasir.kasirCollected)} · belum {rp(exp.kasir.kasirUncollected)}</span>
              <span className="tabular-nums text-success">Ditambahkan ke Pendapatan <b>+{rp(exp.kasir.addedGross)}</b> ({exp.kasir.addedCount} invoice di luar Scanner, yang sudah sama {rp(exp.kasir.overlapGross)} tidak dobel)</span>
              <span className="tabular-nums font-bold">Kotor sesudah ditambah {rp(exp.kasir.totalGrossAfter)} · terkumpul {rp(exp.kasir.totalCollectedAfter)}</span>
              <span className="tabular-nums text-destructive">Pengeluaran Kasir ditambah −{rp(exp.kasir.kasirExpenseTotal)} (PPN {rp(exp.kasir.kasirPajak)} + BHP/USO {rp(exp.kasir.kasirBhpUso)}; alat/lainnya di Kasir belum ada Rp0)</span>
              <span className="text-xs text-muted-foreground">{exp.kasir.source} · {new Date(exp.kasir.syncedAt).toLocaleString("id-ID")}</span>
              <Button type="button" size="sm" disabled={expBusy} onClick={syncKasir}>Samakan Kasir sekarang</Button>
            </div>
          )}

          <div className="grid shrink-0 grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
            <StatCard label="Bersih tetap" value={rp(netFixed)} sub={`sesudah pengeluaran · kotor ${rpShort(a.gross)}`} icon={TrendingUp} tone="success" onClick={() => showPopup("Laba bersih Mitra", `Kotor ${rp(a.gross)}\n− PPN ${rp(a.ppn)}\n− BHP/USO ${rp(a.bhpUso)}\n− Bagian pusat & potongan lain ${rp(pusatLain)}\n= Bersih ${rp(a.netMitra)}`)} />
            <StatCard label="Margin bersih tetap" value={pct1(marginFixed)} sub="bersih tetap ÷ kotor" icon={Target} tone="neutral" onClick={() => showPopup("Margin laba bersih", `${rp(a.netMitra)} ÷ ${rp(a.gross)} = ${pct1(margin)}`)} />
            <StatCard label={prevAcc ? `Untung/rugi vs ${monthShort(prevAcc.month)}` : "Untung/rugi vs bulan lalu"} value={prevAcc ? `${deltaNet >= 0 ? "+" : "−"}${rpShort(Math.abs(deltaNet))}` : "Belum ada"} sub={prevAcc ? `${deltaNet >= 0 ? "naik" : "turun"} ${pct1(Math.abs(deltaNetPct))} dari bersih ${rpShort(prevAcc.net)}` : "bulan lama belum ada di database"} icon={deltaNet >= 0 ? TrendingUp : TrendingDown} tone={!prevAcc ? "neutral" : deltaNet >= 0 ? "success" : "danger"} onClick={() => showPopup("Untung/rugi vs bulan lalu", prevAcc ? `Bersih ${a.month}: ${rp(a.netMitra)}\nBersih ${prevAcc.month}: ${rp(prevAcc.net)}\nSelisih: ${deltaNet >= 0 ? "+" : "−"}${rp(Math.abs(deltaNet))} (${pct1(deltaNetPct)})` : "Belum ada hasil scanner bulan sebelumnya di database, jadi perbandingan belum bisa dihitung. Impor PDF bulan lalu untuk mengisinya — angka tidak dikarang.")} />
            <StatCard label="Target terkumpul" value={`${pct}%`} sub={`sisa ${rpShort(a.uncollected)} dari ${rpShort(a.gross)}`} icon={Wallet} tone={pct >= 100 ? "success" : "warning"} onClick={() => showPopup("Target terkumpul", `Target 100% invoice: ${rp(a.gross)}\nTerkumpul real Kasir: ${rp(a.collected)} (${pct}%)\nBelum terkumpul: ${rp(a.uncollected)}`)} />
          </div>
          <button type="button" onClick={() => setTab(5)} className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border bg-card p-3 text-left text-sm shadow-xs">
            <b>Analisis bersih tetap:</b>
            <span className="tabular-nums">Kotor {rpShort(a.gross)}</span>
            {expParts.map(([n, v]) => <span key={n} className="tabular-nums text-muted-foreground">− {n} {rpShort(v)}</span>)}
            <span className="tabular-nums font-bold text-success">= Bersih tetap {rp(netFixed)}</span>
            <span className="text-xs text-muted-foreground">atur di tab Pengeluaran Tetap</span>
          </button>
          <div className="grid min-h-0 flex-1 grid-cols-2 gap-2 overflow-y-auto pr-0.5 sm:gap-3 lg:grid-cols-4 lg:grid-rows-2 lg:overflow-visible lg:pr-0">
            <ChartCard className="h-48 lg:h-auto" title="Tren kotor vs bersih" info="Garis kotor dan bersih Mitra per bulan dari versi terakhir scanner tiap bulan di database. Satu bulan = satu titik; bulan lama yang belum diimpor tidak dikarang." onInfo={showPopup}>
              {sortedAcc.length ? (
                <>
                  <svg viewBox="0 0 100 58" className="mt-1 min-h-0 flex-1" role="img" aria-label="Tren kotor dan bersih per bulan">
                    <polyline points={trendPts("gross")} fill="none" stroke="var(--chart-2)" strokeWidth="2.5" strokeLinejoin="round" strokeLinecap="round" />
                    <polyline points={trendPts("net")} fill="none" stroke="var(--success)" strokeWidth="2.5" strokeLinejoin="round" strokeLinecap="round" />
                    {sortedAcc.map((x, i) => (
                      <g key={x.month}>
                        <circle cx={sortedAcc.length === 1 ? 50 : 6 + (i * 88) / (sortedAcc.length - 1)} cy={52 - (x.gross / maxAcc) * 44} r="2.4" fill="var(--chart-2)" />
                        <circle cx={sortedAcc.length === 1 ? 50 : 6 + (i * 88) / (sortedAcc.length - 1)} cy={52 - (x.net / maxAcc) * 44} r="2.4" fill="var(--success)" />
                      </g>
                    ))}
                  </svg>
                  <div className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
                    <span className="inline-flex items-center gap-1"><span className="size-2.5 rounded-full bg-chart-2" aria-hidden />Kotor {rpShort(a.gross)}</span>
                    <span className="inline-flex items-center gap-1"><span className="size-2.5 rounded-full bg-success" aria-hidden />Bersih {rpShort(a.netMitra)}</span>
                    <span>{sortedAcc.map((x) => monthShort(x.month)).join(" · ")}</span>
                  </div>
                </>
              ) : <p className="mt-2 text-sm text-muted-foreground">Belum ada data bulan. Impor PDF dulu.</p>}
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="Terkumpul vs belum" info="Donat porsi invoice yang sudah terkumpul real dari Kasir/RunsNet dibanding belum terkumpul bulan ini." onInfo={showPopup}>
              <div className="mt-1 flex min-h-0 flex-1 items-center gap-3">
                <svg viewBox="0 0 42 42" role="img" aria-label={`Terkumpul ${pct}%`} className="size-20 shrink-0 lg:size-24">
                  <circle cx="21" cy="21" r="15.9" fill="none" stroke="var(--destructive)" strokeOpacity="0.35" strokeWidth="7" />
                  <circle cx="21" cy="21" r="15.9" fill="none" stroke="var(--success)" strokeWidth="7" strokeLinecap="round" strokeDasharray={`${pct} ${100 - pct}`} strokeDashoffset="25" className="transition-all duration-700 motion-reduce:transition-none" />
                  <text x="21" y="23.5" textAnchor="middle" fontSize="8" fontWeight="800" fill="var(--success)">{pct}%</text>
                </svg>
                <div className="min-w-0 space-y-1.5 text-xs sm:text-sm">
                  <div><span className="mr-1.5 inline-block size-2.5 rounded-full bg-success" aria-hidden />Terkumpul<br /><b className="tabular-nums">{rpShort(a.collected)}</b></div>
                  <div><span className="mr-1.5 inline-block size-2.5 rounded-full bg-destructive" aria-hidden />Belum<br /><b className="tabular-nums">{rpShort(a.uncollected)}</b></div>
                </div>
              </div>
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="PPN vs BHP/USO" info="Batang potongan pajak/pungutan bulan ini: PPN 11% dari DPP dan BHP/USO 1,75%, plus pajak lain bila ada di invoice." onInfo={showPopup}>
              <div className="mt-2 flex min-h-0 flex-1 items-end gap-4">
                {([["PPN", a.ppn, "bg-warning"], ["BHP/USO", a.bhpUso, "bg-primary"], ["Pajak lain", a.otherTax, "bg-chart-2"]] as [string, number, string][]).map(([n, v, c]) => (
                  <div key={n} className="flex h-full min-w-0 flex-1 flex-col justify-end text-center">
                    <div className="truncate text-xs tabular-nums text-muted-foreground">{rpShort(v)}</div>
                    <div className="flex min-h-0 flex-1 items-end justify-center"><div style={{ height: `${Math.max(3, (v / Math.max(1, a.ppn, a.bhpUso, a.otherTax)) * 100)}%` }} className={`w-full max-w-14 rounded-t-lg transition-all duration-500 motion-reduce:transition-none ${c}`} /></div>
                    <div className="mt-1 truncate text-xs font-bold">{n}</div>
                  </div>
                ))}
              </div>
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="Waterfall kotor → bersih" info="Waterfall: mulai kotor, turun oleh PPN, BHP/USO, bagian pusat & potongan lain (selisih hitungan), berakhir di bersih Mitra." onInfo={showPopup}>
              <div className="mt-2 flex min-h-0 flex-1 items-end gap-1.5 sm:gap-2.5">
                {(() => {
                  let run = a.gross;
                  const steps: [string, number, number, string][] = [["Kotor", 0, a.gross, "bg-foreground"]];
                  for (const [n, v, c] of [["−PPN", a.ppn, "bg-warning"], ["−BHP", a.bhpUso, "bg-primary"], ["−Pusat", pusatLain, "bg-chart-2"]] as [string, number, string][]) {
                    steps.push([n, run - v, v, c]);
                    run -= v;
                  }
                  steps.push(["Bersih", 0, a.netMitra, "bg-success"]);
                  return steps.map(([n, bottom, v, c]) => (
                    <div key={n} className="flex h-full min-w-0 flex-1 flex-col justify-end text-center" title={`${n} ${rp(v)}`}>
                      <div className="truncate text-[10px] tabular-nums text-muted-foreground">{rpShort(v)}</div>
                      <div className="relative min-h-0 flex-1">
                        <div style={{ bottom: `${(bottom / Math.max(1, a.gross)) * 100}%`, height: `${Math.max(2, (v / Math.max(1, a.gross)) * 100)}%` }} className={`absolute left-1/2 w-full max-w-12 -translate-x-1/2 rounded-md transition-all duration-500 motion-reduce:transition-none ${c}`} />
                      </div>
                      <div className="mt-1 truncate text-[11px] font-bold">{n}</div>
                    </div>
                  ));
                })()}
              </div>
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="Akumulasi semua bulan" info="Akumulasi kumulatif kotor dan bersih dari semua bulan yang ada di database scanner, versi terakhir tiap bulan." onInfo={showPopup}>
              {cumAcc.length ? (
                <>
                  <div className="mt-2 flex min-h-0 flex-1 items-end gap-3">
                    {cumAcc.map((x) => (
                      <div key={x.month} className="flex h-full shrink-0 flex-col justify-end text-center">
                        <div className="flex min-h-0 flex-1 items-end justify-center gap-1">
                          <div style={{ height: `${Math.max(3, (x.gross / maxCum) * 100)}%` }} className="w-6 rounded-t-lg bg-chart-2 sm:w-8" />
                          <div style={{ height: `${Math.max(3, (x.net / maxCum) * 100)}%` }} className="w-6 rounded-t-lg bg-success sm:w-8" />
                        </div>
                        <div className="mt-1 text-[11px] text-muted-foreground">{monthShort(x.month)}</div>
                      </div>
                    ))}
                  </div>
                  <div className="mt-1 text-xs tabular-nums text-muted-foreground">Total kotor {rpShort(cumGross)} · bersih {rpShort(cumNet)}</div>
                </>
              ) : <p className="mt-2 text-sm text-muted-foreground">Belum ada akumulasi.</p>}
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="CS/Admin vs Kasir" info="Perbandingan total invoice PDF CS/Admin dengan total invoice Kasir/RunsNet berkode sama; selisihnya ditampilkan apa adanya." onInfo={showPopup}>
              <div className="mt-2 flex min-h-0 flex-1 items-end gap-5">
                {([["CS/Admin", a.gross, "bg-primary"], ["Kasir", a.kasirGross, "bg-success"]] as [string, number, string][]).map(([n, v, c]) => (
                  <div key={n} className="flex h-full min-w-0 flex-1 flex-col justify-end text-center">
                    <div className="truncate text-xs tabular-nums text-muted-foreground">{rpShort(v)}</div>
                    <div className="flex min-h-0 flex-1 items-end justify-center"><div style={{ height: `${Math.max(3, (v / Math.max(1, a.gross, a.kasirGross)) * 100)}%` }} className={`w-full max-w-16 rounded-t-lg transition-all duration-500 motion-reduce:transition-none ${c}`} /></div>
                    <div className="mt-1 text-xs font-bold">{n}</div>
                  </div>
                ))}
              </div>
              <div className={`mt-1 text-xs font-bold ${a.kasirDiff === 0 ? "text-success" : "text-warning"}`}>Selisih {rp(a.kasirDiff)}{a.kasirDiff === 0 ? " · cocok" : " · perlu dicek"}</div>
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="Pelanggan teratas" info="Lima tagihan terbesar dari baris invoice bulan ini; warna batang mengikuti status terkumpul dari Kasir." onInfo={showPopup}>
              <div className="mt-1 min-h-0 flex-1 space-y-1.5 overflow-hidden">
                {topRows.map((r, i) => (
                  <button key={r.kodeInvoice} type="button" onClick={() => showPopup(r.nama, `${r.kodeInvoice} · ID ${r.idPelanggan}\nTagihan ${rp(r.tagihan)} · status ${r.status || "belum"}\nTerkumpul ${rp(r.terkumpul || 0)} · sisa ${rp(r.sisa ?? r.tagihan)}`)} className="block w-full text-left">
                    <div className="flex items-center gap-1.5 text-xs">
                      {i === 0 ? <Trophy className="size-3.5 shrink-0 text-warning" aria-hidden /> : <span className="w-3.5 shrink-0 text-center text-muted-foreground">{i + 1}</span>}
                      <b className="min-w-0 flex-1 truncate">{r.nama}</b>
                      <span className="shrink-0 tabular-nums">{rpShort(r.tagihan)}</span>
                    </div>
                    <div className="ml-5 mt-0.5 h-2 rounded-full bg-muted"><div style={{ width: `${(r.tagihan / maxTop) * 100}%` }} className={`h-2 rounded-full ${r.status === "terkumpul" ? "bg-success" : r.status === "sebagian" ? "bg-warning" : "bg-destructive"}`} /></div>
                  </button>
                ))}
                {!topRows.length && <p className="text-sm text-muted-foreground">Belum ada baris invoice.</p>}
              </div>
            </ChartCard>
            <ChartCard className="h-48 lg:h-auto" title="Untung/rugi & target" info="Ringkasan: perubahan laba bersih vs bulan lalu (bila ada), capaian target terkumpul, dan margin laba bersih bulan ini." onInfo={showPopup}>
              <div className="mt-2 min-h-0 flex-1 space-y-3 text-xs sm:text-sm">
                <div>
                  <div className="flex justify-between gap-2"><span>Vs bulan lalu</span><b className={!prevAcc ? "text-muted-foreground" : deltaNet >= 0 ? "text-success" : "text-destructive"}>{prevAcc ? `${deltaNet >= 0 ? "+" : "−"}${rpShort(Math.abs(deltaNet))} (${pct1(deltaNetPct)})` : "belum ada data"}</b></div>
                  <div className="mt-1 h-2.5 rounded-full bg-muted"><div style={{ width: `${prevAcc ? Math.min(100, Math.abs(deltaNetPct)) : 0}%` }} className={`h-2.5 rounded-full ${deltaNet >= 0 ? "bg-success" : "bg-destructive"}`} /></div>
                </div>
                <div>
                  <div className="flex justify-between gap-2"><span>Target terkumpul</span><b className="text-success">{pct}%</b></div>
                  <div className="mt-1 h-2.5 rounded-full bg-muted"><div style={{ width: `${Math.min(100, pct)}%` }} className="h-2.5 rounded-full bg-success transition-all duration-500 motion-reduce:transition-none" /></div>
                  <div className="mt-0.5 text-muted-foreground">Sisa {rp(a.uncollected)}</div>
                </div>
                <div>
                  <div className="flex justify-between gap-2"><span>Margin bersih</span><b>{pct1(margin)}</b></div>
                  <div className="mt-1 h-2.5 rounded-full bg-muted"><div style={{ width: `${Math.min(100, margin)}%` }} className="h-2.5 rounded-full bg-primary transition-all duration-500 motion-reduce:transition-none" /></div>
                </div>
              </div>
            </ChartCard>
          </div>
        </div>
      )}

      {tab === 5 && (
        <div key="tab-pengeluaran" className="flex min-h-0 flex-1 flex-col gap-3 animate-in fade-in-50 duration-200 motion-reduce:animate-none">
          {exp?.kasir && (
            <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border bg-card p-3 text-sm shadow-xs">
              <Badge className="shrink-0">Sumber Kasir</Badge>
              <span className="tabular-nums">Kasir kotor <b>{rp(exp.kasir.kasirGross)}</b> ({exp.kasir.kasirCount} invoice) · terkumpul {rp(exp.kasir.kasirCollected)} · belum {rp(exp.kasir.kasirUncollected)}</span>
              <span className="tabular-nums text-success">Ditambahkan ke Pendapatan <b>+{rp(exp.kasir.addedGross)}</b> ({exp.kasir.addedCount} invoice di luar Scanner, yang sudah sama {rp(exp.kasir.overlapGross)} tidak dobel)</span>
              <span className="tabular-nums font-bold">Kotor sesudah ditambah {rp(exp.kasir.totalGrossAfter)} · terkumpul {rp(exp.kasir.totalCollectedAfter)}</span>
              <span className="tabular-nums text-destructive">Pengeluaran Kasir ditambah −{rp(exp.kasir.kasirExpenseTotal)} (PPN {rp(exp.kasir.kasirPajak)} + BHP/USO {rp(exp.kasir.kasirBhpUso)}; alat/lainnya di Kasir belum ada Rp0)</span>
              <span className="text-xs text-muted-foreground">{exp.kasir.source} · {new Date(exp.kasir.syncedAt).toLocaleString("id-ID")}</span>
              <Button type="button" size="sm" disabled={expBusy} onClick={syncKasir}>Samakan Kasir sekarang</Button>
            </div>
          )}

          <div className="grid shrink-0 grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-4">
            <StatCard label="Total potongan" value={rp(expTotal)} sub="pajak+BHP+USO+alat+lainnya" icon={Scale} tone="warning" />
            <StatCard label="Alat" value={rp(exp?.alat ?? 0)} sub="input manual" icon={Wrench} tone="danger" />
            <StatCard label="Lainnya" value={rp(exp?.lainnya ?? 0)} sub="input manual" icon={Receipt} tone="neutral" />
            <StatCard label="Bersih tetap" value={rp(netFixed)} sub={`margin ${pct1(marginFixed)}`} icon={TrendingUp} tone="success" onClick={() => setTab(4)} />
          </div>
          <div className="grid min-h-0 flex-1 gap-3 lg:grid-cols-2">
            <ChartCard title="Komposisi pengeluaran" info="Donat komposisi potongan efektif bulan ini. Pajak/BHP/USO otomatis dari invoice scanner; input manual kategori sama mengganti otomatis, tidak dobel." onInfo={showPopup}>
              <div className="mt-2 flex items-center gap-5">
                <svg viewBox="0 0 42 42" role="img" aria-label="Komposisi pengeluaran" className="size-24 shrink-0 sm:size-32">
                  {(() => { let off = 25; return expParts.filter(([, v]) => v > 0).map(([n, v, c]) => { const f = expTotal ? (v / expTotal) * 100 : 0; const el = <circle key={n} cx="21" cy="21" r="15.9" fill="none" strokeWidth="7" strokeDasharray={`${f} ${100 - f}`} strokeDashoffset={off} style={{ stroke: `var(--${c.replace("bg-", "")})` }} />; off -= f; return el; }); })()}
                  <text x="21" y="23.5" textAnchor="middle" fontSize="6.5" fontWeight="800" fill="currentColor">{rpShort(expTotal)}</text>
                </svg>
                <div className="min-w-0 space-y-1.5 text-sm">
                  {expParts.map(([n, v, c]) => (
                    <div key={n} className="flex items-center gap-2"><span className={`size-3 shrink-0 rounded-full ${c}`} aria-hidden /><span className="w-16">{n}</span><b className="tabular-nums">{rp(v)}</b></div>
                  ))}
                </div>
              </div>
              <div className="mt-3 border-t pt-3 text-sm">
                <b className="text-xs text-muted-foreground">OTOMATIS DARI INVOICE SCANNER</b>
                {(exp?.autoItems || []).map((e) => (
                  <div key={e.category} className="flex justify-between gap-2 py-1"><span className="min-w-0 truncate">{e.name}</span><span className="shrink-0 tabular-nums">{rp(e.amount)}</span></div>
                ))}
                <p className="text-xs text-muted-foreground">Input manual pajak/BHP/USO mengganti angka otomatis di atas, tidak ditambah dobel.</p>
              </div>
            </ChartCard>
            <div className="flex min-h-0 flex-col gap-3">
              <div className="shrink-0 rounded-lg border bg-card p-3 shadow-xs sm:p-4">
                <b className="text-sm">{expForm.id ? "Edit pengeluaran" : "Tambah pengeluaran tetap"}</b>
                <div className="mt-2 grid grid-cols-2 gap-2">
                  <select aria-label="Kategori" value={expForm.category} onChange={(e) => setExpForm({ ...expForm, category: e.target.value })} className="rounded-md border bg-card px-2.5 py-2 text-sm">
                    {EXP_CATS.map((c) => <option key={c.key} value={c.key}>{c.label}</option>)}
                  </select>
                  <input aria-label="Nominal" inputMode="numeric" placeholder="Nominal Rp" value={expForm.amount} onChange={(e) => setExpForm({ ...expForm, amount: e.target.value })} className="rounded-md border bg-card px-2.5 py-2 text-sm" />
                  <input aria-label="Nama pengeluaran" placeholder="Nama, contoh: Beli ONT" value={expForm.name} onChange={(e) => setExpForm({ ...expForm, name: e.target.value })} className="col-span-2 rounded-md border bg-card px-2.5 py-2 text-sm" />
                  <input aria-label="Catatan" placeholder="Catatan (boleh kosong)" value={expForm.note} onChange={(e) => setExpForm({ ...expForm, note: e.target.value })} className="rounded-md border bg-card px-2.5 py-2 text-sm" />
                  <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={expForm.recurring} onChange={(e) => setExpForm({ ...expForm, recurring: e.target.checked })} /> Berulang tiap bulan</label>
                </div>
                <div className="mt-3 flex gap-2">
                  <Button type="button" disabled={expBusy} onClick={saveExpense}><Plus className="size-4" aria-hidden /> {expForm.id ? "Simpan edit" : "Simpan ke database"}</Button>
                  {expForm.id > 0 && <Button type="button" variant="outline" onClick={() => setExpForm({ id: 0, category: "alat", name: "", amount: "", recurring: true, note: "" })}>Batal</Button>}
                </div>
              </div>
              <ChartCard className="flex-1" title="Pengeluaran tersimpan (manual + Kasir)" info="Daftar pengeluaran input pengguna yang berlaku bulan ini, tersimpan di database. Berulang berlaku tiap bulan sejak bulan mulai; sekali hanya bulan itu." onInfo={showPopup}>
                <div className="min-h-0 flex-1 overflow-auto">
                  {(exp?.items || []).map((e) => (
                    <div key={e.id} className="flex items-center gap-2 border-b py-2 text-sm last:border-0">
                      <Badge className="shrink-0">{catLabel(e.category)}</Badge>
                      <span className="min-w-0 flex-1"><b className="block truncate">{e.name}</b><span className="text-xs text-muted-foreground">{e.source === "kasir" ? "sumber Kasir" : "manual"} · {e.recurring ? "berulang" : "sekali"} · sejak {e.month}{e.note ? ` · ${e.note}` : ""}</span></span>
                      <b className="shrink-0 tabular-nums">{rp(e.amount)}</b>
                      <button type="button" aria-label={`Edit ${e.name}`} onClick={() => setExpForm({ id: e.id, category: e.category, name: e.name, amount: String(e.amount), recurring: e.recurring, note: e.note })} className="rounded-full p-1.5 text-muted-foreground hover:bg-muted"><Pencil className="size-4" aria-hidden /></button>
                      <button type="button" aria-label={`Hapus ${e.name}`} onClick={() => deleteExpense(e)} className="rounded-full p-1.5 text-destructive hover:bg-muted"><Trash2 className="size-4" aria-hidden /></button>
                    </div>
                  ))}
                  {!(exp?.items || []).length && <p className="mt-2 text-sm text-muted-foreground">Belum ada pengeluaran manual. Pajak/BHP/USO otomatis dari invoice tetap terhitung Rp{expTotal.toLocaleString("id-ID")}.</p>}
                </div>
              </ChartCard>
            </div>
          </div>
        </div>
      )}


      {tab === 6 && (
        <div className="min-h-0 flex-1 overflow-auto rounded-lg border bg-card p-4 text-card-foreground shadow-xs">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <b className="flex items-center gap-2 text-sm">
              <History className="size-4 text-destructive" aria-hidden /> Riwayat revisi {month}
            </b>
            <button
              type="button"
              onClick={() => setTab(1)}
              className="inline-flex items-center gap-1.5 rounded-md bg-warning px-4 py-2 font-bold text-background shadow-xs transition hover:opacity-90"
            >
              <Pencil className="size-4" aria-hidden /> Revisi oleh CS
            </button>
          </div>
          {history.map((h) => (
            <button
              key={h.version}
              type="button"
              onClick={() => showPopup(`${h.month} · v${h.version}`, `${h.note}\n${h.rowCount} baris · kotor ${rp(h.gross)} · bersih ${rp(h.netMitra)}${h.fileName ? `\nFile: ${h.fileName}${h.fileSize ? ` (${fmtSize(h.fileSize)})` : ""}` : ""}\nOleh ${h.by || "CS"} · tersimpan di database`)}
              className="block w-full border-b py-3 text-left last:border-0"
            >
              <b className="text-chart-2">{h.month} · v{h.version}</b>{" "}
              <span className="text-sm text-muted-foreground">
                {new Date(h.at).toLocaleString("id-ID")} · {h.by || "CS"} · {h.note}
              </span>
            </button>
          ))}
          {!history.length && (
            <p className="mt-2 text-sm text-muted-foreground">
              Belum ada revisi. CS impor ulang PDF revisi, versi naik, versi lama tetap tersimpan.
            </p>
          )}
        </div>
      )}

      <Dialog open={popup !== null} onOpenChange={(open) => { if (!open) setPopup(null); }}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{popup?.title}</DialogTitle>
            <DialogDescription className="whitespace-pre-line">{popup?.body}</DialogDescription>
          </DialogHeader>
        </DialogContent>
      </Dialog>
    </div>
  );
}
