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

## C dan D. Hanya dipakai test, skrip, atau route lain (audit rinci 2026-11-29)

Audit dijalankan ulang di cabang ini, setelah kelompok A dan B dihapus: 198 route, 158 dipanggil UI, dan 40 route
sisanya ada di sini (C dan D digabung). Setiap route juga dicek dengan mencari potongan akhir URL yang disusun dari
variabel di kode UI. Hasilnya tidak ada pemanggil tersembunyi. `map-data-source-registry.ts` hanya mencatat nama
endpoint dan tidak dipakai untuk `fetch`.

### C1. Pertahankan (6)

| Route | Alasan |
|---|---|
| `/api/notes`, `/api/notes/[id]`, `/api/admin/notes/[id]` | Contoh starter yang dipakai e2e auth/peran (`notes`, `roles`, `route-guard`, `session-role-ui`) |
| `/api/deploy/install.sh` | Dipanggil `curl` dari server saat bootstrap. Sengaja tanpa login |
| `/api/alerts/[id]/ticket` | Pemicu otomatis diagnosa (`AGENTS.md`: tiket lewat `POST /api/alerts/{id}/ticket`) |
| `/api/peta/routes/[id]/segments/[segmentId]` | Dipakai peta (`map-container.tsx:1938`); lihat koreksi di atas |

### C2. Duplikat atau alias (5)

| Route | Duplikat dari |
|---|---|
| `/api/reports` | Isinya hanya `export { GET, POST } from "../export/route"`. UI memakai `/api/export` |
| `/api/infrastructure/[id]`, `/api/infrastructure/[id]/location`, `/api/map/infrastructure/[id]/location` | Service `map-infrastructure` yang sama dengan `/api/map/infrastructure/[id]` (dipakai peta lama) dan `/api/peta/*` (peta aktif) |
| `/api/alignment/status` | Service `data-alignment` yang sama dengan `/api/alignment` |

### C3. Fitur peta lama yang tidak pernah disambung (15)

`/api/map/cables/waypoints`, `/api/map/cables/zoom`, `/api/map/config`, `/api/map/customers/viewport`,
`/api/map/data-source`, `/api/map/drawing-layers` (+ `[id]`, `[id]/opacity`, `reorder`), `/api/map/layers`,
`/api/map/legend`, `/api/map/markers`, `/api/map/unified`, `/api/devices/hierarchy/tree`, `/api/devices/relations/[id]`.

Peta aktif (`/app/peta`) memakai `/api/peta/*`. Peta lama `/app/topologi` (`network-map.tsx`) tidak memanggil route ini.
Bila dihapus, enam service ikut yatim (1.090 baris): `map-drawing-layers`, `map-layers`, `map-legend`,
`map-markers`, `map-config`, `config-loader`. Nasib halaman `/app/topologi` sendiri keputusan terpisah.

### C4. Bacaan data yang sudah ada di tempat lain (9)

| Route | Keterangan |
|---|---|
| `/api/customers/geocoded`, `/api/customers/[id]/onu` | Tidak dipanggil UI. Peta aktif membaca lokasi pelanggan lewat `/api/peta/*`. Belum dicek apakah halaman pelanggan butuh data ONU dari route ini |
| `/api/olts/[id]/optical`, `/api/olts/[id]/pon/[ponIndex]` | Redaman dan PON dibaca dari telemetri Go (`criticalOptics`, `pons`) dan `/api/olts/[id]/pon` |
| `/api/config/status` | Satu-satunya pemakai `config-loader.service` |
| `/api/migrations/history`, `/status`, `/verify`, `/version` | Migrasi produksi dijalankan container `migrator` (`scripts/migrate.mjs`). `POST /version` dan `/verify` bisa dipicu siapa pun yang punya izin `router:manage`. Saran: hapus |

### C5. Fitur yang belum disambung tapi layak disambung (5)

| Route | Keterangan |
|---|---|
| `/api/whatsapp/recipients`, `/api/whatsapp/recipients/[id]` | Penerima WhatsApp di database. Tab Pengaturan masih menyimpan nomor WhatsApp di `localStorage`, yang menurut `AGENTS.md` bukan tempat yang benar. Saran: sambungkan UI ke route ini (atau pindahkan ke Go), jangan dihapus |
| `/api/whatsapp/logs` | Daftar log kirim WhatsApp. `whatsapp-log-board.tsx` hanya memakai `resend` |
| `/api/alerts/[id]/notify` | Kirim ulang notifikasi untuk satu alert |
| `/api/billing/mismatches/[key]` | Menyelesaikan satu ketidaksesuaian billing. UI hanya menampilkan daftar `/api/billing/mismatches` |

Kesimpulan: C2 + C3 + C4 (29 route, ditambah sekitar 1.100 baris service) aman dihapus. C1 dipertahankan.
C5 perlu keputusan apakah fiturnya disambung ke UI atau dibuat ulang di Go.

## Usulan urutan

1. Hapus kelompok A (duplikat Go) dalam satu PR, beserta service TS dan test yang hanya menguji route itu.
2. Kelompok B dan C: keputusan produk per fitur (hapus, atau sambungkan ke UI lalu pindahkan ke Go).
3. Sisanya (158 route yang dipakai UI) dipindah ke Go per domain dengan pola proxy tipis.
