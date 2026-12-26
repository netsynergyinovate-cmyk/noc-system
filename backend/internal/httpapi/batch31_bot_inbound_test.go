package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/botengine"
	"noc-isp/backend/internal/store"
)

// Batch 31 handler bot inbound: guard cpe:manage
// sebelum body (anon 401, user 403 mendahului 422,
// api-key read READ_ONLY, read-write admin lolos
// aktor pemilik, invalid 401, stub 405), validator
// strict persis botInboundSchema (415/400/422/cap
// 413), shaping reply/mute/llm minus session +
// Cache-Control, 500 generik + 404 ApiError legacy,
// canary PII nol bocor log/body error, efek
// simulator penolakan nol panggilan NBI, wifi
// applied/queued/planErr WLAN5 best-effort + audit,
// reboot jeda/task/sukses/gagal/404, ont mapping +
// fresh refresh mock NBI, usage live queue/demo/
// error. Mock/fixture sintetis saja.

type fakeBatch31Store struct {
	calls    int
	lastUser string
	lastIn   store.InboundInput31
	result   store.InboundResult31
	err      error
	customer *store.Customer31
	recent   bool
	audits   []string
	finished []string
	created  int
}

func (f *fakeBatch31Store) HandleInbound31(
	_ context.Context, in store.InboundInput31,
	userID string, _ store.InboundEffects31) (
	store.InboundResult31, error) {
	f.calls++
	f.lastIn, f.lastUser = in, userID
	return f.result, f.err
}
func (f *fakeBatch31Store) Customer31ByID(
	context.Context, string) (*store.Customer31, error) {
	return f.customer, nil
}
func (f *fakeBatch31Store) AuditWifi31(_ context.Context,
	_, _ string, ssidPresent bool, status string) error {
	f.audits = append(f.audits, status)
	if ssidPresent {
		f.audits = append(f.audits, "ssid")
	}
	return nil
}
func (f *fakeBatch31Store) RebootRecent31(
	context.Context, string, time.Time) (bool, error) {
	return f.recent, nil
}
func (f *fakeBatch31Store) CreateRebootTask31(
	context.Context, string, *store.Customer31) (
	*store.RebootTask31, error) {
	f.created++
	return &store.RebootTask31{ID: "task31",
		Payload: json.RawMessage(`{}`)}, nil
}
func (f *fakeBatch31Store) FinishRebootTask31(
	_ context.Context, _, status string,
	_ json.RawMessage, _ time.Time) error {
	f.finished = append(f.finished, status)
	return nil
}

type b31Fixture struct {
	handler http.Handler
	store   *fakeBatch31Store
	logBuf  *bytes.Buffer
}

func newB31Fixture(t *testing.T,
	guardStore *fakeGuardStore) *b31Fixture {
	t.Helper()
	guard, _ := newTestGuard(t, guardStore)
	fake := &fakeBatch31Store{result: store.InboundResult31{
		Action: "reply",
		Text:   strPtr30("halo sintetis")}}
	buf := &bytes.Buffer{}
	opts := Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch31: fake,
	}
	return &b31Fixture{NewHandler(opts), fake, buf}
}

func (f *b31Fixture) do(method, auth, body,
	contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/bot/inbound",
		strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Origin", guardTestOrigin)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

const b31Body = `{"phone":"6281200000031","text":"halo","messageId":"msg31"}`

func TestBatch31GuardValidatorShaping(t *testing.T) {
	f := newB31Fixture(t, batch8GuardStore())
	if rec := f.do("POST", "", b31Body,
		"application/json"); rec.Code != 401 {
		t.Errorf("anon = %d, want 401", rec.Code)
	}
	// 403 mendahului body rusak/415.
	if rec := f.do("POST", sessionJWT("user-1"),
		"{rusak", "text/plain"); rec.Code != 403 {
		t.Errorf("user = %d, want 403", rec.Code)
	}
	if rec := f.do("POST", "noc_invalidsintetis",
		b31Body, "application/json"); rec.Code != 401 ||
		!strings.Contains(rec.Body.String(),
			"INVALID_API_KEY") {
		t.Errorf("key invalid = %d %s", rec.Code, rec.Body)
	}
	admin := sessionJWT("admin-1")
	rec := f.do("POST", admin, b31Body, "application/json")
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(),
			`"action":"reply"`) ||
		strings.Contains(rec.Body.String(), "session") ||
		rec.Header().Get("Cache-Control") !=
			"private, no-store" {
		t.Errorf("admin = %d %s cache=%q", rec.Code,
			rec.Body, rec.Header().Get("Cache-Control"))
	}
	if f.store.lastUser != "admin-1" ||
		f.store.lastIn.MessageID == nil ||
		*f.store.lastIn.MessageID != "msg31" {
		t.Errorf("input/aktor = %+v %q",
			f.store.lastIn, f.store.lastUser)
	}
	// Api-key read ditolak mutasi, read-write admin
	// lolos sebagai pemilik.
	guardStore, token := apiKeyStore("read",
		rolePtr("admin"), nil)
	f2 := newB31Fixture(t, guardStore)
	if rec := f2.do("POST", token, b31Body,
		"application/json"); rec.Code != 403 ||
		!strings.Contains(rec.Body.String(),
			"READ_ONLY_API_KEY") {
		t.Errorf("key read = %d %s", rec.Code, rec.Body)
	}
	guardStore, token = apiKeyStore("read-write",
		rolePtr("admin"), nil)
	f3 := newB31Fixture(t, guardStore)
	if rec := f3.do("POST", token, b31Body,
		"application/json"); rec.Code != 200 ||
		f3.store.lastUser != "pemilik-1" {
		t.Errorf("key rw = %d aktor=%q", rec.Code,
			f3.store.lastUser)
	}
	guardStore, token = apiKeyStore("read-write",
		rolePtr("user"), nil)
	f4 := newB31Fixture(t, guardStore)
	if rec := f4.do("POST", token, b31Body,
		"application/json"); rec.Code != 403 {
		t.Errorf("key rw user = %d, want 403", rec.Code)
	}
	// Stub 405 method lain.
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if rec := f.do(m, admin, "",
			""); rec.Code != 405 {
			t.Errorf("%s = %d, want 405", m, rec.Code)
		}
	}
	// Validator strict persis.
	bad := []struct {
		body, needle string
		status       int
	}{
		{`{"phone":"123","text":"x"}`,
			"Nomor tidak valid", 422},
		{`{"phone":"6281200000031"}`,
			"expected string, received undefined", 422},
		{`{"phone":"6281200000031","text":"` +
			strings.Repeat("a", 4001) + `"}`,
			"Too big: expected string to have <=4000", 422},
		{`{"phone":"6281200000031","text":"x","name":"` +
			strings.Repeat("a", 101) + `"}`,
			"<=100 characters", 422},
		{`{"phone":"6281200000031","text":"x","fromOwner":"ya"}`,
			"expected boolean, received string", 422},
		{`{"phone":"6281200000031","text":"x","messageId":""}`,
			"Too small: expected string to have >=1", 422},
		{`{"phone":"6281200000031","text":"x","messageId":"` +
			strings.Repeat("a", 256) + `"}`,
			"<=255 characters", 422},
		{`{"phone":"6281200000031","text":"x","asing":1}`,
			`Unrecognized key: \"asing\"`, 422},
		{`[]`, "expected object, received array", 422},
		{`{rusak`, "INVALID_JSON", 400},
	}
	for _, tc := range bad {
		before := f.store.calls
		rec := f.do("POST", admin, tc.body,
			"application/json")
		if rec.Code != tc.status ||
			!strings.Contains(rec.Body.String(), tc.needle) ||
			f.store.calls != before {
			t.Errorf("body %.40s = %d %s, want %d %s",
				tc.body, rec.Code, rec.Body,
				tc.status, tc.needle)
		}
	}
	if rec := f.do("POST", admin, b31Body,
		"text/plain"); rec.Code != 415 {
		t.Errorf("415 = %d", rec.Code)
	}
	big := `{"phone":"6281200000031","text":"` +
		strings.Repeat("a", 70000) + `"}`
	if rec := f.do("POST", admin, big,
		"application/json"); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	// Shaping mute/llm + notify/adminNotice.
	f.store.result = store.InboundResult31{Action: "mute"}
	if rec := f.do("POST", admin, b31Body,
		"application/json"); rec.Body.String() !=
		`{"action":"mute"}` {
		t.Errorf("mute = %s", rec.Body)
	}
	fb := "fallback sintetis"
	notice := "notice sintetis"
	f.store.result = store.InboundResult31{
		Action: "llm", Text: strPtr30("prompt"),
		Fallback: &fb, AdminNotice: &notice,
		Notify: []botengine.Notify{
			{Phone: "6281200000032", Text: "izin"}}}
	rec = f.do("POST", admin, b31Body, "application/json")
	for _, needle := range []string{`"action":"llm"`,
		`"fallback":"fallback sintetis"`,
		`"adminNotice":"notice sintetis"`,
		`"notify":[{"phone":"6281200000032"`} {
		if !strings.Contains(rec.Body.String(), needle) {
			t.Errorf("llm %s tanpa %s", rec.Body, needle)
		}
	}
	// 500 generik + canary nol bocor; 404 ApiError.
	f.store.err = errors.New("canary31-rahasia")
	rec = f.do("POST", admin,
		`{"phone":"6281200000031","text":"canary31-teks"}`,
		"application/json")
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "canary31") ||
		strings.Contains(f.logBuf.String(), "canary31") ||
		strings.Contains(f.logBuf.String(), "6281200000031") {
		t.Errorf("500 canary bocor: %d %s log=%s",
			rec.Code, rec.Body, f.logBuf)
	}
	f.store.err = store.ErrCustomerNotFound31
	if rec := f.do("POST", admin, b31Body,
		"application/json"); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(),
			"CUSTOMER_NOT_FOUND") {
		t.Errorf("404 = %d %s", rec.Code, rec.Body)
	}
}

// --- efek mock NBI ---

type fakeGenie31 struct {
	raw        map[string]any
	postStatus int
	posts      []string
	lists      int
	// goneAfterRaw >0: raw sesudah N panggilan
	// ListDevices absen (device hilang di WLAN5).
	goneAfterRaw int
	rawCalls     int
}

func (g *fakeGenie31) ListDevices(
	context.Context, string) ([]map[string]any, error) {
	g.lists++
	g.rawCalls++
	if g.raw == nil ||
		(g.goneAfterRaw > 0 && g.rawCalls > g.goneAfterRaw) {
		return nil, nil
	}
	return []map[string]any{g.raw}, nil
}
func (g *fakeGenie31) ListDevicesProjected(
	context.Context, string, string) (
	[]map[string]any, error) {
	g.lists++
	return []map[string]any{{"_id": "dev31"}}, nil
}
func (g *fakeGenie31) PostTask(_ context.Context,
	_ string, task map[string]any, _ bool,
	_ int) (int, string, error) {
	name, _ := task["name"].(string)
	g.posts = append(g.posts, name)
	if name == "setParameterValues" {
		if pvs, ok := task["parameterValues"].([]any); ok {
			for _, pv := range pvs {
				parts, _ := pv.([]any)
				if len(parts) == 3 {
					setRawParam31(g.raw,
						parts[0].(string), parts[1])
				}
			}
		}
	}
	status := g.postStatus
	if status == 0 {
		status = 200
	}
	if status >= 300 {
		return status, "", errors.New("nbi gagal sintetis")
	}
	return status, "task31", nil
}

func setRawParam31(raw map[string]any, path string,
	value any) {
	node := raw
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, _ := node[p].(map[string]any)
		if next == nil {
			return
		}
		node = next
	}
	if leaf, ok := node[parts[len(parts)-1]].(map[string]any); ok {
		leaf["_value"] = value
	}
}

func rawDevice31(withWlan5 bool) map[string]any {
	val := func(v any) map[string]any {
		return map[string]any{"_value": v}
	}
	wlans := map[string]any{
		"1": map[string]any{
			"SSID": val("Lama31"), "Enable": val(true),
			"TotalAssociations": val(float64(1)),
			"KeyPassphrase":     val("sandi-lama31"),
		},
	}
	if withWlan5 {
		wlans["5"] = map[string]any{
			"SSID": val("Lama31-5G"), "Enable": val(true),
			"TotalAssociations": val(float64(0)),
			"KeyPassphrase":     val("sandi-lama31"),
		}
	}
	return map[string]any{
		"_id":         "dev31",
		"_lastInform": "2026-12-20T03:00:00.000Z",
		"InternetGatewayDevice": map[string]any{
			"DeviceInfo": map[string]any{
				"Manufacturer":    val("ZTE"),
				"SerialNumber":    val("SN31"),
				"SoftwareVersion": val("V31"),
				"UpTime":          val(float64(3600)),
				"ProcessStatus": map[string]any{
					"CPUUsage": val(float64(12))},
			},
			"X_ALU_OntOpticalParam": map[string]any{
				"RXPower": val(-21.5), "TXPower": val(2.1),
				"TransceiverTemperature": val(float64(40)),
			},
			"WANDevice": map[string]any{"1": map[string]any{
				"WANConnectionDevice": map[string]any{
					"1": map[string]any{
						"WANPPPConnection": map[string]any{
							"1": map[string]any{
								"Username":          val("cust31"),
								"ConnectionStatus":  val("Connected"),
								"ExternalIPAddress": val("100.64.0.2"),
							}}}}}},
			"LANDevice": map[string]any{"1": map[string]any{
				"WLANConfiguration": wlans,
				"Hosts": map[string]any{"Host": map[string]any{
					"1": map[string]any{
						"HostName":      val("HP31"),
						"IPAddress":     val("192.168.1.2"),
						"MACAddress":    val("aa:bb:cc:dd:ee:ff"),
						"Active":        val(true),
						"InterfaceType": val("802.11"),
					}}},
				"LANEthernetInterfaceConfig": map[string]any{
					"1": map[string]any{
						"Status": val("Up"),
						"Enable": val(true)},
					"2": map[string]any{
						"Status": val("Down"),
						"Enable": val(true)},
				},
			}},
		},
	}
}

func effects31(env map[string]string, fake *fakeBatch31Store,
	genie *fakeGenie31) *batch31Effects {
	api := &batch31API{
		store: fake,
		env:   func(k string) string { return env[k] },
		now: func() time.Time {
			return time.Date(2026, 12, 20, 3, 0, 0, 0,
				time.UTC)
		},
		genieClient: func(genieConfig, int) genieNbi {
			return genie
		},
	}
	return &batch31Effects{api: api}
}

var liveEnv31 = map[string]string{
	"DASHBOARD_DATA":   "live",
	"GENIEACS_NBI_URL": "http://nbi.example.test:7557",
}

func TestBatch31EffectsSimulatorWifiRebootOnt(t *testing.T) {
	ctx := context.Background()
	fake := &fakeBatch31Store{customer: &store.Customer31{
		ID: "cust-id31", Name: "Sintetis", Pppoe: "cust31",
		RouterID: "router-id31"}}
	genie := &fakeGenie31{raw: rawDevice31(true)}
	// Simulator: teks penolakan, nol panggilan NBI.
	sim := effects31(nil, fake, genie)
	if text, err := sim.ChangeWifi31(ctx, "cust-id31",
		nil, "sandi-baru31", "admin-1"); err != nil ||
		!strings.Contains(text, "belum tersambung") {
		t.Errorf("sim wifi = %q %v", text, err)
	}
	if text, err := sim.Reboot31(ctx, "cust-id31",
		"admin-1"); err != nil ||
		!strings.Contains(text, "restart otomatis belum") {
		t.Errorf("sim reboot = %q %v", text, err)
	}
	if _, text, err := sim.Ont31(ctx, "cust-id31",
		false); err != nil ||
		!strings.Contains(text, "belum tersambung") {
		t.Errorf("sim ont = %q %v", text, err)
	}
	if genie.lists != 0 || len(genie.posts) != 0 {
		t.Errorf("simulator menyentuh NBI: %+v", genie)
	}
	// Wifi applied WLAN1+5 + audit.
	eff := effects31(liveEnv31, fake, genie)
	ssid := "Baru31"
	text, err := eff.ChangeWifi31(ctx, "cust-id31",
		&ssid, "sandi-baru31", "admin-1")
	if err != nil || !strings.Contains(text,
		"Nama WiFi: *Baru31*") ||
		len(fake.audits) != 2 || fake.audits[0] != "applied" {
		t.Errorf("wifi applied = %q %v audit=%v",
			text, err, fake.audits)
	}
	// Wifi queued 202: nol WLAN5/readback.
	genie2 := &fakeGenie31{raw: rawDevice31(true),
		postStatus: 202}
	text, err = effects31(liveEnv31, fake, genie2).
		ChangeWifi31(ctx, "cust-id31", nil,
			"sandi-baru31", "admin-1")
	if err != nil || !strings.Contains(text,
		"tidak merespons") || len(genie2.posts) != 1 {
		t.Errorf("wifi queued = %q %v posts=%v",
			text, err, genie2.posts)
	}
	// WLAN5 absen: planErr ditelan, tetap applied.
	genie3 := &fakeGenie31{raw: rawDevice31(false)}
	text, err = effects31(liveEnv31, fake, genie3).
		ChangeWifi31(ctx, "cust-id31", nil,
			"sandi-baru31", "admin-1")
	if err != nil || !strings.Contains(text, "Selesai!") {
		t.Errorf("wifi tanpa wlan5 = %q %v", text, err)
	}
	// Plan WLAN1 gagal (tanpa passphrase) = teks
	// belum mendukung.
	rawNoPass := rawDevice31(false)
	delete(rawNoPass["InternetGatewayDevice"].(map[string]any)["LANDevice"].(map[string]any)["1"].(map[string]any)["WLANConfiguration"].(map[string]any)["1"].(map[string]any), "KeyPassphrase")
	genie4 := &fakeGenie31{raw: rawNoPass}
	text, err = effects31(liveEnv31, fake, genie4).
		ChangeWifi31(ctx, "cust-id31", nil,
			"sandi-baru31", "admin-1")
	if err != nil || !strings.Contains(text,
		"belum mendukung") {
		t.Errorf("wifi planErr = %q %v", text, err)
	}
	// Reboot jeda, sukses, gagal, pelanggan absen.
	fake.recent = true
	text, err = eff.Reboot31(ctx, "cust-id31", "admin-1")
	if err != nil || !strings.Contains(text,
		"baru saja di-restart") || fake.created != 0 {
		t.Errorf("reboot jeda = %q %v", text, err)
	}
	fake.recent = false
	text, err = eff.Reboot31(ctx, "cust-id31", "admin-1")
	if err != nil || !strings.Contains(text,
		"restart terkirim") ||
		len(fake.finished) != 1 ||
		fake.finished[0] != "success" {
		t.Errorf("reboot sukses = %q %v fin=%v",
			text, err, fake.finished)
	}
	genieFail := &fakeGenie31{raw: rawDevice31(true),
		postStatus: 504}
	text, err = effects31(liveEnv31, fake, genieFail).
		Reboot31(ctx, "cust-id31", "admin-1")
	if err != nil || !strings.Contains(text,
		"tidak bisa dihubungi") ||
		fake.finished[len(fake.finished)-1] != "failed" {
		t.Errorf("reboot gagal = %q %v", text, err)
	}
	fakeNoCust := &fakeBatch31Store{}
	if _, err := effects31(liveEnv31, fakeNoCust, genie).
		Reboot31(ctx, "cust-id31", "admin-1"); !errors.Is(
		err, store.ErrCustomerNotFound31) {
		t.Errorf("reboot tanpa pelanggan err = %v", err)
	}
	// Ont mapping persis ontInfo.
	ont, text, err := eff.Ont31(ctx, "cust-id31", false)
	if err != nil || text != "" || ont == nil ||
		ont.Model != "ZTE" || ont.WanStatus != "Terhubung" ||
		ont.WanIP != "100.64.0.2" ||
		ont.RxDbm == nil || *ont.RxDbm != -21.5 ||
		len(ont.Wlans) != 2 || ont.Lan.Up != 1 ||
		ont.Lan.Total != 2 || len(ont.Hosts) != 1 ||
		!ont.Hosts[0].Wifi || ont.Fresh {
		t.Errorf("ont = %+v %q %v", ont, text, err)
	}
	// Ont fresh: refresh lewat NBI HTTP mock.
	nbi := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type",
				"application/json")
			if r.Method == http.MethodPost {
				_, _ = w.Write([]byte(`{"_id":"t31"}`))
				return
			}
			raw, _ := json.Marshal(
				[]map[string]any{rawDevice31(true)})
			_, _ = w.Write(raw)
		}))
	defer nbi.Close()
	envFresh := map[string]string{
		"DASHBOARD_DATA":   "live",
		"GENIEACS_NBI_URL": nbi.URL,
	}
	ont, _, err = effects31(envFresh, fake, genie).
		Ont31(ctx, "cust-id31", true)
	if err != nil || ont == nil || !ont.Fresh {
		t.Errorf("ont fresh = %+v %v", ont, err)
	}
}

type fakeRouters31 struct {
	raw []byte
	err error
}

func (f *fakeRouters31) Read(context.Context, string,
	string, url.Values) ([]byte, error) {
	return f.raw, f.err
}
func (f *fakeRouters31) Measure(context.Context, string,
	string, map[string]any) ([]byte, error) {
	return nil, nil
}
func (f *fakeRouters31) ServiceAddress(context.Context,
	string, string) (string, error) {
	return "", nil
}

func TestBatch31UsageLive(t *testing.T) {
	ctx := context.Background()
	customer := &store.Customer31{ID: "cust-id31",
		Pppoe: "cust31", RouterID: "11111111-2222-3333-4444-555555555555"}
	eff := effects31(liveEnv31, &fakeBatch31Store{},
		&fakeGenie31{})
	eff.api.routers = &fakeRouters31{raw: []byte(
		`[{"name":"<pppoe-cust31>","target":"10.0.0.2",` +
			`"rate":"1M/20M","max-limit":"5M/50M",` +
			`"bytes":"100/200"}]`)}
	live, err := eff.UsageLive31(ctx, customer)
	if err != nil || live == nil ||
		live.DownloadBps != 20e6 || live.UploadBps != 1e6 ||
		live.MaxDownloadBps != 50e6 {
		t.Errorf("live = %+v %v", live, err)
	}
	eff.api.demo = true
	if live, err := eff.UsageLive31(ctx,
		customer); live != nil || err != nil {
		t.Errorf("demo live = %+v %v", live, err)
	}
	eff.api.demo = false
	eff.api.routers = &fakeRouters31{
		err: errors.New("router sintetis gagal")}
	if _, err := eff.UsageLive31(ctx,
		customer); err == nil {
		t.Errorf("live error harus dilempar ke pemanggil")
	}
	eff.api.routers = &fakeRouters31{raw: []byte(`[]`)}
	if live, err := eff.UsageLive31(ctx,
		customer); live != nil || err != nil {
		t.Errorf("queue absen = %+v %v", live, err)
	}
}

// Gerbang korpus Batch31: m1 WLAN5 raw absen sesudah
// WLAN1 applied = lanjut audit + teks sukses (legacy
// return null, bukan throw); lone surrogate raw
// diteruskan sebagai flag ke store.
func TestBatch31GerbangKorpusPatch(t *testing.T) {
	ctx := context.Background()
	fake := &fakeBatch31Store{customer: &store.Customer31{
		ID: "cust-id31", Name: "Sintetis", Pppoe: "cust31",
		RouterID: "router-id31"}}
	// Raw plan + raw verify lolos, raw WLAN5 absen.
	genie := &fakeGenie31{raw: rawDevice31(true),
		goneAfterRaw: 2}
	text, err := effects31(liveEnv31, fake, genie).
		ChangeWifi31(ctx, "cust-id31", nil,
			"sandi-baru31", "admin-1")
	if err != nil || !strings.Contains(text, "Selesai!") ||
		len(fake.audits) != 1 || fake.audits[0] != "applied" {
		t.Errorf("wlan5 gone m1 = %q %v audit=%v",
			text, err, fake.audits)
	}
	f := newB31Fixture(t, batch8GuardStore())
	rec := f.do("POST", sessionJWT("admin-1"),
		`{"phone":"6281200000031","text":"halo \ud83d",`+
			`"name":"A\ud83d"}`,
		"application/json")
	if rec.Code != 200 || !f.store.lastIn.TextLoneSurrogate ||
		!f.store.lastIn.NameLoneSurrogate {
		t.Errorf("lone flags = %d %+v", rec.Code,
			f.store.lastIn)
	}
	rec = f.do("POST", sessionJWT("admin-1"), b31Body,
		"application/json")
	if rec.Code != 200 || f.store.lastIn.TextLoneSurrogate ||
		f.store.lastIn.NameLoneSurrogate {
		t.Errorf("tanpa lone = %d %+v", rec.Code,
			f.store.lastIn)
	}
}
