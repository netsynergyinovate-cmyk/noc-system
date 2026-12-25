"use client";

import type { ReactNode } from "react";
import {
  CalendarClock,
  Layers,
  ListFilter,
  RotateCcw,
  Router,
  Search,
  TriangleAlert,
  type LucideIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { anomalyRules } from "@/lib/dashboard/anomalies";
import { ALERT_HISTORY_SECONDS } from "@/lib/dashboard/alerts";
import { formatInteger } from "@/lib/dashboard/format";
import {
  incidentLabels,
  incidentSeverityLabels,
} from "@/lib/dashboard/incidents";
import {
  defaultResolvedFilters,
  hasActiveResolvedFilters,
  type ResolvedFacetCounts,
  type ResolvedFilters,
  type ResolvedWindow,
} from "@/lib/dashboard/resolved-filter";
import type {
  DashboardRouter,
  IncidentKind,
  IncidentSeverity,
} from "@/lib/dashboard/types";
import {
  ALERT_CATEGORY_MAP,
  type AlertCategoryKey,
} from "@/lib/dashboard/alert-categories";
import { selectClassName } from "./select-class";

const severities: IncidentSeverity[] = ["critical", "warning", "info"];
const windowLabels: Record<Exclude<ResolvedWindow, "all">, string> = {
  "1h": "1 jam terakhir",
  "6h": "6 jam terakhir",
  "24h": "24 jam terakhir",
  "7d": "7 hari terakhir",
};
const days = ALERT_HISTORY_SECONDS / 86_400;

function Field({
  id,
  label,
  Icon,
  children,
}: {
  id: string;
  label: string;
  // Ikon minimalis di kiri pilihan saringan; teks pilihan tetap utuh.
  Icon?: LucideIcon;
  children: ReactNode;
}) {
  return (
    <div className="flex min-w-0 flex-col">
      <Label htmlFor={id} className="sr-only">
        {label}
      </Label>
      {Icon ? (
        <div className="relative [&_select]:pl-5 lg:[&_select]:pl-6">
          <Icon
            className="pointer-events-none absolute top-1/2 left-1.5 size-3 -translate-y-1/2 text-muted-foreground"
            strokeWidth={1.75}
            aria-hidden="true"
          />
          {children}
        </div>
      ) : (
        children
      )}
    </div>
  );
}

// Pencarian dan saringan riwayat alert. Angka di tiap pilihan adalah banyaknya
// alert yang akan tampil bila pilihan itu dipilih (saringan lain tetap berlaku),
// jadi petugas tahu sebelum memilih apakah ada isinya.
export function ResolvedFilterBar({
  filters,
  counts,
  routers,
  onChange,
}: {
  filters: ResolvedFilters;
  counts: ResolvedFacetCounts;
  routers: DashboardRouter[];
  onChange: (filters: ResolvedFilters) => void;
}) {
  const n = formatInteger;
  const sum = (values: number[]) => values.reduce((a, b) => a + b, 0);
  const kindTotal = sum(anomalyRules.map((rule) => counts.kind[rule.kind]));
  const severityTotal = sum(severities.map((s) => counts.severity[s]));
  const routerTotal = sum(
    routers.map((router) => counts.router[router.id] ?? 0),
  );

  return (
    // Enter di kolom cari tidak boleh mengirim formulir dan memuat ulang halaman.
    <form
      role="search"
      aria-label="Cari dan saring riwayat alert"
      onSubmit={(event) => event.preventDefault()}
      className="grid shrink-0 grid-cols-3 items-center gap-1 lg:grid-cols-2"
    >
      {/* Satu baris rapat: kolom cari dan pilihan sejajar; label tetap ada
          untuk pembaca layar. */}
      <div className="col-span-3 min-w-0 lg:col-span-2">
        <Field id="resolved-search" label="Cari alert">
          <div className="relative">
            <Search
              className="pointer-events-none absolute top-1/2 left-2 size-3 -translate-y-1/2 text-muted-foreground/70"
              strokeWidth={1.75}
              aria-hidden="true"
            />
            <Input
              id="resolved-search"
              type="search"
              autoComplete="off"
              placeholder="Cari nama / router / ODP"
              className="h-6 border-input/50 bg-transparent pl-7 text-[11px] shadow-none"
              value={filters.query}
              onChange={(event) =>
                onChange({ ...filters, query: event.target.value })
              }
            />
          </div>
        </Field>
      </div>
      <Field id="resolved-category" label="Kategori" Icon={Layers}>
        <select
          id="resolved-category"
          className={`${selectClassName} h-6 border-input/50 bg-transparent px-0.5 text-[10px] text-muted-foreground shadow-none lg:px-1 lg:text-[11px]`}
          value={filters.category ?? "all"}
          onChange={(event) =>
            onChange({
              ...filters,
              category: event.target.value as AlertCategoryKey,
            })
          }
        >
          <option value="all">Semua kategori</option>
          {(["core", "optical", "customer", "other"] as const).map((key) => (
            <option key={key} value={key}>
              {ALERT_CATEGORY_MAP[key].label} ({n(counts.category?.[key] ?? 0)})
            </option>
          ))}
        </select>
      </Field>
      <Field id="resolved-kind" label="Jenis" Icon={ListFilter}>
        <select
          id="resolved-kind"
          className={`${selectClassName} h-6 border-input/50 bg-transparent px-0.5 text-[10px] text-muted-foreground shadow-none lg:px-1 lg:text-[11px]`}
          value={filters.kind}
          onChange={(event) =>
            onChange({
              ...filters,
              kind: event.target.value as IncidentKind | "all",
            })
          }
        >
          <option value="all">Semua jenis ({n(kindTotal)})</option>
          {anomalyRules.map((rule) => (
            <option key={rule.kind} value={rule.kind}>
              {incidentLabels[rule.kind]} ({n(counts.kind[rule.kind])})
            </option>
          ))}
        </select>
      </Field>
      <Field id="resolved-severity" label="Tingkat" Icon={TriangleAlert}>
        <select
          id="resolved-severity"
          className={`${selectClassName} h-6 border-input/50 bg-transparent px-0.5 text-[10px] text-muted-foreground shadow-none lg:px-1 lg:text-[11px]`}
          value={filters.severity}
          onChange={(event) =>
            onChange({
              ...filters,
              severity: event.target.value as IncidentSeverity | "all",
            })
          }
        >
          <option value="all">Semua tingkat ({n(severityTotal)})</option>
          {severities.map((severity) => (
            <option key={severity} value={severity}>
              {incidentSeverityLabels[severity]} ({n(counts.severity[severity])}
              )
            </option>
          ))}
        </select>
      </Field>
      <Field id="resolved-router" label="Router" Icon={Router}>
        <select
          id="resolved-router"
          className={`${selectClassName} h-6 border-input/50 bg-transparent px-0.5 text-[10px] text-muted-foreground shadow-none lg:px-1 lg:text-[11px]`}
          value={filters.routerId}
          onChange={(event) =>
            onChange({ ...filters, routerId: event.target.value })
          }
        >
          <option value="all">Semua router ({n(routerTotal)})</option>
          {routers.map((router) => (
            <option key={router.id} value={router.id}>
              {router.name} ({n(counts.router[router.id] ?? 0)})
            </option>
          ))}
        </select>
      </Field>
      <Field id="resolved-window" label="Selesai dalam" Icon={CalendarClock}>
        <select
          id="resolved-window"
          className={`${selectClassName} h-6 border-input/50 bg-transparent px-0.5 text-[10px] text-muted-foreground shadow-none lg:px-1 lg:text-[11px]`}
          value={filters.window}
          onChange={(event) =>
            onChange({
              ...filters,
              window: event.target.value as ResolvedWindow,
            })
          }
        >
          <option value="all">
            Semua, {days} hari ({n(counts.window.all)})
          </option>
          {(["1h", "6h", "24h", "7d"] as const).map((option) => (
            <option key={option} value={option}>
              {windowLabels[option]} ({n(counts.window[option])})
            </option>
          ))}
        </select>
      </Field>
      <Button
        type="button"
        variant="ghost"
        size="xs"
        className="h-6 justify-self-start px-1 text-[11px] text-muted-foreground"
        onClick={() => onChange(defaultResolvedFilters)}
        disabled={!hasActiveResolvedFilters(filters)}
      >
        <RotateCcw className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
        Reset filter
      </Button>
    </form>
  );
}
