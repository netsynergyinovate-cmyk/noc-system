"use client";

import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Sparkles } from "lucide-react";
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
  applyOnuChangeLive,
  fetchLiveOlts,
  fetchOnuChangesLive,
  runOnuMatchLive,
} from "@/lib/dashboard/olt-live";
import {
  onuChangeLabel,
  type BillingInfo,
  type OnuChangesData,
} from "@/lib/dashboard/onu-change";

const billingTone: Record<string, string> = {
  active: "border-success/40 bg-success/10 text-success",
  isolir: "border-warning/40 bg-warning/10 text-warning",
  terminate: "border-destructive/40 bg-destructive/10 text-destructive",
};

/** Status pelanggan di billing RunsNet (Active / Isolir / Terminate) + koneksi. */
export function BillingBadge({ billing }: { billing: BillingInfo | null }) {
  if (!billing)
    return <span className="text-muted-foreground">Tidak ada di billing</span>;
  return (
    <span className="flex flex-col gap-0.5">
      <Badge
        variant="outline"
        className={`w-fit ${billingTone[billing.status.trim().toLowerCase()] ?? ""}`}
      >
        {billing.status}
      </Badge>
      {billing.connectivity && (
        <span className="text-muted-foreground">{billing.connectivity}</span>
      )}
    </span>
  );
}

const kindTone: Record<string, string> = {
  pelanggan_baru: "border-primary/40 bg-primary/10 text-primary",
  ont_diganti: "border-warning/40 bg-warning/10 text-warning",
  konflik: "border-destructive/40 bg-destructive/10 text-destructive",
  tanpa_bukti: "",
};

type OltChanges = { id: string; name: string; data: OnuChangesData };

async function loadChanges(): Promise<OltChanges[]> {
  const out: OltChanges[] = [];
  for (const o of await fetchLiveOlts())
    out.push({ id: o.id, name: o.name, data: await fetchOnuChangesLive(o.id) });
  return out;
}

const wib = (iso: string) =>
  new Date(iso).toLocaleString("id-ID", {
    timeZone: "Asia/Jakarta",
    dateStyle: "medium",
    timeStyle: "short",
  });

// ONU online yang belum terpetakan: pelanggan baru, ONT diganti, atau perlu dicek, dengan
// bukti sesi PPPoE (MAC) dan status billing. Model terukur aman dipetakan otomatis tiap 5 menit.
export function OnuChangeCard() {
  const [olts, setOlts] = useState<OltChanges[] | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [busy, setBusy] = useState<string | null>(null);

  const load = useCallback(
    () =>
      loadChanges().then(
        (next) => {
          setOlts(next);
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

  async function apply(oltId: string, onuId: string) {
    setBusy(onuId);
    setMessage("Memetakan ONU ke pelanggan…");
    try {
      const res = await applyOnuChangeLive(oltId, onuId);
      setMessage(res.message);
      await load();
    } finally {
      setBusy(null);
    }
  }

  async function matchNow() {
    setBusy("match");
    setMessage("Mencocokkan ONU ke pelanggan…");
    try {
      const msgs: string[] = [];
      for (const o of olts ?? []) {
        const res = await runOnuMatchLive(o.id);
        msgs.push(`${o.name}: ${res.message}`);
      }
      setMessage(msgs.join(" ") || "Belum ada OLT.");
      await load();
    } finally {
      setBusy(null);
    }
  }

  return (
    <Card data-testid="onu-change-card">
      <CardHeader className="flex flex-col gap-3 pb-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex flex-col gap-1.5">
          <CardTitle className="text-lg">ONU Baru / Diganti</CardTitle>
          <CardDescription>
            ONU online yang belum punya pelanggan. Bukti: sesi PPPoE yang MAC
            modemnya cocok, dan status pelanggan di billing. Model yang sudah
            terukur aman dipetakan otomatis tiap 5 menit; sisanya tunggu
            konfirmasi.
          </CardDescription>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button
            type="button"
            variant="outline"
            onClick={() => void matchNow()}
            disabled={busy !== null || !olts?.length}
          >
            <Sparkles aria-hidden="true" className="size-4" />
            {busy === "match" ? "Mencocokkan…" : "Cocokkan sekarang"}
          </Button>
          <Button
            type="button"
            variant="outline"
            onClick={() => void load()}
            disabled={busy !== null}
          >
            <RefreshCw aria-hidden="true" className="size-4" />
            Muat ulang
          </Button>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <p
          role="status"
          aria-live="polite"
          className="min-h-5 text-sm text-muted-foreground"
        >
          {error || message || (olts === null ? "Memuat…" : "")}
        </p>
        {olts?.map(({ id, name, data }) => (
          <section key={id} className="flex flex-col gap-2">
            <h3 className="text-sm font-medium">
              {name}: {data.rows.length} ONU belum terpetakan
              <span className="block text-xs font-normal text-muted-foreground">
                {data.sessionsRead
                  ? "Sesi PPPoE router terbaca."
                  : "Sesi PPPoE router tidak terbaca: tidak ada dugaan."}{" "}
                Billing per{" "}
                {data.billingSyncedAt ? wib(data.billingSyncedAt) : "—"}.
              </span>
            </h3>
            {data.rows.length > 0 && (
              <div className="overflow-x-auto rounded-md border">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>PON/ONU</TableHead>
                      <TableHead>Nama di OLT</TableHead>
                      <TableHead>Jenis</TableHead>
                      <TableHead>Pelanggan (sesi PPPoE)</TableHead>
                      <TableHead>Billing</TableHead>
                      <TableHead>Keterangan</TableHead>
                      <TableHead>Aksi</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {data.rows.map((r) => {
                      const canApply =
                        r.verdict.kind === "pelanggan_baru" ||
                        r.verdict.kind === "ont_diganti";
                      return (
                        <TableRow key={r.onuId}>
                          <TableCell className="font-mono text-xs">
                            {r.pon}/{r.onu}
                            <span className="block text-muted-foreground">
                              {r.model ?? "—"}
                            </span>
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            {r.currentName ?? "—"}
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant="outline"
                              className={kindTone[r.verdict.kind]}
                            >
                              {onuChangeLabel[r.verdict.kind]}
                            </Badge>
                          </TableCell>
                          <TableCell className="text-xs">
                            {r.customer ? (
                              <>
                                {r.customer.name}
                                <span className="block text-muted-foreground">
                                  {r.customer.pppoeUsername}
                                </span>
                              </>
                            ) : (
                              "—"
                            )}
                          </TableCell>
                          <TableCell className="text-xs">
                            <BillingBadge billing={r.billing} />
                          </TableCell>
                          <TableCell className="max-w-80 text-xs text-muted-foreground">
                            {r.verdict.reason}
                            {r.labelOwner && (
                              <span className="block">
                                Pemilik label: {r.labelOwner.name} (
                                {r.labelOwner.status})
                              </span>
                            )}
                          </TableCell>
                          <TableCell className="text-xs">
                            {canApply ? (
                              <Button
                                type="button"
                                size="sm"
                                variant="outline"
                                disabled={busy !== null}
                                onClick={() => void apply(id, r.onuId)}
                              >
                                {busy === r.onuId
                                  ? "Memetakan…"
                                  : r.verdict.kind === "ont_diganti"
                                    ? "Pindahkan"
                                    : "Petakan"}
                              </Button>
                            ) : (
                              <span className="text-muted-foreground">—</span>
                            )}
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
            {data.recent.length > 0 && (
              <details className="text-xs">
                <summary className="cursor-pointer text-muted-foreground">
                  Riwayat 7 hari ({data.recent.length})
                </summary>
                <ul className="mt-2 flex flex-col gap-1">
                  {data.recent.map((h, n) => (
                    <li key={`${h.at}-${n}`}>
                      {wib(h.at)} · {onuChangeLabel[h.kind]} ·{" "}
                      {h.customerName ?? "?"} ({h.pppoeUsername ?? "?"}) ke ONU{" "}
                      {h.onu ?? "?"}
                      {h.oldOnu ? `, ONU lama ${h.oldOnu} dilepas` : ""} ·{" "}
                      {h.auto ? "otomatis" : "dikonfirmasi petugas"}
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </section>
        ))}
      </CardContent>
    </Card>
  );
}
