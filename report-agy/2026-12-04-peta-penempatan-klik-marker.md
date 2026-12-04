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
- Docker: `docker compose build app migrator backend` sukses dari worktree (project terisolasi `peta-olt-test`, port 3011, DB baru).
- Uji browser di `/app/peta` (OLT-UJI, ODP-UJI, PLG-UJI): mode penempatan + tipe Server/OLT, klik di atas marker OLT mengisi `-6.200000 / 106.820000` persis koordinat marker, marker ODP `-6.201000 / 106.821000`, marker pelanggan `-6.202000 / 106.823000`; panel objek tidak terbuka. Simpan OLT-BARU-UJI masuk `map_devices` (type server). Mode ubah koordinat: klik marker ODP mengisi Lat/Lng `-6.201000 / 106.821000`, panel OLT-UJI tetap.
- Belum diuji: klik di atas jalur kabel (polyline) karena stack uji tidak punya jalur; kodenya identik dengan marker.

## Mode ubah koordinat
Mode "ubah koordinat": pola sama (komentar lama bilang klik diteruskan ke peta, padahal tidak). Sudah diperbaiki di commit lanjutan: klik marker/jalur mengisi form koordinat lewat `setCoordDraftState`, sama seperti klik peta kosong.
