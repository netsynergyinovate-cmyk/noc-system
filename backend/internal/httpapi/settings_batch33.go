package httpapi

// Batch 33 settings/api-keys/realtime-ticket 9
// endpoint-method (sisa 55->46/370): settings mode/
// role/users-overview GET + users/role+users/delete
// POST, api-keys GET/POST + api-keys/{id} DELETE,
// realtime/ticket POST. Flag Next 5 grup app-saja
// literal "1" (pola menang atas usulan explorer 4
// grup): GO_SETTINGS_READ -> GO_REALTIME_TICKET ->
// GO_API_KEYS_READ -> GO_SETTINGS_WRITE ->
// GO_API_KEYS_WRITE terakhir. Backend tidak membaca
// flag; rute selalu terdaftar pola batch sebelumnya
// (Q port 8090).
//
// Paritas legacy persis: guard sesi-saja 6 (settings 5
// + ticket; api-key read-write kuasa sebatas owner
// termasuk ubah peran/hapus user/cetak tiket, read
// ditolak mutasi), apiKey:manage + session-only 3
// api-keys (api-key 403 SESSION_REQUIRED sesudah
// permission); cek peran DB settings-tulis
// superadmin/developer di handler SEBELUM body (admin
// ditolak); validator manual longgar settings vs zod
// strict api-keys 422+details; audit HANYA api-keys
// POST/DELETE fail-open WithAudit (2/9), nol audit
// 7 lain termasuk ubah peran/hapus user/tiket (Q);
// kunci noc_+32 byte acak base64url tampil sekali,
// simpan SHA-256+prefix 12; tiket IssueWithPerms
// existing HMAC TTL 60, perms alert:handle/
// capture:run dari peran DB asli, secret absen 503
// sebelum perms, body tiket dibuang tanpa cap
// (discard-body proxy + handler tidak membaca);
// Host browser diteruskan proxy untuk mode lewat
// header yang ditimpa proxy (fetch menimpa Host);
// BACKEND_URL
// turunan wsUrl/apiUrl. Cap 16 KiB POST berbody
// (settings-tulis + api-keys POST) deviasi tercatat
// dari legacy nol cap; timeout proxy 30 dtk semua
// grup (ctx Go 25). Log hanya templat path + kelas
// error: email/nama/userId/nilai+hash+prefix kunci/
// token tiket/secret/body tidak masuk log.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/idna"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

const batch33BodyCap = 16 << 10

type Batch33Store interface {
	ModeCounts33(ctx context.Context) (bool, int64, int64, int64)
	SelfUser33(ctx context.Context, id string) (string, string, *string, bool, error)
	Overview33(ctx context.Context) ([]store.SettingsUser33, error)
	CallerRole33(ctx context.Context, id string) (*string, bool, error)
	TargetUser33(ctx context.Context, id string) (string, *string, bool, error)
	SuperadminCount33(ctx context.Context) (int, error)
	UpdateUserRole33(ctx context.Context, id, role string) (string, string, bool, error)
	DeleteUser33(ctx context.Context, id string) error
	ListAPIKeys33(ctx context.Context) ([]store.APIKey33, error)
	CreateAPIKey33(ctx context.Context, ownerID, name, access, prefix, keyHash string) (store.APIKey33, error)
	RevokeAPIKey33(ctx context.Context, id string) (bool, error)
}

type batch33API struct {
	store  Batch33Store
	tokens *auth.Tokens // nil = REALTIME_TOKEN_SECRET absen -> 503
	env    func(string) string
	logger *slog.Logger
	now    func() time.Time
}

func registerBatch33(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch33API{
		store: opts.Batch33, tokens: opts.Batch33Tokens,
		env: env, logger: batch2Logger(opts), now: batch2Now(opts),
	}
	session := opts.Guard.RequireSession()
	manage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermAPIKeyManage}, SessionOnly())
	mux.Handle("GET /api/settings/mode", session(http.HandlerFunc(api.mode)))
	mux.Handle("/api/settings/mode", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/settings/role", session(http.HandlerFunc(api.role)))
	mux.Handle("/api/settings/role", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/settings/users/overview",
		session(http.HandlerFunc(api.overview)))
	mux.Handle("/api/settings/users/overview", methodNotAllowed("GET, HEAD"))
	mux.Handle("POST /api/settings/users/role",
		session(http.HandlerFunc(api.setRole)))
	mux.Handle("/api/settings/users/role", methodNotAllowed("POST"))
	mux.Handle("POST /api/settings/users/delete",
		session(http.HandlerFunc(api.deleteUser)))
	mux.Handle("/api/settings/users/delete", methodNotAllowed("POST"))
	mux.Handle("GET /api/api-keys", manage(http.HandlerFunc(api.listKeys)))
	mux.Handle("POST /api/api-keys", manage(opts.Guard.WithAudit(AuditOptions{
		Action: "api-key-created", Target: "/api/api-keys",
	})(http.HandlerFunc(api.createKey))))
	mux.Handle("/api/api-keys", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("DELETE /api/api-keys/{id}", manage(opts.Guard.WithAudit(
		AuditOptions{Action: "api-key-revoked"},
	)(http.HandlerFunc(api.revokeKey))))
	mux.Handle("/api/api-keys/{id}", methodNotAllowed("DELETE"))
	mux.Handle("POST /api/realtime/ticket",
		session(http.HandlerFunc(api.ticket)))
	mux.Handle("/api/realtime/ticket", methodNotAllowed("POST"))
}

func (api *batch33API) logErr(template string, err error) {
	api.logger.Error("batch33 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch33API) ctx25(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

// write500_33 = 500 generik wrapper legacy persis.
func write500_33(w http.ResponseWriter) {
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func actor33(r *http.Request) auth.Actor {
	actor, _ := ActorFromContext(r.Context())
	return actor
}

// roleNames33 meniru roleNames legacy: (role||"user")
// .split(",") tanpa trim, peka kapital.
func roleNames33(role *string) []string {
	raw := "user"
	if role != nil && *role != "" {
		raw = *role
	}
	return strings.Split(raw, ",")
}

func hasRole33(role *string, name string) bool {
	for _, n := range roleNames33(role) {
		if n == name {
			return true
		}
	}
	return false
}

// --- settings/mode GET ---

// detectEnv33 meniru detectEnvironment legacy persis,
// termasuk deteksi localhost longgar (substring
// localhost, akhiran .local, IPv6 kurung tak terparse).
func detectEnv33(hostHeader, authURL string) (env string, isLocal bool, host string) {
	raw := hostHeader
	if raw == "" {
		raw = authURL
	}
	if raw == "" {
		raw = "localhost:3000"
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") {
		raw = raw[len("https://"):]
	} else if strings.HasPrefix(lower, "http://") {
		raw = raw[len("http://"):]
	}
	host = strings.ToLower(strings.Split(strings.Split(raw, "/")[0], ":")[0])
	isLocal = host == "localhost" || host == "127.0.0.1" ||
		host == "::1" || host == "0.0.0.0" ||
		strings.HasSuffix(host, ".local") ||
		strings.Contains(host, "localhost")
	if isLocal {
		return "local", true, host
	}
	return "server", false, host
}

func (api *batch33API) mode(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	connected, routers, olts, alerts := api.store.ModeCounts33(ctx)
	// Host asli browser diteruskan proxy sisipan (fetch
	// menimpa header Host ke alamat backend internal);
	// panggilan langsung ke backend jatuh ke r.Host,
	// sama-sama dikendalikan pemanggil persis legacy.
	hostHeader := r.Header.Get("X-Go-Original-Host")
	if hostHeader == "" {
		hostHeader = r.Host
	}
	envName, isLocal, host := detectEnv33(hostHeader, api.env("BETTER_AUTH_URL"))
	label := "Server (Remote / VPS)"
	description := "Aplikasi sedang berjalan di server remote (hosting / cloud VPS, bukan localhost)."
	if isLocal {
		label = "Local (localhost)"
		description = "Aplikasi sedang berjalan di komputer lokal (localhost / 127.0.0.1)."
	}
	destination := "Database Disconnected"
	if connected {
		destination = "PostgreSQL Active Database"
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("databaseConnected", connected).
		Set("databaseDestination", destination).
		Set("environmentInfo", store.NewObj().
			Set("environment", envName).
			Set("isLocalhost", isLocal).
			Set("host", host).
			Set("label", label).
			Set("description", description)).
		Set("dbStats", store.NewObj().
			Set("routers", routers).
			Set("olts", olts).
			Set("alerts", alerts)).
		Set("checkedAt", isoTime(api.now()))})
}

// --- settings/role GET ---

func (api *batch33API) role(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	actor := actor33(r)
	name, email, role, found, err := api.store.SelfUser33(ctx, actor.UserID)
	if err != nil {
		api.logErr("/api/settings/role", err)
		write500_33(w)
		return
	}
	roleOut := "user"
	if found && role != nil {
		roleOut = *role
	}
	var nameOut any = name
	if !found {
		// Baris hilang di antara guard dan handler: legacy
		// email/nama dari sesi (baca DB getSession lebih
		// awal); aktor guard tidak membawanya (deviasi
		// balapan tercatat).
		nameOut, email = "", ""
	} else if name == "" {
		// Persis legacy: sesi row.name||claims.sub||"User"
		// (sub apa adanya), api-key nama owner mentah "".
		if actor.IsAPIKey() {
			nameOut = ""
		} else if actor.Subject != nil && actor.Subject != "" &&
			actor.Subject != false && actor.Subject != float64(0) {
			nameOut = actor.Subject
		} else {
			nameOut = "User"
		}
	}
	names := roleNames33(role)
	contains := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	isSuper := contains("superadmin")
	isDev := contains("developer")
	isAdmin := isSuper || contains("admin")
	isUser := !isSuper && !contains("admin") && !isDev
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("userId", actor.UserID).
		Set("email", email).
		Set("name", nameOut).
		Set("role", roleOut).
		Set("isSuperAdmin", isSuper).
		Set("isDeveloper", isDev).
		Set("isAdmin", isAdmin).
		Set("isUser", isUser)})
}

// --- settings/users/overview GET ---

func (api *batch33API) overview(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	users, err := api.store.Overview33(ctx)
	if err != nil {
		api.logErr("/api/settings/users/overview", err)
		write500_33(w)
		return
	}
	data := make([]any, 0, len(users))
	for _, u := range users {
		role := "user"
		if u.Role != nil {
			role = *u.Role
		}
		data = append(data, store.NewObj().
			Set("id", u.ID).
			Set("name", u.Name).
			Set("email", u.Email).
			Set("role", role).
			Set("providers", u.Providers).
			Set("createdAt", isoTime(u.CreatedAt)))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{data})
}

// --- body JSON berurutan (readJson + validator) ---

// jObj mempertahankan urutan kunci objek JSON (kunci
// duplikat: posisi pertama, nilai terakhir, persis JS)
// untuk pesan unrecognized-keys zod.
type jObj struct {
	keys []string
	vals map[string]any
}

func (o *jObj) get(key string) (any, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func decodeJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := &jObj{vals: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				val, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				if _, ok := obj.vals[key]; !ok {
					obj.keys = append(obj.keys, key)
				}
				obj.vals[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("delim tak terduga")
	default:
		return tok, nil // string/float64/bool/nil
	}
}

// readJSON33 meniru readJson legacy (415/400) + cap
// 16 KiB deviasi tercatat (413 bentuk error bersarang).
// ok=false berarti respons error sudah ditulis.
func readJSON33(w http.ResponseWriter, r *http.Request) (any, bool) {
	ct := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct != "application/json" {
		writeGuardError(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, batch33BodyCap+1))
	if err != nil {
		writeGuardError(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, false
	}
	if len(raw) > batch33BodyCap {
		writeGuardError(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	// request.json() legacy menelan BOM UTF-8 di awal.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(raw))
	val, err := decodeJSONValue(dec)
	if err != nil {
		writeGuardError(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, false
	}
	// Sisa non-spasi sesudah nilai = JSON rusak (request.json).
	if _, err := dec.Token(); err != io.EOF {
		writeGuardError(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, false
	}
	return val, true
}

func bodyField33(body any, key string) (any, bool) {
	obj, ok := body.(*jObj)
	if !ok {
		return nil, false
	}
	return obj.get(key)
}

// --- settings/users/role + delete POST ---

var previewableRoles33 = []string{"superadmin", "admin", "developer", "user"}

var roleLabels33 = map[string]string{
	"superadmin": "Super Admin",
	"admin":      "Admin",
	"developer":  "Developer",
	"user":       "Petugas",
}

// callerPrivileged33: cek peran DB pemanggil sebelum
// body dibaca persis legacy. ok=false = respons tertulis.
func (api *batch33API) callerPrivileged33(w http.ResponseWriter,
	ctx context.Context, actor auth.Actor, template, forbidden string) bool {
	role, _, err := api.store.CallerRole33(ctx, actor.UserID)
	if err != nil {
		api.logErr(template, err)
		write500_33(w)
		return false
	}
	if !hasRole33(role, "superadmin") && !hasRole33(role, "developer") {
		writeGuardError(w, http.StatusForbidden, "FORBIDDEN", forbidden)
		return false
	}
	return true
}

func userIDField33(w http.ResponseWriter, body any) (string, bool) {
	v, _ := bodyField33(body, "userId")
	id, isStr := v.(string)
	if !isStr || id == "" {
		writeGuardError(w, http.StatusBadRequest, "BAD_REQUEST",
			"userId wajib diisi.")
		return "", false
	}
	return id, true
}

func (api *batch33API) setRole(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	actor := actor33(r)
	if !api.callerPrivileged33(w, ctx, actor, "/api/settings/users/role",
		"Hanya akun Super Admin dan Developer yang berwenang mengubah peran pengguna.") {
		return
	}
	body, ok := readJSON33(w, r)
	if !ok {
		return
	}
	userID, ok := userIDField33(w, body)
	if !ok {
		return
	}
	roleVal, _ := bodyField33(body, "role")
	targetRole, isStr := roleVal.(string)
	previewable := false
	if isStr {
		for _, p := range previewableRoles33 {
			if targetRole == p {
				previewable = true
			}
		}
	}
	if !previewable {
		writeGuardError(w, http.StatusBadRequest, "BAD_REQUEST",
			"Role harus salah satu dari: "+
				strings.Join(previewableRoles33, ", ")+".")
		return
	}
	_, currentRole, found, err := api.store.TargetUser33(ctx, userID)
	if err != nil {
		api.logErr("/api/settings/users/role", err)
		write500_33(w)
		return
	}
	if !found {
		writeGuardError(w, http.StatusNotFound, "NOT_FOUND",
			"Pengguna tidak ditemukan.")
		return
	}
	if hasRole33(currentRole, "superadmin") && targetRole != "superadmin" {
		count, err := api.store.SuperadminCount33(ctx)
		if err != nil {
			api.logErr("/api/settings/users/role", err)
			write500_33(w)
			return
		}
		if count <= 1 {
			writeGuardError(w, http.StatusBadRequest, "BAD_REQUEST",
				"Tidak dapat menurunkan peran Super Admin terakhir di sistem.")
			return
		}
	}
	name, email, updated, err := api.store.UpdateUserRole33(ctx, userID, targetRole)
	if err != nil || !updated {
		// Target hilang di antara cek dan update: legacy
		// updated.email melempar -> 500 tanpa perubahan.
		if err != nil {
			api.logErr("/api/settings/users/role", err)
		}
		write500_33(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("success", true).
		Set("data", store.NewObj().
			Set("id", userID).
			Set("name", name).
			Set("email", email).
			Set("role", targetRole)).
		Set("message", "Peran untuk "+email+
			" berhasil diubah menjadi "+roleLabels33[targetRole]+"."))
}

func (api *batch33API) deleteUser(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	actor := actor33(r)
	if !api.callerPrivileged33(w, ctx, actor, "/api/settings/users/delete",
		"Hanya akun Super Admin dan Developer yang berwenang menghapus akun pengguna.") {
		return
	}
	body, ok := readJSON33(w, r)
	if !ok {
		return
	}
	userID, ok := userIDField33(w, body)
	if !ok {
		return
	}
	if userID == actor.UserID {
		writeGuardError(w, http.StatusBadRequest, "BAD_REQUEST",
			"Tidak dapat menghapus akun Anda sendiri yang sedang aktif digunakan.")
		return
	}
	email, currentRole, found, err := api.store.TargetUser33(ctx, userID)
	if err != nil {
		api.logErr("/api/settings/users/delete", err)
		write500_33(w)
		return
	}
	if !found {
		writeGuardError(w, http.StatusNotFound, "NOT_FOUND",
			"Pengguna tidak ditemukan.")
		return
	}
	if hasRole33(currentRole, "superadmin") {
		count, err := api.store.SuperadminCount33(ctx)
		if err != nil {
			api.logErr("/api/settings/users/delete", err)
			write500_33(w)
			return
		}
		if count <= 1 {
			writeGuardError(w, http.StatusBadRequest, "BAD_REQUEST",
				"Tidak dapat menghapus Super Admin terakhir di sistem.")
			return
		}
	}
	if err := api.store.DeleteUser33(ctx, userID); err != nil {
		api.logErr("/api/settings/users/delete", err)
		write500_33(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("success", true).
		Set("message", "Akun "+email+" berhasil dihapus dari sistem."))
}

// --- api-keys ---

func apiKeyObj33(k store.APIKey33, withOwner bool) *store.Obj {
	var lastUsed, revoked any
	if k.LastUsedAt != nil {
		lastUsed = isoTime(*k.LastUsedAt)
	}
	if k.RevokedAt != nil {
		revoked = isoTime(*k.RevokedAt)
	}
	obj := store.NewObj().
		Set("id", k.ID).
		Set("name", k.Name).
		Set("prefix", k.Prefix).
		Set("access", k.Access).
		Set("lastUsedAt", lastUsed).
		Set("revokedAt", revoked).
		Set("createdAt", isoTime(k.CreatedAt))
	if withOwner {
		obj.Set("ownerEmail", k.OwnerEmail)
	}
	return obj
}

func (api *batch33API) listKeys(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	keys, err := api.store.ListAPIKeys33(ctx)
	if err != nil {
		api.logErr("/api/api-keys", err)
		write500_33(w)
		return
	}
	data := make([]any, 0, len(keys))
	for _, k := range keys {
		data = append(data, apiKeyObj33(k, true))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{data})
}

// jsTrim33 meniru String.prototype.trim (WhiteSpace +
// LineTerminator ECMAScript, termasuk U+FEFF).
func jsTrim33(s string) string {
	return strings.Trim(s, " \t\n\v\f\r\u00a0\u1680"+
		"\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a"+
		"\u2028\u2029\u202f\u205f\u3000\ufeff")
}

func zodType33(v any, present bool) string {
	if !present {
		return "undefined"
	}
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	default:
		return "object"
	}
}

type zodIssue33 struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func writeZod33(w http.ResponseWriter, issues []zodIssue33) {
	writeFase1JSON(w, http.StatusUnprocessableEntity, store.NewObj().
		Set("error", store.NewObj().
			Set("code", "VALIDATION_ERROR").
			Set("message", "Check the supplied fields.").
			Set("details", issues)))
}

// isJSArrayIndex33: kunci indeks array kanonik JS
// ("0".."4294967294", tanpa nol di depan).
func isJSArrayIndex33(k string) bool {
	if k == "" || len(k) > 10 {
		return false
	}
	if len(k) > 1 && k[0] == '0' {
		return false
	}
	for _, c := range k {
		if c < '0' || c > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 4294967295
}

// validateCreateKey33 meniru createApiKeySchema zod
// strict persis (pesan zod 4.5.4 pohon, urutan issue
// name -> access -> unrecognized, panjang code point
// sesudah trim JS, default access read).
func validateCreateKey33(body any) (name, access string, issues []zodIssue33) {
	obj, isObj := body.(*jObj)
	if !isObj {
		return "", "", []zodIssue33{{Field: "", Message: fmt.Sprintf(
			"Invalid input: expected object, received %s",
			zodType33(body, true))}}
	}
	access = "read"
	nameVal, namePresent := obj.get("name")
	if s, isStr := nameVal.(string); isStr && namePresent {
		trimmed := jsTrim33(s)
		n := utf8.RuneCountInString(trimmed)
		switch {
		case n < 1:
			issues = append(issues, zodIssue33{"name",
				"Too small: expected string to have >=1 characters"})
		case n > 80:
			issues = append(issues, zodIssue33{"name",
				"Too big: expected string to have <=80 characters"})
		default:
			name = trimmed
		}
	} else {
		issues = append(issues, zodIssue33{"name", fmt.Sprintf(
			"Invalid input: expected string, received %s",
			zodType33(nameVal, namePresent))})
		if arr, isArr := nameVal.([]any); isArr && namePresent {
			switch {
			case len(arr) < 1:
				issues = append(issues, zodIssue33{"name",
					"Too small: expected array to have >=1 items"})
			case len(arr) > 80:
				issues = append(issues, zodIssue33{"name",
					"Too big: expected array to have <=80 items"})
			}
		}
	}
	if accessVal, present := obj.get("access"); present {
		if s, isStr := accessVal.(string); isStr &&
			(s == "read" || s == "read-write") {
			access = s
		} else {
			issues = append(issues, zodIssue33{"access",
				`Invalid option: expected one of "read"|"read-write"`})
		}
	}
	// Urutan kunci own-property JS/zod: indeks array
	// kanonik (0..2^32-2) naik lebih dulu, sisanya
	// urutan sisipan.
	var idxKeys []string
	var extra []string
	for _, k := range obj.keys {
		if k == "name" || k == "access" {
			continue
		}
		if isJSArrayIndex33(k) {
			idxKeys = append(idxKeys, k)
		} else {
			extra = append(extra, k)
		}
	}
	sort.Slice(idxKeys, func(i, j int) bool {
		a, _ := strconv.ParseUint(idxKeys[i], 10, 64)
		b, _ := strconv.ParseUint(idxKeys[j], 10, 64)
		return a < b
	})
	ordered := append(idxKeys, extra...)
	extra = extra[:0]
	for _, k := range ordered {
		quoted, _ := json.Marshal(k)
		extra = append(extra, string(quoted))
	}
	if len(extra) == 1 {
		issues = append(issues, zodIssue33{"",
			"Unrecognized key: " + extra[0]})
	} else if len(extra) > 1 {
		issues = append(issues, zodIssue33{"",
			"Unrecognized keys: " + strings.Join(extra, ", ")})
	}
	return name, access, issues
}

func (api *batch33API) createKey(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	body, ok := readJSON33(w, r)
	if !ok {
		return
	}
	name, access, issues := validateCreateKey33(body)
	if len(issues) > 0 {
		writeZod33(w, issues)
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		api.logErr("/api/api-keys", err)
		write500_33(w)
		return
	}
	key := "noc_" + base64.RawURLEncoding.EncodeToString(raw[:])
	created, err := api.store.CreateAPIKey33(ctx, actor33(r).UserID,
		name, access, key[:12], auth.HashAPIKey(key))
	if err != nil {
		api.logErr("/api/api-keys", err)
		write500_33(w)
		return
	}
	// Plaintext hanya di respons 201 ini sekali; audit
	// WithAudit fail-open mencatat sesudahnya tanpa
	// nama/access/prefix/nilai kunci.
	w.Header().Set("Location", "/api/api-keys/"+created.ID)
	writeFase1JSON(w, http.StatusCreated, struct {
		Data any `json:"data"`
	}{apiKeyObj33(created, false).Set("key", key)})
}

// uuidZod33 meniru z.string().uuid() zod 4: versi
// 1-8/nil/max (max huruf kecil saja), varian 8/9/a/b,
// heksadesimal peka-bentuk.
var uuidZod33 = regexp.MustCompile(
	`^(?:[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

func (api *batch33API) revokeKey(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	id := r.PathValue("id")
	if !uuidZod33.MatchString(id) {
		writeZod33(w, []zodIssue33{{Field: "", Message: "Invalid UUID"}})
		return
	}
	revoked, err := api.store.RevokeAPIKey33(ctx, id)
	if err != nil {
		api.logErr("/api/api-keys/{id}", err)
		write500_33(w)
		return
	}
	if !revoked {
		writeGuardError(w, http.StatusNotFound, "NOT_FOUND",
			"API key not found or already revoked.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNoContent)
}

// --- realtime/ticket POST ---

// backendURLs33 meniru turunan BACKEND_URL legacy:
// wsUrl path /ws skema ws/wss, apiUrl origin (port
// bawaan terbuang, host huruf kecil persis new URL).
func backendURLs33(raw string) (wsURL, apiURL string, err error) {
	if raw == "" {
		raw = "http://localhost:8080" // bawaan env.ts app
	}
	u, err := url.Parse(raw)
	// Persis refine env app: origin http/https tanpa
	// userinfo/path/query/fragment; bentuk longgar
	// ditolak, bukan dibuang diam-diam (m6/Q6).
	if err != nil || u.Host == "" ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" {
		return "", "", fmt.Errorf("BACKEND_URL tidak sah")
	}
	host := strings.ToLower(u.Hostname())
	if !strings.Contains(host, ":") {
		ascii, idnaErr := idna.Lookup.ToASCII(host)
		if idnaErr != nil || ascii == "" {
			return "", "", fmt.Errorf("BACKEND_URL tidak sah")
		}
		host = ascii
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	isDefault := (u.Scheme == "https" && port == "443") ||
		(u.Scheme == "http" && port == "80")
	authority := host
	if port != "" && !isDefault {
		n, convErr := strconv.Atoi(port)
		if convErr != nil || n < 0 || n > 65535 {
			return "", "", fmt.Errorf("BACKEND_URL tidak sah")
		}
		authority = host + ":" + strconv.Itoa(n)
	}
	wsScheme := "ws"
	if u.Scheme == "https" {
		wsScheme = "wss"
	}
	return wsScheme + "://" + authority + "/ws",
		u.Scheme + "://" + authority, nil
}

func (api *batch33API) ticket(w http.ResponseWriter, r *http.Request) {
	// Body tidak dibaca sama sekali persis legacy
	// (discard-body di proxy; handler mengabaikannya).
	ctx, cancel := api.ctx25(r)
	defer cancel()
	if api.tokens == nil {
		writeGuardError(w, http.StatusServiceUnavailable,
			"REALTIME_NOT_CONFIGURED",
			"Realtime is not configured. Run npm run setup, then restart.")
		return
	}
	actor := actor33(r)
	// Perms dari peran DB asli; gagal/role null/absen =
	// izin tidak dimasukkan, tiket tetap terbit
	// (fail-closed per izin persis hasPermission).
	role, found, err := api.store.CallerRole33(ctx, actor.UserID)
	var perms []string
	if err == nil && found && role != nil {
		names := strings.Split(*role, ",")
		can := func(perm auth.Permission) bool {
			for _, n := range names {
				if auth.RoleCan(n, perm) {
					return true
				}
			}
			return false
		}
		if can(auth.PermAlertHandle) {
			perms = append(perms, "alert:handle")
		}
		if can(auth.PermSystemManage) {
			perms = append(perms, "capture:run")
		}
	}
	now := api.now()
	token, err := api.tokens.IssueWithPerms(actor.UserID, perms,
		now, 60*time.Second)
	if err != nil {
		api.logErr("/api/realtime/ticket", err)
		write500_33(w)
		return
	}
	wsURL, apiURL, err := backendURLs33(api.env("BACKEND_URL"))
	if err != nil {
		api.logErr("/api/realtime/ticket", err)
		write500_33(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("token", token).
		Set("expiresAt", now.Add(60*time.Second).Unix()).
		Set("wsUrl", wsURL).
		Set("apiUrl", apiURL)})
}
