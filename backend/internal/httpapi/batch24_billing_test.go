package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
	"noc-isp/backend/internal/wire"
)

// Batch 24 handler billing baca 9 GET: matriks guard
// campur, fallback demo/mock/source, validasi/shaping/
// error paritas, tab runsnet + live, mismatch decode
// ganda, canary PII/secret nol bocor log/error, audit
// nol 9/9.

var b24Now = time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)

func b24Str(s string) *string { return &s }

type fakeBatch24Store struct {
	err          error
	overviewErr  error
	overviewNext time.Time
	historyLimit int
	lastTabArgs  string
	liveErr      error
	liveNil      bool
	calls        map[string]int
}

func newFakeBatch24() *fakeBatch24Store {
	return &fakeBatch24Store{calls: map[string]int{}}
}
func (f *fakeBatch24Store) hit(name string) { f.calls[name]++ }

func (f *fakeBatch24Store) Overview24(_ context.Context,
	next time.Time) (wire.BillingOverview, error) {
	f.hit("overview")
	f.overviewNext = next
	if f.overviewErr != nil {
		return wire.BillingOverview{}, f.overviewErr
	}
	return wire.BillingOverview{
		Sync: wire.BillingSyncState{
			IntervalSeconds: 3600, NextRunAt: next.Unix(),
			Runs: []wire.BillingSyncRun{}},
		Rows: []wire.BillingRow{{
			CustomerID: "cust-sintetis", Name: "Pelanggan Sintetis",
			PPPoEUsername: "sintetis@runsnet.id", RouterID: "router-1",
			RouterName: "Router Sintetis", Status: "lunas",
			Match: "exact", InvoiceRef: b24Str("INV-SINTETIS"),
			BillingName: b24Str("sintetis")}},
		Unmatched: []wire.BillingUnmatched{},
	}, nil
}
func (f *fakeBatch24Store) History24(_ context.Context,
	limit, offset int) ([]wire.BillingSyncRun, int, error) {
	f.hit("history")
	f.historyLimit = limit
	return []wire.BillingSyncRun{}, 0, f.err
}
func (f *fakeBatch24Store) SyncState24(_ context.Context,
	nowSec int64) (store.SyncState24, error) {
	f.hit("sync")
	if f.err != nil {
		return store.SyncState24{}, f.err
	}
	errMsg := "gagal sintetis"
	return store.SyncState24{
		IntervalSeconds: 3600,
		NextRunAt:       (nowSec/3600+1)*3600 + 300,
		Runs: []store.SyncRunLoose24{
			{ID: "run-2", StartedAt: nowSec - 7200,
				FinishedAt: nowSec - 7190, Status: "failed",
				Error: &errMsg},
			{ID: "run-1", StartedAt: nowSec - 10800,
				FinishedAt: nowSec - 10790, Status: "success",
				Result: &wire.BillingSyncResult{
					Invoices: 3, Matched: 2, Unmatched: 1,
					WithoutInvoice: 1}},
		},
	}, nil
}
func (f *fakeBatch24Store) InvoiceWA24(_ context.Context,
	_ time.Time) (store.InvoiceWA24, error) {
	f.hit("invoice-wa")
	if f.err != nil {
		return store.InvoiceWA24{}, f.err
	}
	amount := store.Money24("123.4")
	return store.InvoiceWA24{
		Sent: []store.InvoiceWASent24{{
			InvoiceCode: "INV-SINTETIS", Kind: "reminder",
			Phone: "6281111111111", SentAt: "2026-12-20T01:00:00.000Z",
			CustName: b24Str("Pelanggan Sintetis"), Amount: &amount}},
		Pending: []store.InvoiceWAPending24{{
			InvoiceCode: "INV-SINTETIS-2", Kind: "paid",
			Phone: "6282222222222"}},
	}, nil
}
func (f *fakeBatch24Store) ListMismatches24() []store.MismatchRecord24 {
	f.hit("mismatches")
	notes := "catatan sintetis"
	return []store.MismatchRecord24{
		{MismatchKey: "kunci/sintetis", Action: "ignore",
			Notes: &notes, ResolvedBy: "Operator Sintetis",
			ResolvedAt: "2026-12-20T01:00:00.000Z"},
		{MismatchKey: "kunci-dua", Action: "manual_match",
			ResolvedBy: "Operator Sintetis",
			ResolvedAt: "2026-12-20T02:00:00.000Z"},
	}
}
func (f *fakeBatch24Store) GetMismatch24(key string) *store.MismatchRecord24 {
	f.hit("mismatch")
	for _, rec := range f.ListMismatches24() {
		if rec.MismatchKey == key {
			r := rec
			return &r
		}
	}
	return nil
}
func (f *fakeBatch24Store) RunsnetOverview24(_ context.Context,
	periode string) (store.RunsnetOverview24, error) {
	f.hit("overview-runsnet")
	f.lastTabArgs = "overview|" + periode
	if f.err != nil {
		return store.RunsnetOverview24{}, f.err
	}
	var out store.RunsnetOverview24
	out.AvailablePeriods = []string{"2026-12"}
	out.SelectedPeriod = "all"
	if periode != "" && periode != "all" {
		out.SelectedPeriod = periode
	}
	out.Customers.Total, out.Customers.Active = 3, 2
	out.Invoices.Total, out.Invoices.TotalAmount = 2, 373.4
	out.Invoices.UnpaidAmount = 123.4
	out.Invoices.UnpaidCount, out.Invoices.PaidCount = 1, 1
	out.Payments.Total, out.Payments.TotalPaid = 1, 250000
	out.DelinquentCustomersCount = 1
	return out, nil
}
func (f *fakeBatch24Store) RunsnetCustomers24(_ context.Context,
	limit, offset int, status string) ([]store.RunsnetCustomer24, error) {
	f.hit("customers")
	f.lastTabArgs = fmt.Sprintf("customers|%d|%d|%s", limit, offset, status)
	return []store.RunsnetCustomer24{{
		ID: "rc-1", CustID: "sintetis", Name: "Pelanggan Sintetis",
		Status: "Active", RawJSON: b24Str(`["sintetis"]`),
		IPAddress: b24Str("192.0.2.24"),
		SyncedAt:  "2026-12-20T01:00:00.000Z"}}, f.err
}
func (f *fakeBatch24Store) RunsnetInvoices24(_ context.Context,
	limit, offset int, periode, status string) ([]store.RunsnetInvoice24, error) {
	f.hit("invoices")
	f.lastTabArgs = fmt.Sprintf("invoices|%d|%d|%s|%s",
		limit, offset, periode, status)
	return []store.RunsnetInvoice24{{
		ID: "ri-1", InvoiceCode: "INV-SINTETIS", CustID: "sintetis",
		CustName: "Pelanggan Sintetis", Periode: b24Str("2026-12-01"),
		Amount:          store.Money24("123.4"),
		RemainingAmount: store.Money24("123.4"),
		Status:          "unpaid", SyncedAt: "2026-12-20T01:00:00.000Z"}}, f.err
}
func (f *fakeBatch24Store) RunsnetPayments24(_ context.Context,
	limit, offset int, periode string) ([]store.RunsnetPayment24, error) {
	f.hit("payments")
	f.lastTabArgs = fmt.Sprintf("payments|%d|%d|%s", limit, offset, periode)
	return []store.RunsnetPayment24{{
		ID: "rp-1", PaymentCode: "PAY-SINTETIS",
		InvoiceCode: b24Str("INV-SINTETIS"), CustID: "sintetis",
		CustName: "Pelanggan Sintetis", PayDate: b24Str("2026-12-19"),
		Amount:   store.Money24("250000"),
		SyncedAt: "2026-12-20T01:00:00.000Z"}}, f.err
}
func (f *fakeBatch24Store) RunsnetDelinquent24(_ context.Context,
	periode string) ([]store.Delinquent24, error) {
	f.hit("delinquent")
	f.lastTabArgs = "delinquent|" + periode
	return []store.Delinquent24{{
		CustID: "sintetis", CustName: "Pelanggan Sintetis",
		Status: "Active", UnpaidCount: 1, TotalDebt: 123.4,
		OldestDueDate: b24Str("2026-12-25"),
		Invoices: []store.DelinquentInvoice24{{
			InvoiceCode:     "INV-SINTETIS",
			Amount:          store.Money24("123.4"),
			RemainingAmount: store.Money24("123.4")}}}}, f.err
}
func (f *fakeBatch24Store) RunsnetDetail24(_ context.Context,
	custID string) (store.RunsnetDetail24, error) {
	f.hit("detail")
	f.lastTabArgs = "detail|" + custID
	if f.err != nil {
		return store.RunsnetDetail24{}, f.err
	}
	if custID != "sintetis" {
		return store.RunsnetDetail24{
			Invoices: []store.RunsnetInvoice24{},
			Payments: []store.RunsnetPayment24{}}, nil
	}
	cust := store.RunsnetCustomer24{
		ID: "rc-1", CustID: "sintetis", Name: "Pelanggan Sintetis",
		Status: "Active", SyncedAt: "2026-12-20T01:00:00.000Z"}
	return store.RunsnetDetail24{
		Customer: &cust,
		Invoices: []store.RunsnetInvoice24{},
		Payments: []store.RunsnetPayment24{}}, nil
}
func (f *fakeBatch24Store) RunsnetLive24(_ context.Context,
	custID string) (*store.RunsnetLive24, error) {
	f.hit("live")
	f.lastTabArgs = "live|" + custID
	if f.liveErr != nil {
		return nil, f.liveErr
	}
	if f.liveNil || custID != "sintetis" {
		return nil, nil
	}
	return &store.RunsnetLive24{
		IPAddress:     b24Str("192.0.2.24"),
		MacAddress:    b24Str("AA:BB:CC:DD:EE:FF"),
		StatusLayanan: b24Str("Aktif")}, nil
}
func (f *fakeBatch24Store) RunsnetLogs24(_ context.Context) ([]store.SyncLog24, error) {
	f.hit("logs")
	return []store.SyncLog24{{
		ID: "log-1", Status: "success", CustomersCount: 3,
		InvoicesCount: 2, PaymentsCount: 1,
		StartedAt:   "2026-12-20T01:00:00.000Z",
		CompletedAt: b24Str("2026-12-20T01:01:00.000Z")}}, f.err
}
func (f *fakeBatch24Store) RunsnetSettings24(_ context.Context) (store.RunsnetSettings24, error) {
	f.hit("settings")
	if f.err != nil {
		return store.RunsnetSettings24{}, f.err
	}
	return store.RunsnetSettings24{
		Source: "database", URL: "https://runsnet.example.test",
		Username: "akun-sintetis@example.test", Target: "TARGET-SINTETIS",
		HasPassword: true,
		UpdatedAt:   b24Str("2026-12-20T01:00:00.000Z")}, nil
}

type fakeBilling24 struct {
	err      error
	overview wire.BillingOverview
	runs     []wire.BillingSyncRun
	total    int
	calls    int
}

func (f *fakeBilling24) Overview(_ context.Context,
	next time.Time) (wire.BillingOverview, error) {
	f.calls++
	if f.err != nil {
		return wire.BillingOverview{}, f.err
	}
	ov := f.overview
	ov.Sync.NextRunAt = next.Unix()
	return ov, nil
}
func (f *fakeBilling24) SyncState(_ context.Context,
	_ time.Time) (wire.BillingSyncState, error) {
	return wire.BillingSyncState{}, f.err
}
func (f *fakeBilling24) Runs(_ context.Context,
	_, _ int) ([]wire.BillingSyncRun, int, error) {
	f.calls++
	return f.runs, f.total, f.err
}

type b24Fixture struct {
	handler  http.Handler
	store    *fakeBatch24Store
	billing  *fakeBilling24
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB24Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string, withBilling bool) *b24Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch24()
	billing := &fakeBilling24{
		overview: wire.BillingOverview{
			Sync: wire.BillingSyncState{
				IntervalSeconds: 3600, Runs: []wire.BillingSyncRun{}},
			Rows: []wire.BillingRow{}, Unmatched: []wire.BillingUnmatched{}},
		runs: []wire.BillingSyncRun{{
			ID: "run-live", StartedAt: b24Now.Unix() - 3600,
			FinishedAt: b24Now.Unix() - 3590, Status: "success",
			Result: &wire.BillingSyncResult{}}},
		total: 1,
	}
	buf := &bytes.Buffer{}
	if env == nil {
		env = map[string]string{"DASHBOARD_DATA": "live"}
	}
	opts := Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch24: fake,
		Now:            func() time.Time { return b24Now },
		NetworkReadEnv: func(k string) string { return env[k] },
	}
	if withBilling {
		opts.Billing = billing
		opts.BillingNextRun = func(now time.Time) time.Time {
			return now.Add(17 * time.Minute)
		}
	}
	return &b24Fixture{NewHandler(opts), fake, billing, recorder, buf}
}

func (f *b24Fixture) do(method, target, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}
func (f *b24Fixture) session(method, target, uid string) *httptest.ResponseRecorder {
	return f.do(method, target, sessionJWT(uid))
}

var b24Endpoints = []struct {
	target string
	perm   bool
}{
	{"/api/billing", false},
	{"/api/billing/history", false},
	{"/api/billing/sync", false},
	{"/api/billing/invoice-wa", true},
	{"/api/billing/mismatches", false},
	{"/api/billing/mismatches/kunci-dua", false},
	{"/api/billing/runsnet", false},
	{"/api/billing/runsnet/logs", false},
	{"/api/billing/runsnet/settings", true},
}

func TestBatch24GuardMatrix9(t *testing.T) {
	f := newB24Fixture(t, batch8GuardStore(), nil, true)
	for _, ep := range b24Endpoints {
		if rec := f.do("GET", ep.target, ""); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", ep.target, rec.Code)
		}
		if rec := f.session("GET", ep.target, "admin-1"); rec.Code != 200 {
			t.Errorf("admin %s = %d %s, want 200", ep.target, rec.Code, rec.Body)
		} else if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("cache-control %s", ep.target)
		}
		rec := f.session("GET", ep.target, "user-1")
		if ep.perm {
			if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" {
				t.Errorf("user perm %s = %d %s, want 403 FORBIDDEN",
					ep.target, rec.Code, code)
			}
		} else if rec.Code != 200 {
			t.Errorf("user sesi %s = %d %s, want 200 (Q1)",
				ep.target, rec.Code, rec.Body)
		}
	}
	// customer-live sesi-saja juga (Q1/Q8).
	if rec := f.session("GET",
		"/api/billing/runsnet?tab=customer-live&custId=sintetis",
		"user-1"); rec.Code != 200 {
		t.Errorf("user live = %d %s", rec.Code, rec.Body)
	}
	// Origin asing bebas untuk GET cookie.
	req := httptest.NewRequest("GET", "/api/billing", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("origin GET = %d, want 200", rec.Code)
	}
	// Audit nol 9/9 persis legacy (Q5).
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit = %d, want 0", len(f.recorder.entries))
	}
	// Api-key read pemilik admin lolos 9/9 + live.
	keyStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f = newB24Fixture(t, keyStore, nil, true)
	for _, ep := range b24Endpoints {
		if rec := f.do("GET", ep.target, token); rec.Code != 200 {
			t.Errorf("key read admin %s = %d %s", ep.target, rec.Code, rec.Body)
		}
	}
	if rec := f.do("GET",
		"/api/billing/runsnet?tab=customer-live&custId=sintetis",
		token); rec.Code != 200 {
		t.Errorf("key read live = %d %s", rec.Code, rec.Body)
	}
	// Api-key read pemilik user: perm 2 = 403, lain 200.
	keyStore, token = apiKeyStore("read", rolePtr("user"), nil)
	f = newB24Fixture(t, keyStore, nil, true)
	for _, ep := range b24Endpoints {
		rec := f.do("GET", ep.target, token)
		want := 200
		if ep.perm {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("key read user %s = %d, want %d", ep.target, rec.Code, want)
		}
	}
	// Stub method Batch 25 tetap 405 di Go.
	for _, tc := range []struct{ method, target string }{
		{"POST", "/api/billing/sync"},
		{"POST", "/api/billing/mismatches"},
		{"PATCH", "/api/billing/mismatches/kunci-dua"},
		{"DELETE", "/api/billing/mismatches/kunci-dua"},
		{"PUT", "/api/billing/runsnet/settings"},
		{"POST", "/api/billing"},
	} {
		if rec := f.session(tc.method, tc.target, "admin-1"); rec.Code != 405 {
			t.Errorf("stub %s %s = %d, want 405", tc.method, tc.target, rec.Code)
		}
	}
}

func TestBatch24BillingReadFallbackMock(t *testing.T) {
	// Live scheduler menang, source live di luar + sync.
	f := newB24Fixture(t, batch8GuardStore(), nil, true)
	rec := f.session("GET", "/api/billing", "user-1")
	var ov overviewResponse24
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil ||
		ov.Source != "live" || ov.Sync.Source != "live" ||
		ov.Sync.NextRunAt != b24Now.Add(17*time.Minute).Unix() {
		t.Fatalf("overview live = %s err=%v", rec.Body, err)
	}
	// Billing gagal -> DB fallback source live rumus menit-5.
	f.billing.err = errors.New("scheduler sintetis mati")
	rec = f.session("GET", "/api/billing", "user-1")
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil ||
		ov.Source != "live" || len(ov.Rows) != 1 ||
		ov.Sync.NextRunAt != formulaNext24(b24Now.Unix()).Unix() {
		t.Fatalf("overview fallback = %s", rec.Body)
	}
	// DB pun gagal -> mock rows kosong 24 run success.
	f.store.overviewErr = errors.New("db sintetis mati CANARY24")
	rec = f.session("GET", "/api/billing", "user-1")
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil ||
		ov.Source != "mock" || len(ov.Rows) != 0 ||
		len(ov.Sync.Runs) != 24 ||
		ov.Sync.Runs[0].Status != "success" ||
		ov.Sync.Runs[0].FinishedAt-ov.Sync.Runs[0].StartedAt != 4 {
		t.Fatalf("overview mock = %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "CANARY24") ||
		strings.Contains(f.logBuf.String(), "CANARY24") {
		t.Errorf("canary error bocor body/log")
	}
	// Demo tetap membaca DB lebih dulu, billing tak dipanggil.
	f = newB24Fixture(t, batch8GuardStore(),
		map[string]string{"DASHBOARD_DATA": "demo"}, true)
	rec = f.session("GET", "/api/billing", "user-1")
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil ||
		ov.Source != "live" || len(ov.Rows) != 1 || f.billing.calls != 0 {
		t.Fatalf("overview demo = %s calls=%d", rec.Body, f.billing.calls)
	}
	// History live + validasi persis.
	f = newB24Fixture(t, batch8GuardStore(), nil, true)
	rec = f.session("GET", "/api/billing/history?limit=007&offset=0", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source":"live"`) ||
		!strings.Contains(rec.Body.String(), `"limit":7`) {
		t.Fatalf("history live = %d %s", rec.Code, rec.Body)
	}
	for _, target := range []string{
		"/api/billing/history?limit=0",
		"/api/billing/history?limit=101",
		"/api/billing/history?limit=abc",
		"/api/billing/history?limit=%205",
		"/api/billing/history?limit=5.0",
		"/api/billing/history?offset=-1",
		"/api/billing/history?offset=1000001",
	} {
		rec = f.session("GET", target, "user-1")
		code, msg := errorCode(t, rec)
		if rec.Code != 400 || code != "INVALID_REQUEST" ||
			msg != "limit harus 1-100 dan offset bilangan bulat >= 0." {
			t.Errorf("history %s = %d %s %q", target, rec.Code, code, msg)
		}
	}
	// Duplikat pertama menang; kosong = default.
	rec = f.session("GET", "/api/billing/history?limit=5&limit=abc", "user-1")
	if rec.Code != 200 {
		t.Errorf("history duplikat = %d %s", rec.Code, rec.Body)
	}
	// Tanpa billing: mock langsung total 24, offset>=24 kosong.
	f = newB24Fixture(t, batch8GuardStore(), nil, false)
	rec = f.session("GET", "/api/billing/history?limit=2&offset=23", "user-1")
	var hist struct {
		Data   []wire.BillingSyncRun `json:"data"`
		Total  int                   `json:"total"`
		Source string                `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil ||
		hist.Source != "mock" || hist.Total != 24 || len(hist.Data) != 1 {
		t.Fatalf("history mock = %s", rec.Body)
	}
	rec = f.session("GET", "/api/billing/history?offset=24", "user-1")
	if err := json.Unmarshal(rec.Body.Bytes(), &hist); err != nil ||
		len(hist.Data) != 0 {
		t.Fatalf("history mock offset24 = %s", rec.Body)
	}
	// Sync selalu live; error DB 500 generik tanpa bocor.
	rec = f.session("GET", "/api/billing/sync", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source":"live"`) ||
		!strings.Contains(rec.Body.String(), `"error":"gagal sintetis"`) {
		t.Fatalf("sync = %d %s", rec.Code, rec.Body)
	}
	f.store.err = errors.New("db CANARY24")
	rec = f.session("GET", "/api/billing/sync", "user-1")
	if code, _ := errorCode(t, rec); rec.Code != 500 ||
		code != "INTERNAL_ERROR" ||
		strings.Contains(rec.Body.String(), "CANARY24") {
		t.Errorf("sync err = %d %s", rec.Code, rec.Body)
	}
	// Logs grup billing-read.
	f.store.err = nil
	rec = f.session("GET", "/api/billing/runsnet/logs", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"customersCount":3`) {
		t.Errorf("logs = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch24InvoiceWaSettingsMismatch(t *testing.T) {
	f := newB24Fixture(t, batch8GuardStore(), nil, true)
	rec := f.session("GET", "/api/billing/invoice-wa", "admin-1")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"amount":123.4`) ||
		strings.Contains(body, "123.40") ||
		!strings.Contains(body, `"phone":"6281111111111"`) ||
		strings.Contains(body, "caption") {
		t.Fatalf("invoice-wa = %d %s", rec.Code, body)
	}
	rec = f.session("GET", "/api/billing/runsnet/settings", "admin-1")
	body = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"hasPassword":true`) ||
		strings.Contains(strings.ToLower(body), "passwordenc") ||
		strings.Contains(body, "CANARY") {
		t.Fatalf("settings = %d %s", rec.Code, body)
	}
	// Mismatches list/detail/null/decode ganda.
	rec = f.session("GET", "/api/billing/mismatches", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
		!strings.Contains(rec.Body.String(), "kunci/sintetis") {
		t.Fatalf("mismatches = %s", rec.Body)
	}
	rec = f.session("GET", "/api/billing/mismatches/tidak-ada", "user-1")
	if rec.Code != 200 || rec.Body.String() != `{"ok":true,"data":null}` {
		t.Fatalf("mismatch null = %d %s", rec.Code, rec.Body)
	}
	// %252F -> Next key %2F -> Go decode kedua -> kunci/sintetis.
	rec = f.session("GET", "/api/billing/mismatches/kunci%252Fsintetis", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "kunci/sintetis") {
		t.Fatalf("mismatch decode ganda = %d %s", rec.Code, rec.Body)
	}
	// Persen rusak: guard dulu (anon 401 deviasi Q6), admin 500 generik.
	if rec = f.do("GET", "/api/billing/mismatches/%25zz", ""); rec.Code != 401 {
		t.Errorf("mismatch rusak anon = %d, want 401", rec.Code)
	}
	rec = f.session("GET", "/api/billing/mismatches/%25zz", "admin-1")
	if code, _ := errorCode(t, rec); rec.Code != 500 || code != "INTERNAL_ERROR" {
		t.Errorf("mismatch rusak = %d %s", rec.Code, rec.Body)
	}
	// P2-6 canary key polos + ter-encode: log akses Go
	// wajib templat {key}. Tes lama hanya memeriksa
	// bentuk ter-decode ganda "kunci/sintetis" padahal
	// log memuat "kunci%2Fsintetis", jadi lolos palsu.
	for _, target := range []string{
		"/api/billing/mismatches/CANARYKEY24POLOS",
		"/api/billing/mismatches/%43ANARYKEY24ENCODED",
		"/api/billing/mismatches/CANARYKEY24%2Fencoded",
		"/api/billing/mismatches/CANARYKEY24%252Fencoded",
	} {
		f.session("GET", target, "user-1")
	}
	for in, want := range map[string]string{
		"/api/billing/mismatches":                  "/api/billing/mismatches",
		"/api/billing/mismatches/CANARYKEY24":      "/api/billing/mismatches/{key}",
		"/api/billing/mismatches/kunci/sintetis":   "/api/billing/mismatches/{key}",
		"/api/billing/mismatches/kunci%2Fsintetis": "/api/billing/mismatches/{key}",
	} {
		if got := logPath(in); got != want {
			t.Errorf("logPath(%q) = %q, want %q", in, got, want)
		}
	}
	logText := f.logBuf.String()
	if !strings.Contains(logText, "/api/billing/mismatches/{key}") {
		t.Errorf("log mismatch tanpa templat {key}: %s", logText)
	}
	for _, canary := range []string{
		"CANARYKEY24", "kunci/sintetis", "kunci%2Fsintetis",
		"tidak-ada",
	} {
		if strings.Contains(logText, canary) {
			t.Errorf("key mismatch %q bocor log: %s", canary, logText)
		}
	}
}

func TestBatch24RunsnetTabsLive(t *testing.T) {
	f := newB24Fixture(t, batch8GuardStore(), nil, true)
	cases := []struct{ target, want string }{
		{"/api/billing/runsnet", `"selectedPeriod":"all"`},
		{"/api/billing/runsnet?tab=tidak-kenal&periode=2026-12", `"selectedPeriod":"2026-12"`},
		{"/api/billing/runsnet?tab=customers&status=Active", `"rawJson"`},
		{"/api/billing/runsnet?tab=invoices&periode=2026-12&status=unpaid", `"amount":123.4`},
		{"/api/billing/runsnet?tab=payments&periode=2026-12", `"paymentCode":"PAY-SINTETIS"`},
		{"/api/billing/runsnet?tab=delinquent", `"totalDebt":123.4`},
		{"/api/billing/runsnet?tab=customer-detail&custId=sintetis", `"customer":{`},
		{"/api/billing/runsnet?tab=customer-detail&custId=asing", `"customer":null`},
		{"/api/billing/runsnet?tab=customer-live&custId=sintetis", `"ipAddress":"192.0.2.24"`},
		{"/api/billing/runsnet?tab=customer-live&custId=asing", `"data":null`},
	}
	for _, tc := range cases {
		rec := f.session("GET", tc.target, "user-1")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
			!strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s = %d %s, want %s", tc.target, rec.Code, rec.Body, tc.want)
		}
		if strings.Contains(rec.Body.String(), `"phone"`) &&
			strings.Contains(tc.target, "customers") {
			t.Errorf("phone bocor customers: %s", rec.Body)
		}
	}
	// custId kosong detail/live 400 persis.
	for _, tab := range []string{"customer-detail", "customer-live"} {
		rec := f.session("GET", "/api/billing/runsnet?tab="+tab, "user-1")
		if rec.Code != 400 ||
			rec.Body.String() != `{"ok":false,"error":"Parameter custId diperlukan"}` {
			t.Errorf("%s custId kosong = %d %s", tab, rec.Code, rec.Body)
		}
	}
	// Limit longgar: 0 lolos, 1e9 clamp 5000, spasi 0.
	for target, wantArgs := range map[string]string{
		"/api/billing/runsnet?tab=customers&limit=0":      "customers|0|0|",
		"/api/billing/runsnet?tab=customers&limit=1e9":    "customers|5000|0|",
		"/api/billing/runsnet?tab=customers&limit=%20":    "customers|0|0|",
		"/api/billing/runsnet?tab=customers&offset=-5":    "customers|100|0|",
		"/api/billing/runsnet?tab=customers&tab=invoices": "customers|100|0|",
		"/api/billing/runsnet?tab=invoices&status=Active": "invoices|100|0||Active",
	} {
		rec := f.session("GET", target, "user-1")
		if rec.Code != 200 || f.store.lastTabArgs != wantArgs {
			t.Errorf("%s = %d args=%q want %q", target, rec.Code,
				f.store.lastTabArgs, wantArgs)
		}
	}
	// Limit NaN/negatif = tanpa limit, offset NaN = 0
	// (semantik Drizzle legacy terbukti korpus gerbang).
	for target, wantArgs := range map[string]string{
		"/api/billing/runsnet?tab=customers&limit=abc":  "customers|2147483647|0|",
		"/api/billing/runsnet?tab=customers&limit=-1":   "customers|2147483647|0|",
		"/api/billing/runsnet?tab=customers&limit=-0.5": "customers|2147483647|0|",
		"/api/billing/runsnet?tab=invoices&offset=abc":  "invoices|100|0||",
		"/api/billing/runsnet?tab=customers&offset=NaN": "customers|100|0|",
	} {
		rec := f.session("GET", target, "user-1")
		if rec.Code != 200 || f.store.lastTabArgs != wantArgs {
			t.Errorf("%s = %d args=%q want %q", target, rec.Code,
				f.store.lastTabArgs, wantArgs)
		}
	}
	// Limit desimal positif 500 bentuk runsnet generik.
	for _, target := range []string{
		"/api/billing/runsnet?tab=customers&limit=1.5",
		"/api/billing/runsnet?tab=customers&offset=1.5",
		"/api/billing/runsnet?tab=customers&offset=Infinity",
	} {
		rec := f.session("GET", target, "user-1")
		if rec.Code != 500 ||
			rec.Body.String() != `{"ok":false,"error":"Something went wrong. Try again."}` {
			t.Errorf("%s = %d %s", target, rec.Code, rec.Body)
		}
	}
	// Limit rusak di tab overview diabaikan persis legacy.
	if rec := f.session("GET",
		"/api/billing/runsnet?tab=overview&limit=abc", "user-1"); rec.Code != 200 {
		t.Errorf("overview limit abc = %d", rec.Code)
	}
	// Error DB runsnet generik, pesan mentah tidak bocor.
	f.store.err = errors.New("relation CANARY24 does not exist")
	rec := f.session("GET", "/api/billing/runsnet", "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "CANARY24") ||
		strings.Contains(f.logBuf.String(), "CANARY24") {
		t.Errorf("runsnet err = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
	f.store.err = nil
	// Live custId invalid 500 pesan domain persis.
	f.store.liveErr = store.ErrInvalidCustID24
	rec = f.session("GET",
		"/api/billing/runsnet?tab=customer-live&custId=ada%20spasi", "user-1")
	if rec.Code != 500 ||
		rec.Body.String() != `{"ok":false,"error":"ID pelanggan tidak valid."}` {
		t.Errorf("live invalid = %d %s", rec.Code, rec.Body)
	}
	// Live upstream aman diteruskan tanpa sentinel:
	// allowlist persis config/login/rfetch (P2-6).
	for _, safe := range []string{
		"konfigurasi RunsNet belum lengkap",
		"Gagal mendapatkan session login dari RunsNet",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(fetch failed). Periksa koneksi internet server.",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(TimeoutError). Periksa koneksi internet server.",
	} {
		f.store.liveErr = fmt.Errorf("%w: %s",
			store.ErrLiveUpstream24, safe)
		rec = f.session("GET",
			"/api/billing/runsnet?tab=customer-live&custId=sintetis",
			"user-1")
		want := `{"ok":false,"error":"` + safe + `"}`
		if rec.Code != 500 || rec.Body.String() != want {
			t.Errorf("live aman %q = %d %s, want %s",
				safe, rec.Code, rec.Body, want)
		}
	}
	// P2-6 canary DB/dekripsi/near-miss tidak bocor ke
	// pemanggil sesi-saja maupun log; bentuk generik
	// {ok:false,error} legacy, log hanya kelas error.
	for _, canary := range []string{
		"pq: CANARY24-DB billing_credentials host=db-sintetis",
		"DEVICE_SECRET kosong CANARY24-DEKRIPSI",
		"kata sandi terenkripsi tidak valid CANARY24-CIPHER",
		"konfigurasi RunsNet belum lengkap CANARY24-SUFFIX",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(CANARY24-CAUSE). Periksa koneksi internet server.",
		"context deadline exceeded CANARY24-CTX",
	} {
		f.store.liveErr = fmt.Errorf("%w: %s",
			store.ErrLiveUpstream24, canary)
		rec = f.session("GET",
			"/api/billing/runsnet?tab=customer-live&custId=sintetis",
			"user-1")
		if rec.Code != 500 || rec.Body.String() !=
			`{"ok":false,"error":"Something went wrong. Try again."}` {
			t.Errorf("live canary %q = %d %s, want generik",
				canary, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "CANARY24") ||
			strings.Contains(f.logBuf.String(), "CANARY24") {
			t.Errorf("canary live bocor body/log: %s / %s",
				rec.Body, f.logBuf)
		}
	}
	if !strings.Contains(f.logBuf.String(), "errorClass") {
		t.Errorf("log live tanpa kelas error: %s", f.logBuf)
	}
}
