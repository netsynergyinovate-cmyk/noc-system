package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Fondasi mutasi Go (Batch 1): guard autentikasi/otorisasi untuk endpoint
// mutasi berikutnya. Belum ada rute yang memakainya; Options.Guard hanya
// dikonstruksi di cmd/server agar konfigurasi terbukti valid sejak start.
//
// Urutan pemeriksaan terkunci:
//  1. requestId + Cache-Control pada semua respons;
//  2. autentikasi (Bearer/cookie -> JWT sesi ketat, atau noc_ -> api-key);
//  3. api-key: touch lastUsedAt lalu read-only; sesi: origin untuk method
//     non-aman;
//  4. permission;
//  5. SessionOnly;
//  6. handler.

// GuardStore adalah kebutuhan data guard; *store.GuardStore memenuhinya.
type GuardStore interface {
	LookupSessionUser(ctx context.Context, userID string) (*store.GuardUser, error)
	LookupAPIKey(ctx context.Context, keyHash string) (*store.APIKeyRecord, error)
	TouchAPIKey(ctx context.Context, apiKeyID string, now time.Time) error
}

// GuardConfig mengatur konstruksi Guard.
type GuardConfig struct {
	Store GuardStore
	Audit audit.Recorder
	// JWTSecret adalah JWT_SECRET (sudah di-trim config); kosong = error.
	JWTSecret string
	// AppOrigin adalah BETTER_AUTH_URL mentah; dinormalisasi menjadi
	// scheme://host[:port] di NewGuard. Invalid = error.
	AppOrigin string
	// Logger untuk kegagalan audit gagal-aman; nil = slog.Default().
	Logger *slog.Logger
	// Now adalah jam injeksi (banned, exp, touch); nil = time.Now.
	Now func() time.Time
}

// Guard memeriksa kredensial dan izin sebelum handler mutasi berjalan.
type Guard struct {
	store     GuardStore
	audit     audit.Recorder
	jwtSecret []byte
	appOrigin string
	logger    *slog.Logger
	now       func() time.Time
}

// NewGuard memvalidasi konfigurasi. Error tidak pernah memuat nilai secret
// atau origin.
func NewGuard(cfg GuardConfig) (*Guard, error) {
	if isNil(cfg.Store) {
		return nil, errors.New("guard: store wajib diisi")
	}
	if isNil(cfg.Audit) {
		return nil, errors.New("guard: audit recorder wajib diisi")
	}
	secret := strings.TrimSpace(cfg.JWTSecret)
	if secret == "" {
		return nil, errors.New("guard: JWT_SECRET kosong")
	}
	origin, err := normalizeAppOrigin(cfg.AppOrigin)
	if err != nil {
		return nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Guard{
		store:     cfg.Store,
		audit:     cfg.Audit,
		jwtSecret: []byte(secret),
		appOrigin: origin,
		logger:    logger,
		now:       now,
	}, nil
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// normalizeAppOrigin mengubah BETTER_AUTH_URL menjadi scheme://host[:port].
// Path dibuang; userinfo/query/fragment dan skema selain http/https ditolak.
func normalizeAppOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("guard: BETTER_AUTH_URL bukan origin yang valid")
	}
	return u.Scheme + "://" + u.Host, nil
}

// GuardOption mengatur satu pemakaian RequireSession/RequirePermission.
type GuardOption func(*guardOptions)

type guardOptions struct {
	readsOnly   bool
	sessionOnly bool
}

// ReadsOnly menandai endpoint yang hanya membaca walau method-nya non-aman
// (mis. POST pencarian): API key read tidak ditolak read-only di sini.
// Pemeriksaan origin sesi tetap berlaku. Bawaan mati.
func ReadsOnly() GuardOption {
	return func(o *guardOptions) { o.readsOnly = true }
}

// SessionOnly menolak jalur api-key dengan 403 SESSION_REQUIRED, sesudah
// pemeriksaan permission. Bawaan mati.
func SessionOnly() GuardOption {
	return func(o *guardOptions) { o.sessionOnly = true }
}

// RequireSession mewajibkan aktor terautentikasi tanpa izin khusus.
func (g *Guard) RequireSession(opts ...GuardOption) func(http.Handler) http.Handler {
	return g.wrap(nil, opts)
}

// RequirePermission mewajibkan aktor memegang semua izin yang diminta.
// Daftar kosong atau izin tak dikenal adalah kesalahan pemrograman dan
// panic saat konstruksi middleware, bukan saat permintaan datang.
func (g *Guard) RequirePermission(perms []auth.Permission, opts ...GuardOption) func(http.Handler) http.Handler {
	if len(perms) == 0 {
		panic("httpapi: RequirePermission tanpa permission")
	}
	for _, p := range perms {
		if !auth.ValidPermission(p) {
			panic(fmt.Sprintf("httpapi: permission tidak dikenal %q", string(p)))
		}
	}
	return g.wrap(perms, opts)
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// requestIDFromHeader mengambil X-Request-Id yang berbentuk aman, atau
// membuat UUID baru. Nilai dari klien tidak pernah diteruskan apa adanya
// bila bentuknya di luar pola (mencegah injeksi log/header).
func requestIDFromHeader(r *http.Request) string {
	if id := r.Header.Get("X-Request-Id"); requestIDPattern.MatchString(id) {
		return id
	}
	return newUUID()
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand gagal berarti sistem rusak; UUID nol tetap berbentuk
		// valid dan tidak membocorkan apa pun.
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type guardContextKey int

const (
	actorContextKey guardContextKey = iota
	requestIDContextKey
)

// ActorFromContext mengambil aktor terverifikasi yang dipasang guard.
func ActorFromContext(ctx context.Context) (auth.Actor, bool) {
	actor, ok := ctx.Value(actorContextKey).(auth.Actor)
	return actor, ok
}

// RequestIDFromContext mengambil requestId permintaan ini ("" bila guard
// tidak berjalan).
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDContextKey).(string)
	return id
}

func (g *Guard) wrap(perms []auth.Permission, opts []GuardOption) func(http.Handler) http.Handler {
	var options guardOptions
	for _, opt := range opts {
		opt(&options)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := requestIDFromHeader(r)
			w.Header().Set("X-Request-Id", requestID)
			w.Header().Set("Cache-Control", "private, no-store")
			ctx := context.WithValue(r.Context(), requestIDContextKey, requestID)
			r = r.WithContext(ctx)

			actor, failure := g.authenticate(w, r, options)
			if failure {
				return
			}
			if len(perms) > 0 && !actor.Can(perms...) {
				writeGuardError(w, http.StatusForbidden, "FORBIDDEN",
					"Akun Anda tidak dapat melakukan tindakan ini.")
				return
			}
			if options.sessionOnly && actor.IsAPIKey() {
				writeGuardError(w, http.StatusForbidden, "SESSION_REQUIRED",
					"Tindakan ini harus lewat sesi login.")
				return
			}
			ctx = context.WithValue(r.Context(), actorContextKey, actor)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// authenticate menjalankan langkah kredensial + api-key touch/read-only
// atau origin sesi. Bila gagal, respons error sudah ditulis dan failure
// true.
func (g *Guard) authenticate(w http.ResponseWriter, r *http.Request, options guardOptions) (auth.Actor, bool) {
	token, ok := credentialToken(r)
	if !ok || token == "" {
		writeGuardError(w, http.StatusUnauthorized, "UNAUTHORIZED",
			"Silakan masuk untuk melanjutkan.")
		return auth.Actor{}, true
	}
	if auth.IsAPIKeyToken(token) {
		return g.authenticateAPIKey(w, r, token, options)
	}
	return g.authenticateSession(w, r, token)
}

// credentialToken mengambil token Bearer non-kosong (awalan persis
// "Bearer ", peka kapital; token di-trim) dan mengabaikan cookie
// sepenuhnya. Bearer kosong atau tanpa Bearer jatuh ke cookie noc_token
// yang diparse manual; PathUnescape gagal berarti kredensial tidak valid
// (ok=false), bukan jatuh ke jalur lain.
func credentialToken(r *http.Request) (string, bool) {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")); token != "" {
			return token, true
		}
	}
	for _, part := range strings.Split(r.Header.Get("Cookie"), ";") {
		name, value, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found || name != "noc_token" {
			continue
		}
		token, err := url.PathUnescape(value)
		if err != nil {
			return "", false
		}
		return token, true
	}
	return "", true
}

// authenticateAPIKey: jalur noc_ terminal. Key tidak sah/dicabut/pemilik
// banned/access asing -> 401 INVALID_API_KEY; error database lookup/touch
// -> 500. Touch di-await sebelum pemeriksaan read-only.
func (g *Guard) authenticateAPIKey(w http.ResponseWriter, r *http.Request, token string, options guardOptions) (auth.Actor, bool) {
	rec, err := g.store.LookupAPIKey(r.Context(), auth.HashAPIKey(token))
	if err != nil {
		if errors.Is(err, store.ErrNoRows) {
			writeGuardError(w, http.StatusUnauthorized, "INVALID_API_KEY",
				"API key tidak valid atau sudah dicabut.")
		} else {
			writeGuardInternalError(w)
		}
		return auth.Actor{}, true
	}
	now := g.now()
	if rec.Owner.IsBannedAt(now) || (rec.Access != "read" && rec.Access != "read-write") {
		writeGuardError(w, http.StatusUnauthorized, "INVALID_API_KEY",
			"API key tidak valid atau sudah dicabut.")
		return auth.Actor{}, true
	}
	if rec.LastUsedAt == nil || now.Sub(*rec.LastUsedAt) > 60*time.Second {
		if err := g.store.TouchAPIKey(r.Context(), rec.ID, now); err != nil {
			writeGuardInternalError(w)
			return auth.Actor{}, true
		}
	}
	if rec.Access == "read" && !isSafeMethod(r.Method) && !options.readsOnly {
		writeGuardError(w, http.StatusForbidden, "READ_ONLY_API_KEY",
			"API key ini hanya untuk membaca.")
		return auth.Actor{}, true
	}
	return auth.Actor{
		Type:         auth.ActorAPIKey,
		UserID:       rec.Owner.ID,
		RawRole:      rec.Owner.RawRole,
		APIKeyID:     rec.ID,
		APIKeyAccess: rec.Access,
	}, false
}

// authenticateSession: semua kegagalan jalur JWT menyamar menjadi 401
// UNAUTHORIZED, termasuk error database, user hilang, dan banned.
func (g *Guard) authenticateSession(w http.ResponseWriter, r *http.Request, token string) (auth.Actor, bool) {
	unauthorized := func() (auth.Actor, bool) {
		writeGuardError(w, http.StatusUnauthorized, "UNAUTHORIZED",
			"Silakan masuk untuk melanjutkan.")
		return auth.Actor{}, true
	}
	userID, err := auth.VerifySessionJWT(token, g.jwtSecret, g.now())
	if err != nil {
		return unauthorized()
	}
	user, err := g.store.LookupSessionUser(r.Context(), userID)
	if err != nil || user.IsBannedAt(g.now()) {
		return unauthorized()
	}
	if !isSafeMethod(r.Method) && !g.originAllowed(r) {
		writeGuardError(w, http.StatusForbidden, "FORBIDDEN_ORIGIN",
			"Kirim permintaan ini dari origin aplikasi.")
		return auth.Actor{}, true
	}
	return auth.Actor{
		Type:    auth.ActorSession,
		UserID:  user.ID,
		RawRole: user.RawRole,
	}, false
}

// originAllowed: header Origin harus persis origin aplikasi dan
// Sec-Fetch-Site tidak boleh cross-site. Hanya untuk sesi method non-aman
// (termasuk Bearer JWT); api-key tidak diperiksa origin.
func (g *Guard) originAllowed(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	return r.Header.Get("Origin") == g.appOrigin
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// writeGuardError menulis error bersarang {error:{code,message}} yang sama
// dengan Fase 1, termasuk Cache-Control private, no-store. requestId hanya
// di header respons, tidak di body.
func writeGuardError(w http.ResponseWriter, status int, code, message string) {
	writeFase1Error(w, status, code, message)
}

func writeGuardInternalError(w http.ResponseWriter) {
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Terjadi kesalahan. Silakan coba lagi.")
}
