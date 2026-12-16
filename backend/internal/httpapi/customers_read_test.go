package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/customers"
	"noc-isp/backend/internal/store"
)

// Fixture sintetis saja; nilai PII palsu + canary untuk cek bocor.
const custID = "11111111-1111-4111-8111-111111111111"
const custRouterID = "22222222-2222-4222-8222-222222222222"

type fakeCustomersReadStore struct {
	err          error
	geocodedQ    store.GeocodedQuery
	detailID     string
	captureActor string
	syncCalls    int
	existsNil    bool
}

func (f *fakeCustomersReadStore) ListCustomers(context.Context) ([]store.CustomerListItem, error) {
	addr := "Jl. Sintetis 1"
	return []store.CustomerListItem{{
		ID: custID, Name: "Pelanggan Sintetis", PPPoEUsername: "titik.satu@uji",
		Phones: []string{"628000000001"}, RouterID: custRouterID,
		Address: &addr, BillingStatus: "lunas", IsOnline: true,
	}}, f.err
}

func (f *fakeCustomersReadStore) GeocodedCustomers(_ context.Context, q store.GeocodedQuery) (*store.GeocodedResult, error) {
	f.geocodedQ = q
	return &store.GeocodedResult{
		Items:   []store.GeocodedItem{},
		Summary: store.GeocodedSummary{Limit: q.Limit, Offset: q.Offset},
	}, f.err
}

func (f *fakeCustomersReadStore) CustomerMapDetail(_ context.Context, id string) (*store.CustomerDetail, error) {
	f.detailID = id
	if id == "hilang@uji" {
		return nil, f.err
	}
	return &store.CustomerDetail{
		ID: custID, Name: "Pelanggan Sintetis",
		PPPoEUsername: "titik.satu@uji", Phones: []string{},
		RouterID: custRouterID, BillingStatus: "isolir",
		LastUpdatedAt: guardTestNow,
	}, f.err
}

func (f *fakeCustomersReadStore) CustomerCoordinates(_ context.Context, id string) (*store.CustomerCoordinates, error) {
	if id == custRouterID {
		return nil, f.err
	}
	return &store.CustomerCoordinates{ID: custID, Name: "Pelanggan Sintetis",
		PPPoEUsername: "titik.satu@uji"}, f.err
}

func (f *fakeCustomersReadStore) CustomerOnu(context.Context, string) (*store.CustomerOnu, error) {
	rx := -28.5
	return &store.CustomerOnu{
		ID: custRouterID, OltID: custRouterID, OltName: "OLT Sintetis",
		PonIndex: 1, OnuIndex: 2, CustomerID: func() *string { v := custID; return &v }(),
		RxPower: &rx, Status: "online", CapturedAt: guardTestNow,
		IsWeak: true,
	}, f.err
}

func (f *fakeCustomersReadStore) ListBotPhones(context.Context, string) ([]store.BotPhone, error) {
	return []store.BotPhone{{Phone: "628000000001", Role: "primary"}}, f.err
}

func (f *fakeCustomersReadStore) CpeHosts(context.Context, string) (json.RawMessage, error) {
	return json.RawMessage(`[{"hostname":"sintetis"}]`), f.err
}

func (f *fakeCustomersReadStore) CpeTasks(context.Context, string) ([]store.CpeTask, error) {
	return []store.CpeTask{{ID: custRouterID, Action: "list_hosts",
		Status: "success", CreatedAt: guardTestNow,
		UpdatedAt: guardTestNow}}, f.err
}

func (f *fakeCustomersReadStore) CaptureHistory(_ context.Context, actorID, _ string) ([]store.CaptureItem, error) {
	f.captureActor = actorID
	return []store.CaptureItem{}, f.err
}

func (f *fakeCustomersReadStore) SyncBillingNames(context.Context, time.Time) (*store.SyncNamesResult, error) {
	f.syncCalls++
	return &store.SyncNamesResult{
		TotalCustomers: 2, MatchedCount: 1, UpdatedCount: 1,
		Unmatched:        []store.SyncUnmatched{},
		UpdatedCustomers: []store.SyncUpdated{},
	}, f.err
}

func (f *fakeCustomersReadStore) CustomerExists(context.Context, string) (*store.CustomerRef, error) {
	if f.existsNil {
		return nil, f.err
	}
	return &store.CustomerRef{ID: custID, RouterID: custRouterID,
		PPPoEUsername: "titik.satu@uji"}, f.err
}

func (f *fakeCustomersReadStore) TrafficHistory(context.Context, string, string, int64) (*store.TrafficHistory, error) {
	h := &store.TrafficHistory{}
	h.Series.Times = []float64{}
	h.Series.Rx = []float64{}
	h.Series.Tx = []float64{}
	return h, f.err
}

func (f *fakeCustomersReadStore) Evidence(context.Context, string, string, int64) (*store.CustomerEvidence, error) {
	return &store.CustomerEvidence{Range: "24h"}, f.err
}

func (f *fakeCustomersReadStore) IncidentSeries(context.Context, string, int64, int64) ([]store.IncidentSeriesPoint, error) {
	return []store.IncidentSeriesPoint{}, f.err
}

type fakeLiveSource struct{ err error }

func (f fakeLiveSource) GetLiveStatus(context.Context) (map[string]customers.CustomerLiveStatus, error) {
	return map[string]customers.CustomerLiveStatus{custID: {}}, f.err
}

type fakeRouterReader struct {
	body []byte
	err  error
}

func (f *fakeRouterReader) Read(context.Context, string, string, url.Values) ([]byte, error) {
	return f.body, f.err
}
func (f *fakeRouterReader) Measure(context.Context, string, string, map[string]any) ([]byte, error) {
	return nil, f.err
}
func (f *fakeRouterReader) ServiceAddress(context.Context, string, string) (string, error) {
	return "", f.err
}

type custFixture struct {
	handler  http.Handler
	store    *fakeCustomersReadStore
	routers  *fakeRouterReader
	recorder *fakeRecorder
}

func newCustFixture(t *testing.T) *custFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, batch2GuardStore())
	fake := &fakeCustomersReadStore{}
	routers := &fakeRouterReader{body: []byte(`[
		{"name":"<pppoe-titik.satu@uji>","target":"10.0.0.2/32",
		 "rate":"1000000/5000000","max-limit":"10M/20M",
		 "bytes":"111/222","comment":"sintetis"}]`)}
	handler := NewHandler(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:         guard,
		CustomersRead: fake,
		Customers:     NewCustomersAPI(fakeLiveSource{}),
		Routers:       routers,
		Now:           func() time.Time { return guardTestNow },
	})
	return &custFixture{handler, fake, routers, recorder}
}

func (f *custFixture) do(method, target, user string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+sessionJWT(user))
		req.Header.Set("Origin", guardTestOrigin)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *custFixture) doKey(method, target, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var custEndpoints = []struct {
	target  string
	session bool // true = sesi-saja, false = permission
}{
	{"/api/customers", true},
	{"/api/customers/geocoded", true},
	{"/api/customers/live-status", true},
	{"/api/customers/sync-billing-names", true},
	{"/api/customers/" + custID, true},
	{"/api/customers/" + custID + "/detail", true},
	{"/api/customers/" + custID + "/location", true},
	{"/api/customers/" + custID + "/onu", true},
	{"/api/customers/" + custID + "/traffic", true},
	{"/api/customers/" + custID + "/evidence", true},
	{"/api/customers/" + custID + "/incident-series?from=1&to=2", true},
	{"/api/customers/" + custID + "/bot-access", false},
	{"/api/customers/" + custID + "/cpe/hosts", false},
	{"/api/customers/" + custID + "/cpe/tasks", false},
	{"/api/customers/" + custID + "/capture", false},
}

func TestCustomersReadPermissionMatrix(t *testing.T) {
	f := newCustFixture(t)
	if len(custEndpoints) != 15 {
		t.Fatalf("endpoint = %d, mau 15", len(custEndpoints))
	}
	for _, ep := range custEndpoints {
		if rec := f.do("GET", ep.target, ""); rec.Code != 401 {
			t.Errorf("anon %s = %d, mau 401", ep.target, rec.Code)
		}
		// user (tanpa permission khusus): 11 sesi lolos, 4 permission 403.
		want := 403
		if ep.session {
			want = 200
		}
		if rec := f.do("GET", ep.target, "user-1"); rec.Code != want {
			t.Errorf("user %s = %d, mau %d body=%s",
				ep.target, rec.Code, want, rec.Body.String())
		}
		// api-key read pemilik user: sama (termasuk GET sync menulis).
		if rec := f.doKey("GET", ep.target, "noc_readkey"); rec.Code != want {
			t.Errorf("api-key read %s = %d, mau %d", ep.target, rec.Code, want)
		}
		for _, user := range []string{"admin-1", "dev-1", "super-1"} {
			if rec := f.do("GET", ep.target, user); rec.Code != 200 {
				t.Errorf("%s %s = %d, mau 200", user, ep.target, rec.Code)
			}
		}
		if rec := f.doKey("GET", ep.target, "noc_adminkey"); rec.Code != 200 {
			t.Errorf("api-key admin %s = %d, mau 200", ep.target, rec.Code)
		}
		if rec := f.do("GET", ep.target, "banned-1"); rec.Code != 401 &&
			rec.Code != 403 {
			t.Errorf("banned %s = %d, mau ditolak", ep.target, rec.Code)
		}
		if rec := f.doKey("GET", ep.target, "noc_tidakada"); rec.Code != 401 {
			t.Errorf("key cabut %s = %d, mau 401", ep.target, rec.Code)
		}
	}
	// Origin asing GET tetap lolos (safe method).
	req := httptest.NewRequest("GET", "/api/customers", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("origin asing GET = %d, mau 200", rec.Code)
	}
	// Method lain Go-direct 405 tercatat.
	if rec := f.do("POST", "/api/customers/"+custID+"/location", "admin-1"); rec.Code != 405 {
		t.Errorf("POST location Go-direct = %d, mau 405", rec.Code)
	}
	if rec := f.do("DELETE", "/api/customers/"+custID+"/bot-access", "admin-1"); rec.Code != 405 {
		t.Errorf("DELETE bot-access Go-direct = %d, mau 405", rec.Code)
	}
	// Tanpa guard store: rute absen 404.
	guard, _ := newTestGuard(t, batch2GuardStore())
	noStore := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:  guard,
	})
	req = httptest.NewRequest("GET", "/api/customers", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	rec = httptest.NewRecorder()
	noStore.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("tanpa store = %d, mau 404", rec.Code)
	}
}

func TestCustomersReadValidationAndShapes(t *testing.T) {
	f := newCustFixture(t)
	// Kontrak gateway: urutan kunci + billing mentah.
	rec := f.do("GET", "/api/customers", "user-1")
	body := rec.Body.String()
	if !strings.HasPrefix(body, `{"ok":true,"success":true,"data":[{"id":`) ||
		!strings.Contains(body, `"phones":["628000000001"],"routerId":`) ||
		!strings.Contains(body, `"billingStatus":"lunas","opticalPowerDbm":null`) {
		t.Errorf("bentuk list gateway = %s", body)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	// Geocoded rusak -> 400 details zod format.
	rec = f.do("GET", "/api/customers/geocoded?status=x&limit=0&offset=-1", "user-1")
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(),
			`"error":"Parameter query daftar pelanggan berkoordinat tidak valid."`) ||
		!strings.Contains(rec.Body.String(),
			`"status":{"_errors":["Invalid option: expected one of \"all\"|\"online\"`) ||
		!strings.Contains(rec.Body.String(),
			`"limit":{"_errors":["Too small: expected number to be >0"]}`) ||
		!strings.Contains(rec.Body.String(),
			`"offset":{"_errors":["Too small: expected number to be >=0"]}`) {
		t.Errorf("geocoded 400 = %d %s", rec.Code, rec.Body.String())
	}
	// Root cabang geocoded rusak -> default diam-diam.
	rec = f.do("GET", "/api/customers?geocoded=true&status=x&limit=0", "user-1")
	if rec.Code != 200 || f.store.geocodedQ.Limit != 500 ||
		f.store.geocodedQ.Status != "all" {
		t.Errorf("root geocoded rusak = %d q=%+v", rec.Code, f.store.geocodedQ)
	}
	// Root geocoded sah meneruskan filter ter-trim.
	rec = f.do("GET", "/api/customers?geocoded=true&search=%20sintetis%20&limit=10", "user-1")
	if rec.Code != 200 || f.store.geocodedQ.Search != "sintetis" ||
		f.store.geocodedQ.Limit != 10 {
		t.Errorf("root geocoded sah = %d q=%+v", rec.Code, f.store.geocodedQ)
	}
	// geocoded selain "true" persis = cabang biasa.
	rec = f.do("GET", "/api/customers?geocoded=TRUE", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"phones"`) {
		t.Errorf("geocoded=TRUE = %d %s", rec.Code, rec.Body.String())
	}
	// Detail PPPoE ber-titik + forceMock diabaikan + dataSource dobel.
	rec = f.do("GET", "/api/customers/titik.satu%40uji/detail?forceMock=false", "user-1")
	if rec.Code != 200 || f.store.detailID != "titik.satu@uji" ||
		strings.Count(rec.Body.String(), `"dataSource"`) != 2 ||
		!strings.Contains(rec.Body.String(), `"provider":"PostgreSQL Live"`) {
		t.Errorf("detail = %d id=%q %s", rec.Code, f.store.detailID, rec.Body.String())
	}
	rec = f.do("GET", "/api/customers/hilang%40uji", "user-1")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(),
		"Pelanggan dengan identifikasi 'hilang@uji' tidak ditemukan di sistem.") {
		t.Errorf("detail 404 = %d %s", rec.Code, rec.Body.String())
	}
	// Sync GET menulis: pesan persis.
	rec = f.doKey("GET", "/api/customers/sync-billing-names", "noc_readkey")
	if rec.Code != 200 || f.store.syncCalls == 0 ||
		!strings.Contains(rec.Body.String(),
			"Berhasil mencocokkan 1 dari 2 pelanggan dengan ID data RunsNet Billing (1 diperbarui).") {
		t.Errorf("sync = %d %s", rec.Code, rec.Body.String())
	}
	// Capture aktor diteruskan.
	rec = f.do("GET", "/api/customers/"+custID+"/capture", "admin-1")
	if rec.Code != 200 || f.store.captureActor != "admin-1" {
		t.Errorf("capture = %d actor=%q", rec.Code, f.store.captureActor)
	}
	// ONU trouble kritis.
	rec = f.do("GET", "/api/customers/"+custID+"/onu", "user-1")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"category":"optical_critical"`) ||
		!strings.Contains(rec.Body.String(), "RX -28.5 dBm") {
		t.Errorf("onu = %d %s", rec.Code, rec.Body.String())
	}
	// Validasi 422 bentuk wrapper.
	cases := []struct{ target, want string }{
		{"/api/customers/abc/onu", `"field":"","message":"Invalid UUID"`},
		{"/api/customers/abc/bot-access", `"field":"","message":"Invalid UUID"`},
		{"/api/customers/abc/traffic?range=x",
			`"field":"id","message":"Invalid UUID"},{"field":"range","message":"Invalid option: expected one of \"live\"`},
		{"/api/customers/" + custID + "/evidence?range=live",
			`"field":"range","message":"Invalid option: expected one of \"24h\"`},
		{"/api/customers/" + custID + "/incident-series",
			`"field":"from","message":"Invalid input: expected number, received NaN"},{"field":"to","message":"Invalid input"`},
		{"/api/customers/" + custID + "/incident-series?from=10&to=5",
			`"'to' harus lebih besar atau sama dengan 'from'."`},
		{"/api/customers/" + custID + "/incident-series?from=0&to=99999999",
			`"Rentang waktu maksimal 90 hari."`},
		{"/api/customers/" + custID + "/incident-series?from=-1&to=-2",
			`"field":"from","message":"Too small: expected number to be >=0"},{"field":"to","message":"Too small: expected number to be >=0"`},
	}
	for _, c := range cases {
		user := "user-1"
		if strings.Contains(c.target, "bot-access") {
			user = "admin-1"
		}
		rec := f.do("GET", c.target, user)
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) ||
			!strings.Contains(rec.Body.String(),
				`"message":"Check the supplied fields."`) ||
			!strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s = %d %s, mau memuat %s",
				c.target, rec.Code, rec.Body.String(), c.want)
		}
	}
	// Traffic 404 polos + live queue + 502 domain.
	f.store.existsNil = true
	rec = f.do("GET", "/api/customers/"+custID+"/traffic", "user-1")
	if rec.Code != 404 ||
		rec.Body.String() != `{"error":"Pelanggan tidak ditemukan."}` {
		t.Errorf("traffic 404 = %d %s", rec.Code, rec.Body.String())
	}
	f.store.existsNil = false
	rec = f.do("GET", "/api/customers/"+custID+"/traffic?range=live", "user-1")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"downloadBps":5000000`) ||
		!strings.Contains(rec.Body.String(), `"maxUploadBps":10000000`) ||
		!strings.Contains(rec.Body.String(), `"sessionDownloadBytes":222`) {
		t.Errorf("traffic live = %d %s", rec.Code, rec.Body.String())
	}
	f.routers.err = errors.New("canary-router-gagal")
	rec = f.do("GET", "/api/customers/"+custID+"/traffic?range=live", "user-1")
	if rec.Code != 502 ||
		rec.Body.String() != `{"error":"Router pelanggan tidak bisa dibaca saat ini."}` {
		t.Errorf("traffic live 502 domain = %d %s", rec.Code, rec.Body.String())
	}
	f.routers.err = nil
	f.routers.body = []byte(`[]`)
	rec = f.do("GET", "/api/customers/"+custID+"/traffic?range=live", "user-1")
	if rec.Code != 200 || rec.Body.String() != `{"data":null}` {
		t.Errorf("traffic live null = %d %s", rec.Code, rec.Body.String())
	}
}

// Refine incident-series persis zod legacy: jalan selama from/to
// terparse integer (atau to=open) walau id/batas lain invalid;
// abort bila from/to NaN/Infinity/non-int/absen. guardTestNow =
// 1800000000, jadi from=1792224000 tepat 90 hari sebelum open.
func TestCustomersReadIncidentSeriesRefine(t *testing.T) {
	f := newCustFixture(t)
	const (
		uuidMsg  = `{"field":"id","message":"Invalid UUID"}`
		fromNeg  = `{"field":"from","message":"Too small: expected number to be >=0"}`
		toNeg    = `{"field":"to","message":"Too small: expected number to be >=0"}`
		fromNaN  = `{"field":"from","message":"Invalid input: expected number, received NaN"}`
		fromInt  = `{"field":"from","message":"Invalid input: expected int, received number"}`
		toInv    = `{"field":"to","message":"Invalid input"}`
		refineTo = `{"field":"","message":"'to' harus lebih besar atau sama dengan 'from'."}`
		refine90 = `{"field":"","message":"Rentang waktu maksimal 90 hari."}`
	)
	cases := []struct {
		target  string
		details string // "" = 200 data kosong
	}{
		// Dua blocker gerbang korpus.
		{"/api/customers/" + custID + "/incident-series?from=-1&to=open",
			"[" + fromNeg + "," + refine90 + "]"},
		{"/api/customers/bukan-uuid/incident-series?from=0&to=open",
			"[" + uuidMsg + "," + refine90 + "]"},
		// Field lain invalid, refine lolos: tanpa entri refine.
		{"/api/customers/bukan-uuid/incident-series?from=1799999900&to=open",
			"[" + uuidMsg + "]"},
		{"/api/customers/bukan-uuid/incident-series?from=100&to=200",
			"[" + uuidMsg + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-100&to=-50",
			"[" + fromNeg + "," + toNeg + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-1&to=100",
			"[" + fromNeg + "]"},
		// Refine to>=from bersama field invalid.
		{"/api/customers/bukan-uuid/incident-series?from=200&to=100",
			"[" + uuidMsg + "," + refineTo + "]"},
		{"/api/customers/" + custID + "/incident-series?from=0&to=-1",
			"[" + toNeg + "," + refineTo + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-1&to=-2",
			"[" + fromNeg + "," + toNeg + "," + refineTo + "]"},
		// Refine 90 hari bersama field invalid.
		{"/api/customers/" + custID + "/incident-series?from=-7776001&to=0",
			"[" + fromNeg + "," + refine90 + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-7776002&to=-1",
			"[" + fromNeg + "," + toNeg + "," + refine90 + "]"},
		{"/api/customers/bukan-uuid/incident-series?from=0&to=7776001",
			"[" + uuidMsg + "," + refine90 + "]"},
		// Abort zod: refine tidak jalan.
		{"/api/customers/" + custID + "/incident-series?from=abc&to=open",
			"[" + fromNaN + "]"},
		{"/api/customers/" + custID + "/incident-series?from=1.5&to=open",
			"[" + fromInt + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-0.5&to=open",
			"[" + fromInt + "]"},
		{"/api/customers/" + custID + "/incident-series?from=Infinity&to=open",
			`[{"field":"from","message":"Invalid input: expected number, received Infinity"}]`},
		{"/api/customers/" + custID + "/incident-series?from=100&to=abc",
			"[" + toInv + "]"},
		{"/api/customers/" + custID + "/incident-series?from=100&to=1.5",
			"[" + toInv + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-1",
			"[" + fromNeg + "," + toInv + "]"},
		{"/api/customers/" + custID + "/incident-series?to=-1",
			"[" + fromNaN + "," + toNeg + "]"},
		{"/api/customers/bukan-uuid/incident-series?from=abc&to=open",
			"[" + uuidMsg + "," + fromNaN + "]"},
		// Lewat safe-int: pesan int zod + nilai tetap dipakai refine.
		{"/api/customers/" + custID + "/incident-series?from=0&to=9007199254740992",
			`[{"field":"to","message":"Too big: expected int to be <=9007199254740991"},` + refine90 + "]"},
		{"/api/customers/" + custID + "/incident-series?from=9007199254740992&to=0",
			`[{"field":"from","message":"Too big: expected int to be <=9007199254740991"},` + refineTo + "]"},
		{"/api/customers/" + custID + "/incident-series?from=-9007199254740992&to=open",
			`[{"field":"from","message":"Too small: expected int to be >=-9007199254740991"},` + fromNeg + "," + refine90 + "]"},
		{"/api/customers/" + custID + "/incident-series?from=0&to=-9007199254740992",
			`[{"field":"to","message":"Too small: expected int to be >=-9007199254740991"},` + toNeg + "," + refineTo + "]"},
		// Batas sah persis.
		{"/api/customers/" + custID + "/incident-series?from=1792224000&to=open", ""},
		{"/api/customers/" + custID + "/incident-series?from=1792223999&to=open",
			"[" + refine90 + "]"},
		{"/api/customers/" + custID + "/incident-series?from=0&to=7776000", ""},
	}
	for _, c := range cases {
		rec := f.do("GET", c.target, "user-1")
		if c.details == "" {
			if rec.Code != 200 || rec.Body.String() != `{"data":[]}` {
				t.Errorf("%s = %d %s, mau 200 data kosong",
					c.target, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), `"details":`+c.details) {
			t.Errorf("%s = %d %s, mau details %s",
				c.target, rec.Code, rec.Body.String(), c.details)
		}
	}
	// coerceIntZod bersama geocoded: pesan safe-int yang sama.
	rec := f.do("GET", "/api/customers/geocoded?limit=1e21&offset=-1e21", "user-1")
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(),
			`"limit":{"_errors":["Too big: expected int to be <=9007199254740991","Too big: expected number to be <=2000"]}`) ||
		!strings.Contains(rec.Body.String(),
			`"offset":{"_errors":["Too small: expected int to be >=-9007199254740991","Too small: expected number to be >=0"]}`) {
		t.Errorf("geocoded safe-int = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCustomersReadErrorShapesNoLeak(t *testing.T) {
	f := newCustFixture(t)
	f.store.err = errors.New("canary-db-secret-detail")
	// Flat generik (root/detail/location/sync/geocoded).
	for _, target := range []string{
		"/api/customers", "/api/customers/geocoded",
		"/api/customers/" + custID, "/api/customers/" + custID + "/location",
		"/api/customers/sync-billing-names",
	} {
		rec := f.do("GET", target, "user-1")
		if rec.Code != 500 ||
			rec.Body.String() != `{"ok":false,"error":"Terjadi kesalahan. Silakan coba lagi."}` {
			t.Errorf("flat %s = %d %s", target, rec.Code, rec.Body.String())
		}
	}
	// Nested generik wrapper (onu/bot/hosts/tasks/capture/evidence).
	for _, target := range []string{
		"/api/customers/" + custID + "/onu",
		"/api/customers/" + custID + "/bot-access",
		"/api/customers/" + custID + "/cpe/hosts",
		"/api/customers/" + custID + "/cpe/tasks",
		"/api/customers/" + custID + "/capture",
		"/api/customers/" + custID + "/evidence",
		"/api/customers/" + custID + "/traffic",
	} {
		rec := f.do("GET", target, "admin-1")
		if rec.Code != 500 ||
			!strings.Contains(rec.Body.String(), `"code":"INTERNAL_ERROR"`) ||
			!strings.Contains(rec.Body.String(),
				`"message":"Something went wrong. Try again."`) ||
			strings.Contains(rec.Body.String(), "canary") {
			t.Errorf("nested %s = %d %s", target, rec.Code, rec.Body.String())
		}
	}
	// Live-status error -> nested generik, bukan customers_live_failed.
	guard, _ := newTestGuard(t, batch2GuardStore())
	handler := NewHandler(Options{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:         guard,
		CustomersRead: &fakeCustomersReadStore{},
		Customers: NewCustomersAPI(fakeLiveSource{
			err: errors.New("canary-live")}),
		Now: func() time.Time { return guardTestNow },
	})
	req := httptest.NewRequest("GET", "/api/customers/live-status", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(rec.Body.String(), "customers_live_failed") {
		t.Errorf("live error = %d %s", rec.Code, rec.Body.String())
	}
}
