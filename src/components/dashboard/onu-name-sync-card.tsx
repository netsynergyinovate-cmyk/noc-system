"use client";

import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Tag } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  fetchLiveOlts,
  fetchOnuNamePlanLive,
  syncOnuNamesLive,
  type OnuNamePlanRow,
} from "@/lib/dashboard/olt-live";
import { basisLabel } from "@/lib/dashboard/onu-name-sync";
import { BillingBadge } from "./onu-change-card";

type OltPlan = { id: string; name: string; items: OnuNamePlanRow[] };

async function loadPlans(): Promise<OltPlan[]> {
  const out: OltPlan[] = [];
  for (const o of await fetchLiveOlts())
    out.push({
      id: o.id,
      name: o.name,
      items: await fetchOnuNamePlanLive(o.id),
    });
  return out;
}

// Nama ONU di OLT vs nama pelanggan di aplikasi. Backend juga menyinkronkan
// otomatis tiap 5 menit; kartu ini untuk melihat dan memaksa sekarang.
export function OnuNameSyncCard() {
  const [plans, setPlans] = useState<OltPlan[] | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState<string | null>(null);

  const load = useCallback(
    () =>
      loadPlans().then(
        (next) => {
          setPlans(next);
          setError("");
        },
        (err: unknown) =>
          setError(err instanceof Error ? err.message : "Gagal memuat data."),
      ),
    [],
  );

  useEffect(() => {
    void load();
  }, [load]);

  async function sync(oltId: string, onuIds?: string[]) {
    setBusy(onuIds ? onuIds[0] : oltId);
    setMessage("Menamai ONU di OLT lewat telnet lalu menyimpan konfigurasi…");
    try {
      const res = await syncOnuNamesLive(oltId, onuIds);
      setMessage(res.message);
      await load();
    } finally {
      setBusy(null);
    }
  }

  return (
    <Card data-testid="onu-name-sync-card">
      <CardHeader className="flex flex-col gap-3 pb-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex flex-col gap-1.5">
          <CardTitle className="text-lg">Sinkron Nama ONU di OLT</CardTitle>
          <CardDescription>
            Nama ONU di OLT disamakan dengan nama pelanggan (format KODE-NAMA,
            kode = 4 digit terakhir nomor PPPoE). Otomatis tiap 5 menit;
            konfigurasi OLT langsung disimpan.
          </CardDescription>
          <Badge variant="outline" className="w-fit">
            Data nyata dari OLT (polling telnet)
          </Badge>
        </div>
        <Button
          type="button"
          variant="outline"
          onClick={() => void load()}
          disabled={busy !== null}
        >
          <RefreshCw aria-hidden="true" className="size-4" />
          Muat ulang
        </Button>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <p
          role="status"
          aria-live="polite"
          className="min-h-5 text-sm text-muted-foreground"
        >
          {error || message || (plans === null ? "Memuat…" : "")}
        </p>
        {plans?.map((p) => {
          const beda = p.items.filter((i) => i.state === "beda");
          const lewati = p.items.filter((i) => i.state === "lewati");
          const sesuai = p.items.length - beda.length - lewati.length;
          const shown = [...beda, ...lewati];
          return (
            <section key={p.id} className="flex flex-col gap-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-sm font-medium">
                  {p.name}: {sesuai} sesuai, {beda.length} beda, {lewati.length}{" "}
                  dilewati
                </h3>
                <Button
                  type="button"
                  size="sm"
                  disabled={busy !== null || beda.length === 0}
                  onClick={() => void sync(p.id)}
                >
                  <Tag aria-hidden="true" className="size-4" />
                  {busy === p.id
                    ? "Menamai…"
                    : `Sinkronkan semua (${beda.length})`}
                </Button>
              </div>
              {shown.length > 0 && (
                <div className="overflow-x-auto rounded-md border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>PON/ONU</TableHead>
                        <TableHead>Nama di OLT</TableHead>
                        <TableHead>Nama dari aplikasi</TableHead>
                        <TableHead>Dasar pencocokan</TableHead>
                        <TableHead>Billing</TableHead>
                        <TableHead>Aksi</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {shown.map((i) => (
                        <TableRow key={i.onuId}>
                          <TableCell className="font-mono text-xs">
                            {i.pon}/{i.onu}
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            {i.currentName ?? "—"}
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            {i.target ?? "—"}
                          </TableCell>
                          <TableCell className="text-xs">
                            {basisLabel[i.basis]}
                            <span className="block text-muted-foreground">
                              {i.pppoeUsername}
                            </span>
                          </TableCell>
                          <TableCell className="text-xs">
                            <BillingBadge billing={i.billing} />
                          </TableCell>
                          <TableCell className="text-xs">
                            {i.state === "beda" ? (
                              <Button
                                type="button"
                                size="sm"
                                variant="outline"
                                disabled={busy !== null}
                                onClick={() => void sync(p.id, [i.onuId])}
                              >
                                {busy === i.onuId ? "Menamai…" : "Sinkron"}
                              </Button>
                            ) : (
                              <span className="text-muted-foreground">
                                {i.reason}
                              </span>
                            )}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </section>
          );
        })}
      </CardContent>
    </Card>
  );
}
