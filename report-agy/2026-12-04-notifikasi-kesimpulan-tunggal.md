# Notifikasi pelanggan putus: akar putus-sambung + kesimpulan tunggal (2026-12-04)

Permintaan pemilik: cari dari mana pelanggan sering putus-sambung; kesimpulan penyebab satu saja (tanpa "atau"):
Loss = kabel putus (redaman), Offline = dicabut (redaman terakhir), sisanya Gangguan; judul notifikasi per jenis.

## Akar putus-sambung (data produksi, router 9f60f173, dibaca GET saja)
1. **Akun isolir berputar login tiap ±10 dtk.** Syslog 3 jam: 2.336 login PPPoE, 2.254 di antaranya
   "could not determine remote address" dari 5 akun saja (17060001798/1720/1103 ±700x, 1796/1559 ±75x). Keempatnya
   isolir, satu Cuti (RunsNet). Urutan: login diterima RADIUS RunsNet (103.167.71.69) → router tidak mendapat alamat
   (`using 10.112.148.x`) → sesi putus ±5 dtk → modem login lagi. Router punya pool `POOL-BRAS-RUNSNET-ISOLIR`
   (172.172.0.0/20) dan profil `BRAS-RUNSNET-ISOLIR`, tetapi pool itu **terpakai 0**: balasan RADIUS untuk akun isolir
   tidak mengarahkan ke profil/pool isolir. Perbaikan ada di RunsNet (atribut Framed-Pool / profil isolir) — tidak
   diubah dari sini. Inilah sebab alert "pppoe" berulang (mis. HENGKI SUGARA 9x, SUGIYANTO 9x).
2. **ONU putus dari OLT** (83 dari 134 alert offline 24 jam): 06:07 WIB 19 pelanggan di PON 1/2/3/4/5 putus
   bersamaan (lintas PON = padam listrik area/serempak), sisanya pelanggan tertentu berulang (mis. DEWI KURNIA 8x,
   Rx -27,45 dBm = lemah).
3. OLT HSGQ tidak mengirim LOS/dying gasp (0 baris di syslog 7 hari) dan mengosongkan Rx saat ONU offline.

## Perubahan (`integrations/hermes/patches/patch_noc_kesimpulan_tunggal.py`, plugin `noc`)
- `_cause_from` memberi satu kesimpulan + `k["cat"]`:
  Loss = OLT LOS, atau redaman terakhir sebelum putus < -27 dBm ("Kabel putus");
  Offline = ONU mati di OLT, redaman terakhir normal ("Modem dicabut");
  Gangguan = ONU online tapi PPPoE putus (akun isolir / modem hang / PPPoE gagal login), atau ≥ 2 ONU lain di PON
  yang sama putus bersamaan ("Jalur bersama PON x putus").
- Redaman terakhir: notifier mencatat Rx setiap ONU online tiap pemeriksaan (`noc_notify.json` kunci `rx`), dipakai
  bila dicatat ≤ 6 jam sebelum putus.
- Judul: "Notifikasi Pelanggan Offline · Pelanggan Loss · Pelanggan Gangguan" (yang ada saja); tiap blok
  "✂️ *Nama* · Pelanggan Loss"; ringkasan massal dihitung per jenis. Teks "atau" di penyebab dari data alert dihapus.

## Bukti uji
- Bagian notifikasi selftest lokal: 27/28 (gagal "NOC mati 3 kali gagal" sudah gagal sebelum patch).
- Selftest lengkap di server (salinan /tmp, data nyata): semua cek baru lulus; FAIL hanya 6 yang sama dengan plugin
  asli (NOC mati 3x, netwatch x3, reply x2).
- `/penyebab` nyata: HENGKI SUGARA & SUGIYANTO → "Akun isolir"; MBAK WEWEN → "Jalur bersama PON 2 putus";
  DEWI KURNIA → belum disimpulkan (sumber belum menjawab).
- Dipasang (cadangan `*.bak-tunggal`), Hermes restart, WA tersambung, 45 ONU tercatat redamannya.

## Batasan
- "Modem dicabut" adalah aturan pemilik: ONU mati dengan redaman normal juga terjadi saat listrik padam.
- Pelanggan yang putus sebelum patch belum punya catatan redaman → "redaman sebelum putus belum tercatat".
- Putus-sambung akun isolir berhenti hanya bila RunsNet memperbaiki balasan RADIUS isolir.
