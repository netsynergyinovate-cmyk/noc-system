import type { Metadata } from "next";
import Image from "next/image";
import { CircleCheck, CircleX, Clock } from "lucide-react";
import logo from "@/lib/bot/assets/logo.png";
import { dateLabel, periodLabel, rupiah } from "@/lib/bot/invoice";
import { wibDateTime } from "@/lib/bot/receipt-text";
import { verifyInvoiceAny } from "@/services/bot-invoice.service";

// Halaman publik (tanpa login) yang dibuka dari QR tanda tangan CS di gambar invoice WhatsApp.
// Keaslian = tanda tangan HMAC di token (tak bisa ditebak, jadi hanya pemegang gambar invoice yang membukanya);
// data lengkap dibaca saat dipindai: struk Kasir dari wa_receipts, invoice RunsNet dari tabel sinkron billing.
export const dynamic = "force-dynamic";
export const metadata: Metadata = {
  title: "Verifikasi Invoice",
  robots: { index: false, follow: false },
};

type Props = { params: Promise<{ token: string }> };

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between gap-4 py-2 text-sm">
      <dt className="text-slate-500">{label}</dt>
      <dd className="text-right font-medium">{value}</dd>
    </div>
  );
}

export default async function VerifyInvoicePage({ params }: Props) {
  const inv = await verifyInvoiceAny((await params).token);
  const company = inv?.brand || "Net Synergy Inovate";

  return (
    // Selalu terang (warna tetap, bukan token tema): dibuka pelanggan dari HP yang mungkin bermode gelap.
    <div className="min-h-dvh bg-slate-50 text-slate-900 [color-scheme:light]">
      <main
        id="main-content"
        className="mx-auto flex max-w-md flex-col gap-6 px-4 py-10"
      >
        <Image
          src={logo}
          alt={company}
          priority
          className="mx-auto h-auto w-48"
        />
        {inv ? (
          <section className="rounded-xl border border-slate-200 bg-white p-5 shadow-sm">
            <div className="flex items-center gap-3 text-emerald-600">
              <CircleCheck className="size-7 shrink-0" aria-hidden />
              <div>
                <h1 className="text-lg font-semibold">Invoice asli</h1>
                <p className="text-sm text-slate-500">
                  Ditandatangani secara digital oleh Customer Service {company}.
                </p>
              </div>
            </div>
            <dl className="mt-4 divide-y divide-slate-200">
              <Row label="No. invoice" value={inv.invoiceCode} />
              <Row label="Pelanggan" value={inv.custName} />
              {inv.custId && <Row label="ID pelanggan" value={inv.custId} />}
              {inv.packageName && (
                <Row label="Paket layanan" value={inv.packageName} />
              )}
              {inv.periode && (
                <Row label="Periode layanan" value={periodLabel(inv)} />
              )}
              {inv.dueDate && (
                <Row label="Jatuh tempo" value={dateLabel(inv.dueDate)} />
              )}
              <Row label="Total tagihan" value={rupiah(inv.amount)} />
              {inv.paid ? (
                <>
                  <Row
                    label="Waktu bayar"
                    value={
                      inv.paidAt
                        ? wibDateTime(inv.paidAt)
                        : dateLabel(inv.payDate)
                    }
                  />
                  {inv.payMethod && (
                    <Row label="Metode bayar" value={inv.payMethod} />
                  )}
                  {inv.cashier && (
                    <Row label="Diterima oleh" value={inv.cashier} />
                  )}
                </>
              ) : (
                <Row label="Sisa tagihan" value={rupiah(inv.remainingAmount)} />
              )}
            </dl>
            <p
              className={`mt-4 flex items-center justify-center gap-2 rounded-lg py-2 text-sm font-bold tracking-wide ${
                inv.paid
                  ? "bg-emerald-600/10 text-emerald-700"
                  : "bg-amber-500/10 text-amber-700"
              }`}
            >
              {inv.paid ? (
                <CircleCheck className="size-4" aria-hidden />
              ) : (
                <Clock className="size-4" aria-hidden />
              )}
              {inv.paid ? "LUNAS" : "BELUM LUNAS"}
            </p>
            <p className="mt-3 text-center text-xs text-slate-500">
              {inv.source === "kasir"
                ? "Bukti bayar kasir: data struk tercatat di sistem saat pembayaran diterima."
                : "Status dibaca langsung dari sistem billing saat halaman ini dibuka."}
            </p>
          </section>
        ) : (
          <section className="rounded-xl border border-red-200 bg-white p-5 shadow-sm">
            <div className="flex items-center gap-3 text-red-600">
              <CircleX className="size-7 shrink-0" aria-hidden />
              <h1 className="text-lg font-semibold">Invoice tidak dikenali</h1>
            </div>
            <p className="mt-3 text-sm text-slate-500">
              Kode QR ini tidak cocok dengan invoice resmi {company}. Jangan
              lakukan pembayaran berdasarkan dokumen ini, dan hubungi Customer
              Service kami lewat WhatsApp resmi.
            </p>
          </section>
        )}
      </main>
    </div>
  );
}
