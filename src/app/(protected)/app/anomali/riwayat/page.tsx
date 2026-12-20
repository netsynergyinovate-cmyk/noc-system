import type { Metadata } from "next";
import { DiagnosticRunHistory } from "@/components/dashboard/diagnostic-run-history";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Riwayat Diagnosa" };

export default async function DiagnosticHistoryPage() {
  await requireSession();
  return (
    <div className="flex h-[calc(100dvh-15.4rem)] w-full flex-col gap-3 overflow-hidden lg:h-[calc(100dvh-3rem)]">
      <DiagnosticRunHistory />
    </div>
  );
}
