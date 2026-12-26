package botengine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func RecentHistory(history []Turn, now time.Time) []Turn {
	if len(history) == 0 {
		return nil
	}
	lastAt, err := time.Parse(time.RFC3339Nano, history[len(history)-1].At)
	if err != nil || now.Sub(lastAt) > HistoryTTLMs*time.Millisecond {
		return nil
	}
	if len(history) > HistoryMax {
		return history[len(history)-HistoryMax:]
	}
	return history
}

func AppendHistory(history []Turn, turns []Turn, now time.Time) []Turn {
	base := RecentHistory(history, now)
	at := now.UTC().Format("2006-01-02T15:04:05.000Z")
	out := append([]Turn{}, base...)
	for _, t := range turns {
		if jsTrim(t.T) == "" {
			continue
		}
		out = append(out, Turn{R: t.R, T: jsSlice(t.T, historyTextMax), At: at})
	}
	if len(out) > HistoryMax {
		out = out[len(out)-HistoryMax:]
	}
	return out
}

var (
	confusedRe     = regexp.MustCompile(`^(hah|ha|hm+|apa|apaan|apa ini|apa itu|maksud|maksudnya|maksudnya apa|gimana|gimana maksudnya|bagaimana|bingung|saya bingung|ga ngerti|gak ngerti|nggak ngerti|tidak mengerti|kurang paham|ga paham|gak paham)$`)
	wifiChangeRe   = regexp.MustCompile(` (ganti|ubah|lupa|password|pasword|sandi|pw|ssid|nama wifi|kata sandi) `)
	ackRe          = regexp.MustCompile(`^(ok|oke|okey|okay|oce|siap|sip|baik|baiklah|iya|ya|y|noted|mantap)( (ok|oke|siap|kak|pak|bang|min))?$`)
	complaintRe    = regexp.MustCompile(` (lemot|lelet|lambat|putus|mati|lag|ngelag|gangguan|error|lemah|hilang) `)
	laughRe        = regexp.MustCompile(`^((wk)+w?k?|w?k(wk)+|(ha){2,}|(he){2,}|(hi){2,}|xixi+|awok(wok)*)$`)
	notAPasswordRe = regexp.MustCompile(`(?i)^(?:itu[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+(?:(?:sandi|password|pasword)(?:[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+baru(?:nya)?)?|sandinya|passwordnya|sama|aja|saja|baru(?:nya)?)|(?:(?:iya|ya)[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+)?sama(?:[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+(?:aja|saja|kok))?|(?:sudah|udah)(?:[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+sama)?|(?:sandi|password|pasword)[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+baru(?:nya)?)$`)
	greetOnlyRe    = regexp.MustCompile(`^(?:selamat )?(?:halo|haloo|hallo|hlo|helo|hai|hi|hello|pagi|pgi|siang|siank|sore|sre|malam|mlm|permisi|p|min|assalamualaikum|assalamu alaikum|asalamualaikum|asslm|salam)(?: (?:min|kak|mas|mbak|pak|bu|admin))?$`)
	salamRe        = regexp.MustCompile(` (assalamualaikum|assalamu alaikum|asalamualaikum|assalamu|salam) `)
	letterRe       = regexp.MustCompile(`\p{L}`)
	controlRe      = regexp.MustCompile(`\p{Cc}`)
	passwordRe     = regexp.MustCompile(`^[ -~]{8,63}$`)
	manageRe       = regexp.MustCompile(`^(list nomor|daftar hp|kelola nomor|tambah nomor|hapus|izinkan|tolak)\b`)
	izinkanRe      = regexp.MustCompile(`^(izinkan|tolak) `)
	izinkanStripRe = regexp.MustCompile(`(?i)^[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*(izinkan|tolak)[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*`)
	manageStripRe  = regexp.MustCompile(`(?i)^[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*(tambah nomor|hapus)[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*`)
	blockAskRe     = regexp.MustCompile(` (blokir|blok|kick|putus|tendang) `)
	phoneStripRe   = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}().-]`)
	phoneDigitsRe  = regexp.MustCompile(`^\+?\d+$`)
	phoneIDRe      = regexp.MustCompile(`^628\d{7,11}$`)
)

const addrSuffix = `(?: (?:kak|min|mas|mbak|pak|bu|bang|ya|nih|dong))*`

var smalltalk = []struct {
	re      *regexp.Regexp
	answers []string
}{
	{regexp.MustCompile(`^(?:(?:halo|hai|hi) )?(?:(?:kak|min|pak|bu) )?(?:apa kabar|gimana kabar(?:nya)?|kabar(?:nya)? gimana|sehat)` + addrSuffix + `$`),
		[]string{"Alhamdulillah baik 🙏 Terima kasih sudah menanyakan. Silakan sampaikan bila ada yang bisa kami bantu.", "Alhamdulillah sehat dan baik 🙏 Kami siap membantu keperluan Bapak/Ibu/Kak."}},
	{regexp.MustCompile(`^(?:(?:kak|min|pak|bu) )?(?:maaf )?(?:ganggu|mengganggu|ganggu sebentar|mengganggu sebentar|maaf ganggu|permisi ganggu)` + addrSuffix + `$`),
		[]string{"Sama sekali tidak mengganggu 🙏 Silakan sampaikan keperluannya, kami siap membantu.", "Tidak mengganggu sama sekali 🙏 Silakan langsung sampaikan keperluannya."}},
	{regexp.MustCompile(`^(?:(?:kak|min|pak|bu) )?(?:lagi sibuk|sibuk)(?: (?:gak|nggak|ga|tidak|ndak))?` + addrSuffix + `$`),
		[]string{"Tidak, kami siap membantu 🙏 Silakan sampaikan keperluannya.", "Kami selalu siap melayani 🙏 Silakan langsung tulis keperluannya."}},
}

func titleName(raw string) string {
	s := jsTrim(raw)
	if s == "" || !letterRe.MatchString(s) {
		return ""
	}
	words := strings.FieldsFunc(jsSlice(s, 32), isJSSpace)
	for i, w := range words {
		if w == strings.ToUpper(w) && jsLen(w) > 1 {
			r := []rune(w)
			words[i] = string(r[0]) + strings.ToLower(string(r[1:]))
		}
	}
	return strings.Join(words, " ")
}

func customerGreeting(now time.Time, displayName string, hasSalam bool) string {
	w := Greeting(now)
	if hasSalam {
		if displayName != "" {
			return fmt.Sprintf("%s, Kak %s.\nAda yang bisa dibantu?", w, displayName)
		}
		return w + ".\nAda yang bisa dibantu?"
	}
	who := "Bapak/Ibu"
	if displayName != "" {
		who = "Kak " + displayName
	}
	return fmt.Sprintf("Halo, %s 👋\n%s.\nAda yang bisa dibantu?", who, w)
}

// normalizePhone port dashboard/whatsapp.ts.
func NormalizePhone(phone string) string {
	digits := phoneStripRe.ReplaceAllString(jsTrim(phone), "")
	if !phoneDigitsRe.MatchString(digits) {
		return ""
	}
	d := strings.TrimPrefix(digits, "+")
	var out string
	switch {
	case strings.HasPrefix(d, "62"):
		out = d
	case strings.HasPrefix(d, "08"):
		out = "62" + d[1:]
	default:
		return ""
	}
	if phoneIDRe.MatchString(out) {
		return out
	}
	return ""
}

var secretStates = map[string]bool{"wifi_pass": true, "wifi_confirm": true}

// RunBot port runBot legacy: decide + riwayat diperbarui.
func RunBot(input Input, deps Deps) (Result, error) {
	result, err := decide(input, deps)
	if err != nil {
		return Result{}, err
	}
	said := jsTrim(input.Text)
	if secretStates[input.Session.State] {
		said = "[sandi disembunyikan]"
	}
	r := "u"
	if input.FromOwner {
		r = "a"
	}
	turns := []Turn{{R: r, T: said}}
	if result.Action == "reply" && result.Text != nil && *result.Text != "" {
		turns = append(turns, Turn{R: "b", T: *result.Text})
	}
	result.Session.History = AppendHistory(input.Session.History, turns, input.Now)
	return result, nil
}

func copySession(s Session) Session {
	out := s
	out.Data = map[string]string{}
	for k, v := range s.Data {
		out.Data[k] = v
	}
	return out
}

func decide(input Input, deps Deps) (Result, error) {
	now, sender, phone := input.Now, input.Sender, input.Phone
	text := jsTrim(input.Text)
	cmd := jsTrim(NormalizeText(text))
	session := copySession(input.Session)
	name := ""
	if input.Name != nil && letterRe.MatchString(*input.Name) {
		name = *input.Name
	}
	salam := ""
	if salamRe.MatchString(NormalizeText(text)) {
		salam = "Wa'alaikumsalam warahmatullah 🙏\n\n"
	}
	seed := SeedOf(phone, now)
	done := func(r Result, s *Session) Result {
		if s == nil {
			s = &session
		}
		if r.Action == "reply" && r.Text != nil && *r.Text != "" && salam != "" {
			t := salam + *r.Text
			r.Text = &t
		}
		ns := *s
		ns.UpdatedAt = now
		r.Session = ns
		return r
	}
	reply := func(t string, s *Session) Result {
		return done(Result{Action: "reply", Text: &t}, s)
	}
	toIdle := func() Session {
		s := session
		s.State = "idle"
		s.Data = map[string]string{}
		return s
	}
	idle := func() *Session { s := toIdle(); return &s }

	if input.FromOwner {
		s := toIdle()
		paused := now.Add(OwnerPauseMs * time.Millisecond)
		s.PausedUntil = &paused
		return done(Result{Action: "mute"}, &s), nil
	}
	if session.PausedUntil != nil && session.PausedUntil.After(now) {
		if cmd == "bot on" {
			s := toIdle()
			s.PausedUntil = nil
			return reply("🤖 Asisten otomatis aktif kembali. Ketik *MENU* untuk melihat layanan 🙏", &s), nil
		}
		return done(Result{Action: "mute"}, nil), nil
	}
	if cmd == "bot on" {
		return reply("🤖 Asisten otomatis sudah aktif. Ketik *MENU* untuk melihat layanan 🙏", nil), nil
	}
	limit := SessionTimeoutMs
	if session.State == "bind_wait" {
		limit = RequestTimeoutMs
	}
	expired := now.Sub(session.UpdatedAt) > time.Duration(limit)*time.Millisecond
	if expired {
		session = toIdle()
		session.History = nil
	}
	if cmd == "batal" || cmd == "cancel" {
		return reply(cancelText, idle()), nil
	}
	if session.State != "idle" {
		if cmd == "menu" || cmd == "keluar" || cmd == "kembali" {
			session = toIdle()
		} else if help, ok := stateHelp[session.State]; ok && (confusedRe.MatchString(cmd) || text == "?") {
			return reply(help+cancelHint, nil), nil
		}
	}

	const handover = "\n\n_Selama dibantu petugas, asisten otomatis diam dulu. Ketik *BOT ON* kalau ingin kembali ke asisten otomatis._"
	who := fmt.Sprintf("(%s)", phone)
	if name != "" {
		who = fmt.Sprintf("%s (%s)", name, phone)
	}
	escalate := func(why, txt, label string) Result {
		if txt == "" {
			txt = "🙋 Baik, pesan Bapak/Ibu/Kak sudah kami teruskan ke *petugas*. Mohon ditunggu sebentar ya 🙏"
		}
		if label == "" {
			label = "minta dibantu petugas"
		}
		s := toIdle()
		paused := now.Add(PauseMs * time.Millisecond)
		s.PausedUntil = &paused
		notice := fmt.Sprintf("%s %s: %s. Bot diam 60 menit di chat ini. Selesai? Tutup sesi di Telegram: ⚙️ Pengaturan → 💬 Sesi admin.", who, label, why)
		return done(Result{Action: "reply", Text: strPtr(txt + handover), AdminNotice: &notice}, &s)
	}

	switch session.State {
	case "greeted":
		if cmd == "0" || DetectIntent(text) == "human" {
			return escalate(jsSlice(text, 200), "", ""), nil
		}
		switch cmd {
		case "tidak", "gak", "ga", "nggak", "gak jadi", "ga jadi", "tidak jadi", "cukup", "belum":
			return reply("Baik, Kak 🙏 Silakan kabari kembali bila nanti ada yang perlu dibantu.", idle()), nil
		}
		if menuPick(sender, cmd) != "" || cmd == "daftar nomor" || cmd == "hubungkan akun" || cmd == "hubungkan nomor" {
			session = toIdle()
			break
		}
		return reply(menuText(sender, deps.Config().Brand, "Baik Kak, untuk keluhannya bisa melalui menu ini 🙏"), idle()), nil
	case "bind_id":
		if session.PinLockedUntil != nil && session.PinLockedUntil.After(now) {
			return reply("Terlalu banyak ID salah. Coba lagi 30 menit lagi.", idle()), nil
		}
		custID, custName, found, err := deps.FindCustomer(jsTrim(text))
		if err != nil {
			return Result{}, err
		}
		if !found {
			failed := session.PinFailed + 1
			if failed >= MaxIDFails {
				s := toIdle()
				s.PinFailed = 0
				locked := now.Add(IDLockMs * time.Millisecond)
				s.PinLockedUntil = &locked
				return reply("ID pelanggan salah 3 kali. Pendaftaran nomor dikunci 30 menit. Ketik ADMIN bila perlu bantuan.", &s), nil
			}
			s := session
			s.PinFailed = failed
			return reply(fmt.Sprintf("🤔 ID pelanggan tidak ditemukan. Coba cek lagi ID di nota/tagihan ya, Kak (sisa %d percobaan), atau ketik *BATAL*.", MaxIDFails-failed), &s), nil
		}
		cleared := toIdle()
		cleared.PinFailed = 0
		cleared.PinLockedUntil = nil
		phones, err := deps.ListPhones(custID)
		if err != nil {
			return Result{}, err
		}
		if len(phones) >= MaxPhones {
			return reply(fmt.Sprintf("Akun ini sudah terhubung ke %d nomor (batas maksimal). Minta nomor utama menghapus salah satu dengan HAPUS <nomor>.", MaxPhones), &cleared), nil
		}
		var primary *PhoneEntry
		for i := range phones {
			if phones[i].Role == "primary" {
				primary = &phones[i]
			}
		}
		if primary == nil {
			added, err := deps.AddPhone(custID, phone)
			if err != nil {
				return Result{}, err
			}
			if !added.OK {
				if added.Reason == "full" {
					return reply(fmt.Sprintf("Akun ini sudah terhubung ke %d nomor.", MaxPhones), &cleared), nil
				}
				return reply("Nomor ini sudah terhubung ke akun lain.", &cleared), nil
			}
			namePart := ""
			if name != "" {
				namePart = fmt.Sprintf(" (%s)", name)
			}
			notice := fmt.Sprintf("Nomor %s%s mendaftar sebagai nomor UTAMA akun %s (ID %s). Bila bukan pemilik, hapus di detail pelanggan > Bot WhatsApp.", phone, namePart, custName, jsTrim(text))
			return done(Result{Action: "reply",
				Text:        strPtr(fmt.Sprintf("🎉 Berhasil! Nomor ini jadi *nomor utama* akun %s.\n\n👨‍👩‍👧 Nomor keluarga (maks %d lagi) bisa daftar sendiri, nanti Kakak yang mengizinkan.\nKetik *MENU* untuk mulai. 😊", custName, MaxPhones-1)),
				AdminNotice: &notice}, &cleared), nil
		}
		namePart := ""
		if name != "" {
			namePart = fmt.Sprintf(" (%s)", name)
		}
		s := cleared
		s.State = "bind_wait"
		s.Data = map[string]string{"customerId": custID}
		return done(Result{Action: "reply",
			Text:   strPtr("⏳ Permintaan sudah dikirim ke *nomor utama* akun ini. Nomor Kakak aktif setelah disetujui (berlaku 24 jam).\nKetik *BATAL* untuk membatalkan."),
			Notify: []Notify{{Phone: primary.Phone, Text: fmt.Sprintf("📲 Nomor %s%s minta akses ke akun WiFi Kakak.\n\n✅ Balas *IZINKAN %s* untuk menyetujui\n❌ Balas *TOLAK %s* untuk menolak", phone, namePart, phone, phone)}},
		}, &s), nil
	case "bind_wait":
		return reply("⏳ Permintaan Kakak masih menunggu persetujuan nomor utama. Ketik *BATAL* untuk membatalkan.", nil), nil
	case "wifi_ssid":
		if sender.Kind != "customer" {
			return reply(cancelText, idle()), nil
		}
		keep := cmd == "tetap"
		ssid := jsTrim(text)
		if !keep && (jsLen(ssid) < 1 || len([]byte(ssid)) > 32 || controlRe.MatchString(ssid)) {
			return reply("⚠️ Nama WiFi harus 1-32 karakter. Coba lagi, ketik *TETAP* bila tidak diganti, atau *BATAL*.", nil), nil
		}
		note := fmt.Sprintf("✅ Nama WiFi baru: *%s*", ssid)
		dataSsid := ssid
		if keep {
			note = "✅ Nama WiFi *tetap*."
			dataSsid = ""
		}
		s := session
		s.State = "wifi_pass"
		s.Data = map[string]string{"ssid": dataSsid}
		return reply(note+"\n🔑 Sekarang ketik *sandi WiFi baru* saja (8-63 karakter, tanpa kalimat tambahan):", &s), nil
	case "wifi_pass":
		pass := input.Text
		if notAPasswordRe.MatchString(jsTrim(pass)) {
			return reply("⚠️ Mohon maaf, sepertinya itu bukan sandi. Ketik langsung *sandi WiFi baru*-nya saja (8-63 karakter, contoh: *rumah2026*), atau ketik *BATAL*.", nil), nil
		}
		if !passwordRe.MatchString(pass) || jsTrim(pass) != pass {
			return reply("⚠️ Sandi harus 8-63 karakter (huruf/angka/simbol biasa) tanpa spasi di awal/akhir. Coba lagi atau *BATAL*.", nil), nil
		}
		s := session
		s.State = "wifi_confirm"
		s.Data = map[string]string{"ssid": session.Data["ssid"], "passHash": deps.Hash(pass)}
		return reply("🔁 Ketik ulang sandi yang sama sekali lagi untuk konfirmasi:", &s), nil
	case "wifi_confirm":
		if sender.Kind != "customer" {
			return reply(cancelText, idle()), nil
		}
		if deps.Hash(input.Text) != session.Data["passHash"] {
			s := session
			s.State = "wifi_pass"
			s.Data = map[string]string{"ssid": session.Data["ssid"]}
			return reply("❌ Sandi konfirmasi tidak sama. Silakan ketik ulang *sandi WiFi baru* (atau ketik *BATAL*):", &s), nil
		}
		var ssidPtr *string
		if session.Data["ssid"] != "" {
			v := session.Data["ssid"]
			ssidPtr = &v
		}
		result, err := deps.ChangeWifi(sender.CustomerID, ssidPtr, input.Text)
		if err != nil {
			return Result{}, err
		}
		return reply(result, idle()), nil
	case "proof_name":
		tries, _ := strconv.Atoi(session.Data["tries"])
		r, err := deps.ProofName(phone, text, session.Data["claimId"], tries)
		if err != nil {
			return Result{}, err
		}
		if r.Done {
			return done(Result{Action: "reply", Text: &r.Text, AdminNotice: r.AdminNotice}, idle()), nil
		}
		s := copySession(session)
		s.Data["tries"] = strconv.Itoa(tries + 1)
		return done(Result{Action: "reply", Text: &r.Text, AdminNotice: r.AdminNotice}, &s), nil
	case "reboot_confirm":
		if sender.Kind != "customer" || !(cmd == "ya" || cmd == "y" || cmd == "iya" || cmd == "ok" || cmd == "oke") {
			return reply(cancelText, idle()), nil
		}
		result, err := deps.Reboot(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		return reply(result, idle()), nil
	case "reg_name":
		s := session
		s.State = "reg_addr"
		s.Data = map[string]string{"name": jsSlice(text, 100)}
		return reply(fmt.Sprintf("Salam kenal, Kak %s! 😊\n📍 Boleh tahu *alamat lengkap* lokasi pemasangan (sertakan patokan ya)?", jsSlice(text, 40)), &s), nil
	case "reg_addr":
		s := copySession(session)
		s.State = "reg_pkg"
		s.Data["addr"] = jsSlice(text, 300)
		pkg := ""
		if deps.Config().PackageInfo != "" {
			pkg = "\n" + deps.Config().PackageInfo
		}
		return reply("📦 Paket yang diminati?"+pkg, &s), nil
	case "wifi_choice":
		if sender.Kind == "customer" && (cmd == "1" || cmd == "ganti" || cmd == "ubah" || cmd == "ganti sandi" || cmd == "ganti password") {
			ont, ontText, err := deps.Ont(sender.CustomerID, false)
			if err != nil {
				return Result{}, err
			}
			if ont == nil {
				return reply(fmt.Sprintf("📶 Mohon maaf, ganti WiFi otomatis belum tersedia untuk modem ini (%s).\nSilakan ketik *0* atau *ADMIN* agar dibantu petugas ya 🙏", ontText), idle()), nil
			}
			s := session
			s.State = "wifi_ssid"
			s.Data = map[string]string{}
			return reply("📶 *Ganti WiFi*\nKetik *nama WiFi baru* yang diinginkan.\nBila nama WiFi tidak diganti, ketik *TETAP*."+cancelHint, &s), nil
		}
		next := input
		next.Session = toIdle()
		if cmd == "2" {
			next.Text = "gangguan"
		}
		return decide(next, deps)
	case "reloc_addr":
		code := session.Data["code"]
		if code == "" {
			code = "-"
		}
		notice := fmt.Sprintf("🏠 RELOKASI dari %s (ID %s):\n%s", who, code, jsSlice(text, 400))
		return done(Result{Action: "reply",
			Text:        strPtr("✅ Terima kasih, Kak! Permintaan *pindah alamat* sudah kami catat.\n🔧 Petugas kami akan menghubungi Kakak untuk info biaya dan jadwal pemasangan di lokasi baru. 🙏"),
			AdminNotice: &notice}, idle()), nil
	case "pkg_change":
		code := session.Data["code"]
		if code == "" {
			code = "-"
		}
		notice := fmt.Sprintf("📦 GANTI PAKET dari %s (ID %s): %s", who, code, jsSlice(text, 200))
		return done(Result{Action: "reply",
			Text:        strPtr(fmt.Sprintf("✅ Siap, Kak! Permintaan ganti paket ke *%s* sudah kami teruskan.\n📞 Petugas akan mengonfirmasi selisih biaya dan waktu aktifnya ya. 🙏", jsSlice(text, 60))),
			AdminNotice: &notice}, idle()), nil
	case "reg_pkg":
		notice := fmt.Sprintf("Pendaftaran pasang baru dari %s:\nNama: %s\nAlamat: %s\nPaket: %s", phone, session.Data["name"], session.Data["addr"], jsSlice(text, 100))
		return done(Result{Action: "reply",
			Text:        strPtr(fmt.Sprintf("🎉 Terima kasih, Kak %s! Data sudah kami terima. Tim kami segera menghubungi untuk jadwal survei.\n\n📍 Kalau berkenan, kirim *Share Location* rumah Kakak di chat ini ya.", session.Data["name"])),
			AdminNotice: &notice}, idle()), nil
	}

	picked := menuPick(sender, cmd)
	if picked != "" {
		text = picked
		cmd = picked
	}

	if cmd == "0" {
		return escalate("ketik 0", "", ""), nil
	}
	if cmd == "daftar nomor" || cmd == "hubungkan akun" || cmd == "hubungkan nomor" {
		if sender.Kind == "customer" {
			return reply("✅ Nomor ini sudah terhubung ke akun Kakak. Ketik *MENU* untuk mulai. 😊", nil), nil
		}
		if session.PinLockedUntil != nil && session.PinLockedUntil.After(now) {
			return reply("Terlalu banyak ID salah. Coba lagi 30 menit lagi.", nil), nil
		}
		s := session
		s.State = "bind_id"
		s.Data = map[string]string{}
		return reply("🔗 *Hubungkan Nomor*\nKetik *ID pelanggan* Kakak (ada di nota/tagihan):", &s), nil
	}
	if manageRe.MatchString(cmd) {
		if sender.Kind != "customer" || sender.Role != "primary" {
			return reply("Kelola nomor hanya bisa dari *nomor utama* akun.", nil), nil
		}
		if izinkanRe.MatchString(cmd) {
			target := NormalizePhone(izinkanStripRe.ReplaceAllString(text, ""))
			var pending *string
			var err error
			if target != "" { // legacy short-circuit: target kosong nol panggilan deps
				pending, err = deps.PendingRequest(target)
			}
			if err != nil {
				return Result{}, err
			}
			if target == "" || pending == nil || *pending != sender.CustomerID {
				return reply("Tidak ada permintaan akses dari nomor itu (mungkin sudah lewat 24 jam atau dibatalkan).", nil), nil
			}
			if err := deps.ClearRequest(target); err != nil {
				return Result{}, err
			}
			if strings.HasPrefix(cmd, "tolak") {
				return done(Result{Action: "reply", Text: strPtr(fmt.Sprintf("Permintaan dari %s ditolak.", target)),
					Notify: []Notify{{Phone: target, Text: "🙏 Maaf, Kak. Permintaan akses ditolak oleh nomor utama akun. Ketik *ADMIN* bila perlu bantuan."}}}, nil), nil
			}
			r, err := deps.AddPhone(sender.CustomerID, target)
			if err != nil {
				return Result{}, err
			}
			if !r.OK {
				if r.Reason == "full" {
					return reply(fmt.Sprintf("Kuota penuh (%d/%d). Hapus dulu salah satu nomor.", MaxPhones, MaxPhones), nil), nil
				}
				return reply("Nomor itu sudah terhubung ke akun lain.", nil), nil
			}
			return done(Result{Action: "reply", Text: strPtr(fmt.Sprintf("Nomor %s sekarang terhubung sebagai anggota keluarga.", target)),
				Notify: []Notify{{Phone: target, Text: "🎉 Akses disetujui! Nomor Kakak sudah terhubung ke akun WiFi. Ketik *MENU* untuk mulai. 😊"}}}, nil), nil
		}
		if strings.HasPrefix(cmd, "tambah nomor ") || strings.HasPrefix(cmd, "hapus ") {
			target := NormalizePhone(manageStripRe.ReplaceAllString(text, ""))
			if target == "" {
				return reply("Nomor tidak valid. Contoh: TAMBAH NOMOR 081234567890", nil), nil
			}
			if strings.HasPrefix(cmd, "hapus ") {
				r, err := deps.RemovePhone(sender.CustomerID, target)
				if err != nil {
					return Result{}, err
				}
				switch r {
				case "ok":
					return reply(fmt.Sprintf("Nomor %s sudah dihapus.", target), nil), nil
				case "primary":
					return reply("Nomor utama tidak bisa dihapus.", nil), nil
				default:
					return reply(fmt.Sprintf("Nomor %s tidak terdaftar di akun ini.", target), nil), nil
				}
			}
			r, err := deps.AddPhone(sender.CustomerID, target)
			if err != nil {
				return Result{}, err
			}
			if r.OK {
				return reply(fmt.Sprintf("Nomor %s ditambahkan sebagai anggota keluarga.", target), nil), nil
			}
			if r.Reason == "full" {
				return reply(fmt.Sprintf("Kuota penuh (%d/%d). Hapus dulu salah satu nomor.", MaxPhones, MaxPhones), nil), nil
			}
			return reply("Nomor itu sudah terhubung ke akun lain.", nil), nil
		}
		phones, err := deps.ListPhones(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		var lines []string
		for _, p := range phones {
			l := "• " + p.Phone
			if p.Role == "primary" {
				l += " ⭐ utama"
			}
			lines = append(lines, l)
		}
		return reply(fmt.Sprintf("👨‍👩‍👧 *Nomor Terdaftar* (%d/%d)\n%s\n\n➕ Tambah: *TAMBAH NOMOR 08xxx*\n➖ Hapus: *HAPUS 628xxx*", len(phones), MaxPhones, strings.Join(lines, "\n")), nil), nil
	}

	var history []Turn
	if !expired {
		history = RecentHistory(input.Session.History, now)
	}
	var lastBot *Turn
	for i := range history {
		if history[i].R == "b" {
			lastBot = &history[i]
		}
	}
	if picked == "" && ackRe.MatchString(cmd) && (lastBot == nil || !strings.Contains(lastBot.T, "?")) {
		return done(Result{Action: "mute"}, nil), nil
	}
	if laughRe.MatchString(cmd) {
		return done(Result{Action: "mute"}, nil), nil
	}
	for _, chit := range smalltalk {
		if chit.re.MatchString(cmd) {
			return reply(chit.answers[seed%uint32(len(chit.answers))]+"\n\n_Ketik *MENU* untuk melihat layanan, atau langsung tulis keperluannya._", nil), nil
		}
	}

	toModel := func(facts *CustomerFacts, notice *string) (Result, error) {
		if facts != nil && sender.Kind == "customer" {
			ont, ontText, err := deps.Ont(sender.CustomerID, false)
			if err != nil {
				return Result{}, err
			}
			usage, err := deps.Usage(sender.CustomerID, false)
			if err != nil {
				return Result{}, err
			}
			f2 := *facts
			f2.Ont, f2.OntText, f2.OntSet, f2.Usage = ont, ontText, true, usage
			facts = &f2
		}
		return done(Result{Action: "llm",
			Text:        strPtr(LlmPrompt(text, sender, facts, deps.Config(), history, notice != nil)),
			Fallback:    strPtr(FallbackReply(text, sender, facts, notice != nil)),
			AdminNotice: notice}, nil), nil
	}

	hard := IsHardQuestion(text)
	detected := DetectIntent(text)
	ruleData := (detected == "ont" || detected == "devices" || detected == "usage") && !complaintRe.MatchString(NormalizeText(text))
	intent := detected
	if hard && !(detected == "human" || detected == "cancel" || detected == "relocate" || detected == "upgrade" || detected == "tempo" || detected == "paid") && !ruleData {
		intent = ""
	}

	if detected == "outage" && physicalRe.MatchString(NormalizeText(text)) {
		var f *CustomerFacts
		if sender.Kind == "customer" {
			var err error
			f, err = deps.Facts(sender.CustomerID)
			if err != nil {
				return Result{}, err
			}
		}
		var notice *string
		if f != nil && (!f.IsOnline || OpticalLevel(f.OpticalDbm) == "kritis") {
			st := "OFFLINE"
			if f.IsOnline {
				st = "online, redaman KRITIS"
			}
			n := fmt.Sprintf("🔧 LAPORAN KERUSAKAN FISIK dari %s — %s (ID %s), modem %s: %s", who, f.Name, f.Code, st, jsSlice(text, 300))
			notice = &n
		}
		return toModel(f, notice)
	}

	needAccount := func() (Result, error) {
		if picked == "" && wordCount(text) >= 4 {
			return toModel(nil, nil)
		}
		return reply("🙏 Mohon maaf, nomor ini belum terhubung ke akun internet.\nKetik *DAFTAR NOMOR* lalu masukkan ID pelanggan (ada di nota/tagihan), atau ketik *ADMIN* untuk dibantu petugas.", nil), nil
	}

	switch intent {
	case "human":
		return escalate(jsSlice(text, 200), "", ""), nil
	case "menu":
		if wordCount(text) <= 4 {
			if greetOnlyRe.MatchString(cmd) {
				var f *CustomerFacts
				if sender.Kind == "customer" {
					var err error
					f, err = deps.Facts(sender.CustomerID)
					if err != nil {
						return Result{}, err
					}
				}
				display := ""
				if f != nil {
					display = titleName(f.Name)
				}
				if display == "" {
					display = titleName(name)
				}
				s := session
				s.State = "greeted"
				s.Data = map[string]string{}
				return reply(customerGreeting(now, display, salam != ""), &s), nil
			}
			return reply(menuText(sender, deps.Config().Brand, ""), nil), nil
		}
	case "package":
		if deps.Config().PackageInfo != "" && wordCount(text) <= 6 {
			return reply(fmt.Sprintf("📦 *Paket Internet*\n%s\n\nMau pasang? Balas *PASANG BARU* ya, Kak. 😊", deps.Config().PackageInfo), nil), nil
		}
		if deps.Config().PackageInfo == "" && (picked != "" || wordCount(text) <= 3) {
			return reply("📦 *Paket Internet*\nInfo paket & harga terbaru dibantu langsung oleh petugas ya, Kak. 😊\nKetik *ADMIN* untuk tanya paket, atau *PASANG BARU* untuk daftar pemasangan.", nil), nil
		}
	case "register":
		if sender.Kind == "guest" {
			s := session
			s.State = "reg_name"
			s.Data = map[string]string{}
			return reply("🏠 *Pasang Baru*\nSiap dibantu, Kak! 😊 Boleh tahu *nama lengkap* Kakak?", &s), nil
		}
	case "bill", "outage":
		if sender.Kind != "customer" {
			return needAccount()
		}
		f, err := deps.Facts(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		if f == nil {
			return escalate("data pelanggan tidak ditemukan", "", ""), nil
		}
		if intent == "bill" {
			return reply(FormatBill(f, deps.Config().PaymentInfo), nil), nil
		}
		txt, notice := FormatOutage(f)
		return done(Result{Action: "reply", Text: &txt, AdminNotice: notice}, nil), nil
	case "wifi":
		if sender.Kind != "customer" {
			return needAccount()
		}
		if !wifiChangeRe.MatchString(NormalizeText(text)) && picked == "" {
			s := session
			s.State = "wifi_choice"
			s.Data = map[string]string{}
			return reply("📶 Soal WiFi, mana yang ingin dibantu?\n1️⃣ 🔑 Ganti nama/sandi WiFi\n2️⃣ 📡 WiFi bermasalah / lambat\n\n_Balas *1* atau *2*._", &s), nil
		}
		ont, ontText, err := deps.Ont(sender.CustomerID, false)
		if err != nil {
			return Result{}, err
		}
		if ont == nil {
			return reply(fmt.Sprintf("📶 Mohon maaf, ganti WiFi otomatis belum tersedia untuk modem ini (%s).\nSilakan ketik *0* atau *ADMIN* agar dibantu petugas ya 🙏", ontText), nil), nil
		}
		s := session
		s.State = "wifi_ssid"
		s.Data = map[string]string{}
		return reply("📶 *Ganti WiFi*\nKetik *nama WiFi baru* yang diinginkan.\nBila nama WiFi tidak diganti, ketik *TETAP*."+cancelHint, &s), nil
	case "ont", "devices", "usage":
		if sender.Kind != "customer" {
			return needAccount()
		}
		f, err := deps.Facts(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		if f == nil {
			return escalate("data pelanggan tidak ditemukan", "", ""), nil
		}
		if intent == "usage" {
			u, err := deps.Usage(sender.CustomerID, true)
			if err != nil {
				return Result{}, err
			}
			return reply(FormatUsage(f, u, seed), nil), nil
		}
		o, ontText, err := deps.Ont(sender.CustomerID, true)
		if err != nil {
			return Result{}, err
		}
		if o == nil {
			return reply(ontMissing(ontText), nil), nil
		}
		if intent == "ont" {
			return reply(FormatOnt(f, o), nil), nil
		}
		return reply(FormatDevices(f, o, blockAskRe.MatchString(NormalizeText(text)), seed), nil), nil
	case "reboot":
		if sender.Kind != "customer" {
			return needAccount()
		}
		s := session
		s.State = "reboot_confirm"
		s.Data = map[string]string{}
		return reply("🔄 *Restart Modem*\nModem akan dinyalakan ulang dan internet putus ±1-3 menit.\n\nLanjutkan? Balas *YA*, atau *BATAL*.", &s), nil
	case "thanks":
		if wordCount(text) <= 6 {
			return reply("Sama-sama 🙏 Terima kasih kembali telah menggunakan layanan kami.", nil), nil
		}
	case "cancel":
		return escalate(jsSlice(text, 200),
			"🙏 Kami sedih mendengarnya, Kak. Terima kasih sudah mempercayakan internetnya kepada kami selama ini.\n\n"+
				"Boleh tahu alasannya? Kalau karena gangguan atau biaya, petugas kami siap bantu cari solusinya, "+
				"termasuk *cuti berlangganan sementara*.\n\n💬 Permintaan Kakak sudah kami teruskan ke petugas, mohon ditunggu sebentar ya.",
			"⚠️ MINTA BERHENTI LANGGANAN (retensi, prioritas)"), nil
	case "tempo":
		if sender.Kind != "customer" {
			return needAccount()
		}
		f, err := deps.Facts(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		extra := ""
		if f != nil {
			owed := 0.0
			for _, i := range f.Unpaid {
				owed += i.Remaining
			}
			extra = fmt.Sprintf(" — %s (ID %s), tunggakan %s", f.Name, f.Code, rupiah(owed))
			if f.Isolir {
				extra += ", TERISOLIR"
			}
		}
		notice := fmt.Sprintf("💳 MINTA TEMPO BAYAR dari %s%s: %s", who, extra, jsSlice(text, 200))
		return done(Result{Action: "reply",
			Text:        strPtr("🙏 Terima kasih sudah mengabari, Kak. Permintaan *tempo pembayaran* sudah kami teruskan ke petugas untuk ditinjau.\nKami kabari secepatnya ya. 😊"),
			AdminNotice: &notice}, nil), nil
	case "paid":
		var f *CustomerFacts
		if sender.Kind == "customer" {
			var err error
			f, err = deps.Facts(sender.CustomerID)
			if err != nil {
				return Result{}, err
			}
		}
		if f != nil && f.LastProof != nil {
			amt := ""
			if f.LastProof.Amount != nil && *f.LastProof.Amount != 0 {
				amt = fmt.Sprintf(" (%s)", rupiah(*f.LastProof.Amount))
			}
			return reply(fmt.Sprintf("🙏 Bukti transfer Kakak%s sudah kami terima %s.\n%s", amt, WibTime(f.LastProof.At.UTC().Format("2006-01-02T15:04:05.000Z")), f.LastProof.Note), nil), nil
		}
		extra := ""
		if f != nil {
			extra = fmt.Sprintf(" — %s (ID %s)", f.Name, f.Code)
		}
		notice := fmt.Sprintf("🧾 KONFIRMASI BAYAR dari %s%s: %s", who, extra, jsSlice(text, 200))
		return done(Result{Action: "reply",
			Text:        strPtr("🙏 Terima kasih banyak, Kak!\n📸 Silakan kirim *foto/screenshot bukti transfernya* di sini, langsung kami cek otomatis dan *bukti lunas* kami kirim balik ke WhatsApp ini."),
			AdminNotice: &notice}, nil), nil
	case "relocate", "upgrade":
		if sender.Kind != "customer" {
			return needAccount()
		}
		f, err := deps.Facts(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
		code := ""
		if f != nil {
			code = f.Code
		}
		if intent == "relocate" {
			s := session
			s.State = "reloc_addr"
			s.Data = map[string]string{"code": code}
			return reply("🏠 *Pindah Alamat*\nSiap dibantu, Kak! 😊 Boleh tahu *alamat baru* lengkapnya (sertakan patokan) dan rencana tanggal pindahnya?", &s), nil
		}
		s := session
		s.State = "pkg_change"
		s.Data = map[string]string{"code": code}
		pkg := ""
		if deps.Config().PackageInfo != "" {
			pkg = "\n" + deps.Config().PackageInfo
		}
		return reply("📦 *Ganti Paket*"+pkg+"\n\nMau pindah ke paket yang mana, Kak? Ketik nama atau kecepatannya ya. 😊", &s), nil
	}

	var facts *CustomerFacts
	if sender.Kind == "customer" {
		var err error
		facts, err = deps.Facts(sender.CustomerID)
		if err != nil {
			return Result{}, err
		}
	}
	var notice *string
	if facts != nil && hard && detected == "outage" {
		_, n := FormatOutage(facts)
		notice = n
	}
	return toModel(facts, notice)
}
