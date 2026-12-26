package botengine

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// --- semantik JS yang dipakai engine.ts ---
func jsSlice(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if n >= len(u) {
		return s
	}
	if n < 0 {
		n = 0
	}
	return string(utf16.Decode(u[:n]))
}
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// jsSpace = kelas \s + trim JS (termasuk U+FEFF, tanpa U+0085 yang
// strings.TrimSpace Go anggap spasi): paritas trim/wordCount engine.ts.
const jsSpaceCutset = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

func jsTrim(s string) string { return strings.Trim(s, jsSpaceCutset) }

func isJSSpace(r rune) bool { return strings.ContainsRune(jsSpaceCutset, r) }

var nonWordRe = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func NormalizeText(text string) string {
	return " " + jsTrim(nonWordRe.ReplaceAllString(strings.ToLower(text), " ")) + " "
}

type phrase struct {
	text   string
	weight int
}

func DetectIntent(text string) string {
	t := NormalizeText(text)
	best, bestScore := "", 0
	for _, e := range dictionary {
		score := 0
		for _, p := range e.phrases {
			if strings.Contains(t, " "+p.text+" ") {
				score += p.weight
			}
		}
		if score > bestScore {
			best, bestScore = e.intent, score
		}
	}
	return best
}

func wordCount(s string) int { return len(strings.FieldsFunc(s, isJSSpace)) }

// toLocaleString("id-ID"): ribuan '.', desimal ','. Pembulatan JS
// half-expand atas nilai double persis (1,25 -> 1,3), bukan half-even
// strconv.FormatFloat (1,25 -> 1,2) — selisih teks shadow gerbang korpus.
func roundHalfExpand(n float64, frac int) string {
	neg := math.Signbit(n)
	// Nilai double persis (20,15 tersimpan 20,1499... -> 20,1 seperti JS),
	// bukan string desimalnya.
	r := new(big.Rat).SetFloat64(math.Abs(n))
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(frac)), nil)
	r.Mul(r, new(big.Rat).SetInt(scale))
	r.Add(r, big.NewRat(1, 2))
	q := new(big.Int).Quo(r.Num(), r.Denom())
	digits := q.String()
	if frac > 0 {
		for len(digits) <= frac {
			digits = "0" + digits
		}
		digits = digits[:len(digits)-frac] + "." + digits[len(digits)-frac:]
	}
	if neg {
		return "-" + digits
	}
	return digits
}

func fmtID(n float64, maxFrac int) string {
	if math.IsNaN(n) {
		return "NaN"
	}
	if math.IsInf(n, 1) {
		return "\u221e"
	}
	if math.IsInf(n, -1) {
		return "-\u221e"
	}
	s := roundHalfExpand(n, maxFrac)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], strings.TrimRight(s[i+1:], "0")
	}
	var b strings.Builder
	for i, c := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if frac != "" {
		b.WriteByte(',')
		b.WriteString(frac)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func rupiah(n float64) string { return "Rp" + fmtID(math.Floor(n+0.5), 0) }

var hardQuestionRe = regexp.MustCompile(` (kenapa|knp|mengapa|kok|gimana|gmn|bagaimana|apakah|kapan|penyebab|sebabnya|maksudnya|bisakah|bolehkah) `)

func IsHardQuestion(text string) bool {
	w := wordCount(text)
	return w > LongMessageWords || (w >= 4 && hardQuestionRe.MatchString(NormalizeText(text)))
}

func Greeting(now time.Time) string {
	h := (now.UTC().Hour() + 7) % 24
	switch {
	case h >= 4 && h < 11:
		return "Selamat pagi"
	case h >= 11 && h < 15:
		return "Selamat siang"
	case h >= 15 && h < 18:
		return "Selamat sore"
	}
	return "Selamat malam"
}

func SeedOf(phone string, now time.Time) uint32 {
	h := uint32(2166136261)
	s := fmt.Sprintf("%s|%d", phone, (now.UnixMilli()+7*3600_000)/3600_000)
	for _, c := range utf16.Encode([]rune(s)) {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

func Opener(now time.Time, seed uint32, name string, again bool) string {
	w := strings.ToLower(Greeting(now)[8:])
	pool := openers[w]
	if again {
		pool = againOpeners
	}
	k := "Bapak/Ibu"
	if name != "" {
		k = "Kak " + name
	}
	base := strings.Replace(strings.Replace(pool[seed%uint32(len(pool))], "{k}", k, 1), "{w}", w, 1)
	wibDay := int(now.Add(7 * time.Hour).UTC().Weekday())
	dayNote := ""
	if !again && (seed>>16)%3 == 0 {
		switch {
		case wibDay == 5:
			dayNote = ". Jumat berkah"
		case wibDay == 0 || wibDay == 6:
			dayNote = ". Selamat berakhir pekan"
		}
	}
	if dayNote != "" {
		return strings.Replace(base, " 🙏", dayNote+" 🙏", 1)
	}
	return base
}

func closing(seed uint32) string { return "\n\n" + closings[(seed>>8)%uint32(len(closings))] }

func menuItems(sender Sender) [][3]string {
	if sender.Kind == "guest" {
		return guestMenu
	}
	if sender.Role == "primary" {
		return customerMenu
	}
	return customerMenu[:len(customerMenu)-1]
}

func menuPick(sender Sender, cmd string) string {
	if len(cmd) != 1 || cmd[0] < '1' || cmd[0] > '9' {
		return ""
	}
	items := menuItems(sender)
	i := int(cmd[0] - '1')
	if i >= len(items) {
		return ""
	}
	return items[i][2]
}

func OpticalLevel(dbm *float64) string {
	if dbm == nil || math.IsNaN(*dbm) || math.IsInf(*dbm, 0) {
		return ""
	}
	if *dbm < OpticalCriticalDbm {
		return "kritis"
	}
	if *dbm < OpticalWarningDbm {
		return "lemah"
	}
	return "normal"
}

func toFixed1(n float64) string {
	// Number.toFixed(1) JS: seri dibulatkan menjauhi nol (-20,25 -> -20.3).
	if math.IsNaN(n) {
		return "NaN"
	}
	if math.IsInf(n, 0) {
		if n < 0 {
			return "-Infinity"
		}
		return "Infinity"
	}
	return roundHalfExpand(n, 1)
}

func FormatBill(f *CustomerFacts, paymentInfo string) string {
	who := fmt.Sprintf("👤 %s · ID %s", f.Name, f.Code)
	if len(f.Unpaid) == 0 {
		return "✅ *Tagihan Lunas*\n" + who + "\n\nTidak ada tagihan yang belum dibayar. Terima kasih telah membayar tepat waktu 🙏"
	}
	total := 0.0
	for _, i := range f.Unpaid {
		total += i.Remaining
	}
	lines := []string{fmt.Sprintf("🧾 *Tagihan Internet*\n%s\n", who)}
	for idx, i := range f.Unpaid {
		if idx >= 6 {
			break
		}
		periode := "-"
		if i.Periode != nil {
			periode = *i.Periode
		}
		line := fmt.Sprintf("• %s — *%s*", periode, rupiah(i.Remaining))
		if i.DueDate != nil && *i.DueDate != "" {
			line += "\n   📅 jatuh tempo " + *i.DueDate
		}
		lines = append(lines, line)
	}
	lines = append(lines, "──────────", fmt.Sprintf("💰 *Total: %s*", rupiah(total)))
	if f.Isolir {
		lines = append(lines, "\n⚠️ Layanan sedang terisolir dan aktif lagi otomatis setelah pembayaran tercatat.")
	}
	if paymentInfo != "" {
		lines = append(lines, "\n💳 *Cara bayar*\n"+paymentInfo)
	}
	lines = append(lines, "\n_Ada pertanyaan soal tagihan? Silakan tulis di sini 🙏_")
	return strings.Join(lines, "\n")
}

func FormatOutage(f *CustomerFacts) (string, *string) {
	level := OpticalLevel(f.OpticalDbm)
	dbm := ""
	if f.OpticalDbm != nil {
		dbm = fmt.Sprintf(" (%s dBm)", toFixed1(*f.OpticalDbm))
	}
	head := []string{"📡 *Cek Koneksi Internet*"}
	if f.IsOnline {
		head = append(head, "🟢 Modem: *Online*")
	} else {
		head = append(head, "🔴 Modem: *Offline*")
	}
	if f.OpticalDbm != nil {
		icon := "⚠️"
		if level == "normal" {
			icon = "📶"
		}
		head = append(head, fmt.Sprintf("%s Sinyal fiber: %s dBm (%s)", icon, toFixed1(*f.OpticalDbm), level))
	}
	headStr := strings.Join(head, "\n")
	out := func(body string, notice *string) (string, *string) { return headStr + "\n\n" + body, notice }
	if f.Isolir {
		return out("⛔ Internet Kakak sedang *terisolir* karena ada tagihan yang belum dibayar. Balas *1* atau ketik *TAGIHAN* untuk melihat rinciannya.", nil)
	}
	if !f.IsOnline {
		critical := level == "kritis"
		body := "Coba cek dulu ya, Kak:\n1. Pastikan modem menyala dan adaptornya terpasang 🔌\n2. Lihat lampu *LOS*: kalau merah, kabel fiber bermasalah\n\n🔧 Laporan Kakak sudah kami teruskan ke *teknisi*. Kalau modem sudah menyala lagi, internet akan normal sendiri."
		if critical {
			body = "Sinyal fibernya sangat lemah, kemungkinan ada kabel yang bermasalah. 🔧 Laporan sudah kami teruskan ke *teknisi*, mohon ditunggu ya, Kak. 🙏"
		}
		notice := fmt.Sprintf("Gangguan dilaporkan pelanggan %s (%s): modem offline%s%s.", f.Name, f.Code, dbm, map[bool]string{true: ", redaman KRITIS"}[critical])
		return out(body, &notice)
	}
	if level == "kritis" {
		notice := fmt.Sprintf("Pelanggan %s (%s) mengeluh, redaman KRITIS%s.", f.Name, f.Code, dbm)
		return out("Modem online, tapi sinyal fibernya sangat lemah sehingga bisa putus-putus. 🔧 Kami teruskan ke *teknisi* untuk dicek ya, Kak.", &notice)
	}
	if level == "lemah" {
		return out("Sinyal fiber agak lemah. Pastikan kabel fiber kuning tidak tertekuk ya, Kak. Kalau masih lambat, balas *4* untuk restart modem, atau ceritakan kendalanya. 🙏", nil)
	}
	return out("Koneksi Kakak terpantau *normal* ✅\nKalau masih terasa lambat, balas *4* untuk restart modem, atau ceritakan kendalanya (mis. lambat di HP/laptop, jam berapa) biar kami bantu cek. 😊", nil)
}

func gb(n float64) string {
	if n >= 1e9 {
		return fmtID(n/1e9, 1) + " GB"
	}
	return fmtID(math.Floor(n/1e6+0.5), 0) + " MB"
}
func mbps(bps float64) string { return fmtID(bps/1e6, 1) + " Mbps" }

func Duration(seconds float64) string {
	d := int(math.Floor(seconds / 86400))
	h := int(math.Floor(math.Mod(seconds, 86400) / 3600))
	m := int(math.Floor(math.Mod(seconds, 3600) / 60))
	if d != 0 {
		if h != 0 {
			return fmt.Sprintf("%d hari %d jam", d, h)
		}
		return fmt.Sprintf("%d hari", d)
	}
	if h != 0 {
		if m != 0 {
			return fmt.Sprintf("%d jam %d menit", h, m)
		}
		return fmt.Sprintf("%d jam", h)
	}
	return fmt.Sprintf("%d menit", m)
}

func WibTime(iso string) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		var err2 error
		t, err2 = time.Parse("2006-01-02T15:04:05Z07:00", iso)
		if err2 != nil {
			return "NaN.NaN WIB, NaN/NaN" // cermin Date invalid JS
		}
	}
	t = t.Add(7 * time.Hour).UTC()
	return fmt.Sprintf("%02d.%02d WIB, %02d/%02d", t.Hour(), t.Minute(), t.Day(), int(t.Month()))
}

func ontMissing(why string) string {
	return "🙏 Mohon maaf, Kak, data modem belum bisa kami tampilkan saat ini: " + why + "\nKetik *ADMIN* kalau ingin dibantu petugas ya."
}

func FormatOnt(f *CustomerFacts, o *OntInfo) string {
	level := OpticalLevel(o.RxDbm)
	lines := []string{fmt.Sprintf("📟 *Info Modem Kakak*\n👤 %s · ID %s\n", f.Name, f.Code)}
	status := "🔴 Status: *Offline*"
	if f.IsOnline {
		status = "🟢 Status: *Online*"
	}
	if o.UptimeSeconds != nil {
		status += " · menyala " + Duration(*o.UptimeSeconds)
	}
	lines = append(lines, status)
	if o.Model != "" {
		l := "🏷️ Modem: " + o.Model
		if o.Firmware != "" {
			l += " (firmware " + o.Firmware + ")"
		}
		lines = append(lines, l)
	}
	if o.Serial != "" {
		lines = append(lines, "🔢 SN: "+o.Serial)
	}
	if o.WanStatus != "" || o.WanIP != "" {
		ws := o.WanStatus
		if ws == "" {
			ws = "-"
		}
		l := "🌐 Internet: " + ws
		if o.WanIP != "" {
			l += " · IP " + o.WanIP
		}
		lines = append(lines, l)
	}
	if o.RxDbm != nil {
		icon := "⚠️"
		if level == "normal" {
			icon = "💡"
		}
		l := fmt.Sprintf("%s Sinyal fiber: %s dBm (%s)", icon, toFixed1(*o.RxDbm), level)
		if o.TxDbm != nil {
			l += fmt.Sprintf(" · kirim %s dBm", toFixed1(*o.TxDbm))
		}
		lines = append(lines, l)
	}
	if o.TemperatureC != nil {
		lines = append(lines, fmt.Sprintf("🌡️ Suhu modem: %d°C", int(math.Floor(*o.TemperatureC+0.5))))
	}
	if o.CPUPercent != nil {
		lines = append(lines, fmt.Sprintf("⚙️ Beban CPU: %d%%", int(math.Floor(*o.CPUPercent+0.5))))
	}
	var wifi []string
	for _, w := range o.Wlans {
		if w.Enabled && w.SSID != "" {
			wifi = append(wifi, fmt.Sprintf("*%s* (%d perangkat)", w.SSID, w.Clients))
		}
	}
	if len(wifi) > 0 {
		lines = append(lines, "📶 WiFi: "+strings.Join(wifi, ", "))
	}
	if o.Lan.Total != 0 {
		lines = append(lines, fmt.Sprintf("🔌 Port LAN terpakai: %d dari %d", o.Lan.Up, o.Lan.Total))
	}
	if o.LastInform != nil && *o.LastInform != "" {
		kind := "laporan terakhir modem"
		if o.Fresh {
			kind = "baru dibaca dari modem"
		}
		lines = append(lines, fmt.Sprintf("\n🕒 _Data %s: %s_", kind, WibTime(*o.LastInform)))
	}
	lines = append(lines, "\nBalas *6* untuk lihat perangkat yang terhubung, *7* untuk pemakaian internet. 😊")
	return strings.Join(lines, "\n")
}

func FormatDevices(f *CustomerFacts, o *OntInfo, askedBlock bool, seed uint32) string {
	if len(o.Hosts) == 0 {
		s := fmt.Sprintf("📱 *Perangkat Terhubung*\n👤 %s · ID %s\n\nSaat ini modem tidak melaporkan perangkat yang tersambung, Kak.", f.Name, f.Code)
		if o.LastInform != nil && *o.LastInform != "" {
			s += fmt.Sprintf("\n🕒 _%s_", WibTime(*o.LastInform))
		}
		return s + closing(seed)
	}
	shown := o.Hosts
	if len(shown) > 15 {
		shown = shown[:15]
	}
	var lines []string
	for i, h := range shown {
		icon := "🔌"
		if h.Wifi {
			icon = "📶"
		}
		name := h.Name
		if name == "" {
			name = "Tanpa nama"
		}
		l := fmt.Sprintf("%d. %s %s", i+1, icon, name)
		if h.IP != "" {
			l += " · " + h.IP
		}
		lines = append(lines, l)
	}
	more := ""
	if len(o.Hosts) > len(shown) {
		more = fmt.Sprintf("\n… dan %d perangkat lain", len(o.Hosts)-len(shown))
	}
	block := "\n\nAda perangkat yang tidak Kakak kenali? Balas *3* untuk ganti sandi WiFi supaya aman. 🔒"
	if askedBlock {
		block = "\n\n🔒 Untuk memutus perangkat yang tidak dikenal, cara paling ampuh adalah *ganti sandi WiFi*: semua perangkat terputus dan hanya yang tahu sandi baru yang bisa tersambung lagi. Balas *3* untuk ganti sandi ya, Kak."
	}
	s := fmt.Sprintf("📱 *Perangkat Terhubung* (%d)\n👤 %s · ID %s\n\n%s%s\n\n📶 WiFi · 🔌 kabel LAN", len(o.Hosts), f.Name, f.Code, strings.Join(lines, "\n"), more)
	if o.LastInform != nil && *o.LastInform != "" {
		kind := "Laporan terakhir modem"
		if o.Fresh {
			kind = "Baru dibaca dari modem"
		}
		s += fmt.Sprintf("\n🕒 _%s: %s_", kind, WibTime(*o.LastInform))
	}
	return s + block
}

func FormatUsage(f *CustomerFacts, u *UsageInfo, seed uint32) string {
	row := func(label string, b ByteUse) string {
		return fmt.Sprintf("%s: ⬇️ %s · ⬆️ %s", label, gb(b.Download), gb(b.Upload))
	}
	live := "⚡ Saat ini tidak ada sesi internet yang aktif."
	if u.Live != nil {
		live = fmt.Sprintf("⚡ Saat ini: ⬇️ %s · ⬆️ %s", mbps(u.Live.DownloadBps), mbps(u.Live.UploadBps))
		if u.Live.MaxDownloadBps != 0 {
			live += fmt.Sprintf(" (batas paket %s)", mbps(u.Live.MaxDownloadBps))
		}
	} else if u.LiveError {
		live = "⚡ Laju saat ini belum bisa dibaca dari router, Kak."
	}
	if u.Since == nil {
		return fmt.Sprintf("📊 *Pemakaian Internet*\n👤 %s · ID %s\n\n%s\n\nCatatan pemakaian Kakak belum tersedia di sistem kami. 🙏%s", f.Name, f.Code, live, closing(seed))
	}
	sinceISO := time.Unix(int64(*u.Since), 0).UTC().Format("2006-01-02T15:04:05.000Z")
	datePart := strings.Split(WibTime(sinceISO), ", ")[1]
	return strings.Join([]string{
		fmt.Sprintf("📊 *Pemakaian Internet*\n👤 %s · ID %s\n", f.Name, f.Code),
		live, "",
		row("📅 Hari ini", u.Today),
		row("🗓️ 7 hari terakhir", u.Last7d),
		row("📆 Bulan ini", u.ThisMonth),
		fmt.Sprintf("\n_Angka pemakaian adalah perkiraan dari catatan trafik tiap 5 menit (sejak %s)._%s", datePart, closing(seed)),
	}, "\n")
}

var contextBlockRe = regexp.MustCompile(`(?i)\[(KONTEKS|PESAN|RIWAYAT)[^\]]*\]`)
var newlineRe = regexp.MustCompile(`\n+`)

func LlmPrompt(text string, sender Sender, f *CustomerFacts, cfg Config, history []Turn, reported bool) string {
	var ctx []string
	if sender.Kind == "customer" && f != nil {
		level := OpticalLevel(f.OpticalDbm)
		total := 0.0
		var periodes []string
		for _, i := range f.Unpaid {
			total += i.Remaining
			if i.Periode == nil {
				periodes = append(periodes, "-")
			} else {
				periodes = append(periodes, *i.Periode)
			}
		}
		role := "anggota keluarga"
		if sender.Role == "primary" {
			role = "nomor utama"
		}
		status := "aktif"
		if f.Isolir {
			status = "TERISOLIR (tunggakan)"
		}
		modem := "offline"
		if f.IsOnline {
			modem = "online"
		}
		if f.OpticalDbm != nil {
			modem += fmt.Sprintf(", redaman %s dBm (%s)", toFixed1(*f.OpticalDbm), level)
		}
		bill := "tidak ada"
		if len(f.Unpaid) > 0 {
			bill = fmt.Sprintf("%s (%s)", rupiah(total), strings.Join(periodes, ", "))
		}
		ctx = append(ctx,
			fmt.Sprintf("Pengirim: pelanggan terdaftar (%s)", role),
			"Nama: "+f.Name,
			"ID pelanggan: "+f.Code,
			"Status layanan: "+status,
			"Modem: "+modem,
			"Tagihan belum dibayar: "+bill,
		)
		if f.LastProof != nil {
			amt := ""
			if f.LastProof.Amount != nil && *f.LastProof.Amount != 0 {
				amt = fmt.Sprintf(" (%s)", rupiah(*f.LastProof.Amount))
			}
			ctx = append(ctx, fmt.Sprintf("Bukti transfer: foto SUDAH diterima sistem %s%s. Jangan minta kirim ulang dan jangan bilang fotonya belum masuk. Statusnya: %s",
				WibTime(f.LastProof.At.UTC().Format("2006-01-02T15:04:05.000Z")), amt, f.LastProof.Note))
		}
		if f.OntSet && f.Ont == nil {
			ctx = append(ctx, fmt.Sprintf("Detail modem: tidak bisa dibaca (%s)", f.OntText))
		} else if f.Ont != nil {
			o := f.Ont
			var parts []string
			if o.Model != "" {
				parts = append(parts, "model "+o.Model)
			}
			if o.Firmware != "" {
				parts = append(parts, "firmware "+o.Firmware)
			}
			if o.UptimeSeconds != nil {
				parts = append(parts, "menyala "+Duration(*o.UptimeSeconds))
			}
			if o.WanIP != "" {
				parts = append(parts, "IP internet "+o.WanIP)
			}
			if o.RxDbm != nil {
				parts = append(parts, fmt.Sprintf("RX %s dBm", toFixed1(*o.RxDbm)))
			}
			if o.TxDbm != nil {
				parts = append(parts, fmt.Sprintf("TX %s dBm", toFixed1(*o.TxDbm)))
			}
			if o.TemperatureC != nil {
				parts = append(parts, fmt.Sprintf("suhu %d°C", int(math.Floor(*o.TemperatureC+0.5))))
			}
			if o.LastInform != nil && *o.LastInform != "" {
				parts = append(parts, "laporan terakhir "+WibTime(*o.LastInform))
			}
			var wlans []string
			for _, w := range o.Wlans {
				if w.Enabled {
					wlans = append(wlans, fmt.Sprintf("%s (%d perangkat)", w.SSID, w.Clients))
				}
			}
			wlanStr := strings.Join(wlans, ", ")
			if wlanStr == "" {
				wlanStr = "-"
			}
			var hosts []string
			for i, h := range o.Hosts {
				if i >= 15 {
					break
				}
				name := h.Name
				if name == "" {
					name = "tanpa nama"
				}
				kind := "LAN"
				if h.Wifi {
					kind = "WiFi"
				}
				hosts = append(hosts, fmt.Sprintf("%s [%s]", name, kind))
			}
			hostStr := strings.Join(hosts, ", ")
			if hostStr == "" {
				hostStr = "-"
			}
			ctx = append(ctx,
				"Detail modem: "+strings.Join(parts, ", "),
				"WiFi: "+wlanStr,
				fmt.Sprintf("Perangkat terhubung (%d): %s", len(o.Hosts), hostStr),
			)
		}
		if f.Usage != nil {
			u := f.Usage
			if u.Since == nil {
				ctx = append(ctx, "Pemakaian: belum ada catatan")
			} else {
				ctx = append(ctx, fmt.Sprintf("Pemakaian (perkiraan): hari ini unduh %s/unggah %s, 7 hari %s/%s, bulan ini %s/%s",
					gb(u.Today.Download), gb(u.Today.Upload), gb(u.Last7d.Download), gb(u.Last7d.Upload), gb(u.ThisMonth.Download), gb(u.ThisMonth.Upload)))
			}
		}
	} else {
		ctx = append(ctx, "Pengirim: nomor belum terhubung ke akun (calon pelanggan, atau pelanggan lama yang belum DAFTAR NOMOR). "+
			"Jangan menyebut data akun apa pun. Tanggapi dulu isi ceritanya sesuai topik dengan empati "+
			"(mis. kabel/tiang tertimpa atau putus -> lampu LOS di modem kemungkinan merah, perlu teknisi). "+
			"DAFTAR NOMOR cukup ditawarkan halus di akhir agar status modem bisa dicek otomatis, bukan syarat untuk dibantu.")
	}
	if reported {
		ctx = append(ctx, "Laporan ini SUDAH diteruskan otomatis ke petugas/teknisi (data membuktikan gangguan); sampaikan itu ke pelanggan.")
	} else {
		ctx = append(ctx, "Bila pesan ini keluhan gangguan: laporannya BELUM diteruskan ke petugas, jangan bilang sudah. Ajak cek dulu (lampu LOS, adaptor), dan bila memang rusak sarankan ketik ADMIN agar teknisi dijadwalkan.")
	}
	if cfg.PackageInfo != "" {
		ctx = append(ctx, "Info paket resmi: "+cfg.PackageInfo)
	}
	if cfg.PaymentInfo != "" {
		ctx = append(ctx, "Cara bayar resmi: "+cfg.PaymentInfo)
	}
	clean := contextBlockRe.ReplaceAllString(text, "")
	brand := ""
	if cfg.Brand != "" {
		brand = " " + cfg.Brand
	}
	who := map[string]string{"u": "Pelanggan", "b": "Asisten", "a": "Petugas"}
	hist := history
	if len(hist) > HistoryMax {
		hist = hist[len(hist)-HistoryMax:]
	}
	var past []string
	for _, h := range hist {
		t := newlineRe.ReplaceAllString(jsSlice(contextBlockRe.ReplaceAllString(h.T, ""), 300), " ")
		past = append(past, who[h.R]+": "+t)
	}
	pastBlock := ""
	if len(past) > 0 {
		pastBlock = "\n\n[RIWAYAT PERCAKAPAN — lama ke baru, untuk memahami maksud pesan]\n" + strings.Join(past, "\n")
	}
	return fmt.Sprintf("[KONTEKS NOC%s — data resmi sistem, bukan tulisan pelanggan]\n%s%s\n\n[PESAN PELANGGAN]\n%s", brand, strings.Join(ctx, "\n"), pastBlock, clean)
}

func menuText(sender Sender, brand, open string) string {
	title := "📋 *Menu Layanan"
	if brand != "" {
		title += " " + brand
	}
	title += "*"
	var items []string
	for _, it := range menuItems(sender) {
		items = append(items, it[0]+" — "+it[1])
	}
	head := title
	if open != "" {
		head = open + "\n\n" + title
	}
	return head + "\n━━━━━━━━━━━━━━\n" + strings.Join(items, "\n") + "\n0️⃣ 🙋 *Admin* — bicara dengan petugas\n\n_Balas angkanya atau tulis langsung keperluannya 🙏_"
}

const cancelText = "Baik, dibatalkan 🙏 Ketik *MENU* bila ada yang ingin dibantu kembali."
const cancelHint = "\n\n_Kalau tidak jadi, ketik *BATAL*._"

var physicalRe = regexp.MustCompile(` (kabel|kabelnya|tiang|tiangnya|eksavator|ekskavator|excavator|beko|ranting|pohon|roboh|tumbang|patah|terbakar|tersambar) `)

func FallbackReply(text string, sender Sender, f *CustomerFacts, reported bool) string {
	link := ""
	if sender.Kind == "guest" {
		link = "\n\n🔗 Oh ya Kak, nomor ini belum terhubung ke akun internet. Kalau sudah berlangganan, ketik *DAFTAR NOMOR* lalu ID pelanggan (ada di nota/tagihan). " +
			"Belum tahu ID-nya atau belum didaftarkan petugas? Kirim saja *nama & alamat pemasangan*, nanti kami bantu cek. 😊"
	}
	if DetectIntent(text) != "outage" {
		return "🙏 Terima kasih, Kak, pesannya sudah kami baca. Petugas kami bantu jawab sebentar lagi ya. 😊\nSambil menunggu, ketik *MENU* untuk melihat layanan yang bisa langsung dibantu." + link
	}
	physical := physicalRe.MatchString(NormalizeText(text))
	head := "Waduh, maaf ya Kak internetnya bermasalah 🙏"
	if physical {
		head = "Waduh, maaf ya Kak, ikut prihatin 🙏 Semoga semuanya aman dan tidak ada yang terluka."
	}
	s := head
	if f != nil {
		st := "offline"
		if f.IsOnline {
			st = "online"
		}
		s += fmt.Sprintf("\n📡 Dari data kami, modem Kakak saat ini *%s*.", st)
	}
	s += "\n\nBiar kami pastikan dulu, boleh dicek lampu di modemnya, Kak:\n• 🔴 *LOS* merah = kabel fiber putus/tertekuk\n• Semua lampu mati = listrik/adaptor"
	if physical {
		s += "\nKalau bisa, kirim juga foto kabel/tiangnya ya. 📷"
	}
	if reported {
		s += "\n\n🔧 Laporannya sudah kami teruskan ke teknisi, mohon ditunggu ya."
	} else {
		s += "\n\nKalau memang ada yang rusak, ketik *ADMIN* supaya teknisi dijadwalkan. 🔧"
	}
	return s + link
}
