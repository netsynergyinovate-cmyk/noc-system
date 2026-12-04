# Bot: bukti transfer kurang & "foto belum masuk" (2026-12-04)

Kasus produksi (pelanggan …2288, jam WIB):
- 08:20:17: foto bukti Rp200.000 masuk. Klaim `review` karena tagihan Rp250.000. Pelanggan hanya dibalas "petugas cek".
- 08:20:35: "TF wifi BLN Desember" ditangkap sebagai urusan WiFi (menu WiFi).
- 08:22: "Ini". Model menjawab "foto belum masuk".
- 08:22:58: foto dikirim ulang. Balasan: "sudah kami terima sebelumnya", tanpa status.

## Akar masalah
1. `appendBotReplyAny` membuang balasan bila belum ada baris `bot_sessions` (`if (!row) return`). Foto bukti adalah pesan
   pertama hari itu, jadi balasannya tidak masuk riwayat, dan model tidak tahu foto sudah diterima.
2. Balasan bukti gagal selalu generik, juga saat satu-satunya masalah adalah nominal kurang.
3. Kata "TF" tidak dikenal sebagai sudah transfer. "wifi" menang.
4. Model menjanjikan "internet terisolir aktif kembali otomatis" (tidak benar: RunsNet harus mencatat dulu).

## Perubahan
- `appendBotReplyAny`: sesi dibuat bila belum ada (upsert).
- `payment-proof.ts`:
  - `amountOnly(reasons)`, `amountGap(amount, unpaid)`;
  - `gapText`: kurang = tagihan tertua − transfer; lebih = transfer − 1..n bulan yang tercakup.
- `settle`:
  - Bukti yang gagal hanya karena nominal digabung dengan bukti susulan yang juga hanya gagal nominal, dari pelanggan
    yang sama, status `review`, ≤ 7 hari. Total pas berarti semua klaim `verified` dan bukti lunas memakai nominal total.
  - Pelanggan diberi tahu angkanya ("Rp200.000, tagihan Rp250.000, kurang Rp50.000, transfer kekurangannya").
  - Alasan lain (rekening, no. transaksi, tanggal) tetap generik untuk pelanggan dan lengkap untuk petugas.
- Foto yang sama dikirim ulang: balasan menyebut status klaim terakhir.
- `lastProofAny` → `CustomerFacts.lastProof` (24 jam):
  - konteks model "foto SUDAH diterima … jangan bilang belum masuk";
  - intent `paid` langsung menjawab status, tanpa notifikasi admin ganda.
- Kamus intent `paid`: `tf`, `sudah tf`, `udah tf`, `barusan tf`.
- `soul.md`: dilarang menjanjikan isolir terbuka otomatis; foto yang sudah diterima tidak diminta ulang.

## Bukti uji
- `node --test tests/bot-engine.test.mjs tests/bot-payment-proof.test.mjs`: 44/44 lulus (2 tes baru).
- `npm run typecheck`: 0 error. `npx eslint` pada 4 file berubah: 0 error. `npm run build` (env dummy): sukses.
- Ujung-ke-ujung terhadap PostgreSQL sekali pakai (semua migrasi), `handlePaymentProofAny` asli:
  - balasan tanpa sesi → sesi dibuat (riwayat 1);
  - 200rb → `review` + "kurang Rp50.000";
  - foto sama → status "kurang Rp50.000";
  - susulan 50rb → kedua klaim `verified` INV-DES, `wa_outbox` berisi PNG bukti lunas Rp250.000 (209 KB),
    catatan admin "digabung dengan 1 bukti sebelumnya, total Rp250.000".

## Batasan
- Gabungan hanya mengambil klaim `review` ≤ 7 hari. Bila petugas sudah melunasi manual di Kasir/RunsNet, tagihan hilang
  dari `unpaid`, dan klaim lama yang tertinggal `review` bisa ikut terjumlah dengan transfer bulan berikutnya dalam
  7 hari itu. Petugas tetap mendapat catatan "digabung".
- Kasus Murniati sendiri sudah dilunasi kasir (Rp250.000); selisih Rp50.000 perlu dicek manual.

## Deploy (2026-12-04)
- PR #45 merged (85fe79f), build-images + deploy sukses. App aktif dibangun 01:54 UTC dan berisi `lastProof`.
  `POST /api/bot/payment-proof` dan `/api/bot/history` tanpa key → 401.
- `soul.md` disalin ke Hermes (cadangan `soul.md.bak-20261204-bukti`), md5 sama dengan repo (`df85ec57…`).
  Hermes direstart, bridge WA `"status":"connected"` setelah 30 dtk.
- Kasir PR kasir#20 merged (1a30cf3), Vercel Production sukses.
- PR #43 (b75839a) & #44 (953bd73) merged. Keduanya sudah dipasang manual di server sebelumnya. Deploy 953bd73 sukses
  tetapi container tetap dari image 01:54. Isi runtime sama, karena #43/#44 tidak mengubah kode app/backend, dan
  provision GenieACS disimpan di Mongo, bukan di image. Mongo dicek: `noc-connreq` versi harian, `inform` tanpa
  kredensial ConnectionRequest.
- Catatan: deploy Coolify menjalankan ulang SEMUA container stack (app, backend, postgres, genieacs, mongo), sehingga
  dashboard/bot terhenti ±1–2 menit. Volume data utuh. Sesi PPPoE/ONU tidak tersentuh.
