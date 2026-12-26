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
	"testing"
	"time"

	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/store"
)

// Batch 22 handler Jalur A anomalies inti 9: matriks guard
// sesi-saja, validasi/shaping/error paritas, audit hanya
// PATCH/PUT, detect read-only persist diabaikan, reviewed
// in-memory persis, compare literal vs {runId}, cap/PII.

const (
	b22RouterID   = "550e8400-e29b-41d4-a716-446655440101"
	b22CustomerID = "550e8400-e29b-41d4-a716-446655440102"
	b22AnomalyID  = "550e8400-e29b-41d4-a716-446655440103"
	b22RunBefore  = "550e8400-e29b-41d4-a716-446655440104"
	b22RunAfter   = "550e8400-e29b-41d4-a716-446655440105"
)

var b22Now = time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)

type fakeBatch22Store struct {
	rows       map[string]*store.AnomalyRow22
	listResult store.AnomalyListResult22
	listQuery  store.AnomalyListQuery22
	created    *store.CreateAnomaly22
	updated    *store.UpdateAnomaly22
	operator   string
	incidents  []store.CustomerIncidentRow22
	rangeSec   int64
	err        error
}

func b22Row() *store.AnomalyRow22 {
	routerID, customerID := b22RouterID, b22CustomerID
	routerName, customerName := "Router Sintetis", "Pelanggan Sintetis"
	return &store.AnomalyRow22{
		ID: b22AnomalyID, RouterID: &routerID,
		CustomerID: &customerID, Type: "offline",
		Severity: "warning", StartedAt: b22Now.Add(-time.Hour),
		DetailRaw:    []byte(`{"interfaceName":"ether1","measured":12.5}`),
		RouterName:   &routerName,
		CustomerName: &customerName,
	}
}

func newFakeBatch22() *fakeBatch22Store {
	row := b22Row()
	return &fakeBatch22Store{
		rows: map[string]*store.AnomalyRow22{b22AnomalyID: row},
		listResult: store.AnomalyListResult22{
			Rows: []store.AnomalyRow22{*row}, Total: 1,
			Active: 1, Resolved: 0},
		operator: "Operator Sintetis",
	}
}

func (f *fakeBatch22Store) ListAnomalies22(_ context.Context,
	q store.AnomalyListQuery22) (store.AnomalyListResult22, error) {
	f.listQuery = q
	if f.err != nil {
		return store.AnomalyListResult22{}, f.err
	}
	return f.listResult, nil
}
func (f *fakeBatch22Store) GetAnomaly22(_ context.Context,
	id string) (*store.AnomalyRow22, error) {
	if f.err != nil {
		return nil, f.err
	}
	row := f.rows[id]
	if row == nil {
		return nil, nil
	}
	cp := *row
	return &cp, nil
}
func (f *fakeBatch22Store) CreateAnomaly22(_ context.Context,
	in store.CreateAnomaly22) (*store.AnomalyRow22, error) {
	f.created = &in
	if f.err != nil {
		return nil, f.err
	}
	detail, _ := json.Marshal(in.Detail)
	return &store.AnomalyRow22{
		ID: b22AnomalyID, RouterID: &in.RouterID,
		CustomerID: in.CustomerID, Type: in.Type,
		Severity: in.Severity, StartedAt: in.StartedAt,
		EndedAt: in.EndedAt, DetailRaw: detail}, nil
}
func (f *fakeBatch22Store) UpdateAnomaly22(_ context.Context,
	id string, up store.UpdateAnomaly22) error {
	f.updated = &up
	if f.err != nil {
		return f.err
	}
	if row := f.rows[id]; row != nil {
		detail, _ := json.Marshal(up.Detail)
		row.DetailRaw = detail
		if up.EndedAtSet {
			row.EndedAt = up.EndedAt
		}
		if up.Severity != nil {
			row.Severity = *up.Severity
		}
	}
	return nil
}
func (f *fakeBatch22Store) OperatorName22(context.Context,
	string, bool) (string, error) {
	return f.operator, f.err
}
func (f *fakeBatch22Store) ListCustomerIncidents22(
	_ context.Context, rangeSeconds, _ int64,
) ([]store.CustomerIncidentRow22, error) {
	f.rangeSec = rangeSeconds
	if f.err != nil {
		return nil, f.err
	}
	return f.incidents, nil
}

type fakeDiag22 struct {
	runs     map[string]diagnostics.Run
	findings map[string][]diagnostics.Finding
}

func (f *fakeDiag22) StartManual(context.Context, string, string,
	string, *time.Time) (diagnostics.Run, bool, error) {
	return diagnostics.Run{}, false, nil
}
func (f *fakeDiag22) StartAutoForAlert(context.Context, string,
	string) (diagnostics.Run, bool, error) {
	return diagnostics.Run{}, false, nil
}
func (f *fakeDiag22) List(context.Context, string, int) (
	[]diagnostics.Run, error) {
	return nil, nil
}
func (f *fakeDiag22) Get(_ context.Context, runID string) (
	*diagnostics.Run, []diagnostics.Finding, error) {
	run, ok := f.runs[runID]
	if !ok {
		return nil, nil, errors.New("no rows canary-diag")
	}
	return &run, f.findings[runID], nil
}
func (f *fakeDiag22) Policy(context.Context) (diagnostics.Policy, error) {
	return diagnostics.Policy{}, nil
}
func (f *fakeDiag22) UpdatePolicy(context.Context,
	diagnostics.Policy, string) (diagnostics.Policy, error) {
	return diagnostics.Policy{}, nil
}
func (f *fakeDiag22) Attach(context.Context, string, string,
	string) (string, error) {
	return "", nil
}
func (f *fakeDiag22) FirewallRules(context.Context, string) (
	[]diagnostics.FirewallRule, error) {
	return nil, nil
}

func b22Diag() *fakeDiag22 {
	cust := b22CustomerID
	layerB, scopeB := "optik", "own"
	layerA := "mikrotik"
	finished := b22Now
	mk := func(id string, layer, scope *string) diagnostics.Run {
		return diagnostics.Run{ID: id, CustomerID: &cust,
			CreatedAt:  b22Now.Add(-time.Hour),
			FinishedAt: &finished, VerdictLayer: layer,
			VerdictScope: scope, Timeline: []byte(`[]`),
			VerdictSecondary: []byte(`[]`)}
	}
	str := func(s string) *string { return &s }
	other := mk(b22RouterID, &layerA, &scopeB)
	otherCust := b22AnomalyID
	other.CustomerID = &otherCust
	return &fakeDiag22{
		runs: map[string]diagnostics.Run{
			b22RunBefore: mk(b22RunBefore, &layerB, &scopeB),
			b22RunAfter:  mk(b22RunAfter, &layerA, &scopeB),
			b22RouterID:  other,
		},
		findings: map[string][]diagnostics.Finding{
			b22RunBefore: {
				{Layer: "optik", Metric: "rx", Label: "Rx",
					Status: "fail", Value: str("-30"),
					Threshold: str("-25")},
				{Layer: "mikrotik", Metric: "queue", Label: "Queue",
					Status: "ok", Value: str("10"),
					Threshold: str("95")},
				{Layer: "log", Metric: "flap", Label: "Flap",
					Status: "warn", Value: str("3"),
					Threshold: str("5")},
				{Layer: "hulu", Metric: "loss", Label: "Loss",
					Status: "ok", Value: str("0"),
					Threshold: str("1")},
			},
			b22RunAfter: {
				{Layer: "optik", Metric: "rx", Label: "Rx",
					Status: "ok", Value: str("-20"),
					Threshold: str("-25")},
				{Layer: "mikrotik", Metric: "queue", Label: "Queue",
					Status: "ok", Value: str("99"),
					Threshold: str("95")},
				{Layer: "trafik", Metric: "down", Label: "Down",
					Status: "warn", Value: str("1"),
					Threshold: str("5")},
				{Layer: "hulu", Metric: "loss", Label: "Loss",
					Status: "unchecked", Value: str("0"),
					Threshold: str("1")},
			},
		},
	}
}

type b22Fixture struct {
	handler  http.Handler
	store    *fakeBatch22Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB22Fixture(t *testing.T, guardStore *fakeGuardStore) *b22Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch22()
	buf := &bytes.Buffer{}
	h := NewHandler(Options{
		Logger:      slog.New(slog.NewTextHandler(buf, nil)),
		Guard:       guard,
		Batch22:     fake,
		Diagnostics: b22Diag(),
		Now:         func() time.Time { return b22Now },
	})
	return &b22Fixture{h, fake, recorder, buf}
}

func (f *b22Fixture) do(method, target, auth, body string) *httptest.ResponseRecorder {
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

func (f *b22Fixture) session(method, target, uid, body string) *httptest.ResponseRecorder {
	return f.do(method, target, sessionJWT(uid), body)
}

var b22Endpoints = []struct {
	method, target, body string
	want                 int
}{
	{"GET", "/api/anomalies", "", 200},
	{"POST", "/api/anomalies",
		`{"routerId":"` + b22RouterID + `","type":"cpu"}`, 201},
	{"GET", "/api/anomalies/" + b22AnomalyID, "", 200},
	{"PATCH", "/api/anomalies/" + b22AnomalyID, `{}`, 200},
	{"PUT", "/api/anomalies/" + b22AnomalyID, `{}`, 200},
	{"GET", "/api/anomalies/detect", "", 200},
	{"POST", "/api/anomalies/detect", "", 200},
	{"GET", "/api/anomalies/customer-incidents", "", 200},
	{"GET", "/api/anomalies/diagnostics/compare?before=" +
		b22RunBefore + "&after=" + b22RunAfter, "", 200},
}

func TestBatch22GuardMatrix9(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	for _, ep := range b22Endpoints {
		if rec := f.do(ep.method, ep.target, "", ep.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec := f.session(ep.method, ep.target, uid, ep.body)
			if rec.Code != ep.want {
				t.Errorf("%s %s %s = %d %s, want %d",
					uid, ep.method, ep.target, rec.Code, rec.Body, ep.want)
			}
			if rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Errorf("cache-control %s %s", ep.method, ep.target)
			}
		}
	}
	// Guard sebelum validasi: anon + body rusak = 401.
	if rec := f.do("POST", "/api/anomalies", "", "{rusak"); rec.Code != 401 {
		t.Errorf("anon body rusak = %d, want 401", rec.Code)
	}
	// Origin asing mutasi cookie 403.
	req := httptest.NewRequest("PATCH", "/api/anomalies/"+b22AnomalyID,
		strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s", rec.Code, code)
	}
	// Api-key read: GET lolos, 4 mutasi 403 READ_ONLY (Q1/Q3).
	keyStore, token := apiKeyStore("read", rolePtr("user"), nil)
	f = newB22Fixture(t, keyStore)
	for _, ep := range b22Endpoints {
		rec := f.do(ep.method, ep.target, token, ep.body)
		if ep.method == "GET" {
			if rec.Code != 200 {
				t.Errorf("key read %s %s = %d", ep.method, ep.target, rec.Code)
			}
		} else if code, _ := errorCode(t, rec); rec.Code != 403 ||
			code != "READ_ONLY_API_KEY" {
			t.Errorf("key read %s %s = %d %s, want 403 READ_ONLY",
				ep.method, ep.target, rec.Code, code)
		}
	}
	// Api-key read-write kuasa penuh 9/9 persis legacy.
	keyStore, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newB22Fixture(t, keyStore)
	for _, ep := range b22Endpoints {
		if rec := f.do(ep.method, ep.target, token, ep.body); rec.Code != ep.want {
			t.Errorf("key rw %s %s = %d, want %d",
				ep.method, ep.target, rec.Code, ep.want)
		}
	}
	// Api-key tak dikenal 401 INVALID_API_KEY.
	if rec := f.do("GET", "/api/anomalies",
		"noc_tidakdikenal", ""); rec.Code != 401 {
		t.Errorf("key asing = %d, want 401", rec.Code)
	} else if code, _ := errorCode(t, rec); code != "INVALID_API_KEY" {
		t.Errorf("key asing code = %s", code)
	}
}

func TestBatch22ListValidationShaping(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	rec := f.session("GET",
		"/api/anomalies?status=active&kind=cpu&type=port&severity=critical"+
			"&routerId="+b22RouterID+"&from=0&to=9999999999&limit=10&offset=5"+
			"&asing=1&limit=20", "user-1", "")
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	q := f.store.listQuery
	if q.Status != "active" || q.Kind != "cpu" ||
		q.Severity != "critical" || q.RouterID != b22RouterID ||
		q.FromSec != nil || q.ToSec == nil || *q.ToSec != 9999999999 ||
		q.Limit != 20 || q.Offset != 5 {
		t.Errorf("query = %+v (kind menang, from=0 diabaikan, dup terakhir)", q)
	}
	var body struct {
		Data struct {
			Anomalies []map[string]any `json:"anomalies"`
			Total     int64            `json:"total"`
			Rules     []map[string]any `json:"rules"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	item := body.Data.Anomalies[0]
	if item["kind"] != "offline" || item["routerName"] != "Router Sintetis" ||
		item["customerName"] != "Pelanggan Sintetis" ||
		item["affectedCustomers"] != float64(1) ||
		item["measured"] != 12.5 {
		t.Errorf("item = %v", item)
	}
	root := item["rootSource"].(map[string]any)
	if root["kind"] != "customer" || root["name"] != "Pelanggan Sintetis" {
		t.Errorf("rootSource = %v", root)
	}
	if len(body.Data.Rules) != 5 ||
		body.Data.Rules[0]["limit"] != "> 95% selama 30 detik" ||
		body.Data.Rules[4]["threshold"] != nil {
		t.Errorf("rules = %v", body.Data.Rules)
	}
	// Trim + kosong dibuang -> default.
	f.session("GET", "/api/anomalies?status=%20&limit=%2010%20",
		"user-1", "")
	if f.store.listQuery.Status != "all" ||
		f.store.listQuery.Limit != 10 {
		t.Errorf("trim/default = %+v", f.store.listQuery)
	}
	// Invalid: detail pesan zod persis, urutan skema.
	rec = f.session("GET",
		"/api/anomalies?status=x&kind=y&routerId=bukan&limit=0&offset=-1",
		"user-1", "")
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		`Invalid option: expected one of \"active\"|\"resolved\"|\"all\"`) ||
		!strings.Contains(rec.Body.String(), `"field":"routerId"`) ||
		!strings.Contains(rec.Body.String(),
			"Too small: expected number to be >=1") {
		t.Errorf("invalid list = %d %s", rec.Code, rec.Body)
	}
	// Detail verbatim: interfaceName angka lolos cast,
	// measured string -> null, rootSource suntikan dipercaya.
	row := b22Row()
	row.DetailRaw = []byte(`{"interfaceName":5,"measured":"x",` +
		`"rootSource":{"kind":"odp","id":"ODP1","name":"ODP1"},` +
		`"affectedCustomers":7,"correlationId":9}`)
	f.store.listResult.Rows = []store.AnomalyRow22{*row}
	rec = f.session("GET", "/api/anomalies", "user-1", "")
	if !strings.Contains(rec.Body.String(), `"interfaceName":5`) ||
		!strings.Contains(rec.Body.String(), `"measured":null`) ||
		!strings.Contains(rec.Body.String(), `"affectedCustomers":7`) ||
		!strings.Contains(rec.Body.String(), `"correlationId":9`) {
		t.Errorf("verbatim detail = %s", rec.Body)
	}
}

func TestBatch22CreateValidation(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	rec := f.session("POST", "/api/anomalies", "user-1",
		`{"routerId":"`+b22RouterID+`","type":"cpu","interfaceName":" ether1 ",`+
			`"measured":99,"detail":{"interfaceName":"timpa","reviewed":true},`+
			`"asing":1}`)
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	in := f.store.created
	if in.Severity != "warning" || in.Status != "active" ||
		in.Detail["interfaceName"] != "timpa" ||
		in.Detail["measured"] != float64(99) ||
		!in.StartedAt.Equal(b22Now) {
		t.Errorf("create in = %+v detail=%v", in, in.Detail)
	}
	if strings.Contains(rec.Body.String(), "routerName") {
		t.Errorf("create tanpa nama join: %s", rec.Body)
	}
	// startedAt null coerce epoch, endedAt terisi resolved.
	rec = f.session("POST", "/api/anomalies", "user-1",
		`{"routerId":"`+b22RouterID+`","type":"port","startedAt":null,`+
			`"endedAt":"2026-12-20T00:00:00.000Z"}`)
	if rec.Code != 201 || f.store.created.Status != "resolved" ||
		f.store.created.StartedAt.Unix() != 0 {
		t.Errorf("coerce date = %d %+v", rec.Code, f.store.created)
	}
	// Invalid gabungan urutan skema.
	rec = f.session("POST", "/api/anomalies", "user-1",
		`{"type":"x","severity":"y","interfaceName":"`+
			strings.Repeat("a", 101)+`","measured":"z","detail":[1]}`)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"field":"routerId"`) ||
		!strings.Contains(rec.Body.String(),
			"Too big: expected string to have <=100 characters") ||
		!strings.Contains(rec.Body.String(),
			"Invalid input: expected record, received array") {
		t.Errorf("invalid create = %d %s", rec.Code, rec.Body)
	}
	// 415/400/cap.
	req := httptest.NewRequest("POST", "/api/anomalies",
		strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec2 := httptest.NewRecorder()
	f.handler.ServeHTTP(rec2, req)
	if rec2.Code != 415 {
		t.Errorf("content-type = %d, want 415", rec2.Code)
	}
	if rec := f.session("POST", "/api/anomalies", "user-1",
		"{rusak"); rec.Code != 400 {
		t.Errorf("json rusak = %d, want 400", rec.Code)
	}
	big := `{"routerId":"` + b22RouterID + `","type":"cpu","detail":{"x":"` +
		strings.Repeat("a", 17*1024) + `"}}`
	if rec := f.session("POST", "/api/anomalies", "user-1",
		big); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	// FK/store error 500 generik, canary tidak bocor.
	f.store.err = errors.New("fk canary-rahasia-b22")
	rec = f.session("POST", "/api/anomalies", "user-1",
		`{"routerId":"`+b22RouterID+`","type":"cpu"}`)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(f.logBuf.String(), "canary") {
		t.Errorf("500 sanitasi = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
}

func TestBatch22DetailPatchReviewedAudit(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	if rec := f.session("GET", "/api/anomalies/bukan-uuid",
		"user-1", ""); rec.Code != 404 {
		t.Errorf("id rusak = %d, want 404", rec.Code)
	} else if code, _ := errorCode(t, rec); code != "ANOMALY_NOT_FOUND" {
		t.Errorf("code = %s", code)
	}
	rec := f.session("GET", "/api/anomalies/"+b22AnomalyID, "user-1", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "cliHelp") ||
		!strings.Contains(rec.Body.String(), `"reviewed":false`) {
		t.Errorf("detail offline = %d %s", rec.Code, rec.Body)
	}
	// PATCH reviewed: operator fallback nama, penanda memory.
	rec = f.session("PATCH", "/api/anomalies/"+b22AnomalyID, "user-1",
		`{"reviewed":true,"note":"  catatan  ","severity":"critical"}`)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"reviewed":true`) ||
		!strings.Contains(rec.Body.String(),
			`"reviewedBy":"Operator Sintetis"`) ||
		!strings.Contains(rec.Body.String(), `"note":"catatan"`) {
		t.Errorf("patch reviewed = %d %s", rec.Code, rec.Body)
	}
	// reviewed:false detail dibersihkan, memory tetap true (Q5).
	rec = f.session("PUT", "/api/anomalies/"+b22AnomalyID, "user-1",
		`{"reviewed":false}`)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"reviewed":true`) ||
		!strings.Contains(rec.Body.String(), `"reviewedBy":null`) {
		t.Errorf("reviewed false memory = %d %s", rec.Code, rec.Body)
	}
	// Audit tepat 2 (PATCH+PUT), action/target/method.
	if len(f.recorder.entries) != 2 {
		t.Fatalf("audit = %d, want 2", len(f.recorder.entries))
	}
	for i, method := range []string{"PATCH", "PUT"} {
		e := f.recorder.entries[i]
		if e.Action != "alert-handled" || e.Target != "/api/anomalies" ||
			e.Detail["method"] != method {
			t.Errorf("audit %d = %+v", i, e)
		}
	}
	// Status resolved/active + endedAt eksplisit.
	f.session("PATCH", "/api/anomalies/"+b22AnomalyID, "user-1",
		`{"status":"resolved"}`)
	if f.store.updated.EndedAt == nil ||
		*f.store.updated.Status != "resolved" {
		t.Errorf("resolved = %+v", f.store.updated)
	}
	f.session("PATCH", "/api/anomalies/"+b22AnomalyID, "user-1",
		`{"status":"active","endedAt":"2026-12-20T00:00:00.000Z"}`)
	if f.store.updated.EndedAt != nil ||
		*f.store.updated.Status != "active" {
		t.Errorf("active abaikan endedAt = %+v", f.store.updated)
	}
	f.session("PATCH", "/api/anomalies/"+b22AnomalyID, "user-1",
		`{"endedAt":null}`)
	if !f.store.updated.EndedAtSet ||
		*f.store.updated.Status != "active" {
		t.Errorf("endedAt null = %+v", f.store.updated)
	}
	// Body rusak + id rusak = 422 dulu; body sah id rusak 404.
	if rec := f.session("PATCH", "/api/anomalies/bukan-uuid",
		"user-1", `{"status":"x"}`); rec.Code != 422 {
		t.Errorf("422 sebelum 404 = %d", rec.Code)
	}
	if rec := f.session("PATCH", "/api/anomalies/bukan-uuid",
		"user-1", `{}`); rec.Code != 404 {
		t.Errorf("404 sesudah zod = %d", rec.Code)
	}
	// Audit gagal fail-open: respons tetap 200.
	f.recorder.err = errors.New("audit canary")
	if rec := f.session("PATCH", "/api/anomalies/"+b22AnomalyID,
		"user-1", `{}`); rec.Code != 200 {
		t.Errorf("audit fail-open = %d", rec.Code)
	}
	// 7 endpoint lain nol audit: fixture segar.
	f2 := newB22Fixture(t, batch8GuardStore())
	for _, ep := range b22Endpoints {
		if ep.method == "PATCH" || ep.method == "PUT" {
			continue
		}
		f2.session(ep.method, ep.target, "user-1", ep.body)
	}
	if len(f2.recorder.entries) != 0 {
		t.Errorf("audit 7 lain = %d, want 0", len(f2.recorder.entries))
	}
}

func TestBatch22DetectCustomerIncidents(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	for _, method := range []string{"GET", "POST"} {
		rec := f.session(method,
			"/api/anomalies/detect?persist=false&routerId="+b22RouterID,
			"user-1", "")
		if rec.Code != 200 ||
			!strings.Contains(rec.Body.String(), `"detected":1`) ||
			!strings.Contains(rec.Body.String(), `"rulesEvaluated":5`) {
			t.Errorf("detect %s = %d %s", method, rec.Code, rec.Body)
		}
		if f.store.listQuery.Status != "active" ||
			f.store.listQuery.Limit != 50 ||
			f.store.listQuery.RouterID != b22RouterID {
			t.Errorf("detect query = %+v", f.store.listQuery)
		}
	}
	if rec := f.session("GET", "/api/anomalies/detect?persist=1",
		"user-1", ""); rec.Code != 422 {
		t.Errorf("persist=1 = %d, want 422", rec.Code)
	}
	if rec := f.session("GET", "/api/anomalies/detect?persist=",
		"user-1", ""); rec.Code != 422 {
		t.Errorf("persist kosong = %d, want 422", rec.Code)
	}
	// Body POST detect tidak dibaca handler.
	req := httptest.NewRequest("POST", "/api/anomalies/detect",
		strings.NewReader("bukan json canary"))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("detect body diabaikan = %d %s", rec.Code, rec.Body)
	}
	// Customer-incidents range + shaping.
	lastReal := int64(123)
	f.store.incidents = []store.CustomerIncidentRow22{{
		CustomerID: b22CustomerID, Name: "Sintetis",
		PPPoEUsername: "sintetis01", IsOnline: false,
		Summary: store.IncidentSummary22{Real: 2,
			RealDownSeconds: 600, LastRealAt: &lastReal,
			RealByWindow: map[string]int{"siang": 2,
				"pulang-sekolah": 0, "pulang-kerja": 0,
				"magrib-malam": 0, "luar": 0}}}}
	rec = f.session("GET",
		"/api/anomalies/customer-incidents?range=7d&range=24h&asing=1",
		"user-1", "")
	if rec.Code != 200 || f.store.rangeSec != 604800 ||
		!strings.Contains(rec.Body.String(), `"billingStatus":null`) ||
		!strings.Contains(rec.Body.String(), `"real":2`) {
		t.Errorf("incidents = %d %s range=%d", rec.Code, rec.Body,
			f.store.rangeSec)
	}
	for _, target := range []string{
		"/api/anomalies/customer-incidents?range=",
		"/api/anomalies/customer-incidents?range=1y"} {
		if rec := f.session("GET", target, "user-1",
			""); rec.Code != 422 {
			t.Errorf("%s = %d, want 422", target, rec.Code)
		}
	}
	f.session("GET", "/api/anomalies/customer-incidents", "user-1", "")
	if f.store.rangeSec != 86400 {
		t.Errorf("range default = %d", f.store.rangeSec)
	}
}

func TestBatch22Compare(t *testing.T) {
	f := newB22Fixture(t, batch8GuardStore())
	rec := f.session("GET", "/api/anomalies/diagnostics/compare?before="+
		b22RunBefore+"&after="+b22RunAfter, "user-1", "")
	if rec.Code != 200 {
		t.Fatalf("compare = %d %s", rec.Code, rec.Body)
	}
	var body struct {
		Data struct {
			VerdictChanged bool `json:"verdictChanged"`
			SameCount      int  `json:"sameCount"`
			Changes        []struct {
				Layer, Metric, Kind string
			} `json:"changes"`
		} `json:"data"`
	}
	// Field JSON huruf kecil: decode map.
	var raw map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	data := raw["data"].(map[string]any)
	if data["verdictChanged"] != true || data["sameCount"] != float64(1) {
		t.Errorf("compare data = %v", data)
	}
	changes := data["changes"].([]any)
	kinds := map[string]string{}
	for _, c := range changes {
		m := c.(map[string]any)
		kinds[m["layer"].(string)+":"+m["metric"].(string)] =
			m["kind"].(string)
	}
	want := map[string]string{
		"optik:rx": "better", "log:flap": "gone",
		"trafik:down": "new", "hulu:loss": "changed"}
	if len(kinds) != len(want) {
		t.Errorf("changes = %v, want %v (value-saja same)", kinds, want)
	}
	for k, v := range want {
		if kinds[k] != v {
			t.Errorf("kind %s = %s, want %s", k, kinds[k], v)
		}
	}
	_ = body
	// before=after semua same.
	rec = f.session("GET", "/api/anomalies/diagnostics/compare?before="+
		b22RunBefore+"&after="+b22RunBefore, "user-1", "")
	if !strings.Contains(rec.Body.String(), `"changes":[]`) ||
		!strings.Contains(rec.Body.String(), `"sameCount":4`) {
		t.Errorf("compare sama = %s", rec.Body)
	}
	// Strict + wajib + uuid.
	rec = f.session("GET",
		"/api/anomalies/diagnostics/compare?before=x&asing=1",
		"user-1", "")
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"field":"before"`) ||
		!strings.Contains(rec.Body.String(), `"field":"after"`) ||
		!strings.Contains(rec.Body.String(),
			`Unrecognized key: \"asing\"`) {
		t.Errorf("strict compare = %d %s", rec.Code, rec.Body)
	}
	// Tidak ada -> 404 NOT_FOUND; literal compare tidak
	// tertangkap {runId} (tanpa query = 422 before/after).
	rec = f.session("GET", "/api/anomalies/diagnostics/compare?before="+
		b22AnomalyID+"&after="+b22RunAfter, "user-1", "")
	if code, _ := errorCode(t, rec); rec.Code != 404 || code != "NOT_FOUND" {
		t.Errorf("compare 404 = %d %s", rec.Code, code)
	}
	if rec := f.session("GET", "/api/anomalies/diagnostics/compare",
		"user-1", ""); rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), `"field":"before"`) {
		t.Errorf("literal compare = %d %s", rec.Code, rec.Body)
	}
	// Pelanggan beda -> 422 CUSTOMER_MISMATCH.
	rec = f.session("GET", "/api/anomalies/diagnostics/compare?before="+
		b22RunBefore+"&after="+b22RouterID, "user-1", "")
	if code, _ := errorCode(t, rec); rec.Code != 422 ||
		code != "CUSTOMER_MISMATCH" {
		t.Errorf("mismatch = %d %s", rec.Code, code)
	}
	// Stub 405 literal + wildcard.
	for _, tc := range [][2]string{
		{"POST", "/api/anomalies/diagnostics/compare"},
		{"DELETE", "/api/anomalies/" + b22AnomalyID},
		{"PATCH", "/api/anomalies/detect"},
		{"POST", "/api/anomalies/customer-incidents"},
	} {
		if rec := f.session(tc[0], tc[1], "user-1", `{}`); rec.Code != 405 {
			t.Errorf("stub %s %s = %d, want 405", tc[0], tc[1], rec.Code)
		}
	}
}

// Gerbang drill Batch 22: logPath Go meredaksi {id} anomali
// sama proxy Next; literal tetap informatif.
func TestBatch22LogPathAnomalyID(t *testing.T) {
	for path, want := range map[string]string{
		"/api/anomalies/" + b22AnomalyID:             "/api/anomalies/{id}",
		"/api/anomalies/" + b22AnomalyID + "/x":      "/api/anomalies/{id}",
		"/api/anomalies/detect":                      "/api/anomalies/detect",
		"/api/anomalies/customer-incidents":          "/api/anomalies/customer-incidents",
		"/api/anomalies/diagnostics/compare":         "/api/anomalies/diagnostics/compare",
		"/api/anomalies/diagnostics/policy":          "/api/anomalies/diagnostics/policy",
		"/api/anomalies/diagnostics/" + b22RunBefore: "/api/anomalies/diagnostics/{runId}",
	} {
		if got := logPath(path); got != want {
			t.Errorf("logPath(%q) = %q, want %q", path, got, want)
		}
	}
}
