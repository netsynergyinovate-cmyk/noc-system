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
	"regexp"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

var guardTestNow = time.Unix(1_800_000_000, 0)

const (
	guardTestSecret = "rahasia-uji-guard-0123456789abcdef"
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
	// deadlines mencatat sisa timeout context tiap query guard.
	deadlines []time.Duration
}

func (f *fakeGuardStore) recordDeadline(ctx context.Context) {
	if deadline, ok := ctx.Deadline(); ok {
		f.deadlines = append(f.deadlines, time.Until(deadline))
	} else {
		f.deadlines = append(f.deadlines, -1)
	}
}

func (f *fakeGuardStore) LookupSessionUser(ctx context.Context, userID string) (*store.GuardUser, error) {
	f.recordDeadline(ctx)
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

func (f *fakeGuardStore) LookupAPIKey(ctx context.Context, hash string) (*store.APIKeyRecord, error) {
	f.recordDeadline(ctx)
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

func (f *fakeGuardStore) TouchAPIKey(ctx context.Context, id string, _ time.Time) error {
	f.recordDeadline(ctx)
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

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func assertGuardHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", got)
	}
	if got := rec.Header().Get("X-Request-Id"); !uuidPattern.MatchString(got) {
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
	if rec.Header().Get("X-Request-Id") == "req-uji.1_2" {
		t.Errorf("requestId klien tidak boleh dipakai: %q", rec.Header().Get("X-Request-Id"))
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
	base := GuardConfig{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example"}
	if _, err := NewGuard(base); err != nil {
		t.Fatalf("konfigurasi valid ditolak: %v", err)
	}
	var nilStore *fakeGuardStore
	var nilRecorder *fakeRecorder
	bad := []GuardConfig{
		{Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example"},
		{Store: nilStore, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example"},
		{Store: fake, JWTSecret: guardTestSecret, AppOrigin: "https://a.example"},
		{Store: fake, Audit: nilRecorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: "   ", AppOrigin: "https://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: ""},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "bukan-url"},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "ftp://a.example"},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://user:pass@a.example"},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example?x=1"},
		{Store: fake, Audit: recorder, JWTSecret: guardTestSecret, AppOrigin: "https://a.example#frag"},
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
		JWTSecret: guardTestSecret, AppOrigin: "http://localhost:3000/app/ "})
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

// --- Regresi putaran perbaikan Batch 1 ---

func TestGuardCookieAPIKeyRejectedAsSession(t *testing.T) {
	fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	guard, _ := newTestGuard(t, fake)
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	// Token noc_ yang sah di cookie: jalur JWT gagal -> 401 UNAUTHORIZED,
	// tanpa lookup/touch api-key dan tanpa bypass origin (POST tanpa Origin).
	rec := doRequest(handler, http.MethodPost, "/x", map[string]string{
		"Cookie": "noc_token=" + token,
	})
	code, _ := errorCode(t, rec)
	if rec.Code != 401 || code != "UNAUTHORIZED" || called {
		t.Errorf("cookie noc_: status=%d code=%s called=%v, want 401 UNAUTHORIZED", rec.Code, code, called)
	}
	for _, event := range fake.events {
		if event == "lookup-key" || event == "touch" {
			t.Errorf("cookie noc_ tidak boleh masuk jalur api-key: events=%v", fake.events)
		}
	}
	// Kontrol: token yang sama lewat Bearer lolos jalur api-key.
	rec = doRequest(handler, http.MethodPost, "/x", map[string]string{
		"Authorization": "Bearer " + token,
	})
	if rec.Code != 200 || rec.Header().Get("X-Actor") != "api-key:pemilik-1" {
		t.Errorf("Bearer noc_ kontrol: status=%d aktor=%q", rec.Code, rec.Header().Get("X-Actor"))
	}
}

func TestGuardRequestIDSpoofIgnored(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	called := false
	handler := guard.RequireSession()(okHandler(&called))
	seen := map[string]bool{}
	for _, spoof := range []string{"req-uji.1_2", "6f1b2c3d-0000-4000-8000-000000000001", ""} {
		rec := doRequest(handler, http.MethodGet, "/x", map[string]string{
			"Authorization": "Bearer " + sessionJWT("user-1"),
			"X-Request-Id":  spoof,
		})
		got := rec.Header().Get("X-Request-Id")
		if !uuidPattern.MatchString(got) || (spoof != "" && got == spoof) {
			t.Errorf("spoof %q: X-Request-Id = %q, want UUID server", spoof, got)
		}
		if seen[got] {
			t.Errorf("requestId server berulang: %q", got)
		}
		seen[got] = true
	}
}

func TestNewGuardSecretLengthAndOriginNormalization(t *testing.T) {
	fake := adminStore()
	recorder := &fakeRecorder{}
	// JWT_SECRET < 32 karakter ditolak; tepat 32 diterima.
	for _, secret := range []string{"", "pendek", strings.Repeat("a", 31), "  " + strings.Repeat("a", 31) + "  "} {
		if _, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
			JWTSecret: secret, AppOrigin: "https://a.example"}); err == nil {
			t.Errorf("JWT_SECRET %d karakter diterima, want error", len(strings.TrimSpace(secret)))
		}
	}
	if _, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
		JWTSecret: strings.Repeat("a", 32), AppOrigin: "https://a.example"}); err != nil {
		t.Errorf("JWT_SECRET tepat 32 karakter ditolak: %v", err)
	}
	// Normalisasi origin setara new URL().origin.
	cases := map[string]string{
		"HTTPS://EXAMPLE.COM:443/path":    "https://example.com",
		"http://Example.COM:80":           "http://example.com",
		"https://example.com:0443":        "https://example.com",
		"https://example.com:8443":        "https://example.com:8443",
		"http://localhost:08080/app":      "http://localhost:8080",
		"http://[::1]:80":                 "http://[::1]",
		"https://[2001:DB8::1]:443":       "https://[2001:db8::1]",
		"https://example.com:":            "https://example.com",
		"https://noc.example.test:8443/x": "https://noc.example.test:8443",
	}
	for raw, want := range cases {
		guard, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
			JWTSecret: guardTestSecret, AppOrigin: raw})
		if err != nil || guard.appOrigin != want {
			t.Errorf("origin %q = %q, %v; want %q", raw, guard.appOrigin, err, want)
		}
	}
	for _, raw := range []string{
		"https://example.com:99999", "https://example.com:65536",
		"https://example.com:abc", "https://example.com:-1",
	} {
		if _, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
			JWTSecret: guardTestSecret, AppOrigin: raw}); err == nil {
			t.Errorf("origin port invalid %q diterima, want error", raw)
		}
	}
	// Origin ternormalisasi cocok dengan header Origin browser.
	guard, err := NewGuard(GuardConfig{Store: fake, Audit: recorder,
		JWTSecret: guardTestSecret, AppOrigin: "HTTPS://NOC.EXAMPLE.TEST:443/app",
		Now: func() time.Time { return guardTestNow }})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	rec := doRequest(guard.RequireSession()(okHandler(&called)), http.MethodPost, "/x",
		map[string]string{
			"Authorization": "Bearer " + sessionJWT("admin-1"),
			"Origin":        "https://noc.example.test",
		})
	if rec.Code != 200 || !called {
		t.Errorf("POST origin ternormalisasi: status=%d called=%v", rec.Code, called)
	}
}

func TestGuardHandlerCannotTamperGuardHeaders(t *testing.T) {
	guard, _ := newTestGuard(t, adminStore())
	handlers := map[string]http.Handler{
		"timpa sebelum WriteHeader": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Header().Set("X-Request-Id", "palsu")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("ok"))
		}),
		"timpa sesudah WriteHeader": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Header().Set("Cache-Control", "public")
			w.Header().Set("X-Request-Id", "palsu")
			_, _ = w.Write([]byte("ok"))
		}),
		"tidak menulis": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public")
			w.Header().Set("X-Request-Id", "palsu")
		}),
		"flush": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public")
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("ok"))
		}),
	}
	for name, handler := range handlers {
		rec := doRequest(guard.RequireSession()(handler), http.MethodGet, "/x",
			map[string]string{"Authorization": "Bearer " + sessionJWT("user-1")})
		assertGuardHeaders(t, rec)
		if rec.Header().Get("X-Request-Id") == "palsu" {
			t.Errorf("%s: X-Request-Id handler menang", name)
		}
		if result := rec.Result(); result.Header.Get("Cache-Control") != "private, no-store" ||
			!uuidPattern.MatchString(result.Header.Get("X-Request-Id")) {
			t.Errorf("%s: header terkirim = %v", name, result.Header)
		}
	}
}

func TestGuardTouchRevokedBetweenLookupAndTouch(t *testing.T) {
	fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	fake.touchErr = store.ErrNoRows // 0 baris: dicabut di antara lookup dan touch
	guard, _ := newTestGuard(t, fake)
	called := false
	rec := doRequest(guard.RequireSession()(okHandler(&called)), http.MethodPost, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	code, _ := errorCode(t, rec)
	if rec.Code != 401 || code != "INVALID_API_KEY" || called {
		t.Errorf("touch 0 baris: status=%d code=%s called=%v, want 401 INVALID_API_KEY",
			rec.Code, code, called)
	}
}

func TestGuardQueryTimeouts(t *testing.T) {
	// Jalur sesi: lookup user berdeadline ~5 detik.
	fake := adminStore()
	guard, _ := newTestGuard(t, fake)
	called := false
	doRequest(guard.RequireSession()(okHandler(&called)), http.MethodGet, "/x",
		map[string]string{"Authorization": "Bearer " + sessionJWT("user-1")})
	// Jalur api-key: lookup + touch berdeadline ~5 detik.
	keyFake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	keyGuard, _ := newTestGuard(t, keyFake)
	doRequest(keyGuard.RequireSession()(okHandler(&called)), http.MethodPost, "/x",
		map[string]string{"Authorization": "Bearer " + token})
	for name, deadlines := range map[string][]time.Duration{
		"sesi": fake.deadlines, "api-key": keyFake.deadlines,
	} {
		if len(deadlines) == 0 {
			t.Fatalf("%s: tidak ada query tercatat", name)
		}
		for _, d := range deadlines {
			if d <= 4*time.Second || d > guardQueryTimeout {
				t.Errorf("%s: sisa timeout query = %v, want (4s, 5s]", name, d)
			}
		}
	}
	if len(keyFake.deadlines) != 2 {
		t.Errorf("api-key: deadlines=%v, want lookup+touch", keyFake.deadlines)
	}
}
