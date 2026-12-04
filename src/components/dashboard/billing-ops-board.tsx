"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { Eye, Plug, Plus, QrCode, RefreshCw, Save, Trash2 } from "lucide-react";
import { useCanDo } from "@/components/access";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PAYMENT_KIND_LABEL, type PaymentMethod } from "@/lib/bot/invoice";
import { billingOverview, billingPreviewHref, billingSections } from "@/lib/dashboard/billing-sections";
import { cn } from "cn";

// Operasional billing di aplikasi NOC: cara bayar untuk invoice WhatsApp, log/antrian invoice WhatsApp beserta
// pratinjau gambarnya (QR verifikasi), riwayat sinkron RunsNet, dan akun RunsNet. Tiap bagian = halaman /app/billing/<slug>
// (lihat billing-sections.ts). Server tetap memeriksa izin.

type Method = PaymentMethod & { id: string };
type Notice = { invoiceCode: string; kind: "reminder" | "paid"; phone: string; sentAt?: string; custName?: string | null; amount?: number | null };
type SyncLog = { id: string; status: string; customersCount: number; invoicesCount: number; paymentsCount: number; errorMessage: string | null; startedAt: string; completedAt: string | null };
type RunsnetInvoice = { invoiceCode: string; custName: string | null; periode: string | null; status: string; amount: number | null };
type Settings = { source: "env" | "database"; url: string; username: string; target: string; updatedAt: string | null };

const cell = "px-3 py-2";
const head = "px-3 py-2 text-left text-[11px] font-medium uppercase tracking-wide text-muted-foreground";
const time = (v: string | null | undefined) => (v ? new Date(v).toLocaleString("id-ID") : "—");
const rupiah = (n: number | null | undefined) => (n == null ? "—" : `Rp${Math.round(n).toLocaleString("id-ID")}`);
// Nomor HP disamarkan di layar; nomor lengkap tetap ada di database.
const maskPhone = (p: string) => (p.length > 7 ? `${p.slice(0, 5)}•••${p.slice(-3)}` : p);
const kindBadge = (k: Notice["kind"]) =>
  k === "paid" ? <Badge className="bg-emerald-600 text-white">Bukti lunas</Badge> : <Badge className="bg-red-600 text-white">Pengingat</Badge>;

async function api<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, { cache: "no-store", ...init, headers: { "Content-Type": "application/json", ...init?.headers } });
  if (res.status === 204) return undefined as T;
  const json = (await res.json().catch(() => null)) as { data?: T; error?: { message?: string } } | null;
  if (!res.ok) throw new Error(json?.error?.message ?? `Permintaan gagal (HTTP ${res.status}).`);
  return json?.data as T;
}
const errText = (e: unknown) => (e instanceof Error ? e.message : "Terjadi kesalahan.");

function Msg({ msg }: { msg: { ok: boolean; text: string } | null }) {
  if (!msg) return null;
  return (
    <p role="status" className={cn("text-sm", msg.ok ? "text-emerald-600" : "text-destructive")}>
      {msg.text}
    </p>
  );
}

function Empty({ show, text }: { show: boolean; text: string }) {
  return show ? <p className="px-3 py-6 text-center text-sm text-muted-foreground">{text}</p> : null;
}

function MethodsPanel({ canManage }: { canManage: boolean }) {
  const [rows, setRows] = useState<Method[] | null>(null);
  const [form, setForm] = useState({ kind: "bank" as Method["kind"], name: "", accountNumber: "", accountName: "" });
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const load = useCallback(() => api<Method[]>("/api/payment-methods").then(setRows).catch((e) => setMsg({ ok: false, text: errText(e) })), []);
  useEffect(() => void load(), [load]);

  async function add(e: React.FormEvent) {
    e.preventDefault();
    if (busy || !form.name.trim()) return;
    setBusy(true);
    setMsg(null);
    try {
      await api("/api/payment-methods", { method: "POST", body: JSON.stringify(form) });
      setForm((f) => ({ ...f, name: "", accountNumber: "", accountName: "" }));
      setMsg({ ok: true, text: "Metode pembayaran ditambahkan. Invoice berikutnya langsung memakainya." });
      await load();
    } catch (err) {
      setMsg({ ok: false, text: errText(err) });
    } finally {
      setBusy(false);
    }
  }

  async function remove(m: Method) {
    if (busy || !window.confirm(`Hapus metode "${m.name}" dari invoice?`)) return;
    setBusy(true);
    setMsg(null);
    try {
      await api(`/api/payment-methods/${m.id}`, { method: "DELETE" });
      setMsg({ ok: true, text: `"${m.name}" dihapus.` });
      await load();
    } catch (err) {
      setMsg({ ok: false, text: errText(err) });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-4 p-4">
      <p className="text-sm text-muted-foreground">
        Tabel cara bayar yang tercetak di invoice WhatsApp pelanggan (maks. 5 baris tampil di gambar). Dikelola di sini, tidak perlu RunsNet atau
        Coolify.
      </p>
      {canManage && (
        <form onSubmit={add} className="grid gap-3 sm:grid-cols-[140px_1fr_1fr_1fr_auto] sm:items-end">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pm-kind">Jenis</Label>
            <select
              id="pm-kind"
              value={form.kind}
              onChange={(e) => setForm({ ...form, kind: e.target.value as Method["kind"] })}
              className="h-9 rounded-md border bg-background px-3 text-sm"
            >
              {Object.entries(PAYMENT_KIND_LABEL).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pm-name">Nama</Label>
            <Input id="pm-name" maxLength={40} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="BRI / Kantor Net Synergy" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pm-number">Nomor / akun</Label>
            <Input id="pm-number" maxLength={40} value={form.accountNumber} onChange={(e) => setForm({ ...form, accountNumber: e.target.value })} placeholder="1234567890" />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="pm-holder">Atas nama</Label>
            <Input id="pm-holder" maxLength={60} value={form.accountName} onChange={(e) => setForm({ ...form, accountName: e.target.value })} placeholder="Net Synergy Inovate" />
          </div>
          <Button type="submit" disabled={busy || !form.name.trim()}>
            <Plus className="size-4" aria-hidden />
            Tambah
          </Button>
        </form>
      )}
      <Msg msg={msg} />
      <div className="overflow-x-auto rounded-lg border">
        <table className="w-full text-sm">
          <thead className="border-b">
            <tr>
              <th className={head}>Metode</th>
              <th className={head}>Jenis</th>
              <th className={head}>Nomor / akun</th>
              <th className={head}>Atas nama</th>
              {canManage && <th className={head} />}
            </tr>
          </thead>
          <tbody className="divide-y">
            {rows?.map((m) => (
              <tr key={m.id}>
                <td className={cn(cell, "font-medium")}>{m.name}</td>
                <td className={cn(cell, "text-muted-foreground")}>{PAYMENT_KIND_LABEL[m.kind]}</td>
                <td className={cn(cell, "font-mono")}>{m.accountNumber ?? "—"}</td>
                <td className={cell}>{m.accountName ?? "—"}</td>
                {canManage && (
                  <td className={cn(cell, "text-right")}>
                    <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => void remove(m)} aria-label={`Hapus ${m.name}`}>
                      <Trash2 className="size-4" aria-hidden />
                    </Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
        <Empty show={rows?.length === 0} text='Belum ada metode. Invoice menulis "Ketik ADMIN untuk cara pembayaran".' />
        <Empty show={rows === null && !msg} text="Memuat…" />
      </div>
    </div>
  );
}

function useInvoiceWa() {
  const [data, setData] = useState<{ sent: Notice[]; pending: Notice[] } | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const load = useCallback(
    () =>
      api<{ sent: Notice[]; pending: Notice[] }>("/api/billing/invoice-wa")
        .then((d) => {
          setData(d);
          setMsg(null);
        })
        .catch((e) => setMsg({ ok: false, text: errText(e) })),
    [],
  );
  useEffect(() => void load(), [load]);
  return { data, msg, load };
}

function Reload({ onClick }: { onClick: () => void }) {
  return (
    <Button type="button" variant="outline" size="sm" onClick={onClick}>
      <RefreshCw className="size-4" aria-hidden />
      Muat ulang
    </Button>
  );
}

function NoticeTable({ rows, sent, onView }: { rows: Notice[]; sent: boolean; onView: (code: string) => void }) {
  return (
    <div className="overflow-x-auto rounded-lg border">
      <table className="w-full text-sm">
        <thead className="border-b">
          <tr>
            {sent && <th className={head}>Terkirim</th>}
            <th className={head}>Invoice</th>
            {sent && <th className={head}>Pelanggan</th>}
            <th className={head}>Jenis</th>
            <th className={head}>Nomor WA</th>
            {sent && <th className={cn(head, "text-right")}>Nominal</th>}
            <th className={head} />
          </tr>
        </thead>
        <tbody className="divide-y">
          {rows.map((n) => (
            <tr key={`${n.invoiceCode}|${n.kind}|${n.phone}`}>
              {sent && <td className={cn(cell, "whitespace-nowrap text-muted-foreground")}>{time(n.sentAt)}</td>}
              <td className={cn(cell, "font-mono text-xs")}>{n.invoiceCode}</td>
              {sent && <td className={cell}>{n.custName ?? "—"}</td>}
              <td className={cell}>{kindBadge(n.kind)}</td>
              <td className={cn(cell, "font-mono text-xs")}>{maskPhone(n.phone)}</td>
              {sent && <td className={cn(cell, "text-right tabular-nums")}>{rupiah(n.amount)}</td>}
              <td className={cn(cell, "text-right")}>
                <Button type="button" variant="ghost" size="sm" onClick={() => onView(n.invoiceCode)}>
                  <Eye className="size-4" aria-hidden />
                  Lihat
                </Button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <Empty show={rows.length === 0} text={sent ? "Belum ada invoice WhatsApp yang terkirim." : "Tidak ada antrian saat ini (jam kirim 08.00–20.00 WIB)."} />
    </div>
  );
}

function QueuePanel({ onView }: { onView: (code: string) => void }) {
  const { data, msg, load } = useInvoiceWa();
  return (
    <div className="flex flex-col gap-3 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">
          Invoice yang akan dikirim plugin Hermes pada putaran berikutnya (tiap 10 menit, bila <code>NOC_BOT_INVOICE=on</code>): pengingat H-3
          sebelum jatuh tempo dan bukti lunas setelah pembayaran tercatat.
        </p>
        <Reload onClick={() => void load()} />
      </div>
      <Msg msg={msg} />
      {data ? <NoticeTable rows={data.pending} sent={false} onView={onView} /> : !msg && <Empty show text="Memuat…" />}
    </div>
  );
}

function LogPanel({ onView }: { onView: (code: string) => void }) {
  const { data, msg, load } = useInvoiceWa();
  return (
    <div className="flex flex-col gap-3 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">Log pengiriman invoice WhatsApp ke pelanggan, terbaru di atas (200 terakhir).</p>
        <Reload onClick={() => void load()} />
      </div>
      <Msg msg={msg} />
      {data ? <NoticeTable rows={data.sent} sent onView={onView} /> : !msg && <Empty show text="Memuat…" />}
    </div>
  );
}

function PreviewPanel({ initial }: { initial: string }) {
  // Kolom = cari/ketik kode; memilih dari daftar tidak mengisinya (supaya daftar tidak ikut tersaring).
  const [code, setCode] = useState("");
  const [preview, setPreview] = useState<{ code: string; at: number } | null>(initial ? { code: initial, at: 0 } : null);
  const [imgError, setImgError] = useState(false);
  const [list, setList] = useState<RunsnetInvoice[] | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const show = useCallback((c: string) => {
    setImgError(false);
    setPreview({ code: c.trim(), at: Date.now() });
  }, []);
  // Invoice RunsNet terbaru (data sinkron); tanpa kode dari URL, yang terbaru langsung ditampilkan.
  useEffect(() => {
    api<RunsnetInvoice[]>("/api/billing/runsnet?tab=invoices&limit=50")
      .then((rows) => {
        setList(rows);
        if (!initial && rows[0]) show(rows[0].invoiceCode);
      })
      .catch((e) => setMsg({ ok: false, text: errText(e) }));
  }, [initial, show]);
  const q = code.trim().toLowerCase();
  const shown = list?.filter((i) => !q || i.invoiceCode.toLowerCase().includes(q) || (i.custName ?? "").toLowerCase().includes(q)) ?? [];
  return (
    <div className="flex flex-col gap-3 p-4">
      <p className="text-sm text-muted-foreground">
        Gambar persis seperti yang diterima pelanggan: invoice (merah) atau bukti lunas (hijau) dengan QR tanda tangan CS untuk verifikasi.
        Status dibaca saat ini dari data RunsNet. Pilih invoice dari daftar atau ketik kodenya.
      </p>
      <div className="grid gap-4 lg:grid-cols-[minmax(0,24rem)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-2">
          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (code.trim()) show(code);
            }}
          >
            <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder="Kode invoice atau nama pelanggan" aria-label="Kode invoice" />
            <Button type="submit" disabled={!code.trim()}>
              <QrCode className="size-4" aria-hidden />
              Tampilkan
            </Button>
          </form>
          <Msg msg={msg} />
          <ul aria-label="Invoice RunsNet terbaru" className="max-h-[28rem] divide-y overflow-y-auto rounded-lg border">
            {shown.map((i) => (
              <li key={i.invoiceCode}>
                <button
                  type="button"
                  aria-current={preview?.code === i.invoiceCode ? "true" : undefined}
                  onClick={() => show(i.invoiceCode)}
                  className={cn(
                    "flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/60",
                    preview?.code === i.invoiceCode && "bg-muted",
                  )}
                >
                  <span className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate font-medium">{i.custName ?? "—"}</span>
                    <span className="truncate font-mono text-xs text-muted-foreground">
                      {i.invoiceCode} · {i.periode ?? "—"}
                    </span>
                  </span>
                  <span className="shrink-0 text-right">
                    <Badge className={cn("text-white", i.status === "paid" ? "bg-emerald-600" : "bg-red-600")}>
                      {i.status === "paid" ? "Lunas" : i.status === "partial" ? "Sebagian" : "Belum lunas"}
                    </Badge>
                    <span className="block text-xs tabular-nums text-muted-foreground">{rupiah(i.amount)}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <Empty show={list?.length === 0} text="Belum ada invoice RunsNet. Jalankan sinkron RunsNet dulu." />
          <Empty show={list !== null && list.length > 0 && shown.length === 0} text="Tidak ada di 50 invoice terbaru; tekan Tampilkan untuk mencari kode lengkap." />
          <Empty show={list === null && !msg} text="Memuat…" />
        </div>
        {preview &&
          (imgError ? (
            <p className="text-sm text-destructive">Gambar tidak bisa dimuat: invoice tidak ditemukan atau akun ini tidak punya izin kelola CPE.</p>
          ) : (
            <div className="flex min-w-0 flex-col gap-2">
              {/* eslint-disable-next-line @next/next/no-img-element -- PNG dinamis dari API, bukan aset statis */}
              <img
                src={`/api/bot/invoices/${encodeURIComponent(preview.code)}/image?t=${preview.at}`}
                alt={`Invoice ${preview.code}`}
                className="w-full max-w-md rounded-lg border"
                onError={() => setImgError(true)}
              />
              <a
                href={`/api/bot/invoices/${encodeURIComponent(preview.code)}/image`}
                target="_blank"
                rel="noopener noreferrer"
                className="text-sm text-primary hover:underline"
              >
                Buka gambar ukuran penuh
              </a>
            </div>
          ))}
      </div>
    </div>
  );
}

function SyncLogPanel() {
  const [rows, setRows] = useState<SyncLog[] | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const load = useCallback(() => api<SyncLog[]>("/api/billing/runsnet/logs").then(setRows).catch((e) => setMsg({ ok: false, text: errText(e) })), []);
  useEffect(() => void load(), [load]);
  const secs = (l: SyncLog) => (l.completedAt ? `${Math.round((Date.parse(l.completedAt) - Date.parse(l.startedAt)) / 1000)} dtk` : "—");
  return (
    <div className="flex flex-col gap-3 p-4">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">Sinkron otomatis tiap 30 menit membaca menu Pelanggan, Invoice, dan Payment RunsNet (semua halaman).</p>
        <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
          <RefreshCw className="size-4" aria-hidden />
          Muat ulang
        </Button>
      </div>
      <Msg msg={msg} />
      <div className="overflow-x-auto rounded-lg border">
        <table className="w-full text-sm">
          <thead className="border-b">
            <tr>
              <th className={head}>Mulai</th>
              <th className={head}>Durasi</th>
              <th className={head}>Status</th>
              <th className={cn(head, "text-right")}>Pelanggan</th>
              <th className={cn(head, "text-right")}>Invoice</th>
              <th className={cn(head, "text-right")}>Payment</th>
              <th className={head}>Keterangan</th>
            </tr>
          </thead>
          <tbody className="divide-y">
            {rows?.map((l) => (
              <tr key={l.id}>
                <td className={cn(cell, "whitespace-nowrap")}>{time(l.startedAt)}</td>
                <td className={cn(cell, "text-muted-foreground")}>{secs(l)}</td>
                <td className={cell}>
                  <Badge className={cn("text-white", l.status === "success" ? "bg-emerald-600" : l.status === "error" ? "bg-red-600" : "bg-slate-500")}>
                    {l.status === "success" ? "Berhasil" : l.status === "error" ? "Gagal" : "Berjalan"}
                  </Badge>
                </td>
                <td className={cn(cell, "text-right tabular-nums")}>{l.customersCount}</td>
                <td className={cn(cell, "text-right tabular-nums")}>{l.invoicesCount}</td>
                <td className={cn(cell, "text-right tabular-nums")}>{l.paymentsCount}</td>
                <td className={cn(cell, "max-w-80 truncate text-xs text-destructive")} title={l.errorMessage ?? ""}>
                  {l.errorMessage ?? ""}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        <Empty show={rows?.length === 0} text="Belum ada riwayat sinkron." />
      </div>
    </div>
  );
}

function SettingsPanel() {
  const [s, setS] = useState<Settings | null>(null);
  const [form, setForm] = useState({ url: "", username: "", password: "", target: "" });
  const [busy, setBusy] = useState<"save" | "test" | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const apply = (v: Settings) => {
    setS(v);
    setForm({ url: v.url, username: v.username, password: "", target: v.target });
  };
  useEffect(() => {
    api<Settings>("/api/billing/runsnet/settings").then(apply).catch((e) => setMsg({ ok: false, text: errText(e) }));
  }, []);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy("save");
    setMsg(null);
    try {
      apply(await api<Settings>("/api/billing/runsnet/settings", { method: "PUT", body: JSON.stringify(form) }));
      setMsg({ ok: true, text: "Tersimpan (kata sandi terenkripsi). Sinkron berikutnya memakai akun ini; uji koneksi untuk memastikan." });
    } catch (err) {
      setMsg({ ok: false, text: errText(err) });
    } finally {
      setBusy(null);
    }
  }

  async function test() {
    if (busy) return;
    setBusy("test");
    setMsg(null);
    try {
      const r = await api<{ invoices: number; target: string }>("/api/billing/runsnet/settings/test", { method: "POST" });
      setMsg({ ok: true, text: `Terhubung. Menu Invoice RunsNet (${r.target}) berisi ${r.invoices} invoice.` });
    } catch (err) {
      setMsg({ ok: false, text: errText(err) });
    } finally {
      setBusy(null);
    }
  }

  return (
    <form onSubmit={save} className="flex max-w-xl flex-col gap-3 p-4">
      <p className="text-sm text-muted-foreground">
        Akun yang dipakai aplikasi untuk membaca menu Pelanggan, Invoice, dan Payment RunsNet.{" "}
        {s && (s.source === "env" ? "Saat ini memakai akun bawaan server (belum disimpan di sini)." : `Tersimpan di aplikasi, diubah ${time(s.updatedAt)}.`)}
      </p>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="rn-url">URL RunsNet</Label>
        <Input id="rn-url" value={form.url} onChange={(e) => setForm({ ...form, url: e.target.value })} placeholder="https://app.runsnet.id" />
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="rn-user">Username</Label>
          <Input id="rn-user" autoComplete="off" value={form.username} onChange={(e) => setForm({ ...form, username: e.target.value })} />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="rn-pass">Kata sandi</Label>
          <Input
            id="rn-pass"
            type="password"
            autoComplete="new-password"
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
            placeholder="Kosongkan = tidak diubah"
          />
        </div>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="rn-target">ID target (cabang/akun RunsNet)</Label>
        <Input id="rn-target" value={form.target} onChange={(e) => setForm({ ...form, target: e.target.value })} placeholder="ID00000000024" />
      </div>
      <Msg msg={msg} />
      <div className="flex gap-2">
        <Button type="submit" disabled={busy !== null || !s}>
          <Save className="size-4" aria-hidden />
          {busy === "save" ? "Menyimpan…" : "Simpan"}
        </Button>
        <Button type="button" variant="outline" disabled={busy !== null || !s} onClick={() => void test()}>
          <Plug className="size-4" aria-hidden />
          {busy === "test" ? "Menguji…" : "Uji koneksi"}
        </Button>
      </div>
    </form>
  );
}

const tabClass = (active: boolean) =>
  cn(
    "-mb-px inline-flex min-h-10 shrink-0 items-center gap-2 border-b-2 px-3 py-2 text-sm whitespace-nowrap transition-colors",
    active ? "border-primary font-medium text-foreground" : "border-transparent text-muted-foreground hover:text-foreground",
  );

/** Tab halaman Billing di header; bagian yang butuh billing:manage disembunyikan (halaman & server tetap memeriksa). */
export function BillingNav() {
  const pathname = usePathname();
  const canManage = useCanDo("manageBilling");
  const items = [
    { href: "/app/billing", label: billingOverview.label, icon: billingOverview.icon },
    ...billingSections.filter((s) => !s.manage || canManage).map((s) => ({ href: `/app/billing/${s.slug}`, label: s.label, icon: s.icon })),
  ];
  return (
    <nav aria-label="Halaman Billing" className="-mb-px overflow-x-auto">
      <ul className="flex gap-1">
        {items.map((t) => (
          <li key={t.href}>
            <Link
              href={t.href}
              aria-current={pathname === t.href ? "page" : undefined}
              className={tabClass(pathname === t.href)}
              // Layar sempit: bar tab digulir ke samping, tab aktif dibawa ke layar.
              ref={pathname === t.href ? (el) => el?.scrollIntoView({ block: "nearest", inline: "nearest" }) : undefined}
            >
              <t.icon className="size-4" aria-hidden />
              {t.label}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  );
}

/** Isi satu halaman operasional billing (/app/billing/<slug>); slug sudah divalidasi & izinnya diperiksa di page.tsx. */
export function BillingOpsSection({ slug, invoice }: { slug: string; invoice: string }) {
  const canManage = useCanDo("manageBilling");
  const router = useRouter();
  const view = (code: string) => router.push(billingPreviewHref(code));
  return (
    <section className="rounded-xl border bg-card">
      {slug === "metode-pembayaran" && <MethodsPanel canManage={canManage} />}
      {slug === "antrian-kirim" && <QueuePanel onView={view} />}
      {slug === "log-pengiriman" && <LogPanel onView={view} />}
      {slug === "pratinjau" && <PreviewPanel key={invoice} initial={invoice} />}
      {slug === "riwayat-sinkron" && <SyncLogPanel />}
      {slug === "pengaturan-runsnet" && <SettingsPanel />}
    </section>
  );
}
