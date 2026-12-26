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
	"net/url"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

// Batch 18 handler Jalur A 7 POST: matriks guard (ping
// sesi-saja Q1, router:manage 3, cpe:manage 3), ping
// shaping/validasi longgar, test record/audit/simulator,
// discover /proc+cidr+probe fake, reboot task/audit ganda,
// wifi plan/readback/verify, cpe/test config/scrub, stub
// 405 + literal-vs-wildcard + redaksi log. Fake semua,
// nol perangkat asli.

const (
	b18RouterID   = "550e8400-e29b-41d4-a716-446655440301"
	b18CustomerID = "550e8400-e29b-41d4-a716-446655440302"
	b18MissingID  = "550e8400-e29b-41d4-a716-446655440399"
	b18TaskID     = "550e8400-e29b-41d4-a716-446655440303"
)

var b18Now = time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

type fakeRouterCpeStore struct {
	pingRow   *store.RouterPingRow
	testRow   *store.RouterTestRow
	customer  *store.CpeCustomerRow
	records   []store.DeviceTestRecord
	audits    []string
	touched   []string
	created   int
	finished  []string
	finishPay []string
}

func (f *fakeRouterCpeStore) RouterPingByID(_ context.Context, id string) (*store.RouterPingRow, error) {
	if id == b18MissingID {
		return nil, nil
	}
	if f.pingRow != nil {
		return f.pingRow, nil
	}
	return &store.RouterPingRow{Host: "10.0.0.1", Username: "admin", Status: "aktif"}, nil
}
func (f *fakeRouterCpeStore) RouterTestByID(_ context.Context, id string) (*store.RouterTestRow, error) {
	if id == b18MissingID {
		return nil, nil
	}
	if f.testRow != nil {
		row := *f.testRow
		row.ID = id
		return &row, nil
	}
	return &store.RouterTestRow{ID: id, Host: "10.0.0.1", Protocol: "rest",
		Username: "admin", Password: "canary-sandi-router"}, nil
}
func (f *fakeRouterCpeStore) TouchRouterLastSeen(_ context.Context, id string, _ time.Time) error {
	f.touched = append(f.touched, id)
	return nil
}
func (f *fakeRouterCpeStore) CpeCustomerByID(_ context.Context, id string) (*store.CpeCustomerRow, error) {
	if !pingUUIDRe.MatchString(id) {
		return nil, errors.New("invalid input syntax for type uuid")
	}
	if id == b18MissingID {
		return nil, nil
	}
	if f.customer != nil {
		return f.customer, nil
	}
	return &store.CpeCustomerRow{ID: id, Name: "Pelanggan Sintetis",
		PppoeUsername: "17060001101@runsnet.id"}, nil
}
func (f *fakeRouterCpeStore) CreateCpeRebootTask(_ context.Context, userID string, customer store.CpeCustomerRow) (*store.CpeRebootTaskRow, error) {
	f.created++
	return &store.CpeRebootTaskRow{
		ID: b18TaskID, CustomerID: customer.ID, Action: "reboot_device",
		CreatedBy: &userID, Status: "pending",
		CreatedAt: b18Now, UpdatedAt: b18Now,
	}, nil
}
func (f *fakeRouterCpeStore) FinishCpeTask(_ context.Context, _, status string, payload json.RawMessage, _ time.Time) error {
	f.finished = append(f.finished, status)
	f.finishPay = append(f.finishPay, string(payload))
	return nil
}
func (f *fakeRouterCpeStore) ActorLabel(context.Context, string) (string, error) {
	return "Admin Sintetis", nil
}
func (f *fakeRouterCpeStore) SaveDeviceTest(_ context.Context, r store.DeviceTestRecord) error {
	f.records = append(f.records, r)
	return nil
}
func (f *fakeRouterCpeStore) RecordAuditService(_ context.Context, _, action, target string, _ any) error {
	f.audits = append(f.audits, action+" "+target)
	return nil
}

type fakeMeasure struct {
	data  []byte
	err   error
	calls []map[string]any
}

func (f *fakeMeasure) Read(context.Context, string, string, url.Values) ([]byte, error) {
	return nil, errors.New("tidak dipakai")
}
func (f *fakeMeasure) Measure(_ context.Context, _, _ string, body map[string]any) ([]byte, error) {
	f.calls = append(f.calls, body)
	if f.err != nil {
		return nil, f.err
	}
	if f.data != nil {
		return f.data, nil
	}
	return []byte(`[{"seq":"0","host":"8.8.8.8","size":"56","ttl":"64","time":"1.20ms","packet-loss":"0","min-rtt":"1.20ms","avg-rtt":"1.20ms","max-rtt":"1.20ms"}]`), nil
}
func (f *fakeMeasure) ServiceAddress(context.Context, string, string) (string, error) {
	return "", nil
}

type fakePreflight struct {
	result routerproxy.PreflightResult
	calls  []routerproxy.PreflightInput
}

func (f *fakePreflight) Preflight(_ context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult {
	f.calls = append(f.calls, in)
	if f.result.Code != "" {
		return f.result
	}
	return routerproxy.PreflightResult{
		OK: true, Code: "OK", Message: "Sukses: handshake router berhasil.",
		LatencyMs: 7, Port: 80, Endpoint: "http://10.0.0.1:80",
		Version: "7.14", CPULoad: 8, Uptime: "3d4h12m",
		BoardName: "RB4011", FreeMemory: 100, TotalMemory: 200,
		SourceIP: "203.0.113.9", LocalSourceIP: "10.0.0.9",
	}
}

type fakeGenie struct {
	raw           map[string]any
	applyValues   bool
	deviceFound   bool
	postStatuses  []int
	postCalls     []string
	listErr       error
	projectedErr  error
	projected     []map[string]any
	lastCfg       genieConfig
	lastTimeoutMs int
}

func b18RawDevice() map[string]any {
	return map[string]any{
		"_id": "dev-1",
		"InternetGatewayDevice": map[string]any{
			"LANDevice": map[string]any{
				"1": map[string]any{
					"WLANConfiguration": map[string]any{
						"1": map[string]any{
							"SSID":                map[string]any{"_value": "SSID-LAMA", "_writable": true},
							"X_CMS_KeyPassphrase": map[string]any{"_value": "sandi-lama-123", "_writable": true},
							"KeyPassphrase":       map[string]any{"_value": "", "_writable": true},
							"PreSharedKey": map[string]any{
								"1": map[string]any{
									"KeyPassphrase": map[string]any{"_value": "x", "_writable": false},
								},
							},
						},
					},
				},
			},
		},
	}
}

func (f *fakeGenie) ListDevices(_ context.Context, query string) ([]map[string]any, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if strings.Contains(query, "dev-1") && f.raw != nil {
		return []map[string]any{f.raw}, nil
	}
	return []map[string]any{}, nil
}
func (f *fakeGenie) ListDevicesProjected(_ context.Context, query, _ string) ([]map[string]any, error) {
	if f.projectedErr != nil {
		return nil, f.projectedErr
	}
	if f.projected != nil {
		return f.projected, nil
	}
	if strings.Contains(query, "WANPPPConnection") {
		if f.deviceFound {
			return []map[string]any{{"_id": "dev-1"}}, nil
		}
		return []map[string]any{}, nil
	}
	return []map[string]any{{"_id": "dev-1"}, {"_id": "dev-2"}}, nil
}
func (f *fakeGenie) PostTask(_ context.Context, deviceID string, task map[string]any, _ bool, waitMs int) (int, string, error) {
	name, _ := task["name"].(string)
	f.postCalls = append(f.postCalls, fmt.Sprintf("%s %s %d", deviceID, name, waitMs))
	status := 200
	if len(f.postStatuses) > 0 {
		status = f.postStatuses[0]
		f.postStatuses = f.postStatuses[1:]
	}
	if status != 200 && status != 202 {
		return status, "", fmt.Errorf("nbi task failed with status %d", status)
	}
	if name == "setParameterValues" && f.applyValues && f.raw != nil {
		values, _ := task["parameterValues"].([]any)
		for _, item := range values {
			triple, _ := item.([]any)
			if len(triple) != 3 {
				continue
			}
			path, _ := triple[0].(string)
			value, _ := triple[1].(string)
			node := wifiNode(f.raw, strings.TrimSuffix(path, "."+path[strings.LastIndex(path, ".")+1:]))
			_ = node
			// Terapkan ke leaf persis path.
			parts := strings.Split(path, ".")
			parent := wifiNode(f.raw, strings.Join(parts[:len(parts)-1], "."))
			if parent != nil {
				if leaf, isObj := parent[parts[len(parts)-1]].(map[string]any); isObj {
					leaf["_value"] = value
				}
			}
		}
	}
	return status, "task-1", nil
}

type b18Fixture struct {
	handler   http.Handler
	store     *fakeRouterCpeStore
	measure   *fakeMeasure
	preflight *fakePreflight
	genie     *fakeGenie
	recorder  *fakeRecorder
	logs      *bytes.Buffer
	env       map[string]string
	probeHits map[string]*restProbe
	procFiles map[string]string
}

func newB18Fixture(t *testing.T, guardStore *fakeGuardStore) *b18Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fx := &b18Fixture{
		store: &fakeRouterCpeStore{}, measure: &fakeMeasure{},
		preflight: &fakePreflight{},
		genie:     &fakeGenie{raw: b18RawDevice(), applyValues: true, deviceFound: true},
		recorder:  recorder, logs: &bytes.Buffer{},
		env: map[string]string{
			"DASHBOARD_DATA": "live", "GENIEACS_NBI_URL": "http://genieacs.test:7557",
			"GENIEACS_NBI_USER": "nbi-admin", "GENIEACS_NBI_PASSWORD": "canary-sandi-nbi",
		},
		probeHits: map[string]*restProbe{},
		procFiles: map[string]string{},
	}
	h := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(fx.logs, nil)),
		Guard:  guard, RouterCpeActions: fx.store,
		Routers: fx.measure, RouterPreflight: fx.preflight,
		NetworkReadEnv: func(key string) string { return fx.env[key] },
		Now:            func() time.Time { return b18Now },
		RouterCpeGenieClient: func(cfg genieConfig, timeoutMs int) genieNbi {
			fx.genie.lastCfg, fx.genie.lastTimeoutMs = cfg, timeoutMs
			return fx.genie
		},
		RouterCpeDiscoverProbe: func(_ context.Context, ip string, port int, useTLS bool) *restProbe {
			return fx.probeHits[fmt.Sprintf("%s:%d", ip, port)]
		},
		RouterCpeReadProc: func(path string) ([]byte, error) {
			content, exists := fx.procFiles[path]
			if !exists {
				return nil, errors.New("tidak ada")
			}
			return []byte(content), nil
		},
	})
	fx.handler = h
	return fx
}

func b18Do(h http.Handler, method, target, auth, body, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var b18Paths = []struct{ path, body, ct string }{
	{"/api/routers/" + b18RouterID + "/ping", `{}`, "application/json"},
	{"/api/routers/" + b18RouterID + "/test", "", ""},
	{"/api/routers/discover", `{}`, "application/json"},
	{"/api/routers/test", `{"host":"10.0.0.1","username":"admin","password":"canary-sandi-pemanggil"}`, "application/json"},
	{"/api/cpe/" + b18CustomerID + "/reboot", "", ""},
	{"/api/cpe/dev-1/wifi", `{"index":1,"ssid":"SSID-BARU"}`, "application/json"},
	{"/api/cpe/test", `{"mode":"simulator"}`, "application/json"},
}

func TestBatch18GuardMatrix7(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	for i, p := range b18Paths {
		if rec := b18Do(fx.handler, "POST", p.path, "", p.body, p.ct); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", p.path, rec.Code)
		}
		if rec := b18Do(fx.handler, "POST", p.path, sessionJWT("banned"), p.body, p.ct); rec.Code != 401 {
			t.Errorf("banned %s = %d, want 401", p.path, rec.Code)
		}
		wantUser := 403
		if i == 0 {
			wantUser = 200 // ping sesi-saja Q1
		}
		if rec := b18Do(fx.handler, "POST", p.path, sessionJWT("user-1"), p.body, p.ct); rec.Code != wantUser {
			t.Errorf("user %s = %d %s, want %d", p.path, rec.Code, rec.Body, wantUser)
		}
		rec := b18Do(fx.handler, "POST", p.path, sessionJWT("admin-1"), p.body, p.ct)
		if rec.Code != 200 {
			t.Errorf("admin %s = %d %s, want 200", p.path, rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s cache = %q", p.path, rec.Header().Get("Cache-Control"))
		}
	}
	// Permission sebelum validasi.
	for _, p := range []struct{ path, body string }{
		{"/api/routers/test", `{"host":123}`},
		{"/api/cpe/dev-1/wifi", `{"index":99}`},
		{"/api/routers/discover", `{"cidr":123}`},
	} {
		if rec := b18Do(fx.handler, "POST", p.path, sessionJWT("user-1"), p.body, "application/json"); rec.Code != 403 {
			t.Errorf("user %s = %d, want 403 permission dulu", p.path, rec.Code)
		}
	}
	// Api-key read POST 403 semua; read-write user hanya ping;
	// read-write admin reboot lolos (Q2/Q3 paritas).
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	fx2 := newB18Fixture(t, fake)
	for _, p := range b18Paths {
		if rec := b18Do(fx2.handler, "POST", p.path, token, p.body, p.ct); rec.Code != 403 {
			t.Errorf("api-key read %s = %d, want 403", p.path, rec.Code)
		}
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	fx3 := newB18Fixture(t, fake)
	if rec := b18Do(fx3.handler, "POST", b18Paths[0].path, token, `{}`, "application/json"); rec.Code != 200 {
		t.Errorf("api-key read-write user ping = %d %s", rec.Code, rec.Body)
	}
	if rec := b18Do(fx3.handler, "POST", b18Paths[4].path, token, "", ""); rec.Code != 403 {
		t.Errorf("api-key read-write user reboot = %d, want 403", rec.Code)
	}
	fake, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	fx4 := newB18Fixture(t, fake)
	if rec := b18Do(fx4.handler, "POST", b18Paths[4].path, token, "", ""); rec.Code != 200 {
		t.Errorf("api-key read-write admin reboot = %d %s", rec.Code, rec.Body)
	}
	// Origin asing sesi = 403.
	req := httptest.NewRequest("POST", b18Paths[0].path, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("origin asing = %d, want 403", rec.Code)
	}
	if strings.Contains(fx.logs.String(), "canary-sandi") {
		t.Errorf("canary sandi bocor log: %s", fx.logs)
	}
}

func TestBatch18RouterPing(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	path := "/api/routers/" + b18RouterID + "/ping"
	rec := b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
		!strings.Contains(rec.Body.String(), "PING 8.8.8.8") ||
		!strings.Contains(rec.Body.String(), `"packetLoss":0`) {
		t.Fatalf("ping bawaan = %d %s", rec.Code, rec.Body)
	}
	if fx.measure.calls[0]["address"] != "8.8.8.8" || fx.measure.calls[0]["count"] != float64(4) {
		t.Errorf("measure body = %v", fx.measure.calls[0])
	}
	// host menang target, count pecahan lolos, clamp.
	b18Do(fx.handler, "POST", path, admin, `{"host":"1.1.1.1","target":"9.9.9.9","count":2.5}`, "application/json")
	if fx.measure.calls[1]["address"] != "1.1.1.1" || fx.measure.calls[1]["count"] != 2.5 {
		t.Errorf("measure host/count = %v", fx.measure.calls[1])
	}
	b18Do(fx.handler, "POST", path, admin, `{"count":-5}`, "application/json")
	if fx.measure.calls[2]["count"] != float64(1) {
		t.Errorf("count negatif = %v, want 1", fx.measure.calls[2])
	}
	b18Do(fx.handler, "POST", path, admin, `{"count":"abc"}`, "text/plain")
	if fx.measure.calls[3]["count"] != float64(4) {
		t.Errorf("count non-angka = %v, want 4", fx.measure.calls[3])
	}
	// JSON rusak = {} bawaan.
	if rec := b18Do(fx.handler, "POST", path, admin, `{rusak`, "application/json"); rec.Code != 200 {
		t.Errorf("JSON rusak = %d %s, want 200 bawaan", rec.Code, rec.Body)
	}
	// Validasi longgar persis: target buruk/id buruk 400 tanpa code.
	for _, tc := range []struct{ path, body, want string }{
		{path, `{"host":"a_b"}`, "Target host atau IP tidak valid."},
		{path, `{"host":123}`, "targetInput.trim is not a function"},
		{"/api/routers/bukan-uuid/ping", `{}`, "ID router tidak valid."},
		{"/api/routers/" + b18MissingID + "/ping", `{}`, "Router tidak ditemukan atau tidak aktif."},
	} {
		rec := b18Do(fx.handler, "POST", tc.path, admin, tc.body, "application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), tc.want) ||
			strings.Contains(rec.Body.String(), `"code"`) {
			t.Errorf("%s %s = %d %s, want 400 %q tanpa code", tc.path, tc.body, rec.Code, rec.Body, tc.want)
		}
	}
	if rec := b18Do(fx.handler, "POST", path, admin, `null`, "application/json"); rec.Code != 500 {
		t.Errorf("body null = %d, want 500", rec.Code)
	}
	// Oktet >255 sah persis legacy.
	if rec := b18Do(fx.handler, "POST", path, admin, `{"host":"999.999.999.999"}`, "application/json"); rec.Code != 200 {
		t.Errorf("oktet >255 = %d %s", rec.Code, rec.Body)
	}
	// Nonaktif/dekripsi/sanitize/measure error.
	fx.store.pingRow = &store.RouterPingRow{Host: "10.0.0.1", Status: "nonaktif"}
	if rec := b18Do(fx.handler, "POST", path, admin, `{}`, "application/json"); rec.Code != 400 {
		t.Errorf("nonaktif = %d, want 400", rec.Code)
	}
	fx.store.pingRow = &store.RouterPingRow{Host: "10.0.0.1", Status: "aktif", DecryptErrMsg: "gagal dekripsi sintetis"}
	if rec := b18Do(fx.handler, "POST", path, admin, `{}`, "application/json"); !strings.Contains(rec.Body.String(), "gagal dekripsi sintetis") {
		t.Errorf("dekripsi = %s", rec.Body)
	}
	fx.store.pingRow = &store.RouterPingRow{Host: "host buruk/path", Status: "aktif"}
	if rec := b18Do(fx.handler, "POST", path, admin, `{}`, "application/json"); rec.Code != 400 {
		t.Errorf("sanitize host = %d %s, want 400", rec.Code, rec.Body)
	}
	fx.store.pingRow = nil
	fx.measure.err = errors.New("router menolak measure sintetis")
	if rec := b18Do(fx.handler, "POST", path, admin, `{}`, "application/json"); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "router menolak measure sintetis") {
		t.Errorf("measure err = %d %s", rec.Code, rec.Body)
	}
	// Minor 2: galat transport dial disaring generik, alamat
	// router tersimpan tidak bocor ke pemanggil sesi-saja.
	fx.measure.err = errors.New("hubungi router: dial tcp 10.99.88.77:443: connect: connection refused")
	rec = b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Gagal menghubungi router. Pastikan alamat benar dan perangkat menyala.") ||
		strings.Contains(rec.Body.String(), "10.99.88.77") ||
		strings.Contains(rec.Body.String(), "dial tcp") {
		t.Errorf("measure dial canary = %d %s", rec.Code, rec.Body)
	}
	fx.measure.err = nil
	// Paket kosong: RTT palsu Q5, ok false tetap 200.
	fx.measure.data = []byte(`{"bukan":"array"}`)
	rec = b18Do(fx.handler, "POST", path, admin, `{"count":4}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":false`) ||
		!strings.Contains(rec.Body.String(), `"minRtt":"1.2ms"`) ||
		!strings.Contains(rec.Body.String(), `"packetLossPct":100`) {
		t.Errorf("paket kosong = %d %s", rec.Code, rec.Body)
	}
	// Cap 413 tercatat.
	big := `{"host":"` + strings.Repeat("a", 17*1024) + `"}`
	if rec := b18Do(fx.handler, "POST", path, admin, big, "application/json"); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	if len(fx.recorder.entries) != 0 || len(fx.store.audits) != 0 {
		t.Errorf("ping wajib nol audit: %v %v", fx.recorder.entries, fx.store.audits)
	}
}

func TestBatch18RouterTest(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	byID := "/api/routers/" + b18RouterID + "/test"
	rec := b18Do(fx.handler, "POST", byID, admin, "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":"mikrotik"`) ||
		!strings.Contains(rec.Body.String(), `"code":"OK"`) ||
		strings.Contains(rec.Body.String(), "architecture") {
		t.Fatalf("{id}/test = %d %s", rec.Code, rec.Body)
	}
	if len(fx.store.records) != 1 || fx.store.records[0].Type != "mikrotik" ||
		fx.store.records[0].DeviceID == nil {
		t.Errorf("record = %+v", fx.store.records)
	}
	if len(fx.store.touched) != 1 || len(fx.store.audits) != 1 ||
		!strings.HasPrefix(fx.store.audits[0], "router-connection-tested ") {
		t.Errorf("touch/audit = %v %v", fx.store.touched, fx.store.audits)
	}
	for _, tc := range []struct {
		path string
		row  *store.RouterTestRow
		code int
		want string
	}{
		{"/api/routers/bukan-uuid/test", nil, 404, "ROUTER_NOT_FOUND"},
		{"/api/routers/" + b18MissingID + "/test", nil, 404, "ROUTER_NOT_FOUND"},
		{byID, &store.RouterTestRow{Host: "10.0.0.1", Protocol: "rest", Username: "admin", DecryptErr: true}, 422, "DECRYPT_FAILED"},
		{byID, &store.RouterTestRow{Host: "10.0.0.1", Protocol: "rest", Username: "admin"}, 422, "NO_CREDENTIALS"},
	} {
		fx.store.testRow = tc.row
		rec := b18Do(fx.handler, "POST", tc.path, admin, "", "")
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s = %d %s, want %d %s", tc.path, rec.Code, rec.Body, tc.code, tc.want)
		}
	}
	fx.store.testRow = nil
	// Gagal probe: 200 ok:false, kode dinormalkan HTTP_ERROR
	// di record/respons, audit tetap, tanpa touch.
	fx.preflight.result = routerproxy.PreflightResult{
		OK: false, Code: "CONNECTION_FAILED", Message: "gagal canary-sandi-router",
		LatencyMs: 5, Port: 80, Endpoint: "http://10.0.0.1:80"}
	touchedBefore := len(fx.store.touched)
	rec = b18Do(fx.handler, "POST", byID, admin, "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"code":"HTTP_ERROR"`) ||
		strings.Contains(rec.Body.String(), "canary-sandi-router") {
		t.Errorf("{id}/test gagal = %d %s", rec.Code, rec.Body)
	}
	if len(fx.store.touched) != touchedBefore {
		t.Errorf("gagal tidak boleh touch lastSeen")
	}
	// Adhoc validasi/sanitize/wrong-port/username kosong.
	adhoc := "/api/routers/test"
	for _, tc := range []struct{ body, want string }{
		{`{"host":"10.0.0.1"}`, "VALIDATION_ERROR"},
		{`{"host":"  ","username":"admin","password":"x"}`, "INVALID_HOST"},
		{`{"host":"http://10.0.0.1/path","username":"admin","password":"x"}`, "Host tidak boleh memuat path."},
	} {
		rec := b18Do(fx.handler, "POST", adhoc, admin, tc.body, "application/json")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), tc.want) ||
			strings.Contains(rec.Body.String(), `"details"`) {
			t.Errorf("adhoc %s = %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	fx.preflight.result = routerproxy.PreflightResult{}
	rec = b18Do(fx.handler, "POST", adhoc, admin,
		`{"host":"10.0.0.1","port":8728,"protocol":"rest","username":"admin","password":"canary-sandi-pemanggil","ekstra":1}`,
		"application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"code":"WRONG_PORT"`) ||
		!strings.Contains(rec.Body.String(), `"sourceIp":null`) {
		t.Errorf("wrong port = %d %s", rec.Code, rec.Body)
	}
	// Minor 1: username kosong = pesan json.message v1
	// "host dan username wajib", bukan "invalid_request".
	rec = b18Do(fx.handler, "POST", adhoc, admin,
		`{"host":"10.0.0.1","username":"  ","password":""}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "host dan username wajib") ||
		strings.Contains(rec.Body.String(), "invalid_request") {
		t.Errorf("username spasi = %d %s", rec.Code, rec.Body)
	}
	// Minor 1: host/username tersimpan kosong {id}/test =
	// CONNECTION_FAILED ternormalisasi HTTP_ERROR di
	// record/respons/audit, tanpa memanggil preflight
	// (bukan INVALID_HOST "Alamat router tidak valid.").
	for _, row := range []*store.RouterTestRow{
		{Host: "", Protocol: "rest", Username: "admin", Password: "canary-sandi-router"},
		{Host: "  ", Protocol: "rest", Username: "admin", Password: "canary-sandi-router"},
		{Host: "10.0.0.1", Protocol: "rest", Username: "", Password: "canary-sandi-router"},
	} {
		fx.store.testRow = row
		preflightBefore := len(fx.preflight.calls)
		auditsBefore := len(fx.store.audits)
		rec = b18Do(fx.handler, "POST", byID, admin, "", "")
		last := fx.store.records[len(fx.store.records)-1]
		if rec.Code != 200 ||
			!strings.Contains(rec.Body.String(), `"code":"HTTP_ERROR"`) ||
			!strings.Contains(rec.Body.String(), "host dan username wajib") ||
			strings.Contains(rec.Body.String(), "INVALID_HOST") ||
			strings.Contains(rec.Body.String(), "Alamat router tidak valid") ||
			last.Code != "HTTP_ERROR" || last.Message != "host dan username wajib" ||
			len(fx.preflight.calls) != preflightBefore ||
			len(fx.store.audits) != auditsBefore+1 {
			t.Errorf("tersimpan kosong %+v = %d %s record=%+v", row, rec.Code, rec.Body, last)
		}
	}
	fx.store.testRow = nil
	// Simulator .0/.255/ok.
	for _, tc := range []struct{ host, want string }{
		{"10.0.0.0", `"code":"TIMEOUT"`},
		{"10.0.0.255", `"code":"AUTH_FAILED"`},
		{"10.0.0.1", `"board-name":"RB4011iGS+"`},
	} {
		rec := b18Do(fx.handler, "POST", adhoc, admin,
			fmt.Sprintf(`{"host":%q,"username":"admin","password":"x","mode":"simulator"}`, tc.host),
			"application/json")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("simulator %s = %d %s", tc.host, rec.Code, rec.Body)
		}
	}
	// Real gagal: data.message teredaksi, result mentah Q4,
	// sourceIp "" persis kode legacy, groupCheck null.
	fx.preflight.result = routerproxy.PreflightResult{
		OK: false, Code: "CONNECTION_FAILED",
		Message: "gagal canary-sandi-pemanggil", LatencyMs: 3,
		Port: 80, Endpoint: "http://10.0.0.1:80"}
	rec = b18Do(fx.handler, "POST", adhoc, admin,
		`{"host":"10.0.0.1","username":"admin","password":"canary-sandi-pemanggil"}`,
		"application/json")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"sourceIp":""`) ||
		strings.Count(body, "canary-sandi-pemanggil") != 1 {
		t.Errorf("adhoc real gagal = %d %s (canary hanya di result mentah)", rec.Code, body)
	}
	if len(fx.store.audits) != 5 { // {id}/test sukses+gagal+3 tersimpan kosong, adhoc nol audit
		t.Errorf("audit = %v", fx.store.audits)
	}
}

func TestBatch18RouterDiscover(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	path := "/api/routers/discover"
	for _, tc := range []struct{ body, want string }{
		{`{"cidr":123}`, "Rentang jaringan tidak valid."},
		{`{"cidr":"bukan-cidr"}`, "Format rentang harus a.b.c.d/n"},
		{`{"cidr":"10.0.0.0/23"}`, "Rentang yang boleh dipindai: /24 sampai /32."},
		{`{"cidr":"8.8.8.0/24"}`, "Hanya rentang jaringan privat"},
		{`{"cidr":"127.0.0.0/24"}`, "Hanya rentang jaringan privat"},
	} {
		rec := b18Do(fx.handler, "POST", path, admin, tc.body, "application/json")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("discover %s = %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	if rec := b18Do(fx.handler, "POST", path, admin, `{}`, "text/plain"); rec.Code != 415 {
		t.Errorf("content-type = %d, want 415", rec.Code)
	}
	// Gateway publik tetap tampil, tetangga MikroTik, pindai
	// hanya REST hidup/reset, urut rank.
	fx.procFiles["/proc/net/route"] = "Iface Destination Gateway Flags\n" +
		"eth0 00000000 0101A8C0 0003\neth0 0000A8C0 00000000 0001\n"
	fx.procFiles["/proc/net/arp"] = "IP address HW type Flags HW address Mask Device\n" +
		"192.168.1.2 0x1 0x2 4c:5e:0c:11:22:33 * eth0\n" +
		"192.168.1.3 0x1 0x2 aa:bb:cc:11:22:33 * eth0\n"
	fx.probeHits["192.168.1.2:80"] = &restProbe{Port: 80, Status: 401}
	fx.probeHits["10.20.30.1:443"] = &restProbe{Port: 443, TLS: true, Status: "reset"}
	rec := b18Do(fx.handler, "POST", path, admin,
		`{"cidr":"10.20.30.0/30","ekstra":true}`, "application/json")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"scanned":2`) ||
		!strings.Contains(body, `"address":"192.168.1.1"`) ||
		!strings.Contains(body, `"address":"192.168.1.2"`) ||
		!strings.Contains(body, `"address":"10.20.30.1"`) ||
		strings.Contains(body, "10.20.30.2") ||
		strings.Contains(body, "192.168.1.3") {
		t.Fatalf("discover = %d %s", rec.Code, body)
	}
	if strings.Index(body, "192.168.1.2") > strings.Index(body, "10.20.30.1") {
		t.Errorf("rank REST hidup harus sebelum reset: %s", body)
	}
	// CGNAT boleh, /32 satu alamat, cidr kosong = tanpa pindai.
	rec = b18Do(fx.handler, "POST", path, admin, `{"cidr":"100.64.0.1/32"}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"scanned":1`) {
		t.Errorf("CGNAT /32 = %d %s", rec.Code, rec.Body)
	}
	rec = b18Do(fx.handler, "POST", path, admin, `{"cidr":"  "}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"scanned":0`) {
		t.Errorf("cidr kosong = %d %s", rec.Code, rec.Body)
	}
	if hosts, err := expandCidr("10.0.0.129/25"); err != nil || len(hosts) != 126 || hosts[0] != "10.0.0.129" {
		t.Errorf("expand /25 = %v %v", hosts, err)
	}
}

func TestBatch18CpeRebootWifi(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	reboot := "/api/cpe/" + b18CustomerID + "/reboot"
	rec := b18Do(fx.handler, "POST", reboot, admin, "", "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"ok":true`) ||
		!strings.Contains(body, "Tugas reboot_device berhasil dieksekusi seketika") ||
		!strings.Contains(body, "Pelanggan Sintetis") ||
		strings.Contains(body, "errorReason") {
		t.Fatalf("reboot = %d %s", rec.Code, body)
	}
	if len(fx.recorder.entries) != 1 ||
		fx.recorder.entries[0].Action != "cpe-changed" ||
		fx.recorder.entries[0].Target != reboot {
		t.Errorf("audit reboot = %+v", fx.recorder.entries)
	}
	if fx.genie.postCalls[0] != "dev-1 reboot 5000" {
		t.Errorf("postTask = %v", fx.genie.postCalls)
	}
	// 202 antre.
	fx.genie.postStatuses = []int{202}
	rec = b18Do(fx.handler, "POST", reboot, admin, "", "")
	if !strings.Contains(rec.Body.String(), "diantrekan di GenieACS") {
		t.Errorf("reboot 202 = %s", rec.Body)
	}
	// Device tidak ketemu: 400, tanpa audit withAudit.
	fx.genie.deviceFound = false
	auditBefore := len(fx.recorder.entries)
	rec = b18Do(fx.handler, "POST", reboot, admin, "", "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Perangkat tidak ditemukan di GenieACS atau pelanggan offline.") ||
		len(fx.recorder.entries) != auditBefore {
		t.Errorf("reboot tak ketemu = %d %s audit=%d", rec.Code, rec.Body, len(fx.recorder.entries))
	}
	fx.genie.deviceFound = true
	fx.genie.postStatuses = []int{504}
	rec = b18Do(fx.handler, "POST", reboot, admin, "", "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "mungkin offline (HTTP 504)") {
		t.Errorf("reboot 504 = %d %s", rec.Code, rec.Body)
	}
	// Minor 2: galat dial resolusi PPPoE disaring generik
	// legacy "fetch failed" di respons + payload task
	// (errorReason tersimpan DB), alamat NBI tidak bocor.
	fx.genie.projectedErr = errors.New("http execute GET http://10.99.88.66:7557/devices: dial tcp 10.99.88.66:7557: connect: connection refused")
	rec = b18Do(fx.handler, "POST", reboot, admin, "", "")
	payload := fx.store.finishPay[len(fx.store.finishPay)-1]
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"errorReason":"fetch failed"`) ||
		!strings.Contains(payload, `"errorReason":"fetch failed"`) ||
		strings.Contains(rec.Body.String(), "10.99.88.66") ||
		strings.Contains(payload, "10.99.88.66") ||
		strings.Contains(rec.Body.String(), "dial tcp") {
		t.Errorf("reboot dial canary = %d %s payload=%s", rec.Code, rec.Body, payload)
	}
	fx.genie.projectedErr = nil
	// Pelanggan tidak ada 404, id bukan UUID 500.
	if rec := b18Do(fx.handler, "POST", "/api/cpe/"+b18MissingID+"/reboot", admin, "", ""); rec.Code != 404 {
		t.Errorf("reboot missing = %d, want 404", rec.Code)
	}
	if rec := b18Do(fx.handler, "POST", "/api/cpe/bukan-uuid/reboot", admin, "", ""); rec.Code != 500 {
		t.Errorf("reboot non-uuid = %d, want 500", rec.Code)
	}
	// Simulator sukses palsu.
	fx.env["DASHBOARD_DATA"] = "demo"
	rec = b18Do(fx.handler, "POST", reboot, admin, "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Perintah reboot berhasil dikirim ke perangkat") {
		t.Errorf("reboot simulator = %d %s", rec.Code, rec.Body)
	}
	fx.env["DASHBOARD_DATA"] = "live"

	// Wifi validasi details.
	wifi := "/api/cpe/dev-1/wifi"
	for _, tc := range []struct{ body, want string }{
		{`{"index":0,"ssid":"X"}`, "Too small"},
		{`{"index":1}`, "Isi SSID baru atau sandi baru"},
		{`{"index":1,"ssid":" X"}`, "SSID tidak boleh diawali/diakhiri spasi"},
		{`{"index":1,"password":"pendek"}`, "Sandi Wi-Fi 8-63"},
		{`{"index":1,"ssid":"X","ekstra":1}`, "Unrecognized key"},
	} {
		rec := b18Do(fx.handler, "POST", wifi, admin, tc.body, "application/json")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("wifi %s = %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	// Applied + verified + audit target tanpa SSID/sandi.
	fx.genie.raw = b18RawDevice()
	rec = b18Do(fx.handler, "POST", wifi, admin,
		`{"index":1,"ssid":"SSID-BARU","password":"canary-sandi-wifi"}`, "application/json")
	body = rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"status":"applied"`) ||
		!strings.Contains(body, `"ssid":true`) ||
		strings.Contains(body, "canary-sandi-wifi") ||
		strings.Contains(body, "SSID-BARU") {
		t.Fatalf("wifi applied = %d %s", rec.Code, body)
	}
	last := fx.recorder.entries[len(fx.recorder.entries)-1]
	if last.Target != "cpe:dev-1 wifi-1 (ssid+sandi)" {
		t.Errorf("audit wifi target = %q", last.Target)
	}
	// Queued 202.
	fx.genie.postStatuses = []int{202}
	rec = b18Do(fx.handler, "POST", wifi, admin, `{"index":1,"ssid":"SSID-ANTRE"}`, "application/json")
	if !strings.Contains(rec.Body.String(), `"status":"queued"`) {
		t.Errorf("wifi queued = %s", rec.Body)
	}
	// WLAN tidak ada 404 kode, device tidak ada 404 string.
	rec = b18Do(fx.handler, "POST", wifi, admin, `{"index":8,"ssid":"X"}`, "application/json")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "WLAN_NOT_FOUND") {
		t.Errorf("wifi WLAN = %d %s", rec.Code, rec.Body)
	}
	rec = b18Do(fx.handler, "POST", "/api/cpe/tidak-ada/wifi", admin, `{"index":1,"ssid":"X"}`, "application/json")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error":"Perangkat CPE tidak ditemukan"`) {
		t.Errorf("wifi 404 string = %d %s", rec.Code, rec.Body)
	}
	// Post 504 -> 504, post 500 -> 502, verify gagal -> 502.
	fx.genie.postStatuses = []int{504}
	if rec := b18Do(fx.handler, "POST", wifi, admin, `{"index":1,"ssid":"X"}`, "application/json"); rec.Code != 504 {
		t.Errorf("wifi 504 = %d %s", rec.Code, rec.Body)
	}
	fx.genie.postStatuses = []int{500}
	if rec := b18Do(fx.handler, "POST", wifi, admin, `{"index":1,"ssid":"X"}`, "application/json"); rec.Code != 502 {
		t.Errorf("wifi 500 NBI = %d %s", rec.Code, rec.Body)
	}
	fx.genie.applyValues = false
	fx.genie.raw = b18RawDevice()
	rec = b18Do(fx.handler, "POST", wifi, admin, `{"index":1,"ssid":"SSID-GAGAL"}`, "application/json")
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "nilainya tidak berubah") {
		t.Errorf("wifi verify = %d %s", rec.Code, rec.Body)
	}
	fx.genie.applyValues = true
	// Kandidat decode-ganda + simulator selalu 404.
	rec = b18Do(fx.handler, "POST", "/api/cpe/dev%252D1/wifi", admin,
		`{"index":1,"ssid":"SSID-DECODE"}`, "application/json")
	if rec.Code != 200 {
		t.Errorf("wifi kandidat decode = %d %s", rec.Code, rec.Body)
	}
	fx.env["DASHBOARD_DATA"] = "demo"
	if rec := b18Do(fx.handler, "POST", wifi, admin, `{"index":1,"ssid":"X"}`, "application/json"); rec.Code != 404 {
		t.Errorf("wifi simulator = %d, want 404", rec.Code)
	}
	fx.env["DASHBOARD_DATA"] = "live"
	if strings.Contains(fx.logs.String(), "canary-sandi") {
		t.Errorf("canary bocor log: %s", fx.logs)
	}
}

func TestBatch18CpeTestStubLog(t *testing.T) {
	fx := newB18Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	path := "/api/cpe/test"
	// Tanpa content-type: uji config env, body diabaikan.
	rec := b18Do(fx.handler, "POST", path, admin, "", "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"deviceCount":2`) ||
		!strings.Contains(body, `"endpointTested":"GET http://genieacs.test:7557/devices/"`) ||
		!strings.Contains(body, `"success":true`) {
		t.Fatalf("cpe test env = %d %s", rec.Code, body)
	}
	if fx.genie.lastCfg.username != "nbi-admin" {
		t.Errorf("kredensial env = %+v", fx.genie.lastCfg)
	}
	// Simulator eksplisit: host rusak diabaikan.
	rec = b18Do(fx.handler, "POST", path, admin,
		`{"mode":"simulator","host":"ftp://rusak"}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"latencyMs":15`) {
		t.Errorf("cpe test simulator = %d %s", rec.Code, rec.Body)
	}
	// Field tanpa host diabaikan -> config env.
	rec = b18Do(fx.handler, "POST", path, admin,
		`{"username":"x","password":"canary-sandi-pemanggil"}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "genieacs.test") {
		t.Errorf("cpe test field diabaikan = %d %s", rec.Code, rec.Body)
	}
	// Real tanpa host + skema buruk 422; strict 422 details; 415.
	for _, tc := range []struct {
		body, ct string
		code     int
		want     string
	}{
		{`{"mode":"real"}`, "application/json", 422, "INVALID_HOST"},
		{`{"host":"ftp://10.0.0.1"}`, "application/json", 422, "INVALID_HOST"},
		{`{"host":"10.0.0.1","ekstra":1}`, "application/json", 422, "Unrecognized key"},
		{`{}`, "text/plain", 415, "UNSUPPORTED_MEDIA_TYPE"},
	} {
		rec := b18Do(fx.handler, "POST", path, admin, tc.body, tc.ct)
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("cpe test %s = %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	// Host pemanggil: path dipertahankan, kredensial tertanam
	// dibuang, Basic hanya dua-duanya.
	rec = b18Do(fx.handler, "POST", path, admin,
		`{"host":"http://user:canary-sandi-pemanggil@10.0.0.5:7557/acs","username":"op","password":"canary-sandi-pemanggil"}`,
		"application/json")
	if rec.Code != 200 || fx.genie.lastCfg.url != "http://10.0.0.5:7557/acs" ||
		strings.Contains(rec.Body.String(), "canary-sandi-pemanggil") {
		t.Errorf("cpe test host pemanggil = %d %s cfg=%+v", rec.Code, rec.Body, fx.genie.lastCfg)
	}
	// 404/auth/timeout klasifikasi persis legacy.
	fx.genie.projectedErr = &cpe.StatusError{Status: 404}
	rec = b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if !strings.Contains(rec.Body.String(), "Endpoint /devices/ tidak ditemukan (HTTP 404)") ||
		!strings.Contains(rec.Body.String(), `"code":"HTTP_ERROR"`) {
		t.Errorf("cpe test 404 = %s", rec.Body)
	}
	fx.genie.projectedErr = &cpe.StatusError{Status: 401}
	rec = b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if !strings.Contains(rec.Body.String(), `"code":"AUTH_FAILED"`) {
		t.Errorf("cpe test 401 = %s", rec.Body)
	}
	fx.genie.projectedErr = errors.New("http execute GET http://genieacs.test:7557/devices: context deadline exceeded")
	rec = b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if !strings.Contains(rec.Body.String(), "GenieACS tidak menjawab dalam 5000 ms") ||
		!strings.Contains(rec.Body.String(), `"code":"HTTP_ERROR"`) {
		t.Errorf("cpe test timeout kode legacy = %s", rec.Body)
	}
	// Minor 2: galat dial host pemanggil/env disaring
	// generik legacy "fetch failed", alamat tidak bocor
	// error/message, kode tetap HTTP_ERROR.
	fx.genie.projectedErr = errors.New("http execute GET http://10.99.88.55:7557/devices: dial tcp 10.99.88.55:7557: connect: connection refused")
	rec = b18Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"error":"fetch failed"`) ||
		!strings.Contains(rec.Body.String(), `"message":"fetch failed"`) ||
		!strings.Contains(rec.Body.String(), `"code":"HTTP_ERROR"`) ||
		strings.Contains(rec.Body.String(), "10.99.88.55") ||
		strings.Contains(rec.Body.String(), "dial tcp") {
		t.Errorf("cpe test dial canary = %d %s", rec.Code, rec.Body)
	}
	fx.genie.projectedErr = nil
	// Pemetaan galat fetchArray: cap S1 + transport + fallback.
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("decode devices: balasan GenieACS lebih dari 16 MB"), "Balasan GenieACS bukan JSON yang valid"},
		{errors.New("decode devices: json: cannot unmarshal object into Go value"), "Balasan GenieACS bukan array"},
		{errors.New("http execute GET http://10.99.88.44:7557/devices: dial tcp 10.99.88.44:7557: connect: connection refused"), "fetch failed"},
		{errors.New("create request: parse http://10.99.88.44: invalid"), "fetch failed"},
	} {
		if got := genieFetchArrayError(tc.err, genieConfig{timeoutMs: 5000}); got != tc.want {
			t.Errorf("genieFetchArrayError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	// Stub 405 + literal menang wildcard.
	for _, p := range b18Paths {
		rec := b18Do(fx.handler, "GET", p.path, admin, "", "")
		if rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
			t.Errorf("GET %s = %d Allow=%q, want 405 POST", p.path, rec.Code, rec.Header().Get("Allow"))
		}
	}
	// Redaksi logPath Batch 18.
	for path, want := range map[string]string{
		"/api/routers/" + b18RouterID + "/ping": "/api/routers/{id}/ping",
		"/api/routers/" + b18RouterID + "/test": "/api/routers/{id}/test",
		"/api/routers/discover":                 "/api/routers/discover",
		"/api/routers/test":                     "/api/routers/test",
		"/api/cpe/" + b18CustomerID + "/reboot": "/api/cpe/{id}/reboot",
		"/api/cpe/dev-1/wifi":                   "/api/cpe/{id}/wifi",
		"/api/cpe/test":                         "/api/cpe/test",
		"/api/cpe/config":                       "/api/cpe/config",
		"/api/routers/resources":                "/api/routers/resources",
	} {
		if got := logPath(path); got != want {
			t.Errorf("logPath(%s) = %s, want %s", path, got, want)
		}
	}
}
