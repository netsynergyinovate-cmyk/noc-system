package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Fake RunsNet lokal saja; kredensial sintetis, nol layanan asli.
func newPullStore(url string) *CustomersWriteStore {
	s := NewCustomersWriteStore(nil, "secret-sintetis-uji-32-karakter!!",
		RunsnetEnvConfig{
			URL: url, Username: "operator@sintetis.local",
			Password: "sandi-sintetis", Target: "TARGET-SINTETIS",
		})
	s.pullSleep = func(context.Context, time.Duration) error { return nil }
	return s
}

func runsnetRow(custID, name, status string) []any {
	return []any{
		`<input value="` + custID + `">`, custID, name, "Paket Sintetis",
		"", "Prepaid", "2026-01-01", "2026-01-02", "2027-01-02",
		"Terhubung", status, "",
	}
}

func TestRunsnetPullLoginScrapePagination(t *testing.T) {
	var loginForm, scrapeCookie, scrapeTarget string
	var starts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login.php":
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi-awal"})
			_, _ = w.Write([]byte("login"))
		case "/view/control/bagan_login.php":
			_ = r.ParseForm()
			loginForm = r.Form.Get("username") + "|" + r.Form.Get("password") +
				"|" + r.Form.Get("simpan") + "|" + r.Header.Get("Cookie") +
				"|" + r.Header.Get("Referer")
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi-final"})
		case "/view/model/previewc/query/pelanggan.php":
			_ = r.ParseForm()
			scrapeCookie = r.Header.Get("Cookie")
			scrapeTarget = r.URL.Query().Get("target")
			starts = append(starts, r.Form.Get("start")+"/"+r.Form.Get("length"))
			start := r.Form.Get("start")
			var rows [][]any
			if start == "0" {
				for i := 0; i < 100; i++ {
					rows = append(rows, runsnetRow(
						fmt.Sprintf("CUST%04d", i),
						"<b>Nama&nbsp;Sintetis</b>", "Active"))
				}
				// Baris custId kosong dilewati, nama/status fallback.
				rows[0] = []any{"", "", "", "", "", "", "", "", "", "", "", ""}
				rows[1] = runsnetRow("CUST0001", "", "")
			} else {
				for i := 100; i < 150; i++ {
					rows = append(rows, runsnetRow(
						fmt.Sprintf("CUST%04d", i), "Nama Sintetis", "Isolir"))
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"recordsFiltered": 150, "data": rows})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	s := newPullStore(server.URL)
	cfg, err := s.resolveRunsnetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.loginRunsnet(context.Background(), cfg)
	if err != nil || session != "sesi-final" {
		t.Fatalf("login session=%q err=%v", session, err)
	}
	if !strings.Contains(loginForm, "operator@sintetis.local|sandi-sintetis||PHPSESSID=sesi-awal|") ||
		!strings.HasSuffix(loginForm, "/login.php") {
		t.Fatalf("form login = %s", loginForm)
	}
	rows, err := s.scrapeRunsnetCustomers(context.Background(), cfg, session)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 149 {
		t.Fatalf("rows = %d, mau 149 (1 custId kosong dilewati)", len(rows))
	}
	if scrapeCookie != "PHPSESSID=sesi-final" || scrapeTarget != "TARGET-SINTETIS" {
		t.Fatalf("scrape cookie=%s target=%s", scrapeCookie, scrapeTarget)
	}
	if strings.Join(starts, ",") != "0/100,100/100" {
		t.Fatalf("paginasi starts = %v", starts)
	}
	if rows[0].custID != "CUST0001" || rows[0].name != "CUST0001" ||
		rows[0].status != "Active" {
		t.Fatalf("fallback nama/status = %+v", rows[0])
	}
	if rows[1].name != "Nama Sintetis" || rows[1].serviceProfile != "Paket Sintetis" ||
		!strings.Contains(rows[1].rawJSON, "CUST0002") {
		t.Fatalf("stripHtml/rawJson = %+v", rows[1])
	}
}

func TestRunsnetPullRetryAndIncomplete(t *testing.T) {
	var scrapeHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login.php":
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi"})
		case "/view/control/bagan_login.php":
			http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sesi"})
		case "/view/model/previewc/query/pelanggan.php":
			if scrapeHits.Add(1) <= 2 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"recordsFiltered": 1,
				"data":            [][]any{runsnetRow("CUST1", "Satu", "Active")}})
		}
	}))
	defer server.Close()
	s := newPullStore(server.URL)
	cfg, _ := s.resolveRunsnetConfig(context.Background())
	session, err := s.loginRunsnet(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.scrapeRunsnetCustomers(context.Background(), cfg, session)
	if err != nil || len(rows) != 1 || scrapeHits.Load() != 3 {
		t.Fatalf("retry 502 rows=%d hits=%d err=%v", len(rows), scrapeHits.Load(), err)
	}

	// Data tidak lengkap: total 200, halaman kedua kosong -> throw.
	incomplete := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("start") == "0" {
			rows := make([][]any, 100)
			for i := range rows {
				rows[i] = runsnetRow(fmt.Sprintf("CUST%04d", i), "Nama", "Active")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"recordsFiltered": 200, "data": rows})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"recordsFiltered": 200, "data": [][]any{}})
	}))
	defer incomplete.Close()
	s2 := newPullStore(incomplete.URL)
	cfg2, _ := s2.resolveRunsnetConfig(context.Background())
	if _, err := s2.scrapeRunsnetCustomers(
		context.Background(), cfg2, "sesi"); err == nil ||
		!strings.Contains(err.Error(), "tidak lengkap: 100 dari 200") {
		t.Fatalf("tidak lengkap err = %v", err)
	}

	// HTTP 500 scrape: throw tanpa retry, pesan status saja.
	var hits500 atomic.Int32
	server500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits500.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server500.Close()
	s3 := newPullStore(server500.URL)
	cfg3, _ := s3.resolveRunsnetConfig(context.Background())
	if _, err := s3.scrapeRunsnetCustomers(
		context.Background(), cfg3, "sesi"); err == nil ||
		!strings.Contains(err.Error(), "HTTP 500") || hits500.Load() != 1 {
		t.Fatalf("scrape 500 err=%v hits=%d", err, hits500.Load())
	}
}

func TestRunsnetPullConfigAndLoginFail(t *testing.T) {
	// Tanpa config DB/env: gagal sebelum jaringan, tanpa fallback.
	empty := NewCustomersWriteStore(nil, "secret", RunsnetEnvConfig{})
	if _, err := empty.resolveRunsnetConfig(context.Background()); err == nil {
		t.Fatal("config kosong harus gagal")
	}
	// Skema/userinfo URL ditolak (SSRF batas minimum).
	for _, rawURL := range []string{
		"ftp://sintetis.example.test",
		"https://user@sintetis.example.test",
		"https://sintetis.example.test/?x=1",
		"bukan-url",
	} {
		s := newPullStore(rawURL)
		if _, err := s.resolveRunsnetConfig(context.Background()); err == nil {
			t.Errorf("URL %s harus ditolak", rawURL)
		}
	}
	// Login tanpa cookie sesi sama sekali: gagal pesan legacy.
	noCookie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer noCookie.Close()
	s := newPullStore(noCookie.URL)
	cfg, _ := s.resolveRunsnetConfig(context.Background())
	if _, err := s.loginRunsnet(context.Background(), cfg); err == nil ||
		!strings.Contains(err.Error(), "Gagal mendapatkan session login") {
		t.Fatalf("login tanpa sesi err = %v", err)
	}
	// Retry jaringan habis: pesan kelas saja, tanpa URL/secret.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	s4 := newPullStore(deadURL)
	s4.pullTimeout = time.Second
	cfg4, _ := s4.resolveRunsnetConfig(context.Background())
	_, err := s4.loginRunsnet(context.Background(), cfg4)
	if err == nil || !strings.Contains(err.Error(), "setelah 3 percobaan") ||
		strings.Contains(err.Error(), "sandi-sintetis") ||
		strings.Contains(err.Error(), deadURL) {
		t.Fatalf("jaringan mati err = %v", err)
	}
}

// --- Regresi gerbang korpus Batch 7: 4 tepi parsing pullFresh ---

// scrapeRawBody menjalankan scrape satu halaman terhadap mock lokal
// yang membalas body mentah persis (bentuk menyimpang korpus).
func scrapeRawBody(t *testing.T, body string) (rows []parsedRunsnetCustomer, hits int32, rawQuery string, query map[string][]string, err error) {
	t.Helper()
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		rawQuery = r.URL.RawQuery
		query = r.URL.Query()
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	s := newPullStore(server.URL)
	cfg, cerr := s.resolveRunsnetConfig(context.Background())
	if cerr != nil {
		t.Fatal(cerr)
	}
	rows, err = s.scrapeRunsnetCustomers(context.Background(), cfg, "sesi-sintetis")
	return rows, count.Load(), rawQuery, query, err
}

// Blocker 1: recordsFiltered string "3" legacy 200, Go lama 500.
func TestRunsnetPullTotalString(t *testing.T) {
	rows, hits, _, _, err := scrapeRawBody(t, `{"recordsFiltered":"3","data":[
		["","cust-a","Nama A"],["","cust-b","Nama B"],["","cust-c","Nama C"]]}`)
	if err != nil || len(rows) != 3 || hits != 1 ||
		rows[0].custID != "cust-a" || rows[2].custID != "cust-c" {
		t.Fatalf("total string rows=%+v hits=%d err=%v", rows, hits, err)
	}
	// Koersi Number() bentuk lain: semua 1 halaman 1 baris lolos.
	for _, total := range []string{`"1"`, `true`, `[1]`, `{"x":1}`,
		`"abc"`, `" 0x1 "`, `null`, ``} {
		field := `"recordsFiltered":` + total + `,`
		if total == "" {
			field = ""
		}
		rows, hits, _, _, err := scrapeRawBody(t,
			`{`+field+`"data":[["","cust-a","Nama A"]]}`)
		if err != nil || len(rows) != 1 || hits != 1 {
			t.Errorf("total %q rows=%d hits=%d err=%v", total, len(rows), hits, err)
		}
	}
	// Total string tak lengkap: assertComplete ikut memeriksa
	// (legacy menerimanya parsial; pengetatan ini disengaja aman).
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		_ = r.ParseForm()
		data := [][]any{}
		if r.Form.Get("start") == "0" {
			for i := 0; i < 100; i++ {
				data = append(data, runsnetRow(fmt.Sprintf("CUST%04d", i), "Nama", "Active"))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"recordsFiltered": "250", "data": data})
	}))
	defer server.Close()
	s := newPullStore(server.URL)
	cfg, _ := s.resolveRunsnetConfig(context.Background())
	if _, err := s.scrapeRunsnetCustomers(context.Background(), cfg, "sesi"); err == nil ||
		!strings.Contains(err.Error(), "tidak lengkap: 100 dari 250") || count.Load() != 2 {
		t.Fatalf("total string tak lengkap err=%v hits=%d", err, count.Load())
	}
}

// Blocker 2: baris data non-array/string legacy koersi JS 200.
func TestRunsnetPullBarisNonArray(t *testing.T) {
	rows, _, _, _, err := scrapeRawBody(t, `{"recordsFiltered":4,"data":[
		["<input value=\"cust-a\">","cust-a","Nama A","Paket","-","Postpaid",
		 "01/01/2026","02/01/2026","02/01/2027","Terhubung","Active",""],
		"bukan-array",123,true]}`)
	if err != nil || len(rows) != 2 {
		t.Fatalf("baris non-array rows=%+v err=%v", rows, err)
	}
	// Indeks string per karakter persis JS: u/k/a/-/a/r/r/a/y.
	sampah := rows[1]
	if sampah.custID != "u" || sampah.name != "k" ||
		sampah.serviceProfile != "a" || sampah.typ != "-" ||
		sampah.spkDate != "a" || sampah.activeDate != "r" ||
		sampah.expiredDate != "r" || sampah.connectivity != "a" ||
		sampah.status != "y" || sampah.rawJSON != `"bukan-array"` {
		t.Fatalf("baris string = %+v", sampah)
	}
	// Baris objek diindeks per kunci "i"; raw_json kunci indeks naik.
	rows, _, _, _, err = scrapeRawBody(t, `{"recordsFiltered":1,"data":[
		{"2":"Nama Obj","1":"obj-satu","10":"Isolir","0":"<input value=\"x\">"}]}`)
	if err != nil || len(rows) != 1 || rows[0].custID != "obj-satu" ||
		rows[0].name != "Nama Obj" || rows[0].status != "Isolir" ||
		rows[0].rawJSON != `{"0":"<input value=\"x\">","1":"obj-satu","2":"Nama Obj","10":"Isolir"}` {
		t.Fatalf("baris objek rows=%+v err=%v", rows, err)
	}
	// Baris string emoji: indeks code unit UTF-16, belahan surrogate
	// jadi U+FFFD seperti terkirim legacy ke DB.
	rows, _, _, _, err = scrapeRawBody(t,
		`{"recordsFiltered":1,"data":["😀abc"]}`)
	if err != nil || len(rows) != 1 || rows[0].custID != "\ufffd" ||
		rows[0].name != "a" {
		t.Fatalf("baris emoji rows=%+v err=%v", rows, err)
	}
	// Baris null: legacy TypeError, nol baris kembali.
	if rows, _, _, _, err := scrapeRawBody(t,
		`{"recordsFiltered":2,"data":[["","cust-a","Nama A"],null]}`); err == nil || rows != nil {
		t.Fatalf("baris null rows=%+v err=%v", rows, err)
	}
	// Bentuk data/halaman lain persis legacy.
	for body, mauErr := range map[string]bool{
		`{"recordsFiltered":3,"data":"abc"}`:        false,
		`{"recordsFiltered":0,"data":{"length":0}}`: false,
		`{"recordsFiltered":5,"data":5}`:            true,
		`{"recordsFiltered":5,"data":true}`:         true,
		`{"recordsFiltered":5,"data":{"length":2}}`: true,
		`null`:                                   true,
		`"halaman"`:                              false,
		`[1,2]`:                                  false,
		`{"recordsFiltered":0,"data":[]} sampah`: true,
		`{"recordsFiltered":0,"data":[]}]`:       true,
	} {
		rows, _, _, _, err := scrapeRawBody(t, body)
		if (err != nil) != mauErr || (!mauErr && len(rows) != 0) {
			t.Errorf("body %s rows=%+v err=%v mauErr=%v", body, rows, err, mauErr)
		}
	}
}

// Blocker 3: raw_json urutan kunci objek bersarang sisip, bukan abjad.
func TestRunsnetPullRawJSONUrutanKunci(t *testing.T) {
	rows, _, _, _, err := scrapeRawBody(t, `{"recordsFiltered":1,"data":[[
		"<input value=\"rawjson-aneh\">","rawjson-aneh","RawJson Sintetis",
		{"z":1,"a":[1e21,0.1,"é😀"]},"-","Postpaid","01/01/2026",
		"02/01/2026","02/01/2027","Terhubung","Active",{"b":2,"a":1},
		{"z":1.0,"a":1,"z":2},0.0000001,1e999,-0,"é<>&\u2028"]]}`)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rawjson rows=%+v err=%v", rows, err)
	}
	// JSON.stringify legacy persis: kunci sisip, kunci dobel nilai
	// terakhir di posisi pertama, 1e+21/1e-7, Infinity jadi null,
	// -0 jadi 0, unicode/<>&/U+2028 literal tanpa escape.
	mau := "[\"<input value=\\\"rawjson-aneh\\\">\",\"rawjson-aneh\"," +
		"\"RawJson Sintetis\",{\"z\":1,\"a\":[1e+21,0.1,\"é😀\"]},\"-\"," +
		"\"Postpaid\",\"01/01/2026\",\"02/01/2026\",\"02/01/2027\"," +
		"\"Terhubung\",\"Active\",{\"b\":2,\"a\":1},{\"z\":2,\"a\":1}," +
		"1e-7,null,0,\"é<>&\u2028\"]"
	if rows[0].rawJSON != mau {
		t.Fatalf("rawJSON =\n%s\nmau\n%s", rows[0].rawJSON, mau)
	}
	if rows[0].serviceProfile != "[object Object]" {
		t.Fatalf("profil objek = %q", rows[0].serviceProfile)
	}
	// String(sel array bersarang) + format angka JS.
	rows, _, _, _, err = scrapeRawBody(t, `{"recordsFiltered":1,"data":[[
		"","cust-a","Nama A",["A",null,["B",0.0000001],{"x":1}]]]}`)
	if err != nil || len(rows) != 1 ||
		rows[0].serviceProfile != "A,,B,1e-7,[object Object]" {
		t.Fatalf("sel array rows=%+v err=%v", rows, err)
	}
	for nilai, mau := range map[float64]string{
		1e21: "1e+21", 1e20: "100000000000000000000",
		123.456: "123.456", 0.000001: "0.000001", 1e-7: "1e-7",
		1.5e300: "1.5e+300", 5e-324: "5e-324",
	} {
		if got := runsnetJSNumber(nilai); got != mau {
			t.Errorf("runsnetJSNumber(%v) = %q, mau %q", nilai, got, mau)
		}
	}
}

// Blocker 4 (selisih disetujui tercatat): target bersimbol tetap
// QueryEscape utuh; interpolasi mentah legacy memotong nilai dan
// membuka injeksi parameter query, tidak dikembalikan.
func TestRunsnetPullTargetBersimbolTetapEscape(t *testing.T) {
	const target = "TGT &/+=?sintetis&data6=jahat"
	var rawQuery string
	var query map[string][]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		query = r.URL.Query()
		_, _ = w.Write([]byte(`{"recordsFiltered":1,"data":[["","cust-a","Nama A"]]}`))
	}))
	defer server.Close()
	s := newPullStore(server.URL)
	s.runsnetEnv.Target = target
	cfg, err := s.resolveRunsnetConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.scrapeRunsnetCustomers(context.Background(), cfg, "sesi-sintetis")
	if err != nil || len(rows) != 1 {
		t.Fatalf("target bersimbol rows=%+v err=%v", rows, err)
	}
	if got := query["target"]; len(got) != 1 || got[0] != target {
		t.Fatalf("target diterima mock = %v, mau utuh %q", got, target)
	}
	if got := query["data6"]; len(got) != 1 || got[0] != "" {
		t.Fatalf("data6 terinjeksi = %v", got)
	}
	if len(query) != 6 || !strings.Contains(rawQuery,
		"target=TGT+%26%2F%2B%3D%3Fsintetis%26data6%3Djahat&data6=") {
		t.Fatalf("rawQuery = %s", rawQuery)
	}
}

// Blocker keamanan Galang: Decoder.Token() tidak menerapkan cap
// kedalaman Unmarshal lama (10.000), jadi nesting sangat dalam di
// bawah cap body 32MiB dulu bisa fatal stack overflow rekursi
// decode. Cap persis 10.000: batas lolos, lewat ditolak generik.
func TestRunsnetPullKedalamanJSONCap(t *testing.T) {
	// Tepat 10.000 kontainer bersarang lolos persis Unmarshal lama;
	// rekursi turunan (writeJSJSON/jsCellString) ikut aman di cap ini.
	pas := strings.Repeat("[", jsMaxDepth) +
		strings.Repeat("]", jsMaxDepth)
	nilai, err := decodeJSJSON([]byte(pas))
	if err != nil {
		t.Fatalf("kedalaman %d harus lolos: %v", jsMaxDepth, err)
	}
	if got := jsJSONStringify(nilai); got != pas {
		t.Fatalf("stringify kedalaman cap = %d byte, mau %d", len(got), len(pas))
	}
	if got := jsCellString(nilai); got != "" {
		t.Fatalf("String() kedalaman cap = %q, mau kosong", got)
	}
	// Skalar di dalam kontainer ke-10.000 juga lolos (tidak menambah
	// kedalaman kontainer), sama seperti Unmarshal lama.
	if _, err := decodeJSJSON([]byte(
		strings.Repeat("[", jsMaxDepth) + "1" +
			strings.Repeat("]", jsMaxDepth))); err != nil {
		t.Fatalf("skalar di kedalaman cap harus lolos: %v", err)
	}
	// Lewat batas: array, objek, dan campuran ditolak error generik
	// yang sama seperti JSON rusak, tanpa nilai parsial.
	lewat := jsMaxDepth + 1
	for nama, body := range map[string]string{
		"array":  strings.Repeat("[", lewat) + strings.Repeat("]", lewat),
		"objek":  strings.Repeat(`{"a":`, lewat) + "1" + strings.Repeat("}", lewat),
		"campur": strings.Repeat(`[{"a":`, lewat/2+1) + "1" + strings.Repeat("}]", lewat/2+1),
		"sangat-dalam": strings.Repeat("[", 200000) +
			strings.Repeat("]", 200000),
	} {
		nilai, err := decodeJSJSON([]byte(body))
		if err == nil || nilai != nil ||
			err.Error() != "respons RunsNet bukan JSON utuh" {
			t.Errorf("%s: nilai=%v err=%v, mau ditolak generik", nama, nilai, err)
		}
	}
	// Lewat jalur scrape sungguhan (mock lokal): halaman nesting
	// sangat dalam gagal generik nol baris, proses tetap hidup dan
	// scrape normal sesudahnya jalan lagi.
	rows, hits, _, _, err := scrapeRawBody(t,
		strings.Repeat("[", 200000)+strings.Repeat("]", 200000))
	if err == nil || rows != nil || hits != 1 ||
		err.Error() != "respons RunsNet bukan JSON utuh" {
		t.Fatalf("scrape sangat dalam rows=%+v hits=%d err=%v", rows, hits, err)
	}
	rows, hits, _, _, err = scrapeRawBody(t,
		`{"recordsFiltered":1,"data":[["","cust-a","Nama A"]]}`)
	if err != nil || len(rows) != 1 || hits != 1 || rows[0].custID != "cust-a" {
		t.Fatalf("scrape normal sesudah serangan rows=%+v hits=%d err=%v",
			rows, hits, err)
	}
}

// P2-3 Galang (Batch 25): redirect beda host tidak diikuti
// bila permintaan membawa body password / Cookie sesi —
// nol body/cookie sampai host tujuan. Redirect host sama
// dan GET tanpa kredensial tetap jalan persis lama.
func TestRunsnetPullRedirectBedaHostBerkredensial(t *testing.T) {
	var dstHits atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			dstHits.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			_, _ = w.Write([]byte("tujuan"))
		}))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/login307":
				http.Redirect(w, r, dst.URL+"/tujuan",
					http.StatusTemporaryRedirect)
			case "/detail302":
				http.Redirect(w, r, dst.URL+"/tujuan",
					http.StatusFound)
			case "/sama307":
				http.Redirect(w, r, "/tujuan",
					http.StatusTemporaryRedirect)
			case "/get302":
				http.Redirect(w, r, dst.URL+"/tujuan",
					http.StatusFound)
			case "/tujuan":
				_, _ = w.Write([]byte("sama-host"))
			default:
				http.NotFound(w, r)
			}
		}))
	defer src.Close()
	client := newPullStore(src.URL).pullHTTPClient()
	if http.DefaultClient.CheckRedirect != nil {
		t.Fatalf("http.DefaultClient ikut diubah")
	}

	// POST form login (body password + Cookie) 307 beda
	// host: ditolak, tujuan nol hit.
	req, _ := http.NewRequest(http.MethodPost, src.URL+"/login307",
		strings.NewReader("username=u&password=sandi-sintetis"))
	req.Header.Set("Content-Type",
		"application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "PHPSESSID=sesi-sintetis")
	if _, err := client.Do(req); err == nil ||
		!strings.Contains(err.Error(), "beda host") {
		t.Fatalf("307 beda host berbody = %v", err)
	}
	// POST tanpa body tetapi Cookie sesi 302 beda host:
	// ditolak juga (Go meneruskan Cookie manual).
	req, _ = http.NewRequest(http.MethodPost,
		src.URL+"/detail302", nil)
	req.Header.Set("Cookie", "PHPSESSID=sesi-sintetis")
	if _, err := client.Do(req); err == nil ||
		!strings.Contains(err.Error(), "beda host") {
		t.Fatalf("302 beda host bercookie = %v", err)
	}
	if dstHits.Load() != 0 {
		t.Fatalf("host tujuan kena %d kali", dstHits.Load())
	}
	// Redirect host sama berbody tetap diikuti.
	req, _ = http.NewRequest(http.MethodPost, src.URL+"/sama307",
		strings.NewReader("username=u&password=sandi-sintetis"))
	req.Header.Set("Cookie", "PHPSESSID=sesi-sintetis")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("307 sama host: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK ||
		string(body) != "sama-host" {
		t.Fatalf("307 sama host = %d %s", res.StatusCode, body)
	}
	// GET tanpa kredensial beda host persis lama diikuti.
	res, err = client.Get(src.URL + "/get302")
	if err != nil {
		t.Fatalf("GET beda host: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || dstHits.Load() != 1 {
		t.Fatalf("GET beda host = %d hits=%d",
			res.StatusCode, dstHits.Load())
	}
}
