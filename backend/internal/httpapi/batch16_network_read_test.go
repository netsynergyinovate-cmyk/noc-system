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
	"net/url"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

// Batch 16 handler Jalur A 24 GET: matriks guard 20 sesi/4
// cpe:manage, validasi, shaping, mock/demo, stub 405 +
// literal-vs-wildcard, canary secret/PII log, audit nol,
// CPE simulator/real/refresh Q1/Q2.

const (
	b16RouterID   = "550e8400-e29b-41d4-a716-446655440101"
	b16OltID      = "550e8400-e29b-41d4-a716-446655440102"
	b16OnuID      = "550e8400-e29b-41d4-a716-446655440103"
	b16CustomerID = "550e8400-e29b-41d4-a716-446655440104"
	b16MissingID  = "550e8400-e29b-41d4-a716-446655440199"
)

var b16Now = time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

func f64Ptr(n float64) *float64 { return &n }
func intPtr(n int) *int         { return &n }

type fakeNetworkStore struct {
	err            error
	credsOK        bool
	ponRows        []store.PonPortRow
	listOnusParams store.ListOnusParams
	tasksParams    store.ListCpeTasksParams
	hsgqErr        error
}

func (f *fakeNetworkStore) ListDevices(context.Context) ([]store.RouterDevice, []store.OltDevice, error) {
	if f.err != nil {
		return nil, nil, f.err
	}
	return nil, []store.OltDevice{{ID: b16OltID, Name: "OLT Sintetis",
		Host: "10.0.0.2", Brand: "HSGQ", Driver: "hsgq",
		Username: "admin", Status: "aktif", CreatedAt: b16Now,
		PonPortCount: 8, OnuTotal: 64, OnuOnline: 50}}, nil
}
func (f *fakeNetworkStore) DevicesStatus(context.Context, time.Time) (*store.DevicesStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &store.DevicesStatus{Routers: []store.DeviceStatusItem{
		{ID: b16RouterID, Name: "Router Sintetis", Host: "10.0.0.1",
			Status: "aktif", Reachability: "reachable"}}}, nil
}
func (f *fakeNetworkStore) RouterByID(_ context.Context, id string) (*store.RouterPublic, error) {
	if f.err != nil || id == b16MissingID {
		return nil, f.err
	}
	return &store.RouterPublic{ID: id, Name: "Router Sintetis",
		Host: "10.0.0.1", Username: "admin", Protocol: "rest",
		Status: "aktif", CreatedAt: b16Now}, nil
}
func (f *fakeNetworkStore) OltByID(_ context.Context, id string) (*store.OltPublic, error) {
	if f.err != nil || id == b16MissingID {
		return nil, f.err
	}
	return &store.OltPublic{ID: id, Name: "OLT Sintetis",
		Host: "10.0.0.2", Brand: "HSGQ", Driver: "hsgq",
		Username: "admin", Status: "aktif", CreatedAt: b16Now}, nil
}
func (f *fakeNetworkStore) RouterCredsState(_ context.Context, id string) (store.RouterCredsState, error) {
	if f.err != nil {
		return store.RouterCredsState{}, f.err
	}
	if id == b16MissingID {
		return store.RouterCredsState{}, nil
	}
	return store.RouterCredsState{Exists: true, Status: "aktif",
		CredsOK: f.credsOK}, nil
}
func (f *fakeNetworkStore) PppoeCustomers(context.Context) ([]store.PppoeCustomer, error) {
	return []store.PppoeCustomer{{Name: "Pelanggan Sintetis",
		Username: "sintetis01@runsnet.id",
		Address:  strPtr("Jl. Sintetis No. 1")}}, nil
}
func (f *fakeNetworkStore) ResourceRouters(context.Context) ([]store.ResourceRouter, error) {
	return []store.ResourceRouter{{ID: b16RouterID,
		Name: "Router Sintetis", Host: "10.0.0.1",
		Protocol: "rest", Status: "aktif"}}, f.err
}
func (f *fakeNetworkStore) LatestTrafficMbps(context.Context, string) (float64, float64, bool, error) {
	return 10.04, 2.06, true, nil
}
func (f *fakeNetworkStore) ActiveRouterIDs(context.Context) ([]string, error) {
	return []string{b16RouterID}, f.err
}
func b16OnuRow() store.OnuRow {
	return store.OnuRow{ID: b16OnuID, Model: strPtr("CDTC Sintetis"),
		OltID: b16OltID, OltName: "OLT Sintetis", PonIndex: 1,
		OnuIndex: 2, Description: strPtr("1101-SINTETIS"),
		SerialNumber:  strPtr("AA:BB:CC:DD:EE:01"),
		CustomerID:    strPtr(b16CustomerID),
		CustomerName:  strPtr("Pelanggan Sintetis"),
		PppoeUsername: strPtr("sintetis01@runsnet.id"),
		RxPower:       f64Ptr(-28.5), TxPower: f64Ptr(2.1),
		Status: "online", CapturedAt: b16Now, IsWeak: true}
}
func (f *fakeNetworkStore) OnuByID(_ context.Context, id string) (*store.OnuRow, error) {
	if f.err != nil || id == b16MissingID {
		return nil, f.err
	}
	row := b16OnuRow()
	row.ID = id
	return &row, nil
}
func (f *fakeNetworkStore) ListOnus(_ context.Context, p store.ListOnusParams) ([]store.OnuRow, int64, error) {
	f.listOnusParams = p
	return []store.OnuRow{b16OnuRow()}, 1, f.err
}
func (f *fakeNetworkStore) StaleOnuInputs(context.Context) ([]store.StaleOnuInput, error) {
	since := b16Now.Add(-40 * 24 * time.Hour)
	return []store.StaleOnuInput{
		{ID: b16OnuID, OltID: b16OltID, PonIndex: 1, OnuIndex: 2,
			Description:  strPtr("1101-LAMA"),
			SerialNumber: strPtr("AA:BB:CC:DD:EE:01"),
			Status:       "offline", OfflineSince: &since,
			CustomerPppoe: strPtr("17060001101@runsnet.id")},
		{ID: b16MissingID, OltID: b16OltID, PonIndex: 1, OnuIndex: 3,
			Description:   strPtr("1101-BARU"),
			SerialNumber:  strPtr("AA:BB:CC:DD:EE:02"),
			Status:        "online",
			CustomerPppoe: strPtr("17060001101@runsnet.id")},
	}, f.err
}
func (f *fakeNetworkStore) CriticalOptics(_ context.Context, limit int, limitNaN bool) ([]store.CriticalOpticsRow, error) {
	// Korpus gerbang: NaN = tanpa LIMIT (200), bukan error.
	_ = limit
	_ = limitNaN
	return []store.CriticalOpticsRow{{ID: b16OnuID, PonIndex: 1,
			OnuIndex: 2, RxPower: -28, SerialNumber: strPtr("SN-SINTETIS")}},
		f.err
}
func (f *fakeNetworkStore) PonPortsDB(context.Context, string) ([]store.PonPortRow, map[int]int64, error) {
	rows := f.ponRows
	if rows == nil {
		rows = []store.PonPortRow{{PonIndex: 1, RxPower: f64Ptr(-20),
			TxPower: f64Ptr(3), OnuOnlineCount: 5, CapturedAt: b16Now}}
	}
	return rows, map[int]int64{1: 4}, f.err
}
func (f *fakeNetworkStore) PonPortDetailDB(context.Context, string, int) (*store.PonPortRow, []store.PonDetailOnu, error) {
	port := &store.PonPortRow{PonIndex: 1, RxPower: f64Ptr(-20),
		TxPower: f64Ptr(3), Attenuation: f64Ptr(23),
		OnuOnlineCount: 1, CapturedAt: b16Now}
	return port, []store.PonDetailOnu{{OnuIndex: 2, Status: "online",
		SerialNumber: strPtr("SN-SINTETIS"), Rx: f64Ptr(-28),
		Tx: f64Ptr(2), CapturedAt: b16Now,
		CustomerName:  strPtr("Pelanggan Sintetis"),
		PppoeUsername: strPtr("sintetis01@runsnet.id"),
		Address:       strPtr("Jl. Sintetis No. 1")}}, f.err
}
func (f *fakeNetworkStore) OltCreds(_ context.Context, id string) (*store.OltCreds, error) {
	if id == b16MissingID {
		return nil, nil
	}
	return &store.OltCreds{Host: "10.0.0.2", Username: "admin",
		Password: "canary-olt-secret"}, f.err
}
func (f *fakeNetworkStore) HsgqOnus(context.Context, store.OltCreds, *int) ([]store.HsgqOnu, error) {
	if f.hsgqErr != nil {
		return nil, f.hsgqErr
	}
	return []store.HsgqOnu{{PonIndex: 1, OnuIndex: 1,
		SerialNumber: "HSGQ010001", MacAddress: "00:1A:2B:01:00:01",
		Status: "online", RxPowerDbm: f64Ptr(-28),
		TxPowerDbm: f64Ptr(2), DistanceMeters: f64Ptr(340)}}, nil
}
func (f *fakeNetworkStore) HsgqPonPorts(context.Context, store.OltCreds) ([]store.HsgqPonPort, error) {
	if f.hsgqErr != nil {
		return nil, f.hsgqErr
	}
	return []store.HsgqPonPort{{PonIndex: 1, Name: "PON 1",
		Capacity: 128, Status: "up", RxPowerDbm: f64Ptr(-19),
		TxPowerDbm: f64Ptr(3.5), OnuOnlineCount: 6}}, nil
}
func (f *fakeNetworkStore) UnmappedOnus(context.Context, string) ([]store.UnmappedOnu, error) {
	return []store.UnmappedOnu{{ID: b16OnuID, Pon: 1, Onu: 2,
		Description: strPtr("1101-SINTETIS"),
		Model:       strPtr("CDTC Sintetis"),
		Mac:         strPtr("AA:BB:CC:DD:EE:01")}}, f.err
}
func (f *fakeNetworkStore) ChangeCustomers(context.Context) ([]store.ChangeCustomer, error) {
	return []store.ChangeCustomer{{ID: b16CustomerID,
		Name:          "Pelanggan Sintetis",
		PppoeUsername: "sintetis01@runsnet.id"}}, f.err
}
func (f *fakeNetworkStore) BillingRows(context.Context) ([]store.BillingRow, error) {
	return []store.BillingRow{{CustID: "sintetis01",
		Name: "Pelanggan Sintetis", Status: "Aktif",
		SyncedAt: &b16Now}}, f.err
}
func (f *fakeNetworkStore) RecentChangeLogs(context.Context, string) ([]store.RecentChangeLog, error) {
	return []store.RecentChangeLog{
		{At: b16Now, Action: "onu-change-applied",
			Detail: json.RawMessage(`{"kind":"pelanggan_baru","onu":"1/2","oldOnu":null,"customerId":"` + b16CustomerID + `"}`)},
		{At: b16Now, Action: "onu-auto-matched",
			Detail: json.RawMessage(`{"pairs":[{"onuId":"` + b16OnuID + `","customerId":"` + b16CustomerID + `"}]}`)},
	}, f.err
}
func (f *fakeNetworkStore) OnuRefs(context.Context, string) (map[string]string, error) {
	return map[string]string{b16OnuID: "1/2"}, f.err
}
func (f *fakeNetworkStore) CustomerRefs(context.Context) (map[string]store.NetworkCustomerRef, error) {
	return map[string]store.NetworkCustomerRef{b16CustomerID: {
		ID: b16CustomerID, Name: "Pelanggan Sintetis",
		PppoeUsername: "sintetis01@runsnet.id"}}, f.err
}
func (f *fakeNetworkStore) ListCpeTasks(_ context.Context, p store.ListCpeTasksParams) ([]store.CpeTaskRow, int64, error) {
	f.tasksParams = p
	return []store.CpeTaskRow{{ID: b16OnuID, CustomerID: b16CustomerID,
		CustomerName: strPtr("Pelanggan Sintetis"),
		Action:       "change_password", Status: "pending",
		Payload:   json.RawMessage(`{"password":"canary-wifi-sintetis"}`),
		CreatedAt: b16Now, UpdatedAt: b16Now}}, 1, f.err
}
func (f *fakeNetworkStore) OntWebSettings(context.Context) (store.OntWebSettingsView, error) {
	return store.OntWebSettingsView{Configured: true,
		AcsURL:      "http://acs.example.test:7547",
		AcsUsername: "acs-sintetis", HasAcsPassword: true,
		InformInterval: 300, WebUsername: "web-sintetis",
		HasWebPassword: true}, f.err
}

type fakeNetworkRouterReader struct {
	err   error
	calls []string
	// resourceBody menimpa jawaban /rest/system/resource
	// (nil = bentuk array bawaan di bawah).
	resourceBody []byte
}

func (f *fakeNetworkRouterReader) Read(_ context.Context, _, path string, _ url.Values) ([]byte, error) {
	f.calls = append(f.calls, path)
	if f.err != nil {
		return nil, f.err
	}
	switch path {
	case "/rest/ppp/active":
		return []byte(`[{" .id":"*1","name":"sintetis01@runsnet.id","service":"pppoe","caller-id":"AA:BB:CC:DD:EE:02","address":"172.16.0.2","uptime":"1h2m","session-id":"0x1"}]`), nil
	case "/rest/queue/simple":
		return []byte(`[{".id":"*1","name":"queue-sintetis","target":"172.16.0.2/32","max-limit":"10M/20M","rate":"1M/2M","bytes":"1000/2000","disabled":false,"comment":"sintetis"}]`), nil
	case "/rest/ip/service":
		return []byte(`[{"name":"www","address":"10.0.0.0/24"}]`), nil
	case "/rest/system/resource":
		if f.resourceBody != nil {
			return f.resourceBody, nil
		}
		return []byte(`[{"version":"7.16","cpu-load":"42","uptime":"1d2h","board-name":"CCR-Sintetis","free-memory":"250","total-memory":"1000"}]`), nil
	case "/rest/system/health":
		return []byte(`[{"name":"cpu-temperature","value":"52"}]`), nil
	case "/rest/interface":
		return []byte(`[{".id":"*1","name":"ether2-lan0","type":"ether","running":true,"disabled":false,"rx-byte":"1000000","tx-byte":"500000","comment":"UPLINK"}]`), nil
	}
	return []byte(`[]`), nil
}
func (f *fakeNetworkRouterReader) Measure(context.Context, string, string, map[string]any) ([]byte, error) {
	return nil, errors.New("tidak dipakai")
}
func (f *fakeNetworkRouterReader) ServiceAddress(context.Context, string, string) (string, error) {
	return "", errors.New("tidak dipakai")
}

type b16Fixture struct {
	handler  http.Handler
	store    *fakeNetworkStore
	routers  *fakeNetworkRouterReader
	recorder *fakeRecorder
	logs     *bytes.Buffer
}

func newB16Fixture(t *testing.T, guardStore *fakeGuardStore, demo bool, env map[string]string) *b16Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeNetworkStore{credsOK: true}
	routers := &fakeNetworkRouterReader{}
	logs := &bytes.Buffer{}
	if env == nil {
		env = map[string]string{"DASHBOARD_DATA": "demo"}
	}
	h := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
		Guard:  guard, NetworkRead: fake, NetworkReadDemo: demo,
		NetworkReadEnv: func(k string) string { return env[k] },
		Routers:        routers, Now: func() time.Time { return b16Now },
	})
	return &b16Fixture{h, fake, routers, recorder, logs}
}

func b16Do(h http.Handler, method, target, auth, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var b16Paths = []struct {
	path       string
	permission bool
}{
	{"/api/routers", false},
	{"/api/routers/" + b16RouterID, false},
	{"/api/routers/" + b16RouterID + "/pppoe", false},
	{"/api/routers/" + b16RouterID + "/queues", false},
	{"/api/routers/" + b16RouterID + "/service?name=www", false},
	{"/api/routers/resources", false},
	{"/api/olts", false},
	{"/api/olts/" + b16OltID, false},
	{"/api/olts/" + b16OltID + "/onus", false},
	{"/api/olts/" + b16OltID + "/optical", false},
	{"/api/olts/" + b16OltID + "/pon", false},
	{"/api/olts/" + b16OltID + "/pon/1", false},
	{"/api/olts/" + b16OltID + "/onu-changes", true},
	{"/api/olts/critical-optics", false},
	{"/api/onus", false},
	{"/api/onus/" + b16OnuID, false},
	{"/api/onus/" + b16OnuID + "/map", true},
	{"/api/onus/stale", true},
	{"/api/cpe", false},
	{"/api/cpe/device-sintetis", false},
	{"/api/cpe/device-sintetis/detail", false},
	{"/api/cpe/config", false},
	{"/api/cpe/tasks", false},
	{"/api/ont-web/settings", true},
}

func TestBatch16GuardMatrix24(t *testing.T) {
	if len(b16Paths) != 24 {
		t.Fatalf("path = %d, want 24", len(b16Paths))
	}
	fx := newB16Fixture(t, batch8GuardStore(), false, nil)
	for _, p := range b16Paths {
		if rec := b16Do(fx.handler, "GET", p.path, "", ""); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", p.path, rec.Code)
		}
		if rec := b16Do(fx.handler, "GET", p.path, sessionJWT("banned"), ""); rec.Code != 401 {
			t.Errorf("banned %s = %d, want 401", p.path, rec.Code)
		}
		wantUser := 200
		if p.permission {
			wantUser = 403
		}
		// CPE device/detail simulator 404 datar untuk user/admin.
		if strings.HasPrefix(p.path, "/api/cpe/device") {
			wantUser = 404
		}
		if rec := b16Do(fx.handler, "GET", p.path, sessionJWT("user-1"), ""); rec.Code != wantUser {
			t.Errorf("user %s = %d %s, want %d", p.path, rec.Code, rec.Body, wantUser)
		}
		wantAdmin := 200
		if strings.HasPrefix(p.path, "/api/cpe/device") {
			wantAdmin = 404
		}
		rec := b16Do(fx.handler, "GET", p.path, sessionJWT("admin-1"), "")
		if rec.Code != wantAdmin {
			t.Errorf("admin %s = %d %s, want %d", p.path, rec.Code, rec.Body, wantAdmin)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s cache = %q", p.path, rec.Header().Get("Cache-Control"))
		}
	}
	if len(fx.recorder.entries) != 0 {
		t.Errorf("audit = %d, want 0", len(fx.recorder.entries))
	}
	// Permission sebelum validasi: user + id rusak tetap 403.
	for _, path := range []string{"/api/olts/bukan-uuid/onu-changes",
		"/api/onus/bukan-uuid/map", "/api/onus/stale?days=abc"} {
		if rec := b16Do(fx.handler, "GET", path, sessionJWT("user-1"), ""); rec.Code != 403 {
			t.Errorf("user %s = %d, want 403 permission dulu", path, rec.Code)
		}
	}
	// Api-key read pemilik user: sesi lolos, cpe:manage 403;
	// pemilik admin: semua lolos.
	for _, owner := range []string{"user", "admin"} {
		fake, token := apiKeyStore("read", rolePtr(owner), nil)
		fx2 := newB16Fixture(t, fake, false, nil)
		for _, p := range b16Paths {
			want := 200
			if p.permission && owner == "user" {
				want = 403
			}
			if strings.HasPrefix(p.path, "/api/cpe/device") && want == 200 {
				want = 404
			}
			if rec := b16Do(fx2.handler, "GET", p.path, token, ""); rec.Code != want {
				t.Errorf("api-key %s %s = %d, want %d", owner, p.path, rec.Code, want)
			}
		}
	}
}

func TestBatch16Stub405LiteralWildcard(t *testing.T) {
	fx := newB16Fixture(t, batch8GuardStore(), false, nil)
	admin := sessionJWT("admin-1")
	stubs := []struct{ method, path, allow string }{
		{"POST", "/api/routers/resources", "GET, HEAD"},
		{"POST", "/api/olts/critical-optics", "GET, HEAD"},
		{"POST", "/api/onus/stale", "GET, HEAD"},
		{"POST", "/api/cpe/config", "GET, HEAD"},
		{"PATCH", "/api/cpe/tasks", "GET, HEAD"}, // Batch20 kosong: Allow tanpa method tulis (Dewi minor 6)
		{"PATCH", "/api/routers/" + b16RouterID + "/pppoe", "GET, HEAD"},
		{"PATCH", "/api/olts/" + b16OltID + "/pon/1", "GET, HEAD"},
		{"PATCH", "/api/onus/" + b16OnuID + "/map", "GET, HEAD"},
		{"PATCH", "/api/ont-web/settings", "GET, HEAD"},
	}
	for _, s := range stubs {
		rec := b16Do(fx.handler, s.method, s.path, admin, "")
		if rec.Code != 405 || rec.Header().Get("Allow") != s.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q",
				s.method, s.path, rec.Code, rec.Header().Get("Allow"), s.allow)
		}
	}
	// Literal menang wildcard: resources bukan detail router,
	// critical-optics bukan detail OLT, stale bukan detail ONU,
	// config/tasks bukan device CPE.
	for path, needle := range map[string]string{
		"/api/routers/resources":    `"summary"`,
		"/api/olts/critical-optics": `"ok":true`,
		"/api/onus/stale":           `"offlineDays":30`,
		"/api/cpe/config":           `"mode":"simulator"`,
		"/api/cpe/tasks":            `"items"`,
	} {
		rec := b16Do(fx.handler, "GET", path, admin, "")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), needle) {
			t.Errorf("literal %s = %d %s, want 200 %s", path, rec.Code, rec.Body, needle)
		}
	}
}

func TestBatch16ValidationAndShaping(t *testing.T) {
	fx := newB16Fixture(t, batch8GuardStore(), false, nil)
	admin := sessionJWT("admin-1")
	cases := []struct {
		path string
		code int
		body string
	}{
		{"/api/routers/bukan-uuid", 404, "ROUTER_NOT_FOUND"},
		{"/api/routers/" + b16MissingID, 404, "ROUTER_NOT_FOUND"},
		{"/api/olts/bukan-uuid", 422, "Invalid UUID"},
		{"/api/olts/" + b16MissingID, 404, "OLT tidak ditemukan"},
		{"/api/olts/" + b16OltID + "/onus?asing=1", 422, "Parameter filter tidak valid"},
		{"/api/olts/" + b16OltID + "/onus?ponIndex=0", 422, "Parameter filter tidak valid"},
		{"/api/olts/" + b16OltID + "/optical?status=online", 422, "Parameter filter tidak valid"},
		{"/api/olts/" + b16OltID + "/pon/abc", 422, `must match pattern`},
		{"/api/olts/" + b16OltID + "/pon/0", 422, "Invalid input"},
		{"/api/olts/critical-optics?limit=abc", 200, `"ok":true`},
		{"/api/olts/critical-optics?limit=1.5", 500, "INTERNAL_ERROR"},
		{"/api/onus/bukan-uuid", 422, "Invalid UUID"},
		{"/api/onus/stale?days=366", 422, "Too big"},
		{"/api/onus/stale?days=", 422, "Too small"},
		{"/api/routers/" + b16RouterID + "/service?name=ssh", 422, "name harus www atau api"},
		{"/api/routers/bukan-uuid/service?name=www", 500, "INTERNAL_ERROR"},
		{"/api/cpe/tasks?status=asing", 422, "Invalid option"},
		{"/api/cpe/tasks?limit=0", 422, "Too small"},
		{"/api/cpe/tasks?customerId=bukan-uuid", 422, "Invalid UUID"},
	}
	for _, c := range cases {
		rec := b16Do(fx.handler, "GET", c.path, admin, "")
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s = %d %s, want %d %s", c.path, rec.Code, rec.Body, c.code, c.body)
		}
	}
	// Duplikat query Object.fromEntries: terakhir menang.
	rec := b16Do(fx.handler, "GET",
		"/api/olts/"+b16OltID+"/onus?status=offline&status=online", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":1`) {
		t.Errorf("duplikat status = %d %s", rec.Code, rec.Body)
	}
	// PPPoE mock router-* walau live: 69 sesi.
	rec = b16Do(fx.handler, "GET", "/api/routers/router-1/pppoe", admin, "")
	var pppoe struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &pppoe)
	if len(pppoe.Data) != 69 {
		t.Errorf("mock pppoe = %d, want 69", len(pppoe.Data))
	}
	// PPPoE hidup gabung pelanggan + queues filter + service.
	rec = b16Do(fx.handler, "GET", "/api/routers/"+b16RouterID+"/pppoe?q=sintetis", admin, "")
	if !strings.Contains(rec.Body.String(), "Pelanggan Sintetis") ||
		!strings.Contains(rec.Body.String(), `"sessionId":"0x1"`) {
		t.Errorf("pppoe hidup = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/routers/"+b16RouterID+"/queues?status=disabled", admin, "")
	if !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("queues disabled = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/routers/"+b16RouterID+"/queues", admin, "")
	if !strings.Contains(rec.Body.String(), `"upload":10000000`) {
		t.Errorf("queues shaping = %s", rec.Body)
	}
	// Resources hidup + summary.
	rec = b16Do(fx.handler, "GET", "/api/routers/resources", admin, "")
	if !strings.Contains(rec.Body.String(), `"boardModel":"CCR-Sintetis"`) ||
		!strings.Contains(rec.Body.String(), `"peakCpuLoad"`) {
		t.Errorf("resources = %s", rec.Body)
	}
	// Optical loss/category/trouble.
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16OltID+"/optical", admin, "")
	if !strings.Contains(rec.Body.String(), `"lossDb":30`) ||
		!strings.Contains(rec.Body.String(), `"category":"warning"`) {
		t.Errorf("optical = %s", rec.Body)
	}
	// PON DB + detail + critical fallback.
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16OltID+"/pon", admin, "")
	if !strings.Contains(rec.Body.String(), `"onuCount":5`) {
		t.Errorf("pon = %s", rec.Body)
	}
	fx.store.ponRows = []store.PonPortRow{}
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16OltID+"/pon", admin, "")
	if !strings.Contains(rec.Body.String(), `"onlineOnuCount":6`) {
		t.Errorf("pon fallback HSGQ = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/olts/critical-optics", admin, "")
	if !strings.Contains(rec.Body.String(), `"badge":"Critical"`) ||
		!strings.Contains(rec.Body.String(), "ONT SN-SINTETIS") {
		t.Errorf("critical = %s", rec.Body)
	}
	// ONUs params dijepit/diabaikan.
	rec = b16Do(fx.handler, "GET",
		"/api/onus?limit=999&offset=abc&status=los&isWeak=true&q=%20sintetis%20", admin, "")
	if rec.Code != 200 || fx.store.listOnusParams.Limit != 200 ||
		fx.store.listOnusParams.Offset != 0 ||
		fx.store.listOnusParams.Status != "" ||
		fx.store.listOnusParams.IsWeak == nil ||
		!*fx.store.listOnusParams.IsWeak {
		t.Errorf("onus params = %+v %d %s", fx.store.listOnusParams, rec.Code, rec.Body)
	}
	// Stale replaced+inactive.
	rec = b16Do(fx.handler, "GET", "/api/onus/stale?days=30", admin, "")
	if !strings.Contains(rec.Body.String(), `"kind":"replaced"`) ||
		!strings.Contains(rec.Body.String(), `"kind":"inactive"`) ||
		!strings.Contains(rec.Body.String(), `"confirmed":true`) {
		t.Errorf("stale = %s", rec.Body)
	}
	// Onu-changes: sesi MAC cocok -> pelanggan_baru autoSafe,
	// recent applied+auto, billingSyncedAt.
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16OltID+"/onu-changes", admin, "")
	if !strings.Contains(rec.Body.String(), `"kind":"pelanggan_baru"`) ||
		!strings.Contains(rec.Body.String(), `"autoSafe":true`) ||
		!strings.Contains(rec.Body.String(), `"sessionsRead":true`) ||
		strings.Count(rec.Body.String(), `"customerName":"Pelanggan Sintetis"`) < 2 {
		t.Errorf("onu-changes = %s", rec.Body)
	}
	// Sesi router gagal -> tanpa_bukti sessionsRead false.
	fx.routers.err = errors.New("canary-router-error")
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16OltID+"/onu-changes", admin, "")
	if !strings.Contains(rec.Body.String(), `"sessionsRead":false`) ||
		!strings.Contains(rec.Body.String(), "tidak menebak") {
		t.Errorf("onu-changes gagal sesi = %s", rec.Body)
	}
	fx.routers.err = nil
	// PPPoE gagal baca ditelan [], queues gagal 500.
	fx.routers.err = errors.New("canary-router-error")
	if rec := b16Do(fx.handler, "GET", "/api/routers/"+b16RouterID+"/pppoe", admin, ""); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("pppoe gagal = %d %s", rec.Code, rec.Body)
	}
	if rec := b16Do(fx.handler, "GET", "/api/routers/"+b16RouterID+"/queues", admin, ""); rec.Code != 500 {
		t.Errorf("queues gagal = %d, want 500", rec.Code)
	}
	fx.routers.err = nil
	// Cap body GET 413 tercatat.
	big := strings.Repeat("x", networkBodyCap+1)
	if rec := b16Do(fx.handler, "GET", "/api/onus", admin, big); rec.Code != 413 {
		t.Errorf("cap GET = %d, want 413", rec.Code)
	}
	// Canary secret tidak di log/respons (kecuali payload tasks Q1).
	if strings.Contains(fx.logs.String(), "canary-") {
		t.Errorf("log bocor canary: %s", fx.logs)
	}
}

// Regresi blocker B1 gerbang PG: RouterOS REST
// /rest/system/resource membalas SATU OBJEK, bukan array
// (legacy getResource: Array.isArray(data) ? data[0] :
// data). Bentuk objek wajib terisi sama persis bentuk
// array; kosong/null tetap aktif kosong persis legacy.
func TestBatch16ResourcesResourceObjectShape(t *testing.T) {
	fx := newB16Fixture(t, batch8GuardStore(), false, nil)
	admin := sessionJWT("admin-1")
	inner := `"version":"7.16","cpu-load":"12","uptime":"1d2h",` +
		`"board-name":"RB-sintetis-b16g","free-memory":"250",` +
		`"total-memory":"1000"`
	want := []string{
		`"boardModel":"RB-sintetis-b16g"`, `"rosVersion":"7.16"`,
		`"cpuLoad":12`, `"memoryUsage":75`,
		`"uptime":"1 hari 2 jam"`, `"active":true`,
		`"avgCpuLoad":12`, `"avgMemoryUsage":75`,
		`"peakCpuLoad":{"routerName":"Router Sintetis","value":12}`,
	}
	for _, tc := range []struct{ name, body string }{
		{"objek REST", "{" + inner + "}"},
		{"array", "[{" + inner + "}]"},
	} {
		fx.routers.resourceBody = []byte(tc.body)
		rec := b16Do(fx.handler, "GET", "/api/routers/resources", admin, "")
		if rec.Code != 200 {
			t.Fatalf("%s: resources = %d %s", tc.name, rec.Code, rec.Body)
		}
		for _, w := range want {
			if !strings.Contains(rec.Body.String(), w) {
				t.Errorf("%s: resources tidak memuat %s: %s",
					tc.name, w, rec.Body)
			}
		}
	}
	for _, body := range []string{`{}`, `[]`, `null`} {
		fx.routers.resourceBody = []byte(body)
		rec := b16Do(fx.handler, "GET", "/api/routers/resources", admin, "")
		if rec.Code != 200 ||
			!strings.Contains(rec.Body.String(), `"boardModel":""`) ||
			!strings.Contains(rec.Body.String(), `"cpuLoad":0`) ||
			!strings.Contains(rec.Body.String(), `"active":true`) {
			t.Errorf("resource %s: resources = %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestBatch16DemoMock(t *testing.T) {
	fx := newB16Fixture(t, batch8GuardStore(), true, nil)
	admin := sessionJWT("admin-1")
	rec := b16Do(fx.handler, "GET", "/api/routers/resources", admin, "")
	if !strings.Contains(rec.Body.String(), "RTR-Core-CCR2004") ||
		!strings.Contains(rec.Body.String(), `"totalRouters":3`) {
		t.Errorf("resources demo = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/olts/olt-1/onus", admin, "")
	if !strings.Contains(rec.Body.String(), `"source":"simulator"`) ||
		!strings.Contains(rec.Body.String(), `"total":64`) {
		t.Errorf("live onus simulator = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/olts/olt-1/pon", admin, "")
	if !strings.Contains(rec.Body.String(), "PON 1/1/1") {
		t.Errorf("pon mock = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/olts/"+b16MissingID+"/pon/1", admin, "")
	if !strings.Contains(rec.Body.String(), `"source":"mock"`) {
		t.Errorf("pon detail mock demo = %s", rec.Body)
	}
	// Live olt-* tidak sajikan mock.
	fxLive := newB16Fixture(t, batch8GuardStore(), false, nil)
	if rec := b16Do(fxLive.handler, "GET", "/api/olts/olt-1/onus", admin, ""); rec.Code != 404 {
		t.Errorf("olt-* live = %d, want 404", rec.Code)
	}
}

func TestBatch16CpeSimulatorConfigTasksSettings(t *testing.T) {
	fx := newB16Fixture(t, batch8GuardStore(), false,
		map[string]string{"DASHBOARD_DATA": "demo",
			"GENIEACS_UI_URL":        "https://user:canary-ui@ui.example.test/",
			"GENIEACS_TUNNEL_TARGET": "ssh@tunnel.example.test"})
	admin := sessionJWT("admin-1")
	rec := b16Do(fx.handler, "GET", "/api/cpe", admin, "")
	if !strings.Contains(rec.Body.String(), `"data":[],"total":0,"page":1,"limit":20`) {
		t.Errorf("cpe simulator = %s", rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/cpe/config", admin, "")
	if !strings.Contains(rec.Body.String(), `"mode":"simulator"`) ||
		!strings.Contains(rec.Body.String(), `"tunnelHost":"tunnel.example.test"`) ||
		strings.Contains(rec.Body.String(), "canary-ui") {
		t.Errorf("cpe config = %s", rec.Body)
	}
	// Q1 paritas: payload pending persis legacy (flag ditahan).
	rec = b16Do(fx.handler, "GET", "/api/cpe/tasks", sessionJWT("user-1"), "")
	if !strings.Contains(rec.Body.String(), "canary-wifi-sintetis") {
		t.Errorf("cpe tasks Q1 paritas = %s", rec.Body)
	}
	if strings.Contains(fx.logs.String(), "canary-wifi") {
		t.Errorf("log bocor payload tasks")
	}
	rec = b16Do(fx.handler, "GET", "/api/ont-web/settings", admin, "")
	if !strings.Contains(rec.Body.String(), `"hasAcsPassword":true`) ||
		strings.Contains(rec.Body.String(), "PasswordEnc") {
		t.Errorf("settings = %s", rec.Body)
	}
	// UI URL rusak -> 500 generik.
	fx2 := newB16Fixture(t, batch8GuardStore(), false,
		map[string]string{"DASHBOARD_DATA": "demo",
			"GENIEACS_UI_URL": "ftp://ui.example.test"})
	if rec := b16Do(fx2.handler, "GET", "/api/cpe/config", admin, ""); rec.Code != 500 {
		t.Errorf("ui rusak = %d, want 500", rec.Code)
	}
}

func TestBatch16CpeRealDetailRefresh(t *testing.T) {
	var taskBodies []string
	var deleted []string
	lastStatus := 202
	nbi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/devices"):
			if strings.Contains(r.URL.RawQuery, "tidak-ada") {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			_, _ = w.Write([]byte(`[{
				"_id":"D05FAF-FD511GW-DF77%2D2511027460",
				"_deviceId":{"_OUI":"D05FAF","_ProductClass":"FD511GW","_SerialNumber":"DF77-2511027460"},
				"_lastInform":"2026-12-20T04:59:00.000Z",
				"InternetGatewayDevice":{
					"DeviceInfo":{"SerialNumber":{"_value":"SN-SINTETIS"},"Manufacturer":{"_value":"Sintetis"},"ModelName":{"_value":"FD511GW"},"UpTime":{"_value":3600}},
					"X_ALU_OntOpticalParam":{"RXPower":{"_value":"-20.5 dBm"},"TXPower":{"_value":"2.1 dBm"},"TransceiverTemperature":{"_value":"45"}},
					"LANDevice":{"1":{
						"WLANConfiguration":{"1":{"SSID":{"_value":"WiFi-Sintetis"},"Enable":{"_value":true},"Channel":{"_value":6},"TotalAssociations":{"_value":2},"KeyPassphrase":{"_value":"canary-passphrase"},"AssociatedDevice":{"1":{"AssociatedDeviceMACAddress":{"_value":"AA:BB:CC:DD:EE:10"}}}}},
						"Hosts":{"Host":{"1":{"HostName":{"_value":"hp-sintetis"},"IPAddress":{"_value":"192.168.1.10"},"MACAddress":{"_value":"AA:BB:CC:DD:EE:10"},"InterfaceType":{"_value":"802.11"},"Active":{"_value":true}}}},
						"LANEthernetInterfaceConfig":{"1":{"Name":{"_value":"LAN1"},"Status":{"_value":"Up"},"MaxBitRate":{"_value":1000},"Enable":{"_value":true},"MACAddress":{"_value":"AA:BB:CC:DD:EE:01"}}}
					}},
					"WANDevice":{"1":{"WANConnectionDevice":{"1":{"WANPPPConnection":{"1":{"Name":{"_value":"pppoe"},"Username":{"_value":"sintetis01@runsnet.id"},"ConnectionStatus":{"_value":"Connected"},"ExternalIPAddress":{"_value":"172.16.0.2"},"MACAddress":{"_value":"AA:BB:CC:DD:EE:02"}}}}}}},
					"ManagementServer":{"URL":{"_value":"http://acs.example.test:7547"},"Username":{"_value":"acs-sintetis"},"Password":{"_value":"canary-acs-password"},"PeriodicInformEnable":{"_value":true},"PeriodicInformInterval":{"_value":300},"ConnectionRequestURL":{"_value":"http://172.16.0.2:7547/"}}
				}}]`))
		case r.Method == "POST" && strings.Contains(r.URL.Path, "/tasks"):
			body, _ := io.ReadAll(r.Body)
			taskBodies = append(taskBodies, r.URL.RawQuery+" "+string(body))
			if strings.Contains(r.URL.RawQuery, "connection_request") {
				w.WriteHeader(lastStatus)
			} else {
				w.WriteHeader(202)
			}
			_, _ = w.Write([]byte(`{"_id":"task-` + string(rune('a'+len(taskBodies))) + `"}`))
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(200)
		default:
			w.WriteHeader(404)
		}
	}))
	defer nbi.Close()
	env := map[string]string{"DASHBOARD_DATA": "live",
		"GENIEACS_NBI_URL": nbi.URL}
	fx := newB16Fixture(t, batch8GuardStore(), false, env)
	admin := sessionJWT("admin-1")
	rec := b16Do(fx.handler, "GET", "/api/cpe?search=sintetis", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "WiFi-Sintetis") ||
		strings.Contains(rec.Body.String(), "canary-passphrase") ||
		strings.Contains(rec.Body.String(), "canary-acs-password") {
		t.Errorf("cpe real list = %d %s", rec.Code, rec.Body)
	}
	// Kandidat decode: id %252D -> kandidat kedua %2D cocok.
	rec = b16Do(fx.handler, "GET",
		"/api/cpe/D05FAF-FD511GW-DF77%252D2511027460", admin, "")
	if rec.Code != 200 {
		t.Errorf("cpe kandidat decode = %d %s", rec.Code, rec.Body)
	}
	rec = b16Do(fx.handler, "GET", "/api/cpe/tidak-ada", admin, "")
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"error":"Perangkat CPE tidak ditemukan"`) {
		t.Errorf("cpe 404 datar = %d %s", rec.Code, rec.Body)
	}
	// Refresh 202: refreshed false + semua task dihapus.
	rec = b16Do(fx.handler, "GET",
		"/api/cpe/D05FAF-FD511GW-DF77%252D2511027460/detail?refresh=true",
		admin, "")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"refreshed":false`) ||
		!strings.Contains(rec.Body.String(), `"hasPassphrase":true`) ||
		strings.Contains(rec.Body.String(), "canary-") {
		t.Errorf("cpe detail refresh 202 = %d %s", rec.Code, rec.Body)
	}
	if len(taskBodies) == 0 || len(deleted) != len(taskBodies) {
		t.Errorf("task refresh = %v deleted=%v", taskBodies, deleted)
	}
	if !strings.Contains(taskBodies[len(taskBodies)-1],
		"connection_request&timeout=15000") {
		t.Errorf("task terakhir = %s", taskBodies[len(taskBodies)-1])
	}
	// Refresh 200: refreshed true, tanpa delete baru.
	lastStatus = 200
	deletedBefore := len(deleted)
	rec = b16Do(fx.handler, "GET",
		"/api/cpe/D05FAF-FD511GW-DF77%252D2511027460/detail?refresh=1",
		admin, "")
	if !strings.Contains(rec.Body.String(), `"refreshed":true`) ||
		len(deleted) != deletedBefore {
		t.Errorf("cpe detail refresh 200 = %s deleted=%v", rec.Body, deleted)
	}
	// NBI gagal detail -> 502 eksplisit.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer bad.Close()
	fxBad := newB16Fixture(t, batch8GuardStore(), false,
		map[string]string{"DASHBOARD_DATA": "live",
			"GENIEACS_NBI_URL": bad.URL})
	rec = b16Do(fxBad.handler, "GET", "/api/cpe/x/detail", admin, "")
	if rec.Code != 502 ||
		!strings.Contains(rec.Body.String(), "GENIEACS_UNAVAILABLE") {
		t.Errorf("cpe detail NBI gagal = %d %s", rec.Code, rec.Body)
	}
	if rec := b16Do(fxBad.handler, "GET", "/api/cpe", admin, ""); rec.Code != 500 {
		t.Errorf("cpe list NBI gagal = %d, want 500 generik", rec.Code)
	}
}

func TestBatch16LogPathRedaction(t *testing.T) {
	cases := map[string]string{
		"/api/routers/" + b16RouterID + "/pppoe": "/api/routers/{id}/pppoe",
		"/api/routers/resources":                 "/api/routers/resources",
		"/api/olts/" + b16OltID + "/pon/3":       "/api/olts/{id}/pon/{ponIndex}",
		"/api/olts/critical-optics":              "/api/olts/critical-optics",
		"/api/onus/stale":                        "/api/onus/stale",
		"/api/cpe/device-sintetis/detail":        "/api/cpe/{id}/detail",
		"/api/cpe/config":                        "/api/cpe/config",
		"/api/cpe/tasks":                         "/api/cpe/tasks",
		// Jalur legacy v1 router read (loadPppSessions):
		// routerId mentah tidak boleh masuk log; literal
		// health/preflight utuh, suffix asing dibuang.
		"/api/v1/routers/" + b16RouterID + "/read":    "/api/v1/routers/{id}/read",
		"/api/v1/routers/" + b16RouterID + "/measure": "/api/v1/routers/{id}/measure",
		"/api/v1/routers/" + b16RouterID + "/service": "/api/v1/routers/{id}/service",
		"/api/v1/routers/" + b16RouterID + "/asing":   "/api/v1/routers/{id}",
		"/api/v1/routers/health":                      "/api/v1/routers/health",
		"/api/v1/routers/preflight":                   "/api/v1/routers/preflight",
	}
	for in, want := range cases {
		if got := logPath(in); got != want {
			t.Errorf("logPath(%s) = %s, want %s", in, got, want)
		}
	}
}
