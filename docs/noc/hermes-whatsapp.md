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
Cukup ketik **nama pelanggan** (lengkap atau sebagian, mis. `hengki`) = profil pelanggan (`/cek`); bila ada beberapa yang cocok muncul daftar pilihan. Kata umum seperti `halo` tidak dibelokkan.
**Real-time dan tidak salah baca**: data OLT lebih tua dari 3 menit tidak dipakai sebagai bukti dan diberi tahu; tiap blok *Verifikasi langsung* memuat jam verifikasi, pesan offline memuat jam mulai gangguan, dan penyebab ditulis sebagai *dugaan* dari data (bukan hasil cek di lokasi).
Uji mandiri (`selftest.py`) mengganti semua pengiriman WhatsApp/Telegram dengan tiruan; tidak boleh mengirim pesan sungguhan.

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
  pelanggan yang sama tidak diumumkan ulang 30 menit; **tanpa batas jumlah pesan**: yang dijaga adalah verifikasi (2 dari 3 sumber sepakat), bukan kuota, supaya gangguan nyata tidak pernah ditahan;
  5 pelanggan atau lebih bersamaan digabung jadi satu pesan; verifikasi maksimal 8 pelanggan per pemeriksaan.
- Status disimpan di `/opt/data/noc_notify.json` (lock `noc_notify.lock`), jadi restart tidak mengirim ulang.

## Grup dan komunitas pelanggan

Bot (nomor yang sudah digabungkan ke grup/komunitas) bisa mengirim pemberitahuan ke grup. **Hanya nomor penerima
terdaftar** (3 nomor) yang boleh `/grup` dan `/kirim`; nomor lain ditolak. Grup harus **didaftarkan dulu**, tidak ada
kirim ke grup sembarang. Pesan ke grup **tidak memuat nama, PPPoE, atau redaman pelanggan** (dibaca banyak orang).

- `/grup` daftar grup terdaftar + jalur + status otomatis · `/grup cari [kata]` grup/komunitas tempat bot berada
  · `/grup tambah (nama) [semua|manual|olt X|pon N]` (jalur bawaan `manual` = tidak pernah otomatis) · `/grup atur ...`
  (ubah jalur) · `/grup hapus (nama|no)` · `/grup otomatis hidup|mati|cek`.
- Komunitas: yang didaftarkan adalah **grup pengumumannya** (induk komunitas tidak bisa dikirimi). Bot harus
  **admin** bila grup hanya-admin-yang-bisa-kirim; bila bukan, kirim ditolak dengan penjelasan.
- **Kirim manual, langsung terkirim tanpa verifikasi**: `/kirim <semua|nama|nomor|pon N|olt X> [gangguan|pulih|pemeliharaan|info] <isi>`.
  Tanpa kata template = `info` ("Informasi dari Tim NOC"), cocok untuk pesan dari tim NOC pusat.
- **Template surat pelanggan** (`gangguan` / `pulih`, juga `open` / `close`): surat "Pelanggan Yth." dengan
  kolom Down time, Up time, Problem, Impact, RC, Status. **Judul menyebut jenis gangguannya** supaya pelanggan tahu isinya sebelum
  membuka: *Gangguan Internet: Kabel Utama*, *Internet Sudah Normal Kembali: Kabel Utama* (sengaja tanpa istilah teknis seperti Open/Close). Isian dipisah `|`:
  `/kirim semua gangguan Kabel Utama | Kabel utama Loss Puts, posisi pasti di (lokasi) | rc: ... | impact: ... | down: ... | up: ... | status: ...`
  (bagian pertama tanpa label = judul, berikutnya = problem; label `judul|problem|impact|rc|down|up|status` boleh dipakai
  sendiri-sendiri). Bawaan: Down time = sekarang (WIB), Impact "Internet tidak bisa digunakan", RC "Link dalam proses penelusuran
  gangguan oleh team terkait", Status Down; untuk `pulih` Up time = sekarang, Status Up. Penutup surat (`_SIGN` di plugin): "PT. Net Synergy Inovate". Bahasa biasa juga bisa:
  _kirim notifikasi ke grup Komunitas gangguan PON 4 terputus_. Jeda 2 detik antar grup; tiap kirim tercatat
  (`noc_groups.json`, 30 terakhir) dan dibalas ringkasan terkirim/gagal beserta isi pesan.
- **Reply**: reply sebuah pesan lalu ketik `kirim` = isi pesan yang di-reply dikirim **apa adanya** ke semua grup terdaftar.
  `kirim (nama grup)` ke satu grup (nama boleh beberapa kata, mis. `kirim TES NOTIF`); `kirim (nama grup) gangguan Kabel Utama`
  memakai surat gangguan dengan pesan yang di-reply sebagai *Problem*; teks tambahan (`kirim (grup) Mohon dibaca`) dikirim
  di atas pesan yang di-reply. **Pesan bot sendiri tidak diteruskan** (memuat nama, PPPoE, redaman pelanggan), dan pesan tanpa
  teks (gambar/berkas) belum didukung. Reply tanpa kata `kirim` tetap sampai ke model Hermes beserta kutipannya, jadi pertanyaan
  seperti "ini maksudnya apa?" dijawab dengan konteks pesan itu.
- **Reply singkat ke surat gangguan** (WhatsApp dan Telegram): reply surat gangguan atau pesan *Notifikasi terkirim*-nya dengan
  `sudah pulih` (boleh diikuti keterangan: `sudah pulih kabel sudah disambung` menjadi RC) = surat *Internet Sudah Normal Kembali* ke
  grup yang sama, memakai judul, problem, dan Down time surat gangguan tadi; `update teknisi sudah di lokasi` = surat gangguan dengan
  RC baru, gangguan tetap terbuka. Gangguan dikenali dari catatan kirim (`noc_groups.json`: `log[].f/jids/open`) atau, bila tidak ada
  (mis. surat dikirim sebelum catatan ada), **dibaca langsung dari isi pesan yang di-reply**: judul, Down time, Problem, dan nama grup
  pada baris *Ke N grup:* (tahan terhadap label tebal maupun miring). Sudah pernah dikabari pulih, pesan itu surat pulih, atau bukan surat = tidak ada yang dikirim. Kalimat berakhiran `?` diabaikan. Pesan otomatis
  (pemberitahuan terverifikasi) tidak termasuk; pulihnya otomatis.
- **Reply singkat ke pesan APA PUN** (bukan hanya surat; WhatsApp dan Telegram): reply sebuah pesan dengan kata maksud <= 4 kata
  (`cek`, `redaman`, `wifi`, `ping`, `riwayat`, `tagihan`, `diagnosa`, `sudah online belum?`, ...) = perintah NOC itu dijalankan untuk
  **pelanggan yang disebut di pesan yang di-reply** (nama atau PPPoE; mis. reply notifikasi *pelanggan offline* dengan `redaman`), atau untuk
  **PON** yang disebut (`cek` di pesan "PON 4 bermasalah" = `/pon 4`). Maksudnya diurai mesin bahasa biasa yang sama dengan chat tanpa `/`
  (`_natural_cust`), jadi tidak ada aturan ganda. Pesan berisi beberapa pelanggan: bot bertanya yang mana. Bukan maksud NOC: diteruskan
  ke model beserta kutipannya seperti biasa. `/wifi` tetap dibatasi `NOC_WIFI_USERS`.
- Catatan tampilan: balasan DM lewat Hermes mengubah `*tebal*` menjadi miring; karena itu isi surat di pesan konfirmasi ditulis `**tebal**`.
  Surat yang dikirim ke grup langsung ke bridge dan tetap tebal.
- **Otomatis, hanya bila terverifikasi** (`/grup otomatis hidup`; mati bawaan; saat dihidupkan gangguan yang sudah
  berlangsung tidak diumumkan). Pemeriksaan tiap 15 detik, diumumkan setelah terlihat ≥ 4 kali dan ≥ 2 menit:
  - **PON**: ≥ 3 ONU offline dan ≥ separuh ONU port itu, data OLT segar (≤ 5 menit), dan ≥ 80% sesi PPPoE MikroTik
    pelanggannya tidak aktif (dua sumber sepakat). Hanya ke grup berjalur PON itu, OLT-nya, atau `semua`.
  - **OLT**: semua port PON-nya (≥ 2) terkena, diumumkan sekali sebagai OLT, bukan per PON.
  - **Server/jaringan pusat**: ONU masih hidup tetapi sesi PPPoE hilang massal (≥ 10 pelanggan dan ≥ 40% dari yang
    ONU-nya hidup). Ke semua grup yang tidak `manual`.
  - Pesan otomatis memakai surat gangguan (Down time = saat pertama terlihat) dan surat pulih yang sama.
  - Pulih: kabar pulih ke grup yang sama setelah 3 pemeriksaan berturut-turut bersih. Maksimal 10 pesan per jam,
    gagal kirim dicoba ulang maksimal 5 kali. Tiap pengiriman otomatis disalin ke 3 nomor. Data NOC tidak
    terjangkau = tidak ada yang diumumkan. `/grup otomatis cek` = pratinjau yang akan dikirim, tanpa kirim.
- Bot di dalam grup **tidak menjawab** anggota grup: `WHATSAPP_GROUP_POLICY=disabled` di `.env`
  (`GATEWAY_ALLOW_ALL_USERS=true` tanpa ini membuat anggota grup bisa memberi perintah ke bot).
- Bridge perlu endpoint `GET /groups`: `docker/hermes-noc/patch_bridge_groups.py` (cadangan `bridge.js.bak-groups`,
  **terapkan ulang bila Hermes memperbarui `bridge.js`**).

## Menu tombol Telegram

Bot Telegram yang sama dengan Hermes (`TELEGRAM_BOT_TOKEN`). Ketik `/menu` (atau `/start`) di chat pribadi. **Semua lewat tombol**, data dan
fungsinya sama dengan WhatsApp: ringkasan, alert, offline, sinyal lemah, router, OLT & PON, cek PON, cek pelanggan (diminta ketik nama),
tunggakan, isolir, koneksi, notifikasi WhatsApp (hidup/mati/pratinjau), kelola grup (tambah, ubah jalur, hapus, otomatis, cek gangguan
terverifikasi), dan **kirim notifikasi ke grup**: jenis (gangguan, pulih, pemeliharaan, info) → pilih grup (bisa banyak) → ketik judul dan
problem → pratinjau dengan tombol ubah per kolom → *Kirim sekarang*. Reply sebuah pesan lalu ketik `kirim` membuka alur yang sama dengan isi
pesan itu. **Fitur premium Telegram** (tidak ada padanannya di WhatsApp): (1) *salinan notifikasi* gangguan/pemulihan ke Telegram dengan tombol per
pelanggan (🧭 Penyebab, 📶 Redaman, 🏓 Ping) dan tetap terkirim walau WhatsApp putus; (2) *Panel langsung*: satu pesan status yang diubah
sendiri tiap menit selama 15 menit (tombol Perbarui); (3) *Ekspor offline (CSV)* sebagai berkas; (4) submenu *Pelanggan* (cek, penyebab,
redaman, tagihan, ping, WiFi, riwayat, diagnosa, perangkat, paket); (5) *Tanya Hermes* meneruskan pertanyaan langsung ke model; (6) pratinjau
dan tombol ubah per kolom sebelum kirim ke grup. Semua fungsi WhatsApp tetap bisa lewat teks biasa, reply, dan perintah `/`.
Hanya pengguna di `NOC_TG_USERS` (bawaan `NOC_ALERT_TELEGRAM_CHAT`) dan hanya di chat pribadi; tombol dari pengguna lain
ditolak. Penangan tombol (`noc:*`) dipasang ke aplikasi Telegram milik Hermes oleh thread pemantau tiap 15 detik (aman diulang; ikut
terpasang ulang bila Telegram tersambung kembali); bergantung pada struktur internal Hermes (`gateway.run._gateway_runner_ref`, adapter
`_app`), jadi periksa lagi setelah Hermes diperbarui. **Keamanan**: tanpa `TELEGRAM_ALLOWED_USERS`, bot Telegram menerima semua orang
(`GATEWAY_ALLOW_ALL_USERS=true`); sebaiknya isi `TELEGRAM_ALLOWED_USERS` dengan ID Telegram Anda.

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
- Pemberitahuan otomatis ke grup belum pernah diuji dengan gangguan nyata (diuji dengan data simulasi; tidak ada
  pesan uji ke grup sungguhan). Ambang PON/OLT/server dipilih konservatif; sesuaikan bila terlalu sering atau jarang.
  Jalur `pon N` tanpa `olt X` berlaku untuk PON bernomor sama di OLT mana pun. Gangguan upstream yang tidak
  membuat sesi PPPoE hilang massal (mis. hanya lambat) tidak terdeteksi otomatis; kirim manual saja.
