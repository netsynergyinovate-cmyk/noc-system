# Rencana: semua logika backend ke Go, Next.js hanya frontend

Tanggal: 2026-11-28. Status: rencana, belum ada kode yang dipindah.

## Keputusan pengguna

Semua logika backend (route API, query database, integrasi perangkat) pindah ke Go.
Next.js hanya merender halaman (UI).

## Kondisi sekarang (diukur dari repo)

| Bagian | Jumlah |
|---|---|
| Route API Next.js (`src/app/api/**/route.ts`) | 221 berkas, ~11.500 baris |
| Service TypeScript (`src/services/*.ts`) | 96 berkas, ~29.800 baris |
| Route yang memakai `withApiSession`/`withApiPermission` | 210 |
| Halaman (`page.tsx`) | 34 |
| Backend Go (`backend/`, tanpa test) | ~32.300 baris |

Route Next.js per domain (jumlah route / baris):

| Domain | Route | Baris | Sudah ada sebagian di Go? |
|---|---|---|---|
| `map` + `peta` | 47 | 2.509 | tidak |
| `deploy` | 22 | 2.030 | tidak |
| `olts` + `onus` | 22 | 1.238 | ya (`/api/v1/olts`) |
| `customers` | 14 | 716 | ya (`/api/v1/customers`) |
| `routers` | 14 | 710 | ya (`/api/v1/routers`) |
| `cpe` + `ont-web` | 11 | 571 | ya (`/api/v1/cpe`, `/api/v1/ont-web`) |
| `anomalies` | 9 | 294 | ya (`/api/v1/diagnostics`) |
| `billing` | 8 | 440 | ya (`/api/v1/billing`) |
| `onboarding`, `devices`, `setup` | 14 | 539 | tidak |
| `settings`, `thresholds`, `alerts`, `tickets` | 12 | 648 | tidak |
| `whatsapp`, `sheets-agent`, `export` | 7 | 464 | tidak |
| `netflow`, `traffic`, `dashboard`, `network` | 9 | 130 | ya (`/api/v1/netflow`, `/api/v1/traffic`, `/api/v1/dashboard`) |
| sisanya (`api-keys`, `audit`, `migrations`, `infrastructure`, `notes`, dll.) | 32 | ~1.700 | tidak |

## Masalah utama yang harus diselesaikan dulu: login

- Next.js memakai sesi Better Auth (cookie, tabel `session`/`user`) dan API key `Bearer noc_...`.
- Go memakai token sendiri (`backend/internal/auth`: JWT dan tiket bertanda tangan `REALTIME_TOKEN_SECRET`).
- Go belum bisa membaca cookie Better Auth. Tanpa itu, tidak ada satu route pun yang bisa dipindah dengan aman.

## Revisi 2026-11-28: auth tetap di Next.js dulu

Keputusan pengguna: login/auth dipindah belakangan. Jadi Fase 0 (Go membaca cookie Better Auth) **ditunda**.
Pola yang dipakai sekarang sudah ada di repo (`src/lib/diagnostics/go-backend.ts`, `src/lib/billing-proxy.ts`,
route `anomalies/diagnostics`, `billing/history`, aksi OLT):

1. Route Next.js tetap ada, tapi hanya: `withApiSession`/`withApiPermission` → validasi Zod → `fetch` ke Go
   dengan tiket `issueRealtimeTicket({ userId, perms })` → kembalikan JSON. Tidak ada query DB di Next.js.
2. Go memverifikasi tiket (`auth.Tokens.Verify`) dan izin (`requirePerm`), lalu menjalankan logika dan SQL.
   Setiap izin baru ditambah di `REALTIME_PERMS` (`src/lib/realtime-ticket.ts`) dan dicek di Go.
3. Service TS domain itu dihapus. Audit (`withAudit`) tetap di route Next.js sampai audit pindah ke Go.

Satu helper umum (generalisasi `goDiagnostics`) dipakai semua route proxy, supaya tiap route hanya beberapa baris.

### Hambatan per domain: logika yang juga dipakai UI

Beberapa domain berbagi aturan dengan UI, contohnya `src/lib/dashboard/thresholds.ts` (batas validasi dan
bawaan dari `anomalyRules`, dipakai `threshold-settings.tsx`). Memindahkan service-nya ke Go berarti aturan
itu ada di dua bahasa. Untuk domain seperti ini: aturan dipindah ke satu berkas data (JSON) yang dibaca TS
dan Go, plus test paritas, mengikuti pola file uji bersama `matchBilling`/`MatchInvoices`.

## Strategi awal: pindah per domain (strangler), frontend tidak diubah

Frontend tetap memanggil `/api/...` di origin yang sama. Untuk setiap domain yang selesai dipindah,
`next.config.ts` menambahkan `rewrites` (`beforeFiles`) dari `/api/<domain>/:path*` ke Go
(`BACKEND_INTERNAL_URL`). Cookie ikut karena origin sama. Route TS lama dihapus di PR yang sama.
Kalau ada masalah, rollback = hapus satu baris rewrite.

### Fase 0: fondasi (wajib, satu PR)

1. Go memvalidasi cookie sesi Better Auth: verifikasi tanda tangan cookie dengan `BETTER_AUTH_SECRET`,
   lalu baca `session` + `user` (kedaluwarsa, `banned`, `role`). Format cookie harus dicek dari kode
   Better Auth yang terpasang, bukan ditebak.
2. Go memvalidasi API key `Bearer noc_...` (aturan sama dengan `src/services/api-keys.service.ts`:
   kunci `read` menolak non-GET, kunci tidak boleh mengelola kunci).
3. Izin (role → permission) di Go dibaca dari satu sumber yang sama dengan `src/lib/permissions.ts`,
   dengan test paritas TS ↔ Go.
4. Cek `Origin` untuk mutasi berbasis cookie (aturan yang sama dengan Next.js sekarang).
5. Middleware `rewrites` di `next.config.ts` dan alat uji paritas: request yang sama ke route TS dan Go,
   bandingkan status + JSON.

### Fase 1+: satu domain per PR

Urutan disarankan (risiko kecil dulu, dan domain yang sudah setengah ada di Go):

1. `netflow`, `traffic`, `dashboard`, `network`, `health`, `config`: kecil, sebagian besar sudah ada di Go.
2. `alerts`, `thresholds`, `tickets`, `anomalies`: Go sudah punya rule engine dan diagnostik.
3. `customers`, `routers`, `billing`.
4. `olts`, `onus`, `cpe`, `ont-web`, `devices`, `onboarding`, `setup`.
5. `map` + `peta` (domain terbesar, 47 route).
6. `settings`, `audit`, `api-keys`, `notes`, `migrations`, `export`, `infrastructure`.
7. `whatsapp`, `sheets-agent` (butuh SDK Google/Gemini versi Go).
8. `deploy` (22 route): cek dulu apa yang dijalankan (systemd/SSH) sebelum dipindah.

Setiap PR domain:
- Handler Go dengan kontrak JSON yang sama persis, validasi input setara Zod, filter pemilik di SQL.
- Test Go + uji paritas lulus.
- Rewrite ditambah, `route.ts` dan service TS yang tidak dipakai lagi dihapus.
- Test/e2e yang menyentuh domain itu diperbarui; `AGENTS.md` dan `docs/noc/*` disesuaikan.

### Keputusan yang masih terbuka

- **Login itu sendiri (`/api/auth/*`, Better Auth):** dipindah ke Go juga (menulis ulang hash password,
  sesi, plugin admin), atau tetap di Next.js sebagai satu-satunya bagian server? Disarankan diputuskan
  setelah Fase 0, dikerjakan paling akhir.
- **Migrasi database:** Drizzle (`drizzle/`) tetap jadi sumber skema, atau pindah ke alat migrasi Go.

## Catatan jujur soal ukuran image

Image `app` tetap butuh Node.js untuk merender halaman (runtime ~54 MB terkompresi dari 94 MB).
Setelah `googleapis` diperbaiki (PR #3), kode backend TS di image hanya belasan MB. Manfaat utama migrasi
ini adalah satu bahasa untuk logika backend, bukan image yang jauh lebih kecil.
