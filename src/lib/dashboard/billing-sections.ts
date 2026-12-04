import { FileText, History, QrCode, ScrollText, Send, Settings, Wallet, type LucideIcon } from "lucide-react";

// Halaman-halaman Billing (/app/billing/<slug>), urutan = urutan tab di header halaman.
// manage: butuh izin billing:manage (halaman menolak dengan 404, tab disembunyikan; API tetap memeriksa).
export type BillingSection = { slug: string; label: string; icon: LucideIcon; manage?: boolean };

export const billingSections: BillingSection[] = [
  { slug: "metode-pembayaran", label: "Metode Pembayaran", icon: Wallet },
  { slug: "antrian-kirim", label: "Antrian Kirim", icon: Send, manage: true },
  { slug: "log-pengiriman", label: "Log Pengiriman", icon: ScrollText, manage: true },
  { slug: "pratinjau", label: "Pratinjau & Bukti QR", icon: QrCode, manage: true },
  { slug: "riwayat-sinkron", label: "Riwayat Sinkron", icon: History },
  { slug: "pengaturan-runsnet", label: "Pengaturan RunsNet", icon: Settings, manage: true },
];

export const billingOverview = { label: "Tagihan RunsNet", icon: FileText };

export const billingSection = (slug: string) => billingSections.find((s) => s.slug === slug);

export const billingPreviewHref = (invoiceCode: string) => `/app/billing/pratinjau?invoice=${encodeURIComponent(invoiceCode)}`;
