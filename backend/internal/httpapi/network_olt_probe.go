package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 17 probe OLT: ping TCP host tersimpan, test login
// HSGQ telnet/HTTP host tersimpan + pemanggil, discover-port
// scan 19 port. Transport diport dari lib/olt legacy
// (tcp-ping, telnet-port-scan, hsgq-client, hsgq-telnet)
// persis shaping/kode/pesan; SSRF guard discover-port
// persis, sanitizeHost/parseTelnetHost tidak dilonggarkan
// (Q1). Dial hasil resolusi sekali untuk HTTP/telnet/scan
// (anti rebinding, pola deviceprobe Batch 4).

type pingResult struct {
	OK        bool
	LatencyMs int
	Error     string
	HasError  bool
}

// Seam jaringan uji OLT (S1 Batch 20): tes menyuntik fake
// resolver/dial, produksi nil = resolver+dialer bawaan.
// Resolusi selalu deviceprobe.ResolveOnce: literal + hasil
// resolusi metadata/link-local/unspecified/multicast
// ditolak sebelum dial (kredensial tidak terkirim),
// loopback/privat/LAN/CGNAT tetap boleh paritas perangkat
// sah; dial IP hasil resolusi sekali anti-rebinding.
type ipLookupFunc func(ctx context.Context, host string) ([]net.IP, error)
type ipDialFunc func(ctx context.Context, ip net.IP, port int) (net.Conn, error)

const invalidHostMsg20 = "Host tidak valid: gunakan IPv4 atau nama host tanpa path, kredensial, atau karakter khusus."

func dialOltIP(ctx context.Context, ip net.IP, port int, dial ipDialFunc) (net.Conn, error) {
	if dial != nil {
		return dial(ctx, ip, port)
	}
	d := net.Dialer{}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
}

type telnetLoginResult struct {
	OK        bool
	Code      string
	Message   string
	LatencyMs int
	Banner    string
}

type hsgqHTTPResult struct {
	OK        bool
	LatencyMs int
	Message   string
	Code      string // "" = undefined legacy
	HasCode   bool
	Data      *store.Obj // nil = kunci data absen
}

type scanResult struct {
	Telnet    []scanTelnetPort
	OtherOpen []int
}
type scanTelnetPort struct {
	Port   int
	Banner string
}

// oltProber transport probe; tes mengganti func-nya (fake,
// nol perangkat asli).
type oltProber struct {
	Ping        func(ctx context.Context, host string, port int) pingResult
	TelnetLogin func(ctx context.Context, host, username, password string) telnetLoginResult
	HTTPTest    func(ctx context.Context, host string, port int, username, password, mode string) (hsgqHTTPResult, error)
	ResolveScan func(ctx context.Context, host string) (string, error)
	Scan        func(ctx context.Context, ip string) scanResult
}

func newOltProber() *oltProber {
	return &oltProber{
		Ping: realPingTCP, TelnetLogin: realTelnetLogin,
		HTTPTest: realHsgqHTTPTest, ResolveScan: realResolveScan,
		Scan: realScanTelnetPorts,
	}
}

// --- ping TCP (tcp-ping.ts) ---

func realPingTCP(ctx context.Context, host string, port int) pingResult {
	start := time.Now()
	d := net.Dialer{Timeout: 4 * time.Second}
	conn, err := d.DialContext(ctx, "tcp",
		net.JoinHostPort(host, strconv.Itoa(port)))
	latency := int(time.Since(start).Round(time.Millisecond) / time.Millisecond)
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() ||
			errors.Is(err, context.DeadlineExceeded) {
			return pingResult{LatencyMs: latency, HasError: true,
				Error: "Timeout (tidak ada balasan dalam batas waktu)"}
		}
		// Pesan socket mentah kelas Node (Q10: byte-persis
		// pesan OS Node vs Go tidak mungkin).
		return pingResult{LatencyMs: latency, HasError: true,
			Error: pingErrorMessage(err, host, port)}
	}
	conn.Close()
	return pingResult{OK: true, LatencyMs: latency}
}

func pingErrorMessage(err error, host string, port int) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Sprintf("connect ECONNREFUSED %s:%d", host, port)
	default:
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return fmt.Sprintf("getaddrinfo ENOTFOUND %s", host)
		}
		return err.Error()
	}
}

func (api *oltActionsAPI) ping(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/ping"
	if _, ok := api.readBodyCap(w, r, oltActionBodyCap, template); !ok {
		return
	}
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeFase1Error(w, 404, "OLT_NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	olt, err := api.store.OltProbeByID(ctx, id, false)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if olt == nil {
		writeFase1Error(w, 404, "OLT_NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	host, port := olt.Host, 80
	if olt.Driver == hsgqTelnetDriverName {
		port = 23
	}
	if target := deviceprobe.ParseTarget(olt.Host); target != nil {
		host = target.Host
		if target.Port != nil {
			port = *target.Port
		}
	}
	ping := api.probe.Ping(ctx, host, port)
	data := store.NewObj()
	data.Set("oltId", olt.ID).Set("name", olt.Name).Set("host", host).
		Set("port", port).Set("ok", ping.OK).Set("latencyMs", ping.LatencyMs)
	if ping.HasError {
		data.Set("error", ping.Error)
	}
	out := store.NewObj()
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- record hasil test (device-test-results.service) ---

var knownTestCodes = map[string]bool{
	"OK": true, "TIMEOUT": true, "AUTH_FAILED": true,
	"CONNECTION_REFUSED": true, "INVALID_PORT": true,
	"INVALID_HOST": true, "HTTP_ERROR": true, "DNS_ERROR": true,
}

type clientTestRaw struct {
	OK             bool
	Message        string
	Code           string
	HasCode        bool
	StatusCode     *int
	LatencyMs      *int
	EndpointTested string
	HasEndpoint    bool
	Timestamp      *int64
	Data           *store.Obj
}

type deviceTestSaver interface {
	SaveDeviceTest(ctx context.Context, r store.DeviceTestRecord) error
}

// recordTestResult meniru recordClientTestResult: normalisasi
// kode, redaksi secret, simpan (gagal DB diam), respons
// {type,mode,ok,status,code,statusCode?,message,latencyMs,
// endpointTested,timestamp,data?}. Batch 18 menggeneralisasi
// type ("olt" Batch 17, "mikrotik" routers/test) + endpoint
// bawaan per type/tls persis TEST_PATH legacy.
func (api *oltActionsAPI) recordTestResult(ctx context.Context,
	mode string, raw clientTestRaw, host string, port int,
	username, password, testedBy string, deviceID *string) *store.Obj {
	return recordClientTest(ctx, api.store, api.now, "olt", false,
		mode, raw, host, port, username, password, testedBy, deviceID)
}

func recordClientTest(ctx context.Context, saver deviceTestSaver,
	now func() time.Time, typ string, tls bool,
	mode string, raw clientTestRaw, host string, port int,
	username, password, testedBy string, deviceID *string) *store.Obj {
	code := "HTTP_ERROR"
	if raw.OK {
		code = "OK"
	} else if raw.HasCode && knownTestCodes[raw.Code] {
		code = raw.Code
	}
	endpoint := raw.EndpointTested
	if !raw.HasEndpoint {
		scheme, testPath := "http", "/api/v1/system"
		if tls {
			scheme = "https"
		}
		if typ == "mikrotik" {
			testPath = "/rest/system/resource"
		}
		endpoint = fmt.Sprintf("GET %s://%s:%d%s", scheme, host, port, testPath)
	}
	status := "error"
	if raw.OK {
		status = "connected"
	} else if code == "TIMEOUT" {
		status = "timeout"
	}
	message := deviceprobe.RedactSecrets(raw.Message, username, password)
	endpoint = deviceprobe.RedactSecrets(endpoint, username, password)
	timestamp := now().Unix()
	if raw.Timestamp != nil {
		timestamp = *raw.Timestamp
	}
	var details json.RawMessage
	if raw.Data != nil {
		details, _ = json.Marshal(raw.Data)
	}
	_ = saver.SaveDeviceTest(ctx, store.DeviceTestRecord{
		Type: typ, DeviceID: deviceID, Host: host, Port: port, Username: username,
		EndpointTested: endpoint, Mode: mode, Status: status, Code: code,
		StatusCode: raw.StatusCode, Message: message,
		LatencyMs: raw.LatencyMs, OK: raw.OK, Details: details,
		TestedBy: testedBy, TestedAt: time.Unix(timestamp, 0),
	})
	out := store.NewObj()
	out.Set("type", typ).Set("mode", mode).Set("ok", raw.OK).
		Set("status", status).Set("code", code)
	if raw.StatusCode != nil {
		out.Set("statusCode", *raw.StatusCode)
	}
	out.Set("message", message)
	if raw.LatencyMs != nil {
		out.Set("latencyMs", *raw.LatencyMs)
	} else {
		out.Set("latencyMs", nil)
	}
	out.Set("endpointTested", endpoint).Set("timestamp", timestamp)
	if raw.Data != nil {
		out.Set("data", raw.Data)
	}
	return out
}

func intPtrVal(n int) *int { return &n }

// --- {id}/test ---

func (api *oltActionsAPI) oltTestByID(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/{id}/test"
	if _, ok := api.readBodyCap(w, r, oltActionBodyCap, template); !ok {
		return
	}
	id := r.PathValue("id")
	if !isZodUUID(id) {
		writeFase1Error(w, 404, "OLT_NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	olt, err := api.store.OltProbeByID(ctx, id, true)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if olt == nil {
		writeFase1Error(w, 404, "OLT_NOT_FOUND", "OLT tidak ditemukan.")
		return
	}
	if olt.DecryptErr {
		writeFase1Error(w, 422, "DECRYPT_FAILED",
			"Gagal mendekripsi kata sandi OLT dari database.")
		return
	}
	if olt.Password == "" {
		writeFase1Error(w, 422, "NO_CREDENTIALS",
			"Kata sandi OLT tidak tersedia di database.")
		return
	}
	target := deviceprobe.ParseTarget(olt.Host)
	isTelnet := olt.Driver == hsgqTelnetDriverName
	port := 80
	if isTelnet {
		port = 23
	}
	if target != nil && target.Port != nil {
		port = *target.Port
	}
	var raw clientTestRaw
	if isTelnet {
		t := api.probe.TelnetLogin(ctx, olt.Host, olt.Username, olt.Password)
		raw = clientTestRaw{OK: t.OK, Message: t.Message, Code: t.Code,
			HasCode: true, LatencyMs: intPtrVal(t.LatencyMs),
			EndpointTested: "TELNET " + olt.Host, HasEndpoint: true}
	} else {
		res, herr := api.probe.HTTPTest(ctx, olt.Host, port,
			olt.Username, olt.Password, "real")
		if herr != nil {
			if msg, isInvalid := invalidHostMessage(herr); isInvalid {
				writeFase1Error(w, 422, "INVALID_HOST", msg)
				return
			}
			api.internal500(w, template, herr)
			return
		}
		raw = clientTestRaw{OK: res.OK, Message: res.Message,
			Code: res.Code, HasCode: res.HasCode,
			LatencyMs: intPtrVal(res.LatencyMs), Data: res.Data}
	}
	host := olt.Host
	if target != nil {
		host = target.Host
	}
	testedBy, _ := api.store.ActorLabel(ctx, actorID(r))
	result := api.recordTestResult(ctx, "real", raw, host, port,
		olt.Username, olt.Password, testedBy, &olt.ID)
	if raw.OK {
		if err := api.store.TouchOltLastSeen(ctx, olt.ID, api.now()); err != nil {
			api.internal500(w, template, err)
			return
		}
	}
	code, _ := result.Get("code")
	latency, _ := result.Get("latencyMs")
	detail := store.NewObj()
	detail.Set("oltId", olt.ID).Set("ok", raw.OK).Set("code", code).
		Set("latencyMs", latency)
	if err := api.store.RecordAuditService(ctx, actorID(r),
		"olt-connection-tested", "/api/olts/"+olt.ID, detail); err != nil {
		api.logErr(template, err)
	}
	out := store.NewObj()
	out.Set("success", true).Set("data", result)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- discover-port ---

func (api *oltActionsAPI) allowScan(userID string) bool {
	api.scanMu.Lock()
	defer api.scanMu.Unlock()
	now := api.now()
	hits := []time.Time{}
	for _, t := range api.scanHits[userID] {
		if now.Sub(t) < 60*time.Second {
			hits = append(hits, t)
		}
	}
	allowed := len(hits) < 5
	if allowed {
		hits = append(hits, now)
	}
	api.scanHits[userID] = hits
	return allowed
}

func (api *oltActionsAPI) discoverPort(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/discover-port"
	raw, ok := api.readJsonLegacy(w, r, oltActionBodyCap, template)
	if !ok {
		return
	}
	obj, _ := raw.(map[string]any)
	hostRaw, isStr := obj["host"].(string)
	host := fase1.JSTrim(hostRaw)
	var target *deviceprobe.Target
	if isStr && fase1.JSStringLength(host) >= 1 &&
		fase1.JSStringLength(host) <= 253 {
		target = deviceprobe.ParseTarget(host)
	}
	if target == nil || target.Port != nil || target.UseTLS != nil {
		// parseTarget legacy tidak memblokir 0/8 dan >=224/4 di
		// tahap bentuk; penolakan datang dari resolveScanTarget
		// sesudah rate-limit dihitung. Tiru urutan+pesan itu.
		if ip := net.ParseIP(host); ip != nil && ip.To4() != nil &&
			(ip.To4()[0] == 0 || ip.To4()[0] >= 224) {
			if !api.allowScan(actorID(r)) {
				writeFase1Error(w, 429, "RATE_LIMITED",
					"Terlalu sering mencari port. Tunggu sebentar lalu coba lagi.")
				return
			}
			writeFase1Error(w, 422, "INVALID_HOST",
				"Alamat ini tidak boleh dipindai (loopback, link-local, atau multicast).")
			return
		}
		writeFase1Error(w, 422, "INVALID_HOST",
			"Isi alamat IP atau nama host OLT saja, tanpa port atau http://.")
		return
	}
	if !api.allowScan(actorID(r)) {
		writeFase1Error(w, 429, "RATE_LIMITED",
			"Terlalu sering mencari port. Tunggu sebentar lalu coba lagi.")
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	ip, err := api.probe.ResolveScan(ctx, target.Host)
	if err != nil {
		msg := "Host tidak ditemukan. Pastikan alamat OLT benar."
		if strings.HasPrefix(err.Error(), "Alamat") {
			msg = err.Error()
		}
		writeFase1Error(w, 422, "INVALID_HOST", msg)
		return
	}
	scan := api.probe.Scan(ctx, ip)
	telnet := []any{}
	for _, t := range scan.Telnet {
		o := store.NewObj()
		o.Set("port", t.Port).Set("banner", t.Banner)
		telnet = append(telnet, o)
	}
	other := scan.OtherOpen
	if other == nil {
		other = []int{}
	}
	data := store.NewObj()
	data.Set("telnet", telnet).Set("otherOpen", other)
	out := store.NewObj()
	out.Set("success", true).Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

func isForbiddenScanAddress(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		a, b := ip4[0], ip4[1]
		return a == 0 || a == 127 || (a == 169 && b == 254) || a >= 224
	}
	v6 := strings.ToLower(ipStr)
	return v6 == "::" || v6 == "::1" ||
		(len(ip) == net.IPv6len && ip[0] == 0xfe && ip[1]&0xc0 == 0x80) ||
		(len(ip) == net.IPv6len && ip[0] == 0xff)
}

func realResolveScan(ctx context.Context, host string) (string, error) {
	ipStr := host
	if net.ParseIP(host) == nil {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(addrs) == 0 {
			if err == nil {
				err = &net.DNSError{Err: "no such host", Name: host,
					IsNotFound: true}
			}
			return "", err
		}
		ipStr = addrs[0].IP.String()
	}
	if isForbiddenScanAddress(ipStr) {
		return "", errors.New(
			"Alamat ini tidak boleh dipindai (loopback, link-local, atau multicast).")
	}
	return ipStr, nil
}

var telnetCandidatePorts = []int{23, 2323, 23023, 8023, 9023, 10023,
	1023, 3023, 5023, 6023, 7023, 2222, 2223, 1001, 1002, 1003, 1004,
	1005, 1022}

var (
	loginPromptRe = regexp.MustCompile(`(?i)(user ?name|login)\s*:`)
	bannerRe      = regexp.MustCompile(`(?im)^\s*(.*?\bOperating System)\s*$`)
)

func realScanTelnetPorts(ctx context.Context, ip string) scanResult {
	type probeOut struct {
		port   int
		kind   string // telnet|other|""
		banner string
	}
	results := make([]probeOut, len(telnetCandidatePorts))
	var wg sync.WaitGroup
	for i, port := range telnetCandidatePorts {
		wg.Add(1)
		go func(i, port int) {
			defer wg.Done()
			results[i] = probeScanPort(ctx, ip, port)
		}(i, port)
	}
	wg.Wait()
	out := scanResult{Telnet: []scanTelnetPort{}, OtherOpen: []int{}}
	for _, r := range results {
		switch r.kind {
		case "telnet":
			out.Telnet = append(out.Telnet,
				scanTelnetPort{Port: r.port, Banner: r.banner})
		case "other":
			out.OtherOpen = append(out.OtherOpen, r.port)
		}
	}
	return out
}

func probeScanPort(ctx context.Context, ip string, port int) (out struct {
	port   int
	kind   string
	banner string
}) {
	out.port = port
	d := net.Dialer{Timeout: 4 * time.Second}
	conn, err := d.DialContext(ctx, "tcp",
		net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return out
	}
	defer conn.Close()
	// Hanya membaca, tidak mengirim byte (negosiasi IAC/
	// prompt login dari perangkat), maks 4 detik.
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	raw := []byte{}
	buf := make([]byte, 512)
	for {
		n, rerr := conn.Read(buf)
		if n > 0 {
			raw = append(raw, buf[:n]...)
			text := stripTelnetText(raw)
			if bytesContainsFF(raw) || loginPromptRe.MatchString(text) ||
				len(raw) > 512 {
				break
			}
		}
		if rerr != nil {
			break
		}
	}
	text := stripTelnetText(raw)
	if bytesContainsFF(raw) || loginPromptRe.MatchString(text) {
		banner := ""
		if m := bannerRe.FindStringSubmatch(text); m != nil {
			banner = strings.TrimSpace(m[1])
		}
		if len([]rune(banner)) > 80 {
			banner = string([]rune(banner)[:80])
		}
		out.kind, out.banner = "telnet", banner
	} else {
		out.kind = "other"
	}
	return out
}

func bytesContainsFF(b []byte) bool {
	for _, c := range b {
		if c == 0xff {
			return true
		}
	}
	return false
}

// stripTelnetText: stripTelnet legacy tanpa reply (scan
// tidak mengirim apa pun).
func stripTelnetText(data []byte) string {
	text, _ := stripTelnet(data)
	return text
}

var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

func stripTelnet(data []byte) (string, []byte) {
	var reply []byte
	var sb strings.Builder
	for i := 0; i < len(data); i++ {
		b := data[i]
		if b != 255 {
			sb.WriteByte(b)
			continue
		}
		if i+1 >= len(data) {
			break
		}
		cmd := data[i+1]
		if cmd >= 251 && cmd <= 254 && i+2 < len(data) {
			r := byte(254)
			if cmd == 253 || cmd == 254 {
				r = 252
			}
			reply = append(reply, 255, r, data[i+2])
			i += 2
		} else if cmd == 250 {
			for i+1 < len(data) && !(data[i] == 255 && data[i+1] == 240) {
				i++
			}
			i++
		} else {
			i++
		}
	}
	clean := ansiRe.ReplaceAllString(sb.String(), "")
	clean = strings.ReplaceAll(clean, "\r", "")
	return clean, reply
}

// --- telnet login (hsgq-telnet.ts) ---

var telnetHostRe = regexp.MustCompile(`(?i)^([a-z0-9.-]+)(?::(\d{1,5}))?$`)

func parseTelnetHost(raw string) (string, int, bool) {
	m := telnetHostRe.FindStringSubmatch(fase1.JSTrim(raw))
	if m == nil {
		return "", 0, false
	}
	port := 23
	if m[2] != "" {
		port, _ = strconv.Atoi(m[2])
	}
	if port < 1 || port > 65535 {
		return "", 0, false
	}
	return strings.ToLower(m[1]), port, true
}

// telnetBufCap membatasi buffer login telnet per tahap (S2):
// host pembanjir tidak menumbuhkan memori/regex tanpa batas
// selama deadline 10 detik. Lewat cap = PROTOCOL_ERROR.
const telnetBufCap = 64 << 10

var (
	telnetUserRe   = regexp.MustCompile(`(?i)(user ?name|login)\s*:\s*$`)
	telnetPassRe   = regexp.MustCompile(`(?i)pass(word)?\s*:\s*$`)
	telnetPromptRe = regexp.MustCompile(`(?:^|\n)[^\s<>#]+(?:\([a-z0-9-]+\))?[>#][ ]?\n?$`)
)

func realTelnetLogin(ctx context.Context, hostRaw, username, password string) telnetLoginResult {
	return realTelnetLoginNet(ctx, hostRaw, username, password, nil, nil)
}

func realTelnetLoginNet(ctx context.Context, hostRaw, username, password string,
	lookup ipLookupFunc, dial ipDialFunc) telnetLoginResult {
	start := time.Now()
	fail := func(code, msg string) telnetLoginResult {
		return telnetLoginResult{Code: code, Message: msg,
			LatencyMs: int(time.Since(start) / time.Millisecond)}
	}
	host, port, ok := parseTelnetHost(hostRaw)
	if !ok {
		return fail("PROTOCOL_ERROR",
			"Alamat OLT tidak valid: tulis alamat IP atau alamat:port tanpa skema.")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Resolve sekali + cek blocked-IP literal/hasil resolusi
	// (S1: sandi plaintext tidak terkirim ke metadata/
	// link-local), dial IP hasil anti-rebinding.
	ip, err := deviceprobe.ResolveOnce(ctx, host, lookup)
	if errors.Is(err, deviceprobe.ErrBlockedIP) {
		return fail("INVALID_HOST", invalidHostMsg20)
	}
	if err != nil {
		return fail("DNS_ERROR",
			"Host tidak ditemukan. Pastikan alamat OLT benar.")
	}
	conn, err := dialOltIP(ctx, ip, port, dial)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return fail("CONNECTION_REFUSED", fmt.Sprintf(
				"Koneksi ditolak oleh %s:%d. Pastikan port telnet OLT benar dan terbuka.",
				host, port))
		case errors.Is(err, context.DeadlineExceeded):
			return fail("TIMEOUT", fmt.Sprintf(
				"OLT %s:%d tidak dapat dijangkau.", host, port))
		default:
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) {
				return fail("DNS_ERROR",
					"Host tidak ditemukan. Pastikan alamat OLT benar.")
			}
			return fail("NETWORK_ERROR",
				"Gagal menghubungi OLT: "+err.Error())
		}
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stage := "user"
	buf := ""
	banner := ""
	chunk := make([]byte, 4096)
	for {
		n, rerr := conn.Read(chunk)
		if n > 0 {
			text, reply := stripTelnet(chunk[:n])
			if len(reply) > 0 {
				_, _ = conn.Write(reply)
			}
			buf += text
			if len(buf) > telnetBufCap {
				return fail("PROTOCOL_ERROR",
					"OLT mengirim data berlebihan sebelum login selesai.")
			}
			switch stage {
			case "user":
				if telnetUserRe.MatchString(buf) {
					if m := bannerRe.FindStringSubmatch(buf); m != nil {
						banner = strings.TrimSpace(m[1])
					}
					buf, stage = "", "pass"
					_, _ = conn.Write([]byte(username + "\r\n"))
				}
			case "pass":
				if telnetPassRe.MatchString(buf) {
					buf, stage = "", "prompt"
					_, _ = conn.Write([]byte(password + "\r\n"))
				}
			case "prompt":
				if telnetUserRe.MatchString(buf) &&
					!telnetPromptRe.MatchString(buf) {
					return fail("AUTH_FAILED",
						"OLT menolak login: periksa username dan kata sandi.")
				}
				if telnetPromptRe.MatchString(buf) {
					_, _ = conn.Write([]byte("exit\r\n"))
					msg := "Login ke OLT berhasil."
					if banner != "" {
						msg = fmt.Sprintf("Login ke OLT berhasil (%s).", banner)
					}
					return telnetLoginResult{OK: true, Code: "OK",
						Message: msg, Banner: banner,
						LatencyMs: int(time.Since(start) / time.Millisecond)}
				}
			}
		}
		if rerr != nil {
			var netErr net.Error
			if ctx.Err() != nil || errors.Is(rerr, context.DeadlineExceeded) ||
				(errors.As(rerr, &netErr) && netErr.Timeout()) {
				if stage == "user" {
					return fail("TIMEOUT", fmt.Sprintf(
						"OLT %s:%d tidak menampilkan prompt login (timeout). Pastikan ini port telnet OLT, bukan port web (HTTP).",
						host, port))
				}
				return fail("TIMEOUT",
					"OLT tidak menjawab setelah login dikirim (timeout).")
			}
			return fail("NETWORK_ERROR",
				"OLT menutup koneksi sebelum login selesai.")
		}
	}
}

// --- HSGQ HTTP test (hsgq-client.ts + sanitizeHost) ---

type invalidHostError struct{ msg string }

func (e *invalidHostError) Error() string { return e.msg }

func invalidHostMessage(err error) (string, bool) {
	var ih *invalidHostError
	if errors.As(err, &ih) {
		return ih.msg, true
	}
	return "", false
}

// sanitizeHostLegacy persis sanitizeHost device-connection.
func sanitizeHostLegacy(raw string, port int) (*url.URL, error) {
	input := fase1.JSTrim(raw)
	if input == "" {
		return nil, &invalidHostError{"Host wajib diisi."}
	}
	if strings.ContainsAny(input, " \t\r\n\f\v") {
		return nil, &invalidHostError{"Host tidak boleh memuat spasi."}
	}
	lower := strings.ToLower(input)
	hasScheme := regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`).MatchString(input)
	isHTTP := strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://")
	if hasScheme && !isHTTP {
		return nil, &invalidHostError{"Protokol host harus http atau https."}
	}
	withScheme := input
	if !isHTTP {
		withScheme = "http://" + input
	}
	u, err := url.Parse(withScheme)
	if err != nil || u.Host == "" {
		return nil, &invalidHostError{"Format host tidak valid."}
	}
	if u.User != nil {
		// Legacy hanya menolak username/password non-kosong;
		// "http://@host" lolos (userinfo dibuang saat request).
		if _, hasPassword := u.User.Password(); u.User.Username() != "" || hasPassword {
			return nil, &invalidHostError{
				"Host tidak boleh memuat username/password."}
		}
	}
	if (u.Path != "/" && u.Path != "") || u.RawQuery != "" ||
		u.Fragment != "" {
		return nil, &invalidHostError{"Host tidak boleh memuat path."}
	}
	if u.Port() != "" {
		// new URL() legacy melempar port >65535.
		if urlPort, perr := strconv.Atoi(u.Port()); perr != nil ||
			urlPort < 1 || urlPort > 65535 {
			return nil, &invalidHostError{"Port tidak valid."}
		}
	}
	if port < 1 || port > 65535 {
		return nil, &invalidHostError{"Port tidak valid."}
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	}
	return u, nil
}

func realHsgqHTTPTest(ctx context.Context, host string, port int,
	username, password, mode string) (hsgqHTTPResult, error) {
	return realHsgqHTTPTestNet(ctx, host, port, username, password, mode, nil, nil)
}

func realHsgqHTTPTestNet(ctx context.Context, host string, port int,
	username, password, mode string,
	lookup ipLookupFunc, dial ipDialFunc) (hsgqHTTPResult, error) {
	base, err := sanitizeHostLegacy(host, port)
	if err != nil {
		return hsgqHTTPResult{}, err
	}
	if mode == "simulator" {
		last := base.Hostname()
		if i := strings.LastIndex(last, "."); i >= 0 {
			last = last[i+1:]
		}
		switch last {
		case "0":
			return hsgqHTTPResult{LatencyMs: 0, HasCode: true,
				Code:    "TIMEOUT",
				Message: "Koneksi ke OLT lambat atau terputus (timeout)."}, nil
		case "255":
			return hsgqHTTPResult{LatencyMs: 0, HasCode: true,
				Code:    "AUTH_FAILED",
				Message: "OLT menolak login (HTTP 401): periksa username dan password."}, nil
		}
		data := store.NewObj()
		data.Set("model", "HSGQ-XPON-8").Set("firmware", "V2.1.5").
			Set("uptime", "12d3h45m").Set("ponPortCount", 8)
		return hsgqHTTPResult{OK: true, LatencyMs: 12,
			Message: "Koneksi ke OLT (simulator) berhasil.", Data: data}, nil
	}
	start := time.Now()
	elapsed := func() int { return int(time.Since(start) / time.Millisecond) }
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	hostname := base.Hostname()
	effPort, _ := strconv.Atoi(base.Port())
	// S1 pola sama uji Batch 20: resolve sekali + blokir
	// metadata/link-local literal/hasil resolusi sebelum
	// Basic terkirim; dial IP hasil anti-rebinding.
	ip, rerr := deviceprobe.ResolveOnce(ctx, hostname, lookup)
	if errors.Is(rerr, deviceprobe.ErrBlockedIP) {
		return hsgqHTTPResult{}, &invalidHostError{invalidHostMsg20}
	}
	if rerr != nil {
		code, msg := describeNetworkError(rerr)
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code: code, Message: msg}, nil
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dialOltIP(dctx, ip, effPort, dial)
		},
		DisableKeepAlives: true,
	}
	client := &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		base.Scheme+"://"+base.Host+"/api/v1/system", nil)
	if err != nil {
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code:    "CONNECTION_FAILED",
			Message: "Gagal menghubungi OLT: " + err.Error()}, nil
	}
	cred := base64.StdEncoding.EncodeToString(
		[]byte(username + ":" + password))
	req.Header.Set("Authorization", "Basic "+cred)
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		code, msg := describeNetworkError(err)
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code: code, Message: msg}, nil
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code: "AUTH_FAILED",
			Message: fmt.Sprintf(
				"OLT menolak login (HTTP %d): periksa username dan password.",
				res.StatusCode)}, nil
	}
	if res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code:    "HTTP_ERROR",
			Message: fmt.Sprintf("OLT membalas HTTP %d.", res.StatusCode)}, nil
	}
	// Cap baca body 1 MiB (legacy res.json() tanpa cap;
	// deviasi tercatat). Parse gagal = gagal kelas legacy:
	// res.json() melempar -> describeNetworkError ->
	// CONNECTION_FAILED, bukan ok palsu (M2).
	body, rerr := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if rerr == nil && len(body) > 1<<20 {
		rerr = fmt.Errorf("respons OLT melebihi batas 1 MiB")
	}
	var parsed any
	if rerr == nil {
		rerr = json.Unmarshal(body, &parsed)
	}
	if rerr != nil {
		code, msg := describeNetworkError(rerr)
		return hsgqHTTPResult{LatencyMs: elapsed(), HasCode: true,
			Code: code, Message: msg}, nil
	}
	if arr, ok := parsed.([]any); ok && len(arr) > 0 {
		parsed = arr[0]
	}
	obj, _ := parsed.(map[string]any)
	data := store.NewObj()
	if s, ok := obj["model"].(string); ok && s != "" {
		data.Set("model", s)
	}
	if s, ok := obj["firmware"].(string); ok && s != "" {
		data.Set("firmware", s)
	}
	if s, ok := obj["uptime"].(string); ok && s != "" {
		data.Set("uptime", s)
	}
	if n, ok := jsNumOrNull(obj["ponPortCount"]); ok {
		data.Set("ponPortCount", n)
	}
	return hsgqHTTPResult{OK: true, LatencyMs: elapsed(),
		Message: "Koneksi ke OLT berhasil.", Data: data}, nil
}

func jsNumOrNull(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case string:
		if fase1.JSTrim(t) == "" {
			return 0, false
		}
		n := fase1.JSNumberString(t)
		if n != n {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// describeNetworkError persis device-connection (label OLT).
func describeNetworkError(err error) (string, string) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "driver OLT tidak terdaftar"):
		return "DRIVER_NOT_FOUND",
			"Driver OLT ini belum tersedia. Pilih driver lain atau hubungi administrator."
	case strings.Contains(msg, "tidak didukung oleh driver OLT"):
		return "NOT_SUPPORTED",
			"Fitur ini belum didukung oleh driver OLT yang dipilih."
	case errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(strings.ToLower(msg), "timeout"):
		return "TIMEOUT", "Koneksi ke OLT lambat atau terputus (timeout)."
	case errors.Is(err, syscall.ECONNREFUSED) ||
		strings.Contains(msg, "ECONNREFUSED"):
		return "CONNECTION_REFUSED",
			"Koneksi ditolak oleh OLT. Pastikan port terbuka."
	default:
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) || strings.Contains(msg, "ENOTFOUND") ||
			strings.Contains(msg, "EAI_AGAIN") {
			return "DNS_ERROR",
				"Host tidak ditemukan. Pastikan alamat IP atau domain benar."
		}
		if strings.Contains(msg, "EHOSTUNREACH") ||
			errors.Is(err, syscall.EHOSTUNREACH) {
			return "UNREACHABLE",
				"OLT tidak dapat dijangkau. Pastikan perangkat menyala dan terhubung ke jaringan."
		}
		// Dial gagal lain (EPERM/EACCES/ENETUNREACH/dst): fetch
		// legacy melempar "fetch failed" -> NETWORK_ERROR generik,
		// bukan pesan dial Go mentah.
		var urlErr *url.Error
		if errors.As(err, &urlErr) ||
			errors.Is(err, syscall.EPERM) ||
			errors.Is(err, syscall.EACCES) ||
			errors.Is(err, syscall.ENETUNREACH) {
			return "NETWORK_ERROR",
				"Gagal menghubungi OLT. Pastikan alamat benar dan perangkat menyala."
		}
		if strings.Contains(msg, "fetch failed") ||
			strings.Contains(msg, "NetworkError") {
			return "NETWORK_ERROR",
				"Gagal menghubungi OLT. Pastikan alamat benar dan perangkat menyala."
		}
		return "CONNECTION_FAILED", "Gagal menghubungi OLT: " + msg
	}
}

// --- /olts/test host pemanggil ---

func (api *oltActionsAPI) oltTestAdhoc(w http.ResponseWriter, r *http.Request) {
	const template = "/api/olts/test"
	raw, ok := api.readJsonLegacy(w, r, oltActionBodyCap, template)
	if !ok {
		return
	}
	// testOltSchema strict; gagal disatukan 422 tanpa details.
	obj, isObj := raw.(map[string]any)
	valid := isObj
	getStr := func(key string, trim bool, min, max int, required bool) (string, bool) {
		v, present := obj[key]
		if !present {
			return "", !required
		}
		s, isStr := v.(string)
		if !isStr {
			return "", false
		}
		if trim {
			s = fase1.JSTrim(s)
		}
		l := fase1.JSStringLength(s)
		return s, l >= min && l <= max
	}
	host, ok1 := getStr("host", true, 1, 255, true)
	username, ok2 := getStr("username", true, 1, 100, true)
	password, ok3 := getStr("password", false, 1, 100, true)
	_, ok4 := getStr("community", true, 0, 100, false)
	_, ok5 := getStr("brand", false, 0, 50, false)
	driver, ok6 := getStr("driver", false, 0, 50, false)
	valid = valid && ok1 && ok2 && ok3 && ok4 && ok5 && ok6
	port := 80
	if v, present := obj["port"]; present {
		n, isNum := v.(float64)
		if !isNum || n != float64(int(n)) || n < 1 || n > 65535 {
			valid = false
		} else {
			port = int(n)
		}
	}
	mode := "real"
	if v, present := obj["mode"]; present {
		if s, isStr := v.(string); isStr &&
			(s == "simulator" || s == "real") {
			mode = s
		} else {
			valid = false
		}
	}
	if isObj {
		allowed := map[string]bool{"host": true, "port": true,
			"username": true, "password": true, "community": true,
			"mode": true, "brand": true, "driver": true}
		for k := range obj {
			if !allowed[k] {
				valid = false
			}
		}
	}
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR",
			"Periksa kembali data yang dikirim.")
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	testedBy, _ := api.store.ActorLabel(ctx, actorID(r))
	if driver == hsgqTelnetDriverName {
		t := api.probe.TelnetLogin(ctx, host, username, password)
		redacted := store.NewObj()
		redacted.Set("ok", t.OK).
			Set("message", deviceprobe.RedactSecrets(t.Message, username, password)).
			Set("code", t.Code).Set("latencyMs", t.LatencyMs).
			Set("endpointTested", "TELNET "+host)
		api.recordTestResult(ctx, "real", clientTestRaw{
			OK: t.OK, Message: deviceprobe.RedactSecrets(t.Message, username, password),
			Code: t.Code, HasCode: true, LatencyMs: intPtrVal(t.LatencyMs),
			EndpointTested: "TELNET " + host, HasEndpoint: true},
			host, port, username, password, testedBy, nil)
		data := redacted.Clone()
		status := "error"
		if t.OK {
			status = "connected"
		}
		data.Set("status", status).Set("timestamp", api.now().Unix())
		out := store.NewObj()
		out.Set("success", true).Set("data", data).Set("result", redacted)
		writeFase1JSON(w, http.StatusOK, out)
		return
	}
	res, herr := api.probe.HTTPTest(ctx, host, port, username, password, mode)
	if herr != nil {
		if msg, isInvalid := invalidHostMessage(herr); isInvalid {
			writeFase1Error(w, 422, "INVALID_HOST", msg)
			return
		}
		api.internal500(w, template, herr)
		return
	}
	message := deviceprobe.RedactSecrets(res.Message, username, password)
	// result mentah tersaring: ok,latencyMs,message,code?,data?
	result := store.NewObj()
	result.Set("ok", res.OK).Set("latencyMs", res.LatencyMs).
		Set("message", message)
	if res.HasCode {
		result.Set("code", res.Code)
	}
	if res.Data != nil {
		result.Set("data", res.Data)
	}
	api.recordTestResult(ctx, mode, clientTestRaw{
		OK: res.OK, Message: message, Code: res.Code, HasCode: res.HasCode,
		LatencyMs: intPtrVal(res.LatencyMs), Data: res.Data},
		host, port, username, password, testedBy, nil)
	data := store.NewObj()
	status := "error"
	if res.OK {
		status = "connected"
	}
	code := res.Code
	if !res.HasCode {
		if res.OK {
			code = "OK"
		} else {
			code = "HTTP_ERROR"
		}
	}
	data.Set("ok", res.OK).Set("status", status).Set("code", code)
	// statusCode undefined legacy: kunci hilang.
	data.Set("message", message).Set("latencyMs", res.LatencyMs).
		Set("endpointTested",
			fmt.Sprintf("GET http://%s:%d/api/v1/system", host, port)).
		Set("timestamp", api.now().Unix())
	model, firmware, uptime, ponCount := any("HSGQ-XPON-8"), any("V2.1.5"),
		any(nil), any(8)
	hasUptime := false
	if res.Data != nil {
		if v, ok := res.Data.Get("model"); ok {
			model = v
		}
		if v, ok := res.Data.Get("firmware"); ok {
			firmware = v
		}
		if v, ok := res.Data.Get("uptime"); ok {
			uptime, hasUptime = v, true
		}
		if v, ok := res.Data.Get("ponPortCount"); ok {
			ponCount = v
		}
	}
	data.Set("model", model).Set("firmware", firmware)
	if hasUptime {
		data.Set("uptime", uptime)
	}
	data.Set("ponPortCount", ponCount)
	out := store.NewObj()
	out.Set("success", true).Set("data", data).Set("result", result)
	writeFase1JSON(w, http.StatusOK, out)
}
