# OSRM di produksi (Coolify): jalur kabel tidak menempel ke jalan

## Gejala
Jalur kabel di peta produksi lurus memotong lahan, tidak mengikuti jalan.

## Akar masalah (dibaca langsung dari server, baca-saja)
- Tidak ada kontainer OSRM dan tidak ada berkas `*.osrm*` di disk.
- `OSRM_BASE_URL` kosong di kontainer app, jadi app memanggil `127.0.0.1:5000` (dirinya sendiri): koneksi ditolak.
- Log app 24 jam: 6x `[snap] OSRM tidak bisa dihubungi`. Hasilnya sengaja `snapped:false` (garis asli).
- `compose.coolify.yaml` tidak pernah memuat OSRM; `compose.osrm.yaml` hanya untuk lokal.

## Perubahan
- `compose.coolify.yaml`: layanan `osrm` (image sama dengan compose.osrm.yaml, `foot`, `--max-viaroute-size 2000`), volume `noc-osrm-data`, menunggu data tanpa crash-loop; app diberi `OSRM_BASE_URL=http://osrm:5000`.
- `scripts/osrm-server-prepare.sh`: unduh di host, olah di kontainer dengan batas memori/CPU.
- `docs/noc/road-snap.md`: bagian "Produksi (Coolify)".

## Sumber daya server (terukur)
RAM 9,3 GB (±6 GB tersedia), swap 3,8 GB, 2 CPU, disk 393 GB kosong. Pengolahan dibatasi 4 GB RAM (+2 GB swap) dan 1 CPU.

## Bukti uji (lokal, data Monaco; alur dan nama berkas identik dengan Sumatra)
- `docker compose config` valid; hanya `osrm` dinaikkan: tanpa data log "menunggu data OSRM", tidak restart-loop.
- Skrip penyiapan sukses; setelah itu `osrm` menyala sendiri ("running and waiting for requests").
- Query format sama dengan `road-snap.service.ts`: rute `foot` Ok dengan 100-193 titik geometri (2 titik input); titik jauh dari jalan -> `NoSegment`.

## Belum diuji
- Data Sumatra penuh: waktu dan puncak RAM di server 2 CPU belum diukur (perkiraan: beberapa menit sampai puluhan menit).
- Perilaku deploy Coolify dengan layanan `osrm` baru dan snap nyata di produksi.
- Segmen lama tetap lurus sampai dirapikan ulang.
