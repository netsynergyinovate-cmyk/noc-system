import type { Metadata } from "next";
import Link from "next/link";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { requirePermission } from "@/lib/session";
import { listKasirRegistrations } from "@/services/kasir-registrations.service";

export const metadata: Metadata = { title: "Pelanggan dari Kasir" };
export const dynamic = "force-dynamic";

const rupiah = new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 });

export default async function KasirRegistrationsPage() {
  await requirePermission({ billing: ["manage"] });
  const rows = await listKasirRegistrations();
  const linked = rows.filter((r) => r.customerId).length;
  return (
    <div className="flex w-full flex-col gap-6">
      <div className="flex flex-col gap-2">
        <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">Pelanggan dari Kasir</h1>
        <p className="text-sm text-muted-foreground">
          Dikirim otomatis oleh Aplikasi Kasir. {rows.length} pelanggan, {linked} sudah tersambung ke pelanggan router
          lewat PPPoE; sisanya pendaftaran yang PPPoE-nya belum muncul di router.
        </p>
      </div>
      <div className="overflow-x-auto rounded-lg border">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Nama</TableHead>
              <TableHead>PPPoE</TableHead>
              <TableHead>HP</TableHead>
              <TableHead>Alamat</TableHead>
              <TableHead>Paket</TableHead>
              <TableHead>Titik</TableHead>
              <TableHead>Status</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.length === 0 && (
              <TableRow>
                <TableCell colSpan={7} className="text-center text-muted-foreground">
                  Belum ada data dari Kasir.
                </TableCell>
              </TableRow>
            )}
            {rows.map((r) => (
              <TableRow key={r.kasirId}>
                <TableCell className="font-medium">{r.name}</TableCell>
                <TableCell>{r.pppoeUsername ?? "—"}</TableCell>
                <TableCell>{r.phone ?? "—"}</TableCell>
                <TableCell className="max-w-64 truncate" title={r.address ?? undefined}>{r.address ?? "—"}</TableCell>
                <TableCell>
                  {r.packageName ?? "—"}
                  {r.price ? <span className="block text-xs text-muted-foreground">{rupiah.format(r.price)}</span> : null}
                </TableCell>
                <TableCell>
                  {r.latitude != null && r.longitude != null ? `${r.latitude.toFixed(5)}, ${r.longitude.toFixed(5)}` : "—"}
                </TableCell>
                <TableCell>
                  {r.customerId ? (
                    <Link href={`/app/pelanggan/${r.customerId}`}>
                      <Badge>Tersambung</Badge>
                    </Link>
                  ) : (
                    <Badge variant="outline">Menunggu PPPoE</Badge>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
    </div>
  );
}
