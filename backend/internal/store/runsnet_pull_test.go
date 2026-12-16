package store

import (
	"context"
	"encoding/json"
	"fmt"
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
