package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/store"
)

// Batch 20 handler Jalur A 11 endpoint: matriks guard
// router:manage 4/cpe:manage 7, CRUD OLT uji/enkripsi
// jalur A, match/onu-changes/map audit, cpe tasks 3 cabang,
// secrets parsing/audit fail-open Q3, ont settings jalur B.
// Fake semua, nol perangkat/produksi.

const (
	b20OltID      = "550e8400-e29b-41d4-a716-446655440401"
	b20OnuID      = "550e8400-e29b-41d4-a716-446655440402"
	b20CustomerID = "550e8400-e29b-41d4-a716-446655440403"
	b20MissingID  = "550e8400-e29b-41d4-a716-446655440499"
	b20SecretA    = "kunci-a-sintetis-32-karakter-123"
	b20SecretB    = "kunci-b-sintetis"
)

var b20Now = time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

type fakeBatch20Store struct {
	olt       *store.OltPublic
	creds     *store.OltCreds20
	created   *store.OltPublic
	createdPw string
	updatedPw *string
	deleted   int
	records   []store.DeviceTestRecord
	audits    []string
	claims    []store.MatchClaim
	mapErr    error
	onuRow    *store.OnuRow
	wifiTasks []string
	wifiFin   []string
	diagCust  *store.CpeCustomerRow
	diagTask  *store.CpeTask20Row
	diagAudit any
	diagFin   string
	ontView   store.OntWebSettingsView
	ontSaved  *store.OntWebSave20
	changeErr error
}

func (f *fakeBatch20Store) OltByID(_ context.Context, id string) (*store.OltPublic, error) {
	if id == b20MissingID {
		return nil, nil
	}
	if f.olt != nil {
		return f.olt, nil
	}
	return &store.OltPublic{ID: id, Name: "OLT Sintetis", Host: "10.0.0.2",
		Brand: "HSGQ", Driver: "hsgq", Username: "admin", Status: "aktif",
		CreatedAt: b20Now}, nil
}
func (f *fakeBatch20Store) OnuByID(_ context.Context, id string) (*store.OnuRow, error) {
	if f.onuRow != nil {
		return f.onuRow, nil
	}
	row := b16OnuRow()
	row.ID = id
	return &row, nil
}
func (f *fakeBatch20Store) UnmappedOnus(context.Context, string) ([]store.UnmappedOnu, error) {
	return []store.UnmappedOnu{{ID: b20OnuID, Pon: 1, Onu: 2,
		Description: strPtr("1101-SINTETIS"), Model: strPtr("CDTC Sintetis"),
		Mac: strPtr("AA:BB:CC:DD:EE:01")}}, nil
}
func (f *fakeBatch20Store) ChangeCustomers(context.Context) ([]store.ChangeCustomer, error) {
	return []store.ChangeCustomer{{ID: b20CustomerID, Name: "Pelanggan Sintetis",
		PppoeUsername: "sintetis01@runsnet.id"}}, nil
}
func (f *fakeBatch20Store) BillingRows(context.Context) ([]store.BillingRow, error) {
	return []store.BillingRow{{CustID: "sintetis01", Name: "Pelanggan Sintetis",
		Status: "Aktif", SyncedAt: &b20Now}}, nil
}
func (f *fakeBatch20Store) ActiveRouterIDs(context.Context) ([]string, error) {
	return []string{b16RouterID}, nil
}
func (f *fakeBatch20Store) OntWebSettings(context.Context) (store.OntWebSettingsView, error) {
	return f.ontView, nil
}
func (f *fakeBatch20Store) CreateOlt20(_ context.Context, name, host, brand, driver, username, passwordEnc string) (*store.OltPublic, error) {
	f.createdPw = passwordEnc
	f.created = &store.OltPublic{ID: b20OltID, Name: name, Host: host,
		Brand: brand, Driver: driver, Username: username, Status: "aktif",
		CreatedAt: b20Now}
	return f.created, nil
}
func (f *fakeBatch20Store) OltCreds20(_ context.Context, id string) (*store.OltCreds20, error) {
	if id == b20MissingID {
		return nil, nil
	}
	if f.creds != nil {
		return f.creds, nil
	}
	enc, _ := collector.EncryptCredential("canary-sandi-olt", b20SecretA)
	return &store.OltCreds20{Host: "10.0.0.2", Username: "admin", PasswordEnc: enc}, nil
}
func (f *fakeBatch20Store) UpdateOlt20(_ context.Context, id string, fields map[string]string, passwordEnc *string) (*store.OltPublic, error) {
	f.updatedPw = passwordEnc
	if id == b20MissingID {
		return nil, nil
	}
	name := fields["name"]
	if name == "" {
		name = "OLT Sintetis"
	}
	return &store.OltPublic{ID: id, Name: name, Host: "10.0.0.2",
		Brand: "HSGQ", Driver: "hsgq", Username: "admin", Status: "aktif",
		CreatedAt: b20Now}, nil
}
func (f *fakeBatch20Store) DeleteOlt20(_ context.Context, id string) (bool, error) {
	f.deleted++
	return id != b20MissingID, nil
}
func (f *fakeBatch20Store) MatchInputs(context.Context, string) ([]store.MatchOnuRow, []store.FreeCustomerRow, []string, error) {
	return []store.MatchOnuRow{{ID: b20OnuID, Description: strPtr("1101-SINTETIS"),
			Status: "online", RxPower: f64Ptr(-25)}},
		[]store.FreeCustomerRow{{ID: b20CustomerID, Name: "1101-SINTETIS",
			PppoeUsername: "sintetis01@runsnet.id"}},
		[]string{"1101-SINTETIS"}, nil
}
func (f *fakeBatch20Store) ApplyMatch20(_ context.Context, _, _ string, claims []store.MatchClaim, _, _, _ int, _ any, _ time.Time) (int, error) {
	f.claims = claims
	f.audits = append(f.audits, "onu-auto-matched")
	return 0, nil
}
func (f *fakeBatch20Store) ApplyOnuChange20(context.Context, string, string, string, string, *string, any) error {
	f.audits = append(f.audits, "onu-change-applied")
	return f.changeErr
}
func (f *fakeBatch20Store) MapOnu20(_ context.Context, _, _ string, _ *string, _ time.Time) error {
	if f.mapErr != nil {
		return f.mapErr
	}
	f.audits = append(f.audits, "onu-mapped")
	return nil
}
func (f *fakeBatch20Store) CreateWifiTasks20(_ context.Context, _, customerID, ssid, _ string) ([]store.CpeTask20Row, error) {
	f.wifiTasks = append(f.wifiTasks, ssid)
	f.audits = append(f.audits, "enqueue_change_wifi")
	return []store.CpeTask20Row{
		{ID: "task-ssid", CustomerID: customerID, Action: "change_ssid"},
		{ID: "task-pass", CustomerID: customerID, Action: "change_password"},
	}, nil
}
func (f *fakeBatch20Store) FinishWifiTasks20(_ context.Context, _ []store.CpeTask20Row, status string) error {
	f.wifiFin = append(f.wifiFin, status)
	return nil
}
func (f *fakeBatch20Store) CpeCustomer20(_ context.Context, id string) (*store.CpeCustomerRow, error) {
	if id == b20MissingID {
		return nil, nil
	}
	if f.diagCust != nil {
		return f.diagCust, nil
	}
	return &store.CpeCustomerRow{ID: id, Name: "Pelanggan Sintetis",
		PppoeUsername: "sintetis01@runsnet.id"}, nil
}
func (f *fakeBatch20Store) CreateDiagnosticTask20(_ context.Context, _ string, customer store.CpeCustomerRow, action string, parameters, auditParameters any) (*store.CpeTask20Row, error) {
	f.diagAudit = auditParameters
	f.audits = append(f.audits, "cpe_diagnostic_"+action)
	raw, _ := json.Marshal(map[string]any{"parameters": parameters})
	f.diagTask = &store.CpeTask20Row{ID: "550e8400-e29b-41d4-a716-446655440404",
		CustomerID: customer.ID, Action: action, Status: "pending",
		Payload: raw, CreatedAt: b20Now, UpdatedAt: b20Now}
	return f.diagTask, nil
}
func (f *fakeBatch20Store) FinishCpeTask20(_ context.Context, _, status string, payload json.RawMessage, _ time.Time) error {
	f.diagFin = status
	if f.diagTask != nil {
		f.diagTask.Status = status
		f.diagTask.Payload = payload
	}
	return nil
}
func (f *fakeBatch20Store) SaveOntWebSettings20(_ context.Context, _ string, save store.OntWebSave20, _ time.Time) (store.OntWebSettingsView, error) {
	f.ontSaved = &save
	return f.ontView, nil
}
func (f *fakeBatch20Store) SaveDeviceTest(_ context.Context, r store.DeviceTestRecord) error {
	f.records = append(f.records, r)
	return nil
}

type b20Fixture struct {
	handler  http.Handler
	store    *fakeBatch20Store
	genie    *fakeGenie
	recorder *fakeRecorder
	logs     *bytes.Buffer
	env      map[string]string
	rawCalls []string
	rawResp  func() (int, any, error)
	httpTest func() oltHTTP20Result
	httpHost string
	httpPort int
	httpTLS  bool
	telnet   func() telnetLoginResult
}

func newB20Fixture(t *testing.T, guardStore *fakeGuardStore) *b20Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fx := &b20Fixture{
		store: &fakeBatch20Store{}, recorder: recorder,
		logs: &bytes.Buffer{},
		genie: &fakeGenie{raw: b20SecretsDevice(), applyValues: true,
			deviceFound: true},
		env: map[string]string{
			"DASHBOARD_DATA": "live", "DEVICE_SECRET": b20SecretA,
			"GENIEACS_NBI_URL": "http://genieacs.test:7557",
		},
	}
	fx.handler = NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(fx.logs, nil)),
		Guard:  guard, NetworkRead: &fakeNetworkStore{credsOK: true},
		Batch20:        fx.store,
		Routers:        &fakeNetworkRouterReader{},
		NetworkReadEnv: func(k string) string { return fx.env[k] },
		Now:            func() time.Time { return b20Now },
		Batch20GenieClient: func(cfg genieConfig, timeoutMs int) genieNbi {
			fx.genie.lastCfg, fx.genie.lastTimeoutMs = cfg, timeoutMs
			return fx.genie
		},
		Batch20TelnetLogin: func(context.Context, string, string, string) telnetLoginResult {
			if fx.telnet != nil {
				return fx.telnet()
			}
			return telnetLoginResult{OK: true, Code: "OK", Message: "Login telnet OLT berhasil."}
		},
		Batch20OltHTTPTest: func(_ context.Context, host string, port int, tls bool, _, _ string) oltHTTP20Result {
			fx.httpHost, fx.httpPort, fx.httpTLS = host, port, tls
			if fx.httpTest != nil {
				return fx.httpTest()
			}
			return oltHTTP20Result{OK: true, Code: "OK",
				Message:  "Web API OLT menjawab (HTTP 200).",
				Endpoint: "http://10.0.0.2:80/api/v1/system"}
		},
		Batch20RawNBI: func(_ context.Context, base, deviceID string, taskName, values any) (int, any, error) {
			fx.rawCalls = append(fx.rawCalls, base+" "+deviceID)
			if fx.rawResp != nil {
				return fx.rawResp()
			}
			return 202, map[string]any{"_id": "task-mentah"}, nil
		},
	})
	return fx
}

func b20SecretsDevice() map[string]any {
	leaf := func(v string) map[string]any { return map[string]any{"_value": v} }
	return map[string]any{
		"_id": "dev-1",
		"InternetGatewayDevice": map[string]any{
			"LANDevice": map[string]any{"1": map[string]any{
				"WLANConfiguration": map[string]any{
					"1": map[string]any{
						"SSID":          leaf("SSID-SINTETIS"),
						"KeyPassphrase": leaf("canary-sandi-wifi"),
					},
				},
			}},
			"X_CT-COM_UserInfo": map[string]any{
				"UserName": leaf("admin-ont"), "Password": leaf("canary-sandi-ont"),
			},
		},
	}
}

func b20Do(h http.Handler, method, target, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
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

var b20Paths = []struct{ method, path, body string }{
	{"POST", "/api/olts?skipTest=1", `{"name":"OLT Baru","host":"10.0.0.9","brand":"HSGQ","driver":"hsgq","username":"admin","password":"canary-sandi-baru"}`},
	{"PUT", "/api/olts/" + b20OltID + "?skipTest=1", `{"name":"OLT Ubah"}`},
	{"DELETE", "/api/olts/" + b20OltID, ""},
	{"POST", "/api/olts/" + b20OltID + "/match", ""},
	{"POST", "/api/olts/" + b20OltID + "/onu-changes", `{"onuId":"` + b20OnuID + `"}`},
	{"POST", "/api/onus/" + b20OnuID + "/map", `{"customerId":"` + b20CustomerID + `"}`},
	{"PUT", "/api/onus/" + b20OnuID + "/map", `{"customerId":null}`},
	{"DELETE", "/api/onus/" + b20OnuID + "/map", ""},
	{"POST", "/api/cpe/tasks", `{"customerId":"` + b20CustomerID + `","action":"ping_test"}`},
	{"GET", "/api/cpe/dev-1/secrets", ""},
	{"PUT", "/api/ont-web/settings", `{"acsUrl":"http://acs.example.test:7547","informInterval":300}`},
}

func TestBatch20GuardMatrix11(t *testing.T) {
	fx := newB20Fixture(t, batch8GuardStore())
	for _, p := range b20Paths {
		if rec := b20Do(fx.handler, p.method, p.path, "", p.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", p.method, p.path, rec.Code)
		}
		if rec := b20Do(fx.handler, p.method, p.path, sessionJWT("user-1"), p.body); rec.Code != 403 {
			t.Errorf("user %s %s = %d, want 403", p.method, p.path, rec.Code)
		}
		rec := b20Do(fx.handler, p.method, p.path, sessionJWT("admin-1"), p.body)
		if rec.Code < 200 || rec.Code > 299 {
			t.Errorf("admin %s %s = %d %s, want 2xx", p.method, p.path, rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s cache = %q", p.path, rec.Header().Get("Cache-Control"))
		}
	}
	// Permission sebelum validasi.
	if rec := b20Do(fx.handler, "POST", "/api/olts", sessionJWT("user-1"), `{"name":123}`); rec.Code != 403 {
		t.Errorf("user validasi = %d, want 403 dulu", rec.Code)
	}
	// Api-key read: mutasi 403, secrets GET lolos Q3.
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	fx2 := newB20Fixture(t, fake)
	for _, p := range b20Paths {
		rec := b20Do(fx2.handler, p.method, p.path, token, p.body)
		want := 403
		if p.method == "GET" {
			want = 200
		}
		if rec.Code != want {
			t.Errorf("api-key read %s %s = %d, want %d", p.method, p.path, rec.Code, want)
		}
	}
	if strings.Contains(fx.logs.String(), "canary-sandi") {
		t.Errorf("canary bocor log: %s", fx.logs)
	}
}

func TestBatch20OltCrudEncryptionAudit(t *testing.T) {
	fx := newB20Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	rec := b20Do(fx.handler, "POST", "/api/olts?skipTest=1", admin,
		`{"name":" OLT Baru ","host":"10.0.0.9","brand":"HSGQ","driver":"hsgq","username":"admin","password":" canary-sandi-baru "}`)
	if rec.Code != 201 || rec.Header().Get("Location") != "/api/olts/"+b20OltID {
		t.Fatalf("create = %d %s loc=%q", rec.Code, rec.Body, rec.Header().Get("Location"))
	}
	plain, err := collector.DecryptCredential(fx.store.createdPw, b20SecretA)
	if err != nil || plain != " canary-sandi-baru " {
		t.Errorf("roundtrip jalur A = %q %v", plain, err)
	}
	if strings.Contains(rec.Body.String(), "canary") ||
		strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("sandi bocor respons/log")
	}
	if len(fx.recorder.entries) != 1 ||
		fx.recorder.entries[0].Action != "olt-added" ||
		fx.recorder.entries[0].Target != "/api/olts/"+b20OltID {
		t.Errorf("audit create = %+v", fx.recorder.entries)
	}
	// Validasi strict + kunci ekstra 422 nol audit baru.
	rec = b20Do(fx.handler, "POST", "/api/olts?skipTest=1", admin,
		`{"name":"","host":"h","brand":"b","driver":"d","username":"u","password":"p","status":"aktif"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") ||
		len(fx.recorder.entries) != 1 {
		t.Errorf("validasi = %d %s audit=%d", rec.Code, rec.Body, len(fx.recorder.entries))
	}
	// Uji HTTP gagal 400 + record tersimpan, telnet gagal tanpa record.
	fx.httpTest = func() oltHTTP20Result {
		return oltHTTP20Result{OK: false, Code: "AUTH_FAILED",
			Message:  "Kredensial ditolak.",
			Endpoint: "http://10.0.0.9:80/api/v1/system"}
	}
	rec = b20Do(fx.handler, "POST", "/api/olts", admin,
		`{"name":"O","host":"10.0.0.9","brand":"B","driver":"hsgq","username":"admin","password":"canary-x"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "AUTH_FAILED") ||
		len(fx.store.records) != 1 {
		t.Errorf("uji HTTP gagal = %d %s record=%d", rec.Code, rec.Body, len(fx.store.records))
	}
	fx.telnet = func() telnetLoginResult {
		return telnetLoginResult{OK: false, Code: "AUTH_FAILED", Message: "Login telnet gagal."}
	}
	rec = b20Do(fx.handler, "POST", "/api/olts", admin,
		`{"name":"O","host":"10.0.0.9","brand":"B","driver":"hsgq-telnet","username":"admin","password":"canary-x"}`)
	if rec.Code != 400 || len(fx.store.records) != 1 {
		t.Errorf("uji telnet gagal = %d record=%d, want tanpa record", rec.Code, len(fx.store.records))
	}
	// DEVICE_SECRET kosong jalur A 500 walau ROUTER ada Q1.
	fx.env["DEVICE_SECRET"] = ""
	fx.env["ROUTER_SECRET_KEY"] = b20SecretB
	rec = b20Do(fx.handler, "POST", "/api/olts?skipTest=1", admin,
		`{"name":"O","host":"h2","brand":"B","driver":"hsgq","username":"u","password":"p"}`)
	if rec.Code != 500 {
		t.Errorf("jalur A tanpa DEVICE_SECRET = %d, want 500", rec.Code)
	}
	fx.env["DEVICE_SECRET"] = b20SecretA
	// Update: dekripsi selalu, password absen pertahankan.
	rec = b20Do(fx.handler, "PUT", "/api/olts/"+b20OltID+"?skipTest=1", admin, `{"name":"Baru"}`)
	if rec.Code != 200 || fx.store.updatedPw != nil {
		t.Errorf("update tanpa password = %d %s pw=%v", rec.Code, rec.Body, fx.store.updatedPw)
	}
	rec = b20Do(fx.handler, "PUT", "/api/olts/"+b20OltID+"?skipTest=1", admin, `{}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Isi minimal satu field") {
		t.Errorf("update kosong = %d %s", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "PUT", "/api/olts/"+b20MissingID+"?skipTest=1", admin, `{"name":"X"}`)
	if rec.Code != 404 {
		t.Errorf("update hilang = %d, want 404", rec.Code)
	}
	// Delete 204 audit; hilang 404.
	rec = b20Do(fx.handler, "DELETE", "/api/olts/"+b20OltID, admin, "")
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("delete = %d %q", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "DELETE", "/api/olts/"+b20MissingID, admin, "")
	if rec.Code != 404 {
		t.Errorf("delete hilang = %d, want 404", rec.Code)
	}
	actions := []string{}
	for _, e := range fx.recorder.entries {
		actions = append(actions, e.Action)
	}
	if strings.Join(actions, ",") != "olt-added,olt-updated,olt-deleted" {
		t.Errorf("audit CRUD = %v", actions)
	}
}

func TestBatch20MatchChangesMap(t *testing.T) {
	fx := newB20Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	rec := b20Do(fx.handler, "POST", "/api/olts/"+b20OltID+"/match", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"matched":1`) ||
		!strings.Contains(rec.Body.String(), `"exact_name"`) {
		t.Errorf("match = %d %s", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "POST", "/api/olts/"+b20OltID+"/onu-changes", admin,
		`{"onuId":"`+b20OnuID+`"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pelanggan_baru") {
		t.Errorf("onu-changes = %d %s", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "POST", "/api/olts/"+b20OltID+"/onu-changes", admin,
		`{"onuId":"`+b20MissingID+`"}`)
	if rec.Code != 404 {
		t.Errorf("onu-changes hilang = %d %s, want 404", rec.Code, rec.Body)
	}
	for _, tc := range []struct{ method, body string }{
		{"POST", `{"customerId":"` + b20CustomerID + `"}`},
		{"PUT", `{"customerId":null}`},
		{"DELETE", ""},
	} {
		rec = b20Do(fx.handler, tc.method, "/api/onus/"+b20OnuID+"/map", admin, tc.body)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"data"`) {
			t.Errorf("map %s = %d %s", tc.method, rec.Code, rec.Body)
		}
	}
	fx.store.mapErr = store.ErrAlreadyMapped20
	rec = b20Do(fx.handler, "POST", "/api/onus/"+b20OnuID+"/map", admin,
		`{"customerId":"`+b20CustomerID+`"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "CUSTOMER_ALREADY_MAPPED") {
		t.Errorf("map konflik = %d %s", rec.Code, rec.Body)
	}
	fx.store.mapErr = store.ErrOnuNotFound20
	rec = b20Do(fx.handler, "DELETE", "/api/onus/"+b20OnuID+"/map", admin, "")
	if rec.Code != 404 {
		t.Errorf("map hilang = %d, want 404", rec.Code)
	}
}

func TestBatch20CpeTasksThreeBranches(t *testing.T) {
	fx := newB20Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Cabang mentah Q4: status/data persis, audit hanya 2xx.
	rec := b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"deviceId":"dev-1","taskName":"factoryReset","parameterValues":[["x","y"]]}`)
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
		len(fx.rawCalls) != 1 {
		t.Errorf("mentah = %d %s calls=%v", rec.Code, rec.Body, fx.rawCalls)
	}
	fx.rawResp = func() (int, any, error) { return 404, map[string]any{}, nil }
	before := len(fx.recorder.entries)
	rec = b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"deviceId":"dev-1","taskName":"reboot"}`)
	if rec.Code != 404 || len(fx.recorder.entries) != before {
		t.Errorf("mentah 404 = %d audit %d->%d", rec.Code, before, len(fx.recorder.entries))
	}
	fx.rawResp = nil
	// Wifi: 202, audit enqueue + cpe-changed.
	rec = b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"customerId":"`+b20CustomerID+`","ssid":"SSID-BARU","password":"canary-wifi-baru"}`)
	if rec.Code != 202 || len(fx.store.wifiFin) != 1 {
		t.Errorf("wifi = %d %s fin=%v", rec.Code, rec.Body, fx.store.wifiFin)
	}
	// Diagnostik: 201, audit parameters secret-like teredaksi.
	rec = b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"customerId":"`+b20CustomerID+`","action":"set_x","parameters":{"password":"canary-param"}}`)
	if rec.Code != 422 {
		t.Errorf("diagnostik action buruk = %d %s, want 422", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"customerId":"`+b20MissingID+`","action":"ping_test"}`)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "CUSTOMER_NOT_FOUND") {
		t.Errorf("diagnostik hilang = %d %s", rec.Code, rec.Body)
	}
	rec = b20Do(fx.handler, "POST", "/api/cpe/tasks", admin,
		`{"customerId":"`+b20CustomerID+`","action":"reboot_device","parameters":{"password":"canary-param","InternetGatewayDevice.LANDevice.1.WLANConfiguration.1.PreSharedKey.1.PreSharedKey":"canary-psk-wifi","pre_shared_key":"canary-psk2","PSK":"canary-psk3","sharedKey":"canary-psk4","host":"10.0.0.2"}}`)
	if rec.Code != 201 || fx.store.diagFin != "success" {
		t.Errorf("diagnostik = %d %s fin=%s", rec.Code, rec.Body, fx.store.diagFin)
	}
	// S2: audit parameters store nol canary, host sah utuh.
	auditRaw, _ := json.Marshal(fx.store.diagAudit)
	if strings.Contains(string(auditRaw), "canary") ||
		!strings.Contains(string(auditRaw), "[REDACTED]") ||
		!strings.Contains(string(auditRaw), "10.0.0.2") {
		t.Errorf("audit parameters S2 = %s", auditRaw)
	}
	for _, e := range fx.recorder.entries {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "canary") {
			t.Errorf("canary bocor audit: %s", raw)
		}
	}
	if strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary bocor log")
	}
	// Cap tasks 64 KiB.
	big := `{"customerId":"` + b20CustomerID + `","action":"ping_test","parameters":{"x":"` +
		strings.Repeat("a", 65*1024) + `"}}`
	if rec := b20Do(fx.handler, "POST", "/api/cpe/tasks", admin, big); rec.Code != 413 {
		t.Errorf("cap tasks = %d, want 413", rec.Code)
	}
}

func TestBatch20SecretsAndOntSettings(t *testing.T) {
	fx := newB20Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	rec := b20Do(fx.handler, "GET", "/api/cpe/dev-1/secrets", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "canary-sandi-wifi") ||
		!strings.Contains(rec.Body.String(), "canary-sandi-ont") ||
		rec.Header().Get("Pragma") != "no-cache" {
		t.Errorf("secrets = %d %s pragma=%q", rec.Code, rec.Body, rec.Header().Get("Pragma"))
	}
	if len(fx.recorder.entries) != 1 ||
		fx.recorder.entries[0].Target != "cpe:dev-1" {
		t.Errorf("audit secrets = %+v", fx.recorder.entries)
	}
	raw, _ := json.Marshal(fx.recorder.entries)
	if strings.Contains(string(raw), "canary") ||
		strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary secrets bocor audit/log")
	}
	rec = b20Do(fx.handler, "GET", "/api/cpe/dev-1/secrets?scope=wifi", admin, "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "accounts") {
		t.Errorf("secrets wifi = %d %s", rec.Code, rec.Body)
	}
	// Tidak ketemu 404 string tanpa audit; galat NBI 502.
	fx.genie.raw = nil
	before := len(fx.recorder.entries)
	rec = b20Do(fx.handler, "GET", "/api/cpe/dev-hilang/secrets", admin, "")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error":"Perangkat CPE tidak ditemukan"`) ||
		len(fx.recorder.entries) != before {
		t.Errorf("secrets 404 = %d %s", rec.Code, rec.Body)
	}
	fx.genie.listErr = errors.New("nbi mati sintetis")
	rec = b20Do(fx.handler, "GET", "/api/cpe/dev-1/secrets", admin, "")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "GENIEACS_UNAVAILABLE") ||
		len(fx.recorder.entries) != before {
		t.Errorf("secrets 502 = %d %s", rec.Code, rec.Body)
	}
	fx.genie.listErr = nil
	fx.genie.raw = b20SecretsDevice()
	// Audit fail-open Q3 dipertahankan: recorder gagal, sandi tetap keluar.
	fx.recorder.err = errors.New("audit mati sintetis")
	rec = b20Do(fx.handler, "GET", "/api/cpe/dev-1/secrets", admin, "")
	if rec.Code != 200 {
		t.Errorf("secrets audit fail-open = %d, want 200 Q3", rec.Code)
	}
	fx.recorder.err = nil

	// Ont settings jalur B: DEVICE kosong + ROUTER mentah lolos.
	fx.env["DEVICE_SECRET"] = ""
	fx.env["ROUTER_SECRET_KEY"] = " " + b20SecretB + " "
	rec = b20Do(fx.handler, "PUT", "/api/ont-web/settings", admin,
		`{"acsUrl":"http://acs.example.test:7547","informInterval":300,"acsPassword":"canary-acs","webUsername":" web "}`)
	if rec.Code != 200 || fx.store.ontSaved == nil || !fx.store.ontSaved.SetAcs {
		t.Fatalf("ont put = %d %s saved=%+v", rec.Code, rec.Body, fx.store.ontSaved)
	}
	plain, err := collector.DecryptCredential(*fx.store.ontSaved.AcsPassword,
		" "+b20SecretB+" ")
	if err != nil || plain != "canary-acs" {
		t.Errorf("roundtrip jalur B mentah = %q %v", plain, err)
	}
	if fx.store.ontSaved.WebUsername == nil || *fx.store.ontSaved.WebUsername != "web" {
		t.Errorf("web username trim = %v", fx.store.ontSaved.WebUsername)
	}
	// Username absen menghapus, password absen pertahankan,
	// "" menghapus password.
	rec = b20Do(fx.handler, "PUT", "/api/ont-web/settings", admin,
		`{"acsUrl":"http://acs.example.test:7547","informInterval":300,"acsPassword":""}`)
	if rec.Code != 200 || fx.store.ontSaved.WebUsername != nil ||
		!fx.store.ontSaved.SetAcs || fx.store.ontSaved.AcsPassword != nil {
		t.Errorf("ont kosong = %d saved=%+v", rec.Code, fx.store.ontSaved)
	}
	// Validasi acsUrl loopback + informInterval.
	for _, body := range []string{
		`{"acsUrl":"http://localhost:7547","informInterval":300}`,
		`{"acsUrl":"http://acs.example.test:7547","informInterval":10}`,
		`{rusak`,
	} {
		if rec := b20Do(fx.handler, "PUT", "/api/ont-web/settings", admin, body); rec.Code != 422 {
			t.Errorf("ont validasi %s = %d %s, want 422", body, rec.Code, rec.Body)
		}
	}
}

// S1 Galang: hostname ber-DNS metadata/link-local berhenti
// sebelum dial (Basic/sandi telnet tidak terkirim) untuk
// uji HTTP Batch 20 + telnet + HSGQ HTTP; literal metadata
// ditolak tanpa resolver; privat/loopback tetap lolos.
// S2: varian kunci PreSharedKey teredaksi audit.
func TestBatch20BlockedIPAndRedaction(t *testing.T) {
	ctx := context.Background()
	blocked := []string{"169.254.169.254", "169.254.0.1",
		"100.100.100.200", "fe80::1", "fd00:ec2::254",
		"0.0.0.0", "::", "224.0.0.1", "ff02::1",
		"::ffff:169.254.169.254", "::ffff:100.100.100.200"}
	for _, ipStr := range blocked {
		dials := 0
		lookup := func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP(ipStr)}, nil
		}
		dial := func(context.Context, net.IP, int) (net.Conn, error) {
			dials++
			return nil, errors.New("tidak boleh dial")
		}
		res := realOltHTTPTest20Net(ctx, "rebind.example.test", 80,
			false, "admin", "canary-sandi-tersimpan", lookup, dial)
		if res.OK || res.Code != "INVALID_HOST" ||
			res.Message != invalidHostMsg20 || dials != 0 {
			t.Errorf("HTTP resolusi %s = %+v dials=%d", ipStr, res, dials)
		}
		tres := realTelnetLoginNet(ctx, "rebind.example.test",
			"admin", "canary-sandi-tersimpan", lookup, dial)
		if tres.OK || tres.Code != "INVALID_HOST" || dials != 0 {
			t.Errorf("telnet resolusi %s = %+v dials=%d", ipStr, tres, dials)
		}
		if _, herr := realHsgqHTTPTestNet(ctx, "rebind.example.test",
			80, "admin", "canary-sandi-tersimpan", "real", lookup, dial); herr == nil || dials != 0 {
			t.Errorf("hsgq resolusi %s err=%v dials=%d", ipStr, herr, dials)
		} else if _, isInvalid := invalidHostMessage(herr); !isInvalid {
			t.Errorf("hsgq resolusi %s err bukan invalid-host: %v", ipStr, herr)
		}
	}
	// Literal metadata + hostname metadata: resolver tidak
	// dipanggil, nol dial, ketiga jalur.
	for _, host := range []string{"169.254.169.254",
		"100.100.100.200", "metadata.google.internal",
		"metadata.google.internal."} {
		dials, lookups := 0, 0
		lookup := func(context.Context, string) ([]net.IP, error) {
			lookups++
			return []net.IP{net.ParseIP("10.0.0.2")}, nil
		}
		dial := func(context.Context, net.IP, int) (net.Conn, error) {
			dials++
			return nil, errors.New("tidak boleh dial")
		}
		res := realOltHTTPTest20Net(ctx, host, 80, false,
			"admin", "canary-x", lookup, dial)
		tres := realTelnetLoginNet(ctx, host, "admin", "canary-x", lookup, dial)
		if res.Code != "INVALID_HOST" || tres.Code != "INVALID_HOST" ||
			dials != 0 || lookups != 0 {
			t.Errorf("literal %s http=%+v telnet=%+v dials=%d lookups=%d",
				host, res, tres, dials, lookups)
		}
	}
	// Privat + loopback lolos: HTTP dial IP hasil resolusi,
	// Basic hanya ke server lokal tes.
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer srv.Close()
	srvAddr := srv.Listener.Addr().String()
	for _, ipStr := range []string{"192.168.1.10", "10.0.0.2",
		"172.16.0.2", "127.0.0.1", "100.64.0.1"} {
		dialIP := ""
		lookup := func(context.Context, string) ([]net.IP, error) {
			return []net.IP{net.ParseIP(ipStr)}, nil
		}
		dial := func(dctx context.Context, ip net.IP, _ int) (net.Conn, error) {
			dialIP = ip.String()
			var d net.Dialer
			return d.DialContext(dctx, "tcp", srvAddr)
		}
		res := realOltHTTPTest20Net(ctx, "olt.lan", 80, false,
			"admin", "canary-x", lookup, dial)
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString(
			[]byte("admin:canary-x"))
		if !res.OK || dialIP != ipStr || gotAuth != wantAuth ||
			gotPath != "/api/v1/system" {
			t.Errorf("HTTP %s = %+v dialIP=%s auth=%q path=%s",
				ipStr, res, dialIP, gotAuth, gotPath)
		}
	}
	// Telnet privat lolos sampai login server lokal tes.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	received := make(chan string, 1)
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 256)
		all := ""
		_, _ = conn.Write([]byte("Username: "))
		n, _ := conn.Read(buf)
		all += string(buf[:n])
		_, _ = conn.Write([]byte("Password: "))
		n, _ = conn.Read(buf)
		all += string(buf[:n])
		_, _ = conn.Write([]byte("\nOLT> "))
		n, _ = conn.Read(buf)
		all += string(buf[:n])
		received <- all
	}()
	lookup := func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.0.0.5")}, nil
	}
	dial := func(dctx context.Context, ip net.IP, _ int) (net.Conn, error) {
		if ip.String() != "10.0.0.5" {
			t.Errorf("telnet dial ip = %s", ip)
		}
		var d net.Dialer
		return d.DialContext(dctx, "tcp", ln.Addr().String())
	}
	if tres := realTelnetLoginNet(ctx, "olt.lan", "admin",
		"canary-telnet", lookup, dial); !tres.OK {
		t.Errorf("telnet privat = %+v", tres)
	}
	if all := <-received; !strings.Contains(all, "canary-telnet") {
		t.Errorf("telnet server lokal tidak terima login: %q", all)
	}
	// S2 varian kunci.
	redacted := redactParams20(map[string]any{
		"InternetGatewayDevice.LANDevice.1.WLANConfiguration.1.PreSharedKey.1.PreSharedKey": "canary1",
		"preSharedKey": "canary2", "PRE_SHARED_KEY": "canary3",
		"pre-shared-key": "canary4", "psk": "canary5",
		"sharedKey": "canary6", "wpaKey": "canary7",
		"X_CMS_KeyPassphrase": "canary8", "host": "10.0.0.2",
		"key": "bukan-secret",
	})
	raw, _ := json.Marshal(redacted)
	if strings.Contains(string(raw), "canary") ||
		!strings.Contains(string(raw), "10.0.0.2") ||
		!strings.Contains(string(raw), "bukan-secret") {
		t.Errorf("redactParams20 S2 = %s", raw)
	}
	// Dewi minor 4: host berskema dial port target, record
	// port pemanggil 80 + details info sukses.
	fx := newB20Fixture(t, batch8GuardStore())
	rec := b20Do(fx.handler, "POST", "/api/olts", sessionJWT("admin-1"),
		`{"name":"O","host":"https://10.0.0.9:8443","brand":"B","driver":"hsgq","username":"admin","password":"canary-x"}`)
	if rec.Code != 201 || fx.httpHost != "10.0.0.9" ||
		fx.httpPort != 8443 || !fx.httpTLS ||
		len(fx.store.records) != 1 ||
		fx.store.records[0].Port != 80 ||
		!strings.Contains(string(fx.store.records[0].Details),
			"OLT terhubung") {
		t.Errorf("minor4 = %d %s dial=%s:%d tls=%v records=%+v",
			rec.Code, rec.Body, fx.httpHost, fx.httpPort, fx.httpTLS,
			fx.store.records)
	}
	// Dewi minor 5: String(array) JS.
	if got := jsString20([]any{float64(1), nil, "x"}); got != "1,,x" {
		t.Errorf("jsString20 array = %q", got)
	}
}
