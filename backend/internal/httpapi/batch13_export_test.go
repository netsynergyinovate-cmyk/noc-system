package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/state"
	"noc-isp/backend/internal/store"
)

// --- fake store export/v1-data ---

type fakeExportReportsStore struct {
	err   error
	empty bool
	calls []string
}

func objOf(pairs ...any) *store.Obj {
	o := store.NewObj()
	for i := 0; i < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func (f *fakeExportReportsStore) ExportAlerts(
	_ context.Context, _ time.Time) ([]*store.Obj, [][]any, error) {
	f.calls = append(f.calls, "alerts")
	if f.empty {
		return []*store.Obj{}, nil, f.err
	}
	return []*store.Obj{objOf("id", "a1", "kind", "los")},
		[][]any{{"a1", "=cmd", "kritis", "-", int64(1),
			"1970-01-01T00:00:01.000Z", "-", "-", "-", "-",
			"Lokasi, \"X\"", "-"}}, f.err
}

func (f *fakeExportReportsStore) ExportAnomalies(
	_ context.Context, _ time.Time) ([]*store.Obj, [][]any, error) {
	f.calls = append(f.calls, "anomalies")
	if f.empty {
		return []*store.Obj{}, nil, f.err
	}
	return []*store.Obj{objOf("id", "n1", "type", "spike")},
		[][]any{{"n1", "spike", "tinggi", int64(2),
			"1970-01-01T00:00:02.000Z",
			objOf("sebab", "uji")}}, f.err
}

func (f *fakeExportReportsStore) ExportCustomers(
	_ context.Context) ([]*store.Obj, [][]any, error) {
	f.calls = append(f.calls, "customers")
	if f.empty {
		return []*store.Obj{}, nil, f.err
	}
	return []*store.Obj{objOf("id", "c1", "name", "Pelanggan Uji",
			"latitude", -2.5)},
		[][]any{{"c1", "Pelanggan Uji", "pppoe1", "Router Uji",
			"ODP-1", "Alamat", -2.5, 101.2, -20.5, "lunas"}},
		f.err
}

func (f *fakeExportReportsStore) ExportBillingOverview(
	_ context.Context, _ float64) (*store.Obj, [][]any, int, error) {
	f.calls = append(f.calls, "billing")
	if f.empty {
		return objOf("sync", objOf(), "rows", []any{},
			"unmatched", []any{}), nil, 0, f.err
	}
	overview := objOf(
		"sync", objOf("intervalSeconds", int64(3600),
			"running", nil, "nextRunAt", float64(1800000300),
			"runs", []any{}),
		"rows", []any{objOf("customerId", "c1",
			"name", "Pelanggan Uji")},
		"unmatched", []any{})
	return overview, [][]any{{"c1", "Pelanggan Uji", "pppoe1",
		"Router Uji", "lunas", "exact", "INV-1"}}, 1, f.err
}

func (f *fakeExportReportsStore) ReadExternalDataset(
	_ context.Context, name string, limit, offset int,
) ([]*store.Obj, bool, error) {
	f.calls = append(f.calls, "data:"+name)
	if f.err != nil {
		return nil, false, f.err
	}
	return []*store.Obj{objOf("id", "c1", "name", "Pelanggan Uji")},
		offset == 0, nil
}

// --- fake repo audit fase1 ---

type fakeAuditRepo struct {
	fase1.Repository
	rows    []fase1.AuditRow
	lastQ   fase1.AuditRowsQuery
	queries int
}

func (f *fakeAuditRepo) AuditRows(
	_ context.Context, q fase1.AuditRowsQuery,
) ([]fase1.AuditRow, error) {
	f.lastQ = q
	f.queries++
	return f.rows, nil
}

type batch13Fixture struct {
	handler  http.Handler
	store    *fakeExportReportsStore
	repo     *fakeAuditRepo
	recorder *fakeRecorder
	env      map[string]string
}

func newBatch13Fixture(t *testing.T, guardStore *fakeGuardStore,
	withDashboard bool) *batch13Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	f := &batch13Fixture{
		store:    &fakeExportReportsStore{},
		recorder: recorder,
		env:      map[string]string{},
	}
	now := guardTestNow
	userID := "user-1"
	f.repo = &fakeAuditRepo{rows: []fase1.AuditRow{
		{ID: "audit-1", UserID: &userID, Action: "login",
			Target: "sesi", Detail: json.RawMessage(
				`{"summary":"Masuk uji","changes":[{"field":"x"}]}`),
			CreatedAt: now.Add(-time.Hour)},
		{ID: "audit-lama", Action: "lama", Target: "arsip",
			Detail:    json.RawMessage(`{}`),
			CreatedAt: now.Add(-40 * 24 * time.Hour)},
	}}
	svc := fase1.NewServiceWithRepository(f.repo, nil, "live",
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.Now = func() time.Time { return guardTestNow }
	opts := Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:         guard,
		ExportReports: f.store,
		Fase1:         svc,
		ConfigStatus:  true,
		ConfigStatusEnv: func(k string) string {
			return f.env[k]
		},
		Now: func() time.Time { return guardTestNow },
	}
	if withDashboard {
		opts.Data = fakeDashboardData{}
		opts.Verifier = fakeVerifier{}
	}
	f.handler = NewHandler(opts)
	return f
}

type fakeDashboardData struct{}

func (fakeDashboardData) Counts() state.Counts { return state.Counts{} }
func (fakeDashboardData) Routers() []state.Router {
	return nil
}
func (fakeDashboardData) Customers() []state.Customer { return nil }
func (fakeDashboardData) TrafficSeries() []state.TrafficPoint {
	return nil
}
func (fakeDashboardData) BillingServiceMismatches() []state.BillingServiceMismatch {
	return nil
}

type fakeVerifier struct{}

func (fakeVerifier) Verify(string, time.Time) (auth.Identity, error) {
	return auth.Identity{}, errors.New("tiket tidak sah")
}

func (f *batch13Fixture) do(method, target, body, user string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+sessionJWT(user))
		req.Header.Set("Origin", guardTestOrigin)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var batch13Endpoints = []struct{ method, target, body string }{
	{"GET", "/api/export?dataset=customers&download=false&nowSec=1800000000", ""},
	{"POST", "/api/export", `{"dataset":"customers","nowSec":1800000000}`},
	{"GET", "/api/reports?dataset=customers&download=false&nowSec=1800000000", ""},
	{"POST", "/api/reports", `{"dataset":"customers","nowSec":1800000000}`},
	{"GET", "/api/v1/export?dataset=customers&download=false&nowSec=1800000000", ""},
	{"POST", "/api/v1/export", `{"dataset":"customers","nowSec":1800000000}`},
	{"GET", "/api/v1/audit", ""},
	{"GET", "/api/v1/data", ""},
	{"GET", "/api/config/status", ""},
}

func TestBatch13GuardMatrix9(t *testing.T) {
	if len(batch13Endpoints) != 9 {
		t.Fatalf("endpoint = %d, want 9", len(batch13Endpoints))
	}
	f := newBatch13Fixture(t, batch8GuardStore(), false)
	for _, ep := range batch13Endpoints {
		if rec := f.do(ep.method, ep.target, ep.body, ""); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method,
				ep.target, rec.Code)
		}
		// Sesi-saja persis legacy (Q-blocker): role apa pun lolos.
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec := f.do(ep.method, ep.target, ep.body, uid)
			if rec.Code != 200 {
				t.Errorf("%s %s %s = %d %s", uid, ep.method,
					ep.target, rec.Code, rec.Body)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
				t.Errorf("%s Cache-Control = %q", ep.target, cc)
			}
		}
		if rec := f.do(ep.method, ep.target, ep.body, "banned"); rec.Code != 401 {
			t.Errorf("banned %s %s = %d, want 401", ep.method,
				ep.target, rec.Code)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	// Origin asing POST export sesi 403.
	req := httptest.NewRequest("POST", "/api/export",
		strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if code, _ := errorCode(t, rec); rec.Code != 403 ||
		code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s", rec.Code, code)
	}
	// Api-key read: GET lolos, POST export 403 persis legacy
	// (tanpa ReadsOnly). Read-write role user lolos semua.
	fake, token := apiKeyStore("read", rolePtr("user"), nil)
	f = newBatch13Fixture(t, fake, false)
	for _, ep := range batch13Endpoints {
		req := httptest.NewRequest(ep.method, ep.target,
			strings.NewReader(ep.body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		want := 200
		if ep.method == "POST" {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("api-key read %s %s = %d, want %d %s",
				ep.method, ep.target, rec.Code, want, rec.Body)
		}
		if ep.method == "POST" {
			if code, _ := errorCode(t, rec); code != "READ_ONLY_API_KEY" {
				t.Errorf("api-key read POST code = %s", code)
			}
		}
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newBatch13Fixture(t, fake, false)
	for _, ep := range batch13Endpoints {
		req := httptest.NewRequest(ep.method, ep.target,
			strings.NewReader(ep.body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("api-key read-write %s %s = %d %s",
				ep.method, ep.target, rec.Code, rec.Body)
		}
	}
	// Stub 405 Allow per path.
	f = newBatch13Fixture(t, batch8GuardStore(), false)
	for _, tc := range []struct{ method, target, allow string }{
		{"PUT", "/api/export", "GET, HEAD, POST"},
		{"DELETE", "/api/reports", "GET, HEAD, POST"},
		{"PATCH", "/api/v1/export", "GET, HEAD, POST"},
		{"POST", "/api/v1/audit", "GET, HEAD"},
		{"POST", "/api/v1/data", "GET, HEAD"},
		{"DELETE", "/api/config/status", "GET, HEAD"},
	} {
		rec := f.do(tc.method, tc.target, "", "admin-1")
		if rec.Code != 405 ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q",
				tc.method, tc.target, rec.Code,
				rec.Header().Get("Allow"), tc.allow)
		}
	}
}

func TestBatch13ExportSemantics(t *testing.T) {
	f := newBatch13Fixture(t, batch8GuardStore(), false)
	// Unduhan CSV: header + formula injection + kutip RFC.
	rec := f.do("GET",
		"/api/export?dataset=alerts&nowSec=1800000000", "", "user-1")
	if rec.Code != 200 ||
		rec.Header().Get("Content-Type") != "text/csv;charset=utf-8" ||
		rec.Header().Get("X-Row-Count") != "1" ||
		rec.Header().Get("X-Is-Empty") != "false" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"),
			`filename="laporan-alert-2027-01-15.csv"`) {
		t.Fatalf("unduh csv = %d header=%v body=%s", rec.Code,
			rec.Header(), rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "'=cmd") ||
		!strings.Contains(rec.Body.String(), `"Lokasi, ""X"""`) ||
		!strings.HasPrefix(rec.Body.String(), "ID,Jenis,Tingkat,") ||
		strings.HasSuffix(rec.Body.String(), "\n") {
		t.Errorf("isi csv = %q", rec.Body.String())
	}
	// Unduhan JSON pretty + alias reports path sendiri.
	rec = f.do("GET",
		"/api/reports?dataset=pelanggan&format=JSON&nowSec=1800000000",
		"", "user-1")
	if rec.Code != 200 ||
		rec.Header().Get("Content-Type") != "application/json" ||
		!strings.Contains(rec.Body.String(),
			"[\n  {\n    \"id\": \"c1\"") {
		t.Errorf("unduh json reports = %d %s", rec.Code, rec.Body)
	}
	// Envelope download=false: isEmpty data hilang (nyata
	// non-audit), message hilang, meta kanonik.
	rec = f.do("GET",
		"/api/v1/export?dataset=tagihan&format=json&range=aneh&download=false&nowSec=1800000000",
		"", "user-1")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"ok":true`) ||
		!strings.Contains(body, `"dataset":"billing"`) ||
		!strings.Contains(body, `"range":"7d"`) ||
		strings.Contains(body, `"message"`) ||
		!strings.Contains(body, `data-billing-2027-01-15.json`) {
		t.Errorf("envelope billing = %d %s", rec.Code, body)
	}
	// Dataset asing jatuh alerts-history; type cadangan.
	rec = f.do("GET",
		"/api/export?type=anomali&download=false&nowSec=1800000000",
		"", "user-1")
	if !strings.Contains(rec.Body.String(), `"dataset":"anomalies"`) {
		t.Errorf("alias anomali = %s", rec.Body)
	}
	// allowEmpty=false + kosong = 404 NO_DATA + meta.
	f.store.empty = true
	rec = f.do("GET",
		"/api/export?dataset=customers&allowEmpty=false&nowSec=1800000000",
		"", "user-1")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"code":"NO_DATA"`) ||
		!strings.Contains(rec.Body.String(), `"rowCount":0`) {
		t.Errorf("NO_DATA = %d %s", rec.Code, rec.Body)
	}
	// Mock kosong: header customers 11 kolom (Status Online).
	rec = f.do("GET",
		"/api/export?dataset=customers&nowSec=1800000000", "", "user-1")
	if rec.Code != 200 ||
		rec.Header().Get("X-Is-Empty") != "true" ||
		!strings.Contains(rec.Body.String(), "Status Online") {
		t.Errorf("mock customers = %d %s", rec.Code, rec.Body)
	}
	// Mock anomalies header 7 kolom tanpa Detail.
	rec = f.do("GET",
		"/api/export?dataset=anomalies&nowSec=1800000000", "", "user-1")
	if !strings.Contains(rec.Body.String(), "Selesai (ISO)") ||
		strings.Contains(rec.Body.String(), "Detail") {
		t.Errorf("mock anomalies = %s", rec.Body)
	}
	// Mock billing JSON objek overview, isEmpty true di data.
	rec = f.do("POST", "/api/export",
		`{"dataset":"billing","format":"json","nowSec":1800000000}`,
		"user-1")
	body = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"isEmpty":true`) ||
		!strings.Contains(body, `billing-sync-`) ||
		!strings.Contains(body, `\"rows\": []`) {
		t.Errorf("mock billing = %d %s", rec.Code, body)
	}
	// DB mati = mock kosong 200 persis legacy (bukan 502).
	f.store.empty = false
	f.store.err = errors.New("db mati canary")
	rec = f.do("GET",
		"/api/export?dataset=customers&download=false&nowSec=1800000000",
		"", "user-1")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"isEmpty":true`) ||
		strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("db mati mock = %d %s", rec.Code, rec.Body)
	}
	f.store.err = nil
	// Audit-log nyata: saring range 7d membuang entri lama,
	// isEmpty false hadir.
	rec = f.do("GET",
		"/api/export?dataset=audit&format=json&download=false&nowSec=1800000000",
		"", "user-1")
	body = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "audit-1") ||
		strings.Contains(body, "audit-lama") ||
		!strings.Contains(body, `"isEmpty":false`) {
		t.Errorf("export audit = %d %s", rec.Code, body)
	}
	// nowSec NaN GET = 500 INTERNAL_ERROR persis legacy.
	rec = f.do("GET", "/api/export?nowSec=abc", "", "user-1")
	if code, _ := errorCode(t, rec); rec.Code != 500 ||
		code != "INTERNAL_ERROR" {
		t.Errorf("nowSec NaN = %d %s", rec.Code, code)
	}
	// POST body rusak/array = default; null = 500; nowSec
	// string diabaikan (jam server); allowEmpty string
	// "false" tidak melarang kosong.
	for _, tc := range []struct {
		body string
		want int
	}{
		{`bukan json`, 200},
		{`[1,2]`, 200},
		{`"teks"`, 200},
		{`null`, 500},
		{`{"nowSec":"1800000000","dataset":"customers"}`, 200},
		{`{"dataset":123,"format":true}`, 200},
	} {
		rec = f.do("POST", "/api/export", tc.body, "user-1")
		if rec.Code != tc.want {
			t.Errorf("POST body %s = %d, want %d %s", tc.body,
				rec.Code, tc.want, rec.Body)
		}
	}
	f.store.empty = true
	rec = f.do("POST", "/api/export",
		`{"dataset":"customers","allowEmpty":"false","nowSec":1800000000}`,
		"user-1")
	if rec.Code != 200 {
		t.Errorf("allowEmpty string = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/export",
		`{"dataset":"customers","allowEmpty":false,"nowSec":1800000000}`,
		"user-1")
	if rec.Code != 404 {
		t.Errorf("allowEmpty false = %d %s", rec.Code, rec.Body)
	}
	f.store.empty = false
	// Cap 413 bersarang.
	rec = f.do("POST", "/api/export",
		`{"dataset":"`+strings.Repeat("x", 17*1024)+`"}`, "user-1")
	if code, _ := errorCode(t, rec); rec.Code != 413 ||
		code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap = %d %s", rec.Code, code)
	}
}

func TestBatch13V1AuditDataConfig(t *testing.T) {
	f := newBatch13Fixture(t, batch8GuardStore(), false)
	// v1/audit bentuk + parser longgar diteruskan.
	rec := f.do("GET",
		"/api/v1/audit?limit=999&before=1800000000&action=login&q=ses",
		"", "user-1")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"ok":true`) ||
		!strings.Contains(body, `"entries"`) ||
		!strings.Contains(body, `"data"`) ||
		!strings.Contains(body, `"total":2`) ||
		!strings.Contains(body, "Masuk uji") {
		t.Errorf("v1/audit = %d %s", rec.Code, body)
	}
	if f.repo.lastQ.Limit != 50 || f.repo.lastQ.Action != "login" ||
		f.repo.lastQ.Q != "ses" || f.repo.lastQ.Before == nil ||
		f.repo.lastQ.Before.Unix() != 1800000000 {
		t.Errorf("query audit = %+v", f.repo.lastQ)
	}
	// v1/data daftar 30 urutan persis, tanpa meta.
	rec = f.do("GET", "/api/v1/data", "", "user-1")
	var list struct {
		Data []string `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil ||
		len(list.Data) != 30 || list.Data[0] != "routers" ||
		list.Data[29] != "kasir-registrations" ||
		strings.Contains(rec.Body.String(), `"meta"`) {
		t.Errorf("daftar dataset = %d %s", rec.Code, rec.Body)
	}
	// Dataset dikenal + meta nextOffset; duplikat terakhir
	// menang; dataset di-trim.
	rec = f.do("GET",
		"/api/v1/data?dataset=routers&dataset=%20customers%20&limit=1&offset=0",
		"", "user-1")
	body = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"dataset":"customers"`) ||
		!strings.Contains(body, `"nextOffset":1`) {
		t.Errorf("v1/data customers = %d %s", rec.Code, body)
	}
	// Asing + case-sensitive 404.
	for _, target := range []string{
		"/api/v1/data?dataset=Customers",
		"/api/v1/data?dataset=tidak-ada",
	} {
		rec = f.do("GET", target, "", "user-1")
		if code, _ := errorCode(t, rec); rec.Code != 404 ||
			code != "UNKNOWN_DATASET" {
			t.Errorf("%s = %d %s", target, rec.Code, code)
		}
	}
	// Validasi zod strict pesan persis.
	for _, tc := range []struct{ target, want string }{
		{"/api/v1/data?limit=abc",
			"Invalid input: expected number, received NaN"},
		{"/api/v1/data?limit=0",
			"Too small: expected number to be >=1"},
		{"/api/v1/data?limit=1001",
			"Too big: expected number to be <=1000"},
		{"/api/v1/data?offset=-1",
			"Too small: expected number to be >=0"},
		{"/api/v1/data?dataset=",
			"Too small: expected string to have >=1 characters"},
		{"/api/v1/data?foo=1", `Unrecognized key: \"foo\"`},
	} {
		rec = f.do("GET", tc.target, "", "user-1")
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), tc.want) ||
			!strings.Contains(rec.Body.String(),
				`"message":"Check the supplied fields."`) {
			t.Errorf("%s = %d %s, want %q", tc.target,
				rec.Code, rec.Body, tc.want)
		}
	}
	// Error DB v1/data = 500 (tidak ditelan).
	f.store.err = errors.New("db mati canary")
	rec = f.do("GET", "/api/v1/data?dataset=customers", "", "user-1")
	if code, _ := errorCode(t, rec); rec.Code != 500 ||
		code != "INTERNAL_ERROR" ||
		strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("v1/data db mati = %d %s", rec.Code, rec.Body)
	}
	f.store.err = nil

	// config/status env kosong: default + missingKeys.
	rec = f.do("GET", "/api/config/status", "", "user-1")
	body = rec.Body.String()
	if rec.Code != 200 ||
		!strings.Contains(body, `"success":true`) ||
		!strings.Contains(body, `"url":"http://localhost:3000"`) ||
		!strings.Contains(body, `"backendUrl":"http://localhost:8080"`) ||
		!strings.Contains(body, `"missingKeys":["DATABASE_URL","BETTER_AUTH_SECRET"]`) ||
		strings.Contains(body, `"secret"`) {
		t.Errorf("config kosong = %d %s", rec.Code, body)
	}
	// Canary secret tidak pernah keluar; redaksi persis.
	f.env = map[string]string{
		"DATABASE_URL":        "postgresql://starter:canary-db-pass@postgres:5432/starter",
		"BETTER_AUTH_SECRET":  "canary-auth-secret-0123456789abcdef",
		"BETTER_AUTH_URL":     "https://noc.example.test:8443",
		"DASHBOARD_DATA":      "live",
		"MIKROTIK_REST_HOST":  "192.0.2.1",
		"MIKROTIK_REST_USER":  "admin-uji",
		"MIKROTIK_MODE":       "real",
		"BILLING_PASSWORD":    "canary-billing-pass",
		"GENIEACS_TIMEOUT_MS": "7000",
		"BACKEND_URL":         "https://backend.example.test",
	}
	rec = f.do("GET", "/api/config/status", "", "user-1")
	body = rec.Body.String()
	for _, canary := range []string{
		"canary-db-pass", "canary-auth-secret", "canary-billing-pass",
	} {
		if strings.Contains(body, canary) {
			t.Errorf("secret bocor %s: %s", canary, body)
		}
	}
	if !strings.Contains(body, "postgresql://starter:***@postgres:5432/starter") ||
		!strings.Contains(body, `"secret":"[REDACTED]"`) ||
		!strings.Contains(body, `"password":"[REDACTED]"`) ||
		!strings.Contains(body, `"timeoutMs":7000`) ||
		!strings.Contains(body, `"missingKeys":["MIKROTIK_REST_PASSWORD"]`) ||
		!strings.Contains(body, `"isGoLiveReady":false`) {
		t.Errorf("config canary = %d %s", rec.Code, body)
	}
	// Secret pendek = error saja, bukan missingKeys.
	f.env["BETTER_AUTH_SECRET"] = "pendek"
	f.env["MIKROTIK_REST_PASSWORD"] = "canary-mikrotik-pass"
	rec = f.do("GET", "/api/config/status", "", "user-1")
	body = rec.Body.String()
	if !strings.Contains(body,
		"BETTER_AUTH_SECRET minimal 32 karakter.") ||
		strings.Contains(body, "canary-mikrotik-pass") {
		t.Errorf("config secret pendek = %s", body)
	}
}

func TestBatch13V1RoutingVsDashboardTicket(t *testing.T) {
	f := newBatch13Fixture(t, batch8GuardStore(), true)
	// Tanpa tiket dashboard pun guard Jalur A yang menjawab.
	rec := f.do("GET", "/api/v1/data", "", "")
	if code, _ := errorCode(t, rec); rec.Code != 401 ||
		code != "UNAUTHORIZED" {
		t.Errorf("v1/data anon = %d %s %s", rec.Code, code, rec.Body)
	}
	rec = f.do("GET", "/api/v1/data", "", "user-1")
	if rec.Code != 200 {
		t.Errorf("v1/data sesi tanpa tiket = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/v1/audit", "", "user-1")
	if rec.Code != 200 {
		t.Errorf("v1/audit sesi tanpa tiket = %d %s", rec.Code, rec.Body)
	}
	// Rute dashboard existing tetap bertiket.
	rec = f.do("GET", "/api/v1/summary", "", "")
	if rec.Code != 401 {
		t.Errorf("dashboard summary anon = %d %s", rec.Code, rec.Body)
	}
}

// Gerbang korpus Batch 13: dateStr legacy toISOString().slice(0,10)
// memotong tahun melebar; nama file tahun 10000 = "+010000-01".
func TestBatch13JSDateStrTahunMelebar(t *testing.T) {
	for sec, want := range map[float64]string{
		1797336000:   "2026-12-15",
		253402300799: "9999-12-31",
		253402300800: "+010000-01",
		-62167219200: "0000-01-01",
	} {
		got, ok := jsDateStr(sec)
		if !ok || got != want {
			t.Errorf("jsDateStr(%v) = %q,%v mau %q", sec, got, ok, want)
		}
	}
}
