# Peta: pilih OLT terdaftar saat menaruh titik Server/OLT

## Gejala
Form Tambah → Perangkat Jaringan → Server/OLT hanya punya "Perangkat Induk (Parent)", yang berisi perangkat di peta. OLT yang sudah didaftarkan di NOC (Infrastruktur → OLT & Optik) tidak muncul, jadi tidak ada cara menaruh titik letak OLT itu dan menautkannya.

## Perubahan
- `src/components/peta/placement-overlay.tsx`: untuk tipe Server/OLT ada pilihan "OLT terdaftar (opsional)" dari `GET /api/olts`, tanpa OLT yang sudah tertaut ke titik peta. Memilih mengisi nama otomatis. Bila tidak ada OLT, ada keterangan arah ke menu OLT & Optik.
- `src/app/api/peta/devices/route.ts`: field opsional `centralOltId`, ditolak (422) untuk tipe selain server.
- `src/services/map/adapter.ts` `createDevice`: OLT divalidasi ada di NOC (404 bila tidak), lalu `central_olt_id` diisi saat insert, satu transaksi dengan undo yang sama.

## Bukti uji
- `tsc --noEmit` 0 error; `eslint` 3 berkas 0 error.
- Browser (stack uji terisolasi, 2 OLT terdaftar): pilihan menampilkan OLT-HSGQ-UJI dan OLT-KEDUA-UJI; memilih mengisi nama; simpan membuat titik `server` dengan `central_olt_id` = OLT itu (JOIN ke `olts` cocok). Buka form lagi: OLT-HSGQ-UJI hilang dari pilihan.
- API: `centralOltId` palsu -> 404 "OLT operasional tidak ditemukan di NOC."; tipe odp + `centralOltId` -> 422.

## Belum diuji
- Keterangan "Belum ada OLT terdaftar" (kasus nol OLT) hanya dibaca dari kode.
- Tidak ada tes otomatis baru; pengujian lewat browser dan API manual.
