import type { Metadata } from "next";
import Link from "next/link";
import { BellRing, LayoutGrid, ScrollText, Users } from "lucide-react";
import { AlertBoard } from "@/components/dashboard/alert-board";
import { requireSession } from "@/lib/session";

export const metadata: Metadata = { title: "Alert" };

// Tab satu halaman Alert & Notifikasi (PRD notifikasi-alert-kesehatan-perangkat
// §3.3). Papan Alert ada di sini; penerima dan catatan kirim masih rute
// sendiri di bawah /app/alert/whatsapp. Tab Kebijakan belum ada karena
// tabelnya (notification_policies) belum dibuat.
const tabs = [
  { href: "/app/alert", label: "Papan Alert", current: true, Icon: LayoutGrid },
  {
    href: "/app/alert/whatsapp/penerima",
    label: "Penerima & Kanal",
    Icon: Users,
  },
  { href: "/app/alert/whatsapp", label: "Catatan Pengiriman", Icon: ScrollText },
];

export default async function AlertsPage() {
  const { user } = await requireSession();
  return (
    <div className="noc-page gap-2 overflow-hidden">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b pb-1.5">
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight">
            <BellRing
              className="size-4 text-warning"
              strokeWidth={1.75}
              aria-hidden="true"
            />
            Alert
          </h1>
        </div>
        {/* HP: tab membungkus ke baris berikut, label utuh — bukan geser
            horizontal yang memotong "Catatan Pengiriman" diam-diam. */}
        <nav
          aria-label="Tab Alert"
          className="flex min-w-0 flex-wrap justify-end gap-1 font-mono text-[11px]"
        >
          {tabs.map((tab) => (
            <Link
              key={tab.href}
              href={tab.href}
              aria-current={tab.current ? "page" : undefined}
              className="inline-flex shrink-0 items-center gap-1 rounded border px-2 py-0.5 text-muted-foreground hover:text-foreground aria-[current=page]:bg-secondary aria-[current=page]:font-semibold aria-[current=page]:text-foreground"
            >
              <tab.Icon
                className="size-3 shrink-0"
                strokeWidth={1.75}
                aria-hidden="true"
              />
              {tab.label}
            </Link>
          ))}
        </nav>
      </div>
      {/* Atas nama siapa alert ditandai ditangani. Backend sungguhan mengambilnya
          dari sesi sendiri; nama ini hanya untuk server tiruan dan tampilan. */}
      <AlertBoard operator={user.name || user.email} />
    </div>
  );
}
