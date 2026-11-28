"use client";

import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  DEFAULT_STALE_OFFLINE_DAYS,
  type StaleOnu,
  type StaleReason,
} from "@/lib/dashboard/onu-stale";

const errorMessage = async (res: Response, fallback: string) => {
  const body: { error?: { message?: string } } | null = await res
    .json()
    .catch(() => null);
  return body?.error?.message ?? `${fallback} (HTTP ${res.status})`;
};

function reasonText(r: StaleReason) {
  if (r.kind === "inactive") return `Offline ${r.days} hari`;
  const by = `${r.byPon}/${r.byOnu} ${r.byDescription ?? ""}`.trim();
  return r.confirmed
    ? `Diganti: pelanggan ${r.byCustomerPppoe} kini di ONU ${by}`
    : `Kode ${r.code} juga dipakai ONU online ${by}`;
}

// Kandidat binding ONU basi di OLT dan tombol hapus per ONU (dengan konfirmasi).
export function OnuStaleCard() {
  const [days, setDays] = useState(DEFAULT_STALE_OFFLINE_DAYS);
  const [rows, setRows] = useState<StaleOnu[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [message, setMessage] = useState("");
  const [target, setTarget] = useState<StaleOnu | null>(null);
  const [removing, setRemoving] = useState(false);

  const load = useCallback(async (d: number) => {
    setLoading(true);
    try {
      const res = await fetch(`/api/onus/stale?days=${d}`, {
        cache: "no-store",
      });
      if (!res.ok) {
        setMessage(await errorMessage(res, "Gagal memuat kandidat"));
        return;
      }
      setRows(((await res.json()) as { data: StaleOnu[] }).data);
    } catch {
      setMessage("Server aplikasi tidak terjangkau.");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load(DEFAULT_STALE_OFFLINE_DAYS);
  }, [load]);

  async function confirmRemove() {
    if (!target) return;
    setRemoving(true);
    try {
      const res = await fetch(`/api/onus/${target.id}/unbind`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ offlineDays: days }),
      });
      if (!res.ok) {
        setMessage(await errorMessage(res, "Gagal menghapus binding"));
      } else {
        const body = (await res.json()) as { message: string };
        setMessage(body.message);
        setRows((r) => r?.filter((x) => x.id !== target.id) ?? null);
      }
    } catch {
      setMessage("Server aplikasi tidak terjangkau. Tidak ada yang dihapus.");
    } finally {
      setRemoving(false);
      setTarget(null);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>ONU Basi di OLT</CardTitle>
        <CardDescription>
          Binding ONU yang modemnya sudah diganti atau lama offline. Hapus satu
          per satu; aplikasi mengecek ulang MAC dan status di OLT sebelum
          menghapus, lalu menyimpan konfigurasi OLT. Lama offline dihitung sejak
          aplikasi mencatatnya, bukan sejak ONU benar-benar mati.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="flex flex-wrap items-end gap-2">
          <label className="grid gap-1 text-xs text-muted-foreground">
            Offline minimal (hari)
            <Input
              type="number"
              min={1}
              max={365}
              value={days}
              onChange={(e) => setDays(Number(e.target.value) || 1)}
              className="w-28"
            />
          </label>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => !loading && void load(days)}
            aria-disabled={loading}
          >
            <RefreshCw aria-hidden="true" className="size-4" />
            {loading ? "Memuat…" : "Muat ulang"}
          </Button>
        </div>
        {message && (
          <p role="status" className="text-sm">
            {message}
          </p>
        )}
        {rows && rows.length === 0 && (
          <p className="text-sm text-muted-foreground">
            Tidak ada kandidat ONU basi.
          </p>
        )}
        {rows && rows.length > 0 && (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>PON/ONU</TableHead>
                  <TableHead>Nama di OLT</TableHead>
                  <TableHead>MAC</TableHead>
                  <TableHead>Alasan</TableHead>
                  <TableHead className="text-right">Aksi</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((r) => (
                  <TableRow key={r.id}>
                    <TableCell className="font-mono">
                      {r.pon}/{r.onu}
                    </TableCell>
                    <TableCell>
                      {r.description ?? "—"}
                      {r.customerPppoe && (
                        <Badge variant="outline" className="ml-2">
                          terpetakan {r.customerPppoe}
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell className="font-mono text-xs">{r.mac}</TableCell>
                    <TableCell className="text-xs">
                      {r.reasons.map((x) => (
                        <div key={x.kind}>{reasonText(x)}</div>
                      ))}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        className="text-destructive"
                        onClick={() => setTarget(r)}
                      >
                        <Trash2 aria-hidden="true" className="size-4" />
                        Hapus dari OLT
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </CardContent>

      <AlertDialog
        open={Boolean(target)}
        onOpenChange={(open) => !open && !removing && setTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Hapus binding ONU {target?.pon}/{target?.onu}?
            </AlertDialogTitle>
            <AlertDialogDescription className="space-y-1 text-xs">
              <span className="block">
                {target?.description ?? "Tanpa nama"} — MAC {target?.mac}
              </span>
              {target?.reasons.map((x) => (
                <span key={x.kind} className="block">
                  {reasonText(x)}
                </span>
              ))}
              <span className="block pt-1">
                OLT akan menjalankan{" "}
                <code>no bind-onu onu-id {target?.onu}</code> di PON{" "}
                {target?.pon} lalu <code>save</code>. Bila modem ini menyala
                lagi, ia harus terdaftar ulang sesuai mode otentikasi OLT.
                {target?.customerPppoe &&
                  ` Pemetaan ke ${target.customerPppoe} ikut terhapus.`}
              </span>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={removing}>Batal</AlertDialogCancel>
            <AlertDialogAction
              onClick={(e) => {
                e.preventDefault();
                void confirmRemove();
              }}
              disabled={removing}
              className="bg-destructive text-white hover:bg-destructive/90"
            >
              {removing ? "Menghapus…" : "Hapus dari OLT"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
