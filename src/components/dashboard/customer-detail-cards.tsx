"use client";

import { useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { Cable, MapPin, Route } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { OpticalRx } from "@/components/dashboard/optical-badge";
import { InfoDisclosure } from "@/components/dashboard/info-disclosure";
import { cn } from "@/lib/utils";

export interface CustomerDetailCardsData {
  routerName: string | null;
  odpName: string | null;
  address: string | null;
  latitude: number | null;
  longitude: number | null;
  isOnline: boolean;
  lastUpdatedAt: string;
  onuDetails: {
    serialNumber: string | null;
    ponIndex: number | null;
    onuIndex: number | null;
    opticalLevel: number | null;
    txPower?: number | null;
    attenuation?: number | null;
    status?: string | null;
    model?: string | null;
    oltName?: string | null;
  } | null;
}

const when = new Intl.DateTimeFormat("id-ID", {
  day: "numeric",
  month: "short",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
  timeZone: "Asia/Jakarta",
});

function Row({
  label,
  value,
  mono,
}: {
  label: string;
  value: ReactNode;
  mono?: boolean;
}) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-border/50 py-1 last:border-0">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd
        className={cn(
          "min-w-0 text-right font-medium break-words",
          mono && "font-mono text-[11px] font-normal",
        )}
      >
        {value}
      </dd>
    </div>
  );
}

function CardIcon({ children }: { children: ReactNode }) {
  return (
    <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
      {children}
    </span>
  );
}

// Empat kartu atas detail pelanggan dalam tiga kolom seimbang:
// kolom 1 = Layanan & lokasi + Bot WhatsApp bertumpuk, kolom 2 = ONU,
// kolom 3 = Modem. Kartu tidak meregang setinggi kartu terpanjang,
// jadi tidak ada ruang kosong besar. Layanan/ONU diperbarui sendiri
// tiap 15 detik dari API detail pelanggan (backend Go).
export interface CustomerBillingInfo {
  paket: string | null;
  jenis: string | null;
  koneksi: string | null;
  aktifSejak: string | null;
  berlakuSampai: string | null;
}

export function CustomerDetailCards({
  customerId,
  initial,
  billing,
  modem,
  bot,
}: {
  customerId: string;
  initial: CustomerDetailCardsData;
  billing: CustomerBillingInfo;
  modem: ReactNode;
  bot: ReactNode;
}) {
  const [detail, setDetail] = useState(initial);
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let alive = true;
    let inFlight = false;
    const load = () => {
      if (inFlight) return;
      inFlight = true;
      setRefreshing(true);
      fetch(`/api/customers/${customerId}/detail`, { cache: "no-store" })
        .then(async (res) => {
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          const json = (await res.json()) as { data?: CustomerDetailCardsData };
          if (!json.data) throw new Error("data kosong");
          if (!alive) return;
          setDetail(json.data);
          setUpdatedAt(new Date());
          setFailed(false);
        })
        .catch(() => {
          if (alive) setFailed(true);
        })
        .finally(() => {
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
  }, [customerId]);

  const onu = detail.onuDetails;

  return (
    <div className="grid items-start gap-3 lg:grid-cols-3">
        <Card data-testid="layanan-card" className="gap-1.5 py-2.5 shadow-2xs">
          <CardHeader className="px-3 pb-0">
            <CardTitle className="flex flex-wrap items-center gap-2 text-[13px] font-semibold">
              <CardIcon>
                <MapPin className="size-3.5" aria-hidden="true" />
              </CardIcon>
              Layanan &amp; jalur
              <span
                data-testid="service-onu-live"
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
                {failed
                  ? " · gagal memperbarui"
                  : updatedAt
                    ? ` · ${updatedAt.toLocaleTimeString("id-ID", { hour12: false, timeZone: "Asia/Jakarta" })} WIB`
                    : " · memuat…"}
              </span>
            </CardTitle>
            <CardDescription className="text-[11px] leading-snug">
              Paket dari billing RunsNet, router dari MikroTik, jalur fiber
              dari OLT. Diperbarui sendiri tiap 15 detik.{" "}
              <InfoDisclosure>
                Paket adalah profil layanan pelanggan di billing RunsNet.
                Router adalah perangkat pusat yang melayani koneksi PPPoE
                pelanggan ini. Jalur fiber menunjukkan nomor PON dan ONU di
                OLT, berguna saat teknisi menelusuri kabel. ODP, alamat, dan
                koordinat hanya tampil bila sudah terdata; bila belum, ada
                tautan untuk mengisinya di Peta Jaringan. Status diperbarui
                adalah jam terakhir data pelanggan ini berubah di sistem.
              </InfoDisclosure>
            </CardDescription>
          </CardHeader>
          <CardContent className="px-3">
            <dl className="text-xs leading-4">
              <Row
                label="Status pelanggan"
                value={
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className={cn(
                        "size-1.5 rounded-full",
                        detail.isOnline ? "bg-success" : "bg-destructive",
                      )}
                      aria-hidden="true"
                    />
                    {detail.isOnline ? "Online" : "Offline"}
                    {billing.koneksi ? ` · ${billing.koneksi}` : ""}
                  </span>
                }
              />
              {billing.paket && <Row label="Paket" value={billing.paket} />}
              {billing.jenis && <Row label="Jenis layanan" value={billing.jenis} />}
              {detail.routerName && (
                <Row label="Router" value={detail.routerName} />
              )}
              {onu && (
                <Row
                  label="Jalur fiber"
                  value={
                    <span className="inline-flex items-center gap-1.5">
                      <Route className="size-3.5 text-primary" aria-hidden="true" />
                      {onu.oltName ?? "OLT"} · PON {onu.ponIndex ?? "?"} · ONU{" "}
                      {onu.onuIndex ?? "?"}
                    </span>
                  }
                />
              )}
              {detail.odpName && <Row label="ODP" value={detail.odpName} />}
              {detail.address && <Row label="Alamat" value={detail.address} />}
              {detail.latitude !== null && detail.longitude !== null && (
                <Row
                  label="Koordinat"
                  value={`${detail.latitude}, ${detail.longitude}`}
                  mono
                />
              )}
              {billing.aktifSejak && (
                <Row label="Aktif sejak" value={billing.aktifSejak} />
              )}
              {billing.berlakuSampai && (
                <Row label="Berlaku sampai" value={billing.berlakuSampai} />
              )}
              <Row
                label="Status diperbarui"
                value={when.format(new Date(detail.lastUpdatedAt))}
              />
            </dl>
            {!detail.odpName && !detail.address && detail.latitude === null && (
              <p className="mt-1.5 flex flex-wrap items-center gap-x-1.5 text-[11px] leading-snug text-muted-foreground">
                <MapPin className="size-3.5 shrink-0 text-primary" aria-hidden="true" />
                ODP, alamat, dan koordinat pelanggan ini belum terdata.
                <Link
                  href="/app/peta"
                  className="font-medium text-primary underline decoration-dotted underline-offset-2 hover:opacity-80"
                >
                  Isi di Peta Jaringan
                </Link>
                agar teknisi mudah menemukan lokasinya.
              </p>
            )}
          </CardContent>
        </Card>

      <Card data-testid="onu-card" className="gap-1.5 py-2.5 shadow-2xs">
        <CardHeader className="px-3 pb-0">
          <CardTitle className="flex items-center gap-2 text-[13px] font-semibold">
            <CardIcon>
              <Cable className="size-3.5" aria-hidden="true" />
            </CardIcon>
            ONU &amp; sinyal optik
          </CardTitle>
          <CardDescription className="text-[11px] leading-snug">
            Dari OLT, ikut diperbarui tiap 15 detik. Rx makin dekat 0 makin
            bagus; di bawah −26 dBm lemah, −30 dBm kritis.{" "}
            <InfoDisclosure>
              ONU adalah perangkat fiber di rumah pelanggan. Rx adalah kuat
              sinyal cahaya yang diterima ONU dari OLT: −16 dBm itu sehat,
              makin mendekati −30 dBm makin lemah dan internet bisa
              putus-putus. Tx adalah sinyal yang dikirim balik ONU ke OLT.
              Redaman adalah total kehilangan sinyal di kabel fiber; makin
              besar, makin jauh atau makin kotor sambungannya. PON/ONU adalah
              nomor jalur dan nomor urut ONU di OLT.
            </InfoDisclosure>
          </CardDescription>
        </CardHeader>
        <CardContent className="px-3">
          {onu ? (
            <dl className="text-xs leading-4">
              <div className="mb-1 flex items-center justify-between gap-3 rounded-md bg-muted/50 px-2 py-1.5">
                <dt className="text-muted-foreground">Rx (sinyal masuk)</dt>
                <dd>
                  <OpticalRx dbm={onu.opticalLevel} />
                </dd>
              </div>
              {onu.opticalLevel != null && (
                <div className="mb-1 px-0.5 pt-0.5" aria-hidden="true">
                  <div className="relative h-1.5 overflow-visible rounded-full">
                    <div className="absolute inset-0 flex overflow-hidden rounded-full">
                      <span className="h-full bg-destructive/70" style={{ width: "8.3%" }} />
                      <span className="h-full bg-warning/70" style={{ width: "16.7%" }} />
                      <span className="h-full bg-success/70" style={{ width: "75%" }} />
                    </div>
                    <span
                      className="absolute top-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-background bg-foreground"
                      style={{
                        left: `${Math.min(100, Math.max(0, ((onu.opticalLevel + 32) / 24) * 100))}%`,
                      }}
                    />
                  </div>
                  <div className="mt-1 flex justify-between text-[10px] text-muted-foreground">
                    <span>−32 kritis</span>
                    <span>−26 lemah</span>
                    <span>−8 dBm sehat</span>
                  </div>
                </div>
              )}
              {onu.txPower != null && (
                <Row label="Tx (sinyal keluar)" value={`${onu.txPower} dBm`} />
              )}
              {onu.attenuation != null && (
                <Row label="Redaman" value={`${onu.attenuation} dB`} />
              )}
              {onu.status && (
              <Row
                label="Status ONU"
                value={
                    <span className="inline-flex items-center gap-1.5">
                      <span
                        className={cn(
                          "size-1.5 rounded-full",
                          onu.status.toLowerCase() === "online"
                            ? "bg-success"
                            : "bg-destructive",
                        )}
                        aria-hidden="true"
                      />
                      {onu.status.toLowerCase() === "online"
                        ? "Online"
                        : onu.status}
                    </span>
                }
              />
              )}
              <Row
                label="OLT · PON/ONU"
                value={`${onu.oltName ?? "OLT"} · ${onu.ponIndex ?? "?"}/${onu.onuIndex ?? "?"}`}
              />
              {onu.model && <Row label="Model" value={onu.model} />}
              {onu.serialNumber && (
                <Row label="Serial Number" value={onu.serialNumber} mono />
              )}
            </dl>
          ) : (
            <p className="text-xs text-muted-foreground">
              Belum ada ONU yang dipetakan ke pelanggan ini. Petakan di
              halaman OLT &amp; Optik.
            </p>
          )}
        </CardContent>
      </Card>

      <div className="min-w-0 lg:row-span-2">{modem}</div>
      <div className="min-w-0 lg:col-span-2">{bot}</div>
    </div>
  );
}
