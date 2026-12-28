"use client";

// Inventaris & IPAM lengkap (contoh data asli ACC pengguna 28 Des
// 2026 + perintah IPAM lengkap 15.08 WIB). Frontend Next HANYA
// tampilan: backend Go sinkron MikroTik baca-saja, CPE/rekonsiliasi
// dari customers+olt_onus, reservasi/stok di database NOC
// (backend/internal/inventaris + httpapi/inventaris.go). Setiap
// detail ada penjelasan ⓘ + panel penjelasan per tab.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  backendDownload,
  backendGet,
  backendPost,
} from "@/lib/dashboard/backend-api";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { cn } from "@/lib/utils";

interface CpeRow {
  customerName: string; pon: number; onu: number; rx: number | null;
  model: string; serial: string; status: string; mapped: boolean;
}
interface Pool {
  name: string; ranges: string; total: number; used: number; free: number;
  percent: number; gateway: string; profiles: string; nextPool: string; kind: string;
}
interface UsedAddress {
  pool: string; address: string; customerName: string; username: string;
  pon: number | null; kind: string; uptime: string; owner: string;
}
interface Finding { kind: string; label: string; count: number; action: string; level: string }
interface Reservation {
  id: string; address: string; poolName: string; customerName: string;
  username: string; reason: string; createdBy: string; createdAt: number;
}
interface StockItem {
  id: string; name: string; unit: string; minStock: number;
  price: number | null; stock: number; low: boolean;
}
interface StockMovement {
  id: string; itemName: string; kind: string; qty: number; unit: string;
  customerName: string; technician: string; note: string; createdAt: number;
}
interface PageData {
  generatedAt: number; syncedAt: number | null;
  cpe: {
    customers: number; lunas: number; isolir: number; online: number;
    onuRows: number; onuOnline: number; onuOffline: number; mapped: number;
    unmapped: number; genieacs: number | null; capturedAt: number | null;
  };
  worst: CpeRow[];
  pons: { pon: number; total: number; mapped: number; online: number }[];
  models: Record<string, number>;
  pools: Pool[]; used: UsedAddress[]; findings: Finding[];
  secretLocal: number; sessions: number;
  reservations: Reservation[];
  history: { at: number; pool: string; used: number; total: number }[];
  stockItems: StockItem[]; movements: StockMovement[];
  rekon: Finding[]; customersNoOnu: string[];
}

const TABS = [
  { id: "cpe", label: "Inventaris CPE", active: "bg-primary/15 font-semibold text-primary" },
  { id: "ipam", label: "IPAM Pool IP", active: "bg-success/15 font-semibold text-success" },
  { id: "stok", label: "Stok Material", active: "bg-warning/15 font-semibold text-warning" },
  { id: "rekon", label: "Rekonsiliasi", active: "bg-destructive/15 font-semibold text-destructive" },
] as const;
type TabId = (typeof TABS)[number]["id"];

const EXPLAIN: Record<TabId, [string, string][]> = {
  cpe: [
    ["Pelanggan", "dari database NOC: lunas/isolir/online PPPoE sekarang."],
    ["Baris ONU", "tabel OLT menyimpan baris lama offline, jadi bukan jumlah modem fisik aktif."],
    ["Terpetakan", "ONU sudah terhubung ke nama pelanggan; sisanya belum ada namanya."],
    ["GenieACS", "modem terdaftar TR-069, bisa dicek SSID/password jarak jauh."],
    ["Rx dBm", "kekuatan sinyal terima ONU; ≤-30 kritis, -26 s.d. -30 lemah."],
    ["PON/ONU", "jalur PON dan nomor ONU di OLT untuk teknisi menemukan titik fisik."],
    ["Model", "jenis modem dari OLT, untuk stok pengganti yang sama."],
    ["Bar per PON", "hijau = terpetakan; PON redaman terlemah ditandai oranye di tabel."],
  ],
  ipam: [
    ["Pool", "semua pool alamat di MikroTik hasil sinkron baca-saja backend Go tiap 5 menit."],
    ["Rentang/Total/Bebas", "alamat awal–akhir pool, kapasitas, dan sisa yang belum dipakai."],
    ["Terpakai", "alamat yang sedang dipegang sesi PPPoE/TR-069 menurut MikroTik."],
    ["Gateway/Profile", "local-address dan profile PPP yang memakai pool ini."],
    ["Alamat terpakai", "IP + nama pelanggan + PPPoE + PON + lama sesi; cari IP/nama/username di kotak cari."],
    ["Temuan otomatis", "IP dobel, pool alias rentang sama, pool kosong/hampir penuh, sesi tanpa pelanggan, isolir beda, PON tanpa pool TR-069."],
    ["Reservasi", "catatan alamat statis di database NOC + audit; tidak mengubah MikroTik."],
    ["Kalkulator subnet", "masukkan CIDR, keluar total/bisa dipakai + pool yang tumpang tindih + alamat terpakai di dalamnya."],
    ["Ekspor CSV", "unduh daftar pool atau alamat terpakai untuk laporan."],
    ["Grafik utilisasi", "riwayat terpakai per pool dari snapshot Go 5 menit, 7 hari."],
    ["Sinkron sekarang", "minta backend Go membaca ulang MikroTik saat itu juga (baca-saja)."],
  ],
  stok: [
    ["Angka 0/kosong", "jujur: stok hanya benar bila dicatat dari gudang, tidak diisi angka contoh."],
    ["Stok awal", "hasil opname gudang pertama kali, dicatat sekali per material."],
    ["Mutasi masuk/keluar", "riwayat siapa, untuk pelanggan/teknisi mana, kapan; keluar wajib sebut pelanggan/teknisi."],
    ["Stok minimum", "batas peringatan menipis yang diatur sendiri per material."],
    ["Keluar ONU", "sebut nama pelanggan supaya serialnya bisa dicocokkan ke inventaris CPE."],
    ["Nilai stok", "harga beli terakhir × stok, bila harga diisi."],
  ],
  rekon: [
    ["Selisih", "bukan modem liar semua: baris offline lama + online tanpa nama + pelanggan belum terpetakan."],
    ["Cocok persis", "pelanggan sudah terhubung ke ONU-nya, tidak ada yang memakai dua ONU."],
    ["ONU online tanpa nama", "prioritas dipetakan sesudah diverifikasi pemiliknya, tidak ditebak."],
    ["Offline lama", "diberi label cadangan/bekas supaya tidak mengotori hitungan."],
    ["Belum GenieACS", "modem pelanggan yang belum bisa dikelola jarak jauh."],
    ["Sesi = ONU online", "dua hitungan jaringan yang sama menandakan data konsisten."],
  ],
};

function jamWib(unix: number | null): string {
  if (!unix) return "belum sinkron";
  return (
    new Date(unix * 1000).toLocaleTimeString("id-ID", {
      hour: "2-digit", minute: "2-digit", timeZone: "Asia/Jakarta",
    }) + " WIB"
  );
}
function fmt(v: number | null | undefined, d = 2): string {
  if (v === null || v === undefined) return "—";
  return v.toLocaleString("id-ID", { minimumFractionDigits: d, maximumFractionDigits: d });
}
function rxClass(rx: number | null): string {
  if (rx === null) return "text-muted-foreground";
  if (rx <= -30) return "text-destructive";
  if (rx <= -26) return "text-warning";
  return "text-foreground";
}
function levelPill(level: string, count: number) {
  return (
    <span className={cn("rounded-full px-2 py-0.5 text-[11px] font-bold",
      level === "bad" ? "bg-destructive/15 text-destructive"
        : level === "warn" ? "bg-warning/15 text-warning"
        : "bg-success/15 text-success")}>
      {count}
    </span>
  );
}

function Kpi({ label, value, sub, valueClass }: {
  label: string; value: string; sub: string; valueClass?: string;
}) {
  return (
    <Card className="gap-0 rounded-lg py-2 shadow-xs">
      <CardHeader className="gap-0 px-3 pb-0">
        <span className="text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
          {label} <span aria-hidden="true">ⓘ</span>
        </span>
      </CardHeader>
      <CardContent className="px-3 pt-0.5">
        <div className={cn("text-xl leading-6 font-bold", valueClass)}>{value}</div>
        <div className="truncate text-[11px] text-muted-foreground" title={sub}>{sub}</div>
      </CardContent>
    </Card>
  );
}

function Explain({ tab }: { tab: TabId }) {
  return (
    <Card className="flex max-h-40 shrink-0 flex-col gap-0 rounded-lg border-warning/40 py-2 shadow-xs max-lg:max-h-none">
      <CardHeader className="shrink-0 gap-0 px-3 pb-0">
        <h2 className="text-sm font-semibold text-warning">ⓘ Penjelasan setiap detail halaman ini</h2>
      </CardHeader>
      <CardContent className="min-h-0 flex-1 overflow-y-auto px-3 pt-1 max-lg:overflow-visible">
        <div className="grid gap-x-6 lg:grid-cols-2">
          {EXPLAIN[tab].map(([k, v]) => (
            <div key={k} className="border-b border-border/60 py-1 text-xs last:border-b-0">
              <b>{k}</b> — <span className="text-muted-foreground">{v}</span>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

function Skeleton() {
  return (
    <div role="status" aria-busy="true" aria-label="Memuat inventaris dan IPAM"
      className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
      <span className="sr-only">Memuat inventaris dan IPAM…</span>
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
      <div className="skeleton-glossy min-h-0 flex-1 rounded-lg" aria-hidden="true" />
    </div>
  );
}

const inputCls = "min-w-0 rounded-md border bg-background px-2 py-1 text-xs";
const btnCls = "shrink-0 rounded-md bg-primary px-2.5 py-1 text-xs font-semibold text-primary-foreground hover:opacity-90";
const btn2Cls = "shrink-0 rounded-md border px-2.5 py-1 text-xs font-medium hover:bg-secondary";

export function InventarisBoard() {
  const [tab, setTab] = useState<TabId>("cpe");
  const [data, setData] = useState<PageData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [poolFilter, setPoolFilter] = useState("");
  const [subnet, setSubnet] = useState("");
  const [subnetRes, setSubnetRes] = useState<string | null>(null);
  const [reserve, setReserve] = useState({ address: "", poolName: "", customerName: "", username: "", reason: "" });
  const [item, setItem] = useState({ name: "", unit: "unit", minStock: "0", opening: "0" });
  const [move, setMove] = useState({ itemId: "", kind: "keluar", qty: "1", customerName: "", technician: "", note: "" });
  const inflight = useRef(false);

  const load = useCallback(async () => {
    if (inflight.current) return;
    inflight.current = true;
    try {
      setData(await backendGet<PageData>("/api/v1/inventaris"));
      setError(null);
    } catch {
      setError("Data inventaris & IPAM belum masuk dari backend Go.");
    } finally {
      inflight.current = false;
    }
  }, []);

  useEffect(() => {
    void load();
    const t = setInterval(() => void load(), 60_000);
    return () => clearInterval(t);
  }, [load]);

  const act = useCallback(async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      setNotice(ok);
      setError(null);
      await load();
    } catch (e) {
      setNotice(null);
      setError(e instanceof Error ? e.message : "Aksi gagal.");
    }
  }, [load]);

  const usedFiltered = useMemo(() => {
    if (!data) return [];
    const q = search.trim().toLowerCase();
    return data.used.filter((u) =>
      (!poolFilter || u.pool === poolFilter) &&
      (!q || [u.address, u.customerName, u.username, u.pool]
        .some((v) => v.toLowerCase().includes(q))));
  }, [data, search, poolFilter]);

  if (!data) {
    return error ? (
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2 text-sm text-muted-foreground">
        <p>{error}</p>
        <button type="button" onClick={() => void load()} className={btn2Cls}>Coba lagi</button>
      </div>
    ) : <Skeleton />;
  }

  const cpe = data.cpe;
  const usedTotal = data.pools.reduce((a, p) => a + p.used, 0);
  const dupFinding = data.findings.find((f) => f.kind === "ip_dobel");
  const historyPools = [...new Set(data.history.map((h) => h.pool))]
    .filter((name) => data.history.some((h) => h.pool === name && h.used > 0)).slice(0, 4);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto lg:overflow-hidden">
      <div role="tablist" aria-label="Tab Inventaris dan IPAM"
        className="flex shrink-0 gap-1 overflow-x-auto rounded-lg border bg-card p-1">
        {TABS.map((t) => (
          <button key={t.id} type="button" role="tab" aria-selected={tab === t.id}
            onClick={() => setTab(t.id)}
            className={cn("min-w-0 flex-1 shrink-0 rounded-md px-2 py-1.5 text-xs font-medium whitespace-nowrap text-muted-foreground hover:text-foreground",
              tab === t.id && t.active)}>
            {t.label} <span aria-hidden="true">ⓘ</span>
          </button>
        ))}
      </div>
      <p className="shrink-0 text-[11px] text-muted-foreground">
        Data asli · MikroTik sinkron {jamWib(data.syncedAt)} · OLT tangkapan {jamWib(cpe.capturedAt)} ·
        backend Go, konfigurasi MikroTik tidak diubah dari halaman ini
      </p>
      {notice ? <p className="shrink-0 text-[11px] text-success">{notice}</p> : null}
      {error ? <p className="shrink-0 text-[11px] text-warning">{error}</p> : null}

      {tab === "cpe" && (
        <>
          <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
            <Kpi label="Pelanggan" value={String(cpe.customers)}
              sub={`${cpe.lunas} lunas · ${cpe.isolir} isolir · ${cpe.online} online`} />
            <Kpi label="Baris ONU di OLT" value={String(cpe.onuRows)} valueClass="text-primary"
              sub={`${cpe.onuOnline} online · ${cpe.onuOffline} offline (baris lama)`} />
            <Kpi label="ONU terpetakan" value={String(cpe.mapped)} valueClass="text-success"
              sub={`${cpe.unmapped} belum terpetakan ke pelanggan`} />
            <Kpi label="GenieACS terdaftar" value={cpe.genieacs === null ? "—" : String(cpe.genieacs)}
              sub="modem bisa dikelola jarak jauh" />
          </div>
          <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.65fr_1fr]">
            <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
              <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                <h2 className="text-sm font-semibold">Redaman terlemah — data asli OLT ⓘ</h2>
                <p className="text-[11px] text-muted-foreground">
                  Nama pelanggan · PON/ONU · Rx dBm · model · status — scroll di dalam card
                </p>
              </CardHeader>
              <CardContent className="min-h-0 flex-1 px-3 pt-1">
                <div className="h-full overflow-y-auto max-lg:max-h-80">
                  <table className="w-full text-xs">
                    <thead className="sticky top-0 bg-card">
                      <tr className="border-b text-left text-muted-foreground">
                        <th className="py-1 pr-2 font-medium">Pelanggan</th>
                        <th className="py-1 pr-2 font-medium">PON/ONU</th>
                        <th className="py-1 pr-2 text-right font-medium">Rx</th>
                        <th className="py-1 pr-2 font-medium max-md:hidden">Model</th>
                        <th className="py-1 font-medium">Status</th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.worst.map((r, i) => (
                        <tr key={i} className="border-b border-border/60 last:border-b-0">
                          <td className={cn("max-w-0 truncate py-1.5 pr-2 font-medium", !r.mapped && "text-warning")} title={r.customerName}>
                            {r.customerName}
                          </td>
                          <td className="py-1.5 pr-2 text-muted-foreground">{r.pon}/{r.onu}</td>
                          <td className={cn("py-1.5 pr-2 text-right font-semibold tabular-nums", rxClass(r.rx))}>{fmt(r.rx)}</td>
                          <td className="py-1.5 pr-2 text-muted-foreground max-md:hidden">{r.model || "—"}</td>
                          <td className="py-1.5">
                            <span className={cn("rounded-full px-2 py-0.5 text-[11px] font-bold",
                              r.rx !== null && r.rx <= -30 ? "bg-destructive/15 text-destructive"
                                : r.rx !== null && r.rx <= -26 ? "bg-warning/15 text-warning"
                                : "bg-success/15 text-success")}>
                              {!r.mapped ? "Tanpa nama" : r.rx !== null && r.rx <= -30 ? "Kritis"
                                : r.rx !== null && r.rx <= -26 ? "Lemah" : "Online"}
                            </span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </CardContent>
            </Card>
            <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
              <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                <h2 className="text-sm font-semibold">ONU per PON ⓘ</h2>
                <p className="text-[11px] text-muted-foreground">
                  Total {cpe.onuRows} baris · angka kanan = terpetakan/total · model:{" "}
                  {Object.entries(data.models).map(([m, n]) => `${m} ${n}`).join(", ")}
                </p>
              </CardHeader>
              <CardContent className="min-h-0 flex-1 overflow-y-auto px-3 pt-1">
                {data.pons.map((p) => (
                  <div key={p.pon} className="py-1">
                    <div className="flex justify-between text-xs">
                      <span>PON{p.pon}</span>
                      <b>{p.mapped}/{p.total} ONU · {p.online} online</b>
                    </div>
                    <div className="mt-1 h-2 overflow-hidden rounded-full bg-muted">
                      <div className="h-full rounded-full bg-success"
                        style={{ width: `${p.total ? (p.mapped / p.total) * 100 : 0}%` }} />
                    </div>
                  </div>
                ))}
              </CardContent>
            </Card>
          </div>
        </>
      )}

      {tab === "ipam" && (
        <>
          <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
            <Kpi label="Pool di MikroTik" value={String(data.pools.length)}
              sub="banyak alias rentang sama, lihat temuan" />
            <Kpi label="Alamat terpakai" value={String(usedTotal)} valueClass="text-success"
              sub="normal + isolir + TR-069" />
            <Kpi label="Sesi PPPoE aktif" value={String(data.sessions)}
              sub={`secret lokal ${data.secretLocal} · autentikasi RADIUS`} />
            <Kpi label="IP dobel" value={String(dupFinding?.count ?? 0)}
              valueClass={dupFinding?.count ? "text-destructive" : "text-success"}
              sub="bentrok alamat aktif" />
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            <input className={cn(inputCls, "w-56")} placeholder="Cari IP / pelanggan / username ⓘ"
              value={search} onChange={(e) => setSearch(e.target.value)} aria-label="Cari IP pelanggan username" />
            {poolFilter ? (
              <button type="button" className={btn2Cls} onClick={() => setPoolFilter("")}>
                Pool: {poolFilter} ✕
              </button>
            ) : null}
            <button type="button" className={btn2Cls}
              onClick={() => void act(() => backendDownload("/api/v1/inventaris/export.csv?kind=pools", "ipam-pool.csv"), "CSV pool diunduh.")}>
              Ekspor CSV Pool ⓘ
            </button>
            <button type="button" className={btn2Cls}
              onClick={() => void act(() => backendDownload("/api/v1/inventaris/export.csv?kind=used", "ipam-alamat-terpakai.csv"), "CSV alamat terpakai diunduh.")}>
              Ekspor CSV Alamat ⓘ
            </button>
            <button type="button" className={btnCls}
              onClick={() => void act(() => backendPost("/api/v1/inventaris/sync"), "Sinkron IPAM selesai, data diperbarui.")}>
              Sinkron Sekarang ⓘ
            </button>
          </div>
          <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.65fr_1fr]">
            <div className="flex min-h-0 flex-col gap-2">
              <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Semua pool MikroTik ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Klik pool = saring alamat terpakainya · scroll di dalam card</p>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 px-3 pt-1">
                  <div className="h-full overflow-y-auto max-lg:max-h-72">
                    <table className="w-full text-xs">
                      <thead className="sticky top-0 bg-card">
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-1 pr-2 font-medium">Pool</th>
                          <th className="py-1 pr-2 font-medium max-md:hidden">Rentang</th>
                          <th className="py-1 pr-2 text-right font-medium">Terpakai</th>
                          <th className="py-1 pr-2 text-right font-medium max-md:hidden">Bebas</th>
                          <th className="py-1 font-medium">Untuk</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.pools.map((p) => (
                          <tr key={p.name} className={cn("border-b border-border/60 last:border-b-0",
                            poolFilter === p.name && "bg-secondary/60")}>
                            <td className="max-w-0 py-1.5 pr-2">
                              <button type="button" className="block w-full truncate text-left font-medium hover:underline"
                                title={`${p.name} · gateway ${p.gateway || "—"} · profile ${p.profiles || "—"}`}
                                onClick={() => setPoolFilter(poolFilter === p.name ? "" : p.name)}>
                                {p.name}
                              </button>
                            </td>
                            <td className="py-1.5 pr-2 whitespace-nowrap text-muted-foreground max-md:hidden">{p.ranges}</td>
                            <td className="py-1.5 pr-2 text-right font-semibold tabular-nums">
                              {p.used}<span className="text-muted-foreground">/{p.total} ({fmt(p.percent, 1)}%)</span>
                            </td>
                            <td className="py-1.5 pr-2 text-right tabular-nums max-md:hidden">{p.free}</td>
                            <td className="py-1.5 text-muted-foreground">
                              {p.kind === "normal" ? "PPPoE normal" : p.kind === "isolir" ? "PPPoE isolir"
                                : p.kind === "tr069" ? "Manajemen modem" : "Lain"}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </CardContent>
              </Card>
              <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Alamat terpakai ({usedFiltered.length}) ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">IP · nama pelanggan · PPPoE · PON · lama sesi</p>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 px-3 pt-1">
                  <div className="h-full overflow-y-auto max-lg:max-h-72">
                    <table className="w-full text-xs">
                      <thead className="sticky top-0 bg-card">
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-1 pr-2 font-medium">Alamat</th>
                          <th className="py-1 pr-2 font-medium">Pelanggan</th>
                          <th className="py-1 pr-2 font-medium max-md:hidden">PPPoE</th>
                          <th className="py-1 pr-2 font-medium">PON</th>
                          <th className="py-1 font-medium max-md:hidden">Lama sesi</th>
                        </tr>
                      </thead>
                      <tbody>
                        {usedFiltered.map((u, i) => (
                          <tr key={i} className="border-b border-border/60 last:border-b-0">
                            <td className="py-1.5 pr-2 font-medium tabular-nums">{u.address}</td>
                            <td className="max-w-0 truncate py-1.5 pr-2" title={u.customerName || u.pool}>
                              {u.customerName || <span className="text-muted-foreground">{u.pool}</span>}
                            </td>
                            <td className="max-w-0 truncate py-1.5 pr-2 text-muted-foreground max-md:hidden">{u.username || "—"}</td>
                            <td className="py-1.5 pr-2">{u.pon ?? "—"}</td>
                            <td className="py-1.5 text-muted-foreground max-md:hidden">{u.uptime || "—"}</td>
                          </tr>
                        ))}
                        {usedFiltered.length === 0 ? (
                          <tr><td colSpan={5} className="py-3 text-center text-muted-foreground">
                            Tidak ada alamat cocok dengan pencarian/saringan
                          </td></tr>
                        ) : null}
                      </tbody>
                    </table>
                  </div>
                </CardContent>
              </Card>
            </div>
            <div className="flex min-h-0 flex-col gap-2 overflow-y-auto max-lg:overflow-visible">
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Temuan IPAM otomatis ⓘ</h2>
                </CardHeader>
                <CardContent className="px-3 pt-1">
                  {data.findings.map((f) => (
                    <div key={f.kind} className="flex items-start justify-between gap-2 border-b border-border/60 py-1.5 text-xs last:border-b-0">
                      <span><b>{f.label}</b><br /><span className="text-muted-foreground">{f.action}</span></span>
                      {levelPill(f.level, f.count)}
                    </div>
                  ))}
                </CardContent>
              </Card>
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Kalkulator subnet ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Cek CIDR terhadap pool existing</p>
                </CardHeader>
                <CardContent className="space-y-1.5 px-3 pt-1">
                  <div className="flex gap-1.5">
                    <input className={cn(inputCls, "flex-1")} placeholder="172.16.0.0/20"
                      value={subnet} onChange={(e) => setSubnet(e.target.value)} aria-label="CIDR subnet" />
                    <button type="button" className={btnCls} onClick={() => void act(async () => {
                      const r = await backendGet<{ total: number; usable: number; network: string;
                        broadcast: string; overlaps: string[]; usedInside: number }>(
                        "/api/v1/inventaris/subnet", { cidr: subnet });
                      setSubnetRes(`${r.network}–${r.broadcast} · total ${r.total} · bisa dipakai ${r.usable} · ` +
                        `tumpang tindih: ${r.overlaps.join(", ") || "tidak ada"} · terpakai di dalam: ${r.usedInside}`);
                    }, "Kalkulator subnet selesai.")}>Hitung</button>
                  </div>
                  {subnetRes ? <p className="text-xs">{subnetRes}</p> : null}
                </CardContent>
              </Card>
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Reservasi alamat statis ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Catatan database NOC + audit, MikroTik tidak diubah</p>
                </CardHeader>
                <CardContent className="space-y-1.5 px-3 pt-1">
                  {data.reservations.map((r) => (
                    <div key={r.id} className="flex items-center justify-between gap-2 border-b border-border/60 py-1 text-xs last:border-b-0">
                      <span><b className="tabular-nums">{r.address}</b> · {r.customerName}
                        <br /><span className="text-muted-foreground">{r.reason} · {jamWib(r.createdAt)}</span></span>
                      <button type="button" className={btn2Cls}
                        onClick={() => void act(() => backendPost("/api/v1/inventaris/reservations/release", { id: r.id }),
                          `Reservasi ${r.address} dilepas.`)}>Lepas</button>
                    </div>
                  ))}
                  <div className="grid grid-cols-2 gap-1.5">
                    <input className={inputCls} placeholder="Alamat IP" aria-label="Alamat reservasi"
                      value={reserve.address} onChange={(e) => setReserve({ ...reserve, address: e.target.value })} />
                    <input className={inputCls} placeholder="Nama pelanggan" aria-label="Pelanggan reservasi"
                      value={reserve.customerName} onChange={(e) => setReserve({ ...reserve, customerName: e.target.value })} />
                    <input className={inputCls} placeholder="Pool (boleh kosong)" aria-label="Pool reservasi"
                      value={reserve.poolName} onChange={(e) => setReserve({ ...reserve, poolName: e.target.value })} />
                    <input className={inputCls} placeholder="PPPoE (boleh kosong)" aria-label="PPPoE reservasi"
                      value={reserve.username} onChange={(e) => setReserve({ ...reserve, username: e.target.value })} />
                  </div>
                  <div className="flex gap-1.5">
                    <input className={cn(inputCls, "flex-1")} placeholder="Alasan reservasi (wajib)" aria-label="Alasan reservasi"
                      value={reserve.reason} onChange={(e) => setReserve({ ...reserve, reason: e.target.value })} />
                    <button type="button" className={btnCls}
                      onClick={() => void act(() => backendPost("/api/v1/inventaris/reservations", reserve),
                        `Reservasi ${reserve.address} tersimpan.`)}>Reservasi</button>
                  </div>
                </CardContent>
              </Card>
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Grafik utilisasi pool 7 hari ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Snapshot Go tiap 5 menit, pool terpakai teratas</p>
                </CardHeader>
                <CardContent className="px-3 pt-1">
                  {historyPools.length === 0 ? (
                    <p className="text-xs text-muted-foreground">Snapshot pertama tersimpan sesudah sinkron, grafik terbentuk tiap 5 menit.</p>
                  ) : historyPools.map((name) => {
                    const pts = data.history.filter((h) => h.pool === name);
                    const max = Math.max(1, ...pts.map((p) => p.used));
                    const line = pts.map((p, i) =>
                      `${(i / Math.max(1, pts.length - 1)) * 300},${36 - (p.used / max) * 32}`).join(" ");
                    return (
                      <div key={name} className="py-1">
                        <div className="flex justify-between text-[11px]">
                          <span className="truncate">{name}</span>
                          <b>{pts[pts.length - 1]?.used ?? 0} terpakai</b>
                        </div>
                        <svg viewBox="0 0 300 40" preserveAspectRatio="none" className="h-10 w-full"
                          role="img" aria-label={`Grafik utilisasi ${name}`}>
                          {pts.length > 1 ? (
                            <polyline points={line} fill="none" stroke="var(--success)"
                              strokeWidth="2" vectorEffect="non-scaling-stroke" />
                          ) : null}
                        </svg>
                      </div>
                    );
                  })}
                </CardContent>
              </Card>
            </div>
          </div>
        </>
      )}

      {tab === "stok" && (
        <>
          <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
            <Kpi label="Jenis material" value={String(data.stockItems.length)}
              sub={data.stockItems.length ? "tercatat di database NOC" : "belum pernah dicatat"} />
            <Kpi label="Stok menipis" value={String(data.stockItems.filter((i) => i.low).length)}
              valueClass="text-warning" sub="di bawah/sama stok minimum" />
            <Kpi label="Mutasi tercatat" value={String(data.movements.length)}
              sub="100 mutasi terakhir ditampilkan" />
            <Kpi label="Nilai stok"
              value={data.stockItems.some((i) => i.price !== null)
                ? `Rp${fmt(data.stockItems.reduce((a, i) => a + i.stock * (i.price ?? 0), 0), 0)}` : "—"}
              sub="harga beli terakhir × stok" />
          </div>
          <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.65fr_1fr]">
            <div className="flex min-h-0 flex-col gap-2">
              <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Stok material ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">
                    {data.stockItems.length === 0
                      ? "Belum ada data asli: hitung gudang (opname), input stok awal di kanan, sesudah itu halaman ini hidup."
                      : "Stok = awal + masuk − keluar, scroll di dalam card"}
                  </p>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 px-3 pt-1">
                  <div className="h-full overflow-y-auto max-lg:max-h-72">
                    <table className="w-full text-xs">
                      <thead className="sticky top-0 bg-card">
                        <tr className="border-b text-left text-muted-foreground">
                          <th className="py-1 pr-2 font-medium">Material</th>
                          <th className="py-1 pr-2 text-right font-medium">Stok</th>
                          <th className="py-1 pr-2 text-right font-medium">Min.</th>
                          <th className="py-1 font-medium">Status</th>
                        </tr>
                      </thead>
                      <tbody>
                        {data.stockItems.map((i) => (
                          <tr key={i.id} className="border-b border-border/60 last:border-b-0">
                            <td className="py-1.5 pr-2 font-medium">{i.name}</td>
                            <td className={cn("py-1.5 pr-2 text-right font-semibold tabular-nums", i.low && "text-warning")}>
                              {fmt(i.stock, i.stock % 1 ? 2 : 0)} {i.unit}
                            </td>
                            <td className="py-1.5 pr-2 text-right tabular-nums">{fmt(i.minStock, 0)}</td>
                            <td className="py-1.5">{levelPill(i.low ? "warn" : "ok", i.low ? 0 : 0) && (
                              <span className={cn("rounded-full px-2 py-0.5 text-[11px] font-bold",
                                i.low ? "bg-warning/15 text-warning" : "bg-success/15 text-success")}>
                                {i.low ? "Menipis" : "Aman"}
                              </span>)}</td>
                          </tr>
                        ))}
                        {data.stockItems.length === 0 ? (
                          <tr><td colSpan={4} className="py-3 text-center text-muted-foreground">
                            Usulan awal: ONU semua model (unit), kabel dropcore (meter),
                            splitter 1:4/1:8 (unit), konektor SC/APC (pcs), ODP (unit)
                          </td></tr>
                        ) : null}
                      </tbody>
                    </table>
                  </div>
                </CardContent>
              </Card>
              <Card className="flex min-h-0 flex-1 flex-col gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">Mutasi terakhir ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Siapa, untuk pelanggan/teknisi mana, kapan</p>
                </CardHeader>
                <CardContent className="min-h-0 flex-1 px-3 pt-1">
                  <div className="h-full overflow-y-auto max-lg:max-h-72">
                    {data.movements.map((m) => (
                      <div key={m.id} className="flex justify-between gap-2 border-b border-border/60 py-1.5 text-xs last:border-b-0">
                        <span>
                          <b className={m.kind === "keluar" ? "text-warning" : "text-success"}>
                            {m.kind === "awal" ? "Stok awal" : m.kind}
                          </b>{" "}
                          {fmt(m.qty, m.qty % 1 ? 2 : 0)} {m.unit} {m.itemName}
                          <br />
                          <span className="text-muted-foreground">
                            {[m.customerName, m.technician, m.note].filter(Boolean).join(" · ") || "—"}
                          </span>
                        </span>
                        <span className="shrink-0 text-muted-foreground">{jamWib(m.createdAt)}</span>
                      </div>
                    ))}
                    {data.movements.length === 0 ? (
                      <p className="py-3 text-center text-xs text-muted-foreground">Belum ada mutasi tercatat.</p>
                    ) : null}
                  </div>
                </CardContent>
              </Card>
            </div>
            <div className="flex min-h-0 flex-col gap-2 overflow-y-auto max-lg:overflow-visible">
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">+ Catat stok awal / material baru ⓘ</h2>
                </CardHeader>
                <CardContent className="space-y-1.5 px-3 pt-1">
                  <input className={cn(inputCls, "w-full")} placeholder="Nama material, mis. ONU FD511GW"
                    aria-label="Nama material" value={item.name}
                    onChange={(e) => setItem({ ...item, name: e.target.value })} />
                  <div className="grid grid-cols-3 gap-1.5">
                    <input className={inputCls} placeholder="Satuan" aria-label="Satuan" value={item.unit}
                      onChange={(e) => setItem({ ...item, unit: e.target.value })} />
                    <input className={inputCls} placeholder="Stok awal" aria-label="Stok awal" inputMode="decimal"
                      value={item.opening} onChange={(e) => setItem({ ...item, opening: e.target.value })} />
                    <input className={inputCls} placeholder="Stok min." aria-label="Stok minimum" inputMode="decimal"
                      value={item.minStock} onChange={(e) => setItem({ ...item, minStock: e.target.value })} />
                  </div>
                  <button type="button" className={btnCls} onClick={() => void act(
                    () => backendPost("/api/v1/inventaris/stock/items", {
                      name: item.name, unit: item.unit,
                      minStock: Number(item.minStock) || 0, opening: Number(item.opening) || 0,
                    }), `Material ${item.name} tersimpan.`)}>Simpan Material</button>
                </CardContent>
              </Card>
              <Card className="shrink-0 gap-0 rounded-lg py-2 shadow-xs">
                <CardHeader className="gap-0 px-3 pb-0">
                  <h2 className="text-sm font-semibold">+ Catat mutasi ⓘ</h2>
                  <p className="text-[11px] text-muted-foreground">Keluar wajib sebut pelanggan atau teknisi, stok tidak boleh negatif</p>
                </CardHeader>
                <CardContent className="space-y-1.5 px-3 pt-1">
                  <select className={cn(inputCls, "w-full")} aria-label="Material mutasi" value={move.itemId}
                    onChange={(e) => setMove({ ...move, itemId: e.target.value })}>
                    <option value="">Pilih material…</option>
                    {data.stockItems.map((i) => (
                      <option key={i.id} value={i.id}>{i.name} (stok {fmt(i.stock, 0)} {i.unit})</option>
                    ))}
                  </select>
                  <div className="grid grid-cols-2 gap-1.5">
                    <select className={inputCls} aria-label="Jenis mutasi" value={move.kind}
                      onChange={(e) => setMove({ ...move, kind: e.target.value })}>
                      <option value="keluar">Keluar</option>
                      <option value="masuk">Masuk</option>
                    </select>
                    <input className={inputCls} placeholder="Jumlah" aria-label="Jumlah mutasi" inputMode="decimal"
                      value={move.qty} onChange={(e) => setMove({ ...move, qty: e.target.value })} />
                    <input className={inputCls} placeholder="Pelanggan" aria-label="Pelanggan mutasi"
                      value={move.customerName} onChange={(e) => setMove({ ...move, customerName: e.target.value })} />
                    <input className={inputCls} placeholder="Teknisi" aria-label="Teknisi mutasi"
                      value={move.technician} onChange={(e) => setMove({ ...move, technician: e.target.value })} />
                  </div>
                  <input className={cn(inputCls, "w-full")} placeholder="Catatan (boleh kosong)" aria-label="Catatan mutasi"
                    value={move.note} onChange={(e) => setMove({ ...move, note: e.target.value })} />
                  <button type="button" className={btnCls} onClick={() => void act(
                    () => backendPost("/api/v1/inventaris/stock/movements", {
                      ...move, qty: Number(move.qty) || 0,
                    }), "Mutasi stok tersimpan.")}>Simpan Mutasi</button>
                </CardContent>
              </Card>
            </div>
          </div>
        </>
      )}

      {tab === "rekon" && (
        <>
          <div className="grid shrink-0 grid-cols-2 gap-2 lg:grid-cols-4">
            <Kpi label="Pelanggan NOC" value={String(cpe.customers)} sub="database pelanggan" />
            <Kpi label="Baris ONU OLT" value={String(cpe.onuRows)} valueClass="text-primary"
              sub={`${cpe.onuOnline} online · ${cpe.onuOffline} offline lama`} />
            <Kpi label="Cocok persis" value={String(cpe.mapped)} valueClass="text-success"
              sub="pelanggan ↔ ONU" />
            <Kpi label="Selisih" value={String(cpe.unmapped + data.customersNoOnu.length)}
              valueClass="text-destructive"
              sub={`${cpe.unmapped} ONU + ${data.customersNoOnu.length} pelanggan`} />
          </div>
          <div className="grid min-h-0 flex-1 gap-2 lg:grid-cols-[1.65fr_1fr]">
            <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
              <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                <h2 className="text-sm font-semibold">Selisih asli yang harus dibereskan ⓘ</h2>
                <p className="text-[11px] text-muted-foreground">
                  Hasil pencocokan database {jamWib(cpe.capturedAt)} — tidak ditebak
                  {data.customersNoOnu.length
                    ? ` · tanpa ONU: ${data.customersNoOnu.join(", ")}` : ""}
                </p>
              </CardHeader>
              <CardContent className="min-h-0 flex-1 overflow-y-auto px-3 pt-1">
                {data.rekon.map((r) => (
                  <div key={r.kind} className="flex items-start justify-between gap-2 border-b border-border/60 py-2 text-xs last:border-b-0">
                    <span><b>{r.label}</b><br /><span className="text-muted-foreground">{r.action}</span></span>
                    {levelPill(r.level, r.count)}
                  </div>
                ))}
              </CardContent>
            </Card>
            <Card className="flex min-h-0 flex-col gap-0 rounded-lg py-2 shadow-xs">
              <CardHeader className="shrink-0 gap-0 px-3 pb-0">
                <h2 className="text-sm font-semibold">Kemajuan pencocokan ⓘ</h2>
                <p className="text-[11px] text-muted-foreground">Target: semua pelanggan terpetakan, sisa ONU berlabel jelas</p>
              </CardHeader>
              <CardContent className="space-y-3 px-3 pt-2">
                <div>
                  <div className="flex justify-between text-xs">
                    <span>Cocok persis</span>
                    <b className="text-success">{cpe.mapped} / {cpe.customers}</b>
                  </div>
                  <div className="mt-1 h-2 overflow-hidden rounded-full bg-muted">
                    <div className="h-full rounded-full bg-success"
                      style={{ width: `${cpe.customers ? (cpe.mapped / cpe.customers) * 100 : 0}%` }} />
                  </div>
                </div>
                <div className="flex justify-between text-xs">
                  <span>Sesi PPPoE aktif = ONU online</span>
                  <b className={data.sessions === cpe.onuOnline ? "text-success" : "text-warning"}>
                    {data.sessions} = {cpe.onuOnline}
                  </b>
                </div>
                <button type="button" className={btnCls}
                  onClick={() => void act(() => backendPost("/api/v1/inventaris/sync"),
                    "Pencocokan ulang selesai, data diperbarui.")}>
                  Cocokkan Ulang Sekarang ⓘ
                </button>
              </CardContent>
            </Card>
          </div>
        </>
      )}

      <Explain tab={tab} />
    </div>
  );
}
