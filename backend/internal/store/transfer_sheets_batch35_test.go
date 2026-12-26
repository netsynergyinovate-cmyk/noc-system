package store

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Batch 35 store unit: config env koersi JS +
// mask/validate target + dryRun literal, hint
// kategori urutan, sheets-agent mock Gemini/
// Google lokal (nol eksternal asli): kredensial
// absen, loop tool search/checklist/rename/
// structure/upsert/doc, tool galat+unknown
// kembali ke model, 6 putaran habis.

func envStore35(vars map[string]string) *Batch35Store {
	s := NewBatch35Store(nil, func(k string) string { return vars[k] })
	s.lookup = func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
	return s
}

func TestBatch35TransferConfig(t *testing.T) {
	s := envStore35(map[string]string{})
	cfg, err := s.TransferConfig35()
	if err != nil || cfg.BatchSize != 500 || cfg.Strategy != "upsert" ||
		cfg.DryRun || cfg.Configured || cfg.TargetMasked != nil ||
		cfg.SourceMasked != "-" {
		t.Fatalf("bawaan: %+v %v", cfg, err)
	}
	s = envStore35(map[string]string{
		"DATABASE_URL":               "postgresql://sumber:sandi@db-sumber:5432/noc?sslmode=require",
		"TARGET_DATABASE_URL":        "postgres://target:sandi@db-target/noc",
		"TRANSFER_BATCH_SIZE":        "0x10",
		"TRANSFER_TIMEOUT_MS":        "1e3",
		"TRANSFER_CONFLICT_STRATEGY": "overwrite",
		"TRANSFER_DRY_RUN":           "true",
	})
	cfg, err = s.TransferConfig35()
	if err != nil || cfg.BatchSize != 16 || cfg.TimeoutMs != 1000 ||
		!cfg.DryRun || !cfg.Configured ||
		cfg.SourceMasked != "postgresql://sumber:***@db-sumber:5432/noc" ||
		*cfg.TargetMasked != "postgres://target:***@db-target/noc" {
		t.Fatalf("koersi/mask: %+v %v", cfg, err)
	}
	// DryRun hanya literal "true".
	for _, v := range []string{"TRUE", "1", " true", ""} {
		cfg, _ = envStore35(map[string]string{"TRANSFER_DRY_RUN": v}).TransferConfig35()
		if cfg.DryRun {
			t.Errorf("dryRun %q menyala", v)
		}
	}
	// Target tidak sah: null + configured false,
	// GET tetap 200 (config tanpa error).
	for _, target := range []string{
		"mysql://target/db", "postgres://target", "bukan-url", "postgres:///db",
	} {
		cfg, err = envStore35(map[string]string{
			"DATABASE_URL":        "postgresql://s/db",
			"TARGET_DATABASE_URL": target,
		}).TransferConfig35()
		if err != nil || cfg.Configured || cfg.TargetMasked != nil {
			t.Errorf("target %q: %+v %v", target, cfg, err)
		}
	}
	// Env tidak sah: 422 issues urutan skema.
	_, err = envStore35(map[string]string{
		"TRANSFER_BATCH_SIZE":        "abc",
		"TRANSFER_CONFLICT_STRATEGY": "asing",
		"TRANSFER_TIMEOUT_MS":        "999",
	}).TransferConfig35()
	cfgErr, ok := err.(*ConfigError35)
	if !ok || len(cfgErr.Issues) != 3 ||
		cfgErr.Issues[0].Field != "TRANSFER_BATCH_SIZE" ||
		cfgErr.Issues[0].Message != "Invalid input: expected number, received NaN" ||
		cfgErr.Issues[2].Message != "Too small: expected number to be >=1000" {
		t.Fatalf("issues: %v", err)
	}
	for _, tc := range []struct{ v, want string }{
		{"5", "Too small: expected number to be >=10"},
		{"5001", "Too big: expected number to be <=5000"},
		{"10.5", "Invalid input: expected int, received number"},
	} {
		_, err = envStore35(map[string]string{
			"TRANSFER_BATCH_SIZE": tc.v}).TransferConfig35()
		if err == nil || !strings.Contains(err.(*ConfigError35).Issues[0].Message, tc.want) {
			t.Errorf("batch %q: %v", tc.v, err)
		}
	}
	// Mask tak terparse + tanpa user.
	if got := maskDatabaseURL35("::bukan url::"); got != "postgresql://***:***@masked-host/db" {
		t.Errorf("mask rusak: %s", got)
	}
	if got := maskDatabaseURL35("postgresql://db-sintetis:5432/noc"); got != "postgresql://db-sintetis:5432/noc" {
		t.Errorf("mask tanpa user: %s", got)
	}
	// Hint urutan lock > koneksi > constraint > skema.
	for _, tc := range []struct{ msg, cat string }{
		{"Advisory lock dipakai, timeout", "lock_contention"},
		{"connect ECONNREFUSED 127.0.0.1:5432", "connection"},
		{"duplicate key violates unique constraint", "constraint_violation"},
		{`relation "routers" does not exist`, "schema_mismatch"},
		{"galat asing", "unknown"},
	} {
		if _, cat := remediation35(tc.msg); cat != tc.cat {
			t.Errorf("hint %q = %s, want %s", tc.msg, cat, tc.cat)
		}
	}
}

type mockHTTP35 struct {
	geminiQueue []string
	requests    []string
	bodies      []string
}

func (m *mockHTTP35) do(_ context.Context, method, rawURL string, _ map[string]string, body []byte) (int, []byte, error) {
	m.requests = append(m.requests, method+" "+rawURL)
	m.bodies = append(m.bodies, string(body))
	switch {
	case strings.Contains(rawURL, "generateContent"):
		if len(m.geminiQueue) == 0 {
			return 500, []byte(`{"error":{"message":"mock habis"}}`), nil
		}
		next := m.geminiQueue[0]
		m.geminiQueue = m.geminiQueue[1:]
		return 200, []byte(next), nil
	case strings.Contains(rawURL, "/drive/v3/files") && method == "GET":
		return 200, []byte(`{"files":[{"id":"sheet-1","name":"Checklist Sintetis"}]}`), nil
	case strings.Contains(rawURL, "/drive/v3/files/"):
		return 200, []byte(`{"id":"sheet-1","name":"Judul Baru"}`), nil
	case strings.Contains(rawURL, ":batchUpdate"):
		return 200, []byte(`{"replies":[{"addSheet":{"properties":{"sheetId":77}}}]}`), nil
	case strings.Contains(rawURL, "/values/") && method == "GET":
		if strings.Contains(rawURL, "B2") {
			return 200, []byte(`{"values":[["TASK-1","a"],["task-2","b"]]}`), nil
		}
		return 200, []byte(`{"values":[["No","ID Task"],["1","TASK-1"]]}`), nil
	case strings.Contains(rawURL, "/values/"):
		return 200, []byte(`{"updatedCells":1}`), nil
	case strings.Contains(rawURL, "/v4/spreadsheets/"):
		return 200, []byte(`{"properties":{"title":"Checklist"},"spreadsheetUrl":"https://example.test/sheet","sheets":[{"properties":{"sheetId":0,"title":"Tugas","gridProperties":{"rowCount":100,"columnCount":9}}}]}`), nil
	default:
		return 404, []byte(`{"error":{"message":"mock tidak dikenal"}}`), nil
	}
}

func geminiTool35(name, args string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[` +
		`{"thought":true,"text":"berpikir sintetis"},` +
		`{"functionCall":{"name":"` + name + `","args":` + args + `}}]}}]}`
}

func geminiText35(text string) string {
	b, _ := json.Marshal(text)
	return `{"candidates":[{"content":{"role":"model","parts":[{"text":` +
		string(b) + `}]}}]}`
}

func sheetsStore35(mock *mockHTTP35) *Batch35Store {
	s := envStore35(map[string]string{
		"GEMINI_API_KEY":      "kunci-sintetis",
		"GOOGLE_CLIENT_EMAIL": "sa@sintetis.test",
		"GOOGLE_PRIVATE_KEY":  "kunci-fixture",
		"NOC_SPREADSHEET_ID":  "sheet-default",
	})
	s.GeminiBase35 = "http://gemini.mock"
	s.GoogleBase35 = "http://google.mock"
	s.DocDir35 = "/tidak-ada-sintetis"
	s.httpDo35 = mock.do
	return s
}

func TestBatch35SheetsMock(t *testing.T) {
	ctx := context.Background()
	// Kredensial Gemini absen: error sebelum trace.
	s := envStore35(map[string]string{})
	traces := 0
	if _, err := s.SheetsAgent35(ctx, "halo", func(Trace35) { traces++ }); err == nil ||
		!strings.Contains(err.Error(), "GEMINI_API_KEY belum dikonfigurasi") || traces != 0 {
		t.Fatalf("gemini absen: %v traces %d", err, traces)
	}
	// Loop tool: search -> checklist -> jawaban.
	mock := &mockHTTP35{geminiQueue: []string{
		geminiTool35("search_drive_spreadsheets", `{"queryTitle":"Checklist"}`),
		geminiTool35("update_checklist_status",
			`{"spreadsheetId":"sheet-1","sheetTitle":"Tugas","taskId":"TASK-2","completed":true}`),
		geminiText35("Checklist diperbarui."),
	}}
	var titles []string
	answer, err := sheetsStore35(mock).SheetsAgent35(ctx, "perbarui", func(tr Trace35) {
		titles = append(titles, tr.StepType+":"+tr.Title)
	})
	if err != nil || answer != "Checklist diperbarui." {
		t.Fatalf("loop: %q %v", answer, err)
	}
	joined := strings.Join(mock.requests, "\n")
	if !strings.Contains(joined, "/drive/v3/files?") ||
		!strings.Contains(joined, "values/") ||
		!strings.Contains(joined, "valueInputOption=USER_ENTERED") {
		t.Errorf("request google: %s", joined)
	}
	// Checklist TASK-2 baris kedua data -> I3.
	if !strings.Contains(joined, "I3") {
		t.Errorf("range checklist bukan I3: %s", joined)
	}
	if len(titles) < 4 || titles[0] != "thought:Menganalisis instruksi operasional dan menyiapkan pembaruan Google Sheets." {
		t.Errorf("trace: %v", titles)
	}
	// Tool unknown + galat tool kembali ke model.
	mock = &mockHTTP35{geminiQueue: []string{
		geminiTool35("tool_asing", `{}`),
		geminiTool35("update_checklist_status",
			`{"spreadsheetId":"sheet-1","sheetTitle":"Tugas","taskId":"TIDAK-ADA","completed":false}`),
		geminiText35("Sudah dicoba."),
	}}
	answer, err = sheetsStore35(mock).SheetsAgent35(ctx, "coba", nil)
	if err != nil || answer != "Sudah dicoba." {
		t.Fatalf("tool galat: %q %v", answer, err)
	}
	// Rename + structure + upsert + doc tidak ada.
	mock = &mockHTTP35{geminiQueue: []string{
		geminiTool35("rename_spreadsheet", `{"newTitle":"Judul Baru"}`),
		geminiTool35("read_spreadsheet_structure", `{}`),
		geminiTool35("upsert_formatted_task_sheet",
			`{"sheetTitle":"Baru","tasks":[{"no":1,"taskId":"TASK-1","moduleName":"M","featureTitle":"F","protocolSource":"P","problemStatement":"Masalah","technicalSolution":"Solusi","priority":"P1 (Tinggi)","completed":false}]}`),
		geminiTool35("read_local_documentation", `{"section":"alert"}`),
		geminiText35("Berputar selesai."),
	}}
	answer, err = sheetsStore35(mock).SheetsAgent35(ctx, "semua tool", nil)
	if err != nil || answer != "Berputar selesai." {
		t.Fatalf("semua tool: %q %v req %v", answer, err, mock.requests)
	}
	joined = strings.Join(mock.requests, "\n") + strings.Join(mock.bodies, "\n")
	for _, want := range []string{
		"PATCH http://google.mock/drive/v3/files/sheet-default",
		"addSheet", "USER_ENTERED", "setDataValidation", "updateBorders",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("upsert/rename hilang %q", want)
		}
	}
	// 6 putaran tool semua: jawaban siklus selesai.
	mock = &mockHTTP35{}
	for i := 0; i < 6; i++ {
		mock.geminiQueue = append(mock.geminiQueue,
			geminiTool35("read_local_documentation", `{}`))
	}
	answer, err = sheetsStore35(mock).SheetsAgent35(ctx, "putar", nil)
	if err != nil || answer != "Siklus iterasi selesai." {
		t.Fatalf("6 putaran: %q %v", answer, err)
	}
	// Dokumentasi lokal ada: potongan bagian.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := "# Judul\n## Alert\nisi alert sintetis\n## Lain\nisi lain\n"
	if err := os.WriteFile(filepath.Join(dir, "docs", "DOKUMENTASI-APLIKASI.md"),
		[]byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	s2 := sheetsStore35(&mockHTTP35{})
	s2.DocDir35 = dir
	res, err := s2.readLocalDoc35("alert", true)
	if err != nil || !strings.Contains(str35(objGet35(res, "content")), "isi alert") ||
		strings.Contains(str35(objGet35(res, "content")), "isi lain") {
		t.Fatalf("doc bagian: %v %v", res, err)
	}
	// Kredensial Google absen di dalam tool.
	s3 := envStore35(map[string]string{"GEMINI_API_KEY": "kunci-sintetis"})
	s3.GeminiBase35 = "http://gemini.mock"
	s3.GoogleBase35 = "http://google.mock"
	mock3 := &mockHTTP35{geminiQueue: []string{
		geminiTool35("search_drive_spreadsheets", `{"queryTitle":"x"}`),
		geminiText35("Kredensial belum diatur."),
	}}
	s3.httpDo35 = mock3.do
	answer, err = s3.SheetsAgent35(ctx, "cari", nil)
	if err != nil || answer != "Kredensial belum diatur." {
		t.Fatalf("google absen: %q %v", answer, err)
	}
	if !strings.Contains(strings.Join(mock3.bodies, "\n"), "belum diatur") {
		t.Errorf("galat kredensial tidak kembali ke model: %v", mock3.bodies)
	}
}

// Regresi review M2/security A2: klien HTTP
// eksternal sheets wajib timeout + redirect
// ditolak, mock lokal asli (httptest, klien
// HTTP sungguhan jalur doHTTP35, bukan seam
// httpDo35), nol eksternal asli. Seam
// sheetsTimeout35 memperkecil batas produksi
// 120 dtk agar tes cepat; bawaan produksi
// ditegaskan persis 120 dtk.
func TestBatch35SheetsHTTPTimeoutRedirect(t *testing.T) {
	if got := envStore35(nil).sheetsDeadline35(); got != 120*time.Second {
		t.Fatalf("batas bawaan sheets = %v, mau 120s setara maxDuration legacy", got)
	}
	// Server menggantung: tidak pernah menjawab
	// sampai klien menyerah; release hanya untuk
	// membersihkan handler sesudah bukti timeout
	// terukur, bukan yang memutus panggilan.
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			case <-time.After(10 * time.Second):
			}
		}))
	defer hanging.Close()

	// Timeout klien per panggilan: konteks
	// pemanggil TANPA deadline, jadi yang memutus
	// hanya http.Client.Timeout.
	s := envStore35(map[string]string{"GEMINI_API_KEY": "kunci-sintetis"})
	s.sheetsTimeout35 = 150 * time.Millisecond
	start := time.Now()
	_, _, err := s.doHTTP35(context.Background(), http.MethodPost,
		hanging.URL, map[string]string{"x-goog-api-key": "kunci-sintetis"},
		[]byte(`{}`))
	if err == nil || err.Error() != "fetch failed" {
		t.Fatalf("timeout klien: err = %v, mau fetch failed", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout klien lambat: %v (batas seam 150ms)", elapsed)
	}

	// Deadline total agent: Gemini menggantung
	// berakhir sebagai galat, bukan run tanpa
	// batas.
	s.GeminiBase35 = hanging.URL
	start = time.Now()
	if _, err := s.SheetsAgent35(context.Background(), "halo", nil); err == nil ||
		err.Error() != "fetch failed" {
		t.Fatalf("deadline agent: err = %v, mau fetch failed", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("deadline agent lambat: %v (batas seam 150ms)", elapsed)
	}
	close(release)

	// Redirect lintas host ditolak: host tujuan
	// tidak pernah dihubungi, jadi x-goog-api-key/
	// Authorization/body tidak bocor ke sana;
	// respons 3xx diteruskan apa adanya.
	var targetHits atomic.Int32
	var targetKey, targetAuth atomic.Value
	target := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			targetKey.Store(r.Header.Get("x-goog-api-key"))
			targetAuth.Store(r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusOK)
		}))
	defer target.Close()
	var originKey, originAuth atomic.Value
	origin := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			originKey.Store(r.Header.Get("x-goog-api-key"))
			originAuth.Store(r.Header.Get("Authorization"))
			http.Redirect(w, r, target.URL+"/tujuan", http.StatusFound)
		}))
	defer origin.Close()
	s.sheetsTimeout35 = 0 // batas produksi, redirect langsung
	status, _, err := s.doHTTP35(context.Background(), http.MethodPost,
		origin.URL, map[string]string{
			"x-goog-api-key": "kunci-sintetis",
			"Authorization":  "Bearer token-sintetis",
		}, []byte(`{"prompt":"sintetis"}`))
	if err != nil || status != http.StatusFound {
		t.Fatalf("redirect: status %d err %v, mau 302 diteruskan", status, err)
	}
	if originKey.Load() != "kunci-sintetis" ||
		originAuth.Load() != "Bearer token-sintetis" {
		t.Fatalf("header host asal hilang: %v %v", originKey.Load(), originAuth.Load())
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect diikuti ke host lain: hits %d key %v auth %v",
			targetHits.Load(), targetKey.Load(), targetAuth.Load())
	}
}
