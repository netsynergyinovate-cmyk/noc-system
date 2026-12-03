import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { ImageResponse } from "next/og";
import { renderSVG } from "uqr";
import { dateLabel, monthLabel, PAYMENT_KIND_LABEL, rupiah, type NoticeInvoice, type PaymentMethod } from "./invoice.ts";

// Warna dari logo Net Synergy Inovate.
const NAVY = "#0d1b4c";
const BLUE = "#2563eb";
const ORANGE = "#f59e0b";
const INK = "#0f172a";
const MUTED = "#64748b";
const LINE = "#e2e8f0";
const GREEN = "#15803d";
const RED = "#dc2626";
// Latar & kotak total diberi warna status: merah = belum lunas, hijau = lunas (beda mencolok sekilas).
const TINT = { paid: "#ecfdf3", unpaid: "#fef2f2" };
const TOTAL_BG = { paid: "#d1fae5", unpaid: "#fee2e2" };

// Font & logo dibaca dari repo (ikut ke standalone lewat outputFileTracingIncludes di next.config.ts).
const DIR = join(process.cwd(), "src/lib/bot");
let assets: Promise<{ logo: string; regular: Buffer; bold: Buffer }> | null = null;
const loadAssets = () =>
  (assets ??= Promise.all([
    readFile(join(DIR, "assets/logo.png")),
    readFile(join(DIR, "fonts/Geist-Regular.ttf")),
    readFile(join(DIR, "fonts/Geist-Bold.ttf")),
  ]).then(([logo, regular, bold]) => ({ logo: `data:image/png;base64,${logo.toString("base64")}`, regular, bold })));

// Satu baris, terpotong "…" bila kepanjangan (nama/paket panjang tidak boleh mendorong tata letak).
const oneLine = { whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } as const;

const svgUri = (svg: string) => `data:image/svg+xml;base64,${Buffer.from(svg).toString("base64")}`;

function Label({ children }: { children: string }) {
  return <span style={{ fontSize: 15, color: MUTED, letterSpacing: 1.5, fontWeight: 700 }}>{children}</span>;
}

function Pair({ label, value, strong }: { label: string; value: string; strong?: boolean }) {
  return (
    <div style={{ display: "flex", justifyContent: "space-between", gap: 16, marginTop: 8, fontSize: 18 }}>
      <span style={{ color: MUTED, flexShrink: 0 }}>{label}</span>
      <span style={{ color: INK, fontWeight: strong ? 700 : 400, textAlign: "right" }}>{value}</span>
    </div>
  );
}

function Money({ label, value, big, color = INK, bg }: { label: string; value: string; big?: boolean; color?: string; bg?: string }) {
  return (
    <div style={{ display: "flex", justifyContent: "space-between", padding: big ? "14px 18px" : "8px 18px", fontSize: big ? 24 : 19, fontWeight: big ? 700 : 400, color, background: big ? bg : "transparent", borderRadius: 10 }}>
      <span>{label}</span>
      <span>{value}</span>
    </div>
  );
}

const COLS = [230, 250]; // lebar kolom METODE & NOMOR; ATAS NAMA mengisi sisanya

// Bukti lunas: metode bayar dari catatan pembayaran RunsNet (mis. "Pembayaran Tunai", "Transfer ke Bank BRI").
function PaidTable({ date, method, amount }: { date: string; method: string; amount: string }) {
  return (
    <div style={{ display: "flex", flexDirection: "column", marginTop: 10, border: `1px solid ${LINE}`, borderRadius: 10, overflow: "hidden" }}>
      <div style={{ display: "flex", background: "#f1f5f9", padding: "8px 14px", fontSize: 14, fontWeight: 700, color: MUTED, letterSpacing: 1 }}>
        <span style={{ width: COLS[0] }}>TANGGAL BAYAR</span>
        <span style={{ flex: 1 }}>METODE PEMBAYARAN</span>
        <span style={{ width: 170, textAlign: "right" }}>DITERIMA</span>
      </div>
      <div style={{ display: "flex", alignItems: "center", padding: "11px 14px", fontSize: 18, borderTop: `1px solid ${LINE}` }}>
        <span style={{ width: COLS[0] }}>{date}</span>
        <span style={{ flex: 1, fontWeight: 700, paddingRight: 12, ...oneLine }}>{method}</span>
        <span style={{ width: 170, textAlign: "right", fontWeight: 700, color: GREEN }}>{amount}</span>
      </div>
      <span style={{ padding: "8px 14px", fontSize: 15, color: MUTED, borderTop: `1px solid ${LINE}` }}>Terima kasih atas pembayaran Anda.</span>
    </div>
  );
}

function PayTable({ methods }: { methods: PaymentMethod[] }) {
  if (!methods.length)
    return <span style={{ fontSize: 18, marginTop: 8, color: "#334155" }}>Ketik ADMIN di WhatsApp ini untuk cara pembayaran.</span>;
  return (
    <div style={{ display: "flex", flexDirection: "column", marginTop: 10, border: `1px solid ${LINE}`, borderRadius: 10, overflow: "hidden" }}>
      <div style={{ display: "flex", background: "#f1f5f9", padding: "8px 14px", fontSize: 14, fontWeight: 700, color: MUTED, letterSpacing: 1 }}>
        <span style={{ width: COLS[0] }}>METODE</span>
        <span style={{ width: COLS[1] }}>NOMOR / AKUN</span>
        <span style={{ flex: 1 }}>ATAS NAMA</span>
      </div>
      {methods.map((m, i) => (
        <div key={i} style={{ display: "flex", alignItems: "center", padding: "9px 14px", fontSize: 18, borderTop: `1px solid ${LINE}` }}>
          <div style={{ display: "flex", flexDirection: "column", width: COLS[0], paddingRight: 12 }}>
            <span style={{ fontWeight: 700, ...oneLine }}>{m.name}</span>
            <span style={{ fontSize: 13, color: MUTED }}>{PAYMENT_KIND_LABEL[m.kind]}</span>
          </div>
          <span style={{ width: COLS[1], paddingRight: 12, fontWeight: 700, letterSpacing: 0.5, ...oneLine }}>{m.accountNumber || "-"}</span>
          <span style={{ flex: 1, color: "#334155", ...oneLine }}>{m.accountName || "-"}</span>
        </div>
      ))}
    </div>
  );
}

export interface InvoiceImageOptions {
  brand: string;
  paymentMethods: PaymentMethod[]; // tabel payment_methods; kosong = "ketik ADMIN"
  verifyUrl: string; // isi QR tanda tangan CS
}

/**
 * PNG invoice: belum lunas = pengingat (kotak tanda tangan pelanggan kosong "BELUM LUNAS"),
 * lunas = bukti lunas (kotak pelanggan terisi cap LUNAS + tanggal bayar). Tanpa emoji (emoji next/og dari CDN).
 */
export async function invoiceImage(inv: NoticeInvoice, { brand, paymentMethods, verifyUrl }: InvoiceImageOptions) {
  const { logo, regular, bold } = await loadAssets();
  const paid = inv.status === "paid";
  const accent = paid ? GREEN : RED;
  const tone = paid ? "paid" : "unpaid";
  const company = brand || "Net Synergy Inovate";
  const qr = svgUri(renderSVG(verifyUrl, { ecc: "M", border: 0, pixelSize: 6, blackColor: NAVY }));
  const already = Math.max(0, inv.amount - inv.remainingAmount);
  const methods = paymentMethods.slice(0, 5); // lebih dari 5 tidak muat di gambar

  return new ImageResponse(
    (
      <div style={{ width: "100%", height: "100%", display: "flex", flexDirection: "column", position: "relative", background: TINT[tone], fontFamily: "Geist", color: INK }}>
        <div style={{ display: "flex", height: 10, backgroundImage: `linear-gradient(90deg, ${NAVY}, ${BLUE} 55%, ${ORANGE})` }} />

        {/* Kepala: logo + judul dokumen */}
        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", padding: "34px 48px 22px" }}>
          {/* eslint-disable-next-line @next/next/no-img-element -- Satori hanya mengenal <img> */}
          <img src={logo} width={260} height={120} alt="" style={{ objectFit: "contain" }} />
          <div style={{ display: "flex", flexDirection: "column", alignItems: "flex-end" }}>
            <span style={{ fontSize: 46, fontWeight: 700, color: NAVY, letterSpacing: 3 }}>{paid ? "BUKTI LUNAS" : "INVOICE"}</span>
            <span style={{ fontSize: 19, color: MUTED, marginTop: 6 }}>No. {inv.invoiceCode}</span>
            <div style={{ display: "flex", marginTop: 12, padding: "6px 18px", borderRadius: 999, background: accent, color: "white", fontSize: 17, fontWeight: 700, letterSpacing: 1 }}>
              {paid ? "LUNAS" : "BELUM DIBAYAR"}
            </div>
          </div>
        </div>
        <div style={{ display: "flex", height: 1, background: LINE, margin: "0 48px" }} />

        {/* Penerima tagihan & rincian tanggal */}
        <div style={{ display: "flex", padding: "24px 48px", gap: 32 }}>
          <div style={{ display: "flex", flexDirection: "column", flex: 1 }}>
            <Label>DITAGIHKAN KEPADA</Label>
            <span style={{ fontSize: 26, fontWeight: 700, marginTop: 10, lineHeight: 1.2, lineClamp: 2 }}>{inv.custName}</span>
            <span style={{ fontSize: 19, color: MUTED, marginTop: 6 }}>ID Pelanggan: {inv.custId}</span>
            {inv.serviceProfile && <span style={{ fontSize: 19, color: MUTED, marginTop: 4, ...oneLine }}>{`Paket: ${inv.serviceProfile}`}</span>}
          </div>
          <div style={{ display: "flex", flexDirection: "column", width: 360 }}>
            <Label>RINCIAN TAGIHAN</Label>
            {inv.activeDate && <Pair label="Aktif sejak" value={dateLabel(inv.activeDate)} />}
            {(inv.dueDate || !paid) && <Pair label="Jatuh tempo" value={dateLabel(inv.dueDate)} strong />}
            {paid && <Pair label="Tanggal bayar" value={dateLabel(inv.payDate)} strong />}
            {paid && <Pair label="Metode bayar" value={inv.payMethod || "-"} strong />}
          </div>
        </div>

        {/* Tabel item */}
        <div style={{ display: "flex", flexDirection: "column", margin: "0 48px", border: `1px solid ${LINE}`, borderRadius: 14, overflow: "hidden", background: "white" }}>
          <div style={{ display: "flex", background: NAVY, color: "white", fontSize: 16, fontWeight: 700, letterSpacing: 1, padding: "12px 18px" }}>
            <span style={{ flex: 1 }}>DESKRIPSI</span>
            <span style={{ width: 240 }}>PERIODE LAYANAN</span>
            <span style={{ width: 170, textAlign: "right" }}>JUMLAH</span>
          </div>
          <div style={{ display: "flex", alignItems: "center", padding: "16px 18px", fontSize: 20 }}>
            <div style={{ display: "flex", flexDirection: "column", flex: 1 }}>
              <span style={{ fontWeight: 700 }}>Layanan Internet Fiber</span>
              <span style={{ fontSize: 16, color: MUTED, marginTop: 4, paddingRight: 16, ...oneLine }}>{inv.serviceProfile || "Langganan bulanan"}</span>
            </div>
            <div style={{ display: "flex", flexDirection: "column", width: 240 }}>
              <span>{inv.periodEnd ? dateLabel(inv.periode) : monthLabel(inv.periode)}</span>
              {inv.periodEnd && <span style={{ fontSize: 16, color: MUTED, marginTop: 4 }}>{`s.d. ${dateLabel(inv.periodEnd)}`}</span>}
            </div>
            <span style={{ width: 170, textAlign: "right", fontWeight: 700 }}>{rupiah(inv.amount)}</span>
          </div>
        </div>
        <div style={{ display: "flex", flexDirection: "column", alignSelf: "flex-end", width: 430, margin: "14px 48px 0" }}>
          <Money label="Subtotal" value={rupiah(inv.amount)} />
          {already > 0 && <Money label="Sudah dibayar" value={`- ${rupiah(already)}`} />}
          <Money label={paid ? "Total dibayar" : "Total tagihan"} value={rupiah(paid ? inv.amount : inv.remainingAmount)} big color={accent} bg={TOTAL_BG[tone]} />
        </div>

        {/* Cara bayar (pengingat) / catatan pembayaran (lunas) */}
        <div style={{ display: "flex", flexDirection: "column", margin: "20px 48px 0", padding: "16px 20px", borderRadius: 14, background: "white", borderLeft: `5px solid ${accent}` }}>
          <Label>{paid ? "RINCIAN PEMBAYARAN" : "CARA PEMBAYARAN"}</Label>
          {paid ? (
            <PaidTable date={dateLabel(inv.payDate)} method={inv.payMethod || "-"} amount={rupiah(already || inv.amount)} />
          ) : (
            <PayTable methods={methods} />
          )}
        </div>

        {/* Tanda tangan: CS (QR verifikasi) & pelanggan (cap LUNAS bila sudah bayar) */}
        <div style={{ display: "flex", gap: 24, margin: "auto 48px 0", paddingBottom: 22 }}>
          <div style={{ display: "flex", flex: 1, alignItems: "center", gap: 18, padding: 16, border: `1px solid ${LINE}`, borderRadius: 14, background: "white" }}>
            {/* eslint-disable-next-line @next/next/no-img-element -- Satori hanya mengenal <img> */}
            <img src={qr} width={132} height={132} alt="" />
            <div style={{ display: "flex", flexDirection: "column" }}>
              <Label>HORMAT KAMI</Label>
              <span style={{ fontSize: 20, fontWeight: 700, marginTop: 8 }}>Customer Service</span>
              <span style={{ fontSize: 17, color: MUTED, marginTop: 2 }}>{company}</span>
              <span style={{ fontSize: 15, color: BLUE, marginTop: 10 }}>Tanda tangan digital</span>
              <span style={{ fontSize: 15, color: MUTED }}>Pindai untuk verifikasi</span>
            </div>
          </div>
          <div style={{ display: "flex", flexDirection: "column", flex: 1, padding: 16, border: `2px solid ${accent}`, borderRadius: 14, background: "white" }}>
            <Label>PELANGGAN</Label>
            <div style={{ display: "flex", flex: 1, alignItems: "center", justifyContent: "center", minHeight: 104, paddingTop: 10 }}>
              {paid ? (
                <div style={{ display: "flex", flexDirection: "column", alignItems: "center", padding: "8px 22px", border: `4px solid ${GREEN}`, borderRadius: 12, color: GREEN, transform: "rotate(-8deg)" }}>
                  <span style={{ fontSize: 34, fontWeight: 700, letterSpacing: 4 }}>LUNAS</span>
                  <span style={{ fontSize: 14, fontWeight: 700 }}>{dateLabel(inv.payDate).toUpperCase()}</span>
                </div>
              ) : (
                <div style={{ display: "flex", flexDirection: "column", alignItems: "center", padding: "8px 18px", border: `4px dashed ${RED}`, borderRadius: 12, color: RED, transform: "rotate(-8deg)" }}>
                  <span style={{ fontSize: 28, fontWeight: 700, letterSpacing: 3 }}>BELUM LUNAS</span>
                  <span style={{ fontSize: 14, fontWeight: 700 }}>{`JATUH TEMPO ${dateLabel(inv.dueDate).toUpperCase()}`}</span>
                </div>
              )}
            </div>
            <div style={{ display: "flex", borderTop: `1px solid ${MUTED}`, paddingTop: 6, fontSize: 17, justifyContent: "center" }}>
              <span style={oneLine}>{inv.custName}</span>
            </div>
          </div>
        </div>

        <div style={{ position: "absolute", top: 0, left: 0, width: "100%", height: "100%", display: "flex", alignItems: "center", justifyContent: "center" }}>
          <span style={{ fontSize: paid ? 210 : 112, fontWeight: 700, letterSpacing: paid ? 12 : 6, color: accent, opacity: 0.14, transform: "rotate(-30deg)", whiteSpace: "nowrap" }}>
            {paid ? "LUNAS" : "BELUM LUNAS"}
          </span>
        </div>

        <div style={{ display: "flex", justifyContent: "space-between", padding: "14px 48px", background: NAVY, color: "white", fontSize: 15 }}>
          <span>Dokumen ini sah dan ditandatangani secara digital oleh {company}.</span>
          <span style={{ color: ORANGE }}>Innovating Connections Everywhere</span>
        </div>
      </div>
    ),
    {
      width: 900,
      // Tabel cara bayar menambah ±56 px per baris; kanvas ikut tumbuh supaya tanda tangan & footer tidak terpotong.
      height: paid || !methods.length ? 1120 : Math.max(1120, 1010 + methods.length * 56),
      fonts: [
        { name: "Geist", data: regular, weight: 400, style: "normal" },
        { name: "Geist", data: bold, weight: 700, style: "normal" },
      ],
      headers: { "Cache-Control": "no-store" },
    },
  );
}
