package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Batch 37 handler deploy mutasi: guard 3 kelas
// (A gerbang env+loopback+manage, api-key tolak 7
// lolos 4; B sesi apa pun; C monitor/manage +
// asimetri error), validator/shaping 15 endpoint,
// execute 202/409, rollback, canary log, stub 405.
// Fixture saja, nol jaringan keluar.

type fakeBatch37Store struct {
	mu         sync.Mutex
	env        map[string]string
	calls      []string
	target     *store.Target36
	credential *store.Decrypted36
	err        error
	activeRun  string
	execCode   int
	execStdout string
	execErr    error
	rollbackOK bool
	fetchCode  int
	fetchBody  []byte
	fetchErr   string
	credErr    error
	savedIn    store.SaveTarget37
	credIn     store.SaveCredential37
}

func (f *fakeBatch37Store) record(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}
func (f *fakeBatch37Store) snapshotCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}
func (f *fakeBatch37Store) Env36(k string) string { return f.env[k] }
func (f *fakeBatch37Store) Now36() time.Time      { return guardTestNow }
func (f *fakeBatch37Store) Target36(context.Context) (*store.Target36, error) {
	f.record("target")
	return f.target, f.err
}
func (f *fakeBatch37Store) Detect36(t *store.Target36) *store.Obj {
	return store.NewObj().Set("resolvedHost", t.Host).
		Set("resolvedMode", "lan").Set("lanReachable", true).
		Set("tailscaleReachable", false).Set("reason", "LAN").
		Set("isManualOverride", false)
}
func (f *fakeBatch37Store) Decrypted36(context.Context, string) (*store.Decrypted36, error) {
	return f.credential, f.err
}
func (f *fakeBatch37Store) ActorEmail37(context.Context, string) string {
	return "admin@sintetis.test"
}
func (f *fakeBatch37Store) CreateBackup37(_ context.Context, typ any,
	_ bool, label any, _ bool) *store.Obj {
	f.record("backup")
	return store.NewObj().Set("id", "snap-x").Set("label", label).
		Set("type", typ).Set("sizeBytes", int64(43200000)).
		Set("status", "available").Set("checksum", "sha256-abc").
		Set("createdAt", "2026-12-21T00:00:00.000Z").
		Set("filename", "noc_backup_x.sql.gz").Set("canRestore", true)
}
func (f *fakeBatch37Store) RecordRollback37(_ context.Context,
	event *store.Obj) *store.Obj {
	f.record("rollback-history")
	out := store.NewObj().Set("id", "rb-x")
	for _, k := range event.Keys() {
		v, _ := event.Get(k)
		out.Set(k, v)
	}
	return out
}
func (f *fakeBatch37Store) UpdateMarker37(_ context.Context, id string,
	status, notes *string) (*store.Obj, error) {
	f.record("marker-update")
	if f.err != nil {
		return nil, f.err
	}
	if strings.HasPrefix(id, "00000000") {
		return nil, nil
	}
	obj := store.NewObj().Set("id", id)
	if status != nil {
		obj.Set("status", *status)
	}
	if notes != nil {
		obj.Set("developerNotes", *notes)
	}
	return obj, nil
}
func (f *fakeBatch37Store) DeleteMarker37(_ context.Context,
	id string) (bool, error) {
	f.record("marker-delete")
	if f.err != nil {
		return false, f.err
	}
	return !strings.HasPrefix(id, "00000000"), nil
}
func (f *fakeBatch37Store) FetchRemoteWrite37(_ context.Context, method,
	rawURL, token string, _ []byte) (int, []byte, string) {
	f.record("fetch:" + method)
	return f.fetchCode, f.fetchBody, f.fetchErr
}
func (f *fakeBatch37Store) SaveTarget37(_ context.Context,
	in store.SaveTarget37) (*store.Target36, error) {
	f.record("save-target")
	f.savedIn = in
	return &store.Target36{Obj: store.NewObj().Set("id", "target-x").
		Set("host", in.Host).Set("port", in.Port),
		ID: "target-x", Host: in.Host, Port: int(in.Port),
		SSHUser: in.SSHUser, Mode: in.Mode}, f.err
}
func (f *fakeBatch37Store) UpdateDeviceAccess37(_ context.Context, _,
	level string) (*store.Obj, error) {
	f.record("device-access:" + level)
	return store.NewObj().Set("id", "target-x").
		Set("deviceAccessLevel", level), f.err
}
func (f *fakeBatch37Store) CancelRun37(_ context.Context,
	runID string) error {
	f.record("cancel:" + runID)
	return f.err
}
func (f *fakeBatch37Store) DeleteWriteGuardLogs37(context.Context) error {
	f.record("wg-delete")
	return f.err
}
func (f *fakeBatch37Store) SaveCredential37(_ context.Context, _ string,
	in store.SaveCredential37) (*store.Obj, error) {
	f.record("cred-save")
	f.credIn = in
	if f.credErr != nil {
		return nil, f.credErr
	}
	return store.NewObj().Set("id", "cred-x").
		Set("fingerprint", "PASSWORD").Set("authType", in.AuthType), nil
}
func (f *fakeBatch37Store) DeleteCredential37(context.Context,
	string) (bool, error) {
	f.record("cred-delete")
	return true, f.err
}
func (f *fakeBatch37Store) TestSSH37(_ context.Context, t *store.Target36,
	_ *store.Decrypted36, host string) *store.Obj {
	f.record("ssh-test:" + host)
	return store.NewObj().Set("success", true).
		Set("message", "Koneksi SSH berhasil.").Set("latencyMs", int64(5))
}
func (f *fakeBatch37Store) ExecSSH37(_ context.Context, _ *store.Target36,
	_ *store.Decrypted36, host, command string, _ time.Duration,
	_ func(string)) (int, string, string, error) {
	f.record("ssh-exec")
	return f.execCode, f.execStdout, "", f.execErr
}
func (f *fakeBatch37Store) DryRun37(context.Context, *store.Target36,
	*store.Decrypted36, string) (*store.Obj, error) {
	f.record("dry-run")
	return store.NewObj().Set("ready", true).Set("version", "1.0.0.0").
		Set("checks", []any{}).Set("pendingMigrations", []any{}), f.err
}
func (f *fakeBatch37Store) Rollback37(_ context.Context, _ *store.Target36,
	_ *store.Decrypted36, version, email, _ string) (bool, string, error) {
	f.record("rollback:" + version + ":" + email)
	if f.err != nil {
		return false, "", f.err
	}
	if f.rollbackOK {
		return true, "Rollback manual berhasil.", nil
	}
	return false, "Direktori rilis tidak ditemukan.", nil
}
func (f *fakeBatch37Store) Reconcile37(context.Context) int {
	f.record("reconcile")
	return 0
}
func (f *fakeBatch37Store) ActiveRun37(context.Context) (string, error) {
	return f.activeRun, f.err
}
func (f *fakeBatch37Store) InsertRun37(context.Context, string, string,
	string) (string, error) {
	f.record("insert-run")
	return "run-x", f.err
}
func (f *fakeBatch37Store) MarkRunFailed37(context.Context, string) {
	f.record("mark-failed")
}
func (f *fakeBatch37Store) AppVersion37() string { return "1.0.0.0" }
func (f *fakeBatch37Store) ExecuteRun37(context.Context, *store.Target36,
	*store.Decrypted36, string, string, string) (bool, string, string, bool, string, error) {
	f.record("execute-run")
	return true, "run-x", "1.0.0.0+build.x", false, "berhasil", f.err
}

type b37Fixture struct {
	handler http.Handler
	store   *fakeBatch37Store
	logBuf  *bytes.Buffer
}

func newB37Fixture(t *testing.T) *b37Fixture {
	t.Helper()
	gs := b33GuardStore()
	gs.keys[auth.HashAPIKey("noc_admin37")] = &store.APIKeyRecord{
		ID: "key-admin-37", Access: "read-write",
		Owner: store.GuardUser{ID: "admin-1", RawRole: rolePtr("admin")}}
	gs.keys[auth.HashAPIKey("noc_read37")] = &store.APIKeyRecord{
		ID: "key-read-37", Access: "read",
		Owner: store.GuardUser{ID: "admin-1", RawRole: rolePtr("admin")}}
	gs.keys[auth.HashAPIKey("noc_user37")] = &store.APIKeyRecord{
		ID: "key-user-37", Access: "read-write",
		Owner: store.GuardUser{ID: "user-1", RawRole: rolePtr("user")}}
	guard, _ := newTestGuard(t, gs)
	fake := &fakeBatch37Store{
		env: map[string]string{
			"DEPLOY_PAGE_ROLE": "local",
			"MONITOR_TOKEN":    "token-monitor-sintetis",
		},
		target: &store.Target36{
			Obj: store.NewObj().Set("id", "target-x"),
			ID:  "target-x", Host: "192.0.2.10", Port: 22,
			SSHUser: "operator", Mode: "lan"},
		credential: &store.Decrypted36{Password: "sandi-sintetis"},
		rollbackOK: true,
		fetchCode:  200,
		fetchBody:  []byte(`{"data":{"id":"m1"}}`),
		execStdout: "keluaran-sintetis\n",
	}
	buf := &bytes.Buffer{}
	f := &b37Fixture{store: fake, logBuf: buf}
	f.handler = NewHandler(Options{
		Logger:  slog.New(slog.NewTextHandler(buf, nil)),
		Guard:   guard,
		Batch37: fake,
		Now:     func() time.Time { return guardTestNow },
	})
	return f
}

func (f *b37Fixture) do(method, path, token, body string,
	headers map[string]string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	req.Host = "localhost:3000"
	req.Header.Set("Origin", guardTestOrigin)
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

const markerID37 = "11111111-1111-4111-8111-111111111111"

func TestBatch37GuardMatrix(t *testing.T) {
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	user := sessionJWT("user-1")
	// Kelas A: user 403, anonim 401, admin lolos.
	rec := f.do("POST", "/api/deploy/device-access", user,
		`{"level":"penuh"}`, nil)
	if rec.Code != 403 {
		t.Errorf("kelas A user = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/device-access", "",
		`{"level":"penuh"}`, nil)
	if rec.Code != 401 {
		t.Errorf("kelas A anonim = %d", rec.Code)
	}
	// Gerbang env 404 siapa pun, loopback 403.
	f.store.env["DEPLOY_PAGE_ROLE"] = "server"
	rec = f.do("POST", "/api/deploy/execute", admin, "", nil)
	if rec.Code != 404 {
		t.Errorf("gerbang env = %d %s", rec.Code, rec.Body)
	}
	f.store.env["DEPLOY_PAGE_ROLE"] = "local"
	rec = f.do("POST", "/api/deploy/execute", admin, "",
		map[string]string{"Host": "contoh.test"})
	if rec.Code != 403 {
		t.Errorf("loopback = %d", rec.Code)
	}
	// Api-key read ditolak fondasi mutasi.
	rec = f.do("POST", "/api/deploy/device-access", "noc_read37",
		`{"level":"penuh"}`, nil)
	if rec.Code != 403 ||
		!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") {
		t.Errorf("api-key read = %d %s", rec.Code, rec.Body)
	}
	// Api-key read-write lolos 4 kelas A.
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/deploy/device-access", `{"level":"penuh"}`},
		{"POST", "/api/deploy/dry-run", ""},
		{"POST", "/api/deploy/ssh/test", `{}`},
		{"DELETE", "/api/deploy/write-guard/logs", ""},
	} {
		rec = f.do(tc.method, tc.path, "noc_admin37", tc.body, nil)
		if rec.Code != 200 {
			t.Errorf("api-key lolos %s = %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	// Api-key ditolak datar 7 kelas A pesan persis.
	for _, tc := range []struct{ method, path, body, msg string }{
		{"POST", "/api/deploy/execute", "", "operasi deploy"},
		{"POST", "/api/deploy/history", `{"runId":"x"}`, "operasi deploy"},
		{"POST", "/api/deploy/rollback",
			`{"targetVersion":"v1","confirm":true}`, "operasi rollback"},
		{"POST", "/api/deploy/targets",
			`{"host":"h","sshUser":"u"}`, "mengubah target deploy"},
		{"POST", "/api/deploy/ssh/credentials",
			`{"password":"sandi-sintetis"}`, "menyimpan kunci SSH"},
		{"DELETE", "/api/deploy/ssh/credentials", "", "menghapus kunci SSH"},
		{"POST", "/api/deploy/ssh/exec",
			`{"command":"id"}`, "eksekusi perintah SSH"},
	} {
		rec = f.do(tc.method, tc.path, "noc_admin37", tc.body, nil)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), tc.msg) {
			t.Errorf("api-key tolak %s = %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	// Kelas B user + api-key user lolos.
	rec = f.do("POST", "/api/deploy/backups", user,
		`{"type":"full_snapshot","label":"uji"}`, nil)
	if rec.Code != 201 {
		t.Errorf("kelas B backups user = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/rollback-history", "noc_user37",
		`{"migrationFile":"0001.sql","reason":"uji"}`, nil)
	if rec.Code != 201 {
		t.Errorf("kelas B rollback-history api-key = %d %s",
			rec.Code, rec.Body)
	}
	// Kelas C monitor token + CORS, user sesi 403.
	rec = f.do("PATCH", "/api/deploy/feature-markers?id="+markerID37, "",
		`{"status":"selesai"}`,
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 200 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("kelas C monitor = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("PATCH", "/api/deploy/feature-markers?id="+markerID37, user,
		`{"status":"selesai"}`, nil)
	if rec.Code != 403 {
		t.Errorf("kelas C user = %d", rec.Code)
	}
	rec = f.do("DELETE", "/api/deploy/feature-markers?id="+markerID37,
		"noc_admin37", "", nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "berhasil dihapus") {
		t.Errorf("kelas C api-key admin = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(f.logBuf.String(), "token-monitor-sintetis") ||
		strings.Contains(f.logBuf.String(), "sandi-sintetis") {
		t.Errorf("canary bocor log: %s", f.logBuf)
	}
}

func TestBatch37ValidatorsShaping(t *testing.T) {
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	// Backups body rusak default, type bebas.
	rec := f.do("POST", "/api/deploy/backups", admin, "{rusak", nil)
	if rec.Code != 201 {
		t.Errorf("backups rusak = %d %s", rec.Code, rec.Body)
	}
	// Rollback-history rusak 400, kosong 422, default.
	rec = f.do("POST", "/api/deploy/rollback-history", admin, "{rusak", nil)
	if rec.Code != 400 {
		t.Errorf("rb-history rusak = %d", rec.Code)
	}
	rec = f.do("POST", "/api/deploy/rollback-history", admin, `{}`, nil)
	if rec.Code != 422 {
		t.Errorf("rb-history kosong = %d", rec.Code)
	}
	rec = f.do("POST", "/api/deploy/rollback-history", admin,
		`{"migrationFile":"a.sql","reason":"r","status":"bebas","durationMs":1.5}`, nil)
	if rec.Code != 201 ||
		!strings.Contains(rec.Body.String(), `"status":"bebas"`) ||
		!strings.Contains(rec.Body.String(), `"durationMs":1.5`) {
		t.Errorf("rb-history bebas = %d %s", rec.Code, rec.Body)
	}
	// Targets default zod mereset + validasi format.
	rec = f.do("POST", "/api/deploy/targets", admin,
		`{"host":"192.0.2.20","sshUser":"operator","asing":1}`, nil)
	if rec.Code != 200 || f.store.savedIn.Port != 22 ||
		f.store.savedIn.Mode != "lan" ||
		f.store.savedIn.DeviceAccessLevel != "simulator" {
		t.Errorf("targets default = %d %+v %s", rec.Code, f.store.savedIn, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/targets", admin,
		`{"host":"","port":70000}`, nil)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), `"Validasi gagal"`) ||
		!strings.Contains(rec.Body.String(), "Host wajib diisi") {
		t.Errorf("targets invalid = %d %s", rec.Code, rec.Body)
	}
	// Device-access invalid pesan tetap.
	rec = f.do("POST", "/api/deploy/device-access", admin,
		`{"level":"bebas"}`, nil)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Tingkat akses tidak valid") {
		t.Errorf("device-access invalid = %d %s", rec.Code, rec.Body)
	}
	// History cancel selalu ok + runId kosong 400.
	rec = f.do("POST", "/api/deploy/history", admin, `{}`, nil)
	if rec.Code != 400 {
		t.Errorf("history kosong = %d", rec.Code)
	}
	rec = f.do("POST", "/api/deploy/history", admin,
		`{"runId":"run-x"}`, nil)
	if rec.Code != 200 {
		t.Errorf("history cancel = %d %s", rec.Code, rec.Body)
	}
	// Write-guard delete galat pesan mentah.
	f.store.err = errors.New("Failed query: delete sintetis")
	rec = f.do("DELETE", "/api/deploy/write-guard/logs", admin, "", nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), `"success":false`) {
		t.Errorf("wg delete galat = %d %s", rec.Code, rec.Body)
	}
	f.store.err = nil
	// Credentials refine + simpan password.
	rec = f.do("POST", "/api/deploy/ssh/credentials", admin, `{}`, nil)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Wajib mengisi Password") {
		t.Errorf("cred refine = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/ssh/credentials", admin,
		`{"password":"sandi-sintetis"}`, nil)
	if rec.Code != 200 || f.store.credIn.AuthType != "password" {
		t.Errorf("cred simpan = %d %s", rec.Code, rec.Body)
	}
	f.store.credErr = errors.New("galat db sintetis")
	rec = f.do("POST", "/api/deploy/ssh/credentials", admin,
		`{"password":"sandi-sintetis"}`, nil)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "galat db sintetis") {
		t.Errorf("cred 422 = %d %s", rec.Code, rec.Body)
	}
	f.store.credErr = nil
	rec = f.do("DELETE", "/api/deploy/ssh/credentials", admin, "", nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Errorf("cred delete = %d %s", rec.Code, rec.Body)
	}
	// SSH test parse gagal diabaikan jatuh target.
	rec = f.do("POST", "/api/deploy/ssh/test", admin,
		`{"port":"bukan-angka"}`, nil)
	if rec.Code != 200 {
		t.Errorf("ssh test parse abaikan = %d %s", rec.Code, rec.Body)
	}
	// Dry-run shaping + detection.
	rec = f.do("POST", "/api/deploy/dry-run", admin, "", nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"detection"`) {
		t.Errorf("dry-run = %d %s", rec.Code, rec.Body)
	}
	// SSH exec validasi + shaping + galat 500 datar.
	rec = f.do("POST", "/api/deploy/ssh/exec", admin,
		`{"command":"","timeoutMs":5}`, nil)
	if rec.Code != 400 {
		t.Errorf("ssh exec invalid = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/ssh/exec", admin,
		`{"command":"id"}`, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), "keluaran-sintetis") {
		t.Errorf("ssh exec = %d %s", rec.Code, rec.Body)
	}
	f.store.execErr = errors.New("ssh sintetis gagal")
	rec = f.do("POST", "/api/deploy/ssh/exec", admin,
		`{"command":"id"}`, nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(),
			"Gagal mengeksekusi perintah di server") {
		t.Errorf("ssh exec galat = %d %s", rec.Code, rec.Body)
	}
	f.store.execErr = nil
}

func TestBatch37MarkersRemoteAsymmetry(t *testing.T) {
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	// Monitor zod gagal 500 kerangka tanpa envelope.
	rec := f.do("PATCH", "/api/deploy/feature-markers?id=bukan-uuid", "",
		`{"status":"selesai"}`,
		map[string]string{"x-monitor-token": "token-monitor-sintetis"})
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
		t.Errorf("monitor zod = %d %s", rec.Code, rec.Body)
	}
	// Sesi zod sama 422 envelope.
	rec = f.do("PATCH", "/api/deploy/feature-markers?id=bukan-uuid", admin,
		`{"status":"selesai"}`, nil)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
		t.Errorf("sesi zod = %d %s", rec.Code, rec.Body)
	}
	// Strict kunci asing + refine kosong.
	rec = f.do("PATCH", "/api/deploy/feature-markers?id="+markerID37, admin,
		`{"asing":1}`, nil)
	if rec.Code != 422 ||
		!strings.Contains(rec.Body.String(), "Unrecognized key") {
		t.Errorf("marker strict = %d %s", rec.Code, rec.Body)
	}
	// Id absen 400 datar dua jalur.
	rec = f.do("DELETE", "/api/deploy/feature-markers", admin, "", nil)
	if rec.Code != 400 {
		t.Errorf("marker id absen = %d", rec.Code)
	}
	// Tidak ditemukan 404.
	rec = f.do("DELETE",
		"/api/deploy/feature-markers?id=00000000-0000-4000-8000-000000000000",
		admin, "", nil)
	if rec.Code != 404 {
		t.Errorf("marker 404 = %d %s", rec.Code, rec.Body)
	}
	// Remote sesi PATCH sukses verbatim, DELETE sukses
	// {success:true} tanpa message, non-2xx diteruskan.
	rec = f.do("PATCH",
		"/api/deploy/feature-markers?id="+markerID37+
			"&url=http://192.0.2.30:3000&token=rahasia-sintetis",
		admin, `{"status":"ditinjau"}`, nil)
	if rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"id":"m1"`) {
		t.Errorf("marker remote patch = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchBody = []byte(`{"success":true,"message":"remote"}`)
	rec = f.do("DELETE",
		"/api/deploy/feature-markers?id="+markerID37+
			"&url=http://192.0.2.30:3000", admin, "", nil)
	if rec.Code != 200 ||
		strings.Contains(rec.Body.String(), "remote") {
		t.Errorf("marker remote delete = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchCode = 404
	f.store.fetchBody = []byte(`{"error":"tidak ada"}`)
	rec = f.do("PATCH",
		"/api/deploy/feature-markers?id="+markerID37+
			"&url=http://192.0.2.30:3000", admin,
		`{"status":"ditinjau"}`, nil)
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "tidak ada") {
		t.Errorf("marker remote 404 = %d %s", rec.Code, rec.Body)
	}
	f.store.fetchCode = 200
	f.store.fetchErr = "fetch failed"
	rec = f.do("PATCH",
		"/api/deploy/feature-markers?id="+markerID37+
			"&url=http://192.0.2.30:3000", admin,
		`{"status":"ditinjau"}`, nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
		t.Errorf("marker remote gagal = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(f.logBuf.String(), "rahasia-sintetis") {
		t.Errorf("token query bocor log: %s", f.logBuf)
	}
}

func TestBatch37RollbackExecute(t *testing.T) {
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	// Rollback validasi confirm + sukses + gagal 500.
	rec := f.do("POST", "/api/deploy/rollback", admin,
		`{"targetVersion":"v1"}`, nil)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "belum dikonfirmasi") {
		t.Errorf("rollback confirm = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/deploy/rollback", admin,
		`{"targetVersion":"..","confirm":true}`, nil)
	if rec.Code != 200 {
		t.Errorf("rollback .. lolos = %d %s", rec.Code, rec.Body)
	}
	f.store.rollbackOK = false
	rec = f.do("POST", "/api/deploy/rollback", admin,
		`{"targetVersion":"v9","confirm":true}`, nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Errorf("rollback gagal = %d %s", rec.Code, rec.Body)
	}
	f.store.rollbackOK = true
	f.store.err = errors.New("Proses deploy atau rollback lain sedang berlangsung. Tunggu hingga selesai.")
	rec = f.do("POST", "/api/deploy/rollback", admin,
		`{"targetVersion":"v1","confirm":true}`, nil)
	if rec.Code != 500 ||
		!strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
		t.Errorf("rollback sibuk = %d %s", rec.Code, rec.Body)
	}
	f.store.err = nil
	// Execute aktif 409, sukses 202.
	f.store.activeRun = "run-aktif"
	rec = f.do("POST", "/api/deploy/execute", admin, "", nil)
	if rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "run-aktif") {
		t.Errorf("execute 409 = %d %s", rec.Code, rec.Body)
	}
	f.store.activeRun = ""
	rec = f.do("POST", "/api/deploy/execute", admin, "", nil)
	if rec.Code != 202 ||
		!strings.Contains(rec.Body.String(), `"runId":"run-x"`) {
		t.Errorf("execute 202 = %d %s", rec.Code, rec.Body)
	}
	// Target absen 400.
	f.store.target = nil
	rec = f.do("POST", "/api/deploy/execute", admin, "", nil)
	if rec.Code != 400 {
		t.Errorf("execute target absen = %d", rec.Code)
	}
	f.store.target = &store.Target36{ID: "target-x",
		Host: "192.0.2.10", Port: 22, SSHUser: "operator", Mode: "lan"}
	// Cap body 413 sebelum efek.
	big := `{"command":"` + strings.Repeat("a", 70*1024) + `"}`
	rec = f.do("POST", "/api/deploy/ssh/exec", admin, big, nil)
	if rec.Code != 413 {
		t.Errorf("cap ssh-exec = %d", rec.Code)
	}
}

func TestBatch37Stub405(t *testing.T) {
	f := newB37Fixture(t)
	for _, path := range []string{
		"/api/deploy/device-access", "/api/deploy/dry-run",
		"/api/deploy/execute", "/api/deploy/rollback",
		"/api/deploy/ssh/exec", "/api/deploy/ssh/test",
	} {
		rec := f.do("GET", path, "", "", nil)
		if rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
			t.Errorf("stub %s = %d Allow %q", path, rec.Code,
				rec.Header().Get("Allow"))
		}
	}
}

// --- regresi perbaikan Galang P2-2/P2-3 + Dewi M1 ---

type errReader37 struct{}

func (errReader37) Read([]byte) (int, error) {
	return 0, errors.New("baca body gagal sintetis")
}

func (f *b37Fixture) doReader(method, path, token string,
	body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, body)
	req.Host = "localhost:3000"
	req.Header.Set("Origin", guardTestOrigin)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func hasCall37(f *b37Fixture, prefix string) bool {
	for _, c := range f.store.snapshotCalls() {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func TestBatch37BodyReadErrorNoEffect(t *testing.T) {
	// P2-2: galat baca body ssh/test + backups =
	// 400 tanpa efek (bukan body kosong yang lanjut
	// memakai target/kredensial tersimpan / membuat
	// snapshot default).
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	rec := f.doReader("POST", "/api/deploy/ssh/test", admin,
		errReader37{}, nil)
	if rec.Code != 400 || hasCall37(f, "ssh-test") ||
		hasCall37(f, "target") {
		t.Errorf("ssh/test galat baca = %d calls=%v %s",
			rec.Code, f.store.snapshotCalls(), rec.Body)
	}
	f2 := newB37Fixture(t)
	rec = f2.doReader("POST", "/api/deploy/backups",
		sessionJWT("user-1"), errReader37{}, nil)
	if rec.Code != 400 || hasCall37(f2, "backup") {
		t.Errorf("backups galat baca = %d calls=%v %s",
			rec.Code, f2.store.snapshotCalls(), rec.Body)
	}
}

func TestBatch37ExecuteDryRunBodyCap(t *testing.T) {
	// P2-3: cap execute 16 KiB + dry-run 256 KiB
	// berlaku di Go (body dibaca-buang), lewat cap
	// 413 tanpa efek; body kecil tetap diabaikan.
	f := newB37Fixture(t)
	admin := sessionJWT("admin-1")
	rec := f.do("POST", "/api/deploy/execute", admin,
		strings.Repeat("x", 16*1024+1), nil)
	if rec.Code != 413 || hasCall37(f, "insert-run") ||
		hasCall37(f, "execute-run") || hasCall37(f, "target") {
		t.Errorf("execute lewat cap = %d calls=%v %s",
			rec.Code, f.store.snapshotCalls(), rec.Body)
	}
	f2 := newB37Fixture(t)
	rec = f2.do("POST", "/api/deploy/dry-run", admin,
		strings.Repeat("x", 256*1024+1), nil)
	if rec.Code != 413 || hasCall37(f2, "dry-run") ||
		hasCall37(f2, "target") {
		t.Errorf("dry-run lewat cap = %d calls=%v %s",
			rec.Code, f2.store.snapshotCalls(), rec.Body)
	}
	// Galat baca execute/dry-run juga tanpa efek.
	f3 := newB37Fixture(t)
	rec = f3.doReader("POST", "/api/deploy/execute", admin,
		errReader37{}, nil)
	if rec.Code != 400 || hasCall37(f3, "insert-run") {
		t.Errorf("execute galat baca = %d calls=%v",
			rec.Code, f3.store.snapshotCalls())
	}
	f4 := newB37Fixture(t)
	rec = f4.doReader("POST", "/api/deploy/dry-run", admin,
		errReader37{}, nil)
	if rec.Code != 400 || hasCall37(f4, "dry-run") {
		t.Errorf("dry-run galat baca = %d calls=%v",
			rec.Code, f4.store.snapshotCalls())
	}
	// Body kecil execute tetap diabaikan (202).
	f5 := newB37Fixture(t)
	rec = f5.do("POST", "/api/deploy/execute", admin,
		`{"abaikan":true}`, nil)
	if rec.Code != 202 {
		t.Errorf("execute body kecil = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch37MonitorCORSOnlySuccess(t *testing.T) {
	// M1 Dewi: CORS monitor hanya sukses; 400
	// id-absen + 404 tanpa Access-Control-Allow-Origin.
	f := newB37Fixture(t)
	monitor := map[string]string{
		"x-monitor-token": "token-monitor-sintetis"}
	rec := f.do("PATCH", "/api/deploy/feature-markers", "",
		`{"status":"selesai"}`, monitor)
	if rec.Code != 400 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("monitor 400 CORS = %d %q %s", rec.Code,
			rec.Header().Get("Access-Control-Allow-Origin"), rec.Body)
	}
	rec = f.do("PATCH",
		"/api/deploy/feature-markers?id=00000000-0000-4000-8000-000000000000",
		"", `{"status":"selesai"}`, monitor)
	if rec.Code != 404 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("monitor 404 CORS = %d %q %s", rec.Code,
			rec.Header().Get("Access-Control-Allow-Origin"), rec.Body)
	}
	rec = f.do("DELETE",
		"/api/deploy/feature-markers?id=00000000-0000-4000-8000-000000000000",
		"", "", monitor)
	if rec.Code != 404 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("monitor DELETE 404 CORS = %d %q %s", rec.Code,
			rec.Header().Get("Access-Control-Allow-Origin"), rec.Body)
	}
	rec = f.do("PATCH", "/api/deploy/feature-markers?id="+markerID37,
		"", `{"status":"selesai"}`, monitor)
	if rec.Code != 200 ||
		rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("monitor sukses CORS = %d %q %s", rec.Code,
			rec.Header().Get("Access-Control-Allow-Origin"), rec.Body)
	}
}
