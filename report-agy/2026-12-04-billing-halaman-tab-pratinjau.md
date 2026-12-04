# Billing: tiap bagian operasional jadi halaman, tab di header, pratinjau invoice terisi

Tanggal: 2026-12-04

## Permintaan

"Di tab ini buat ada halamannya baru, letaknya jangan di bawah situ, buat tab nav-nya di head halaman. Kenapa itu tidak terisi? Kode QR-nya juga?" Ini tentang kartu "Operasional Billing" di bawah `/app/billing`, khususnya tab "Pratinjau & Bukti QR".

## Akar masalah: pratinjau kosong

Data diperiksa read-only di produksi:

| Data | Isi |
| --- | --- |
| `runsnet_invoices` | 1117 paid + 51 unpaid, periode terbaru 2026-12-09 |
| `bot_invoice_notices` (log/antrian invoice WA) | **0 baris** (`NOC_BOT_INVOICE` tidak diset di container app) |
| `wa_receipts` (struk Kasir, memakai `invoiceImage` + QR yang sama) | 4, terakhir 2026-12-04 02:09 UTC |
| `BETTER_AUTH_SECRET` (kunci tanda tangan QR) dan `INVOICE_PUBLIC_URL` | ada |

- Kolom kode invoice di pratinjau hanya terisi lewat tombol "Lihat" di tab Antrian Kirim/Log Pengiriman. Kedua tab itu kosong karena belum ada invoice WA yang terkirim, sehingga tidak ada tombol "Lihat" dan kolomnya tidak pernah terisi.
- Tanpa kode, tidak ada `<img>`, jadi gambar dan QR juga tidak tampil. Gambar dan QR sendiri tidak rusak: struk Kasir hari ini dibuat dan dikirim oleh fungsi yang sama.

## Perubahan

- `src/lib/dashboard/billing-sections.ts` (baru) berisi daftar halaman: slug, label, ikon, dan `manage` (butuh `billing:manage`).
- `src/app/(protected)/app/billing/layout.tsx` (baru) menampilkan header area Billing: judul "Billing" dan nav tab (`<nav aria-label="Halaman Billing">`, link + `aria-current="page"`). Tab yang butuh izin disembunyikan. Di layar sempit, bar tab digulir ke samping dan tab aktif dibawa ke layar.
- `src/app/(protected)/app/billing/page.tsx` sekarang hanya berisi Tagihan RunsNet. Kartu operasional di bawahnya dihapus.
- `src/app/(protected)/app/billing/[section]/page.tsx` (baru) melayani `/app/billing/metode-pembayaran`, `antrian-kirim`, `log-pengiriman`, `pratinjau`, `riwayat-sinkron`, dan `pengaturan-runsnet`. Slug tak dikenal menghasilkan 404. Halaman `manage` memakai `requirePermission({ billing: ["manage"] })`, yang lain `requireSession()`.
- `src/components/dashboard/billing-ops-board.tsx`:
  - `BillingOpsBoard` (kartu bertab) diganti `BillingNav` dan `BillingOpsSection`. Isi tiap panel tetap sama.
  - Tombol "Lihat" di Antrian/Log kini membuka `/app/billing/pratinjau?invoice=<kode>`.
  - Pratinjau memuat 50 invoice RunsNet terbaru (`GET /api/billing/runsnet?tab=invoices`, data sinkron nyata) sebagai daftar berisi nama, kode, periode, status Lunas/Sebagian/Belum lunas, dan nominal. Tanpa `?invoice=`, invoice terbaru langsung ditampilkan. Kolom input dipakai untuk mencari di daftar atau mengetik kode di luar 50 terbaru.
  - Gambar memakai endpoint yang sama, `/api/bot/invoices/<kode>/image` (merah = invoice, hijau = bukti lunas, QR tanda tangan CS).

Tidak ada data tiruan. Bila RunsNet belum pernah tersinkron, daftar menulis "Belum ada invoice RunsNet. Jalankan sinkron RunsNet dulu."

## Bukti uji

- `npm run typecheck`: lulus (0 error).
- `npx eslint` pada 5 file yang berubah: 0 error.
- `node --test tests/page-tips.test.mjs tests/data-sources-page-map.test.mjs tests/startup-validator.test.mjs`: 21/21 lulus.
- `npm run build`: `BUILD_EXIT=0`, route `ƒ /app/billing` dan `ƒ /app/billing/[section]`.
- Uji manual di build produksi lokal (`next start`, PostgreSQL sekali pakai, 3 invoice uji paid/unpaid/partial, token JWT uji):
  - `/api/bot/invoices/INVUJI000001/image` membalas `200 image/png` 900×1120.
  - Pada 1440px, daftar ada di kiri dan invoice merah + QR di kanan. Klik invoice lunas menampilkan bukti lunas hijau + QR.
  - Pada 375px, tab digulir dan tab aktif terlihat. Daftar dan gambar tersusun ke bawah. `?invoice=INVUJI000003` menampilkan invoice itu.
  - Konsol: 0 error.
  - Akun peran `user`: `antrian-kirim`, `log-pengiriman`, `pratinjau`, dan `pengaturan-runsnet` membalas halaman 404. `metode-pembayaran` dan `riwayat-sinkron` terbuka, tab manage tidak tampil.
- E2E: tidak ada spec yang menyentuh kartu Operasional Billing. Spec `billing-*` lama mencari "Status Billing"/`billing-sync` dan sudah gagal di HEAD bersih (lihat AGENTS.md); tidak dijalankan ulang.

## Batasan

- Log Pengiriman/Antrian Kirim tetap kosong di produksi selama `NOC_BOT_INVOICE` tidak diaktifkan. Itu keputusan operasional, bukan bug halaman.
- Daftar pratinjau hanya 50 invoice terbaru. Kode yang lebih lama tetap bisa diketik lalu ditekan "Tampilkan".
- Endpoint gambar tetap memakai izin `cpe:manage` (dipakai juga oleh plugin Hermes). Semua peran yang punya `billing:manage` saat ini juga punya `cpe:manage`.
