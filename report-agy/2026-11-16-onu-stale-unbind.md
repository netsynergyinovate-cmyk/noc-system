# Hapus binding ONU basi di OLT HSGQ-XE08 (2026-11-16)

## Ringkas
- Kartu baru "ONU Basi di OLT" di tab CPE (bawah panel Kelola Pemetaan ONU, mode live saja):
  daftar kandidat beserta alasan, tombol "Hapus dari OLT" per ONU dengan dialog konfirmasi.
- Tidak ada penghapusan otomatis. Satu klik = satu ONU.

## Aturan kandidat (`src/lib/dashboard/onu-stale.ts`, murni)
Hanya ONU yang TIDAK online dan punya MAC.
- **Diganti**: kode di nama ONU (`onuNameCode`, ekor 4 digit PPPoE) sama dengan ONU lain yang
  online di OLT yang sama. `confirmed` bila ONU online itu terpetakan ke pelanggan berekor kode itu.
- **Tidak aktif**: `olt_onus.offline_since` >= N hari (bawaan 30, bisa diubah di kartu, 1–365).

Dry-run data nyata (82 ONU, 11 offline):
- `2/8 1717-PPPoE Cust 17060001717` -> diganti oleh `2/17 1717-MUHABI` [17060001717@runsnet.id], confirmed.
- `3/10 1396-MOHAMMAD TOHID` -> kode sama dengan `1/1 1396-MOHAMMAD TOHID` (online), belum confirmed.
- Aturan "tidak aktif" belum menghasilkan apa pun: lihat Keterbatasan.

## Sejak kapan offline
`olt_onus` sebelumnya tidak menyimpannya (`captured_at` diperbarui tiap poll, juga saat offline).
- Kolom baru `offline_since` (migrasi `0048_onu_offline_since.sql`). Poller Go (`pgwriter.go`
  upsert): online -> NULL; offline/los -> dipertahankan sejak awal putus; slot dipakai MAC lain ->
  dihitung ulang. Diuji pada Postgres nyata dalam transaksi ROLLBACK (offline lama dipertahankan,
  online NULL, MAC berganti = reset).
- Backfill: ONU yang sudah offline saat migrasi diisi `now()` (batas bawah; lama putus sebelumnya
  tidak diketahui). Kartu UI menyatakan ini.

## Penghapusan di OLT (Go `backend/internal/olt/hsgq_unbind.go`)
Satu sesi telnet:
1. `show onu-info all` -> slot P/N harus ada, MAC = `olt_onus.serial_number`, status bukan Online.
   Gagal: `ErrOnuNotBound` / `ErrUnbindMismatch` / `ErrUnbindOnline`, tidak ada perintah tulis.
   Tabel tak terbaca = galat (tidak dianggap "sudah kosong").
2. `interface epon P`, `no bind-onu onu-id N` (tidak pernah `all`), `end`, `configure`.
3. `show onu-info all` lagi -> binding MAC itu harus hilang, else `ErrUnbindRejected` (tanpa save).
4. `save` -> wajib " Configuration saved successfully", else `ErrUnbindNotSaved`.
MAC divalidasi format, PON 1–8/ONU 1–64 dicek sebelum sesi dibuka.

Verifikasi MAC memakai `show onu-info all` (parser yang sudah dipakai poller), bukan running-config.

## API
- Go `POST /api/v1/olts/{oltId}/onus/{pon}/{onu}/unbind` body `{mac}`, tiket `cpe:manage`.
  200 ok; 409 `not_bound`/`mac_mismatch`/`onu_online`; 502 `unbind_rejected`/`not_saved`/`unbind_failed`.
- Next `GET /api/onus/stale?days=N` (pratinjau, baca DB saja) dan `POST /api/onus/{id}/unbind`
  body `{offlineDays}`; keduanya `withApiPermission({cpe:["manage"]})`.
  Service menghitung ulang kandidat di server (klien tidak dipercaya); sukses / `not_bound` /
  `not_saved` -> baris `olt_onus` dihapus (poller membuatnya lagi bila binding kembali).
- Audit `cpe-changed`, target `olt:<id> onu:P/N unbind`, detail mac/nama/pppoe/alasan/hasil, tanpa
  rahasia; ditulis untuk berhasil maupun gagal.

## Bukti uji
- `go test ./internal/olt/ ./internal/httpapi/` -> ok (6 tes driver: urutan perintah, tolak
  MAC lain/online/slot kosong tanpa perintah tulis, input tak sah tanpa sesi, tabel rusak, ditolak/
  masih terikat/tidak tersimpan; 1 tes lewat telnet OLT palsu; 2 tes endpoint izin + peta galat).
- `node --test tests/onu-stale.test.mjs` -> 6/6.
- `npm run typecheck` -> 0 galat. `eslint` berkas diubah -> 0 galat (peringatan
  `set-state-in-effect` di kartu, pola yang sama dipakai panel lain).
- `go build ./...` + `go vet` -> bersih.
- `npm run build` di worktree gagal karena Turbopack menolak `node_modules` junction (bukan kode);
  diganti `docker build --target builder -t noc-worktree-check:onu-stale .` -> exit 0 (Next build
  di dalam image sukses). Tag terpisah: image produksi tidak tersentuh.

## Uji nyata OLT produksi (2/8, atas persetujuan pengguna 2026-11-16)
Lewat driver `UnbindOnu` yang sama (program uji sementara, tidak di-commit), bukan lewat app/backend
yang ter-deploy.
- Sebelum (baca-saja): `2/8 c0:51:5c:18:47:93 Initial TRUE FALSE - 1717-PPPoE C`; running-config
  `interface epon 2` -> `bind-onu 8 mac c0:51:5c:18:47:93 onu-type 1ge3fe name "1717-PPPoE Cust 17060001717"`
  (cadangan untuk pemulihan); 82 baris `bind-onu`; `Total: 82 Online:71 Offline:11`.
- `UnbindOnu 2/8 -> err=<nil> (1.1s)`: tidak ada prompt y/n, `no bind-onu onu-id 8` diterima,
  verifikasi ulang lolos, `save` -> "Configuration saved successfully".
- Sesudah: 2/8 tidak ada lagi; 81 baris `bind-onu`; `Total: 81 Online:71 Offline:10`; 2/17
  (`1717-MUHABI`, pelanggan 17060001717) tetap Online.
- DB: baris `olt_onus` 2/8 dihapus, audit `cpe-changed` `olt:89aca589… onu:2/8 unbind` ditulis manual
  (user_id kosong, detail.via = uji nyata).
- Status 2/8 di OLT sebelumnya "Initial" (bukan "Offline"); driver memperlakukannya tidak online.

## Belum
- Migrasi 0048 belum diterapkan; app dan backend belum di-build ulang / di-deploy, jadi kartu UI dan
  endpoint belum dipakai nyata.
- 3/10 `1396-MOHAMMAD TOHID` belum dihapus (belum terkonfirmasi; perlu keputusan operator).

## Keterbatasan
- Bukti billing `runsnet_customers` (status Terminate) belum dipakai sebagai alasan; modem yang
  dipakai ulang pelanggan lain (mis. 4/4) tetap online sehingga bukan binding basi, dan
  pemindahan pemetaannya ditangani sesi sinkron nama (`onu-change.ts`).
- "Tidak aktif" baru bermakna N hari setelah migrasi dijalankan dan backend baru berjalan.
- Bila OLT memakai otentikasi otomatis, ONU yang dihapus lalu menyala lagi akan terdaftar ulang
  (mungkin di slot lain). Blacklist / `replace-offline` tidak dipakai: belum ada bukti sintaksnya
  di OLT ini, dan hapus binding per ONU + cek MAC sudah cukup untuk kasus diganti/mati.
