"use client";

import Link from "next/link";
import { Activity } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { ActiveAlert, ResolvedAlert } from "@/lib/dashboard/alerts";

interface AlertTrafficEvidenceProps {
  alert: ActiveAlert | ResolvedAlert;
  // Di grid riwayat kanan yang diringankan: ikon minimalis saja tanpa
  // kotak tombol; nama penuh tetap di aria-label/title.
  compact?: boolean;
}

export function AlertTrafficEvidence({
  alert,
  compact = false,
}: AlertTrafficEvidenceProps) {
  // PRD §3.4 Fase 4: Bukti trafik pada jam kejadian alert.
  // Menyediakan tautan dua arah antara alert dan analisis trafik NetFlow pada rentang waktu kejadian.
  if (!alert.startedAt) return null;

  const fromSec = Math.max(0, alert.startedAt - 1800); // 30 menit sebelum kejadian
  const toSec =
    "endedAt" in alert && alert.endedAt
      ? alert.endedAt + 1800
      : alert.startedAt + 3600;
  const routerParam = alert.routerId
    ? `&routerId=${encodeURIComponent(alert.routerId)}`
    : "";
  const alertIdParam = `&alertId=${encodeURIComponent(alert.id)}`;
  const href = `/app/netflow?from=${fromSec}&to=${toSec}${routerParam}${alertIdParam}`;

  return (
    <Button
      asChild
      variant={compact ? "ghost" : "outline"}
      size="xs"
      className={
        compact
          ? "size-[18px] p-0 text-muted-foreground hover:text-foreground"
          : "h-5 gap-1 px-1.5 font-mono text-[11px]"
      }
      data-testid="alert-traffic-evidence-btn"
      title="Buka bukti trafik NetFlow pada jam kejadian alert ini"
    >
      <Link href={href} aria-label="Bukti Trafik">
        <Activity
          className={compact ? "size-3.5" : "size-3 text-primary"}
          strokeWidth={1.75}
          aria-hidden="true"
        />
        {/* Grid riwayat ringan: ikon saja; label untuk pembaca layar,
            nama penuh di aria-label/title. */}
        <span className={compact ? "sr-only" : "sm:hidden"}>Trafik</span>
        {!compact && <span className="hidden sm:inline">Bukti Trafik</span>}
      </Link>
    </Button>
  );
}
