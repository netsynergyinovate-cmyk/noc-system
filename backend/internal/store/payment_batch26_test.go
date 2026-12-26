package store

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Unit Batch 26: cek murni settle (penerima terpotong,
// 4 digit, nominal urut 1..n, tanggal tepi, ref),
// QR matriks vs uqr legacy (hash), struk PNG stdlib
// (dimensi/magic, deviasi Q4 font/logo), caption
// persis, trigger Kasir mock httptest (sukses
// allPaid/sebagian/non-JSON/ok:false/500/timeout/
// env kosong/redirect beda host). Mock saja.

func TestBatch26CheckProofVectors(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0,
		time.UTC) // 17.00 WIB
	acct := "1234567890"
	acctName := "SINTETIS PENERIMA BERSAMA"
	accounts := []bankAccount26{
		{accountName: &acctName, accountNumber: &acct}}
	unpaid := []unpaidInvoice26{
		{code: "INV-A", remaining: 250000},
		{code: "INV-B", remaining: 100000},
	}
	var amount int64 = 350000
	paidAt := "2026-12-20T16:00"
	read := ReceiptRead26{Success: true, Amount: &amount,
		RecipientName:    "SINTETIS PENERIMA",
		RecipientAccount: "****7890",
		Reference:        "TRX-123456", PaidAt: &paidAt}
	chk := checkProof26(read, accounts, unpaid, now, false)
	if !chk.ok || len(chk.reasons) != 0 ||
		len(chk.invoices) != 2 {
		t.Fatalf("lolos 2 bulan = %+v", chk)
	}
	// Penerima terpotong prefix dua arah + 4 digit salah.
	read.RecipientAccount = "****1111"
	chk = checkProof26(read, accounts, unpaid, now, false)
	if len(chk.reasons) != 1 ||
		!strings.HasPrefix(chk.reasons[0], "penerima ") {
		t.Fatalf("4 digit salah = %v", chk.reasons)
	}
	read.RecipientAccount = "****7890"
	// Tanpa metode bank.
	chk = checkProof26(read, nil, unpaid, now, false)
	if len(chk.reasons) != 1 || chk.reasons[0] !=
		"rekening tujuan belum diatur di Metode bayar" {
		t.Fatalf("tanpa bank = %v", chk.reasons)
	}
	// Nominal tidak pas urutan: 100rb bukan prefix.
	amount = 100000
	chk = checkProof26(read, accounts, unpaid, now, false)
	if len(chk.reasons) != 1 ||
		!strings.HasPrefix(chk.reasons[0], "nominal Rp100.000") {
		t.Fatalf("nominal = %v", chk.reasons)
	}
	gap := amountGap26(&amount, unpaid)
	if gap == nil || *gap != 150000 ||
		!strings.Contains(gapText26(amount, *gap), "kurang") ||
		!amountOnly26(chk.reasons) {
		t.Fatalf("gap/amountOnly = %v %v", gap, chk.reasons)
	}
	amount = 350000
	// Tanggal >7 hari, masa depan >10 menit, mustahil
	// 31 Feb geser 3 Mar ala JS lalu terlalu lama.
	for _, paid := range []string{
		"2026-12-12T16:00", "2026-12-20T17:11",
		"2026-02-31",
	} {
		read.PaidAt = &paid
		chk = checkProof26(read, accounts, unpaid, now, false)
		if len(chk.reasons) != 1 ||
			(!strings.HasPrefix(chk.reasons[0], "tanggal bayar") &&
				!strings.HasPrefix(chk.reasons[0], "transfer ") &&
				!strings.HasPrefix(chk.reasons[0], "tanggal transfer")) {
			t.Fatalf("paidAt %s = %v", paid, chk.reasons)
		}
	}
	read.PaidAt = &paidAt
	// Ref dipakai + ref pendek.
	chk = checkProof26(read, accounts, unpaid, now, true)
	if len(chk.reasons) != 1 ||
		!strings.Contains(chk.reasons[0], "sudah pernah dipakai") {
		t.Fatalf("ref dipakai = %v", chk.reasons)
	}
	read.Reference = "12345"
	chk = checkProof26(read, accounts, unpaid, now, false)
	if len(chk.reasons) != 1 ||
		!strings.Contains(chk.reasons[0], "tidak terbaca") {
		t.Fatalf("ref pendek = %v", chk.reasons)
	}
	// wibToDate mustahil persis JS.
	bad := "2026-13-01"
	if _, ok := wibToDate26(&bad); ok {
		t.Errorf("bulan 13 harus invalid")
	}
	feb := "2026-02-31"
	d, ok := wibToDate26(&feb)
	if !ok || d.Month() != time.March || d.Day() != 3 {
		t.Errorf("31 Feb -> %v ok=%v", d, ok)
	}
	noHour := "2026-12-20"
	d, ok = wibToDate26(&noHour)
	if !ok || d.UTC().Hour() != 5 { // 12.00 WIB = 05.00 UTC
		t.Errorf("tanpa jam -> %v", d)
	}
	// Words ß -> SS, cleanRef.
	if words26("straße") != "STRASSE" {
		t.Errorf("words ß = %q", words26("straße"))
	}
	if cleanRef26(" trx-123.456 ") != "TRX123456" {
		t.Errorf("cleanRef = %q", cleanRef26(" trx-123.456 "))
	}
}

func TestBatch26QRMatrixMatchesUqr(t *testing.T) {
	// URL verifikasi byte-mode versi 6 sama uqr legacy;
	// pilihan mask boleh beda skor penalti, isi
	// codewords wajib sama: modul data Go di-unmask
	// mask-nya identik persis modul data uqr (mask 2)
	// di-unmask.
	url := "https://example.test/verifikasi/" +
		"kr-12345678-1234-1234-1234-123456789abc." +
		"AAAAAAAAAAAAAAAA"
	matrix, err := encodeQR26(url)
	if err != nil || len(matrix) != 41 {
		t.Fatalf("QR URL size=%d err=%v", len(matrix), err)
	}
	uqrRows := []string{
		"11111110000010111010100000100101001111111",
		"10000010011110100010101010010100101000001",
		"10111010101000010000000100110111001011101",
		"10111010101111001010111100001000101011101",
		"10111010100110101001010111100011001011101",
		"10000010101110110110100000111000101000001",
		"11111110101010101010101010101010101111111",
		"00000000111010111010011010011000100000000",
		"10111110010111010100101001110101001111100",
		"11001101011100100011111100001001111010110",
		"01110010100101110110100001110010110010000",
		"00000100001001101010110000010001100111000",
		"00110111111100100110000001010111000001110",
		"01010001101000000000111011111000010010101",
		"10111110010100000011010000000000110111110",
		"00010101100001110001111010101010001001000",
		"01110010010011111001011011101110110100101",
		"10001101010001111110110111000001001110011",
		"00100110100110011100110001111010001011000",
		"10011100000010001110011111001001001010000",
		"10111111110000000000110000111010000011111",
		"00001101001001010111011110000101011110011",
		"11110011101010001010111000110010001111000",
		"11010101010110111000110000111011000011010",
		"10111010000010111101000111011100010100011",
		"00101001111111001011110100001011001011010",
		"10101110100010110110000011111110110100000",
		"01111101000011011001111000111011100011000",
		"00001011100010110110100011001111000001110",
		"11010001010111111000011000110000110110011",
		"10110010110101010010110110011000111101010",
		"10110100010100101000011100110000011011010",
		"10100010111011000000011111111110111111100",
		"00000000100001000010100100000101100010011",
		"11111110001100111010101010010101101010100",
		"10000010101100010000000110101110100010011",
		"10111010111000101010011010011000111111100",
		"10111010101110010001000111100011010100000",
		"10111010101011001110001011111010011111000",
		"10000010011111010000111010000001111011010",
		"11111110111111100100101101110101001110000",
	}
	isFunc := func(x, y int) bool {
		size := 41
		return (x < 8 && y < 8) ||
			(x >= size-8 && y < 8) ||
			(x < 8 && y >= size-8) || x == 6 || y == 6 ||
			(y == 8 && (x < 9 || x >= size-8)) ||
			(x == 8 && y < 9) ||
			(x == 8 && y >= size-8) ||
			(x >= 32 && x <= 36 && y >= 32 && y <= 36) ||
			(x >= 4 && x <= 8 && y >= 32 && y <= 36) ||
			(x >= 32 && x <= 36 && y >= 4 && y <= 8)
	}
	best := 1 << 30
	for mask := 0; mask < 8; mask++ {
		diff := 0
		for y := 0; y < 41; y++ {
			for x := 0; x < 41; x++ {
				if isFunc(x, y) {
					continue
				}
				goBit := matrix[y][x] != maskBit26(mask, x, y)
				uqrBit := (uqrRows[y][x] == '1') !=
					maskBit26(2, x, y)
				if goBit != uqrBit {
					diff++
				}
			}
		}
		if diff < best {
			best = diff
		}
	}
	if best != 0 {
		t.Fatalf("isi QR beda uqr: selisih modul %d", best)
	}
	if _, err := encodeQR26(strings.Repeat("x", 300)); err == nil {
		t.Errorf("QR terlalu panjang harus error (skip struk)")
	}
}

func TestBatch26ReceiptCaptionAndPNG(t *testing.T) {
	paidAt := time.Date(2026, 12, 20, 11, 42, 0, 0,
		time.UTC)
	pkg := "Paket 20 Mbps"
	input := receiptInput26{
		kind: "transfer", code: "INV-SINTETIS-1",
		custName: "Pelanggan Sintetis", custID: "CUST1",
		packageName: &pkg, amount: 250000, paidAt: paidAt,
	}
	caption := receiptCaption26(input, &pkg,
		"NET.SI Sintetis")
	for _, want := range []string{
		"✅ *PEMBAYARAN OTOMATIS DIVERIFIKASI*",
		"*NET.SI SINTETIS*",
		"Halo Bapak/Ibu *Pelanggan Sintetis*,",
		"• *No. Invoice:* `INV-SINTETIS-1`",
		"• *Waktu Verifikasi:* 20 Desember 2026 pukul 18.42 WIB",
		"• *Total Tagihan:* *Rp 250.000*",
		"• *Status Transaksi:* ✅ *LUNAS*",
	} {
		if !strings.Contains(caption, want) {
			t.Errorf("caption kurang %q:\n%s", want, caption)
		}
	}
	periode := "2026-12-01"
	payDate := "2026-12-20"
	pngBytes, err := renderReceiptPNG26(receiptRenderInput26{
		inv: receiptInvoice26{
			invoiceCode: "INV-SINTETIS-1", custID: "CUST1",
			custName: "Pelanggan Sintetis",
			periode:  &periode, amount: 250000,
			serviceProfile: &pkg, payDate: &payDate,
		},
		brand: "NET.SI Sintetis",
		methods: []PaymentMethod26{{Kind: "bank",
			Name: "Bank Sintetis"}},
		verifyURL: "https://example.test/verifikasi/kr-uji.AAAA",
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	cfg, err := png.DecodeConfig(
		strings.NewReader(string(pngBytes)))
	if err != nil || cfg.Width != 900 || cfg.Height != 1120 {
		t.Fatalf("PNG = %+v err=%v bytes=%d",
			cfg, err, len(pngBytes))
	}
	if len(pngBytes) < 5000 {
		t.Errorf("PNG terlalu kecil: %d", len(pngBytes))
	}
}

func kasirMock26(t *testing.T, handler http.HandlerFunc,
	timeout time.Duration) (*Batch26Store, *string, *[]byte) {
	t.Helper()
	var gotSecret string
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			gotSecret = r.Header.Get("x-noc-secret")
			gotBody, _ = io.ReadAll(r.Body)
			if r.URL.Path != "/api/whatsapp" {
				t.Errorf("path trigger = %s", r.URL.Path)
			}
			handler(w, r)
		}))
	t.Cleanup(server.Close)
	env := map[string]string{
		"KASIR_API_URL":        server.URL,
		"KASIR_WEBHOOK_SECRET": "secret-sintetis",
	}
	s := &Batch26Store{
		Env:          func(k string) string { return env[k] },
		KasirTimeout: timeout,
	}
	return s, &gotSecret, &gotBody
}

func triggerPayload26() kasirPayload26 {
	return kasirPayload26{
		claimID: "klaim-sintetis", customerCode: "CUST1",
		customerName:  "Pelanggan Sintetis",
		nocCustomerID: "cust-uuid", phone: "628123456789",
		invoices: []KasirInvoice26{
			{Code: "INV-A", Amount: 250000}},
		amount: 250000, bank: "Bank Sintetis",
		bankRef: "TRX123456",
		paidAt:  "2026-12-20T09:00:00.000Z",
	}
}

func TestBatch26KasirTriggerMock(t *testing.T) {
	// Sukses allPaid + header/body persis.
	s, secret, body := kasirMock26(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"ok":true,` +
				`"allPaid":true,"results":[{"invoiceCode":"INV-A",` +
				`"runsnetStatus":"success","asing":1}]}`))
		}, 5*time.Second)
	res := s.triggerKasir26(context.Background(),
		triggerPayload26())
	if !res.Configured || !res.OK || !res.AllPaid {
		t.Fatalf("sukses = %+v", res)
	}
	if *secret != "secret-sintetis" {
		t.Errorf("header secret salah")
	}
	var sent map[string]any
	if err := json.Unmarshal(*body, &sent); err != nil ||
		sent["action"] != "noc-verified-payment" ||
		sent["claimId"] != "klaim-sintetis" ||
		sent["amount"] != float64(250000) {
		t.Fatalf("body trigger = %s err=%v", *body, err)
	}
	// Results mentah termasuk kunci asing diteruskan.
	if len(res.Results) != 1 ||
		!strings.Contains(string(res.Results[0].Raw), "asing") {
		t.Errorf("results mentah = %+v", res.Results)
	}
	// Sebagian: ok tapi tidak allPaid.
	s, _, _ = kasirMock26(t,
		func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"ok":true,` +
				`"allPaid":false,"results":[{"invoiceCode":"INV-A",` +
				`"runsnetStatus":"pending"}]}`))
		}, 5*time.Second)
	res = s.triggerKasir26(context.Background(),
		triggerPayload26())
	if !res.OK || res.AllPaid {
		t.Fatalf("sebagian = %+v", res)
	}
	// Non-JSON, ok:false, HTTP 500.
	for _, reply := range []struct {
		status int
		body   string
	}{
		{200, "bukan json"},
		{200, `{"ok":false,"message":"tolak sintetis"}`},
		{500, `{"ok":true}`},
	} {
		s, _, _ = kasirMock26(t,
			func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(reply.status)
				_, _ = w.Write([]byte(reply.body))
			}, 5*time.Second)
		res = s.triggerKasir26(context.Background(),
			triggerPayload26())
		if res.OK || !res.Configured {
			t.Errorf("gagal %d %s = %+v",
				reply.status, reply.body, res)
		}
	}
	// Env kosong: configured false, nol panggilan.
	empty := &Batch26Store{
		Env: func(string) string { return "" }}
	res = empty.triggerKasir26(context.Background(),
		triggerPayload26())
	if res.Configured || res.OK {
		t.Fatalf("env kosong = %+v", res)
	}
	// Timeout kecil vs server lambat.
	s, _, _ = kasirMock26(t,
		func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}, 50*time.Millisecond)
	res = s.triggerKasir26(context.Background(),
		triggerPayload26())
	if res.OK || !strings.Contains(
		strings.ToLower(res.Message), "timeout") {
		t.Fatalf("timeout = %+v", res)
	}
	// Redirect beda host ditolak (deviasi aman).
	s, _, _ = kasirMock26(t,
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r,
				"https://asing.example.test/api/whatsapp",
				http.StatusFound)
		}, 5*time.Second)
	res = s.triggerKasir26(context.Background(),
		triggerPayload26())
	if res.OK {
		t.Fatalf("redirect beda host harus gagal: %+v", res)
	}
}

// Perbaikan review Batch 26: P2-1 validasi URL/
// redirect/Proxy trigger Kasir + minor Dewi
// (alasan penerima mentah, whitespace non-JSON,
// result success tanpa invoiceCode deviasi aman).
func TestBatch26KasirTriggerURLGuard(t *testing.T) {
	// URL sah: https host apa pun + http loopback.
	for _, raw := range []string{
		"https://kasir.example.test",
		"https://kasir.example.test:8443/prefix/",
		"https://192.168.1.10/kasir",
		"http://127.0.0.1:3000", "http://localhost:3000",
		"http://[::1]:3000",
	} {
		if _, ok := validateKasirURL26(raw); !ok {
			t.Errorf("URL sah ditolak: %s", raw)
		}
	}
	// URL ditolak sebelum panggilan: http non-
	// loopback (termasuk metadata), userinfo,
	// query, fragment, skema asing, host kosong.
	for _, raw := range []string{
		"http://kasir.example.test",
		"http://169.254.169.254/latest/meta-data",
		"http://localhost.evil.example.test",
		"https://user:pass@kasir.example.test",
		"https://kasir.example.test?x=1",
		"https://kasir.example.test#frag",
		"ftp://kasir.example.test", "kasir.example.test",
		"https:///api/whatsapp", `https:\\kasir.example.test`,
	} {
		if _, ok := validateKasirURL26(raw); ok {
			t.Errorf("URL berbahaya lolos: %s", raw)
		}
		env := map[string]string{
			"KASIR_API_URL":        raw,
			"KASIR_WEBHOOK_SECRET": "CANARY26-SECRET",
		}
		s := &Batch26Store{Env: func(k string) string {
			return env[k]
		}}
		res := s.triggerKasir26(context.Background(),
			triggerPayload26())
		if !res.Configured || res.OK ||
			strings.Contains(res.Message, "CANARY26") ||
			strings.Contains(res.Message, "kasir.example") {
			t.Errorf("trigger URL %s = %+v", raw, res)
		}
	}
	// Proxy nil: klien bawaan + transport custom.
	for _, in := range []*http.Client{nil, {Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}} {
		out := kasirHTTPClient26(in)
		tr, ok := out.Transport.(*http.Transport)
		if !ok || tr.Proxy != nil {
			t.Errorf("Proxy tidak nil: %#v", out.Transport)
		}
	}
	// Kebijakan redirect langsung: downgrade
	// skema sama host+path persis tetap ditolak.
	policy := kasirHTTPClient26(nil).CheckRedirect
	via := []*http.Request{{URL: mustURL26(t,
		"https://kasir.example.test/api/whatsapp")}}
	for _, target := range []string{
		"http://kasir.example.test/api/whatsapp",
		"https://kasir.example.test/lain",
		"https://kasir.example.test/api/whatsapp?x=1",
		"https://user@kasir.example.test/api/whatsapp",
	} {
		req := &http.Request{URL: mustURL26(t, target)}
		if err := policy(req, via); err == nil {
			t.Errorf("redirect lolos: %s", target)
		}
	}
	if err := policy(&http.Request{URL: mustURL26(t,
		"https://kasir.example.test/api/whatsapp")},
		via); err != nil {
		t.Errorf("redirect sama persis ditolak: %v", err)
	}
	// Redirect pindah path se-host: target nol
	// menerima secret/body.
	var targetHits int
	var targetSecret string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/whatsapp", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/lain", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/lain", func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		targetSecret = r.Header.Get("x-noc-secret")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	env := map[string]string{"KASIR_API_URL": server.URL,
		"KASIR_WEBHOOK_SECRET": "secret-sintetis"}
	s := &Batch26Store{Env: func(k string) string { return env[k] },
		KasirTimeout: 5 * time.Second}
	if res := s.triggerKasir26(context.Background(),
		triggerPayload26()); res.OK {
		t.Fatalf("redirect pindah path harus gagal: %+v", res)
	}
	if targetHits != 0 || targetSecret != "" {
		t.Errorf("target redirect kena %d secret=%q",
			targetHits, targetSecret)
	}
	// Downgrade https->http se-host ditolak,
	// target http nol menerima secret.
	var downHits int
	down := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			downHits++
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer down.Close()
	tlsServer := httptest.NewTLSServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r,
				down.URL+"/api/whatsapp",
				http.StatusTemporaryRedirect)
		}))
	defer tlsServer.Close()
	env["KASIR_API_URL"] = tlsServer.URL
	s.HTTPClient = &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true}, // mock lokal saja
	}}
	if res := s.triggerKasir26(context.Background(),
		triggerPayload26()); res.OK || downHits != 0 {
		t.Errorf("downgrade = %+v downHits=%d", res, downHits)
	}
	s.HTTPClient = nil
	// Redirect sama skema+host+path tetap jalan.
	hits := 0
	same := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			hits++
			if hits == 1 {
				http.Redirect(w, r, "/api/whatsapp",
					http.StatusTemporaryRedirect)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"allPaid":true,` +
				`"results":[{"invoiceCode":"INV-A",` +
				`"runsnetStatus":"success"}]}`))
		}))
	defer same.Close()
	env["KASIR_API_URL"] = same.URL
	if res := s.triggerKasir26(context.Background(),
		triggerPayload26()); !res.OK || !res.AllPaid || hits != 2 {
		t.Errorf("redirect sama path = %+v hits=%d", res, hits)
	}
	// Whitespace saja = non-JSON legacy; body
	// kosong = {} ok; success tanpa invoiceCode
	// tetap allPaid + cache lokal no-op aman.
	for _, tc := range []struct {
		body   string
		wantOK bool
	}{
		{" ", false}, {"\n\t", false}, {"", true},
		{`{"ok":true,"allPaid":true,"results":[` +
			`{"runsnetStatus":"success"}]}`, true},
	} {
		s2, _, _ := kasirMock26(t,
			func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}, 5*time.Second)
		res := s2.triggerKasir26(context.Background(),
			triggerPayload26())
		if res.OK != tc.wantOK {
			t.Errorf("body %q = %+v", tc.body, res)
		}
		if tc.wantOK && strings.Contains(tc.body, "success") &&
			(!res.AllPaid || len(res.Results) != 1 ||
				res.Results[0].InvoiceCode != "") {
			t.Errorf("success tanpa invoiceCode = %+v", res)
		}
		(&Batch26Store{}).applyPaidBillingLocally26(
			context.Background(), &customer26{}, res)
	}
	// Alasan penerima mentah persis legacy (tanpa
	// escape %q Go untuk quote/backslash/newline).
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	acct, acctName := "1234567890", "SINTETIS PENERIMA BERSAMA"
	var amount int64 = 250000
	paidAt := "2026-12-20T16:00"
	read := ReceiptRead26{Success: true, Amount: &amount,
		RecipientName:    "A\"B\\C\nD",
		RecipientAccount: "****9999",
		Reference:        "TRX-123456", PaidAt: &paidAt}
	chk := checkProof26(read, []bankAccount26{
		{accountName: &acctName, accountNumber: &acct}},
		[]unpaidInvoice26{{code: "INV-A", remaining: 250000}},
		now, false)
	want := "penerima \"A\"B\\C\nD\" ****9999 bukan rekening kita"
	if len(chk.reasons) != 1 || chk.reasons[0] != want {
		t.Errorf("alasan penerima = %q mau %q",
			chk.reasons, want)
	}
}

func mustURL26(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
