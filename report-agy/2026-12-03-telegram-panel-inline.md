# Telegram admin: panel inline ringkas, fitur penunjang, chat bersih otomatis

Tanggal: 2026-12-03 · Branch `claude/telegram-admin-invoice` (PR #35, BELUM di-merge atas permintaan pengguna).

## Keputusan pengguna
- "Berganti" = satu pesan panel yang berganti isi; tiap tombol tersambung ke endpoint/penangan nyata.
- Chat lama terhapus otomatis; pengumuman gangguan ikut dibuat (pengguna: "Oke buat").

## Perubahan
Hermes (`bot-pelanggan`):
- `panel.py` (baru): tombol inline `adm:<label>` (label > 60 byte -> hash), penangan dipasang ke aplikasi Telegram
  Hermes (`install`), `editMessageText` di pesan yang ditekan, ketikan menu dihapus, `/menu` = panel baru + pin.
- Beranda ringkas per peran: 🚨 Insiden · 👤 Pelanggan / 💰 Tagihan · 💬 WhatsApp / 🖥 Server · ⚙️ Pengaturan /
  🔄 Segarkan · 🧹 Bersihkan chat. Daftar 5 per halaman (◀️ ▶️), judul jejak "🏠 › …".
- Fitur baru: insiden (tandai ditangani, diagnosa pelanggan Go, pengumuman), kartu pelanggan (perintah plugin noc
  dipanggil langsung, pengingat tagihan), kotak masuk WA + balas, alur notifikasi/grup plugin noc.
- Petugas kebersihan chat (`janitor_cycle`, 10 menit, `NOC_TG_KEEP_HOURS` 1–47 jam, bawaan 12).
- `admin.py`/`__init__.py`: semua layar lama tetap (label sama), kembali ke bagian panel; keyboard balasan diganti
  tombol inline (notifikasi diagnosa & laporan pagi ikut inline).

NOC:
- `GET /api/bot/customers/{code}/reminder` (billing:manage): invoice belum lunas terbaru + nomor (bot dulu) + teks.
- `GET /api/bot/chats` (cpe:manage): chat pelanggan 24 jam + pesan terakhir, menunggu/dijeda.
- `GET /api/bot/recipients?routerId=|odp=` (cpe:manage): nomor utama bot per pelanggan terdampak.
- `/api/bot/search` kini menyertakan `id` pelanggan (untuk diagnosa).

## Bukti uji
- `npm run typecheck` 0 error; `npx eslint` berkas TS yang diubah: 0; `npm run build` exit 0 (route baru terdaftar).
- `node --test` bot-admin, bot-invoice, wa-messages, bot-engine: 49/49 lulus.
- PostgreSQL lokal (migrasi penuh): penerima per router/ODP (satu nomor utama per pelanggan), pengingat memilih invoice
  belum lunas terbaru & nomor bot, `null` bila tak ada tunggakan, kotak masuk hanya 24 jam + flag menunggu/dijeda,
  pencarian mengembalikan `id`.
- `integrations/hermes/tests/test_bot_admin.py` lulus lokal & di Python 3.13.5 container Hermes produksi (salinan /tmp,
  dihapus): penelusuran SEMUA tombol yang bisa dicapai per peran (pemilik/teknisi/kasir) tidak ada yang tanpa penangan,
  callback_data ≤ 64 byte, WhatsApp hanya pemilik, insiden + halaman, tandai ditangani (konfirmasi), diagnosa, pengumuman
  (penerima, ubah teks, konfirmasi, kirim latar, batas 30 menit), kartu & pengingat (kasir boleh, teknisi tidak),
  kotak masuk & balas (bot dijeda dulu), edit di tempat vs panel baru + pin + hapus ketikan, tolak orang asing,
  petugas kebersihan (rentang benar, panel & CSV dilindungi, > 48 jam tidak disentuh, tidak mengulang).

## Batasan
- Pesan > 48 jam & pesan sebelum fitur terpasang tidak bisa dihapus bot (hapus manual sekali).
- Titik pembersihan diambil dari pesan masuk + kiriman plugin; balasan agent Hermes ikut terhapus setelah ada titik
  berikutnya.
- Restart modem dari Telegram tidak dibuat (pemetaan pelanggan→perangkat GenieACS & risiko memutus pelanggan).
- Layar & pilihan panel di memori Hermes: setelah restart, tombol lama menampilkan "kedaluwarsa" -> /menu.
- Tombol laporan jaringan/kartu bergantung pada `COMMANDS` plugin noc di server (cek ulang bila plugin noc diganti).
- Belum: merge, deploy, salin plugin ke Hermes, agen host.

## Revisi: tombol di area keyboard (permintaan pengguna)
- Pengguna menginginkan tombol di keyboard bawah, bukan menempel di pesan. Layar kini dikirim sebagai pesan baru bertombol
  keyboard (`reply_kb`, `is_persistent`), lalu layar lama + pesan tombol/ketikan pengguna dihapus: chat hanya berisi layar
  terbaru. Pin dihapus (pesan layar berganti terus). Tombol inline lama tetap dilayani (diubah di tempat).
- Bukti: `test_bot_admin.py` lulus (keyboard balasan, hapus layar lama & pesan pengguna, Batal selalu ditangkap menu).
- `docker compose build app` lokal (commit 906cb51): sukses.
