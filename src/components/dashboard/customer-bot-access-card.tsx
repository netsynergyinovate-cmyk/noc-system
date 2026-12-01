"use client";

import { useCallback, useEffect, useState } from "react";
import { KeyRound, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

type Access = {
  pinCreatedAt: string | null;
  phones: { phone: string; role: "primary" | "member" }[];
};

const errorOf = async (res: Response) =>
  ((await res.json().catch(() => null)) as { error?: { message?: string } } | null)
    ?.error?.message ?? `Gagal (HTTP ${res.status}).`;

// Akses bot WhatsApp pelanggan: buat PIN aktivasi (ditampilkan sekali) dan kelola nomor terhubung.
export function CustomerBotAccessCard({
  customerId,
  billingId,
}: {
  customerId: string;
  billingId: string;
}) {
  const url = `/api/customers/${customerId}/bot-access`;
  const [access, setAccess] = useState<Access | null>(null);
  const [pin, setPin] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const fetchAccess = useCallback(async () => {
    const res = await fetch(url, { cache: "no-store" });
    if (!res.ok) throw new Error(await errorOf(res));
    return ((await res.json()) as { data: Access }).data;
  }, [url]);
  const load = async () => setAccess(await fetchAccess());

  useEffect(() => {
    let alive = true;
    fetchAccess().then(
      (data) => alive && setAccess(data),
      (e: Error) => alive && setMessage(e.message),
    );
    return () => {
      alive = false;
    };
  }, [fetchAccess]);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setMessage(null);
    try {
      await action();
      await load();
    } catch (e) {
      setMessage(e instanceof Error ? e.message : "Gagal.");
    } finally {
      setBusy(false);
    }
  }

  const resetPin = () =>
    run(async () => {
      const res = await fetch(url, { method: "POST" });
      if (!res.ok) throw new Error(await errorOf(res));
      setPin(((await res.json()) as { data: { pin: string } }).data.pin);
    });

  const remove = (phone: string) =>
    run(async () => {
      if (!window.confirm(`Hapus nomor ${phone} dari akses bot?`)) return;
      const res = await fetch(`${url}?phone=${encodeURIComponent(phone)}`, { method: "DELETE" });
      if (!res.ok) throw new Error(await errorOf(res));
      setMessage(`Nomor ${phone} dihapus.`);
    });

  return (
    <Card>
      <CardHeader className="pb-3">
        <CardTitle className="text-base">Bot WhatsApp</CardTitle>
        <CardDescription>
          Pelanggan ketik DAFTAR NOMOR, lalu ID <span className="font-mono">{billingId}</span> dan
          PIN. Maks 3 nomor per rumah.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="h-8 gap-1.5 text-xs"
            onClick={resetPin}
            aria-disabled={busy}
            disabled={busy}
          >
            <KeyRound className="size-3.5" aria-hidden="true" />
            {access?.pinCreatedAt ? "Buat PIN baru" : "Buat PIN"}
          </Button>
          <span className="text-xs text-muted-foreground">
            {access === null
              ? "Memuat…"
              : access.pinCreatedAt
                ? `PIN dibuat ${new Date(access.pinCreatedAt).toLocaleString("id-ID", { timeZone: "Asia/Jakarta" })}`
                : "Belum ada PIN"}
          </span>
        </div>
        {pin && (
          <p className="rounded-md border border-primary/40 bg-primary/5 px-3 py-2">
            PIN: <span className="font-mono text-lg font-semibold tracking-widest">{pin}</span>
            <span className="block text-xs text-muted-foreground">
              Hanya ditampilkan sekali. Berikan ke pelanggan; PIN lama tidak berlaku lagi.
            </span>
          </p>
        )}
        {access && (
          <ul className="divide-y rounded-md border">
            {access.phones.length === 0 && (
              <li className="px-3 py-2 text-muted-foreground">Belum ada nomor terhubung.</li>
            )}
            {access.phones.map((p) => (
              <li key={p.phone} className="flex items-center justify-between gap-2 px-3 py-1.5">
                <span className="font-mono text-xs">
                  {p.phone}
                  {p.role === "primary" && (
                    <span className="ml-2 font-sans text-muted-foreground">(utama)</span>
                  )}
                </span>
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-8"
                  onClick={() => remove(p.phone)}
                  disabled={busy}
                  aria-label={`Hapus nomor ${p.phone}`}
                >
                  <Trash2 className="size-3.5" aria-hidden="true" />
                </Button>
              </li>
            ))}
          </ul>
        )}
        {message && (
          <p role="status" className="text-xs text-muted-foreground">
            {message}
          </p>
        )}
      </CardContent>
    </Card>
  );
}
