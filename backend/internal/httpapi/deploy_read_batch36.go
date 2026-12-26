package httpapi

// Batch 36 deploy baca + OPTIONS 18 endpoint-
// method (sisa 34->16/370). Guard BUKAN hanya
// developer (koreksi explorer atas pola): kelas A
// 7 GET gerbang DEPLOY_PAGE_ROLE=local + loopback
// Host lalu system:manage (admin/superadmin/
// developer lolos, user 403; access-info api-key
// ditolak datar), kelas B feature-markers
// monitor-token ATAU system:manage, kelas C 4 GET
// sesi peran apa pun, kelas D 3 GET tanpa auth,
// kelas E server-status monitor-token saja
// fail-closed, OPTIONS 2 tanpa auth CORS *.
// Audit nol 18/18 persis legacy. Flag 5 grup
// explorer (deviasi pola 4 grup): public ->
// session -> manage -> monitor -> access-info
// terakhir. Cap nominal 16 KiB (body GET/OPTIONS
// dibuang proxy persis legacy), timeout proxy
// 30 dtk semua grup. 502 tanpa fallback/retry,
// status sah Go diteruskan (500 bukan 502).
// Log hanya templat path + kelas error: token
// monitor/SSH, query token, payloadPreview,
// journal, email tidak masuk log.

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

type Batch36Store interface {
	Env36(key string) string
	Now36() time.Time
	Backups36() []*store.Obj
	RollbackHistory36(ctx context.Context) []store.RollbackEvent36
	ValidateEnv36() store.EnvValidation36
	Preflight36() (*store.Obj, store.EnvValidation36)
	HealthChecks36(ctx context.Context) []*store.Obj
	Overview36(ctx context.Context) *store.Obj
	Runs36(ctx context.Context) ([]store.Run36, error)
	RunDetail36(ctx context.Context, runID string) (*store.Obj, bool, error)
	Releases36(ctx context.Context) ([]any, error)
	WriteGuardLogs36(ctx context.Context) ([]any, error)
	Target36(ctx context.Context) (*store.Target36, error)
	Detect36(t *store.Target36) *store.Obj
	CredentialMeta36(ctx context.Context, targetID string) (*store.Obj, error)
	Decrypted36(ctx context.Context, targetID string) (*store.Decrypted36, error)
	SSHExec36(ctx context.Context, t *store.Target36,
		c *store.Decrypted36, host, command string) (string, error)
	Markers36(ctx context.Context, q store.MarkerQuery36) (*store.Obj, error)
	InstallScript36() []byte
	FetchRemote36(ctx context.Context, rawURL, token string,
		timeout time.Duration) (int, []byte, string)
	ServerStatus36(ctx context.Context) *store.Obj
}

type batch36API struct {
	store  Batch36Store
	logger *slog.Logger
}

func registerBatch36(mux *http.ServeMux, opts Options) {
	api := &batch36API{store: opts.Batch36, logger: batch2Logger(opts)}
	manage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermSystemManage})
	session := opts.Guard.RequireSession()
	// Kelas A: gerbang env+loopback SEBELUM auth.
	classA := func(h http.HandlerFunc) http.Handler {
		return api.deployGate(manage(h))
	}
	mux.Handle("GET /api/deploy/access-info", classA(api.accessInfo))
	mux.Handle("/api/deploy/access-info",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/history", classA(api.history))
	mux.Handle("/api/deploy/history",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/deploy/proxy-status", classA(api.proxyStatus))
	mux.Handle("/api/deploy/proxy-status",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/releases", classA(api.releases))
	mux.Handle("/api/deploy/releases",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/targets", classA(api.targets))
	mux.Handle("/api/deploy/targets",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/deploy/write-guard/logs",
		classA(api.writeGuardLogs))
	mux.Handle("/api/deploy/write-guard/logs",
		methodNotAllowed("GET, HEAD, DELETE"))
	mux.Handle("GET /api/deploy/ssh/credentials",
		classA(api.sshCredentials))
	mux.Handle("/api/deploy/ssh/credentials",
		methodNotAllowed("GET, HEAD, POST, DELETE"))
	// Kelas C: sesi peran apa pun.
	mux.Handle("GET /api/deploy/backups", session(http.HandlerFunc(api.backups)))
	mux.Handle("/api/deploy/backups",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/deploy/preflight",
		session(http.HandlerFunc(api.preflight)))
	mux.Handle("/api/deploy/preflight",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/rollback-history",
		session(http.HandlerFunc(api.rollbackHistory)))
	mux.Handle("/api/deploy/rollback-history",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/deploy/status",
		session(http.HandlerFunc(api.status)))
	mux.Handle("/api/deploy/status", methodNotAllowed("GET, HEAD"))
	// Kelas D: tanpa auth persis legacy.
	mux.Handle("GET /api/deploy/env-validation",
		http.HandlerFunc(api.envValidation))
	mux.Handle("/api/deploy/env-validation",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/health", http.HandlerFunc(api.health))
	mux.Handle("/api/deploy/health", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/deploy/install.sh",
		http.HandlerFunc(api.installSh))
	mux.Handle("/api/deploy/install.sh",
		methodNotAllowed("GET, HEAD"))
	// Kelas B/E + OPTIONS monitor/CORS.
	mux.Handle("GET /api/deploy/feature-markers",
		api.featureMarkers(manage))
	mux.Handle("OPTIONS /api/deploy/feature-markers",
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
			w.WriteHeader(http.StatusNoContent)
		}))
	mux.Handle("/api/deploy/feature-markers",
		methodNotAllowed("GET, HEAD, PATCH, DELETE, OPTIONS"))
	mux.Handle("GET /api/deploy/server-status",
		http.HandlerFunc(api.serverStatus))
	mux.Handle("OPTIONS /api/deploy/server-status",
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeCORS36(w, "GET, OPTIONS")
			w.WriteHeader(http.StatusNoContent)
		}))
	mux.Handle("/api/deploy/server-status",
		methodNotAllowed("GET, HEAD, OPTIONS"))
}

func (api *batch36API) logErr(template string, err error) {
	api.logger.Error("batch36 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func write500_36(w http.ResponseWriter) {
	// Pesan generik wrapper withApiSession/
	// withApiPermission legacy.
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func data36(w http.ResponseWriter, status int, data any) {
	writeFase1JSON(w, status, store.NewObj().Set("data", data))
}

func flatError36(w http.ResponseWriter, status int, message string) {
	writeFase1JSON(w, status, store.NewObj().Set("error", message))
}

// deployGate persis evaluateDeployAccess tanpa
// argumen peran: DEPLOY_PAGE_ROLE !== "local" =
// 404 datar untuk siapa pun; Host non-loopback =
// 403 datar. Host dari x-go-forwarded-host/
// x-go-original-host (selalu ditimpa proxy) bila
// ada, selain itu x-forwarded-host lalu host
// persis legacy (pemanggil langsung backend bisa
// memalsukan header go — Q3, bukti port terbatas).
func (api *batch36API) deployGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.store.Env36("DEPLOY_PAGE_ROLE") != "local" {
			writeJSON36(w, http.StatusNotFound, store.NewObj().
				Set("error", "Not Found").Set("status", 404))
			return
		}
		host := r.Header.Get("x-go-forwarded-host")
		if host == "" {
			host = r.Header.Get("x-go-original-host")
		}
		if host == "" {
			host = r.Header.Get("x-forwarded-host")
		}
		if host == "" {
			host = r.Host
		}
		if !isLoopbackHost36(host) {
			writeJSON36(w, http.StatusForbidden, store.NewObj().
				Set("error", "Akses deploy ditolak: hanya boleh diakses melalui loopback localhost (127.0.0.1 / ::1).").
				Set("status", 403))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHost36(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	clean := strings.ToLower(fase1.JSTrim(hostHeader))
	hostname := clean
	if strings.HasPrefix(clean, "[") {
		if idx := strings.Index(clean, "]"); idx != -1 {
			hostname = clean[1:idx]
		}
	} else if clean == "::1" {
		hostname = "::1"
	} else {
		hostname = strings.Split(clean, ":")[0]
	}
	if hostname == "0.0.0.0" {
		return false
	}
	return hostname == "localhost" || hostname == "127.0.0.1" ||
		hostname == "::1" || strings.HasPrefix(hostname, "127.")
}

// writeJSON36 JSON tanpa Cache-Control wrapper
// (secureHeaders awal no-store tetap; handler
// yang menimpa cache memanggil Set sendiri).
func writeJSON36(w http.ResponseWriter, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		write500_36(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeCORS36(w http.ResponseWriter, methods string) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", methods)
	w.Header().Set("Access-Control-Allow-Headers",
		"Content-Type, Authorization, x-monitor-token")
}

// monitorTokenOK36: env kosong = jalur mati;
// x-monitor-token menang atas Bearer walau salah;
// perbandingan timing-safe (deviasi tak terlihat
// dari !== legacy, Q5).
func (api *batch36API) monitorTokenOK36(r *http.Request) bool {
	expected := api.store.Env36("MONITOR_TOKEN")
	if expected == "" {
		return false
	}
	reqToken := r.Header.Get("x-monitor-token")
	if reqToken == "" {
		authz := r.Header.Get("Authorization")
		if len(authz) >= 7 && strings.EqualFold(authz[:7], "Bearer ") {
			reqToken = strings.TrimLeft(authz[7:], " \t")
		} else if strings.HasPrefix(strings.ToLower(authz), "bearer") {
			// replace(/^Bearer\s+/i,"") legacy:
			// tanpa spasi sesudah Bearer tidak
			// terpotong.
			reqToken = authz
		}
	}
	if reqToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare(
		[]byte(reqToken), []byte(expected)) == 1
}

func ctx36(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

// --- kelas A ---

func (api *batch36API) accessInfo(w http.ResponseWriter, r *http.Request) {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		write500_36(w)
		return
	}
	if actor.IsAPIKey() {
		flatError36(w, http.StatusForbidden,
			"API Key tidak diizinkan.")
		return
	}
	ctx, cancel := ctx36(r)
	defer cancel()
	target, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr("/api/deploy/access-info", err)
		write500_36(w)
		return
	}
	if target == nil {
		flatError36(w, http.StatusBadRequest,
			"Target belum dikonfigurasi.")
		return
	}
	credential, err := api.store.Decrypted36(ctx, target.ID)
	if err != nil {
		api.logErr("/api/deploy/access-info", err)
		write500_36(w)
		return
	}
	if credential == nil {
		flatError36(w, http.StatusBadRequest,
			"Kredensial SSH belum dikonfigurasi.")
		return
	}
	detection := api.store.Detect36(target)
	host, _ := detection.Get("resolvedHost")
	hostStr, _ := host.(string)
	if hostStr == "" {
		hostStr = target.Host
	}
	// SSH exec grep MONITOR_TOKEN persis legacy;
	// kegagalan ditelan token "" tetap 200.
	token := ""
	sshCtx, sshCancel := context.WithTimeout(ctx, 5*time.Second)
	stdout, err := api.store.SSHExec36(sshCtx, target, credential,
		hostStr,
		`grep -E "^MONITOR_TOKEN=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || echo ""`)
	sshCancel()
	if err == nil {
		token = fase1.JSTrim(stdout)
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("ok", true).
		Set("data", store.NewObj().
			Set("url", "http://"+hostStr+":3000").
			Set("token", token).
			Set("backendUrl", "http://"+hostStr+":8080").
			Set("host", hostStr)))
}

// queryFirst36: searchParams.get legacy pertama
// menang (history/proxy-status/rollback-history/
// feature-remote url+token); validator lokal
// feature-markers terakhir menang (queryLast36).
func queryFirst36(r *http.Request) map[string]string {
	values, _ := url.ParseQuery(r.URL.RawQuery)
	out := map[string]string{}
	for k, vs := range values {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

func queryLast36(r *http.Request) map[string]string {
	values, _ := url.ParseQuery(r.URL.RawQuery)
	out := map[string]string{}
	for k, vs := range values {
		if len(vs) > 0 {
			out[k] = vs[len(vs)-1]
		}
	}
	return out
}

func (api *batch36API) history(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	q := queryFirst36(r)
	if runID := q["runId"]; runID != "" {
		detail, found, err := api.store.RunDetail36(ctx, runID)
		if err != nil {
			api.logErr("/api/deploy/history", err)
			write500_36(w)
			return
		}
		if !found {
			flatError36(w, http.StatusNotFound,
				"Deploy run tidak ditemukan")
			return
		}
		data36(w, http.StatusOK, detail)
		return
	}
	runs, err := api.store.Runs36(ctx)
	if err != nil {
		api.logErr("/api/deploy/history", err)
		write500_36(w)
		return
	}
	// Filter di memori sesudah limit 50 persis.
	filtered := []any{}
	for _, run := range runs {
		if st := q["status"]; st != "" && st != "all" &&
			run.Status != st {
			continue
		}
		if j := q["jenis"]; j != "" && j != "all" &&
			run.Jenis != j {
			continue
		}
		filtered = append(filtered, run.Obj)
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("runs", filtered).Set("total", len(filtered)))
}

var ipv4Host36 = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
var scheme36 = regexp.MustCompile(`(?i)^https?://`)

// normalizeProxyURL36 persis proxy-status legacy.
func normalizeProxyURL36(targetURL string) string {
	raw := fase1.JSTrim(targetURL)
	if !scheme36.MatchString(raw) {
		raw = "http://" + raw
	}
	if u, err := url.Parse(raw); err == nil {
		if u.Port() == "" && ipv4Host36.MatchString(u.Hostname()) &&
			strings.EqualFold(u.Scheme, "http") {
			// parsed.port="3000"; origin+pathname
			// (query dibuang).
			raw = "http://" + u.Hostname() + ":3000" + u.EscapedPath()
		}
	}
	return strings.TrimRight(raw, "/") + "/api/deploy/server-status"
}

// remoteError36: errorJson?.error || fallback
// legacy — nilai truthy JS apa pun diteruskan
// (string/objek/angka), falsy jatuh fallback.
func remoteError36(body []byte) (any, bool) {
	var parsed struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return nil, false
	}
	switch v := parsed.Error.(type) {
	case nil:
		return nil, false
	case string:
		return v, v != ""
	case float64:
		return v, v != 0
	case bool:
		return v, v
	default:
		return v, true
	}
}

// jsJSONError36 meniru pesan SyntaxError V8
// res.json() untuk badan rusak umum.
func jsJSONError36(body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return "Unexpected end of JSON input"
	}
	pos := func(i int) string {
		line, col := 1, i+1
		for j := 0; j < i && j < len(text); j++ {
			if text[j] == '\n' {
				line++
				col = i - j
			}
		}
		return fmt.Sprintf(" at position %d (line %d column %d)", i, line, col)
	}
	switch text[0] {
	case '{':
		rest := strings.TrimSpace(text[1:])
		if rest == "" {
			return "Unexpected end of JSON input"
		}
		if rest[0] != '"' && rest[0] != '}' {
			i := strings.Index(text, rest[:1])
			return "Expected property name or '}' in JSON" + pos(i)
		}
	case '[':
		rest := strings.TrimSpace(text[1:])
		if rest == "" {
			return "Unexpected end of JSON input"
		}
	}
	// Cadangan: posisi galat sintaks Go.
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		if se, ok := err.(*json.SyntaxError); ok && se.Offset > 0 {
			i := int(se.Offset) - 1
			if i < len(text) {
				return fmt.Sprintf("Unexpected token '%c', %q is not valid JSON",
					text[i], text)
			}
		}
	}
	return "Unexpected token in JSON"
}

func (api *batch36API) proxyStatus(w http.ResponseWriter, r *http.Request) {
	q := queryFirst36(r)
	targetURL := q["url"]
	if targetURL == "" {
		writeFase1JSON(w, http.StatusBadRequest, store.NewObj().
			Set("ok", false).
			Set("error", "Parameter url wajib diisi."))
		return
	}
	cleanURL := normalizeProxyURL36(targetURL)
	ctx, cancel := ctx36(r)
	defer cancel()
	status, body, jsErr := api.store.FetchRemote36(ctx, cleanURL,
		q["token"], 6*time.Second)
	if jsErr != "" {
		hint := ""
		if strings.Contains(jsErr, "ECONNREFUSED") ||
			strings.Contains(jsErr, "fetch failed") ||
			strings.Contains(jsErr, "abort") {
			hint = " Pastikan Anda sudah menjalankan 'sudo noc-system deploy' di terminal server dan port 3000 tidak diblokir firewall."
		}
		writeFase1JSON(w, http.StatusBadGateway, store.NewObj().
			Set("ok", false).
			Set("error", "Gagal menghubungi server: "+jsErr+"."+hint))
		return
	}
	if status < 200 || status >= 300 {
		msg, ok := remoteError36(body)
		if !ok {
			msg = fmt.Sprintf("Server merespons kode HTTP %d", status)
		}
		writeFase1JSON(w, status, store.NewObj().
			Set("ok", false).Set("error", msg).
			Set("status", status))
		return
	}
	// Body JSON remote diteruskan apa adanya;
	// JSON rusak = 502 persis legacy.
	var parsed any
	if json.Unmarshal(body, &parsed) != nil {
		writeFase1JSON(w, http.StatusBadGateway, store.NewObj().
			Set("ok", false).
			Set("error", "Gagal menghubungi server: "+jsJSONError36(body)+"."))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (api *batch36API) releases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	releases, err := api.store.Releases36(ctx)
	if err != nil {
		api.logErr("/api/deploy/releases", err)
		write500_36(w)
		return
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("releases", releases).Set("total", len(releases)))
}

func (api *batch36API) targets(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	target, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr("/api/deploy/targets", err)
		write500_36(w)
		return
	}
	var targetObj, detection any
	if target != nil {
		targetObj = target.Obj
		detection = api.store.Detect36(target)
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("target", targetObj).Set("detection", detection))
}

func (api *batch36API) writeGuardLogs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	logs, err := api.store.WriteGuardLogs36(ctx)
	if err != nil {
		// Galat DB ditangkap sendiri: pesan PG
		// mentah persis legacy.
		writeFase1JSON(w, http.StatusInternalServerError,
			store.NewObj().Set("success", false).
				Set("error", err.Error()))
		return
	}
	writeFase1JSON(w, http.StatusOK, store.NewObj().
		Set("success", true).Set("data", logs))
}

func (api *batch36API) sshCredentials(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	target, err := api.store.Target36(ctx)
	if err != nil {
		api.logErr("/api/deploy/ssh/credentials", err)
		write500_36(w)
		return
	}
	if target == nil {
		data36(w, http.StatusOK, nil)
		return
	}
	meta, err := api.store.CredentialMeta36(ctx, target.ID)
	if err != nil {
		api.logErr("/api/deploy/ssh/credentials", err)
		write500_36(w)
		return
	}
	var data any
	if meta != nil {
		data = meta
	}
	data36(w, http.StatusOK, data)
}

// --- kelas C ---

func (api *batch36API) backups(w http.ResponseWriter, r *http.Request) {
	snapshots := api.store.Backups36()
	items := make([]any, len(snapshots))
	var totalBytes int64
	for i, snap := range snapshots {
		items[i] = snap
		if size, ok := snap.Get("sizeBytes"); ok {
			if n, ok := size.(int64); ok {
				totalBytes += n
			}
		}
	}
	var latest any
	if len(snapshots) > 0 {
		latest, _ = snapshots[0].Get("createdAt")
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("snapshots", items).Set("total", len(items)).
		Set("totalBytes", totalBytes).
		Set("latestSnapshotAt", latest).
		Set("retrievedAt", fase1.FormatISOms(api.store.Now36())))
}

func (api *batch36API) preflight(w http.ResponseWriter, r *http.Request) {
	obj, _ := api.store.Preflight36()
	data36(w, http.StatusOK, obj)
}

func (api *batch36API) rollbackHistory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	q := queryFirst36(r)
	events := api.store.RollbackHistory36(ctx)
	search := strings.ToLower(q["search"])
	history := []any{}
	for _, event := range events {
		if st := q["status"]; st != "" && st != "all" &&
			event.Status != st {
			continue
		}
		if search != "" {
			match := strings.Contains(
				strings.ToLower(event.MigrationFile), search) ||
				strings.Contains(strings.ToLower(event.Reason), search)
			if !match {
				for _, t := range event.AffectedTables {
					if strings.Contains(strings.ToLower(t), search) {
						match = true
						break
					}
				}
			}
			if !match {
				continue
			}
		}
		history = append(history, event.Obj)
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("history", history).Set("total", len(history)).
		Set("retrievedAt", fase1.FormatISOms(api.store.Now36())))
}

func (api *batch36API) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	// Promise.all overview + checks: masing-masing
	// menjalankan cek (overview di dalam), total
	// dua putaran persis legacy.
	overview := api.store.Overview36(ctx)
	checks := api.store.HealthChecks36(ctx)
	items := make([]any, len(checks))
	for i, c := range checks {
		items[i] = c
	}
	data36(w, http.StatusOK, store.NewObj().
		Set("overview", overview).Set("healthChecks", items).
		Set("checkedAt", fase1.FormatISOms(api.store.Now36())))
}

// --- kelas D ---

func (api *batch36API) envValidation(w http.ResponseWriter, r *http.Request) {
	ev := api.store.ValidateEnv36()
	status, label := http.StatusOK, "ok"
	if !ev.Valid {
		status, label = http.StatusUnprocessableEntity, "incomplete"
	}
	w.Header().Set("Cache-Control",
		"no-store, no-cache, must-revalidate")
	writeJSON36(w, status, store.NewObj().
		Set("data", ev.Obj).Set("status", label))
}

func (api *batch36API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx36(r)
	defer cancel()
	checks := api.store.HealthChecks36(ctx)
	overview := api.store.Overview36(ctx)
	critical := false
	items := make([]any, len(checks))
	for i, c := range checks {
		items[i] = c
		required, _ := c.Get("requiredForDeploy")
		st, _ := c.Get("status")
		if required == true && st == "failing" {
			critical = true
		}
	}
	statusCode, label := http.StatusOK, "healthy"
	failing, _ := overview.Get("failingChecks")
	if critical {
		statusCode, label = http.StatusServiceUnavailable, "failing"
	} else if n, ok := failing.(int); ok && n > 0 {
		label = "degraded"
	}
	score, _ := overview.Get("healthScorePercent")
	overall, _ := overview.Get("overallStatus")
	total, _ := overview.Get("totalChecks")
	passed, _ := overview.Get("passedChecks")
	w.Header().Set("Cache-Control",
		"no-store, no-cache, must-revalidate")
	writeJSON36(w, statusCode, store.NewObj().
		Set("status", label).Set("statusCode", statusCode).
		Set("healthScore", score).Set("overallStatus", overall).
		Set("totalChecks", total).Set("passedChecks", passed).
		Set("failingChecks", failing).Set("checks", items).
		Set("overview", overview).
		Set("timestamp", fase1.FormatISOms(api.store.Now36())))
}

func (api *batch36API) installSh(w http.ResponseWriter, r *http.Request) {
	script := api.store.InstallScript36()
	if len(script) == 0 {
		// Cabang gagal baca legacy: 500 text/plain
		// tanpa cache/disposition, pesan mentah.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Del("Cache-Control")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("#!/usr/bin/env bash\necho \"Error: " +
			"Skrip install.sh tidak ditemukan\" >&2\nexit 1\n"))
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control",
		"no-cache, no-store, must-revalidate")
	w.Header().Set("Content-Disposition",
		`inline; filename="install.sh"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(script)
}

// --- kelas B/E ---

var markerCategories36 = map[string]bool{
	"used_frequently": true, "rarely_used": true,
	"bug_issue": true, "improvement": true,
}
var markerStatuses36 = map[string]bool{
	"baru": true, "ditinjau": true,
	"dikerjakan": true, "selesai": true,
}

// jsNumber36 koersi Number() JS untuk limit/offset:
// ""=0, "0x10"=16, "1e2"=100, spasi di-trim,
// "Infinity"=Inf, sampah=NaN.
func jsNumber36(s string) float64 {
	t := fase1.JSTrim(s)
	if t == "" {
		return 0
	}
	if t == "Infinity" || t == "+Infinity" {
		return math.Inf(1)
	}
	if t == "-Infinity" {
		return math.Inf(-1)
	}
	// Tanda +/- di depan 0x/0o/0b = NaN di JS.
	rest := t
	lower := strings.ToLower(rest)
	for _, prefix := range []struct {
		p    string
		base int
	}{{"0x", 16}, {"0o", 8}, {"0b", 2}} {
		if strings.HasPrefix(lower, prefix.p) {
			n, err := strconv.ParseInt(rest[2:], prefix.base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(n)
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

func validateMarkers36(q map[string]string) (store.MarkerQuery36, []zodIssue33) {
	out := store.MarkerQuery36{Limit: 50, Offset: 0}
	var issues []zodIssue33
	known := map[string]bool{
		"pagePath": true, "category": true, "userRole": true,
		"status": true, "search": true, "limit": true,
		"offset": true,
	}
	if v, ok := q["pagePath"]; ok {
		out.PagePath, out.HasPagePath = fase1.JSTrim(v), true
	}
	if v, ok := q["category"]; ok {
		out.Category, out.HasCategory = v, true
		if !markerCategories36[v] {
			issues = append(issues, enumIssue35("category",
				[]string{"used_frequently", "rarely_used",
					"bug_issue", "improvement"}))
		}
	}
	if v, ok := q["userRole"]; ok {
		out.UserRole, out.HasUserRole = fase1.JSTrim(v), true
	}
	if v, ok := q["status"]; ok {
		out.Status, out.HasStatus = v, true
		if !markerStatuses36[v] {
			issues = append(issues, enumIssue35("status",
				[]string{"baru", "ditinjau", "dikerjakan", "selesai"}))
		}
	}
	if v, ok := q["search"]; ok {
		out.Search, out.HasSearch = fase1.JSTrim(v), true
	}
	number := func(field string, min, max float64, dst *int64) {
		v, ok := q[field]
		if !ok {
			return
		}
		n := jsNumber36(v)
		switch {
		case math.IsNaN(n):
			issues = append(issues, zodIssue33{field,
				"Invalid input: expected number, received NaN"})
		case math.IsInf(n, 0):
			label := "Infinity"
			if n < 0 {
				label = "-Infinity"
			}
			issues = append(issues, zodIssue33{field,
				"Invalid input: expected number, received " + label})
		case n != math.Trunc(n):
			issues = append(issues, zodIssue33{field,
				"Invalid input: expected int, received number"})
		case n < min:
			issues = append(issues, zodIssue33{field,
				"Too small: expected number to be >=" +
					strconv.FormatFloat(min, 'f', -1, 64)})
		case n > max:
			issues = append(issues, zodIssue33{field,
				"Too big: expected number to be <=" +
					strconv.FormatFloat(max, 'f', -1, 64)})
		default:
			*dst = int64(n)
		}
	}
	number("limit", 1, 200, &out.Limit)
	number("offset", 0, 1_000_000, &out.Offset)
	unknown := []string{}
	for k := range q {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		quoted := make([]string, len(unknown))
		for i, k := range unknown {
			quoted[i] = strconv.Quote(k)
		}
		label := "Unrecognized key: "
		if len(unknown) > 1 {
			label = "Unrecognized keys: "
		}
		issues = append(issues, zodIssue33{"",
			label + strings.Join(quoted, ", ")})
	}
	return out, issues
}

func (api *batch36API) featureMarkers(
	manage func(http.Handler) http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api.monitorTokenOK36(r) {
			api.markersLocal36(w, r, true)
			return
		}
		manage(http.HandlerFunc(api.markersSession36)).
			ServeHTTP(w, r)
	})
}

func (api *batch36API) markersLocal36(w http.ResponseWriter,
	r *http.Request, monitor bool) {
	query, issues := validateMarkers36(queryLast36(r))
	if len(issues) > 0 {
		if monitor {
			// ZodError tak tertangkap legacy: 500
			// bukan JSON envelope.
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("Internal Server Error"))
			return
		}
		writeZod33(w, issues)
		return
	}
	ctx, cancel := ctx36(r)
	defer cancel()
	result, err := api.store.Markers36(ctx, query)
	if err != nil {
		api.logErr("/api/deploy/feature-markers", err)
		if monitor {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("Internal Server Error"))
			return
		}
		write500_36(w)
		return
	}
	if monitor {
		writeCORS36(w, "GET, PATCH, DELETE, OPTIONS")
		writeJSON36(w, http.StatusOK, result)
		return
	}
	writeFase1JSON(w, http.StatusOK, result)
}

func (api *batch36API) markersSession36(w http.ResponseWriter, r *http.Request) {
	q := queryLast36(r)
	targetURL := queryFirst36(r)["url"]
	if targetURL == "" {
		api.markersLocal36(w, r, false)
		return
	}
	// Remote: query lain diteruskan (duplikat
	// diringkas set nilai terakhir), token header.
	cleanURL := strings.TrimRight(targetURL, "/") +
		"/api/deploy/feature-markers"
	forward, err := url.Parse(cleanURL)
	if err != nil || forward.Scheme == "" || forward.Host == "" {
		writeFase1JSON(w, http.StatusBadGateway, store.NewObj().
			Set("error", "Tidak dapat menghubungi remote server: Invalid URL"))
		return
	}
	params := forward.Query()
	for k, v := range q {
		if k != "url" && k != "token" {
			params.Set(k, v)
		}
	}
	forward.RawQuery = params.Encode()
	ctx, cancel := ctx36(r)
	defer cancel()
	status, body, jsErr := api.store.FetchRemote36(ctx,
		forward.String(), queryFirst36(r)["token"], 8*time.Second)
	if jsErr != "" {
		writeFase1JSON(w, http.StatusBadGateway, store.NewObj().
			Set("error",
				"Tidak dapat menghubungi remote server: "+jsErr))
		return
	}
	if status < 200 || status >= 300 {
		msg, ok := remoteError36(body)
		if !ok {
			msg = fmt.Sprintf(
				"Gagal mengambil tanda fitur dari remote server (HTTP %d)",
				status)
		}
		writeFase1JSON(w, status, store.NewObj().Set("error", msg))
		return
	}
	var parsed any
	if json.Unmarshal(body, &parsed) != nil {
		writeFase1JSON(w, http.StatusBadGateway, store.NewObj().
			Set("error",
				"Tidak dapat menghubungi remote server: "+jsJSONError36(body)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (api *batch36API) serverStatus(w http.ResponseWriter, r *http.Request) {
	writeCORS36(w, "GET, OPTIONS")
	if api.store.Env36("MONITOR_TOKEN") == "" {
		writeJSON36(w, http.StatusForbidden, store.NewObj().
			Set("ok", false).
			Set("error", "Akses ditolak: MONITOR_TOKEN belum dikonfigurasi di /srv/noc/shared/.env server."))
		return
	}
	if !api.monitorTokenOK36(r) {
		writeJSON36(w, http.StatusUnauthorized, store.NewObj().
			Set("ok", false).
			Set("error", "Akses tidak diizinkan: token monitor salah atau tidak disertakan."))
		return
	}
	ctx, cancel := ctx36(r)
	defer cancel()
	writeJSON36(w, http.StatusOK, api.store.ServerStatus36(ctx))
}
