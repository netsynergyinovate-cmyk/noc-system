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

	"noc-isp/backend/internal/store"
)

// Batch 28 handler bot baca 14 GET: matriks guard
// cpe vs billing (user 403 semua, admin 200, api-key
// read pemilik admin boleh GET, api-key read pemilik
// user 403, anonim/api-key invalid 401, 403 mendahului
// 422), validasi zod persis (reminder/image regex,
// phones null/min/max, receipts coerce, recipients
// union strict + duplikat terakhir, report enum,
// search min/max), shaping (image PNG + 404 bentuk
// beda, CSV header, settings null), stub 405 mutasi
// file campuran, audit nol, canary PII nol bocor log.
// Store mock saja.

type fakeBatch28Store struct {
	calls       map[string]int
	reminder    *store.Reminder28
	phones      *store.Phones28
	imageFound  bool
	limit       int
	offset      int
	routerID    *string
	odp         *string
	reportRange string
	searchQ     string
	err         error
}

func newFakeBatch28() *fakeBatch28Store {
	return &fakeBatch28Store{
		calls:      map[string]int{},
		reminder:   &store.Reminder28{InvoiceCode: "INV-B28-1", Phone: "6281200000001", Caption: "caption sintetis"},
		phones:     &store.Phones28{Name: "Sintetis", Phones: []store.BotPhone28{{Phone: "6281200000001", Role: "primary"}}},
		imageFound: true,
	}
}

func (f *fakeBatch28Store) hit(name string) { f.calls[name]++ }

func (f *fakeBatch28Store) Chats28(context.Context) ([]store.Chat28, error) {
	f.hit("chats")
	name := "Sintetis"
	return []store.Chat28{{Phone: "6281200000001", Name: &name,
		Last:    json.RawMessage(`{"r":"u","t":"halo sintetis","at":"2026-12-20T00:00:00.000Z"}`),
		Waiting: true}}, f.err
}
func (f *fakeBatch28Store) Reminder28(_ context.Context, code string) (*store.Reminder28, error) {
	f.hit("reminder")
	return f.reminder, f.err
}
func (f *fakeBatch28Store) InvoiceImage28(context.Context, string) ([]byte, bool, error) {
	f.hit("image")
	return []byte("\x89PNG sintetis"), f.imageFound, f.err
}
func (f *fakeBatch28Store) Notices28(context.Context) ([]store.Notice28, error) {
	f.hit("notices")
	return []store.Notice28{}, f.err
}
func (f *fakeBatch28Store) Outbox28(context.Context) ([]store.Outbox28, error) {
	f.hit("outbox")
	return []store.Outbox28{}, f.err
}
func (f *fakeBatch28Store) OutboxStats28(context.Context) (store.OutboxStats28, error) {
	f.hit("stats")
	var out store.OutboxStats28
	out.Failed = []store.OutboxFailed28{}
	return out, f.err
}
func (f *fakeBatch28Store) Phones28(context.Context, string) (*store.Phones28, error) {
	f.hit("phones")
	return f.phones, f.err
}
func (f *fakeBatch28Store) Candidates28(context.Context) ([]store.Candidate28, error) {
	f.hit("candidates")
	return []store.Candidate28{}, f.err
}
func (f *fakeBatch28Store) Receipts28(_ context.Context, limit, offset int) ([]store.Receipt28, error) {
	f.hit("receipts")
	f.limit, f.offset = limit, offset
	return []store.Receipt28{}, f.err
}
func (f *fakeBatch28Store) Recipients28(_ context.Context, routerID, odp *string) ([]store.Recipient28, error) {
	f.hit("recipients")
	f.routerID, f.odp = routerID, odp
	return []store.Recipient28{}, f.err
}
func (f *fakeBatch28Store) Report28(_ context.Context, rangeName string) (store.Report28, error) {
	f.hit("report")
	f.reportRange = rangeName
	var out store.Report28
	out.Range = rangeName
	out.FromDay, out.LastDay = "2026-12-19", "2026-12-19"
	out.Kasir.Total, out.RunsnetPayments.Total, out.Unpaid.Total = "0", "0", "0"
	return out, f.err
}
func (f *fakeBatch28Store) ReportCSV28(_ context.Context, rangeName string) (string, string, error) {
	f.hit("reportCsv")
	f.reportRange = rangeName
	return "pembayaran-2026-12-19_2026-12-19.csv",
		"tanggal,kode_bayar,invoice,id_pelanggan,nama,nominal,metode\n", f.err
}
func (f *fakeBatch28Store) Search28(_ context.Context, q string) (store.Search28, error) {
	f.hit("search")
	f.searchQ = q
	return store.Search28{Customers: []store.SearchCustomer28{},
		Receipts: []store.SearchReceipt28{}}, f.err
}
func (f *fakeBatch28Store) Sessions28(context.Context) ([]store.PausedSession28, error) {
	f.hit("sessions")
	return []store.PausedSession28{}, f.err
}
func (f *fakeBatch28Store) BotSettings28(context.Context) (store.BotSettings28, error) {
	f.hit("settings")
	eight, twenty := 8.0, 20.0
	return store.BotSettings28{Brand: "Sintetis",
		SendHours: [2]*float64{&eight, &twenty}}, f.err
}

type b28Fixture struct {
	handler  http.Handler
	store    *fakeBatch28Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB28Fixture(t *testing.T, guardStore *fakeGuardStore) *b28Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch28()
	buf := &bytes.Buffer{}
	opts := Options{Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard: guard, Batch28: fake}
	return &b28Fixture{NewHandler(opts), fake, recorder, buf}
}

func (f *b28Fixture) do(method, target, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var b28Endpoints = []string{
	"/api/bot/chats",
	"/api/bot/customers/cust-b28/reminder",
	"/api/bot/invoices/INV-B28-1/image",
	"/api/bot/invoices/notices",
	"/api/bot/outbox",
	"/api/bot/outbox/stats",
	"/api/bot/phones?code=cust-b28",
	"/api/bot/phones/candidates",
	"/api/bot/receipts",
	"/api/bot/recipients?odp=ODP-B28",
	"/api/bot/report",
	"/api/bot/search?q=sintetis",
	"/api/bot/sessions",
	"/api/bot/settings",
}

func TestBatch28GuardMatrix14(t *testing.T) {
	f := newB28Fixture(t, batch8GuardStore())
	for _, target := range b28Endpoints {
		if rec := f.do("GET", target, ""); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", target, rec.Code)
		}
		if rec := f.do("GET", target, sessionJWT("user-1")); rec.Code != 403 {
			t.Errorf("user %s = %d, want 403 body=%s", target, rec.Code, rec.Body)
		}
		if rec := f.do("GET", target, sessionJWT("admin-1")); rec.Code != 200 {
			t.Errorf("admin %s = %d, want 200 body=%s", target, rec.Code, rec.Body)
		}
	}
	// 403 mendahului 422: query rusak pemanggil user.
	if rec := f.do("GET", "/api/bot/search?q=a", sessionJWT("user-1")); rec.Code != 403 {
		t.Errorf("user query rusak = %d, want 403", rec.Code)
	}
	// Api-key read pemilik admin: GET boleh 14/14.
	guardStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f2 := newB28Fixture(t, guardStore)
	for _, target := range b28Endpoints {
		if rec := f2.do("GET", target, token); rec.Code != 200 {
			t.Errorf("api-key read admin %s = %d body=%s", target, rec.Code, rec.Body)
		}
	}
	// Api-key read pemilik user: permission ditolak.
	guardStore, token = apiKeyStore("read", rolePtr("user"), nil)
	f3 := newB28Fixture(t, guardStore)
	for _, target := range b28Endpoints {
		if rec := f3.do("GET", target, token); rec.Code != 403 {
			t.Errorf("api-key read user %s = %d, want 403", target, rec.Code)
		}
	}
	// Api-key invalid 401 walau cookie sah tidak ada.
	if rec := f.do("GET", "/api/bot/chats", "noc_invalidsintetis"); rec.Code != 401 ||
		!strings.Contains(rec.Body.String(), "INVALID_API_KEY") {
		t.Errorf("api-key invalid = %d %s", rec.Code, rec.Body)
	}
	if len(f.recorder.entries) != 0 || len(f2.recorder.entries) != 0 ||
		len(f3.recorder.entries) != 0 {
		t.Errorf("audit harus nol 14 GET")
	}
	// Stub 405 mutasi file campuran + method asing.
	for _, tc := range [][2]string{
		{"POST", "/api/bot/invoices/notices"},
		{"POST", "/api/bot/outbox"},
		{"POST", "/api/bot/phones"},
		{"DELETE", "/api/bot/phones"},
		{"POST", "/api/bot/receipts"},
		{"POST", "/api/bot/sessions"},
		{"PUT", "/api/bot/settings"},
		{"POST", "/api/bot/chats"},
	} {
		if rec := f.do(tc[0], tc[1], sessionJWT("admin-1")); rec.Code != 405 {
			t.Errorf("%s %s = %d, want 405", tc[0], tc[1], rec.Code)
		}
	}
}

func TestBatch28ValidationShaping(t *testing.T) {
	f := newB28Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	bad := []string{
		"/api/bot/customers/a%20b/reminder",
		"/api/bot/invoices/ab/image",
		"/api/bot/phones",
		"/api/bot/phones?code=a",
		"/api/bot/phones?code=" + strings.Repeat("x", 65),
		"/api/bot/receipts?limit=abc",
		"/api/bot/receipts?limit=1.5",
		"/api/bot/receipts?limit=",
		"/api/bot/receipts?limit=51",
		"/api/bot/receipts?offset=-1",
		"/api/bot/receipts?offset=100001",
		"/api/bot/recipients",
		"/api/bot/recipients?routerId=x",
		"/api/bot/recipients?odp=",
		"/api/bot/recipients?odp=a&extra=b",
		"/api/bot/recipients?odp=a&routerId=550e8400-e29b-41d4-a716-446655440000",
		"/api/bot/report?range=month",
		"/api/bot/report?format=xml",
		"/api/bot/search",
		"/api/bot/search?q=a",
		"/api/bot/search?q=" + strings.Repeat("x", 61),
	}
	for _, target := range bad {
		rec := f.do("GET", target, admin)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
			!strings.Contains(rec.Body.String(), "Check the supplied fields.") {
			t.Errorf("GET %s = %d %s, want 422 details", target, rec.Code, rec.Body)
		}
	}
	// Coerce sah: hex, nol depan, spasi, duplikat pertama.
	if rec := f.do("GET", "/api/bot/receipts?limit=0x10&offset=010", admin); rec.Code != 200 ||
		f.store.limit != 16 || f.store.offset != 10 {
		t.Errorf("coerce hex = %d limit=%d offset=%d", rec.Code, f.store.limit, f.store.offset)
	}
	if rec := f.do("GET", "/api/bot/receipts?limit=5&limit=abc", admin); rec.Code != 200 ||
		f.store.limit != 5 {
		t.Errorf("duplikat pertama = %d limit=%d", rec.Code, f.store.limit)
	}
	// Recipients duplikat: nilai terakhir menang.
	if rec := f.do("GET", "/api/bot/recipients?odp=lama&odp=baru", admin); rec.Code != 200 ||
		f.store.odp == nil || *f.store.odp != "baru" {
		t.Errorf("recipients duplikat = %d odp=%v", rec.Code, f.store.odp)
	}
	if rec := f.do("GET", "/api/bot/recipients?routerId=550e8400-e29b-41d4-a716-446655440000", admin); rec.Code != 200 ||
		f.store.routerID == nil {
		t.Errorf("recipients uuid = %d", rec.Code)
	}
	// Reminder 404/422 + phones 404 echo code.
	f.store.reminder = nil
	if rec := f.do("GET", "/api/bot/customers/cust-b28/reminder", admin); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "NO_UNPAID") {
		t.Errorf("reminder 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.reminder = &store.Reminder28{InvoiceCode: "INV-B28-1"}
	if rec := f.do("GET", "/api/bot/customers/cust-b28/reminder", admin); rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "NO_PHONE") {
		t.Errorf("reminder no phone = %d %s", rec.Code, rec.Body)
	}
	f.store.phones = nil
	if rec := f.do("GET", "/api/bot/phones?code=tidakada", admin); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "ID pelanggan tidakada tidak ditemukan") {
		t.Errorf("phones 404 = %d %s", rec.Code, rec.Body)
	}
	// Image PNG + header + 404 bentuk beda.
	rec := f.do("GET", "/api/bot/invoices/INV-B28-1/image?t=1", admin)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("image = %d headers=%v", rec.Code, rec.Header())
	}
	f.store.imageFound = false
	rec = f.do("GET", "/api/bot/invoices/INV-B28-1/image", admin)
	if rec.Code != 404 || rec.Body.String() !=
		`{"error":"not_found","message":"Invoice tidak ditemukan."}` {
		t.Errorf("image 404 = %d %s", rec.Code, rec.Body)
	}
	// Report CSV header + filename.
	rec = f.do("GET", "/api/bot/report?range=week&format=csv", admin)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "pembayaran-") ||
		f.store.reportRange != "week" {
		t.Errorf("csv = %d headers=%v range=%s", rec.Code, rec.Header(), f.store.reportRange)
	}
	// Chats bentuk dashboard persis.
	rec = f.do("GET", "/api/bot/chats", admin)
	if !strings.Contains(rec.Body.String(), `"waiting":true`) ||
		!strings.Contains(rec.Body.String(), `"last":{"r":"u"`) {
		t.Errorf("chats = %s", rec.Body)
	}
	// Error store generik + canary nol bocor log/respons.
	f.store.err = errors.New("canary-b28-rahasia")
	rec = f.do("GET", "/api/bot/customers/canaryb28/reminder", admin)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(f.logBuf.String(), "canary") {
		t.Errorf("500 canary = %d %s log=%s", rec.Code, rec.Body, f.logBuf)
	}
	if got := logPath("/api/bot/invoices/canaryb28/image"); got != "/api/bot/invoices/{code}/image" {
		t.Errorf("logPath image = %s", got)
	}
	if got := logPath("/api/bot/invoices/notices"); got != "/api/bot/invoices/notices" {
		t.Errorf("logPath notices = %s", got)
	}
}
