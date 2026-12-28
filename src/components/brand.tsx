import Image from "next/image";
import Link from "next/link";

// Logo resmi NOC SYSTEM (ACC 28 Desember 2026): monogram N-O-C dengan
// home FTTH di huruf O, pulse monitoring, dan C kabel fiber optic.
// Dipakai halaman masuk/daftar, sidebar, header, dan layout admin.
// Tanpa kotak latar: master vektor SVG ORI hijau (paket vektor pengguna 28 Desember 2026).
export function Brand({ href = "/" }: { href?: string }) {
  return (
    <Link
      href={href}
      aria-label="NOC SYSTEM"
      className="inline-flex items-center rounded-lg py-0.5 transition-opacity hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring"
    >
      <Image
        src="/brand/noc-system-ori.svg"
        alt="NOC SYSTEM"
        width={1000}
        height={560}
        priority
        className="h-[4.5rem] w-auto"
      />
    </Link>
  );
}
