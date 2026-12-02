# Alasan putus ONU dari OLT HSGQ (2026-12-02)

## Ringkas
Alert "pelanggan offline" kini memastikan **mati listrik** vs **kabel/konektor** dari laporan OLT,
bukan tebakan. Poller CLI HSGQ membaca riwayat alarm OLT tiap putaran (30 dtk), menyimpan alasan putus
di `olt_onus.last_down_cause`, dan `offlineCauseSQL` memakainya.

| Laporan OLT | `last_down_cause` | `offlineCause` |
|---|---|---|
| `ONU dying gasp` ≤ 5 dtk sebelum `Onu deregister` ONU yang sama | `dying_gasp` | `power` |
| `Onu deregister, Reason:Laser out` tanpa dying gasp | `laser_out` | `fiber` |
| tidak ada event / alasan lain / ONU belum pernah terdaftar | NULL | `onu` (tidak dipastikan) |

## Bukti CLI nyata (OLT-TGLJY-HSGQ-XE08, hanya perintah `show`)
- `show ?` tidak punya `onu ...`/`alarm`; yang memuat alasan putus: `show alarm-history` ("show latest history").
- Format baris: ` 957  [2026/12/02 14:55:48]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 Onu deregister, Reason:Laser out `
  dan ` 959  [2026/12/02 14:55:47]  Info: ONU 2/16 98:c7:a4:5b:c3:c0 ONU dying gasp `.
- Riwayat penuh (1024 entri) lambat dan melewati timeout 10-20 dtk. `show alarm-history keyword deregister`
  (165 ms, 229 baris) dan `keyword dying` (81 ms, 221 baris) cepat: dua perintah ini yang dipakai poller.
- Nomor `history id` diberi ulang pada tiap hasil keyword, jadi event dipasangkan lewat MAC + jam OLT.
- Semua 227 deregister di riwayat beralasan `Laser out`; tidak ada alasan lain yang pernah muncul.
- Pemadaman massal 2 Des 15:49: 63 dari 64 ONU yang deregister mengirim dying gasp 1-2 dtk sebelumnya;
  satu ONU (2/13) tidak. Jadi `laser_out` = cahaya hilang tanpa ONU melapor kehilangan daya; ONU yang
  gagal mengirim dying gasp saat listrik mati akan terbaca `fiber` (1/64 pada data ini).
- `FetchOnus` driver baru dijalankan dari kontainer backend produksi terhadap OLT nyata (80 ONU):
  2/16, 5/10, 5/11 = `dying_gasp`; 5/7, 5/15 = `laser_out`; 7 ONU `Initial` = kosong. Sesuai analisis manual.

## Perubahan
- `drizzle/0052_olt_onu_down_cause.sql`: kolom `last_down_cause` + check (`dying_gasp`, `laser_out`).
- `backend/internal/olt/hsgq_cli_parse.go`: `parseDownCauses` (deregister terakhir per ONU, pasangan
  dying gasp ≤ 5 dtk), `downCauseFor` (hanya putus sesudah Reg-time terakhir, MAC sama, ONU tidak online);
  `parseOnuInfo` kini membaca Reg-time.
- `hsgq_telnet.go`: dua perintah keyword per putaran; gagal dibaca = alasan kosong, putaran tetap jalan.
- `pgwriter.go`: tulis `last_down_cause`, dikosongkan saat ONU online.
- `engine/persist.go` `offlineCauseSQL`: `dying_gasp` → power, `laser_out`/status `los` → fiber.

## Bukti uji
- `go test ./internal/olt/ ./internal/engine/` lulus; tes parser memakai keluaran nyata di atas.
- `npm test`: semua paket Go lulus dengan PostgreSQL sekali pakai, termasuk
  `TestOfflineCauseFromOLTDownCausePostgres` (laser_out→fiber, dying_gasp→power, kosong→onu, los→fiber,
  online→pppoe, nilai asing ditolak check constraint).
- `npm run typecheck` 0 galat, `drizzle-kit check` bersih, `tests/olt-schema.test.mjs` 4/4.
- Test Node lain yang gagal (`src/lib/auth.ts` tidak ada, `drizzle-kit is installed` di worktree) sudah
  gagal sebelum perubahan ini.

## Batas
- Riwayat alarm OLT berisi 1024 entri; ONU yang putusnya sudah tergulung keluar tidak diberi alasan (`onu`).
- Probe sementara dihapus dari server dan repo; tidak ada konfigurasi OLT yang diubah.
