import { BillingNav } from "@/components/dashboard/billing-ops-board";
import { requireSession } from "@/lib/session";

// Header area Billing: judul + tab halaman (Tagihan RunsNet dan bagian operasional), tiap tab punya URL sendiri.
export default async function BillingLayout({ children }: { children: React.ReactNode }) {
  await requireSession();
  return (
    <div className="flex w-full flex-col gap-5">
      <header className="flex flex-col gap-3 border-b">
        <h1 className="text-2xl font-semibold tracking-tight text-foreground">Billing</h1>
        <BillingNav />
      </header>
      {children}
    </div>
  );
}
