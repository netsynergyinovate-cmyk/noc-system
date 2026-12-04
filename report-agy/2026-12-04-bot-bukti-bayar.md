# Bot pelanggan: bukti transfer → bukti lunas otomatis (2026-12-04)

Permintaan pemilik: pelanggan kirim foto bukti bayar; nomor terdaftar → langsung diverifikasi & dikirim bukti lunas;
nomor belum terdaftar → tanya nama pendaftaran WiFi, cari di database. Keputusan: **otomatis penuh** (tanpa
persetujuan petugas) dan nomor baru **diusulkan ke admin** (daftar Verifikasi nomor), bukti tetap diproses.

## Alur
1. Plugin Hermes (`bot-pelanggan/__init__.py`, `_handle_image`): gambar pertama ≤ 5 MB dari pelanggan dibaca Gemini
   (`_read_receipt`, JSON, temperature 0). Bukan struk → alur pesan biasa. Model gagal → petugas diberi tahu, pesan
   tetap diproses biasa.
2. `POST /api/bot/payment-proof` (`cpe:manage`, Zod ketat) → `handlePaymentProofAny` (`src/services/bot-payment.service.ts`).
3. Cek murni `checkProof` (`src/lib/bot/payment-proof.ts`): struk berhasil; penerima = rekening **bank** di Metode bayar
   (nama boleh terpotong ≥ 8 huruf + 4 digit akhir bila terbaca); nominal = jumlah tagihan tertua (1..n bulan);
   transfer ≤ 7 hari & tidak di masa depan; no. transaksi terbaca dan belum dipakai.
4. Lolos → klaim `verified`, `receiptMessageForWa` (kind `transfer`, kode = invoice pertama) + `queueWaMessage`
   (teks + PNG) → Hermes mengirim dari `wa_outbox`. Petugas diberi tahu untuk mencatat di RunsNet.
   Gagal → klaim `review` + alasan ke petugas; pelanggan dibalas sopan.
5. Nomor belum terdaftar → klaim `waiting_name`, sesi `proof_name`; jawaban nama/ID dicocokkan (kata ≥ 3 huruf, tanpa
   "atas nama pak..."), nama kembar disaring dengan nominal; 3x gagal → petugas. Cocok → diproses seperti nomor
   terdaftar, nomornya muncul di `GET /api/bot/phones/candidates` (status "Bukti bayar").
6. Invoice yang sudah dilunasi bukti transfer tidak dikirimi pengingat / bukti lunas RunsNet lagi
   (`pendingInvoiceNoticesAny`).
7. Intent "sudah bayar" sekarang mengajak kirim foto bukti (juga untuk tamu).

Tabel baru `bot_payment_claims` (migrasi `0057_bot_payment_claims.sql`): `image_hash` dan `bank_ref` unik.

## Bukti uji
- `node --test tests/bot-engine.test.mjs tests/bot-payment-proof.test.mjs tests/bot-ont.test.mjs` → 43/43 lulus.
- `python integrations/hermes/tests/test_bot_admin.py` → `admin ok`, `bukti transfer ok` (parse Gemini, kirim ke NOC,
  gambar bukan struk, model gagal).
- `npm run typecheck` 0 error; eslint file berubah 0 error; `npm run build` sukses (`/api/bot/payment-proof`).
- Ujung-ke-ujung dengan `next start` + PostgreSQL lokal (migrasi 0057 diterapkan):
  terdaftar → `verified` INV-a-0, `wa_outbox` berisi caption + PNG 206 KB, `wa_receipts` kind transfer;
  gambar sama → "sudah kami terima sebelumnya"; no. transaksi sama gambar beda → `review` "sudah pernah dipakai";
  nomor baru → ditanya nama; nama kembar → ditanya ulang; ID pelanggan / "atas nama pak suyono" → `verified`
  + muncul di kandidat Verifikasi nomor.

## Batasan
- Bank tidak dicek langsung (tidak ada mutasi rekening): struk palsu yang meniru nama/rekening/nominal persis dan
  no. transaksi baru akan lolos. Ini konsekuensi pilihan "otomatis penuh".
- RunsNet tetap harus dicatat kasir: isolir hanya terbuka setelah RunsNet mencatat bayar.
- Produksi belum punya rekening di Metode bayar (0 baris) → semua bukti jatuh ke petugas sampai rekening BRI ditambahkan.
- Pembacaan Gemini belum diuji pada foto contoh asli (gambar dari chat tidak tersimpan di disk).
- Bila Aplikasi Kasir juga memverifikasi bukti transfer dari `wa_inbox`, pelanggan bisa menerima dua bukti lunas.

## Deploy (2026-12-04)
- PR #41 di-merge (d21a9ac); autodeploy Coolify jalan, `bot_payment_claims` ada di produksi.
- Plugin + `soul.md` disalin ke Hermes (cadangan `*.bak-20261204`), `__pycache__` dihapus, Hermes restart, bridge WA
  tersambung. `POST /api/bot/payment-proof`: tanpa key 401, dengan key + isi salah 422.
- Uji kunci Gemini dengan gambar kosong 1x1: `gemini-2.5-flash` = **404** (dicabut untuk kunci baru),
  `gemini-flash-latest`/`gemini-3.5-flash` = 503 (sibuk), `gemini-flash-lite-latest` = ok `{"isReceipt": false}`.
  Produksi: `NOC_BOT_VISION_MODEL=gemini-flash-lite-latest` di `/opt/data/.env` (cadangan `.env.bak-20261204-vision`).
- Lanjutan: bawaan kode jadi `gemini-flash-lite-latest` + coba ulang sekali bila 503/429 (PR terpisah).
