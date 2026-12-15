package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

var guardTestNow = time.Unix(1_800_000_000, 0)

const (
	guardTestSecret = "rahasia-uji-guard"
	guardTestOrigin = "https://noc.example.test:8443"
)

type fakeGuardStore struct {
	users    map[string]*store.GuardUser
	userErr  error
	keys     map[string]*store.APIKeyRecord // kunci: hash
	keyErr   error
	touchErr error
	touches  []string
	events   []string
}

func (f *fakeGuardStore) LookupSessionUser(_ context.Context, userID string) (*store.GuardUser, error) {
	f.events = append(f.events, "lookup-user")
	if f.userErr != nil {
		return nil, f.userErr
	}
	user, ok := f.users[userID]
	if !ok {
		return nil, store.ErrNoRows
	}
	return user, nil
}

func (f *fakeGuardStore) LookupAPIKey(_ context.Context, hash string) (*store.APIKeyRecord, error) {
	f.events = append(f.events, "lookup-key")
	if f.keyErr != nil {
		return nil, f.keyErr
	}
	rec, ok := f.keys[hash]
	if !ok {
		return nil, store.ErrNoRows
	}
	return rec, nil
}

func (f *fakeGuardStore) TouchAPIKey(_ context.Context, id string, _ time.Time) error {
	f.events = append(f.events, "touch")
	f.touches = append(f.touches, id)
	return f.touchErr
}

type fakeRecorder struct {
	entries []audit.Entry
	err     error
	events  *[]string
}

func (f *fakeRecorder) Record(_ context.Context, entry audit.Entry) error {
	if f.events != nil {
		*f.events = append(*f.events, "audit")
	}
	f.entries = append(f.entries, entry)
	return f.err
}

func rolePtr(s string) *string { return &s }

func newTestGuard(t *testing.T, fake *fakeGuardStore) (*Guard, *fakeRecorder) {
	t.Helper()
	recorder := &fakeRecorder{}
	guard, err := NewGuard(GuardConfig{
		Store:     fake,
		Audit:     recorder,
		JWTSecret: guardTestSecret,
		AppOrigin: guardTestOrigin + "/path/aplikasi",
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:       func() time.Time { return guardTestNow },
	})
	if err != nil {
		t.Fatalf("NewGuard: %v", err)
	}
	return guard, recorder
}

func sessionJWT(userID string) string {
	enc := base64.RawURLEncoding.EncodeToString
	input := enc([]byte(`{"alg":"HS256"}`)) + "." + enc([]byte(
		fmt.Sprintf(`{"user_id":%q,"exp":%d}`, userID, guardTestNow.Unix()+3600)))
	mac := hmac.New(sha256.New, []byte(guardTestSecret))
	mac.Write([]byte(input))
	return input + "." + enc(mac.Sum(nil))
}

func okHandler(called *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*called = true
		actor, _ := ActorFromContext(r.Context())
		w.Header().Set("X-Actor", string(actor.Type)+":"+actor.UserID)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func doRequest(handler http.Handler, method, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body bukan error bersarang: %q (%v)", rec.Body.String(), err)
	}
	if strings.Contains(rec.Body.String(), "requestId") {
		t.Errorf("requestId bocor ke body: %s", rec.Body.String())
	}
	return body.Error.Code, body.Error.Message
}

func assertGuardHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", got)
	}
	if got := rec.Header().Get("X-Request-Id"); !requestIDPattern.MatchString(got) {
		t.Errorf("X-Request-Id = %q, want berbentuk aman", got)
	}
}

func adminStore() *fakeGuardStore {
	return &fakeGuardStore{
		users: map[string]*store.GuardUser{
			"admin-1": {ID: "admin-1", RawRole: rolePtr("admin")},
			"user-1":  {ID: "user-1", RawRole: rolePtr("user")},
		},
		keys: map[string]*store.APIKeyRecord{},
	}
}

func TestGuardSessionHappyPathAndHeaders(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequirePermission([]auth.Permission{auth.PermRouterManage})(okHandler(&called))
	rec := doRequest(handler, http.MethodPost, "/api/routers?token=rahasia", map[string]string{
		"Authorization": "Bearer " + sessionJWT("admin-1"),
		"Origin":        guardTestOrigin,
		"X-Request-Id":  "req-uji.1_2",
	})
	if rec.Code != http.StatusOK || !called {
		t.Fatalf("status = %d called=%v body=%s", rec.Code, called, rec.Body)
	}
	assertGuardHeaders(t, rec)
	if rec.Header().Get("X-Request-Id") != "req-uji.1_2" {
		t.Errorf("requestId klien yang valid harus diteruskan: %q", rec.Header().Get("X-Request-Id"))
	}
	if rec.Header().Get("X-Actor") != "session:admin-1" {
		t.Errorf("aktor = %q", rec.Header().Get("X-Actor"))
	}
}

func TestGuardRequestIDGeneratedWhenInvalid(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	for _, bad := range []string{"", "ada spasi", strings.Repeat("a", 129), "baris\nbaru", "slash/ini"} {
		rec := doRequest(handler, http.MethodGet, "/x", map[string]string{
			"Authorization": "Bearer " + sessionJWT("user-1"),
			"X-Request-Id":  bad,
		})
		assertGuardHeaders(t, rec)
		if rec.Header().Get("X-Request-Id") == bad && bad != "" {
			t.Errorf("requestId invalid %q diteruskan", bad)
		}
	}
}

func TestGuardCredentialExtraction(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	cookie := "lain=1; noc_token=" + sessionJWT("user-1") + "; tema=gelap"

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"cookie saja", map[string]string{"Cookie": cookie}, 200},
		{"bearer kosong jatuh cookie", map[string]string{"Authorization": "Bearer ", "Cookie": cookie}, 200},
		{"bearer spasi jatuh cookie", map[string]string{"Authorization": "Bearer    ", "Cookie": cookie}, 200},
		{"bearer huruf kecil bukan bearer", map[string]string{"Authorization": "bearer " + sessionJWT("admin-1"), "Cookie": cookie}, 200},
		{"bearer non-kosong abaikan cookie rusak", map[string]string{
			"Authorization": "Bearer " + sessionJWT("user-1"), "Cookie": "noc_token=%zz"}, 200},
		{"bearer rusak abaikan cookie valid", map[string]string{
			"Authorization": "Bearer bukan-jwt", "Cookie": cookie}, 401},
		{"cookie escape rusak", map[string]string{"Cookie": "noc_token=%zz"}, 401},
		{"tanpa kredensial", map[string]string{}, 401},
		{"cookie kosong", map[string]string{"Cookie": "noc_token="}, 401},
		{"bearer di-trim", map[string]string{"Authorization": "Bearer   " + sessionJWT("user-1") + "  "}, 200},
	}
	for _, tc := range cases {
		called = false
		rec := doRequest(handler, http.MethodGet, "/x", tc.headers)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body)
		}
		assertGuardHeaders(t, rec)
		if tc.want == 401 {
			code, msg := errorCode(t, rec)
			if code != "UNAUTHORIZED" || msg != "Silakan masuk untuk melanjutkan." {
				t.Errorf("%s: error = %s %q", tc.name, code, msg)
			}
		}
	}
}

func TestGuardSessionFailuresAllUnauthorized(t *testing.T) {
	banned := &fakeGuardStore{users: map[string]*store.GuardUser{
		"banned-1": {ID: "banned-1", RawRole: rolePtr("admin"), Banned: true},
	}, keys: map[string]*store.APIKeyRecord{}}
	dbErr := adminStore()
	dbErr.userErr = errors.New("database meledak dengan detail rahasia")

	for name, fake := range map[string]*fakeGuardStore{"banned": banned, "db error": dbErr, "user hilang": adminStore()} {
		guard, _ := newTestGuard(t, fake)
		called := false
		handler := guard.RequireSession()(okHandler(&called))
		userID := "tidak-ada"
		if name == "banned" {
			userID = "banned-1"
		}
		rec := doRequest(handler, http.MethodGet, "/x", map[string]string{
			"Authorization": "Bearer " + sessionJWT(userID),
		})
		if rec.Code != 401 || called {
			t.Errorf("%s: status=%d called=%v", name, rec.Code, called)
		}
		code, _ := errorCode(t, rec)
		if code != "UNAUTHORIZED" {
			t.Errorf("%s: code=%s", name, code)
		}
		if strings.Contains(rec.Body.String(), "rahasia") {
			t.Errorf("%s: detail error bocor: %s", name, rec.Body)
		}
	}
	// Ban kedaluwarsa lolos.
	expired := guardTestNow.Add(-time.Minute)
	fake := &fakeGuardStore{users: map[string]*store.GuardUser{
		"u": {ID: "u", RawRole: rolePtr("user"), Banned: true, BanExpires: &expired},
	}, keys: map[string]*store.APIKeyRecord{}}
	guard, _ := newTestGuard(t, fake)
	called := false
	rec := doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + sessionJWT("u")})
	if rec.Code != 200 {
		t.Errorf("ban kedaluwarsa: status=%d", rec.Code)
	}
}

func TestGuardOriginRules(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	authHeader := "Bearer " + sessionJWT("admin-1")

	cases := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		{"POST origin persis", "POST", map[string]string{"Authorization": authHeader, "Origin": guardTestOrigin}, 200},
		{"POST origin dengan path", "POST", map[string]string{"Authorization": authHeader, "Origin": guardTestOrigin + "/"}, 403},
		{"POST origin lain", "POST", map[string]string{"Authorization": authHeader, "Origin": "https://jahat.example"}, 403},
		{"POST tanpa origin", "POST", map[string]string{"Authorization": authHeader}, 403},
		{"DELETE cross-site walau origin persis", "DELETE", map[string]string{
			"Authorization": authHeader, "Origin": guardTestOrigin, "Sec-Fetch-Site": "cross-site"}, 403},
		{"POST same-origin", "POST", map[string]string{
			"Authorization": authHeader, "Origin": guardTestOrigin, "Sec-Fetch-Site": "same-origin"}, 200},
		{"GET tanpa origin aman", "GET", map[string]string{"Authorization": authHeader}, 200},
		{"HEAD cross-site aman", "HEAD", map[string]string{"Authorization": authHeader, "Sec-Fetch-Site": "cross-site"}, 200},
		{"OPTIONS aman", "OPTIONS", map[string]string{"Authorization": authHeader}, 200},
		{"cookie POST origin salah", "POST", map[string]string{
			"Cookie": "noc_token=" + sessionJWT("admin-1"), "Origin": "https://jahat.example"}, 403},
	}
	for _, tc := range cases {
		called = false
		rec := doRequest(handler, tc.method, "/x", tc.headers)
		if rec.Code != tc.want {
			t.Errorf("%s: status=%d want %d", tc.name, rec.Code, tc.want)
		}
		assertGuardHeaders(t, rec)
		if tc.want == 403 {
			code, msg := errorCode(t, rec)
			if code != "FORBIDDEN_ORIGIN" || msg != "Kirim permintaan ini dari origin aplikasi." {
				t.Errorf("%s: error=%s %q", tc.name, code, msg)
			}
		}
	}
}

func TestGuardPermissionAndOrderOriginBeforePermission(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequirePermission([]auth.Permission{auth.PermRouterManage})(okHandler(&called))
	// user-1 tidak punya router:manage; origin salah harus menang (403 origin).
	rec := doRequest(handler, http.MethodPost, "/x", map[string]string{
		"Authorization": "Bearer " + sessionJWT("user-1"),
		"Origin":        "https://jahat.example",
	})
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("urutan origin>permission: %d %s", rec.Code, code)
	}
	rec = doRequest(handler, http.MethodPost, "/x", map[string]string{
		"Authorization": "Bearer " + sessionJWT("user-1"),
		"Origin":        guardTestOrigin,
	})
	code, msg := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN" || msg != "Akun Anda tidak dapat melakukan tindakan ini." {
		t.Errorf("permission: %d %s %q", rec.Code, code, msg)
	}
	if called {
		t.Error("handler tidak boleh jalan")
	}
}

func TestRequirePermissionPanics(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	for name, perms := range map[string][]auth.Permission{
		"kosong":             nil,
		"tak dikenal":        {"router:terbang"},
		"impersonate-admins": {"user:impersonate-admins"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: tidak panic", name)
				}
			}()
			guard.RequirePermission(perms)
		}()
	}
}

func TestNewGuardValidation(t *testing.T) {
	fake := adminStore()
	recorder := &fakeRecorder{}
	base := GuardConfig{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "https://a.example"}
	if _, err := NewGuard(base); err != nil {
		t.Fatalf("konfigurasi valid ditolak: %v", err)
	}
	var nilStore *fakeGuardStore
	var nilRecorder *fakeRecorder
	bad := []GuardConfig{
		{Audit: recorder, JWTSecret: "x", AppOrigin: "https://a.example"},
		{Store: nilStore, Audit: recorder, JWTSecret: "x", AppOrigin: "https://a.example"},
		{Store: fake, JWTSecret: "x", AppOrigin: "https://a.example"},
		{Store: fake, Audit: nilRecorder, JWTSecret: "x", AppOrigin: "https://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: "   ", AppOrigin: "https://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: ""},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "bukan-url"},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "ftp://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "https://user:pass@a.example"},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "https://a.example?x=1"},
		{Store: fake, Audit: recorder, JWTSecret: "x", AppOrigin: "https://a.example#frag"},
	}
	for i, cfg := range bad {
		if _, err := NewGuard(cfg); err == nil {
			t.Errorf("kasus %d diterima, want error", i)
		} else if strings.Contains(err.Error(), "pass") && strings.Contains(err.Error(), "user:") {
			t.Errorf("kasus %d: error membocorkan origin: %v", i, err)
		}
	}
	// Path dibuang saat normalisasi.
	guard, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
		JWTSecret: "x", AppOrigin: "http://localhost:3000/app/ "})
	if err != nil || guard.appOrigin != "http://localhost:3000" {
		t.Errorf("normalisasi origin = %q, %v", guard.appOrigin, err)
	}
}

// --- API key ---

func apiKeyStore(access string, ownerRole *string, lastUsed *time.Time) (*fakeGuardStore, string) {
	token := "noc_uji_rahasia"
	fake := &fakeGuardStore{
		users: map[string]*store.GuardUser{},
		keys: map[string]*store.APIKeyRecord{
			auth.HashAPIKey(token): {
				ID:         "6f1b2c3d-0000-4000-8000-000000000001",
				UserID:     "pemilik-1",
				Access:     access,
				LastUsedAt: lastUsed,
				Owner:      store.GuardUser{ID: "pemilik-1", RawRole: ownerRole},
			},
		},
	}
	return fake, token
}

func TestGuardAPIKeyReadOnlyAndTouchOrder(t *testing.T) {
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	guard, _ := newTestGuard(t, fake)
	called := false
	handler := guard.RequirePermission([]auth.Permission{auth.PermRouterManage})(okHandler(&called))

	// POST read -> 403 READ_ONLY, tetapi touch tetap terjadi lebih dulu.
	rec := doRequest(handler, http.MethodPost, "/x", map[string]string{
		"Authorization": "Bearer " + token,
	})
	code, msg := errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" || msg != "API key ini hanya untuk membaca." {
		t.Errorf("read-only: %d %s %q", rec.Code, code, msg)
	}
	assertGuardHeaders(t, rec)
	if len(fake.touches) != 1 {
		t.Errorf("touch harus di-await sebelum read-only: touches=%v events=%v", fake.touches, fake.events)
	}
	// GET lolos tanpa origin.
	rec = doRequest(handler, http.MethodGet, "/x", map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != 200 || rec.Header().Get("X-Actor") != "api-key:pemilik-1" {
		t.Errorf("GET api-key: %d aktor=%q", rec.Code, rec.Header().Get("X-Actor"))
	}
	// ReadsOnly mengizinkan POST baca-saja.
	called = false
	readsOnly := guard.RequirePermission([]auth.Permission{auth.PermRouterManage}, ReadsOnly())(okHandler(&called))
	rec = doRequest(readsOnly, http.MethodPost, "/x", map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != 200 || !called {
		t.Errorf("ReadsOnly POST: %d", rec.Code)
	}
}

func TestGuardAPIKeyTouchTiming(t *testing.T) {
	at := func(d time.Duration) *time.Time {
		tm := guardTestNow.Add(-d)
		return &tm
	}
	cases := []struct {
		name      string
		lastUsed  *time.Time
		wantTouch bool
	}{
		{"null", nil, true},
		{"59 detik", at(59 * time.Second), false},
		{"tepat 60 detik", at(60 * time.Second), false},
		{"60 detik + 1ns", at(60*time.Second + time.Nanosecond), true},
		{"61 detik", at(61 * time.Second), true},
		{"masa depan", at(-time.Hour), false},
	}
	for _, tc := range cases {
		fake, token := apiKeyStore("read-write", rolePtr("admin"), tc.lastUsed)
		guard, _ := newTestGuard(t, fake)
		called := false
		rec := doRequest(guard.RequireSession()(okHandler(&called)), http.MethodPost, "/x",
			map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != 200 {
			t.Errorf("%s: status=%d", tc.name, rec.Code)
		}
		if got := len(fake.touches) == 1; got != tc.wantTouch {
			t.Errorf("%s: touch=%v want %v", tc.name, got, tc.wantTouch)
		}
	}
}

func TestGuardAPIKeyFailures(t *testing.T) {
	// Tidak dikenal / dicabut (ErrNoRows dari store).
	fake, _ := apiKeyStore("read", rolePtr("admin"), nil)
	guard, _ := newTestGuard(t, fake)
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	rec := doRequest(handler, http.MethodGet, "/x", map[string]string{"Authorization": "Bearer noc_tidak_ada"})
	code, msg := errorCode(t, rec)
	if rec.Code != 401 || code != "INVALID_API_KEY" || msg != "API key tidak valid atau sudah dicabut." {
		t.Errorf("key asing: %d %s %q", rec.Code, code, msg)
	}

	// Pemilik banned dan access asing -> 401 INVALID_API_KEY, tanpa touch.
	for name, mutate := range map[string]func(*store.APIKeyRecord){
		"banned":       func(r *store.APIKeyRecord) { r.Owner.Banned = true },
		"access asing": func(r *store.APIKeyRecord) { r.Access = "tulis-semua" },
	} {
		fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
		for _, rec := range fake.keys {
			mutate(rec)
		}
		guard, _ := newTestGuard(t, fake)
		rec := doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
			map[string]string{"Authorization": "Bearer " + token})
		code, _ := errorCode(t, rec)
		if rec.Code != 401 || code != "INVALID_API_KEY" {
			t.Errorf("%s: %d %s", name, rec.Code, code)
		}
		if len(fake.touches) != 0 {
			t.Errorf("%s: tidak boleh touch", name)
		}
	}

	// Error database lookup dan touch -> 500 INTERNAL_ERROR tanpa bocor.
	fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	fake.keyErr = errors.New("db meledak rahasia")
	guard, _ = newTestGuard(t, fake)
	rec = doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	code, msg = errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" || msg != "Terjadi kesalahan. Silakan coba lagi." {
		t.Errorf("lookup db error: %d %s %q", rec.Code, code, msg)
	}
	if strings.Contains(rec.Body.String(), "rahasia") {
		t.Errorf("detail db bocor: %s", rec.Body)
	}

	fake, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	fake.touchErr = errors.New("touch gagal")
	guard, _ = newTestGuard(t, fake)
	rec = doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	code, _ = errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" {
		t.Errorf("touch db error: %d %s", rec.Code, code)
	}
}

func TestGuardAPIKeySessionOnlyOrder(t *testing.T) {
	// Permission diperiksa sebelum SessionOnly: api-key pemilik user
	// (tanpa router:manage) mendapat FORBIDDEN, bukan SESSION_REQUIRED.
	fake, token := apiKeyStore("read-write", rolePtr("user"), nil)
	guard, _ := newTestGuard(t, fake)
	called := false
	handler := guard.RequirePermission([]auth.Permission{auth.PermRouterManage}, SessionOnly())(okHandler(&called))
	rec := doRequest(handler, http.MethodPost, "/x", map[string]string{"Authorization": "Bearer " + token})
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN" {
		t.Errorf("permission sebelum sessionOnly: %d %s", rec.Code, code)
	}
	// Pemilik admin lolos permission lalu ditolak SessionOnly.
	fake, token = apiKeyStore("read-write", rolePtr("admin"), nil)
	guard, _ = newTestGuard(t, fake)
	handler = guard.RequirePermission([]auth.Permission{auth.PermRouterManage}, SessionOnly())(okHandler(&called))
	rec = doRequest(handler, http.MethodPost, "/x", map[string]string{"Authorization": "Bearer " + token})
	code, msg := errorCode(t, rec)
	if rec.Code != 403 || code != "SESSION_REQUIRED" || msg != "Tindakan ini harus lewat sesi login." {
		t.Errorf("sessionOnly: %d %s %q", rec.Code, code, msg)
	}
	// RequireSession + SessionOnly juga menolak api-key; sesi lolos.
	rec = doRequest(guard.RequireSession(SessionOnly())(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != 403 {
		t.Errorf("RequireSession SessionOnly api-key: %d", rec.Code)
	}
	// Role null api-key: lolos RequireSession, gagal RequirePermission.
	fake, token = apiKeyStore("read-write", nil, nil)
	guard, _ = newTestGuard(t, fake)
	rec = doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != 200 {
		t.Errorf("api-key role null RequireSession: %d", rec.Code)
	}
	rec = doRequest(guard.RequirePermission([]auth.Permission{auth.PermAuditRead})(okHandler(&called)),
		http.MethodGet, "/x", map[string]string{"Authorization": "Bearer " + token})
	if rec.Code != 403 {
		t.Errorf("api-key role null RequirePermission audit:read: %d", rec.Code)
	}
}
