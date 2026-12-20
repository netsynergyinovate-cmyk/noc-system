import type { Metadata } from "next";
import { Suspense } from "react";
import { NetflowBoard } from "@/components/dashboard/netflow-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Analisis Trafik NetFlow" };

export default async function NetflowPage() {
  await requireSession();
  return (
    <div className="flex w-full min-w-0 max-w-full flex-col gap-2 overflow-x-clip max-sm:h-[calc(100dvh-10.75rem)] sm:gap-4">
      <div className="flex min-w-0 flex-col gap-1 sm:gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2 sm:gap-3">
          <h1 className="min-w-0 break-words text-lg font-semibold leading-tight tracking-tight sm:text-3xl">
            Analisis Trafik NetFlow (Port 2055)
          </h1>
        </div>
        <p className="hidden text-sm text-muted-foreground sm:block">
          Inspeksi aliran trafik IP per router, protokol, dan aplikasi teratas.
        </p>
      </div>
      <Suspense
        fallback={
          <p className="text-sm text-muted-foreground">Memuat NetFlow…</p>
        }
      >
        <NetflowBoard />
      </Suspense>
    </div>
  );
}
