package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/cpe"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/ontweb"
	"noc-isp/backend/internal/store"
)

// Batch 20 CRUD OLT/ONU/CPE/ONT + secrets 11 endpoint Jalur A:
// POST/PUT/DELETE olts, match, onu-changes POST, onus map
// POST/PUT/DELETE, cpe/tasks POST, cpe/{id}/secrets GET,
// ont-web/settings PUT. Flag pecah 6 literal "1" bawaan mati
// app-saja, urutan nyala (sisa 165->154): GO_ONU_MAP (3,
// ->162), GO_OLT_MATCH_CHANGES (2, ->160), GO_CPE_TASKS (1,
// ->159), GO_OLT_CRUD (3, ->156), GO_ONT_WEB_SETTINGS (1,
// ->155), GO_CPE_SECRETS (1, ->154 terakhir). Go tidak
// membaca flag. Guard persis legacy: router:manage 4,
// cpe:manage 7, permission sebelum validasi; api-key read
// tertolak mutasi, GET secrets boleh api-key read pemilik
// cpe:manage (Q3). Audit persis legacy termasuk nol audit
// kegagalan: withAudit fail-open 2xx (CRUD, tasks, secrets,
// ont settings; secrets fail-open Q3 ditahan flag), audit
// service transaksi fail-closed (match/onu-changes/map/
// task CPE) target/detail mentah kecuali nilai berkunci
// mirip-secret diredaksi (deviasi sadar nol secret audit).
// Enkripsi EncryptCredential Batch 19; kunci per jalur
// fail-closed dari env proses (Q1/Q2): jalur A OLT hanya
// DEVICE_SECRET trim (tanpa fallback), jalur B ONT
// DEVICE_SECRET trim || ROUTER_SECRET_KEY mentah persis
// legacy; secret tergabung config collector tidak dipakai
// handler ini. Cap body 16 KiB, cpe/tasks 64 KiB, 413
// tercatat; body diabaikan legacy dicap handler Go-direct
// saja (proxy membuang body DELETE/GET sebelum ke Go,
// persis legacy mengabaikannya; Dewi minor 3). Uji OLT
// HTTP/telnet: blocked-IP metadata/link-local literal +
// hasil resolusi ditolak sebelum dial/Basic/sandi telnet
// (S1 Galang, helper deviceprobe.ResolveOnce), loopback/
// privat/LAN tetap boleh. Proxy
// timeout per grup pola explorer, ctx handler di bawahnya.
// Log hanya kelas error + templat teredaksi, tanpa id/host/
// username/sandi/PPPoE/serial/SSID. Secret plaintext hanya
// keluar respons secrets untuk yang berhak.

const (
	batch20BodyCap      = 16 << 10
	batch20TasksBodyCap = 64 << 10
)

type Batch20Store interface {
	OltByID(ctx context.Context, id string) (*store.OltPublic, error)
	OnuByID(ctx context.Context, id string) (*store.OnuRow, error)
	UnmappedOnus(ctx context.Context, oltID string) ([]store.UnmappedOnu, error)
	ChangeCustomers(ctx context.Context) ([]store.ChangeCustomer, error)
	BillingRows(ctx context.Context) ([]store.BillingRow, error)
	ActiveRouterIDs(ctx context.Context) ([]string, error)
	OntWebSettings(ctx context.Context) (store.OntWebSettingsView, error)
	CreateOlt20(ctx context.Context, name, host, brand, driver, username, passwordEnc string) (*store.OltPublic, error)
	OltCreds20(ctx context.Context, id string) (*store.OltCreds20, error)
	UpdateOlt20(ctx context.Context, id string, fields map[string]string, passwordEnc *string) (*store.OltPublic, error)
	DeleteOlt20(ctx context.Context, id string) (bool, error)
	MatchInputs(ctx context.Context, oltID string) ([]store.MatchOnuRow, []store.FreeCustomerRow, []string, error)
	ApplyMatch20(ctx context.Context, userID, oltID string, claims []store.MatchClaim, matched, ambiguous, unmatched int, pairs any, now time.Time) (int, error)
	ApplyOnuChange20(ctx context.Context, userID, oltID, onuID, customerID string, oldOnuID *string, detail any) error
	MapOnu20(ctx context.Context, userID, onuID string, customerID *string, now time.Time) error
	CreateWifiTasks20(ctx context.Context, userID, customerID, ssid, password string) ([]store.CpeTask20Row, error)
	FinishWifiTasks20(ctx context.Context, tasks []store.CpeTask20Row, status string) error
	CpeCustomer20(ctx context.Context, id string) (*store.CpeCustomerRow, error)
	CreateDiagnosticTask20(ctx context.Context, userID string, customer store.CpeCustomerRow, action string, parameters any, auditParameters any) (*store.CpeTask20Row, error)
	FinishCpeTask20(ctx context.Context, taskID, status string, payload json.RawMessage, now time.Time) error
	SaveOntWebSettings20(ctx context.Context, userID string, in store.OntWebSave20, now time.Time) (store.OntWebSettingsView, error)
	SaveDeviceTest(ctx context.Context, r store.DeviceTestRecord) error
}

type batch20API struct {
	store   Batch20Store
	routers RouterReader
	env     func(string) string
	logger  *slog.Logger
	now     func() time.Time

	genieClient func(cfg genieConfig, timeoutMs int) genieNbi
	// Fake tes; kosong = transport nyata.
	telnetLogin func(ctx context.Context, host, username, password string) telnetLoginResult
	oltHTTPTest func(ctx context.Context, host string, port int, tls bool, username, password string) oltHTTP20Result
	rawNBI      func(ctx context.Context, nbiURL, deviceID string, taskName, parameterValues any) (int, any, error)
}

type oltHTTP20Result struct {
	OK         bool
	Code       string
	Message    string
	StatusCode *int
	LatencyMs  *int
	Endpoint   string
}

func registerBatch20(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch20API{
		store: opts.Batch20, routers: opts.Routers, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		genieClient: func(cfg genieConfig, timeoutMs int) genieNbi {
			return cfg.client(timeoutMs)
		},
		telnetLogin: realTelnetLogin,
		oltHTTPTest: realOltHTTPTest20,
		rawNBI:      realRawNBI20,
	}
	if opts.Batch20GenieClient != nil {
		api.genieClient = opts.Batch20GenieClient
	}
	if opts.Batch20TelnetLogin != nil {
		api.telnetLogin = opts.Batch20TelnetLogin
	}
	if opts.Batch20OltHTTPTest != nil {
		api.oltHTTPTest = opts.Batch20OltHTTPTest
	}
	if opts.Batch20RawNBI != nil {
		api.rawNBI = opts.Batch20RawNBI
	}
	guard := opts.Guard
	router := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermRouterManage})(h)
	}
	cpe := func(h http.Handler) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	audit := func(action string, h http.HandlerFunc) http.Handler {
		return guard.WithAudit(AuditOptions{Action: action})(h)
	}
	// Rute yang stub 405-nya di network_read.go Batch 16
	// didaftarkan di sana memanggil handler ini lewat
	// opts.Batch20 (mux yang sama, satu pola satu handler);
	// di sini hanya rute baru: match + secrets.
	mux.Handle("POST /api/olts/{id}/match", router(api.oltMatch))
	mux.Handle("/api/olts/{id}/match", methodNotAllowed("POST"))
	mux.Handle("GET /api/cpe/{id}/secrets",
		cpe(audit("cpe-secret-viewed", api.cpeSecrets)))
	mux.Handle("/api/cpe/{id}/secrets", methodNotAllowed("GET, HEAD"))
	_ = audit
}

// batch20Handlers dipakai registerNetworkRead untuk method
// Batch 20 pada pola Batch 16 yang sudah ada.
func batch20Handlers(opts Options) *batch20API {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch20API{
		store: opts.Batch20, routers: opts.Routers, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		genieClient: func(cfg genieConfig, timeoutMs int) genieNbi {
			return cfg.client(timeoutMs)
		},
		telnetLogin: realTelnetLogin,
		oltHTTPTest: realOltHTTPTest20,
		rawNBI:      realRawNBI20,
	}
	if opts.Batch20GenieClient != nil {
		api.genieClient = opts.Batch20GenieClient
	}
	if opts.Batch20TelnetLogin != nil {
		api.telnetLogin = opts.Batch20TelnetLogin
	}
	if opts.Batch20OltHTTPTest != nil {
		api.oltHTTPTest = opts.Batch20OltHTTPTest
	}
	if opts.Batch20RawNBI != nil {
		api.rawNBI = opts.Batch20RawNBI
	}
	return api
}

func (api *batch20API) logErr(template string, err error) {
	api.logger.Error("batch20 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch20API) internal500(w http.ResponseWriter, template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func (api *batch20API) readCap(w http.ResponseWriter, r *http.Request, capBytes int64, template string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, tooLarge, err := readCappedBody(r, capBytes)
	if err != nil {
		api.internal500(w, template, err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	return body, true
}

// capOnly: body diabaikan legacy, cap pola baku handler
// (Go-direct; lewat proxy body DELETE/GET dibuang proxy
// sebelum ke Go jadi tidak 413, persis legacy).
func (api *batch20API) capOnly(w http.ResponseWriter, r *http.Request, template string) bool {
	_, ok := api.readCap(w, r, batch20BodyCap, template)
	return ok
}

// readJson20: readJson legacy 415/400 + cap.
func (api *batch20API) readJson20(w http.ResponseWriter, r *http.Request, capBytes int64, template string) (any, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, false
	}
	body, ok := api.readCap(w, r, capBytes, template)
	if !ok {
		return nil, false
	}
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeFase1Error(w, 400, "INVALID_JSON", "Send valid JSON.")
		return nil, false
	}
	return raw, true
}

// --- kunci per jalur (Q1/Q2) ---

// secretA: jalur A OLT, DEVICE_SECRET trim saja.
func (api *batch20API) secretA() string {
	return fase1.JSTrim(api.env("DEVICE_SECRET"))
}

// secretB: jalur B ONT, DEVICE_SECRET trim ||
// ROUTER_SECRET_KEY mentah tanpa trim persis legacy.
func (api *batch20API) secretB() string {
	if s := fase1.JSTrim(api.env("DEVICE_SECRET")); s != "" {
		return s
	}
	return api.env("ROUTER_SECRET_KEY")
}

// --- validasi zod setara ---

func strField20(obj map[string]any, field string, required, trim bool, min, max int, minMsg, maxMsg string) (string, bool, []validationDetail) {
	v, present := obj[field]
	if !present {
		if required {
			return "", false, []validationDetail{{field,
				"Invalid input: expected string, received undefined"}}
		}
		return "", false, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return "", true, []validationDetail{{field,
			"Invalid input: expected string, received " + jsTypeName(v)}}
	}
	if trim {
		s = fase1.JSTrim(s)
	}
	var details []validationDetail
	if min >= 0 && fase1.JSStringLength(s) < min {
		msg := minMsg
		if msg == "" {
			msg = fmt.Sprintf("Too small: expected string to have >=%d characters", min)
		}
		details = append(details, validationDetail{field, msg})
	}
	if max >= 0 && fase1.JSStringLength(s) > max {
		msg := maxMsg
		if msg == "" {
			msg = fmt.Sprintf("Too big: expected string to have <=%d characters", max)
		}
		details = append(details, validationDetail{field, msg})
	}
	return s, true, details
}

func write422(w http.ResponseWriter, details []validationDetail) {
	writeValidationWithMessage(w, "Check the supplied fields.", details)
}

type oltInput20 struct {
	fields   map[string]string // name/host/brand/driver/username ter-trim terkirim
	password *string
}

var oltFieldSpecs = []struct {
	name     string
	min, max int
}{
	{"name", 1, 100}, {"host", 1, 255}, {"brand", 1, 50},
	{"driver", 1, 50}, {"username", 1, 100},
}

func parseOltInput20(raw any, partial bool) (oltInput20, []validationDetail) {
	out := oltInput20{fields: map[string]string{}}
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return out, []validationDetail{expectedObjectDetail(raw)}
	}
	allowed := map[string]bool{"password": true}
	for _, f := range oltFieldSpecs {
		allowed[f.name] = true
	}
	var details []validationDetail
	for _, f := range oltFieldSpecs {
		v, present, d := strField20(obj, f.name, !partial, true, f.min, f.max, "", "")
		details = append(details, d...)
		if present && len(d) == 0 {
			out.fields[f.name] = v
		} else if present {
			out.fields[f.name] = v
		}
	}
	if v, present, d := strField20(obj, "password", !partial, false, 1, 100, "", ""); present {
		details = append(details, d...)
		vv := v
		out.password = &vv
	} else {
		details = append(details, d...)
	}
	// Urutan detail zod: field skema, kunci asing, refine.
	details = append(details, unrecognizedKeyDetails(obj, allowed)...)
	if partial {
		known := false
		for k := range obj {
			if allowed[k] {
				known = true
			}
		}
		if !known {
			details = append(details, validationDetail{"", "Isi minimal satu field."})
		}
	}
	return out, details
}

func oltPublic20JSON(o *store.OltPublic) *store.Obj {
	obj := store.NewObj()
	obj.Set("id", o.ID).Set("name", o.Name).Set("host", o.Host).
		Set("brand", o.Brand).Set("driver", o.Driver).
		Set("username", o.Username).Set("status", o.Status).
		Set("lastSeenAt", isoPtrTime(o.LastSeenAt)).
		Set("createdAt", isoTime(o.CreatedAt))
	return obj
}

// --- uji koneksi CRUD OLT ---

// testOlt20: testOltConnection legacy. Gagal = (code,msg)
// untuk 400 ApiError; cabang HTTP selalu record.
func (api *batch20API) testOlt20(ctx context.Context, host, driver, username, password string) (string, string, bool) {
	if driver == hsgqTelnetDriverName {
		r := api.telnetLogin(ctx, host, username, password)
		if !r.OK {
			return r.Code, deviceprobe.RedactSecrets(r.Message, username, password), false
		}
		return "", "", true
	}
	// parseTelnetHost legacy mengupas host:port; host
	// berskema gagal parse -> host trim utuh, port 80
	// kecuali ada ":" (target?.port ?? 80).
	parsedHost, parsedPort, parsed := parseTelnetHost(host)
	effHost := fase1.JSTrim(host)
	effPort := 80
	if parsed {
		effHost = parsedHost
	}
	if strings.Contains(host, ":") {
		if parsed {
			effPort = parsedPort
		} else {
			effPort = 80
		}
	}
	// parseTarget di dalam tester: skema https lolos,
	// port host menang atas port pemanggil.
	target := deviceprobe.ParseTarget(effHost)
	recordHost := effHost
	// Dewi minor 4 persis legacy: port record = port
	// pemanggil service (effPort; host berskema 80), port
	// dial = port target host bila ada (tester legacy).
	recordPort := effPort
	dialPort := effPort
	tlsFlag := false
	if target != nil {
		recordHost = target.Host
		if target.Port != nil {
			dialPort = *target.Port
		}
		if target.UseTLS != nil {
			tlsFlag = *target.UseTLS
		} else {
			tlsFlag = dialPort == 443 || dialPort == 8443
		}
	}
	var res oltHTTP20Result
	if target == nil {
		res = oltHTTP20Result{Code: "INVALID_HOST",
			Message:  invalidHostMsg20,
			Endpoint: "-"}
	} else if dialPort < 1 || dialPort > 65535 {
		res = oltHTTP20Result{Code: "INVALID_PORT",
			Message:  fmt.Sprintf("Port %d tidak valid: harus bilangan bulat 1-65535.", dialPort),
			Endpoint: "-"}
	} else {
		res = api.oltHTTPTest(ctx, recordHost, dialPort, tlsFlag, username, password)
	}
	// Record selalu cabang HTTP (gagal simpan diam),
	// testedBy/deviceId NULL, endpoint/message teredaksi.
	raw := clientTestRaw{OK: res.OK, Message: res.Message,
		Code: res.Code, HasCode: res.Code != "",
		StatusCode: res.StatusCode, LatencyMs: res.LatencyMs,
		EndpointTested: res.Endpoint, HasEndpoint: res.Endpoint != ""}
	if res.OK {
		raw.Code, raw.HasCode = "OK", true
		// Details sukses legacy {info:"OLT terhubung"}.
		raw.Data = store.NewObj().Set("info", "OLT terhubung")
	}
	recordClientTest(ctx, api.store, api.now, "olt", tlsFlag,
		"real", raw, recordHost, recordPort, username, password, "", nil)
	if !res.OK {
		code := res.Code
		if code == "" {
			code = "HTTP_ERROR"
		}
		return code, deviceprobe.RedactSecrets(res.Message, username, password), false
	}
	return "", "", true
}

// realOltHTTPTest20: tester device-connection cabang olt
// mode real (port 23 handshake saja, Basic hanya bila
// username+password, redirect manual, timeout 8 detik).
func realOltHTTPTest20(ctx context.Context, host string, port int, useTLS bool, username, password string) oltHTTP20Result {
	return realOltHTTPTest20Net(ctx, host, port, useTLS, username, password, nil, nil)
}

func realOltHTTPTest20Net(ctx context.Context, host string, port int, useTLS bool, username, password string,
	lookup ipLookupFunc, dialFn ipDialFunc) oltHTTP20Result {
	start := time.Now()
	elapsed := func() *int {
		ms := int(time.Since(start) / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		return &ms
	}
	endpoint := fmt.Sprintf("GET %s://%s:%d/api/v1/system",
		map[bool]string{true: "https", false: "http"}[useTLS], host, port)
	if port == 23 {
		endpoint = fmt.Sprintf("TELNET handshake %s:23", host)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// Resolve sekali + cek blocked-IP literal/hasil
	// resolusi (S1 Galang: hostname ber-DNS metadata/
	// link-local berhenti sebelum dial, Basic/sandi
	// tersimpan tidak terkirim; loopback/privat/LAN
	// boleh), dial IP hasil anti-rebinding.
	ip, rerr := deviceprobe.ResolveOnce(ctx, host, lookup)
	if errors.Is(rerr, deviceprobe.ErrBlockedIP) {
		return oltHTTP20Result{Code: "INVALID_HOST",
			Endpoint: endpoint, Message: invalidHostMsg20}
	}
	if rerr != nil {
		return oltHTTP20Result{Code: "DNS_ERROR", LatencyMs: elapsed(),
			Endpoint: endpoint,
			Message:  fmt.Sprintf("Host %s tidak ditemukan. Pastikan alamat IP atau domain benar.", host)}
	}
	dial := func(dctx context.Context) (net.Conn, error) {
		return dialOltIP(dctx, ip, port, dialFn)
	}
	mapErr := func(err error) oltHTTP20Result {
		switch {
		case errors.Is(err, context.DeadlineExceeded) ||
			strings.Contains(strings.ToLower(err.Error()), "timeout"):
			ms := 8000
			return oltHTTP20Result{Code: "TIMEOUT", LatencyMs: &ms, Endpoint: endpoint,
				Message: fmt.Sprintf("Timeout 8000ms: host %s:%d tidak merespons. Periksa rute jaringan.", host, port)}
		case errors.Is(err, syscall.ECONNRESET) || strings.Contains(err.Error(), "ECONNRESET"):
			return oltHTTP20Result{Code: "CONNECTION_REFUSED", LatencyMs: elapsed(), Endpoint: endpoint,
				Message: fmt.Sprintf("Koneksi di-reset oleh %s:%d. Port ini kemungkinan adalah layanan router MikroTik yang membatasi IP (address allowlist), bukan OLT.", host, port)}
		case errors.Is(err, syscall.ECONNREFUSED):
			return oltHTTP20Result{Code: "CONNECTION_REFUSED", LatencyMs: elapsed(), Endpoint: endpoint,
				Message: fmt.Sprintf("Koneksi ditolak (Connection Refused) pada port %d.", port)}
		default:
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) {
				return oltHTTP20Result{Code: "DNS_ERROR", LatencyMs: elapsed(), Endpoint: endpoint,
					Message: fmt.Sprintf("Host %s tidak ditemukan. Pastikan alamat IP atau domain benar.", host)}
			}
			// Pesan transport disaring generik (alamat dial
			// tidak diteruskan; deviasi minor-2 Batch 18).
			return oltHTTP20Result{Code: "HTTP_ERROR", LatencyMs: elapsed(), Endpoint: endpoint,
				Message: fmt.Sprintf("Gagal menghubungi %s:%d: fetch failed", host, port)}
		}
	}
	if port == 23 {
		conn, err := dial(ctx)
		if err != nil {
			return mapErr(err)
		}
		conn.Close()
		return oltHTTP20Result{OK: true, Code: "OK", LatencyMs: elapsed(),
			Endpoint: endpoint, Message: "Sukses: handshake TCP/Telnet OLT diterima."}
	}
	transport := &http.Transport{
		Proxy: nil, DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dial(dctx)
		},
		// Legacy fetch memverifikasi TLS; ServerName host
		// asli walau dial IP hasil resolusi.
		TLSClientConfig: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
	}
	client := &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	scheme := "http"
	if useTLS {
		scheme = "https"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s://%s:%d/api/v1/system", scheme, host, port), nil)
	if err != nil {
		return mapErr(err)
	}
	req.Header.Set("Accept", "application/json")
	if username != "" && password != "" {
		req.Header.Set("Authorization", "Basic "+
			base64.StdEncoding.EncodeToString([]byte(username+":"+password)))
	}
	res, err := client.Do(req)
	if err != nil {
		return mapErr(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	status := res.StatusCode
	fail := func(code, msg string) oltHTTP20Result {
		return oltHTTP20Result{Code: code, Message: msg,
			StatusCode: &status, LatencyMs: elapsed(), Endpoint: endpoint}
	}
	if status == 401 || status == 403 {
		return fail("AUTH_FAILED",
			fmt.Sprintf("Autentikasi gagal %d: periksa username/password untuk %s.", status, username))
	}
	if status >= 500 {
		return fail("HTTP_ERROR", fmt.Sprintf("OLT menjawab HTTP %d.", status))
	}
	if status == 404 {
		return fail("HTTP_ERROR",
			"Web API OLT tidak ditemukan (HTTP 404). Bila OLT hanya punya CLI telnet, pilih driver hsgq-telnet; bila bukan, periksa alamat dan port.")
	}
	if strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		return fail("HTTP_ERROR",
			"Perangkat mengembalikan halaman HTML biasa (bukan REST API JSON). OLT seri XE ini hanya menyediakan antarmuka Web GUI biasa atau CLI telnet, tanpa REST API JSON. Gunakan driver hsgq-telnet.")
	}
	return oltHTTP20Result{OK: true, Code: "OK", StatusCode: &status,
		LatencyMs: elapsed(), Endpoint: endpoint,
		Message: "Sukses: Web API OLT menjawab."}
}

// --- CRUD OLT ---

func (api *batch20API) oltCreate(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts"
	raw, ok := api.readJson20(w, r, batch20BodyCap, template)
	if !ok {
		return
	}
	input, details := parseOltInput20(raw, false)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctxTimeout(r, 15*time.Second)
	defer cancel()
	if r.URL.Query().Get("skipTest") != "1" {
		if code, msg, ok := api.testOlt20(ctx, input.fields["host"],
			input.fields["driver"], input.fields["username"], *input.password); !ok {
			writeFase1Error(w, 400, code, msg)
			return
		}
	}
	enc, err := collector.EncryptCredential(*input.password, api.secretA())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	olt, err := api.store.CreateOlt20(ctx, input.fields["name"],
		input.fields["host"], input.fields["brand"], input.fields["driver"],
		input.fields["username"], enc)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	AnnotateAudit(r.Context(), "/api/olts/"+olt.ID, nil)
	w.Header().Set("Location", "/api/olts/"+olt.ID)
	out := store.NewObj()
	out.Set("data", oltPublic20JSON(olt))
	writeFase1JSON(w, http.StatusCreated, out)
}

func (api *batch20API) oltUpdate(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}"
	rawID := r.PathValue("id")
	AnnotateAudit(r.Context(), "/api/olts/"+rawID, nil)
	if !zodUUIDRe.MatchString(rawID) {
		writeUUID422(w)
		return
	}
	raw, ok := api.readJson20(w, r, batch20BodyCap, template)
	if !ok {
		return
	}
	input, details := parseOltInput20(raw, true)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctxTimeout(r, 15*time.Second)
	defer cancel()
	current, err := api.store.OltByID(ctx, rawID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	var creds *store.OltCreds20
	if current != nil {
		creds, err = api.store.OltCreds20(ctx, rawID)
		if err != nil {
			api.internal500(w, template, err)
			return
		}
	}
	if current == nil || creds == nil {
		writeFase1Error(w, 404, "NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	// Kredensial selalu didekripsi jalur A walau skipTest
	// dan walau password diganti (paritas legacy).
	storedPassword, err := collector.DecryptCredential(creds.PasswordEnc, api.secretA())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	merged := func(key, stored string) string {
		if v, ok := input.fields[key]; ok {
			return v
		}
		return stored
	}
	if r.URL.Query().Get("skipTest") != "1" {
		password := storedPassword
		if input.password != nil {
			password = *input.password
		}
		if code, msg, ok := api.testOlt20(ctx,
			merged("host", current.Host), merged("driver", current.Driver),
			merged("username", creds.Username), password); !ok {
			writeFase1Error(w, 400, code, msg)
			return
		}
	}
	var encPtr *string
	if input.password != nil {
		enc, err := collector.EncryptCredential(*input.password, api.secretA())
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		encPtr = &enc
	}
	olt, err := api.store.UpdateOlt20(ctx, rawID, input.fields, encPtr)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if olt == nil {
		writeFase1Error(w, 404, "NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	out := store.NewObj()
	out.Set("data", oltPublic20JSON(olt))
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *batch20API) oltDelete(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}"
	rawID := r.PathValue("id")
	AnnotateAudit(r.Context(), "/api/olts/"+rawID, nil)
	if !api.capOnly(w, r, template) {
		return
	}
	if !zodUUIDRe.MatchString(rawID) {
		writeUUID422(w)
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	deleted, err := api.store.DeleteOlt20(ctx, rawID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if !deleted {
		writeFase1Error(w, 404, "NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- sesi PPPoE + classify (pakai ulang Batch 16) ---

// loadSessions20: loadPppSessions legacy via routerproxy
// in-process; satu router gagal = (nil,false).
func (api *batch20API) loadSessions20(ctx context.Context) ([]pppSession, bool, error) {
	routerIDs, err := api.store.ActiveRouterIDs(ctx)
	if err != nil {
		return nil, false, err
	}
	sessions := []pppSession{}
	for _, routerID := range routerIDs {
		if api.routers == nil {
			return nil, false, nil
		}
		data, err := api.routers.Read(ctx, routerID, "/rest/ppp/active", url.Values{})
		if err == nil && !json.Valid(data) {
			err = fmt.Errorf("jawaban router bukan JSON")
		}
		if err != nil {
			api.logErr("/api/olts/{id}/onu-changes", err)
			return nil, false, nil
		}
		// Legacy getPppActive: bukan array = [], tetapi baris
		// null/bukan objek melempar -> loadPppSessions null
		// (sesi tidak terbaca, tidak menebak).
		var arr []any
		if json.Unmarshal(data, &arr) == nil {
			for _, item := range arr {
				d, isObj := item.(map[string]any)
				if !isObj {
					api.logErr("/api/olts/{id}/onu-changes",
						fmt.Errorf("baris sesi PPPoE bukan objek"))
					return nil, false, nil
				}
				sessions = append(sessions, pppSession{
					rawStr(d, "name", ""), rawStr(d, "caller-id", ""),
					rawStr(d, "address", "")})
			}
		}
	}
	return sessions, true, nil
}

type changeRow20 struct {
	onu      store.UnmappedOnu
	verdict  onuVerdict
	customer *store.ChangeCustomer
	oldOnu   *onuOldRef
}

// classify20: classifyUnmappedOnus legacy di atas store
// Batch 16 (verdict classifyOnuChange yang sama).
func (api *batch20API) classify20(ctx context.Context, oltID string,
	sessions []pppSession, sessionsRead bool) ([]changeRow20, error) {
	unmapped, err := api.store.UnmappedOnus(ctx, oltID)
	if err != nil {
		return nil, err
	}
	customers, err := api.store.ChangeCustomers(ctx)
	if err != nil {
		return nil, err
	}
	billingRows, err := api.store.BillingRows(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string]store.ChangeCustomer{}
	for _, c := range customers {
		byUser[strings.ToLower(fase1.JSTrim(c.PppoeUsername))] = c
	}
	billingList := []billingJSON{}
	seen := map[string]int{}
	for _, b := range billingRows {
		info := billingJSON{b.CustID, b.Name, b.Status, b.Connectivity}
		key := strings.ToLower(fase1.JSTrim(b.CustID))
		if idx, ok := seen[key]; ok {
			billingList[idx] = info
		} else {
			seen[key] = len(billingList)
			billingList = append(billingList, info)
		}
	}
	billingForCode := func(code string) *billingJSON {
		if code == "" {
			return nil
		}
		var hits []billingJSON
		for _, b := range billingList {
			if regexp.MustCompile(`^\d{8,}$`).MatchString(b.CustID) &&
				strings.HasSuffix(b.CustID, code) {
				hits = append(hits, b)
			}
		}
		if len(hits) != 1 {
			return nil
		}
		return &hits[0]
	}
	rows := []changeRow20{}
	for _, o := range unmapped {
		var user string
		if sessionsRead {
			user = sessionNameForOnu(o.Mac, sessions)
		}
		var cust *store.ChangeCustomer
		if user != "" {
			if c, ok := byUser[strings.ToLower(fase1.JSTrim(user))]; ok {
				cust = &c
			}
		}
		var old *onuOldRef
		if cust != nil && cust.OnuID != nil && cust.OnuPon != nil &&
			cust.OnuIdx != nil && cust.OnuStatus != nil {
			old = &onuOldRef{*cust.OnuID, *cust.OnuPon, *cust.OnuIdx, *cust.OnuStatus}
		}
		labelOwner := billingForCode(onuNameCode(o.Description))
		var v onuVerdict
		if !sessionsRead {
			v = onuVerdict{"tanpa_bukti", false,
				"Sesi PPPoE router tidak terbaca; tidak menebak."}
		} else {
			v = classifyOnuChange(o, user, cust, old, labelOwner)
		}
		rowOld := old
		if v.Kind != "ont_diganti" {
			rowOld = nil
		}
		rows = append(rows, changeRow20{o, v, cust, rowOld})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].onu.Pon != rows[j].onu.Pon {
			return rows[i].onu.Pon < rows[j].onu.Pon
		}
		return rows[i].onu.Onu < rows[j].onu.Onu
	})
	return rows, nil
}

// requireOlt20: id zod -> 404 legacy.
func (api *batch20API) requireOlt20(w http.ResponseWriter, ctx context.Context, rawID, template string) bool {
	if !zodUUIDRe.MatchString(rawID) {
		writeUUID422(w)
		return false
	}
	olt, err := api.store.OltByID(ctx, rawID)
	if err != nil {
		api.internal500(w, template, err)
		return false
	}
	if olt == nil {
		writeFase1Error(w, 404, "NOT_FOUND", "OLT tidak ditemukan.")
		return false
	}
	return true
}

// --- match ---

var (
	matchCodeRe       = regexp.MustCompile(`^(\d{3,6})\s*(?:-|$)`)
	matchNamePrefixRe = regexp.MustCompile(`^\d{3,6}\s*-\s*`)
	digitsOnly20Re    = regexp.MustCompile(`^\d+$`)
	nonAlnumRe        = regexp.MustCompile(`[^0-9a-z]`)
)

func matchText(s *string) string {
	if s == nil {
		return ""
	}
	return strings.ToLower(fase1.JSTrim(*s))
}

func pppoeLocal20(u string) string {
	return strings.Split(strings.ToLower(fase1.JSTrim(u)), "@")[0]
}

// matchOnu20: matchOnuToCustomer legacy 5 tingkat.
// exact_sn praktis mati (pelanggan bebas tanpa serial).
func matchOnu20(onu store.MatchOnuRow, free []store.FreeCustomerRow,
	duplicateCodes map[string]bool) (string, string) {
	desc := matchText(onu.Description)
	levels := []struct {
		status string
		test   func(store.FreeCustomerRow) bool
	}{
		{"exact_sn", func(c store.FreeCustomerRow) bool { return false }},
		{"exact_pppoe", func(c store.FreeCustomerRow) bool {
			return desc != "" && strings.ToLower(fase1.JSTrim(c.PppoeUsername)) == desc
		}},
		{"exact_name", func(c store.FreeCustomerRow) bool {
			if desc == "" {
				return false
			}
			name := strings.ToLower(fase1.JSTrim(c.Name))
			if name == desc {
				return true
			}
			if name != matchNamePrefixRe.ReplaceAllString(desc, "") {
				return false
			}
			return !codeContradicts(onu.Description, c.PppoeUsername)
		}},
		{"name_pppoe", func(c store.FreeCustomerRow) bool {
			id := pppoeLocal20(c.PppoeUsername)
			return digitsOnly20Re.MatchString(id) && len(id) >= 8 &&
				strings.Contains(desc, id)
		}},
		{"code_suffix", func(c store.FreeCustomerRow) bool {
			code := onuNameCode(onu.Description)
			id := pppoeLocal20(c.PppoeUsername)
			return code != "" && !duplicateCodes[code] &&
				digitsOnly20Re.MatchString(id) && len(id) >= 8 &&
				strings.HasSuffix(id, code)
		}},
	}
	for _, level := range levels {
		var hits []store.FreeCustomerRow
		for _, c := range free {
			if level.test(c) {
				hits = append(hits, c)
			}
		}
		if len(hits) == 1 {
			return level.status, hits[0].ID
		}
		if len(hits) > 1 {
			return "ambiguous", ""
		}
	}
	return "unmatched", ""
}

var genericOnuNameRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^onu\s*\d+\s*/\s*\d+$`),
	regexp.MustCompile(`(?i)^pppoe\b`),
	regexp.MustCompile(`(?i)^no-?desc`),
	regexp.MustCompile(`^-+$`),
	whitespaceRun20Re,
}

var whitespaceRun20Re = regexp.MustCompile(`\s+`)

// displayName20: displayNameFromOnu legacy.
func displayName20(raw *string) string {
	if raw == nil {
		return ""
	}
	name := fase1.JSTrim(*raw)
	if name == "" {
		return ""
	}
	name = matchNamePrefixRe.ReplaceAllString(name, "")
	name = fase1.JSTrim(whitespaceRun20Re.ReplaceAllString(name, " "))
	if fase1.JSStringLength(name) < 2 || fase1.JSStringLength(name) > 100 {
		return ""
	}
	for _, re := range genericOnuNameRes[:4] {
		if re.MatchString(name) {
			return ""
		}
	}
	for _, ch := range name {
		if unicode.IsLetter(ch) {
			return name
		}
	}
	return ""
}

type claim20 struct {
	onuID, customerID, by, status string
	onuName                       *string
	rxPower                       *float64
	releaseOnuID                  string
	trustLabel                    *bool
}

func (api *batch20API) oltMatch(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/match"
	if !api.capOnly(w, r, template) {
		return
	}
	rawID := r.PathValue("id")
	ctx, cancel := ctxTimeout(r, 55*time.Second)
	defer cancel()
	if !api.requireOlt20(w, ctx, rawID, template) {
		return
	}
	onus, free, allNames, err := api.store.MatchInputs(ctx, rawID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	codeCount := map[string]int{}
	for _, name := range allNames {
		n := name
		if code := onuNameCode(&n); code != "" {
			codeCount[code]++
		}
	}
	duplicateCodes := map[string]bool{}
	for code, n := range codeCount {
		if n > 1 {
			duplicateCodes[code] = true
		}
	}
	matched, ambiguous, unmatched := 0, 0, 0
	claims := []claim20{}
	unresolved := []store.MatchOnuRow{}
	for _, onu := range onus {
		status, customerID := matchOnu20(onu, free, duplicateCodes)
		switch status {
		case "ambiguous":
			ambiguous++
		case "unmatched":
			unresolved = append(unresolved, onu)
		default:
			claims = append(claims, claim20{
				onuID: onu.ID, customerID: customerID, by: status,
				status: onu.Status, onuName: onu.Description,
				rxPower: onu.RxPower})
		}
	}
	viaSession := []store.MatchOnuRow{}
	for _, o := range unresolved {
		if o.Status == "online" && callerAllowed(o.Model) {
			viaSession = append(viaSession, o)
		}
	}
	resolved := map[string]bool{}
	if len(viaSession) > 0 {
		sessions, sessionsRead, err := api.loadSessions20(ctx)
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		if sessionsRead {
			rows, err := api.classify20(ctx, rawID, sessions, true)
			if err != nil {
				api.internal500(w, template, err)
				return
			}
			want := map[string]store.MatchOnuRow{}
			for _, o := range viaSession {
				want[o.ID] = o
			}
			for _, row := range rows {
				onu, ok := want[row.onu.ID]
				if !ok || row.customer == nil || !row.verdict.AutoSafe {
					continue
				}
				kind := row.verdict.Kind
				if kind != "pelanggan_baru" && kind != "ont_diganti" {
					continue
				}
				resolved[onu.ID] = true
				by := "caller_id"
				release := ""
				if kind == "ont_diganti" {
					by = "caller_id_replaced"
					if row.oldOnu != nil {
						release = row.oldOnu.ID
					}
				}
				trust := !codeContradicts(onu.Description, row.customer.PppoeUsername)
				claims = append(claims, claim20{
					onuID: onu.ID, customerID: row.customer.ID, by: by,
					status: onu.Status, onuName: onu.Description,
					rxPower: onu.RxPower, releaseOnuID: release,
					trustLabel: &trust})
			}
		}
	}
	for _, o := range unresolved {
		if !resolved[o.ID] {
			unmatched++
		}
	}
	// Dedupe per pelanggan: grup >1 hanya tepat satu online.
	byCustomer := map[string][]claim20{}
	order := []string{}
	for _, c := range claims {
		if _, ok := byCustomer[c.customerID]; !ok {
			order = append(order, c.customerID)
		}
		byCustomer[c.customerID] = append(byCustomer[c.customerID], c)
	}
	pairs := []claim20{}
	for _, customerID := range order {
		group := byCustomer[customerID]
		live := group
		if len(group) > 1 {
			live = []claim20{}
			for _, c := range group {
				if c.status == "online" {
					live = append(live, c)
				}
			}
		}
		if len(live) == 1 {
			pairs = append(pairs, live[0])
			ambiguous += len(group) - 1
		} else {
			ambiguous += len(group)
		}
	}
	matched = len(pairs)
	pairObjs := []any{}
	storeClaims := []store.MatchClaim{}
	for _, p := range pairs {
		o := store.NewObj()
		var released any
		if p.releaseOnuID != "" {
			released = p.releaseOnuID
		}
		o.Set("onuId", p.onuID).Set("customerId", p.customerID).
			Set("onuName", p.onuName).Set("by", p.by).
			Set("releasedOnuId", released)
		pairObjs = append(pairObjs, o)
		display := ""
		if p.trustLabel == nil || *p.trustLabel {
			display = displayName20(p.onuName)
		}
		storeClaims = append(storeClaims, store.MatchClaim{
			OnuID: p.onuID, CustomerID: p.customerID,
			RxPower: p.rxPower, ReleaseOnuID: p.releaseOnuID,
			DisplayName: display})
	}
	namesFilled, err := api.store.ApplyMatch20(ctx, actorID(r), rawID,
		storeClaims, matched, ambiguous, unmatched, pairObjs, api.now())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	data := store.NewObj()
	data.Set("matched", matched).Set("ambiguous", ambiguous).
		Set("unmatched", unmatched).Set("namesFilled", namesFilled).
		Set("pairs", pairObjs)
	out := store.NewObj()
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- onu-changes POST ---

func (api *batch20API) onuChangesPost(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/onu-changes"
	rawID := r.PathValue("id")
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	if !api.requireOlt20(w, ctx, rawID, template) {
		return
	}
	raw, ok := api.readJson20(w, r, batch20BodyCap, template)
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	onuID := ""
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		v, present := obj["onuId"]
		if !present {
			details = append(details, validationDetail{"onuId",
				"Invalid input: expected string, received undefined"})
		} else if s, isStr := v.(string); !isStr {
			details = append(details, validationDetail{"onuId",
				"Invalid input: expected string, received " + jsTypeName(v)})
		} else if !zodUUIDRe.MatchString(s) {
			details = append(details, validationDetail{"onuId", "Invalid UUID"})
		} else {
			onuID = s
		}
		details = append(details, unrecognizedKeyDetails(obj,
			map[string]bool{"onuId": true})...)
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	sessions, sessionsRead, err := api.loadSessions20(ctx)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	rows, err := api.classify20(ctx, rawID, sessions, sessionsRead)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	var row *changeRow20
	for i := range rows {
		if rows[i].onu.ID == onuID {
			row = &rows[i]
			break
		}
	}
	if row == nil {
		writeFase1Error(w, 404, "NOT_FOUND",
			"ONU tidak ada, offline, atau sudah terpetakan.")
		return
	}
	kind := row.verdict.Kind
	if row.customer == nil || (kind != "pelanggan_baru" && kind != "ont_diganti") {
		writeFase1Error(w, 409, "NO_EVIDENCE", row.verdict.Reason)
		return
	}
	var oldID *string
	var oldRef any
	if row.oldOnu != nil {
		oldID = &row.oldOnu.ID
		oldRef = fmt.Sprintf("%d/%d", row.oldOnu.Pon, row.oldOnu.Onu)
	}
	detail := map[string]any{
		"kind":          kind,
		"onu":           fmt.Sprintf("%d/%d", row.onu.Pon, row.onu.Onu),
		"customerId":    row.customer.ID,
		"pppoeUsername": row.customer.PppoeUsername,
		"oldOnu":        oldRef,
	}
	if err := api.store.ApplyOnuChange20(ctx, actorID(r), rawID,
		onuID, row.customer.ID, oldID, detail); err != nil {
		api.internal500(w, template, err)
		return
	}
	data := store.NewObj()
	data.Set("kind", kind).Set("customerId", row.customer.ID)
	out := store.NewObj()
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- onus map POST/PUT/DELETE ---

func (api *batch20API) onuMapWrite(w http.ResponseWriter, r *http.Request) {
	const template = "/api/onus/{id}/map"
	rawID := r.PathValue("id")
	var customerID *string
	if r.Method == http.MethodDelete {
		if !api.capOnly(w, r, template) {
			return
		}
		if !zodUUIDRe.MatchString(rawID) {
			writeUUID422(w)
			return
		}
	} else {
		if !zodUUIDRe.MatchString(rawID) {
			writeUUID422(w)
			return
		}
		raw, ok := api.readJson20(w, r, batch20BodyCap, template)
		if !ok {
			return
		}
		obj, isObj := raw.(map[string]any)
		var details []validationDetail
		if !isObj {
			details = append(details, expectedObjectDetail(raw))
		} else {
			v, present := obj["customerId"]
			if !present {
				details = append(details, validationDetail{"customerId",
					"Invalid input: expected string, received undefined"})
			} else if v == nil {
				customerID = nil
			} else if s, isStr := v.(string); !isStr {
				details = append(details, validationDetail{"customerId",
					"Invalid input: expected string, received " + jsTypeName(v)})
			} else if !zodUUIDRe.MatchString(s) {
				details = append(details, validationDetail{"customerId", "Invalid UUID"})
			} else {
				customerID = &s
			}
			details = append(details, unrecognizedKeyDetails(obj,
				map[string]bool{"customerId": true})...)
		}
		if len(details) > 0 {
			write422(w, details)
			return
		}
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	err := api.store.MapOnu20(ctx, actorID(r), rawID, customerID, api.now())
	switch {
	case errors.Is(err, store.ErrOnuNotFound20):
		writeFase1Error(w, 404, "NOT_FOUND", "ONU tidak ditemukan.")
		return
	case errors.Is(err, store.ErrCustomerNotFound20):
		writeFase1Error(w, 404, "CUSTOMER_NOT_FOUND", "Pelanggan tidak ditemukan.")
		return
	case errors.Is(err, store.ErrAlreadyMapped20):
		writeFase1Error(w, 409, "CUSTOMER_ALREADY_MAPPED",
			"Pelanggan sudah dipetakan ke ONU lain.")
		return
	case err != nil:
		api.internal500(w, template, err)
		return
	}
	// getOnu di luar transaksi persis legacy.
	onu, err := api.store.OnuByID(ctx, rawID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if onu == nil {
		writeFase1Error(w, 404, "NOT_FOUND", "ONU tidak ditemukan.")
		return
	}
	out := store.NewObj()
	out.Set("data", toOnuJSON(*onu))
	writeFase1JSON(w, http.StatusOK, out)
}

// --- cpe/tasks POST tiga cabang ---

// realRawNBI20: cabang mentah legacy persis (tanpa auth
// header, tanpa cek demo; timeout ctx handler pola baku
// menggantikan fetch tanpa batas legacy, Q7).
func realRawNBI20(ctx context.Context, nbiURL, deviceID string, taskName, parameterValues any) (int, any, error) {
	body, err := json.Marshal(map[string]any{
		"name": taskName, "parameterValues": parameterValues,
	})
	if err != nil {
		return 0, nil, err
	}
	// encodeURIComponent JS: PathEscape + beda karakter.
	escaped := url.PathEscape(deviceID)
	escaped = strings.NewReplacer(
		"%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*",
	).Replace(escaped)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		nbiURL+"/devices/"+escaped+"/tasks?timeout=5000&connection_request",
		strings.NewReader(string(body)))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, (16<<20)+1))
	if err != nil {
		return 0, nil, err
	}
	var data any = map[string]any{}
	if len(raw) <= 16<<20 {
		var parsed any
		// JSON null sah = data:null persis legacy
		// (Dewi minor 5); parse gagal/kosong = {}.
		if json.Unmarshal(raw, &parsed) == nil {
			data = parsed
		}
	}
	return res.StatusCode, data, nil
}

func jsString20(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return store.JSNumberToString(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	case []any:
		// String([1,2]) JS = "1,2"; null di array = "".
		parts := make([]string, len(t))
		for i, v := range t {
			if v != nil {
				parts[i] = jsString20(v)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// resolveDevice20: resolveDeviceId legacy. Galat resolusi
// diteruskan sebagai pesan (diagnostik) / ditelan (wifi).
func (api *batch20API) resolveDevice20(ctx context.Context, cfg genieConfig, customer store.CpeCustomerRow) (string, string) {
	if cfg.mode == "simulator" {
		return "sim-" + customer.PppoeUsername, ""
	}
	client := api.genieClient(cfg, cfg.timeoutMs)
	key := "InternetGatewayDevice.WANDevice.1.WANConnectionDevice.1.WANPPPConnection.1.Username._value"
	query, _ := json.Marshal(map[string]string{key: customer.PppoeUsername})
	devices, err := client.ListDevicesProjected(ctx, string(query), "_id")
	if err != nil {
		// fetchArray legacy: 404 = null, lain GenieAcsError.
		var statusErr *cpe.StatusError
		if errors.As(err, &statusErr) && statusErr.Status == 404 {
			return "", ""
		}
		return "", genieFetchArrayError(err, cfg)
	}
	if len(devices) > 0 {
		if id, ok := devices[0]["_id"].(string); ok {
			return id, ""
		}
	}
	return "", ""
}

// S2 Galang: PreSharedKey (sandi Wi-Fi TR-069) + varian
// kapitalisasi/pemisah + psk/shared-key/wpa-key/wep-key
// ikut diredaksi; "key" telanjang tidak (terlalu luas).
var secretKey20Re = regexp.MustCompile(`(?i)pass|secret|token|auth|credential|pre[-_ ]?shared|shared[-_ ]?key|psk|wpa[-_ ]?key|wep[-_ ]?key|wifi[-_ ]?key`)

// redactParams20: salinan parameters untuk audit dengan
// nilai berkunci mirip-secret diredaksi (deviasi sadar).
func redactParams20(params map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for k, v := range params {
		if secretKey20Re.MatchString(k) {
			out[k] = "[REDACTED]"
		} else {
			out[k] = v
		}
	}
	return out
}

func (api *batch20API) cpeTasksPost(w http.ResponseWriter, r *http.Request) {
	const template = "/api/cpe/tasks"
	AnnotateAudit(r.Context(), "/api/cpe/tasks", nil)
	raw, ok := api.readJson20(w, r, batch20TasksBodyCap, template)
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	ctx, cancel := ctxTimeout(r, 85*time.Second)
	defer cancel()
	// Cabang 1 mentah: kunci deviceId+taskName apa pun.
	if isObj {
		deviceID, hasDevice := obj["deviceId"]
		taskName, hasTask := obj["taskName"]
		if hasDevice && hasTask {
			nbiURL := api.env("GENIEACS_NBI_URL")
			if nbiURL == "" {
				nbiURL = api.env("GENIEACS_URL")
			}
			if nbiURL == "" {
				nbiURL = "http://localhost:7557"
			}
			params := obj["parameterValues"]
			if params == nil {
				params = []any{}
			}
			status, data, err := api.rawNBI(ctx, nbiURL,
				jsString20(deviceID), taskName, params)
			if err != nil {
				api.internal500(w, template, err)
				return
			}
			out := store.NewObj()
			out.Set("ok", status >= 200 && status < 300).
				Set("status", status).Set("data", data)
			writeFase1JSON(w, status, out)
			return
		}
	}
	// Cabang 2 wifi: kunci ssid ada.
	if isObj {
		if _, hasSSID := obj["ssid"]; hasSSID {
			api.cpeTasksWifi(w, r, ctx, obj)
			return
		}
	}
	// Cabang 3 diagnostik.
	api.cpeTasksDiagnostic(w, r, ctx, raw)
}

func (api *batch20API) cpeTasksWifi(w http.ResponseWriter, r *http.Request, ctx context.Context, obj map[string]any) {
	const template = "/api/cpe/tasks"
	allowed := map[string]bool{"customerId": true, "ssid": true,
		"password": true, "security": true, "enabled": true,
		"radioFrequency": true}
	var details []validationDetail
	customerID, _, d := strField20(obj, "customerId", true, true, 1, -1, "", "")
	details = append(details, d...)
	ssid, _, d := strField20(obj, "ssid", true, true, 1, 32,
		"SSID tidak boleh kosong", "SSID maksimal 32 karakter")
	details = append(details, d...)
	password, _, d := strField20(obj, "password", true, false, 8, 64,
		"Password minimal 8 karakter", "Password maksimal 64 karakter")
	details = append(details, d...)
	if v, present := obj["security"]; present {
		s, isStr := v.(string)
		if !isStr || (s != "WPA2-PSK" && s != "WPA3-SAE" && s != "WPA/WPA2-PSK") {
			details = append(details, validationDetail{"security",
				`Invalid option: expected one of "WPA2-PSK"|"WPA3-SAE"|"WPA/WPA2-PSK"`})
		}
	}
	if v, present := obj["enabled"]; present {
		if _, isBool := v.(bool); !isBool {
			details = append(details, validationDetail{"enabled",
				"Invalid input: expected boolean, received " + jsTypeName(v)})
		}
	}
	if v, present := obj["radioFrequency"]; present {
		s, isStr := v.(string)
		if !isStr || (s != "2.4GHz" && s != "5GHz") {
			details = append(details, validationDetail{"radioFrequency",
				`Invalid option: expected one of "2.4GHz"|"5GHz"`})
		}
	}
	details = append(details, unrecognizedKeyDetails(obj, allowed)...)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	tasks, err := api.store.CreateWifiTasks20(ctx, actorID(r), customerID, ssid, password)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	ok := false
	func() {
		cfg, cfgErr := genieConfigFromEnv(api.env)
		if cfgErr != nil {
			return
		}
		customer, err := api.store.CpeCustomer20(ctx, customerID)
		if err != nil || customer == nil {
			return
		}
		deviceID, resolveErr := api.resolveDevice20(ctx, cfg, *customer)
		if resolveErr != "" || deviceID == "" {
			return
		}
		if cfg.mode == "simulator" {
			// changeDeviceWifi null (raw simulator) ->
			// setWifiConfig simulator ok.
			ok = true
			return
		}
		// changeDeviceWifi index 1 (plan/verify Batch 18);
		// null/WifiChangeError -> fallback setWifiConfig.
		client := api.genieClient(cfg, cfg.timeoutMs)
		rawDevice, found, lerr := rawDeviceNbi(ctx, client, cfg, deviceID)
		fallback := func() bool {
			base := "InternetGatewayDevice.LANDevice.1.WLANConfiguration.1"
			taskClient := api.genieClient(cfg, genieClientTimeout(cfg, 0))
			postOK, _, _ := postTaskLegacy(ctx, taskClient, cfg, deviceID,
				map[string]any{"name": "setParameterValues",
					"parameterValues": []any{
						[]any{base + ".SSID", ssid, "xsd:string"},
						[]any{base + ".PreSharedKey.1.PreSharedKey", password, "xsd:string"},
					}}, 0)
			return postOK
		}
		if lerr != nil {
			ok = false
			return
		}
		if !found {
			ok = fallback()
			return
		}
		plan, errCode, _ := planWifiChange18(rawDevice, 1, &ssid, &password)
		if plan == nil {
			_ = errCode
			ok = fallback()
			return
		}
		taskClient := api.genieClient(cfg, genieClientTimeout(cfg, 20000))
		sentOK, _, sentStatus := postTaskLegacy(ctx, taskClient, cfg, deviceID,
			map[string]any{"name": "setParameterValues",
				"parameterValues": plan.parameterValues}, 20000)
		if !sentOK {
			ok = false
			return
		}
		if sentStatus == 202 {
			ok = true
			return
		}
		readNames := make([]any, len(plan.readBack))
		for i, p := range plan.readBack {
			readNames[i] = p
		}
		readClient := api.genieClient(cfg, genieClientTimeout(cfg, 15000))
		_, _, _ = postTaskLegacy(ctx, readClient, cfg, deviceID,
			map[string]any{"name": "getParameterValues",
				"parameterNames": readNames}, 15000)
		after, _, lerr := rawDeviceNbi(ctx, client, cfg, deviceID)
		if lerr != nil {
			ok = false
			return
		}
		ssidVerified, passVerified := verifyWifiChange18(after, plan)
		ok = ssidVerified != false && passVerified != false
	}()
	status := "failed"
	if ok {
		status = "success"
	}
	// Dewi minor 2: finish jangan ikut mati ctx 85 dtk
	// (task menggantung + payload sandi wifi menetap);
	// ctx lepas-cancel berbatas 10 dtk khusus finish.
	finCtx, finCancel := context.WithTimeout(
		context.WithoutCancel(ctx), 10*time.Second)
	defer finCancel()
	if err := api.store.FinishWifiTasks20(finCtx, tasks, status); err != nil {
		api.internal500(w, template, err)
		return
	}
	out := store.NewObj()
	out.Set("message", "Perintah perubahan WiFi telah masuk antrean.")
	writeFase1JSON(w, http.StatusAccepted, out)
}

var diagnosticActions20 = map[string]bool{
	"ping_test": true, "traceroute": true, "reboot_device": true,
	"factory_reset": true, "check_optical": true,
	"speed_test": true, "list_hosts": true,
}

func (api *batch20API) cpeTasksDiagnostic(w http.ResponseWriter, r *http.Request, ctx context.Context, raw any) {
	const template = "/api/cpe/tasks"
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	customerID, action := "", ""
	parameters := map[string]any{}
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
	} else {
		v, _, d := strField20(obj, "customerId", true, true, -1, -1, "", "")
		details = append(details, d...)
		if len(d) == 0 && !zodUUIDRe.MatchString(v) {
			details = append(details, validationDetail{"customerId",
				"ID pelanggan tidak valid"})
		}
		customerID = v
		if av, present := obj["action"]; !present {
			details = append(details, validationDetail{"action",
				`Invalid option: expected one of "ping_test"|"traceroute"|"reboot_device"|"factory_reset"|"check_optical"|"speed_test"|"list_hosts"`})
		} else if s, isStr := av.(string); !isStr || !diagnosticActions20[s] {
			details = append(details, validationDetail{"action",
				`Invalid option: expected one of "ping_test"|"traceroute"|"reboot_device"|"factory_reset"|"check_optical"|"speed_test"|"list_hosts"`})
		} else {
			action = s
		}
		if pv, present := obj["parameters"]; present {
			pm, isMap := pv.(map[string]any)
			if !isMap {
				details = append(details, validationDetail{"parameters",
					"Invalid input: expected record, received " + jsTypeName(pv)})
			} else {
				keys := make([]string, 0, len(pm))
				for k := range pm {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					switch pm[k].(type) {
					case string, float64, bool:
						parameters[k] = pm[k]
					default:
						details = append(details, validationDetail{
							"parameters." + k, "Invalid input"})
					}
				}
			}
		}
		details = append(details, unrecognizedKeyDetails(obj,
			map[string]bool{"customerId": true, "action": true,
				"parameters": true})...)
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	customer, err := api.store.CpeCustomer20(ctx, customerID)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if customer == nil {
		writeFase1Error(w, 404, "CUSTOMER_NOT_FOUND", "Pelanggan tidak ditemukan.")
		return
	}
	customer.ID = customerID
	task, err := api.store.CreateDiagnosticTask20(ctx, actorID(r),
		*customer, action, parameters, redactParams20(parameters))
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	ok := false
	resultSummary := ""
	var latencyMs any
	errorReason := ""
	hasError := false
	cfg, cfgErr := genieConfigFromEnv(api.env)
	if cfgErr != nil {
		errorReason, hasError = cfgErr.Error(), true
	} else {
		deviceID, resolveErr := api.resolveDevice20(ctx, cfg, *customer)
		switch {
		case resolveErr != "":
			errorReason, hasError = resolveErr, true
		case deviceID == "":
			errorReason = "Perangkat tidak ditemukan di GenieACS atau pelanggan offline."
			hasError = true
		case cfg.mode == "simulator":
			ok = true
			switch action {
			case "ping_test":
				latencyMs = 15
				resultSummary = "4/4 paket diterima (0% packet loss), RTT min/avg/max = 12/15/18 ms"
			case "traceroute":
				latencyMs = 24
				resultSummary = "Traceroute selesai: 5 hop tercapai tanpa packet loss"
			case "reboot_device":
				resultSummary = "Perintah reboot berhasil dikirim ke perangkat"
			case "check_optical":
				resultSummary = "Redaman RX -21.40 dBm, TX 2.30 dBm, kondisi normal"
			case "speed_test":
				latencyMs = 20
				resultSummary = "Download 45.2 Mbps, Upload 18.5 Mbps"
			case "factory_reset":
				resultSummary = "Perintah reset pabrik berhasil dikirim ke perangkat"
			case "list_hosts":
				resultSummary = "Daftar 3 klien LAN berhasil diambil"
			}
		default:
			var taskBody map[string]any
			switch action {
			case "reboot_device":
				taskBody = map[string]any{"name": "reboot"}
			case "factory_reset":
				taskBody = map[string]any{"name": "factoryReset"}
			default:
				keys := make([]string, 0, len(parameters))
				for k := range parameters {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				pvs := []any{}
				for _, k := range keys {
					pvs = append(pvs, []any{k, jsString20(parameters[k]), "xsd:string"})
				}
				taskBody = map[string]any{"name": "setParameterValues",
					"parameterValues": pvs}
			}
			taskClient := api.genieClient(cfg, genieClientTimeout(cfg, 5000))
			postOK, postErr, status := postTaskLegacy(ctx, taskClient, cfg,
				deviceID, taskBody, 5000)
			ok = postOK
			if !ok {
				errorReason = postErr
				if errorReason == "" {
					errorReason = "Gagal mengirim tugas ke perangkat via GenieACS"
				}
				hasError = true
			} else if status == 202 {
				resultSummary = fmt.Sprintf("Tugas %s diantrekan di GenieACS (menunggu inform perangkat berikutnya)", action)
			} else {
				resultSummary = fmt.Sprintf("Tugas %s berhasil dieksekusi seketika ke perangkat", action)
			}
		}
	}
	finalStatus := "failed"
	if ok {
		finalStatus = "success"
	}
	payload := store.NewObj()
	payload.Set("parameters", parameters).
		Set("customerName", customer.Name).
		Set("pppoeUsername", customer.PppoeUsername).
		Set("resultSummary", resultSummary).
		Set("latencyMs", latencyMs)
	if hasError {
		payload.Set("errorReason", errorReason)
	}
	payload.Set("completedAt", fase1.FormatISOms(api.now()))
	payloadRaw, _ := json.Marshal(payload)
	// Finish lepas-cancel berbatas, pola wifi di atas.
	finCtx, finCancel := context.WithTimeout(
		context.WithoutCancel(ctx), 10*time.Second)
	defer finCancel()
	if err := api.store.FinishCpeTask20(finCtx, task.ID, finalStatus,
		payloadRaw, api.now()); err != nil {
		api.internal500(w, template, err)
		return
	}
	var createdBy any
	if task.CreatedBy != nil {
		createdBy = *task.CreatedBy
	}
	data := store.NewObj()
	data.Set("id", task.ID).Set("customerId", task.CustomerID).
		Set("action", task.Action).Set("payload", payload).
		Set("status", finalStatus).Set("createdBy", createdBy).
		Set("createdAt", fase1.FormatISOms(task.CreatedAt)).
		Set("updatedAt", fase1.FormatISOms(task.UpdatedAt))
	out := store.NewObj()
	out.Set("message", fmt.Sprintf("Tugas diagnostik %s telah dibuat.", action)).
		Set("data", data)
	writeFase1JSON(w, http.StatusCreated, out)
}

// --- cpe secrets GET ---

// parseSecrets20: parseDeviceSecrets legacy.
func parseSecrets20(raw map[string]any) (accounts []any, wifi []any) {
	accounts = []any{}
	wifi = []any{}
	text := func(path string) string {
		return fase1.JSTrim(jsString(readParam(raw, path)))
	}
	add := func(source, label, userPath, passPath string, usedByApp bool) {
		username, password := text(userPath), text(passPath)
		if username != "" || password != "" {
			o := store.NewObj()
			o.Set("source", source).Set("label", label).
				Set("username", username).Set("password", password).
				Set("usedByApp", usedByApp)
			accounts = append(accounts, o)
		}
	}
	const igd = "InternetGatewayDevice"
	add("X_Authentication.WebAccount", "Admin web modem",
		igd+".X_Authentication.WebAccount.UserName",
		igd+".X_Authentication.WebAccount.Password", true)
	add("X_CT-COM_UserInfo", "Akun telekom (UserInfo)",
		igd+".X_CT-COM_UserInfo.UserName",
		igd+".X_CT-COM_UserInfo.Password", false)
	add("X_Authentication.Account", "Akun pengguna web modem",
		igd+".X_Authentication.Account.UserName",
		igd+".X_Authentication.Account.ModifyPassword", false)
	add("ManagementServer", "Akun ACS di modem",
		igd+".ManagementServer.Username",
		igd+".ManagementServer.Password", false)
	// LANDevice instance pertama saja, WLAN urut naik.
	lans := instances(raw, igd+".LANDevice")
	if len(lans) > 0 {
		for _, wl := range instances(lans[0].node, "WLANConfiguration") {
			pass := fase1.JSTrim(jsString(subParam(wl.node, "X_CMS_KeyPassphrase")))
			if pass == "" {
				pass = fase1.JSTrim(jsString(subParam(wl.node, "KeyPassphrase")))
			}
			if pass != "" {
				idx, _ := strconv.Atoi(wl.index)
				o := store.NewObj()
				o.Set("index", idx).
					Set("ssid", fase1.JSTrim(jsString(subParam(wl.node, "SSID")))).
					Set("passphrase", pass)
				wifi = append(wifi, o)
			}
		}
	}
	return accounts, wifi
}

func (api *batch20API) cpeSecrets(w http.ResponseWriter, r *http.Request) {
	const template = "/api/cpe/{id}/secrets"
	if !api.capOnly(w, r, template) {
		return
	}
	id := r.PathValue("id")
	wifiOnly := r.URL.Query().Get("scope") == "wifi"
	suffix := ""
	if wifiOnly {
		suffix = " (wifi)"
	}
	AnnotateAudit(r.Context(), "cpe:"+id+suffix, nil)
	ctx, cancel := ctxTimeout(r, 60*time.Second)
	defer cancel()
	cfg, err := genieConfigFromEnv(api.env)
	if err != nil {
		// URL env tidak sah = throw biasa legacy 500.
		api.internal500(w, template, err)
		return
	}
	if cfg.mode == "simulator" {
		writeCpeNotFound(w)
		return
	}
	client := api.genieClient(cfg, cfg.timeoutMs)
	var rawDevice map[string]any
	for _, candidate := range deviceCandidates(id) {
		found, isFound, lerr := rawDeviceNbi(ctx, client, cfg, candidate)
		if lerr != nil {
			// GenieAcsError legacy = 502, tanpa audit.
			writeFase1Error(w, 502, "GENIEACS_UNAVAILABLE",
				"GenieACS tidak dapat dihubungi.")
			return
		}
		if isFound {
			rawDevice = found
			break
		}
	}
	if rawDevice == nil {
		writeCpeNotFound(w)
		return
	}
	deviceID := fase1.JSTrim(jsString(rawDevice["_id"]))
	AnnotateAudit(r.Context(), "cpe:"+deviceID+suffix, nil)
	accounts, wifi := parseSecrets20(rawDevice)
	data := store.NewObj()
	if wifiOnly {
		data.Set("wifi", wifi)
	} else {
		data.Set("accounts", accounts).Set("wifi", wifi)
	}
	out := store.NewObj()
	out.Set("data", data)
	w.Header().Set("Pragma", "no-cache")
	writeFase1JSON(w, http.StatusOK, out)
}

// --- ont-web settings PUT ---

func ontViewJSON(v store.OntWebSettingsView) *store.Obj {
	o := store.NewObj()
	o.Set("configured", v.Configured).Set("acsUrl", v.AcsURL).
		Set("acsUsername", v.AcsUsername).
		Set("hasAcsPassword", v.HasAcsPassword).
		Set("informInterval", v.InformInterval).
		Set("webUsername", v.WebUsername).
		Set("hasWebPassword", v.HasWebPassword).
		Set("zimlinkUsername", v.ZimlinkUsername).
		Set("hasZimlinkPassword", v.HasZimlinkPassword).
		Set("ggclinkUsername", v.GgclinkUsername).
		Set("hasGgclinkPassword", v.HasGgclinkPassword).
		Set("f609Username", v.F609Username).
		Set("hasF609Password", v.HasF609Password)
	return o
}

func (api *batch20API) ontWebSettingsPut(w http.ResponseWriter, r *http.Request) {
	const template = "/api/ont-web/settings"
	AnnotateAudit(r.Context(), "ont-web-settings", nil)
	// request.json().catch(null): tanpa cek content-type,
	// JSON rusak = null -> zod 422. Cap pola baku.
	body, ok := api.readCap(w, r, batch20BodyCap, template)
	if !ok {
		return
	}
	var raw any
	if json.Unmarshal(body, &raw) != nil {
		raw = nil
	}
	obj, isObj := raw.(map[string]any)
	var details []validationDetail
	if !isObj {
		details = append(details, expectedObjectDetail(raw))
		write422(w, details)
		return
	}
	allowed := map[string]bool{
		"acsUrl": true, "acsUsername": true, "acsPassword": true,
		"informInterval": true, "webUsername": true, "webPassword": true,
		"zimlinkUsername": true, "zimlinkPassword": true,
		"ggclinkUsername": true, "ggclinkPassword": true,
		"f609Username": true, "f609Password": true,
	}
	acsURL, acsPresent, d := strField20(obj, "acsUrl", true, true, -1, 256, "", "")
	details = append(details, d...)
	// superRefine legacy: detail URL tetap ditambah walau
	// max 256 terlampaui (Dewi minor 5), asal string ada.
	if acsPresent {
		if _, isStr := obj["acsUrl"].(string); isStr {
			if err := ontweb.ValidateACSURL(acsURL); err != nil {
				details = append(details, validationDetail{"acsUrl", err.Error()})
			}
		}
	}
	// Urutan detail persis skema zod: username/password
	// berpasangan per akun, informInterval sesudah acs,
	// kunci asing terakhir.
	usernames := map[string]*string{}
	passwords := map[string]*string{}
	passwordSet := map[string]bool{}
	credPair := func(userField, passField string) {
		v, present, d := strField20(obj, userField, false, true, -1, 100, "", "")
		details = append(details, d...)
		if present && v != "" {
			vv := v
			usernames[userField] = &vv
		} else {
			// Absen/kosong/spasi (trim) = NULL menimpa lama.
			usernames[userField] = nil
		}
		v, present, d = strField20(obj, passField, false, false, -1, 100, "", "")
		details = append(details, d...)
		passwordSet[passField] = present
		if present && v != "" {
			vv := v
			passwords[passField] = &vv
		} else {
			passwords[passField] = nil
		}
	}
	credPair("acsUsername", "acsPassword")
	informInterval := 0
	if v, present := obj["informInterval"]; !present {
		details = append(details, validationDetail{"informInterval",
			"Invalid input: expected number, received undefined"})
	} else if n, isNum := v.(float64); !isNum {
		details = append(details, validationDetail{"informInterval",
			"Invalid input: expected number, received " + jsTypeName(v)})
	} else if n != math.Trunc(n) {
		details = append(details, validationDetail{"informInterval",
			"Invalid input: expected int, received number"})
	} else {
		informInterval = int(n)
		if n < 30 {
			details = append(details, validationDetail{"informInterval",
				"Too small: expected number to be >=30"})
		}
		if n > 86400 {
			details = append(details, validationDetail{"informInterval",
				"Too big: expected number to be <=86400"})
		}
	}
	credPair("webUsername", "webPassword")
	credPair("zimlinkUsername", "zimlinkPassword")
	credPair("ggclinkUsername", "ggclinkPassword")
	credPair("f609Username", "f609Password")
	details = append(details, unrecognizedKeyDetails(obj, allowed)...)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	// Enkripsi dievaluasi sebelum upsert; gagal kunci =
	// 500 tanpa tulis parsial.
	enc := map[string]*string{}
	for field, plain := range passwords {
		if !passwordSet[field] || plain == nil {
			enc[field] = nil
			continue
		}
		cipher, err := collector.EncryptCredential(*plain, api.secretB())
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		enc[field] = &cipher
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	view, err := api.store.SaveOntWebSettings20(ctx, actorID(r),
		store.OntWebSave20{
			AcsURL: acsURL, AcsUsername: usernames["acsUsername"],
			InformInterval:  informInterval,
			WebUsername:     usernames["webUsername"],
			ZimlinkUsername: usernames["zimlinkUsername"],
			GgclinkUsername: usernames["ggclinkUsername"],
			F609Username:    usernames["f609Username"],
			AcsPassword:     enc["acsPassword"],
			WebPassword:     enc["webPassword"],
			ZimlinkPassword: enc["zimlinkPassword"],
			GgclinkPassword: enc["ggclinkPassword"],
			F609Password:    enc["f609Password"],
			SetAcs:          passwordSet["acsPassword"],
			SetWeb:          passwordSet["webPassword"],
			SetZimlink:      passwordSet["zimlinkPassword"],
			SetGgclink:      passwordSet["ggclinkPassword"],
			SetF609:         passwordSet["f609Password"],
		}, api.now())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, ontViewJSON(view))
}
