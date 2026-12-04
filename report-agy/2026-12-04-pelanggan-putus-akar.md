# Akar pelanggan putus-sambung & tulisan GenieACS ke modem (2026-12-04)

Aturan pemilik (disimpan sebagai directive): konfigurasi/otomasi apa pun tidak boleh membuat pelanggan putus-sambung.

## Diperiksa (semua baca saja)
| Sumber | Hasil |
|---|---|
| Sinkron nama ONU (telnet OLT) | 0 tulisan dalam 48 jam (`audit_log`) |
| Router (syslog "changed/added/removed by") | tidak ada perubahan pada jam lonjakan putus; 03/12 11:00 WIB **router reboot tanpa shutdown** (listrik POP) = lonjakan 30 alert jam 10–11; 02/12 19:22–19:34 WIB `hermes-user` (SSH) menambah/mengubah queue type (`cake`, `pfifo`, `zzz-probe`) |
| RADIUS RunsNet | akun isolir/cuti login ulang ±700x/3 jam (lihat 2026-12-04-notifikasi-kesimpulan-tunggal.md) |
| GenieACS tugas antre | 0 (tidak ada reboot/download dari NOC) |
| GenieACS provision | **`noc-connreq` menulis ulang sandi ConnectionRequest ke SETIAP modem tiap sesi (5 menit)**: 125 SetParameterValues dari 124 sesi |
| Modem BOOT | ±25 modem BOOT bersamaan 06:05–06:07 WIB (19 pelanggan putus lintas PON 1–5) dan klaster 02:35 WIB; tanpa tugas/perubahan dari NOC → listrik/perangkat sisi pelanggan. Beberapa modem reboot berulang tiap 2–6 menit (HG8245H …2416, GM220-S …21B0) |

## Perbaikan GenieACS (terpasang lewat NBI, cadangan `~/backup-genieacs/provisions-20261204.json` di server)
- `noc-connreq.js`: refresh `Date.now()` → jendela harian. Modem selalu membaca balik sandi kosong, jadi refresh per sesi
  = tulis per sesi. Sekarang paling banyak 1 tulisan/hari/modem.
- `inform.js`: tidak lagi menyetel kredensial ConnectionRequest (bertabrakan: ID perangkat vs `noc_acs`).
- Bukti: 6 menit setelah dipasang, 54 sesi → **1** SetParameterValues (sebelumnya 125/124).
- BOOT berulang tetap terjadi pada modem yang TIDAK ditulisi (GM220-S 3x dalam 5 menit) → bukan karena GenieACS.

## Uji
- `node --test tests/genieacs-noc-connreq.test.mjs` → 7/7 (2 tes baru: refresh harian, inform tanpa kredensial).

## Belum dikerjakan (butuh keputusan pemilik)
- Akun `hermes-user` di router masih bisa menulis lewat SSH; disarankan grup read-only.
- Modem yang reboot berulang perlu dicek di lokasi (adaptor/listrik).
