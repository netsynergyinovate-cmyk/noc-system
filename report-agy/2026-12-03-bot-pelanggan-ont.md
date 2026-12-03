# Bot pelanggan: data modem lengkap + gaya sopan (2026-12-03)

## Masalah
Bot WA "CS NET.SI HERMES" menjawab data trafik dan perangkat terhubung "tidak tampil di layar saya": konteks model hanya berisi
status online, redaman, dan tagihan.

## Perubahan
- **Menu pelanggan baru** (`src/lib/bot/engine.ts`): 5 Info modem, 6 Perangkat terhubung, 7 Pemakaian. Kelola nomor pindah ke 8
  (hanya nomor utama). Anggota keluarga juga bisa membaca 5-7.
- **Info modem**: model, firmware, SN, uptime, WAN + IP, RX/TX, suhu, CPU, SSID + jumlah klien, port LAN, jam laporan.
  Modem diminta melapor ulang dulu (`refreshCpeRealtime`, ±15 dtk); gagal = laporan terakhir, ditulis jujur.
- **Perangkat terhubung**: host aktif (nama, IP, WiFi/LAN), maks 15 baris.
- **Pemakaian**: laju sekarang (queue router) + hari ini/7 hari/bulan ini dari `customer_traffic_samples`, ditandai perkiraan.
- **Jawaban model**: konteks kini memuat detail modem (cache GenieACS), daftar perangkat, dan pemakaian.
- **Sopan santun**: sapaan sesuai jam di awal obrolan (belum ada balasan bot 3 jam), penutup ramah, `soul.md` diberi aturan basa-basi.
- Pemetaan GenieACS -> data bot di `src/lib/bot/ont.ts` (tanpa sandi/ACS).

## Hak pelanggan ke ONT (keputusan pemilik)
WiFi + restart + blokir. **Blokir per perangkat belum dibuat**:
- parameter blokir di 58 ONT produksi berbeda per vendor:
  - FD511GW (29 unit): `MACFilterManagement`;
  - GM220-S (6 unit): `X_CT-COM_Security.MacFilter`;
  - ZL-2113X (19), F609, HG8245H: tidak punya daftar MAC sama sekali (hanya `MACAddressControlEnabled`);
- salah tulis bisa memutus semua perangkat pelanggan.

Untuk sekarang, permintaan "blokir" dijawab dengan daftar perangkat dan tawaran ganti sandi WiFi. Langkah lanjut: uji tulis di
satu unit FD511GW dan satu GM220-S milik sendiri.

## Bukti uji
- `node --test tests/bot*.test.mjs tests/diagnostic-sources.test.mjs`: 59/59 lulus.
  Tambah 4 tes: menu 5/6/7, blokir, modem tak terbaca, tamu, konteks model, sapaan.
- `npm run typecheck`, `npx eslint` (0 error), `npm run build`: sukses.
- `python integrations/hermes/tests/test_bot_admin.py`: admin ok.
- Format diuji pada data GenieACS asli (hanya baca) untuk FD511GW dan ZL-2113X: model, firmware, uptime, RX/TX, suhu, CPU,
  SSID, dan perangkat tampil benar.

## Deploy
App (merge -> image -> Coolify) + salin `integrations/hermes/bot-pelanggan/soul.md` ke `/opt/data/plugins/bot-pelanggan`, lalu restart Hermes.

## Revisi: sapaan bervariasi (2026-12-04)
Sapaan tidak lagi satu template. `opener()` di `engine.ts` memilih dari 4 varian per waktu (pagi/siang/sore/malam):
- pilihan ditentukan nomor pengirim + jam WIB (`seedOf`), jadi tiap pelanggan dan tiap jam berbeda, tapi stabil dalam satu jam;
- tambahan hari sesekali: Jumat berkah, awal pekan, akhir pekan;
- pelanggan yang sudah chat hari ini disapa "halo lagi";
- penutup juga 4 varian (`closing`).

Menu ikut memakai sapaan yang sama, dan `soul.md` meminta model memvariasikan sapaan.
Tes: 40 nomor menghasilkan ≥3 variasi per waktu, semuanya menyebut waktunya dengan benar, dan tanpa tanda tanya.
Hasil: 48/48 tes bot lulus, build sukses.

## Revisi: hemat model (2026-12-04)
Yang sekarang dijawab rule, bukan model:
- basa-basi murni ("apa kabar", "maaf ganggu", "lagi sibuk gak"), dengan beberapa variasi jawaban;
- tawa ("wkwk", "hehe"): tidak dibalas;
- pertanyaan data modem/perangkat/pemakaian walau berbentuk kalimat tanya ("apakah pemakaian saya besar").

Yang tetap ke model: keluhan yang perlu penjelasan ("kenapa lemot padahal yang konek sedikit"), cerita panjang, dan
pertanyaan yang tidak dikenali.
Tes: 49/49 lulus, build sukses.
