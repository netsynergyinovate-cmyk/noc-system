import test from "node:test";
import assert from "node:assert/strict";
import { register } from "tsx/esm/api";

register();
const { waSendSchema, waInboxCreateSchema, WA_MEDIA_MAX_BYTES } = await import("../src/validators/wa-messages.ts");
const { receiptCaption } = await import("../src/lib/bot/receipt-text.ts");

const png = Buffer.from("89504e470d0a1a0a", "hex").toString("base64");

test("kirim WA dari Kasir: nomor dinormalkan, teks atau media wajib", () => {
  assert.equal(waSendSchema.parse({ to: "0812-3456-7890", text: "Struk #12" }).to, "6281234567890");
  assert.equal(waSendSchema.parse({ to: "+62 812 3456 7890", media: { base64: png, mime: "image/png" } }).to, "6281234567890");
  assert.throws(() => waSendSchema.parse({ to: "12345", text: "x" }), /Nomor HP tidak valid/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890" }), /Isi text, media, invoice, atau receipt/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890", text: "x", extra: 1 }));
});

test("media Kasir: hanya base64 murni, jenis yang diizinkan, maksimal 5 MB", () => {
  const ok = { to: "081234567890", media: { base64: png, mime: "application/pdf", fileName: "nota.pdf" } };
  assert.equal(waSendSchema.parse(ok).media.fileName, "nota.pdf");
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: `data:image/png;base64,${png}`, mime: "image/png" } }), /base64/);
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: png, mime: "text/html" } }));
  const big = "A".repeat(Math.ceil(((WA_MEDIA_MAX_BYTES + 1) * 4) / 3));
  assert.throws(() => waSendSchema.parse({ ...ok, media: { base64: big, mime: "image/png" } }), /5 MB/);
});

test("salinan pesan masuk dari Hermes: nomor digit saja", () => {
  assert.equal(waInboxCreateSchema.parse({ phone: "6281234567890", text: "" }).text, "");
  assert.throws(() => waInboxCreateSchema.parse({ phone: "+62812", text: "x" }));
});

test("gambar invoice NOC: kode atau ID pelanggan (@domain dibuang), tidak bersama media", () => {
  const r = waSendSchema.parse({ to: "081234567890", text: "Lunas", invoice: { custId: "17060001943@runsnet.id", expect: "paid" } });
  assert.deepEqual(r.invoice, { custId: "17060001943", expect: "paid" });
  assert.equal(waSendSchema.parse({ to: "081234567890", invoice: { code: "INVRT202612002209" } }).invoice.code, "INVRT202612002209");
  assert.throws(() => waSendSchema.parse({ to: "081234567890", invoice: {} }), /invoice.code atau invoice.custId/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890", invoice: { code: "a b" } }));
  assert.throws(() => waSendSchema.parse({ to: "081234567890", invoice: { custId: "../x" } }), /ID pelanggan tidak valid/);
  assert.throws(
    () => waSendSchema.parse({ to: "081234567890", media: { base64: png, mime: "image/png" }, invoice: { code: "INV12345" } }),
    /Pilih salah satu/,
  );
});

test("struk Kasir: data wajib & waktu bayar valid, tidak bersama invoice", () => {
  const receipt = { code: "INV/2026/001", custName: "Budi", amount: 250000, paidAt: "2026-12-03T04:42:00.000Z", method: "Cash" };
  assert.equal(waSendSchema.parse({ to: "081234567890", text: "Lunas", receipt }).receipt.code, "INV/2026/001");
  assert.throws(() => waSendSchema.parse({ to: "081234567890", receipt: { ...receipt, paidAt: "kemarin" } }), /Waktu bayar tidak valid/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890", receipt: { ...receipt, code: "a b" } }), /No. invoice tidak valid/);
  assert.throws(() => waSendSchema.parse({ to: "081234567890", receipt: { ...receipt, amount: -1 } }));
  assert.throws(() => waSendSchema.parse({ to: "081234567890", receipt, invoice: { code: "INV12345" } }), /Pilih salah satu/);
});

test("teks bukti bayar disusun NOC: format Kasir, jam WIB, tanpa text dari Kasir", () => {
  const r = waSendSchema.parse({
    to: "081234567890",
    receipt: { code: "INV-1", custName: "Jefri", custId: "17060001852", amount: 250000, paidAt: "2026-12-03T11:42:00.000Z", method: "Cash", cashier: "CS NET.SI", company: { name: "PT Net Synergy Inovate", phone: "0811" } },
  }).receipt;
  assert.equal(r.kind, "cashier");
  const t = receiptCaption({ ...r, packageName: "NET.SI HOME NETWORK 15 Mbps" });
  assert.match(t, /^🧾 \*BUKTI PEMBAYARAN RESMI\*\n\*PT NET SYNERGY INOVATE\*/);
  assert.match(t, /03 Desember 2026 pukul 18\.42 WIB/, "11:42 UTC = 18.42 WIB");
  assert.match(t, /ID Pelanggan \/ PPPoE:\* `17060001852`/);
  assert.match(t, /Paket Layanan:\* \*NET\.SI HOME NETWORK 15 Mbps\*/);
  assert.match(t, /Total Dibayar:\* \*Rp 250\.000\*/);
  assert.match(t, /Kasir \/ Penerima:\* CS NET\.SI/);
  assert.match(t, /Layanan Bantuan & CS:\* 0811/);
  assert.ok([...t].length <= 1024, "muat sebagai caption");
  assert.match(receiptCaption({ ...r, kind: "transfer" }), /PEMBAYARAN OTOMATIS DIVERIFIKASI[\s\S]*Total Tagihan:\* \*Rp 250\.000\*/);
});
