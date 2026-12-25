import { MapPin, MapPinOff } from "lucide-react";
import { describeLocation, type AlertLocation } from "@/lib/dashboard/alerts";

// Di mana kejadiannya: ODP atau nama router di baris utama, alamat di bawahnya.
// Ikon dan teks (bukan warna) memberi tahu apakah ada titik di peta.
export function AlertPlace({
  location,
  compact = false,
}: {
  location: AlertLocation;
  // Grid riwayat ringan: lokasi kecil redup, tidak tebal.
  compact?: boolean;
}) {
  const { primary, secondary, hasPoint } = describeLocation(location);
  const Icon = hasPoint ? MapPin : MapPinOff;
  return (
    <span className="inline-flex max-w-full min-w-0 flex-col" data-has-point={hasPoint}>
      <span
        className={
          compact
            ? "inline-flex min-w-0 items-start gap-1 text-[10px] text-muted-foreground/80"
            : "inline-flex min-w-0 items-start gap-1.5 font-medium"
        }
      >
        <Icon
          className={
            compact
              ? "size-3 shrink-0 text-muted-foreground/70"
              : "size-3.5 shrink-0 text-muted-foreground"
          }
          aria-hidden="true"
        />
        <span className="min-w-0 [overflow-wrap:break-word] [word-break:normal] hyphens-none">
          {primary}
        </span>
        <span className="sr-only">
          {hasPoint ? " (ada titik di peta)" : " (tidak ada titik di peta)"}
        </span>
      </span>
      {secondary && (
        <span
          className={
            compact
              ? "min-w-0 text-[10px] text-muted-foreground/70 [overflow-wrap:break-word] [word-break:normal] hyphens-none"
              : "min-w-0 text-xs text-muted-foreground [overflow-wrap:break-word] [word-break:normal] hyphens-none"
          }
        >
          {secondary}
        </span>
      )}
    </span>
  );
}
