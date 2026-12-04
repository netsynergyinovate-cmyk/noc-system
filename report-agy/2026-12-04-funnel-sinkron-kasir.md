# Sinkron pelanggan Kasir 404: jalur Funnel (2026-12-04)

## Gejala
Kasir → NOC lewat `https://noc-server.tail9dd267.ts.net`: WhatsApp & Ping jalan, sinkron pelanggan 404.

## Akar masalah
`tailscale funnel status` (container `tailscale`, network host) hanya meneruskan `/_next`, `/api/v1/wa`, `/verifikasi`.
`/api/customers` (tarik pelanggan) dan `/api/v1/kasir` (kirim pelanggan Kasir) tidak terdaftar → 404 dari Funnel,
tidak pernah sampai ke app. Akibat lain: perbaikan kasir#20 (isi nomor WA kosong dari NOC) belum bisa bekerja.

## Perubahan (server, bukan kode)
- Cadangan konfigurasi: `~/backup-funnel-20261204.json`.
- `docker exec tailscale tailscale funnel --bg --set-path /api/customers http://127.0.0.1:3000/api/customers`
- `docker exec tailscale tailscale funnel --bg --set-path /api/v1/kasir http://127.0.0.1:3000/api/v1/kasir`
- Jalur lama tetap. Dokumentasi: `docs/noc/api-key.md` bagian "Akses dari internet".

## Bukti (dari luar, tanpa key)
- `/api/customers`, `/api/customers/x/traffic`: 401.
- `PUT /api/v1/kasir/customers`: 401. GET: 405 (route hanya PUT).
- `/api/v1/wa/inbox`: 401 (tetap).
- `/`, `/api/auth/get-session`: tetap 404 (tidak terbuka).
- 16 route di bawah kedua jalur dicek: semuanya memakai `withApiSession`/`withApiPermission`.

## Belum terbukti
- Sinkron Kasir yang sebenarnya belum terlihat: `kasir_registrations` masih 0 setelah 5,5 menit. Sinkron otomatis
  Kasir hanya berjalan saat aplikasi Kasir terbuka dan tab-nya aktif; tekan "Sinkron NOC" di Kasir untuk memastikan.
- `--set-path` membuka seluruh awalan `/api/customers/...`, termasuk route tulis (lokasi, tugas CPE). Semuanya tetap
  butuh key, tetapi key Kasir yang bocor bisa memakainya dari internet.
