"use client";

import { useCallback, useEffect, useState } from "react";
import { MessageCircle, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { InfoDisclosure } from "@/components/dashboard/info-disclosure";
import { cn } from "@/lib/utils";

type Phone = { phone: string; role: "primary" | "member" };

const errorOf = async (res: Response) =>
  ((await res.json().catch(() => null)) as { error?: { message?: string } } | null)
    ?.error?.message ?? `Gagal (HTTP ${res.status}).`;

// Nomor WhatsApp yang terhubung ke bot pelanggan ini. Pelanggan mendaftar sendiri lewat bot;
// admin hanya meninjau dan menghapus nomor yang salah. Status nomor diperbarui
// sendiri tiap 15 detik.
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
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  const fetchPhones = useCallback(async () => {
    const res = await fetch(url, { cache: "no-store" });
    if (!res.ok) throw new Error(await errorOf(res));
    return ((await res.json()) as { data: { phones: Phone[] } }).data.phones;
  }, [url]);

  useEffect(() => {
    let alive = true;
    let inFlight = false;
    const load = () => {
      if (inFlight) return;
      inFlight = true;
      setRefreshing(true);
      fetchPhones().then(
        (data) => {
          if (!alive) return;
          setPhones(data);
          setUpdatedAt(new Date());
        },
        (e: Error) => {
          if (alive) setMessage((prev) => prev ?? e.message);
        },
      ).finally(() => {
        inFlight = false;
        if (alive) setRefreshing(false);
      });
    };
    load();
    const timer = setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, 15_000);
    return () => {
      alive = false;
      clearInterval(timer);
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
      setUpdatedAt(new Date());
      setMessage(`Nomor ${phone} dihapus.`);
    } catch (e) {
      setMessage(e instanceof Error ? e.message : "Gagal.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card data-testid="bot-card" className="gap-1.5 py-2.5 shadow-2xs">
      <CardHeader className="px-3 pb-0">
        <CardTitle className="flex flex-wrap items-center gap-2 text-[13px] font-semibold">
          <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
            <MessageCircle className="size-3.5" aria-hidden="true" />
          </span>
          Bot WhatsApp
          {phones && (
            <span className="rounded-full border px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">
              {phones.length}/3 nomor
            </span>
          )}
          <span
            data-testid="bot-live"
            className="ml-auto inline-flex items-center gap-1 rounded-full border border-success/40 bg-success/10 px-1.5 py-0.5 text-[10px] font-medium text-success"
          >
            <span
              className={cn(
                "size-1.5 rounded-full bg-success",
                refreshing && "animate-pulse",
              )}
              aria-hidden="true"
            />
            Live
            {updatedAt
              ? ` · ${updatedAt.toLocaleTimeString("id-ID", { hour12: false, timeZone: "Asia/Jakarta" })} WIB`
              : " · memuat…"}
          </span>
        </CardTitle>
        <CardDescription className="text-[11px] leading-snug">
          Pelanggan ketik{" "}
          <span className="font-mono text-foreground">
            DAFTAR NOMOR {billingId}
          </span>{" "}
          ke bot. Nomor pertama jadi utama; ke-2 &amp; ke-3 perlu IZINKAN
          dari nomor utama.{" "}
          <InfoDisclosure>
            Nomor yang terhubung bisa cek tagihan dan status internetnya
            sendiri lewat bot WhatsApp, tanpa antre ke admin. Nomor utama
            adalah nomor pertama yang mendaftar; nomor tambahan hanya bisa
            masuk sesudah nomor utama membalas IZINKAN, supaya orang lain
            tidak bisa mengaku sebagai pelanggan ini. Maksimal 3 nomor.
            Admin bisa menghapus nomor yang salah dengan ikon tempat sampah.
          </InfoDisclosure>
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-1.5 px-3 text-xs leading-4">
        {phones === null && !message && (
          <p className="text-muted-foreground">Memuat nomor terhubung…</p>
        )}
        {phones && phones.length === 0 && (
          <div className="flex flex-col gap-1.5">
            <p className="flex items-center gap-1.5 text-muted-foreground">
              <span className="size-1.5 rounded-full bg-muted-foreground" aria-hidden="true" />
              Status: belum ada nomor terhubung (0 dari maks 3). Pelanggan
              bisa daftar sendiri:
            </p>
            <ol className="grid gap-1.5 sm:grid-cols-3">
              {[
                "Chat ke nomor bot WhatsApp NET.SI",
                `Ketik DAFTAR NOMOR ${billingId}`,
                "Nomor pertama langsung jadi nomor utama",
              ].map((step, i) => (
                <li
                  key={step}
                  className="flex items-start gap-2 rounded-md bg-muted/50 px-2.5 py-1.5 text-[11px] leading-snug"
                >
                  <span className="flex size-4 shrink-0 items-center justify-center rounded-full bg-primary/15 text-[10px] font-semibold text-primary">
                    {i + 1}
                  </span>
                  {step}
                </li>
              ))}
            </ol>
          </div>
        )}
        {phones && phones.length > 0 && (
          <ul className="divide-y divide-border/50 rounded-md border">
            {phones.map((p) => (
              <li
                key={p.phone}
                className="flex items-center justify-between gap-2 px-2.5 py-1"
              >
                <span className="font-mono text-[11px]">
                  {p.phone}
                  {p.role === "primary" && (
                    <span className="ml-2 font-sans text-muted-foreground">
                      (utama)
                    </span>
                  )}
                </span>
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-7"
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
          <p role="status" className="text-[11px] text-muted-foreground">
            {message}
          </p>
        )}
      </CardContent>
    </Card>
  );
}
