"use client";

import { useState, type ReactNode } from "react";
import { Info } from "lucide-react";

// Tombol ⓘ "Apa ini?" pola Deteksi Anomali (KindInfoDisclosure): penjelasan
// bahasa awam + sumber data, dibuka-tutup di tempat, tidak memenuhi layar.
export function InfoDisclosure({
  label = "Apa ini?",
  children,
}: {
  label?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <span className="inline-block align-middle">
      <button
        type="button"
        data-testid="info-disclosure"
        onClick={() => setOpen((prev) => !prev)}
        className="inline-flex items-center gap-1 text-[11px] font-normal text-muted-foreground underline decoration-dotted transition-colors hover:text-foreground"
        aria-expanded={open}
      >
        <Info className="size-3" aria-hidden="true" />
        <span>{open ? "Tutup penjelasan" : label}</span>
      </button>
      {open && (
        <span className="mt-1.5 block rounded-md border border-border bg-muted/40 p-2 text-[11px] font-normal leading-relaxed text-muted-foreground animate-in fade-in-50 duration-150">
          {children}
        </span>
      )}
    </span>
  );
}
