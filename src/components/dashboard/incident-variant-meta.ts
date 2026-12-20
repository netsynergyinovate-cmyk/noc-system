import type { LucideIcon } from "lucide-react";
import {
  Ban,
  Cpu,
  EthernetPort,
  Gauge,
  ServerOff,
  SignalLow,
  Unplug,
  WifiOff,
} from "lucide-react";
import type { IncidentVariantId } from "@/lib/dashboard/incident-variant";

// Warna dan ikon tiap jenis insiden. Kelas ditulis utuh (bukan disusun dari
// potongan) supaya Tailwind menemukannya. Semua warna token aplikasi
// (primary, destructive, warning, success, chart-2, muted) — tanpa biru/ungu.
export interface IncidentVariantStyle {
  Icon: LucideIcon;
  // Garis tepi kiri kartu.
  edge: string;
  // Teks nama jenis dan ikon.
  text: string;
}

export const incidentVariantStyle: Record<
  IncidentVariantId,
  IncidentVariantStyle
> = {
  los: {
    Icon: Unplug,
    edge: "border-l-destructive",
    text: "text-destructive",
  },
  router: {
    Icon: ServerOff,
    edge: "border-l-primary",
    text: "text-primary",
  },
  redaman: {
    Icon: SignalLow,
    edge: "border-l-warning",
    text: "text-warning",
  },
  // Rx tidak sampai ke halaman: tetap sinyal optik lemah, jadi tampilannya sama
  // dengan redaman, bukan tanda tanya "tidak diketahui".
  noread: {
    Icon: SignalLow,
    edge: "border-l-warning",
    text: "text-warning",
  },
  isolir: {
    Icon: Ban,
    edge: "border-l-muted-foreground",
    text: "text-muted-foreground",
  },
  offline: {
    Icon: WifiOff,
    edge: "border-l-primary",
    text: "text-primary",
  },
  queue: {
    Icon: Gauge,
    edge: "border-l-chart-2",
    text: "text-chart-2",
  },
  cpu: {
    Icon: Cpu,
    edge: "border-l-destructive",
    text: "text-destructive",
  },
  port: {
    Icon: EthernetPort,
    edge: "border-l-warning",
    text: "text-warning",
  },
};
