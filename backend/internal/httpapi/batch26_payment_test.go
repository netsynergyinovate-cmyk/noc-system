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

// Batch 26 handler payment 6: matriks guard (#1
// sesi-saja readsOnly api-key read boleh, #2-#4
// billing:manage, #5-#6 cpe:manage, api-key read
// ditolak mutasi 5/5, Origin mutasi cookie, guard
// sebelum validasi/body), validasi strict details
// persis zod (null eksplisit, "@x" -> "", batas,
// kunci asing, paidAt mustahil lolos regex,
// sync-kasir JSON rusak 500 + kunci asing diabaikan),
// shaping (201+createdAt vs GET tanpa, 204 kosong,
// 404, {data}/{text,done}/{ok,count,data}), audit
// nol 6/6, cap 413, stub 405, canary nol bocor log.
// Store mock saja, nol Kasir/WA asli.

type fakeBatch26Store struct {
	calls       map[string]int
	methods     []store.PaymentMethod26
	createIn    store.PaymentMethodInput26
	deleteOK    bool
	kasirIn     []store.KasirCustomer26
	proofIn     store.ProofInput26
	proofUserID string
	syncClaimID *string
	err         error
}

func newFakeBatch26() *fakeBatch26Store {
	acct := "1234567890"
	acctName := "Sintetis Penerima"
	return &fakeBatch26Store{
		calls:    map[string]int{},
		deleteOK: true,
		methods: []store.PaymentMethod26{
			{ID: "11111111-1111-4111-8111-111111111111",
				Kind: "bank", Name: "Bank Sintetis",
				AccountNumber: &acct, AccountName: &acctName},
			{ID: "22222222-2222-4222-8222-222222222222",
				Kind: "tunai", Name: "Kantor Sintetis"},
		},
	}
}

func (f *fakeBatch26Store) hit(name string) { f.calls[name]++ }

func (f *fakeBatch26Store) ListPaymentMethods26(
	context.Context) ([]store.PaymentMethod26, error) {
	f.hit("list")
	return f.methods, f.err
}

func (f *fakeBatch26Store) CreatePaymentMethod26(
	_ context.Context,
	in store.PaymentMethodInput26) (store.PaymentMethod26, error) {
	f.hit("create")
	f.createIn = in
	if f.err != nil {
		return store.PaymentMethod26{}, f.err
	}
	created := "2026-12-20T03:00:00.000Z"
	return store.PaymentMethod26{
		ID:   "33333333-3333-4333-8333-333333333333",
		Kind: in.Kind, Name: in.Name,
		AccountNumber: in.AccountNumber,
		AccountName:   in.AccountName,
		CreatedAt:     &created}, nil
}

func (f *fakeBatch26Store) DeletePaymentMethod26(
	context.Context, string) (bool, error) {
	f.hit("delete")
	return f.deleteOK, f.err
}

func (f *fakeBatch26Store) UpsertKasirCustomers26(
	_ context.Context,
	in []store.KasirCustomer26) (store.KasirUpsertResult26, error) {
	f.hit("kasir")
	f.kasirIn = in
	return store.KasirUpsertResult26{
		Received: int64(len(in)), FilledLocation: 1,
		FilledAddress: 2, Overwritten: 3}, f.err
}

func (f *fakeBatch26Store) HandlePaymentProof26(
	_ context.Context, in store.ProofInput26,
	userID string) (store.ProofReply26, error) {
	f.hit("proof")
	f.proofIn = in
	f.proofUserID = userID
	notice := "catatan sintetis"
	return store.ProofReply26{Text: "balasan sintetis",
		AdminNotice: &notice, Done: true}, f.err
}

func (f *fakeBatch26Store) SyncVerifiedClaims26(
	_ context.Context,
	claimID *string) ([]store.SyncKasirItem26, error) {
	f.hit("sync")
	f.syncClaimID = claimID
	return []store.SyncKasirItem26{}, f.err
}

type b26Fixture struct {
	handler  http.Handler
	store    *fakeBatch26Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
}

func newB26Fixture(t *testing.T,
	guardStore *fakeGuardStore) *b26Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := newFakeBatch26()
	buf := &bytes.Buffer{}
	opts := Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch26: fake,
	}
	return &b26Fixture{NewHandler(opts), fake, recorder, buf}
}

func (f *b26Fixture) do(method, target, body, auth string,
	headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target,
		strings.NewReader(body))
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

func (f *b26Fixture) session(method, target, body,
	uid string, jsonBody bool) *httptest.ResponseRecorder {
	headers := map[string]string{"Origin": guardTestOrigin}
	if jsonBody {
		headers["Content-Type"] = "application/json"
	}
	return f.do(method, target, body, sessionJWT(uid), headers)
}

const b26Hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

var b26Endpoints = []struct {
	method, target, body string
	perm                 bool // butuh permission (user 403)
	jsonBody             bool
	wantAdmin            int
}{
	{"GET", "/api/payment-methods", "", false, false, 200},
	{"POST", "/api/payment-methods",
		`{"kind":"bank","name":"Bank Sintetis"}`, true, true, 201},
	{"DELETE",
		"/api/payment-methods/11111111-1111-4111-8111-111111111111",
		"", true, false, 204},
	{"PUT", "/api/v1/kasir/customers",
		`{"customers":[]}`, true, true, 200},
	{"POST", "/api/bot/payment-proof",
		`{"phone":"628123456789","imageHash":"` + b26Hash +
			`","read":{"success":true,"amount":250000,` +
			`"paidAt":"2026-12-20T10:00"}}`,
		true, true, 200},
	{"POST", "/api/bot/payment-proof/sync-kasir", "",
		true, false, 200},
}

func TestBatch26GuardMatrix6(t *testing.T) {
	f := newB26Fixture(t, batch8GuardStore())
	for _, ep := range b26Endpoints {
		label := ep.method + " " + ep.target
		if rec := f.do(ep.method, ep.target, ep.body, "",
			nil); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", label, rec.Code)
		}
		rec := f.session(ep.method, ep.target, ep.body,
			"user-1", ep.jsonBody)
		want := ep.wantAdmin
		if ep.perm {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("user %s = %d, want %d body=%s",
				label, rec.Code, want, rec.Body)
		}
		if rec := f.session(ep.method, ep.target, ep.body,
			"admin-1", ep.jsonBody); rec.Code != ep.wantAdmin {
			t.Errorf("admin %s = %d, want %d body=%s",
				label, rec.Code, ep.wantAdmin, rec.Body)
		}
		if ep.method != "GET" {
			headers := map[string]string{
				"Origin": "https://asing.example.test"}
			if ep.jsonBody {
				headers["Content-Type"] = "application/json"
			}
			if rec := f.do(ep.method, ep.target, ep.body,
				sessionJWT("admin-1"), headers); rec.Code != 403 ||
				!strings.Contains(rec.Body.String(),
					"FORBIDDEN_ORIGIN") {
				t.Errorf("origin %s = %d body=%s",
					label, rec.Code, rec.Body)
			}
		}
	}
	// Api-key read: GET boleh (readsOnly), mutasi 5/5
	// ditolak sebelum body rusak divalidasi.
	guardStore, token := apiKeyStore("read",
		rolePtr("admin"), nil)
	f2 := newB26Fixture(t, guardStore)
	if rec := f2.do("GET", "/api/payment-methods", "",
		token, nil); rec.Code != 200 {
		t.Errorf("api-key read GET = %d body=%s",
			rec.Code, rec.Body)
	}
	for _, ep := range b26Endpoints[1:] {
		rec := f2.do(ep.method, ep.target, "{rusak",
			token, nil)
		if rec.Code != 403 || !strings.Contains(
			rec.Body.String(), "READ_ONLY_API_KEY") {
			t.Errorf("api-key read %s %s = %d body=%s",
				ep.method, ep.target, rec.Code, rec.Body)
		}
	}
	// Api-key read-write pemilik user: GET lolos,
	// permission mutasi ditolak, tanpa cek Origin.
	guardStore, token = apiKeyStore("read-write",
		rolePtr("user"), nil)
	f3 := newB26Fixture(t, guardStore)
	for _, ep := range b26Endpoints {
		headers := map[string]string{}
		if ep.jsonBody {
			headers["Content-Type"] = "application/json"
		}
		rec := f3.do(ep.method, ep.target, ep.body,
			token, headers)
		want := ep.wantAdmin
		if ep.perm {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("api-key rw user %s %s = %d, want %d body=%s",
				ep.method, ep.target, rec.Code, want, rec.Body)
		}
	}
	// Audit nol 6/6 persis legacy.
	if len(f.recorder.entries) != 0 ||
		len(f2.recorder.entries) != 0 ||
		len(f3.recorder.entries) != 0 {
		t.Errorf("audit harus nol: %v %v %v",
			f.recorder.entries, f2.recorder.entries,
			f3.recorder.entries)
	}
}

func TestBatch26PaymentMethodsShaping(t *testing.T) {
	f := newB26Fixture(t, batch8GuardStore())
	rec := f.session("GET", "/api/payment-methods", "",
		"user-1", false)
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "createdAt") ||
		!strings.Contains(body, `"accountNumber":"1234567890"`) ||
		!strings.Contains(body, `"accountNumber":null`) {
		t.Fatalf("GET = %d %s", rec.Code, body)
	}
	if rec.Header().Get("Cache-Control") !=
		"private, no-store" {
		t.Errorf("cache-control GET = %q",
			rec.Header().Get("Cache-Control"))
	}
	// POST trim + kosong jadi null + createdAt keluar.
	rec = f.session("POST", "/api/payment-methods",
		`{"kind":"tunai","name":"  Kantor  ","accountNumber":"  "}`,
		"admin-1", true)
	if rec.Code != 201 ||
		!strings.Contains(rec.Body.String(), `"createdAt"`) ||
		!strings.Contains(rec.Body.String(), `"name":"Kantor"`) ||
		!strings.Contains(rec.Body.String(),
			`"accountNumber":null`) {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	// Validasi: kind asing, name kosong sesudah trim,
	// accountNumber null eksplisit 422, kunci asing.
	for _, bad := range []string{
		`{"kind":"qris","name":"X"}`,
		`{"kind":"bank","name":"   "}`,
		`{"kind":"bank","name":"X","accountNumber":null}`,
		`{"kind":"bank","name":"X","asing":1}`,
		`{"name":"X"}`,
		`[1,2]`,
	} {
		rec = f.session("POST", "/api/payment-methods",
			bad, "admin-1", true)
		if rec.Code != 422 || !strings.Contains(
			rec.Body.String(), "VALIDATION_ERROR") ||
			!strings.Contains(rec.Body.String(), "details") {
			t.Errorf("POST %s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	// Content-type salah 415, JSON rusak 400.
	rec = f.do("POST", "/api/payment-methods", `{}`,
		sessionJWT("admin-1"),
		map[string]string{"Origin": guardTestOrigin,
			"Content-Type": "text/plain"})
	if rec.Code != 415 {
		t.Errorf("415 = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("POST", "/api/payment-methods",
		"{rusak", "admin-1", true)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "INVALID_JSON") {
		t.Errorf("400 = %d %s", rec.Code, rec.Body)
	}
	// DELETE: uuid buruk 422, tidak ada 404, ada 204 kosong.
	rec = f.session("DELETE", "/api/payment-methods/bukan-uuid",
		"", "admin-1", false)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "Invalid UUID") {
		t.Errorf("delete uuid = %d %s", rec.Code, rec.Body)
	}
	// Persen rusak id "%zz" (proxy encode %25zz): 422
	// persis legacy, bukan 500 (gerbang korpus Batch 26).
	rec = f.session("DELETE", "/api/payment-methods/%25zz",
		"", "admin-1", false)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "Invalid UUID") {
		t.Errorf("delete persen rusak = %d %s", rec.Code, rec.Body)
	}
	f.store.deleteOK = false
	rec = f.session("DELETE",
		"/api/payment-methods/11111111-1111-4111-8111-111111111111",
		"", "admin-1", false)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(),
		"Metode pembayaran tidak ditemukan.") {
		t.Errorf("delete 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.deleteOK = true
	rec = f.session("DELETE",
		"/api/payment-methods/11111111-1111-4111-8111-111111111111",
		"", "admin-1", false)
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("delete 204 = %d %q", rec.Code, rec.Body)
	}
	// Stub 405 method lain.
	for _, m := range []string{"PUT", "PATCH"} {
		rec = f.session(m, "/api/payment-methods", "",
			"admin-1", false)
		if rec.Code != 405 || rec.Header().Get("Allow") == "" {
			t.Errorf("stub %s = %d allow=%q", m, rec.Code,
				rec.Header().Get("Allow"))
		}
	}
}

func TestBatch26KasirCustomersValidation(t *testing.T) {
	f := newB26Fixture(t, batch8GuardStore())
	rec := f.session("PUT", "/api/v1/kasir/customers",
		`{"customers":[{"kasirId":" k1 ","name":" Sintetis ",`+
			`"phone":"  ","price":250000,`+
			`"pppoeUsername":"user1@domain","latitude":0,`+
			`"longitude":null,"overwrite":true},`+
			`{"kasirId":"k2","name":"Dua",`+
			`"pppoeUsername":"@domain"}]}`,
		"admin-1", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"received":2`) {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if len(f.store.kasirIn) != 2 {
		t.Fatalf("kasirIn = %+v", f.store.kasirIn)
	}
	row := f.store.kasirIn[0]
	if row.KasirID != "k1" || row.Phone != nil ||
		row.Price == nil || *row.Price != 250000 ||
		row.PppoeUsername == nil ||
		*row.PppoeUsername != "user1" ||
		row.Latitude == nil || *row.Latitude != 0 ||
		row.Longitude != nil || !row.Overwrite {
		t.Errorf("baris 1 = %+v", row)
	}
	// "@domain" -> "" tersimpan persis legacy Q9.
	if f.store.kasirIn[1].PppoeUsername == nil ||
		*f.store.kasirIn[1].PppoeUsername != "" {
		t.Errorf("pppoe @domain = %+v",
			f.store.kasirIn[1].PppoeUsername)
	}
	for _, bad := range []string{
		`{"customers":[{"kasirId":"","name":"X"}]}`,
		`{"customers":[{"kasirId":"k","name":"X","price":1.5}]}`,
		`{"customers":[{"kasirId":"k","name":"X","price":-1}]}`,
		`{"customers":[{"kasirId":"k","name":"X","latitude":91}]}`,
		`{"customers":[{"kasirId":"k","name":"X","overwrite":null}]}`,
		`{"customers":[{"kasirId":"k","name":"X","asing":1}]}`,
		`{"customers":{}}`,
		`{"asing":[]}`,
	} {
		rec = f.session("PUT", "/api/v1/kasir/customers",
			bad, "admin-1", true)
		if rec.Code != 422 {
			t.Errorf("PUT %s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	// 501 baris 422; cap 1 MiB: body >1MiB 413.
	big := `{"customers":[` +
		strings.Repeat(`{"kasirId":"k","name":"X"},`, 500) +
		`{"kasirId":"k","name":"X"}]}`
	rec = f.session("PUT", "/api/v1/kasir/customers", big,
		"admin-1", true)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		"<=500 items") {
		t.Errorf("501 = %d %s", rec.Code, rec.Body)
	}
	rec = f.session("PUT", "/api/v1/kasir/customers",
		strings.Repeat(" ", 1024*1024+1), "admin-1", true)
	if rec.Code != 413 {
		t.Errorf("cap kasir = %d", rec.Code)
	}
}

func TestBatch26PaymentProofValidation(t *testing.T) {
	f := newB26Fixture(t, batch8GuardStore())
	good := `{"phone":"628123456789","name":"Sintetis",` +
		`"imageHash":"` + b26Hash + `","read":{` +
		`"success":true,"amount":250000,` +
		`"recipientName":"  Penerima Sintetis  ",` +
		`"paidAt":"2026-02-31"}}`
	rec := f.session("POST", "/api/bot/payment-proof",
		good, "admin-1", true)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"done":true`) ||
		!strings.Contains(rec.Body.String(), `"adminNotice"`) ||
		strings.Contains(rec.Body.String(), `"data"`) {
		t.Fatalf("proof = %d %s", rec.Code, rec.Body)
	}
	// Trim short + default "" + paidAt mustahil lolos
	// regex (perilaku Date JS di store).
	if f.store.proofIn.Read.RecipientName !=
		"Penerima Sintetis" ||
		f.store.proofIn.Read.Bank != "" ||
		f.store.proofUserID != "admin-1" {
		t.Errorf("proofIn = %+v user=%s",
			f.store.proofIn, f.store.proofUserID)
	}
	for _, bad := range []string{
		`{"phone":"123","imageHash":"` + b26Hash + `","read":{"success":true,"amount":1,"paidAt":null}}`,
		`{"phone":"628123456789","imageHash":"` + strings.ToUpper(b26Hash) + `","read":{"success":true,"amount":1,"paidAt":null}}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `","read":{"success":true,"paidAt":null}}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `","read":{"success":true,"amount":100000001,"paidAt":null}}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `","read":{"success":true,"amount":1,"paidAt":"20-12-2026"}}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `","read":{"success":true,"amount":1,"paidAt":null,"asing":1}}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `","read":{"success":true,"amount":1,"paidAt":null},"asing":1}`,
		`{"phone":"628123456789","imageHash":"` + b26Hash + `"}`,
	} {
		rec = f.session("POST", "/api/bot/payment-proof",
			bad, "admin-1", true)
		if rec.Code != 422 {
			t.Errorf("proof %s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	// Cap 16 KiB.
	rec = f.session("POST", "/api/bot/payment-proof",
		strings.Repeat(" ", 16*1024+1), "admin-1", true)
	if rec.Code != 413 {
		t.Errorf("cap proof = %d", rec.Code)
	}
}

func TestBatch26SyncKasirBodySemantics(t *testing.T) {
	f := newB26Fixture(t, batch8GuardStore())
	// Kosong = {} tanpa claimId, shaping ok/count/data.
	rec := f.session("POST",
		"/api/bot/payment-proof/sync-kasir", "",
		"admin-1", false)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"ok":true`) || !strings.Contains(rec.Body.String(),
		`"count":0`) || f.store.syncClaimID != nil {
		t.Fatalf("sync kosong = %d %s", rec.Code, rec.Body)
	}
	// Kunci asing diabaikan (tanpa strict), content-type
	// apa pun diterima.
	rec = f.do("POST", "/api/bot/payment-proof/sync-kasir",
		`{"claimId":"11111111-1111-4111-8111-111111111111","asing":1}`,
		sessionJWT("admin-1"),
		map[string]string{"Origin": guardTestOrigin,
			"Content-Type": "text/plain"})
	if rec.Code != 200 || f.store.syncClaimID == nil ||
		*f.store.syncClaimID !=
			"11111111-1111-4111-8111-111111111111" {
		t.Fatalf("sync claimId = %d %s", rec.Code, rec.Body)
	}
	// JSON rusak 500 persis legacy, bukan 400.
	rec = f.session("POST",
		"/api/bot/payment-proof/sync-kasir", "{rusak",
		"admin-1", false)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(),
		"INTERNAL_ERROR") {
		t.Errorf("sync rusak = %d %s", rec.Code, rec.Body)
	}
	// claimId null/bukan uuid 422, body array 422.
	for _, bad := range []string{
		`{"claimId":null}`, `{"claimId":"bukan"}`, `[]`, `"x"`,
	} {
		rec = f.session("POST",
			"/api/bot/payment-proof/sync-kasir", bad,
			"admin-1", false)
		if rec.Code != 422 {
			t.Errorf("sync %s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	// Error store generik + canary tidak bocor log.
	f.store.err = errors.New("CANARY26-RAHASIA")
	rec = f.session("POST",
		"/api/bot/payment-proof/sync-kasir", "",
		"admin-1", false)
	if rec.Code != 500 || strings.Contains(rec.Body.String(),
		"CANARY26") || strings.Contains(f.logBuf.String(),
		"CANARY26") {
		t.Errorf("sync error = %d %s log=%s", rec.Code,
			rec.Body, f.logBuf)
	}
}

// P2-2 Galang: logPath Go meredaksi
// payment-methods/{id} sama proxy Next; canary
// id karangan tidak masuk log request.
func TestBatch26LogPathPaymentMethodsCanary(t *testing.T) {
	for path, want := range map[string]string{
		"/api/payment-methods":                          "/api/payment-methods",
		"/api/payment-methods/":                         "/api/payment-methods/",
		"/api/payment-methods/CANARY26-ID":              "/api/payment-methods/{id}",
		"/api/payment-methods/CANARY26-ID/suffix-asing": "/api/payment-methods/{id}",
	} {
		if got := logPath(path); got != want {
			t.Errorf("logPath(%s) = %s mau %s", path, got, want)
		}
	}
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	handler := logRequests(logger, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(
		"DELETE", "/api/payment-methods/CANARY26-ID", nil))
	if strings.Contains(buf.String(), "CANARY26") ||
		!strings.Contains(buf.String(),
			"/api/payment-methods/{id}") {
		t.Errorf("log canary bocor: %s", buf.String())
	}
}
