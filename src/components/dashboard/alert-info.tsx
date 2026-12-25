"use client";

import { Info } from "lucide-react";
import type { ReactNode } from "react";

// Penjelasan panjang halaman Alert dipindah ke pop-up ⓘ supaya tidak
// memakan layar; isinya tetap teks yang sama seperti paragraf lama.
export function AlertInfo({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <details className="group relative shrink-0">
      <summary
        aria-label={label}
        title={label}
        className="flex size-6 cursor-pointer list-none items-center justify-center rounded border text-muted-foreground hover:bg-secondary hover:text-foreground [&::-webkit-details-marker]:hidden"
      >
        <Info className="size-3.5" strokeWidth={1.75} aria-hidden="true" />
      </summary>
      <div className="absolute right-0 z-30 mt-1 w-72 max-w-[80vw] rounded border bg-popover p-2.5 text-[11px] leading-relaxed text-popover-foreground shadow-md">
        {children}
      </div>
    </details>
  );
}
