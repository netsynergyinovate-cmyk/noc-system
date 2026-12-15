package deviceprobe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseTargetTable(t *testing.T) {
	valid := map[string]string{
		"192.168.1.1": "192.168.1.1", "10.0.0.1:8728": "10.0.0.1",
		"http://Router.LAN/": "router.lan", "https://olt.example:8443": "olt.example",
		"localhost": "localhost", "127.0.0.1": "127.0.0.1",
		"100.64.0.1": "100.64.0.1", "100.100.100.201": "100.100.100.201",
		"a-b.c1": "a-b.c1", " 10.0.0.2 ": "10.0.0.2",
	}
	for raw, want := range valid {
		got := ParseTarget(raw)
		if got == nil || got.Host != want {
			t.Errorf("ParseTarget(%q) = %+v, want host %s", raw, got, want)
		}
	}
	invalid := []string{"", " ", "ftp://10.0.0.1", "http://10.0.0.1/path",
		"http://10.0.0.1/?q=1", "http://user:pass@10.0.0.1", "10.0.0.1#x",
		"::1", "[::1]", "169.254.169.254", "169.254.0.1",
		// Blocklist metadata/unspecified/multicast literal.
		"100.100.100.200", "http://100.100.100.200/", "0.0.0.0",
		"224.0.0.1", "239.255.255.255", "fd00:ec2::254", "::",
		"ff02::1", "[fd00:ec2::254]",
		"metadata.google.internal", "METADATA.GOOGLE.INTERNAL",
		"010.0.0.1", "10.0.0.256", "10.0.0", "10.0.0.1.2", "host_name",
		"-host", "host-", "host..lan", "host.lan.", "ho st", "host:1234567",
		"host:abc", "http://", strings.Repeat("a", 254),
		"http://10.0.0.1//", "10.0.0.1;rm", "10.0.0.1|cat"}
	for _, raw := range invalid {
		if got := ParseTarget(raw); got != nil {
			t.Errorf("ParseTarget(%q) = %+v, want nil", raw, got)
		}
	}
	target := ParseTarget("https://olt.lan:8443/")
	if target.Port == nil || *target.Port != 8443 || target.UseTLS == nil || !*target.UseTLS {
		t.Errorf("target https = %+v", target)
	}
}

func simProbe(req Request) Result {
	req.Mode = "simulator"
	return New().Probe(context.Background(), req)
}

func TestSimulatorBranches(t *testing.T) {
	cases := []struct {
		req  Request
		code string
		ok   bool
	}{
		{Request{Type: "mikrotik", Host: "10.0.0.1", Port: 80}, "OK", true},
		{Request{Type: "mikrotik", Host: "10.0.0.0", Port: 80}, "TIMEOUT", false},
		{Request{Type: "olt", Host: "10.0.0.1", Port: 9999}, "CONNECTION_REFUSED", false},
		{Request{Type: "olt", Host: "10.0.0.1", Port: 0}, "CONNECTION_REFUSED", false},
		{Request{Type: "genieacs", Host: "10.0.0.255", Port: 7557}, "AUTH_FAILED", false},
		{Request{Type: "billing", Host: "10.0.0.1", Port: 80, Username: "bad-user"}, "AUTH_FAILED", false},
		{Request{Type: "mikrotik", Host: "bad host", Port: 80}, "INVALID_HOST", false},
		{Request{Type: "mikrotik", Host: "10.0.0.1:99999", Port: 80}, "INVALID_PORT", false},
	}
	for _, c := range cases {
		got := simProbe(c.req)
		if got.Code != c.code || got.OK != c.ok {
			t.Errorf("%+v = %s ok=%v, want %s ok=%v", c.req, got.Code, got.OK, c.code, c.ok)
		}
	}
	// Port tertanam menang atas eksplisit (presedensi tester).
	got := simProbe(Request{Type: "olt", Host: "10.0.0.1:9999", Port: 80})
	if got.Code != "CONNECTION_REFUSED" || got.ProbedPort != 9999 {
		t.Errorf("port tertanam = %+v", got)
	}
	// Urutan kunci sukses simulator.
	b, _ := json.Marshal(simProbe(Request{Type: "genieacs", Host: "10.0.0.1", Port: 7557}))
	if !strings.HasPrefix(string(b),
		`{"ok":true,"status":"connected","code":"OK","statusCode":200,"message":`) {
		t.Errorf("urutan kunci = %s", b)
	}
}

// server lokal + prober yang dial ke 127.0.0.1 port server walau
// hostname lain: membuktikan Host tetap hostname, dial IP resolusi.
func localProber(server *httptest.Server, lookupIP string) (*Prober, int) {
	_, portText, _ := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	port, _ := strconv.Atoi(portText)
	p := New()
	p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP(lookupIP)}, nil
	}
	return p, port
}

func TestHTTPProbeBranchesAndRedirectNotFollowed(t *testing.T) {
	var secondHits atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHits.Add(1)
	}))
	defer second.Close()
	var gotHost, gotAuth, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotAuth, gotPath = r.Host, r.Header.Get("Authorization"), r.URL.RequestURI()
		switch r.URL.Path {
		case "/rest/system/resource":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"version":"7.15","cpu-load":"9","uptime":"1d","board-name":"RB5009","free-memory":1024,"total-memory":2048}`)
		case "/login":
			http.Redirect(w, r, second.URL+"/login", http.StatusFound)
		case "/devices/":
			fmt.Fprint(w, `[{"_id":"a"},{"_id":"b"}]`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html>gui</html>")
		}
	}))
	defer server.Close()
	p, port := localProber(server, "127.0.0.1")

	got := p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "router.lan", Port: port, Username: "admin", Password: "s3cret", Mode: "real"})
	if !got.OK || got.Code != "OK" {
		t.Fatalf("mikrotik = %+v", got)
	}
	if gotHost != fmt.Sprintf("router.lan:%d", port) {
		t.Errorf("Host header = %q, want hostname", gotHost)
	}
	if gotAuth == "" || strings.Contains(got.Message+got.EndpointTested, "s3cret") {
		t.Errorf("auth/redaksi salah: %q %q", gotAuth, got.Message)
	}
	data, _ := json.Marshal(got.Data)
	if string(data) != `{"version":"7.15","cpuLoad":9,"uptime":"1d","boardName":"RB5009","freeMemory":1024,"totalMemory":2048}` {
		t.Errorf("data mikrotik = %s", data)
	}

	got = p.Probe(context.Background(), Request{Type: "billing",
		Host: "billing.lan", Port: port, Mode: "real"})
	if !got.OK || secondHits.Load() != 0 {
		t.Errorf("redirect diikuti / billing gagal: %+v hits=%d", got, secondHits.Load())
	}
	if got.StatusCode == nil || *got.StatusCode != 302 {
		t.Errorf("billing statusCode = %+v, want 302 sukses legacy", got.StatusCode)
	}

	got = p.Probe(context.Background(), Request{Type: "genieacs",
		Host: "acs.lan", Port: port, Mode: "real"})
	data, _ = json.Marshal(got.Data)
	if !got.OK || string(data) != `{"deviceCount":2}` || gotPath != "/devices/?query=%7B%7D&projection=_id" {
		t.Errorf("genieacs = %+v data=%s path=%s", got, data, gotPath)
	}

	got = p.Probe(context.Background(), Request{Type: "olt",
		Host: "olt.lan", Port: port, Mode: "real"})
	if got.OK || got.Code != "HTTP_ERROR" || !strings.Contains(got.Message, "Web GUI") {
		t.Errorf("olt html = %+v", got)
	}
}

func TestDNSRebindingBlockedAndLANAllowed(t *testing.T) {
	var dials atomic.Int32
	p := New()
	p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
		// Jawaban pertama metadata; prober tidak boleh resolve ulang.
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	p.Dial = func(_ context.Context, ip net.IP, port int) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("tidak boleh dial")
	}
	got := p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "rebind.example", Port: 80, Mode: "real"})
	if got.Code != "INVALID_HOST" || dials.Load() != 0 {
		t.Errorf("rebinding = %+v dials=%d", got, dials.Load())
	}
	// Hasil resolusi blocklist lain juga ditolak nol dial: fe80::/10,
	// metadata Alibaba/AWS-IPv6, unspecified, multicast, dan bentuk
	// IPv4-mapped IPv6 dari metadata IPv4.
	for _, blocked := range []string{
		"fe80::1", "100.100.100.200", "fd00:ec2::254", "0.0.0.0",
		"::", "224.0.0.1", "239.255.255.255", "ff02::1",
		"::ffff:100.100.100.200", "::ffff:169.254.169.254",
		"::ffff:0.0.0.0", "::ffff:224.0.0.1",
	} {
		p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP(blocked)}, nil
		}
		got = p.Probe(context.Background(), Request{Type: "olt",
			Host: "rebind.example", Port: 23, Mode: "real"})
		if got.Code != "INVALID_HOST" || dials.Load() != 0 {
			t.Errorf("resolusi %s = %+v dials=%d", blocked, got, dials.Load())
		}
	}
	// Private LAN diizinkan: dial benar-benar dicoba.
	p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("192.168.1.1")}, nil
	}
	p.Dial = func(_ context.Context, ip net.IP, port int) (net.Conn, error) {
		dials.Add(1)
		if ip.String() != "192.168.1.1" {
			t.Errorf("dial ip = %s", ip)
		}
		client, server := net.Pipe()
		go func() { server.Close() }()
		return client, nil
	}
	got = p.Probe(context.Background(), Request{Type: "olt",
		Host: "olt.lan", Port: 23, Mode: "real"})
	if !got.OK || dials.Load() != 1 {
		t.Errorf("LAN telnet = %+v dials=%d", got, dials.Load())
	}
}

func TestProbeErrorMappingAndTimeout(t *testing.T) {
	// Refused: port lokal tertutup.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	got := New().Probe(context.Background(), Request{Type: "olt",
		Host: "127.0.0.1", Port: port, Mode: "real"})
	if got.Code != "CONNECTION_REFUSED" {
		t.Errorf("refused = %+v", got)
	}
	// DNS error.
	p := New()
	p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	got = p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "tidak-ada.example", Port: 80, Mode: "real"})
	if got.Code != "DNS_ERROR" {
		t.Errorf("dns = %+v", got)
	}
	// Timeout server lambat, timeout diperkecil di tes.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer server.Close()
	p2, port2 := localProber(server, "127.0.0.1")
	p2.Timeout = 50 * time.Millisecond
	got = p2.Probe(context.Background(), Request{Type: "billing",
		Host: "billing.lan", Port: port2, Mode: "real"})
	if got.Code != "TIMEOUT" || got.Status != "timeout" {
		t.Errorf("timeout = %+v", got)
	}
}

func TestBodyCapAndAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			// csrf sesudah cap 1 MiB tidak terbaca.
			fmt.Fprint(w, strings.Repeat("x", (1<<20)+10)+"csrf")
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	p, port := localProber(server, "127.0.0.1")
	got := p.Probe(context.Background(), Request{Type: "billing",
		Host: "billing.lan", Port: port, Mode: "real"})
	data, _ := json.Marshal(got.Data)
	if !got.OK || string(data) != `{"info":"Sistem billing terhubung","csrf":false}` {
		t.Errorf("cap body = %+v %s", got, data)
	}
	got = p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "router.lan", Port: port, Username: "admin", Password: "s3cret", Mode: "real"})
	if got.Code != "AUTH_FAILED" || strings.Contains(got.Message, "s3cret") {
		t.Errorf("auth = %+v", got)
	}
}

// Server API MikroTik palsu lokal.
func mikrotikAPIServer(t *testing.T, trap bool) (int, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func(conn net.Conn) {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				budget := 1 << 20
				words, err := readSentence(reader, &budget)
				if err != nil || len(words) == 0 || words[0] != "/login" {
					return
				}
				if trap {
					conn.Write(encodeSentence([]string{"!trap", "=message=invalid user name or password"}))
					conn.Write(encodeSentence([]string{"!done"}))
					return
				}
				conn.Write(encodeSentence([]string{"!done"}))
				words, err = readSentence(reader, &budget)
				if err != nil || len(words) == 0 {
					return
				}
				conn.Write(encodeSentence([]string{"!re", "=version=7.15 (stable)",
					"=board-name=RB5009", "=cpu-load=7", "=uptime=2d",
					"=free-memory=104857600", "=total-memory=209715200"}))
				conn.Write(encodeSentence([]string{"!done"}))
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, &conns
}

func TestMikrotikAPIProbe(t *testing.T) {
	// Port API hanya 8728/8729 di cabang legacy; server palsu di port
	// bebas tidak memicu cabang itu, jadi dial dialihkan lewat
	// Lookup+Dial ke server lokal walau port logis 8728.
	port, _ := mikrotikAPIServer(t, false)
	p := New()
	p.Lookup = func(_ context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("127.0.0.1")}, nil
	}
	p.Dial = func(ctx context.Context, ip net.IP, logicalPort int) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	got := p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "router.lan", Port: 8728, Username: "admin", Password: "s3cret", Mode: "real"})
	if !got.OK {
		t.Fatalf("api = %+v", got)
	}
	data, _ := json.Marshal(got.Data)
	// Bug legacy ditiru: indexOf("=") pada "=version=..." = 0 dan
	// syarat eq>0 gagal, jadi atribut !re tidak pernah terparse dan
	// resource selalu nilai bawaan.
	want := `{"resource":{"version":"RouterOS v7","boardName":"MikroTik","cpuLoad":0,"uptime":"0s","freeMemoryMb":0,"totalMemoryMb":0}}`
	if string(data) != want {
		t.Errorf("resource = %s, want %s", data, want)
	}

	trapPort, _ := mikrotikAPIServer(t, true)
	p.Dial = func(ctx context.Context, ip net.IP, logicalPort int) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(trapPort)))
	}
	got = p.Probe(context.Background(), Request{Type: "mikrotik",
		Host: "router.lan", Port: 8728, Username: "admin", Password: "s3cret", Mode: "real"})
	if got.Code != "AUTH_FAILED" || strings.Contains(got.Message, "invalid user") {
		t.Errorf("trap = %+v", got)
	}
}

func TestRedactSecrets(t *testing.T) {
	out := RedactSecrets("gagal s3cret Basic YWRtaW46czNjcmV0 http://admin:s3cret@h/?token=abc&x=1",
		"admin", "s3cret")
	if strings.Contains(out, "s3cret") || strings.Contains(out, "abc") {
		t.Errorf("redaksi bocor: %s", out)
	}
}
