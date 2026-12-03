# Telegram admin fase 1: struk terkirim + verifikasi nomor bot

Tanggal: 2026-12-03 · Branch `claude/telegram-admin-invoice`

## Keputusan pengguna
- Perbaikan oleh model: **aksi daftar putih + tombol Setujui** (bukan terminal bebas). Belum dikerjakan (fase berikut).
- Fase pertama: **invoice + verifikasi nomor**.

## Perubahan
- NOC `GET/POST /api/bot/receipts` (`billing:manage`): 10 struk Kasir terbaru dari `wa_receipts` + tautan verifikasi;
  POST `{code}` = kirim ulang teks + gambar (satu baris `wa_outbox`, `ref` = no. invoice).
  `listReceiptsAny`, `resendReceiptAny` di `bot-invoice.service.ts`.
- NOC `GET /api/bot/phones/candidates` (`cpe:manage`): pelanggan tanpa nomor bot + nomor HP RunsNet yang valid,
  bukan Terminate, belum dipakai akun lain (`botPhoneCandidatesAny`). Persetujuan memakai `POST /api/bot/phones` lama.
- Plugin `bot-pelanggan`: ⚙️ Pengaturan dapat tombol **🧾 Struk terkirim** dan **🔎 Verifikasi nomor**
  (Hubungkan / Lewati / Tambah nomor lain).

## Bukti uji
- `npm run typecheck` exit 0; `npx eslint` (4 berkas) exit 0; `npm run build` exit 0.
- `node --test` bot-invoice, wa-messages, bot-engine: 46/46 lulus.
- PostgreSQL lokal (migrasi penuh): kandidat = hanya pelanggan yang benar (terdaftar, Terminate, nomor dipakai,
  nomor rusak tersaring); kirim ulang → `wa_outbox` teks 800 karakter + PNG 204 KB, `ref` INV/2026/001; kode tak ada → null/404.
- Simulasi menu plugin dengan NOC tiruan: daftar struk, kirim ulang (sukses & 404), hubungkan → kandidat berikut, lewati → habis.
- Produksi: key plugin `NOC_API_KEY` = role developer (punya `billing:manage` & `cpe:manage`).

## Batasan
- Daftar "dilewati" hanya di memori Hermes (hilang saat restart).
- Kirim ulang struk tanpa alamat/telepon perusahaan (tidak disimpan di `wa_receipts`).
- Kandidat hanya dari nomor RunsNet; nomor Kasir hampir selalu kosong (2/81) jadi tidak dipakai.
