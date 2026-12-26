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
	"time"

	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

// Batch 32 handler onboarding: guard sesi-saja 8 +
// router:manage 2 probe sebelum body, badge/gate tiga
// definisi terhubung + error ditelan vs 500, gate POST
// simulasi longgar (default forceLocked, exempt mentah
// vs pathname, body rusak/null/tipe salah), integrations
// overview env+count parsial+override memori tanpa
// validasi, mikrotik status port 443 hardcode, probe
// simulator deterministik .0/.255/sanitize 500, real
// WRONG_PORT/tipe salah/preflight mock + redaksi canary,
// steps seed/progres/fallback mock, tips registry/404,
// cap 413, stub 405. Mock/fixture sintetis saja.

type fakeBatch32Store struct {
	connected    bool
	connectedErr error
	routers      []store.Router32
	routersErr   error
	counts       map[string]bool
	countsErr    error
	steps        []string
	stepsErr     error
	tip          *store.Tip
	tipErr       error
	tips         []store.Tip
	tipsErr      error
	calls        []string
}

func (f *fakeBatch32Store) Connected32(context.Context) (bool, error) {
	f.calls = append(f.calls, "connected")
	return f.connected, f.connectedErr
}
func (f *fakeBatch32Store) Routers32(context.Context) ([]store.Router32, error) {
	f.calls = append(f.calls, "routers")
	return f.routers, f.routersErr
}
func (f *fakeBatch32Store) IntegrationCounts32(_ context.Context,
	needOLT, needWA, needBilling bool) (map[string]bool, error) {
	f.calls = append(f.calls, "counts")
	out := map[string]bool{}
	for id, v := range f.counts {
		if (id == "opt-olt-hsgq" && needOLT) ||
			(id == "opt-whatsapp-gateway" && needWA) ||
			(id == "opt-billing-sync" && needBilling) {
			out[id] = v
		}
	}
	return out, f.countsErr
}
func (f *fakeBatch32Store) Steps32(_ context.Context, userID string) ([]string, error) {
	f.calls = append(f.calls, "steps:"+userID)
	return f.steps, f.stepsErr
}
func (f *fakeBatch32Store) GetTip(_ context.Context, pagePath string) (*store.Tip, error) {
	f.calls = append(f.calls, "tip")
	if f.tip != nil && f.tip.PagePath == pagePath {
		return f.tip, f.tipErr
	}
	return nil, f.tipErr
}
func (f *fakeBatch32Store) ListTips(context.Context) ([]store.Tip, error) {
	f.calls = append(f.calls, "tips")
	return f.tips, f.tipsErr
}
func (f *fakeBatch32Store) SaveTip(context.Context, store.Tip) error { return nil }

type b32Fixture struct {
	handler http.Handler
	store   *fakeBatch32Store
	logBuf  *bytes.Buffer
	probeIn []routerproxy.PreflightInput
}

func newB32Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string) *b32Fixture {
	t.Helper()
	guard, _ := newTestGuard(t, guardStore)
	fake := &fakeBatch32Store{}
	buf := &bytes.Buffer{}
	f := &b32Fixture{store: fake, logBuf: buf}
	opts := Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch32: fake,
		Now: func() time.Time {
			return time.Date(2026, 12, 21, 1, 2, 3, 456000000, time.UTC)
		},
		NetworkReadEnv: func(key string) string { return env[key] },
		Batch32Preflight: func(_ context.Context,
			in routerproxy.PreflightInput) routerproxy.PreflightResult {
			f.probeIn = append(f.probeIn, in)
			return routerproxy.PreflightResult{
				OK: true, Code: "OK", Message: "Koneksi ke router berhasil.",
				LatencyMs: 42, Version: "7.16 (stable)",
				BoardName: "CCR sintetis", CPULoad: 9,
				FreeMemory: 1572864, TotalMemory: 3145728,
				Uptime: "1d2h",
			}
		},
	}
	f.handler = NewHandler(opts)
	return f
}

func (f *b32Fixture) do(method, path, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	req.Header.Set("Origin", guardTestOrigin)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func data32(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Data    map[string]any `json:"data"`
		Message string         `json:"message"`
		Total   *int           `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return body.Data
}

var b32Paths = []struct{ method, path string }{
	{"GET", "/api/onboarding/badge"},
	{"GET", "/api/onboarding/gate"},
	{"GET", "/api/onboarding/integrations"},
	{"GET", "/api/onboarding/mikrotik"},
	{"GET", "/api/onboarding/steps"},
	{"GET", "/api/onboarding/tips"},
	{"POST", "/api/onboarding/gate"},
	{"POST", "/api/onboarding/integrations"},
	{"POST", "/api/onboarding/mikrotik"},
	{"POST", "/api/onboarding/mikrotik/test"},
}

func TestBatch32GuardMatrix(t *testing.T) {
	f := newB32Fixture(t, batch8GuardStore(), nil)
	for _, tc := range b32Paths {
		if rec := f.do(tc.method, tc.path, "", `{}`); rec.Code != 401 {
			t.Errorf("%s %s anon = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	// Sesi peran apa pun lolos 8 sesi-saja; probe 403 user.
	user := sessionJWT("user-1")
	for _, tc := range b32Paths[:8] {
		body := ""
		if tc.method == "POST" {
			body = `{"id":"opt-x","status":"terkonfigurasi"}`
		}
		if rec := f.do(tc.method, tc.path, user, body); rec.Code != 200 {
			t.Errorf("%s %s user = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	for _, tc := range b32Paths[8:] {
		if rec := f.do(tc.method, tc.path, user, `{rusak`); rec.Code != 403 {
			t.Errorf("%s user probe = %d, want 403 sebelum body", tc.path, rec.Code)
		}
	}
	// Api-key read: GET lolos, POST 403 READ_ONLY keempatnya.
	keyStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	fk := newB32Fixture(t, keyStore, nil)
	for _, tc := range b32Paths {
		rec := fk.do(tc.method, tc.path, token, `{}`)
		want := 200
		if tc.method == "POST" {
			want = 403
		}
		if rec.Code != want {
			t.Errorf("api-key read %s %s = %d, want %d %s",
				tc.method, tc.path, rec.Code, want, rec.Body)
		}
		if tc.method == "POST" &&
			!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") {
			t.Errorf("api-key read %s tanpa READ_ONLY: %s", tc.path, rec.Body)
		}
	}
	// Stub method lain 405 + Allow.
	for path, allow := range map[string]string{
		"/api/onboarding/badge":         "GET, HEAD",
		"/api/onboarding/gate":          "GET, HEAD, POST",
		"/api/onboarding/mikrotik/test": "POST",
		"/api/onboarding/tips":          "GET, HEAD",
	} {
		rec := f.do("DELETE", path, sessionJWT("admin-1"), "")
		if rec.Code != 405 || rec.Header().Get("Allow") != allow {
			t.Errorf("DELETE %s = %d Allow=%q", path, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestBatch32BadgeGateDefinitions(t *testing.T) {
	seen := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	// Live + belum terhubung: badge incomplete, gate ditahan.
	f := newB32Fixture(t, batch8GuardStore(),
		map[string]string{"DASHBOARD_DATA": "live"})
	admin := sessionJWT("admin-1")
	d := data32(t, f.do("GET", "/api/onboarding/badge", admin, ""))
	if d["incomplete"] != true || d["isGateLocked"] != true ||
		d["status"] != "belum-selesai" || d["checkedAt"] != "2026-12-21T01:02:03.456Z" {
		t.Errorf("badge live kosong = %v", d)
	}
	d = data32(t, f.do("GET", "/api/onboarding/gate", admin, ""))
	gate := d["gateState"].(map[string]any)
	if gate["status"] != "ditahan" || len(d["exemptPrefixes"].([]any)) != 12 {
		t.Errorf("gate live kosong = %v", d)
	}
	// Router terverifikasi di DB membuka badge walau
	// hasConnectedDevice (router/OLT aktif) false: definisi
	// badge lebih lebar dari gate.
	f.store.routers = []store.Router32{{
		Name: "R sintetis", Host: "10.0.0.1", Username: "op",
		Status: "nonaktif", LastSeenAt: &seen,
	}}
	d = data32(t, f.do("GET", "/api/onboarding/badge", admin, ""))
	if d["incomplete"] != false || d["hasConnectedRouter"] != true {
		t.Errorf("badge router terverifikasi = %v", d)
	}
	d = data32(t, f.do("GET", "/api/onboarding/gate", admin, ""))
	if d["hasConnectedRouter"] != false {
		t.Errorf("gate tidak ikut definisi badge: %v", d)
	}
	// Error DB: badge ditelan, gate 500.
	f.store.connectedErr = errors.New("db sintetis mati")
	f.store.routers, f.store.routersErr = nil, errors.New("db sintetis mati")
	if rec := f.do("GET", "/api/onboarding/badge", admin, ""); rec.Code != 200 {
		t.Errorf("badge DB mati = %d, want 200 ditelan", rec.Code)
	}
	rec := f.do("GET", "/api/onboarding/gate", admin, "")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
		t.Errorf("gate DB mati = %d %s, want 500", rec.Code, rec.Body)
	}
	// Non-live: gate lulus walau belum terhubung.
	f2 := newB32Fixture(t, batch8GuardStore(), nil)
	d = data32(t, f2.do("GET", "/api/onboarding/gate", admin, ""))
	if d["gateState"].(map[string]any)["status"] != "lulus" {
		t.Errorf("gate non-live = %v", d)
	}
}

func TestBatch32GatePostLoose(t *testing.T) {
	f := newB32Fixture(t, batch8GuardStore(), nil)
	admin := sessionJWT("admin-1")
	cases := []struct {
		body        string
		code        int
		blocked     bool
		statusCode  float64
		exempt      bool
		checkExempt bool
	}{
		{``, 200, true, 423, false, true},
		{`{rusak`, 200, true, 423, false, true},
		{`{}`, 200, true, 423, false, true},
		{`{"path":"/setup"}`, 200, false, 200, true, true},
		{`{"path":"/api/onboarding?x=1"}`, 200, false, 200, false, true},
		{`{"path":"/api/routersX"}`, 200, true, 423, false, true},
		{`{"path":"/halaman"}`, 200, true, 307, false, true},
		{`{"path":"/api/alerts","forceLocked":false}`, 200, false, 200, false, true},
		{`{"path":"/api/../api/alerts"}`, 200, true, 423, false, true},
		{`{"path":"@evil.example/x"}`, 500, false, 0, false, false},
		{`{"path":null,"forceLocked":null}`, 200, true, 423, false, true},
		{`[]`, 200, true, 423, false, true},
		{`null`, 500, false, 0, false, false},
		{`{"path":123}`, 500, false, 0, false, false},
		{`{"path":"abc"}`, 500, false, 0, false, false},
	}
	for _, tc := range cases {
		rec := f.do("POST", "/api/onboarding/gate", admin, tc.body)
		if rec.Code != tc.code {
			t.Errorf("gate POST %s = %d %s, want %d", tc.body, rec.Code, rec.Body, tc.code)
			continue
		}
		if tc.code != 200 {
			continue
		}
		d := data32(t, rec)
		if d["isBlocked"] != tc.blocked || d["statusCode"] != tc.statusCode ||
			(tc.checkExempt && d["isExempt"] != tc.exempt) {
			t.Errorf("gate POST %s = %v", tc.body, d)
		}
	}
	// forceLocked:false di mode live tetap blokir
	// (hasConnected tidak diteruskan persis legacy).
	fl := newB32Fixture(t, batch8GuardStore(),
		map[string]string{"DATA_MODE": "nyata"})
	d := data32(t, fl.do("POST", "/api/onboarding/gate", admin,
		`{"path":"/api/alerts","forceLocked":false}`))
	if d["isBlocked"] != true || d["statusCode"] != float64(423) {
		t.Errorf("gate live forceLocked false = %v", d)
	}
}

func TestBatch32Integrations(t *testing.T) {
	env := map[string]string{
		"GENIEACS_NBI_URL": "http://genieacs-sintetis:7557",
		"DEVICE_MODE":      "simulator",
	}
	f := newB32Fixture(t, batch8GuardStore(), env)
	admin := sessionJWT("admin-1")
	f.store.counts = map[string]bool{"opt-olt-hsgq": true}
	d := data32(t, f.do("GET", "/api/onboarding/integrations", admin, ""))
	if d["total"] != float64(5) || d["configuredCount"] != float64(2) ||
		d["completionPercentage"] != float64(40) {
		t.Errorf("overview = %v", d)
	}
	items := d["items"].([]any)
	olt := items[0].(map[string]any)
	if olt["status"] != "terkonfigurasi" || olt["mode"] != "simulator" {
		t.Errorf("item olt count DB = %v", olt)
	}
	// Error count di tengah: parsial dipertahankan.
	f.store.countsErr = errors.New("db sintetis")
	d = data32(t, f.do("GET", "/api/onboarding/integrations", admin, ""))
	if d["configuredCount"] != float64(2) {
		t.Errorf("overview parsial = %v", d)
	}
	f.store.countsErr = nil
	// POST longgar: id/status bebas, override memori.
	rec := f.do("POST", "/api/onboarding/integrations", admin,
		`{"id":"opt-billing-sync","status":"dalam-pengujian"}`)
	d = data32(t, rec)
	if !strings.Contains(rec.Body.String(),
		"Status integrasi opt-billing-sync berhasil diperbarui menjadi dalam-pengujian.") {
		t.Errorf("message override = %s", rec.Body)
	}
	billing := d["items"].([]any)[4].(map[string]any)
	if billing["status"] != "dalam-pengujian" || billing["mode"] != "simulator" {
		t.Errorf("item override = %v", billing)
	}
	// Id tak dikenal + status bukan string diterima.
	if rec := f.do("POST", "/api/onboarding/integrations", admin,
		`{"id":"asing","status":123}`); rec.Code != 200 {
		t.Errorf("override asing = %d %s", rec.Code, rec.Body)
	}
	// 400/422/500 datar persis legacy.
	for body, want := range map[string]int{
		`{rusak`: 400, `{"id":"x"}`: 422, `{"id":"","status":"y"}`: 422,
		`[]`: 422, `null`: 500,
	} {
		if rec := f.do("POST", "/api/onboarding/integrations", admin, body); rec.Code != want {
			t.Errorf("integrations POST %s = %d, want %d", body, rec.Code, want)
		}
	}
	// Cap 413 tercatat.
	big := `{"id":"` + strings.Repeat("a", 17*1024) + `","status":"x"}`
	if rec := f.do("POST", "/api/onboarding/integrations", admin, big); rec.Code != 413 {
		t.Errorf("integrations cap = %d, want 413", rec.Code)
	}
}

// M1: compose app tidak memuat WHATSAPP_API_KEY (tes
// Node) dan overview Go paritas legacy app hari ini
// tanpa env itu: kehadiran WHATSAPP_API_KEY backend /
// WHATSAPP_API_URL / NETFLOW_COLLECTOR_HOST / *_MODE
// per envKey tidak dihitung terkonfigurasi/simulator,
// karena app legacy tidak menerimanya dari compose.
// Tanpa env itu pun hasil sama. Count DB/override
// tetap jalur terkonfigurasi whatsapp (diuji di atas).
func TestBatch32IntegrationsEnvAbsenM1(t *testing.T) {
	admin := sessionJWT("admin-1")
	cases := map[string]map[string]string{
		"tanpa env integrasi": {},
		"key saja":            {"WHATSAPP_API_KEY": "sintetis"},
		"url saja":            {"WHATSAPP_API_URL": "https://wa-sintetis.invalid"},
		"key+url": {
			"WHATSAPP_API_KEY": "sintetis",
			"WHATSAPP_API_URL": "https://wa-sintetis.invalid",
		},
		"key+url+netflow+mode": {
			"WHATSAPP_API_KEY":            "sintetis",
			"WHATSAPP_API_URL":            "https://wa-sintetis.invalid",
			"NETFLOW_COLLECTOR_HOST":      "collector-sintetis",
			"OLT_HSGQ_HOST_MODE":          "simulator",
			"GENIEACS_NBI_URL_MODE":       "simulator",
			"NETFLOW_COLLECTOR_HOST_MODE": "simulator",
			"WHATSAPP_API_KEY_MODE":       "simulator",
			"BILLING_URL_MODE":            "simulator",
		},
	}
	for name, env := range cases {
		f := newB32Fixture(t, batch8GuardStore(), env)
		d := data32(t, f.do("GET", "/api/onboarding/integrations", admin, ""))
		items := d["items"].([]any)
		netflow := items[2].(map[string]any)
		wa := items[3].(map[string]any)
		if wa["status"] != "belum-dikonfigurasi" || wa["mode"] != "real" {
			t.Errorf("%s: item whatsapp = %v", name, wa)
		}
		if netflow["status"] != "belum-dikonfigurasi" ||
			netflow["mode"] != "real" {
			t.Errorf("%s: item netflow = %v", name, netflow)
		}
		for i, raw := range items {
			if raw.(map[string]any)["mode"] != "real" {
				t.Errorf("%s: item %d mode = %v, want real (*_MODE absen)",
					name, i, raw)
			}
		}
		if d["configuredCount"] != float64(0) {
			t.Errorf("%s: configuredCount = %v, want 0", name, d)
		}
	}
	// DEVICE_MODE warisan dua sisi tetap menentukan mode.
	f := newB32Fixture(t, batch8GuardStore(),
		map[string]string{"DEVICE_MODE": "simulator",
			"WHATSAPP_API_KEY": "sintetis",
			"WHATSAPP_API_URL": "https://wa-sintetis.invalid"})
	d := data32(t, f.do("GET", "/api/onboarding/integrations", admin, ""))
	wa := d["items"].([]any)[3].(map[string]any)
	if wa["status"] != "belum-dikonfigurasi" || wa["mode"] != "simulator" {
		t.Errorf("DEVICE_MODE simulator: item whatsapp = %v", wa)
	}
}

func TestBatch32MikrotikStatusStepsTips(t *testing.T) {
	seen := time.Date(2026, 12, 20, 3, 4, 5, 0, time.UTC)
	f := newB32Fixture(t, batch8GuardStore(), map[string]string{
		"MIKROTIK_REST_HOST": " host-sintetis ",
		"MIKROTIK_REST_USER": "op-sintetis",
	})
	admin := sessionJWT("admin-1")
	f.store.routers = []store.Router32{
		{Name: "Utama", Host: "10.0.0.1", Username: "op", Status: "aktif", LastSeenAt: &seen},
		{Name: "Cadangan", Host: "10.0.0.2", Username: "op", Status: "nonaktif"},
	}
	d := data32(t, f.do("GET", "/api/onboarding/mikrotik", admin, ""))
	primary := d["primaryRouter"].(map[string]any)
	if d["configured"] != true || d["envConfigured"] != true ||
		d["routerCount"] != float64(2) || d["activeRouterCount"] != float64(1) ||
		primary["port"] != float64(443) ||
		primary["lastSeenAt"] != "2026-12-20T03:04:05.000Z" {
		t.Errorf("status mikrotik = %v", d)
	}
	// Env saja tidak membuka gate; error DB ditelan.
	f.store.routers, f.store.routersErr = nil, errors.New("db sintetis")
	d = data32(t, f.do("GET", "/api/onboarding/mikrotik", admin, ""))
	if d["configured"] != false || d["primaryRouter"] != nil ||
		d["envConfigured"] != true {
		t.Errorf("status env saja = %v", d)
	}
	// Steps progres user + prasyarat.
	f.store.steps = []string{"step-router-mikrotik"}
	d = data32(t, f.do("GET", "/api/onboarding/steps", admin, ""))
	if d["gateCleared"] != true ||
		len(d["steps"].([]any)) != 8 ||
		d["overview"].(map[string]any)["completedSteps"] != float64(1) {
		t.Errorf("steps progres = %v", d["overview"])
	}
	// Steps DB mati fallback mock 2 selesai.
	f.store.stepsErr = errors.New("db sintetis")
	d = data32(t, f.do("GET", "/api/onboarding/steps", admin, ""))
	if d["gateCleared"] != true ||
		len(d["completedStepIds"].([]any)) != 2 {
		t.Errorf("steps fallback = %v", d["completedStepIds"])
	}
	// Tips registry dikenal + 404 datar echo page.
	rec := f.do("GET", "/api/onboarding/tips", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":16`) {
		t.Errorf("tips semua = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/onboarding/tips?page=/tidak-ada-sintetis", admin, "")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(),
		`Tips untuk halaman \"/tidak-ada-sintetis\" tidak ditemukan`) {
		t.Errorf("tips 404 = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch32Probe(t *testing.T) {
	f := newB32Fixture(t, batch8GuardStore(), nil)
	admin := sessionJWT("admin-1")
	// Validasi gagal: 200, errors urut name/host/port/username.
	rec := f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"name":"","host":"host jelek!","port":0,"username":""}`)
	d := data32(t, rec)
	if rec.Code != 200 || d["ok"] != false ||
		d["message"] != "Validasi konfigurasi gagal." ||
		len(d["errors"].([]any)) != 4 {
		t.Errorf("validasi probe = %d %v", rec.Code, d)
	}
	// Body rusak 400, null/tipe salah 500.
	for body, want := range map[string]int{
		`{rusak`: 400, `null`: 500,
		`{"name":1,"host":"10.0.0.1","username":"op"}`: 500,
	} {
		if rec := f.do("POST", "/api/onboarding/mikrotik/test", admin, body); rec.Code != want {
			t.Errorf("probe %s = %d, want %d", body, rec.Code, want)
		}
	}
	// Simulator sukses/.0/.255/sanitize 500, nol jaringan.
	d = data32(t, f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"host":"10.0.0.1","username":"op","mode":"simulator"}`))
	details := d["details"].(map[string]any)
	if d["ok"] != true || d["latencyMs"] != float64(12) ||
		details["freeMemoryMb"] != float64(768) ||
		details["totalMemoryMb"] != float64(1024) {
		t.Errorf("simulator sukses = %v", d)
	}
	for host, code := range map[string]string{
		"10.0.0.0": "TIMEOUT", "10.0.0.255": "AUTH_FAILED",
	} {
		d = data32(t, f.do("POST", "/api/onboarding/mikrotik", admin,
			`{"host":"`+host+`","username":"op","mode":"simulator"}`))
		if d["ok"] != false || d["code"] != code || d["latencyMs"] != float64(0) {
			t.Errorf("simulator %s = %v", host, d)
		}
	}
	if rec := f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"host":"10.0.0.1/path","username":"op","mode":"simulator"}`); rec.Code != 500 {
		t.Errorf("simulator sanitize = %d, want 500", rec.Code)
	}
	// Real WRONG_PORT + tipe salah + splitHost override.
	d = data32(t, f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"host":"10.0.0.1","port":8728,"username":"op"}`))
	if d["code"] != "WRONG_PORT" || len(f.probeIn) != 0 {
		t.Errorf("wrong port = %v probe=%d", d, len(f.probeIn))
	}
	d = data32(t, f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"host":"10.0.0.1","port":"443","username":"op"}`))
	if d["code"] != "CONNECTION_FAILED" ||
		d["message"] != "host dan username wajib" {
		t.Errorf("port string real = %v", d)
	}
	d = data32(t, f.do("POST", "/api/onboarding/mikrotik/test", admin,
		`{"host":"https://router-sintetis.example:8443/","port":80,"useTls":false,"username":" op ","password":"sandi-canary-32"}`))
	if d["ok"] != true || len(f.probeIn) != 1 {
		t.Fatalf("probe real = %v probe=%d", d, len(f.probeIn))
	}
	in := f.probeIn[0]
	if in.Host != "router-sintetis.example" || in.Port != 8443 ||
		!in.UseSsl || in.Username != "op" || in.Protocol != "rest" {
		t.Errorf("input preflight = %+v", in)
	}
	if strings.Contains(f.logBuf.String(), "sandi-canary-32") ||
		strings.Contains(f.logBuf.String(), "router-sintetis") {
		t.Errorf("canary bocor log: %s", f.logBuf)
	}
}

// Gerbang korpus Batch 32: echo Infinity persis
// String(1e999) JS (m1 Dewi) di kunci override + pesan
// integrations, status overview tetap null
// (JSON.stringify), id array Infinity ikut.
func TestBatch32GerbangKorpusPatch(t *testing.T) {
	f := newB32Fixture(t, batch8GuardStore(), nil)
	admin := sessionJWT("admin-1")
	rec := f.do("POST", "/api/onboarding/integrations", admin,
		`{"id":"korpus-inf","status":1e999}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		"Status integrasi korpus-inf berhasil diperbarui menjadi Infinity.") {
		t.Errorf("status infinity = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/onboarding/integrations", admin,
		`{"id":1e999,"status":-1e999}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		"Status integrasi Infinity berhasil diperbarui menjadi -Infinity.") {
		t.Errorf("id infinity = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/onboarding/integrations", admin,
		`{"id":[1e999,null],"status":"x"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		"Status integrasi Infinity, berhasil diperbarui menjadi x.") {
		t.Errorf("id array infinity = %d %s", rec.Code, rec.Body)
	}
}

// Gerbang korpus lanjutan: 500 Inggris persis wrapper
// legacy, path gate kredensial/skema = 500, pesan
// sukses simulator tidak diredaksi ulang (m2).
func TestBatch32GerbangKorpusPatch2(t *testing.T) {
	f := newB32Fixture(t, batch8GuardStore(), nil)
	admin := sessionJWT("admin-1")
	for _, body := range []string{
		`null`, `{"path":42}`,
		`{"path":"@jahat.local/app"}`,
		`{"path":"http://jahat.local/app"}`,
		`{"path":":3000/app"}`,
	} {
		rec := f.do("POST", "/api/onboarding/gate", admin, body)
		if rec.Code != 500 || !strings.Contains(rec.Body.String(),
			`"message":"Something went wrong. Try again."`) {
			t.Errorf("gate %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	d := data32(t, f.do("POST", "/api/onboarding/mikrotik", admin,
		`{"host":"10.0.0.1","port":443,"username":"op","password":"router","mode":"simulator"}`))
	if d["message"] != "Koneksi ke router (simulator) berhasil." {
		t.Errorf("simulator password substring = %v", d["message"])
	}
}
