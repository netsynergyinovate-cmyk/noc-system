import type { Metadata } from "next";
import { requireSession } from "@/lib/session";
import { MapClient } from "./map-client";

export const metadata: Metadata = {
  title: "Peta Jaringan - NOC ISP",
  description:
    "Peta infrastruktur jaringan, jalur kabel serat optik, dan sebaran pelanggan.",
};

export default async function PetaPage() {
  await requireSession();
  return (
    // Mengisi sisa tinggi shell persis (dulu margin negatif + calc 100dvh
    // tidak cocok padding shell/banner sehingga tepi peta kepotong).
    <div
      className="relative h-full min-h-0 w-full min-w-0 flex-1 overflow-hidden rounded-xl border bg-background"
      data-testid="peta-page"
    >
      <MapClient />
    </div>
  );
}
