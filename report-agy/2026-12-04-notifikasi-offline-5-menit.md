# Notifikasi pelanggan offline: hanya bila putus >= 5 menit (2026-12-04)

Permintaan pemilik: notifikasi beruntun dari pelanggan yang putus-sambung; tampilkan hanya yang putus 5 menit, dan
durasi tidak ditulis dalam menit bila sudah 60 menit ke atas.

## Temuan (produksi, 24 jam terakhir)
- Sumber pesan: plugin Hermes `noc` (`_notify_cycle`, WA + salinan Telegram), bukan backend Go / `whatsapp_logs` (kosong).
- 46 pesan notifikasi terkirim dalam 1 jam terakhir. 124 alert offline; 57 pulih < 5 menit (18 < 1 menit).
- Notifier mengumumkan begitu verifikasi MikroTik/OLT/GenieACS sepakat, tanpa batas lama putus. Ambang alert Go
  (`alert_thresholds.offline` 30 dtk) tidak diubah: dasbor tetap memperlihatkan semua putus > 30 dtk.
- `_dur` menulis "75 mnt" sampai 90 menit.

## Perubahan
`integrations/hermes/patches/patch_noc_offline_5min.py` (plugin `noc` hanya ada di server, diubah lewat patch):
- `_OFF_MIN_S = 300`: offline < 5 menit tidak diverifikasi dan tidak diumumkan; kabar pulih tetap hanya untuk yang
  sudah diumumkan, jadi kedipan tidak menghasilkan pesan sama sekali. Umur = sejak `startedAt` alert (saat putus);
  sambung lagi = alert baru, hitungan mulai nol.
- `_dur`: "45 dtk", "59 mnt", "1 jam", "1 jam 15 mnt", "1 hari 2 jam", "3 hari".
- Teks `/notifikasi hidup` menyebut aturan 5 menit. Selftest: `off()` umur 300, 3 cek baru (format durasi, < 5 menit
  diam + tidak diverifikasi, >= 5 menit diumumkan).

## Bukti uji
- Patch diterapkan ke salinan plugin produksi (scratch), dijalankan 2x (kedua: "sudah terpasang").
- Bagian 9 selftest (notifikasi): 23/24 lulus; satu gagal "NOC mati diumumkan setelah 3 kali gagal" juga gagal pada
  plugin asli tanpa patch (aturan NOC-mati sudah berbasis waktu 5 menit, selftest lama).

## Batasan
- Pelanggan yang putus < 5 menit berulang kali tetap tidak diumumkan; pola sering putus terlihat di `/offline`,
  halaman Anomali (jumlah gangguan per pelanggan), atau "Sering putus" di `cek`.
