# Akun non-pelanggan ikut terimpor ke tabel customers (2026-12-01)

## Temuan (audit DB server, hanya SELECT)
- 74 baris `customers`: 72 pelanggan real (ID RunsNet), 1 pelanggan real yang namanya belum terisi
  (`17060001943@runsnet.id`), 1 akun uji `test` / `test` (router CORE CIARA, offline, 1 alert).
- Akar masalah: `backend/internal/collector/importer.go` mengimpor SEMUA `/ppp/secret` aktif dan
  sesi `/ppp/active`; satu-satunya penyaring `validUser` hanya menolak string kosong/kontrol.
  `ON CONFLICT DO NOTHING` membuat baris salah tidak pernah dikoreksi.

## Perubahan
- `importer.go`: `isNonCustomer` menolak username yang bagian lokalnya (sebelum `@`) memuat kata utuh
  `test, tes, testing, demo, dummy, trial, admin, vpn`. Dipakai untuk akun lokal dan sesi aktif (RADIUS).
- `fleet_test.go`: `TestImporterSkipsTestAndInternalAccounts` (`testi` dan `17060001943@runsnet.id` lolos).

## Uji
- `go test ./internal/collector/ -count=1`: lulus.

## Belum dikerjakan
- Baris `test` di DB server belum dihapus (tindakan operator; relasi: alerts `set null`, lainnya cascade).
- Nama `17060001943@runsnet.id` belum terisi dari billing RunsNet.
- Daftar kata hanya mencocokkan kata utuh; akun uji dengan nama lain tidak tertangkap.

## Lanjutan: nama pelanggan baru tidak terisi
- Penyebab: `17060001943@runsnet.id` belum ada di `runsnet_customers` (77 baris, ID terbesar ...935).
  Scrape RunsNet hanya jalan manual; tidak ada jadwal.
- `startBillingNameSync` (runsnet-billing.service.ts, dipasang di `instrumentation.ts`): tiap 30 menit
  menjalankan `syncCustomerNamesFromBilling({ pullFresh: true })`, tunda awal 60 dtk, hanya
  `DASHBOARD_DATA=live`, guard `busy`, timer di `globalThis`. Dilewati di mode DB hanya-baca.
- Uji: `tsc --noEmit` 0 error. Belum ada tes otomatis (timer + scrape jaringan); diuji di runtime setelah deploy.
- Catatan: kredensial RunsNet punya nilai bawaan di kode (`RUNSNET_USERNAME/PASSWORD`); sebaiknya
  diisi lewat env dan nilai bawaan dihapus.
