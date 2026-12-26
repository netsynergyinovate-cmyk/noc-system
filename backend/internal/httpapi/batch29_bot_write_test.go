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

	"noc-isp/backend/internal/store"
)

// Batch 29 handler bot mutasi 11 endpoint: matriks
// guard cpe 9 vs billing 2 (anon 401, user 403,
// admin sukses, api-key read ditolak READ_ONLY 11/11,
// api-key read-write admin sukses, invalid 401, 403
// mendahului 422/415), validasi zod persis (regex/
// enum/strict/discriminator/detail record/base64/
// uuid), shaping status/bungkus persis (201 audit/
// inbox/phones, 202 receipts, {ok}/{status}/{data}),
// 404/409 khas, retry+DELETE body diabaikan, stub
// 405 file mutasi-saja, audit fondasi nol (audit
// legacy di store), canary PII nol bocor log/respons.
// Store mock saja.

type fakeBatch29Store struct {
	calls    map[string]int
	err      error
	noticeOK bool
	outbox   *string
	add      store.AddPhoneResult29
	removed  bool
	receipt  *store.ResendReceipt29
	lastUser string
}

func newFakeBatch29() *fakeBatch29Store {
	sent := "sent"
	ref := "INV-B29-1"
	return &fakeBatch29Store{
		calls: map[string]int{}, noticeOK: true,
		outbox: &sent, removed: true,
		add: store.AddPhoneResult29{Found: true,
			Name: "Sintetis", OK: true, Role: "primary"},
		receipt: &store.ResendReceipt29{
			ID: "550e8400-e29b-41d4-a716-446655440001",
			To: "6281200000001", Ref: &ref,
			Status:    "pending",
			CreatedAt: "2026-12-20T03:00:00.000Z"},
	}
}

func (f *fakeBatch29Store) hit(n string) { f.calls[n]++ }

func (f *fakeBatch29Store) BotAudit29(_ context.Context,
	userID, _, _ string, _ any, _ bool) error {
	f.hit("audit")
	f.lastUser = userID
	return f.err
}
func (f *fakeBatch29Store) AppendHistory29(context.Context,
	string, string, bool) error {
	f.hit("history")
	return f.err
}
func (f *fakeBatch29Store) SaveInbox29(context.Context,
	store.InboxInput29) (int64, error) {
	f.hit("inbox")
	return 42, f.err
}
func (f *fakeBatch29Store) MarkNotice29(context.Context,
	string, string, string, string, bool) (bool, error) {
	f.hit("notices")
	return f.noticeOK, f.err
}
func (f *fakeBatch29Store) MarkOutbox29(context.Context,
	string, bool, *string) (*string, error) {
	f.hit("outbox")
	return f.outbox, f.err
}
func (f *fakeBatch29Store) RetryOutbox29(_ context.Context,
	userID string) (int, error) {
	f.hit("retry")
	f.lastUser = userID
	return 3, f.err
}
func (f *fakeBatch29Store) AddPhone29(context.Context,
	string, string) (store.AddPhoneResult29, error) {
	f.hit("phonesPost")
	return f.add, f.err
}
func (f *fakeBatch29Store) RemovePhone29(_ context.Context,
	_, userID string) (bool, error) {
	f.hit("phonesDelete")
	f.lastUser = userID
	return f.removed, f.err
}
func (f *fakeBatch29Store) ResendReceipt29(_ context.Context,
	_, userID string) (*store.ResendReceipt29, error) {
	f.hit("receipts")
	f.lastUser = userID
	return f.receipt, f.err
}
func (f *fakeBatch29Store) SetSessionPause29(_ context.Context,
	phone string, action string, _ string) (store.SessionPause29, error) {
	f.hit("sessions")
	out := store.SessionPause29{Phone: phone}
	if action == "pause" {
		iso := "2026-12-20T04:00:00.000Z"
		out.PausedUntil = &iso
	}
	return out, f.err
}
func (f *fakeBatch29Store) SetBotSetting29(context.Context,
	string, string, string, bool) (store.BotSettings28, error) {
	f.hit("settings")
	eight, twenty := 8.0, 20.0
	return store.BotSettings28{Brand: "Sintetis",
		SendHours: [2]*float64{&eight, &twenty}}, f.err
}

type b29Fixture struct {
	handler  http.Handler
	store    *fakeBatch29Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB29Fixture(t *testing.T,
	guardStore *fakeGuardStore) *b29Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch29()
	buf := &bytes.Buffer{}
	opts := Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch29: fake}
	return &b29Fixture{NewHandler(opts), fake, recorder, buf}
}

func (f *b29Fixture) do(method, target, auth,
	body string) *httptest.ResponseRecorder {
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
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	// Mutasi cookie wajib Origin persis guard fondasi.
	req.Header.Set("Origin", guardTestOrigin)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

type b29Case struct {
	method, target, body string
	status               int
	needle               string
}

var b29Cases = []b29Case{
	{"POST", "/api/bot/audit",
		`{"action":"tg_restart","target":"sintetis","detail":{"n":1}}`,
		201, `{"ok":true}`},
	{"POST", "/api/bot/history",
		`{"phone":"6281200000001","text":"halo sintetis"}`,
		200, `{"ok":true}`},
	{"POST", "/api/bot/inbox",
		`{"phone":"6281200000001","text":"","mediaBase64":"aGVsbG8="}`,
		201, `{"id":42}`},
	{"POST", "/api/bot/invoices/notices",
		`{"invoiceCode":"INV-B29-1","kind":"reminder","phone":"6281200000001","caption":"caption sintetis"}`,
		200, `{"ok":true}`},
	{"POST", "/api/bot/outbox",
		`{"id":"550e8400-e29b-41d4-a716-446655440000","ok":true}`,
		200, `{"status":"sent"}`},
	{"POST", "/api/bot/outbox/retry", "", 200,
		`{"data":{"count":3}}`},
	{"POST", "/api/bot/phones",
		`{"code":"cust-b29","phone":"6281200000001"}`,
		201, `{"data":{"name":"Sintetis","role":"primary"}}`},
	{"DELETE", "/api/bot/phones?phone=6281200000001", "",
		200, `{"ok":true}`},
	{"POST", "/api/bot/receipts", `{"code":"INV/B29-1"}`,
		202, `"status":"pending"`},
	{"POST", "/api/bot/sessions",
		`{"phone":"6281200000001","action":"pause"}`,
		200, `"pausedUntil":"2026-12-20T04:00:00.000Z"`},
	{"PUT", "/api/bot/settings",
		`{"key":"brand","value":" Sintetis "}`, 200,
		`{"data":{"brand":"Sintetis","sendHours":[8,20]}}`},
}

func TestBatch29GuardMatrix11(t *testing.T) {
	f := newB29Fixture(t, batch8GuardStore())
	for _, tc := range b29Cases {
		if rec := f.do(tc.method, tc.target, "", tc.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401",
				tc.method, tc.target, rec.Code)
		}
		if rec := f.do(tc.method, tc.target,
			sessionJWT("user-1"), tc.body); rec.Code != 403 {
			t.Errorf("user %s %s = %d, want 403 body=%s",
				tc.method, tc.target, rec.Code, rec.Body)
		}
		rec := f.do(tc.method, tc.target,
			sessionJWT("admin-1"), tc.body)
		if rec.Code != tc.status ||
			!strings.Contains(rec.Body.String(), tc.needle) {
			t.Errorf("admin %s %s = %d %s, want %d %s",
				tc.method, tc.target, rec.Code, rec.Body,
				tc.status, tc.needle)
		}
		if rec.Header().Get("Cache-Control") !=
			"private, no-store" {
			t.Errorf("cache %s = %q", tc.target,
				rec.Header().Get("Cache-Control"))
		}
	}
	// 403 mendahului 422/415: body rusak pemanggil user.
	if rec := f.do("POST", "/api/bot/history",
		sessionJWT("user-1"), "{rusak"); rec.Code != 403 {
		t.Errorf("user body rusak = %d, want 403", rec.Code)
	}
	// Api-key read pemilik admin: mutasi ditolak 11/11.
	guardStore, token := apiKeyStore("read",
		rolePtr("admin"), nil)
	f2 := newB29Fixture(t, guardStore)
	for _, tc := range b29Cases {
		rec := f2.do(tc.method, tc.target, token, tc.body)
		if rec.Code != 403 ||
			!strings.Contains(rec.Body.String(),
				"READ_ONLY_API_KEY") {
			t.Errorf("api-key read %s %s = %d %s",
				tc.method, tc.target, rec.Code, rec.Body)
		}
	}
	if len(f2.store.calls) != 0 {
		t.Errorf("api-key read menyentuh store: %v",
			f2.store.calls)
	}
	// Api-key read-write pemilik admin: sukses 11/11.
	guardStore, token = apiKeyStore("read-write",
		rolePtr("admin"), nil)
	f3 := newB29Fixture(t, guardStore)
	for _, tc := range b29Cases {
		if rec := f3.do(tc.method, tc.target, token,
			tc.body); rec.Code != tc.status {
			t.Errorf("api-key rw %s %s = %d %s",
				tc.method, tc.target, rec.Code, rec.Body)
		}
	}
	// Api-key invalid 401.
	if rec := f.do("POST", "/api/bot/audit",
		"noc_invalidsintetis", b29Cases[0].body); rec.Code != 401 ||
		!strings.Contains(rec.Body.String(), "INVALID_API_KEY") {
		t.Errorf("api-key invalid = %d %s", rec.Code, rec.Body)
	}
	// Audit fondasi nol: audit legacy di store saja.
	if len(f.recorder.entries) != 0 ||
		len(f3.recorder.entries) != 0 {
		t.Errorf("audit fondasi harus nol")
	}
	// Stub 405 file mutasi-saja.
	for _, tc := range [][2]string{
		{"GET", "/api/bot/audit"},
		{"GET", "/api/bot/history"},
		{"GET", "/api/bot/inbox"},
		{"GET", "/api/bot/outbox/retry"},
		{"PUT", "/api/bot/audit"},
	} {
		if rec := f.do(tc[0], tc[1],
			sessionJWT("admin-1"), ""); rec.Code != 405 {
			t.Errorf("%s %s = %d, want 405",
				tc[0], tc[1], rec.Code)
		}
	}
}

func TestBatch29ValidationShaping(t *testing.T) {
	f := newB29Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	bad := []struct{ method, target, body, needle string }{
		{"POST", "/api/bot/audit", `{}`, `"field":"action"`},
		{"POST", "/api/bot/audit",
			`{"action":"x","target":"  ","detail":{"a":{},"b":[1]},"extra":1}`,
			"Aksi tidak valid"},
		{"POST", "/api/bot/audit",
			`{"action":"tg_ok","target":"x","detail":[]}`,
			"expected record, received array"},
		{"POST", "/api/bot/history",
			`{"phone":"1","text":""}`, "Nomor tidak valid"},
		{"POST", "/api/bot/inbox",
			`{"phone":"6281200000001","text":"x","mediaBase64":"@@"}`,
			"Bukan base64"},
		{"POST", "/api/bot/invoices/notices",
			`{"invoiceCode":"!","kind":"x","phone":"1","caption":""}`,
			"Kode invoice tidak valid"},
		{"POST", "/api/bot/outbox",
			`{"id":"x","ok":"yes"}`, "Invalid UUID"},
		{"POST", "/api/bot/outbox", `{}`, `"field":"ok"`},
		{"POST", "/api/bot/phones",
			`{"code":" a ","phone":"1"}`, ">=2 characters"},
		{"DELETE", "/api/bot/phones", "", "received null"},
		{"DELETE", "/api/bot/phones?phone=abc", "",
			"Nomor tidak valid"},
		{"POST", "/api/bot/receipts", `{"code":""}`,
			"No. invoice tidak valid"},
		{"POST", "/api/bot/sessions",
			`{"phone":"6281200000001","action":"x"}`,
			`expected one of \"pause\"|\"resume\"`},
		{"PUT", "/api/bot/settings", `{}`,
			"Invalid discriminator value"},
		{"PUT", "/api/bot/settings",
			`{"key":"send_hours","value":"20-8"}`,
			"Jam mulai harus lebih kecil"},
		{"PUT", "/api/bot/settings",
			`{"key":"send_hours","value":"x"}`,
			"Format jam: mulai-selesai"},
		{"PUT", "/api/bot/settings",
			`{"key":"brand","value":"x","extra":1}`,
			`Unrecognized key: \"extra\"`},
		{"POST", "/api/bot/history", `[]`,
			"expected object, received array"},
		{"POST", "/api/bot/history", `null`,
			"expected object, received null"},
	}
	for _, tc := range bad {
		rec := f.do(tc.method, tc.target, admin, tc.body)
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(),
				"VALIDATION_ERROR") ||
			!strings.Contains(rec.Body.String(), tc.needle) {
			t.Errorf("%s %s %s = %d %s, want 422 %s",
				tc.method, tc.target, tc.body, rec.Code,
				rec.Body, tc.needle)
		}
	}
	// 415/400 readJson persis.
	req := httptest.NewRequest("POST", "/api/bot/history",
		strings.NewReader(`{"phone":"6281200000001","text":"x"}`))
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", guardTestOrigin)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 415 ||
		!strings.Contains(rec.Body.String(),
			"UNSUPPORTED_MEDIA_TYPE") {
		t.Errorf("415 = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/api/bot/history", admin,
		"{rusak"); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "INVALID_JSON") {
		t.Errorf("400 = %d %s", rec.Code, rec.Body)
	}
	// Cap 16 KiB grup kecil 413; query cap besar lolos
	// validasi (history teks 4000 sah di bawah cap).
	big := `{"phone":"6281200000001","action":"pause","x":"` +
		strings.Repeat("a", 17*1024) + `"}`
	if rec := f.do("POST", "/api/bot/sessions", admin,
		big); rec.Code != 413 {
		t.Errorf("cap sessions = %d %s", rec.Code, rec.Body)
	}
	// Retry + DELETE body apa pun diabaikan legacy.
	if rec := f.do("POST", "/api/bot/outbox/retry",
		admin, "bukan json"); rec.Code != 200 {
		t.Errorf("retry body abaikan = %d %s",
			rec.Code, rec.Body)
	}
	if rec := f.do("DELETE",
		"/api/bot/phones?phone=6281200000001&extra=1",
		admin, "bukan json"); rec.Code != 200 {
		t.Errorf("delete body abaikan = %d %s",
			rec.Code, rec.Body)
	}
	// Notices replay ok:false 200.
	f.store.noticeOK = false
	if rec := f.do("POST", "/api/bot/invoices/notices",
		admin, b29Cases[3].body); rec.Code != 200 ||
		rec.Body.String() != `{"ok":false}` {
		t.Errorf("notices replay = %d %s", rec.Code, rec.Body)
	}
	// 404/409 khas.
	f.store.outbox = nil
	if rec := f.do("POST", "/api/bot/outbox", admin,
		b29Cases[4].body); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "NOT_FOUND") {
		t.Errorf("outbox 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.add = store.AddPhoneResult29{}
	if rec := f.do("POST", "/api/bot/phones", admin,
		b29Cases[6].body); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(),
			"ID pelanggan cust-b29 tidak ditemukan") {
		t.Errorf("phones 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.add = store.AddPhoneResult29{Found: true,
		Reason: "taken"}
	if rec := f.do("POST", "/api/bot/phones", admin,
		b29Cases[6].body); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "PHONE_TAKEN") {
		t.Errorf("phones taken = %d %s", rec.Code, rec.Body)
	}
	f.store.add.Reason = "full"
	if rec := f.do("POST", "/api/bot/phones", admin,
		b29Cases[6].body); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "QUOTA_FULL") {
		t.Errorf("phones full = %d %s", rec.Code, rec.Body)
	}
	f.store.removed = false
	if rec := f.do("DELETE",
		"/api/bot/phones?phone=6281200000001", admin,
		""); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(),
			"PHONE_NOT_FOUND") {
		t.Errorf("delete 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.receipt = nil
	if rec := f.do("POST", "/api/bot/receipts", admin,
		b29Cases[8].body); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(),
			"RECEIPT_NOT_FOUND") {
		t.Errorf("receipts 404 = %d %s", rec.Code, rec.Body)
	}
	// Settings send_hours sah + brand kosong sah.
	if rec := f.do("PUT", "/api/bot/settings", admin,
		`{"key":"send_hours","value":"08-20"}`); rec.Code != 200 {
		t.Errorf("send_hours = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("PUT", "/api/bot/settings", admin,
		`{"key":"brand","value":"  "}`); rec.Code != 200 {
		t.Errorf("brand kosong = %d %s", rec.Code, rec.Body)
	}
	// Error store generik + canary nol bocor.
	f.store.err = errors.New("canary-b29-rahasia")
	rec = f.do("POST", "/api/bot/history", admin,
		`{"phone":"6281200000001","text":"canary-b29"}`)
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(f.logBuf.String(), "canary") ||
		strings.Contains(f.logBuf.String(), "6281200000001") {
		t.Errorf("500 canary = %d %s log=%s",
			rec.Code, rec.Body, f.logBuf)
	}
	var _ = http.StatusOK
}
