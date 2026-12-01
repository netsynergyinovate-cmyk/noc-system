# Hermes di WhatsApp: perintah NOC

Hermes Agent (container `hermes-agent-...` di server `10.167.70.136`) menjawab chat WhatsApp
untuk nomor bot **+62 857-6870-6350**. Hanya nomor di `WHATSAPP_ALLOWED_USERS`
(`/opt/data/.env`) yang dijawab. Semua balasan berbahasa Indonesia, huruf besar/kecil diabaikan.

Kode ada di `docker/hermes-noc/` (plugin, skill, skrip pasang). Di server plugin berada di
`/opt/data/plugins/noc/`.

## Prinsip: NOC dulu, model hanya bila perlu

Setiap pesan lewat hook `pre_gateway_dispatch` milik plugin. Urutannya:

1. **Obrolan singkat** (halo, terima kasih, maaf, apa kabar, siapa kamu, ...) dijawab template.
2. **Perintah atau kalimat yang dikenali** dijawab dari data aplikasi. Tidak perlu `/`:
   `cek (nama pelanggan)`, `tagihan (nama pelanggan)`, `redaman (nama pelanggan)`,
   `(nama pelanggan) sudah online belum?`, `apakah pon 4 down`, `olt down?`, `ping (nama pelanggan)`.
   Tiap jenis pertanyaan punya jawaban sendiri (status, optik, alamat, paket, perangkat, ssid, tagihan, ...).
   Pertanyaan umum tanpa nama pelanggan juga dijawab NOC: `siapa yang offline`, `ada gangguan?`,
   `berapa pelanggan online`, `yang belum bayar siapa`, `berapa pendapatan bulan ini`, `router mana yang mati`,
   `pon mana yang bermasalah`, `siapa yang sinyalnya lemah`. Daftar frasa ada di `_GENERAL` pada plugin;
   tambah frasa di sana bila ada pertanyaan yang masih lari ke model.
3. **Tidak ada jawaban di NOC**: Hermes ditanya dulu lewat poll *Ya / Tidak*. Hanya "Ya" yang memakai
   model. `tanya (pertanyaan)` langsung ke Hermes.
4. **Pertanyaan rumit** (konfigurasi, log, sebab, cara, pesan panjang) langsung ke model.

Label di ujung balasan hanya dua: `🏷️ NOC` (dari aplikasi) dan `🏷️ Hermes` (dijawab model).
Kegagalan sumber data (NOC, GenieACS, MikroTik, OLT) dijawab template, bukan error mentah.

## Perintah

`/noc` menampilkan daftar lengkap. Ringkasnya:

| Kirim | Hasil |
|---|---|
| `/ringkas`, `/alert`, `/router`, `/offline`, `/lemah` | Ringkasan jaringan, alert aktif, router, offline, sinyal lemah |
| `/cek`, `/status`, `/optik`, `/alamat`, `/paket`, `/perangkat`, `/ssid`, `/riwayat` (+ nama) | Profil dan jawaban khusus per pertanyaan |
| `/cpe`, `/onu`, `/olt`, `/pon 4`, `/bermasalah` | Modem GenieACS, ONU, OLT, kondisi satu port PON |
| `/diagnosa` atau `/lag` (+ nama) | Kenapa lag atau putus |
| `/tagihan`, `/tunggakan`, `/isolir`, `/laporan` | Tagihan dan keuangan (data RunsNet) |
| `/ip (nama)` | IP sesi PPPoE saat ini, IP dan MAC dari RunsNet |
| `/trafik` [nama] | Trafik jaringan atau pelanggan |
| `/mikrotik`, `/device` | Detail router dan perangkat |
| `/ping (nama atau IP atau internet atau olt)` | Tes ping dari router (SSH, input divalidasi) |
| `/koneksi` | Status NOC, GenieACS, OLT, router |
| `/wifi (nama)` | Nama dan sandi WiFi. Hanya nomor di `NOC_WIFI_USERS`; setiap pembukaan sandi tercatat di audit |
| `/pilih 2` | Memilih dari daftar hasil `/cek` (berlaku 5 menit) |

Beberapa perintah dalam satu pesan (satu per baris) dijawab semuanya tanpa model.

## Notifikasi otomatis pelanggan mati dan pulih

Thread pemantau di proses gateway memeriksa tiap **15 detik**. Mati bawaan; dikendalikan
dengan `/notifikasi hidup | mati | cek | uji` (`cek` = pratinjau tanpa kirim, `uji` = contoh ke chat pengirim saja).

- **Pelanggan mati**: judul *Notifikasi Pelanggan Mati*. Dikirim segera setelah dikonfirmasi langsung
  (paralel, ±1 dtk, batas 4 dtk) ke MikroTik (sesi PPPoE), OLT (status ONU dan redaman terakhir),
  dan GenieACS (status modem). Terkonfirmasi bila minimal 2 sumber sepakat. Isi: nama, lama offline,
  penyebab (LOS, mati listrik, atau belum diketahui), bukti tiap sumber.
- **Pelanggan pulih**: judul *Notifikasi Pelanggan Pulih*, berisi lama offline dan bukti sudah normal.
- **Perangkat terputus** (OLT atau router tidak ada kabar, server NOC tidak terjangkau) berjudul
  *Notifikasi Perangkat Terputus*.
- **Penerima**: `NOC_NOTIFY_USERS`, bila kosong memakai `WHATSAPP_ALLOWED_USERS`.
- **Aman dari spam**: saat dihidupkan, kondisi yang sudah berlangsung tidak diumumkan (baseline);
  pelanggan yang sama tidak diumumkan ulang 30 menit; maksimal 6 pesan per jam (satu catatan "ditahan");
  5 pelanggan atau lebih bersamaan digabung jadi satu pesan; verifikasi maksimal 8 pelanggan per pemeriksaan.
- Status disimpan di `/opt/data/noc_notify.json` (lock `noc_notify.lock`), jadi restart tidak mengirim ulang.

## Pasang atau perbarui

- API key: menu **API Key** (`/app/api-key`), akses "Hanya baca". Isi `NOC_API_KEY=...` di
  `/opt/data/.env` (jangan lewat chat). `NOC_API_URL` bawaan `http://10.0.6.1:3000`.
  Variabel lain: `NOC_WIFI_USERS`, `NOC_NOTIFY_USERS` (opsional).
- Plugin aktif lewat `plugins.enabled: [noc]` di `config.yaml`.
- Pasang versi baru: unggah `__init__.py` dan `selftest.py` ke `/tmp` server lalu jalankan
  `docker/hermes-noc/deploy.sh`. Skrip mencadangkan versi lama, menjalankan **uji mandiri** (data nyata,
  tidak mengirim pesan apa pun), dan hanya merestart gateway bila semua uji lulus dan server sepi
  minimal 90 detik. Restart saat model sedang menjawab memotong jawaban.
- Hemat token: `agent.max_turns: 15`, model flash, `platform_toolsets.whatsapp` dibatasi
  (memory, session_search, skills, web, clarify, todo, terminal), progres alat tidak dikirim ke chat.

## Ketahanan koneksi WhatsApp

Insiden 1 Des 2026: WhatsApp mulai menolak klien lama (kode **405**) sekitar 00:18 UTC. Bridge terputus tetapi
status gateway tetap "connected", jadi tidak ada balasan dan notifikasi tidak terkirim selama ±1 jam.
Penyebabnya, Baileys mengambil nomor versi dari daftar di GitHub yang tertinggal dari versi WhatsApp Web yang berlaku.

- `docker/hermes-noc/patch_bridge.py` membuat bridge membaca revisi yang berlaku dari `web.whatsapp.com/sw.js`
  setiap menyambung (gagal baca = cara bawaan). Cadangan: `bridge.js.bak-405`. **Terapkan ulang bila Hermes
  diperbarui dan menimpa `bridge.js`.**
- Plugin memeriksa `/health` bridge tiap 15 detik. Tidak `connected` selama 2 menit: gateway direstart otomatis
  (maks 3 kali per jam, jarak 10 menit, tidak saat model sedang menjawab). `/koneksi` menampilkan status WhatsApp bot.
- **Peringatan Telegram** (`NOC_ALERT_TELEGRAM_CHAT` + `TELEGRAM_BOT_TOKEN` di `.env`): WhatsApp bot terputus, server aplikasi
  NOC tidak terjangkau, atau internet server bot putus selama minimal 1 menit dikabari ke Telegram, lalu kabar pulih
  lengkap dengan lama putusnya. Bila internet yang putus, kabar menunggu sampai internet kembali. Status di
  `noc_watch.json` dan `noc_netwatch.json`.
- Setelah WhatsApp tersambung kembali, penerima notifikasi dikirimi *Status terkini NOC*; kabar pulih yang gagal
  terkirim disimpan dan dikirim ulang sampai berhasil.
- Judul notifikasi mengikuti kondisi: *Pelanggan Mati*, *Pelanggan Pulih*, *Perangkat Terputus*, *Perangkat Pulih*,
  *Pemulihan* (campuran), *Pelanggan Mati dan Pulih*.
- Gejala lain: kirim notifikasi gagal berulang di `errors.log` (`notifikasi gagal terkirim ke semua penerima`).

## Batas yang diketahui

- "Online" adalah status di database NOC dan umur datanya, kecuali `/ping` dan verifikasi notifikasi
  yang membaca MikroTik, OLT, dan GenieACS langsung.
- Daftar pilihan `/pilih` satu untuk semua pengirim, kedaluwarsa 5 menit.
- Key API `read` milik akun yang punya izin `cpe:manage` tetap bisa membuka sandi WiFi lewat model;
  pembatas nomor (`NOC_WIFI_USERS`) hanya berlaku di jalur plugin. Disarankan key khusus tanpa izin itu.
- Notifikasi memakai sumber yang sama dengan aplikasi; bila poller aplikasi berhenti, kondisi baru tidak terlihat
  (itu dilaporkan sebagai perangkat terputus setelah data lebih dari batas umur).
- Yang punya akses `terminal` lewat chat adalah semua nomor di allowlist.
- Tidak ada template bila model (DeepSeek) sendiri gagal menjawab.
