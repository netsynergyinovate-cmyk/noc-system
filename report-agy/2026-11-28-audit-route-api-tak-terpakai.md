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

## B. Tidak dipanggil siapa pun (19)

`/api/audit/export`, `/api/billing/history` (proxy ke Go, tapi UI riwayat billing tidak memanggilnya),
`/api/cpe/[id]/reboot`, `/api/customers/[id]/cpe/hosts`, `/api/deploy/env-validation`,
`/api/infrastructure/hierarchy`, `/api/map/routes/connect`, `/api/map/routes/[id]/tail`,
`/api/netflow/history` dan `/api/netflow/status` (juga di kelompok A), `/api/olts/[id]/onus/[pon]/[onu]/description`, `/api/onboarding/gate`,
`/api/onboarding/mikrotik/test`, `/api/onboarding/tips`, `/api/peta/routes/[id]/segments/[segmentId]`,
`/api/routers/[id]/service`, `/api/setup/status`, `/api/sheets-agent`, `/api/whatsapp/logs/retry`.

Catatan:
- `/api/sheets-agent` satu-satunya pemakai `googleapis` dan `@google/genai`. Kalau dihapus, dua dependensi berat
  itu bisa keluar dari `package.json` (`googleapis` 242 MB di `node_modules`, ikut memperlambat `npm ci`).
- `/api/olts/.../description` dan `/api/cpe/[id]/reboot` adalah aksi ke perangkat. Cek apakah tombolnya
  sengaja disembunyikan sebelum dihapus.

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
