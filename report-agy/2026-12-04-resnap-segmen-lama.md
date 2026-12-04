# Peta: tombol "Tempel ulang ke jalan" untuk segmen lama + pemulihan endpoint pratinjau snap

## Latar
Setelah OSRM dipasang di produksi, segmen yang sudah tersimpan tetap lurus: geometri disimpan di database saat segmen dibuat (`snapped=false`). Perlu cara merapikan ulang tanpa menggambar satu per satu.

## Perubahan
- `src/components/peta/route-panel.tsx`: pada peringatan "N segmen kabel belum menempel jalan" ada tombol "Tempel ulang ke jalan" (progres `n/N`, ringkasan hasil, `type="button"`, error tampil, state selalu dilepas).
- `src/components/peta/map-container.tsx` `handleResnapSegments`: per segmen, pratinjau snap dulu (geometri apa adanya, lalu hanya titik ujung bila ada belokan); hanya bila `snapped` baru disimpan lewat `PUT /api/peta/routes/{id}/segments/{segmentId}` yang sudah ada (snap ulang, sampling, total jalur, undo). Segmen yang gagal tidak ditimpa.
- `src/app/api/peta/routes/snap/route.ts`: dikembalikan persis dari `730f12a^`. Ikut terhapus oleh refactor `730f12a`, akibatnya pratinjau snap saat menggambar jalur selalu gagal. `POST /api/snap` (API key, aplikasi luar) ikut terhapus oleh refactor yang sama dan TIDAK dikembalikan (peta tidak memakainya).

## Bukti uji (lokal, OSRM data Monaco, tiga segmen uji)
- Segmen 1 (2 titik, di jalan): `snapped=t`, osrm-foot, 100 titik, 890 m.
- Segmen 2 (ujung di laut): tidak berubah (manual, 2 titik, 1800 m), tidak ditimpa.
- Segmen 3 (3 titik, belokan di laut, ujung di jalan): cadangan ujung-ujung berhasil, `snapped=t`, 193 titik, 1958 m.
- Total jalur 4648,2 m = 890 + 1800 + 1958. UI: "2 dari 3 segmen menempel ke jalan...", peringatan turun jadi 1 segmen.
- Undo ("Urungkan"): segmen 3 kembali ke manual, 3 titik, 2500 m; total jalur 5190,3 m.
- `tsc --noEmit` 0 error; `eslint` 3 berkas 0 error.

## Batas
- Undo tercatat per segmen: membatalkan seluruh proses = Ctrl+Z sebanyak segmen yang berhasil.
- Segmen yang ujungnya > 30 m dari jalan di data OSM tetap lurus; sesuaikan lewat "Edit segmen".
- Belum diuji dengan data Sumatra dan data produksi nyata.
