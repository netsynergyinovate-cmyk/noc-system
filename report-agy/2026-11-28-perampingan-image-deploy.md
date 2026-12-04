# Perampingan deploy dan image Docker

Tanggal: 2026-11-28. PR: #1, #2, #3 (semua sudah di-merge ke `noc-system-main`).

## Masalah awal

Deploy Coolify (deploy #23) memakan 15m47s. Penyebab dari log dan server:
- Server build di HDD putaran `ST3500418AS` (`%util` ~86%, `await` ~214 ms), 2 vCPU.
- Tidak ada satu pun langkah `CACHED`: `COPY node_modules` 250 s, export image genieacs/migrator ~150 s
  masing-masing, `npm ci` ~2 menit, `next build` 163 s.

## Perubahan

1. `.github/workflows/build-images.yml`: image `app`, `migrator`, `backend`, `genieacs` dibangun di runner
   GitHub (cache `gha`), di-push ke GHCR (`latest` + sha). Pada PR: build tanpa push + smoke test.
2. `compose.coolify.yaml`: `build:` diganti `image: ghcr.io/netsynergyinovate-cmyk/noc-system-*:latest`
   + `pull_policy: always`. Package GHCR publik (repo publik), server tidak perlu `docker login`.
3. `src/services/google-sheets-live-agent.ts`: import hanya modul Sheets dan Drive dari `googleapis`.
   Sebelumnya `import { google } from "googleapis"` memasukkan 339 API Google ke chunk server (13,5 MB).
4. `Dockerfile`:
   - Stage builder menghapus varian `sharp` glibc/wasm dari standalone (image Alpine hanya memuat musl).
     `outputFileTracingExcludes` tidak bisa dipakai: `sharp` masuk lewat trace server inti Next.js.
   - Stage `migrator` hanya memasang `pg`, `drizzle-orm`, `better-auth`, `@next/env` sesuai versi lockfile.

## Bukti

| Image | Sebelum (terkompresi) | Sesudah |
|---|---|---|
| `app` | 94 MB | 82 MB |
| `migrator` | 276 MB | 65 MB |
| `backend` | 10 MB | 10 MB |
| `genieacs` | 163 MB | 163 MB |

- Chunk server terbesar: 13,5 MB → 888 KB. `/app` di container: 125,5 MB → 98,6 MB.
- `migrator`: `node_modules` 48,6 MB (30 paket); smoke test berhenti di "PostgreSQL is not reachable".
- Build GitHub: ~4m50s cache kosong; ~2 menit setelah perubahan kode (run 46159076662).

## Belum diverifikasi

- Deploy sungguhan di Coolify (tarik image + start container): server `10.167.70.136` tidak terjangkau saat itu.
- Secret `COOLIFY_DEPLOY_URL` / `COOLIFY_TOKEN` belum diisi: deploy masih diklik manual.
- Check CI `check` (`npm run check`) gagal 77 test sejak sebelum perubahan ini (juga merah di `main`).
