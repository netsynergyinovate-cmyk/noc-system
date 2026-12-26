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

	"noc-isp/backend/internal/store"
)

// Batch 34 handler migrations: guard matrix 7 (3 GET
// sesi-saja peran apa pun, 4 router:manage tanpa
// session-only, api-key read GET lolos POST 403
// READ_ONLY, read-write owner admin kuasa DDL,
// Origin asing sebelum permission/validator),
// validator run asimetris (rusak/kosong/salah CT ->
// {} run sungguhan; null/asing/non-boolean 422 zod
// strict urutan issue), verify/version body tak
// dibaca, filter list status/q/query, raw history
// created_at string, shaping overview/item/status/
// version/run/verify persis termasuk field absen,
// audit nol 7/7, stub 405, cap 413, canary log.
// Mock/fixture sintetis saja.

type fakeBatch34Store struct {
	real     store.RealData34
	raw      []store.AppliedRow34
	status   store.Status34
	recorded *string
	history  []store.VersionRow34
	runRes   store.RunnerResult34
	verify   store.VerifyResult34
	upgrade  store.UpgradeReport34
	err      error
	calls    []string
	runArgs  [][2]bool
}

func (f *fakeBatch34Store) RealData34(context.Context) (store.RealData34, error) {
	f.calls = append(f.calls, "real")
	return f.real, f.err
}
func (f *fakeBatch34Store) HistoryRaw34(context.Context) ([]store.AppliedRow34, error) {
	f.calls = append(f.calls, "raw")
	return f.raw, f.err
}
func (f *fakeBatch34Store) Status34(context.Context) (store.Status34, error) {
	f.calls = append(f.calls, "status")
	return f.status, f.err
}
func (f *fakeBatch34Store) LatestVersion34(context.Context) (*string, error) {
	f.calls = append(f.calls, "latest")
	return f.recorded, f.err
}
func (f *fakeBatch34Store) VersionHistory34(context.Context) ([]store.VersionRow34, error) {
	f.calls = append(f.calls, "vhistory")
	return f.history, f.err
}
func (f *fakeBatch34Store) RunWithRetry34(_ context.Context, dryRun, timescale bool) (store.RunnerResult34, error) {
	f.calls = append(f.calls, "run")
	f.runArgs = append(f.runArgs, [2]bool{dryRun, timescale})
	return f.runRes, f.err
}
func (f *fakeBatch34Store) Verify34(context.Context) (store.VerifyResult34, error) {
	f.calls = append(f.calls, "verify")
	return f.verify, f.err
}
func (f *fakeBatch34Store) ApplyVersion34(_ context.Context, current string) (store.UpgradeReport34, error) {
	f.calls = append(f.calls, "apply:"+current)
	return f.upgrade, f.err
}

type b34Fixture struct {
	handler  http.Handler
	store    *fakeBatch34Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func str34(s string) *string { return &s }
func i64_34(v int64) *int64  { return &v }

func newB34Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string) *b34Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeBatch34Store{
		real: store.RealData34{
			Overview: store.Overview34{
				TotalMigrations: 3, AppliedMigrations: 1,
				PendingMigrations: 1, FailedMigrations: 1,
				IsUpToDate: false, Status: "failed",
				LastAppliedAt: str34("2026-09-08T00:58:32.625Z"),
				LastFailure: &store.Failure34{
					Tag: "0002_roles", Name: "roles",
					Error:           "duplicate key sintetis",
					FailedStatement: str34("ALTER TABLE sintetis"),
					At:              "2026-12-21T00:00:00.000Z",
					RemediationHint: str34("petunjuk sintetis"),
				},
			},
			Items: []store.Item34{
				{Idx: 0, Tag: "0000_auth", Name: "Autentikasi & Akun Pengguna",
					Description: "desc auth", FolderMillis: 1788829112625,
					AppliedAt: "2026-09-08T00:58:32.625Z", Status: "applied",
					StatementsCount: 6, DurationMs: 42, Hash: "hash0",
					Batch: 1, AppliedBy: "Sistem (Auto-Migrate)",
					StatementsSummary: []string{"CREATE TABLE user"}},
				{Idx: 1, Tag: "0001_notes", Name: "Tabel Catatan & Memo",
					Description: "desc notes", FolderMillis: 1788876674880,
					Status: "pending", StatementsCount: 2, DurationMs: 18,
					Hash: "hash1", Batch: 1, AppliedBy: "-",
					StatementsSummary: []string{"CREATE TABLE notes"}},
				{Idx: 2, Tag: "0002_roles", Name: "Peran & Hak Akses Pengguna",
					Description: "desc roles", FolderMillis: 1788950762062,
					AppliedAt: "2026-12-21T00:00:00.000Z", Status: "failed",
					StatementsCount: 2, DurationMs: 15, Hash: "hash2",
					Batch: 1, AppliedBy: "-",
					StatementsSummary: []string{"ALTER TABLE user"},
					ErrorMessage:      str34("duplicate key sintetis"),
					FailedStatement:   str34("ALTER TABLE sintetis"),
					RemediationHint:   str34("petunjuk sintetis"),
					RollbackExecuted:  true},
			},
		},
		raw: []store.AppliedRow34{
			{ID: int64(1), Hash: "hash0", CreatedAt: "1788829112625", CreatedMillis: 1788829112625},
			{ID: int64(2), Hash: "hash-asing", CreatedAt: nil},
		},
		status: store.Status34{
			TrackerExists: true, TotalCount: 3, AppliedCount: 2,
			PendingCount: 1, Pending: []any{"0002_roles"},
			IsUpToDate: false, LastAppliedAt: str34("2026-09-08T00:58:32.625Z"),
			HashValid: false,
			HashMismatches: []store.HashMismatch34{
				{Tag: "0000_auth", Expected: "hash0", Actual: "hash-lain"}},
		},
		recorded: str34("1.0.0.0"),
		history: []store.VersionRow34{
			{ID: int64(1), Version: "1.0.0.0",
				MigratedAt:        "2026-12-20T00:00:00.000Z",
				MigrationsApplied: int64(2),
				Details:           json.RawMessage(`{"previousVersion":null,"applied":["0000_auth"],"durationMs":5}`)},
		},
		runRes: store.RunnerResult34{
			DryRun: false, Pending: []any{"0002_roles"},
			Applied: []any{"0002_roles"}, DurationMs: 7,
		},
		verify: store.VerifyResult34{
			Idempotent: true,
			First: store.RunnerResult34{Pending: []any{"0002_roles"},
				Applied: []any{"0002_roles"}, DurationMs: 3},
			Second: store.RunnerResult34{Pending: []any{},
				Applied: []any{}, DurationMs: 1},
			ReAppliedCount: 0,
		},
		upgrade: store.UpgradeReport34{
			PreviousVersion: str34("1.0.0.0"), CurrentVersion: "2.0.0.0",
			IsUpgrade: true, MigrationsApplied: []any{"0002_roles"},
			DurationMs: 9,
		},
	}
	fake.verify.Status = fake.status
	buf := &bytes.Buffer{}
	f := &b34Fixture{store: fake, recorder: recorder, logBuf: buf}
	f.handler = NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(buf, nil)),
		Guard:          guard,
		Batch34:        fake,
		Now:            func() time.Time { return guardTestNow },
		NetworkReadEnv: func(key string) string { return env[key] },
	})
	return f
}

func (f *b34Fixture) do(method, path, authToken, body string) *httptest.ResponseRecorder {
	return f.doCT(method, path, authToken, body, "application/json", guardTestOrigin)
}

func (f *b34Fixture) doCT(method, path, authToken, body, ct, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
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

func data34Map(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return body.Data
}

var b34Paths = []struct{ method, path string }{
	{"GET", "/api/migrations"},
	{"GET", "/api/migrations/history"},
	{"GET", "/api/migrations/status"},
	{"GET", "/api/migrations/version"},
	{"POST", "/api/migrations/run"},
	{"POST", "/api/migrations/verify"},
	{"POST", "/api/migrations/version"},
}

func TestBatch34GuardMatrix(t *testing.T) {
	f := newB34Fixture(t, b33GuardStore(), nil)
	for _, tc := range b34Paths {
		if rec := f.do(tc.method, tc.path, "", `{}`); rec.Code != 401 {
			t.Errorf("%s %s anon = %d, want 401", tc.method, tc.path, rec.Code)
		}
		if rec := f.do(tc.method, tc.path, sessionJWT("banned-1"), `{}`); rec.Code != 401 {
			t.Errorf("%s %s banned = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	// user (Petugas): 3 GET sesi-saja lolos, 4
	// router:manage 403 FORBIDDEN sebelum validator
	// (body run rusak tetap 403, bukan 422/run).
	user := sessionJWT("user-1")
	for _, tc := range b34Paths[:3] {
		if rec := f.do(tc.method, tc.path, user, ""); rec.Code != 200 {
			t.Errorf("%s user = %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	callsBefore := len(f.store.calls)
	for _, tc := range b34Paths[3:] {
		rec := f.do(tc.method, tc.path, user, `{rusak`)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "FORBIDDEN" {
			t.Errorf("%s user = %d %s, want 403 FORBIDDEN", tc.path, rec.Code, code)
		}
	}
	if len(f.store.calls) != callsBefore {
		t.Errorf("handler jalan untuk user tak berizin: %v", f.store.calls)
	}
	// admin + developer + superadmin: semua lolos.
	for _, id := range []string{"admin-1", "dev-1", "super-1"} {
		for _, tc := range b34Paths {
			body := ""
			if tc.path == "/api/migrations/run" {
				body = `{"dryRun":true}`
			}
			if rec := f.do(tc.method, tc.path, sessionJWT(id), body); rec.Code != 200 {
				t.Errorf("%s %s %s = %d %s", tc.method, tc.path, id, rec.Code, rec.Body)
			}
		}
	}
	// Origin asing mutasi cookie: 403 FORBIDDEN_ORIGIN
	// sebelum permission (user pun origin dulu).
	for _, tc := range b34Paths[4:] {
		rec := f.doCT(tc.method, tc.path, user, `{rusak`,
			"application/json", "https://asing.example.test")
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
			t.Errorf("%s origin asing = %d %s, want FORBIDDEN_ORIGIN",
				tc.path, rec.Code, code)
		}
	}
	// Audit nol 7/7.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit harus nol, dapat %d", len(f.recorder.entries))
	}
	// Stub 405 method lain + Allow persis.
	for _, tc := range []struct{ method, path, allow string }{
		{"POST", "/api/migrations", "GET, HEAD"},
		{"POST", "/api/migrations/history", "GET, HEAD"},
		{"DELETE", "/api/migrations/status", "GET, HEAD"},
		{"PUT", "/api/migrations/version", "GET, HEAD, POST"},
		{"GET", "/api/migrations/run", "POST"},
		{"GET", "/api/migrations/verify", "POST"},
	} {
		rec := f.do(tc.method, tc.path, sessionJWT("admin-1"), `{}`)
		if rec.Code != 405 || rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q",
				tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), tc.allow)
		}
	}
}

func TestBatch34APIKeyGuard(t *testing.T) {
	// read owner admin: GET 4/4 lolos (termasuk
	// version router:manage), POST 3/3 READ_ONLY
	// sebelum permission/body.
	guardStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f := newB34Fixture(t, guardStore, nil)
	for _, tc := range b34Paths[:4] {
		if rec := f.do(tc.method, tc.path, token, ""); rec.Code != 200 {
			t.Errorf("%s api-key read = %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	for _, tc := range b34Paths[4:] {
		rec := f.do(tc.method, tc.path, token, `{rusak`)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
			t.Errorf("%s api-key read = %d %s, want READ_ONLY_API_KEY",
				tc.path, rec.Code, code)
		}
	}
	// read owner user: version GET FORBIDDEN, sesi-saja lolos.
	guardStore, token = apiKeyStore("read", rolePtr("user"), nil)
	f = newB34Fixture(t, guardStore, nil)
	if rec := f.do("GET", "/api/migrations/status", token, ""); rec.Code != 200 {
		t.Errorf("status api-key read user = %d", rec.Code)
	}
	rec := f.do("GET", "/api/migrations/version", token, "")
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" {
		t.Errorf("version api-key read user = %d %s", rec.Code, code)
	}
	// read-write owner admin: kuasa penuh 7/7 tanpa
	// session-only, bebas Origin (paritas Q2).
	guardStore, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	f = newB34Fixture(t, guardStore, nil)
	for _, tc := range b34Paths {
		body := ""
		if tc.path == "/api/migrations/run" {
			body = `{"dryRun":true}`
		}
		rec := f.doCT(tc.method, tc.path, token, body,
			"application/json", "https://asing.example.test")
		if rec.Code != 200 {
			t.Errorf("%s %s api-key rw = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit api-key harus nol, dapat %d", len(f.recorder.entries))
	}
}

func TestBatch34ReadShapingFilter(t *testing.T) {
	f := newB34Fixture(t, b33GuardStore(), nil)
	user := sessionJWT("user-1")
	rec := f.do("GET", "/api/migrations", user, "")
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content-type = %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("cache-control = %q", cc)
	}
	data := data34Map(t, rec)
	if data["totalItems"] != float64(3) || data["filteredCount"] != float64(3) {
		t.Errorf("total/filtered = %v/%v", data["totalItems"], data["filteredCount"])
	}
	ov := data["overview"].(map[string]any)
	if ov["status"] != "failed" || ov["timescaleStatus"] != "active" ||
		ov["timescaleRetentionDays"] != float64(30) ||
		ov["advisoryLockKey"] != "727274001" ||
		ov["trackerTable"] != `drizzle."__drizzle_migrations"` {
		t.Errorf("overview = %v", ov)
	}
	items := data["items"].([]any)
	failed := items[2].(map[string]any)
	if failed["rollbackExecuted"] != true ||
		failed["errorMessage"] != "duplicate key sintetis" {
		t.Errorf("item failed = %v", failed)
	}
	applied := items[0].(map[string]any)
	if _, ok := applied["rollbackExecuted"]; ok {
		t.Errorf("rollbackExecuted harus absen di applied: %v", applied)
	}
	if applied["errorMessage"] != nil || applied["failedStatement"] != nil {
		t.Errorf("errorMessage applied harus null: %v", applied)
	}
	// Filter: status asing menyaring habis, total tetap.
	data = data34Map(t, f.do("GET", "/api/migrations?status=asing", user, ""))
	if data["filteredCount"] != float64(0) || data["totalItems"] != float64(3) {
		t.Errorf("status asing = %v/%v", data["filteredCount"], data["totalItems"])
	}
	data = data34Map(t, f.do("GET", "/api/migrations?status=pending", user, ""))
	if data["filteredCount"] != float64(1) {
		t.Errorf("status pending filtered = %v", data["filteredCount"])
	}
	// q menang atas query; query cadangan; q trim+lower
	// substring nama/error/summary.
	data = data34Map(t, f.do("GET", "/api/migrations?q=notes&query=auth", user, ""))
	if data["filteredCount"] != float64(1) ||
		data["items"].([]any)[0].(map[string]any)["tag"] != "0001_notes" {
		t.Errorf("q menang = %v", data["items"])
	}
	data = data34Map(t, f.do("GET", "/api/migrations?query=%20AUTH%20", user, ""))
	if data["filteredCount"] != float64(1) {
		t.Errorf("query cadangan = %v", data["filteredCount"])
	}
	data = data34Map(t, f.do("GET", "/api/migrations?q=duplicate", user, ""))
	if data["filteredCount"] != float64(1) {
		t.Errorf("q errorMessage = %v", data["filteredCount"])
	}
	// Duplikat status: pertama menang (searchParams.get).
	data = data34Map(t, f.do("GET",
		"/api/migrations?status=pending&status=applied", user, ""))
	if data["filteredCount"] != float64(1) {
		t.Errorf("status duplikat pertama = %v", data["filteredCount"])
	}
	// History non-raw = items saja; raw=true persis =
	// baris mentah created_at string/null; raw lain =
	// non-raw.
	rec = f.do("GET", "/api/migrations/history", user, "")
	var histBody struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &histBody); err != nil ||
		len(histBody.Data) != 3 {
		t.Fatalf("history = %s %v", rec.Body, err)
	}
	rec = f.do("GET", "/api/migrations/history?raw=true", user, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &histBody); err != nil ||
		len(histBody.Data) != 2 {
		t.Fatalf("history raw = %s %v", rec.Body, err)
	}
	if histBody.Data[0]["created_at"] != "1788829112625" ||
		histBody.Data[1]["created_at"] != nil {
		t.Errorf("created_at raw = %v", histBody.Data)
	}
	rec = f.do("GET", "/api/migrations/history?raw=TRUE", user, "")
	if err := json.Unmarshal(rec.Body.Bytes(), &histBody); err != nil ||
		len(histBody.Data) != 3 {
		t.Errorf("raw=TRUE harus non-raw: %s", rec.Body)
	}
	// Status shaping.
	data = data34Map(t, f.do("GET", "/api/migrations/status", user, ""))
	if data["appliedCount"] != float64(2) || data["hashValid"] != false ||
		data["pending"].([]any)[0] != "0002_roles" {
		t.Errorf("status = %v", data)
	}
	// Error store = 500 generik tanpa bocor.
	f.store.err = errors.New("SELECT rahasia-sintetis gagal")
	rec = f.do("GET", "/api/migrations/status", user, "")
	code, _ := errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" ||
		strings.Contains(rec.Body.String(), "rahasia") ||
		strings.Contains(f.logBuf.String(), "rahasia") {
		t.Errorf("500 generik = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
}

func TestBatch34VersionShaping(t *testing.T) {
	admin := sessionJWT("admin-1")
	// Env kosong: current 1.0.0.0 = recorded, tidak pending.
	f := newB34Fixture(t, b33GuardStore(), nil)
	data := data34Map(t, f.do("GET", "/api/migrations/version", admin, ""))
	if data["currentVersion"] != "1.0.0.0" ||
		data["recordedVersion"] != "1.0.0.0" ||
		data["isUpgradePending"] != false {
		t.Errorf("version = %v", data)
	}
	hist := data["history"].([]any)[0].(map[string]any)
	if hist["migrated_at"] != "2026-12-20T00:00:00.000Z" ||
		hist["migrations_applied"] != float64(2) ||
		hist["details"].(map[string]any)["durationMs"] != float64(5) {
		t.Errorf("history row = %v", hist)
	}
	// APP_VERSION trim menang; NEXT_PUBLIC cadangan;
	// turun versi pun pending.
	f = newB34Fixture(t, b33GuardStore(), map[string]string{
		"APP_VERSION": " 2.0.0.0 ", "NEXT_PUBLIC_APP_VERSION": "3.0.0.0"})
	data = data34Map(t, f.do("GET", "/api/migrations/version", admin, ""))
	if data["currentVersion"] != "2.0.0.0" || data["isUpgradePending"] != true {
		t.Errorf("version env = %v", data)
	}
	f = newB34Fixture(t, b33GuardStore(), map[string]string{
		"APP_VERSION": "  ", "NEXT_PUBLIC_APP_VERSION": "0.9.0.0"})
	data = data34Map(t, f.do("GET", "/api/migrations/version", admin, ""))
	if data["currentVersion"] != "0.9.0.0" || data["isUpgradePending"] != true {
		t.Errorf("version turun = %v", data)
	}
	// recorded null: pending false.
	f = newB34Fixture(t, b33GuardStore(), nil)
	f.store.recorded = nil
	data = data34Map(t, f.do("GET", "/api/migrations/version", admin, ""))
	if data["recordedVersion"] != nil || data["isUpgradePending"] != false {
		t.Errorf("version null = %v", data)
	}
	// POST body apa pun tidak dibaca (rusak/raksasa/CT
	// asing tetap jalan), current dari env.
	f = newB34Fixture(t, b33GuardStore(), map[string]string{"APP_VERSION": "2.0.0.0"})
	rec := f.doCT("POST", "/api/migrations/version", admin,
		strings.Repeat("x", 100*1024), "text/plain", guardTestOrigin)
	if rec.Code != 200 {
		t.Fatalf("version POST body raksasa = %d %s", rec.Code, rec.Body)
	}
	data = data34Map(t, rec)
	if data["previousVersion"] != "1.0.0.0" ||
		data["currentVersion"] != "2.0.0.0" || data["isUpgrade"] != true ||
		data["migrationsApplied"].([]any)[0] != "0002_roles" {
		t.Errorf("upgrade report = %v", data)
	}
	if got := f.store.calls[len(f.store.calls)-1]; got != "apply:2.0.0.0" {
		t.Errorf("apply current = %q", got)
	}
}

func TestBatch34RunValidatorAsimetris(t *testing.T) {
	admin := sessionJWT("admin-1")
	f := newB34Fixture(t, b33GuardStore(), nil)
	// Body rusak/kosong/salah CT -> {} run sungguhan
	// dryRun=false timescale=false.
	for _, tc := range []struct{ body, ct string }{
		{`{rusak`, "application/json"},
		{"", "application/json"},
		{`{"dryRun":true}`, "text/plain"},
		{`{"dryRun":true}`, ""},
		{"bukan json", "application/json"},
		{`{} sampah`, "application/json"},
	} {
		before := len(f.store.runArgs)
		rec := f.doCT("POST", "/api/migrations/run", admin, tc.body, tc.ct, guardTestOrigin)
		if rec.Code != 200 {
			t.Errorf("run %q ct=%q = %d %s", tc.body, tc.ct, rec.Code, rec.Body)
			continue
		}
		if len(f.store.runArgs) != before+1 ||
			f.store.runArgs[before] != [2]bool{false, false} {
			t.Errorf("run %q args = %v, want [false false]", tc.body, f.store.runArgs)
		}
	}
	// JSON sah: boolean diterima, BOM ditelan.
	for _, tc := range []struct {
		body string
		want [2]bool
	}{
		{`{}`, [2]bool{false, false}},
		{`{"dryRun":true}`, [2]bool{true, false}},
		{`{"timescale":true,"dryRun":true}`, [2]bool{true, true}},
		{"\xef\xbb\xbf{\"dryRun\":true}", [2]bool{true, false}},
		{`{"dryRun":false,"dryRun":true}`, [2]bool{true, false}},
	} {
		before := len(f.store.runArgs)
		rec := f.do("POST", "/api/migrations/run", admin, tc.body)
		if rec.Code != 200 || len(f.store.runArgs) != before+1 ||
			f.store.runArgs[before] != tc.want {
			t.Errorf("run %q = %d args=%v want %v", tc.body, rec.Code,
				f.store.runArgs, tc.want)
		}
	}
	// Shaping run: timescale absen bila tidak diminta.
	data := data34Map(t, f.do("POST", "/api/migrations/run", admin, `{"dryRun":true}`))
	if _, ok := data["timescale"]; ok {
		t.Errorf("timescale harus absen: %v", data)
	}
	if data["applied"].([]any)[0] != "0002_roles" || data["durationMs"] != float64(7) {
		t.Errorf("run data = %v", data)
	}
	// Timescale hadir: enabled+isHypertable / reason.
	reason := "Ekstensi timescaledb tidak tersedia di instance PostgreSQL"
	f.store.runRes.Timescale = &store.Timescale34{Enabled: false, Reason: &reason}
	data = data34Map(t, f.do("POST", "/api/migrations/run", admin, `{"timescale":true}`))
	ts := data["timescale"].(map[string]any)
	if ts["enabled"] != false || ts["reason"] != reason {
		t.Errorf("timescale gagal = %v", ts)
	}
	f.store.runRes.Timescale = &store.Timescale34{Enabled: true, IsHypertable: true}
	data = data34Map(t, f.do("POST", "/api/migrations/run", admin, `{"timescale":true}`))
	ts = data["timescale"].(map[string]any)
	if ts["enabled"] != true || ts["isHypertable"] != true {
		t.Errorf("timescale aktif = %v", ts)
	}
	f.store.runRes.Timescale = nil
	// JSON sah bukan objek / field asing / non-boolean
	// = 422 zod strict, runner tidak jalan.
	for _, tc := range []struct{ body, wantField, wantMsg string }{
		{`null`, "", "Invalid input: expected object, received null"},
		{`[]`, "", "Invalid input: expected object, received array"},
		{`"x"`, "", "Invalid input: expected object, received string"},
		{`123`, "", "Invalid input: expected object, received number"},
		{`true`, "", "Invalid input: expected object, received boolean"},
		{`{"dryRun":"true"}`, "dryRun", "Invalid input: expected boolean, received string"},
		{`{"dryRun":null}`, "dryRun", "Invalid input: expected boolean, received null"},
		{`{"timescale":1}`, "timescale", "Invalid input: expected boolean, received number"},
		{`{"asing":1}`, "", `Unrecognized key: "asing"`},
		{`{"z":1,"a":2}`, "", `Unrecognized keys: "z", "a"`},
		{`{"2":1,"10":1,"1":1,"a":1}`, "", `Unrecognized keys: "1", "2", "10", "a"`},
	} {
		before := len(f.store.runArgs)
		rec := f.do("POST", "/api/migrations/run", admin, tc.body)
		if rec.Code != 422 {
			t.Errorf("run %s = %d %s, want 422", tc.body, rec.Code, rec.Body)
			continue
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Details []struct {
					Field   string `json:"field"`
					Message string `json:"message"`
				} `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode 422: %v", err)
		}
		if body.Error.Code != "VALIDATION_ERROR" ||
			body.Error.Message != "Check the supplied fields." ||
			len(body.Error.Details) != 1 ||
			body.Error.Details[0].Field != tc.wantField ||
			body.Error.Details[0].Message != tc.wantMsg {
			t.Errorf("run %s details = %+v, want %q %q",
				tc.body, body.Error, tc.wantField, tc.wantMsg)
		}
		if len(f.store.runArgs) != before {
			t.Errorf("run %s runner jalan padahal 422", tc.body)
		}
	}
	// Urutan issue: dryRun -> timescale -> unrecognized.
	rec := f.do("POST", "/api/migrations/run", admin,
		`{"timescale":"x","dryRun":"y","asing":1}`)
	var body struct {
		Error struct {
			Details []struct {
				Field string `json:"field"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if len(body.Error.Details) != 3 ||
		body.Error.Details[0].Field != "dryRun" ||
		body.Error.Details[1].Field != "timescale" ||
		body.Error.Details[2].Field != "" {
		t.Errorf("urutan issue = %+v", body.Error.Details)
	}
	// Cap 16 KiB: lewat = 413 runner tidak jalan
	// (deviasi legacy nol cap).
	before := len(f.store.runArgs)
	rec = f.do("POST", "/api/migrations/run", admin,
		`{"dryRun":true}`+strings.Repeat(" ", batch34BodyCap))
	if rec.Code != 413 || len(f.store.runArgs) != before {
		t.Errorf("run cap = %d args %d->%d", rec.Code, before, len(f.store.runArgs))
	}
	if code, _ := errorCode(t, rec); code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap code = %s", code)
	}
}

func TestBatch34VerifyShaping(t *testing.T) {
	admin := sessionJWT("admin-1")
	f := newB34Fixture(t, b33GuardStore(), nil)
	// Body rusak/raksasa tidak dibaca.
	rec := f.doCT("POST", "/api/migrations/verify", admin,
		strings.Repeat("{", 100*1024), "text/plain", guardTestOrigin)
	if rec.Code != 200 {
		t.Fatalf("verify = %d %s", rec.Code, rec.Body)
	}
	data := data34Map(t, rec)
	if data["idempotent"] != true || data["reAppliedCount"] != float64(0) {
		t.Errorf("verify = %v", data)
	}
	first := data["firstRunResult"].(map[string]any)
	second := data["secondRunResult"].(map[string]any)
	if first["applied"].([]any)[0] != "0002_roles" ||
		len(second["applied"].([]any)) != 0 ||
		len(second["pending"].([]any)) != 0 {
		t.Errorf("verify runs = %v / %v", first, second)
	}
	if _, ok := first["timescale"]; ok {
		t.Errorf("timescale verify harus absen: %v", first)
	}
	if data["status"].(map[string]any)["trackerExists"] != true {
		t.Errorf("verify status = %v", data["status"])
	}
	// Error runner = 500 generik, canary nol bocor.
	f.store.err = errors.New("statement rahasia-sintetis")
	rec = f.do("POST", "/api/migrations/verify", admin, "")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "rahasia") ||
		strings.Contains(f.logBuf.String(), "rahasia") {
		t.Errorf("verify 500 = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit verify harus nol")
	}
	_ = http.StatusOK
}
