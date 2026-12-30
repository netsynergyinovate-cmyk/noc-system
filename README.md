# NOC System

Dashboard monitoring jaringan ISP: backend **Go**, frontend **Next.js**, database **PostgreSQL**, dijalankan dengan **Docker**.

> **Status: belum siap jual.**
> Versi jualan sedang disiapkan. Image rilis pembeli belum diterbitkan ke registry privat, lisensi teknis belum terpasang, dan uji tarik image dari mesin kosong pembeli belum lulus. Jangan pakai README ini sebagai janji rilis.

## Fokus monitoring

- Dashboard dan alert jaringan.
- MikroTik: router, PPPoE, trafik.
- OLT/PON/ONU: status dan redaman optik. Driver yang terbukti saat ini HSGQ; driver OLT lain belum dijanjikan.
- Riwayat redaman, SLA dan riwayat gangguan.
- NetFlow, deteksi anomali, peta jaringan, topologi.
- GenieACS/TR-069 untuk modem pelanggan.
- Inventaris dan IPAM, log, cuaca.

Billing **tidak** disertakan sebagai billing mandiri di aplikasi ini. Billing berada di sistem billing pusat yang terpisah; NOC System membaca status billing dari sana bila integrasinya dipasang.

## Instalasi pembeli (target rilis)

Pembeli memasang sendiri di VPS atau server mereka dengan satu perintah dari paket rilis:

```bash
./install.sh https://<alamat-private-server-anda>
```

Perintah itu memasang database, backend, dan frontend sebagai container Docker terpisah.

Catatan jujur: `install.sh` di root repo ini dan alur token setup di bawah **belum terbukti berjalan dari clone repo ini**. Keduanya sudah teruji pada paket versi jualan terpisah di VPS penjual (hapus bersih, reinstall satu perintah, admin pertama dibuat, gerbang perangkat terkunci). Rilis pembeli baru sah sesudah image diterbitkan ke registry privat, digest dipin di paket, dan uji mesin kosong lulus.

## Admin pertama dan gerbang perangkat

Alur versi jualan yang dituju:

1. Installer mencetak tautan setup admin berisi token sekali pakai yang kedaluwarsa paling lama 60 menit.
2. Pembeli membuka tautan itu dan membuat akun admin pertama. Registrasi publik tertutup; setup kedua ditolak.
3. Sesudah login, menu operasional terkunci sampai **MikroTik dan OLT** terdaftar dan terverifikasi di Pengaturan.
4. Sesudah keduanya lengkap, dashboard dan menu monitoring terbuka.

## Keamanan pemasangan

- Aplikasi hanya diikat ke alamat lokal/private server pembeli; backend dan database tidak dibuka ke publik.
- Secret dibuat baru di server pembeli dan tidak disertakan di paket.
- Jangan tempel token, kata sandi, atau `.env` ke chat, issue, atau commit.
- Akses registry image pembeli diberikan per pembeli, bukan token bersama penjual.

## Pengembangan

Backend seluruhnya Go di `backend/`; Next.js hanya tampilan. Panduan kerja repo ada di `AGENTS.md`.

## Lisensi dan akses repo

Versi mendatang direncanakan **proprietari** untuk pembeli berlisensi. Salinan lama yang sudah terunduh di bawah lisensi MIT tetap tunduk pada MIT; lisensi proprietari tidak menarik kembali hak atas salinan lama itu.

Repo ini akan diprivatkan sesudah autentikasi deploy ORI/BACKUP siap, supaya deploy yang berjalan tidak putus. Sampai itu selesai, jangan anggap repo publik ini sebagai kanal distribusi pembeli.

## Yang belum beres sebelum jual

1. Image rilis diterbitkan ke registry privat dan digest dipin di paket pembeli.
2. Uji tarik image dan instalasi satu perintah dari mesin kosong pembeli.
3. Lisensi teknis, mekanisme update/rollback, backup/restore pembeli.
4. Driver OLT selain HSGQ.
5. Guard IO NetFlow selesai dan teruji beban.
