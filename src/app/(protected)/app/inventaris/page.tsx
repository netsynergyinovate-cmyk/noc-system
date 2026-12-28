import type { Metadata } from "next";
import { Boxes } from "lucide-react";
import { InventarisBoard } from "@/components/dashboard/inventaris-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Inventaris & IPAM" };

// Inventaris & IPAM lengkap (contoh data asli ACC pengguna 28 Des
// 2026). Halaman hanya tampilan: sinkron MikroTik, CPE, rekonsiliasi,
// reservasi, dan stok semuanya backend Go (/api/v1/inventaris*),
// tanpa route handler Next baru.
export default async function InventarisPage() {
  await requireSession();
  return (
    <div className="noc-page gap-2 overflow-hidden">
      <div className="shrink-0 border-b pb-1.5">
        <h1 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight uppercase">
          <Boxes className="size-4 text-primary" strokeWidth={1.75} aria-hidden="true" />
          Inventaris &amp; IPAM ⓘ
        </h1>
        <p className="text-xs text-muted-foreground">
          CPE pelanggan, pool IP PPPoE lengkap, stok material, pencocokan
          pelanggan ↔ ONU — tiap detail ada penjelasan ⓘ
        </p>
      </div>
      <InventarisBoard />
    </div>
  );
}
