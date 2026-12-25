import Link from "next/link";
import { MapPin, MapPinOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { ActiveAlert } from "@/lib/dashboard/alerts";
import { mapFocusHref } from "@/lib/dashboard/map-focus";

// Tombol sorot: membuka dashboard dengan peta yang langsung bergeser ke
// pelanggan itu (tautan ?focus=, lihat MapFocusFromUrl). Hanya alert yang punya
// titik; alert router tidak, dan itu ditulis, bukan dibiarkan kosong.
export function HighlightOnMap({
  alert,
  compact = false,
}: {
  alert: Pick<ActiveAlert, "customerId" | "location">;
  // Di grid riwayat kanan yang diringankan: ikon minimalis saja tanpa
  // kotak tombol; nama penuh tetap di aria-label/title.
  compact?: boolean;
}) {
  const { latitude, longitude } = alert.location;
  const href =
    alert.customerId === null ? null : mapFocusHref(alert.customerId);
  if (href === null || latitude === null || longitude === null) {
    // Grid riwayat (compact): kolom Aksi hanya ikon — teks "Tidak ada
    // titik" bocor memenuhi kolom sempit (koreksi pengguna 13.31 WIB),
    // jadi ikon redup saja, teksnya untuk pembaca layar/title.
    if (compact) {
      return (
        <span
          className="inline-flex size-[18px] items-center justify-center text-muted-foreground/50"
          title="Tidak ada titik di peta"
        >
          <MapPinOff className="size-3" strokeWidth={1.75} aria-hidden="true" />
          <span className="sr-only">Tidak ada titik di peta</span>
        </span>
      );
    }
    return (
      <span className="text-[9.5px] leading-tight text-muted-foreground/70">
        Tidak ada titik
      </span>
    );
  }
  return (
    <Button
      variant={compact ? "ghost" : "outline"}
      size="xs"
      asChild
      className={
        compact
          ? "size-[18px] p-0 text-muted-foreground hover:text-foreground"
          : "h-5 px-1.5 text-[11px]"
      }
    >
      <Link
        href={href}
        aria-label={`Sorot ${alert.location.name} di peta`}
        title="Sorot di peta"
      >
        <MapPin className="size-3" strokeWidth={1.75} aria-hidden="true" />
        {/* Grid riwayat ringan: ikon saja; label untuk pembaca layar,
            nama penuh tetap di aria-label/title. */}
        <span className={compact ? "sr-only" : "sm:hidden"}>Peta</span>
        {!compact && <span className="hidden sm:inline">Sorot di peta</span>}
      </Link>
    </Button>
  );
}
