package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

// Batch 18 aksi/probe routers + CPE 7 endpoint POST Jalur A:
// routers/{id}/ping, routers/{id}/test, routers/discover,
// routers/test, cpe/{id}/reboot, cpe/{id}/wifi, cpe/test.
// Flag pecah 6 literal "1" bawaan mati app-saja, urutan nyala
// risiko menaik (sisa 172->165): GO_CPE_TEST (cpe/test ->171),
// GO_ROUTER_DISCOVER (discover ->170), GO_ROUTER_TEST
// ({id}/test+routers/test ->168), GO_ROUTER_PING (ping ->167,
// Q1 sesi-saja target bebas ditahan penegasan), GO_CPE_WIFI
// (wifi ->166), GO_CPE_REBOOT (reboot ->165 terakhir).
// Go tidak membaca flag. Guard persis legacy: ping sesi-saja
// tanpa permission (Q1), router:manage 3, cpe:manage 3;
// permission sebelum validasi; api-key read tertolak POST,
// read-write pemilik berpermission lolos (Q2/Q3). Mesin Go
// existing dipakai ulang in-process: routerproxy Source.
// Measure (ping) + Preflighter.Preflight (test), cpe.Client +
// genieConfig Batch 16 (reboot/wifi/test; cpe.Service
// Reboot/ChangeWifi TIDAK dipakai, tidak paritas). Audit
// persis legacy termasuk nol audit ping/discover/routers-test/
// cpe-test (Q4): router-connection-tested {id}/test,
// cpe-changed 2xx reboot/wifi + audit transaksi reboot.
// Cap body 16 KiB semua grup 413 tercatat Q8; proxy timeout
// per grup pola explorer, ctx handler di bawahnya. Log hanya
// kelas error + templat teredaksi, tanpa id/host/target/
// username/sandi/PPPoE/nama/SSID. Timeout aksi = hasil tak
// diketahui: tidak ada retry otomatis di sini/proxy (Q2).

const routerCpeBodyCap = 16 << 10

type RouterCpeActionsStore interface {
	RouterPingByID(ctx context.Context, id string) (*store.RouterPingRow, error)
	RouterTestByID(ctx context.Context, id string) (*store.RouterTestRow, error)
	TouchRouterLastSeen(ctx context.Context, id string, now time.Time) error
	CpeCustomerByID(ctx context.Context, id string) (*store.CpeCustomerRow, error)
	CreateCpeRebootTask(ctx context.Context, userID string, customer store.CpeCustomerRow) (*store.CpeRebootTaskRow, error)
	FinishCpeTask(ctx context.Context, taskID, status string, payload json.RawMessage, now time.Time) error
	ActorLabel(ctx context.Context, userID string) (string, error)
	SaveDeviceTest(ctx context.Context, r store.DeviceTestRecord) error
	RecordAuditService(ctx context.Context, userID, action, target string, detail any) error
}

// genieNbi: permukaan cpe.Client yang dipakai Batch 18;
// tes mengganti dengan fake NBI (nol perangkat asli).
type genieNbi interface {
	ListDevices(ctx context.Context, queryJSON string) ([]map[string]any, error)
	ListDevicesProjected(ctx context.Context, queryJSON, projection string) ([]map[string]any, error)
	PostTask(ctx context.Context, deviceID string, task map[string]any, connectionRequest bool, waitMs int) (int, string, error)
}

type restProbe struct {
	Port   int
	TLS    bool
	Status any // 200 | 401 | "reset"
}

type routerCpeAPI struct {
	store     RouterCpeActionsStore
	measure   RouterReader
	preflight RouterPreflight
	env       func(string) string
	logger    *slog.Logger
	now       func() time.Time

	genieClient   func(cfg genieConfig, timeoutMs int) genieNbi
	discoverProbe func(ctx context.Context, ip string, port int, tls bool) *restProbe
	readProc      func(path string) ([]byte, error)
}

func registerRouterCpeActions(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	preflight := opts.RouterPreflight
	if preflight == nil {
		preflight = routerproxy.NewPreflighter(batch2Logger(opts))
	}
	api := &routerCpeAPI{
		store: opts.RouterCpeActions, measure: opts.Routers,
		preflight: preflight, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		genieClient: func(cfg genieConfig, timeoutMs int) genieNbi {
			return cfg.client(timeoutMs)
		},
		discoverProbe: realProbeRest,
		readProc:      os.ReadFile,
	}
	if opts.RouterCpeGenieClient != nil {
		api.genieClient = opts.RouterCpeGenieClient
	}
	if opts.RouterCpeDiscoverProbe != nil {
		api.discoverProbe = opts.RouterCpeDiscoverProbe
	}
	if opts.RouterCpeReadProc != nil {
		api.readProc = opts.RouterCpeReadProc
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	router := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermRouterManage})(h)
	}
	cpe := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(h)
	}
	cpeAudit := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermCPEManage})(
			guard.WithAudit(AuditOptions{Action: "cpe-changed"})(h))
	}
	// Ping sesi-saja persis legacy (Q1 blocker flag).
	mux.Handle("POST /api/routers/{id}/ping", session(api.routerPing))
	mux.Handle("/api/routers/{id}/ping", methodNotAllowed("POST"))
	mux.Handle("POST /api/routers/{id}/test", router(api.routerTestByID))
	mux.Handle("/api/routers/{id}/test", methodNotAllowed("POST"))
	// Literal menang wildcard {id} (discover/test bukan id).
	mux.Handle("POST /api/routers/discover", router(api.routerDiscover))
	stubLiteralPost(mux, "/api/routers/discover", "POST")
	mux.Handle("POST /api/routers/test", router(api.routerTestAdhoc))
	stubLiteralPost(mux, "/api/routers/test", "POST")
	// CPE: reboot {id}=customerId, wifi {id}=deviceId.
	mux.Handle("POST /api/cpe/{id}/reboot", cpeAudit(api.cpeReboot))
	mux.Handle("/api/cpe/{id}/reboot", methodNotAllowed("POST"))
	mux.Handle("POST /api/cpe/{id}/wifi", cpeAudit(api.cpeWifi))
	mux.Handle("/api/cpe/{id}/wifi", methodNotAllowed("POST"))
	mux.Handle("POST /api/cpe/test", cpe(api.cpeTest))
	stubLiteralPost(mux, "/api/cpe/test", "POST")
}

func (api *routerCpeAPI) logErr(template string, err error) {
	api.logger.Error("router-cpe-actions handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *routerCpeAPI) internal500(w http.ResponseWriter, template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func (api *routerCpeAPI) readBodyCap(w http.ResponseWriter, r *http.Request, template string) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, tooLarge, err := readCappedBody(r, routerCpeBodyCap)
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

// readJsonLegacy18: 415/400 persis readJson legacy.
func (api *routerCpeAPI) readJsonLegacy18(w http.ResponseWriter, r *http.Request, template string) (any, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, false
	}
	body, ok := api.readBodyCap(w, r, template)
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

// --- routers/{id}/ping (sesi-saja, Q1) ---

var (
	pingUUIDRe   = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	pingTargetRe = regexp.MustCompile(`^([a-zA-Z0-9][-a-zA-Z0-9.]*[a-zA-Z0-9]|\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})$`)
)

func writePing400(w http.ResponseWriter, message string) {
	errObj := store.NewObj()
	errObj.Set("message", message)
	out := store.NewObj()
	out.Set("error", errObj)
	writeFase1JSON(w, http.StatusBadRequest, out)
}

func jsFalsy(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case bool:
		return !t
	case float64:
		return t == 0 || math.IsNaN(t)
	case string:
		return t == ""
	}
	return false
}

type pingPacket struct {
	Seq        float64
	Host       string
	Size       float64
	TTL        float64
	Time       string
	PacketLoss float64
	MinRtt     string
	AvgRtt     string
	MaxRtt     string
}

func jsNumDefault(v any, present bool, d float64) float64 {
	if !present {
		return d
	}
	n := fase1.JSNumber(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return d
	}
	return n
}

func jsStrDefault(v any, present bool, d string) string {
	if !present {
		return d
	}
	if s, ok := v.(string); ok {
		return s
	}
	return d
}

// formatPingOutput18: port persis formatPingOutput legacy,
// termasuk RTT palsu paket kosong (Q5).
func formatPingOutput18(target string, count float64, packets []pingPacket) *store.Obj {
	received := 0
	for _, p := range packets {
		if p.PacketLoss == 0 {
			received++
		}
	}
	lossPct := 0.0
	if count > 0 {
		lossPct = jsRound((count - float64(received)) / count * 100)
	}
	lines := []string{fmt.Sprintf("PING %s (%s) 56(84) bytes of data.", target, target)}
	for _, p := range packets {
		if p.PacketLoss == 0 {
			size := p.Size
			if size == 0 {
				size = 56
			}
			host := p.Host
			if host == "" {
				host = target
			}
			ttl := p.TTL
			if ttl == 0 {
				ttl = 64
			}
			lines = append(lines, fmt.Sprintf("%s bytes from %s: icmp_seq=%s ttl=%s time=%s",
				store.JSNumberToString(size), host,
				store.JSNumberToString(p.Seq+1),
				store.JSNumberToString(ttl), p.Time))
		} else {
			lines = append(lines, fmt.Sprintf("Request timeout for icmp_seq %s",
				store.JSNumberToString(p.Seq+1)))
		}
	}
	minRtt, avgRtt, maxRtt := "1.2ms", "1.4ms", "1.6ms"
	if len(packets) > 0 {
		last := packets[len(packets)-1]
		minRtt = last.MinRtt
		if minRtt == "" {
			minRtt = packets[0].Time
		}
		avgRtt = last.AvgRtt
		if avgRtt == "" {
			avgRtt = packets[0].Time
		}
		maxRtt = last.MaxRtt
		if maxRtt == "" {
			maxRtt = last.Time
		}
	}
	lines = append(lines, fmt.Sprintf("--- %s ping statistics ---", target))
	lines = append(lines, fmt.Sprintf("%s packets transmitted, %d received, %s%% packet loss",
		store.JSNumberToString(count), received, store.JSNumberToString(lossPct)))
	if received > 0 {
		lines = append(lines, fmt.Sprintf("rtt min/avg/max = %s/%s/%s", minRtt, avgRtt, maxRtt))
	}
	packetObjs := make([]any, 0, len(packets))
	for _, p := range packets {
		o := store.NewObj()
		o.Set("seq", p.Seq).Set("host", p.Host).Set("size", p.Size).
			Set("ttl", p.TTL).Set("time", p.Time).Set("packetLoss", p.PacketLoss)
		packetObjs = append(packetObjs, o)
	}
	stats := store.NewObj()
	stats.Set("sent", count).Set("received", received).
		Set("packetLossPct", lossPct).Set("minRtt", minRtt).
		Set("avgRtt", avgRtt).Set("maxRtt", maxRtt)
	lineObjs := make([]any, len(lines))
	for i, l := range lines {
		lineObjs[i] = l
	}
	data := store.NewObj()
	data.Set("ok", received > 0).Set("target", target).Set("count", count).
		Set("packets", packetObjs).Set("stats", stats).
		Set("terminalLines", lineObjs)
	return data
}

func (api *routerCpeAPI) routerPing(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/{id}/ping"
	body, ok := api.readBodyCap(w, r, template)
	if !ok {
		return
	}
	// request.json().catch(() => ({})): JSON rusak = {};
	// tanpa cek content-type. Body null = TypeError di luar
	// try legacy = 500; non-objek lain = bawaan.
	var raw any
	obj := map[string]any{}
	if err := json.Unmarshal(body, &raw); err == nil {
		if raw == nil {
			api.internal500(w, template, errors.New("body null"))
			return
		}
		if m, isObj := raw.(map[string]any); isObj {
			obj = m
		}
	}
	targetVal := obj["host"]
	if jsFalsy(targetVal) {
		targetVal = obj["target"]
	}
	if jsFalsy(targetVal) {
		targetVal = "8.8.8.8"
	}
	count := fase1.JSNumber(obj["count"])
	if count == 0 || math.IsNaN(count) {
		count = 4
	}
	targetStr, isStr := targetVal.(string)
	if !isStr {
		writePing400(w, "targetInput.trim is not a function")
		return
	}
	target := fase1.JSTrim(targetStr)
	if !pingTargetRe.MatchString(target) {
		writePing400(w, "Target host atau IP tidak valid.")
		return
	}
	count = math.Min(math.Max(1, count), 10)
	id := r.PathValue("id")
	if !pingUUIDRe.MatchString(id) {
		writePing400(w, "ID router tidak valid.")
		return
	}
	ctx, cancel := ctxTimeout(r, 12*time.Second)
	defer cancel()
	row, err := api.store.RouterPingByID(ctx, id)
	if err != nil {
		// Legacy: galat DB di dalam try route = 400 pesan
		// mentah; kelas Go dicatat Q8, tanpa bocor query.
		api.logErr(template, err)
		writePing400(w, "Gagal mengeksekusi ping dari router.")
		return
	}
	if row == nil || row.Status != "aktif" {
		writePing400(w, "Router tidak ditemukan atau tidak aktif.")
		return
	}
	if row.DecryptErrMsg != "" {
		writePing400(w, row.DecryptErrMsg)
		return
	}
	if _, serr := sanitizeHostOpt(row.Host, nil); serr != nil {
		if msg, isInvalid := invalidHostMessage(serr); isInvalid {
			writePing400(w, msg)
			return
		}
		writePing400(w, serr.Error())
		return
	}
	if api.measure == nil {
		writePing400(w, "Backend Go belum dikonfigurasi (BACKEND_INTERNAL_URL dan REALTIME_TOKEN_SECRET). Pembacaan router hanya lewat backend Go.")
		return
	}
	data, merr := api.measure.Measure(ctx, id, "/rest/tool/ping",
		map[string]any{"address": target, "count": count})
	if merr != nil {
		writePing400(w, pingMeasureErrorMessage(merr))
		return
	}
	// Legacy proxyFetch res.json() melempar pada balasan
	// router bukan JSON/kosong = 400; non-array sah = [].
	var rawAny any
	if json.Unmarshal(data, &rawAny) != nil {
		if len(strings.TrimSpace(string(data))) == 0 {
			writePing400(w, "Unexpected end of JSON input")
		} else {
			writePing400(w, "Balasan router bukan JSON yang valid.")
		}
		return
	}
	var packets []pingPacket
	var arr []any
	if json.Unmarshal(data, &arr) == nil {
		for _, item := range arr {
			d, _ := item.(map[string]any)
			get := func(k string) (any, bool) {
				if d == nil {
					return nil, false
				}
				v, present := d[k]
				return v, present
			}
			seqV, seqP := get("seq")
			hostV, hostP := get("host")
			sizeV, sizeP := get("size")
			ttlV, ttlP := get("ttl")
			timeV, timeP := get("time")
			lossV, lossP := get("packet-loss")
			minV, minP := get("min-rtt")
			avgV, avgP := get("avg-rtt")
			maxV, maxP := get("max-rtt")
			packets = append(packets, pingPacket{
				Seq:        jsNumDefault(seqV, seqP, 0),
				Host:       jsStrDefault(hostV, hostP, target),
				Size:       jsNumDefault(sizeV, sizeP, 56),
				TTL:        jsNumDefault(ttlV, ttlP, 64),
				Time:       jsStrDefault(timeV, timeP, ""),
				PacketLoss: jsNumDefault(lossV, lossP, 0),
				MinRtt:     jsStrDefault(minV, minP, ""),
				AvgRtt:     jsStrDefault(avgV, avgP, ""),
				MaxRtt:     jsStrDefault(maxV, maxP, ""),
			})
		}
	}
	result := formatPingOutput18(target, count, packets)
	stats, _ := result.Get("stats")
	statsObj, _ := stats.(*store.Obj)
	loss, _ := statsObj.Get("packetLossPct")
	minRtt, _ := statsObj.Get("minRtt")
	avgRtt, _ := statsObj.Get("avgRtt")
	maxRtt, _ := statsObj.Get("maxRtt")
	out := store.NewObj()
	out.Set("data", result).Set("packetLoss", loss).
		Set("minRtt", minRtt).Set("avgRtt", avgRtt).Set("maxRtt", maxRtt)
	writeFase1JSON(w, http.StatusOK, out)
}

// pingMeasureErrorMessage menyaring galat transport measure
// jadi pesan terpetakan generik legacy (mapMikrotikError
// NETWORK_ERROR tanpa host): alamat dial router tersimpan
// tidak boleh bocor ke pemanggil ping sesi-saja (Dewi Batch
// 18 minor 2). Pesan non-transport (status HTTP router,
// cap jawaban, trap) diteruskan apa adanya paritas legacy.
func pingMeasureErrorMessage(err error) string {
	msg := err.Error()
	for _, marker := range []string{
		"dial tcp", "dial udp", "lookup ", "connection refused",
		"connection reset", "no route to host",
		"network is unreachable", "i/o timeout",
		"TLS handshake", "tls:", "x509:",
		"hubungi router:", "hubungi API router:",
		"baca jawaban router:", "kirim perintah API router:",
		"baca jawaban API router:", "context deadline exceeded",
		"Client.Timeout",
	} {
		if strings.Contains(msg, marker) {
			return "Gagal menghubungi router. Pastikan alamat benar dan perangkat menyala."
		}
	}
	return msg
}

// sanitizeHostOpt: sanitizeHost legacy dengan port opsional
// (sanitizeHostLegacy Batch 17 mewajibkan port sah).
func sanitizeHostOpt(raw string, port *int) (string, error) {
	if port == nil {
		u, err := sanitizeHostLegacy(raw, 80)
		if err != nil {
			return "", err
		}
		return u.Hostname(), nil
	}
	u, err := sanitizeHostLegacy(raw, *port)
	if err != nil {
		return "", err
	}
	return u.Hostname(), nil
}

// --- probe router bersama ({id}/test + routers/test) ---

type routerProbe struct {
	OK            bool
	Code          string
	Message       string
	LatencyMs     int64
	Port          int
	TLS           bool
	Endpoint      string
	Resource      *store.Obj // nil = kunci absen
	GroupCheck    any        // nil = null
	SourceIP      any        // nil = kunci absen (failure legacy)
	LocalSourceIP any
	HasSourceKeys bool
}

func probeFailure(message string, port *int, useSsl *bool, code string) routerProbe {
	p := 8728
	if port != nil {
		p = *port
	}
	tls := false
	if useSsl != nil {
		tls = *useSsl
	}
	if code == "" {
		code = "CONNECTION_FAILED"
	}
	return routerProbe{OK: false, Code: code, Message: message,
		LatencyMs: 0, Port: p, TLS: tls, Endpoint: "API"}
}

// probeRouterApi18 meniru probeRouterApi legacy di atas
// Preflighter in-process: WRONG_PORT dulu, host/username
// kosong = failure CONNECTION_FAILED pesan json.message
// handler v1 "host dan username wajib" (ternormalisasi
// HTTP_ERROR di record/audit), selain itu preflight Go yang
// sama. Secret tiket kosong legacy = hasil gagal tercatat;
// Jalur A in-process tidak memakai tiket (deviasi Q8).
func (api *routerCpeAPI) probeRouterApi18(ctx context.Context,
	host string, port *int, protocol string, useSsl *bool,
	username, password string) routerProbe {
	proto := protocol
	if proto == "" {
		proto = "api"
	}
	if proto == "rest" && port != nil && (*port == 8728 || *port == 8729) {
		return probeFailure(fmt.Sprintf(
			"Port %d adalah API biner, bukan REST. Aktifkan layanan www (80) atau www-ssl (443), atau pilih protokol Binary API.",
			*port), port, useSsl, "WRONG_PORT")
	}
	if fase1.JSTrim(host) == "" || fase1.JSTrim(username) == "" {
		// Handler v1 menolak host/username kosong sebelum
		// preflight; probeRouterApi legacy mengambil
		// json.message dulu, bukan json.error.
		return probeFailure("host dan username wajib", port, useSsl, "")
	}
	in := routerproxy.PreflightInput{
		Host: host, Protocol: proto, Username: username, Password: password,
	}
	if port != nil {
		in.Port = *port
	}
	if useSsl != nil {
		in.UseSsl = *useSsl
	}
	started := time.Now()
	d := api.preflight.Preflight(ctx, in)
	// Legacy probeRouterApi abort fetch tepat 5000 ms,
	// sebelum deadline preflight Go 5 dtk tercapai:
	// hasil TIMEOUT di batas itu menjadi failure
	// CONNECTION_FAILED generik tercatat+diaudit.
	if d.Code == "TIMEOUT" && time.Since(started) >= 4900*time.Millisecond {
		return probeFailure(
			"Backend Go tidak menjawab dalam batas waktu uji router (5 detik).",
			port, useSsl, "")
	}
	probe := routerProbe{
		OK: d.OK, Code: d.Code, Message: d.Message,
		LatencyMs: d.LatencyMs, Port: d.Port, TLS: d.TLS,
		Endpoint: d.Endpoint, HasSourceKeys: true,
		SourceIP: d.SourceIP, LocalSourceIP: d.LocalSourceIP,
	}
	if d.GroupCheck != nil {
		gc := store.NewObj()
		var missing any
		if d.GroupCheck.Missing != nil {
			items := make([]any, len(d.GroupCheck.Missing))
			for i, m := range d.GroupCheck.Missing {
				items[i] = m
			}
			missing = items
		}
		var fix any
		if d.GroupCheck.Fix != nil {
			fix = *d.GroupCheck.Fix
		}
		gc.Set("group", d.GroupCheck.Group).Set("policy", d.GroupCheck.Policy).
			Set("missing", missing).Set("fix", fix)
		probe.GroupCheck = gc
	}
	if d.OK {
		res := store.NewObj()
		res.Set("version", d.Version).Set("cpuLoad", d.CPULoad).
			Set("uptime", d.Uptime).Set("boardName", d.BoardName).
			Set("freeMemory", d.FreeMemory).Set("totalMemory", d.TotalMemory).
			Set("architecture", "")
		probe.Resource = res
	}
	return probe
}

func (api *routerCpeAPI) routerTestByID(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/{id}/test"
	if _, ok := api.readBodyCap(w, r, template); !ok {
		return
	}
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	row, err := api.store.RouterTestByID(ctx, id)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if row == nil {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	if row.DecryptErr {
		writeFase1Error(w, 422, "DECRYPT_FAILED",
			"Gagal mendekripsi kata sandi router dari database.")
		return
	}
	if row.Password == "" {
		writeFase1Error(w, 422, "NO_CREDENTIALS",
			"Kata sandi router tidak tersedia di database.")
		return
	}
	probe := api.probeRouterApi18(ctx, row.Host, nil, row.Protocol,
		nil, row.Username, row.Password)
	raw := clientTestRaw{
		OK: probe.OK, Message: probe.Message, Code: probe.Code,
		HasCode: true, LatencyMs: intPtrVal(int(probe.LatencyMs)),
		EndpointTested: probe.Endpoint, HasEndpoint: true,
	}
	if probe.Resource != nil {
		data := store.NewObj()
		for _, k := range []string{"version", "cpuLoad", "uptime",
			"boardName", "freeMemory", "totalMemory"} {
			v, _ := probe.Resource.Get(k)
			data.Set(k, v)
		}
		raw.Data = data
	}
	testedBy, _ := api.store.ActorLabel(ctx, actorID(r))
	result := recordClientTest(ctx, api.store, api.now, "mikrotik",
		probe.TLS, "real", raw, row.Host, probe.Port,
		row.Username, row.Password, testedBy, &row.ID)
	if probe.OK {
		if err := api.store.TouchRouterLastSeen(ctx, row.ID, api.now()); err != nil {
			api.internal500(w, template, err)
			return
		}
	}
	code, _ := result.Get("code")
	latency, _ := result.Get("latencyMs")
	detail := store.NewObj()
	detail.Set("routerId", row.ID).Set("ok", probe.OK).
		Set("code", code).Set("latencyMs", latency)
	if err := api.store.RecordAuditService(ctx, actorID(r),
		"router-connection-tested", "/api/routers/"+row.ID, detail); err != nil {
		api.logErr(template, err)
	}
	out := store.NewObj()
	out.Set("success", true).Set("data", result)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- routers/test host+kredensial pemanggil ---

func (api *routerCpeAPI) routerTestAdhoc(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/test"
	raw, ok := api.readJsonLegacy18(w, r, template)
	if !ok {
		return
	}
	// testRouterSchema tanpa strict; gagal 422 tanpa details.
	// host/username min sebelum trim, password wajib ada
	// max100 tanpa min/trim (kosong sah).
	obj, isObj := raw.(map[string]any)
	valid := isObj
	getStr := func(key string, min, max int, required bool) (string, bool) {
		v, present := obj[key]
		if !present {
			return "", !required
		}
		s, isStr := v.(string)
		if !isStr {
			return "", false
		}
		l := fase1.JSStringLength(s)
		return s, l >= min && l <= max
	}
	hostRaw, ok1 := getStr("host", 1, 255, true)
	usernameRaw, ok2 := getStr("username", 1, 100, true)
	password, ok3 := getStr("password", 0, 100, true)
	valid = valid && ok1 && ok2 && ok3
	host := fase1.JSTrim(hostRaw)
	username := fase1.JSTrim(usernameRaw)
	var port *int
	if v, present := obj["port"]; present {
		n, isNum := v.(float64)
		if !isNum || n != math.Trunc(n) || n < 1 || n > 65535 {
			valid = false
		} else {
			p := int(n)
			port = &p
		}
	}
	protocol := "rest"
	if v, present := obj["protocol"]; present {
		if s, isStr := v.(string); isStr && (s == "rest" || s == "api") {
			protocol = s
		} else {
			valid = false
		}
	}
	mode := "real"
	if v, present := obj["mode"]; present {
		if s, isStr := v.(string); isStr && (s == "real" || s == "simulator") {
			mode = s
		} else {
			valid = false
		}
	}
	var useSsl *bool
	if v, present := obj["useSsl"]; present {
		if b, isBool := v.(bool); isBool {
			useSsl = &b
		} else {
			valid = false
		}
	}
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Check the supplied fields.")
		return
	}
	if _, serr := sanitizeHostOpt(host, port); serr != nil {
		if msg, isInvalid := invalidHostMessage(serr); isInvalid {
			writeFase1Error(w, 422, "INVALID_HOST", msg)
			return
		}
		api.internal500(w, template, serr)
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	var probe routerProbe
	if mode == "simulator" {
		probe = simulatorRouterProbe(host, port, protocol, useSsl)
	} else {
		probe = api.probeRouterApi18(ctx, host, port, protocol,
			useSsl, username, password)
	}
	message := deviceprobe.RedactSecrets(probe.Message, username, password)
	var sourceIP any
	if !probe.OK && probe.HasSourceKeys {
		sourceIP = probe.SourceIP
	}
	testedBy, _ := api.store.ActorLabel(ctx, actorID(r))
	recordClientTest(ctx, api.store, api.now, "mikrotik", probe.TLS,
		mode, clientTestRaw{
			OK: probe.OK, Message: message, Code: probe.Code,
			HasCode: true, LatencyMs: intPtrVal(int(probe.LatencyMs)),
			EndpointTested: probe.Endpoint, HasEndpoint: true,
		}, host, probe.Port, username, password, testedBy, nil)
	data := store.NewObj()
	status := "error"
	if probe.OK {
		status = "connected"
	}
	data.Set("ok", probe.OK).Set("status", status).Set("code", probe.Code).
		Set("message", message).Set("latencyMs", probe.LatencyMs).
		Set("endpointTested", probe.Endpoint).
		Set("timestamp", api.now().Unix())
	if probe.Resource != nil {
		version, _ := probe.Resource.Get("version")
		cpuLoad, _ := probe.Resource.Get("cpuLoad")
		uptime, _ := probe.Resource.Get("uptime")
		boardName, _ := probe.Resource.Get("boardName")
		data.Set("version", version).Set("cpu-load", cpuLoad).
			Set("uptime", uptime).Set("board-name", boardName)
	}
	var localSourceIP any
	if probe.HasSourceKeys {
		localSourceIP = probe.LocalSourceIP
	}
	data.Set("sourceIp", sourceIP).Set("localSourceIp", localSourceIP).
		Set("groupCheck", probe.GroupCheck)
	// result = objek probe mentah tanpa redaksi (Q4).
	result := store.NewObj()
	result.Set("ok", probe.OK).Set("code", probe.Code).
		Set("message", probe.Message).Set("latencyMs", probe.LatencyMs).
		Set("port", probe.Port).Set("tls", probe.TLS).
		Set("endpointTested", probe.Endpoint).
		Set("groupCheck", probe.GroupCheck)
	if probe.HasSourceKeys {
		result.Set("sourceIp", probe.SourceIP).
			Set("localSourceIp", probe.LocalSourceIP)
	}
	if probe.Resource != nil {
		result.Set("resource", probe.Resource)
	}
	out := store.NewObj()
	out.Set("success", true).Set("data", data).Set("result", result)
	writeFase1JSON(w, http.StatusOK, out)
}

// simulatorRouterProbe: runSimulatorDeviceTest mikrotik +
// shaping route routers/test persis legacy.
func simulatorRouterProbe(host string, port *int, protocol string, useSsl *bool) routerProbe {
	hostname, _ := sanitizeHostOpt(host, port)
	last := hostname
	if i := strings.LastIndex(last, "."); i >= 0 {
		last = last[i+1:]
	}
	p := 80
	if protocol == "api" {
		p = 8728
	}
	if port != nil {
		p = *port
	}
	tls := false
	if useSsl != nil {
		tls = *useSsl
	}
	prefix := "GET"
	if protocol == "api" {
		prefix = "API"
	}
	probe := routerProbe{
		Port: p, TLS: tls, Endpoint: prefix + " " + host,
	}
	switch last {
	case "0":
		probe.Code = "TIMEOUT"
		probe.Message = "Koneksi ke router lambat atau terputus (timeout)."
	case "255":
		probe.Code = "AUTH_FAILED"
		probe.Message = "router menolak login (HTTP 401): periksa username dan password."
	default:
		probe.OK = true
		probe.Code = "OK"
		probe.Message = "Koneksi ke router (simulator) berhasil."
		probe.LatencyMs = 12
		res := store.NewObj()
		res.Set("version", "7.14 (stable)").Set("cpuLoad", 8).
			Set("uptime", "3d4h12m").Set("boardName", "RB4011iGS+").
			Set("freeMemory", 0).Set("totalMemory", 0).
			Set("architecture", "")
		probe.Resource = res
	}
	return probe
}

// --- routers/discover scan kandidat ---

var mikrotikOUIs = map[string]bool{
	"00:0C:42": true, "18:FD:74": true, "2C:C8:1B": true,
	"48:8F:5A": true, "4C:5E:0C": true, "64:D1:54": true,
	"6C:3B:6B": true, "74:4D:28": true, "78:9A:18": true,
	"B8:69:F4": true, "C4:AD:34": true, "CC:2D:E0": true,
	"D4:CA:6D": true, "DC:2C:6E": true, "E4:8D:8C": true,
}

func parseDefaultGateways(routeTable string) []string {
	var out []string
	lines := strings.Split(routeTable, "\n")
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseInt(f[3], 16, 64)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		gw := f[2]
		if len(gw) != 8 || gw == "00000000" {
			continue
		}
		parts := make([]string, 0, 4)
		valid := true
		for _, i := range []int{6, 4, 2, 0} {
			n, err := strconv.ParseInt(gw[i:i+2], 16, 64)
			if err != nil {
				valid = false
				break
			}
			parts = append(parts, strconv.FormatInt(n, 10))
		}
		if !valid {
			continue
		}
		ip := strings.Join(parts, ".")
		found := false
		for _, existing := range out {
			if existing == ip {
				found = true
			}
		}
		if !found {
			out = append(out, ip)
		}
	}
	return out
}

func parseMikrotikNeighbors(arpTable string) []string {
	var out []string
	lines := strings.Split(arpTable, "\n")
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) >= 4 && net.ParseIP(f[0]) != nil &&
			strings.Count(f[0], ".") == 3 && len(f[3]) >= 8 &&
			mikrotikOUIs[strings.ToUpper(f[3][:8])] {
			out = append(out, f[0])
		}
	}
	return out
}

func isPrivateIPv4(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.To4() == nil {
		return false
	}
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return false
	}
	a, _ := strconv.Atoi(parts[0])
	b, _ := strconv.Atoi(parts[1])
	return a == 10 || (a == 172 && b >= 16 && b <= 31) ||
		(a == 192 && b == 168) || (a == 100 && b >= 64 && b <= 127)
}

var cidrRe = regexp.MustCompile(`^(\d{1,3}(?:\.\d{1,3}){3})/(\d{1,2})$`)

func expandCidr(cidr string) ([]string, error) {
	m := cidrRe.FindStringSubmatch(fase1.JSTrim(cidr))
	if m == nil || net.ParseIP(m[1]) == nil || net.ParseIP(m[1]).To4() == nil {
		return nil, errors.New("Format rentang harus a.b.c.d/n, mis. 10.20.30.0/24.")
	}
	bits, _ := strconv.Atoi(m[2])
	if bits < 24 || bits > 32 {
		return nil, errors.New("Rentang yang boleh dipindai: /24 sampai /32.")
	}
	if !isPrivateIPv4(m[1]) {
		return nil, errors.New("Hanya rentang jaringan privat yang boleh dipindai.")
	}
	base := strings.Split(m[1], ".")
	lastOctet, _ := strconv.Atoi(base[3])
	size := 1 << (32 - bits)
	start := lastOctet & (256 - size)
	var hosts []string
	for i := start; i < start+size; i++ {
		if size > 2 && (i == start || i == start+size-1) {
			continue
		}
		hosts = append(hosts, fmt.Sprintf("%s.%s.%s.%d", base[0], base[1], base[2], i))
	}
	return hosts, nil
}

var restTargets = []struct {
	port int
	tls  bool
}{{80, false}, {8081, false}, {8080, false}, {443, true}}

// realProbeRest: probeRest legacy — GET /rest/system/resource
// tanpa kredensial, timeout soket 1200 ms, TLS 443 tanpa
// verifikasi sertifikat (hanya deteksi layanan, Q6).
func realProbeRest(ctx context.Context, ip string, port int, useTLS bool) *restProbe {
	scheme := "http"
	if useTLS {
		scheme = "https"
	}
	transport := &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: 1200 * time.Millisecond}).DialContext,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // deteksi layanan saja, tanpa kredensial
			ServerName:         ip,
		},
		DisableKeepAlives: true,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   1200 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		fmt.Sprintf("%s://%s/rest/system/resource", scheme,
			net.JoinHostPort(ip, strconv.Itoa(port))), nil)
	if err != nil {
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, syscall.ECONNRESET) ||
			strings.Contains(msg, "connection reset") ||
			strings.Contains(msg, "socket hang up") ||
			strings.Contains(msg, "other side closed") ||
			strings.Contains(msg, "EOF") {
			return &restProbe{Port: port, TLS: useTLS, Status: "reset"}
		}
		return nil
	}
	defer res.Body.Close()
	auth := res.Header.Get("WWW-Authenticate")
	contentType := res.Header.Get("Content-Type")
	if (res.StatusCode == 200 && strings.Contains(strings.ToLower(contentType), "json")) ||
		(res.StatusCode == 401 && strings.Contains(strings.ToLower(auth), "basic")) {
		return &restProbe{Port: port, TLS: useTLS, Status: res.StatusCode}
	}
	return nil
}

func (api *routerCpeAPI) routerDiscover(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/discover"
	raw, ok := api.readJsonLegacy18(w, r, template)
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	cidr := ""
	valid := isObj
	if isObj {
		if v, present := obj["cidr"]; present {
			s, isStr := v.(string)
			if !isStr {
				valid = false
			} else {
				cidr = fase1.JSTrim(s)
				if fase1.JSStringLength(cidr) > 32 {
					valid = false
				}
			}
		}
	}
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Rentang jaringan tidak valid.")
		return
	}
	ctx, cancel := ctxTimeout(r, 12*time.Second)
	defer cancel()
	type candidate struct {
		address string
		via     []string
		rest    []*restProbe
	}
	var order []string
	viaMap := map[string][]string{}
	add := func(ip, how string) {
		if _, exists := viaMap[ip]; !exists {
			order = append(order, ip)
		}
		for _, existing := range viaMap[ip] {
			if existing == how {
				return
			}
		}
		viaMap[ip] = append(viaMap[ip], how)
	}
	// /proc container Go = netns backend, bisa beda Next (Q6).
	if runtime.GOOS == "linux" {
		if routeTable, err := api.readProc("/proc/net/route"); err == nil {
			for _, ip := range parseDefaultGateways(string(routeTable)) {
				add(ip, "gateway")
			}
		}
		if arpTable, err := api.readProc("/proc/net/arp"); err == nil {
			for _, ip := range parseMikrotikNeighbors(string(arpTable)) {
				add(ip, "tetangga")
			}
		}
	}
	var rangeHosts []string
	if cidr != "" {
		hosts, err := expandCidr(cidr)
		if err != nil {
			writeFase1Error(w, 422, "INVALID_RANGE", err.Error())
			return
		}
		rangeHosts = hosts
		for _, ip := range rangeHosts {
			add(ip, "pindai")
		}
	}
	probed := make([]candidate, len(order))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 48)
	for i, ip := range order {
		wg.Add(1)
		go func(i int, ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results := make([]*restProbe, len(restTargets))
			var inner sync.WaitGroup
			for j, target := range restTargets {
				inner.Add(1)
				go func(j int, port int, useTLS bool) {
					defer inner.Done()
					results[j] = api.discoverProbe(ctx, ip, port, useTLS)
				}(j, target.port, target.tls)
			}
			inner.Wait()
			var rest []*restProbe
			for _, result := range results {
				if result != nil {
					rest = append(rest, result)
				}
			}
			probed[i] = candidate{address: ip, via: viaMap[ip], rest: rest}
		}(i, ip)
	}
	wg.Wait()
	var candidates []candidate
	for _, c := range probed {
		keep := len(c.rest) > 0
		for _, via := range c.via {
			if via != "pindai" {
				keep = true
			}
		}
		if keep {
			candidates = append(candidates, c)
		}
	}
	rank := func(c candidate) int {
		for _, probe := range c.rest {
			if probe.Status != "reset" {
				return 2
			}
		}
		if len(c.rest) > 0 {
			return 1
		}
		return 0
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return rank(candidates[i]) > rank(candidates[j])
	})
	candidateObjs := make([]any, 0, len(candidates))
	for _, c := range candidates {
		viaObjs := make([]any, len(c.via))
		for i, via := range c.via {
			viaObjs[i] = via
		}
		restObjs := make([]any, 0, len(c.rest))
		for _, probe := range c.rest {
			o := store.NewObj()
			o.Set("port", probe.Port).Set("tls", probe.TLS).
				Set("status", probe.Status)
			restObjs = append(restObjs, o)
		}
		o := store.NewObj()
		o.Set("address", c.address).Set("via", viaObjs).Set("rest", restObjs)
		candidateObjs = append(candidateObjs, o)
	}
	data := store.NewObj()
	data.Set("candidates", candidateObjs).Set("scanned", len(rangeHosts))
	out := store.NewObj()
	out.Set("success", true).Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}
