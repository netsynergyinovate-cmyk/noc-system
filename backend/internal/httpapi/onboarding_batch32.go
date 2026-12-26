package httpapi

// Batch 32 onboarding 10 endpoint-method (sisa 65->55/370):
// badge/gate/integrations/mikrotik/steps/tips GET +
// gate/integrations/mikrotik/mikrotik-test POST. Flag
// Next 3 grup app-saja literal "1": GO_ONBOARDING_READ
// (badge/gate/steps/tips GET) -> GO_ONBOARDING_WRITE
// (gate POST + integrations GET/POST, overview+override
// satu era) -> GO_ONBOARDING_MIKROTIK (status + 2 probe,
// terakhir). Backend tidak membaca flag; rute selalu
// terdaftar pola batch sebelumnya (Q port 8090).
//
// Paritas legacy persis: guard sesi-saja 8/10 peran apa
// pun, router:manage 2 probe; nol zod, parsing manual
// longgar termasuk cabang 500 body null/tipe salah;
// error datar 400/422/404; error DB ditelan vs 500 per
// endpoint tidak diseragamkan; audit nol 10/10; gate API
// hanya melaporkan/mensimulasikan (penegakan nyata layout
// Next tidak diubah); tiga definisi terhubung dipertahankan;
// integrations POST hanya map memori proses (hilang
// restart/rollback); steps GET seed DB, tips GET DDL+seed
// store tutorial Batch 2; probe real in-process
// routerproxy.Preflighter existing (SSRF guard resolve
// sekali + dial IP pinned, IP privat/loopback sengaja
// boleh), kredensial hanya transit, tidak disimpan,
// enkripsi Batch 19 tidak terpakai. Simulator persis
// legacy tanpa blokir produksi (beda Batch 21).
// Cap 16 KiB 4 POST + timeout proxy read/write 30 dtk,
// mikrotik 12 dtk (ctx Go 25/10) deviasi tercatat dari
// legacy nol cap. Log hanya templat path + kelas error;
// host/username/sandi/env/page tidak masuk log.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

const batch32BodyCap = 16 << 10

type Batch32Store interface {
	Connected32(ctx context.Context) (bool, error)
	Routers32(ctx context.Context) ([]store.Router32, error)
	IntegrationCounts32(ctx context.Context, needOLT, needWA, needBilling bool) (map[string]bool, error)
	Steps32(ctx context.Context, userID string) ([]string, error)
	GetTip(ctx context.Context, pagePath string) (*store.Tip, error)
	ListTips(ctx context.Context) ([]store.Tip, error)
	SaveTip(ctx context.Context, tip store.Tip) error
}

type batch32API struct {
	store     Batch32Store
	env       func(string) string
	logger    *slog.Logger
	now       func() time.Time
	preflight func(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult

	mu        sync.Mutex
	overrides map[string]any
}

func registerBatch32(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch32API{
		store: opts.Batch32, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		overrides: map[string]any{},
	}
	switch {
	case opts.Batch32Preflight != nil:
		api.preflight = opts.Batch32Preflight
	case opts.Batch21Preflight != nil:
		api.preflight = opts.Batch21Preflight
	default:
		preflighter := routerproxy.NewPreflighter(batch2Logger(opts))
		preflighter.Lookup = opts.Batch21Lookup
		preflighter.DialTCP = opts.Batch21Dial
		api.preflight = preflighter.Preflight
	}
	session := opts.Guard.RequireSession()
	routerManage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermRouterManage})
	mux.Handle("GET /api/onboarding/badge", session(http.HandlerFunc(api.badge)))
	mux.Handle("/api/onboarding/badge", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/onboarding/gate", session(http.HandlerFunc(api.gateGet)))
	mux.Handle("POST /api/onboarding/gate", session(http.HandlerFunc(api.gatePost)))
	mux.Handle("/api/onboarding/gate", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/onboarding/integrations", session(http.HandlerFunc(api.integrationsGet)))
	mux.Handle("POST /api/onboarding/integrations", session(http.HandlerFunc(api.integrationsPost)))
	mux.Handle("/api/onboarding/integrations", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("GET /api/onboarding/mikrotik", session(http.HandlerFunc(api.mikrotikGet)))
	mux.Handle("POST /api/onboarding/mikrotik", routerManage(http.HandlerFunc(api.mikrotikPost)))
	mux.Handle("/api/onboarding/mikrotik", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("POST /api/onboarding/mikrotik/test", routerManage(http.HandlerFunc(api.mikrotikPost)))
	mux.Handle("/api/onboarding/mikrotik/test", methodNotAllowed("POST"))
	mux.Handle("GET /api/onboarding/steps", session(http.HandlerFunc(api.steps)))
	mux.Handle("/api/onboarding/steps", methodNotAllowed("GET, HEAD"))
	tips := &tutorialAPI{store: opts.Batch32, logger: batch2Logger(opts)}
	mux.Handle("GET /api/onboarding/tips", session(http.HandlerFunc(tips.get)))
	mux.Handle("/api/onboarding/tips", methodNotAllowed("GET, HEAD"))
}

// write500_32 = 500 generik wrapper legacy persis
// (pesan Inggris api.ts); writeGuardInternalError
// fondasi berbahasa Indonesia menyimpang di semua
// cabang 500 Batch 32 (blocker korpus gerbang).
func write500_32(w http.ResponseWriter) {
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func (api *batch32API) logErr(template string, err error) {
	api.logger.Error("batch32 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch32API) ctx25(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

func (api *batch32API) isLive32() bool {
	return api.env("DASHBOARD_DATA") == "live" ||
		api.env("DATA_MODE") == "live" ||
		api.env("DATA_MODE") == "nyata"
}

func (api *batch32API) nowISO32() string { return isoTime(api.now()) }

// --- gate state persis evaluateOnboardingGate ---

type gateState32 struct {
	IsLocked      bool     `json:"isLocked"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason"`
	Mandatory     string   `json:"mandatoryDevice"`
	UnlockedPaths []string `json:"unlockedPaths"`
	BannerNotice  string   `json:"bannerNotice"`
}

var exemptPrefixes32 = []string{
	"/setup", "/app/router", "/app/pengaturan", "/api/auth",
	"/api/onboarding", "/api/routers", "/api/devices",
	"/api/config", "/api/deploy", "/api/health", "/_next",
	"/favicon.ico",
}

func evaluateGate32(hasConnected, isLive, forceLocked bool) gateState32 {
	unlocked := []string{"/setup", "/app/router", "/app/pengaturan"}
	if forceLocked || (isLive && !hasConnected) {
		return gateState32{
			IsLocked: true, Status: "ditahan",
			Reason:        "Fungsi utama dasbor, alert, dan analisis ditahan karena Router MikroTik wajib belum terhubung atau belum lulus uji koneksi.",
			Mandatory:     "router",
			UnlockedPaths: unlocked,
			BannerNotice:  "Gerbang Konfigurasi Aktif: Fungsi utama ditahan hingga konfigurasi Router MikroTik selesai dan terverifikasi.",
		}
	}
	return gateState32{
		IsLocked: false, Status: "lulus",
		Reason:        "Konfigurasi perangkat wajib telah lulus. Seluruh fungsi operasional terbuka.",
		Mandatory:     "router",
		UnlockedPaths: unlocked,
		BannerNotice:  "",
	}
}

func isPathExempt32(pathname string) bool {
	for _, prefix := range exemptPrefixes32 {
		if pathname == prefix || strings.HasPrefix(pathname, prefix+"/") {
			return true
		}
	}
	return false
}

// --- badge ---

func (api *batch32API) badge(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	isLive := api.isLive32()
	hasConnected, err := api.store.Connected32(ctx)
	if err != nil {
		api.logErr("/api/onboarding/badge", err)
		hasConnected = false
	}
	if !hasConnected {
		if api.mikrotikStatus32(ctx).Configured {
			hasConnected = true
		}
	}
	gate := evaluateGate32(hasConnected, isLive, false)
	incomplete := !hasConnected || gate.IsLocked
	status, label, notice := "selesai", "Konfigurasi Selesai",
		"Konfigurasi perangkat wajib telah selesai dan terverifikasi."
	if incomplete {
		status, label, notice = "belum-selesai", "Konfigurasi Belum Selesai",
			"Konfigurasi router wajib belum lengkap. Klik untuk membuka Konfigurasi Router."
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("incomplete", incomplete).
		Set("status", status).
		Set("label", label).
		Set("isGateLocked", gate.IsLocked).
		Set("isLiveMode", isLive).
		Set("hasConnectedRouter", hasConnected).
		Set("mandatoryDevice", "router").
		Set("redirectUrl", "/setup").
		Set("notice", notice).
		Set("checkedAt", api.nowISO32())})
}

// --- gate GET/POST ---

func (api *batch32API) gateGet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	hasConnected, err := api.store.Connected32(ctx)
	if err != nil {
		// Gate GET error DB tidak ditelan persis legacy.
		api.logErr("/api/onboarding/gate", err)
		write500_32(w)
		return
	}
	isLive := api.isLive32()
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("gateState", evaluateGate32(hasConnected, isLive, false)).
		Set("hasConnectedRouter", hasConnected).
		Set("isLiveMode", isLive).
		Set("exemptPrefixes", exemptPrefixes32).
		Set("evaluatedAt", api.nowISO32())})
}

// gatePathname32 meniru pathname WHATWG URL dari
// "http://localhost:3000"+testPath (dummy Request legacy):
// tab/newline dibuang, C0/spasi tepi dipangkas, backslash
// pemisah path skema khusus, dot-segment dinormalisasi,
// query/fragment tidak ikut pathname, authority bisa
// berubah lewat "@host". ok=false = new Request melempar
// (500 generik legacy).
func gatePathname32(testPath string) (string, bool) {
	full := "http://localhost:3000" + testPath
	full = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(full)
	full = strings.TrimFunc(full, func(r rune) bool { return r <= ' ' })
	rest := strings.TrimPrefix(full, "http://")
	// Authority berakhir di pemisah pertama.
	end := len(rest)
	for i := 0; i < len(rest); i++ {
		if c := rest[i]; c == '/' || c == '\\' || c == '?' || c == '#' {
			end = i
			break
		}
	}
	authority, tail := rest[:end], rest[end:]
	// "@" di authority: userinfo "localhost:3000..."
	// tidak kosong, new Request legacy melempar
	// kredensial di URL (korpus gerbang).
	if strings.Contains(authority, "@") {
		return "", false
	}
	hostport := authority
	if hostport == "" {
		return "", false
	}
	// Port authority wajib digit 0-65535 (di luar kurung IPv6).
	host := hostport
	if strings.HasPrefix(hostport, "[") {
		close := strings.Index(hostport, "]")
		if close < 0 {
			return "", false
		}
		host = hostport[:close+1]
		if rem := hostport[close+1:]; rem != "" {
			if !strings.HasPrefix(rem, ":") || !validPort32(rem[1:]) {
				return "", false
			}
		}
	} else if i := strings.LastIndex(hostport, ":"); i >= 0 {
		host = hostport[:i]
		if !validPort32(hostport[i+1:]) {
			return "", false
		}
	}
	if host == "" || strings.ContainsAny(host, " <>^`{|}") ||
		(!strings.HasPrefix(host, "[") && strings.Contains(host, ":")) {
		return "", false
	}
	if tail == "" || tail[0] == '?' || tail[0] == '#' {
		return "/", true
	}
	path := tail
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return normalizeGatePath32(path), true
}

func validPort32(s string) bool {
	if s == "" {
		return true // "host:" port kosong sah WHATWG
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n <= 65535
}

// normalizeGatePath32: persen-encode set path WHATWG +
// normalisasi dot-segment; segmen kosong dipertahankan.
func normalizeGatePath32(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	segs := strings.Split(path, "/")
	out := []string{}
	trailingSlash := false
	for i, seg := range segs {
		low := strings.ToLower(seg)
		last := i == len(segs)-1
		switch low {
		case ".", "%2e":
			if last {
				trailingSlash = true
			}
		case "..", ".%2e", "%2e.", "%2e%2e":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			if last {
				trailingSlash = true
			}
		default:
			out = append(out, encodeGateSegment32(seg))
		}
	}
	joined := strings.Join(out, "/")
	if joined == "" {
		joined = "/"
	}
	if trailingSlash && !strings.HasSuffix(joined, "/") {
		joined += "/"
	}
	return joined
}

func encodeGateSegment32(seg string) string {
	var b strings.Builder
	for _, r := range seg {
		if r <= ' ' || r == '"' || r == '<' || r == '>' ||
			r == '^' || r == '`' || r == '{' || r == '|' ||
			r == '}' || r == 0x7f {
			for _, c := range []byte(string(r)) {
				fmt.Fprintf(&b, "%%%02X", c)
			}
			continue
		}
		if r > 0x7e {
			for _, c := range []byte(string(r)) {
				fmt.Fprintf(&b, "%%%02X", c)
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (api *batch32API) gatePost(w http.ResponseWriter, r *http.Request) {
	body, ok := api.readLoose32(w, r, "/api/onboarding/gate")
	if !ok {
		return
	}
	// JSON rusak/kosong ditelan jadi {} persis legacy;
	// body null = body.path melempar 500.
	if body == nil && api.lastBodyWasNull32(r) {
		write500_32(w)
		return
	}
	obj, _ := body.(map[string]any)
	pathVal, hasPath := obj["path"]
	if !hasPath || pathVal == nil {
		pathVal = "/api/alerts"
	}
	forceVal, hasForce := obj["forceLocked"]
	forceLocked := true
	if hasForce && forceVal != nil {
		forceLocked = jsTruthy22(forceVal)
	}
	pathname, valid := gatePathname32(jsString32(pathVal))
	if !valid {
		write500_32(w)
		return
	}
	// enforceOnboardingGate dummy: hasConnected tidak
	// diteruskan (default false), isLive dari env.
	blocked := false
	statusCode := 200
	if !isPathExempt32(pathname) {
		gate := evaluateGate32(false, api.isLive32(), forceLocked)
		if gate.IsLocked {
			blocked = true
			if strings.HasPrefix(pathname, "/api/") {
				statusCode = 423
			} else {
				statusCode = 307
			}
		}
	}
	// isPathExempt(testPath mentah): bukan string =
	// .startsWith melempar 500 persis legacy.
	pathStr, isString := pathVal.(string)
	if !isString {
		write500_32(w)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("testPath", sanitizeJSValue32(pathVal)).
		Set("isExempt", isPathExempt32(pathStr)).
		Set("isBlocked", blocked).
		Set("statusCode", statusCode).
		Set("evaluatedAt", api.nowISO32())})
}

// --- body longgar bersama ---

// readLoose32 membaca body cap 16 KiB lalu parse JSON
// longgar: nilai any (objek map, duplikat kunci terakhir
// menang, angka float64 termasuk Infinity dari 1e999).
// Mengembalikan (nil, true) untuk JSON rusak/kosong DAN
// body null; pemanggil membedakan lewat lastBodyWasNull32
// yang membaca penanda konteks. Cap lewat = 413 tercatat.
type ctxKey32 struct{}

func (api *batch32API) readLoose32(w http.ResponseWriter, r *http.Request, template string) (any, bool) {
	raw, tooLarge, err := readCappedBody(r, batch32BodyCap)
	if err != nil {
		api.logErr(template, err)
		write500_32(w)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	// request.json menelan BOM UTF-8 di awal.
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	value, valid := parseLooseJSON32(raw)
	*r = *r.WithContext(context.WithValue(r.Context(), ctxKey32{},
		valid && value == nil))
	if !valid {
		return nil, true
	}
	return value, true
}

func (api *batch32API) lastBodyWasNull32(r *http.Request) bool {
	v, _ := r.Context().Value(ctxKey32{}).(bool)
	return v
}

// parseLooseJSON32: JSON sah persis JSON.parse untuk
// nilai yang dipakai batch ini; trailing data = rusak.
func parseLooseJSON32(raw []byte) (any, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return convertJSValue32(value), true
}

func convertJSValue32(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, _ := strconv.ParseFloat(t.String(), 64)
		return f
	case []any:
		for i, item := range t {
			t[i] = convertJSValue32(item)
		}
		return t
	case map[string]any:
		for k, item := range t {
			t[k] = convertJSValue32(item)
		}
		return t
	default:
		return v
	}
}

// sanitizeJSValue32: JSON.stringify Infinity/NaN = null,
// -0 = 0, rekursif array/objek.
func sanitizeJSValue32(v any) any {
	switch t := v.(type) {
	case float64:
		if math.IsInf(t, 0) || math.IsNaN(t) {
			return nil
		}
		if t == 0 {
			return float64(0)
		}
		return t
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = sanitizeJSValue32(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = sanitizeJSValue32(item)
		}
		return out
	default:
		return v
	}
}

// jsString32 = String(v) JS persis untuk echo template
// legacy (integrations id/status, path gate, password
// redaksi): Infinity/-Infinity/NaN jadi teksnya, bukan
// "null" semantik JSON.stringify di jsString20 (m1
// review Dewi, terbukti korpus gerbang). Array rekursif,
// null di array jadi "" persis String([...]).
func jsString32(v any) string {
	switch t := v.(type) {
	case float64:
		if math.IsInf(t, 1) {
			return "Infinity"
		}
		if math.IsInf(t, -1) {
			return "-Infinity"
		}
		if math.IsNaN(t) {
			return "NaN"
		}
		return jsString20(t)
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			if item != nil {
				parts[i] = jsString32(item)
			}
		}
		return strings.Join(parts, ",")
	default:
		return jsString20(v)
	}
}

// field32 membaca field objek dengan semantik ??: absen
// atau null = default. Non-objek = semua default.
func field32(body any, key string, def any) any {
	obj, _ := body.(map[string]any)
	if obj == nil {
		return def
	}
	if v, present := obj[key]; present && v != nil {
		return v
	}
	return def
}

// --- integrations ---

type integrationTemplate32 struct {
	id, name, category, description, target, envKey string
	routeURL, routeLabel, benefit                   string
	requiredVars                                    []string
}

var integrationTemplates32 = []integrationTemplate32{
	{
		id: "opt-olt-hsgq", name: "OLT HSGQ & Port PON", category: "akses",
		description: "Pemantauan status port optik PON, redaman RX/TX Power ONU, dan inventaris modem GPON/EPON.",
		target:      "OLT HSGQ (SNMP / Telnet Management)", envKey: "OLT_HSGQ_HOST",
		routeURL: "/app/cpe", routeLabel: "Kelola OLT & PON",
		benefit:      "Mendeteksi kabel fiber putus dan redaman drop sebelum pelanggan komplain.",
		requiredVars: []string{"OLT_HSGQ_HOST", "OLT_HSGQ_USER", "OLT_HSGQ_PASSWORD"},
	},
	{
		id: "opt-genieacs-nbi", name: "GenieACS NBI (TR-069 ACS)", category: "akses",
		description: "Diagnostik CPE/ONU pelanggan dari jarak jauh, reboot modem, dan baca parameter Wi-Fi.",
		target:      "GenieACS NBI API (Port 7557)", envKey: "GENIEACS_NBI_URL",
		routeURL: "/app/genieacs", routeLabel: "GenieACS (TR-069)",
		benefit:      "Teknisi dapat troubleshooting Wi-Fi tanpa datang ke rumah pelanggan.",
		requiredVars: []string{"GENIEACS_NBI_URL"},
	},
	{
		id: "opt-netflow-collector", name: "NetFlow v5/v9 Collector", category: "monitoring",
		description: "Penerimaan aliran sampel trafik UDP port 2055 untuk analisis top talker, protokol, dan lonjakan anomali.",
		target:      "Go NetFlow Engine (UDP 2055)", envKey: "NETFLOW_COLLECTOR_HOST",
		routeURL: "/app/netflow", routeLabel: "Papan NetFlow",
		benefit:      "Mengetahui IP pelanggan yang menyedot bandwidth besar atau terindikasi DDoS.",
		requiredVars: []string{"NETFLOW_COLLECTOR_HOST"},
	},
	{
		id: "opt-whatsapp-gateway", name: "Gateway Notifikasi WhatsApp", category: "notifikasi",
		description: "Pengiriman otomatis tiket alert gangguan jaringan ke grup teknisi NOC atau nomor teknisi lapangan.",
		target:      "WhatsApp API Gateway / Bot Service", envKey: "WHATSAPP_API_KEY",
		routeURL: "/app/alert/whatsapp", routeLabel: "Setup WhatsApp",
		benefit:      "Eskalasi insiden otomatis dalam 5 detik saat terjadi link down.",
		requiredVars: []string{"WHATSAPP_API_KEY", "WHATSAPP_API_URL"},
	},
	{
		id: "opt-billing-sync", name: "Sinkronisasi Sistem Billing", category: "billing",
		description: "Rekonsiliasi berkala akun PPPoE dengan status pembayaran pelanggan (Lunas vs Isolir).",
		target:      "Scraper HTML / REST API Billing ISP", envKey: "BILLING_URL",
		routeURL: "/app/billing", routeLabel: "Status Billing",
		benefit:      "Mencegah pelanggan nunggak tetap menikmati internet aktif.",
		requiredVars: []string{"BILLING_URL", "BILLING_USERNAME", "BILLING_PASSWORD"},
	},
}

// envIntegration32: paritas overview dari sisi Go saja
// (M1 review Batch 32). Nama env yang TIDAK diteruskan
// compose ke app legacy hari ini dianggap absen di Go,
// walau backend menerimanya (WHATSAPP_API_KEY whitelist
// kosong backend warisan Batch 23/30 untuk kirim WA Go)
// atau absen dua sisi (NETFLOW_COLLECTOR_HOST,
// WHATSAPP_API_URL, *_MODE per envKey). Menambahnya ke
// app mengubah perilaku legacy sejak merge-deploy
// flag-mati: WHATSAPP_API_KEY app mengubah kirim/retry
// WA legacy dari simulasi jadi kirim nyata menembus
// gerbang flag Batch 30; nama absen lain mengubah
// status/mode overview legacy. Jadi compose tidak
// menambah nama-nama itu sisi app maupun backend, dan
// Go tidak menghitung kehadirannya sebagai
// terkonfigurasi/simulator — persis legacy app hari
// ini. Status whatsapp/netflow hanya bisa
// terkonfigurasi via count DB/override; mode hanya
// DEVICE_MODE (sudah dua sisi warisan). Nilai secret
// tidak dibaca/ditampilkan di jalur ini.
func (api *batch32API) envIntegration32(name string) string {
	switch name {
	case "WHATSAPP_API_KEY", "WHATSAPP_API_URL",
		"NETFLOW_COLLECTOR_HOST",
		"OLT_HSGQ_HOST_MODE", "GENIEACS_NBI_URL_MODE",
		"NETFLOW_COLLECTOR_HOST_MODE",
		"WHATSAPP_API_KEY_MODE", "BILLING_URL_MODE":
		return ""
	}
	return api.env(name)
}

func (api *batch32API) integrationsOverview32(ctx context.Context) any {
	api.mu.Lock()
	dynamic := make(map[string]any, len(api.overrides))
	for k, v := range api.overrides {
		dynamic[k] = v
	}
	api.mu.Unlock()
	counts, err := api.store.IntegrationCounts32(ctx,
		!jsTruthy22(dynamic["opt-olt-hsgq"]),
		!jsTruthy22(dynamic["opt-whatsapp-gateway"]),
		!jsTruthy22(dynamic["opt-billing-sync"]))
	if err != nil {
		// Error DB ditelan utuh, parsial dipertahankan.
		api.logErr("/api/onboarding/integrations", err)
	}
	for id := range counts {
		dynamic[id] = "terkonfigurasi"
	}
	items := make([]any, 0, len(integrationTemplates32))
	configured := 0
	for _, tpl := range integrationTemplates32 {
		var status any
		mode := "simulator"
		if override, present := dynamic[tpl.id]; present && jsTruthy22(override) {
			status = sanitizeJSValue32(override)
			// Item ber-override selalu mode template.
		} else {
			allFilled := true
			for _, name := range tpl.requiredVars {
				if fase1.JSTrim(api.envIntegration32(name)) == "" {
					allFilled = false
					break
				}
			}
			if allFilled {
				status = "terkonfigurasi"
			} else {
				status = "belum-dikonfigurasi"
			}
			isSim := strings.ToLower(api.envIntegration32(tpl.envKey+"_MODE")) == "simulator" ||
				strings.ToLower(api.env("DEVICE_MODE")) == "simulator"
			if !isSim {
				mode = "real"
			}
		}
		if status == "terkonfigurasi" {
			configured++
		}
		items = append(items, store.NewObj().
			Set("id", tpl.id).
			Set("name", tpl.name).
			Set("category", tpl.category).
			Set("description", tpl.description).
			Set("targetDeviceOrService", tpl.target).
			Set("envKey", tpl.envKey).
			Set("status", status).
			Set("mode", mode).
			Set("routeUrl", tpl.routeURL).
			Set("routeLabel", tpl.routeLabel).
			Set("benefit", tpl.benefit).
			Set("requiredVars", tpl.requiredVars))
	}
	total := len(integrationTemplates32)
	return store.NewObj().
		Set("total", total).
		Set("configuredCount", configured).
		Set("unconfiguredCount", total-configured).
		Set("completionPercentage", int(math.Round(float64(configured)/float64(total)*100))).
		Set("items", items)
}

func (api *batch32API) integrationsGet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{api.integrationsOverview32(ctx)})
}

func (api *batch32API) integrationsPost(w http.ResponseWriter, r *http.Request) {
	raw, tooLarge, err := readCappedBody(r, batch32BodyCap)
	if err != nil {
		api.logErr("/api/onboarding/integrations", err)
		write500_32(w)
		return
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	body, valid := parseLooseJSON32(raw)
	if !valid {
		writeFlatError(w, http.StatusBadRequest, "Payload JSON tidak valid")
		return
	}
	if body == nil {
		// body.id pada null melempar 500 persis legacy.
		write500_32(w)
		return
	}
	obj, _ := body.(map[string]any)
	id, status := obj["id"], obj["status"]
	if !jsTruthy22(id) || !jsTruthy22(status) {
		writeFlatError(w, http.StatusUnprocessableEntity,
			"id dan status wajib diisi")
		return
	}
	// Override hanya map memori proses, id/status tanpa
	// validasi enum/kenal persis legacy (Q4).
	api.mu.Lock()
	api.overrides[jsString32(id)] = status
	api.mu.Unlock()
	ctx, cancel := api.ctx25(r)
	defer cancel()
	writeFase1JSON(w, http.StatusOK, struct {
		Data    any    `json:"data"`
		Message string `json:"message"`
	}{api.integrationsOverview32(ctx),
		"Status integrasi " + jsString32(id) +
			" berhasil diperbarui menjadi " + jsString32(status) + "."})
}

// --- mikrotik status ---

type mikrotikStatus32 struct {
	Configured         bool
	IsGateUnlocked     bool
	EnvConfigured      bool
	DatabaseConfigured bool
	RouterCount        int
	ActiveRouterCount  int
	Primary            *store.Router32
}

func (api *batch32API) mikrotikStatus32(ctx context.Context) mikrotikStatus32 {
	envConfigured := fase1.JSTrim(api.env("MIKROTIK_REST_HOST")) != "" &&
		fase1.JSTrim(api.env("MIKROTIK_REST_USER")) != ""
	st := mikrotikStatus32{EnvConfigured: envConfigured}
	rows, err := api.store.Routers32(ctx)
	if err != nil {
		api.logErr("/api/onboarding/mikrotik", err)
		return st
	}
	st.RouterCount = len(rows)
	st.DatabaseConfigured = len(rows) > 0
	for i := range rows {
		if rows[i].Status == "aktif" && rows[i].LastSeenAt != nil {
			st.ActiveRouterCount++
		}
	}
	if len(rows) > 0 {
		primary := rows[0]
		st.Primary = &primary
	}
	hasVerified := (st.Primary != nil && st.Primary.LastSeenAt != nil) ||
		st.ActiveRouterCount > 0
	st.Configured = hasVerified
	st.IsGateUnlocked = hasVerified
	return st
}

func (api *batch32API) mikrotikGet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	st := api.mikrotikStatus32(ctx)
	var primary any
	if st.Primary != nil {
		var lastSeen any
		if st.Primary.LastSeenAt != nil {
			lastSeen = isoTime(*st.Primary.LastSeenAt)
		}
		primary = store.NewObj().
			Set("name", st.Primary.Name).
			Set("host", st.Primary.Host).
			Set("port", 443).
			Set("username", st.Primary.Username).
			Set("status", st.Primary.Status).
			Set("lastSeenAt", lastSeen)
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("configured", st.Configured).
		Set("isGateUnlocked", st.IsGateUnlocked).
		Set("envConfigured", st.EnvConfigured).
		Set("databaseConfigured", st.DatabaseConfigured).
		Set("routerCount", st.RouterCount).
		Set("activeRouterCount", st.ActiveRouterCount).
		Set("primaryRouter", primary).
		Set("checkedAt", api.nowISO32())})
}

// --- steps ---

func (api *batch32API) steps(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	ctx, cancel := api.ctx25(r)
	defer cancel()
	completed, err := api.store.Steps32(ctx, actor.UserID)
	if err != nil {
		// Fallback mock: 2 langkah pertama selesai,
		// gateCleared true persis legacy DB mati.
		api.logErr("/api/onboarding/steps", err)
		completed = []string{}
		for _, step := range store.MockOnboardingSteps32() {
			if step.Status == "selesai" {
				completed = append(completed, step.ID)
			}
		}
	}
	if completed == nil {
		completed = []string{}
	}
	done := map[string]bool{}
	for _, id := range completed {
		done[id] = true
	}
	steps := store.MockOnboardingSteps32()
	for i := range steps {
		if done[steps[i].ID] {
			steps[i].Status = "selesai"
			continue
		}
		unlocked := true
		for _, pre := range steps[i].Prerequisites {
			if !done[pre] {
				unlocked = false
				break
			}
		}
		if !unlocked {
			steps[i].Status = "terkunci"
		} else if steps[i].Status == "selesai" || steps[i].Status == "terkunci" {
			steps[i].Status = "belum-mulai"
		}
	}
	completedSteps, requiredTotal, requiredCompleted := 0, 0, 0
	gatePassed := false
	for _, step := range steps {
		if step.Status == "selesai" {
			completedSteps++
		}
		if step.Type == "wajib" {
			requiredTotal++
			if step.Status == "selesai" {
				requiredCompleted++
			}
		}
		if step.ID == "step-router-mikrotik" {
			gatePassed = step.Status == "selesai"
		}
	}
	overview := store.NewObj().
		Set("totalSteps", len(steps)).
		Set("completedSteps", completedSteps).
		Set("requiredTotal", requiredTotal).
		Set("requiredCompleted", requiredCompleted).
		Set("isGatePassed", gatePassed).
		Set("completionPercentage",
			int(math.Round(float64(completedSteps)/float64(len(steps))*100))).
		Set("steps", steps).
		Set("guides", store.MockOnboardingGuides32())
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{store.NewObj().
		Set("steps", steps).
		Set("overview", overview).
		Set("completedStepIds", completed).
		Set("gateCleared", gatePassed).
		Set("retrievedAt", api.nowISO32())})
}

// --- probe mikrotik ---

var splitHost32Re = regexp.MustCompile(
	`(?i)^(?:(https?)://)?(\[[^\]]+\]|[^:/\s]+)(?::(\d{1,5}))?/?$`)

func splitHost32(raw string) (host string, port *int, useTls *bool) {
	trimmed := fase1.JSTrim(raw)
	m := splitHost32Re.FindStringSubmatch(trimmed)
	if m == nil {
		return trimmed, nil, nil
	}
	if m[3] != "" {
		n, _ := strconv.Atoi(m[3])
		if n < 1 || n > 65535 {
			return trimmed, nil, nil
		}
		port = &n
	}
	if m[1] != "" {
		tls := strings.EqualFold(m[1], "https")
		useTls = &tls
	}
	return m[2], port, useTls
}

func isJSSpace32(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680,
		0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

const invalidHostChars32 = "!@#$%^&*()+=<>[]{}|\\~`\"',?"

var mikrotikHints32 = map[string]string{
	"INVALID_HOST":       "Isi host berupa IP atau domain saja, tanpa path, spasi, atau kredensial.",
	"TIMEOUT":            "Router tidak menjawab tepat waktu. Periksa router menyala, rute jaringan, dan firewall.",
	"AUTH_FAILED":        "Periksa username dan password akun RouterOS (butuh hak akses api/rest).",
	"CONNECTION_CLOSED":  "Router menerima sambungan lalu langsung memutusnya. Biasanya IP server ini tidak ada di daftar yang diizinkan layanan www (/ip service, kolom address). TAMBAHKAN IP server ke daftar yang sudah ada (jangan mengganti). Jika jalur melewati NAT, alamat yang dilihat router bisa berbeda: cek /ip firewall connection print where dst-port=<port-www>.",
	"CONNECTION_REFUSED": "Port REST mati atau salah. Cek layanan www dan PORT yang berlaku di router, lalu isi port itu di form (atau tulis IP:port di host). Jika bertanda X, aktifkan dengan /ip service enable www.",
	"NOT_FOUND":          "REST belum aktif. Pastikan RouterOS v7 dan layanan www-ssl aktif.",
	"DNS_ERROR":          "Nama host tidak bisa di-resolve. Periksa ejaan domain atau pakai alamat IP.",
	"NETWORK_ERROR":      "Router tidak dapat dijangkau. Pastikan alamat benar, router menyala, dan jaringan tersambung.",
	"HTTP_ERROR":         "Router membalas status tak terduga. Periksa log RouterOS.",
	"WRONG_PORT":         "REST RouterOS jalan di layanan www (80) atau www-ssl (443). Port 8728/8729 adalah API biner, dan port Winbox (8291) tidak melayani HTTP.",
	"TLS_ERROR":          "www-ssl RouterOS memakai sertifikat self-signed secara bawaan. Pasang sertifikat yang valid di router, atau pakai layanan www (HTTP) lewat jaringan privat/VPN. Bila router sebenarnya tidak memakai HTTPS di port ini, hilangkan centang HTTPS.",
	"CONNECTION_FAILED":  "Penyebab tidak dikenal. Periksa alamat, port, dan log server.",
}

func mikrotikHint32(code string) string {
	if code == "UNREACHABLE" {
		return mikrotikHints32["NETWORK_ERROR"]
	}
	if hint, ok := mikrotikHints32[code]; ok {
		return hint
	}
	return mikrotikHints32["CONNECTION_FAILED"]
}

func (api *batch32API) mikrotikPost(w http.ResponseWriter, r *http.Request) {
	raw, tooLarge, err := readCappedBody(r, batch32BodyCap)
	if err != nil {
		api.logErr("/api/onboarding/mikrotik", err)
		write500_32(w)
		return
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	body, valid := parseLooseJSON32(raw)
	if !valid {
		writeFlatError(w, http.StatusBadRequest, "Payload JSON tidak valid")
		return
	}
	if body == nil {
		write500_32(w)
		return
	}
	nameVal := field32(body, "name", "Router Core Utama")
	hostVal := field32(body, "host", "")
	portVal := field32(body, "port", float64(443))
	usernameVal := field32(body, "username", "")
	passwordVal := field32(body, "password", "")
	useTlsVal := field32(body, "useTls", true)
	modeVal := field32(body, "mode", nil)
	// Validator .trim() tipe salah melempar 500 persis
	// legacy (urutan name, host, username sesudah port).
	name, nameOK := nameVal.(string)
	host, hostOK := hostVal.(string)
	username, usernameOK := usernameVal.(string)
	if !nameOK || !hostOK || !usernameOK {
		write500_32(w)
		return
	}
	var errors32 []string
	if fase1.JSTrim(name) == "" {
		errors32 = append(errors32, "Nama router wajib diisi.")
	}
	rawHost := fase1.JSTrim(host)
	if rawHost == "" {
		errors32 = append(errors32, "IP host atau domain router wajib diisi.")
	} else if strings.ContainsAny(rawHost, invalidHostChars32) ||
		strings.IndexFunc(rawHost, isJSSpace32) >= 0 {
		errors32 = append(errors32, "Host memuat karakter tidak valid.")
	}
	if p := fase1.JSNumber(portVal); p < 1 || p > 65535 {
		errors32 = append(errors32,
			"Port REST API harus berada di antara 1 dan 65535.")
	}
	if fase1.JSTrim(username) == "" {
		errors32 = append(errors32, "Username REST API wajib diisi.")
	}
	if len(errors32) > 0 {
		writeFase1JSON(w, http.StatusOK, struct {
			Data any `json:"data"`
		}{store.NewObj().
			Set("ok", false).
			Set("latencyMs", 0).
			Set("testedAt", api.nowISO32()).
			Set("message", "Validasi konfigurasi gagal.").
			Set("errors", errors32)})
		return
	}

	parsedHost, parsedPort, parsedTls := splitHost32(host)
	effPort := portVal
	if parsedPort != nil {
		effPort = float64(*parsedPort)
	}
	effTls := useTlsVal
	if parsedTls != nil {
		effTls = *parsedTls
	}
	passwordStr := ""
	if jsTruthy22(passwordVal) {
		passwordStr = jsString32(passwordVal)
	}
	fail := func(code, message string, latencyMs int64) {
		writeFase1JSON(w, http.StatusOK, struct {
			Data any `json:"data"`
		}{store.NewObj().
			Set("ok", false).
			Set("latencyMs", latencyMs).
			Set("testedAt", api.nowISO32()).
			Set("code", code).
			Set("message", deviceprobe.RedactSecrets(message, username, passwordStr)).
			Set("errors", []string{mikrotikHint32(code)})})
	}
	succeed := func(latencyMs int64, message string,
		version, boardName string, cpuLoad int,
		freeMemory, totalMemory uint64, uptime string) {
		// Sukses tidak diredaksi ulang persis legacy
		// (m2 Dewi): pesan/details simulator konstanta,
		// real sudah diredaksi preflight di hulu.
		mb := func(bytes uint64) int64 {
			return int64(math.Round(float64(bytes) / (1024 * 1024)))
		}
		writeFase1JSON(w, http.StatusOK, struct {
			Data any `json:"data"`
		}{store.NewObj().
			Set("ok", true).
			Set("latencyMs", latencyMs).
			Set("testedAt", api.nowISO32()).
			Set("message", message).
			Set("details", store.NewObj().
				Set("version", version).
				Set("boardName", boardName).
				Set("cpuLoad", cpuLoad).
				Set("freeMemoryMb", mb(freeMemory)).
				Set("totalMemoryMb", mb(totalMemory)).
				Set("uptime", uptime))})
	}

	if modeVal == "simulator" {
		// Konstruktor klien legacy sanitizeHost melempar
		// di luar try: host/port tak tersanitasi = 500.
		portFloat, portIsNumber := effPort.(float64)
		if !portIsNumber || portFloat != math.Trunc(portFloat) ||
			math.IsInf(portFloat, 0) || math.IsNaN(portFloat) {
			write500_32(w)
			return
		}
		portInt := int(portFloat)
		u, serr := sanitizeHost21(parsedHost, &portInt)
		if serr != nil {
			write500_32(w)
			return
		}
		last := u.hostname
		if i := strings.LastIndex(last, "."); i >= 0 {
			last = last[i+1:]
		}
		switch last {
		case "0":
			fail("TIMEOUT",
				"Koneksi ke router lambat atau terputus (timeout).", 0)
		case "255":
			fail("AUTH_FAILED",
				"router menolak login (HTTP 401): periksa username dan password.", 0)
		default:
			succeed(12, "Koneksi ke router (simulator) berhasil.",
				"7.14 (stable)", "RB4011iGS+", 8,
				805306368, 1073741824, "3d4h12m")
		}
		return
	}

	// Real: WRONG_PORT seketika persis probeRouterApi.
	if portFloat, isNumber := effPort.(float64); isNumber &&
		(portFloat == 8728 || portFloat == 8729) {
		fail("WRONG_PORT", fmt.Sprintf(
			"Port %s adalah API biner, bukan REST. Aktifkan layanan www (80) atau www-ssl (443), atau pilih protokol Binary API.",
			store.JSNumberToString(portFloat)), 0)
		return
	}
	// Tipe salah diteruskan legacy ke preflight Go dan
	// ditolak decode 400 json.message yang sama.
	portFloat, portIsNumber := effPort.(float64)
	tlsBool, tlsIsBool := effTls.(bool)
	password, passwordIsString := passwordVal.(string)
	if !portIsNumber || portFloat != math.Trunc(portFloat) ||
		math.IsInf(portFloat, 0) || math.IsNaN(portFloat) ||
		portFloat > math.MaxInt32 || portFloat < math.MinInt32 ||
		!tlsIsBool || !passwordIsString {
		fail("CONNECTION_FAILED", "host dan username wajib", 0)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res := api.preflight(ctx, routerproxy.PreflightInput{
		Host: parsedHost, Port: int(portFloat), Protocol: "rest",
		UseSsl: tlsBool, Username: fase1.JSTrim(username),
		Password: password,
	})
	if !res.OK {
		code := res.Code
		if code == "" {
			code = "CONNECTION_FAILED"
		}
		fail(code, res.Message, res.LatencyMs)
		return
	}
	succeed(res.LatencyMs, res.Message, res.Version,
		res.BoardName, res.CPULoad, res.FreeMemory,
		res.TotalMemory, res.Uptime)
}
