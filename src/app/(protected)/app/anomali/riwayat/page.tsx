import type { Metadata } from "next";
import { DiagnosticRunHistory } from "@/components/dashboard/diagnostic-run-history";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Riwayat Diagnosa" };

export default async function DiagnosticHistoryPage() {
  await requireSession();
  return (
    <div className="flex h-[calc(100dvh-17.5rem)] max-h-[calc(100dvh-17.5rem)] w-full flex-col gap-3 overflow-hidden lg:h-[calc(100dvh-3rem)]">
      <DiagnosticRunHistory />
    </div>
  );
}
