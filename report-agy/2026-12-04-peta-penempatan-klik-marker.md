# Peta: titik penempatan OLT tidak bisa diletakkan di atas objek lain

## Gejala
Tambah → Perangkat Jaringan → Server/OLT: klik peta tidak memindahkan penanda bidik bila klik jatuh di atas marker pelanggan, marker perangkat, atau jalur kabel. Panel objek itu malah terbuka.

## Akar masalah
`src/components/peta/map-container.tsx`: ketiga layer memakai `bubblingMouseEvents: false` (atau default Leaflet untuk marker), jadi klik tidak sampai ke `map.on("click")` tempat `placementModeRef` dibaca. Handler layer hanya melewati mode ubah koordinat, bukan mode penempatan.

## Perbaikan
Handler `click` marker pelanggan, marker perangkat, dan polyline jalur: bila `placementModeRef.current`, panggil `setPlacementCoords(e.latlng)` lalu return (panel objek tidak dibuka).

## Bukti uji
- `tsc --noEmit -p .`: 0 error.
- `eslint src/components/peta/map-container.tsx`: 0 error.
- Belum diuji manual di browser (worktree tanpa `node_modules` dan tanpa server dev).

## Mode ubah koordinat
Mode "ubah koordinat": pola sama (komentar lama bilang klik diteruskan ke peta, padahal tidak). Sudah diperbaiki di commit lanjutan: klik marker/jalur mengisi form koordinat lewat `setCoordDraftState`, sama seperti klik peta kosong.
