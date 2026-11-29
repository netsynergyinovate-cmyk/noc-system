# Audit: route API Next.js yang tidak dipanggil UI

Tanggal: 2026-11-28. Bagian dari rencana `2026-11-28-migrasi-backend-ke-go.md`: route yang mati
dihapus, bukan ditulis ulang ke Go.

## Cara memeriksa

1. Untuk tiap `src/app/api/**/route.ts`, cari URL-nya di `src/`, `e2e/`, `tests/`, `scripts/`
   (segmen dinamis `[id]` dicocokkan dengan teks apa pun sampai 60 karakter, jadi template literal ikut).
2. Cek apakah UI menyusun URL dari prefix konstanta (`"/api/routers" + ...`): tidak ada; prefix hanya dipakai
   sebagai URL utuh atau daftar di `onboarding-gate-middleware.ts` / `feature-diagnostic-engine.ts`.
3. Cocokkan dengan endpoint Go yang dipanggil UI langsung (`backendGet("/api/v1/...")`,
   `apiRequest`, telemetri WebSocket).

Batas: URL yang dibangun dengan cara lain (misalnya dari data server) tidak terdeteksi. Aplikasi luar yang
memanggil route dengan API key juga tidak terlihat dari kode.

**Koreksi 2026-11-29:** langkah 1 melewatkan URL yang disusun dari variabel. Contohnya
`${base}/${editingSegment.id}` di `map-container.tsx:1938`, sehingga
`PUT /api/peta/routes/[id]/segments/[segmentId]` keliru masuk kelompok B, padahal dipakai untuk menyunting
segmen di peta. Kelompok B sudah dicek ulang dengan mencari potongan akhir URL (`/reboot`, `/tail`,
`/connect`, dan seterusnya) di `src/components`, `src/lib`, dan halaman. Tidak ada temuan lain. Kelompok C dan D
belum dicek ulang dengan cara ini.

## Ringkasan

| Kelompok | Jumlah |
|---|---|
| Route total | 220 |
| Dipanggil UI | 158 |
| Tidak dipanggil siapa pun | 19 |
| Hanya dipanggil test/skrip | 39 |
| Hanya dirujuk route API lain/test | 4 |

## A. Duplikat yang sudah dikerjakan Go (aman dihapus)

| Route Next.js | Pengganti di Go | Bukti |
|---|---|---|
| `/api/network/latency` | telemetri `latency` | **sudah dihapus di PR #4** |
| `/api/netflow`, `/api/netflow/flows`, `/api/netflow/history`, `/api/netflow/status` | `/api/v1/netflow/*` | `netflow-board.tsx` memanggil `backendGet("/api/v1/netflow/...")`. **Sudah dihapus di PR #4** |
| `/api/olts/critical-optics` | telemetri `criticalOptics` | UI membaca `criticalOptics` dari `src/lib/dashboard/telemetry.ts`. **Sudah dihapus di PR #4** |
| `/api/dashboard/metrics` | snapshot hub + telemetri | KPI `/app` (`noc-dense-dashboard.tsx`) dibaca dari `useDashboardStore` (`onlineCount`, `offlineCount`, `weakSignalCount`, `activeRouterCount`, `telemetry`), yang diisi WebSocket Go. Tidak ada pemanggil UI. **Sudah dihapus di PR #4** |

Ikut dihapus bersama route-nya karena tidak punya pemakai lain:
- Service: `netflow.service.ts`, `critical-optics.service.ts`, `dashboard-metrics.service.ts`.
- Validator: `validators/netflow.ts`.
- Test: `netflow-query`, `netflow-flows-endpoint`, `dashboard-metrics-api`.

`readPath` di `data-sources-page-map.ts` kini menunjuk `store.ts`. Bukti uji: `npm run typecheck` exit 0, `tests/data-sources-page-map.test.mjs` 3/3 lolos, `npm run build` lolos (env placeholder seperti di Dockerfile).

## B. Tidak dipanggil siapa pun (audit rinci 2026-11-29)

Dari 19 route awal: 2 route netflow sudah dihapus bersama kelompok A, dan `segments/[segmentId]` ternyata dipakai
(lihat koreksi di atas). Sisa 16 route dibagi menjadi tiga.

### B1. Ada celah keamanan (hapus lebih dulu)

| Route | Masalah | Ikut terbuang |
|---|---|---|
| `POST /api/sheets-agent` | **Tanpa login.** Siapa pun bisa memicu Gemini (biaya token) dan menulis ke spreadsheet NOC bila `GEMINI_API_KEY`, `GOOGLE_*`, `NOC_SPREADSHEET_ID` terpasang. Variabel itu tidak ada di compose, jadi kemungkinan tidak aktif di produksi | `google-sheets-live-agent.ts` (775 baris), dependensi `googleapis` (242 MB) dan `@google/genai` (12 MB) |
| `GET /api/deploy/env-validation` | **Tanpa login.** Membuka variabel env mana yang ada/valid (bukan nilainya). Isinya sama dengan `/api/deploy/preflight` | — (validator masih dipakai `preflight`) |

### B2. Duplikat route atau fungsi lain (aman dihapus)

| Route | Duplikat dari |
|---|---|
| `POST /api/whatsapp/logs/retry` | `/api/alerts/whatsapp/resend` (fungsi `retryFailedWhatsappLogs` yang sama, dipakai UI) |
| `GET /api/infrastructure/hierarchy` | `/api/map/hierarchy` (service `getNetworkHierarchyData` yang sama) |
| `GET /api/onboarding/tips` | `/api/tutorial/content` (service `tutorial-content` yang sama, dipakai UI) |
| `GET/POST /api/onboarding/gate` | Layout `/app` memanggil `evaluateOnboardingGate` langsung |
| `GET /api/setup/status` | Halaman `/setup` menghitung sendiri lewat `countConnectedDevices`. Ikut terbuang: `lib/dashboard/setup-gate.ts` dan test-nya |
| `POST /api/onboarding/mikrotik/test` | `/api/routers/test` (dipakai `router-test-panel.tsx`) |
| `POST /api/olts/[id]/onus/[pon]/[onu]/description` | Proxy ke endpoint Go yang sama. Nama ONU disinkron lewat `onu-names` |
| `POST /api/cpe/[id]/reboot` | Go `POST /api/v1/cpe/devices/{id}/reboot`. Versi Next.js memakai antrean `cpe_tasks` lama |
| `GET /api/billing/history` | Proxy ke Go dengan cadangan data tiruan. Halaman billing memakai `/api/billing/runsnet` |
| `POST /api/map/routes/connect`, `GET /api/map/routes/[id]/tail` | Tidak ada pemanggil route. Fungsinya (`connectOdp`, `getLastOdpInRoute` di `route.service.ts`) tetap dipakai `map-infrastructure.service.ts` untuk menyambung ODP baru ke ujung jalur, jadi fungsinya **tidak** dihapus |
| `GET /api/routers/[id]/service` | Tidak dipakai. Membuka koneksi REST sendiri ke router, padahal aturannya semua baca router lewat gateway Go |

### B3. Fitur yang belum disambung ke UI (keputusan produk)

| Route | Isi | Saran |
|---|---|---|
| `GET /api/audit/export` | Ekspor CSV jejak aktivitas. Halaman audit masih tiruan | Hapus; bila audit live, ekspor dibuat di Go |
| `GET /api/customers/[id]/cpe/hosts` | Membaca cache tugas `list_hosts` dari `cpe_tasks`. Tidak ada kode yang membuat tugas `list_hosts` | Hapus; datanya tidak pernah terisi |

**Status 2026-11-29: B1–B3 sudah dihapus di PR #4.** Yang hilang:
- 16 route (811 baris).
- `google-sheets-live-agent.ts` (775 baris).
- `lib/dashboard/setup-gate.ts` dan test-nya (49 baris).
- `connectOdpSchema` di `validators/route.ts`.
- Dependensi `googleapis` dan `@google/genai`. `npm uninstall` membuang 49 paket (±254 MB `node_modules`).

`npm ci` di build image jadi lebih cepat. Ukuran image `app` hampir tidak berubah, karena `googleapis` sudah
di-deep-import (PR #3). `executeOnboardingMikrotikTest` sengaja dibiarkan. Setelah route-nya hilang, fungsi itu
hanya dipakai `tests/onboarding-mikrotik-api.test.mjs`, jadi masuk kelompok C.

## C. Hanya dipakai test atau skrip (39)

Kebanyakan test hanya membaca sumber route atau memeriksa 401, bukan fitur yang dipakai operator:

- Peta: `/api/map/cables/waypoints`, `/api/map/cables/zoom`, `/api/map/config`, `/api/map/customers/viewport`,
  `/api/map/data-source`, `/api/map/drawing-layers/reorder`, `/api/map/drawing-layers/[id]/opacity`,
  `/api/map/infrastructure/[id]/location`, `/api/map/layers`, `/api/map/legend`, `/api/map/markers`, `/api/map/unified`.
- Infrastruktur/perangkat: `/api/infrastructure/[id]`, `/api/infrastructure/[id]/location`,
  `/api/devices/hierarchy/tree`, `/api/devices/relations/[id]`, `/api/customers/geocoded`, `/api/customers/[id]/onu`.
- OLT: `/api/olts/[id]/optical`, `/api/olts/[id]/pon/[ponIndex]`.
- Migrasi skema: `/api/migrations/history`, `/api/migrations/status`, `/api/migrations/verify`, `/api/migrations/version`.
- Lain-lain: `/api/alerts/[id]/notify`, `/api/alerts/[id]/ticket`, `/api/alignment/status`,
  `/api/billing/mismatches/[key]`, `/api/config/status`, `/api/reports`, `/api/whatsapp/recipients`,
  `/api/whatsapp/recipients/[id]`.

Pengecualian yang harus dipertahankan:
- `/api/notes`, `/api/notes/[id]`, `/api/admin/notes/[id]`: contoh starter yang dipakai e2e auth/role.
- `/api/deploy/install.sh`: dipanggil `curl` dari server saat bootstrap (di luar kode UI).
- `/api/alerts/[id]/ticket`: dipanggil alur otomatis diagnostik menurut `AGENTS.md`; cek sebelum menyentuh.

## D. Hanya dirujuk route lain/test (4)

`/api/map/drawing-layers`, `/api/map/drawing-layers/[id]`, `/api/notes/[id]`, `/api/whatsapp/logs`.

## Usulan urutan

1. Hapus kelompok A (duplikat Go) dalam satu PR, beserta service TS dan test yang hanya menguji route itu.
2. Kelompok B dan C: keputusan produk per fitur (hapus, atau sambungkan ke UI lalu pindahkan ke Go).
3. Sisanya (158 route yang dipakai UI) dipindah ke Go per domain dengan pola proxy tipis.
