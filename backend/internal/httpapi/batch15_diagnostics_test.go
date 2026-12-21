package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/diagnostics"
)

// Batch 15 handler Jalur A diagnostics 6: matriks guard,
// validasi zod, shaping, error sanitasi Q5, daftar kosong Q4,
// audit nol Q3, stub 405 + literal policy vs wildcard.

const (
	b15RunID      = "550e8400-e29b-41d4-a716-446655440001"
	b15CustomerID = "550e8400-e29b-41d4-a716-446655440002"
	b15AlertID    = "550e8400-e29b-41d4-a716-446655440003"
)

var b15Now = time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC)

type fakeDiagnosticsService struct {
	runs      []diagnostics.Run
	findings  []diagnostics.Finding
	rules     []diagnostics.FirewallRule
	reused    bool
	err       error // semua method
	listErr   error
	getErr    error
	attachErr error

	listCustomer string
	listLimit    int
	startedBy    [2]string
	complaintAt  *time.Time
	attachedTo   [2]string
	policySaved  diagnostics.Policy
	policyBy     string
}

func b15Run() diagnostics.Run {
	cust := b15CustomerID
	by := "user-1"
	return diagnostics.Run{
		ID: b15RunID, CustomerID: &cust, CustomerName: "Sintetis",
		PPPoEUsername: "sintetis01", TriggerMode: "manual",
		TriggeredBy: &by, TriggeredByUserID: &by,
		TriggerReason: "manual", Status: "queued",
		CreatedAt: b15Now, Timeline: []byte(`[]`),
		VerdictSecondary: []byte(`[]`),
	}
}

func (f *fakeDiagnosticsService) StartManual(_ context.Context,
	customerID, userID, userName string, complaintAt *time.Time,
) (diagnostics.Run, bool, error) {
	f.startedBy = [2]string{userID, userName}
	f.complaintAt = complaintAt
	if f.err != nil {
		return diagnostics.Run{}, false, f.err
	}
	_ = customerID
	return b15Run(), f.reused, nil
}
func (f *fakeDiagnosticsService) StartAutoForAlert(context.Context, string, string) (diagnostics.Run, bool, error) {
	return diagnostics.Run{}, false, nil
}
func (f *fakeDiagnosticsService) List(_ context.Context, customerID string, limit int) ([]diagnostics.Run, error) {
	f.listCustomer, f.listLimit = customerID, limit
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.runs, nil
}
func (f *fakeDiagnosticsService) Get(context.Context, string) (*diagnostics.Run, []diagnostics.Finding, error) {
	if f.getErr != nil {
		return nil, nil, f.getErr
	}
	run := b15Run()
	return &run, f.findings, nil
}
func (f *fakeDiagnosticsService) Policy(context.Context) (diagnostics.Policy, error) {
	if f.err != nil {
		return diagnostics.Policy{}, f.err
	}
	return diagnostics.Policy{ID: 1, TriggerAlert: true, TriggerTicket: true,
		TriggerBilling: true, DedupeMinutes: 15, MassThreshold: 10,
		MassWindowMinutes: 5, UpdatedAt: b15Now}, nil
}
func (f *fakeDiagnosticsService) UpdatePolicy(_ context.Context,
	p diagnostics.Policy, updatedBy string) (diagnostics.Policy, error) {
	f.policySaved, f.policyBy = p, updatedBy
	if f.err != nil {
		return diagnostics.Policy{}, f.err
	}
	p.ID, p.UpdatedBy, p.UpdatedAt = 1, &updatedBy, b15Now
	return p, nil
}
func (f *fakeDiagnosticsService) Attach(_ context.Context,
	runID, alertID, _ string) (string, error) {
	f.attachedTo = [2]string{runID, alertID}
	if f.attachErr != nil {
		return "", f.attachErr
	}
	return "catatan lama\n\nDiagnosa sintetis", nil
}
func (f *fakeDiagnosticsService) FirewallRules(context.Context, string) ([]diagnostics.FirewallRule, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rules, nil
}

func newBatch15Fixture(t *testing.T, guardStore *fakeGuardStore) (http.Handler, *fakeDiagnosticsService, *fakeRecorder) {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeDiagnosticsService{runs: []diagnostics.Run{b15Run()}}
	h := NewHandler(Options{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:       guard,
		Diagnostics: fake,
		Now:         func() time.Time { return b15Now },
	})
	return h, fake, recorder
}

func batch15Do(h http.Handler, method, target, auth, body string) *httptest.ResponseRecorder {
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
	h.ServeHTTP(rec, req)
	return rec
}

const b15PolicyBody = `{"triggerAlert":true,"triggerTicket":false,"triggerBilling":true,"dedupeMinutes":15,"massThreshold":10,"massWindowMinutes":5}`

func TestBatch15GuardMatrix(t *testing.T) {
	h, _, recorder := newBatch15Fixture(t, batch8GuardStore())
	paths := []struct{ method, target, body string }{
		{"GET", "/api/anomalies/diagnostics", ""},
		{"POST", "/api/anomalies/diagnostics", `{"customerId":"` + b15CustomerID + `"}`},
		{"GET", "/api/anomalies/diagnostics/policy", ""},
		{"PUT", "/api/anomalies/diagnostics/policy", b15PolicyBody},
		{"GET", "/api/anomalies/diagnostics/" + b15RunID, ""},
		{"POST", "/api/anomalies/diagnostics/" + b15RunID + "/attach", `{"alertId":"` + b15AlertID + `"}`},
	}
	for _, p := range paths {
		if rec := batch15Do(h, p.method, p.target, "", p.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", p.method, p.target, rec.Code)
		}
		if rec := batch15Do(h, p.method, p.target, sessionJWT("banned"), p.body); rec.Code != 401 {
			t.Errorf("banned %s %s = %d, want 401", p.method, p.target, rec.Code)
		}
	}
	// Sesi-saja Q1: role user/kosong lolos baca+run, 403
	// permission PUT policy + attach (sebelum validasi).
	for _, uid := range []string{"user-1", "kosong"} {
		for _, p := range paths[:3] {
			if rec := batch15Do(h, p.method, p.target, sessionJWT(uid), p.body); rec.Code != 200 && rec.Code != 202 {
				t.Errorf("%s %s %s = %d %s", uid, p.method, p.target, rec.Code, rec.Body)
			}
		}
		if rec := batch15Do(h, "GET", paths[4].target, sessionJWT(uid), ""); rec.Code != 200 {
			t.Errorf("%s detail = %d", uid, rec.Code)
		}
		for _, p := range []struct{ method, target, body string }{paths[3], paths[5]} {
			rec := batch15Do(h, p.method, p.target, sessionJWT(uid), `{"rusak":true}`)
			if rec.Code != 403 {
				t.Errorf("%s %s %s body rusak = %d, want 403 permission dulu", uid, p.method, p.target, rec.Code)
			}
		}
	}
	for _, p := range paths {
		if rec := batch15Do(h, p.method, p.target, sessionJWT("admin-1"), p.body); rec.Code != 200 && rec.Code != 202 {
			t.Errorf("admin %s %s = %d %s", p.method, p.target, rec.Code, rec.Body)
		}
	}
	// Audit nol persis legacy Q3.
	if len(recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(recorder.entries))
	}
	// Origin asing sesi mutasi 403.
	req := httptest.NewRequest("POST", "/api/anomalies/diagnostics",
		strings.NewReader(`{"customerId":"`+b15CustomerID+`"}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("origin asing = %d, want 403", rec.Code)
	}
	// Api-key read: GET lolos, POST/PUT 403 READ_ONLY.
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	h2, _, _ := newBatch15Fixture(t, fake)
	for _, p := range paths {
		rec := batch15Do(h2, p.method, p.target, token, p.body)
		want := 403
		if p.method == "GET" {
			want = 200
		}
		if rec.Code != want {
			t.Errorf("api-key read %s %s = %d, want %d", p.method, p.target, rec.Code, want)
		}
	}
	// Api-key read-write pemilik user: run lolos, permission 403;
	// pemilik admin lolos semua.
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	h3, _, _ := newBatch15Fixture(t, fake)
	if rec := batch15Do(h3, "POST", paths[1].target, token, paths[1].body); rec.Code != 202 {
		t.Errorf("rw user run = %d", rec.Code)
	}
	if rec := batch15Do(h3, "PUT", paths[3].target, token, b15PolicyBody); rec.Code != 403 {
		t.Errorf("rw user policy = %d, want 403", rec.Code)
	}
	fake, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	h4, _, _ := newBatch15Fixture(t, fake)
	if rec := batch15Do(h4, "PUT", paths[3].target, token, b15PolicyBody); rec.Code != 200 {
		t.Errorf("rw admin policy = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch15ShapingAndSemantics(t *testing.T) {
	h, fake, _ := newBatch15Fixture(t, batch8GuardStore())
	user := sessionJWT("user-1")
	// Daftar: shaping + query whitelist pertama menang.
	rec := batch15Do(h, "GET",
		"/api/anomalies/diagnostics?limit=50&limit=7&asing=1&customerId="+b15CustomerID,
		user, "")
	body := rec.Body.String()
	if rec.Code != 200 || fake.listLimit != 50 || fake.listCustomer != b15CustomerID ||
		!strings.Contains(body, `"firewallRules":[]`) ||
		strings.Contains(body, `"findings"`) ||
		!strings.Contains(body, `"routerId":null`) ||
		!strings.Contains(body, `"triggeredByUserId":"user-1"`) {
		t.Errorf("daftar = %d limit=%d cust=%s %s", rec.Code, fake.listLimit, fake.listCustomer, body)
	}
	// Limit sampah diteruskan 0 (store -> 20), customerId kosong dibuang.
	_ = batch15Do(h, "GET", "/api/anomalies/diagnostics?limit=abc&customerId=", user, "")
	if fake.listLimit != 0 || fake.listCustomer != "" {
		t.Errorf("limit sampah = %d cust=%q", fake.listLimit, fake.listCustomer)
	}
	// Daftar kosong [] deviasi Q4 (legacy 500).
	fake.runs = nil
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics", user, "")
	if rec.Code != 200 || rec.Body.String() != `{"data":[]}` {
		t.Errorf("daftar kosong = %d %s", rec.Code, rec.Body)
	}
	fake.runs = []diagnostics.Run{b15Run()}
	// POST baru 202, reused 200, aktor userId Q6.
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`","complaintAt":"2026-12-20T10:55:00+07:00"}`)
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), `"reused":false`) ||
		fake.startedBy != [2]string{"user-1", "user-1"} || fake.complaintAt == nil {
		t.Errorf("POST baru = %d %s aktor=%v", rec.Code, rec.Body, fake.startedBy)
	}
	fake.reused = true
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"reused":true`) {
		t.Errorf("POST reused = %d %s", rec.Code, rec.Body)
	}
	fake.reused = false
	// Detail findings kosong: kunci findings absen.
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics/"+b15RunID, user, "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"findings"`) {
		t.Errorf("detail kosong = %d %s", rec.Code, rec.Body)
	}
	// Detail terisi: id sintetis + firewallRules.
	val := "-25"
	fake.findings = []diagnostics.Finding{{Layer: "optik", Metric: "rx",
		Label: "Redaman", Value: &val, Status: "warn", Detail: "sintetis"}}
	fake.rules = []diagnostics.FirewallRule{{Table: "filter", Chain: "forward",
		RuleIndex: 3, Action: "drop", Scope: "khusus", Summary: "sintetis",
		MatchedPackets: 9007199254740993}}
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics/"+b15RunID, user, "")
	body = rec.Body.String()
	if rec.Code != 200 ||
		!strings.Contains(body, `"id":"`+b15RunID+`:optik:rx:0"`) ||
		!strings.Contains(body, `"sampledAt":null`) ||
		!strings.Contains(body, `"matchedPackets":9007199254740993`) {
		t.Errorf("detail terisi = %d %s", rec.Code, body)
	}
	// Detail 404 pemetaan ulang.
	fake.getErr = errors.New("no rows in result set")
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics/"+b15RunID, user, "")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"code":"NOT_FOUND"`) ||
		!strings.Contains(rec.Body.String(), "Diagnosa tidak ditemukan.") {
		t.Errorf("detail 404 = %d %s", rec.Code, rec.Body)
	}
	fake.getErr = nil
	// Policy GET {data} utuh + PUT tersimpan updatedBy userId.
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics/policy", user, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":1`) ||
		!strings.Contains(rec.Body.String(), `"dedupeMinutes":15`) {
		t.Errorf("policy GET = %d %s", rec.Code, rec.Body)
	}
	rec = batch15Do(h, "PUT", "/api/anomalies/diagnostics/policy",
		sessionJWT("admin-1"), b15PolicyBody)
	if rec.Code != 200 || fake.policyBy != "admin-1" ||
		fake.policySaved.TriggerTicket != false {
		t.Errorf("policy PUT = %d %s by=%s", rec.Code, rec.Body, fake.policyBy)
	}
	// Attach dobel ticketNotes.
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics/"+b15RunID+"/attach",
		sessionJWT("admin-1"), `{"alertId":"`+b15AlertID+`"}`)
	if rec.Code != 200 ||
		strings.Count(rec.Body.String(), `"ticketNotes"`) != 2 ||
		fake.attachedTo != [2]string{b15RunID, b15AlertID} {
		t.Errorf("attach = %d %s", rec.Code, rec.Body)
	}
	// Error sanitasi Q5: pesan mentah tidak bocor.
	fake.listErr = errors.New("pq: constraint rahasia-sintetis")
	rec = batch15Do(h, "GET", "/api/anomalies/diagnostics", user, "")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "rahasia") ||
		!strings.Contains(rec.Body.String(), `"code":"INTERNAL_ERROR"`) {
		t.Errorf("list error = %d %s", rec.Code, rec.Body)
	}
	fake.listErr = nil
	fake.err = errors.New("FK rahasia-sintetis")
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`"}`)
	if rec.Code != 400 || strings.Contains(rec.Body.String(), "rahasia") ||
		!strings.Contains(rec.Body.String(), `"code":"diagnostic_failed"`) {
		t.Errorf("POST error = %d %s", rec.Code, rec.Body)
	}
	fake.err = nil
	// Attach pesan domain tetap, error lain sanitasi.
	fake.attachErr = errors.New("alert bukan milik pelanggan run ini")
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics/"+b15RunID+"/attach",
		sessionJWT("admin-1"), `{"alertId":"`+b15AlertID+`"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "alert bukan milik") ||
		!strings.Contains(rec.Body.String(), `"code":"attach_failed"`) {
		t.Errorf("attach domain = %d %s", rec.Code, rec.Body)
	}
	fake.attachErr = errors.New("no rows rahasia-sintetis")
	rec = batch15Do(h, "POST", "/api/anomalies/diagnostics/"+b15RunID+"/attach",
		sessionJWT("admin-1"), `{"alertId":"`+b15AlertID+`"}`)
	if rec.Code != 400 || strings.Contains(rec.Body.String(), "rahasia") {
		t.Errorf("attach sanitasi = %d %s", rec.Code, rec.Body)
	}
	fake.attachErr = nil
}

func TestBatch15Validation(t *testing.T) {
	h, fake, _ := newBatch15Fixture(t, batch8GuardStore())
	user, admin := sessionJWT("user-1"), sessionJWT("admin-1")
	cases := []struct {
		method, target, auth, body, want string
	}{
		{"POST", "/api/anomalies/diagnostics", user, `{}`, `"field":"customerId","message":"Invalid input: expected string, received undefined"`},
		{"POST", "/api/anomalies/diagnostics", user, `{"customerId":"x","extra":1}`, `"message":"Invalid UUID"`},
		{"POST", "/api/anomalies/diagnostics", user, `{"customerId":"` + b15CustomerID + `","extra":1}`, `Unrecognized key: \"extra\"`},
		{"POST", "/api/anomalies/diagnostics", user, `{"customerId":"` + b15CustomerID + `","complaintAt":"2026-12-20T00:00:00"}`, `"message":"Invalid ISO datetime"`},
		{"POST", "/api/anomalies/diagnostics", user, `{"customerId":"` + b15CustomerID + `","complaintAt":"2026-12-20T04:06:00Z"}`, "Waktu keluhan harus dalam 7 hari"},
		{"POST", "/api/anomalies/diagnostics", user, `{"customerId":"` + b15CustomerID + `","complaintAt":"2026-12-13T03:59:59Z"}`, "Waktu keluhan harus dalam 7 hari"},
		{"POST", "/api/anomalies/diagnostics", user, `null`, `"field":"","message":"Invalid input: expected object, received null"`},
		{"GET", "/api/anomalies/diagnostics/compare", user, "", `"field":"","message":"Invalid UUID"`},
		{"POST", "/api/anomalies/diagnostics/bukan-uuid/attach", admin, `{"alertId":"` + b15AlertID + `"}`, `"field":"","message":"Invalid UUID"`},
		{"POST", "/api/anomalies/diagnostics/" + b15RunID + "/attach", admin, `{"alertId":123}`, `"field":"alertId","message":"Invalid input: expected string, received number"`},
		{"PUT", "/api/anomalies/diagnostics/policy", admin, `{}`, `"field":"triggerAlert","message":"Invalid input: expected boolean, received undefined"`},
		{"PUT", "/api/anomalies/diagnostics/policy", admin, `{"triggerAlert":"x","triggerTicket":true,"triggerBilling":false,"dedupeMinutes":0,"massThreshold":1.5,"massWindowMinutes":61,"id":1}`, `"field":"dedupeMinutes","message":"Too small: expected number to be >=1"`},
		{"PUT", "/api/anomalies/diagnostics/policy", admin, `{"triggerAlert":true,"triggerTicket":true,"triggerBilling":true,"dedupeMinutes":1441,"massThreshold":1001,"massWindowMinutes":0}`, `"field":"massWindowMinutes","message":"Too small: expected number to be >=1"`},
	}
	for _, c := range cases {
		rec := batch15Do(h, c.method, c.target, c.auth, c.body)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), c.want) ||
			!strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) {
			t.Errorf("%s %s %s = %d %s, want %s", c.method, c.target, c.body, rec.Code, rec.Body, c.want)
		}
	}
	// Batas persis lolos: +5 menit, -7 hari, policy min/max.
	if rec := batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`","complaintAt":"2026-12-20T04:05:00Z"}`); rec.Code != 202 {
		t.Errorf("complaint +5m = %d %s", rec.Code, rec.Body)
	}
	if rec := batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`","complaintAt":"2026-12-13T04:00:00Z"}`); rec.Code != 202 {
		t.Errorf("complaint -7d = %d %s", rec.Code, rec.Body)
	}
	// Fraksi mikro terpotong milidetik persis legacy new Date(v)
	// (gerbang korpus Batch 15): .123456 -> .123, dan batas +5m
	// dengan fraksi mikro tetap lolos sesudah pemotongan.
	if rec := batch15Do(h, "POST", "/api/anomalies/diagnostics", user,
		`{"customerId":"`+b15CustomerID+`","complaintAt":"2026-12-20T04:05:00.000900Z"}`); rec.Code != 202 ||
		fake.complaintAt == nil || fake.complaintAt.Nanosecond() != 0 {
		t.Errorf("complaint fraksi mikro = %d %s complaintAt=%v", rec.Code, rec.Body, fake.complaintAt)
	}
	for _, body := range []string{
		`{"triggerAlert":false,"triggerTicket":false,"triggerBilling":false,"dedupeMinutes":1,"massThreshold":2,"massWindowMinutes":1}`,
		`{"triggerAlert":true,"triggerTicket":true,"triggerBilling":true,"dedupeMinutes":1440,"massThreshold":1000,"massWindowMinutes":60}`,
	} {
		if rec := batch15Do(h, "PUT", "/api/anomalies/diagnostics/policy", admin, body); rec.Code != 200 {
			t.Errorf("policy batas = %d %s", rec.Code, rec.Body)
		}
	}
	// readJson 415/400 + cap 413.
	req := httptest.NewRequest("POST", "/api/anomalies/diagnostics",
		strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+user)
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 415 {
		t.Errorf("415 = %d %s", rec.Code, rec.Body)
	}
	if rec := batch15Do(h, "POST", "/api/anomalies/diagnostics", user, `{rusak`); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "INVALID_JSON") {
		t.Errorf("400 = %d %s", rec.Code, rec.Body)
	}
	big := `{"customerId":"` + b15CustomerID + `","x":"` + strings.Repeat("a", 17<<10) + `"}`
	if rec := batch15Do(h, "POST", "/api/anomalies/diagnostics", user, big); rec.Code != 413 {
		t.Errorf("413 = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch15MethodStubsAndLiteral(t *testing.T) {
	h, _, _ := newBatch15Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	stubs := []struct{ method, target, allow string }{
		{"DELETE", "/api/anomalies/diagnostics", "GET, HEAD, POST"},
		{"POST", "/api/anomalies/diagnostics/policy", "GET, HEAD, PUT"},
		{"DELETE", "/api/anomalies/diagnostics/policy", "GET, HEAD, PUT"},
		{"PUT", "/api/anomalies/diagnostics/" + b15RunID, "GET, HEAD"},
		{"GET", "/api/anomalies/diagnostics/" + b15RunID + "/attach", "POST"},
		{"PUT", "/api/anomalies/diagnostics/" + b15RunID + "/attach", "POST"},
	}
	for _, s := range stubs {
		rec := batch15Do(h, s.method, s.target, admin, "")
		if rec.Code != 405 || rec.Header().Get("Allow") != s.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q",
				s.method, s.target, rec.Code, rec.Header().Get("Allow"), s.allow)
		}
	}
	// Literal policy menang wildcard: GET policy bukan detail 422.
	if rec := batch15Do(h, "GET", "/api/anomalies/diagnostics/policy", admin, ""); rec.Code != 200 {
		t.Errorf("GET policy literal = %d %s", rec.Code, rec.Body)
	}
	// HEAD dilayani GET.
	if rec := batch15Do(h, "HEAD", "/api/anomalies/diagnostics", admin, ""); rec.Code != 200 {
		t.Errorf("HEAD daftar = %d", rec.Code)
	}
	// Redaksi logPath runId + attach, literal utuh.
	if got := logPath("/api/anomalies/diagnostics/" + b15RunID + "/attach"); got != "/api/anomalies/diagnostics/{runId}/attach" {
		t.Errorf("logPath attach = %q", got)
	}
	if got := logPath("/api/anomalies/diagnostics/policy"); got != "/api/anomalies/diagnostics/policy" {
		t.Errorf("logPath policy = %q", got)
	}
	// Jalur legacy v1 existing ikut teredaksi (temuan drill
	// gerbang Batch 15); literal policy/auto utuh.
	if got := logPath("/api/v1/diagnostics/" + b15RunID); got != "/api/v1/diagnostics/{runId}" {
		t.Errorf("logPath v1 = %q", got)
	}
	if got := logPath("/api/v1/diagnostics/" + b15RunID + "/attach"); got != "/api/v1/diagnostics/{runId}/attach" {
		t.Errorf("logPath v1 attach = %q", got)
	}
	if got := logPath("/api/v1/diagnostics/policy"); got != "/api/v1/diagnostics/policy" {
		t.Errorf("logPath v1 policy = %q", got)
	}
	if got := logPath("/api/v1/diagnostics/auto"); got != "/api/v1/diagnostics/auto" {
		t.Errorf("logPath v1 auto = %q", got)
	}
}
