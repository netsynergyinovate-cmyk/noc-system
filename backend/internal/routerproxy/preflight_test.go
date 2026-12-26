package routerproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Galang P1 Batch 21: preflight resolve SEKALI + dial IP
// pinned (rebinding), Proxy nil (proxy-env), redirect REST
// ditolak, redaksi canary respons + log kelas error saja.
// Mock lokal semua, nol perangkat/produksi.

const pfCanary = "canary-preflight-21"

func pfB64() string {
	return base64.StdEncoding.EncodeToString([]byte("admin:" + pfCanary))
}

// pfDial mencatat IP/port tujuan lalu dial mock lokal.
type pfDial struct {
	mu     sync.Mutex
	ips    []string
	ports  []int
	target string // host:port mock; kosong = dial ip:port apa adanya
	err    error
}

func (d *pfDial) dial(ctx context.Context, ip net.IP, port int) (net.Conn, error) {
	d.mu.Lock()
	d.ips = append(d.ips, ip.String())
	d.ports = append(d.ports, port)
	d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	addr := d.target
	if addr == "" {
		addr = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	}
	var nd net.Dialer
	return nd.DialContext(ctx, "tcp", addr)
}

func (d *pfDial) calls() ([]string, []int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.ips...), append([]int{}, d.ports...)
}

// rebindingLookup: resolusi pertama 127.0.0.1, berikutnya
// metadata — dial wajib tetap IP pertama, lookup sekali.
func rebindingLookup(calls *int) func(context.Context, string) ([]net.IP, error) {
	return func(_ context.Context, _ string) ([]net.IP, error) {
		*calls++
		if *calls == 1 {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		}
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
}

func pfRESTServer(t *testing.T, hosts *[]string, auths *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*hosts = append(*hosts, r.Host)
		*auths = append(*auths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/rest/system/resource"):
			fmt.Fprint(w, `{"cpu-load":"3","free-memory":"100","total-memory":"200","uptime":"1h","version":"7.14","board-name":"RB-mock"}`)
		case strings.HasPrefix(r.URL.Path, "/rest/user/group"):
			fmt.Fprint(w, `[{"policy":"read,write,api,rest-api"}]`)
		case strings.HasPrefix(r.URL.Path, "/rest/user"):
			fmt.Fprint(w, `[{"group":"full"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPreflightRESTPinnedRebindingProxyEnv(t *testing.T) {
	var hosts, auths []string
	srv := pfRESTServer(t, &hosts, &auths)
	srvPort, _ := strconv.Atoi(strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	// Proxy-env menunjuk discard: bila transport memakai
	// ProxyFromEnvironment, request gagal/tidak sampai mock.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "")
	lookups := 0
	dial := &pfDial{target: strings.TrimPrefix(srv.URL, "http://")}
	pf := NewPreflighter(nil)
	pf.Lookup = rebindingLookup(&lookups)
	pf.DialTCP = dial.dial
	res := pf.Preflight(context.Background(), PreflightInput{
		Host: "router.test", Port: srvPort, Protocol: "rest",
		Username: "admin", Password: pfCanary,
	})
	if !res.OK {
		t.Fatalf("preflight REST pinned = %+v", res)
	}
	if lookups != 1 {
		t.Errorf("lookup = %d, want tepat 1 (resolve sekali)", lookups)
	}
	ips, ports := dial.calls()
	if len(ips) == 0 {
		t.Fatalf("dial nol")
	}
	for i, ip := range ips {
		if ip != "127.0.0.1" || ports[i] != srvPort {
			t.Errorf("dial[%d] = %s:%d, want 127.0.0.1:%d (IP pinned pertama)",
				i, ip, ports[i], srvPort)
		}
	}
	if len(hosts) == 0 || hosts[0] != "router.test:"+strconv.Itoa(srvPort) {
		t.Errorf("Host header = %v, want hostname:port", hosts)
	}
	if len(auths) == 0 || auths[0] != "Basic "+pfB64() {
		t.Errorf("auth tidak sampai mock pinned")
	}
	if strings.Contains(res.Message+res.Endpoint, pfCanary) {
		t.Errorf("canary bocor hasil: %+v", res)
	}
}

func TestPreflightRESTRedirectRejected(t *testing.T) {
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		fmt.Fprint(w, `{"cpu-load":"3","free-memory":"100","total-memory":"200"}`)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Redirect jahat ke tujuan lain (metadata/internal
		// dalam serangan nyata) + canary di Location.
		http.Redirect(w, r, target.URL+"/latest/meta-data/?x="+pfCanary,
			http.StatusFound)
	}))
	defer srv.Close()
	srvPort, _ := strconv.Atoi(strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	lookups := 0
	dial := &pfDial{target: strings.TrimPrefix(srv.URL, "http://")}
	pf := NewPreflighter(nil)
	pf.Lookup = rebindingLookup(&lookups)
	pf.DialTCP = dial.dial
	res := pf.Preflight(context.Background(), PreflightInput{
		Host: "router.test", Port: srvPort, Protocol: "rest",
		Username: "admin", Password: pfCanary,
	})
	if res.OK {
		t.Fatalf("redirect diikuti: %+v", res)
	}
	if targetHits != 0 {
		t.Errorf("tujuan redirect kena %d kali, want 0", targetHits)
	}
	if lookups != 1 {
		t.Errorf("lookup = %d, want 1", lookups)
	}
	if strings.Contains(res.Message, pfCanary) {
		t.Errorf("canary bocor pesan redirect: %s", res.Message)
	}
}

func TestPreflightBlockedResolutionNoDial(t *testing.T) {
	dial := &pfDial{}
	pf := NewPreflighter(nil)
	pf.Lookup = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	pf.DialTCP = dial.dial
	for _, proto := range []string{"rest", "api"} {
		res := pf.Preflight(context.Background(), PreflightInput{
			Host: "evil.test", Protocol: proto,
			Username: "admin", Password: pfCanary,
		})
		if res.OK || res.Code != "INVALID_HOST" {
			t.Errorf("%s blocked = %+v", proto, res)
		}
	}
	if ips, _ := dial.calls(); len(ips) != 0 {
		t.Errorf("blocked tetap dial %v", ips)
	}
}

// --- mock API biner RouterOS ---

func pfWriteSentence(w io.Writer, words []string) {
	var buf []byte
	for _, word := range words {
		b := []byte(word)
		switch n := len(b); {
		case n < 0x80:
			buf = append(buf, byte(n))
		case n < 0x4000:
			buf = append(buf, byte(n>>8)|0x80, byte(n))
		default:
			buf = append(buf, byte(n>>16)|0xc0, byte(n>>8), byte(n))
		}
		buf = append(buf, b...)
	}
	buf = append(buf, 0)
	_, _ = w.Write(buf)
}

func pfReadSentence(r *bufio.Reader) ([]string, error) {
	var words []string
	for {
		b0, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		var length int
		switch {
		case b0 < 0x80:
			length = int(b0)
		case b0 < 0xc0:
			b, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			length = (int(b0&0x3f) << 8) | int(b)
		default:
			rest := make([]byte, 2)
			if _, err := io.ReadFull(r, rest); err != nil {
				return nil, err
			}
			length = (int(b0&0x1f) << 16) | int(rest[0])<<8 | int(rest[1])
		}
		if length == 0 {
			return words, nil
		}
		word := make([]byte, length)
		if _, err := io.ReadFull(r, word); err != nil {
			return nil, err
		}
		words = append(words, string(word))
	}
}

// pfMockAPI: login lulus, resource trap menggemakan canary.
func pfMockAPI(t *testing.T, trap string) (addr string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				for {
					words, err := pfReadSentence(reader)
					if err != nil || len(words) == 0 {
						return
					}
					tag := ""
					for _, w := range words {
						if strings.HasPrefix(w, ".tag=") {
							tag = w
						}
					}
					switch words[0] {
					case "/login":
						pfWriteSentence(conn, []string{"!done", tag})
					case "/system/resource/print":
						if trap != "" {
							pfWriteSentence(conn, []string{"!trap", "=message=" + trap, tag})
							pfWriteSentence(conn, []string{"!done", tag})
						} else {
							pfWriteSentence(conn, []string{"!re",
								"=cpu-load=3", "=free-memory=100",
								"=total-memory=200", "=uptime=1h",
								"=version=7.14", "=board-name=RB-mock", tag})
							pfWriteSentence(conn, []string{"!done", tag})
						}
					default:
						pfWriteSentence(conn, []string{"!done", tag})
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestPreflightAPIPinnedRebindingTrapCanary(t *testing.T) {
	addr := pfMockAPI(t, "failure echo "+pfCanary+" Basic "+pfB64())
	var logs bytes.Buffer
	lookups := 0
	dial := &pfDial{target: addr}
	pf := NewPreflighter(slog.New(slog.NewTextHandler(&logs, nil)))
	pf.Lookup = rebindingLookup(&lookups)
	pf.DialTCP = dial.dial
	res := pf.Preflight(context.Background(), PreflightInput{
		Host: "router.test", Port: 8728, Protocol: "api",
		Username: "admin", Password: pfCanary,
	})
	if res.OK {
		t.Fatalf("trap API lulus: %+v", res)
	}
	if lookups != 1 {
		t.Errorf("lookup API = %d, want 1", lookups)
	}
	ips, ports := dial.calls()
	if len(ips) != 1 || ips[0] != "127.0.0.1" || ports[0] != 8728 {
		t.Errorf("dial API = %v:%v, want [127.0.0.1]:[8728]", ips, ports)
	}
	if strings.Contains(res.Message, pfCanary) ||
		strings.Contains(res.Message, pfB64()) ||
		!strings.Contains(res.Message, "***") {
		t.Errorf("canary trap tidak teredaksi: %s", res.Message)
	}
	if strings.Contains(logs.String(), pfCanary) ||
		strings.Contains(logs.String(), pfB64()) ||
		strings.Contains(logs.String(), "router.test") ||
		!strings.Contains(logs.String(), "errorClass") {
		t.Errorf("log preflight bocor/bukan kelas error: %s", logs.String())
	}
}

func TestPreflightDialErrorCanaryRedacted(t *testing.T) {
	var logs bytes.Buffer
	dial := &pfDial{err: errors.New("boom " + pfCanary + " Basic " + pfB64())}
	pf := NewPreflighter(slog.New(slog.NewTextHandler(&logs, nil)))
	pf.Lookup = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("127.0.0.1")}, nil
	}
	pf.DialTCP = dial.dial
	res := pf.Preflight(context.Background(), PreflightInput{
		Host: "router.test", Port: 8080, Protocol: "rest",
		Username: "admin", Password: pfCanary,
	})
	if res.OK || strings.Contains(res.Message, pfCanary) ||
		strings.Contains(res.Message, pfB64()) {
		t.Errorf("dial error canary bocor: %+v", res)
	}
	if strings.Contains(logs.String(), pfCanary) ||
		strings.Contains(logs.String(), "router.test") {
		t.Errorf("log dial error bocor: %s", logs.String())
	}
}

// SNI capture: ServerName TLS wajib hostname, bukan IP pinned.
func pfSNIServer(t *testing.T) (addr string, sni func() string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	captured := ""
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				tconn := tls.Server(conn, &tls.Config{
					GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
						mu.Lock()
						captured = hello.ServerName
						mu.Unlock()
						return nil, nil
					},
				})
				_ = tconn.Handshake()
			}(conn)
		}
	}()
	return ln.Addr().String(), func() string {
		mu.Lock()
		defer mu.Unlock()
		return captured
	}
}

func TestPreflightTLSServerNameHostname(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input PreflightInput
	}{
		{"rest-https", PreflightInput{Host: "router.test", Port: 443,
			Protocol: "rest", UseSsl: true,
			Username: "admin", Password: pfCanary}},
		{"api-ssl", PreflightInput{Host: "router.test", Port: 8729,
			Protocol: "api", UseSsl: true,
			Username: "admin", Password: pfCanary}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr, sni := pfSNIServer(t)
			lookups := 0
			dial := &pfDial{target: addr}
			pf := NewPreflighter(nil)
			pf.Lookup = rebindingLookup(&lookups)
			pf.DialTCP = dial.dial
			// Handshake gagal (server tanpa sertifikat) tidak
			// masalah: yang dibuktikan SNI + dial pinned.
			_ = pf.Preflight(context.Background(), tc.input)
			deadline := time.Now().Add(2 * time.Second)
			for sni() == "" && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if sni() != "router.test" {
				t.Errorf("SNI = %q, want router.test (hostname)", sni())
			}
			if ips, _ := dial.calls(); len(ips) == 0 || ips[0] != "127.0.0.1" {
				t.Errorf("dial TLS = %v, want IP pinned 127.0.0.1", ips)
			}
			if lookups != 1 {
				t.Errorf("lookup TLS = %d, want 1", lookups)
			}
		})
	}
}
