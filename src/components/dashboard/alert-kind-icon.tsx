import {
  Cpu,
  Gauge,
  Router,
  SignalLow,
  Unplug,
  WifiOff,
  type LucideIcon,
} from "lucide-react";
import { cn } from "cn";
import type { IncidentKind } from "@/lib/dashboard/types";

// Ikon minimalis per jenis alert (permintaan pengguna 25 Des 2026):
// satu ikon kecil 14px stroke tipis di kotak 20px, warna token aplikasi.
// offline tanpa pelanggan = router tidak terjangkau, ikonnya router;
// offline pelanggan = wifi putus. Jenis lain mengikuti maknanya.
const kindIcons: Record<
  IncidentKind,
  { Icon: LucideIcon; className: string }
> = {
  offline: { Icon: WifiOff, className: "border-primary/40 bg-primary/10 text-primary" },
  optical: { Icon: SignalLow, className: "border-warning/40 bg-warning/10 text-warning" },
  queue: { Icon: Gauge, className: "border-warning/40 bg-warning/10 text-warning" },
  cpu: { Icon: Cpu, className: "border-destructive/40 bg-destructive/10 text-destructive" },
  port: { Icon: Unplug, className: "border-warning/40 bg-warning/10 text-warning" },
};

export function AlertKindIcon({
  alert,
  className,
}: {
  alert: { kind: IncidentKind; customerId: string | null };
  className?: string;
}) {
  const meta =
    alert.kind === "offline" && alert.customerId === null
      ? {
          Icon: Router,
          className:
            "border-destructive/40 bg-destructive/10 text-destructive",
        }
      : kindIcons[alert.kind];
  const { Icon } = meta;
  return (
    <span
      aria-hidden="true"
      data-testid="alert-kind-icon"
      data-kind={alert.kind}
      className={cn(
        "inline-flex size-5 shrink-0 items-center justify-center rounded border",
        meta.className,
        className,
      )}
    >
      <Icon className="size-3.5" strokeWidth={1.75} />
    </span>
  );
}
