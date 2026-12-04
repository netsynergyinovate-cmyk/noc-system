# API key untuk aplikasi luar

Aplikasi lain menarik (atau mengubah) data NOC dengan API key, tanpa login.

## Membuat key

Admin (izin `apiKey:manage`) buka menu **API Key** (`/app/api-key`), isi
nama aplikasi, pilih akses, klik **Buat key**. Key (`noc_...`) tampil SEKALI;
database hanya menyimpan hash SHA-256-nya (`api_keys.key_hash`). **Cabut** membuat
key langsung ditolak (401); baris tetap ada untuk jejak.

- `read` (Hanya baca): cuma GET/HEAD/OPTIONS. Metode lain 403 `READ_ONLY_API_KEY`.
- `read-write` (Baca + tulis): boleh POST/PUT/PATCH/DELETE ke API yang ada, sebatas
  peran akun pembuat key (dibaca ulang dari `user.role` tiap permintaan).
- Key bertindak sebagai pembuatnya: jejak audit mencatat akun itu. Akun diblokir =
  key-nya ikut ditolak.
- Key tidak bisa membuat, melihat, atau mencabut key (`/api/api-keys` butuh sesi
  login, 403 `SESSION_REQUIRED`).

## Memakai key

Kirim header `Authorization: Bearer <key>` ke endpoint mana pun yang memakai
`withApiSession`/`withApiPermission` (`src/lib/api.ts`). Pemeriksaan Origin tidak
berlaku untuk key, karena browser tidak pernah mengirim header itu sendiri.

Tarik data massal per tabel:

```http
GET /api/v1/data
→ { "data": ["routers", "olts", "customers", ...] }

GET /api/v1/data?dataset=customers&limit=500&offset=0
→ { "data": [ ...baris... ],
    "meta": { "dataset": "customers", "limit": 500, "offset": 0, "nextOffset": 500 } }
```

`limit` 1–1000 (bawaan 100). Ulangi dengan `offset=nextOffset` sampai `nextOffset`
bernilai `null`. Urutan stabil menurut kunci utama tabel.

Endpoint lain tetap bisa dipakai dengan key, mis. `GET /api/routers`,
`GET /api/customers`, `GET /api/alerts`, `POST /api/alerts/{id}/handle` (key
`read-write`).

## Pelanggan dari Aplikasi Kasir

Aplikasi Kasir mengirim seluruh pelanggannya (key `read-write`, akun `billing:manage`):

```http
PUT /api/v1/kasir/customers
{ "customers": [ { "kasirId": "c-1", "name": "Budi", "phone": "0812", "address": "...",
  "packageName": "10 Mbps", "price": 150000, "pppoeUsername": "budi@net",
  "latitude": -6.2, "longitude": 106.8, "kasirStatus": "AKTIF" } ] }
→ { "data": { "received": 1, "filledLocation": 0, "filledAddress": 0 } }
```

Maksimal 500 per panggilan; kirim ulang aman (upsert per `kasirId`). Disimpan di
`kasir_registrations` dan tampil di halaman **Pelanggan dari Kasir**. Baris yang
PPPoE-nya (tanpa `@domain`, tanpa beda huruf) cocok dengan pelanggan router
dianggap tersambung; titik/alamat Kasir hanya mengisi pelanggan NOC yang masih
kosong — NOC tetap sumber utama titik. Bisa ditarik lagi lewat dataset
`kasir-registrations`.

## Yang TIDAK pernah keluar

Daftar dataset ada di `src/services/external-data.service.ts`. Dibuang: kolom
`password_enc` router/OLT, `payload` tugas CPE (bisa memuat sandi WiFi baru).
Tidak ada sama sekali: `user`, `account`, `session`, `verification`, `api_keys`,
`billing_credentials`, `ont_web_settings`, `notes`, dan tabel internal (migrasi,
onboarding, pelacakan seed). Tabel baru TIDAK otomatis ikut; tambahkan ke daftar
itu dengan sengaja dan buang kolom rahasianya.

## Batas yang diketahui

- Belum ada pembatas laju per key; aplikasi luar sebaiknya menarik bertahap.
- Belum ada filter `updatedSince`; sinkron bertahap harus menarik ulang per halaman.
- Ambang (`alert-thresholds`) dan alert ditangani (`alerts`, kolom `handledBy`/
  `handledAt`) sudah di database. Yang masih di `localStorage` peramban
  (pengaturan WhatsApp, tiket alert, catatan mismatch billing, status anomali,
  mapping ONU, riwayat diagnosa CPE, pengaturan aplikasi) belum bisa ditarik.

## Akses dari internet (Tailscale Funnel)

Aplikasi luar di internet (Aplikasi Kasir di Vercel) memanggil NOC lewat `https://noc-server.tail9dd267.ts.net`
(container `tailscale`, network host). Funnel hanya meneruskan jalur yang didaftarkan, selain itu 404:
`/_next`, `/verifikasi`, `/api/v1/wa` (WhatsApp Kasir), `/api/customers` (tarik pelanggan) dan `/api/v1/kasir`
(kirim pelanggan Kasir), semuanya ke `http://127.0.0.1:3000`. Jalur baru untuk aplikasi luar harus ditambahkan juga:

```sh
docker exec tailscale tailscale funnel status
docker exec tailscale tailscale funnel --bg --set-path /api/v1/kasir http://127.0.0.1:3000/api/v1/kasir
```

`--set-path` adalah awalan: `/api/customers` ikut membuka `/api/customers/{id}/...`. Semua route di bawahnya wajib
session/API key, tetapi API key Kasir yang bocor bisa memanggilnya dari internet, jadi beri key Kasir izin seminimal
mungkin. Jangan membuka `/` atau `/api` utuh.
