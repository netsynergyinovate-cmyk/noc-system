package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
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
	"sync"
	"syscall"
	"time"
	"unicode"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

// Batch 21 CRUD routers + source-ip + bootstrap 7 endpoint
// Jalur A: POST /api/routers, PATCH+DELETE /api/routers/{id},
// POST source-ip, POST bootstrap/inspect|prepare|apply.
// Flag pecah 3 literal "1" bawaan mati app-saja, urutan
// nyala (sisa 154->147): GO_ROUTER_SOURCE_IP (1, ->153),
// GO_ROUTERS_CRUD (3, ->150), GO_ROUTER_BOOTSTRAP (3,
// ->147 terakhir; apply tidak dipecah dari inspect/prepare
// persis pola Sinta, grup tertahan bersama). Go tidak
// membaca flag. Guard router:manage 7/7 sebelum validasi.
// Audit persis legacy fail-open 2xx: router-added (target
// Location), router-updated/deleted/provisioned (target URL
// utuh, disanitasi audit Batch 1); source-ip/inspect/
// prepare nol audit; apply dryRun + ok:false jaringan tetap
// teraudit karena 200. Enkripsi jalur A hanya DEVICE_SECRET
// trim (tanpa fallback ROUTER_SECRET_KEY), PATCH selalu
// dekripsi. Preflight CRUD + verify apply in-process
// routerproxy.Preflighter (cabang env/tiket/HTTP legacy
// hilang, Q5 explorer). Bootstrap klien API biner port
// api-client.ts persis (login v7, timeout total 8 detik,
// TLS tanpa verifikasi sertifikat Q1), mock saja di tes.
// SSRF deviasi aman tercatat: blocked-IP metadata/link-
// local literal+hasil resolusi (deviceprobe.ResolveOnce
// gerbang Batch 20) untuk bootstrap dial, prepare probe,
// source-ip, dan preflight; dial IP hasil resolusi SEKALI
// anti-rebinding untuk semuanya termasuk preflight CRUD +
// verify apply (routerproxy.Preflighter resolve sekali lalu
// collector PinnedIP: Host/TLS ServerName hostname, Proxy
// nil, redirect REST ditolak; probe21 tidak resolve
// terpisah). Pesan preflight CRUD diredaksi RedactSecrets
// (password tersimpan/baru + Basic b64) di respons; log
// preflight hanya kode + kelas error. publicIP21 Proxy
// nil + redirect ditolak + hanya status 200. Timeout DNS
// persis legacy: source-ip total 1,5 detik, prepare probe
// 2,5 detik/port, tebakan failure routerSourceIp maks
// 3 detik (lokal 2 + publik 3 paralel), semuanya termasuk
// resolusi. PATCH tanpa field tertulis ({} / mode saja /
// validateConnection:false saja) 500 generik persis legacy
// drizzle "No values to set" sesudah dekripsi selalu.
// LAN/privat/loopback tetap boleh. Cap body 16 KiB 6 endpoint
// berbody; DELETE body dibuang proxy, cap handler
// Go-direct saja pola Batch 20. Log hanya kelas error +
// templat teredaksi, tanpa id/host/username/sandi.

const batch21BodyCap = 16 << 10

type Batch21Store interface {
	RouterHostOwner21(ctx context.Context, host string) (string, error)
	CreateRouter21(ctx context.Context, name, host, username, passwordEnc, protocol string, lastSeenAt *time.Time) (*store.RouterPublic, error)
	RouterExisting21(ctx context.Context, id string) (*store.RouterExisting21, error)
	UpdateRouter21(ctx context.Context, id string, up store.RouterUpdate21) (*store.RouterPublic, error)
	DeleteRouter21(ctx context.Context, id string, force bool) (store.RouterUsage21, bool, bool, error)
}

type batch21API struct {
	store  Batch21Store
	env    func(string) string
	logger *slog.Logger
	now    func() time.Time

	// Fake tes; kosong = transport nyata.
	preflight   func(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult
	lookup      func(ctx context.Context, host string) ([]net.IP, error)
	dialTCP     func(ctx context.Context, ip net.IP, port int) (net.Conn, error)
	publicIP    func(ctx context.Context) *string
	publicIPURL string // kosong = api.ipify.org; tes mock lokal
	inContainer *bool
	sourceUDP   func(ctx context.Context, host string, port int) *string
}

func batch21Handlers(opts Options) *batch21API {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	preflighter := routerproxy.NewPreflighter(batch2Logger(opts))
	preflighter.Lookup = opts.Batch21Lookup
	preflighter.DialTCP = opts.Batch21Dial
	api := &batch21API{
		store: opts.Batch21, env: env,
		logger: batch2Logger(opts), now: batch2Now(opts),
		preflight: preflighter.Preflight,
	}
	if opts.Batch21Preflight != nil {
		api.preflight = opts.Batch21Preflight
	}
	api.lookup = opts.Batch21Lookup
	api.dialTCP = opts.Batch21Dial
	api.publicIP = opts.Batch21PublicIP
	api.inContainer = opts.Batch21InContainer
	api.sourceUDP = opts.Batch21SourceUDP
	return api
}

func (api *batch21API) logErr(template string, err error) {
	api.logger.Error("batch21 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch21API) internal500(w http.ResponseWriter, template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// readJson21: readJson legacy 415/400 + cap 16 KiB.
func (api *batch21API) readJson21(w http.ResponseWriter, r *http.Request, template string) (any, []byte, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, nil, false
	}
	body, tooLarge, err := readCappedBody(r, batch21BodyCap)
	if err != nil {
		api.internal500(w, template, err)
		return nil, nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, nil, false
	}
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeFase1Error(w, 400, "INVALID_JSON", "Send valid JSON.")
		return nil, nil, false
	}
	return raw, body, true
}

// secretA21: jalur A hanya DEVICE_SECRET trim, tanpa
// fallback (Q1/Q2 warisan; kosong = 500 generik).
func (api *batch21API) secretA21() string {
	return fase1.JSTrim(api.env("DEVICE_SECRET"))
}

// --- validasi zod setara ---

func intField21(obj map[string]any, field string, min, max int) (*int, []validationDetail) {
	v, present := obj[field]
	if !present {
		return nil, nil
	}
	f, isNum := v.(float64)
	if !isNum {
		return nil, []validationDetail{{field,
			"Invalid input: expected number, received " + jsTypeName(v)}}
	}
	if f != math.Trunc(f) {
		return nil, []validationDetail{{field,
			"Invalid input: expected int, received number"}}
	}
	var details []validationDetail
	if f < float64(min) {
		details = append(details, validationDetail{field,
			fmt.Sprintf("Too small: expected number to be >=%d", min)})
	}
	if f > float64(max) {
		details = append(details, validationDetail{field,
			fmt.Sprintf("Too big: expected number to be <=%d", max)})
	}
	if len(details) > 0 {
		return nil, details
	}
	n := int(f)
	return &n, nil
}

func boolField21(obj map[string]any, field string, required bool) (*bool, []validationDetail) {
	v, present := obj[field]
	if !present {
		if required {
			return nil, []validationDetail{{field,
				"Invalid input: expected boolean, received undefined"}}
		}
		return nil, nil
	}
	b, isBool := v.(bool)
	if !isBool {
		return nil, []validationDetail{{field,
			"Invalid input: expected boolean, received " + jsTypeName(v)}}
	}
	return &b, nil
}

func enumField21(obj map[string]any, field string, options ...string) (*string, []validationDetail) {
	v, present := obj[field]
	if !present {
		return nil, nil
	}
	s, isStr := v.(string)
	if isStr {
		for _, o := range options {
			if s == o {
				return &s, nil
			}
		}
	}
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = strconv.Quote(o)
	}
	return nil, []validationDetail{{field,
		"Invalid option: expected one of " + strings.Join(quoted, "|")}}
}

type routerInput21 struct {
	name, host, username, password *string
	port                           *int
	protocol, status, mode         *string
	useSsl, validateConnection     *bool
}

// parseRouterInput21: create/updateRouterSchema .strict()
// urutan detail zod = urutan field skema, kunci asing
// terakhir. Panjang string satuan UTF-16 (strField20).
func parseRouterInput21(raw any, partial bool, body []byte) (routerInput21, []validationDetail) {
	var out routerInput21
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return out, []validationDetail{expectedObjectDetail(raw)}
	}
	var details []validationDetail
	str := func(field string, required, trim bool, min, max int) *string {
		v, present, d := strField20(obj, field, required, trim, min, max, "", "")
		details = append(details, d...)
		if !present {
			return nil
		}
		return &v
	}
	out.name = str("name", !partial, true, 3, 100)
	out.host = str("host", !partial, true, 1, 255)
	var d []validationDetail
	out.port, d = intField21(obj, "port", 1, 65535)
	details = append(details, d...)
	out.protocol, d = enumField21(obj, "protocol", "rest", "api")
	details = append(details, d...)
	out.username = str("username", !partial, true, 1, 100)
	out.password = str("password", !partial, false, 1, 100)
	out.useSsl, d = boolField21(obj, "useSsl", false)
	details = append(details, d...)
	if partial {
		out.status, d = enumField21(obj, "status", "aktif", "nonaktif")
		details = append(details, d...)
	}
	out.mode, d = enumField21(obj, "mode", "real", "simulator")
	details = append(details, d...)
	out.validateConnection, d = boolField21(obj, "validateConnection", false)
	details = append(details, d...)
	allowed := map[string]bool{
		"name": true, "host": true, "port": true, "protocol": true,
		"username": true, "password": true, "useSsl": true,
		"mode": true, "validateConnection": true,
	}
	if partial {
		allowed["status"] = true
	}
	details = append(details, unrecognizedKeys21(obj, allowed, body)...)
	return out, details
}

// unrecognizedKeys21: zod .strict() satu detail gabungan
// "Unrecognized key(s): ..." urutan kunci persis input JSON
// (map Go kehilangan urutan, jadi baca ulang kunci tingkat
// atas dari body mentah).
func unrecognizedKeys21(obj map[string]any, allowed map[string]bool, body []byte) []validationDetail {
	var unknown []string
	seen := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err == nil {
		if delim, isDelim := tok.(json.Delim); isDelim && delim == '{' {
			for dec.More() {
				ktok, err := dec.Token()
				if err != nil {
					break
				}
				key, _ := ktok.(string)
				var skip json.RawMessage
				if err := dec.Decode(&skip); err != nil {
					break
				}
				if !allowed[key] && !seen[key] {
					seen[key] = true
					unknown = append(unknown, strconv.Quote(key))
				}
			}
		}
	}
	if len(unknown) == 0 {
		// Cadangan bila body tak terbaca urutannya.
		for k := range obj {
			if !allowed[k] {
				unknown = append(unknown, strconv.Quote(k))
			}
		}
		sort.Strings(unknown)
	}
	if len(unknown) == 0 {
		return nil
	}
	noun := "key"
	if len(unknown) > 1 {
		noun = "keys"
	}
	return []validationDetail{{"", "Unrecognized " + noun + ": " +
		strings.Join(unknown, ", ")}}
}

// --- sanitizeHost + normalisasi (device-connection.ts +
// routers.service.ts persis) ---

type hostURL21 struct {
	scheme   string // http|https
	hostname string // bentuk url.hostname JS: IPv6 berkurung, lowercase
	port     int    // 0 = tidak ada (port bawaan skema dibuang JS)
}

func (u hostURL21) impliesTLS() bool {
	return u.scheme == "https" || u.port == 443 || u.port == 8443
}

var (
	scheme21Re  = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
	http21Re    = regexp.MustCompile(`(?i)^https?://`)
	jsSpace21Re = regexp.MustCompile(`[\s\x{00A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}]`)
)

// sanitizeHost21 meniru sanitizeHost legacy + normalisasi
// WHATWG URL yang relevan: hostname lowercase, IPv4 bentuk
// aneh (hex/octal/1-3 bagian) dinormalisasi dotted, IPv6
// dikompres berkurung, port bawaan skema dibuang, persen
// hostname didekode. Hostname Unicode tidak di-punycode
// (deviasi tercatat Q; resolver tetap menangani UTF-8).
func sanitizeHost21(raw string, port *int) (hostURL21, error) {
	input := fase1.JSTrim(raw)
	if input == "" {
		return hostURL21{}, &invalidHostError{"Host wajib diisi."}
	}
	if jsSpace21Re.MatchString(input) {
		return hostURL21{}, &invalidHostError{"Host tidak boleh memuat spasi."}
	}
	if scheme21Re.MatchString(input) && !http21Re.MatchString(input) {
		return hostURL21{}, &invalidHostError{"Protokol host harus http atau https."}
	}
	withScheme := input
	if !http21Re.MatchString(input) {
		withScheme = "http://" + input
	}
	u, err := url.Parse(withScheme)
	if err != nil || u.Host == "" {
		return hostURL21{}, &invalidHostError{"Format host tidak valid."}
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); u.User.Username() != "" || hasPassword {
			return hostURL21{}, &invalidHostError{"Host tidak boleh memuat username/password."}
		}
	}
	if !jsPathIsRoot21(u.EscapedPath()) || u.RawQuery != "" || u.Fragment != "" {
		return hostURL21{}, &invalidHostError{"Host tidak boleh memuat path."}
	}
	scheme := strings.ToLower(u.Scheme)
	hostname, err := normalizeHostname21(u.Hostname())
	if err != nil {
		return hostURL21{}, &invalidHostError{"Format host tidak valid."}
	}
	urlPort := 0
	if u.Port() != "" {
		n, perr := strconv.Atoi(u.Port())
		if perr != nil || n > 65535 {
			// new URL() legacy melempar port >65535.
			return hostURL21{}, &invalidHostError{"Format host tidak valid."}
		}
		if n == 0 {
			return hostURL21{}, &invalidHostError{"Port tidak valid."}
		}
		urlPort = n
	}
	// Port bawaan skema dibuang WHATWG URL.
	if (scheme == "http" && urlPort == 80) || (scheme == "https" && urlPort == 443) {
		urlPort = 0
	}
	if port != nil {
		if *port < 1 || *port > 65535 {
			return hostURL21{}, &invalidHostError{"Port tidak valid."}
		}
		if urlPort == 0 {
			urlPort = *port
		}
	}
	return hostURL21{scheme: scheme, hostname: hostname, port: urlPort}, nil
}

// jsPathIsRoot21: pathname sesudah normalisasi dot-segment
// WHATWG adalah "/" atau "".
func jsPathIsRoot21(escaped string) bool {
	if escaped == "" || escaped == "/" {
		return true
	}
	depth := 0
	for _, seg := range strings.Split(escaped, "/") {
		low := strings.ToLower(seg)
		switch low {
		case "", ".", "%2e":
		case "..", ".%2e", "%2e.", "%2e%2e":
			if depth > 0 {
				depth--
			}
		default:
			depth++
		}
	}
	return depth == 0
}

func normalizeHostname21(host string) (string, error) {
	if strings.Contains(host, ":") {
		// IPv6: JS menolak zone id, mengompres, berkurung.
		if strings.Contains(host, "%") {
			return "", errors.New("zone")
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.To4() != nil {
			return "", errors.New("ipv6")
		}
		return "[" + ip.String() + "]", nil
	}
	if strings.Contains(host, "%") {
		decoded, err := url.PathUnescape(host)
		if err != nil {
			return "", err
		}
		host = decoded
	}
	if strings.ContainsAny(host, "\x00#/:<>?@[\\]^|") ||
		strings.ContainsFunc(host, func(r rune) bool {
			return unicode.IsControl(r) || unicode.IsSpace(r)
		}) {
		return "", errors.New("forbidden")
	}
	host = strings.ToLower(host)
	if ip, isNum, err := parseWHATWGIPv4(host); err != nil {
		return "", err
	} else if isNum {
		return ip, nil
	}
	return host, nil
}

// parseWHATWGIPv4: host berakhiran bagian numerik wajib
// IPv4 sah 1-4 bagian radix desimal/octal(0)/hex(0x),
// rentang persis spesifikasi; selain itu bukan IPv4.
func parseWHATWGIPv4(host string) (string, bool, error) {
	parts := strings.Split(host, ".")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return "", false, nil
	}
	last := parts[len(parts)-1]
	if last == "" {
		return "", false, nil
	}
	if _, ok := parseIPv4Part21(last); !ok {
		// Berakhiran angka desimal murni tetapi tak terparse
		// (mis. overflow) tetap kegagalan WHATWG.
		if isAllDigits21(last) {
			return "", true, errors.New("ipv4")
		}
		return "", false, nil
	}
	if len(parts) > 4 {
		return "", true, errors.New("ipv4")
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, ok := parseIPv4Part21(p)
		if !ok {
			return "", true, errors.New("ipv4")
		}
		nums[i] = n
	}
	for _, n := range nums[:len(nums)-1] {
		if n > 255 {
			return "", true, errors.New("ipv4")
		}
	}
	lastMax := uint64(1) << (8 * (5 - len(nums)))
	if nums[len(nums)-1] >= lastMax {
		return "", true, errors.New("ipv4")
	}
	addr := nums[len(nums)-1]
	for i, n := range nums[:len(nums)-1] {
		addr += n << (8 * (3 - i))
	}
	return net.IPv4(byte(addr>>24), byte(addr>>16),
		byte(addr>>8), byte(addr)).String(), true, nil
}

func parseIPv4Part21(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	radix := 10
	digits := s
	if len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X") {
		radix, digits = 16, s[2:]
		if digits == "" {
			return 0, true
		}
	} else if len(s) >= 2 && s[0] == '0' {
		radix, digits = 8, s[1:]
		if digits == "" {
			return 0, true
		}
	}
	n, err := strconv.ParseUint(digits, radix, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func isAllDigits21(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// storedRouterHost21 persis storedRouterHost legacy.
func storedRouterHost21(u hostURL21, useSsl bool) (string, error) {
	port := u.port
	if port == 0 {
		if useSsl {
			port = 443
		} else {
			port = 80
		}
	}
	bare := u.hostname
	if useSsl {
		if port == 443 || port == 8443 {
			return fmt.Sprintf("%s:%d", bare, port), nil
		}
		return fmt.Sprintf("https://%s:%d", bare, port), nil
	}
	if port == 443 || port == 8443 {
		return "", &invalidHostError{fmt.Sprintf(
			"Port %d dipakai untuk HTTPS. Centang HTTPS, atau pakai port layanan www (mis. 80).", port)}
	}
	if port == 80 {
		return bare, nil
	}
	return fmt.Sprintf("%s:%d", bare, port), nil
}

type normalizedRouter21 struct {
	host     string
	protocol string
	useSsl   bool
	port     int // 0 = undefined legacy
}

// normalizeRouter21: sanitize -> protocolFor -> useSsl ->
// normalizeApi/RestUrl -> storedRouterHost. existingProtocol
// hanya PATCH (protokol target input ?? existing).
func normalizeRouter21(rawHost string, portField *int, protocolIn, useSslIn any, existingProtocol string) (normalizedRouter21, error) {
	u, err := sanitizeHost21(rawHost, portField)
	if err != nil {
		return normalizedRouter21{}, err
	}
	protocol, _ := protocolIn.(*string)
	var proto string
	switch {
	case protocol != nil:
		proto = *protocol
	case existingProtocol != "":
		proto = existingProtocol
	case u.port == 8728 || u.port == 8729:
		proto = "api"
	default:
		proto = "rest"
	}
	useSslPtr, _ := useSslIn.(*bool)
	useSsl := u.impliesTLS()
	if useSslPtr != nil {
		useSsl = *useSslPtr
	}
	if proto == "api" {
		if u.port == 0 || u.port == 80 || u.port == 443 || u.port == 8443 {
			if useSsl || u.port == 443 || u.port == 8443 {
				u.port = 8729
			} else {
				u.port = 8728
			}
		}
	} else {
		if u.port == 8728 {
			u.port = 0
		} else if u.port == 8729 {
			u.port = 443
			useSsl = true
		}
	}
	host, err := storedRouterHost21(u, useSsl)
	if err != nil {
		return normalizedRouter21{}, err
	}
	return normalizedRouter21{host: host, protocol: proto,
		useSsl: useSsl, port: u.port}, nil
}

func routerPublic21JSON(r *store.RouterPublic) *store.Obj {
	return store.NewObj().
		Set("id", r.ID).Set("name", r.Name).Set("host", r.Host).
		Set("username", r.Username).Set("protocol", r.Protocol).
		Set("status", r.Status).
		Set("lastSeenAt", isoPtrTime(r.LastSeenAt)).
		Set("createdAt", isoTime(r.CreatedAt))
}

// --- preflight + simulator (assertReachable legacy) ---

func (api *batch21API) simulatorProductionBlocked() bool {
	env := api.env
	prod := env("NODE_ENV") == "production" ||
		env("DASHBOARD_DATA") == "live" || env("DATA_MODE") == "nyata"
	if !prod {
		return false
	}
	known := func(raw string) (string, bool) {
		switch strings.ToLower(fase1.JSTrim(raw)) {
		case "real", "live", "nyata":
			return "real", true
		case "simulator", "demo", "dummy":
			return "simulator", true
		}
		return "", false
	}
	for _, key := range []string{"MIKROTIK_MODE", "DEVICE_MODE",
		"DASHBOARD_DATA", "DATA_MODE"} {
		if mode, ok := known(env(key)); ok {
			return mode == "simulator"
		}
	}
	return true // bawaan resolveDeviceMode simulator
}

// assertReachable21: gagal uji = (code,msg) untuk 400;
// simulator produksi = err generik untuk 500.
func (api *batch21API) assertReachable21(ctx context.Context, host string, port int, protocol string, useSsl bool, username, password string, mode *string) (string, string, error) {
	resolved := "real"
	if mode != nil {
		resolved = *mode
	} else if api.env("DASHBOARD_DATA") == "demo" {
		resolved = "simulator"
	}
	if resolved == "simulator" {
		if api.simulatorProductionBlocked() {
			return "", "", errors.New("simulator di produksi")
		}
		var portPtr *int
		if port != 0 {
			portPtr = &port
		}
		u, err := sanitizeHost21(host, portPtr)
		if err != nil {
			return "INVALID_HOST", err.Error(), nil
		}
		last := u.hostname
		if i := strings.LastIndex(last, "."); i >= 0 {
			last = last[i+1:]
		}
		switch last {
		case "0":
			return "TIMEOUT",
				"Koneksi ke router lambat atau terputus (timeout).", nil
		case "255":
			return "AUTH_FAILED",
				"router menolak login (HTTP 401): periksa username dan password.", nil
		}
		return "", "", nil
	}
	res := api.probe21(ctx, host, port, protocol, useSsl, username, password)
	if !res.OK {
		return res.Code, res.Message, nil
	}
	return "", "", nil
}

// probe21: probeRouterApi legacy di atas Preflighter
// in-process; WRONG_PORT ditolak seketika. Resolusi +
// blokir + dial IP pinned SEKALI di dalam Preflighter
// (probe21 sengaja tidak ResolveOnce terpisah: dua
// resolusi = celah rebinding). Hasil diredaksi lagi di
// sini (password + Basic b64) agar pesan trap router yang
// menggemakan kredensial tidak bocor ke respons CRUD/
// verify, termasuk password tersimpan pada PATCH validate.
func (api *batch21API) probe21(ctx context.Context, host string, port int, protocol string, useSsl bool, username, password string) routerproxy.PreflightResult {
	if protocol == "rest" && (port == 8728 || port == 8729) {
		return routerproxy.PreflightResult{OK: false, Code: "WRONG_PORT",
			Message: fmt.Sprintf("Port %d adalah API biner, bukan REST. Aktifkan layanan www (80) atau www-ssl (443), atau pilih protokol Binary API.", port)}
	}
	res := api.preflight(ctx, routerproxy.PreflightInput{
		Host: host, Port: port, Protocol: protocol, UseSsl: useSsl,
		Username: username, Password: password,
	})
	res.Message = deviceprobe.RedactSecrets(res.Message, username, password)
	res.Endpoint = deviceprobe.RedactSecrets(res.Endpoint, username, password)
	return res
}

// bareHostname21 mengupas skema/port/kurung dari bentuk
// host tersimpan atau hostname polos.
func bareHostname21(host string) string {
	h := fase1.JSTrim(host)
	if i := strings.Index(h, "://"); i >= 0 {
		h = h[i+3:]
	}
	h = strings.TrimSuffix(h, "/")
	if strings.HasPrefix(h, "[") {
		if i := strings.Index(h, "]"); i >= 0 {
			return h[1:i]
		}
		return strings.Trim(h, "[]")
	}
	if name, _, err := net.SplitHostPort(h); err == nil {
		return name
	}
	return h
}

// --- CRUD routers ---

func (api *batch21API) routerCreate(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers"
	raw, body, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	input, details := parseRouterInput21(raw, false, body)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	norm, err := normalizeRouter21(*input.host, input.port,
		input.protocol, input.useSsl, "")
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST", err.Error())
		return
	}
	owner, err := api.store.RouterHostOwner21(ctx, norm.host)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if owner != "" {
		writeFase1Error(w, 409, "DUPLICATE_HOST",
			"Router dengan host ini sudah terdaftar.")
		return
	}
	validate := input.validateConnection == nil || *input.validateConnection
	if validate {
		code, msg, err := api.assertReachable21(ctx, norm.host,
			norm.port, norm.protocol, norm.useSsl,
			*input.username, *input.password, input.mode)
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		if code != "" {
			writeFase1Error(w, 400, code, msg)
			return
		}
	}
	enc, err := collector.EncryptCredential(*input.password, api.secretA21())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	var lastSeen *time.Time
	if validate {
		now := api.now()
		lastSeen = &now
	}
	router, err := api.store.CreateRouter21(ctx, *input.name, norm.host,
		*input.username, enc, norm.protocol, lastSeen)
	if err != nil || router == nil {
		if err == nil {
			err = errors.New("insert router kosong")
		}
		api.internal500(w, template, err)
		return
	}
	location := "/api/routers/" + router.ID
	AnnotateAudit(r.Context(), location, nil)
	w.Header().Set("Location", location)
	writeFase1JSON(w, 201, store.NewObj().
		Set("data", routerPublic21JSON(router)))
}

func (api *batch21API) routerUpdate(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/{id}"
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	raw, body, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	input, details := parseRouterInput21(raw, true, body)
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	existing, err := api.store.RouterExisting21(ctx, id)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if existing == nil {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	var up store.RouterUpdate21
	if input.name != nil {
		up.Name = input.name
	}
	if input.status != nil {
		up.Status = input.status
	}
	if input.username != nil {
		up.Username = input.username
	}
	targetHost := existing.Host
	targetProtocol := existing.Protocol
	if input.protocol != nil {
		targetProtocol = *input.protocol
	}
	targetPort := 0
	targetUseSsl := false
	if input.host != nil || input.protocol != nil ||
		input.port != nil || input.useSsl != nil {
		rawHost := existing.Host
		if input.host != nil {
			rawHost = *input.host
		}
		norm, err := normalizeRouter21(rawHost, input.port,
			input.protocol, input.useSsl, existing.Protocol)
		if err != nil {
			writeFase1Error(w, 422, "INVALID_HOST", err.Error())
			return
		}
		targetHost, targetProtocol = norm.host, norm.protocol
		targetPort, targetUseSsl = norm.port, norm.useSsl
		if targetHost != existing.Host {
			owner, err := api.store.RouterHostOwner21(ctx, targetHost)
			if err != nil {
				api.internal500(w, template, err)
				return
			}
			if owner != "" && owner != id {
				writeFase1Error(w, 409, "DUPLICATE_HOST",
					"Router dengan host ini sudah terdaftar.")
				return
			}
		}
		up.Host = &targetHost
		up.Protocol = &targetProtocol
	}
	// Dekripsi selalu, apa pun isi PATCH (persis legacy).
	targetPassword, err := collector.DecryptCredential(
		existing.PasswordEnc, api.secretA21())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if input.password != nil {
		targetPassword = *input.password
		enc, err := collector.EncryptCredential(*input.password, api.secretA21())
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		up.PasswordEnc = &enc
	}
	targetUsername := existing.Username
	if input.username != nil {
		targetUsername = *input.username
	}
	if input.validateConnection != nil && *input.validateConnection {
		code, msg, err := api.assertReachable21(ctx, targetHost,
			targetPort, targetProtocol, targetUseSsl,
			targetUsername, targetPassword, input.mode)
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		if code != "" {
			writeFase1Error(w, 400, code, msg)
			return
		}
		now := api.now()
		up.LastSeenAt = &now
	}
	if up.Name == nil && up.Host == nil && up.Username == nil &&
		up.PasswordEnc == nil && up.Protocol == nil &&
		up.Status == nil && up.LastSeenAt == nil {
		// Legacy: updates={} -> db.update().set({}) melempar
		// "No values to set" (drizzle) -> 500 generik, sesudah
		// dekripsi selalu di atas. Berlaku PATCH {} / hanya
		// mode / hanya validateConnection:false; validate
		// true mengisi lastSeenAt sehingga tidak kosong.
		api.internal500(w, template, errors.New("No values to set"))
		return
	}
	updated, err := api.store.UpdateRouter21(ctx, id, up)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	AnnotateAudit(r.Context(), r.URL.RequestURI(), nil)
	if updated == nil {
		// Balapan hapus: legacy {data:undefined} -> {}.
		writeFase1JSON(w, 200, store.NewObj())
		return
	}
	writeFase1JSON(w, 200, store.NewObj().
		Set("data", routerPublic21JSON(updated)))
}

func (api *batch21API) routerDelete(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/{id}"
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	// Body diabaikan legacy; cap Go-direct pola Batch 20
	// (proxy membuang body DELETE sebelum ke Go).
	if r.Body != nil {
		_, tooLarge, err := readCappedBody(r, batch21BodyCap)
		if err != nil {
			api.internal500(w, template, err)
			return
		}
		if tooLarge {
			writeFase1Error(w, http.StatusRequestEntityTooLarge,
				"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
			return
		}
	}
	force := r.URL.Query().Get("force") == "true"
	ctx, cancel := ctxTimeout(r, 25*time.Second)
	defer cancel()
	usage, inUse, deleted, err := api.store.DeleteRouter21(ctx, id, force)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if inUse {
		writeFase1Error(w, 409, "ROUTER_IN_USE", fmt.Sprintf(
			"Router masih dipakai: %d pelanggan, %d alert, %d log jaringan.",
			usage.Pelanggan, usage.Alert, usage.LogJaringan))
		return
	}
	if !deleted {
		writeFase1Error(w, 404, "ROUTER_NOT_FOUND", "Router tidak ditemukan.")
		return
	}
	AnnotateAudit(r.Context(), r.URL.RequestURI(), nil)
	writeFase1JSON(w, 200, store.NewObj().
		Set("ok", true).
		Set("data", store.NewObj().
			Set("ok", true).Set("id", id).
			Set("removed", store.NewObj().
				Set("pelanggan", usage.Pelanggan).
				Set("alert", usage.Alert).
				Set("logJaringan", usage.LogJaringan))))
}

// --- validasi non-strict (safeParse, pesan tetap) ---

// parseHostPort21: skema source-ip/prepare tidak strict;
// hostTrim membedakan keduanya persis legacy.
func parseHostPort21(raw any, hostTrim bool) (string, *int, bool) {
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return "", nil, false
	}
	hostRaw, present := obj["host"].(string)
	if !present {
		return "", nil, false
	}
	host := hostRaw
	if hostTrim {
		host = fase1.JSTrim(host)
	}
	if fase1.JSStringLength(host) < 1 || fase1.JSStringLength(host) > 255 {
		return "", nil, false
	}
	var port *int
	if v, present := obj["port"]; present {
		f, isNum := v.(float64)
		if !isNum || f != math.Trunc(f) || f < 1 || f > 65535 {
			return "", nil, false
		}
		n := int(f)
		port = &n
	}
	return host, port, true
}

// --- egress: source-ip / prepare / tebakan failure ---

func (api *batch21API) isInContainer() bool {
	if api.inContainer != nil {
		return *api.inContainer
	}
	for _, p := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// resolve21: ResolveOnce + blokir; galat apa pun = nil
// (pemanggil memetakan ke null/open:false persis legacy
// menelan galat jaringan).
func (api *batch21API) resolve21(ctx context.Context, hostname string) net.IP {
	ip, err := deviceprobe.ResolveOnce(ctx, bareHostname21(hostname), api.lookup)
	if err != nil {
		return nil
	}
	return ip
}

func (api *batch21API) dialIP21(ctx context.Context, ip net.IP, port int) (net.Conn, error) {
	if api.dialTCP != nil {
		return api.dialTCP(ctx, ip, port)
	}
	d := net.Dialer{}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
}

// outboundSourceIP21: TCP connect sungguhan ke IP hasil
// resolusi sekali, alamat lokal; gagal = nil. Timeout
// TOTAL termasuk DNS persis legacy net.connect +
// socket.setTimeout (prepare 2,5 detik/port, tebakan
// routerSourceIp 2 detik): satu ctx membungkus resolve+dial.
func (api *batch21API) outboundSourceIP21(ctx context.Context, hostname string, port int, timeout time.Duration) *string {
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ip := api.resolve21(dctx, hostname)
	if ip == nil {
		return nil
	}
	conn, err := api.dialIP21(dctx, ip, port)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.TCPAddr); ok && addr.IP != nil {
		s := addr.IP.String()
		return &s
	}
	return nil
}

// publicIP21Client: Proxy nil (proxy-env tidak boleh
// memindahkan egress) + redirect ditolak (DNS/redirect
// ipify tidak boleh mengarahkan GET server ke internal).
func publicIP21Client() *http.Client {
	return &http.Client{
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// publicIP21: fetch api.ipify.org timeout 3 detik persis
// legacy (tanpa cache; netsource.PublicIP ber-cache tidak
// dipakai agar paritas prepare/failure). Hanya status 200
// + hasil IPv4 persis; selain itu nil.
func (api *batch21API) publicIP21(ctx context.Context) *string {
	if api.publicIP != nil {
		return api.publicIP(ctx)
	}
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	target := api.publicIPURL
	if target == "" {
		target = "https://api.ipify.org"
	}
	req, err := http.NewRequestWithContext(rctx, http.MethodGet,
		target, nil)
	if err != nil {
		return nil
	}
	res, err := publicIP21Client().Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64))
	if err != nil {
		return nil
	}
	text := fase1.JSTrim(string(body))
	if !regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`).MatchString(text) {
		return nil
	}
	return &text
}

var privateNets21 = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"10.0.0.0/8", "172.16.0.0/12",
		"192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "fc00::/7", "fe80::/10", "::1/128"} {
		_, n, _ := net.ParseCIDR(cidr)
		nets = append(nets, n)
	}
	return nets
}()

func isPrivateHost21(host string) bool {
	ip := net.ParseIP(bareHostname21(host))
	if ip == nil {
		return false
	}
	for _, n := range privateNets21 {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// routerSourceIp21 persis outbound-source-ip.ts
// routerSourceIp + pickRouterSourceIp, ditambah blokir
// metadata (resolve21 menelan jadi nil). Batas total
// persis legacy: lokal 2 detik + publik 3 detik paralel
// (termasuk DNS) sehingga tebakan failure/inspect maks
// 3 detik, bukan ctx handler 85 detik.
func (api *batch21API) routerSourceIp21(ctx context.Context, host string, port int) *string {
	inContainer := api.isInContainer()
	isPublic := !isPrivateHost21(host)
	var local, pub *string
	var wg sync.WaitGroup
	if !inContainer {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local = api.outboundSourceIP21(ctx, host, port, 2*time.Second)
		}()
	}
	if isPublic {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pub = api.publicIP21(ctx)
		}()
	}
	wg.Wait()
	if isPublic {
		if pub != nil {
			return pub
		}
		if inContainer {
			return nil
		}
		return local
	}
	if inContainer {
		return nil
	}
	return local
}

// sourceIpFor21: UDP connect tanpa paket ke IP hasil
// resolusi sekali; timeout TOTAL 1500ms termasuk DNS
// persis legacy sourceIpFor (timer membungkus connect
// yang me-resolve), galat = nil.
func (api *batch21API) sourceIpFor21(ctx context.Context, host string, port int) *string {
	if api.sourceUDP != nil {
		return api.sourceUDP(ctx, host, port)
	}
	dctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	ip := api.resolve21(dctx, host)
	if ip == nil {
		return nil
	}
	network := "udp4"
	if ip.To4() == nil {
		network = "udp6"
	}
	d := net.Dialer{}
	conn, err := d.DialContext(dctx, network,
		net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err != nil {
		return nil
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		s := addr.IP.String()
		return &s
	}
	return nil
}

func (api *batch21API) routerSourceIP(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/source-ip"
	raw, _, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	host, port, valid := parseHostPort21(raw, true)
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Isi host dengan benar.")
		return
	}
	u, err := sanitizeHost21(host, port)
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST", err.Error())
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	hostname := bareHostname21(u.hostname)
	effPort := u.port
	if effPort == 0 {
		effPort = 80
	}
	var sourceIp any
	if s := api.sourceIpFor21(ctx, hostname, effPort); s != nil {
		sourceIp = *s
	}
	writeFase1JSON(w, 200, store.NewObj().
		Set("success", true).
		Set("data", store.NewObj().
			Set("host", hostname).Set("port", effPort).
			Set("sourceIp", sourceIp)))
}

func (api *batch21API) bootstrapPrepare(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/bootstrap/prepare"
	raw, _, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	host, port, valid := parseHostPort21(raw, false)
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Check the supplied fields.")
		return
	}
	u, err := sanitizeHost21(host, port)
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST", err.Error())
		return
	}
	ctx, cancel := ctxTimeout(r, 10*time.Second)
	defer cancel()
	candidates := []int{}
	seen := map[int]bool{}
	first := 0
	if port != nil {
		first = *port
	} else if u.port != 0 {
		first = u.port
	}
	for _, p := range []int{first, 8728, 8729} {
		if p != 0 && !seen[p] {
			seen[p] = true
			candidates = append(candidates, p)
		}
	}
	locals := make([]*string, len(candidates))
	var pub *string
	var wg sync.WaitGroup
	for i, p := range candidates {
		wg.Add(1)
		go func(i, p int) {
			defer wg.Done()
			locals[i] = api.outboundSourceIP21(ctx, u.hostname, p,
				2500*time.Millisecond)
		}(i, p)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		pub = api.publicIP21(ctx)
	}()
	wg.Wait()
	inContainer := api.isInContainer()
	ports := []any{}
	for i, p := range candidates {
		var localIp any
		if !inContainer && locals[i] != nil {
			localIp = *locals[i]
		}
		ports = append(ports, store.NewObj().
			Set("port", p).Set("open", locals[i] != nil).
			Set("localIp", localIp))
	}
	var publicIp any
	if pub != nil {
		publicIp = *pub
	}
	writeFase1JSON(w, 200, store.NewObj().
		Set("success", true).
		Set("data", store.NewObj().
			Set("ports", ports).Set("publicIp", publicIp).
			Set("inContainer", inContainer)))
}

// --- bootstrap: connection + klien API biner ---

type connInput21 struct {
	host     string
	port     *int
	tls      bool
	username string
	password string
}

// parseConnection21: connectionSchema tidak strict, tanpa
// trim semua field.
func parseConnection21(raw any) (connInput21, bool) {
	var out connInput21
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return out, false
	}
	str := func(field string, min, max int) (string, bool) {
		s, ok := obj[field].(string)
		if !ok || fase1.JSStringLength(s) < min ||
			fase1.JSStringLength(s) > max {
			return "", false
		}
		return s, true
	}
	var ok bool
	if out.host, ok = str("host", 1, 255); !ok {
		return out, false
	}
	if v, present := obj["port"]; present {
		f, isNum := v.(float64)
		if !isNum || f != math.Trunc(f) || f < 1 || f > 65535 {
			return out, false
		}
		n := int(f)
		out.port = &n
	}
	if v, present := obj["tls"]; present {
		b, isBool := v.(bool)
		if !isBool {
			return out, false
		}
		out.tls = b
	}
	if out.username, ok = str("username", 1, 128); !ok {
		return out, false
	}
	if out.password, ok = str("password", 1, 256); !ok {
		return out, false
	}
	return out, true
}

type rosConn21 struct {
	host     string // bentuk url.hostname JS (IPv6 berkurung)
	port     int
	tls      bool
	username string
	password string
}

// toConn21 persis _shared.ts: skema host diabaikan, TLS
// hanya field tls, port akhir port URL atau 8729/8728.
func toConn21(c connInput21) (rosConn21, error) {
	u, err := sanitizeHost21(c.host, c.port)
	if err != nil {
		return rosConn21{}, err
	}
	port := u.port
	if port == 0 {
		if c.tls {
			port = 8729
		} else {
			port = 8728
		}
	}
	return rosConn21{host: u.hostname, port: port, tls: c.tls,
		username: c.username, password: c.password}, nil
}

type rosError21 struct {
	code string
	msg  string
}

func (e *rosError21) Error() string { return e.msg }

// rosSession21 port api-client.ts: satu soket, login v7,
// timeout total 8 detik, TLS rejectUnauthorized false,
// dial IP hasil resolusi sekali (blokir metadata).
type rosSession21 struct {
	conn   net.Conn
	reader *bufio.Reader
	tag    int
}

func (api *batch21API) withRouterOS21(ctx context.Context, conn rosConn21,
	fn func(run func(words []string) ([]map[string]string, error)) error) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ip, err := deviceprobe.ResolveOnce(ctx, bareHostname21(conn.host), api.lookup)
	if err != nil {
		if errors.Is(err, deviceprobe.ErrBlockedIP) {
			return &rosError21{"NETWORK_ERROR",
				"Alamat link-local/metadata cloud tidak diizinkan."}
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return &rosError21{"NETWORK_ERROR",
				"Nama host router tidak ditemukan."}
		}
		return &rosError21{"NETWORK_ERROR", "Router tidak terjangkau dari server."}
	}
	rawConn, err := api.dialIP21(ctx, ip, conn.port)
	if err != nil {
		return mapRosDialError21(ctx, err)
	}
	netConn := rawConn
	if conn.tls {
		tlsConn := tls.Client(rawConn, &tls.Config{
			InsecureSkipVerify: true, // persis legacy Q1
			ServerName:         bareHostname21(conn.host),
			MinVersion:         tls.VersionTLS12,
		})
		if deadline, ok := ctx.Deadline(); ok {
			_ = tlsConn.SetDeadline(deadline)
		}
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			rawConn.Close()
			if ctx.Err() != nil {
				return &rosError21{"TIMEOUT", "Router tidak menjawab (timeout)."}
			}
			return &rosError21{"TLS_ERROR", err.Error()}
		}
		netConn = tlsConn
	}
	defer netConn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = netConn.SetDeadline(deadline)
	}
	sess := &rosSession21{conn: netConn,
		reader: bufio.NewReaderSize(netConn, 64<<10)}
	run := func(words []string) ([]map[string]string, error) {
		return sess.run(ctx, words)
	}
	if _, err := run([]string{"/login",
		"=name=" + conn.username, "=password=" + conn.password}); err != nil {
		var rosErr *rosError21
		if errors.As(err, &rosErr) && rosErr.code == "TRAP" {
			return &rosError21{"AUTH_FAILED", rosErr.msg}
		}
		return err
	}
	return fn(run)
}

func mapRosDialError21(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &rosError21{"TIMEOUT", "Router tidak menjawab (timeout)."}
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return &rosError21{"CONNECTION_REFUSED", "Koneksi ditolak router."}
	case errors.Is(err, syscall.ECONNRESET):
		return &rosError21{"CONNECTION_RESET",
			"Router memutus koneksi API (ECONNRESET)."}
	case errors.Is(err, syscall.EPIPE):
		return &rosError21{"CONNECTION_RESET",
			"Router memutus koneksi API (EPIPE)."}
	case errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETUNREACH):
		return &rosError21{"NETWORK_ERROR",
			"Router tidak terjangkau dari server."}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &rosError21{"TIMEOUT", "Waktu koneksi habis."}
	}
	return &rosError21{"NETWORK_ERROR", err.Error()}
}

func encodeRosSentence21(words []string) ([]byte, error) {
	var buf []byte
	for _, w := range words {
		if w == "" {
			return nil, &rosError21{"PROTOCOL",
				"Kata kosong tidak valid (terminator kalimat)."}
		}
		b := []byte(w)
		switch n := len(b); {
		case n < 0x80:
			buf = append(buf, byte(n))
		case n < 0x4000:
			buf = append(buf, byte(n>>8)|0x80, byte(n))
		case n < 0x200000:
			buf = append(buf, byte(n>>16)|0xc0, byte(n>>8), byte(n))
		case n < 0x10000000:
			buf = append(buf, byte(n>>24)|0xe0, byte(n>>16),
				byte(n>>8), byte(n))
		default:
			return nil, &rosError21{"PROTOCOL", "Kata terlalu panjang."}
		}
		buf = append(buf, b...)
	}
	return append(buf, 0), nil
}

func (s *rosSession21) readSentence(ctx context.Context) ([]string, error) {
	var words []string
	total := 0
	for {
		b0, err := s.reader.ReadByte()
		if err != nil {
			return nil, err
		}
		var length, hdr int
		switch {
		case b0 < 0x80:
			length, hdr = int(b0), 1
		case b0 < 0xc0:
			hdr = 2
			b, err := s.reader.ReadByte()
			if err != nil {
				return nil, err
			}
			length = (int(b0&0x3f) << 8) | int(b)
		case b0 < 0xe0:
			hdr = 3
			rest := make([]byte, 2)
			if _, err := io.ReadFull(s.reader, rest); err != nil {
				return nil, err
			}
			length = (int(b0&0x1f) << 16) | int(rest[0])<<8 | int(rest[1])
		case b0 < 0xf0:
			hdr = 4
			rest := make([]byte, 3)
			if _, err := io.ReadFull(s.reader, rest); err != nil {
				return nil, err
			}
			length = (int(b0&0x0f) << 24) | int(rest[0])<<16 |
				int(rest[1])<<8 | int(rest[2])
		default:
			return nil, &rosError21{"PROTOCOL",
				"Panjang kata tidak didukung."}
		}
		_ = hdr
		if length == 0 && hdr == 1 {
			return words, nil
		}
		total += length
		if total > 16<<20 {
			// Cap memori deviasi aman; legacy tanpa cap
			// sampai timeout 8 detik.
			return nil, &rosError21{"PROTOCOL",
				"Jawaban router terlalu besar."}
		}
		word := make([]byte, length)
		if _, err := io.ReadFull(s.reader, word); err != nil {
			return nil, err
		}
		words = append(words, string(word))
	}
}

func (s *rosSession21) run(ctx context.Context, words []string) ([]map[string]string, error) {
	s.tag++
	sentence, err := encodeRosSentence21(
		append(append([]string{}, words...),
			".tag="+strconv.Itoa(s.tag)))
	if err != nil {
		return nil, err
	}
	if _, err := s.conn.Write(sentence); err != nil {
		return nil, mapRosIOError21(ctx, err)
	}
	var rows []map[string]string
	var trap *string
	for {
		reply, err := s.readSentence(ctx)
		if err != nil {
			var rosErr *rosError21
			if errors.As(err, &rosErr) {
				return nil, rosErr
			}
			if trap != nil {
				return nil, &rosError21{"TRAP", *trap}
			}
			return nil, mapRosIOError21(ctx, err)
		}
		if len(reply) == 0 {
			continue
		}
		attrs := map[string]string{}
		for _, w := range reply[1:] {
			if strings.HasPrefix(w, "=") {
				if k, v, ok := strings.Cut(w[1:], "="); ok {
					attrs[k] = v
				}
			}
		}
		switch reply[0] {
		case "!re":
			rows = append(rows, attrs)
		case "!trap":
			msg := attrs["message"]
			trap = &msg
		case "!done":
			if trap != nil {
				return nil, &rosError21{"TRAP", *trap}
			}
			return rows, nil
		case "!fatal":
			msg := strings.Join(reply[1:], " ")
			if msg == "" {
				msg = "fatal"
			}
			return nil, &rosError21{"PROTOCOL", msg}
		}
	}
}

func mapRosIOError21(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &rosError21{"TIMEOUT", "Router tidak menjawab (timeout)."}
	}
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return &rosError21{"CONNECTION_RESET",
			"Router memutus koneksi API (koneksi ditutup router)."}
	case errors.Is(err, syscall.ECONNRESET):
		return &rosError21{"CONNECTION_RESET",
			"Router memutus koneksi API (ECONNRESET)."}
	case errors.Is(err, syscall.EPIPE):
		return &rosError21{"CONNECTION_RESET",
			"Router memutus koneksi API (EPIPE)."}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &rosError21{"CONNECTION_REFUSED", "Koneksi ditolak router."}
	case errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETUNREACH):
		return &rosError21{"NETWORK_ERROR",
			"Router tidak terjangkau dari server."}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &rosError21{"TIMEOUT", "Router tidak menjawab (timeout)."}
	}
	msg := err.Error()
	if regexp.MustCompile(`(?i)tls|ssl|certificate|handshake`).MatchString(msg) {
		return &rosError21{"TLS_ERROR", msg}
	}
	return &rosError21{"NETWORK_ERROR", msg}
}

// failure21 persis _shared.ts failure(): ok:false 200,
// redaksi, konteks AUTH/TRAP, Tujuan + sourceIp jaringan.
func (api *batch21API) failure21(ctx context.Context, err error, c connInput21, conn rosConn21) *store.Obj {
	var rosErr *rosError21
	if !errors.As(err, &rosErr) {
		return nil
	}
	message := deviceprobe.RedactSecrets(rosErr.msg, c.username, c.password)
	if rosErr.code == "AUTH_FAILED" {
		if regexp.MustCompile(`(?i)radius`).MatchString(message) {
			message = fmt.Sprintf("Login ditolak lewat RADIUS. Pesan router: %q. Username ini tidak dicocokkan ke akun lokal; pakai akun lokal router grup full (cek /user print).", message)
		} else {
			message = "Login ditolak: " + message
		}
	} else if rosErr.code == "TRAP" &&
		regexp.MustCompile(`(?i)permission`).MatchString(message) {
		message += ". Pakai akun dari grup full."
	}
	network := rosErr.code == "NETWORK_ERROR" ||
		rosErr.code == "CONNECTION_RESET" ||
		rosErr.code == "TIMEOUT" ||
		rosErr.code == "CONNECTION_REFUSED"
	var sourceIp any
	if network {
		if s := api.routerSourceIp21(ctx, conn.host, conn.port); s != nil {
			sourceIp = *s
		}
		message = fmt.Sprintf("%s Tujuan: %s:%d.", message, conn.host, conn.port)
	}
	return store.NewObj().Set("ok", false).Set("code", rosErr.code).
		Set("message", message).Set("sourceIp", sourceIp)
}

// --- inspeksi + rencana provision (provision-plan.ts) ---

type service21 struct {
	id, name, port, address, certificate string
	disabled                             bool
	hasCertificate                       bool
}
type group21 struct {
	id, name, policy string
	hasID, hasName   bool
}
type user21 struct {
	id, name       string
	hasID, hasName bool
}
type cert21 struct {
	name             string
	trusted, invalid bool
}
type inspection21 struct {
	version, boardName string
	isV7               bool
	services           []service21
	groups             []group21
	users              []user21
	certificates       []cert21
	serverIp           *string
	serverIpSource     *string
}

func isTrue21(v string) bool { return v == "true" || v == "yes" }

func parseServices21(rows []map[string]string) []service21 {
	out := []service21{}
	for _, s := range rows {
		if isTrue21(s["dynamic"]) || isTrue21(s["connection"]) ||
			(s["name"] != "www" && s["name"] != "www-ssl") {
			continue
		}
		out = append(out, service21{
			id: s[".id"], name: s["name"], port: s["port"],
			address: s["address"], disabled: isTrue21(s["disabled"]),
			certificate:    s["certificate"],
			hasCertificate: s["certificate"] != "",
		})
	}
	return out
}

func groups21(rows []map[string]string) []group21 {
	out := []group21{}
	for _, g := range rows {
		_, hasID := g[".id"]
		_, hasName := g["name"]
		out = append(out, group21{g[".id"], g["name"], g["policy"], hasID, hasName})
	}
	return out
}

func users21(rows []map[string]string) []user21 {
	out := []user21{}
	for _, u := range rows {
		_, hasID := u[".id"]
		_, hasName := u["name"]
		out = append(out, user21{u[".id"], u["name"], hasID, hasName})
	}
	return out
}

func certs21(rows []map[string]string) []cert21 {
	out := []cert21{}
	for _, c := range rows {
		out = append(out, cert21{c["name"], isTrue21(c["trusted"]),
			isTrue21(c["invalid"])})
	}
	return out
}

func (api *batch21API) inspect21(ctx context.Context, conn rosConn21) (*inspection21, error) {
	var insp inspection21
	err := api.withRouterOS21(ctx, conn, func(run func([]string) ([]map[string]string, error)) error {
		resource, err := run([]string{"/system/resource/print"})
		if err != nil {
			return err
		}
		services, err := run([]string{"/ip/service/print"})
		if err != nil {
			return err
		}
		active, _ := run([]string{"/user/active/print"})
		groups, err := run([]string{"/user/group/print"})
		if err != nil {
			return err
		}
		users, err := run([]string{"/user/print"})
		if err != nil {
			return err
		}
		certs, err := run([]string{"/certificate/print"})
		if err != nil {
			return err
		}
		if len(resource) > 0 {
			insp.version = resource[0]["version"]
			insp.boardName = resource[0]["board-name"]
		}
		insp.isV7 = strings.HasPrefix(insp.version, "7")
		insp.services = parseServices21(services)
		insp.groups = groups21(groups)
		insp.users = users21(users)
		insp.certificates = certs21(certs)
		// serverIp dari sesi aktif kita di router; tebakan
		// sesudah sesi tertutup (di bawah), persis legacy.
		for _, row := range active {
			if row["name"] == conn.username &&
				(row["via"] == "api" || row["via"] == "api-ssl") &&
				row["address"] != "" {
				addr := row["address"]
				insp.serverIp = &addr
				src := "router"
				insp.serverIpSource = &src
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if insp.serverIp == nil {
		if guess := api.routerSourceIp21(ctx, conn.host, conn.port); guess != nil {
			insp.serverIp = guess
			src := "server"
			insp.serverIpSource = &src
		}
	}
	return &insp, nil
}

func inspectionJSON21(insp *inspection21) *store.Obj {
	services := []any{}
	for _, s := range insp.services {
		obj := store.NewObj().Set("id", s.id).Set("name", s.name).
			Set("port", s.port).Set("address", s.address).
			Set("disabled", s.disabled)
		obj.SetOpt("certificate", s.certificate, s.hasCertificate)
		services = append(services, obj)
	}
	groups := []any{}
	for _, g := range insp.groups {
		obj := store.NewObj()
		obj.SetOpt("id", g.id, g.hasID)
		obj.SetOpt("name", g.name, g.hasName)
		obj.Set("policy", g.policy)
		groups = append(groups, obj)
	}
	users := []any{}
	for _, u := range insp.users {
		obj := store.NewObj()
		obj.SetOpt("id", u.id, u.hasID)
		obj.SetOpt("name", u.name, u.hasName)
		users = append(users, obj)
	}
	certs := []any{}
	for _, c := range insp.certificates {
		certs = append(certs, store.NewObj().Set("name", c.name).
			Set("trusted", c.trusted).Set("invalid", c.invalid))
	}
	var serverIp, source any
	if insp.serverIp != nil {
		serverIp = *insp.serverIp
	}
	if insp.serverIpSource != nil {
		source = *insp.serverIpSource
	}
	return store.NewObj().Set("ok", true).
		Set("version", insp.version).Set("boardName", insp.boardName).
		Set("isV7", insp.isV7).Set("services", services).
		Set("groups", groups).Set("users", users).
		Set("certificates", certs).Set("serverIp", serverIp).
		Set("serverIpSource", source)
}

type provisionOptions21 struct {
	enableWww, enableWwwSsl bool
	wwwSslCertificate       *string
	allowedAddress          string
	restUser, restPassword  string
	restGroup               string
}

type provisionStep21 struct {
	label, display, terminal string
	words                    []string
	tolerateDenied           bool
}

const restGroupPolicy21 = "read,write,api,rest-api,test"

var restGroupRequired21 = []string{"read", "write", "api", "rest-api"}

func toTerminal21(words []string) string {
	out := []string{"/" + strings.ReplaceAll(words[0][1:], "/", " ")}
	for _, w := range words[1:] {
		m := regexp.MustCompile(`^=([^=]*)=([\s\S]*)$`).FindStringSubmatch(w)
		if m == nil {
			continue
		}
		if m[1] == ".id" {
			out = append(out, m[2])
		} else if regexp.MustCompile(`[\s"<>]`).MatchString(m[2]) {
			out = append(out, fmt.Sprintf(`%s="%s"`, m[1], m[2]))
		} else {
			out = append(out, m[1]+"="+m[2])
		}
	}
	return strings.Join(out, " ")
}

func mergeAddress21(s service21, add string) string {
	var list []string
	for _, part := range strings.Split(s.address, ",") {
		if t := fase1.JSTrim(part); t != "" {
			list = append(list, t)
		}
	}
	if len(list) == 0 {
		if s.disabled {
			return add
		}
		return ""
	}
	for _, item := range list {
		if item == add {
			return strings.Join(list, ",")
		}
	}
	return strings.Join(append(list, add), ",")
}

func buildProvisionPlan21(opts provisionOptions21, current *inspection21, bootstrapUser string) ([]provisionStep21, error) {
	if opts.restUser == bootstrapUser {
		return nil, errors.New(
			"Akun REST tidak boleh sama dengan akun admin yang dipakai masuk")
	}
	var steps []provisionStep21
	push := func(label string, words []string, secretWord, terminal string, tolerate bool) {
		shown := make([]string, len(words))
		for i, w := range words {
			if secretWord != "" && w == secretWord {
				shown[i] = "=password=<KATA-SANDI>"
			} else {
				shown[i] = w
			}
		}
		if terminal == "" {
			terminal = toTerminal21(shown)
		}
		steps = append(steps, provisionStep21{
			label: label, words: words,
			display: strings.Join(shown, " "), terminal: terminal,
			tolerateDenied: tolerate,
		})
	}
	groupExists := false
	for _, g := range current.groups {
		if g.name == opts.restGroup {
			groupExists = true
		}
	}
	if !groupExists {
		push("Buat grup "+opts.restGroup, []string{
			"/user/group/add", "=name=" + opts.restGroup,
			"=policy=" + restGroupPolicy21}, "", "", false)
	}
	pw := "=password=" + opts.restPassword
	var existingUser *user21
	for i := range current.users {
		if current.users[i].name == opts.restUser {
			existingUser = &current.users[i]
		}
	}
	if existingUser != nil {
		push("Perbarui akun "+opts.restUser, []string{
			"/user/set", "=.id=" + existingUser.id,
			"=group=" + opts.restGroup, pw}, pw,
			fmt.Sprintf(`/user set [find name=%s] group=%s password="<KATA-SANDI>"`,
				opts.restUser, opts.restGroup), true)
	} else {
		push("Buat akun "+opts.restUser, []string{
			"/user/add", "=name=" + opts.restUser,
			"=group=" + opts.restGroup, pw}, pw, "", false)
	}
	service := func(name string) (*service21, error) {
		for i := range current.services {
			if current.services[i].name == name {
				return &current.services[i], nil
			}
		}
		return nil, fmt.Errorf("Layanan %s tidak ditemukan di router", name)
	}
	if opts.enableWww {
		s, err := service("www")
		if err != nil {
			return nil, err
		}
		address := mergeAddress21(*s, opts.allowedAddress)
		push("Aktifkan www", []string{"/ip/service/set",
			"=.id=" + s.id, "=disabled=no", "=address=" + address},
			"", fmt.Sprintf("/ip service set [find name=www dynamic=no] disabled=no address=%s", address), false)
	}
	if opts.enableWwwSsl {
		certOK := false
		if opts.wwwSslCertificate != nil && *opts.wwwSslCertificate != "" {
			for _, c := range current.certificates {
				if c.name == *opts.wwwSslCertificate {
					certOK = true
				}
			}
		}
		if !certOK {
			return nil, errors.New("Sertifikat www-ssl wajib dipilih")
		}
		s, err := service("www-ssl")
		if err != nil {
			return nil, err
		}
		address := mergeAddress21(*s, opts.allowedAddress)
		push("Aktifkan www-ssl", []string{"/ip/service/set",
			"=.id=" + s.id, "=disabled=no",
			"=certificate=" + *opts.wwwSslCertificate,
			"=address=" + address}, "",
			fmt.Sprintf("/ip service set [find name=www-ssl dynamic=no] disabled=no certificate=%s address=%s",
				*opts.wwwSslCertificate, address), false)
	}
	return steps, nil
}

func provisionWarnings21(opts provisionOptions21, current *inspection21) []string {
	for _, g := range current.groups {
		if g.name != opts.restGroup {
			continue
		}
		missing := missingGroupPolicies21(g.policy)
		if len(missing) > 0 {
			return []string{fmt.Sprintf(
				"Grup %s sudah ada dan tidak diubah, tetapi belum memuat izin: %s. Tambahkan di router (mis. /user group set %s policy=%s).",
				g.name, strings.Join(missing, ", "), g.name, restGroupPolicy21)}
		}
		return []string{fmt.Sprintf(
			"Grup %s sudah ada dengan izin yang cukup; tidak diubah.", g.name)}
	}
	return []string{}
}

func missingGroupPolicies21(policy string) []string {
	have := map[string]bool{}
	for _, p := range strings.Split(policy, ",") {
		p = fase1.JSTrim(p)
		if p != "" && !strings.HasPrefix(p, "!") {
			have[p] = true
		}
	}
	missing := []string{}
	for _, req := range restGroupRequired21 {
		if !have[req] {
			missing = append(missing, req)
		}
	}
	return missing
}

func groupPolicyFix21(group, policy string) string {
	seen := map[string]bool{}
	var merged []string
	for _, p := range strings.Split(policy, ",") {
		p = fase1.JSTrim(p)
		if p != "" && !strings.HasPrefix(p, "!") && !seen[p] {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	for _, m := range missingGroupPolicies21(policy) {
		if !seen[m] {
			seen[m] = true
			merged = append(merged, m)
		}
	}
	return fmt.Sprintf("/user group set [find name=%s] policy=%s",
		group, strings.Join(merged, ","))
}

// --- bootstrap inspect/apply handlers ---

func (api *batch21API) bootstrapInspect(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/bootstrap/inspect"
	raw, _, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	connInput, valid := parseConnection21(raw)
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Check the supplied fields.")
		return
	}
	conn, err := toConn21(connInput)
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST", err.Error())
		return
	}
	ctx, cancel := ctxTimeout(r, 85*time.Second)
	defer cancel()
	insp, err := api.inspect21(ctx, conn)
	if err != nil {
		if f := api.failure21(ctx, err, connInput, conn); f != nil {
			writeFase1JSON(w, 200, store.NewObj().
				Set("success", true).Set("data", f))
			return
		}
		api.internal500(w, template, err)
		return
	}
	writeFase1JSON(w, 200, store.NewObj().
		Set("success", true).Set("data", inspectionJSON21(insp)))
}

var (
	allowedAddress21Re = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}(\/\d{1,2})?$`)
	restName21Re       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	planErrors21Re     = regexp.MustCompile(`^(Sertifikat www-ssl wajib|Akun REST tidak boleh|Layanan .* tidak ditemukan)`)
)

// parseApply21: bodySchema .strict() luar + options
// strict, connection tidak strict; gagal = pesan tetap.
func parseApply21(raw any) (connInput21, provisionOptions21, bool, bool) {
	var conn connInput21
	var opts provisionOptions21
	obj, isObj := raw.(map[string]any)
	if !isObj {
		return conn, opts, false, false
	}
	for k := range obj {
		if k != "connection" && k != "dryRun" && k != "options" {
			return conn, opts, false, false
		}
	}
	parsedConn, valid := parseConnection21(obj["connection"])
	if !valid {
		return conn, opts, false, false
	}
	conn = parsedConn
	dryRun := false
	if v, present := obj["dryRun"]; present {
		b, isBool := v.(bool)
		if !isBool {
			return conn, opts, false, false
		}
		dryRun = b
	}
	optObj, isObj := obj["options"].(map[string]any)
	if !isObj {
		return conn, opts, false, false
	}
	for k := range optObj {
		switch k {
		case "enableWww", "enableWwwSsl", "wwwSslCertificate",
			"allowedAddress", "restUser", "restPassword", "restGroup":
		default:
			return conn, opts, false, false
		}
	}
	boolReq := func(field string) (bool, bool) {
		b, ok := optObj[field].(bool)
		return b, ok
	}
	var ok bool
	if opts.enableWww, ok = boolReq("enableWww"); !ok {
		return conn, opts, false, false
	}
	if opts.enableWwwSsl, ok = boolReq("enableWwwSsl"); !ok {
		return conn, opts, false, false
	}
	if v, present := optObj["wwwSslCertificate"]; present {
		s, isStr := v.(string)
		if !isStr || fase1.JSStringLength(s) > 128 {
			return conn, opts, false, false
		}
		opts.wwwSslCertificate = &s
	}
	strReq := func(field string) (string, bool) {
		s, ok := optObj[field].(string)
		return s, ok
	}
	if opts.allowedAddress, ok = strReq("allowedAddress"); !ok ||
		!allowedAddress21Re.MatchString(opts.allowedAddress) {
		return conn, opts, false, false
	}
	if opts.restUser, ok = strReq("restUser"); !ok ||
		!restName21Re.MatchString(opts.restUser) {
		return conn, opts, false, false
	}
	if opts.restPassword, ok = strReq("restPassword"); !ok ||
		fase1.JSStringLength(opts.restPassword) < 8 ||
		fase1.JSStringLength(opts.restPassword) > 128 {
		return conn, opts, false, false
	}
	if opts.restGroup, ok = strReq("restGroup"); !ok ||
		!restName21Re.MatchString(opts.restGroup) {
		return conn, opts, false, false
	}
	return conn, opts, dryRun, true
}

func (api *batch21API) bootstrapApply(w http.ResponseWriter, r *http.Request) {
	const template = "/api/routers/bootstrap/apply"
	raw, _, ok := api.readJson21(w, r, template)
	if !ok {
		return
	}
	connInput, opts, dryRun, valid := parseApply21(raw)
	if !valid {
		writeFase1Error(w, 422, "VALIDATION_ERROR", "Check the supplied fields.")
		return
	}
	if opts.restUser == connInput.username {
		writeFase1Error(w, 422, "VALIDATION_ERROR",
			"Akun REST tidak boleh sama dengan akun admin yang dipakai masuk")
		return
	}
	conn, err := toConn21(connInput)
	if err != nil {
		writeFase1Error(w, 422, "INVALID_HOST", err.Error())
		return
	}
	ctx, cancel := ctxTimeout(r, 85*time.Second)
	defer cancel()
	var data *store.Obj
	if dryRun {
		data, err = api.previewProvision21(ctx, conn, opts)
	} else {
		data, err = api.applyProvision21(ctx, conn, opts)
	}
	if err != nil {
		if f := api.failure21(ctx, err, connInput, conn); f != nil {
			AnnotateAudit(r.Context(), r.URL.RequestURI(), nil)
			writeFase1JSON(w, 200, store.NewObj().
				Set("success", true).Set("data", f))
			return
		}
		if planErrors21Re.MatchString(err.Error()) {
			writeFase1Error(w, 422, "VALIDATION_ERROR", err.Error())
			return
		}
		api.internal500(w, template, err)
		return
	}
	AnnotateAudit(r.Context(), r.URL.RequestURI(), nil)
	writeFase1JSON(w, 200, store.NewObj().
		Set("success", true).Set("data", data))
}

func (api *batch21API) previewProvision21(ctx context.Context, conn rosConn21, opts provisionOptions21) (*store.Obj, error) {
	current, err := api.inspect21(ctx, conn)
	if err != nil {
		return nil, err
	}
	plan, err := buildProvisionPlan21(opts, current, conn.username)
	if err != nil {
		return nil, err
	}
	planJSON := []any{}
	for _, step := range plan {
		planJSON = append(planJSON, store.NewObj().
			Set("label", step.label).Set("display", step.display).
			Set("terminal", step.terminal))
	}
	warnings := []any{}
	for _, warning := range provisionWarnings21(opts, current) {
		warnings = append(warnings, warning)
	}
	return store.NewObj().Set("plan", planJSON).
		Set("warnings", warnings), nil
}

func (api *batch21API) applyProvision21(ctx context.Context, conn rosConn21, opts provisionOptions21) (*store.Obj, error) {
	scrub := func(m string) string {
		return deviceprobe.RedactSecrets(
			deviceprobe.RedactSecrets(m, conn.username, conn.password),
			opts.restUser, opts.restPassword)
	}
	steps := []any{}
	wwwPorts := map[string]int{"www": 80, "www-ssl": 443}
	var groupCheck *store.Obj
	failed := false
	err := api.withRouterOS21(ctx, conn, func(run func([]string) ([]map[string]string, error)) error {
		services, err := run([]string{"/ip/service/print"})
		if err != nil {
			return err
		}
		groups, err := run([]string{"/user/group/print"})
		if err != nil {
			return err
		}
		users, err := run([]string{"/user/print"})
		if err != nil {
			return err
		}
		certs, err := run([]string{"/certificate/print"})
		if err != nil {
			return err
		}
		current := &inspection21{
			services: parseServices21(services),
			groups:   groups21(groups), users: users21(users),
			certificates: certs21(certs),
		}
		for _, s := range current.services {
			if n, err := strconv.Atoi(s.port); err == nil && n != 0 {
				wwwPorts[s.name] = n
			}
		}
		plan, err := buildProvisionPlan21(opts, current, conn.username)
		if err != nil {
			return err
		}
		for i, step := range plan {
			if _, err := run(step.words); err != nil {
				// Timeout total sesi persis legacy: race
				// withRouterOsApi melempar keluar sesi ->
				// failure() ok:false, bukan steps gagal.
				var rosErr *rosError21
				if errors.As(err, &rosErr) && rosErr.code == "TIMEOUT" {
					return err
				}
				msg := scrub(err.Error())
				if step.tolerateDenied &&
					regexp.MustCompile(`(?i)not enough permissions`).MatchString(msg) {
					steps = append(steps, store.NewObj().
						Set("label", step.label).Set("ok", true).
						Set("note", "dilewati: tidak ada izin; akun dipakai apa adanya (password diuji di verifikasi)").
						Set("terminal", step.terminal))
					continue
				}
				steps = append(steps, store.NewObj().
					Set("label", step.label).Set("ok", false).
					Set("error", msg).Set("terminal", step.terminal))
				for _, rest := range plan[i+1:] {
					steps = append(steps, store.NewObj().
						Set("label", rest.label).Set("ok", false).
						Set("skipped", true).
						Set("terminal", rest.terminal))
				}
				failed = true
				return nil
			}
			steps = append(steps, store.NewObj().
				Set("label", step.label).Set("ok", true).
				Set("terminal", step.terminal))
		}
		usersAfter, err := run([]string{"/user/print"})
		if err != nil {
			return err
		}
		groupName := opts.restGroup
		for _, u := range usersAfter {
			if u["name"] == opts.restUser && u["group"] != "" {
				groupName = u["group"]
			}
		}
		groupsAfter, err := run([]string{"/user/group/print"})
		if err != nil {
			return err
		}
		for _, g := range groupsAfter {
			if g["name"] == groupName {
				missing := missingGroupPolicies21(g["policy"])
				missingJSON := []any{}
				for _, m := range missing {
					missingJSON = append(missingJSON, m)
				}
				var fix any
				if len(missing) > 0 {
					fix = groupPolicyFix21(groupName, g["policy"])
				}
				groupCheck = store.NewObj().Set("group", groupName).
					Set("missing", missingJSON).Set("fix", fix)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if failed {
		return store.NewObj().Set("steps", steps), nil
	}
	useSsl := opts.enableWwwSsl && !opts.enableWww
	port := wwwPorts["www"]
	if useSsl {
		port = wwwPorts["www-ssl"]
	}
	verify := api.probe21(ctx, conn.host, port, "rest", useSsl,
		opts.restUser, opts.restPassword)
	data := store.NewObj().Set("steps", steps).
		Set("rest", store.NewObj().Set("host", conn.host).
			Set("port", port).Set("useSsl", useSsl)).
		Set("verify", store.NewObj().Set("ok", verify.OK).
			Set("code", verify.Code).
			Set("message", scrub(verify.Message)))
	data.SetOpt("groupCheck", groupCheck, groupCheck != nil)
	return data, nil
}
