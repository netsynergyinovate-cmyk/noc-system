# Bot WhatsApp pelanggan: Hermes + rule engine NOC (Fase 1)

PRD: `E:\NOC SYSTEM\bot pelanggan.md` (v2.1). Keputusan pengguna 2026-12-01: hybrid (rule dulu, model
untuk sisa), Fase 1 = read-only + eskalasi + ganti WiFi & restart ONT, binding ID + PIN, Hermes di server produksi.

## Arsitektur

- Server (Coolify, 10.167.70.136): Hermes `nousresearch/hermes-agent:v2026.8.3` sudah dipakai sebagai
  asisten operator (plugin `noc`, tool `terminal` aktif di WhatsApp, `GATEWAY_ALLOW_ALL_USERS=true`).
  Nomor & sesi WA dipakai bersama, tanpa pairing ulang.
- Plugin `integrations/hermes/bot-pelanggan` (hook `pre_gateway_dispatch`, sinkron di versi server):
  operator (`WHATSAPP_ALLOWED_USERS`, dicocokkan lewat alias LID) dan grup diloloskan; pengirim lain
  langsung `skip` lalu diproses task async (kunci per chat) → `POST /api/bot/inbound`. Aksi `llm`:
  plugin memanggil model utama Hermes (`ag/gemini-4-hydrogen-medium` lewat 9router, dibaca dari config)
  sendiri dengan `soul.md`, tanpa tools. Pelanggan tidak pernah sampai ke agent operator.
- Nama `bot-pelanggan` < `noc`: Hermes memuat plugin urut abjad, hook pertama yang beraksi menang.
- Takeover admin (FR-09): `WHATSAPP_FORWARD_OWNER_MESSAGES=true` → pesan admin dari HP/WA Web masuk
  sebagai event `whatsapp_from_owner` → NOC menjeda bot 60 menit di chat itu.

## Perubahan

| Berkas | Isi |
| --- | --- |
| `src/db/schema/bot.ts`, `drizzle/0049_bot_pelanggan.sql` | `bot_pins` (hash scrypt), `bot_phones` (nomor unik, primary/member), `bot_sessions` |
| `src/lib/bot/engine.ts` | engine murni: kamus sinonim berbobot, state machine (binding, WiFi, restart, pasang baru), kunci PIN 3x/30 menit, kuota 3, timeout 10 menit, BATAL, BOT ON, eskalasi, rute ke model |
| `src/services/bot.service.ts` | I/O: fakta pelanggan (isolir efektif, RunsNet), advisory lock kuota, GenieACS WiFi (WLAN 1 + 5) & reboot (limit 5 menit lewat `cpe_tasks`), audit tanpa rahasia |
| `src/app/api/bot/inbound/route.ts` | endpoint plugin, API key ber-izin `cpe:manage` |
| `src/app/api/customers/[id]/bot-access/route.ts` | GET status, POST PIN baru (sekali tampil), DELETE nomor |
| `src/components/dashboard/customer-bot-access-card.tsx` | kartu "Bot WhatsApp" di detail pelanggan (hanya `cpe:manage`) |
| `src/services/cpe.service.ts` | `resolveDeviceId` diekspor |
| `integrations/hermes/*` | plugin, profil config + SOUL.md, panduan |

## Bukti uji

- `node --test tests/bot-engine.test.mjs`: 15/15 lulus (binding+peringatan primary, kunci PIN, kuota ke-4
  ditolak, kelola nomor khusus primary, tagihan tanpa model, tamu tidak dapat data, sandi tidak tersimpan
  polos, restart butuh YA, rute model + anti-pemalsuan konteks, takeover/BOT ON, eskalasi, timeout).
- Plugin diuji DI DALAM kontainer Hermes server (versi persis, hanya /tmp) dengan NOC & model palsu:
  operator & grup lolos tanpa memanggil NOC; pelanggan skip lalu balasan/notify/adminNotice terkirim ke
  JID benar; llm → model dengan soul.md + riwayat teks pelanggan saja; model gagal → pesan jujur;
  owner → fromOwner tanpa balasan; nomor dikecualikan diam; NOC mati → model tanpa data akun;
  model terbaca dari config server. Semua lulus.
- `npm test`: 13 berkas tes endpoint gagal karena mengimpor `src/lib/auth.ts` yang tidak ada di
  `origin/noc-system-main` (sudah gagal sebelum perubahan ini).
- `npm run typecheck`: 0 error. `npx eslint` berkas yang diubah: 0 error, 0 warning baru.

## Deploy produksi (2026-12-01)

- PR #19 di-merge; job `deploy` GitHub ternyata dilewati (secret Coolify kosong) dan runner GitHub
  tidak bisa menjangkau Coolify di IP privat. Dipasang `scripts/coolify-autodeploy.sh` di server
  (crontab `netsi`, tiap 3 menit): image `latest` GHCR berbeda dari yang jalan → `POST
  /api/v1/deploy` Coolify lokal. API Coolify diaktifkan; token `noc-autodeploy` (izin `deploy` saja)
  di `~/.config/noc-autodeploy/token` (600). Deploy pertama dipicu skrip ini: migrasi 0049 masuk,
  `/api/health` 200, `/api/bot/inbound` 401 tanpa key.
- Hermes: plugin `bot-pelanggan` di `/opt/data/plugins`, diaktifkan di `plugins.enabled` (backup
  `config.yaml.bak.20261201_botpelanggan`). Memakai `NOC_API_KEY` (key "NOC HERMES", read-write,
  peran developer). Uji nyata: rule 0,02-0,15 dtk; model `gemini-4-hydrogen` lewat 9router 5-6 dtk
  (9router butuh `stream: false`).
- Plugin `noc` (hanya di server, tidak di repo; backup `__init__.py.bak-deploy-quiet`): notifikasi
  "Server NOC tidak terjangkau" baru dikirim bila mati >= 5 menit (`_NOC_DOWN_AFTER_S`), baik
  WhatsApp+salinan Telegram maupun peringatan Telegram `_netwatch`; restart deploy tidak memicu.

## Belum

FR-03 perangkat terhubung, FR-07 `/aktivasi` teknisi, FR-08 tempo/relokasi/upgrade, tabel tiket &
registrasi, kelola `ignored_contacts` dari UI (sementara env `NOC_BOT_IGNORE`). `bot.service.ts` belum
diuji terhadap PostgreSQL + GenieACS nyata; belum dijalankan end-to-end dengan nomor WhatsApp.
