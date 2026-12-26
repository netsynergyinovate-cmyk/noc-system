package httpapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Fondasi mutasi Go (Batch 1): guard autentikasi/otorisasi untuk endpoint
// mutasi berikutnya. Belum ada rute yang memakainya; Options.Guard hanya
// dikonstruksi di cmd/server agar konfigurasi terbukti valid sejak start.
//
// Komposisi wajib: guard di LUAR, audit di dalam, handler paling dalam:
//
//	guard.RequirePermission(perms)(guard.WithAuditRequired(opts)(handler))
//
// WithAudit/WithAuditRequired yang dipasang di luar guard menolak
// permintaan dengan 500 sebelum handler berjalan (aktor belum ada di
// context), agar mutasi tidak pernah jalan tanpa audit.
//
// Urutan pemeriksaan terkunci:
//  1. requestId (dibuat server) + Cache-Control pada semua respons;
//  2. autentikasi (api-key noc_ HANYA dari Authorization Bearer; JWT sesi
//     ketat dari Bearer atau cookie noc_token);
//  3. api-key: touch lastUsedAt lalu read-only; sesi: origin untuk method
//     non-aman;
//  4. permission;
//  5. SessionOnly;
//  6. handler.

// guardQueryTimeout membatasi tiap query guard (lookup sesi/api-key dan
// touch) agar database lambat tidak menggantung permintaan.
const guardQueryTimeout = 5 * time.Second

// GuardStore adalah kebutuhan data guard; *store.GuardStore memenuhinya.
// TouchAPIKey mengembalikan store.ErrNoRows bila key sudah dicabut di
// antara lookup dan touch (0 baris ter-update).
type GuardStore interface {
	LookupSessionUser(ctx context.Context, userID string) (*store.GuardUser, error)
	LookupAPIKey(ctx context.Context, keyHash string) (*store.APIKeyRecord, error)
	TouchAPIKey(ctx context.Context, apiKeyID string, now time.Time) error
}

// GuardConfig mengatur konstruksi Guard.
type GuardConfig struct {
	Store GuardStore
	Audit audit.Recorder
	// JWTSecret adalah JWT_SECRET (sudah di-trim config); kurang dari 32
	// karakter = error, sama dengan syarat env aplikasi Next.js.
	JWTSecret string
	// AppOrigin adalah BETTER_AUTH_URL mentah; dinormalisasi menjadi
	// origin setara new URL().origin di NewGuard. Invalid = error.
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
	if utf8.RuneCountInString(secret) < 32 {
		return nil, errors.New("guard: JWT_SECRET kurang dari 32 karakter")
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

// normalizeAppOrigin mengubah BETTER_AUTH_URL menjadi origin setara
// new URL().origin di JavaScript: skema dan host huruf kecil, port
// bawaan (443 untuk https, 80 untuk http) dibuang, port lain dinormalisasi
// tanpa nol di depan. Path dibuang; userinfo/query/fragment, skema selain
// http/https, dan port invalid (bukan angka atau > 65535) ditolak.
func normalizeAppOrigin(raw string) (string, error) {
	invalid := errors.New("guard: BETTER_AUTH_URL bukan origin yang valid")
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", invalid
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if (scheme != "http" && scheme != "https") ||
		u.Host == "" || host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", invalid
	}
	origin := scheme + "://"
	if strings.Contains(host, ":") {
		origin += "[" + host + "]" // IPv6
	} else {
		origin += host
	}
	if portText := u.Port(); portText != "" {
		port, err := strconv.Atoi(portText)
		if err != nil || port < 0 || port > 65535 {
			return "", invalid
		}
		isDefault := (scheme == "https" && port == 443) ||
			(scheme == "http" && port == 80)
		if !isDefault {
			origin += ":" + strconv.Itoa(port)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		// "https://host:" — port kosong dibuang new URL() juga. Host tanpa
		// port tetapi berakhiran ":" hanya bentuk ini; IPv6 tanpa port
		// berakhiran "]".
	} else if colon := strings.LastIndex(u.Host, ":"); colon >= 0 &&
		!strings.HasSuffix(u.Host, "]") {
		// Ada ":" port tetapi Port() kosong dan bukan di ujung: bentuk
		// yang tidak ditangkap url.Parse sebagai error di semua kasus.
		return "", invalid
	}
	return origin, nil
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

// newRequestID membuat requestId server (UUID v4). Header X-Request-Id
// dari klien TIDAK pernah dipakai, untuk header respons maupun audit:
// klien tidak boleh menentukan identitas jejak permintaannya sendiri.
func newRequestID() string {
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

// guardHeaderWriter mengunci header guard pada jalur pass-through:
// Cache-Control private, no-store dan X-Request-Id server dipasang ulang
// tepat sebelum header diteruskan (WriteHeader 1xx maupun final, Write,
// Flush, Hijack), jadi handler yang menimpanya tetap kalah. Header lain
// handler diteruskan apa adanya, termasuk kemampuan Flusher/Hijacker
// lewat ResponseController/Unwrap.
type guardHeaderWriter struct {
	http.ResponseWriter
	requestID     string
	wroteInformal bool
	wroteFinal    bool
}

func (w *guardHeaderWriter) forceHeaders() {
	header := w.ResponseWriter.Header()
	header.Set("Cache-Control", "private, no-store")
	header.Set("X-Request-Id", w.requestID)
}

func (w *guardHeaderWriter) WriteHeader(status int) {
	w.forceHeaders()
	if isInformational(status) {
		if !w.wroteFinal {
			w.wroteInformal = true
		}
	} else {
		w.wroteFinal = true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *guardHeaderWriter) Write(p []byte) (int, error) {
	w.forceHeaders()
	// Write tanpa status final mengirim 200 implisit.
	w.wroteFinal = true
	return w.ResponseWriter.Write(p)
}

func (w *guardHeaderWriter) Flush() {
	w.forceHeaders()
	if w.wroteInformal && !w.wroteFinal {
		// Baru status informal (1xx) yang terkirim: mendelegasikan Flush
		// ke server nyata mengirim 200 implisit final, sehingga
		// WriteHeader final handler sesudahnya superfluous dan status
		// klien menyimpang dari status yang dicatat audit. Cukup kunci
		// header guard; status final masih boleh datang sesudahnya.
		return
	}
	// Flush tanpa status apa pun mengirim 200 implisit final; sesudah
	// final ia mendorong body yang sudah tertulis.
	w.wroteFinal = true
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *guardHeaderWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.forceHeaders()
	w.wroteFinal = true
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *guardHeaderWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (g *Guard) wrap(perms []auth.Permission, opts []GuardOption) func(http.Handler) http.Handler {
	var options guardOptions
	for _, opt := range opts {
		opt(&options)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := newRequestID()
			locked := &guardHeaderWriter{ResponseWriter: w, requestID: requestID}
			locked.forceHeaders()
			ctx := context.WithValue(r.Context(), requestIDContextKey, requestID)
			r = r.WithContext(ctx)

			actor, failure := g.authenticate(locked, r, options)
			if failure {
				return
			}
			if len(perms) > 0 && !actor.Can(perms...) {
				writeGuardError(locked, http.StatusForbidden, "FORBIDDEN",
					"Akun Anda tidak dapat melakukan tindakan ini.")
				return
			}
			if options.sessionOnly && actor.IsAPIKey() {
				writeGuardError(locked, http.StatusForbidden, "SESSION_REQUIRED",
					"Tindakan ini harus lewat sesi login.")
				return
			}
			ctx = context.WithValue(r.Context(), actorContextKey, actor)
			next.ServeHTTP(locked, r.WithContext(ctx))
			// Handler yang tidak menulis apa pun (implicit 200) atau yang
			// mengubah header sesudah WriteHeader: nilai guard tetap yang
			// tercatat. Di kawat, forceHeaders saat WriteHeader yang menang.
			locked.forceHeaders()
		})
	}
}

// credentialSource menandai dari mana token datang. Sumber menentukan
// jalur: api-key noc_ hanya sah dari Authorization Bearer.
type credentialSource int

const (
	credentialNone credentialSource = iota
	credentialBearer
	credentialCookie
)

// authenticate menjalankan langkah kredensial + api-key touch/read-only
// atau origin sesi. Bila gagal, respons error sudah ditulis dan failure
// true.
func (g *Guard) authenticate(w http.ResponseWriter, r *http.Request, options guardOptions) (auth.Actor, bool) {
	token, source, ok := credentialToken(r)
	if !ok || token == "" {
		writeGuardError(w, http.StatusUnauthorized, "UNAUTHORIZED",
			"Sign in to continue.")
		return auth.Actor{}, true
	}
	// Api-key HANYA dari Authorization Bearer. Token noc_ di cookie
	// noc_token masuk jalur JWT sesi dan gagal di sana (401 UNAUTHORIZED);
	// ia tidak pernah mendapat jalur api-key maupun bypass origin.
	if source == credentialBearer && auth.IsAPIKeyToken(token) {
		return g.authenticateAPIKey(w, r, token, options)
	}
	return g.authenticateSession(w, r, token)
}

// credentialToken mengambil token Bearer non-kosong (awalan persis
// "Bearer ", peka kapital; token di-trim) beserta sumbernya, dan
// mengabaikan cookie sepenuhnya bila Bearer ada. Bearer kosong atau tanpa
// Bearer jatuh ke cookie noc_token yang diparse manual; PathUnescape gagal
// berarti kredensial tidak valid (ok=false), bukan jatuh ke jalur lain.
func credentialToken(r *http.Request) (string, credentialSource, bool) {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")); token != "" {
			return token, credentialBearer, true
		}
	}
	for _, part := range strings.Split(r.Header.Get("Cookie"), ";") {
		name, value, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found || name != "noc_token" {
			continue
		}
		token, err := url.PathUnescape(value)
		if err != nil {
			return "", credentialCookie, false
		}
		return token, credentialCookie, true
	}
	return "", credentialNone, true
}

// queryContext memberi timeout pendek pada satu query guard.
func queryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, guardQueryTimeout)
}

// authenticateAPIKey: jalur noc_ terminal (hanya Bearer). Key tidak
// sah/dicabut/pemilik banned/access asing -> 401 INVALID_API_KEY; error
// database lookup/touch -> 500, kecuali touch 0 baris (key dicabut di
// antara lookup dan touch) -> 401 INVALID_API_KEY. Touch di-await sebelum
// pemeriksaan read-only.
func (g *Guard) authenticateAPIKey(w http.ResponseWriter, r *http.Request, token string, options guardOptions) (auth.Actor, bool) {
	invalidKey := func() (auth.Actor, bool) {
		writeGuardError(w, http.StatusUnauthorized, "INVALID_API_KEY",
			"API key tidak valid atau sudah dicabut.")
		return auth.Actor{}, true
	}
	ctx, cancel := queryContext(r.Context())
	rec, err := g.store.LookupAPIKey(ctx, auth.HashAPIKey(token))
	cancel()
	if err != nil {
		if errors.Is(err, store.ErrNoRows) {
			return invalidKey()
		}
		writeGuardInternalError(w)
		return auth.Actor{}, true
	}
	now := g.now()
	if rec.Owner.IsBannedAt(now) || (rec.Access != "read" && rec.Access != "read-write") {
		return invalidKey()
	}
	if rec.LastUsedAt == nil || now.Sub(*rec.LastUsedAt) > 60*time.Second {
		ctx, cancel := queryContext(r.Context())
		err := g.store.TouchAPIKey(ctx, rec.ID, now)
		cancel()
		if err != nil {
			if errors.Is(err, store.ErrNoRows) {
				// Dicabut di antara lookup dan touch.
				return invalidKey()
			}
			writeGuardInternalError(w)
			return auth.Actor{}, true
		}
	}
	if rec.Access == "read" && !isSafeMethod(r.Method) && !options.readsOnly {
		writeGuardError(w, http.StatusForbidden, "READ_ONLY_API_KEY",
			"This API key is read-only.")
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
			"Sign in to continue.")
		return auth.Actor{}, true
	}
	userID, subject, err := auth.VerifySessionJWTWithSubject(token, g.jwtSecret, g.now())
	if err != nil {
		return unauthorized()
	}
	ctx, cancel := queryContext(r.Context())
	user, err := g.store.LookupSessionUser(ctx, userID)
	cancel()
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
		Subject: subject,
	}, false
}

// originAllowed: header Origin harus persis origin aplikasi (yang sudah
// dinormalisasi setara new URL().origin) dan Sec-Fetch-Site tidak boleh
// cross-site. Hanya untuk sesi method non-aman (termasuk Bearer JWT);
// api-key Bearer tidak diperiksa origin.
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
