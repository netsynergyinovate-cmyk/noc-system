# Telegram admin premium: fase 2–6 (server & WA, pengaturan, laporan, diagnosa model, peran)

Tanggal: 2026-12-03 · Branch `claude/telegram-admin-invoice` (PR #35, belum di-merge atas permintaan pengguna:
semua fitur disatukan dulu).

## Keputusan pengguna
- Perbaikan oleh model = aksi daftar putih + tombol Setujui (bukan terminal bebas).
- Semua fase dibangun dulu di satu branch, merge setelah pengguna memverifikasi.
- Aturan "satu nomor satu rumah" untuk verifikasi nomor dipertahankan.

## Perubahan
NOC (Next.js):
- Tabel `bot_settings` (migrasi `0056_bot_settings.sql`): brand invoice & jam kirim, menggantikan env `BOT_BRAND` /
  jam 08–20 bila diisi. `botBrand()` dipakai teks bot, invoice, struk, halaman verifikasi.
- `src/services/bot-admin.service.ts` + route `/api/bot/{settings,report,search,audit,outbox/stats,outbox/retry}`;
  `/api/bot/receipts` mendukung `offset`.
- Pencarian memakai `effectiveBillingStatusSql` (isolir dari router), `%`/`_` di-escape; CSV menolak formula spreadsheet.

Hermes (plugin `bot-pelanggan`):
- `admin.py`: Server & WA, Diagnosa (model memilih dari `ACTIONS` saja), Pengaturan bot (saklar `.env` berlaku
  seketika, brand, jam kirim, metode bayar, ambang), Laporan (+CSV), Cari, Kelola admin (peran teknisi/kasir), `/id`.
- Loop latar di proses gateway: diagnosa otomatis (5 menit, dedupe 3 jam) & laporan pagi 07.00 WIB (Senin rekap + CSV).
- Saklar `NOC_BOT_INVOICE`/`NOC_KASIR` kini dibaca tiap siklus (loop selalu jalan, kirim hanya bila "on").
  `NOC_BOT_INVOICE` tetap MATI sampai pemilik menyalakan dari Telegram (ada konfirmasi + peringatan pelanggan sungguhan).
- `host/noc-admin.py`: agen host forced-command SSH; daftar putih `status|logs|restart app/backend/genieacs|deploy|prune`.

## Bukti uji
- `npm run typecheck` exit 0; `npx eslint` berkas yang diubah exit 0; `npm run build` exit 0 (16 route `/api/bot/*`).
- `node --test` bot-admin, bot-invoice, wa-messages, bot-engine: 49/49 lulus.
- PostgreSQL lokal (migrasi penuh + data contoh): pengaturan & fallback env, statistik/antre ulang WA (hanya 7 hari),
  rentang laporan WIB (kemarin = 01-12 17:00Z s.d. 02-12 17:00Z), angka laporan, CSV (quote formula & koma), pencarian
  (status isolir efektif, escape `%`/`_`), audit, offset struk: semua asersi lulus.
- `integrations/hermes/tests/test_bot_admin.py`: peran, konfirmasi sekali pakai & kedaluwarsa, teknisi tak bisa deploy,
  kasir tak bisa server/operator, diagnosa hanya aksi daftar putih & Setujui sekali, saklar/brand/metode bayar/ambang/
  admin, cari, laporan + CSV, diagnosa otomatis (dedupe), laporan pagi (sekali sehari, Senin CSV), saklar loop: lulus,
  juga di Python 3.13.5 milik container Hermes produksi (salinan di /tmp, dihapus setelahnya).
- Agen host: validasi menolak `restart postgres`, `logs app; rm -rf /`, `$(id)`, dll; sensor token/password/URL DB;
  `status` & `logs` dijalankan di host produksi (tanpa dipasang) → JSON benar. Port SSH host terjangkau dari Hermes.

## Belum dilakukan (menunggu persetujuan pengguna)
- Merge & deploy; salin plugin ke Hermes; pasang agen host (kunci SSH baru + baris `authorized_keys`), `NOC_HOST_SSH`.

## Batasan
- Log yang dikirim ke model (diagnosa) melewati penyedia model eksternal; rahasia disensor, tapi nama/nomor pelanggan
  di log bisa ikut.
- Daftar "dilewati" verifikasi & usulan diagnosa hanya di memori Hermes.
- Ambang alert berlaku setelah backend restart (tombol tersedia).
