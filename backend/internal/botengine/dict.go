package botengine

// Kamus/menu/teks diport persis engine.ts (urutan kamus menentukan seri skor).

var dictionary = []struct {
	intent  string
	phrases []phrase
}{
	{"bill", []phrase{{"tagihan", 3}, {"tagian", 3}, {"bayar", 2}, {"pembayaran", 2}, {"bill", 2}, {"tunggakan", 3}, {"invoice", 2}, {"rekening", 1}, {"berapa bayar", 3}, {"jatuh tempo", 2}, {"lunas", 2}, {"isolir", 2}, {"diblokir", 2}}},
	{"outage", []phrase{{"gangguan", 3}, {"los", 3}, {"merah", 2}, {"kedip", 1}, {"putus", 2}, {"mati", 2}, {"tidak ada internet", 3}, {"gak ada internet", 3}, {"ga ada internet", 3}, {"no internet", 3}, {"tidak konek", 3}, {"gak konek", 3}, {"ga konek", 3}, {"lemot", 2}, {"lelet", 2}, {"lambat", 2}, {"offline", 2}, {"error", 1}, {"trouble", 2}, {"putus", 1}, {"kabel", 2}, {"kabelnya", 2}, {"tiang", 2}, {"tiangnya", 2}, {"eksavator", 3}, {"ekskavator", 3}, {"excavator", 3}, {"beko", 3}, {"ranting", 2}, {"pohon", 2}, {"roboh", 2}, {"tumbang", 2}, {"patah", 2}, {"terbakar", 2}, {"tersambar", 2}}},
	{"wifi", []phrase{{"wifi", 1}, {"ganti password", 3}, {"ganti pw", 3}, {"ubah password", 3}, {"ganti sandi", 3}, {"sandi wifi", 3}, {"password wifi", 3}, {"pasword", 2}, {"password", 2}, {"sandi", 2}, {"pw", 1}, {"ssid", 3}, {"nama wifi", 3}, {"ganti wifi", 3}, {"ubah wifi", 3}, {"ganti nama", 2}}},
	{"reboot", []phrase{{"restart", 3}, {"reboot", 3}, {"hidupkan ulang", 3}, {"nyalakan ulang", 3}, {"reset modem", 2}, {"matiin modem", 2}, {"restart modem", 3}}},
	{"package", []phrase{{"paket", 2}, {"harga", 2}, {"tarif", 2}, {"promo", 2}, {"mbps", 2}, {"biaya pasang", 3}, {"biaya", 1}, {"kecepatan", 1}}},
	{"register", []phrase{{"pasang baru", 3}, {"pasang wifi", 3}, {"mau pasang", 3}, {"langganan", 2}, {"berlangganan", 2}, {"pemasangan", 3}, {"pasang", 2}}},
	{"menu", []phrase{{"menu", 3}, {"halo", 1}, {"haloo", 1}, {"hallo", 1}, {"hlo", 1}, {"helo", 1}, {"hai", 1}, {"hi", 1}, {"hello", 1}, {"selamat pagi", 2}, {"selamat siang", 2}, {"selamat sore", 2}, {"selamat malam", 2}, {"pagi", 1}, {"pgi", 1}, {"siang", 1}, {"siank", 1}, {"sore", 1}, {"sre", 1}, {"malam", 1}, {"mlm", 1}, {"permisi", 1}, {"assalamualaikum", 1}, {"asslm", 1}, {"p", 1}, {"min", 1}, {"bantuan", 2}, {"help", 2}}},
	{"human", []phrase{{"admin", 3}, {"cs", 3}, {"operator", 3}, {"manusia", 3}, {"orang asli", 3}, {"customer service", 3}, {"petugas", 3}}},
	{"cancel", []phrase{{"berhenti langganan", 5}, {"berhenti berlangganan", 5}, {"putus langganan", 5}, {"ingin putus", 5}, {"mau putus", 5}, {"minta putus", 5}, {"stop langganan", 5}, {"cabut wifi", 5}, {"cabut langganan", 5}, {"tidak mau langganan", 5}, {"gak mau langganan", 5}, {"putus kontrak", 5}, {"unsubscribe", 5}, {"berhenti", 2}}},
	{"relocate", []phrase{{"pindah rumah", 5}, {"pindah alamat", 5}, {"pindah lokasi", 5}, {"pindah titik", 5}, {"geser modem", 5}, {"pindah modem", 5}, {"relokasi", 5}, {"cabut pasang", 5}}},
	{"upgrade", []phrase{{"naik paket", 5}, {"upgrade", 5}, {"upgrade paket", 5}, {"tambah kecepatan", 5}, {"tambah mbps", 5}, {"turun paket", 5}, {"downgrade", 5}, {"ganti paket", 5}, {"pindah paket", 5}}},
	{"tempo", []phrase{{"minta tempo", 5}, {"tempo bayar", 5}, {"kasih tempo", 5}, {"janji bayar", 5}, {"tunda bayar", 5}, {"minta waktu", 5}, {"bayar nanti", 5}, {"tanggal tua", 5}, {"buka dulu", 5}, {"minta keringanan", 5}}},
	{"paid", []phrase{{"sudah bayar", 5}, {"udah bayar", 5}, {"sudah transfer", 5}, {"udah transfer", 5}, {"bukti transfer", 5}, {"bukti bayar", 5}, {"konfirmasi pembayaran", 5}, {"konfirmasi bayar", 5}, {"sudah lunas", 5}, {"tf", 3}, {"sudah tf", 5}, {"udah tf", 5}, {"barusan tf", 5}}},
	{"ont", []phrase{{"info modem", 5}, {"detail modem", 5}, {"status modem", 4}, {"cek modem", 4}, {"data modem", 4}, {"info ont", 5}, {"detail ont", 5}, {"ont", 3}, {"redaman", 3}, {"suhu modem", 4}, {"uptime", 3}, {"ip modem", 4}, {"ip saya", 3}, {"firmware", 3}, {"tipe modem", 4}, {"merk modem", 4}, {"sinyal fiber", 3}}},
	{"devices", []phrase{{"perangkat terhubung", 5}, {"yang terhubung", 4}, {"yang konek", 4}, {"yang nyambung", 4}, {"siapa yang pakai", 4}, {"siapa saja yang", 4}, {"berapa hp", 4}, {"berapa perangkat", 4}, {"berapa orang", 3}, {"numpang", 4}, {"maling wifi", 5}, {"nyolong", 4}, {"blokir", 5}, {"kick", 4}, {"device", 3}, {"perangkat", 2}}},
	{"usage", []phrase{{"pemakaian", 4}, {"penggunaan", 3}, {"kuota", 4}, {"trafik", 4}, {"traffic", 4}, {"berapa gb", 5}, {"gb", 2}, {"data terpakai", 5}, {"speed sekarang", 4}, {"kecepatan sekarang", 4}, {"bandwidth", 3}, {"pemakaian data", 5}, {"download", 2}, {"upload", 2}}},
	{"thanks", []phrase{{"terima kasih", 3}, {"terimakasih", 3}, {"makasih", 3}, {"thanks", 3}, {"thank you", 3}, {"tq", 2}, {"trims", 3}, {"mksh", 3}}},
}

var customerMenu = [][3]string{
	{"1️⃣ 🧾 *Tagihan*", "cek & rekening bayar", "tagihan"},
	{"2️⃣ 📡 *Gangguan*", "cek koneksi & lapor", "gangguan"},
	{"3️⃣ 📶 *WiFi*", "ganti nama / sandi", "wifi"},
	{"4️⃣ 🔄 *Restart*", "restart modem", "restart"},
	{"5️⃣ 📟 *Info modem*", "status, sinyal, IP", "info modem"},
	{"6️⃣ 📱 *Perangkat*", "cek yang terhubung", "perangkat terhubung"},
	{"7️⃣ 📊 *Pemakaian*", "trafik & data", "pemakaian"},
	{"8️⃣ 👨‍👩‍👧 *Kelola nomor*", "HP keluarga", "list nomor"},
}

var guestMenu = [][3]string{
	{"1️⃣ 📦 *Paket internet*", "harga & kecepatan", "paket"},
	{"2️⃣ 🏠 *Pasang baru*", "daftar pemasangan", "pasang baru"},
	{"3️⃣ 🔗 *Daftar nomor*", "hubungkan nomor pelanggan", "daftar nomor"},
}

var openers = map[string][]string{
	"pagi":  {"Selamat pagi, {k} 🙏", "Selamat pagi, {k}. Semoga aktivitas hari ini berjalan lancar 🙏", "Selamat pagi, {k}. Terima kasih telah menghubungi kami 🙏"},
	"siang": {"Selamat siang, {k} 🙏", "Selamat siang, {k}. Semoga aktivitas hari ini berjalan lancar 🙏", "Selamat siang, {k}. Terima kasih telah menghubungi kami 🙏"},
	"sore":  {"Selamat sore, {k} 🙏", "Selamat sore, {k}. Semoga hari ini menyenangkan 🙏", "Selamat sore, {k}. Terima kasih telah menghubungi kami 🙏"},
	"malam": {"Selamat malam, {k} 🙏", "Selamat malam, {k}. Semoga waktu istirahatnya tenang 🙏", "Selamat malam, {k}. Terima kasih telah menghubungi kami 🙏"},
}

var againOpeners = []string{"Selamat {w} lagi, {k} 🙏 Silakan sampaikan keperluannya.", "Selamat {w}, {k} 🙏 Senang bisa membantu lagi."}

var closings = []string{"Terima kasih telah menggunakan layanan kami 🙏", "Silakan kabari kembali bila ada yang perlu dibantu 🙏"}

var stateHelp = map[string]string{
	"wifi_ssid":      "🙏 Maaf kalau membingungkan, Kak.\nSaat ini kita sedang *mengganti WiFi* 📶\nKetik *nama WiFi baru* yang Kakak mau (contoh: *RumahBudi*), atau ketik *TETAP* kalau namanya tidak diganti.",
	"wifi_pass":      "🙏 Maaf kalau membingungkan, Kak.\nSekarang ketik *sandi WiFi baru*, minimal 8 karakter (contoh: *budi2026*).\nSandi ini nanti dipakai untuk menyambungkan HP/laptop ke WiFi. 🔑",
	"wifi_confirm":   "🙏 Maaf kalau membingungkan, Kak.\nKetik ulang sandi yang sama sekali lagi, supaya tidak ada salah ketik. 🔁",
	"reboot_confirm": "🙏 Maaf kalau membingungkan, Kak.\nModem akan dimatikan lalu dinyalakan lagi otomatis dari sini 🔄, internet putus sebentar (±1-3 menit) lalu normal lagi.\nBalas *YA* untuk lanjut.",
	"bind_id":        "🙏 Maaf kalau membingungkan, Kak.\n*ID pelanggan* ada di nota/tagihan internet Kakak (contoh: *17060001092*). Ketik ID itu di sini ya. 🔗",
	"reg_name":       "🙏 Maaf kalau membingungkan, Kak.\nUntuk daftar pasang baru, ketik *nama lengkap* Kakak dulu ya. 🏠",
	"reg_addr":       "🙏 Maaf kalau membingungkan, Kak.\nKetik *alamat lengkap* lokasi pemasangan, sertakan patokan (mis. dekat masjid). 📍",
	"reg_pkg":        "🙏 Maaf kalau membingungkan, Kak.\nKetik *paket* yang diminati (mis. 20 Mbps). Belum tahu? Ketik *ADMIN* untuk tanya petugas. 📦",
	"reloc_addr":     "🙏 Maaf kalau membingungkan, Kak.\nKetik *alamat baru* lengkap untuk pindah pemasangan, beserta rencana tanggal pindah. 🏠",
	"pkg_change":     "🙏 Maaf kalau membingungkan, Kak.\nKetik *paket baru* yang diinginkan (mis. 30 Mbps). 📦",
	"wifi_choice":    "🙏 Maaf kalau membingungkan, Kak.\nBalas *1* kalau mau ganti nama/sandi WiFi, atau *2* kalau WiFi-nya bermasalah/lemot. 📶",
}
