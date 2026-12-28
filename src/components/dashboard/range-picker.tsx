"use client";

import { cn } from "cn";
import {
  TRAFFIC_RANGES,
  type TrafficRange,
  type TrafficRangeId,
} from "@/lib/dashboard/ranges";

// Tombol bergantian: satu rentang aktif pada satu waktu. Memakai aria-pressed
// supaya pembaca layar menyebut mana yang sedang dipilih.
export function RangePicker({
  value,
  onChange,
  ranges = TRAFFIC_RANGES,
}: {
  value: TrafficRangeId;
  onChange: (range: TrafficRangeId) => void;
  ranges?: readonly TrafficRange[];
}) {
  return (
    <div
      role="group"
      aria-label="Rentang waktu grafik"
      className="inline-flex max-w-full flex-wrap gap-0.5 rounded-lg border bg-muted p-0.5"
    >
      {ranges.map((range) => {
        const active = range.id === value;
        return (
          <button
            key={range.id}
            type="button"
            aria-pressed={active}
            onClick={() => onChange(range.id)}
            className={cn(
              "rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50",
              active
                ? "bg-card text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            {range.label}
          </button>
        );
      })}
    </div>
  );
}
