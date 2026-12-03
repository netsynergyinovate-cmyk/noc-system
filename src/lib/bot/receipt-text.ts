// Teks WhatsApp bukti bayar, format sama dengan template Aplikasi Kasir (whatsappTemplates.js): Kasir hanya memicu,
// NOC yang menyusun & mengirim. Waktu selalu WIB (template Kasir memakai zona server = UTC di Vercel).

export interface ReceiptText {
  kind: "cashier" | "transfer"; // bayar di kasir | bukti transfer WA diverifikasi otomatis
  code: string;
  custName: string;
  custId?: string;
  packageName?: string | null;
  amount: number;
  paidAt: string; // ISO
  method?: string;
  cashier?: string;
  company?: { name?: string; address?: string; phone?: string };
}

const rupiahKasir = (n: number) => `Rp ${Math.floor(n).toLocaleString("id-ID")}`;
/** "03 Desember 2026 pukul 18.42 WIB" */
export const wibDateTime = (iso: string | Date) => {
  const d = new Date(iso);
  const date = d.toLocaleDateString("id-ID", { day: "2-digit", month: "long", year: "numeric", timeZone: "Asia/Jakarta" });
  const time = d.toLocaleTimeString("id-ID", { hour: "2-digit", minute: "2-digit", timeZone: "Asia/Jakarta" });
  return `${date} pukul ${time} WIB`;
};

export function receiptCaption(t: ReceiptText, brand = ""): string {
  const compName = t.company?.name || brand || "PT Net Synergy Inovate";
  const pkg = t.packageName || "Internet";
  if (t.kind === "transfer")
    return `✅ *PEMBAYARAN OTOMATIS DIVERIFIKASI*
*${compName.toUpperCase()}*
-----------------------------------

Halo Bapak/Ibu *${t.custName}*,
Terima kasih atas pembayaran Anda! 🙏

Bukti transfer pembayaran internet Anda telah kami terima dan *otomatis diverifikasi LUNAS* oleh sistem kami:

📋 *RINCIAN PEMBAYARAN:*
• *No. Invoice:* \`${t.code}\`
• *Waktu Verifikasi:* ${wibDateTime(t.paidAt)}
• *Paket Layanan:* *${pkg}*
• *Total Tagihan:* *${rupiahKasir(t.amount)}*
• *Metode:* Transfer WhatsApp (Verifikasi Otomatis)
• *Status Transaksi:* ✅ *LUNAS*
• *Status Layanan:* 🟢 *AKTIF NORMAL*

-----------------------------------
Layanan internet Anda tetap aktif dan tidak akan mengalami isolir. Terima kasih telah mempercayai layanan *${compName}*! 🙏`;

  const address = t.company?.address;
  const phone = t.company?.phone;
  return `🧾 *BUKTI PEMBAYARAN RESMI*
*${compName.toUpperCase()}*
${address ? `_${address}_\n` : ""}-----------------------------------

Yth. Bapak/Ibu *${t.custName}*,
Terima kasih! Pembayaran tagihan internet Anda telah berhasil kami terima dan dinyatakan *LUNAS*.

📋 *RINCIAN PEMBAYARAN:*
• *No. Invoice:* \`${t.code}\`
• *Waktu Bayar:* ${wibDateTime(t.paidAt)}
• *ID Pelanggan / PPPoE:* \`${t.custId || "-"}\`
• *Paket Layanan:* *${pkg}*
• *Total Dibayar:* *${rupiahKasir(t.amount)}*
• *Metode Bayar:* ${t.method || "Cash / Tunai"}
• *Status Transaksi:* ✅ *LUNAS (TERVERIFIKASI)*
• *Kasir / Penerima:* ${t.cashier || "Admin Kasir"}

-----------------------------------
💡 *Status Layanan:*
Koneksi internet Anda *AKTIF*. Jika sempat mengalami kendala sebelumnya, mohon restart router/modem Anda selama 1 menit.

Simpan pesan WhatsApp ini sebagai bukti pembayaran resmi yang sah.
${phone ? `\n📞 *Layanan Bantuan & CS:* ${phone}` : ""}
Salam hangat,
*${compName}*`;
}
