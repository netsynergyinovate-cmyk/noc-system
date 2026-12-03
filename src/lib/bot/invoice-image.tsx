import { ImageResponse } from "next/og";
import { dateLabel, monthLabel, rupiah, type NoticeInvoice } from "./invoice.ts";

const NAVY = "#0f2d52";
const MUTED = "#64748b";

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div style={{ display: "flex", justifyContent: "space-between", padding: "14px 0", borderBottom: "1px solid #e2e8f0", fontSize: 26 }}>
      <span style={{ color: MUTED }}>{label}</span>
      <span style={{ color: "#0f172a", fontWeight: 700, maxWidth: 430, textAlign: "right" }}>{value}</span>
    </div>
  );
}

/** PNG invoice (belum lunas = pengingat, lunas = bukti lunas). Tanpa emoji: emoji next/og diunduh dari CDN. */
export function invoiceImage(inv: NoticeInvoice, { brand, paymentInfo }: { brand: string; paymentInfo: string }) {
  const paid = inv.status === "paid";
  const accent = paid ? "#15803d" : "#b45309";
  const payLines = (paymentInfo || "Ketik ADMIN di WhatsApp ini untuk cara pembayaran.").split("\n").slice(0, 6);

  return new ImageResponse(
    (
      <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", background: "#eef2f7", padding: 36 }}>
        <div style={{ display: "flex", flexDirection: "column", flex: 1, background: "white", borderRadius: 28, overflow: "hidden" }}>
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", background: NAVY, color: "white", padding: "34px 40px" }}>
            <div style={{ display: "flex", flexDirection: "column" }}>
              <span style={{ fontSize: 34, fontWeight: 700 }}>{brand || "Internet Rumah"}</span>
              <span style={{ fontSize: 22, opacity: 0.75, marginTop: 6 }}>{inv.invoiceCode}</span>
            </div>
            <span style={{ fontSize: 40, fontWeight: 700, letterSpacing: 2 }}>{paid ? "BUKTI LUNAS" : "INVOICE"}</span>
          </div>

          <div style={{ display: "flex", flexDirection: "column", padding: "28px 40px", flex: 1 }}>
            <div style={{ display: "flex", alignSelf: "flex-start", background: accent, color: "white", borderRadius: 999, padding: "8px 24px", fontSize: 24, fontWeight: 700 }}>
              {paid ? "LUNAS" : "BELUM DIBAYAR"}
            </div>
            <div style={{ display: "flex", flexDirection: "column", marginTop: 18 }}>
              <Row label="Nama" value={inv.custName} />
              <Row label="ID Pelanggan" value={inv.custId} />
              <Row label="Periode" value={monthLabel(inv.periode)} />
              <Row label="Jatuh tempo" value={dateLabel(inv.dueDate)} />
              {paid && <Row label="Tanggal bayar" value={dateLabel(inv.payDate)} />}
              {paid && inv.payMethod && <Row label="Metode" value={inv.payMethod} />}
            </div>

            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginTop: 26, padding: "24px 28px", borderRadius: 20, background: paid ? "#f0fdf4" : "#fffbeb", border: `2px solid ${accent}` }}>
              <span style={{ fontSize: 28, color: accent, fontWeight: 700 }}>{paid ? "Total dibayar" : "Total tagihan"}</span>
              <span style={{ fontSize: 46, color: accent, fontWeight: 700 }}>{rupiah(paid ? inv.amount : inv.remainingAmount)}</span>
            </div>

            {!paid && (
              <div style={{ display: "flex", flexDirection: "column", marginTop: 24, padding: "20px 28px", borderRadius: 20, background: "#f8fafc" }}>
                <span style={{ fontSize: 24, color: NAVY, fontWeight: 700, marginBottom: 8 }}>Cara pembayaran</span>
                {payLines.map((line, i) => (
                  <span key={i} style={{ fontSize: 24, color: "#334155", marginTop: 4 }}>{line}</span>
                ))}
              </div>
            )}

            <div style={{ display: "flex", marginTop: "auto", paddingTop: 24, fontSize: 22, color: MUTED }}>
              {paid
                ? "Terima kasih, pembayaran Anda sudah tercatat. Simpan gambar ini sebagai bukti."
                : "Sudah membayar? Balas SUDAH BAYAR di WhatsApp ini."}
            </div>
          </div>
        </div>
      </div>
    ),
    { width: 800, height: 1100, headers: { "Cache-Control": "no-store" } },
  );
}
