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

// Batch 33 handler settings/api-keys/tiket: guard
// matrix 9 (sesi-saja 6, apiKey:manage+session-only 3,
// api-key read ditolak mutasi, read-write owner
// superadmin bisa ubah peran/hapus/cetak tiket),
// mode host lokal/server/DB mati, role koma/developer-
// bukan-admin/null, overview, settings-tulis urutan
// peran-sebelum-body + validator manual + superadmin
// terakhir + tolak diri + 404/415/400/cap, api-keys
// zod strict 422 details + buat tampil sekali
// hash/prefix + daftar nol hash + cabut 204/404/422 +
// audit tepat 2 fail-open, tiket perms/TTL/503/body
// dibuang/wsUrl-apiUrl, stub 405, canary secret/PII
// nol bocor log. Mock/fixture sintetis saja.

type fakeUser33 struct {
	name, email string
	role        *string
	providers   string
	created     time.Time
}

type fakeBatch33Store struct {
	users      map[string]*fakeUser33
	order      []string
	keys       []store.APIKey33
	connected  bool
	counts     [3]int64
	err        error
	callerErr  error
	createdKey struct{ owner, name, access, prefix, hash string }
	revokedIDs []string
	calls      []string
}

func (f *fakeBatch33Store) ModeCounts33(context.Context) (bool, int64, int64, int64) {
	return f.connected, f.counts[0], f.counts[1], f.counts[2]
}
func (f *fakeBatch33Store) SelfUser33(_ context.Context, id string) (string, string, *string, bool, error) {
	if f.err != nil {
		return "", "", nil, false, f.err
	}
	u, ok := f.users[id]
	if !ok {
		return "", "", nil, false, nil
	}
	return u.name, u.email, u.role, true, nil
}
func (f *fakeBatch33Store) Overview33(context.Context) ([]store.SettingsUser33, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := []store.SettingsUser33{}
	for _, id := range f.order {
		u := f.users[id]
		out = append(out, store.SettingsUser33{
			ID: id, Name: u.name, Email: u.email, Role: u.role,
			Providers: u.providers, CreatedAt: u.created,
		})
	}
	return out, nil
}
func (f *fakeBatch33Store) CallerRole33(_ context.Context, id string) (*string, bool, error) {
	f.calls = append(f.calls, "caller:"+id)
	if f.callerErr != nil {
		return nil, false, f.callerErr
	}
	u, ok := f.users[id]
	if !ok {
		return nil, false, nil
	}
	return u.role, true, nil
}
func (f *fakeBatch33Store) TargetUser33(_ context.Context, id string) (string, *string, bool, error) {
	u, ok := f.users[id]
	if !ok {
		return "", nil, false, f.err
	}
	return u.email, u.role, true, f.err
}
func (f *fakeBatch33Store) SuperadminCount33(context.Context) (int, error) {
	n := 0
	for _, u := range f.users {
		if hasRole33(u.role, "superadmin") {
			n++
		}
	}
	return n, f.err
}
func (f *fakeBatch33Store) UpdateUserRole33(_ context.Context, id, role string) (string, string, bool, error) {
	u, ok := f.users[id]
	if !ok {
		return "", "", false, f.err
	}
	u.role = &role
	return u.name, u.email, true, f.err
}
func (f *fakeBatch33Store) DeleteUser33(_ context.Context, id string) error {
	delete(f.users, id)
	return f.err
}
func (f *fakeBatch33Store) ListAPIKeys33(context.Context) ([]store.APIKey33, error) {
	return f.keys, f.err
}
func (f *fakeBatch33Store) CreateAPIKey33(_ context.Context, owner, name, access, prefix, hash string) (store.APIKey33, error) {
	f.createdKey.owner, f.createdKey.name = owner, name
	f.createdKey.access, f.createdKey.prefix, f.createdKey.hash = access, prefix, hash
	k := store.APIKey33{
		ID: "550e8400-e29b-41d4-a716-446655440000", Name: name,
		Prefix: prefix, Access: access,
		CreatedAt: time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC),
	}
	f.keys = append([]store.APIKey33{k}, f.keys...)
	return k, f.err
}
func (f *fakeBatch33Store) RevokeAPIKey33(_ context.Context, id string) (bool, error) {
	for i, k := range f.keys {
		if k.ID == id && k.RevokedAt == nil {
			now := time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC)
			f.keys[i].RevokedAt = &now
			f.revokedIDs = append(f.revokedIDs, id)
			return true, f.err
		}
	}
	return false, f.err
}

type b33Fixture struct {
	handler  http.Handler
	store    *fakeBatch33Store
	recorder *fakeRecorder
	logBuf   *bytes.Buffer
	tokens   *auth.Tokens
}

func b33Users() (map[string]*fakeUser33, []string) {
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	users := map[string]*fakeUser33{
		"super-1": {name: "Super Sintetis", email: "super@sintetis.test",
			role: rolePtr("superadmin"), providers: "credential", created: created},
		"dev-1": {name: "Dev Sintetis", email: "dev@sintetis.test",
			role: rolePtr("developer"), providers: "google", created: created},
		"admin-1": {name: "Admin Sintetis", email: "admin@sintetis.test",
			role: rolePtr("admin"), providers: "credential", created: created},
		"user-1": {name: "User Sintetis", email: "user@sintetis.test",
			role: rolePtr("user"), providers: "credential", created: created},
		"target-1": {name: "Target Sintetis", email: "target@sintetis.test",
			role: nil, providers: "credential", created: created},
	}
	return users, []string{"super-1", "admin-1", "dev-1", "user-1", "target-1"}
}

func b33GuardStore() *fakeGuardStore {
	return &fakeGuardStore{
		users: map[string]*store.GuardUser{
			"super-1":  {ID: "super-1", RawRole: rolePtr("superadmin")},
			"dev-1":    {ID: "dev-1", RawRole: rolePtr("developer")},
			"admin-1":  {ID: "admin-1", RawRole: rolePtr("admin")},
			"user-1":   {ID: "user-1", RawRole: rolePtr("user")},
			"target-1": {ID: "target-1", RawRole: nil},
			"banned-1": {ID: "banned-1", RawRole: rolePtr("user"), Banned: true},
		},
		keys: map[string]*store.APIKeyRecord{},
	}
}

func newB33Fixture(t *testing.T, guardStore *fakeGuardStore,
	env map[string]string, withTokens bool) *b33Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	users, order := b33Users()
	fake := &fakeBatch33Store{
		users: users, order: order, connected: true,
		counts: [3]int64{3, 2, 1},
		keys: []store.APIKey33{{
			ID: "550e8400-e29b-41d4-a716-446655440001", Name: "kunci lama",
			Prefix: "noc_abcd1234", Access: "read",
			CreatedAt:  time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
			OwnerEmail: "admin@sintetis.test",
		}},
	}
	buf := &bytes.Buffer{}
	f := &b33Fixture{store: fake, recorder: recorder, logBuf: buf}
	if withTokens {
		tokens, err := auth.NewTokens("rahasia-tiket-sintetis-0123456789abcdef")
		if err != nil {
			t.Fatal(err)
		}
		f.tokens = tokens
	}
	f.handler = NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(buf, nil)),
		Guard:          guard,
		Batch33:        fake,
		Batch33Tokens:  f.tokens,
		Now:            func() time.Time { return guardTestNow },
		NetworkReadEnv: func(key string) string { return env[key] },
	})
	return f
}

func (f *b33Fixture) do(method, path, authToken, body string) *httptest.ResponseRecorder {
	return f.doCT(method, path, authToken, body, "application/json")
}

func (f *b33Fixture) doCT(method, path, authToken, body, ct string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if authToken != "" {
		req.Header.Set("Authorization", "Bearer "+authToken)
	}
	req.Header.Set("Origin", guardTestOrigin)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func data33(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return body.Data
}

var b33Paths = []struct{ method, path string }{
	{"GET", "/api/settings/mode"},
	{"GET", "/api/settings/role"},
	{"GET", "/api/settings/users/overview"},
	{"POST", "/api/settings/users/role"},
	{"POST", "/api/settings/users/delete"},
	{"GET", "/api/api-keys"},
	{"POST", "/api/api-keys"},
	{"DELETE", "/api/api-keys/550e8400-e29b-41d4-a716-446655440001"},
	{"POST", "/api/realtime/ticket"},
}

func TestBatch33GuardMatrix(t *testing.T) {
	f := newB33Fixture(t, b33GuardStore(), nil, true)
	for _, tc := range b33Paths {
		if rec := f.do(tc.method, tc.path, "", `{}`); rec.Code != 401 {
			t.Errorf("%s %s anon = %d, want 401", tc.method, tc.path, rec.Code)
		}
		if rec := f.do(tc.method, tc.path, sessionJWT("banned-1"), `{}`); rec.Code != 401 {
			t.Errorf("%s %s banned = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	// user: sesi-saja baca+tiket lolos; settings-tulis
	// 403 manual; api-keys 403 permission.
	user := sessionJWT("user-1")
	for _, tc := range b33Paths[:3] {
		if rec := f.do(tc.method, tc.path, user, ""); rec.Code != 200 {
			t.Errorf("%s user = %d %s", tc.path, rec.Code, rec.Body)
		}
	}
	for _, tc := range b33Paths[3:5] {
		rec := f.do(tc.method, tc.path, user, `{rusak`)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "FORBIDDEN" {
			t.Errorf("%s user body rusak = %d %s, want 403 FORBIDDEN sebelum body",
				tc.path, rec.Code, code)
		}
	}
	for _, tc := range b33Paths[5:8] {
		rec := f.do(tc.method, tc.path, user, `{}`)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "FORBIDDEN" {
			t.Errorf("%s user = %d %s, want 403 FORBIDDEN", tc.path, rec.Code, code)
		}
	}
	if rec := f.do("POST", "/api/realtime/ticket", user, "bukan json"); rec.Code != 200 {
		t.Errorf("tiket user body apa pun = %d %s", rec.Code, rec.Body)
	}
	// admin: api-keys lolos, settings-tulis tetap 403.
	admin := sessionJWT("admin-1")
	if rec := f.do("GET", "/api/api-keys", admin, ""); rec.Code != 200 {
		t.Errorf("api-keys admin = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/api/settings/users/role", admin,
		`{"userId":"target-1","role":"admin"}`); rec.Code != 403 {
		t.Errorf("settings-tulis admin = %d, want 403", rec.Code)
	}
	// Origin asing mutasi cookie 403 sebelum handler.
	req := httptest.NewRequest("POST", "/api/realtime/ticket", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("tiket origin asing = %d, want 403", rec.Code)
	}
	// Stub 405 method lain.
	for _, tc := range []struct{ method, path, allow string }{
		{"POST", "/api/settings/mode", "GET, HEAD"},
		{"GET", "/api/settings/users/role", "POST"},
		{"PUT", "/api/api-keys", "GET, HEAD, POST"},
		{"GET", "/api/api-keys/550e8400-e29b-41d4-a716-446655440001", "DELETE"},
		{"GET", "/api/realtime/ticket", "POST"},
	} {
		rec := f.do(tc.method, tc.path, admin, `{}`)
		if rec.Code != 405 || rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q",
				tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), tc.allow)
		}
	}
}

func TestBatch33APIKeyGuard(t *testing.T) {
	// read owner admin: GET sesi-saja + api-keys GET
	// SESSION_REQUIRED; mutasi READ_ONLY kelimanya.
	guardStore, token := apiKeyStore("read", rolePtr("admin"), nil)
	f := newB33Fixture(t, guardStore, nil, true)
	// Owner api-key pemilik-1 tidak ada di fake store:
	// role GET tetap 200 (baris hilang), mode/overview 200.
	for _, path := range []string{"/api/settings/mode", "/api/settings/users/overview"} {
		if rec := f.do("GET", path, token, ""); rec.Code != 200 {
			t.Errorf("%s api-key read = %d %s", path, rec.Code, rec.Body)
		}
	}
	rec := f.do("GET", "/api/api-keys", token, "")
	code, _ := errorCode(t, rec)
	// Kode persis legacy; pesan guard fondasi berbahasa
	// Indonesia vs legacy Inggris = deviasi tercatat
	// pola batch sebelumnya.
	if rec.Code != 403 || code != "SESSION_REQUIRED" {
		t.Errorf("api-keys GET api-key = %d %s", rec.Code, code)
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/settings/users/role"},
		{"POST", "/api/settings/users/delete"},
		{"POST", "/api/api-keys"},
		{"DELETE", "/api/api-keys/550e8400-e29b-41d4-a716-446655440001"},
		{"POST", "/api/realtime/ticket"},
	} {
		rec := f.do(tc.method, tc.path, token, `{}`)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
			t.Errorf("%s api-key read = %d %s, want READ_ONLY", tc.path, rec.Code, code)
		}
	}
	// read-write owner superadmin: ubah peran + tiket
	// lolos (paritas kuasa penuh), api-keys tetap
	// SESSION_REQUIRED. Owner dipetakan ke super-1.
	guardStore2, token2 := apiKeyStore("read-write", rolePtr("superadmin"), nil)
	for _, rec := range guardStore2.keys {
		rec.UserID = "super-1"
		rec.Owner = store.GuardUser{ID: "super-1", RawRole: rolePtr("superadmin")}
	}
	f2 := newB33Fixture(t, guardStore2, nil, true)
	if rec := f2.do("POST", "/api/settings/users/role", token2,
		`{"userId":"target-1","role":"admin"}`); rec.Code != 200 {
		t.Errorf("ubah peran api-key rw super = %d %s", rec.Code, rec.Body)
	}
	if rec := f2.do("POST", "/api/realtime/ticket", token2, ""); rec.Code != 200 {
		t.Errorf("tiket api-key rw = %d %s", rec.Code, rec.Body)
	}
	rec = f2.do("POST", "/api/api-keys", token2, `{"name":"x"}`)
	code, _ = errorCode(t, rec)
	if rec.Code != 403 || code != "SESSION_REQUIRED" {
		t.Errorf("buat kunci api-key rw = %d %s, want SESSION_REQUIRED", rec.Code, code)
	}
}

func TestBatch33ModeRoleOverview(t *testing.T) {
	f := newB33Fixture(t, b33GuardStore(), nil, true)
	user := sessionJWT("user-1")
	// Mode host diteruskan proxy.
	req := httptest.NewRequest("GET", "/api/settings/mode", nil)
	req.Header.Set("Authorization", "Bearer "+user)
	req.Header.Set("X-Go-Original-Host", "panel.localhost:3000")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	data := data33(t, rec)
	envInfo := data["environmentInfo"].(map[string]any)
	if data["databaseConnected"] != true ||
		data["databaseDestination"] != "PostgreSQL Active Database" ||
		envInfo["environment"] != "local" || envInfo["host"] != "panel.localhost" {
		t.Errorf("mode lokal = %s", rec.Body)
	}
	stats := data["dbStats"].(map[string]any)
	if stats["routers"] != float64(3) || stats["olts"] != float64(2) ||
		stats["alerts"] != float64(1) || data["checkedAt"] == "" {
		t.Errorf("mode stats = %s", rec.Body)
	}
	// DB mati: tetap 200 disconnected hitungan 0.
	f.store.connected = false
	f.store.counts = [3]int64{}
	rec = f.do("GET", "/api/settings/mode", user, "")
	data = data33(t, rec)
	if rec.Code != 200 || data["databaseConnected"] != false ||
		data["databaseDestination"] != "Database Disconnected" {
		t.Errorf("mode DB mati = %d %s", rec.Code, rec.Body)
	}
	// Role: developer bukan admin; null -> user.
	data = data33(t, f.do("GET", "/api/settings/role", sessionJWT("dev-1"), ""))
	if data["role"] != "developer" || data["isDeveloper"] != true ||
		data["isAdmin"] != false || data["isUser"] != false {
		t.Errorf("role dev = %v", data)
	}
	data = data33(t, f.do("GET", "/api/settings/role", sessionJWT("target-1"), ""))
	if data["role"] != "user" || data["isUser"] != true {
		t.Errorf("role null = %v", data)
	}
	// Koma: admin,developer -> isAdmin+isDeveloper.
	f.store.users["user-1"].role = rolePtr("admin,developer")
	data = data33(t, f.do("GET", "/api/settings/role", user, ""))
	if data["role"] != "admin,developer" || data["isAdmin"] != true ||
		data["isDeveloper"] != true || data["isSuperAdmin"] != false {
		t.Errorf("role koma = %v", data)
	}
	// Overview bentuk + role null jadi user.
	rec = f.do("GET", "/api/settings/users/overview", user, "")
	var ov struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil || len(ov.Data) != 5 {
		t.Fatalf("overview = %s %v", rec.Body, err)
	}
	if ov.Data[4]["role"] != "user" || ov.Data[0]["providers"] != "credential" {
		t.Errorf("overview isi = %v", ov.Data)
	}
	// DB error role/overview 500 generik.
	f.store.err = errors.New("db sintetis meledak canary-db")
	for _, path := range []string{"/api/settings/role", "/api/settings/users/overview"} {
		rec := f.do("GET", path, user, "")
		code, msg := errorCode(t, rec)
		if rec.Code != 500 || code != "INTERNAL_ERROR" ||
			msg != "Something went wrong. Try again." ||
			strings.Contains(rec.Body.String(), "canary-db") {
			t.Errorf("%s DB error = %d %s", path, rec.Code, rec.Body)
		}
	}
	if strings.Contains(f.logBuf.String(), "canary-db") {
		t.Errorf("log bocor pesan error: %s", f.logBuf)
	}
}

func TestBatch33SettingsWrite(t *testing.T) {
	f := newB33Fixture(t, b33GuardStore(), nil, true)
	super := sessionJWT("super-1")
	// Validator manual: userId dulu, role, field asing lolos.
	for _, tc := range []struct{ body, msg string }{
		{`{}`, "userId wajib diisi."},
		{`null`, "userId wajib diisi."},
		{`[]`, "userId wajib diisi."},
		{`{"userId":""}`, "userId wajib diisi."},
		{`{"userId":5}`, "userId wajib diisi."},
		{`{"userId":"target-1"}`, "Role harus salah satu dari: superadmin, admin, developer, user."},
		{`{"userId":"target-1","role":"admin,user"}`, "Role harus salah satu dari: superadmin, admin, developer, user."},
		{`{"userId":"target-1","role":"Admin"}`, "Role harus salah satu dari: superadmin, admin, developer, user."},
	} {
		rec := f.do("POST", "/api/settings/users/role", super, tc.body)
		_, msg := errorCode(t, rec)
		if rec.Code != 400 || msg != tc.msg {
			t.Errorf("role body %s = %d %q, want 400 %q", tc.body, rec.Code, msg, tc.msg)
		}
	}
	// 415/400 readJson.
	if rec := f.doCT("POST", "/api/settings/users/role", super, `{}`, "text/plain"); rec.Code != 415 {
		t.Errorf("ct salah = %d, want 415", rec.Code)
	}
	if rec := f.do("POST", "/api/settings/users/role", super, `{rusak`); rec.Code != 400 {
		t.Errorf("json rusak = %d, want 400", rec.Code)
	}
	// Cap 16 KiB 413.
	big := `{"userId":"` + strings.Repeat("x", 17<<10) + `","role":"admin"}`
	if rec := f.do("POST", "/api/settings/users/role", super, big); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	// Target absen 404 (termasuk userId spasi tanpa trim).
	for _, body := range []string{
		`{"userId":"tidak-ada","role":"admin"}`,
		`{"userId":" ","role":"admin"}`,
	} {
		if rec := f.do("POST", "/api/settings/users/role", super, body); rec.Code != 404 {
			t.Errorf("%s = %d, want 404", body, rec.Code)
		}
	}
	// Sukses + field asing diabaikan + message label.
	rec := f.do("POST", "/api/settings/users/role", super,
		`{"userId":"target-1","role":"developer","asing":1}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"message":"Peran untuk target@sintetis.test berhasil diubah menjadi Developer."`) {
		t.Errorf("ubah peran = %d %s", rec.Code, rec.Body)
	}
	if *f.store.users["target-1"].role != "developer" {
		t.Errorf("peran target tidak berubah")
	}
	// Superadmin terakhir: turunkan + hapus ditolak.
	for _, tc := range []struct{ path, body, msg string }{
		{"/api/settings/users/role", `{"userId":"super-1","role":"admin"}`,
			"Tidak dapat menurunkan peran Super Admin terakhir di sistem."},
		{"/api/settings/users/delete", `{"userId":"super-1"}`,
			"Tidak dapat menghapus akun Anda sendiri yang sedang aktif digunakan."},
	} {
		rec := f.do("POST", tc.path, super, tc.body)
		_, msg := errorCode(t, rec)
		if rec.Code != 400 || msg != tc.msg {
			t.Errorf("%s = %d %q, want 400 %q", tc.path, rec.Code, msg, tc.msg)
		}
	}
	// Developer menghapus superadmin terakhir ditolak
	// cabang superadmin-terakhir (bukan diri sendiri).
	rec = f.do("POST", "/api/settings/users/delete", sessionJWT("dev-1"),
		`{"userId":"super-1"}`)
	_, msg := errorCode(t, rec)
	if rec.Code != 400 ||
		msg != "Tidak dapat menghapus Super Admin terakhir di sistem." {
		t.Errorf("hapus super terakhir oleh dev = %d %q", rec.Code, msg)
	}
	// Role ke superadmin lagi lolos; dua superadmin
	// lalu turunkan satu lolos.
	if rec := f.do("POST", "/api/settings/users/role", super,
		`{"userId":"super-1","role":"superadmin"}`); rec.Code != 200 {
		t.Errorf("super ke super = %d %s", rec.Code, rec.Body)
	}
	f.store.users["target-1"].role = rolePtr("superadmin")
	if rec := f.do("POST", "/api/settings/users/role", super,
		`{"userId":"target-1","role":"user"}`); rec.Code != 200 {
		t.Errorf("turunkan super bukan terakhir = %d %s", rec.Code, rec.Body)
	}
	// Hapus sukses + message, nol audit settings.
	rec = f.do("POST", "/api/settings/users/delete", super,
		`{"userId":"target-1"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"message":"Akun target@sintetis.test berhasil dihapus dari sistem."`) {
		t.Errorf("hapus = %d %s", rec.Code, rec.Body)
	}
	if _, ok := f.store.users["target-1"]; ok {
		t.Errorf("target belum terhapus")
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit settings = %d, want 0", len(f.recorder.entries))
	}
}

func TestBatch33APIKeys(t *testing.T) {
	f := newB33Fixture(t, b33GuardStore(), nil, true)
	admin := sessionJWT("admin-1")
	// Daftar: ownerEmail ada, nol hash/key.
	rec := f.do("GET", "/api/api-keys", admin, "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "keyHash") ||
		strings.Contains(rec.Body.String(), `"key":`) ||
		!strings.Contains(rec.Body.String(), `"ownerEmail":"admin@sintetis.test"`) {
		t.Errorf("daftar = %d %s", rec.Code, rec.Body)
	}
	// Zod strict details persis.
	for _, tc := range []struct{ body, want string }{
		{`{}`, `"field":"name","message":"Invalid input: expected string, received undefined"`},
		{`{"name":"  "}`, `"message":"Too small: expected string to have >=1 characters"`},
		{`{"name":5}`, `"message":"Invalid input: expected string, received number"`},
		{`{"name":"a","access":"READ"}`, `"field":"access","message":"Invalid option: expected one of \"read\"|\"read-write\""`},
		{`{"name":"a","extra":1,"zzz":2}`, `"field":"","message":"Unrecognized keys: \"extra\", \"zzz\""`},
		{`[]`, `"field":"","message":"Invalid input: expected object, received array"`},
		{`null`, `"message":"Invalid input: expected object, received null"`},
	} {
		rec := f.do("POST", "/api/api-keys", admin, tc.body)
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), tc.want) ||
			!strings.Contains(rec.Body.String(), `"code":"VALIDATION_ERROR"`) ||
			!strings.Contains(rec.Body.String(), `"message":"Check the supplied fields."`) {
			t.Errorf("zod %s = %d %s, want mengandung %s", tc.body, rec.Code, rec.Body, tc.want)
		}
	}
	// Buat: 201 + Location + key sekali noc_ 47 char,
	// store hanya hash+prefix, audit 1 tanpa nilai kunci.
	rec = f.do("POST", "/api/api-keys", admin,
		`{"name":"  kunci sintetis  ","access":"read-write"}`)
	if rec.Code != 201 {
		t.Fatalf("buat kunci = %d %s", rec.Code, rec.Body)
	}
	data := data33(t, rec)
	key, _ := data["key"].(string)
	if len(key) != 47 || !strings.HasPrefix(key, "noc_") ||
		data["prefix"] != key[:12] || data["name"] != "kunci sintetis" ||
		data["access"] != "read-write" {
		t.Errorf("kunci buat = %v", data)
	}
	if rec.Header().Get("Location") != "/api/api-keys/"+data["id"].(string) {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	if f.store.createdKey.hash != auth.HashAPIKey(key) ||
		f.store.createdKey.prefix != key[:12] ||
		f.store.createdKey.owner != "admin-1" {
		t.Errorf("store kunci = %+v", f.store.createdKey)
	}
	if len(f.recorder.entries) != 1 ||
		f.recorder.entries[0].Action != "api-key-created" ||
		f.recorder.entries[0].Target != "/api/api-keys" {
		t.Fatalf("audit buat = %+v", f.recorder.entries)
	}
	detailJSON, _ := json.Marshal(f.recorder.entries[0].Detail)
	if strings.Contains(string(detailJSON), key) ||
		strings.Contains(string(detailJSON), "kunci sintetis") {
		t.Errorf("audit bocor kunci/nama: %s", detailJSON)
	}
	// Daftar sesudah buat: plaintext tidak tampil lagi.
	rec = f.do("GET", "/api/api-keys", admin, "")
	if strings.Contains(rec.Body.String(), key) {
		t.Errorf("daftar bocor plaintext")
	}
	// Audit gagal = fail-open: tetap 201 berisi key.
	f.recorder.err = errors.New("audit sintetis gagal")
	rec = f.do("POST", "/api/api-keys", admin, `{"name":"kedua"}`)
	if rec.Code != 201 || data33(t, rec)["key"] == "" {
		t.Errorf("buat audit gagal = %d %s, want 201 fail-open", rec.Code, rec.Body)
	}
	f.recorder.err = nil
	// Cabut: 204 tanpa body, ulang 404, uuid aneh 422.
	id := "550e8400-e29b-41d4-a716-446655440001"
	rec = f.do("DELETE", "/api/api-keys/"+id, admin, "body diabaikan")
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("cabut = %d body=%q", rec.Code, rec.Body)
	}
	rec = f.do("DELETE", "/api/api-keys/"+id, admin, "")
	code, msg := errorCode(t, rec)
	if rec.Code != 404 || code != "NOT_FOUND" ||
		msg != "API key not found or already revoked." {
		t.Errorf("cabut ulang = %d %s %q", rec.Code, code, msg)
	}
	rec = f.do("DELETE", "/api/api-keys/bukan-uuid", admin, "")
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		`"field":"","message":"Invalid UUID"`) {
		t.Errorf("cabut uuid aneh = %d %s", rec.Code, rec.Body)
	}
	// Audit tepat buat x2 + cabut x1 sukses.
	actions := []string{}
	for _, e := range f.recorder.entries {
		actions = append(actions, e.Action)
	}
	if strings.Join(actions, ",") !=
		"api-key-created,api-key-created,api-key-revoked" {
		t.Errorf("audit actions = %v", actions)
	}
	if strings.Contains(f.logBuf.String(), key) {
		t.Errorf("log bocor plaintext kunci")
	}
}

func TestBatch33Ticket(t *testing.T) {
	env := map[string]string{"BACKEND_URL": "https://backend.sintetis.test:443"}
	f := newB33Fixture(t, b33GuardStore(), env, true)
	// Admin: dua perms, TTL 60, wsUrl wss + apiUrl origin.
	rec := f.do("POST", "/api/realtime/ticket", sessionJWT("admin-1"),
		strings.Repeat("x", 64<<10)) // body raksasa dibuang
	if rec.Code != 200 {
		t.Fatalf("tiket admin = %d %s", rec.Code, rec.Body)
	}
	data := data33(t, rec)
	if data["expiresAt"] != float64(guardTestNow.Unix()+60) ||
		data["wsUrl"] != "wss://backend.sintetis.test/ws" ||
		data["apiUrl"] != "https://backend.sintetis.test" {
		t.Errorf("tiket admin = %v", data)
	}
	identity, err := f.tokens.Verify(data["token"].(string), guardTestNow)
	if err != nil || identity.UserID != "admin-1" ||
		!identity.Can("alert:handle") || !identity.Can("capture:run") {
		t.Errorf("verify tiket admin = %+v %v", identity, err)
	}
	// User: tanpa perms.
	data = data33(t, f.do("POST", "/api/realtime/ticket",
		sessionJWT("user-1"), ""))
	identity, err = f.tokens.Verify(data["token"].(string), guardTestNow)
	if err != nil || len(identity.Perms) != 0 {
		t.Errorf("tiket user perms = %+v %v", identity, err)
	}
	// Peran DB dicabut -> tiket berikutnya tanpa perms;
	// callerErr -> tetap terbit tanpa perms.
	f.store.users["admin-1"].role = rolePtr("user")
	data = data33(t, f.do("POST", "/api/realtime/ticket",
		sessionJWT("admin-1"), ""))
	identity, _ = f.tokens.Verify(data["token"].(string), guardTestNow)
	if len(identity.Perms) != 0 {
		t.Errorf("tiket sesudah turun peran perms = %v", identity.Perms)
	}
	f.store.callerErr = errors.New("db sintetis")
	rec = f.do("POST", "/api/realtime/ticket", sessionJWT("dev-1"), "")
	if rec.Code != 200 {
		t.Errorf("tiket callerErr = %d %s, want 200 tanpa perms", rec.Code, rec.Body)
	}
	// BACKEND_URL kosong -> bawaan localhost:8080.
	f2 := newB33Fixture(t, b33GuardStore(), nil, true)
	data = data33(t, f2.do("POST", "/api/realtime/ticket",
		sessionJWT("user-1"), ""))
	if data["wsUrl"] != "ws://localhost:8080/ws" ||
		data["apiUrl"] != "http://localhost:8080" {
		t.Errorf("tiket bawaan = %v", data)
	}
	// Secret absen 503 sebelum perms.
	f3 := newB33Fixture(t, b33GuardStore(), nil, false)
	rec = f3.do("POST", "/api/realtime/ticket", sessionJWT("admin-1"), "")
	code, msg := errorCode(t, rec)
	if rec.Code != 503 || code != "REALTIME_NOT_CONFIGURED" ||
		!strings.Contains(msg, "Realtime is not configured") {
		t.Errorf("tiket tanpa secret = %d %s %q", rec.Code, code, msg)
	}
	if len(f3.store.calls) != 0 {
		t.Errorf("503 harus sebelum hitung perms, calls=%v", f3.store.calls)
	}
	// Nol audit tiket + token tidak masuk log.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit tiket = %d, want 0", len(f.recorder.entries))
	}
	if strings.Contains(f.logBuf.String(), data["token"].(string)) {
		t.Errorf("log bocor token tiket")
	}
}
