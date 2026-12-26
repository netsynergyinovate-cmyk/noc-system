package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/routerproxy"
	"noc-isp/backend/internal/store"
)

// Batch 21 handler Jalur A 7 endpoint: matriks guard
// router:manage, CRUD enkripsi jalur A + normalisasi host,
// delete force, source-ip/prepare egress, bootstrap
// inspect/apply/dryRun mock RouterOS API biner, blocked-IP.
// Fake/mock semua, nol perangkat/produksi.

const (
	b21RouterID  = "550e8400-e29b-41d4-a716-446655440501"
	b21MissingID = "550e8400-e29b-41d4-a716-446655440599"
	b21SecretA   = "kunci-a-sintetis-32-karakter-123"
)

var b21Now = time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

type fakeBatch21Store struct {
	owner     string
	created   *store.RouterPublic
	createdPw string
	existing  *store.RouterExisting21
	updated   *store.RouterPublic
	updateUp  *store.RouterUpdate21
	usage     store.RouterUsage21
	deleteErr error
	deleted   int
}

func (f *fakeBatch21Store) RouterHostOwner21(context.Context, string) (string, error) {
	return f.owner, nil
}
func (f *fakeBatch21Store) CreateRouter21(_ context.Context, name, host, username, passwordEnc, protocol string, lastSeenAt *time.Time) (*store.RouterPublic, error) {
	f.createdPw = passwordEnc
	f.created = &store.RouterPublic{ID: b21RouterID, Name: name, Host: host,
		Username: username, Protocol: protocol, Status: "aktif",
		LastSeenAt: lastSeenAt, CreatedAt: b21Now}
	return f.created, nil
}
func (f *fakeBatch21Store) RouterExisting21(_ context.Context, id string) (*store.RouterExisting21, error) {
	if id == b21MissingID {
		return nil, nil
	}
	if f.existing != nil {
		return f.existing, nil
	}
	enc, _ := collector.EncryptCredential("canary-sandi-lama", b21SecretA)
	return &store.RouterExisting21{ID: id, Name: "Router Sintetis",
		Host: "10.0.0.2", Username: "admin", PasswordEnc: enc,
		Protocol: "rest", Status: "aktif"}, nil
}
func (f *fakeBatch21Store) UpdateRouter21(_ context.Context, id string, up store.RouterUpdate21) (*store.RouterPublic, error) {
	f.updateUp = &up
	if f.updated != nil {
		return f.updated, nil
	}
	name := "Router Sintetis"
	if up.Name != nil {
		name = *up.Name
	}
	host := "10.0.0.2"
	if up.Host != nil {
		host = *up.Host
	}
	proto := "rest"
	if up.Protocol != nil {
		proto = *up.Protocol
	}
	return &store.RouterPublic{ID: id, Name: name, Host: host,
		Username: "admin", Protocol: proto, Status: "aktif",
		CreatedAt: b21Now}, nil
}
func (f *fakeBatch21Store) DeleteRouter21(_ context.Context, id string, force bool) (store.RouterUsage21, bool, bool, error) {
	f.deleted++
	if f.deleteErr != nil {
		return f.usage, false, false, f.deleteErr
	}
	inUse := f.usage.Pelanggan > 0 || f.usage.Alert > 0 || f.usage.LogJaringan > 0
	if inUse && !force {
		return f.usage, true, false, nil
	}
	if id == b21MissingID {
		return f.usage, false, false, nil
	}
	return f.usage, false, true, nil
}

// --- mock RouterOS API biner ---

type mockRos struct {
	ln       net.Listener
	mu       sync.Mutex
	cmds     [][]string
	services []map[string]string
	groups   []map[string]string
	users    []map[string]string
	certs    []map[string]string
	// trapFor: perintah -> pesan trap (langkah gagal).
	trapFor map[string]string
}

func newMockRos(t *testing.T) *mockRos {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m := &mockRos{ln: ln, trapFor: map[string]string{},
		services: []map[string]string{
			{".id": "*1", "name": "www", "port": "80", "address": "", "disabled": "true"},
			{".id": "*2", "name": "www-ssl", "port": "443", "address": "10.0.0.0/24", "disabled": "false", "certificate": "cert-sintetis"},
			{".id": "*3", "name": "www", "dynamic": "true"},
		},
		groups: []map[string]string{
			{".id": "*1", "name": "full", "policy": "read,write,api,rest-api"},
		},
		users: []map[string]string{
			{".id": "*1", "name": "admin", "group": "full"},
		},
		certs: []map[string]string{
			{".id": "*1", "name": "cert-sintetis", "trusted": "true", "invalid": "false"},
		},
	}
	go m.serve()
	t.Cleanup(func() { ln.Close() })
	return m
}

func (m *mockRos) port() int { return m.ln.Addr().(*net.TCPAddr).Port }

func (m *mockRos) serve() {
	for {
		conn, err := m.ln.Accept()
		if err != nil {
			return
		}
		go m.handle(conn)
	}
}

func readRosSentence(r *bufio.Reader) ([]string, error) {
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
		case b0 < 0xe0:
			rest := make([]byte, 2)
			if _, err := io.ReadFull(r, rest); err != nil {
				return nil, err
			}
			length = (int(b0&0x1f) << 16) | int(rest[0])<<8 | int(rest[1])
		default:
			rest := make([]byte, 3)
			if _, err := io.ReadFull(r, rest); err != nil {
				return nil, err
			}
			length = (int(b0&0x0f) << 24) | int(rest[0])<<16 | int(rest[1])<<8 | int(rest[2])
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

func (m *mockRos) handle(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	for {
		words, err := readRosSentence(reader)
		if err != nil {
			return
		}
		// Buang .tag untuk pencatatan perintah.
		var cmd []string
		for _, w := range words {
			if !strings.HasPrefix(w, ".tag=") {
				cmd = append(cmd, w)
			}
		}
		m.mu.Lock()
		m.cmds = append(m.cmds, cmd)
		rows, trap := m.dispatch(cmd)
		m.mu.Unlock()
		for _, row := range rows {
			sentence := []string{"!re"}
			for k, v := range row {
				sentence = append(sentence, "="+k+"="+v)
			}
			enc, _ := encodeRosSentence21(sentence)
			conn.Write(enc)
		}
		if trap != "" {
			enc, _ := encodeRosSentence21([]string{"!trap", "=message=" + trap})
			conn.Write(enc)
		}
		enc, _ := encodeRosSentence21([]string{"!done"})
		conn.Write(enc)
	}
}

func (m *mockRos) dispatch(cmd []string) ([]map[string]string, string) {
	if len(cmd) == 0 {
		return nil, "empty"
	}
	attrs := map[string]string{}
	for _, w := range cmd[1:] {
		if k, v, ok := strings.Cut(strings.TrimPrefix(w, "="), "="); ok {
			attrs[k] = v
		}
	}
	if trap, ok := m.trapFor[cmd[0]]; ok {
		return nil, trap
	}
	switch cmd[0] {
	case "/login":
		if attrs["password"] == "canary-salah" {
			return nil, "invalid user name or password"
		}
		if attrs["password"] == "canary-radius" {
			return nil, "RADIUS server is not responding"
		}
		return nil, ""
	case "/system/resource/print":
		return []map[string]string{{"version": "7.14 (stable)",
			"board-name": "RB-sintetis"}}, ""
	case "/ip/service/print":
		return m.services, ""
	case "/user/active/print":
		return []map[string]string{{"name": "admin", "via": "api",
			"address": "10.0.0.99"}}, ""
	case "/user/group/print":
		return m.groups, ""
	case "/user/print":
		return m.users, ""
	case "/certificate/print":
		return m.certs, ""
	case "/user/group/add":
		m.groups = append(m.groups, map[string]string{
			".id": "*9", "name": attrs["name"], "policy": attrs["policy"]})
		return nil, ""
	case "/user/add":
		m.users = append(m.users, map[string]string{
			".id": "*9", "name": attrs["name"], "group": attrs["group"]})
		return nil, ""
	case "/user/set":
		for _, u := range m.users {
			if u[".id"] == attrs[".id"] {
				u["group"] = attrs["group"]
			}
		}
		return nil, ""
	case "/ip/service/set":
		for _, s := range m.services {
			if s[".id"] == attrs[".id"] {
				s["disabled"] = attrs["disabled"]
				if v, ok := attrs["address"]; ok {
					s["address"] = v
				}
			}
		}
		return nil, ""
	}
	return nil, "no such command"
}

func (m *mockRos) commands() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, c := range m.cmds {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

// --- fixture ---

type b21Fixture struct {
	handler        http.Handler
	store          *fakeBatch21Store
	recorder       *fakeRecorder
	logs           *bytes.Buffer
	env            map[string]string
	mock           *mockRos
	preflightCalls []routerproxy.PreflightInput
	preflightRes   *routerproxy.PreflightResult
	dialCalls      int
	// realPreflight: tanpa fake Batch21Preflight, handler
	// memakai routerproxy.Preflighter pinned + lookup/dial
	// override di bawah (tes P1 Galang).
	realPreflight  bool
	lookupOverride func(ctx context.Context, host string) ([]net.IP, error)
	dialOverride   func(ctx context.Context, ip net.IP, port int) (net.Conn, error)
}

func newB21Fixture(t *testing.T, guardStore *fakeGuardStore,
	opts ...func(*b21Fixture)) *b21Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fx := &b21Fixture{
		store: &fakeBatch21Store{}, recorder: recorder,
		logs: &bytes.Buffer{}, mock: newMockRos(t),
		env: map[string]string{
			"DASHBOARD_DATA": "live", "DATA_MODE": "nyata",
			"DEVICE_SECRET": b21SecretA,
		},
	}
	for _, opt := range opts {
		opt(fx)
	}
	inContainer := true
	var preflightFake func(ctx context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult
	if !fx.realPreflight {
		preflightFake = func(_ context.Context, in routerproxy.PreflightInput) routerproxy.PreflightResult {
			fx.preflightCalls = append(fx.preflightCalls, in)
			if fx.preflightRes != nil {
				return *fx.preflightRes
			}
			return routerproxy.PreflightResult{OK: true, Code: "OK",
				Message: "Sukses: handshake router berhasil."}
		}
	}
	fx.handler = NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(fx.logs, nil)),
		Guard:  guard, NetworkRead: &fakeNetworkStore{credsOK: true},
		Batch21:          fx.store,
		Routers:          &fakeNetworkRouterReader{},
		NetworkReadEnv:   func(k string) string { return fx.env[k] },
		Now:              func() time.Time { return b21Now },
		Batch21Preflight: preflightFake,
		Batch21Lookup: func(ctx context.Context, host string) ([]net.IP, error) {
			if fx.lookupOverride != nil {
				return fx.lookupOverride(ctx, host)
			}
			switch host {
			case "metadata.google.internal", "evil.test":
				return []net.IP{net.ParseIP("169.254.169.254")}, nil
			case "router.test":
				return []net.IP{net.ParseIP("10.0.0.2")}, nil
			}
			if ip := net.ParseIP(host); ip != nil {
				return []net.IP{ip}, nil
			}
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		},
		Batch21Dial: func(ctx context.Context, ip net.IP, port int) (net.Conn, error) {
			if fx.dialOverride != nil {
				return fx.dialOverride(ctx, ip, port)
			}
			fx.dialCalls++
			if ip.String() != "127.0.0.1" {
				return nil, syscall.ECONNREFUSED
			}
			d := net.Dialer{}
			return d.DialContext(ctx, "tcp",
				net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		},
		Batch21PublicIP: func(context.Context) *string {
			s := "203.0.113.7"
			return &s
		},
		Batch21InContainer: &inContainer,
		Batch21SourceUDP: func(context.Context, string, int) *string {
			s := "10.0.0.5"
			return &s
		},
	})
	return fx
}

func b21Do(h http.Handler, method, target, auth, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func (fx *b21Fixture) connBody(password string) string {
	return `{"host":"127.0.0.1","port":` + strconv.Itoa(fx.mock.port()) +
		`,"username":"admin","password":"` + password + `"}`
}

func (fx *b21Fixture) applyBody(dryRun bool) string {
	return `{"connection":` + fx.connBody("canary-admin") +
		`,"dryRun":` + strconv.FormatBool(dryRun) +
		`,"options":{"enableWww":true,"enableWwwSsl":false,` +
		`"allowedAddress":"10.0.0.5","restUser":"restapi",` +
		`"restPassword":"canary-rest-123","restGroup":"restgrp"}}`
}

func TestBatch21GuardMatrix7(t *testing.T) {
	fx := newB21Fixture(t, batch8GuardStore())
	paths := []struct{ method, path, body string }{
		{"POST", "/api/routers", `{"name":"Router Baru","host":"10.0.0.9","username":"admin","password":"canary-baru","validateConnection":false}`},
		{"PATCH", "/api/routers/" + b21RouterID, `{"name":"Router Ubah"}`},
		{"DELETE", "/api/routers/" + b21RouterID, ""},
		{"POST", "/api/routers/source-ip", `{"host":"10.0.0.2","extra":1}`},
		{"POST", "/api/routers/bootstrap/inspect", fx.connBody("canary-admin")},
		{"POST", "/api/routers/bootstrap/prepare", `{"host":"127.0.0.1","port":` + strconv.Itoa(fx.mock.port()) + `}`},
		{"POST", "/api/routers/bootstrap/apply", fx.applyBody(true)},
	}
	for _, p := range paths {
		if rec := b21Do(fx.handler, p.method, p.path, "", p.body); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", p.method, p.path, rec.Code)
		}
		if rec := b21Do(fx.handler, p.method, p.path, sessionJWT("user-1"), p.body); rec.Code != 403 {
			t.Errorf("user %s %s = %d, want 403", p.method, p.path, rec.Code)
		}
		rec := b21Do(fx.handler, p.method, p.path, sessionJWT("admin-1"), p.body)
		if rec.Code < 200 || rec.Code > 299 {
			t.Errorf("admin %s %s = %d %s, want 2xx", p.method, p.path, rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s cache = %q", p.path, rec.Header().Get("Cache-Control"))
		}
		if strings.Contains(rec.Body.String(), "canary") {
			t.Errorf("%s canary bocor respons: %s", p.path, rec.Body)
		}
	}
	// Audit: added/updated/deleted/provisioned saja (4);
	// source-ip/inspect/prepare nol audit.
	actions := []string{}
	for _, e := range fx.recorder.entries {
		actions = append(actions, e.Action)
	}
	want := "router-added,router-updated,router-deleted,router-provisioned"
	if strings.Join(actions, ",") != want {
		t.Errorf("audit = %v, want %s", actions, want)
	}
	// Permission sebelum validasi.
	if rec := b21Do(fx.handler, "POST", "/api/routers", sessionJWT("user-1"), `{"name":123}`); rec.Code != 403 {
		t.Errorf("user validasi = %d, want 403 dulu", rec.Code)
	}
	// Api-key read: ketujuh mutasi 403.
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	fx2 := newB21Fixture(t, fake)
	for _, p := range paths {
		if rec := b21Do(fx2.handler, p.method, p.path, token, p.body); rec.Code != 403 {
			t.Errorf("api-key read %s %s = %d, want 403", p.method, p.path, rec.Code)
		}
	}
	// Cap body 16 KiB.
	big := `{"host":"` + strings.Repeat("a", 17<<10) + `"}`
	if rec := b21Do(fx.handler, "POST", "/api/routers/source-ip", sessionJWT("admin-1"), big); rec.Code != 413 {
		t.Errorf("cap = %d, want 413", rec.Code)
	}
	if strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary bocor log: %s", fx.logs)
	}
}

func TestBatch21CrudParity(t *testing.T) {
	fx := newB21Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Create validasi mati: lastSeenAt null, Location, audit.
	rec := b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":" Router Baru ","host":"10.0.0.9:8728","username":" admin ","password":" canary-baru ","validateConnection":false}`)
	if rec.Code != 201 || rec.Header().Get("Location") != "/api/routers/"+b21RouterID {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"host":"10.0.0.9:8728"`) ||
		!strings.Contains(rec.Body.String(), `"protocol":"api"`) ||
		!strings.Contains(rec.Body.String(), `"lastSeenAt":null`) ||
		!strings.Contains(rec.Body.String(), `"name":"Router Baru"`) {
		t.Errorf("create shaping = %s", rec.Body)
	}
	plain, err := collector.DecryptCredential(fx.store.createdPw, b21SecretA)
	if err != nil || plain != " canary-baru " {
		t.Errorf("roundtrip jalur A = %q %v", plain, err)
	}
	// Strict + details urutan zod.
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"ab","host":"h","port":0,"protocol":"x","username":"u","password":"p","status":"aktif"}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Unrecognized key") ||
		!strings.Contains(rec.Body.String(), `expected one of \"rest\"|\"api\"`) {
		t.Errorf("validasi = %d %s", rec.Code, rec.Body)
	}
	// Duplikat sebelum preflight.
	fx.store.owner = b21RouterID
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"10.0.0.9","username":"admin","password":"canary"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "DUPLICATE_HOST") ||
		len(fx.preflightCalls) != 0 {
		t.Errorf("duplikat = %d %s preflight=%d", rec.Code, rec.Body, len(fx.preflightCalls))
	}
	fx.store.owner = ""
	// Invalid host 422 pesan persis.
	for host, msg := range map[string]string{
		"ftp://10.0.0.9":        "Protokol host harus http atau https.",
		"10.0.0.9/path":         "Host tidak boleh memuat path.",
		"user:pass@10.0.0.9":    "Host tidak boleh memuat username/password.",
		"10.0.0.9:0":            "Port tidak valid.",
		"10.0.0.9:99999":        "Format host tidak valid.",
		"https://10.0.0.9:8443": "",
	} {
		rec = b21Do(fx.handler, "POST", "/api/routers", admin,
			`{"name":"Router Baru","host":`+strconv.Quote(host)+
				`,"username":"admin","password":"canary","validateConnection":false}`)
		if msg == "" {
			if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"host":"10.0.0.9:8443"`) {
				t.Errorf("host %s = %d %s", host, rec.Code, rec.Body)
			}
		} else if rec.Code != 422 || !strings.Contains(rec.Body.String(), "INVALID_HOST") ||
			!strings.Contains(rec.Body.String(), msg) {
			t.Errorf("host %s = %d %s, want %q", host, rec.Code, rec.Body, msg)
		}
	}
	// Preflight gagal 400, nol insert baru.
	createdBefore := fx.store.created
	fx.preflightRes = &routerproxy.PreflightResult{OK: false,
		Code: "AUTH_FAILED", Message: "Router menolak login."}
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"10.0.0.10","username":"admin","password":"canary"}`)
	if rec.Code != 400 || fx.store.created != createdBefore {
		t.Errorf("preflight gagal = %d %s", rec.Code, rec.Body)
	}
	fx.preflightRes = nil
	// Rest + port 8728 dinormalisasi lepas sebelum preflight
	// (WRONG_PORT probe tak terjangkau dari CRUD, persis
	// legacy; hanya verify apply bisa kena).
	callsBefore := len(fx.preflightCalls)
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"10.0.0.10:8728","protocol":"rest","username":"admin","password":"canary"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"host":"10.0.0.10"`) ||
		len(fx.preflightCalls) != callsBefore+1 ||
		fx.preflightCalls[callsBefore].Port != 0 {
		t.Errorf("rest 8728 normalisasi = %d %s", rec.Code, rec.Body)
	}
	// Simulator eksplisit di live/nyata lolos persis legacy
	// (assertNoSimulator menilai mode env, bukan input);
	// demo + NODE_ENV production = 500.
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Sim","host":"10.0.0.0","username":"admin","password":"canary","mode":"simulator"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "TIMEOUT") {
		t.Errorf("simulator eksplisit live = %d %s", rec.Code, rec.Body)
	}
	fx.env["DASHBOARD_DATA"] = "demo"
	fx.env["DATA_MODE"] = ""
	fx.env["NODE_ENV"] = "production"
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Sim","host":"10.0.0.9","username":"admin","password":"canary","mode":"simulator"}`)
	if rec.Code != 500 {
		t.Errorf("simulator demo+produksi = %d %s, want 500", rec.Code, rec.Body)
	}
	fx.env["NODE_ENV"] = ""
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Sim","host":"10.0.0.255","username":"admin","password":"canary","mode":"simulator"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "AUTH_FAILED") {
		t.Errorf("simulator 255 = %d %s", rec.Code, rec.Body)
	}
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Sim","host":"10.0.0.9","username":"admin","password":"canary"}`)
	if rec.Code != 201 || strings.Contains(rec.Body.String(), `"lastSeenAt":null`) {
		t.Errorf("demo simulator lulus+lastSeen = %d %s", rec.Code, rec.Body)
	}
	fx.env["DASHBOARD_DATA"] = "live"
	fx.env["DATA_MODE"] = "nyata"
	// DEVICE_SECRET kosong jalur A 500 walau ROUTER ada.
	fx.env["DEVICE_SECRET"] = ""
	fx.env["ROUTER_SECRET_KEY"] = "kunci-b-sintetis"
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"10.0.0.11","username":"admin","password":"canary","validateConnection":false}`)
	if rec.Code != 500 {
		t.Errorf("tanpa DEVICE_SECRET = %d, want 500", rec.Code)
	}
	fx.env["DEVICE_SECRET"] = b21SecretA

	// PATCH tanpa field tertulis 500 persis legacy drizzle
	// "No values to set" (Dewi minor 1): {}, mode saja,
	// validateConnection:false saja; store tidak dipanggil.
	fx.store.updateUp = nil
	for _, body := range []string{`{}`, `{"mode":"real"}`,
		`{"validateConnection":false}`,
		`{"mode":"simulator","validateConnection":false}`} {
		rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin, body)
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), "INTERNAL_ERROR") {
			t.Errorf("patch kosong %s = %d %s, want 500 generik", body, rec.Code, rec.Body)
		}
	}
	if fx.store.updateUp != nil {
		t.Errorf("patch kosong tetap memanggil UpdateRouter21: %+v", fx.store.updateUp)
	}
	// Dekripsi selalu: kunci salah + PATCH nama 500.
	fx.env["DEVICE_SECRET"] = "kunci-salah-sintetis-32-karakter-x"
	rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin, `{"name":"Baru"}`)
	if rec.Code != 500 {
		t.Errorf("patch dekripsi selalu = %d, want 500", rec.Code)
	}
	fx.env["DEVICE_SECRET"] = b21SecretA
	// PATCH id non-UUID 404; body rusak id tak dikenal 422 dulu.
	if rec = b21Do(fx.handler, "PATCH", "/api/routers/source-ip", admin, `{}`); rec.Code != 404 {
		t.Errorf("patch literal = %d, want 404", rec.Code)
	}
	if rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21MissingID, admin, `{"name":"x"}`); rec.Code != 422 {
		t.Errorf("patch body rusak = %d, want 422 dulu", rec.Code)
	}
	if rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21MissingID, admin, `{}`); rec.Code != 404 {
		t.Errorf("patch tak dikenal = %d, want 404", rec.Code)
	}
	// PATCH port saja pada host berport diabaikan.
	enc, _ := collector.EncryptCredential("canary-lama", b21SecretA)
	fx.store.existing = &store.RouterExisting21{ID: b21RouterID,
		Name: "R", Host: "10.0.0.2:8080", Username: "admin",
		PasswordEnc: enc, Protocol: "rest", Status: "aktif"}
	rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin, `{"port":9090}`)
	if rec.Code != 200 || fx.store.updateUp.Host == nil ||
		*fx.store.updateUp.Host != "10.0.0.2:8080" {
		t.Errorf("patch port diabaikan = %d %s up=%+v", rec.Code, rec.Body, fx.store.updateUp)
	}
	fx.store.existing = nil
	// PATCH validate opt-in: absen nol preflight, true jalan.
	callsBefore = len(fx.preflightCalls)
	b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin, `{"name":"Baru"}`)
	if len(fx.preflightCalls) != callsBefore {
		t.Errorf("patch tanpa validate preflight jalan")
	}
	b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin,
		`{"validateConnection":true}`)
	if len(fx.preflightCalls) != callsBefore+1 ||
		fx.store.updateUp.LastSeenAt == nil {
		t.Errorf("patch validate = calls %d lastSeen %v",
			len(fx.preflightCalls), fx.store.updateUp.LastSeenAt)
	}

	// DELETE 409 counts, force, force bukan true, 404.
	fx.store.usage = store.RouterUsage21{Pelanggan: 2, Alert: 1, LogJaringan: 3}
	rec = b21Do(fx.handler, "DELETE", "/api/routers/"+b21RouterID, admin, "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(),
		"Router masih dipakai: 2 pelanggan, 1 alert, 3 log jaringan.") {
		t.Errorf("delete in use = %d %s", rec.Code, rec.Body)
	}
	rec = b21Do(fx.handler, "DELETE", "/api/routers/"+b21RouterID+"?force=1", admin, "")
	if rec.Code != 409 {
		t.Errorf("force=1 = %d, want 409", rec.Code)
	}
	rec = b21Do(fx.handler, "DELETE", "/api/routers/"+b21RouterID+"?force=true", admin, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"removed":{"pelanggan":2,"alert":1,"logJaringan":3}`) {
		t.Errorf("delete force = %d %s", rec.Code, rec.Body)
	}
	fx.store.usage = store.RouterUsage21{}
	if rec = b21Do(fx.handler, "DELETE", "/api/routers/"+b21MissingID, admin, ""); rec.Code != 404 {
		t.Errorf("delete tak dikenal = %d, want 404", rec.Code)
	}
	if strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary bocor log")
	}
}

func TestBatch21BootstrapMock(t *testing.T) {
	fx := newB21Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Inspect sukses shaping + serverIp dari router.
	rec := b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		fx.connBody("canary-admin"))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
		!strings.Contains(rec.Body.String(), `"version":"7.14 (stable)"`) ||
		!strings.Contains(rec.Body.String(), `"serverIp":"10.0.0.99"`) ||
		!strings.Contains(rec.Body.String(), `"serverIpSource":"router"`) ||
		strings.Contains(rec.Body.String(), `"dynamic"`) {
		t.Errorf("inspect = %d %s", rec.Code, rec.Body)
	}
	// Auth gagal 200 ok:false + audit nol (inspect).
	auditsBefore := len(fx.recorder.entries)
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		fx.connBody("canary-salah"))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"code":"AUTH_FAILED"`) ||
		!strings.Contains(rec.Body.String(), "Login ditolak:") ||
		len(fx.recorder.entries) != auditsBefore {
		t.Errorf("inspect auth = %d %s audit %d", rec.Code, rec.Body, len(fx.recorder.entries))
	}
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		fx.connBody("canary-radius"))
	if !strings.Contains(rec.Body.String(), "Login ditolak lewat RADIUS") {
		t.Errorf("inspect radius = %s", rec.Body)
	}
	// Jaringan ditolak: Tujuan + sourceIp tebakan (publik).
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		`{"host":"203.0.113.9","port":8728,"username":"admin","password":"canary-admin"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Tujuan: 203.0.113.9:8728.") ||
		!strings.Contains(rec.Body.String(), `"sourceIp":"203.0.113.7"`) {
		t.Errorf("inspect network = %d %s", rec.Code, rec.Body)
	}
	// Blocked IP literal + resolusi: nol dial.
	dialsBefore := fx.dialCalls
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		`{"host":"169.254.169.254","username":"admin","password":"canary-admin"}`)
	if !strings.Contains(rec.Body.String(), `"ok":false`) || fx.dialCalls != dialsBefore {
		t.Errorf("blocked literal = %s dial %d", rec.Body, fx.dialCalls)
	}
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/inspect", admin,
		`{"host":"evil.test","username":"admin","password":"canary-admin"}`)
	if !strings.Contains(rec.Body.String(), `"ok":false`) || fx.dialCalls != dialsBefore {
		t.Errorf("blocked resolusi = %s dial %d", rec.Body, fx.dialCalls)
	}
	// Prepare: kandidat urutan, open, inContainer localIp null.
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/prepare", admin,
		`{"host":"127.0.0.1","port":`+strconv.Itoa(fx.mock.port())+`,"extra":true}`)
	var prep struct {
		Data struct {
			Ports []struct {
				Port    int     `json:"port"`
				Open    bool    `json:"open"`
				LocalIP *string `json:"localIp"`
			} `json:"ports"`
			PublicIP    string `json:"publicIp"`
			InContainer bool   `json:"inContainer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &prep); err != nil ||
		len(prep.Data.Ports) != 3 || prep.Data.Ports[0].Port != fx.mock.port() ||
		!prep.Data.Ports[0].Open || prep.Data.Ports[0].LocalIP != nil ||
		prep.Data.Ports[1].Port != 8728 || prep.Data.PublicIP != "203.0.113.7" ||
		!prep.Data.InContainer {
		t.Errorf("prepare = %d %s", rec.Code, rec.Body)
	}
	// Source-ip shaping + validasi pesan tetap.
	rec = b21Do(fx.handler, "POST", "/api/routers/source-ip", admin,
		`{"host":" router.test ","port":8728}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`{"host":"router.test","port":8728,"sourceIp":"10.0.0.5"}`) {
		t.Errorf("source-ip = %d %s", rec.Code, rec.Body)
	}
	rec = b21Do(fx.handler, "POST", "/api/routers/source-ip", admin, `{"host":"  "}`)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(), "Isi host dengan benar.") {
		t.Errorf("source-ip validasi = %d %s", rec.Code, rec.Body)
	}
	// DryRun: plan placeholder, nol perintah tulis ke mock,
	// tetap teraudit router-provisioned.
	cmdsBefore := len(fx.mock.commands())
	auditsBefore = len(fx.recorder.entries)
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin,
		fx.applyBody(true))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "<KATA-SANDI>") ||
		strings.Contains(rec.Body.String(), "canary") ||
		len(fx.recorder.entries) != auditsBefore+1 {
		t.Errorf("dryRun = %d %s", rec.Code, rec.Body)
	}
	for _, cmd := range fx.mock.commands()[cmdsBefore:] {
		if strings.Contains(cmd, "/add") || strings.Contains(cmd, "/set") {
			t.Errorf("dryRun menulis ke mock: %s", cmd)
		}
	}
	// Apply sukses: langkah urutan, verify, groupCheck.
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin,
		fx.applyBody(false))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"verify":{"ok":true`) ||
		!strings.Contains(rec.Body.String(), `"groupCheck":{"group":"restgrp","missing":[],"fix":null}`) ||
		strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("apply = %d %s", rec.Code, rec.Body)
	}
	joined := strings.Join(fx.mock.commands(), "\n")
	for _, want := range []string{"/user/group/add", "/user/add",
		"/ip/service/set", "=address=10.0.0.5"} {
		if !strings.Contains(joined, want) {
			t.Errorf("apply mock tak memuat %q:\n%s", want, joined)
		}
	}
	// restUser = admin 422 sebelum jaringan.
	cmdsBefore = len(fx.mock.commands())
	body := strings.Replace(fx.applyBody(false), `"restUser":"restapi"`,
		`"restUser":"admin"`, 1)
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin, body)
	if rec.Code != 422 || len(fx.mock.commands()) != cmdsBefore {
		t.Errorf("restUser=admin = %d %s", rec.Code, rec.Body)
	}
	// allowedAddress longgar lolos zod (999...), sertifikat
	// wajib 422 rencana.
	body = strings.Replace(fx.applyBody(true), `"allowedAddress":"10.0.0.5"`,
		`"allowedAddress":"999.999.999.999/99"`, 1)
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin, body)
	if rec.Code != 200 {
		t.Errorf("allowedAddress longgar = %d %s", rec.Code, rec.Body)
	}
	body = strings.Replace(fx.applyBody(true), `"enableWwwSsl":false`,
		`"enableWwwSsl":true`, 1)
	rec = b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin, body)
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		"Sertifikat www-ssl wajib dipilih") {
		t.Errorf("cert wajib = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary bocor log")
	}
}

func TestBatch21BootstrapStepFailure(t *testing.T) {
	fx := newB21Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Langkah www gagal trap: sisa skipped, tanpa verify,
	// tetap 200 + teraudit.
	fx.mock.trapFor["/ip/service/set"] = "failure: canary-rest-123 bocor"
	rec := b21Do(fx.handler, "POST", "/api/routers/bootstrap/apply", admin,
		fx.applyBody(false))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":false`) ||
		strings.Contains(rec.Body.String(), `"verify"`) ||
		strings.Contains(rec.Body.String(), "canary-rest-123") ||
		!strings.Contains(rec.Body.String(), "***") {
		t.Errorf("apply langkah gagal = %d %s", rec.Code, rec.Body)
	}
	if len(fx.recorder.entries) != 1 ||
		fx.recorder.entries[0].Action != "router-provisioned" {
		t.Errorf("audit apply gagal = %+v", fx.recorder.entries)
	}
	// Merge address: www aktif + address kosong tetap kosong.
	fx2 := newB21Fixture(t, batch8GuardStore())
	fx2.mock.services[0]["disabled"] = "false"
	rec = b21Do(fx2.handler, "POST", "/api/routers/bootstrap/apply", admin,
		fx2.applyBody(true))
	if !strings.Contains(rec.Body.String(), "address=\\\"") &&
		!strings.Contains(rec.Body.String(), "address=") {
		t.Errorf("merge kosong aktif = %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "address=10.0.0.5") {
		t.Errorf("merge kosong aktif disempitkan: %s", rec.Body)
	}
	// Tolerate denied: akun existing, /user/set ditolak izin.
	fx3 := newB21Fixture(t, batch8GuardStore())
	fx3.mock.users = append(fx3.mock.users, map[string]string{
		".id": "*5", "name": "restapi", "group": "full"})
	fx3.mock.trapFor["/user/set"] = "not enough permissions"
	rec = b21Do(fx3.handler, "POST", "/api/routers/bootstrap/apply", admin,
		fx3.applyBody(false))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "dilewati: tidak ada izin") ||
		!strings.Contains(rec.Body.String(), `"verify":{"ok":true`) {
		t.Errorf("tolerate denied = %d %s", rec.Code, rec.Body)
	}
	_ = errors.New
}

func TestBatch21HostNormalize(t *testing.T) {
	cases := []struct {
		raw, protocol string
		port          *int
		useSsl        *bool
		wantHost      string
		wantProto     string
		wantPort      int
		wantErr       string
	}{
		{"10.0.0.9", "", nil, nil, "10.0.0.9", "rest", 0, ""},
		{"10.0.0.9:8728", "", nil, nil, "10.0.0.9:8728", "api", 8728, ""},
		{"10.0.0.9:8729", "rest", nil, nil, "10.0.0.9:443", "rest", 443, ""},
		{"10.0.0.9", "api", nil, nil, "10.0.0.9:8728", "api", 8728, ""},
		{"https://10.0.0.9", "api", nil, nil, "https://10.0.0.9:8729", "api", 8729, ""},
		{"https://10.0.0.9:8080", "", nil, nil, "https://10.0.0.9:8080", "rest", 8080, ""},
		{"10.0.0.9:443", "", nil, nil, "10.0.0.9:443", "rest", 443, ""},
		{"0x7f.1", "", nil, nil, "127.0.0.1", "rest", 0, ""},
		{"0177.0.0.01", "", nil, nil, "127.0.0.1", "rest", 0, ""},
		{"EXAMPLE.com.", "", nil, nil, "example.com.", "rest", 0, ""},
		{"[0:0:0:0:0:0:0:1]:8080", "", nil, nil, "[::1]:8080", "rest", 8080, ""},
		{"256.1.1.1", "", nil, nil, "", "", 0, "Format host tidak valid."},
		{"1.2.3.4.5", "", nil, nil, "", "", 0, "Format host tidak valid."},
	}
	for _, c := range cases {
		var proto *string
		if c.protocol != "" {
			proto = &c.protocol
		}
		norm, err := normalizeRouter21(c.raw, c.port, proto, c.useSsl, "")
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("%s err = %v, want %q", c.raw, err, c.wantErr)
			}
			continue
		}
		if err != nil || norm.host != c.wantHost ||
			norm.protocol != c.wantProto || norm.port != c.wantPort {
			t.Errorf("%s = %+v err %v, want %s/%s/%d",
				c.raw, norm, err, c.wantHost, c.wantProto, c.wantPort)
		}
	}
	// useSsl false + port 443 eksplisit = INVALID_HOST pesan.
	f := false
	_, err := normalizeRouter21("10.0.0.9:443", nil, nil, &f, "")
	if err == nil || !strings.Contains(err.Error(), "dipakai untuk HTTPS") {
		t.Errorf("443 tanpa ssl err = %v", err)
	}
}

// Galang P1-1/P1-2 di handler CRUD: preflight NYATA
// (Preflighter pinned) ke mock API biner yang trap-nya
// menggemakan password; lookup rebinding (pertama 127,
// berikutnya metadata) wajib lookup tepat sekali per
// probe + dial IP pertama; canary/Basic b64 nol di
// respons 400 + log, untuk password baru (POST) maupun
// password tersimpan (PATCH validate).
func TestBatch21PreflightRealPinnedCanary(t *testing.T) {
	lookups := 0
	var dialIPs []string
	fx := newB21Fixture(t, batch8GuardStore(), func(fx *b21Fixture) {
		fx.realPreflight = true
		fx.lookupOverride = func(_ context.Context, host string) ([]net.IP, error) {
			lookups++
			if lookups == 1 {
				return []net.IP{net.ParseIP("127.0.0.1")}, nil
			}
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		}
		fx.dialOverride = func(ctx context.Context, ip net.IP, port int) (net.Conn, error) {
			dialIPs = append(dialIPs, ip.String())
			d := net.Dialer{}
			return d.DialContext(ctx, "tcp",
				net.JoinHostPort("127.0.0.1", strconv.Itoa(fx.mock.port())))
		}
	})
	admin := sessionJWT("admin-1")
	// POST create protocol api: trap echo password baru.
	fx.mock.trapFor["/system/resource/print"] =
		"failure echo canary-baru-21"
	rec := b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"router.test:8728","username":"admin","password":"canary-baru-21"}`)
	if rec.Code != 400 || strings.Contains(rec.Body.String(), "canary-baru-21") ||
		!strings.Contains(rec.Body.String(), "***") {
		t.Errorf("create preflight trap canary = %d %s", rec.Code, rec.Body)
	}
	if lookups != 1 {
		t.Errorf("lookup create = %d, want tepat 1", lookups)
	}
	// PATCH validate: trap echo password TERSIMPAN
	// (canary-sandi-lama dari fixture existing).
	lookups = 0
	fx.mock.trapFor["/system/resource/print"] =
		"failure echo canary-sandi-lama"
	rec = b21Do(fx.handler, "PATCH", "/api/routers/"+b21RouterID, admin,
		`{"host":"router.test:8728","protocol":"api","validateConnection":true}`)
	if rec.Code != 400 || strings.Contains(rec.Body.String(), "canary-sandi-lama") ||
		!strings.Contains(rec.Body.String(), "***") {
		t.Errorf("patch validate trap canary tersimpan = %d %s", rec.Code, rec.Body)
	}
	if lookups != 1 {
		t.Errorf("lookup patch = %d, want tepat 1", lookups)
	}
	for _, ip := range dialIPs {
		if ip != "127.0.0.1" {
			t.Errorf("dial preflight ke %s, want IP pinned 127.0.0.1 saja", ip)
		}
	}
	if len(dialIPs) != 2 {
		t.Errorf("dial preflight = %v, want 2 koneksi mock", dialIPs)
	}
	if strings.Contains(fx.logs.String(), "canary") {
		t.Errorf("canary bocor log preflight CRUD: %s", fx.logs)
	}
	// Blocked resolusi: nol dial tambahan.
	fx.lookupOverride = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	rec = b21Do(fx.handler, "POST", "/api/routers", admin,
		`{"name":"Router Baru","host":"evil.test:8728","username":"admin","password":"canary-baru-21"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "INVALID_HOST") ||
		len(dialIPs) != 2 {
		t.Errorf("create blocked resolusi = %d %s dial %v", rec.Code, rec.Body, dialIPs)
	}
}

// Galang P2-4: publicIP21 redirect ditolak + status
// bukan 200 = nil + transport Proxy nil.
func TestBatch21PublicIP21RedirectProxyStatus(t *testing.T) {
	if tr, ok := publicIP21Client().Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Errorf("publicIP21 transport Proxy tidak nil: %#v", publicIP21Client().Transport)
	}
	if err := publicIP21Client().CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Errorf("publicIP21 redirect tidak ditolak: %v", err)
	}
	targetHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		_, _ = w.Write([]byte("203.0.113.9"))
	}))
	defer target.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("203.0.113.9"))
	})
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("203.0.113.9\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	api := &batch21API{}
	api.publicIPURL = srv.URL + "/redirect"
	if got := api.publicIP21(context.Background()); got != nil || targetHits != 0 {
		t.Errorf("publicIP redirect = %v targetHits %d, want nil/0", got, targetHits)
	}
	api.publicIPURL = srv.URL + "/status"
	if got := api.publicIP21(context.Background()); got != nil {
		t.Errorf("publicIP status 500 = %v, want nil", got)
	}
	api.publicIPURL = srv.URL + "/ok"
	if got := api.publicIP21(context.Background()); got == nil || *got != "203.0.113.9" {
		t.Errorf("publicIP ok = %v", got)
	}
}

// Dewi minor 3: deadline DNS persis legacy — ctx yang
// diterima lookup wajib ber-deadline total source-ip
// 1,5 dtk, prepare probe 2,5 dtk, tebakan failure
// (routerSourceIp lokal 2 dtk + publik 3 dtk paralel).
func TestBatch21DNSTimeoutDeadlinesLegacy(t *testing.T) {
	capture := func(deadline *time.Time) func(context.Context, string) ([]net.IP, error) {
		return func(ctx context.Context, host string) ([]net.IP, error) {
			dl, ok := ctx.Deadline()
			if !ok {
				return nil, errors.New("lookup tanpa deadline")
			}
			*deadline = dl
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
	}
	assertBound := func(name string, start, deadline time.Time, bound time.Duration) {
		t.Helper()
		got := deadline.Sub(start)
		if got <= bound-500*time.Millisecond || got > bound+100*time.Millisecond {
			t.Errorf("%s deadline DNS = %v dari mulai, want ~%v", name, got, bound)
		}
	}
	var dl time.Time
	api := &batch21API{lookup: capture(&dl)}
	start := time.Now()
	if got := api.sourceIpFor21(context.Background(), "router.test", 80); got != nil {
		t.Errorf("source-ip DNS gagal = %v, want nil", got)
	}
	assertBound("source-ip", start, dl, 1500*time.Millisecond)

	start = time.Now()
	if got := api.outboundSourceIP21(context.Background(),
		"router.test", 8728, 2500*time.Millisecond); got != nil {
		t.Errorf("prepare DNS gagal = %v, want nil", got)
	}
	assertBound("prepare", start, dl, 2500*time.Millisecond)

	// Failure: hostname (bukan literal, agar DNS jalan)
	// -> lokal 2 dtk + publik paralel (fake nil; nyata
	// 3 dtk di publicIP21), maks total 3 dtk legacy.
	notContainer := false
	api.inContainer = &notContainer
	api.publicIP = func(context.Context) *string { return nil }
	start = time.Now()
	f := api.failure21(context.Background(),
		&rosError21{"NETWORK_ERROR", "Router tidak terjangkau dari server."},
		connInput21{host: "router.test", username: "admin", password: "x"},
		rosConn21{host: "router.test", port: 8728})
	if f == nil {
		t.Fatalf("failure21 nil")
	}
	assertBound("failure lokal", start, dl, 2*time.Second)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("failure tebakan %v > 3 dtk legacy", elapsed)
	}
}
