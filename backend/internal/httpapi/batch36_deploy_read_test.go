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

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Batch 36 handler deploy baca: guard 5 kelas
// (A gerbang env 404 -> loopback 403 -> system:
// manage admin/superadmin/developer lolos user
// 403, access-info api-key datar; B monitor ATAU
// manage; C sesi apa pun; D tanpa auth; E monitor
// saja fail-closed; OPTIONS CORS *), validator
// feature-markers strict/coerce/duplikat, shaping
// 18 endpoint, remote proxy/feature mock, stub
// 405, canary token nol bocor log. Fixture saja.

type fakeBatch36Store struct {
	env         map[string]string
	calls       []string
	sshStdout   string
	sshErr      error
	target      *store.Target36
	credential  *store.Decrypted36
	meta        *store.Obj
	runs        []store.Run36
	detail      *store.Obj
	detailFound bool
	err         error
	fetchStatus int
	fetchBody   []byte
	fetchErr    string
	fetchURL    string
	fetchToken  string
	markerQuery store.MarkerQuery36
	writeGuard  []any
	serverStat  *store.Obj
	markerData  []any
}

func (f *fakeBatch36Store) Env36(k string) string { return f.env[k] }
func (f *fakeBatch36Store) Now36() time.Time      { return guardTestNow }
func (f *fakeBatch36Store) Backups36() []*store.Obj {
	f.calls = append(f.calls, "backups")
	return []*store.Obj{store.NewObj().Set("id", "snap-x").
		Set("sizeBytes", int64(10)).
		Set("createdAt", "2026-12-21T00:00:00.000Z")}
}
func (f *fakeBatch36Store) RollbackHistory36(context.Context) []store.RollbackEvent36 {
	f.calls = append(f.calls, "rollback")
	return []store.RollbackEvent36{{
		Obj: store.NewObj().Set("id", "rb-x"), Status: "success",
		MigrationFile: "0001_x.sql", Reason: "alasan sintetis",
		AffectedTables: []string{"customers"}}}
}
func (f *fakeBatch36Store) ValidateEnv36() store.EnvValidation36 {
	return store.EnvValidation36{Valid: true, Mode: "demo",
		Obj: store.NewObj().Set("valid", true)}
}
func (f *fakeBatch36Store) Preflight36() (*store.Obj, store.EnvValidation36) {
	return store.NewObj().Set("allCriticalPassed", true),
		store.EnvValidation36{Valid: true}
}
func (f *fakeBatch36Store) HealthChecks36(context.Context) []*store.Obj {
	f.calls = append(f.calls, "checks")
	return []*store.Obj{store.NewObj().Set("id", "check-postgresql").
		Set("status", "healthy").Set("requiredForDeploy", true)}
}
func (f *fakeBatch36Store) Overview36(context.Context) *store.Obj {
	f.calls = append(f.calls, "overview")
	return store.NewObj().Set("healthScorePercent", 100).
		Set("overallStatus", "ready_to_deploy").
		Set("totalChecks", 1).Set("passedChecks", 1).
		Set("failingChecks", 0)
}
func (f *fakeBatch36Store) Runs36(context.Context) ([]store.Run36, error) {
	f.calls = append(f.calls, "runs")
	return f.runs, f.err
}
func (f *fakeBatch36Store) RunDetail36(_ context.Context, id string) (*store.Obj, bool, error) {
	f.calls = append(f.calls, "detail:"+id)
	return f.detail, f.detailFound, f.err
}
func (f *fakeBatch36Store) Releases36(context.Context) ([]any, error) {
	return []any{store.NewObj().Set("id", "rel-x")}, f.err
}
func (f *fakeBatch36Store) WriteGuardLogs36(context.Context) ([]any, error) {
	if f.writeGuard != nil {
		return f.writeGuard, f.err
	}
	return []any{}, f.err
}
func (f *fakeBatch36Store) Target36(context.Context) (*store.Target36, error) {
	f.calls = append(f.calls, "target")
	return f.target, f.err
}
func (f *fakeBatch36Store) Detect36(t *store.Target36) *store.Obj {
	return store.NewObj().Set("resolvedHost", t.Host).
		Set("resolvedMode", "lan")
}
func (f *fakeBatch36Store) CredentialMeta36(context.Context, string) (*store.Obj, error) {
	return f.meta, f.err
}
func (f *fakeBatch36Store) Decrypted36(context.Context, string) (*store.Decrypted36, error) {
	return f.credential, f.err
}
func (f *fakeBatch36Store) SSHExec36(_ context.Context, _ *store.Target36,
	_ *store.Decrypted36, host, command string) (string, error) {
	f.calls = append(f.calls, "ssh:"+host)
	if !strings.Contains(command, "MONITOR_TOKEN") {
		return "", errors.New("perintah salah")
	}
	return f.sshStdout, f.sshErr
}
func (f *fakeBatch36Store) Markers36(_ context.Context, q store.MarkerQuery36) (*store.Obj, error) {
	f.markerQuery = q
	data := f.markerData
	if data == nil {
		data = []any{}
	}
	return store.NewObj().Set("data", data).
		Set("meta", store.NewObj().Set("limit", q.Limit).
			Set("offset", q.Offset).Set("hasMore", false)).
		Set("stats", store.NewObj().Set("total", int64(0))), f.err
}
func (f *fakeBatch36Store) InstallScript36() []byte {
	return []byte("#!/usr/bin/env bash\necho sintetis\n")
}
func (f *fakeBatch36Store) FetchRemote36(_ context.Context, rawURL,
	token string, _ time.Duration) (int, []byte, string) {
	f.fetchURL, f.fetchToken = rawURL, token
	return f.fetchStatus, f.fetchBody, f.fetchErr
}
func (f *fakeBatch36Store) ServerStatus36(context.Context) *store.Obj {
	f.calls = append(f.calls, "server-status")
	if f.serverStat != nil {
		return f.serverStat
	}
	return store.NewObj().Set("ok", true)
}

type b36Fixture struct {
	handler http.Handler
	store   *fakeBatch36Store
	logBuf  *bytes.Buffer
}

func newB36Fixture(t *testing.T) *b36Fixture {
	t.Helper()
	gs := b33GuardStore()
	gs.keys[auth.HashAPIKey("noc_read36")] = &store.APIKeyRecord{
		ID: "key-read-36", Access: "read",
		Owner: store.GuardUser{ID: "admin-1", RawRole: rolePtr("admin")}}
	gs.keys[auth.HashAPIKey("noc_user36")] = &store.APIKeyRecord{
		ID: "key-user-36", Access: "read-write",
		Owner: store.GuardUser{ID: "user-1", RawRole: rolePtr("user")}}
	guard, _ := newTestGuard(t, gs)
	fake := &fakeBatch36Store{
		env: map[string]string{
			"DEPLOY_PAGE_ROLE": "local",
			"MONITOR_TOKEN":    "token-monitor-sintetis",
		},
		target: &store.Target36{
			Obj: store.NewObj().Set("id", "target-x").
				Set("host", "192.0.2.10"),
			ID: "target-x", Host: "192.0.2.10", Port: 22,
			SSHUser: "operator", Mode: "lan"},
		credential: &store.Decrypted36{Password: "sandi-sintetis"},
		meta: store.NewObj().Set("id", "cred-x").
			Set("authType", "password"),
		sshStdout:   "token-remote-sintetis\n",
		fetchStatus: 200,
		fetchBody:   []byte(`{"ok":true,"remote":1}`),
	}
	buf := &bytes.Buffer{}
	f := &b36Fixture{store: fake, logBuf: buf}
	f.handler = NewHandler(Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch36: fake,
		Now:     func() time.Time { return guardTestNow },
	})
	return f
}

func (f *b36Fixture) do(method, path, token string,
	headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = "localhost:3000"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestBatch36GuardMatrix(t *testing.T) {
	f := newB36Fixture(t)
	admin := sessionJWT("admin-1")
	user := sessionJWT("user-1")
	dev := sessionJWT("dev-1")
	super := sessionJWT("super-1")
	// Kelas A: admin/super/dev lolos, user 403,
	// anonim 401, api-key read owner admin lolos.
	for _, tc := range []struct {
		token string
		want  int
	}{
		{admin, 200}, {super, 200}, {dev, 200},
		{user, 403}, {"", 401}, {"noc_read36", 200},
		{"noc_user36", 403}, {"noc_salah36", 401},
	} {
		rec := f.do("GET", "/api/deploy/releases", tc.token, nil)
		if rec.Code != tc.want {
			t.Errorf("releases token %.8s = %d want %d body %s",
				tc.token, rec.Code, tc.want, rec.Body)
		}
	}
	// Gerbang env: bukan local = 404 siapa pun.
	f.store.env["DEPLOY_PAGE_ROLE"] = "server"
	for _, token := range []string{admin, dev, ""} {
		rec := f.do("GET", "/api/deploy/releases", token, nil)
		if rec.Code != 404 ||
			!strings.Contains(rec.Body.String(), `"Not Found"`) {
			t.Errorf("gerbang env = %d %s", rec.Code, rec.Body)
		}
	}
	f.store.env["DEPLOY_PAGE_ROLE"] = "local"
	// Loopback: host asing 403, x-forwarded-host
	// menang atas host, IPv6 loopback lolos,
	// 0.0.0.0 ditolak.
	rec := f.do("GET", "/api/deploy/releases", admin,
		map[string]string{"Host": "contoh.test:3000"})
	if rec.Code != 403 {
		t.Errorf("host asing = %d", rec.Code)
	}
	rec = f.do("GET", "/api/deploy/releases", admin,
		map[string]string{"Host": "contoh.test",
			"x-forwarded-host": "127.0.0.1:3000"})
	if rec.Code != 200 {
		t.Errorf("x-forwarded-host loopback = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/releases", admin,
		map[string]string{"Host": "[::1]:3000"})
	if rec.Code != 200 {
		t.Errorf("ipv6 loopback = %d", rec.Code)
	}
	rec = f.do("GET", "/api/deploy/releases", admin,
		map[string]string{"Host": "0.0.0.0:3000"})
	if rec.Code != 403 {
		t.Errorf("0.0.0.0 = %d", rec.Code)
	}
	// Header proxy x-go-* menang (ditimpa proxy).
	rec = f.do("GET", "/api/deploy/releases", admin,
		map[string]string{"Host": "backend:8080",
			"x-go-original-host": "localhost:3000"})
	if rec.Code != 200 {
		t.Errorf("x-go-original-host = %d %s", rec.Code, rec.Body)
	}
	// Access-info api-key ditolak datar sesudah
	// permission; sesi admin lolos + token keluar.
	rec = f.do("GET", "/api/deploy/access-info", "noc_read36", nil)
	if rec.Code != 403 ||
		!strings.Contains(rec.Body.String(),
			`"API Key tidak diizinkan."`) {
		t.Errorf("access-info api-key = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/access-info", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "token-remote-sintetis") ||
		!strings.Contains(rec.Body.String(),
			`"url":"http://192.0.2.10:3000"`) {
		t.Errorf("access-info admin = %d %s", rec.Code, rec.Body)
	}
	// SSH gagal ditelan token kosong tetap 200.
	f.store.sshErr = errors.New("ssh sintetis gagal")
	rec = f.do("GET", "/api/deploy/access-info", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"token":""`) {
		t.Errorf("access-info ssh gagal = %d %s", rec.Code, rec.Body)
	}
	f.store.sshErr = nil
	// Kelas C user lolos, anonim 401.
	for _, path := range []string{"/api/deploy/backups",
		"/api/deploy/preflight", "/api/deploy/rollback-history",
		"/api/deploy/status"} {
		if rec := f.do("GET", path, user, nil); rec.Code != 200 {
			t.Errorf("kelas C %s user = %d %s", path, rec.Code, rec.Body)
		}
		if rec := f.do("GET", path, "", nil); rec.Code != 401 {
			t.Errorf("kelas C %s anonim = %d", path, rec.Code)
		}
	}
	// Kelas D tanpa auth, kredensial sampah lolos.
	for _, path := range []string{"/api/deploy/env-validation",
		"/api/deploy/health", "/api/deploy/install.sh"} {
		if rec := f.do("GET", path, "noc_sampah", nil); rec.Code != 200 {
			t.Errorf("kelas D %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	// Kelas E monitor saja.
	rec = f.do("GET", "/api/deploy/server-status", "", nil)
	if rec.Code != 401 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("server-status anonim = %d %v", rec.Code, rec.Header())
	}
	rec = f.do("GET", "/api/deploy/server-status", admin, nil)
	if rec.Code != 401 {
		t.Errorf("server-status sesi saja = %d", rec.Code)
	}
	rec = f.do("GET", "/api/deploy/server-status", "",
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 200 {
		t.Errorf("server-status monitor = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/server-status",
		"token-monitor-sintetis", nil)
	if rec.Code != 200 {
		t.Errorf("server-status bearer monitor = %d", rec.Code)
	}
	// x-monitor-token salah menang atas Bearer benar.
	rec = f.do("GET", "/api/deploy/server-status",
		"token-monitor-sintetis",
		map[string]string{"x-monitor-token": "salah"})
	if rec.Code != 401 {
		t.Errorf("prioritas header monitor = %d", rec.Code)
	}
	// Env monitor kosong = 403 fail-closed.
	f.store.env["MONITOR_TOKEN"] = ""
	rec = f.do("GET", "/api/deploy/server-status", "",
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 403 {
		t.Errorf("monitor env kosong = %d %s", rec.Code, rec.Body)
	}
	f.store.env["MONITOR_TOKEN"] = "token-monitor-sintetis"
	// OPTIONS tanpa auth CORS persis.
	for _, tc := range []struct{ path, methods string }{
		{"/api/deploy/feature-markers", "GET, PATCH, DELETE, OPTIONS"},
		{"/api/deploy/server-status", "GET, OPTIONS"},
	} {
		rec := f.do("OPTIONS", tc.path, "", nil)
		if rec.Code != 204 || rec.Body.Len() != 0 ||
			rec.Header().Get("Access-Control-Allow-Origin") != "*" ||
			rec.Header().Get("Access-Control-Allow-Methods") != tc.methods ||
			rec.Header().Get("Access-Control-Allow-Headers") !=
				"Content-Type, Authorization, x-monitor-token" {
			t.Errorf("OPTIONS %s = %d %v %q", tc.path, rec.Code,
				rec.Header(), rec.Body.String())
		}
	}
	// Canary token tidak masuk log.
	if strings.Contains(f.logBuf.String(), "token-monitor-sintetis") ||
		strings.Contains(f.logBuf.String(), "token-remote-sintetis") {
		t.Errorf("canary bocor log: %s", f.logBuf)
	}
}

func TestBatch36FeatureMarkers(t *testing.T) {
	f := newB36Fixture(t)
	admin := sessionJWT("admin-1")
	user := sessionJWT("user-1")
	// Monitor lolos + CORS; sesi user 403; sesi
	// admin tanpa CORS.
	rec := f.do("GET", "/api/deploy/feature-markers?limit=0x10&offset=1e2",
		"", map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 200 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "*" ||
		f.store.markerQuery.Limit != 16 ||
		f.store.markerQuery.Offset != 100 {
		t.Errorf("markers monitor coerce = %d %s q=%+v",
			rec.Code, rec.Body, f.store.markerQuery)
	}
	rec = f.do("GET", "/api/deploy/feature-markers", user, nil)
	if rec.Code != 403 {
		t.Errorf("markers user = %d", rec.Code)
	}
	rec = f.do("GET", "/api/deploy/feature-markers", admin, nil)
	if rec.Code != 200 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("markers sesi CORS = %d %v", rec.Code, rec.Header())
	}
	// Strict: kunci asing sesi 422, monitor 500
	// bukan envelope.
	rec = f.do("GET", "/api/deploy/feature-markers?token=x", admin, nil)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "Unrecognized key") {
		t.Errorf("markers strict sesi = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/feature-markers?url=x", "",
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
		t.Errorf("markers strict monitor = %d %s", rec.Code, rec.Body)
	}
	// Enum + limit tepi + duplikat terakhir menang.
	rec = f.do("GET",
		"/api/deploy/feature-markers?category=salah&limit=201&limit=5",
		admin, nil)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "category") {
		t.Errorf("markers enum = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/feature-markers?limit=", admin, nil)
	if rec.Code != 422 {
		t.Errorf("markers limit kosong = %d %s", rec.Code, rec.Body)
	}
	// Remote sesi: url+token query, query lain
	// diteruskan, token header.
	rec = f.do("GET",
		"/api/deploy/feature-markers?url=http://192.0.2.20:3000/&token=tok-remote&limit=7",
		admin, nil)
	if rec.Code != 200 ||
		f.store.fetchURL !=
			"http://192.0.2.20:3000/api/deploy/feature-markers?limit=7" ||
		f.store.fetchToken != "tok-remote" {
		t.Errorf("markers remote = %d %s url=%s token=%s",
			rec.Code, rec.Body, f.store.fetchURL, f.store.fetchToken)
	}
	// Remote non-2xx status diteruskan; gagal 502.
	f.store.fetchStatus = 401
	f.store.fetchBody = []byte(`{"error":"token remote salah"}`)
	rec = f.do("GET",
		"/api/deploy/feature-markers?url=http://192.0.2.20&token=x",
		admin, nil)
	if rec.Code != 401 ||
		!strings.Contains(rec.Body.String(), "token remote salah") {
		t.Errorf("markers remote 401 = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchErr = "fetch failed"
	rec = f.do("GET",
		"/api/deploy/feature-markers?url=http://192.0.2.20&token=x",
		admin, nil)
	if rec.Code != 502 {
		t.Errorf("markers remote gagal = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchErr, f.store.fetchStatus = "", 200
	f.store.fetchBody = []byte(`{"ok":true}`)
}

func TestBatch36Shaping(t *testing.T) {
	f := newB36Fixture(t)
	admin := sessionJWT("admin-1")
	// History filter sesudah limit + detail 404.
	f.store.runs = []store.Run36{
		{Obj: store.NewObj().Set("id", "run-1"),
			Status: "gagal", Jenis: "deploy"},
		{Obj: store.NewObj().Set("id", "run-2"),
			Status: "berhasil", Jenis: "rollback"},
	}
	rec := f.do("GET", "/api/deploy/history?status=gagal", admin, nil)
	var body struct {
		Data struct {
			Total int `json:"total"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != 200 || body.Data.Total != 1 {
		t.Errorf("history filter = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/history?runId=tidak-ada", admin, nil)
	if rec.Code != 404 {
		t.Errorf("history detail 404 = %d %s", rec.Code, rec.Body)
	}
	// Proxy-status normalisasi IPv4 + token.
	rec = f.do("GET",
		"/api/deploy/proxy-status?url=192.0.2.30/jalur?x=1&token=tok",
		admin, nil)
	if rec.Code != 200 ||
		f.store.fetchURL !=
			"http://192.0.2.30:3000/jalur/api/deploy/server-status" ||
		f.store.fetchToken != "tok" {
		t.Errorf("proxy-status = %d %s url=%s", rec.Code, rec.Body,
			f.store.fetchURL)
	}
	rec = f.do("GET", "/api/deploy/proxy-status", admin, nil)
	if rec.Code != 400 {
		t.Errorf("proxy-status tanpa url = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchErr = "fetch failed"
	rec = f.do("GET", "/api/deploy/proxy-status?url=192.0.2.30",
		admin, nil)
	if rec.Code != 502 ||
		!strings.Contains(rec.Body.String(), "firewall") {
		t.Errorf("proxy-status gagal = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchErr = ""
	// Install.sh header persis.
	rec = f.do("GET", "/api/deploy/install.sh", "", nil)
	if rec.Code != 200 ||
		rec.Header().Get("Content-Type") !=
			"text/x-shellscript; charset=utf-8" ||
		rec.Header().Get("Content-Disposition") !=
			`inline; filename="install.sh"` ||
		!strings.Contains(rec.Body.String(), "sintetis") {
		t.Errorf("install.sh = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// Health header + status; env-validation 200.
	rec = f.do("GET", "/api/deploy/health", "", nil)
	if rec.Code != 200 ||
		rec.Header().Get("Cache-Control") !=
			"no-store, no-cache, must-revalidate" ||
		!strings.Contains(rec.Body.String(), `"status":"healthy"`) {
		t.Errorf("health = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// Write-guard galat DB pesan mentah 500.
	f.store.err = errors.New("relasi sintetis tidak ada")
	rec = f.do("GET", "/api/deploy/write-guard/logs", admin, nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), "relasi sintetis") {
		t.Errorf("write-guard 500 = %d %s", rec.Code, rec.Body)
	}
	// Releases galat = 500 generik wrapper.
	rec = f.do("GET", "/api/deploy/releases", admin, nil)
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "relasi sintetis") {
		t.Errorf("releases 500 generik = %d %s", rec.Code, rec.Body)
	}
	f.store.err = nil
	// Targets + ssh credentials meta.
	rec = f.do("GET", "/api/deploy/targets", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "192.0.2.10") {
		t.Errorf("targets = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/ssh/credentials", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"authType":"password"`) {
		t.Errorf("ssh credentials = %d %s", rec.Code, rec.Body)
	}
	f.store.target = nil
	rec = f.do("GET", "/api/deploy/ssh/credentials", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"data":null`) {
		t.Errorf("ssh credentials null = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/access-info", admin, nil)
	if rec.Code != 400 {
		t.Errorf("access-info tanpa target = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch36CanaryLog(t *testing.T) {
	f := newB36Fixture(t)
	admin := sessionJWT("admin-1")
	// Canary mengalir di respons (payloadPreview,
	// journal server-status, email feature-markers)
	// dan query token=, tetapi nol masuk log.
	f.store.writeGuard = []any{store.NewObj().
		Set("payloadPreview", "canary-payload-36")}
	f.store.serverStat = store.NewObj().Set("ok", true).
		Set("terminalLogs", []any{"canary-journal-36"})
	f.store.markerData = []any{store.NewObj().
		Set("userEmail", "canary-email-36@contoh.test")}
	rec := f.do("GET", "/api/deploy/write-guard/logs?token=canary-query-36",
		admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "canary-payload-36") {
		t.Errorf("write-guard canary = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/server-status?token=canary-query-36", "",
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "canary-journal-36") {
		t.Errorf("server-status canary = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/deploy/feature-markers", admin, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "canary-email-36") {
		t.Errorf("markers canary = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET",
		"/api/deploy/proxy-status?url=192.0.2.30&token=canary-query-36",
		admin, nil)
	if rec.Code != 200 {
		t.Errorf("proxy-status canary = %d %s", rec.Code, rec.Body)
	}
	for _, canary := range []string{"canary-payload-36",
		"canary-journal-36", "canary-email-36", "canary-query-36",
		"token-monitor-sintetis"} {
		if strings.Contains(f.logBuf.String(), canary) {
			t.Errorf("canary %s bocor log: %s", canary, f.logBuf)
		}
	}
}

func TestBatch36Stub405(t *testing.T) {
	f := newB36Fixture(t)
	for _, tc := range []struct{ method, path, allow string }{
		{"POST", "/api/deploy/access-info", "GET, HEAD"},
		{"DELETE", "/api/deploy/history", "GET, HEAD, POST"},
		{"PUT", "/api/deploy/backups", "GET, HEAD, POST"},
		{"POST", "/api/deploy/feature-markers",
			"GET, HEAD, PATCH, DELETE, OPTIONS"},
		{"DELETE", "/api/deploy/server-status", "GET, HEAD, OPTIONS"},
		{"PATCH", "/api/deploy/ssh/credentials",
			"GET, HEAD, POST, DELETE"},
		{"POST", "/api/deploy/install.sh", "GET, HEAD"},
	} {
		rec := f.do(tc.method, tc.path, sessionJWT("admin-1"), nil)
		if rec.Code != 405 ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("stub %s %s = %d Allow=%q", tc.method, tc.path,
				rec.Code, rec.Header().Get("Allow"))
		}
	}
	// HEAD mengikuti GET.
	rec := f.do("HEAD", "/api/deploy/health", "", nil)
	if rec.Code != 200 {
		t.Errorf("HEAD health = %d", rec.Code)
	}
}
