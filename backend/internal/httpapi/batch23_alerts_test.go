package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/store"
)

// Batch 23 handler Jalur A alerts+tickets 9: matriks
// guard campur, validasi manual/shaping/error paritas,
// audit hanya handle/ticket (transaksi store) + resend
// fail-open, WA mock tercatat nol kirim asli, diagnosa
// hanya POST alerts/{id}/ticket, cap/PII/demo.

const (
	b23AlertID    = "550e8400-e29b-41d4-a716-446655440201"
	b23RouterID   = "550e8400-e29b-41d4-a716-446655440202"
	b23CustomerID = "550e8400-e29b-41d4-a716-446655440203"
)

var b23Now = time.Date(2026, 12, 20, 7, 33, 33, 0, time.UTC)

func b23Str(s string) *string { return &s }

func b23Row() *store.AlertRow23 {
	lat, lng := -3.5, 102.25
	dispatch := false
	created := b23Now.Add(-2 * time.Hour)
	return &store.AlertRow23{
		ID: b23AlertID, RouterID: b23Str(b23RouterID),
		CustomerID: b23Str(b23CustomerID), Type: "offline",
		Severity: "critical", Status: "active",
		Title:        b23Str("Judul Sintetis"),
		Message:      b23Str("Pesan sintetis"),
		StartedAt:    b23Now.Add(-time.Hour),
		DetectedAt:   b23Now.Add(-time.Hour),
		TimeSource:   "poll",
		LocationName: b23Str("Lokasi Sintetis"),
		Latitude:     &lat, Longitude: &lng,
		DetailRaw: []byte(`{"opticalPowerDbm":-28.5,` +
			`"offlineCause":"fiber","upRatio":0.9,` +
			`"interface":"ether1","cpuLoad":"bukan"}`),
		TicketStatus: "open", TicketPriority: "medium",
		DispatchTechnician: &dispatch,
		CreatedAt:          created, UpdatedAt: &created,
	}
}

type fakeBatch23Store struct {
	mu          sync.Mutex
	row         *store.AlertRow23
	listQuery   store.AlertListQuery23
	created     *store.CreateAlert23
	handled     int
	ticketUp    *store.UpdateTicket23
	operator    string
	count       int64
	recipients  []store.WARecipient23
	waLogs      []string
	waUpdates   []string
	failedLogs  []store.WAFailedLog23
	retryUpdate []string
	err         error
	listErr     error
	waErr       error
}

func newFakeBatch23() *fakeBatch23Store {
	return &fakeBatch23Store{
		row: b23Row(), operator: "Operator Sintetis",
		count: 1,
		recipients: []store.WARecipient23{
			{ID: "550e8400-e29b-41d4-a716-446655440211",
				Name: "Piket Sintetis", Target: "6281111111111"},
			{ID: "550e8400-e29b-41d4-a716-446655440212",
				Name: "Grup Sintetis", Target: "628000000000"},
		},
		failedLogs: []store.WAFailedLog23{
			{ID: "550e8400-e29b-41d4-a716-446655440221",
				Target: "6281111111111", Msg: "pesan gagal sintetis"},
			{ID: "550e8400-e29b-41d4-a716-446655440222",
				Target: "6282222222222", Msg: "pesan gagal dua"},
		},
	}
}

func (f *fakeBatch23Store) ListAlerts23(_ context.Context,
	q store.AlertListQuery23) (store.AlertListResult23, error) {
	f.listQuery = q
	if f.listErr != nil {
		return store.AlertListResult23{}, f.listErr
	}
	if f.err != nil {
		return store.AlertListResult23{}, f.err
	}
	return store.AlertListResult23{
		Rows: []store.AlertRow23{*f.row}, Total: 1}, nil
}
func (f *fakeBatch23Store) CountAlerts23(context.Context) (int64, error) {
	if f.listErr != nil {
		return 0, f.listErr
	}
	return f.count, f.err
}
func (f *fakeBatch23Store) GetAlert23(_ context.Context,
	id string) (*store.AlertRow23, error) {
	if f.err != nil {
		return nil, f.err
	}
	if id != b23AlertID {
		return nil, nil
	}
	cp := *f.row
	return &cp, nil
}
func (f *fakeBatch23Store) CreateAlert23(_ context.Context,
	in store.CreateAlert23) (*store.AlertRow23, error) {
	f.created = &in
	if f.err != nil {
		return nil, f.err
	}
	row := b23Row()
	row.Type, row.Severity = in.Type, in.Severity
	row.Title, row.Message = &in.Title, &in.Message
	row.RouterID, row.CustomerID = in.RouterID, in.CustomerID
	row.LocationName = in.LocationName
	row.LocationAddress = in.LocationAddress
	row.LocationOdp = in.LocationOdp
	row.Latitude, row.Longitude = in.Latitude, in.Longitude
	return row, nil
}
func (f *fakeBatch23Store) HandleAlert23(_ context.Context,
	id, operator, _ string, now time.Time,
) (*store.AlertRow23, store.HandleOutcome23, error) {
	if f.err != nil {
		return nil, store.HandleNotFound23, f.err
	}
	if id != b23AlertID {
		return nil, store.HandleNotFound23, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.handled > 0 {
		return nil, store.HandleNotActive23, nil
	}
	f.handled++
	cp := *f.row
	cp.Status = "handled"
	cp.EndedAt = &now
	cp.HandledBy = &operator
	cp.HandledAt = &now
	return &cp, store.HandleOK23, nil
}
func (f *fakeBatch23Store) UpdateTicket23(_ context.Context,
	id string, up store.UpdateTicket23, operator, _ string,
	now time.Time) (*store.AlertRow23, bool, error) {
	f.ticketUp = &up
	if f.err != nil {
		return nil, false, f.err
	}
	if id != b23AlertID {
		return nil, false, nil
	}
	cp := *f.row
	cp.TicketStatus, cp.TicketPriority = up.Status, up.Priority
	cp.TicketNotes = &up.Notes
	cp.ActionTaken = up.ActionTaken
	cp.DispatchTechnician = &up.DispatchTechnician
	cp.TechnicianName = up.TechnicianName
	cp.UpdatedAt = &now
	if up.Status == "resolved" && cp.EndedAt == nil &&
		cp.Status == "active" {
		cp.Status = "handled"
		cp.EndedAt = &now
		cp.HandledBy = &operator
	}
	return &cp, true, nil
}
func (f *fakeBatch23Store) OperatorName23(context.Context,
	string, bool) (string, error) {
	return f.operator, f.err
}
func (f *fakeBatch23Store) RouterName23(context.Context,
	string) (*string, error) {
	if f.waErr != nil {
		return nil, f.waErr
	}
	return b23Str("Router Sintetis"), nil
}
func (f *fakeBatch23Store) ListActiveRecipients23(
	context.Context) ([]store.WARecipient23, error) {
	if f.waErr != nil {
		return nil, f.waErr
	}
	return f.recipients, nil
}
func (f *fakeBatch23Store) InsertWALog23(_ context.Context,
	_ *string, target, _, message string, _ *string,
) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waLogs = append(f.waLogs, target+"|"+message)
	return "550e8400-e29b-41d4-a716-446655440231", f.waErr
}
func (f *fakeBatch23Store) UpdateWALog23(_ context.Context,
	_ string, ok bool, errMsg string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waUpdates = append(f.waUpdates,
		map[bool]string{true: "sent", false: "failed:" + errMsg}[ok])
	return nil
}
func (f *fakeBatch23Store) ListFailedWALogs23(context.Context,
	time.Time, int) ([]store.WAFailedLog23, error) {
	return f.failedLogs, f.err
}
func (f *fakeBatch23Store) UpdateRetryWALog23(_ context.Context,
	id string, ok bool, errMsg string, _ time.Time) error {
	f.retryUpdate = append(f.retryUpdate, id+"|"+
		map[bool]string{true: "sent", false: "failed:" + errMsg}[ok])
	return f.waErr
}

type fakeDiag23 struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeDiag23) StartManual(context.Context, string, string,
	string, *time.Time) (diagnostics.Run, bool, error) {
	return diagnostics.Run{}, false, nil
}
func (f *fakeDiag23) StartAutoForAlert(_ context.Context,
	alertID, reason string) (diagnostics.Run, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, alertID+"|"+reason)
	return diagnostics.Run{}, false, errors.New("diag sintetis gagal")
}
func (f *fakeDiag23) List(context.Context, string, int) (
	[]diagnostics.Run, error) {
	return nil, nil
}
func (f *fakeDiag23) Get(context.Context, string) (
	*diagnostics.Run, []diagnostics.Finding, error) {
	return nil, nil, errors.New("absen")
}
func (f *fakeDiag23) Policy(context.Context) (diagnostics.Policy, error) {
	return diagnostics.Policy{}, nil
}
func (f *fakeDiag23) UpdatePolicy(context.Context,
	diagnostics.Policy, string) (diagnostics.Policy, error) {
	return diagnostics.Policy{}, nil
}
func (f *fakeDiag23) Attach(context.Context, string, string,
	string) (string, error) {
	return "", nil
}
func (f *fakeDiag23) FirewallRules(context.Context, string) (
	[]diagnostics.FirewallRule, error) {
	return nil, nil
}

type b23Fixture struct {
	handler  http.Handler
	store    *fakeBatch23Store
	recorder *fakeRecorder
	diag     *fakeDiag23
	logBuf   *bytes.Buffer
	waCalls  *[]string
}

func newB23Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string) *b23Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch23()
	diag := &fakeDiag23{}
	buf := &bytes.Buffer{}
	waCalls := &[]string{}
	if env == nil {
		env = map[string]string{"DASHBOARD_DATA": "live"}
	}
	h := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch23: fake, Diagnostics: diag,
		Now:            func() time.Time { return b23Now },
		NetworkReadEnv: func(k string) string { return env[k] },
		Batch23WASender: func(_ context.Context, apiKey,
			target, message string) WASendResult23 {
			*waCalls = append(*waCalls,
				apiKey+"|"+target+"|"+message)
			if target == "6282222222222" {
				return WASendResult23{Error: "Gateway membalas HTTP 500."}
			}
			return WASendResult23{OK: true}
		},
	})
	return &b23Fixture{h, fake, recorder, diag, buf, waCalls}
}

func (f *b23Fixture) do(method, target, auth, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *b23Fixture) session(method, target, uid,
	body string) *httptest.ResponseRecorder {
	return f.do(method, target, sessionJWT(uid), body)
}

var b23Endpoints = []struct {
	method, target, body string
	perm                 bool // alert:handle/threshold:manage
	wantAdmin            int
}{
	{"POST", "/api/alerts",
		`{"type":"cpu","severity":"info","title":"T","message":"M"}`, true, 201},
	{"GET", "/api/alerts", "", false, 200},
	{"POST", "/api/alerts/" + b23AlertID + "/handle", "", true, 200},
	{"POST", "/api/alerts/" + b23AlertID + "/notify", "", false, 200},
	{"GET", "/api/alerts/" + b23AlertID + "/ticket", "", false, 200},
	{"POST", "/api/alerts/" + b23AlertID + "/ticket",
		`{"status":"open","priority":"low","notes":"catatan cukup"}`, false, 200},
	{"POST", "/api/alerts/whatsapp/resend", "", true, 200},
	{"GET", "/api/tickets?alertId=" + b23AlertID, "", false, 200},
	{"POST", "/api/tickets",
		`{"alertId":"` + b23AlertID + `","status":"open","priority":"low","notes":"catatan cukup"}`,
		false, 200},
}

func TestBatch23GuardMatrix9(t *testing.T) {
	f := newB23Fixture(t, batch8GuardStore(), nil)
	for _, ep := range b23Endpoints {
		if rec := f.do(ep.method, ep.target, "", ep.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		// Admin lolos 9/9; user hanya sesi-saja 6 (Q1),
		// perm 3 = 403 FORBIDDEN.
		if rec := f.session(ep.method, ep.target, "admin-1",
			ep.body); rec.Code != ep.wantAdmin {
			t.Errorf("admin %s %s = %d %s, want %d",
				ep.method, ep.target, rec.Code, rec.Body, ep.wantAdmin)
		}
		rec := f.session(ep.method, ep.target, "user-1", ep.body)
		if ep.perm {
			if code, _ := errorCode(t, rec); rec.Code != 403 ||
				code != "FORBIDDEN" {
				t.Errorf("user perm %s %s = %d %s, want 403 FORBIDDEN",
					ep.method, ep.target, rec.Code, code)
			}
		} else if rec.Code != ep.wantAdmin {
			t.Errorf("user sesi %s %s = %d %s, want %d (Q1)",
				ep.method, ep.target, rec.Code, rec.Body, ep.wantAdmin)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("cache-control %s %s", ep.method, ep.target)
		}
	}
	// Guard sebelum validasi + Origin mutasi cookie.
	if rec := f.do("POST", "/api/alerts", "", "{rusak"); rec.Code != 401 {
		t.Errorf("anon body rusak = %d, want 401", rec.Code)
	}
	req := httptest.NewRequest("POST",
		"/api/alerts/"+b23AlertID+"/notify", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if code, _ := errorCode(t, rec); rec.Code != 403 ||
		code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s", rec.Code, code)
	}
	// Api-key read: GET 3 lolos, POST 6 = 403 READ_ONLY
	// (sebelum permission).
	keyStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f = newB23Fixture(t, keyStore, nil)
	for _, ep := range b23Endpoints {
		rec := f.do(ep.method, ep.target, token, ep.body)
		if ep.method == "GET" {
			if rec.Code != 200 {
				t.Errorf("key read %s %s = %d", ep.method, ep.target, rec.Code)
			}
		} else if code, _ := errorCode(t, rec); rec.Code != 403 ||
			code != "READ_ONLY_API_KEY" {
			t.Errorf("key read %s %s = %d %s, want READ_ONLY",
				ep.method, ep.target, rec.Code, code)
		}
	}
	// Api-key write pemilik user: sesi-saja lolos, perm 403.
	keyStore, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newB23Fixture(t, keyStore, nil)
	for _, ep := range b23Endpoints {
		rec := f.do(ep.method, ep.target, token, ep.body)
		if ep.perm && rec.Code != 403 {
			t.Errorf("key rw user perm %s = %d, want 403", ep.target, rec.Code)
		}
		if !ep.perm && rec.Code != ep.wantAdmin {
			t.Errorf("key rw user sesi %s = %d, want %d",
				ep.target, rec.Code, ep.wantAdmin)
		}
	}
	// Api-key write pemilik admin: 9/9.
	keyStore, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	f = newB23Fixture(t, keyStore, nil)
	for _, ep := range b23Endpoints {
		if rec := f.do(ep.method, ep.target, token,
			ep.body); rec.Code != ep.wantAdmin {
			t.Errorf("key rw admin %s %s = %d, want %d",
				ep.method, ep.target, rec.Code, ep.wantAdmin)
		}
	}
	if rec := f.do("GET", "/api/alerts", "noc_asing", ""); rec.Code != 401 {
		t.Errorf("key asing = %d, want 401", rec.Code)
	}
	// Literal whatsapp/resend tidak tertangkap {id};
	// method lain 405.
	f = newB23Fixture(t, batch8GuardStore(), nil)
	if rec := f.session("GET", "/api/alerts/whatsapp/resend",
		"admin-1", ""); rec.Code != 405 {
		t.Errorf("GET resend = %d, want 405", rec.Code)
	}
	if rec := f.session("DELETE", "/api/tickets", "admin-1",
		""); rec.Code != 405 {
		t.Errorf("DELETE tickets = %d, want 405", rec.Code)
	}
	if rec := f.session("GET", "/api/realtime/ticket",
		"admin-1", ""); rec.Code == 200 {
		t.Errorf("realtime ticket tertangkap Batch 23")
	}
}

func TestBatch23ListValidationShapingDemo(t *testing.T) {
	f := newB23Fixture(t, batch8GuardStore(), nil)
	rec := f.session("GET",
		"/api/alerts?status=active&type=offline&exclude=cpu"+
			"&severity=critical&from=0x10&to=1e2&limit=5.0"+
			"&offset=+5&limit=99", "user-1", "")
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	q := f.store.listQuery
	// Duplikat pertama menang (URLSearchParams.get),
	// Number() longgar 0x10/1e2/5.0/+5 lolos (Q5).
	if q.Status != "active" || q.Type != "offline" ||
		q.Exclude != "cpu" || q.Severity != "critical" ||
		q.FromSec == nil || *q.FromSec != 16 ||
		q.ToSec == nil || *q.ToSec != 100 ||
		q.Limit != 5 || q.Offset != 5 {
		t.Errorf("query = %+v", q)
	}
	var body struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	item := body.Data[0]
	if item["opticalPowerDbm"] != -28.5 ||
		item["offlineCause"] != "fiber" ||
		item["queueUpRatio"] != 0.9 ||
		item["interfaceName"] != "ether1" ||
		item["cpuLoad"] != nil ||
		item["startedAt"] != float64(b23Now.Add(-time.Hour).Unix()) {
		t.Errorf("item = %v", item)
	}
	loc := item["location"].(map[string]any)
	if loc["name"] != "Lokasi Sintetis" || loc["latitude"] != -3.5 {
		t.Errorf("location = %v", loc)
	}
	ticket := item["ticket"].(map[string]any)
	if ticket["status"] != "open" ||
		ticket["dispatchTechnician"] != false {
		t.Errorf("ticket = %v", ticket)
	}
	if body.Meta["total"] != float64(1) ||
		body.Meta["status"] != "active" {
		t.Errorf("meta = %v", body.Meta)
	}
	// Default + kosong = all/50/0.
	f.session("GET", "/api/alerts?status=&type=&limit=",
		"user-1", "")
	if f.store.listQuery.Status != "all" ||
		f.store.listQuery.Limit != 50 {
		t.Errorf("default = %+v", f.store.listQuery)
	}
	// Invalid per parameter, urutan status/type/exclude/
	// severity/from/to/limit/offset, bentuk bersarang.
	for _, target := range []string{
		"/api/alerts?status=x", "/api/alerts?type=x",
		"/api/alerts?exclude=x", "/api/alerts?severity=x",
		"/api/alerts?from=-1", "/api/alerts?to=1.5",
		"/api/alerts?limit=0", "/api/alerts?limit=201",
		"/api/alerts?offset=-2", "/api/alerts?limit=abc",
	} {
		rec := f.session("GET", target, "user-1", "")
		if code, _ := errorCode(t, rec); rec.Code != 400 ||
			code != "INVALID_QUERY" {
			t.Errorf("%s = %d %s, want 400 INVALID_QUERY",
				target, rec.Code, code)
		}
	}
	// Demo tabel kosong + demo error DB = kosong (mock
	// legacy array kosong); live error = 500 generik.
	f = newB23Fixture(t, batch8GuardStore(),
		map[string]string{"DASHBOARD_DATA": "demo"})
	f.store.count = 0
	rec = f.session("GET", "/api/alerts", "user-1", "")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("demo kosong = %d %s", rec.Code, rec.Body)
	}
	f.store.listErr = errors.New("db canary-rahasia")
	rec = f.session("GET", "/api/alerts", "user-1", "")
	if rec.Code != 200 {
		t.Errorf("demo error = %d, want 200 mock", rec.Code)
	}
	f = newB23Fixture(t, batch8GuardStore(), nil)
	f.store.err = errors.New("db canary-rahasia")
	rec = f.session("GET", "/api/alerts", "user-1", "")
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(f.logBuf.String(), "canary") {
		t.Errorf("live error = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
}

func TestBatch23CreateHandleNotifyWA(t *testing.T) {
	// Tanpa WHATSAPP_API_KEY: simulasi, log sent, nol
	// panggilan gateway mock.
	f := newB23Fixture(t, batch8GuardStore(), nil)
	rec := f.session("POST", "/api/alerts", "admin-1",
		`{"type":"cpu","severity":"critical","title":"  Judul  ",`+
			`"message":" Pesan ","routerId":"`+b23RouterID+`",`+
			`"locationName":"","latitude":999,"status":"handled"}`)
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(),
		`"notification":{"sent":2,"failed":0}`) ||
		!strings.Contains(rec.Body.String(), `"title":"Judul"`) {
		t.Errorf("create body = %s", rec.Body)
	}
	if len(*f.waCalls) != 0 || len(f.store.waLogs) != 2 {
		t.Errorf("simulasi: gateway=%v logs=%v", *f.waCalls, f.store.waLogs)
	}
	// Templat beku: severity label, subject kosong tidak
	// jatuh ke title, router nama, waktu WIB.
	joined := strings.Join(f.store.waLogs, "\n")
	for _, want := range []string{
		"🚨 *NOC ALERT [🚨 KRITIS]*", "Jenis: cpu",
		"Perangkat: \n", "Router: Router Sintetis",
		"Waktu: 20/12/2026, 13.33.33 WIB", "Kondisi: Pesan",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("templat kurang %q di %q", want, joined)
		}
	}
	// Info = nol kirim.
	f.store.waLogs = nil
	rec = f.session("POST", "/api/alerts", "admin-1",
		`{"type":"cpu","severity":"info","title":"T","message":"M"}`)
	if rec.Code != 201 || len(f.store.waLogs) != 0 ||
		!strings.Contains(rec.Body.String(),
			`"notification":{"sent":0,"failed":0}`) {
		t.Errorf("info = %d %s logs=%v", rec.Code, rec.Body, f.store.waLogs)
	}
	// Validasi manual urutan + bentuk rata.
	rec = f.session("POST", "/api/alerts", "admin-1",
		`{"type":"x","severity":"y","title":" ","message":5,`+
			`"routerId":"bukan","customerId":"juga-bukan"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		`"details":["type tidak valid.","severity tidak valid.",`+
			`"title wajib diisi.","message wajib diisi.",`+
			`"routerId bukan UUID.","customerId bukan UUID."]`) {
		t.Errorf("validasi create = %d %s", rec.Code, rec.Body)
	}
	// Body non-objek = {}; string kosong routerId = null.
	rec = f.session("POST", "/api/alerts", "admin-1", `[1,2]`)
	if rec.Code != 400 {
		t.Errorf("array body = %d, want 400", rec.Code)
	}
	rec = f.session("POST", "/api/alerts", "admin-1",
		`{"type":"cpu","severity":"info","title":"T","message":"M","routerId":""}`)
	if rec.Code != 201 || f.store.created.RouterID != nil {
		t.Errorf("routerId kosong = %d %+v", rec.Code, f.store.created)
	}
	// Broadcast gagal query penerima: alert tetap 201
	// notification {0,0} (ditelan legacy).
	f.store.waErr = errors.New("wa canary")
	rec = f.session("POST", "/api/alerts", "admin-1",
		`{"type":"cpu","severity":"warning","title":"T","message":"M"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(),
		`"notification":{"sent":0,"failed":0}`) {
		t.Errorf("broadcast gagal create = %d %s", rec.Code, rec.Body)
	}
	// Notify: error yang sama merambat 500 (beda create).
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/notify",
		"user-1", "")
	if rec.Code != 500 {
		t.Errorf("notify waErr = %d, want 500", rec.Code)
	}
	f.store.waErr = nil
	// Notify apa pun severity/status, tiap panggilan
	// broadcast ulang (Q3), nol audit.
	before := len(f.recorder.entries)
	for i := 0; i < 2; i++ {
		rec = f.session("POST",
			"/api/alerts/"+b23AlertID+"/notify", "user-1", "")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(),
			`"sent":2`) {
			t.Fatalf("notify %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if len(f.recorder.entries) != before {
		t.Errorf("notify beraudit, want nol")
	}
	if rec := f.session("POST", "/api/alerts/bukan-uuid/notify",
		"user-1", ""); rec.Code != 404 {
		t.Errorf("notify id jelek = %d, want 404", rec.Code)
	}
	// Dengan api key: gateway mock dipanggil kecuali
	// target uji (simulasi), log tetap tercatat.
	f = newB23Fixture(t, batch8GuardStore(), map[string]string{
		"DASHBOARD_DATA": "live", "WHATSAPP_API_KEY": "kunci-sintetis"})
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/notify",
		"user-1", "")
	if rec.Code != 200 || len(*f.waCalls) != 1 ||
		!strings.HasPrefix((*f.waCalls)[0],
			"kunci-sintetis|6281111111111|") ||
		len(f.store.waLogs) != 2 {
		t.Errorf("notify gateway = %d calls=%v logs=%v",
			rec.Code, *f.waCalls, f.store.waLogs)
	}
	if strings.Contains(f.logBuf.String(), "kunci-sintetis") ||
		strings.Contains(f.logBuf.String(), "6281111111111") {
		t.Errorf("log bocor kunci/nomor: %s", f.logBuf)
	}
	// Handle: sukses, ulang 409, absen 404, nol audit
	// middleware (audit transaksi di store).
	f = newB23Fixture(t, batch8GuardStore(), nil)
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/handle",
		"admin-1", "")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"status":"handled"`) ||
		!strings.Contains(rec.Body.String(),
			`"handledBy":"Operator Sintetis"`) {
		t.Errorf("handle = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/handle",
		"admin-1", "")
	if rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), `"error":"not_active"`) {
		t.Errorf("handle ulang = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("POST",
		"/api/alerts/550e8400-e29b-41d4-a716-446655440299/handle",
		"admin-1", "")
	if rec.Code != 404 {
		t.Errorf("handle absen = %d, want 404", rec.Code)
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit middleware handle = %v, want nol (transaksi store)",
			f.recorder.entries)
	}
}

func TestBatch23TicketTwoSurfacesDiag(t *testing.T) {
	f := newB23Fixture(t, batch8GuardStore(), nil)
	// GET dua permukaan + pesan 404 beda + missing alertId.
	for _, target := range []string{
		"/api/alerts/" + b23AlertID + "/ticket",
		"/api/tickets?alertId=" + b23AlertID,
	} {
		rec := f.session("GET", target, "user-1", "")
		if rec.Code != 200 ||
			!strings.Contains(rec.Body.String(),
				`"operator":"Operator"`) ||
			!strings.Contains(rec.Body.String(),
				`"dispatchTechnician":false`) ||
			strings.Contains(rec.Body.String(), "actionTaken") {
			t.Errorf("GET %s = %d %s", target, rec.Code, rec.Body)
		}
	}
	rec := f.session("GET", "/api/alerts/bukan/ticket", "user-1", "")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Alert tidak ditemukan.") {
		t.Errorf("404 path = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("GET", "/api/tickets?alertId=bukan", "user-1", "")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Tiket tidak ditemukan.") {
		t.Errorf("404 query = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("GET", "/api/tickets", "user-1", "")
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), `"error":"missing_alert_id"`) {
		t.Errorf("missing = %d %s", rec.Code, rec.Body)
	}
	// POST path resolved+dispatch: broadcast penugasan,
	// diagnosa fire-and-forget sekali.
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/ticket",
		"user-1",
		`{"status":"resolved","priority":"high",`+
			`"notes":"  sudah diperbaiki  ","actionTaken":" ganti kabel ",`+
			`"dispatchTechnician":true,"technicianName":"Teknisi Sintetis",`+
			`"operator":"Penipu","alertId":"bukan"}`)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"status":"resolved"`) ||
		!strings.Contains(rec.Body.String(),
			`"operator":"Operator Sintetis"`) ||
		!strings.Contains(rec.Body.String(),
			`"technicianName":"Teknisi Sintetis"`) {
		t.Fatalf("post ticket path = %d %s", rec.Code, rec.Body)
	}
	joined := strings.Join(f.store.waLogs, "\n")
	if !strings.Contains(joined, "📋 *PENUGASAN TEKNISI NOC*") ||
		!strings.Contains(joined, "Alert: offline (critical)") ||
		!strings.Contains(joined, "Catatan: sudah diperbaiki") {
		t.Errorf("broadcast dispatch = %q", joined)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.diag.mu.Lock()
		n := len(f.diag.calls)
		f.diag.mu.Unlock()
		if n == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.diag.mu.Lock()
	calls := append([]string{}, f.diag.calls...)
	f.diag.mu.Unlock()
	if len(calls) != 1 || calls[0] != b23AlertID+"|ticket" {
		t.Errorf("diag calls = %v, want sekali ticket", calls)
	}
	// POST /api/tickets: tanpa diagnosa, dispatch false
	// membersihkan teknisi.
	f.store.waLogs = nil
	rec = f.session("POST", "/api/tickets", "user-1",
		`{"alertId":"`+b23AlertID+`","status":"in_progress",`+
			`"priority":"low","notes":"catatan cukup",`+
			`"technicianName":"Diabaikan"}`)
	if rec.Code != 200 || len(f.store.waLogs) != 0 ||
		f.store.ticketUp.TechnicianName != nil ||
		f.store.ticketUp.DispatchTechnician {
		t.Errorf("post tickets = %d %s up=%+v", rec.Code, rec.Body,
			f.store.ticketUp)
	}
	time.Sleep(50 * time.Millisecond)
	f.diag.mu.Lock()
	n := len(f.diag.calls)
	f.diag.mu.Unlock()
	if n != 1 {
		t.Errorf("diag sesudah /api/tickets = %d, want tetap 1 (Q6)", n)
	}
	// Validasi: urutan validator lalu status/priority;
	// alertId body wajib sebelum validasi lain; spasi
	// lolos route gagal validator; body jelek+id jelek
	// 400, body bagus+id jelek 404.
	rec = f.session("POST", "/api/tickets", "user-1",
		`{"status":"x","priority":"y","notes":"abc"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		`"details":["ID alert wajib diisi."]`) {
		t.Errorf("alertId wajib = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("POST", "/api/tickets", "user-1",
		`{"alertId":"  ","status":"x","priority":"y","notes":"abc",`+
			`"dispatchTechnician":true}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		`"ID alert wajib ada.","Catatan wajib diisi, minimal 5 karakter.",`+
			`"Nama teknisi wajib diisi, minimal 2 karakter.",`+
			`"Status tiket tidak valid.","Prioritas tiket tidak valid."`) {
		t.Errorf("urutan validasi = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("POST", "/api/alerts/bukan-uuid/ticket",
		"user-1", `{"status":"open","priority":"low","notes":"catatan cukup"}`)
	if rec.Code != 404 {
		t.Errorf("body bagus id jelek = %d, want 404", rec.Code)
	}
	// technicianName non-string saat dispatch = 500 Q5.
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/ticket",
		"user-1",
		`{"status":"open","priority":"low","notes":"catatan cukup",`+
			`"dispatchTechnician":true,"technicianName":42}`)
	if rec.Code != 500 {
		t.Errorf("technicianName angka = %d, want 500", rec.Code)
	}
	// dispatchTechnician non-boolean true tidak dispatch.
	rec = f.session("POST", "/api/tickets", "user-1",
		`{"alertId":"`+b23AlertID+`","status":"open","priority":"low",`+
			`"notes":"catatan cukup","dispatchTechnician":"true"}`)
	if rec.Code != 200 || f.store.ticketUp.DispatchTechnician {
		t.Errorf("dispatch string = %d %+v", rec.Code, f.store.ticketUp)
	}
	// Demo kosong GET ticket = 404 mock.
	f = newB23Fixture(t, batch8GuardStore(),
		map[string]string{"DASHBOARD_DATA": "demo"})
	f.store.count = 0
	if rec := f.session("GET",
		"/api/alerts/"+b23AlertID+"/ticket", "user-1",
		""); rec.Code != 404 {
		t.Errorf("demo ticket = %d, want 404", rec.Code)
	}
}

func TestBatch23ResendAuditCapPII(t *testing.T) {
	// Tanpa api key: semua simulasi sukses, audit
	// whatsapp-logs-retried target tetap sekali.
	f := newB23Fixture(t, batch8GuardStore(), nil)
	rec := f.session("POST", "/api/alerts/whatsapp/resend",
		"admin-1", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"data":{"retried":2,"succeeded":2,"failed":0}`) {
		t.Fatalf("resend = %d %s", rec.Code, rec.Body)
	}
	if len(f.recorder.entries) != 1 ||
		f.recorder.entries[0].Action != "whatsapp-logs-retried" ||
		f.recorder.entries[0].Target != "/api/alerts/whatsapp/resend" {
		t.Errorf("audit resend = %+v", f.recorder.entries)
	}
	// Dengan api key: satu gagal gateway, baris sama
	// diperbarui, urutan tertua dulu.
	f = newB23Fixture(t, batch8GuardStore(), map[string]string{
		"DASHBOARD_DATA": "live", "WHATSAPP_API_KEY": "kunci-sintetis"})
	rec = f.session("POST", "/api/alerts/whatsapp/resend",
		"admin-1", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"data":{"retried":2,"succeeded":1,"failed":1}`) ||
		len(*f.waCalls) != 2 {
		t.Errorf("resend gateway = %d %s calls=%v",
			rec.Code, rec.Body, *f.waCalls)
	}
	if len(f.store.retryUpdate) != 2 ||
		!strings.HasSuffix(f.store.retryUpdate[1],
			"failed:Gateway membalas HTTP 500.") {
		t.Errorf("retry update = %v", f.store.retryUpdate)
	}
	// Simpan hasil gagal = 500, audit tidak tercatat
	// (non-2xx).
	f.store.waErr = errors.New("simpan canary")
	rec = f.session("POST", "/api/alerts/whatsapp/resend",
		"admin-1", "")
	if rec.Code != 500 || len(f.recorder.entries) != 1 {
		t.Errorf("resend simpan gagal = %d audit=%d",
			rec.Code, len(f.recorder.entries))
	}
	// Cap 16 KiB create+ticket tepat-cap lolos, cap+1
	// 413; content-type/JSON rusak persis readJson.
	f = newB23Fixture(t, batch8GuardStore(), nil)
	pad := strings.Repeat("a", batch23BodyCap)
	body := `{"type":"cpu","severity":"info","title":"T",` +
		`"message":"` + pad + `"}`
	rec = f.session("POST", "/api/alerts", "admin-1", body)
	if rec.Code != 413 {
		t.Errorf("cap+ create = %d, want 413", rec.Code)
	}
	exact := `{"type":"cpu","severity":"info","title":"T","message":"` +
		strings.Repeat("a", batch23BodyCap-57) + `"}`
	if len(exact) != batch23BodyCap {
		t.Fatalf("exact len %d", len(exact))
	}
	if rec := f.session("POST", "/api/alerts", "admin-1",
		exact); rec.Code != 201 {
		t.Errorf("tepat cap = %d %s", rec.Code, rec.Body)
	}
	req := httptest.NewRequest("POST", "/api/alerts",
		strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec2 := httptest.NewRecorder()
	f.handler.ServeHTTP(rec2, req)
	if code, _ := errorCode(t, rec2); rec2.Code != 415 ||
		code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("content-type = %d %s", rec2.Code, code)
	}
	if rec := f.session("POST", "/api/alerts", "admin-1",
		"{rusak"); rec.Code != 400 {
		t.Errorf("json rusak = %d, want 400", rec.Code)
	} else if code, _ := errorCode(t, rec); code != "INVALID_JSON" {
		t.Errorf("json rusak code = %s", code)
	}
	// Canary PII tidak bocor log/audit/error.
	canary := "canary-nama-pelanggan-23"
	rec = f.session("POST", "/api/alerts/"+b23AlertID+"/ticket",
		"user-1",
		`{"status":"open","priority":"low","notes":"`+canary+`"}`)
	if rec.Code != 200 {
		t.Fatalf("canary ticket = %d", rec.Code)
	}
	if strings.Contains(f.logBuf.String(), canary) ||
		strings.Contains(f.logBuf.String(), b23AlertID) {
		t.Errorf("log bocor canary/id: %s", f.logBuf)
	}
	for _, e := range f.recorder.entries {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), canary) {
			t.Errorf("audit bocor canary: %s", raw)
		}
	}
	// logPath redaksi id alerts, literal resend utuh.
	if got := logPath("/api/alerts/" + b23AlertID + "/ticket"); got !=
		"/api/alerts/{id}/ticket" {
		t.Errorf("logPath ticket = %q", got)
	}
	if got := logPath("/api/alerts/whatsapp/resend"); got !=
		"/api/alerts/whatsapp/resend" {
		t.Errorf("logPath resend = %q", got)
	}
	if got := logPath("/api/alerts/" + b23AlertID + "/asing/x"); got !=
		"/api/alerts/{id}" {
		t.Errorf("logPath asing = %q", got)
	}
}
