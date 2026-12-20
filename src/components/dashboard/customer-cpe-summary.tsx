"use client";

import { useEffect, useState, type ReactNode } from "react";
import { Router, Wifi } from "lucide-react";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { fetchCpeByPppoe } from "@/lib/dashboard/cpe-live";
import type { CpeDevice } from "@/lib/dashboard/cpe";
import type { DashboardCustomer } from "@/lib/dashboard/types";
import { formatLastSeen } from "@/lib/dashboard/onu-status";
import { InfoDisclosure } from "@/components/dashboard/info-disclosure";
import { cn } from "@/lib/utils";
import { CustomerCpeDialog } from "./customer-cpe-dialog";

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

// Nilai BeaconType TR-069 dari modem diterjemahkan seperlunya:
// "WPAand11i" artinya modem menerima WPA dan WPA2 (802.11i) sekaligus.
function securityLabel(raw: string): string {
  switch (raw.trim()) {
    case "WPAand11i":
      return "WPA/WPA2";
    case "11i":
      return "WPA2";
    case "WPA":
      return "WPA";
    case "Basic":
      return "WEP (lama)";
    case "None":
      return "tanpa sandi";
    default:
      return raw.trim();
  }
}

// Modem pelanggan dari GenieACS (dicocokkan lewat username PPPoE): Wi-Fi,
// perangkat terhubung, dan info modem. Diperbarui sendiri tiap 15 detik.
// Ganti Wi-Fi/reboot lewat dialog CPE (ikon pengaturan di kanan atas).
export function CustomerCpeSummary({
  customer,
}: {
  customer: DashboardCustomer;
}) {
  const [state, setState] = useState<
    { device: CpeDevice | null } | "loading" | "failed"
  >("loading");
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    let alive = true;
    let inFlight = false;
    const load = () => {
      if (inFlight) return;
      inFlight = true;
      setRefreshing(true);
      fetchCpeByPppoe(customer.pppoeUsername).then(
        (device) => {
          if (!alive) return;
          setState({ device });
          setUpdatedAt(new Date());
        },
        () => {
          // Data lama tetap tampil bila muat ulang gagal sesaat.
          if (alive) setState((prev) => (prev === "loading" ? "failed" : prev));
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
  }, [customer.pppoeUsername]);

  const cpe = typeof state === "object" ? state.device : null;
  const activeHosts = cpe?.hosts.filter((h) => h.active) ?? [];

  return (
    <Card data-testid="modem-card" className="gap-1.5 py-2.5 shadow-2xs">
      <CardHeader className="flex flex-row items-start justify-between gap-2 px-3 pb-0">
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <CardTitle className="flex flex-wrap items-center gap-2 text-[13px] font-semibold">
            <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
              <Router className="size-3.5" aria-hidden="true" />
            </span>
            Modem (CPE) &amp; Wi-Fi
            <span
              data-testid="modem-live"
              className="inline-flex items-center gap-1 rounded-full border border-success/40 bg-success/10 px-1.5 py-0.5 text-[10px] font-medium text-success"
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
            Dari GenieACS (TR-069), diperbarui sendiri tiap 15 detik. Ikon
            pengaturan di kanan untuk ganti Wi-Fi/reboot.{" "}
            <InfoDisclosure>
              Data ini laporan terakhir modem ke GenieACS, bukan bacaan
              langsung detik ini: modem melapor berkala lewat TR-069, jamnya
              di baris &ldquo;Inform terakhir&rdquo;. Makin baru jam itu,
              makin segar datanya. Nomor kanal Wi-Fi hanya tampil bila modem
              melaporkannya. WPA/WPA2 adalah
              jenis pengaman sandi Wi-Fi. Uptime adalah lama modem menyala
              tanpa restart. IP WAN adalah alamat modem di jaringan kami.
            </InfoDisclosure>
          </CardDescription>
        </div>
        <CustomerCpeDialog customer={customer} />
      </CardHeader>
      <CardContent className="flex flex-col gap-1.5 px-3 text-xs leading-4">
        {state === "loading" && (
          <p role="status" className="text-muted-foreground">
            Memuat data modem…
          </p>
        )}
        {state === "failed" && (
          <p role="status" className="text-muted-foreground">
            Data modem belum bisa dimuat dari GenieACS.
          </p>
        )}
        {typeof state === "object" && !cpe && (
          <p role="status" className="text-muted-foreground">
            Modem pelanggan ini belum terdaftar di GenieACS (belum pernah
            melapor lewat TR-069).
          </p>
        )}
        {cpe && (
          <>
            <div className="flex items-center gap-2.5 rounded-md border bg-muted/40 px-2.5 py-2">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
                <Wifi className="size-4" aria-hidden="true" />
              </span>
              <div className="min-w-0">
                <div className="truncate text-[13px] font-semibold">
                  {cpe.wifi.ssid || "Nama Wi-Fi tidak dilaporkan modem"}
                </div>
                <div className="text-[11px] leading-snug text-muted-foreground">
                  {cpe.wifi.enabled ? "Aktif" : "Mati"} ·{" "}
                  {cpe.wifi.radioFrequency}
                  {cpe.wifi.channel ? ` · kanal ${cpe.wifi.channel}` : ""}
                  {securityLabel(cpe.wifi.security) && (
                    <>
                      {" · "}
                      <span title={`Nilai asli dari modem: ${cpe.wifi.security}`}>
                        {securityLabel(cpe.wifi.security)}
                      </span>
                    </>
                  )}{" "}
                  · {cpe.wifi.clientCount} klien Wi-Fi
                </div>
              </div>
            </div>
            <dl>
              <Row
                label="Status modem"
                value={
                  <span className="inline-flex items-center gap-1.5">
                    <span
                      className={cn(
                        "size-1.5 rounded-full",
                        cpe.isOnline ? "bg-success" : "bg-destructive",
                      )}
                      aria-hidden="true"
                    />
                    {cpe.isOnline ? "Online" : "Offline"}
                  </span>
                }
              />
              {[cpe.manufacturer, cpe.model].filter(Boolean).length > 0 && (
                <Row
                  label="Model"
                  value={[cpe.manufacturer, cpe.model].filter(Boolean).join(" ")}
                />
              )}
              {cpe.serialNumber && (
                <Row label="Serial Number" value={cpe.serialNumber} mono />
              )}
              {cpe.softwareVersion && (
                <Row label="Firmware" value={cpe.softwareVersion} />
              )}
              {cpe.uptimeText && <Row label="Uptime" value={cpe.uptimeText} />}
              {cpe.wanIp && <Row label="IP WAN" value={cpe.wanIp} mono />}
              <Row
                label="Inform terakhir"
                value={
                  <span className="text-[11px]">
                    {formatLastSeen(cpe.lastInformAt)}
                  </span>
                }
              />
            </dl>
            <div>
              <div className="mb-0.5 text-[11px] font-medium text-muted-foreground">
                Perangkat terhubung ({activeHosts.length} aktif saat ini)
              </div>
              {activeHosts.length === 0 ? (
                <p className="text-muted-foreground">
                  Tidak ada perangkat yang sedang terhubung saat ini.
                </p>
              ) : (
                <ul className={cn("divide-y divide-border/50 pr-1", activeHosts.length > 10 && "max-h-48 overflow-auto")}>
                  {activeHosts.map((h) => (
                    <li
                      key={h.mac}
                      className="flex items-baseline justify-between gap-3 py-[3px] text-[11px] leading-4"
                    >
                      <span className="min-w-0 truncate font-medium">
                        {h.hostname || h.mac}
                      </span>
                      <span className="shrink-0 font-mono text-muted-foreground">
                        {h.ip || "—"}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
              {activeHosts.length > 10 && (
                <p className="mt-0.5 text-[10px] text-muted-foreground">
                  Gulir di dalam daftar ini untuk melihat semua perangkat.
                </p>
              )}
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
