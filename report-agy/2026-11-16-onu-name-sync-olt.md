# Sinkron nama ONU di OLT dengan nama pelanggan (2026-11-16)

## Ringkas
- Nama ONU di OLT HSGQ disamakan dengan nama pelanggan aplikasi, format `KODE-NAMA`
  (KODE = 4 digit terakhir nomor PPPoE, mis. `17060001861@runsnet.id` + FATMAH -> `1861-FATMAH`).
- Penulisan lewat telnet, SATU sesi per OLT untuk semua ONU, lalu `save` (konfigurasi tersimpan
  ke startup, aman bila OLT mati).
- Otomatis penuh (keputusan pengguna): loop 5 menit yang sudah ada (`startOnuAutoMatch`) kini
  memetakan ONU lalu langsung menamai ONU yang beda / pelanggan baru.
- Manual: kartu "Sinkron Nama ONU di OLT" di bawah panel Kelola Pemetaan ONU (tab CPE) dengan
  daftar beda/dilewati, dasar pencocokan, tombol per ONU dan "Sinkronkan semua".

## Bukti CLI nyata (OLT-TGLJY-HSGQ-XE08, 103.167.70.136:2323)
Semua probe read-only kecuali uji yang disetujui pengguna; config akhir identik dengan awal
(82 baris `bind-onu`, diff kosong).
- `ONU-Name` (kolom yang dibaca poller dari `show onu-version all`) tersimpan sebagai
  `bind-onu <id> mac <mac> onu-type <t> name "<nama>"` di `interface epon <pon>`.
- Perintah lama `onu description <id> "..."` = "ONU description information" (kolom ONU-Desc lain).
  Driver lama menulis field yang salah: sinkron nama lama tidak pernah mengubah nama yang terlihat.
- `bind-onu ...` ulang pada ONU terikat: `Error, Bind ONU fail, reason: ONU ID has been bound.`
- Yang benar: `interface onu <pon>/<onu>` lalu `name "<nama>"`. Uji ONU offline 1/5 berubah di
  running-config lalu dikembalikan. ONU online 1/1 ditulis ulang nama yang sama: tidak ada log
  link down/deregister selama ~20 detik.
- Simpan: `save` di mode config -> ` Configuration saved successfully` (±1 dtk).
  (`copy running-config startup-config` setara.)
- OLT menerima nama 40 karakter; batas aplikasi tetap 32 karena pembacaan balik nama panjang oleh
  poller belum diuji.

## Perubahan
- Go `backend/internal/olt/hsgq_desc.go`: `nameCommands` (`interface onu P/N`, `name "..."`),
  `SetOnuNames` (satu sesi, galat per ONU, `save` sekali bila ada yang berubah, `ErrSaveFailed`
  bila OLT tidak mengonfirmasi), `NameMany`, `ErrInvalidOnuName`. Nomor/nama tidak sah tidak
  menyentuh OLT. Endpoint tunggal `/description` ikut memakai jalur ini (dan menyimpan).
- Go `backend/internal/httpapi/olt.go`: `POST /api/v1/olts/{oltId}/onu-names`
  (`cpe:manage`, maks 512 item, body 64 KB) -> `{results:[{pon,onu,name,ok,error}], saved}`.
- TS `src/lib/dashboard/onu-name-sync.ts` (murni): `sanitizeOnuName` (cermin Go),
  `targetOnuName`, `planOnuName` (sesuai/beda/lewati + dasar pencocokan dari `onu-matcher`).
- TS `src/services/onu-name-sync.service.ts`: `getOnuNamePlan` (dry-run), `syncOnuNames`
  (kirim hanya "beda", update `olt_onus.description`, audit `onu-name-synced` berisi from/to/ok,
  tanpa rahasia), `autoSyncAllOnuNames` (tidak mengulang target sama < 6 jam; memori proses).
- Route `GET/POST /api/olts/[id]/sync-names` (`cpe:manage`, Zod `onuNameSyncSchema`). Route lama
  (menulis tanpa kode, tanpa pratinjau) diganti.
- UI `onu-name-sync-card.tsx`; tombol lama "Namai Semua ke OLT" / "Namai di OLT" (menulis field
  salah, membuang kode) dihapus dari `onu-customer-mapping-panel.tsx`.

## Aturan keamanan
- Dilewati, tidak pernah ditulis: pelanggan yang namanya masih username PPPoE; ONU yang kode di
  namanya milik nomor PPPoE lain (bukti bertentangan, periksa pemetaan). Cocok ganda tidak
  terjadi: hanya ONU yang sudah terpetakan (`olt_onus.customer_id`, unik per pelanggan).
- Hanya dua perintah per ONU + `save`; nama disanitasi `[A-Za-z0-9 _.-]`, maks 32, satu baris,
  satu pasang kutip.

## Dry-run data nyata (65 ONU terpetakan)
30 sesuai, 33 beda, 2 dilewati (2/18, 4/11: nama pelanggan belum diisi). Contoh:
`1/20 1861-PPPoE Cust 17060001861 -> 1861-FATMAH`, `3/5 ONU03/05 -> 1934-DEDIIRAWAN`,
`2/7 1542-KANTOR DESA KARANG JAYA -> 1542-KANTOR DESA KARANG JAYA FRE` (terpotong 32).

## Bukti uji
- `go test ./internal/olt/ ./internal/httpapi/ ./internal/collector/` -> ok; `go vet ./...` bersih.
- `node --test tests/onu-name-sync.test.mjs` -> 5/5 lulus (sanitasi = kasus Go, format, lewati).
- `npm run typecheck` -> 0 galat; eslint berkas diubah -> 0 galat.
- `docker compose build app backend` -> `nocsystem-app Built`, `nocsystem-backend Built` (exit 0).

## Deploy (disetujui pengguna, 12:45 WIB)
- Runtime nyata = `npm run all` di host (Next dev :3001 + `go run ./cmd/server` :8080), bukan
  kontainer Docker (kontainer app/backend sudah mati 38 jam). `npm run all` lama dihentikan dan
  dijalankan ulang di tab Terminal panel.
- Tick otomatis pertama 12:45:48: audit `onu-name-synced` auto=true, saved=true, 33/33 ok.
- running-config OLT (read-only) memuat nama baru (mis. `1861-FATMAH`, `1934-DEDIIRAWAN`,
  `1717-MUHABI`); jumlah `bind-onu` tetap 82.
- Poller membaca ulang 65/65 ONU setelah sinkron: rencana 63 sesuai, 0 beda, 2 dilewati.
- Sejak sinkron: 0 event `customer_connection_events`, tidak ada alert offline/LOS (hanya 1 alert
  queue). Syslog OLT tidak masuk DB (0 event 2 jam), jadi log OLT tidak bisa dipakai sebagai bukti.
- 5 tes endpoint lama (`onu-mapping-endpoint` dll.) gagal karena `src/lib/auth.ts` sudah dihapus
  di commit `aa846bd`; tidak terkait perubahan ini.

## Belum
- Sinkron otomatis BELUM berjalan nyata ke OLT: backend Go dan app belum di-deploy ulang dari
  kode ini (hanya diuji dengan OLT palsu + uji CLI manual di atas).
- ONU yang mati/diganti tetapi masih terikat di OLT (mis. 2/8 `1717-PPPoE Cust 17060001717`
  offline, pelanggan 1717 sekarang di 2/17) belum ditangani: perlu fitur terpisah
  (`no bind-onu onu-id N`, destruktif, perlu persetujuan operator).
- Telnet OLT terbuka di IP publik; tabel login gagal OLT menunjukkan percobaan dari IP asing.

## Revisi UI (permintaan pengguna)
- Tab "Kelola Pemetaan ONU" dihapus dari halaman CPE: pemetaan ONU -> pelanggan
  (`autoMatchAllOnus`) dan penamaan di OLT sudah otomatis tiap 5 menit. Dihapus juga
  `onu-customer-mapping-panel.tsx`, `onu-mapping-logic.ts` (pemetaan tiruan localStorage) dan
  testnya, serta `autoMatchAllLive`. `?tab=mapping` lama jatuh ke tab "Daftar OLT".
- Kartu "Sinkron Nama ONU di OLT" (tombol per ONU + massal) pindah ke tab "Perangkat CPE/ONT".
- Konsekuensi: ONU ambigu/tidak cocok (mis. nama kembar `1396-MOHAMMAD TOHID`) tidak bisa lagi
  dipetakan/dilepas manual dari tab itu; API `POST /api/onus/{id}/map` tetap ada.
- Uji: `tsc --noEmit` 0 galat, eslint 0 galat, `node --test tests/olt-live.test.mjs
  tests/onu-name-sync.test.mjs` 12/12. Tampilan belum dicek di browser (perlu login).

## ONU baru / ONT diganti + billing (permintaan lanjutan)
- Bukti: sesi PPPoE router (`/rest/ppp/active`, caller-id satu blok MAC dengan ONU, selisih 1..3)
  dan billing RunsNet (`runsnet_customers`: status Active/Isolir/Terminate, connectivity, nama).
  Akurasi MAC diukur ulang pada ONU yang sudah terpetakan: CDTC 27/27, HWTC H113 20/20,
  HSGQ 130W 2/2, 0 salah. HSGQ 130W tetap tidak otomatis (riwayat salah), konfirmasi 1 klik.
- `src/lib/dashboard/onu-change.ts` `classifyOnuChange`: pelanggan_baru (pelanggan belum punya
  ONU), ont_diganti (ONU lama pelanggan offline), konflik (label milik PPPoE lain yang masih
  Active, atau pelanggan sudah punya ONU online), tanpa_bukti. Label milik pelanggan Terminate =
  modem bekas dipasang ulang, bukan konflik.
- `autoMatchOnus` memakai klasifikasi ini: ont_diganti memindahkan pemetaan (ONU lama dilepas,
  audit `releasedOnuId`), label modem bekas tidak dipakai sebagai nama pelanggan.
- Nama pelanggan yang masih username PPPoE diisi dari nama billing (audit
  `customer-name-from-billing`), tidak pernah menimpa nama asli.
- `GET/POST /api/olts/[id]/onu-changes` (`cpe:manage`): daftar + riwayat 7 hari; POST menghitung
  ulang bukti di server sebelum memetakan (audit `onu-change-applied`).
- UI: kartu "ONU Baru / Diganti" di tab Perangkat CPE/ONT, kolom Billing di kartu nama.
- Bukti nyata tick 13:02 WIB: 3/6 -> 1473 KADES (ONU lama 3/8 offline dilepas), 5/11 -> 1609
  (ONU lama 4/11 dilepas, nama billing "SD NEGERI 05 TERAS TERUNJAM"), 4/4 -> 1813 FEBRIANTO
  (label 1569 AGUS SUSILA Terminate). Nama OLT ditulis: `1473-KADES MEKAR JAYA FREE`,
  `1609-SD NEGERI 05 TERAS TERUNJAM`, saved=true.
- Tes: `tests/onu-change.test.mjs` 5/5, `tests/onu-name-sync.test.mjs` 6/6, typecheck/eslint 0.

## Satu halaman CPE/ONT untuk semua aksi (13:10 WIB)
- Branch pembersihan `claude/keen-easley-78af43` di-merge (f40a07b, atas izin pengguna): rute
  Go `onu-names` dan `unbind` dipertahankan keduanya; kartu "ONU basi" dipasang di tab
  Perangkat CPE/ONT (panel pemetaan tetap dihapus). Migrasi 0048 (`offline_since`) terpasang.
- Tab Perangkat CPE/ONT sekarang berisi: inventaris CPE, "ONU Baru / Diganti" (Cocokkan sekarang,
  Petakan/Pindahkan, riwayat 7 hari, status billing), "Sinkron Nama ONU di OLT" (per ONU +
  semua, kolom billing), "ONU basi" (hapus binding per ONU dengan konfirmasi).
- Bukti: tick 13:09 menulis `4/4 1569-OJAN -> 1813-FEBRIANTO` saved=true; endpoint Go baru
  menjawab 401 tanpa tiket; typecheck 0, go test olt/httpapi ok, node test 24/24.
- Tampilan belum dicek di browser (halaman perlu login).
