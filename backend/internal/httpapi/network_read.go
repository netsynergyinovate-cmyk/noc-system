package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 16 jaringan baca 24 GET Jalur A: routers 6, olts 8,
// onus 4, cpe 5, ont-web settings 1. Flag pecah 8 literal "1"
// bawaan mati app-saja (urutan nyala + sisa 207->183):
// GO_ONUS_READ (4, ->203), GO_OLTS_DB_READ (5, ->198),
// GO_ROUTERS_READ (2, ->196), GO_ONT_WEB_SETTINGS_READ (1,
// ->195), GO_CPE_READ (4, ->191, Q1 blocker payload sandi
// Wi-Fi pending cpe/tasks sesi-saja), GO_ROUTERS_LIVE_READ
// (4, ->187), GO_OLTS_LIVE_READ (3, ->184),
// GO_CPE_DETAIL_READ (1, ->183, Q2 GET-menulis refresh
// sesi-saja terakhir). Go tidak membaca flag. Guard persis
// legacy: 20 sesi-saja (Q3 PII, paritas ditahan penegasan),
// 4 cpe:manage (onu-changes, onus map/stale, ont-web
// settings) permission sebelum validasi; audit nol ke-24
// (Q8). Mesin existing dipakai ulang: DevicesStore,
// routerproxy MikroTik, poller OLT (tabel), klien CPE
// GenieACS; shaping legacy diport persis termasuk error
// tidak seragam (Q9), mock/demo (Q7), limit NaN
// critical-optics (Q6). Secret perangkat tidak pernah keluar
// respons/log kecuali payload cpe/tasks persis legacy (Q1).
// Cap body GET 16 KiB handler 413 tercatat (proxy membuang
// body GET); proxy grup DB 12 dtk/ctx 10 dtk, grup hidup
// 30 dtk/ctx 25 dtk (Q5). Log hanya kelas error + templat
// path teredaksi, tanpa id/host/PPPoE/serial/MAC/sandi.

const networkBodyCap = 16 << 10

type NetworkReadStore interface {
	ListDevices(ctx context.Context) ([]store.RouterDevice, []store.OltDevice, error)
	DevicesStatus(ctx context.Context, now time.Time) (*store.DevicesStatus, error)
	RouterByID(ctx context.Context, id string) (*store.RouterPublic, error)
	OltByID(ctx context.Context, id string) (*store.OltPublic, error)
	RouterCredsState(ctx context.Context, id string) (store.RouterCredsState, error)
	PppoeCustomers(ctx context.Context) ([]store.PppoeCustomer, error)
	ResourceRouters(ctx context.Context) ([]store.ResourceRouter, error)
	LatestTrafficMbps(ctx context.Context, routerID string) (float64, float64, bool, error)
	ActiveRouterIDs(ctx context.Context) ([]string, error)
	OnuByID(ctx context.Context, id string) (*store.OnuRow, error)
	ListOnus(ctx context.Context, p store.ListOnusParams) ([]store.OnuRow, int64, error)
	StaleOnuInputs(ctx context.Context) ([]store.StaleOnuInput, error)
	CriticalOptics(ctx context.Context, limit int, limitNaN bool) ([]store.CriticalOpticsRow, error)
	PonPortsDB(ctx context.Context, oltID string) ([]store.PonPortRow, map[int]int64, error)
	PonPortDetailDB(ctx context.Context, oltID string, ponIndex int) (*store.PonPortRow, []store.PonDetailOnu, error)
	OltCreds(ctx context.Context, id string) (*store.OltCreds, error)
	HsgqOnus(ctx context.Context, creds store.OltCreds, ponIndex *int) ([]store.HsgqOnu, error)
	HsgqPonPorts(ctx context.Context, creds store.OltCreds) ([]store.HsgqPonPort, error)
	UnmappedOnus(ctx context.Context, oltID string) ([]store.UnmappedOnu, error)
	ChangeCustomers(ctx context.Context) ([]store.ChangeCustomer, error)
	BillingRows(ctx context.Context) ([]store.BillingRow, error)
	RecentChangeLogs(ctx context.Context, oltID string) ([]store.RecentChangeLog, error)
	OnuRefs(ctx context.Context, oltID string) (map[string]string, error)
	CustomerRefs(ctx context.Context) (map[string]store.NetworkCustomerRef, error)
	ListCpeTasks(ctx context.Context, p store.ListCpeTasksParams) ([]store.CpeTaskRow, int64, error)
	OntWebSettings(ctx context.Context) (store.OntWebSettingsView, error)
}

type networkReadAPI struct {
	store   NetworkReadStore
	routers RouterReader
	demo    bool
	env     func(string) string
	logger  *slog.Logger
	now     func() time.Time

	ifaceMu    sync.Mutex
	ifaceCache map[string]ifaceSample
}

type ifaceSample struct {
	rxByte, txByte float64
	ts             time.Time
}

func registerNetworkRead(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &networkReadAPI{
		store: opts.NetworkRead, routers: opts.Routers,
		demo: opts.NetworkReadDemo, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		ifaceCache: map[string]ifaceSample{},
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	cpeManage := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	// Batch 20: method tulis pada pola Batch 16 yang sama;
	// Batch20 kosong = stub 405 lama persis.
	var b20 *batch20API
	if opts.Batch20 != nil {
		b20 = batch20Handlers(opts)
	}
	// Batch 21: CRUD routers pada pola Batch 16 + literal
	// source-ip/bootstrap; kosong = stub 405 lama persis.
	var b21 *batch21API
	if opts.Batch21 != nil {
		b21 = batch21Handlers(opts)
	}
	routerManage := func(h http.Handler) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermRouterManage})(h)
	}
	cpeManageH := func(h http.Handler) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	audit20 := func(action string, h http.HandlerFunc) http.Handler {
		return guard.WithAudit(AuditOptions{Action: action})(h)
	}
	// Dewi minor 6: Allow stub hanya mengiklankan method
	// Batch 20 bila handler-nya benar terdaftar.
	allow20 := func(base, extra string) string {
		if b20 == nil {
			return base
		}
		return base + ", " + extra
	}
	allow21 := func(base, extra string) string {
		if b21 == nil {
			return base
		}
		return base + ", " + extra
	}
	_ = routerManage
	_ = audit20
	// Routers 6 (semua sesi-saja) + Batch 21 CRUD/source-ip/
	// bootstrap router:manage; literal menang atas {id}.
	mux.Handle("GET /api/routers", session(api.routersList))
	if b21 != nil {
		mux.Handle("POST /api/routers",
			routerManage(audit20("router-added", b21.routerCreate)))
		mux.Handle("POST /api/routers/source-ip",
			routerManage(http.HandlerFunc(b21.routerSourceIP)))
		// PATCH/DELETE source-ip jatuh ke {id} -> 404
		// ROUTER_NOT_FOUND persis Next; stub hanya method
		// yang legacy-nya 405 di file literal.
		for _, m := range []string{"GET", "PUT", "OPTIONS"} {
			mux.Handle(m+" /api/routers/source-ip",
				methodNotAllowed("POST"))
		}
		mux.Handle("POST /api/routers/bootstrap/inspect",
			routerManage(http.HandlerFunc(b21.bootstrapInspect)))
		stubLiteralPost(mux, "/api/routers/bootstrap/inspect", "POST")
		mux.Handle("POST /api/routers/bootstrap/prepare",
			routerManage(http.HandlerFunc(b21.bootstrapPrepare)))
		stubLiteralPost(mux, "/api/routers/bootstrap/prepare", "POST")
		mux.Handle("POST /api/routers/bootstrap/apply",
			routerManage(audit20("router-provisioned", b21.bootstrapApply)))
		stubLiteralPost(mux, "/api/routers/bootstrap/apply", "POST")
	}
	mux.Handle("/api/routers",
		methodNotAllowed(allow21("GET, HEAD", "POST")))
	mux.Handle("GET /api/routers/resources", session(api.routersResources))
	stubLiteral(mux, "/api/routers/resources", "GET, HEAD")
	mux.Handle("GET /api/routers/{id}", session(api.routerDetail))
	if b21 != nil {
		mux.Handle("PATCH /api/routers/{id}",
			routerManage(audit20("router-updated", b21.routerUpdate)))
		mux.Handle("DELETE /api/routers/{id}",
			routerManage(audit20("router-deleted", b21.routerDelete)))
	}
	mux.Handle("/api/routers/{id}",
		methodNotAllowed(allow21("GET, HEAD", "PATCH, DELETE")))
	mux.Handle("GET /api/routers/{id}/pppoe", session(api.routerPppoe))
	mux.Handle("/api/routers/{id}/pppoe", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/routers/{id}/queues", session(api.routerQueues))
	mux.Handle("/api/routers/{id}/queues", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/routers/{id}/service", session(api.routerService))
	mux.Handle("/api/routers/{id}/service", methodNotAllowed("GET, HEAD"))
	// OLTs 8.
	mux.Handle("GET /api/olts", session(api.oltsList))
	if b20 != nil {
		mux.Handle("POST /api/olts",
			routerManage(audit20("olt-added", b20.oltCreate)))
	}
	mux.Handle("/api/olts", methodNotAllowed(allow20("GET, HEAD", "POST")))
	mux.Handle("GET /api/olts/critical-optics", session(api.criticalOptics))
	stubLiteral(mux, "/api/olts/critical-optics", "GET, HEAD")
	mux.Handle("GET /api/olts/{id}", session(api.oltDetail))
	if b20 != nil {
		mux.Handle("PUT /api/olts/{id}",
			routerManage(audit20("olt-updated", b20.oltUpdate)))
		mux.Handle("DELETE /api/olts/{id}",
			routerManage(audit20("olt-deleted", b20.oltDelete)))
	}
	mux.Handle("/api/olts/{id}", methodNotAllowed(allow20("GET, HEAD", "PUT, DELETE")))
	mux.Handle("GET /api/olts/{id}/onus", session(api.oltLiveOnus))
	mux.Handle("/api/olts/{id}/onus", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/olts/{id}/optical", session(api.oltOptical))
	mux.Handle("/api/olts/{id}/optical", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/olts/{id}/pon", session(api.oltPonPorts))
	mux.Handle("/api/olts/{id}/pon", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/olts/{id}/pon/{ponIndex}", session(api.oltPonPort))
	mux.Handle("/api/olts/{id}/pon/{ponIndex}",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/olts/{id}/onu-changes", cpeManage(api.onuChanges))
	if b20 != nil {
		mux.Handle("POST /api/olts/{id}/onu-changes",
			cpeManage(b20.onuChangesPost))
	}
	mux.Handle("/api/olts/{id}/onu-changes",
		methodNotAllowed(allow20("GET, HEAD", "POST")))
	// ONUs 4.
	mux.Handle("GET /api/onus", session(api.onusList))
	mux.Handle("/api/onus", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/onus/stale", cpeManage(api.onusStale))
	stubLiteral(mux, "/api/onus/stale", "GET, HEAD")
	mux.Handle("GET /api/onus/{id}", session(api.onuDetail))
	mux.Handle("/api/onus/{id}", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/onus/{id}/map", cpeManage(api.onuMap))
	if b20 != nil {
		mux.Handle("POST /api/onus/{id}/map", cpeManage(b20.onuMapWrite))
		mux.Handle("PUT /api/onus/{id}/map", cpeManage(b20.onuMapWrite))
		mux.Handle("DELETE /api/onus/{id}/map", cpeManage(b20.onuMapWrite))
	}
	mux.Handle("/api/onus/{id}/map",
		methodNotAllowed(allow20("GET, HEAD", "POST, PUT, DELETE")))
	// CPE 5 (semua sesi-saja) + ont-web settings 1.
	mux.Handle("GET /api/cpe", session(api.cpeList))
	mux.Handle("/api/cpe", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/cpe/config", session(api.cpeConfig))
	stubLiteral(mux, "/api/cpe/config", "GET, HEAD")
	mux.Handle("GET /api/cpe/tasks", session(api.cpeTasks))
	if b20 != nil {
		mux.Handle("POST /api/cpe/tasks",
			cpeManageH(audit20("cpe-changed", b20.cpeTasksPost)))
	}
	for _, m := range []string{"PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/cpe/tasks",
			methodNotAllowed(allow20("GET, HEAD", "POST")))
	}
	mux.Handle("GET /api/cpe/{id}", session(api.cpeDevice))
	mux.Handle("/api/cpe/{id}", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/cpe/{id}/detail", session(api.cpeDetail))
	mux.Handle("/api/cpe/{id}/detail", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/ont-web/settings", cpeManage(api.ontWebSettings))
	if b20 != nil {
		mux.Handle("PUT /api/ont-web/settings",
			cpeManageH(audit20("cpe-changed", b20.ontWebSettingsPut)))
	}
	mux.Handle("/api/ont-web/settings",
		methodNotAllowed(allow20("GET, HEAD", "PUT")))
}

// stubLiteral: methodless literal vs GET wildcard konflik mux
// Go (pola diagnostics policy Batch 15): stub method eksplisit.
func stubLiteral(mux *http.ServeMux, path, allow string) {
	for _, m := range []string{"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" "+path, methodNotAllowed(allow))
	}
}

func (api *networkReadAPI) logErr(template string, err error) {
	api.logger.Error("network-read handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *networkReadAPI) internal500(w http.ResponseWriter, template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// capOK menegakkan cap body GET 16 KiB (413 tercatat).
func (api *networkReadAPI) capOK(w http.ResponseWriter, r *http.Request, template string) bool {
	if r.Body == nil {
		return true
	}
	_, tooLarge, err := readCappedBody(r, networkBodyCap)
	if err != nil {
		api.internal500(w, template, err)
		return false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return false
	}
	return true
}

func dbCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 10*time.Second)
}

func liveCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

// queryLast meniru Object.fromEntries(searchParams): kunci
// duplikat, nilai terakhir menang. queryFirst = .get().
func queryLast(r *http.Request) map[string]string {
	out := map[string]string{}
	for k, vals := range r.URL.Query() {
		if len(vals) > 0 {
			out[k] = vals[len(vals)-1]
		}
	}
	return out
}

// jsSlice memotong string per code unit UTF-16 persis
// String.slice(0,n) legacy (astral terbelah -> U+FFFD di Go).
func jsSlice(s string, n int) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= n {
		return s
	}
	return string(utf16.Decode(units[:n]))
}

func jsTrim(s string) string { return fase1.JSTrim(s) }

// jsRound meniru Math.round (setengah ke +inf).
func jsRound(n float64) float64 { return math.Floor(n + 0.5) }

func jsRoundD(n float64, d int) float64 {
	p := math.Pow(10, float64(d))
	return jsRound(n*p) / p
}

func isoTime(t time.Time) string { return fase1.FormatISOms(t) }

func isoPtrTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := isoTime(*t)
	return &s
}

// zodUUIDDetail: 422 details [{field:"",Invalid UUID}] persis
// oltIdSchema.parse(id) di route (field kosong).
func writeUUID422(w http.ResponseWriter) {
	writeValidationWithMessage(w, "Check the supplied fields.",
		[]validationDetail{{"", "Invalid UUID"}})
}

var looseUUIDRe = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// --- Routers ---

type routerStatusJSON struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Host           string  `json:"host"`
	Status         string  `json:"status"`
	LastSeenAt     *string `json:"lastSeenAt"`
	LastCheckedAt  *string `json:"lastCheckedAt"`
	LastTestStatus *string `json:"lastTestStatus"`
	Reachability   string  `json:"reachability"`
	LatencyMs      *int    `json:"latencyMs"`
}

func (api *networkReadAPI) routersList(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers") {
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	overview, err := api.store.DevicesStatus(ctx, api.now())
	if err != nil {
		api.internal500(w, "/api/routers", err)
		return
	}
	data := make([]routerStatusJSON, 0, len(overview.Routers))
	for _, d := range overview.Routers {
		data = append(data, routerStatusJSON{
			d.ID, d.Name, d.Host, d.Status, isoPtrTime(d.LastSeenAt),
			isoPtrTime(d.LastCheckedAt), d.LastTestStatus,
			d.Reachability, d.LatencyMs})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []routerStatusJSON `json:"data"`
	}{data})
}

type routerPublicJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Host       string  `json:"host"`
	Username   string  `json:"username"`
	Protocol   string  `json:"protocol"`
	Status     string  `json:"status"`
	LastSeenAt *string `json:"lastSeenAt"`
	CreatedAt  string  `json:"createdAt"`
}

func (api *networkReadAPI) routerDetail(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers/{id}") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeFase1Error(w, http.StatusNotFound, "ROUTER_NOT_FOUND",
			"Router tidak ditemukan.")
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	router, err := api.store.RouterByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/routers/{id}", err)
		return
	}
	if router == nil {
		writeFase1Error(w, http.StatusNotFound, "ROUTER_NOT_FOUND",
			"Router tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data routerPublicJSON `json:"data"`
	}{routerPublicJSON{router.ID, router.Name, router.Host,
		router.Username, router.Protocol, router.Status,
		isoPtrTime(router.LastSeenAt), isoTime(router.CreatedAt)}})
}

// rawRows mengurai JSON mentah routerproxy menjadi baris objek;
// bukan array -> nil (legacy client: getPppActive/getQueues/
// getInterfaces [] bila bukan array).
// marshalNoEscape: json.Marshal biasa meng-escape <>&
// (\u003c) sedangkan writeFase1JSON SetEscapeHTML(false)
// persis JSON.stringify legacy; MarshalJSON kustom wajib ini.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func rawRows(data []byte) []map[string]any {
	var arr []any
	if err := json.Unmarshal(data, &arr); err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		} else {
			out = append(out, map[string]any{})
		}
	}
	return out
}

func rawStr(d map[string]any, key, def string) string {
	if s, ok := d[key].(string); ok {
		return s
	}
	return def
}

func rawNum(d map[string]any, key string) float64 {
	n := fase1.JSNumber(d[key])
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}

func rawBool(d map[string]any, key string) bool {
	return d[key] == true || d[key] == "true"
}

// formatRouterOsUptime port persis dashboard/routers.ts.
func formatRouterOsUptime(raw string) string {
	units := map[byte]float64{'w': 604800, 'd': 86400, 'h': 3600, 'm': 60, 's': 1}
	var seconds float64
	matched := false
	re := regexp.MustCompile(`(\d+)([wdhms])`)
	for _, m := range re.FindAllStringSubmatch(raw, -1) {
		n, _ := strconv.ParseFloat(m[1], 64)
		seconds += n * units[m[2][0]]
		matched = true
	}
	if !matched {
		if raw == "" {
			return "-"
		}
		return raw
	}
	var parts []string
	rest := seconds
	for _, u := range []struct {
		size  float64
		label string
	}{{86400, "hari"}, {3600, "jam"}, {60, "menit"}, {1, "detik"}} {
		n := math.Floor(rest / u.size)
		rest -= n * u.size
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", int64(n), u.label))
		}
		if len(parts) == 2 {
			break
		}
	}
	if len(parts) == 0 {
		return "0 detik"
	}
	return strings.Join(parts, " ")
}

type pppoeSessionJSON struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Service         string  `json:"service"`
	CallerID        string  `json:"callerId"`
	Address         string  `json:"address"`
	Uptime          string  `json:"uptime"`
	UptimeHuman     string  `json:"uptimeHuman"`
	SessionID       *string `json:"sessionId,omitempty"`
	CustomerName    *string `json:"customerName,omitempty"`
	CustomerAddress *string `json:"customerAddress,omitempty"`
}

func filterPppoeSessions(list []pppoeSessionJSON, q string) []pppoeSessionJSON {
	if strings.TrimSpace(q) == "" {
		return list
	}
	lower := strings.ToLower(strings.TrimSpace(q))
	out := []pppoeSessionJSON{}
	for _, s := range list {
		if strings.Contains(strings.ToLower(s.Name), lower) ||
			strings.Contains(strings.ToLower(s.Address), lower) ||
			strings.Contains(strings.ToLower(s.CallerID), lower) ||
			(s.CustomerName != nil &&
				strings.Contains(strings.ToLower(*s.CustomerName), lower)) {
			out = append(out, s)
		}
	}
	return out
}

func mockPppoeSessions() []pppoeSessionJSON {
	out := make([]pppoeSessionJSON, 0, 69)
	for i := 0; i < 69; i++ {
		name := fmt.Sprintf("Pelanggan Runsnet %d", i+1)
		out = append(out, pppoeSessionJSON{
			ID:       fmt.Sprintf("*%X", i+1),
			Name:     fmt.Sprintf("1706000%d@runsnet.id", 1100+i),
			Service:  "pppoe",
			CallerID: fmt.Sprintf("98:7D:DD:6D:%02X:A7", (i+10)%256),
			Address:  fmt.Sprintf("172.16.15.%d", 254-(i%250)),
			Uptime:   fmt.Sprintf("%dh%dm", i/10+1, (i*7)%60),
			UptimeHuman: fmt.Sprintf("%d jam %d menit",
				i/10+1, (i*7)%60),
			CustomerName: &name,
		})
	}
	return out
}

func (api *networkReadAPI) routerPppoe(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers/{id}/pppoe") {
		return
	}
	id := r.PathValue("id")
	q := jsSlice(r.URL.Query().Get("q"), 100)
	write := func(sessions []pppoeSessionJSON) {
		if sessions == nil {
			sessions = []pppoeSessionJSON{}
		}
		writeFase1JSON(w, http.StatusOK, struct {
			Data []pppoeSessionJSON `json:"data"`
		}{filterPppoeSessions(sessions, q)})
	}
	if strings.HasPrefix(id, "router-") || api.demo {
		write(mockPppoeSessions())
		return
	}
	if !looseUUIDRe.MatchString(id) {
		write(nil)
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	state, err := api.store.RouterCredsState(ctx, id)
	if err != nil {
		api.internal500(w, "/api/routers/{id}/pppoe", err)
		return
	}
	if !state.Exists || state.Status != "aktif" {
		write(nil)
		return
	}
	if !state.CredsOK || api.routers == nil {
		// Dekripsi/sanitasi host legacy gagal sebelum baca:
		// error naik 500 (bukan ditelan []).
		api.internal500(w, "/api/routers/{id}/pppoe",
			fmt.Errorf("kredensial router tidak sah"))
		return
	}
	// Gagal baca router ditelan [] + gagal query pelanggan []
	// persis legacy; keduanya paralel, hasil sama.
	type custResult struct {
		customers []store.PppoeCustomer
	}
	custCh := make(chan custResult, 1)
	go func() {
		customers, err := api.store.PppoeCustomers(ctx)
		if err != nil {
			customers = nil
		}
		custCh <- custResult{customers}
	}()
	data, readErr := api.routers.Read(ctx, id, "/rest/ppp/active", url.Values{})
	customers := (<-custCh).customers
	if readErr == nil && !json.Valid(data) {
		readErr = fmt.Errorf("jawaban router bukan JSON")
	}
	if readErr != nil {
		write(nil)
		return
	}
	byUsername := map[string]store.PppoeCustomer{}
	for _, c := range customers {
		if c.Username != "" {
			byUsername[strings.ToLower(strings.TrimSpace(c.Username))] = c
		}
	}
	sessions := []pppoeSessionJSON{}
	for _, d := range rawRows(data) {
		name := rawStr(d, "name", "")
		uptime := rawStr(d, "uptime", "")
		sessionID := rawStr(d, "session-id", "")
		s := pppoeSessionJSON{
			ID: rawStr(d, ".id", ""), Name: name,
			Service:  rawStr(d, "service", "pppoe"),
			CallerID: rawStr(d, "caller-id", ""),
			Address:  rawStr(d, "address", ""),
			Uptime:   uptime, UptimeHuman: formatRouterOsUptime(uptime),
			SessionID: &sessionID,
		}
		if cust, ok := byUsername[strings.ToLower(strings.TrimSpace(name))]; ok {
			cn := cust.Name
			s.CustomerName = &cn
			if cust.Address != nil && *cust.Address != "" {
				s.CustomerAddress = cust.Address
			}
		}
		sessions = append(sessions, s)
	}
	write(sessions)
}

type queuePair struct {
	Upload   float64 `json:"upload"`
	Download float64 `json:"download"`
}

type queueJSON struct {
	ID       string    `json:"id"`
	RouterID string    `json:"routerId"`
	Name     string    `json:"name"`
	Target   string    `json:"target"`
	MaxLimit queuePair `json:"maxLimit"`
	Rate     queuePair `json:"rate"`
	Bytes    queuePair `json:"bytes"`
	Dropped  int       `json:"dropped"`
	Disabled bool      `json:"disabled"`
	Comment  *string   `json:"comment,omitempty"`
}

var networkBpsRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)([kKmMgG]?)$`)

func parseNetworkBps(v string) float64 {
	m := networkBpsRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return 0
	}
	mult := map[string]float64{"": 1, "k": 1e3, "m": 1e6, "g": 1e9}[strings.ToLower(m[2])]
	n, _ := strconv.ParseFloat(m[1], 64)
	return jsRound(n * mult)
}

func queuePairOf(v string) queuePair {
	parts := strings.Split(v, "/")
	u, d := "", ""
	if len(parts) > 0 {
		u = parts[0]
	}
	if len(parts) > 1 {
		d = parts[1]
	}
	return queuePair{parseNetworkBps(u), parseNetworkBps(d)}
}

func filterQueues(queues []queueJSON, q, status string) []queueJSON {
	words := strings.Fields(strings.ToLower(q))
	out := []queueJSON{}
	for _, queue := range queues {
		if status == "active" && queue.Disabled {
			continue
		}
		if status == "disabled" && !queue.Disabled {
			continue
		}
		comment := ""
		if queue.Comment != nil {
			comment = *queue.Comment
		}
		haystack := strings.ToLower(queue.Name + " " + queue.Target + " " + comment)
		ok := true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				ok = false
			}
		}
		if ok {
			out = append(out, queue)
		}
	}
	return out
}

func (api *networkReadAPI) routerQueues(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers/{id}/queues") {
		return
	}
	id := r.PathValue("id")
	q := jsSlice(r.URL.Query().Get("q"), 100)
	status := r.URL.Query().Get("status")
	if status != "all" && status != "active" && status != "disabled" {
		status = "all"
	}
	write := func(queues []queueJSON) {
		writeFase1JSON(w, http.StatusOK, struct {
			Data []queueJSON `json:"data"`
		}{filterQueues(queues, q, status)})
	}
	if strings.HasPrefix(id, "router-") || api.demo {
		// Mock legacy generateMockSimpleQueues(id, []) = [].
		write([]queueJSON{})
		return
	}
	if !looseUUIDRe.MatchString(id) {
		write([]queueJSON{})
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	state, err := api.store.RouterCredsState(ctx, id)
	if err != nil {
		api.internal500(w, "/api/routers/{id}/queues", err)
		return
	}
	if !state.Exists {
		write([]queueJSON{})
		return
	}
	if !state.CredsOK || api.routers == nil {
		api.internal500(w, "/api/routers/{id}/queues",
			fmt.Errorf("kredensial router tidak sah"))
		return
	}
	// Tanpa cek status aktif legacy: router nonaktif dicoba
	// gateway Go dan gagal -> 500 (beda pppoe, jangan seragamkan).
	data, err := api.routers.Read(ctx, id, "/rest/queue/simple", url.Values{})
	if err == nil && !json.Valid(data) {
		err = fmt.Errorf("jawaban router bukan JSON")
	}
	if err != nil {
		api.internal500(w, "/api/routers/{id}/queues", err)
		return
	}
	queues := []queueJSON{}
	for _, d := range rawRows(data) {
		queue := queueJSON{
			ID: rawStr(d, ".id", ""), RouterID: id,
			Name: rawStr(d, "name", ""), Target: rawStr(d, "target", ""),
			MaxLimit: queuePairOf(rawStr(d, "max-limit", "")),
			Rate:     queuePairOf(rawStr(d, "rate", "")),
			Bytes:    queuePairOf(rawStr(d, "bytes", "")),
			Disabled: rawBool(d, "disabled"),
		}
		if comment := rawStr(d, "comment", ""); comment != "" {
			queue.Comment = &comment
		}
		queues = append(queues, queue)
	}
	write(queues)
}

func (api *networkReadAPI) routerService(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers/{id}/service") {
		return
	}
	id := r.PathValue("id")
	service := r.URL.Query().Get("name")
	if service != "www" && service != "api" {
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"VALIDATION_ERROR", "name harus www atau api.")
		return
	}
	if !looseUUIDRe.MatchString(id) {
		// Query kredensial legacy eq uuid kolom: id bukan UUID
		// = error DB naik 500, bukan 404.
		api.internal500(w, "/api/routers/{id}/service",
			fmt.Errorf("id router bukan uuid"))
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	state, err := api.store.RouterCredsState(ctx, id)
	if err != nil {
		api.internal500(w, "/api/routers/{id}/service", err)
		return
	}
	if !state.Exists {
		writeFase1Error(w, http.StatusNotFound, "ROUTER_NOT_FOUND",
			"Router tidak ditemukan.")
		return
	}
	if !state.CredsOK || api.routers == nil {
		api.internal500(w, "/api/routers/{id}/service",
			fmt.Errorf("kredensial router tidak sah"))
		return
	}
	data, err := api.routers.Read(ctx, id, "/rest/ip/service",
		url.Values{"name": {service}})
	if err == nil && !json.Valid(data) {
		err = fmt.Errorf("jawaban router bukan JSON")
	}
	if err != nil {
		api.internal500(w, "/api/routers/{id}/service", err)
		return
	}
	address := ""
	if rows := rawRows(data); len(rows) > 0 {
		address = rawStr(rows[0], "address", "")
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Address string `json:"address"`
		} `json:"data"`
	}{Data: struct {
		Address string `json:"address"`
	}{address}})
}
