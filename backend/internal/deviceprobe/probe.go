// Package deviceprobe adalah mesin uji koneksi perangkat Batch 4:
// port persis device-connection-tester.ts (parseTarget, simulator,
// HTTP/TCP/telnet/API MikroTik, pemetaan kode, redaksi) ditambah
// pagar tercatat rencana Q5: resolusi DNS sekali + dial IP hasil
// resolusi (anti rebinding TOCTOU, Host/TLS ServerName tetap
// hostname), tolak literal + hasil resolusi link-local/metadata/
// unspecified/multicast, cap baca
// body respons 1 MiB, verifikasi sertifikat TLS bawaan. LAN/private/
// loopback tetap boleh: perangkat sah memang di sana, gerbangnya
// permission router:manage di handler.
package deviceprobe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	Timeout       = 8 * time.Second
	bodyCap       = 1 << 20 // 1 MiB, perbedaan tercatat Q5
	timeoutMsText = 8000
)

type Request struct {
	Type     string // mikrotik|olt|genieacs|billing
	Host     string // mentah dari pemanggil
	Port     int    // port versi wrapper service
	Username string
	Password string
	Mode     string // simulator|real
	UseTLS   *bool
}

// Pair/Map menjaga urutan kunci JSON data hasil persis legacy.
type Pair struct {
	Key   string
	Value any
}
type OrderedMap []Pair

func (m OrderedMap) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range m {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(p.Key)
		v, err := json.Marshal(p.Value)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// Result urutan kunci JSON meniru literal legacy per cabang:
// gagal tanpa statusCode: ok,status,code,latencyMs,message,...
// gagal ber-statusCode:  ok,status,code,statusCode,latencyMs,message,...
// sukses ber-statusCode: ok,status,code,statusCode,message,latencyMs,...
// sukses telnet:         ok,status,code,message,latencyMs,...
type Result struct {
	OK             bool
	Status         string
	Code           string
	StatusCode     *int
	Message        string
	LatencyMs      *int
	EndpointTested string
	Timestamp      int64
	Data           OrderedMap // nil = kunci data absen

	// Untuk audit/riwayat handler, tidak ikut JSON.
	ProbedHost string
	ProbedPort int
	ParsedOK   bool
}

func (r Result) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	add := func(key string, value any) {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(key)
		v, _ := json.Marshal(value)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}
	add("ok", r.OK)
	add("status", r.Status)
	add("code", r.Code)
	if r.OK {
		if r.StatusCode != nil {
			add("statusCode", *r.StatusCode)
		}
		add("message", r.Message)
		add("latencyMs", r.LatencyMs)
	} else if r.StatusCode != nil {
		add("statusCode", *r.StatusCode)
		add("latencyMs", r.LatencyMs)
		add("message", r.Message)
	} else {
		add("latencyMs", r.LatencyMs)
		add("message", r.Message)
	}
	add("endpointTested", r.EndpointTested)
	add("timestamp", r.Timestamp)
	if r.Data != nil {
		add("data", r.Data)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

type Target struct {
	Host   string
	Port   *int
	UseTLS *bool
}

var (
	schemeRe = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*)://`)
	hostRe   = regexp.MustCompile(`(?i)^([a-z0-9.-]+)(?::([0-9]{1,6}))?$`)
	labelRe  = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	digitsRe = regexp.MustCompile(`^[0-9.]+$`)
)

// ParseTarget persis legacy: host, host:port, http(s)://host[:port][/].
func ParseTarget(raw string) *Target {
	s := strings.TrimSpace(raw)
	if s == "" || len([]rune(s)) > 270 {
		return nil
	}
	var useTLS *bool
	if m := schemeRe.FindStringSubmatch(s); m != nil {
		sc := strings.ToLower(m[1])
		if sc != "http" && sc != "https" {
			return nil
		}
		v := sc == "https"
		useTLS = &v
		s = s[len(m[0]):]
	}
	s = strings.TrimSuffix(s, "/")
	m := hostRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	host := strings.ToLower(m[1])
	if len(host) > 253 || host == "metadata.google.internal" {
		return nil
	}
	if digitsRe.MatchString(host) {
		parts := strings.Split(host, ".")
		if len(parts) != 4 {
			return nil
		}
		for _, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || len(p) > 3 || n > 255 || (len(p) > 1 && p[0] == '0') {
				return nil
			}
		}
		// Blocklist literal sama dengan hasil resolusi: link-local/
		// metadata (169.254/16, 100.100.100.200), unspecified
		// (0.0.0.0), multicast (224.0.0.0/4). IPv6 literal (termasuk
		// fd00:ec2::254, ::, ff00::/8) sudah ditolak hostRe di atas.
		if isBlockedIP(net.ParseIP(host)) {
			return nil
		}
	} else {
		for _, label := range strings.Split(host, ".") {
			if !labelRe.MatchString(label) {
				return nil
			}
		}
	}
	t := &Target{Host: host, UseTLS: useTLS}
	if m[2] != "" {
		p, _ := strconv.Atoi(m[2])
		t.Port = &p
	}
	return t
}

func DefaultPortFor(typ string, useTLS bool) int {
	if typ == "genieacs" {
		if useTLS {
			return 443
		}
		return 7557
	}
	if useTLS {
		return 443
	}
	return 80
}

var labels = map[string]string{
	"mikrotik": "router", "olt": "OLT", "genieacs": "GenieACS",
	"billing": "sistem billing",
}

func pathFor(typ string, port int) string {
	switch typ {
	case "mikrotik":
		return "/rest/system/resource"
	case "olt":
		if port == 23 {
			return ""
		}
		return "/api/v1/system"
	case "genieacs":
		return "/devices"
	default:
		return "/login"
	}
}

func endpointFor(typ, host string, port int, tlsOn bool) string {
	if typ == "olt" && port == 23 {
		return fmt.Sprintf("TELNET handshake %s:23", host)
	}
	scheme := "http"
	if tlsOn {
		scheme = "https"
	}
	return fmt.Sprintf("GET %s://%s:%d%s", scheme, host, port, pathFor(typ, port))
}

var (
	credURLRe = regexp.MustCompile(`//[^/@\s]*:[^/@\s]*@`)
	queryRe   = regexp.MustCompile(`(?i)([?&](?:token|password|auth|secret)=)[^&\s]*`)
)

// RedactSecrets persis legacy.
func RedactSecrets(text, username, password string) string {
	out := text
	if password != "" {
		b64 := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
		for _, s := range []string{"Basic " + b64, b64, password} {
			out = strings.ReplaceAll(out, s, "***")
		}
	}
	out = credURLRe.ReplaceAllString(out, "//***@")
	out = queryRe.ReplaceAllString(out, "${1}***")
	return out
}

// Prober dapat diganti lookup/dial-nya di tes (nol dial keluar CI).
type Prober struct {
	Timeout time.Duration
	Now     func() time.Time
	Lookup  func(ctx context.Context, host string) ([]net.IP, error)
	// Dial membuka koneksi TCP ke ip:port hasil resolusi.
	Dial func(ctx context.Context, ip net.IP, port int) (net.Conn, error)
	// TLSConfig tambahan (tes server TLS lokal); ServerName selalu
	// ditimpa hostname bila kosong.
	TLSConfig *tls.Config
}

func New() *Prober { return &Prober{Timeout: Timeout, Now: time.Now} }

func (p *Prober) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return Timeout
}

func (p *Prober) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func intPtr(v int) *int { return &v }

func timeoutFail(host string, port, ms int) Result {
	return Result{Status: "timeout", Code: "TIMEOUT", LatencyMs: intPtr(ms),
		Message: fmt.Sprintf("Timeout %dms: host %s:%d tidak merespons. Periksa rute jaringan.", ms, host, port)}
}
func refusedFail(port, ms int) Result {
	return Result{Status: "error", Code: "CONNECTION_REFUSED", LatencyMs: intPtr(ms),
		Message: fmt.Sprintf("Koneksi ditolak (Connection Refused) pada port %d.", port)}
}
func authFail(user string, code, ms int) Result {
	return Result{Status: "error", Code: "AUTH_FAILED", StatusCode: intPtr(code),
		LatencyMs: intPtr(ms),
		Message:   fmt.Sprintf("Autentikasi gagal %d: periksa username/password untuk %s.", code, user)}
}

var simLatency = map[string]int{"mikrotik": 12, "olt": 24, "genieacs": 18, "billing": 45}

func simData(typ string) OrderedMap {
	switch typ {
	case "mikrotik":
		return OrderedMap{{"version", "7.14 (stable)"}, {"cpuLoad", 8},
			{"uptime", "3d4h12m"}, {"boardName", "RB4011iGS+"}}
	case "olt":
		return OrderedMap{{"info", "OLT simulator terhubung"}}
	case "genieacs":
		return OrderedMap{{"deviceCount", 42}}
	default:
		return OrderedMap{{"info", "Sistem billing simulator terhubung"}, {"csrf", true}}
	}
}

// ErrBlockedIP: literal/hasil resolusi masuk blocklist
// metadata/link-local/unspecified/multicast (S1 Batch 20).
var ErrBlockedIP = errBlockedIP

// IsBlockedIP ekspor isBlockedIP untuk pemanggil di luar
// paket (uji OLT HTTP/telnet Batch 20): daftar blokir satu
// sumber, jangan salin.
func IsBlockedIP(ip net.IP) bool { return isBlockedIP(ip) }

// ResolveOnce: satu resolusi, tolak blocklist isBlockedIP,
// kembalikan IP yang akan di-dial (anti rebinding: dial IP
// ini, jangan resolve ulang). LAN/private/loopback/CGNAT
// boleh. lookup nil = resolver bawaan; tes menyuntik fake.
func ResolveOnce(ctx context.Context, host string,
	lookup func(ctx context.Context, host string) ([]net.IP, error)) (net.IP, error) {
	if strings.EqualFold(strings.TrimSuffix(host, "."),
		"metadata.google.internal") {
		return nil, errBlockedIP
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return nil, errBlockedIP
		}
		return ip, nil
	}
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]net.IP, error) {
			addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			ips := make([]net.IP, 0, len(addrs))
			for _, a := range addrs {
				ips = append(ips, a.IP)
			}
			return ips, nil
		}
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	// Hostname bisa resolve IPv6+IPv4 (mis. localhost
	// ::1 lalu 127.0.0.1); legacy fetch mencoba keduanya.
	// Dial satu IP hasil resolusi ini saja (anti-rebinding):
	// tolak bila ada hasil terblokir, utamakan IPv4 pertama.
	var first net.IP
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return nil, errBlockedIP
		}
		if first == nil {
			first = ip
		}
		if ip.To4() != nil {
			return ip, nil
		}
	}
	return first, nil
}

func (p *Prober) resolveOnce(ctx context.Context, host string) (net.IP, error) {
	return ResolveOnce(ctx, host, p.Lookup)
}

var errBlockedIP = errors.New("alamat link-local/metadata/unspecified/multicast ditolak")

// isBlockedIP: pagar SSRF metadata di atas paritas legacy, berlaku
// literal (ParseTarget) + hasil resolusi (resolveOnce, termasuk
// IPv4-mapped IPv6 lewat To4). Yang diblokir: 169.254.0.0/16 +
// fe80::/10 (link-local/metadata), 100.100.100.200 (Alibaba),
// fd00:ec2::254 (IMDS IPv6 AWS), unspecified (0.0.0.0, ::), dan
// multicast (224.0.0.0/4, ff00::/8). LAN/private/loopback/CGNAT
// 100.64.0.0/10 tetap boleh: perangkat sah bisa di sana.
func isBlockedIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		return (ip4[0] == 169 && ip4[1] == 254) ||
			ip4.Equal(net.IPv4(100, 100, 100, 200))
	}
	// fe80::/10 link-local, atau IMDS IPv6 AWS persis.
	return (len(ip) == net.IPv6len && ip[0] == 0xfe && ip[1]&0xc0 == 0x80) ||
		ip.Equal(net.ParseIP("fd00:ec2::254"))
}

func (p *Prober) dialIP(ctx context.Context, ip net.IP, port int) (net.Conn, error) {
	if p.Dial != nil {
		return p.Dial(ctx, ip, port)
	}
	d := net.Dialer{}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
}

// dialResolved resolve sekali lalu dial IP itu; TLS membungkus
// dengan ServerName hostname + verifikasi bawaan.
func (p *Prober) dialResolved(ctx context.Context, host string, port int, tlsOn bool) (net.Conn, error) {
	ip, err := p.resolveOnce(ctx, host)
	if err != nil {
		return nil, err
	}
	conn, err := p.dialIP(ctx, ip, port)
	if err != nil {
		return nil, err
	}
	if !tlsOn {
		return conn, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if p.TLSConfig != nil {
		cfg = p.TLSConfig.Clone()
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	tconn := tls.Client(conn, cfg)
	if err := tconn.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return tconn, nil
}

func mapError(err error, host string, port, timeoutMs, elapsed int) Result {
	if errors.Is(err, errBlockedIP) {
		return Result{Status: "error", Code: "INVALID_HOST", LatencyMs: nil,
			Message: "Host tidak valid: gunakan IPv4 atau nama host tanpa path, kredensial, atau karakter khusus."}
	}
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &netErr) && netErr.Timeout()) ||
		strings.Contains(strings.ToLower(err.Error()), "timeout"):
		return timeoutFail(host, port, timeoutMs)
	case errors.Is(err, syscall.ECONNRESET):
		return Result{Status: "error", Code: "CONNECTION_REFUSED", LatencyMs: intPtr(elapsed),
			Message: fmt.Sprintf("Koneksi di-reset oleh %s:%d. Port ini kemungkinan adalah layanan router MikroTik yang membatasi IP (address allowlist), bukan OLT.", host, port)}
	case errors.Is(err, syscall.ECONNREFUSED):
		return refusedFail(port, elapsed)
	case errors.As(err, &dnsErr):
		return Result{Status: "error", Code: "DNS_ERROR", LatencyMs: intPtr(elapsed),
			Message: fmt.Sprintf("Host %s tidak ditemukan. Pastikan alamat IP atau domain benar.", host)}
	default:
		msg := err.Error()
		if r := []rune(msg); len(r) > 200 {
			msg = string(r[:200])
		}
		return Result{Status: "error", Code: "HTTP_ERROR", LatencyMs: intPtr(elapsed),
			Message: fmt.Sprintf("Gagal menghubungi %s:%d: %s", host, port, msg)}
	}
}

// Probe menjalankan satu uji persis urutan cabang legacy.
func (p *Prober) Probe(ctx context.Context, req Request) Result {
	timeout := p.timeout()
	timeoutMs := int(timeout / time.Millisecond)
	timestamp := p.now().Unix()
	mode := req.Mode
	if mode == "" {
		mode = "real"
	}
	finish := func(r Result, endpoint string) Result {
		r.OK = false
		r.Message = RedactSecrets(r.Message, req.Username, req.Password)
		r.EndpointTested = RedactSecrets(endpoint, req.Username, req.Password)
		r.Timestamp = timestamp
		return r
	}
	target := ParseTarget(req.Host)
	if target == nil {
		return finish(Result{Status: "error", Code: "INVALID_HOST",
			Message: "Host tidak valid: gunakan IPv4 atau nama host tanpa path, kredensial, atau karakter khusus."}, "-")
	}
	host := target.Host
	port := req.Port
	if target.Port != nil {
		port = *target.Port
	}
	tlsOn := port == 443 || port == 8443
	if req.UseTLS != nil {
		tlsOn = *req.UseTLS
	}
	if target.UseTLS != nil {
		tlsOn = *target.UseTLS
	}
	portZeroRefused := mode == "simulator" && port == 0
	if (port < 1 || port > 65535) && !portZeroRefused {
		r := finish(Result{Status: "error", Code: "INVALID_PORT",
			Message: fmt.Sprintf("Port %d tidak valid: harus bilangan bulat 1-65535.", port)}, "-")
		r.ProbedHost, r.ProbedPort, r.ParsedOK = host, port, true
		return r
	}
	endpoint := endpointFor(req.Type, host, port, tlsOn)
	stamp := func(r Result) Result {
		r.ProbedHost, r.ProbedPort, r.ParsedOK = host, port, true
		return r
	}

	if mode == "simulator" {
		var fail *Result
		switch {
		case portZeroRefused:
			f := refusedFail(port, 5)
			fail = &f
		case strings.HasSuffix(host, ".0"):
			f := timeoutFail(host, port, timeoutMsText)
			fail = &f
		case port == 9999:
			f := refusedFail(port, 5)
			fail = &f
		case strings.HasSuffix(host, ".255") || req.Username == "bad-user":
			f := authFail(req.Username, 401, 35)
			fail = &f
		}
		if fail != nil {
			return stamp(finish(*fail, endpoint))
		}
		return stamp(Result{OK: true, Status: "connected", Code: "OK",
			StatusCode: intPtr(200),
			Message:    fmt.Sprintf("Sukses: koneksi ke %s (simulator) berhasil.", labels[req.Type]),
			LatencyMs:  intPtr(simLatency[req.Type]), EndpointTested: endpoint,
			Timestamp: timestamp, Data: simData(req.Type)})
	}

	started := time.Now()
	elapsed := func() int {
		ms := int(time.Since(started).Round(time.Millisecond) / time.Millisecond)
		if ms < 1 {
			ms = 1
		}
		return ms
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if req.Type == "olt" && port == 23 {
		conn, err := p.dialResolved(ctx, host, port, false)
		if err != nil {
			return stamp(finish(mapError(err, host, port, timeoutMs, elapsed()), endpoint))
		}
		conn.Close()
		return stamp(Result{OK: true, Status: "connected", Code: "OK",
			Message:   "Sukses: handshake TCP/Telnet OLT diterima.",
			LatencyMs: intPtr(elapsed()), EndpointTested: endpoint,
			Timestamp: timestamp, Data: OrderedMap{{"info", "OLT terhubung"}}})
	}

	if req.Type == "mikrotik" && (port == 8728 || port == 8729) {
		resource, err := p.mikrotikAPI(ctx, host, port, req.Username, req.Password, tlsOn || port == 8729)
		if err != nil {
			if errors.Is(err, errAuthFailed) {
				return stamp(finish(authFail(req.Username, 401, elapsed()), endpoint))
			}
			return stamp(finish(mapError(err, host, port, timeoutMs, elapsed()), endpoint))
		}
		return stamp(Result{OK: true, Status: "connected", Code: "OK",
			StatusCode: intPtr(200),
			Message:    fmt.Sprintf("Sukses: handshake API RouterOS (port %d) berhasil.", port),
			LatencyMs:  intPtr(elapsed()), EndpointTested: endpoint,
			Timestamp: timestamp, Data: OrderedMap{{"resource", resource}}})
	}

	return stamp(p.httpProbe(ctx, req, host, port, tlsOn, endpoint, timestamp, timeoutMs, elapsed, finish))
}

func (p *Prober) httpProbe(ctx context.Context, req Request, host string, port int, tlsOn bool, endpoint string, timestamp int64, timeoutMs int, elapsed func() int, finish func(Result, string) Result) Result {
	path := pathFor(req.Type, port)
	if req.Type == "genieacs" {
		path = "/devices/?query=%7B%7D&projection=_id"
	}
	scheme := "http"
	if tlsOn {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:%d%s", scheme, host, port, path)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return finish(mapError(err, host, port, timeoutMs, elapsed()), endpoint)
	}
	httpReq.Header.Set("Accept", "application/json")
	if req.Username != "" && req.Password != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(req.Username + ":" + req.Password))
		httpReq.Header.Set("Authorization", "Basic "+cred)
	}
	transport := &http.Transport{
		Proxy: nil, // jangan lewat proxy env: tujuan = perangkat
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			ip, err := p.resolveOnce(dctx, host)
			if err != nil {
				return nil, err
			}
			return p.dialIP(dctx, ip, port)
		},
		DialTLSContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return p.dialResolved(dctx, host, port, true)
		},
		DisableKeepAlives: true,
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(httpReq)
	if err != nil {
		// url.Error membungkus sebab; petakan sebabnya agar pesan
		// tidak memuat URL/kredensial.
		var urlErr interface{ Unwrap() error }
		if errors.As(err, &urlErr) && urlErr.Unwrap() != nil {
			err = urlErr.Unwrap()
		}
		r := mapError(err, host, port, timeoutMs, elapsed())
		if r.Code == "INVALID_HOST" {
			return finish(r, "-")
		}
		return finish(r, endpoint)
	}
	defer res.Body.Close()
	latency := elapsed()
	body, _ := io.ReadAll(io.LimitReader(res.Body, bodyCap))

	if res.StatusCode == 401 || res.StatusCode == 403 {
		return finish(authFail(req.Username, res.StatusCode, latency), endpoint)
	}
	httpFail := func(message string) Result {
		return finish(Result{Status: "error", Code: "HTTP_ERROR",
			StatusCode: intPtr(res.StatusCode), LatencyMs: intPtr(latency),
			Message: message}, endpoint)
	}
	success := func(message string, data OrderedMap) Result {
		return Result{OK: true, Status: "connected", Code: "OK",
			StatusCode: intPtr(res.StatusCode), Message: message,
			LatencyMs: intPtr(latency), EndpointTested: endpoint,
			Timestamp: timestamp, Data: data}
	}
	ok2xx := res.StatusCode >= 200 && res.StatusCode < 300
	switch req.Type {
	case "mikrotik":
		if res.StatusCode == 404 {
			return httpFail("Router menjawab HTTP 404: layanan REST (www/www-ssl) belum aktif atau RouterOS di bawah v7.1.")
		}
		if !ok2xx {
			return httpFail(fmt.Sprintf("Router menjawab HTTP %d.", res.StatusCode))
		}
		var parsed any
		if err := json.Unmarshal(body, &parsed); err != nil {
			return httpFail("Router menjawab dengan format yang tidak dikenal.")
		}
		return success("Sukses: REST RouterOS /rest/system/resource menjawab 200.",
			parseMikrotikResource(parsed))
	case "genieacs":
		if !ok2xx {
			return httpFail(fmt.Sprintf("GenieACS menjawab HTTP %d.", res.StatusCode))
		}
		var parsed any
		data := OrderedMap{}
		if err := json.Unmarshal(body, &parsed); err == nil {
			if arr, isArr := parsed.([]any); isArr {
				data = OrderedMap{{"deviceCount", len(arr)}}
			}
		}
		return success("Sukses: NBI GenieACS /devices menjawab 200.", data)
	case "billing":
		if res.StatusCode >= 500 {
			return httpFail(fmt.Sprintf("Sistem billing menjawab HTTP %d.", res.StatusCode))
		}
		csrf := regexp.MustCompile(`(?i)csrf|_token|authenticity_token`).Match(body)
		return success("Sukses: portal billing menjawab dan halaman login terbaca.",
			OrderedMap{{"info", "Sistem billing terhubung"}, {"csrf", csrf}})
	default: // olt
		if res.StatusCode >= 500 {
			return httpFail(fmt.Sprintf("OLT menjawab HTTP %d.", res.StatusCode))
		}
		if res.StatusCode == 404 {
			return httpFail("Web API OLT tidak ditemukan (HTTP 404). Bila OLT hanya punya CLI telnet, pilih driver hsgq-telnet; bila bukan, periksa alamat dan port.")
		}
		if strings.Contains(res.Header.Get("Content-Type"), "text/html") {
			return httpFail("Perangkat mengembalikan halaman HTML biasa (bukan REST API JSON). OLT seri XE ini hanya menyediakan antarmuka Web GUI biasa atau CLI telnet, tanpa REST API JSON. Gunakan driver hsgq-telnet.")
		}
		return success("Sukses: Web API OLT menjawab.", OrderedMap{{"info", "OLT terhubung"}})
	}
}

// jsNumber meniru Number() untuk nilai JSON.
func jsNumber(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if strings.TrimSpace(t) == "" {
			return 0
		}
		if err != nil {
			return math.NaN()
		}
		return f
	case bool:
		if t {
			return 1
		}
		return 0
	case nil:
		return 0
	case []any:
		if len(t) == 0 {
			return 0
		}
		if len(t) == 1 {
			return jsNumber(t[0])
		}
		return math.NaN()
	default:
		return math.NaN()
	}
}

func parseMikrotikResource(data any) OrderedMap {
	d := data
	if arr, ok := data.([]any); ok {
		if len(arr) == 0 {
			return OrderedMap{}
		}
		d = arr[0]
	}
	obj, ok := d.(map[string]any)
	if !ok {
		return OrderedMap{}
	}
	out := OrderedMap{}
	if v, ok := obj["version"].(string); ok {
		out = append(out, Pair{"version", v})
	}
	if raw, present := obj["cpu-load"]; present {
		if cpu := jsNumber(raw); !math.IsNaN(cpu) && !math.IsInf(cpu, 0) {
			out = append(out, Pair{"cpuLoad", cpu})
		}
	}
	if v, ok := obj["uptime"].(string); ok {
		out = append(out, Pair{"uptime", v})
	}
	if v, ok := obj["board-name"].(string); ok {
		out = append(out, Pair{"boardName", v})
	}
	if free := jsNumber(obj["free-memory"]); !math.IsNaN(free) && !math.IsInf(free, 0) && free >= 0 {
		// Number(undefined)=NaN tersaring; kunci absen juga NaN di JS
		// karena d["free-memory"] undefined. Bedakan absen vs null.
		if _, present := obj["free-memory"]; present {
			out = append(out, Pair{"freeMemory", free})
		}
	}
	if total := jsNumber(obj["total-memory"]); !math.IsNaN(total) && !math.IsInf(total, 0) && total > 0 {
		out = append(out, Pair{"totalMemory", total})
	}
	return out
}

var errAuthFailed = errors.New("AUTH_FAILED")

// --- API biner MikroTik (8728/8729) ---

func encodeSentence(words []string) []byte {
	var buf bytes.Buffer
	for _, word := range words {
		l := len(word)
		switch {
		case l < 0x80:
			buf.WriteByte(byte(l))
		case l < 0x4000:
			buf.WriteByte(byte(l>>8) | 0x80)
			buf.WriteByte(byte(l))
		case l < 0x200000:
			buf.WriteByte(byte(l>>16) | 0xc0)
			buf.WriteByte(byte(l >> 8))
			buf.WriteByte(byte(l))
		default:
			buf.WriteByte(byte(l>>24) | 0xe0)
			buf.WriteByte(byte(l >> 16))
			buf.WriteByte(byte(l >> 8))
			buf.WriteByte(byte(l))
		}
		buf.WriteString(word)
	}
	buf.WriteByte(0)
	return buf.Bytes()
}

// readSentence membaca satu kalimat RouterOS; total dibatasi cap.
func readSentence(r *bufio.Reader, budget *int) ([]string, error) {
	var words []string
	for {
		b1, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		*budget--
		if *budget < 0 {
			return nil, errors.New("respons API MikroTik melewati batas")
		}
		if b1 == 0 {
			return words, nil
		}
		var length int
		switch {
		case b1&0x80 == 0:
			length = int(b1)
		case b1&0xc0 == 0x80:
			b2, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			length = int(b1&0x3f)<<8 | int(b2)
		case b1&0xe0 == 0xc0:
			var b [2]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			length = int(b1&0x1f)<<16 | int(b[0])<<8 | int(b[1])
		case b1&0xf0 == 0xe0:
			var b [3]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			length = int(b1&0x0f)<<24 | int(b[0])<<16 | int(b[1])<<8 | int(b[2])
		default:
			var b [4]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			length = int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
		}
		if length < 0 || length > *budget {
			return nil, errors.New("respons API MikroTik melewati batas")
		}
		word := make([]byte, length)
		if _, err := io.ReadFull(r, word); err != nil {
			return nil, err
		}
		*budget -= length
		words = append(words, string(word))
	}
}

func (p *Prober) mikrotikAPI(ctx context.Context, host string, port int, username, password string, tlsOn bool) (OrderedMap, error) {
	conn, err := p.dialResolved(ctx, host, port, tlsOn)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	reader := bufio.NewReader(conn)
	budget := bodyCap
	if _, err := conn.Write(encodeSentence([]string{
		"/login", "=name=" + username, "=password=" + password,
	})); err != nil {
		return nil, err
	}
	// Login: !trap = auth gagal (pesan server dibuang, paritas),
	// !done = lanjut. Kalimat lain diabaikan seperti legacy.
	for {
		words, err := readSentence(reader, &budget)
		if err != nil {
			return nil, err
		}
		if len(words) == 0 {
			continue
		}
		if words[0] == "!trap" {
			return nil, errAuthFailed
		}
		if words[0] == "!done" {
			break
		}
	}
	if _, err := conn.Write(encodeSentence([]string{"/system/resource/print"})); err != nil {
		return nil, err
	}
	for {
		words, err := readSentence(reader, &budget)
		if err != nil {
			return nil, err
		}
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "!re":
			// Bug legacy ditiru persis: eq = indexOf("=") selalu 0
			// untuk kata "=nama=nilai", syarat eq > 0 gagal, atribut
			// tidak pernah terparse -> resource nilai bawaan.
			res := map[string]string{}
			for _, w := range words[1:] {
				if eq := strings.Index(w, "="); eq > 0 {
					res[w[1:eq]] = w[eq+1:]
				}
			}
			num := func(key string) float64 {
				v, ok := res[key]
				if !ok {
					return 0
				}
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					return math.NaN()
				}
				return f
			}
			orNaN := func(f float64) any {
				if math.IsNaN(f) || math.IsInf(f, 0) {
					return nil // NaN -> null di JSON JS
				}
				return f
			}
			version, ok := res["version"]
			if !ok {
				version = "RouterOS v7"
			}
			board, ok := res["board-name"]
			if !ok {
				board = "MikroTik"
			}
			uptime, ok := res["uptime"]
			if !ok {
				uptime = "0s"
			}
			return OrderedMap{
				{"version", version},
				{"boardName", board},
				{"cpuLoad", orNaN(num("cpu-load"))},
				{"uptime", uptime},
				{"freeMemoryMb", orNaN(math.Round(num("free-memory") / (1024 * 1024)))},
				{"totalMemoryMb", orNaN(math.Round(num("total-memory") / (1024 * 1024)))},
			}, nil
		case "!done":
			return OrderedMap{
				{"version", "RouterOS v7"}, {"boardName", "MikroTik"},
				{"cpuLoad", 0}, {"uptime", "0s"},
			}, nil
		}
	}
}
