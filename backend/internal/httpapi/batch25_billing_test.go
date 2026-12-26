package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/billing"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/store"
)

// Batch 25 handler billing mutasi 11: matriks guard
// (7 sesi-saja, 4 billing:manage, api-key read ditolak
// 11/11, Origin mutasi cookie), validasi/shaping/error
// paritas (issues mismatch, details settings, tanpa
// details billing/test), alias method + body menimpa
// key path, audit mismatch fail-open + billing-sync
// 2xx + nol audit sisanya, stream NDJSON, demo/409/503
// billing-sync, presedensi billing-test, canary secret
// nol bocor log/error. Upstream/DB mock saja.

type fakeBatch25Store struct {
	calls       map[string]int
	records     []store.MismatchRecord24
	settingsIn  store.RunsnetSettingsInput25
	settingsErr error
	testErr     error
	syncErr     error
	syncSteps   []store.SyncStepEvent25
}

func newFakeBatch25() *fakeBatch25Store {
	return &fakeBatch25Store{calls: map[string]int{}}
}
func (f *fakeBatch25Store) hit(name string) { f.calls[name]++ }
func (f *fakeBatch25Store) OperatorName25(_ context.Context,
	_ string, _ bool) string {
	f.hit("operator")
	return "Operator Sintetis"
}
func (f *fakeBatch25Store) ResolveMismatch25(
	rec store.MismatchRecord24) {
	f.hit("resolve")
	for i, old := range f.records {
		if old.MismatchKey == rec.MismatchKey {
			f.records[i] = rec
			return
		}
	}
	f.records = append(f.records, rec)
}
func (f *fakeBatch25Store) ClearMismatch25(key string) bool {
	f.hit("clear")
	for i, old := range f.records {
		if old.MismatchKey == key {
			f.records = append(f.records[:i], f.records[i+1:]...)
			return true
		}
	}
	return false
}
func (f *fakeBatch25Store) SaveRunsnetSettings25(
	_ context.Context, in store.RunsnetSettingsInput25) (
	store.RunsnetSettings24, error) {
	f.hit("settings")
	f.settingsIn = in
	if f.settingsErr != nil {
		return store.RunsnetSettings24{}, f.settingsErr
	}
	return store.RunsnetSettings24{
		Source: "database", URL: in.URL, Username: in.Username,
		Target: in.Target, HasPassword: true,
		UpdatedAt: b24Str("2026-12-20T03:00:00.000Z")}, nil
}
func (f *fakeBatch25Store) TestRunsnet25(_ context.Context) (
	any, string, error) {
	f.hit("runsnet-test")
	if f.testErr != nil {
		return nil, "", f.testErr
	}
	return int64(42), "TARGET-SINTETIS", nil
}
func (f *fakeBatch25Store) SyncRunsnet25(_ context.Context,
	onStep func(store.SyncStepEvent25)) (store.SyncSummary25, error) {
	f.hit("runsnet-sync")
	for _, e := range f.syncSteps {
		onStep(e)
	}
	if f.syncErr != nil {
		return store.SyncSummary25{}, f.syncErr
	}
	return store.SyncSummary25{
		CustomersCount: 2, InvoicesCount: 3, PaymentsCount: 1,
		SessionRead: 1, SessionTotal: 2}, nil
}

type fakeTrigger25 struct {
	err   error
	calls int
}

func (f *fakeTrigger25) TriggerManual(_ context.Context) (
	billing.RunOutcome, error) {
	f.calls++
	return billing.RunOutcome{}, f.err
}

type fakeProber25 struct {
	req   deviceprobe.Request
	calls int
}

func (f *fakeProber25) Probe(_ context.Context,
	req deviceprobe.Request) deviceprobe.Result {
	f.calls++
	f.req = req
	code := 200
	latency := 45
	return deviceprobe.Result{
		OK: true, Status: "connected", Code: "CONNECTED",
		StatusCode: &code, Message: "Sistem billing terhubung",
		LatencyMs: &latency, EndpointTested: "http://host/login",
		Timestamp: 1760000000,
		Data: deviceprobe.OrderedMap{
			{Key: "info", Value: "Sistem billing terhubung"},
			{Key: "csrf", Value: true}},
	}
}

type b25Fixture struct {
	handler  http.Handler
	store    *fakeBatch25Store
	trigger  *fakeTrigger25
	prober   *fakeProber25
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB25Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string) *b25Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch25()
	trigger := &fakeTrigger25{}
	prober := &fakeProber25{}
	buf := &bytes.Buffer{}
	if env == nil {
		env = map[string]string{"DASHBOARD_DATA": "live"}
	}
	opts := Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch24: newFakeBatch24(), Batch25: fake,
		BillingTrigger: trigger, DeviceProber: prober,
		Now:            func() time.Time { return b24Now },
		NetworkReadEnv: func(k string) string { return env[k] },
	}
	return &b25Fixture{NewHandler(opts), fake, trigger,
		prober, recorder, buf}
}

func (f *b25Fixture) do(method, target, body, auth string,
	headers map[string]string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *b25Fixture) session(method, target, body, uid string,
	jsonBody bool) *httptest.ResponseRecorder {
	headers := map[string]string{"Origin": guardTestOrigin}
	if jsonBody {
		headers["Content-Type"] = "application/json"
	}
	return f.do(method, target, body, sessionJWT(uid), headers)
}

var b25Endpoints = []struct {
	method, target, body string
	perm                 bool
	jsonBody             bool
}{
	{"POST", "/api/billing/mismatches",
		`{"mismatchKey":"k1","action":"ignore"}`, false, false},
	{"PATCH", "/api/billing/mismatches",
		`{"mismatchKey":"k1","action":"ignore"}`, false, false},
	{"PUT", "/api/billing/mismatches",
		`{"mismatchKey":"k1","action":"ignore"}`, false, false},
	{"PATCH", "/api/billing/mismatches/k1",
		`{"action":"ignore"}`, false, false},
	{"PUT", "/api/billing/mismatches/k1",
		`{"action":"ignore"}`, false, false},
	{"DELETE", "/api/billing/mismatches/k1", "", false, false},
	{"PUT", "/api/billing/runsnet/settings",
		`{"url":"https://runsnet.example.test","username":"akun-sintetis","target":"TARGET1"}`,
		true, true},
	{"POST", "/api/billing/runsnet/settings/test", "", true, false},
	{"POST", "/api/billing/runsnet/sync", "", false, false},
	{"POST", "/api/billing/sync", "", true, false},
	{"POST", "/api/billing/test",
		`{"host":"billing.example.test","mode":"simulator"}`,
		true, true},
}

func TestBatch25GuardMatrix11(t *testing.T) {
	f := newB25Fixture(t, batch8GuardStore(), nil)
	for _, ep := range b25Endpoints {
		label := ep.method + " " + ep.target
		if rec := f.do(ep.method, ep.target, ep.body, "",
			nil); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", label, rec.Code)
		}
		// Sesi user: sesi-saja lolos, billing:manage 403.
		rec := f.session(ep.method, ep.target, ep.body, "user-1",
			ep.jsonBody)
		want := 200
		if ep.perm {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("user %s = %d, want %d body=%s",
				label, rec.Code, want, rec.Body)
		}
		// Admin lolos semua; Origin salah mutasi cookie 403.
		if rec := f.session(ep.method, ep.target, ep.body,
			"admin-1", ep.jsonBody); rec.Code != 200 {
			t.Errorf("admin %s = %d body=%s", label, rec.Code, rec.Body)
		}
		headers := map[string]string{"Origin": "https://asing.example.test"}
		if ep.jsonBody {
			headers["Content-Type"] = "application/json"
		}
		if rec := f.do(ep.method, ep.target, ep.body,
			sessionJWT("admin-1"), headers); rec.Code != 403 ||
			!strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
			t.Errorf("origin %s = %d body=%s", label, rec.Code, rec.Body)
		}
	}
	// Api-key read ditolak 11/11 sebelum permission/body.
	guardStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f2 := newB25Fixture(t, guardStore, nil)
	for _, ep := range b25Endpoints {
		rec := f2.do(ep.method, ep.target, "{rusak", token, nil)
		if rec.Code != 403 ||
			!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") {
			t.Errorf("api-key read %s %s = %d body=%s",
				ep.method, ep.target, rec.Code, rec.Body)
		}
	}
	if len(f2.store.calls) != 0 || f2.trigger.calls != 0 ||
		f2.prober.calls != 0 {
		t.Errorf("api-key read menyentuh efek: %v", f2.store.calls)
	}
	// Api-key read-write pemilik user: sesi-saja lolos,
	// billing:manage ditolak; tanpa cek Origin.
	guardStore, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f3 := newB25Fixture(t, guardStore, nil)
	for _, ep := range b25Endpoints {
		headers := map[string]string{}
		if ep.jsonBody {
			headers["Content-Type"] = "application/json"
		}
		rec := f3.do(ep.method, ep.target, ep.body, token, headers)
		want := 200
		if ep.perm {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("api-key rw user %s %s = %d, want %d body=%s",
				ep.method, ep.target, rec.Code, want, rec.Body)
		}
	}
}

func TestBatch25MismatchValidationAudit(t *testing.T) {
	f := newB25Fixture(t, batch8GuardStore(), nil)
	// Alias + notes trim + kunci asing dibuang + audit.
	rec := f.session("PATCH", "/api/billing/mismatches",
		`{"mismatchKey":"kunci-a","action":"investigate","notes":"  cek  ","asing":1}`,
		"user-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"notes":"cek"`) ||
		!strings.Contains(rec.Body.String(),
			`"resolvedBy":"Operator Sintetis"`) {
		t.Fatalf("resolve = %d %s", rec.Code, rec.Body)
	}
	if len(f.recorder.entries) != 1 ||
		f.recorder.entries[0].Action != "billing_mismatch_resolve" ||
		f.recorder.entries[0].Target != "kunci-a" {
		t.Fatalf("audit resolve = %+v", f.recorder.entries)
	}
	// Notes kosong -> kunci absen.
	rec = f.session("PUT", "/api/billing/mismatches/kunci-a",
		`{"action":"ignore","notes":"   "}`, "user-1", false)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "notes") {
		t.Fatalf("notes kosong = %d %s", rec.Code, rec.Body)
	}
	// Body mismatchKey menimpa path.
	rec = f.session("PATCH", "/api/billing/mismatches/kunci-a",
		`{"mismatchKey":"kunci-b","action":"manual_pair"}`,
		"user-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"mismatchKey":"kunci-b"`) {
		t.Fatalf("timpa path = %d %s", rec.Code, rec.Body)
	}
	// Body bukan objek {key}: payload hanya path -> 422 action.
	rec = f.session("PATCH", "/api/billing/mismatches/kunci-a",
		`[1,2]`, "user-1", false)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"issues"`) ||
		!strings.Contains(rec.Body.String(), "Tindakan penandaan tidak valid") {
		t.Fatalf("array key = %d %s", rec.Code, rec.Body)
	}
	// Koleksi bukan objek + JSON rusak + validasi issues.
	for body, want := range map[string]int{
		`[]`: 422, `null`: 422, `{rusak`: 400, ``: 400,
		`{}`: 422,
		`{"mismatchKey":"","action":"x","notes":2}`: 422,
	} {
		rec = f.session("POST", "/api/billing/mismatches", body,
			"user-1", false)
		if rec.Code != want {
			t.Errorf("body %q = %d, want %d %s", body, rec.Code,
				want, rec.Body)
		}
	}
	rec = f.session("POST", "/api/billing/mismatches",
		`{"mismatchKey":"","action":"x"}`, "user-1", false)
	if !strings.Contains(rec.Body.String(),
		`"message":"Kunci mismatch tidak boleh kosong"`) ||
		!strings.Contains(rec.Body.String(), `"code":"too_small"`) ||
		!strings.Contains(rec.Body.String(), `"code":"invalid_value"`) {
		t.Fatalf("issues = %s", rec.Body)
	}
	// Key ter-encode utuh proxy: kunci%252Fsintetis ->
	// decode kedua handler -> kunci/sintetis persis GET.
	rec = f.session("PATCH",
		"/api/billing/mismatches/kunci%252Fsintetis",
		`{"action":"ignore"}`, "user-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(),
			`"mismatchKey":"kunci/sintetis"`) {
		t.Fatalf("decode ganda = %d %s", rec.Code, rec.Body)
	}
	// DELETE ada audit clear, tidak ada nol audit baru.
	before := len(f.recorder.entries)
	rec = f.session("DELETE", "/api/billing/mismatches/kunci-b",
		"", "user-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"deleted":true`) ||
		len(f.recorder.entries) != before+1 ||
		f.recorder.entries[before].Action != "billing_mismatch_clear" {
		t.Fatalf("delete = %d %s audit=%d", rec.Code, rec.Body,
			len(f.recorder.entries))
	}
	rec = f.session("DELETE", "/api/billing/mismatches/kunci-b",
		"", "user-1", false)
	if !strings.Contains(rec.Body.String(), `"deleted":false`) ||
		len(f.recorder.entries) != before+1 {
		t.Fatalf("delete ulang = %s audit=%d", rec.Body,
			len(f.recorder.entries))
	}
	// Audit gagal fail-open: mutasi tetap 200.
	f.recorder.err = errors.New("audit sintetis gagal")
	rec = f.session("POST", "/api/billing/mismatches",
		`{"mismatchKey":"kunci-c","action":"ignore"}`, "user-1", false)
	if rec.Code != 200 {
		t.Fatalf("audit fail-open = %d %s", rec.Code, rec.Body)
	}
	// Method sisa 405 Allow gabungan.
	rec = f.session("DELETE", "/api/billing/mismatches", "",
		"admin-1", false)
	if rec.Code != 405 || !strings.Contains(
		rec.Header().Get("Allow"), "POST, PATCH, PUT") {
		t.Fatalf("405 koleksi = %d Allow=%q", rec.Code,
			rec.Header().Get("Allow"))
	}
	rec = f.session("GET", "/api/billing/runsnet/settings/test",
		"", "admin-1", false)
	if rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("405 settings/test = %d Allow=%q", rec.Code,
			rec.Header().Get("Allow"))
	}
}

func TestBatch25SettingsTestSync(t *testing.T) {
	f := newB25Fixture(t, batch8GuardStore(), nil)
	// PUT sah password spasi dipertahankan, tidak keluar.
	rec := f.session("PUT", "/api/billing/runsnet/settings",
		`{"url":" https://runsnet.example.test/p?q=1 ","username":" akun ","password":" ","target":" TARGET1 "}`,
		"admin-1", true)
	if rec.Code != 200 || f.store.settingsIn.Password == nil ||
		*f.store.settingsIn.Password != " " ||
		f.store.settingsIn.URL != "https://runsnet.example.test/p?q=1" {
		t.Fatalf("settings = %d %s in=%+v", rec.Code, rec.Body,
			f.store.settingsIn)
	}
	// Password kosong -> nil (pakai tersimpan).
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{"url":"https://runsnet.example.test","username":"akun","password":"","target":"TARGET1"}`,
		"admin-1", true)
	if rec.Code != 200 || f.store.settingsIn.Password != nil {
		t.Fatalf("settings kosong = %d %s", rec.Code, rec.Body)
	}
	// 415/400/422 details strict.
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{}`, "admin-1", false)
	if rec.Code != 415 {
		t.Fatalf("415 = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{rusak`, "admin-1", true)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "INVALID_JSON") {
		t.Fatalf("400 = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{"url":"ftp://x","username":"","target":"a b","asing":1}`,
		"admin-1", true)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"details"`) ||
		!strings.Contains(rec.Body.String(), "URL harus http(s)") ||
		!strings.Contains(rec.Body.String(), "Unrecognized key") {
		t.Fatalf("422 details = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`[]`, "admin-1", true)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "received array") {
		t.Fatalf("422 array = %d %s", rec.Code, rec.Body)
	}
	// M2 Dewi: URL tanpa host / port mustahil ditolak
	// 422 Invalid URL persis zod legacy, nol sampai store.
	settingsCalls := f.store.calls["settings"]
	for _, badURL := range []string{
		"http://", "http://?x", "http://:80",
		"http://host:99999", "https://host:65536",
	} {
		rec = f.session("PUT", "/api/billing/runsnet/settings",
			`{"url":"`+badURL+`","username":"akun",`+
				`"target":"TARGET1"}`, "admin-1", true)
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), "Invalid URL") {
			t.Fatalf("422 URL %q = %d %s", badURL, rec.Code,
				rec.Body)
		}
	}
	if f.store.calls["settings"] != settingsCalls {
		t.Fatalf("URL tidak sah sampai store: %d -> %d",
			settingsCalls, f.store.calls["settings"])
	}
	// Port sah maksimum tetap diterima.
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{"url":"https://runsnet.example.test:65535",`+
			`"username":"akun","target":"TARGET1"}`,
		"admin-1", true)
	if rec.Code != 200 {
		t.Fatalf("port 65535 = %d %s", rec.Code, rec.Body)
	}
	// Error store generik, canary tidak bocor.
	f.store.settingsErr = errors.New("CANARY25-SECRET db")
	rec = f.session("PUT", "/api/billing/runsnet/settings",
		`{"url":"https://runsnet.example.test","username":"akun","password":"CANARY25-SECRET","target":"TARGET1"}`,
		"admin-1", true)
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "CANARY25") ||
		strings.Contains(f.logBuf.String(), "CANARY25") {
		t.Fatalf("500 settings = %d %s log=%s", rec.Code, rec.Body,
			f.logBuf)
	}
	f.store.settingsErr = nil
	// Settings/test sukses + 502 allowlist/generik.
	rec = f.session("POST", "/api/billing/runsnet/settings/test",
		"", "admin-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"invoices":42`) {
		t.Fatalf("runsnet test = %d %s", rec.Code, rec.Body)
	}
	f.store.testErr = errors.New(
		"RunsNet menolak (HTTP 403); periksa akun & ID target.")
	rec = f.session("POST", "/api/billing/runsnet/settings/test",
		"", "admin-1", false)
	if rec.Code != 502 ||
		!strings.Contains(rec.Body.String(), "RUNSNET_FAILED") ||
		!strings.Contains(rec.Body.String(), "HTTP 403") {
		t.Fatalf("502 allowlist = %d %s", rec.Code, rec.Body)
	}
	f.store.testErr = errors.New("CANARY25-SECRET upstream")
	rec = f.session("POST", "/api/billing/runsnet/settings/test",
		"", "admin-1", false)
	if rec.Code != 502 || strings.Contains(rec.Body.String(), "CANARY25") {
		t.Fatalf("502 generik = %d %s", rec.Code, rec.Body)
	}
	f.store.testErr = nil
	if len(f.recorder.entries) != 0 {
		t.Fatalf("settings/test audit harus nol: %+v",
			f.recorder.entries)
	}
}

func TestBatch25RunsnetSyncStream(t *testing.T) {
	f := newB25Fixture(t, batch8GuardStore(), nil)
	detail := "2 pelanggan"
	f.store.syncSteps = []store.SyncStepEvent25{
		{Step: "login", Status: "running"},
		{Step: "login", Status: "done", Detail: &detail},
		{Step: "save", Status: "done"},
	}
	rec := f.session("POST", "/api/billing/runsnet/sync", "",
		"user-1", false)
	body := rec.Body.String()
	if rec.Code != 200 ||
		rec.Header().Get("Content-Type") !=
			"application/x-ndjson; charset=utf-8" ||
		rec.Header().Get("X-Accel-Buffering") != "no" ||
		!strings.Contains(body,
			`{"type":"step","step":"login","status":"running"}`) ||
		!strings.Contains(body,
			`{"type":"step","step":"save","status":"done"}`) ||
		!strings.Contains(body, `"type":"done"`) ||
		!strings.Contains(body, "IP/MAC terbaca 1 dari 2 pelanggan") {
		t.Fatalf("stream = %d %q body=%s", rec.Code,
			rec.Header().Get("Content-Type"), body)
	}
	// Sudah berjalan: satu baris error, nol step.
	f.store.syncSteps = nil
	f.store.syncErr = store.ErrRunsnetSyncRunning25
	rec = f.session("POST", "/api/billing/runsnet/sync", "",
		"user-1", false)
	if rec.Code != 200 ||
		strings.Count(strings.TrimSpace(rec.Body.String()), "\n") != 0 ||
		!strings.Contains(rec.Body.String(), `"type":"error"`) ||
		!strings.Contains(rec.Body.String(), "sedang berjalan") {
		t.Fatalf("stream running = %d %s", rec.Code, rec.Body)
	}
	// Error mentah digenerikkan.
	f.store.syncErr = errors.New("CANARY25-SECRET db")
	rec = f.session("POST", "/api/billing/runsnet/sync", "",
		"user-1", false)
	if strings.Contains(rec.Body.String(), "CANARY25") ||
		!strings.Contains(rec.Body.String(), "Sinkron RunsNet gagal.") {
		t.Fatalf("stream generik = %s", rec.Body)
	}
	if len(f.recorder.entries) != 0 {
		t.Fatalf("runsnet sync audit harus nol")
	}
}

func TestBatch25BillingSyncTest(t *testing.T) {
	// Demo simulasi + audit 2xx, trigger tidak dipanggil.
	f := newB25Fixture(t, batch8GuardStore(),
		map[string]string{"DASHBOARD_DATA": "demo"})
	rec := f.session("POST", "/api/billing/sync", "", "admin-1", false)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "simulasi") ||
		f.trigger.calls != 0 || len(f.recorder.entries) != 1 ||
		f.recorder.entries[0].Action != "billing-sync" {
		t.Fatalf("demo sync = %d %s trigger=%d audit=%+v",
			rec.Code, rec.Body, f.trigger.calls, f.recorder.entries)
	}
	// Live sukses/409/502, audit hanya 2xx.
	f = newB25Fixture(t, batch8GuardStore(), nil)
	rec = f.session("POST", "/api/billing/sync", "", "admin-1", false)
	if rec.Code != 200 || f.trigger.calls != 1 ||
		len(f.recorder.entries) != 1 {
		t.Fatalf("live sync = %d %s", rec.Code, rec.Body)
	}
	f.trigger.err = billing.ErrRunInProgress
	rec = f.session("POST", "/api/billing/sync", "", "admin-1", false)
	if rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "SYNC_IN_PROGRESS") ||
		len(f.recorder.entries) != 1 {
		t.Fatalf("409 sync = %d %s audit=%d", rec.Code, rec.Body,
			len(f.recorder.entries))
	}
	f.trigger.err = errors.New("CANARY25-SECRET sync")
	rec = f.session("POST", "/api/billing/sync", "", "admin-1", false)
	if rec.Code != 502 ||
		!strings.Contains(rec.Body.String(), "SYNC_FAILED") ||
		strings.Contains(rec.Body.String(), "CANARY25") {
		t.Fatalf("502 sync = %d %s", rec.Code, rec.Body)
	}
	// Billing/test: body kosong jatuh env, presedensi port.
	f = newB25Fixture(t, batch8GuardStore(), map[string]string{
		"DASHBOARD_DATA":   "live",
		"BILLING_URL":      "https://billing.example.test:8443/path",
		"BILLING_USERNAME": "env-user",
		"BILLING_PASSWORD": "CANARY25-ENV",
	})
	rec = f.session("POST", "/api/billing/test", "", "admin-1", false)
	if rec.Code != 200 || f.prober.req.Host != "billing.example.test" ||
		f.prober.req.Port != 8443 || f.prober.req.Username != "env-user" ||
		f.prober.req.UseTLS == nil || !*f.prober.req.UseTLS ||
		strings.Contains(rec.Body.String(), "CANARY25") {
		t.Fatalf("billing test env = %d %s req=%+v", rec.Code,
			rec.Body, f.prober.req)
	}
	// Username/password kosong-string tidak jatuh env.
	rec = f.session("POST", "/api/billing/test",
		`{"host":"billing.example.test:9443","port":8080,"username":"","password":"","mode":"simulator"}`,
		"admin-1", true)
	if rec.Code != 200 || f.prober.req.Port != 8080 ||
		f.prober.req.Username != "" || f.prober.req.Password != "" {
		t.Fatalf("billing test presedensi = %d %s req=%+v",
			rec.Code, rec.Body, f.prober.req)
	}
	// Validasi tanpa details, host kosong tanpa env 422.
	rec = f.session("POST", "/api/billing/test",
		`{"port":0,"asing":1}`, "admin-1", true)
	if rec.Code != 422 || strings.Contains(rec.Body.String(), "details") {
		t.Fatalf("billing test 422 = %d %s", rec.Code, rec.Body)
	}
	f2 := newB25Fixture(t, batch8GuardStore(), nil)
	rec = f2.session("POST", "/api/billing/test", "{}", "admin-1", true)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(),
			"Isi host billing atau set BILLING_URL.") {
		t.Fatalf("billing test host kosong = %d %s", rec.Code, rec.Body)
	}
	if len(f.recorder.entries) != 0 {
		t.Fatalf("billing test audit harus nol")
	}
}
