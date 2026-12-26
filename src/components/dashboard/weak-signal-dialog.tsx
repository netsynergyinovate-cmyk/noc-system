"use client";

import { useMemo } from "react";
import Link from "next/link";
import {
  AlertOctagon,
  AlertTriangle,
  MapPin,
  Network,
  Server,
  User,
} from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { getCustomerHealth, WEAK_OPTICAL_DBM } from "@/lib/dashboard/health";
import { useCustomerLiveStatus } from "@/lib/dashboard/use-customer-live-status";
import { useDashboardStore } from "@/lib/dashboard/store";

// Di bawah ini sinyal dianggap kritis (sama dengan badge "Critical" di panel optik).
const CRITICAL_DBM = -27;

// Daftar pelanggan online dengan Rx lemah; predikatnya sama dengan penghitung
// weakSignalCount di store. Posisi OLT/PON/ONU dimuat dari backend saat dibuka.
export function WeakSignalDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const customers = useDashboardStore((s) => s.customers);
  const live = useCustomerLiveStatus(open);

  const weak = useMemo(
    () =>
      customers
        .filter((c) => getCustomerHealth(c) === "warning")
        .sort((a, b) => (a.opticalPowerDbm ?? 0) - (b.opticalPowerDbm ?? 0)),
    [customers],
  );
  const critical = weak.filter((c) => c.opticalPowerDbm !== null && c.opticalPowerDbm < CRITICAL_DBM).length;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="weak-dialog" className="max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <AlertTriangle className="size-5 text-amber-500" />
            Pelanggan sinyal lemah
          </DialogTitle>
          <DialogDescription>
            Online dengan Rx ≤ {WEAK_OPTICAL_DBM} dBm, terlemah dulu.
          </DialogDescription>
          <div className="flex flex-wrap gap-1.5 pt-1 text-[11px] font-mono">
            <span className="rounded border border-border bg-muted px-2 py-0.5">
              {weak.length} pelanggan
            </span>
            <span className="rounded border border-rose-800 bg-rose-950/60 px-2 py-0.5 text-rose-300">
              {critical} kritis (&lt; {CRITICAL_DBM} dBm)
            </span>
          </div>
        </DialogHeader>
        <ul className="max-h-[60vh] space-y-1.5 overflow-y-auto pr-1 text-xs">
          {weak.length === 0 ? (
            <li className="text-muted-foreground">Tidak ada.</li>
          ) : (
            weak.map((c) => {
              const isCritical = c.opticalPowerDbm !== null && c.opticalPowerDbm < CRITICAL_DBM;
              const l = live?.[c.id];
              const hasOnu = l?.ponIndex != null && l?.onuIndex != null;
              return (
                <li
                  key={c.id}
                  className="rounded-md border border-border bg-muted/50 p-2"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex min-w-0 items-start gap-2">
                      {isCritical ? (
                        <AlertOctagon className="mt-0.5 size-4 shrink-0 text-rose-500" />
                      ) : (
                        <AlertTriangle className="mt-0.5 size-4 shrink-0 text-amber-500" />
                      )}
                      <div className="min-w-0">
                        <Link
                          href={`/app/pelanggan/${c.id}`}
                          className="block truncate text-[12px] font-semibold hover:underline"
                        >
                          {c.name}
                        </Link>
                        <span className="flex items-center gap-1 truncate text-[10px] text-muted-foreground">
                          <User className="size-3 shrink-0" />
                          {c.pppoeUsername}
                        </span>
                      </div>
                    </div>
                    <div className="shrink-0 text-right">
                      <div className="font-mono text-[12px] font-bold">
                        {c.opticalPowerDbm !== null ? `${c.opticalPowerDbm.toFixed(1)} dBm` : "—"}
                      </div>
                      <span
                        className={`rounded border px-1 text-[9px] ${
                          isCritical
                            ? "border-rose-800 bg-rose-950/60 text-rose-300"
                            : "border-amber-800 bg-amber-950/60 text-amber-300"
                        }`}
                      >
                        {isCritical ? "Kritis" : "Lemah"}
                      </span>
                    </div>
                  </div>
                  <div className="mt-1.5 grid gap-x-3 gap-y-0.5 text-[10px] text-muted-foreground sm:grid-cols-2">
                    <span className="flex items-center gap-1 truncate">
                      <Server className="size-3 shrink-0" />
                      {live === undefined
                        ? "OLT: memuat…"
                        : (l?.oltName ?? "OLT belum dipetakan")}
                    </span>
                    <span className="flex items-center gap-1 truncate">
                      <Network className="size-3 shrink-0" />
                      {hasOnu
                        ? `PON ${l!.ponIndex} • ONU ${l!.onuIndex}`
                        : "Posisi PON/ONU —"}
                    </span>
                    <span className="flex items-center gap-1 truncate sm:col-span-2">
                      <MapPin className="size-3 shrink-0" />
                      {[c.odpName, c.address].filter(Boolean).join(" · ") ||
                        "Lokasi belum diketahui"}
                    </span>
                  </div>
                </li>
              );
            })
          )}
        </ul>
      </DialogContent>
    </Dialog>
  );
}
