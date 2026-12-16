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

	"noc-isp/backend/internal/netflow"
	"noc-isp/backend/internal/store"
)

// Fixture sintetis saja; canary untuk cek bocor error/log.
const writeCanary = "CANARY-BATCH7-JANGAN-BOCOR"

type fakeCustomersWriteStore struct {
	err          error
	events       *[]string
	updateCalls  int
	clearCalls   int
	removeCalls  int
	auditCalls   int
	auditActor   string
	detailID     string
	detailNil    bool
	syncCalls    int
	pullCalls    int
	pullErr      error
	removeResult bool
	updateNil    bool
	clearNil     bool
}

func (f *fakeCustomersWriteStore) mark(event string) {
	if f.events != nil {
		*f.events = append(*f.events, event)
	}
}

func (f *fakeCustomersWriteStore) UpdateCustomerLocation(_ context.Context, _ string, lat, lng float64, _ string, _ time.Time) (*store.UpdatedCustomerLocation, error) {
	f.updateCalls++
	f.mark("update")
	if f.updateNil {
		return nil, f.err
	}
	return &store.UpdatedCustomerLocation{
		ID: custID, Name: "Pelanggan Sintetis",
		PPPoEUsername: "titik.satu@uji", Latitude: lat, Longitude: lng,
		LastUpdatedAt: guardTestNow,
	}, f.err
}

func (f *fakeCustomersWriteStore) ClearCustomerLocation(context.Context, string, string, time.Time) (*store.ClearedCustomerLocation, error) {
	f.clearCalls++
	if f.clearNil {
		return nil, f.err
	}
	return &store.ClearedCustomerLocation{
		ID: custID, Name: "Pelanggan Sintetis"}, f.err
}

func (f *fakeCustomersWriteStore) RemoveBotPhone(context.Context, string, string, string) (bool, error) {
	f.removeCalls++
	return f.removeResult, f.err
}

func (f *fakeCustomersWriteStore) CaptureAuditAttempt(_ context.Context, actorID, _ string, _ int) {
	f.auditCalls++
	f.auditActor = actorID
	f.mark("audit")
}

func (f *fakeCustomersWriteStore) CustomerMapDetail(_ context.Context, id string) (*store.CustomerDetail, error) {
	f.detailID = id
	f.mark("detail")
	if f.detailNil {
		return nil, f.err
	}
	return &store.CustomerDetail{ID: custID, Name: "Pelanggan Sintetis",
		PPPoEUsername: "titik.satu@uji", Phones: []string{}}, f.err
}

func (f *fakeCustomersWriteStore) SyncBillingNames(context.Context, time.Time) (*store.SyncNamesResult, error) {
	f.syncCalls++
	f.mark("sync")
	return &store.SyncNamesResult{
		TotalCustomers: 2, MatchedCount: 1, UpdatedCount: 1,
		Unmatched:        []store.SyncUnmatched{},
		UpdatedCustomers: []store.SyncUpdated{},
	}, f.err
}

func (f *fakeCustomersWriteStore) PullFreshRunsnet(context.Context, time.Time) error {
	f.pullCalls++
	f.mark("pull")
	return f.pullErr
}

type fakeTorch struct {
	err    error
	events *[]string
	input  netflow.TorchCaptureInput
	calls  int
}

func (f *fakeTorch) RunCapture(_ context.Context, in netflow.TorchCaptureInput) (*netflow.TorchCaptureResult, error) {
	f.calls++
	f.input = in
	if f.events != nil {
		*f.events = append(*f.events, "torch")
	}
	if f.err != nil {
		return nil, f.err
	}
	conf := 0.9
	return &netflow.TorchCaptureResult{
		ID: custRouterID, CustomerID: in.CustomerID,
		CustomerIP: "10.0.0.2", DurationSeconds: in.DurationSeconds,
		StartedAt: guardTestNow, EndedAt: guardTestNow.Add(15 * time.Second),
		TotalBytes: 1234, TotalPackets: 12, FlowCount: 1,
		TopApp: "Sintetis", RecordedBy: in.RecordedBy,
		Flows: []netflow.TorchCaptureItem{{
			Platform: "Sintetis", Domain: "sintetis.example.test",
			Category: "Uji", Confidence: &conf, PeerIP: "203.0.113.9",
			Port: 443, Protocol: "tcp", Bytes: 1234, Packets: 12,
			ThroughputBps: 658,
		}},
	}, nil
}

type writeFixture struct {
	handler  http.Handler
	store    *fakeCustomersWriteStore
	torch    *fakeTorch
	recorder *fakeRecorder
	events   *[]string
}

func newWriteFixture(t *testing.T) *writeFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, batch2GuardStore())
	events := &[]string{}
	fake := &fakeCustomersWriteStore{events: events, removeResult: true}
	torch := &fakeTorch{events: events}
	handler := NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:          guard,
		CustomersRead:  &fakeCustomersReadStore{},
		CustomersWrite: fake,
		Torch:          torch,
		Now:            func() time.Time { return guardTestNow },
	})
	return &writeFixture{handler, fake, torch, recorder, events}
}

func (f *writeFixture) do(method, target, body, user string) *httptest.ResponseRecorder {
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

func (f *writeFixture) doKey(method, target, body, token string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var writeEndpoints = []struct {
	method, target, body string
	session              bool
}{
	{"PATCH", "/api/customers/" + custID, `{"latitude":-5,"longitude":105}`, true},
	{"DELETE", "/api/customers/" + custID + "/bot-access?phone=628000000001", "", false},
	{"POST", "/api/customers/" + custID + "/capture", `{"duration":15}`, false},
	{"POST", "/api/customers/" + custID + "/location", `{"latitude":-5,"longitude":105}`, true},
	{"PUT", "/api/customers/" + custID + "/location", `{"latitude":-5,"longitude":105}`, true},
	{"PATCH", "/api/customers/" + custID + "/location", `{"latitude":-5,"longitude":105}`, true},
	{"DELETE", "/api/customers/" + custID + "/location", "", true},
	{"POST", "/api/customers/sync-billing-names", `{"pullFresh":false}`, true},
}

func TestCustomersWritePermissionMatrix(t *testing.T) {
	f := newWriteFixture(t)
	if len(writeEndpoints) != 8 {
		t.Fatalf("endpoint = %d, mau 8", len(writeEndpoints))
	}
	for _, ep := range writeEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, ""); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, mau 401", ep.method, ep.target, rec.Code)
		}
		want := 403
		if ep.session {
			want = 200
		}
		// Q1 paritas: user sesi-saja lolos 6, permission 403 di 2.
		if rec := f.do(ep.method, ep.target, ep.body, "user-1"); rec.Code != want {
			t.Errorf("user %s %s = %d, mau %d body=%s",
				ep.method, ep.target, rec.Code, want, rec.Body.String())
		}
		if rec := f.do(ep.method, ep.target, ep.body, "null-1"); rec.Code != want {
			t.Errorf("null-role %s %s = %d, mau %d", ep.method, ep.target, rec.Code, want)
		}
		// Api-key read ditolak semua mutasi; write pemilik user sama
		// matriks sesi; admin key lolos semua.
		if rec := f.doKey(ep.method, ep.target, ep.body, "noc_readkey"); rec.Code != 403 ||
			!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") {
			t.Errorf("api-key read %s %s = %d %s, mau 403 READ_ONLY",
				ep.method, ep.target, rec.Code, rec.Body.String())
		}
		if rec := f.doKey(ep.method, ep.target, ep.body, "noc_writekey"); rec.Code != want {
			t.Errorf("api-key write %s %s = %d, mau %d", ep.method, ep.target, rec.Code, want)
		}
		if rec := f.doKey(ep.method, ep.target, ep.body, "noc_adminkey"); rec.Code != 200 {
			t.Errorf("api-key admin %s %s = %d, mau 200", ep.method, ep.target, rec.Code)
		}
		for _, user := range []string{"admin-1", "dev-1", "super-1"} {
			if rec := f.do(ep.method, ep.target, ep.body, user); rec.Code != 200 {
				t.Errorf("%s %s %s = %d, mau 200", user, ep.method, ep.target, rec.Code)
			}
		}
		if rec := f.do(ep.method, ep.target, ep.body, "banned-1"); rec.Code != 401 && rec.Code != 403 {
			t.Errorf("banned %s %s = %d, mau ditolak", ep.method, ep.target, rec.Code)
		}
		if rec := f.doKey(ep.method, ep.target, ep.body, "noc_tidakada"); rec.Code != 401 {
			t.Errorf("key cabut %s %s = %d, mau 401", ep.method, ep.target, rec.Code)
		}
	}
	// Origin asing sesi mutasi ditolak; api-key bebas origin.
	req := httptest.NewRequest("PATCH", "/api/customers/"+custID+"/location",
		strings.NewReader(`{"latitude":-5,"longitude":105}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Errorf("origin asing = %d %s, mau 403 FORBIDDEN_ORIGIN", rec.Code, rec.Body.String())
	}
	// GET Batch 6 tetap hidup berdampingan; method lain 405 + Allow.
	if rec := f.do("GET", "/api/customers/"+custID+"/location", "", "user-1"); rec.Code != 200 {
		t.Errorf("GET location Batch 6 = %d, mau 200", rec.Code)
	}
	if rec := f.do("GET", "/api/customers/sync-billing-names", "", "user-1"); rec.Code != 200 {
		t.Errorf("GET sync Batch 6 = %d, mau 200", rec.Code)
	}
	for _, tc := range []struct{ method, target, allow string }{
		{"PUT", "/api/customers/" + custID, "PATCH"},
		{"OPTIONS", "/api/customers/" + custID + "/location", "DELETE"},
		{"PUT", "/api/customers/" + custID + "/bot-access", "DELETE"},
		{"DELETE", "/api/customers/" + custID + "/capture", "POST"},
		{"DELETE", "/api/customers/sync-billing-names", "POST"},
	} {
		rec := f.do(tc.method, tc.target, "", "admin-1")
		if rec.Code != 405 || !strings.Contains(rec.Header().Get("Allow"), tc.allow) {
			t.Errorf("%s %s = %d Allow=%q, mau 405 memuat %s",
				tc.method, tc.target, rec.Code, rec.Header().Get("Allow"), tc.allow)
		}
	}
	// Tanpa WithAudit tambahan: recorder guard nol entri.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit middleware = %d entri, mau 0 (dobel)", len(f.recorder.entries))
	}
	// Tanpa store write: mutasi 405 stub Batch 6, bukan handler.
	guard, _ := newTestGuard(t, batch2GuardStore())
	readOnly := NewHandler(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:         guard,
		CustomersRead: &fakeCustomersReadStore{},
		Now:           func() time.Time { return guardTestNow },
	})
	req = httptest.NewRequest("PATCH", "/api/customers/"+custID+"/location",
		strings.NewReader(`{"latitude":-5,"longitude":105}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", guardTestOrigin)
	rec = httptest.NewRecorder()
	readOnly.ServeHTTP(rec, req)
	if rec.Code != 405 {
		t.Errorf("tanpa store write PATCH location = %d, mau 405", rec.Code)
	}
}

func TestCustomersWriteLocationValidation(t *testing.T) {
	f := newWriteFixture(t)
	// Alias + string hex/eksponen + field asing dibuang.
	rec := f.do("PATCH", "/api/customers/titik.satu@uji",
		`{"lat":"0x10","lng":"1e1","asing":1}`, "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"success":true`) ||
		!strings.Contains(rec.Body.String(), "Koreksi koordinat pelanggan") ||
		!strings.Contains(rec.Body.String(), `"latitude":16`) {
		t.Fatalf("PATCH detail alias = %d %s", rec.Code, rec.Body.String())
	}
	// latitude menang alias; pesan location beda detail.
	rec = f.do("POST", "/api/customers/"+custID+"/location",
		`{"lat":"abc","latitude":-90,"longitude":180}`, "user-1")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"success"`) ||
		!strings.Contains(rec.Body.String(), "Posisi titik pelanggan") {
		t.Fatalf("POST location = %d %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct{ body, want string }{
		{`null`, `{"_errors":["Invalid input: expected object, received null"]}`},
		{`"x"`, `received string`},
		{`[]`, `"latitude":{"_errors":["Latitude harus berupa angka numerik valid."]}`},
		{`{}`, `"longitude":{"_errors":["Longitude harus berupa angka numerik valid."]}`},
		{`{"latitude":"","longitude":"5,5"}`, `Latitude harus berupa angka numerik valid.`},
		{`{"latitude":"Infinity","longitude":true}`, `Longitude harus berupa angka numerik valid.`},
		{`{"latitude":91,"longitude":-181}`, `Latitude tidak boleh lebih dari 90 derajat.`},
		{`{"latitude":-91,"longitude":181}`, `Longitude tidak boleh lebih dari 180 derajat.`},
		{`{"latitude":1e999,"longitude":0}`, `Latitude harus berupa angka numerik valid.`},
		{``, `received null`},
		{`{rusak`, `received null`},
	} {
		rec := f.do("PATCH", "/api/customers/"+custID+"/location", tc.body, "user-1")
		if rec.Code != 400 ||
			!strings.Contains(rec.Body.String(), `"error":"Format koordinat tidak valid."`) ||
			!strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("body %s = %d %s, mau 400 memuat %s",
				tc.body, rec.Code, rec.Body.String(), tc.want)
		}
	}
	// Pesan 400 PATCH detail beda.
	rec = f.do("PATCH", "/api/customers/"+custID, `{}`, "user-1")
	if !strings.Contains(rec.Body.String(), "Format koordinat koreksi tidak valid.") {
		t.Errorf("pesan koreksi = %s", rec.Body.String())
	}
	// Cap 16 KiB 413 bersarang.
	big := `{"latitude":-5,"longitude":105,"pad":"` + strings.Repeat("a", 17*1024) + `"}`
	rec = f.do("PATCH", "/api/customers/"+custID+"/location", big, "user-1")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Errorf("cap = %d %s, mau 413", rec.Code, rec.Body.String())
	}
	// 404 pesan per endpoint + id mentah echo.
	f.store.updateNil = true
	rec = f.do("PATCH", "/api/customers/hilang@uji",
		`{"latitude":-5,"longitude":105}`, "user-1")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Pelanggan dengan ID 'hilang@uji' tidak ditemukan di database.") {
		t.Errorf("404 update = %d %s", rec.Code, rec.Body.String())
	}
	f.store.updateNil = false
	f.store.clearNil = true
	rec = f.do("DELETE", "/api/customers/hilang@uji/location", "", "user-1")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Pelanggan dengan ID 'hilang@uji' tidak ditemukan.") ||
		strings.Contains(rec.Body.String(), "di database") {
		t.Errorf("404 clear = %d %s", rec.Code, rec.Body.String())
	}
	f.store.clearNil = false
	rec = f.do("DELETE", "/api/customers/"+custID+"/location", "", "user-1")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "berhasil dihapus dari peta") ||
		strings.Contains(rec.Body.String(), `"data"`) {
		t.Errorf("clear sukses = %d %s", rec.Code, rec.Body.String())
	}
	// Update 0 baris = 500 pesan domain; error DB lain generik.
	f.store.err = store.ErrLocationUpdateNoRows
	rec = f.do("PATCH", "/api/customers/"+custID+"/location",
		`{"latitude":-5,"longitude":105}`, "user-1")
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), "Gagal memperbarui posisi koordinat pelanggan") {
		t.Errorf("0 baris = %d %s", rec.Code, rec.Body.String())
	}
	f.store.err = errors.New(writeCanary)
	rec = f.do("PATCH", "/api/customers/"+custID+"/location",
		`{"latitude":-5,"longitude":105}`, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), writeCanary) ||
		!strings.Contains(rec.Body.String(), "Terjadi kesalahan. Silakan coba lagi.") {
		t.Errorf("error DB = %d %s, canary bocor/generik salah", rec.Code, rec.Body.String())
	}
	f.store.err = nil
}

func TestCustomersWriteBotAccess(t *testing.T) {
	f := newWriteFixture(t)
	for _, tc := range []struct{ target, want string }{
		{"/api/customers/" + custID + "/bot-access",
			`{"field":"phone","message":"Invalid input: expected string, received null"}`},
		{"/api/customers/" + custID + "/bot-access?phone=%2B628000000001",
			`{"field":"phone","message":"Nomor tidak valid"}`},
		{"/api/customers/" + custID + "/bot-access?phone=123",
			`{"field":"phone","message":"Nomor tidak valid"}`},
		// Dua-duanya rusak: phone dulu.
		{"/api/customers/bukan-uuid/bot-access?phone=abc",
			`{"field":"phone","message":"Nomor tidak valid"}`},
		{"/api/customers/bukan-uuid/bot-access?phone=628000000001",
			`{"field":"","message":"Invalid UUID"}`},
	} {
		rec := f.do("DELETE", tc.target, "", "admin-1")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), tc.want) ||
			!strings.Contains(rec.Body.String(), "Check the supplied fields.") {
			t.Errorf("%s = %d %s, mau 422 memuat %s",
				tc.target, rec.Code, rec.Body.String(), tc.want)
		}
	}
	if f.store.removeCalls != 0 {
		t.Errorf("validasi gagal tetap memanggil store %d kali", f.store.removeCalls)
	}
	// Query duplikat: nilai pertama.
	rec := f.do("DELETE",
		"/api/customers/"+custID+"/bot-access?phone=628000000001&phone=abc",
		"", "admin-1")
	if rec.Code != 200 || rec.Body.String() != `{"ok":true}` {
		t.Errorf("hapus sukses = %d %s", rec.Code, rec.Body.String())
	}
	f.store.removeResult = false
	rec = f.do("DELETE",
		"/api/customers/"+custID+"/bot-access?phone=628000000001", "", "admin-1")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "PHONE_NOT_FOUND") {
		t.Errorf("tidak terdaftar = %d %s", rec.Code, rec.Body.String())
	}
	// Audit gagal sesudah delete: 500 generik bersarang, canary absen.
	f.store.removeResult = true
	f.store.err = errors.New(writeCanary)
	rec = f.do("DELETE",
		"/api/customers/"+custID+"/bot-access?phone=628000000001", "", "admin-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), writeCanary) ||
		!strings.Contains(rec.Body.String(), "Something went wrong. Try again.") {
		t.Errorf("audit gagal = %d %s", rec.Code, rec.Body.String())
	}
	f.store.err = nil
}

func TestCustomersWriteCapture(t *testing.T) {
	f := newWriteFixture(t)
	for _, body := range []string{
		`{"duration":"15"}`, `{"duration":20}`, `{}`, ``, `{rusak`,
		`[]`, `"15"`, `15`, `{"duration":15.5}`,
	} {
		rec := f.do("POST", "/api/customers/"+custID+"/capture", body, "admin-1")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
			!strings.Contains(rec.Body.String(), "Durasi rekam harus 15, 30, atau 60 detik.") {
			t.Errorf("durasi %s = %d %s, mau 400", body, rec.Code, rec.Body.String())
		}
	}
	if f.store.auditCalls != 0 || f.torch.calls != 0 {
		t.Errorf("durasi rusak audit=%d torch=%d, mau 0/0",
			f.store.auditCalls, f.torch.calls)
	}
	// Body null bug legacy: 500 generik, nol audit.
	rec := f.do("POST", "/api/customers/"+custID+"/capture", `null`, "admin-1")
	if rec.Code != 500 || f.store.auditCalls != 0 {
		t.Errorf("body null = %d audit=%d, mau 500/0", rec.Code, f.store.auditCalls)
	}
	// Sukses: audit tepat 1 sebelum detail+torch, recordedBy userId.
	*f.events = nil
	rec = f.do("POST", "/api/customers/"+custID+"/capture",
		`{"duration":15.0,"asing":1}`, "admin-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"recordedBy":"admin-1"`) ||
		!strings.Contains(rec.Body.String(), `"flowCount":1`) ||
		!strings.Contains(rec.Body.String(), `"peerIp":"203.0.113.9"`) {
		t.Fatalf("capture sukses = %d %s", rec.Code, rec.Body.String())
	}
	if got := strings.Join(*f.events, ","); got != "audit,detail,torch" {
		t.Errorf("urutan = %s, mau audit,detail,torch", got)
	}
	if f.torch.input.CustomerID != custID || f.torch.input.UserID != "admin-1" ||
		f.torch.input.RecordedBy != "admin-1" || f.store.auditActor != "admin-1" {
		t.Errorf("input torch/audit = %+v actor=%s", f.torch.input, f.store.auditActor)
	}
	// Pelanggan hilang: audit 1, torch 0, 409 bukan 404.
	f.store.detailNil = true
	auditBefore, torchBefore := f.store.auditCalls, f.torch.calls
	rec = f.do("POST", "/api/customers/hilang@uji/capture",
		`{"duration":30}`, "admin-1")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "CAPTURE_ERROR") ||
		!strings.Contains(rec.Body.String(), "Pelanggan tidak ditemukan.") ||
		f.store.auditCalls != auditBefore+1 || f.torch.calls != torchBefore {
		t.Errorf("hilang = %d %s audit+%d torch+%d", rec.Code, rec.Body.String(),
			f.store.auditCalls-auditBefore, f.torch.calls-torchBefore)
	}
	f.store.detailNil = false
	// Error torch dipetakan kode mentah legacy, detail tidak bocor.
	for _, tc := range []struct {
		err  error
		want string
	}{
		{netflow.ErrCustomerOffline, "customer_offline"},
		{errors.New("torch: not enough permissions " + writeCanary),
			"router_permission_denied"},
		{errors.New(writeCanary), "internal_error"},
	} {
		f.torch.err = tc.err
		rec := f.do("POST", "/api/customers/titik.satu@uji/capture",
			`{"duration":60}`, "admin-1")
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), tc.want) ||
			strings.Contains(rec.Body.String(), writeCanary) {
			t.Errorf("torch err %v = %d %s, mau 409 %s tanpa canary",
				tc.err, rec.Code, rec.Body.String(), tc.want)
		}
		if f.store.detailID != "titik.satu@uji" {
			t.Errorf("detail id = %s, mau PPPoE mentah", f.store.detailID)
		}
	}
	f.torch.err = nil
	// Torch belum terkonfigurasi: 409 pesan legacy, audit tetap 1.
	guard, _ := newTestGuard(t, batch2GuardStore())
	noTorch := NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:          guard,
		CustomersWrite: f.store,
		Now:            func() time.Time { return guardTestNow },
	})
	req := httptest.NewRequest("POST", "/api/customers/"+custID+"/capture",
		strings.NewReader(`{"duration":15}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", guardTestOrigin)
	rec = httptest.NewRecorder()
	noTorch.ServeHTTP(rec, req)
	if rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "Backend realtime belum dikonfigurasi.") {
		t.Errorf("torch kosong = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCustomersWriteSync(t *testing.T) {
	f := newWriteFixture(t)
	for _, body := range []string{
		``, `{rusak`, `null`, `[]`, `{"pullFresh":"true"}`,
		`{"pullFresh":1}`, `{"pullFresh":false}`,
	} {
		rec := f.do("POST", "/api/customers/sync-billing-names", body, "user-1")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
			!strings.Contains(rec.Body.String(), `"message":"Berhasil mencocokkan 1 dari 2`) {
			t.Errorf("sync body %s = %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if f.store.pullCalls != 0 {
		t.Errorf("pullFresh false/rusak pull=%d, mau 0", f.store.pullCalls)
	}
	// pullFresh true: pull dulu baru sync, message tingkat atas ada.
	*f.events = nil
	rec := f.do("POST", "/api/customers/sync-billing-names",
		`{"pullFresh":true,"asing":1}`, "user-1")
	if rec.Code != 200 || f.store.pullCalls != 1 ||
		strings.Join(*f.events, ",") != "pull,sync" ||
		strings.Count(rec.Body.String(), `"message":`) != 2 {
		t.Errorf("pullFresh true = %d %s events=%v",
			rec.Code, rec.Body.String(), *f.events)
	}
	// Pull gagal: 500 datar generik, sync tidak jalan, canary absen.
	f.store.pullErr = errors.New(writeCanary)
	syncBefore := f.store.syncCalls
	rec = f.do("POST", "/api/customers/sync-billing-names",
		`{"pullFresh":true}`, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), writeCanary) ||
		!strings.Contains(rec.Body.String(), `"ok":false`) ||
		f.store.syncCalls != syncBefore {
		t.Errorf("pull gagal = %d %s sync+%d",
			rec.Code, rec.Body.String(), f.store.syncCalls-syncBefore)
	}
	f.store.pullErr = nil
	f.store.err = errors.New(writeCanary)
	rec = f.do("POST", "/api/customers/sync-billing-names",
		`{"pullFresh":false}`, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), writeCanary) {
		t.Errorf("sync gagal = %d %s", rec.Code, rec.Body.String())
	}
	f.store.err = nil
}
