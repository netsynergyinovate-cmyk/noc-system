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

// Batch 30 handler WhatsApp + v1/wa 12 endpoint:
// matriks guard timpang (sesi-saja 4 peran user
// lolos termasuk broadcast, threshold 4 + billing 4
// user 403, anon 401, api-key read GET lolos mutasi
// READ_ONLY, read-write pemilik user hanya sesi-saja,
// invalid 401, 403 mendahului 415/422), validasi zod
// (strict, coerce query/param, error pipih 400 isu
// pertama send, superRefine, refine akar v1),
// shaping/status (201/202/204/biner media/next),
// simulasi sukses palsu + mock gateway gagal HTTP
// 200 ok:false, broadcast ok:true semua gagal,
// dedupe receipt id wa_receipts, skip 422, caption
// dua baris >1024, audit 3 ada (send/retry) telan
// gagal, stub 405, cap 413, canary PII nol bocor
// log. Store + gateway mock saja, WA asli nol.

type fakeBatch30Store struct {
	calls       map[string]int
	err         error
	auditErr    error
	audits      []string
	recipients  []store.Recipient30
	active      []store.Recipient30
	recipient   *store.Recipient30
	outcome     int
	failed      []store.WAFailedLog30
	inbox       []store.WaInboxRow30
	media       *store.WaMedia30
	message     *store.WaMessage30
	dup         *store.DupReceipt30
	receiptMsg  store.ReceiptMessage30
	invoiceImg  store.InvoiceImage30
	queueSeq    int
	lastQueueTx *string
}

func newFakeBatch30() *fakeBatch30Store {
	ref := "REF-B30"
	return &fakeBatch30Store{
		calls: map[string]int{},
		recipients: []store.Recipient30{{
			ID:   "550e8400-e29b-41d4-a716-446655440001",
			Name: "Sintetis", Target: "6281200000001",
			Type: "individual", IsActive: true,
			CreatedAt: "2026-12-20T03:00:00.000Z",
			UpdatedAt: "2026-12-20T03:00:00.000Z"}},
		recipient: &store.Recipient30{
			ID:   "550e8400-e29b-41d4-a716-446655440001",
			Name: "Sintetis", Target: "6281200000001",
			Type: "individual", IsActive: true,
			CreatedAt: "2026-12-20T03:00:00.000Z",
			UpdatedAt: "2026-12-20T03:00:00.000Z"},
		inbox: []store.WaInboxRow30{{
			ID: 7, Phone: "6281200000001", Text: "halo",
			HasMedia:   true,
			ReceivedAt: "2026-12-20T03:00:00.000Z"}},
		media: &store.WaMedia30{Base64: "aGVsbG8=",
			Mime:     strPtr30("image/png"),
			FileName: strPtr30("bukti (1).png")},
		message: &store.WaMessage30{
			ID: "550e8400-e29b-41d4-a716-446655440002",
			To: "6281200000001", Ref: &ref,
			Status:    "pending",
			CreatedAt: "2026-12-20T03:00:00.000Z"},
		receiptMsg: store.ReceiptMessage30{
			Caption: "caption sintetis", Code: "INV/B30-1",
			Base64: "aGVsbG8="},
		invoiceImg: store.InvoiceImage30{
			Code: "INV-B30-1", Base64: "aGVsbG8="},
	}
}

func strPtr30(s string) *string { return &s }

func (f *fakeBatch30Store) hit(n string) { f.calls[n]++ }

func (f *fakeBatch30Store) ListWALogs30(
	context.Context, *string, *string, *string,
	int64, int64) ([]store.WALogRow30, int64,
	store.WALogSummary30, error) {
	f.hit("logs")
	return []store.WALogRow30{}, 0,
		store.WALogSummary30{TotalSent: 3,
			TotalFailed: 1, FailureRate: 25}, f.err
}
func (f *fakeBatch30Store) ListRecipients30(
	context.Context) ([]store.Recipient30, error) {
	f.hit("recipientsGet")
	return f.recipients, f.err
}
func (f *fakeBatch30Store) CreateRecipient30(
	context.Context, string, string, string,
	*bool) (*store.Recipient30, int, error) {
	f.hit("recipientsPost")
	return f.recipient, f.outcome, f.err
}
func (f *fakeBatch30Store) UpdateRecipient30(
	context.Context, string,
	store.UpdateRecipientInput30) (*store.Recipient30,
	int, error) {
	f.hit("recipientPut")
	return f.recipient, f.outcome, f.err
}
func (f *fakeBatch30Store) DeleteRecipient30(
	context.Context, string) (bool, error) {
	f.hit("recipientDelete")
	return f.outcome != store.RecipientNotFound30, f.err
}
func (f *fakeBatch30Store) ListActiveRecipients30(
	context.Context) ([]store.Recipient30, error) {
	f.hit("active")
	return f.active, f.err
}
func (f *fakeBatch30Store) GetRecipient30(
	context.Context, string) (*store.Recipient30, error) {
	f.hit("getRecipient")
	return f.recipient, f.err
}
func (f *fakeBatch30Store) InsertWALog30(
	context.Context, *string, string, string, string,
	*string) (string, error) {
	f.hit("insertLog")
	return "550e8400-e29b-41d4-a716-446655440003", f.err
}
func (f *fakeBatch30Store) UpdateWALog30(
	context.Context, string, bool, string) error {
	f.hit("updateLog")
	return f.err
}
func (f *fakeBatch30Store) ListFailedWALogs30(
	context.Context) ([]store.WAFailedLog30, error) {
	f.hit("failed")
	return f.failed, f.err
}
func (f *fakeBatch30Store) UpdateRetryWALog30(
	context.Context, string, bool, string) error {
	f.hit("updateRetry")
	return f.err
}
func (f *fakeBatch30Store) RecordAudit30(
	_ context.Context, _, action, target string,
	_ map[string]any) error {
	f.hit("audit")
	f.audits = append(f.audits, action+"|"+target)
	return f.auditErr
}
func (f *fakeBatch30Store) ListWaInbox30(
	context.Context, int64, int64) (
	[]store.WaInboxRow30, error) {
	f.hit("inbox")
	return f.inbox, f.err
}
func (f *fakeBatch30Store) GetWaInboxMedia30(
	context.Context, int64) (*store.WaMedia30, error) {
	f.hit("media")
	return f.media, f.err
}
func (f *fakeBatch30Store) GetWaMessage30(
	context.Context, string, string) (
	*store.WaMessage30, error) {
	f.hit("messageGet")
	return f.message, f.err
}
func (f *fakeBatch30Store) QueueWaMessage30(
	_ context.Context, _, to string, text *string,
	_ *store.WaMediaInput30, ref *string) (
	*store.WaMessage30, error) {
	f.hit("queue")
	f.queueSeq++
	f.lastQueueTx = text
	m := *f.message
	m.To = to
	m.Ref = ref
	if f.queueSeq > 1 {
		m.ID = "550e8400-e29b-41d4-a716-446655440004"
	}
	return &m, f.err
}
func (f *fakeBatch30Store) FindDupReceipt30(
	context.Context, string, *string, int64, string) (
	*store.DupReceipt30, error) {
	f.hit("dup")
	return f.dup, f.err
}
func (f *fakeBatch30Store) ReceiptMessage30(
	context.Context, store.ReceiptInput30, string,
	string) (store.ReceiptMessage30, error) {
	f.hit("receiptMsg")
	return f.receiptMsg, f.err
}
func (f *fakeBatch30Store) InvoiceImage30(
	context.Context, store.InvoiceRef30) (
	store.InvoiceImage30, error) {
	f.hit("invoiceImg")
	return f.invoiceImg, f.err
}

type b30Fixture struct {
	handler  http.Handler
	store    *fakeBatch30Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
	sent     *[]string
}

func newB30Fixture(t *testing.T,
	guardStore *fakeGuardStore,
	env map[string]string,
	sender func(ctx context.Context, apiKey, target,
		message string) WASendResult23) *b30Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch30()
	buf := &bytes.Buffer{}
	sent := &[]string{}
	if sender == nil {
		sender = func(_ context.Context, _, target,
			_ string) WASendResult23 {
			*sent = append(*sent, target)
			return WASendResult23{OK: true}
		}
	}
	opts := Options{
		Logger: slog.New(slog.NewTextHandler(buf, nil)),
		Guard:  guard, Batch30: fake,
		Batch23WASender: sender,
		NetworkReadEnv: func(k string) string {
			return env[k]
		}}
	return &b30Fixture{NewHandler(opts), fake, recorder,
		buf, sent}
}

func (f *b30Fixture) do(method, target, auth,
	body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target,
		strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", guardTestOrigin)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

const b30UUID = "550e8400-e29b-41d4-a716-446655440001"

type b30Case struct {
	method, target, body string
	status               int
	needle               string
	sessionOnly          bool
}

var b30Cases = []b30Case{
	{"GET", "/api/whatsapp/logs", "", 200,
		`"failureRate":25`, true},
	{"POST", "/api/whatsapp/logs",
		`{"message":"halo sintetis","target":"081200000001"}`,
		200, `"ok":true`, true},
	{"POST", "/api/whatsapp/logs/retry", "", 200,
		`"retried":0`, false},
	{"GET", "/api/whatsapp/recipients", "", 200,
		`"name":"Sintetis"`, true},
	{"POST", "/api/whatsapp/recipients",
		`{"name":"Sintetis","target":"081200000001","type":"individual"}`,
		201, `"target":"6281200000001"`, false},
	{"PUT", "/api/whatsapp/recipients/" + b30UUID,
		`{}`, 200, `"name":"Sintetis"`, false},
	{"DELETE", "/api/whatsapp/recipients/" + b30UUID,
		"", 204, ``, false},
	{"POST", "/api/whatsapp/send",
		`{"message":"halo sintetis","target":"081200000001"}`,
		200, `"target":"6281200000001"`, true},
	{"GET", "/api/v1/wa/inbox", "", 200,
		`"next":7`, false},
	{"GET", "/api/v1/wa/inbox/7/media", "", 200,
		`hello`, false},
	{"POST", "/api/v1/wa/messages",
		`{"to":"081200000001","text":"halo sintetis"}`,
		202, `"image":null`, false},
	{"GET", "/api/v1/wa/messages/" + b30UUID, "", 200,
		`"status":"pending"`, false},
}

func TestBatch30GuardMatrix12(t *testing.T) {
	// Env kosong: send simulasi sukses palsu persis.
	f := newB30Fixture(t, batch8GuardStore(), nil, nil)
	for _, tc := range b30Cases {
		if rec := f.do(tc.method, tc.target, "",
			tc.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401",
				tc.method, tc.target, rec.Code)
		}
		rec := f.do(tc.method, tc.target,
			sessionJWT("user-1"), tc.body)
		want := 403
		if tc.sessionOnly {
			want = tc.status
		}
		if rec.Code != want {
			t.Errorf("user %s %s = %d %s, want %d",
				tc.method, tc.target, rec.Code,
				rec.Body, want)
		}
		rec = f.do(tc.method, tc.target,
			sessionJWT("admin-1"), tc.body)
		if rec.Code != tc.status ||
			!strings.Contains(rec.Body.String(),
				tc.needle) {
			t.Errorf("admin %s %s = %d %s, want %d %s",
				tc.method, tc.target, rec.Code,
				rec.Body, tc.status, tc.needle)
		}
		if rec.Header().Get("Cache-Control") !=
			"private, no-store" {
			t.Errorf("cache %s = %q", tc.target,
				rec.Header().Get("Cache-Control"))
		}
	}
	if len(*f.sent) != 0 {
		t.Errorf("simulasi menyentuh gateway: %v", *f.sent)
	}
	// 403 mendahului 422/415.
	if rec := f.do("POST", "/api/v1/wa/messages",
		sessionJWT("user-1"), "{rusak"); rec.Code != 403 {
		t.Errorf("user body rusak = %d, want 403", rec.Code)
	}
	// Api-key read pemilik admin: GET lolos, mutasi
	// READ_ONLY sebelum permission/body.
	guardStore, token := apiKeyStore("read",
		rolePtr("admin"), nil)
	f2 := newB30Fixture(t, guardStore, nil, nil)
	for _, tc := range b30Cases {
		rec := f2.do(tc.method, tc.target, token, tc.body)
		if tc.method == "GET" {
			if rec.Code != tc.status {
				t.Errorf("key read GET %s = %d %s",
					tc.target, rec.Code, rec.Body)
			}
		} else if rec.Code != 403 ||
			!strings.Contains(rec.Body.String(),
				"READ_ONLY_API_KEY") {
			t.Errorf("key read %s %s = %d %s",
				tc.method, tc.target, rec.Code, rec.Body)
		}
	}
	// Api-key read-write pemilik user: hanya sesi-saja.
	guardStore, token = apiKeyStore("read-write",
		rolePtr("user"), nil)
	f3 := newB30Fixture(t, guardStore, nil, nil)
	for _, tc := range b30Cases {
		rec := f3.do(tc.method, tc.target, token, tc.body)
		want := 403
		if tc.sessionOnly {
			want = tc.status
		}
		if rec.Code != want {
			t.Errorf("key rw user %s %s = %d, want %d",
				tc.method, tc.target, rec.Code, want)
		}
	}
	if rec := f.do("GET", "/api/whatsapp/logs",
		"noc_invalidsintetis", ""); rec.Code != 401 ||
		!strings.Contains(rec.Body.String(),
			"INVALID_API_KEY") {
		t.Errorf("key invalid = %d %s", rec.Code, rec.Body)
	}
	// Audit fondasi nol; audit legacy send+retry saja.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit fondasi harus nol")
	}
	// Stub 405 permukaan Next.
	for _, tc := range [][2]string{
		{"PUT", "/api/whatsapp/logs"},
		{"GET", "/api/whatsapp/logs/retry"},
		{"PUT", "/api/whatsapp/recipients"},
		{"GET", "/api/whatsapp/recipients/" + b30UUID},
		{"GET", "/api/whatsapp/send"},
		{"POST", "/api/v1/wa/inbox"},
		{"POST", "/api/v1/wa/inbox/7/media"},
		{"GET", "/api/v1/wa/messages"},
		{"DELETE", "/api/v1/wa/messages/" + b30UUID},
	} {
		if rec := f.do(tc[0], tc[1],
			sessionJWT("admin-1"), ""); rec.Code != 405 {
			t.Errorf("%s %s = %d, want 405",
				tc[0], tc[1], rec.Code)
		}
	}
}

func TestBatch30ValidationShaping(t *testing.T) {
	f := newB30Fixture(t, batch8GuardStore(),
		map[string]string{"WHATSAPP_API_KEY": "sintetis"},
		nil)
	admin := sessionJWT("admin-1")
	bad := []struct {
		method, target, body, needle string
		status                       int
	}{
		{"GET", "/api/whatsapp/logs?status=", "",
			"Invalid option", 422},
		{"GET", "/api/whatsapp/logs?limit=0", "",
			"Too small: expected number to be >=1", 422},
		{"GET", "/api/whatsapp/logs?limit=abc", "",
			"received NaN", 422},
		{"GET", "/api/whatsapp/logs?offset=-1", "",
			"Too small", 422},
		{"POST", "/api/whatsapp/recipients",
			`{"name":"x","target":"123","type":"individual"}`,
			"Nomor telepon tidak valid.", 422},
		{"POST", "/api/whatsapp/recipients",
			`{"name":"x","target":"123","type":"group","extra":1}`,
			"Unrecognized key", 422},
		{"PUT", "/api/whatsapp/recipients/bukan-uuid",
			`{rusak`, "Invalid UUID", 422},
		{"DELETE", "/api/whatsapp/recipients/bukan-uuid",
			"", "Invalid UUID", 422},
		{"POST", "/api/whatsapp/send", `{}`,
			`"error":"validation_error"`, 400},
		{"POST", "/api/whatsapp/send",
			`{"message":"  "}`, "Pesan wajib diisi.", 400},
		{"POST", "/api/whatsapp/send",
			`{"message":"halo"}`,
			"Isi target atau recipientId", 400},
		{"POST", "/api/whatsapp/send",
			`{"message":"halo","target":"123"}`,
			"Nomor telepon atau ID grup tidak valid.", 400},
		{"POST", "/api/whatsapp/send",
			`{"message":"halo","recipientId":"x"}`,
			"recipientId harus UUID.", 400},
		{"GET", "/api/v1/wa/inbox?limit=101", "",
			"Too big", 422},
		{"GET", "/api/v1/wa/inbox/0/media", "",
			"Too small: expected number to be >0", 422},
		{"GET", "/api/v1/wa/inbox/abc/media", "",
			"received NaN", 422},
		{"GET", "/api/v1/wa/messages/bukan-uuid", "",
			"Invalid UUID", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"123","text":"halo"}`,
			"Nomor HP tidak valid", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001"}`,
			"Isi text, media, invoice, atau receipt", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001","media":{"base64":"@@","mime":"image/gif"},"invoice":{"code":"INV-1"}}`,
			"Bukan base64", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001","invoice":{}}`,
			"Isi invoice.code atau invoice.custId", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001","invoice":{"custId":"@domain"},"text":"x"}`,
			"ID pelanggan tidak valid", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001","receipt":{"code":"INV-1","custName":"Sintetis","amount":-1,"paidAt":"bukan-tanggal"}}`,
			"Waktu bayar tidak valid", 422},
		{"POST", "/api/v1/wa/messages",
			`{"to":"081200000001","text":"halo","extra":1}`,
			"Unrecognized key", 422},
	}
	for _, tc := range bad {
		rec := f.do(tc.method, tc.target, admin, tc.body)
		if rec.Code != tc.status ||
			!strings.Contains(rec.Body.String(),
				tc.needle) {
			t.Errorf("%s %s %s = %d %s, want %d %s",
				tc.method, tc.target, tc.body, rec.Code,
				rec.Body, tc.status, tc.needle)
		}
	}
	// Coerce sah: 1e2, 0x10, spasi, duplikat terakhir.
	for _, target := range []string{
		"/api/whatsapp/logs?limit=1e2&offset=0x10",
		"/api/whatsapp/logs?limit=5&limit=7",
		"/api/v1/wa/inbox?after=1e3&limit=%205%20",
		"/api/v1/wa/inbox/001/media",
		"/api/v1/wa/inbox/0x7/media",
	} {
		if rec := f.do("GET", target, admin, ""); rec.Code != 200 {
			t.Errorf("coerce %s = %d %s", target,
				rec.Code, rec.Body)
		}
	}
	// Media biner + header persis.
	rec := f.do("GET", "/api/v1/wa/inbox/7/media",
		admin, "")
	if rec.Header().Get("Content-Type") != "image/png" ||
		rec.Header().Get("Content-Disposition") !=
			"inline; filename*=UTF-8''bukti%20(1).png" {
		t.Errorf("header media = %v", rec.Header())
	}
	// 404 ambigu media/status, dup 409 berkode janggal.
	f.store.media = nil
	if rec := f.do("GET", "/api/v1/wa/inbox/7/media",
		admin, ""); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(),
			"Media tidak ditemukan.") {
		t.Errorf("media 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.message = nil
	if rec := f.do("GET", "/api/v1/wa/messages/"+b30UUID,
		admin, ""); rec.Code != 404 {
		t.Errorf("message 404 = %d", rec.Code)
	}
	f.store.outcome = store.RecipientDup30
	if rec := f.do("POST", "/api/whatsapp/recipients",
		admin,
		`{"name":"x","target":"081200000001","type":"individual"}`); rec.Code != 409 || !strings.Contains(
		rec.Body.String(), `"code":"VALIDATION_ERROR"`) {
		t.Errorf("dup = %d %s", rec.Code, rec.Body)
	}
	f.store.outcome = store.RecipientNotFound30
	if rec := f.do("DELETE",
		"/api/whatsapp/recipients/"+b30UUID, admin, ""); rec.Code != 404 {
		t.Errorf("delete 404 = %d", rec.Code)
	}
	f.store.outcome = store.RecipientEmpty30
	if rec := f.do("PUT",
		"/api/whatsapp/recipients/"+b30UUID, admin, `{}`); rec.Code != 200 || rec.Body.String() != "{}" {
		t.Errorf("put empty = %d %s", rec.Code, rec.Body)
	}
	f.store.outcome = store.RecipientOK30
	// Cap 413 sebelum store.
	big := `{"name":"` + strings.Repeat("a", 20000) +
		`","target":"081200000001","type":"individual"}`
	if rec := f.do("POST", "/api/whatsapp/recipients",
		admin, big); rec.Code != 413 {
		t.Errorf("cap = %d %s", rec.Code, rec.Body)
	}
	// Canary PII nol bocor log.
	if strings.Contains(f.logBuf.String(), "6281200000001") ||
		strings.Contains(f.logBuf.String(), "halo sintetis") {
		t.Errorf("log bocor PII: %s", f.logBuf)
	}
}

func TestBatch30SendRetryV1(t *testing.T) {
	env := map[string]string{"WHATSAPP_API_KEY": "sintetis"}
	// Gateway gagal: single HTTP 200 ok:false + error,
	// broadcast ok:true walau semua gagal.
	failSender := func(_ context.Context, _, _,
		_ string) WASendResult23 {
		return WASendResult23{
			Error: "Gateway membalas HTTP 500."}
	}
	f := newB30Fixture(t, batch8GuardStore(), env,
		failSender)
	admin := sessionJWT("admin-1")
	rec := f.do("POST", "/api/whatsapp/send", admin,
		`{"message":"halo","target":"081200000001","alertKind":"test","asing":1}`)
	if rec.Code != 200 || !strings.Contains(
		rec.Body.String(), `"ok":false`) ||
		!strings.Contains(rec.Body.String(),
			"Gateway membalas HTTP 500.") {
		t.Errorf("single gagal = %d %s", rec.Code, rec.Body)
	}
	f.store.active = f.store.recipients
	rec = f.do("POST", "/api/whatsapp/logs", admin,
		`{"message":"halo","broadcast":true,"target":"123"}`)
	if rec.Code != 200 || !strings.Contains(
		rec.Body.String(), `"ok":true`) ||
		!strings.Contains(rec.Body.String(),
			`"totalFailed":1`) {
		t.Errorf("broadcast = %d %s", rec.Code, rec.Body)
	}
	// Audit send 2x, audit gagal ditelan respons tetap.
	if len(f.store.audits) != 2 {
		t.Errorf("audit send = %v", f.store.audits)
	}
	f.store.auditErr = errors.New("audit sintetis gagal")
	rec = f.do("POST", "/api/whatsapp/send", admin,
		`{"message":"halo","target":"628000000000"}`)
	if rec.Code != 200 || !strings.Contains(
		rec.Body.String(), `"ok":true`) {
		t.Errorf("target uji simulasi = %d %s",
			rec.Code, rec.Body)
	}
	f.store.auditErr = nil
	// Retry: simulasi target uji + gagal gateway,
	// audit whatsapp-logs-retried.
	f.store.failed = []store.WAFailedLog30{
		{ID: b30UUID, Target: "628000000000",
			Msg: "halo"},
		{ID: b30UUID, Target: "6281200000001",
			Msg: "halo"}}
	rec = f.do("POST", "/api/whatsapp/logs/retry", admin,
		`{"abaikan":true}`)
	if rec.Code != 200 || !strings.Contains(
		rec.Body.String(),
		`{"retried":2,"succeeded":1,"failed":1}`) {
		t.Errorf("retry = %d %s", rec.Code, rec.Body)
	}
	found := false
	for _, a := range f.store.audits {
		if a == "whatsapp-logs-retried|/api/whatsapp/logs/retry" {
			found = true
		}
	}
	if !found {
		t.Errorf("audit retry absen: %v", f.store.audits)
	}
	// RecipientId absen 400 pipih walau target sah.
	f.store.recipient = nil
	rec = f.do("POST", "/api/whatsapp/send", admin,
		`{"message":"halo","target":"081200000001","recipientId":"`+b30UUID+`"}`)
	if rec.Code != 400 || !strings.Contains(
		rec.Body.String(), "Penerima tidak ditemukan.") {
		t.Errorf("recipient absen = %d %s", rec.Code,
			rec.Body)
	}
	// v1 dedupe receipt: id wa_receipts + 202.
	f.store.dup = &store.DupReceipt30{ID: b30UUID,
		Code: "INV/B30-1"}
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","receipt":{"code":"INV/B30-1","custName":"Sintetis","amount":1000,"paidAt":"2026-12-20T03:00:00.000Z"}}`)
	if rec.Code != 202 || !strings.Contains(
		rec.Body.String(), `"deduplicated":true`) ||
		f.store.calls["queue"] != 0 {
		t.Errorf("dedupe = %d %s queue=%d", rec.Code,
			rec.Body, f.store.calls["queue"])
	}
	f.store.dup = nil
	// Receipt caption + gambar together satu antre.
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","receipt":{"code":"INV/B30-1","custName":"Sintetis","amount":1000,"paidAt":"2026-12-20T03:00:00.000Z","company":{"name":"PT Sintetis"}}}`)
	if rec.Code != 202 || !strings.Contains(
		rec.Body.String(), `"image":"550e8400`) ||
		f.store.lastQueueTx == nil ||
		*f.store.lastQueueTx != "caption sintetis" {
		t.Errorf("receipt = %d %s", rec.Code, rec.Body)
	}
	// Invoice skip tanpa teks 422; dengan teks antre
	// teks saja image=alasan.
	f.store.invoiceImg = store.InvoiceImage30{
		Skip: "invoice RunsNet tidak ditemukan"}
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","invoice":{"code":"INV-B30-1"}}`)
	if rec.Code != 422 || !strings.Contains(
		rec.Body.String(), "INVOICE_IMAGE_SKIPPED") {
		t.Errorf("skip 422 = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","text":"halo","invoice":{"code":"INV-B30-1"}}`)
	if rec.Code != 202 || !strings.Contains(
		rec.Body.String(),
		`"image":"invoice RunsNet tidak ditemukan"`) {
		t.Errorf("skip+teks = %d %s", rec.Code, rec.Body)
	}
	// Teks >1024 + gambar invoice = dua baris antre.
	f.store.invoiceImg = store.InvoiceImage30{
		Code: "INV/B30-1", Base64: "aGVsbG8="}
	before := f.store.calls["queue"]
	longText := strings.Repeat("a", 1025)
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","text":"`+longText+
			`","invoice":{"code":"INV-B30-1"}}`)
	if rec.Code != 202 ||
		f.store.calls["queue"] != before+2 ||
		!strings.Contains(rec.Body.String(),
			`"image":"550e8400-e29b-41d4-a716-446655440004"`) {
		t.Errorf("dua baris = %d %s queue=%d", rec.Code,
			rec.Body, f.store.calls["queue"])
	}
	// Media pemanggil antre apa adanya.
	rec = f.do("POST", "/api/v1/wa/messages", admin,
		`{"to":"081200000001","media":{"base64":"aGVsbG8=","mime":"application/pdf","fileName":"x.pdf"}}`)
	if rec.Code != 202 || !strings.Contains(
		rec.Body.String(), `"image":null`) {
		t.Errorf("media = %d %s", rec.Code, rec.Body)
	}
}
