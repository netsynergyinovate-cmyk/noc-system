"use client";

import { useCallback, useEffect, useState } from "react";
import { Eye, Plug, Plus, RefreshCw, Save, Trash2 } from "lucide-react";
import { useCanDo } from "@/components/access";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PAYMENT_KIND_LABEL, type PaymentMethod } from "@/lib/bot/invoice";
import { cn } from "cn";

// Operasional billing di aplikasi NOC: cara bayar untuk invoice WhatsApp, log/antrian invoice WhatsApp beserta
// pratinjau gambarnya (QR verifikasi), riwayat sinkron RunsNet, dan akun RunsNet. Server tetap memeriksa izin.

type Tab = "methods" | "invoice-wa" | "sync-log" | "settings";
type Method = PaymentMethod & { id: string };
type Notice = { invoiceCode: string; kind: "reminder" | "paid"; phone: string; sentAt?: string; custName?: string | null; amount?: number | null };
type SyncLog = { id: string; status: string; customersCount: number; invoicesCount: number; paymentsCount: number; errorMessage: string | null; startedAt: string; completedAt: string | null };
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

function InvoiceWaPanel() {
  const [data, setData] = useState<{ sent: Notice[]; pending: Notice[] } | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [code, setCode] = useState("");
  const [preview, setPreview] = useState<{ code: string; at: number } | null>(null);
  const [imgError, setImgError] = useState(false);
  const load = useCallback(() => {
    setMsg(null);
    return api<{ sent: Notice[]; pending: Notice[] }>("/api/billing/invoice-wa")
      .then(setData)
      .catch((e) => setMsg({ ok: false, text: errText(e) }));
  }, []);
  useEffect(() => void load(), [load]);
  const show = (c: string) => {
    setImgError(false);
    setPreview({ code: c.trim(), at: Date.now() });
  };

  const table = (rows: Notice[], sent: boolean) => (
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
                <Button type="button" variant="ghost" size="sm" onClick={() => show(n.invoiceCode)}>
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

  return (
    <div className="grid gap-4 p-4 lg:grid-cols-[1fr_380px]">
      <div className="flex min-w-0 flex-col gap-4">
        <div className="flex items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground">
            Dikirim plugin Hermes tiap 10 menit bila <code>NOC_BOT_INVOICE=on</code>. Pengingat H-3 sebelum jatuh tempo (dari tanggal aktif),
            bukti lunas setelah pembayaran tercatat.
          </p>
          <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCw className="size-4" aria-hidden />
            Muat ulang
          </Button>
        </div>
        <Msg msg={msg} />
        <h3 className="text-sm font-semibold">Antrian kirim ({data?.pending.length ?? "…"})</h3>
        {data && table(data.pending, false)}
        <h3 className="text-sm font-semibold">Log terkirim ({data?.sent.length ?? "…"})</h3>
        {data && table(data.sent, true)}
      </div>
      <div className="flex flex-col gap-3">
        <h3 className="text-sm font-semibold">Pratinjau invoice & bukti lunas</h3>
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            if (code.trim()) show(code);
          }}
        >
          <Input value={code} onChange={(e) => setCode(e.target.value)} placeholder="Kode invoice, mis. INVRT2026…" aria-label="Kode invoice" />
          <Button type="submit" disabled={!code.trim()}>
            Lihat
          </Button>
        </form>
        <p className="text-xs text-muted-foreground">
          Gambar persis seperti yang diterima pelanggan, termasuk QR tanda tangan CS untuk verifikasi. Status (merah/hijau) dibaca saat ini.
        </p>
        {preview &&
          (imgError ? (
            <p className="text-sm text-destructive">Gambar tidak bisa dimuat: invoice tidak ditemukan atau akun ini tidak punya izin kelola CPE.</p>
          ) : (
            // eslint-disable-next-line @next/next/no-img-element -- PNG dinamis dari API, bukan aset statis
            <img
              src={`/api/bot/invoices/${encodeURIComponent(preview.code)}/image?t=${preview.at}`}
              alt={`Invoice ${preview.code}`}
              className="w-full rounded-lg border"
              onError={() => setImgError(true)}
            />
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

export function BillingOpsBoard() {
  const canManage = useCanDo("manageBilling");
  const [tab, setTab] = useState<Tab>("methods");
  const tabs: { id: Tab; label: string; manage?: boolean }[] = [
    { id: "methods", label: "Metode Pembayaran" },
    { id: "invoice-wa", label: "Invoice WhatsApp", manage: true },
    { id: "sync-log", label: "Riwayat Sinkron" },
    { id: "settings", label: "Pengaturan RunsNet", manage: true },
  ];
  return (
    <section className="rounded-xl border bg-card" aria-labelledby="billing-ops-title">
      <div className="flex flex-wrap items-center gap-3 border-b px-3 py-2">
        <h2 id="billing-ops-title" className="px-1 text-sm font-semibold">
          Operasional Billing
        </h2>
        <div role="tablist" className="flex flex-wrap gap-1">
          {tabs
            .filter((t) => !t.manage || canManage)
            .map((t) => (
              <button
                key={t.id}
                type="button"
                role="tab"
                aria-selected={tab === t.id}
                onClick={() => setTab(t.id)}
                className={cn(
                  "rounded-md px-3 py-1.5 text-sm transition-colors",
                  tab === t.id ? "bg-accent font-medium text-foreground" : "text-muted-foreground hover:text-foreground",
                )}
              >
                {t.label}
              </button>
            ))}
        </div>
      </div>
      {tab === "methods" && <MethodsPanel canManage={canManage} />}
      {tab === "invoice-wa" && canManage && <InvoiceWaPanel />}
      {tab === "sync-log" && <SyncLogPanel />}
      {tab === "settings" && canManage && <SettingsPanel />}
    </section>
  );
}
