# Bot WhatsApp pelanggan (Hermes Agent + NOC)

Hybrid sesuai PRD `bot pelanggan.md`: pesan rutin dijawab **rule engine NOC** (cepat, pasti, gratis);
pesan yang tidak dikenali atau panjang/rumit dijawab **model utama Hermes** (di server:
`ag/gemini-4-hydrogen-medium` lewat 9router) dengan konteks data pelanggan pengirim itu saja.

Bot ini menumpang di Hermes + nomor WhatsApp yang sama dengan asisten operator NOC (plugin `noc`),
tanpa pairing ulang:

```
DM WhatsApp ─► Hermes gateway ─► plugin bot-pelanggan (pre_gateway_dispatch, sebelum auth/agent)
   operator (WHATSAPP_ALLOWED_USERS) ─► lolos ─► plugin noc + agent (seperti sebelumnya)
   grup                              ─► lolos (tidak disentuh)
   NOC_BOT_IGNORE                    ─► diam
   pelanggan / calon pelanggan       ─► skip, lalu task async ─► POST /api/bot/inbound (NOC)
        reply ─► dibalas langsung      mute ─► diam      llm ─► model dipanggil plugin, TANPA tools
```

Pelanggan tidak pernah sampai ke agent, jadi tidak pernah menyentuh tool `terminal`/`file` milik
operator. Folder plugin sengaja bernama `bot-pelanggan` (< `noc`): Hermes memuat plugin urut abjad
dan hook pertama yang mengembalikan aksi menang.

| Fitur (PRD) | Status |
| --- | --- |
| Layer 1 whitelist & human takeover (FR-09) | `NOC_BOT_IGNORE`; dengan `WHATSAPP_FORWARD_OWNER_MESSAGES=true`, petugas yang membalas dari HP bot → bot diam, aktif lagi bila petugas tidak membalas 5 menit (bergeser tiap balasan; butuh `patches/patch_whatsapp_owner_forward.py`); `BOT ON` |
| Layer 2 kamus sinonim berbobot | `src/lib/bot/engine.ts` (`DICTIONARY`) |
| Layer 3 state machine, timeout 10 menit, `BATAL` | ya |
| Layer 4 fallback | model (bukan menu strike); `0`/`ADMIN` = eskalasi + bot diam 60 menit |
| FR-01 cek tagihan | data RunsNet (`runsnet_invoices`) |
| FR-02 ganti SSID/sandi | GenieACS, WLAN 1 + WLAN 5 (best-effort) |
| FR-04 cek gangguan | status online + redaman dari NOC; offline/kritis → notifikasi admin |
| FR-05 restart modem | GenieACS, maks 1x / 5 menit / pelanggan |
| Info modem (menu 5) | GenieACS (`getCpeDetail`, dibaca ulang dulu lewat `refreshCpeRealtime` ±15 dtk): model, firmware, SN, uptime, WAN/IP, RX/TX, suhu, CPU, SSID + jumlah klien, port LAN. Tanpa sandi/ACS (`src/lib/bot/ont.ts`) |
| Perangkat terhubung (menu 6) | host aktif modem (nama, IP, WiFi/LAN). **Blokir per perangkat belum ada**: model di lapangan (FD511GW `MACFilterManagement`, GM220-S `X_CT-COM_Security.MacFilter`, ZL-2113X/F609/HG8245H tanpa daftar MAC) beda-beda dan belum diuji di unit nyata; bot mengarahkan ke ganti sandi WiFi |
| Pemakaian (menu 7) | laju sekarang dari queue `<pppoe-USER>` router + total hari ini/7 hari/bulan ini dari `customer_traffic_samples` (perkiraan) |
| Jawaban model | konteks memuat detail modem (cache GenieACS, tanpa baca ulang) + pemakaian, jadi model tidak lagi bilang "data tidak tampil" |
| Bukti transfer (foto) | plugin membaca gambar dengan Gemini (`GOOGLE_API_KEY`, `NOC_BOT_VISION_MODEL`, bawaan `gemini-flash-lite-latest`, coba ulang sekali bila 503/429) → `POST /api/bot/payment-proof`. NOC (`src/lib/bot/payment-proof.ts`) mengecek: struk berhasil, penerima = rekening bank di Metode bayar (nama + 4 digit akhir), nominal = tagihan tertua (bisa beberapa bulan), transfer ≤ 7 hari, no. transaksi & gambar belum pernah dipakai (`bot_payment_claims`). Lolos → bukti lunas (`wa_receipts` kind `transfer`) diantrekan ke `wa_outbox` + petugas diminta mencatat di RunsNet; gagal → petugas. Nomor belum terdaftar → ditanya nama pendaftaran WiFi / ID pelanggan (3x), dicocokkan ke `customers`/`runsnet_customers` (nama kembar disaring dengan nominal), nomornya masuk daftar Verifikasi nomor. Gambar bukan struk → alur pesan biasa |
| FR-06 pasang baru | nama, alamat, paket → notifikasi admin (belum ada tabel registrasi) |
| FR-10 multi-nomor (maks 3) | tanpa PIN: pendaftar pertama = nomor utama (admin diberi tahu); nomor ke-2/3 aktif setelah nomor utama balas `IZINKAN <nomor>` (24 jam); 3x salah ID = kunci 30 menit |
| FR-03, FR-07, FR-08 tempo/relokasi/upgrade, tiket | **belum** |

## 1. Sisi NOC (Coolify)

1. Merge ke `noc-system-main`: GitHub Actions membangun image, `migrator` menerapkan migrasi 0049
   (`bot_pins`, `bot_phones`, `bot_sessions`), lalu Coolify men-deploy.
2. Env app di Coolify (opsional tapi disarankan, teks resmi yang dipakai bot dan model, `\n` = baris baru):
   `BOT_BRAND`, `BOT_PAYMENT_INFO`, `BOT_PACKAGE_INFO`.
3. API key **scope tulis** milik akun ber-izin `cpe:manage` (bot mengganti WiFi & restart modem).
4. Pelanggan mendaftar sendiri dengan ID (username PPPoE tanpa `@domain`). Admin meninjau dan
   menghapus nomor yang salah di `/app/pelanggan/<id>` → kartu **Bot WhatsApp**.

## 2. Sisi Hermes (kontainer `hermes-agent`, HERMES_HOME `/opt/data`)

```bash
# salin plugin ke volume Hermes
docker cp integrations/hermes/bot-pelanggan <hermes>:/opt/data/plugins/
# /opt/data/config.yaml: plugins.enabled tambahkan `bot-pelanggan`
# /opt/data/.env:
NOC_BOT_API_KEY=noc_...          # opsional; bawaan NOC_API_KEY (harus read-write + cpe:manage)
NOC_BOT_ADMIN_CHAT=628xxx        # atau ID grup ...@g.us; bawaan WHATSAPP_HOME_CHANNEL
NOC_BOT_IGNORE=628xxx,628yyy     # nomor pribadi/vendor yang tidak boleh dibalas bot
# NOC_BOT_URL bawaan = NOC_API_URL; model bawaan = model utama Hermes (NOC_BOT_LLM_* untuk mengganti)
docker restart <hermes>
```

Persona model pelanggan ada di `bot-pelanggan/soul.md` (bukan `/opt/data/SOUL.md` milik operator).

## 3. Uji cepat (dari nomor yang BUKAN operator)

- `halo` → menu tamu; `tagihan` → diminta DAFTAR NOMOR.
- `DAFTAR NOMOR` → ID → nomor pertama jadi utama; nomor berikutnya menunggu `IZINKAN` dari nomor utama.
- `tagihan`, `gangguan`, `wifi`, `restart` → dijawab rule (tanpa biaya model).
- Kalimat bebas/panjang → dijawab model, memakai data akun pengirim.

## Invoice PNG (pengingat H-3 & bukti lunas)

- NOC memutuskan apa yang dikirim (`GET /api/bot/invoices/notices`), dari `runsnet_invoices`/`runsnet_payments`:
  - **Pengingat**: invoice belum lunas yang jatuh tempo hari ini s.d. 3 hari lagi (WIB), pelanggan RunsNet Active/Isolir.
  - **Bukti lunas**: invoice yang pembayarannya tercatat di RunsNet ≤ 2 hari terakhir. Bukan dari pengakuan pelanggan:
    *SUDAH BAYAR* tetap diteruskan ke petugas, bukti lunas terkirim setelah petugas mencatat pembayaran di RunsNet.
  - Hanya jam 08.00–20.00 WIB. Sekali per (invoice, jenis, nomor), dicatat di `bot_invoice_notices`.
- Tujuan: nomor kontak dari detail RunsNet (`runsnet_customers.phone`, diisi sinkron RunsNet) + nomor DAFTAR NOMOR.
- Gambar: `GET /api/bot/invoices/{kode}/image` (PNG 900×1120, `next/og`, logo `src/lib/bot/assets/logo.png`, font Geist OFL).
  Nama ISP = `BOT_BRAND`, cara bayar = `BOT_PAYMENT_INFO` (env app di Coolify; baris dipisah `\n`, maks 5 baris; kosong = "ketik ADMIN").
- Tanda tangan CS = QR berisi `<INVOICE_PUBLIC_URL>/verifikasi/<kode>.<HMAC>` (rahasia `BETTER_AUTH_SECRET`). Halaman itu publik:
  "Invoice asli" + status LUNAS/BELUM LUNAS dibaca saat dipindai (nama disamarkan); tanda tangan salah = "Invoice tidak dikenali".
  **`INVOICE_PUBLIC_URL` wajib domain yang bisa dibuka dari HP pelanggan**; kosong = `BETTER_AUTH_URL` (IP privat, tidak terbuka dari luar).
- Siklus tagihan dari tanggal aktif RunsNet (`billingCycle`): aktif 12 Jan -> jatuh tempo 12 tiap bulan, bayar pertama 12 Feb
  untuk periode 12 Jan s.d. 11 Feb. Tanpa `active_date` = tanggal RunsNet. Pengingat H-3 ikut jatuh tempo ini (bisa beda dari RunsNet).
- Warna status: belum lunas = merah (latar merah muda, watermark, cap putus-putus + jatuh tempo), lunas = hijau (latar, watermark, cap LUNAS + tanggal bayar). Kotak tanda tangan pelanggan: belum bayar = "BELUM LUNAS", lunas = cap LUNAS + tanggal bayar.
- Plugin `bot-pelanggan` mengantar tiap 10 menit lewat bridge `/send-media`, jeda 8 dtk antar-pesan, maks 40 per siklus.
  **Mati secara bawaan**: aktifkan dengan `NOC_BOT_INVOICE=on` di `/opt/data/.env` Hermes lalu restart gateway.
- Keterangan invoice ikut masuk riwayat chat, jadi balasan pelanggan ("sudah ya", "berapa?") dipahami konteksnya.

## Aplikasi Kasir (pengganti Watbiz)

Aplikasi luar mengirim dan menerima WhatsApp lewat nomor Hermes yang sama. Nyalakan di Hermes `/opt/data/.env`:
`NOC_KASIR=on` (lalu restart gateway). Di NOC buat API key **read-write** milik akun ber-izin `billing:manage`
(admin/developer) di `/app/api-key`, lalu pakai `Authorization: Bearer noc_...`.

| Aksi | Request | Jawaban |
| --- | --- | --- |
| Kirim teks | `POST /api/v1/wa/messages` `{"to":"0812...","text":"Terima kasih","ref":"NOTA-12"}` | `202 {"data":{"id","to","status":"pending",...}}` |
| Kirim gambar/PDF | `POST /api/v1/wa/messages` `{"to":"0812...","text":"caption","media":{"base64":"<tanpa data:>","mime":"image/png","fileName":"nota.png"}}` | sama; mime `image/jpeg|png|webp`, `application/pdf`, maks 5 MB |
| Status | `GET /api/v1/wa/messages/{id}` | `status` `pending` / `sent` / `failed` (+ `error`) |
| Pesan masuk | `GET /api/v1/wa/inbox?after=<next terakhir>&limit=50` | `{"data":[{"id","phone","name","text","hasMedia","mediaMime","receivedAt"}],"next"}` |
| Media masuk | `GET /api/v1/wa/inbox/{id}/media` | file biner (gambar bukti transfer, dll.) |

- Hermes mengambil antrean tiap 10 detik (`/api/bot/outbox`), jeda 2 detik antar-pesan. Bridge belum tersambung =
  ditunda tanpa dihitung gagal; gagal lain dicoba sampai 3 kali lalu `failed`. Timeout bisa membuat pesan dobel.
- Pesan masuk = salinan SEMUA DM non-operator (pelanggan ISP juga), teks + media pertama ≤ 5 MB. Bot pelanggan tetap
  menjawab seperti biasa; Kasir hanya membaca. Kasir menyimpan `next` dan mengirimnya lagi sebagai `after`.
- Tabel `wa_outbox` (media dibuang setelah final) dan `wa_inbox` (belum ada pembersihan otomatis).

## Batasan

- Nomor operator tidak bisa mencoba alur pelanggan (selalu ke agent operator); uji pakai nomor lain.
- Riwayat obrolan model disimpan di memori proses (6 giliran, 30 menit), hilang saat Hermes restart.
- TAMBAH/HAPUS nomor memakai format 62; nomor luar negeri hanya lewat DAFTAR NOMOR.
- Notifikasi admin hanya teks ke `NOC_BOT_ADMIN_CHAT`; belum ada tabel tiket.

## Menu Telegram pemilik (NOC_TG_USERS / NOC_ALERT_TELEGRAM_CHAT, chat pribadi)

- `/operator` — daftar nomor operator WhatsApp; `/operator tambah 08xxx`, `/operator hapus 08xxx`
  (menyimpan `WHATSAPP_ALLOWED_USERS` di `.env` Hermes dan berlaku seketika; operator terakhir tidak bisa dihapus).
  Nomor yang dihapus dilayani sebagai pelanggan/tamu, cara mudah menguji alur pelanggan.
- **💬 Sesi admin** (⚙️ Pengaturan) — chat yang sedang ditangani petugas: tombol **✅ Tutup sesi** (bot aktif
  lagi, pelanggan diberi tahu lewat WA) dan **⏸ Ambil alih nomor** (bot diam 60 menit), lewat `GET/POST /api/bot/sessions`.
- `/nomorbot <ID>` — nomor terhubung ke pelanggan; `/nomorbot tambah <ID> 08xxx` (langsung, tanpa izin nomor utama);
  `/nomorbot hapus 08xxx` (lewat `GET/POST/DELETE /api/bot/phones`).
- **🧾 Struk terkirim** (⚙️ Pengaturan) — 10 struk Kasir terbaru yang dikirim NOC (nama, ID, nominal, nomor, tautan
  verifikasi) + tombol **🔁 Kirim ulang** (teks + gambar ke nomor yang sama), lewat `GET/POST /api/bot/receipts`.
  Butuh API key plugin milik akun ber-izin `billing:manage`. Kirim ulang tanpa alamat/telepon perusahaan (tidak disimpan).
- **🔎 Verifikasi nomor** (⚙️ Pengaturan) — satu per satu pelanggan tanpa nomor bot yang punya nomor HP di RunsNet
  (`GET /api/bot/phones/candidates`; Terminate & nomor yang sudah dipakai akun lain dilewati): **✅ Hubungkan**
  (jadi nomor utama), **⏭ Lewati** (diingat sampai Hermes restart), atau **➕ Tambah nomor ke** (ketik nomor lain).
  Struk bisa digeser per 10 (**▶️ Struk lebih lama**).

## Menu Telegram admin (`bot-pelanggan/admin.py`)

Di ⚙️ Pengaturan pemilik, plus menu sendiri untuk teknisi/kasir (chat pribadi; semua pesan mereka ditangani plugin,
tidak pernah sampai ke agent):

| Menu | Isi | Peran |
|---|---|---|
| 🖥 Server | host (beban, RAM, disk) + container, NOC `/api/health`, WA/Telegram (`gateway_state.json`), antrean WA 24 jam (`/api/bot/outbox/stats`), 📜 log tersensor, ⚡ aksi | pemilik, teknisi |
| 🩺 Diagnosa | fakta di atas + log app/hermes → model (tanpa tools) memilih aksi HANYA dari daftar putih → tombol **✅ Setujui** | pemilik, teknisi |
| 🛠 Pengaturan bot | saklar `NOC_BOT_INVOICE`, `NOC_KASIR`, `NOC_TG_AUTODIAG`, `NOC_TG_REPORT` (disimpan di `.env`, berlaku seketika); brand & jam kirim invoice (`/api/bot/settings`, tabel `bot_settings`); metode bayar (`/api/payment-methods`); ambang alert (`/api/thresholds`, berlaku setelah backend restart) | pemilik |
| 📊 Laporan | kemarin / rekap 7 hari + CSV pembayaran (`/api/bot/report`) | pemilik, kasir |
| 🔍 Cari | pelanggan (nama/ID: online, status isolir efektif, nomor bot, tunggakan) + struk (`/api/bot/search`) | semua |
| 👥 Kelola admin | tambah/hapus teknisi/kasir (`NOC_TG_ADMINS="id:teknisi,id:kasir"`); calon admin kirim `/id` | pemilik |

Aksi daftar putih (`ACTIONS`): restart app/backend/GenieACS, restart gateway Hermes, kirim ulang WA gagal (teknisi
boleh); deploy ulang app & bersihkan image dangling (pemilik saja). Aksi manual minta konfirmasi **✅ Ya, …** (2 menit),
usulan diagnosa jalan sekali setelah **✅ Setujui** (30 menit). Semua aksi, saklar, pengaturan, dan kelola admin
dicatat ke `audit_log` (`POST /api/bot/audit`, aksi `tg_*`, ID Telegram + peran di detail).

Latar (proses gateway): **diagnosa otomatis** tiap 5 menit bila ada masalah (NOC tak menjawab 2 siklus, container
app/backend/postgres/genieacs tidak jalan, disk ≥ 90%, RAM < 300 MB, ≥ 3 pesan WA gagal/24 jam) → ke pemilik & teknisi,
masalah sama maks 1x/3 jam; **laporan pagi** 07.00 WIB ke pemilik & kasir (Senin: rekap 7 hari + CSV). Status di
`/opt/data/noc_tg_admin.json`.

### Panel (`bot-pelanggan/panel.py`)

`/menu`, `/start`, `menu`, atau 🏠 Menu membuka panel dengan **tombol di area keyboard** (bawah kotak ketik). Menekan
tombol mengirim labelnya; bot mengirim layar baru lalu menghapus layar lama dan pesan tombol/ketikan pengguna, jadi chat
hanya berisi layar terbaru. Tombol inline lama (`adm:*`, penangan dipasang lewat `panel.install`) tetap dilayani dengan
mengubah pesan itu di tempat.

| Beranda | Isi | Endpoint | Peran |
|---|---|---|---|
| 🚨 Insiden | alert aktif 5/halaman → detail → ✅ tandai ditangani · 🩺 diagnosa pelanggan · 📣 umumkan gangguan; 📊 laporan jaringan (ringkas, offline, sinyal lemah, router, OLT, koneksi, CSV offline: perintah plugin noc) | `/api/alerts`, `POST /api/alerts/{id}/handle`, `POST /api/anomalies/diagnostics` | pemilik, teknisi (umumkan: pemilik) |
| 👤 Pelanggan | cari → kartu (online, billing efektif, nomor bot, tunggakan) → cek/penyebab/redaman/ping/riwayat (plugin noc), 🩺 diagnosa, 🧾 kirim pengingat, 📱 nomor bot | `/api/bot/search`, `GET /api/bot/customers/{code}/reminder` + gambar invoice | semua (perintah jaringan: pemilik/teknisi; pengingat: pemilik/kasir) |
| 💰 Tagihan | struk terkirim, verifikasi nomor, laporan, tunggakan, isolir | `/api/bot/receipts`, `/api/bot/phones/candidates`, `/api/bot/report` | pemilik, kasir |
| 💬 WhatsApp | status & antrean, 📥 kotak masuk 24 jam → ✍️ balas (bot dijeda 60 menit dulu), sesi admin, operator, nomor bot, notifikasi & grup (alur plugin noc) | `/api/bot/chats`, `/api/bot/sessions`, `/api/bot/history` | pemilik |
| 🖥 Server · ⚙️ Pengaturan | seperti tabel di atas + 🧹 batas simpan chat | agen host, `/api/bot/settings`, … | lihat atas |

**📣 Pengumuman gangguan**: penerima = nomor utama bot pelanggan di router alert itu (`GET /api/bot/recipients?routerId=`),
teks standar bisa diubah, konfirmasi wajib, dikirim di latar dengan jeda 8 detik (maks 150 nomor), maks 1x / 30 menit.

**Chat bersih**: petugas kebersihan (tiap 10 menit) menghapus pesan lebih tua dari `NOC_TG_KEEP_HOURS` (bawaan 12, 1–47)
dengan `deleteMessages` per rentang nomor pesan (nomor pesan chat pribadi berurutan; titik diambil dari pesan masuk,
kiriman plugin ini, dan kiriman plugin noc lewat `_tg_api` yang dibungkus). Panel aktif dan CSV laporan tidak dihapus.
🧹 Bersihkan chat = hapus semua kecuali panel. Batas Telegram: pesan > 48 jam tidak bisa dihapus bot.

### Agen host (`host/noc-admin.py`)

Hermes tidak punya docker.sock. Aksi server lewat SSH ke host dengan forced command: perintah klien hanya dicocokkan
dengan daftar `status | logs <svc> [n] | restart app|backend|genieacs | deploy | prune` (postgres tidak bisa direstart),
keluaran JSON, rahasia di log disensor. Pasang sekali:

```bash
# di host (user anggota grup docker, mis. netsi)
install -m 755 integrations/hermes/host/noc-admin.py ~/.local/bin/noc-admin.py
# di Hermes: kunci khusus agen
docker exec <hermes> ssh-keygen -t ed25519 -N "" -C hermes-noc-admin -f /opt/data/ssh/noc-admin
# di host: tambahkan ke ~/.ssh/authorized_keys (satu baris)
restrict,from="10.0.*.*",command="python3 /home/netsi/.local/bin/noc-admin.py" <isi noc-admin.pub>
# .env Hermes
NOC_HOST_SSH=netsi@<gateway jaringan docker Hermes, mis. 10.0.6.1>
```

Uji tanpa Hermes/NOC: `python integrations/hermes/tests/test_bot_admin.py`.

## Syarat di bridge WhatsApp

`WHATSAPP_DM_POLICY=pairing` wajib: bawaan bridge (`open`) membuang DM dari nomor di luar
`WHATSAPP_ALLOWED_USERS` sebelum sampai ke Hermes. Plugin fail-closed: bila error, DM WhatsApp di-skip,
tidak pernah jatuh ke agent operator.

## Menu Telegram: keyboard di area ketik

Menu plugin `noc` memakai reply keyboard (muncul saat dibutuhkan, tertutup sesudah dipakai); notifikasi
gangguan tetap tombol inline per pelanggan. Menu utama punya **⚙️ Pengaturan** (Operator WA, Nomor bot
pelanggan, Notifikasi WA, Kelola grup); Operator WA & Nomor bot pelanggan ditangani `bot-pelanggan` secara
terpandu (tombol hapus per nomor, tombol tambah lalu ketik nomor, ✖️ Batal).

## Patch di server (bukan kode repo ini; pasang ulang bila image Hermes / plugin noc diganti)

- `patches/patch_whatsapp_bridge_wait.py` — adapter menunggu bridge 60 dtk (bawaan 15 dtk). Root, di kontainer.
- `patches/patch_whatsapp_owner_forward.py` — balasan petugas dari HP bot diteruskan untuk semua chat pelanggan (bawaan: hanya chat operator). Plus `WHATSAPP_FORWARD_OWNER_MESSAGES=true` di `.env`.
- `patches/patch_noc_keyboard.py <path __init__.py plugin noc> write` — keyboard Telegram + tombol Pengaturan.
- `patches/patch_noc_offline_5min.py` — notifikasi pelanggan offline hanya bila putus >= 5 menit (kedipan singkat tidak
  diumumkan/diverifikasi, jadi juga tanpa kabar pulih); durasi pakai jam mulai 60 menit ("1 jam 15 mnt").
- `patches/patch_noc_kesimpulan_tunggal.py` (setelah patch 5 menit) — satu kesimpulan tanpa "atau" dan judul per jenis:
  Loss (OLT LOS / redaman terakhir < -27 dBm), Offline (ONU mati, redaman terakhir normal = modem dicabut), Gangguan
  (ONU online tapi PPPoE putus: isolir / modem hang / PPPoE gagal; jalur bersama PON). Redaman terakhir dicatat notifier
  (`noc_notify.json` kunci `rx`) karena OLT HSGQ mengosongkan Rx saat ONU offline.
- Plugin `noc`: notifikasi "Server NOC tidak terjangkau" baru dikirim bila mati >= 5 menit (`_NOC_DOWN_AFTER_S`).
- `.env` Hermes: `WHATSAPP_DM_POLICY=pairing`, `GATEWAY_ALLOW_ALL_USERS=false`.
- Skill `noc/noc-data-api` + `noc-pelanggan` (`/opt/data/skills`): kunci `NOC_API_KEY` read-write (akun developer), jadi
  model di Telegram/WA pemilik BOLEH menulis (tambah nomor `POST /api/bot/phones`, tangani alert, restart modem, kirim WA)
  setelah menyebut perubahan dan mendapat persetujuan. Aman karena gateway hanya untuk pemilik (`GATEWAY_ALLOW_ALL_USERS=false`)
  dan chat pelanggan dicegat `bot-pelanggan` sebelum sampai ke agen. Catatan lama "read-only" di `memories/MEMORY.md` sudah
  diganti. Backup: `SKILL.md.bak-20261204-001237`, `MEMORY.md.bak-20261204`.
