"use client";

import { useCallback, useEffect, useState } from "react";
import { Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

type Phone = { phone: string; role: "primary" | "member" };

const errorOf = async (res: Response) =>
  ((await res.json().catch(() => null)) as { error?: { message?: string } } | null)
    ?.error?.message ?? `Gagal (HTTP ${res.status}).`;

// Nomor WhatsApp yang terhubung ke bot pelanggan ini. Pelanggan mendaftar sendiri lewat bot;
// admin hanya meninjau dan menghapus nomor yang salah.
export function CustomerBotAccessCard({
  customerId,
  billingId,
}: {
  customerId: string;
  billingId: string;
}) {
  const url = `/api/customers/${customerId}/bot-access`;
  const [phones, setPhones] = useState<Phone[] | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const fetchPhones = useCallback(async () => {
    const res = await fetch(url, { cache: "no-store" });
    if (!res.ok) throw new Error(await errorOf(res));
    return ((await res.json()) as { data: { phones: Phone[] } }).data.phones;
  }, [url]);

  useEffect(() => {
    let alive = true;
    fetchPhones().then(
      (data) => alive && setPhones(data),
      (e: Error) => alive && setMessage(e.message),
    );
    return () => {
      alive = false;
    };
  }, [fetchPhones]);

  async function remove(phone: string) {
    if (!window.confirm(`Hapus nomor ${phone} dari akses bot?`)) return;
    setBusy(true);
    setMessage(null);
    try {
      const res = await fetch(`${url}?phone=${encodeURIComponent(phone)}`, { method: "DELETE" });
      if (!res.ok) throw new Error(await errorOf(res));
      setPhones(await fetchPhones());
      setMessage(`Nomor ${phone} dihapus.`);
    } catch (e) {
      setMessage(e instanceof Error ? e.message : "Gagal.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card className="gap-2 py-3 shadow-2xs">
      <CardHeader className="px-3 pb-1 sm:px-4">
        <CardTitle className="text-sm font-semibold">Bot WhatsApp</CardTitle>
        <CardDescription>
          Pelanggan ketik DAFTAR NOMOR lalu ID <span className="font-mono">{billingId}</span>. Nomor
          pertama jadi nomor utama; nomor ke-2 &amp; ke-3 perlu IZINKAN dari nomor utama. Maks 3.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-2 px-3 text-xs sm:px-4">
        {phones === null && !message && <p className="text-muted-foreground">Memuat…</p>}
        {phones && (
          <ul className="divide-y rounded-md border">
            {phones.length === 0 && (
              <li className="px-3 py-2 text-muted-foreground">Belum ada nomor terhubung.</li>
            )}
            {phones.map((p) => (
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
