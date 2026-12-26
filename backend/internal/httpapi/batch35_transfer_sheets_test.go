package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Batch 35 handler transfer+sheets: guard
// system:manage 4/4 tanpa session-only (api-key
// read GET lolos POST 403 READ_ONLY, read-write
// owner admin kuasa run, Origin sebelum
// permission/validator), sheets TANPA auth
// (anon/api-key read/origin asing lolos ke
// validator), validator asimetris (rusak/kosong/
// salah CT -> {} run; null/salah tipe 422 zod
// non-strict field asing diabaikan, duplikat/
// kosong tables sah), shaping GET/POST sukses/
// gagal/config 422/500 generik canary log, SSE
// trace/done/error + 400 prompt + cap 413, stub
// 405. Mock/fixture sintetis saja.

type fakeBatch35Store struct {
	cfg       store.TransferConfig35
	cfgErr    error
	report    store.TransferReport35
	runErr    error
	actorName string
	answer    string
	sheetsErr error
	calls     []string
	lastOpts  store.TransferOpts35
	prompt    string
	// Deadline konteks yang diterima store
	// (regresi M2/A2: WithoutCancel ber-batas).
	runDeadline    time.Time
	runHasDeadline bool
	sheetsDeadline time.Time
	sheetsHasDL    bool
}

func (f *fakeBatch35Store) TransferConfig35() (store.TransferConfig35, error) {
	f.calls = append(f.calls, "config")
	return f.cfg, f.cfgErr
}
func (f *fakeBatch35Store) RunTransfer35(ctx context.Context, opts store.TransferOpts35) (store.TransferReport35, error) {
	f.calls = append(f.calls, "run")
	f.lastOpts = opts
	f.runDeadline, f.runHasDeadline = ctx.Deadline()
	return f.report, f.runErr
}
func (f *fakeBatch35Store) ActorName35(_ context.Context, _, _ string, _ bool) string {
	return f.actorName
}
func (f *fakeBatch35Store) SheetsAgent35(ctx context.Context, prompt string, emit func(store.Trace35)) (string, error) {
	f.calls = append(f.calls, "sheets")
	f.prompt = prompt
	f.sheetsDeadline, f.sheetsHasDL = ctx.Deadline()
	emit(store.Trace35{Timestamp: "2026-12-21T00:00:00.000Z",
		StepType: "thought", Title: "Menganalisis sintetis."})
	emit(store.Trace35{Timestamp: "2026-12-21T00:00:01.000Z",
		StepType: "sheets_action", ToolName: "update_checklist_status",
		Title: "Update checklist: TASK-1 -> Selesai", Detail: "sheet-sintetis"})
	return f.answer, f.sheetsErr
}

type b35Fixture struct {
	handler http.Handler
	store   *fakeBatch35Store
	logBuf  *bytes.Buffer
}

func str35p(s string) *string { return &s }

func newB35Fixture(t *testing.T) *b35Fixture {
	t.Helper()
	gs := b33GuardStore()
	gs.keys[auth.HashAPIKey("noc_read35")] = &store.APIKeyRecord{
		ID: "key-read-35", Access: "read",
		Owner: store.GuardUser{ID: "admin-1", RawRole: rolePtr("admin")}}
	gs.keys[auth.HashAPIKey("noc_rw35")] = &store.APIKeyRecord{
		ID: "key-rw-35", Access: "read-write",
		Owner: store.GuardUser{ID: "admin-1", RawRole: rolePtr("admin")}}
	gs.keys[auth.HashAPIKey("noc_user35")] = &store.APIKeyRecord{
		ID: "key-user-35", Access: "read-write",
		Owner: store.GuardUser{ID: "user-1", RawRole: rolePtr("user")}}
	guard, _ := newTestGuard(t, gs)
	fake := &fakeBatch35Store{
		cfg: store.TransferConfig35{
			SourceMasked: "postgresql://sumber:***@db-sintetis:5432/noc",
			TargetMasked: str35p("postgresql://target:***@db-target:5432/noc"),
			Configured:   true, BatchSize: 500, Strategy: "upsert",
		},
		report: store.TransferReport35{
			Success: true, DryRun: true, Strategy: "upsert",
			TotalTables: 1, TotalRecords: 3, DurationMs: 5,
			Tables: []store.TransferItem35{{Table: "routers",
				RecordsRead: 3, RecordsWritten: 3, Status: "completed",
				DurationMs: 2, Checksum: "sha256-0123456789abcdef"}},
			SourceMasked: "postgresql://sumber:***@db-sintetis:5432/noc",
			TargetMasked: "postgresql://target:***@db-target:5432/noc",
			Actor:        "Admin Sintetis",
			ExecutedAt:   "2026-12-21T00:00:00.000Z",
		},
		actorName: "Admin Sintetis",
		answer:    "Selesai sintetis.",
	}
	buf := &bytes.Buffer{}
	f := &b35Fixture{store: fake, logBuf: buf}
	f.handler = NewHandler(Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch35: fake,
		Now:     func() time.Time { return guardTestNow },
	})
	return f
}

func (f *b35Fixture) do(method, path, token, body string) *httptest.ResponseRecorder {
	return f.doCT(method, path, token, body, "application/json", guardTestOrigin)
}

func (f *b35Fixture) doCT(method, path, token, body, ct, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var b35TransferPaths = []struct{ method, path string }{
	{"GET", "/api/transfer"}, {"POST", "/api/transfer"},
	{"GET", "/api/transfer/run"}, {"POST", "/api/transfer/run"},
}

func TestBatch35GuardMatrix(t *testing.T) {
	f := newB35Fixture(t)
	for _, tc := range b35TransferPaths {
		if rec := f.do(tc.method, tc.path, "", `{}`); rec.Code != 401 {
			t.Errorf("%s %s anon = %d, want 401", tc.method, tc.path, rec.Code)
		}
		if rec := f.do(tc.method, tc.path, sessionJWT("banned-1"), `{}`); rec.Code != 401 {
			t.Errorf("%s %s banned = %d, want 401", tc.method, tc.path, rec.Code)
		}
		// user: 403 FORBIDDEN sebelum validator.
		rec := f.do(tc.method, tc.path, sessionJWT("user-1"), `{rusak`)
		if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" {
			t.Errorf("%s %s user = %d %s, want 403 FORBIDDEN", tc.method, tc.path, rec.Code, code)
		}
	}
	// admin/developer/superadmin lolos semua.
	for _, id := range []string{"admin-1", "dev-1", "super-1"} {
		for _, tc := range b35TransferPaths {
			if rec := f.do(tc.method, tc.path, sessionJWT(id), `{"dryRun":true}`); rec.Code != 200 {
				t.Errorf("%s %s %s = %d %s", tc.method, tc.path, id, rec.Code, rec.Body)
			}
		}
	}
	// Origin asing POST cookie: 403 sebelum permission.
	rec := f.doCT("POST", "/api/transfer/run", sessionJWT("user-1"), `{}`, "application/json", "https://asing.example")
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s, want FORBIDDEN_ORIGIN", rec.Code, code)
	}
	// Api-key read: GET lolos, POST 403 READ_ONLY.
	for _, path := range []string{"/api/transfer", "/api/transfer/run"} {
		if rec := f.do("GET", path, "noc_read35", ""); rec.Code != 200 {
			t.Errorf("GET %s api-key read = %d", path, rec.Code)
		}
		rec := f.do("POST", path, "noc_read35", `{"dryRun":true}`)
		if code, _ := errorCode(t, rec); rec.Code != 403 || code != "READ_ONLY_API_KEY" {
			t.Errorf("POST %s api-key read = %d %s", path, rec.Code, code)
		}
	}
	// Api-key read-write owner admin: POST kuasa run
	// tanpa session-only/origin; owner user FORBIDDEN.
	if rec := f.doCT("POST", "/api/transfer", "noc_rw35", `{"dryRun":true}`, "application/json", "https://asing.example"); rec.Code != 200 {
		t.Errorf("POST api-key rw admin = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/transfer", "noc_user35", `{}`)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" {
		t.Errorf("POST api-key rw user = %d %s", rec.Code, code)
	}
	// Kunci invalid: 401 INVALID_API_KEY.
	rec = f.do("GET", "/api/transfer", "noc_asing35", "")
	if code, _ := errorCode(t, rec); rec.Code != 401 || code != "INVALID_API_KEY" {
		t.Errorf("kunci asing = %d %s", rec.Code, code)
	}
	// Sheets TANPA auth: anon, api-key read, origin
	// asing semua lolos ke validator/agent (Q2).
	for _, tc := range []struct{ token, origin string }{
		{"", ""}, {"noc_read35", "https://asing.example"},
		{"noc_asing35", ""},
	} {
		rec := f.doCT("POST", "/api/sheets-agent", tc.token,
			`{"prompt":"halo sintetis"}`, "application/json", tc.origin)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":"done"`) {
			t.Errorf("sheets tanpa auth %q = %d %s", tc.token, rec.Code, rec.Body)
		}
	}
}

func TestBatch35ValidatorAsimetris(t *testing.T) {
	f := newB35Fixture(t)
	admin := sessionJWT("admin-1")
	// Rusak/kosong/salah CT -> {} run bawaan env.
	for _, tc := range []struct{ body, ct string }{
		{"", "application/json"}, {"{rusak", "application/json"},
		{`{"dryRun":true}`, "text/plain"},
	} {
		// text/plain JSON sah tetap terparse legacy.
		rec := f.doCT("POST", "/api/transfer/run", admin, tc.body, tc.ct, guardTestOrigin)
		if rec.Code != 200 {
			t.Errorf("body %q ct %s = %d %s", tc.body, tc.ct, rec.Code, rec.Body)
		}
	}
	if f.store.lastOpts.DryRun == nil || !*f.store.lastOpts.DryRun {
		t.Errorf("JSON text/plain dryRun tidak terparse: %+v", f.store.lastOpts)
	}
	// Field asing diabaikan, tables [] + duplikat sah.
	rec := f.do("POST", "/api/transfer", admin,
		`{"asing":1,"tables":[],"dryRun":true}`)
	if rec.Code != 200 || f.store.lastOpts.Tables == nil || len(f.store.lastOpts.Tables) != 0 {
		t.Errorf("tables [] = %d %+v", rec.Code, f.store.lastOpts)
	}
	rec = f.do("POST", "/api/transfer", admin,
		`{"tables":["routers","routers"],"conflictStrategy":"overwrite"}`)
	if rec.Code != 200 || len(f.store.lastOpts.Tables) != 2 {
		t.Errorf("duplikat tables = %d %+v", rec.Code, f.store.lastOpts)
	}
	// JSON sah bukan objek / nilai salah: 422 details.
	for _, body := range []string{
		`null`, `[]`, `"x"`, `1`, `true`,
		`{"dryRun":"true"}`, `{"dryRun":null}`,
		`{"conflictStrategy":"asing"}`, `{"tables":"routers"}`,
		`{"tables":null}`, `{"tables":["asing"]}`, `{"tables":[1]}`,
	} {
		rec := f.do("POST", "/api/transfer/run", admin, body)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Errorf("body %s = %d %s, want 422", body, rec.Code, rec.Body)
		}
	}
	rec = f.do("POST", "/api/transfer/run", admin, `{"tables":["asing"]}`)
	if !strings.Contains(rec.Body.String(), `"field":"tables.0"`) {
		t.Errorf("field tables.0 hilang: %s", rec.Body)
	}
	// Cap 16 KiB: 413 sebelum run.
	calls := len(f.store.calls)
	rec = f.do("POST", "/api/transfer/run", admin,
		`{"dryRun":true,"padding":"`+strings.Repeat("x", 17*1024)+`"}`)
	if rec.Code != 413 || len(f.store.calls) != calls {
		t.Errorf("cap transfer = %d calls %v", rec.Code, f.store.calls)
	}
}

func TestBatch35Shaping(t *testing.T) {
	f := newB35Fixture(t)
	admin := sessionJWT("admin-1")
	rec := f.do("GET", "/api/transfer", admin, "")
	var getBody struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getBody); err != nil {
		t.Fatal(err)
	}
	if getBody.Data["configured"] != true || getBody.Data["batchSize"] != float64(500) {
		t.Errorf("GET shaping: %s", rec.Body)
	}
	if tables, _ := getBody.Data["availableTables"].([]any); len(tables) != 7 || tables[0] != "routers" {
		t.Errorf("availableTables: %v", getBody.Data["availableTables"])
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("cache GET: %q", rec.Header().Get("Cache-Control"))
	}
	// Target absen: target null, configured false.
	f.store.cfg.TargetMasked = nil
	f.store.cfg.Configured = false
	rec = f.do("GET", "/api/transfer/run", admin, "")
	if !strings.Contains(rec.Body.String(), `"target":null`) {
		t.Errorf("target null hilang: %s", rec.Body)
	}
	// POST sukses 200, gagal laporan 400 berbody data.
	rec = f.do("POST", "/api/transfer", admin, `{"dryRun":true}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"recordsWritten":3`) {
		t.Errorf("POST sukses = %d %s", rec.Code, rec.Body)
	}
	// Konteks run ber-deadline <=300 dtk (A2),
	// bukan WithoutCancel tanpa batas.
	if !f.store.runHasDeadline ||
		time.Until(f.store.runDeadline) > 300*time.Second ||
		time.Until(f.store.runDeadline) <= 0 {
		t.Errorf("deadline transfer: ada=%v sisa=%v",
			f.store.runHasDeadline, time.Until(f.store.runDeadline))
	}
	msg, hint, cat := "Advisory lock sintetis", "petunjuk sintetis", "lock_contention"
	f.store.report.Success = false
	f.store.report.ErrorMessage = &msg
	f.store.report.Remediation = &hint
	f.store.report.ErrorCategory = &cat
	rec = f.do("POST", "/api/transfer/run", admin, `{}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"errorCategory":"lock_contention"`) {
		t.Errorf("POST gagal = %d %s", rec.Code, rec.Body)
	}
	// Config env tidak sah: 422 GET+POST.
	f.store.cfgErr = &store.ConfigError35{Issues: []store.Issue35{
		{Field: "TRANSFER_BATCH_SIZE", Message: "Too small: expected number to be >=10"}}}
	if rec := f.do("GET", "/api/transfer", admin, ""); rec.Code != 422 {
		t.Errorf("GET config = %d %s", rec.Code, rec.Body)
	}
	f.store.cfgErr = nil
	f.store.runErr = &store.ConfigError35{Issues: []store.Issue35{
		{Field: "TRANSFER_TIMEOUT_MS", Message: "Too small: expected number to be >=1000"}}}
	if rec := f.do("POST", "/api/transfer", admin, `{}`); rec.Code != 422 {
		t.Errorf("POST config = %d %s", rec.Code, rec.Body)
	}
	// Galat pool: 500 generik, canary tidak bocor log.
	f.store.runErr = errors.New("canary-secret-35 pool gagal")
	rec = f.do("POST", "/api/transfer", admin, `{}`)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("500 generik = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(f.logBuf.String(), "canary-secret-35") {
		t.Errorf("canary bocor log: %s", f.logBuf)
	}
}

func TestBatch35SheetsSSE(t *testing.T) {
	f := newB35Fixture(t)
	// Prompt tidak sah: 400 datar persis legacy.
	for _, body := range []string{
		``, `{rusak`, `{}`, `{"prompt":""}`, `{"prompt":1}`,
		`null`, `[]`, `{"prompt":null}`,
	} {
		rec := f.do("POST", "/api/sheets-agent", "", body)
		if rec.Code != 400 ||
			!strings.Contains(rec.Body.String(), "Parameter 'prompt' wajib diisi (string).") {
			t.Errorf("prompt %q = %d %s", body, rec.Code, rec.Body)
		}
	}
	// Spasi lolos, field asing diabaikan, CT apa pun.
	rec := f.doCT("POST", "/api/sheets-agent", "",
		`{"prompt":" ","asing":1}`, "text/plain", "")
	if rec.Code != 200 {
		t.Fatalf("prompt spasi = %d %s", rec.Code, rec.Body)
	}
	// Konteks agent ber-deadline <=120 dtk setara
	// maxDuration legacy (M2/A2), bukan
	// WithoutCancel tanpa batas.
	if !f.store.sheetsHasDL ||
		time.Until(f.store.sheetsDeadline) > 120*time.Second ||
		time.Until(f.store.sheetsDeadline) <= 0 {
		t.Errorf("deadline sheets: ada=%v sisa=%v",
			f.store.sheetsHasDL, time.Until(f.store.sheetsDeadline))
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Errorf("content-type SSE: %q", ct)
	}
	if rec.Header().Get("Cache-Control") != "no-cache, no-transform" ||
		rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Errorf("header SSE: %v", rec.Header())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data: {"type":"trace","trace":{"timestamp":"2026-12-21T00:00:00.000Z","stepType":"thought","title":"Menganalisis sintetis."}}`,
		`"toolName":"update_checklist_status"`,
		`"detail":"sheet-sintetis"`,
		`data: {"type":"done","answer":"Selesai sintetis."}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("SSE hilang %q di %s", want, body)
		}
	}
	// Galat agent: tetap 200 event error.
	f.store.sheetsErr = errors.New("GEMINI_API_KEY belum dikonfigurasi sintetis")
	rec = f.do("POST", "/api/sheets-agent", "", `{"prompt":"halo"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":"error"`) {
		t.Errorf("SSE error = %d %s", rec.Code, rec.Body)
	}
	// Cap 64 KiB: 413 datar sebelum agent.
	calls := len(f.store.calls)
	rec = f.do("POST", "/api/sheets-agent", "",
		`{"prompt":"`+strings.Repeat("x", 65*1024)+`"}`)
	if rec.Code != 413 || len(f.store.calls) != calls ||
		!strings.Contains(rec.Body.String(), `"error":"Body permintaan terlalu besar."`) {
		t.Errorf("cap sheets = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch35Stub405(t *testing.T) {
	f := newB35Fixture(t)
	admin := sessionJWT("admin-1")
	for _, tc := range []struct{ method, path, allow string }{
		{"PUT", "/api/transfer", "GET, HEAD, POST"},
		{"DELETE", "/api/transfer/run", "GET, HEAD, POST"},
		{"GET", "/api/sheets-agent", "POST"},
		{"PUT", "/api/sheets-agent", "POST"},
	} {
		rec := f.do(tc.method, tc.path, admin, `{}`)
		if rec.Code != http.StatusMethodNotAllowed ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d allow %q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"))
		}
	}
	// HEAD transfer = GET guard (mux Go).
	if rec := f.do("HEAD", "/api/transfer", admin, ""); rec.Code != 200 {
		t.Errorf("HEAD transfer = %d", rec.Code)
	}
}
