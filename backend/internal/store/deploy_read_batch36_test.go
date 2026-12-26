package store

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Batch 36 store: env-validation demo/live +
// placeholder + nilai nol bocor, preflight mock,
// backups mock urut, dekripsi AES-GCM format
// legacy, deteksi jalur probe mock, server-status
// fixture filesystem + exec mock, fetch remote
// mock HTTP, embed install.sh sinkron repo.

func envStore36(vars map[string]string) *Batch36Store {
	return NewBatch36Store(nil, func(k string) string { return vars[k] })
}

func TestBatch36EnvValidation(t *testing.T) {
	// Demo kosong: 3 wajib kurang, 422 di handler.
	s := envStore36(map[string]string{})
	ev := s.ValidateEnv36()
	if ev.Valid || ev.Mode != "demo" || ev.TotalRequired != 3 ||
		len(ev.MissingRequired) != 3 {
		t.Fatalf("demo kosong = %+v", ev)
	}
	raw, _ := json.Marshal(ev.Obj)
	if !strings.Contains(string(raw), `"DATABASE_URL"`) {
		t.Errorf("keys hilang: %s", raw)
	}
	// Live lengkap sah; nilai secret tidak keluar.
	secret := strings.Repeat("s", 40)
	s = envStore36(map[string]string{
		"DASHBOARD_DATA":         "live",
		"DATABASE_URL":           "postgres://u:p@db-sintetis:5432/noc",
		"BETTER_AUTH_SECRET":     secret,
		"BETTER_AUTH_URL":        "http://localhost:3000",
		"DEVICE_SECRET":          strings.Repeat("d", 32),
		"REALTIME_TOKEN_SECRET":  strings.Repeat("r", 32),
		"BACKEND_URL":            "http://localhost:8080",
		"MIKROTIK_REST_HOST":     "192.0.2.1",
		"MIKROTIK_REST_USER":     "operator",
		"MIKROTIK_REST_PASSWORD": "sandi-sintetis",
	})
	ev = s.ValidateEnv36()
	if !ev.Valid || ev.Mode != "live" || ev.TotalRequired != 9 ||
		ev.ConfiguredRequired != 9 {
		t.Fatalf("live lengkap = %+v", ev)
	}
	raw, _ = json.Marshal(ev.Obj)
	if strings.Contains(string(raw), secret) ||
		strings.Contains(string(raw), "sandi-sintetis") {
		t.Errorf("nilai env bocor: %s", raw)
	}
	// Placeholder + panjang salah = invalid.
	s = envStore36(map[string]string{
		"NODE_ENV":           "production",
		"DATABASE_URL":       "bukan-url",
		"BETTER_AUTH_SECRET": "CHANGEME-" + strings.Repeat("x", 40),
		"BETTER_AUTH_URL":    "http://localhost:3000/?q=1",
		"DEVICE_SECRET":      "pendek",
	})
	ev = s.ValidateEnv36()
	if ev.Valid || ev.Mode != "live" ||
		len(ev.InvalidRequired) < 4 {
		t.Fatalf("live invalid = %+v", ev)
	}
	// Preflight: pf-env-vars mengikuti validasi,
	// 4 mock selalu lulus.
	obj, _ := envStore36(map[string]string{}).Preflight36()
	raw, _ = json.Marshal(obj)
	if !strings.Contains(string(raw), `"allCriticalPassed":false`) ||
		!strings.Contains(string(raw), "pf-disk-space") {
		t.Errorf("preflight = %s", raw)
	}
}

func TestBatch36MockDecryptDetect(t *testing.T) {
	s := envStore36(map[string]string{})
	backups := s.Backups36()
	if len(backups) != 3 {
		t.Fatalf("backups mock = %d", len(backups))
	}
	id, _ := backups[0].Get("id")
	if id != "snap-pre-deploy-v1-2" {
		t.Errorf("backups urut desc pertama = %v", id)
	}
	// Dekripsi format legacy iv:tag:ct.
	iv := []byte("123456789012")
	enc := encrypt36("kunci-sintetis", strings.Repeat("k", 32), iv)
	plain, err := decrypt36(enc, strings.Repeat("k", 32))
	if err != nil || plain != "kunci-sintetis" {
		t.Fatalf("decrypt = %q %v", plain, err)
	}
	// Kunci bukan 32 byte diturunkan SHA-256.
	enc = encrypt36("isi", "rahasia-pendek", iv)
	plain, err = decrypt36(enc, "rahasia-pendek")
	if err != nil || plain != "isi" {
		t.Fatalf("decrypt sha = %q %v", plain, err)
	}
	if _, err := decrypt36("rusak", "x"); err == nil {
		t.Errorf("decrypt rusak harus gagal")
	}
	// Deteksi: LAN, tailscale, manual, tunnel,
	// tidak terjangkau.
	ts := "100.64.0.10"
	target := &Target36{Host: "192.0.2.10", Port: 22,
		Mode: "lan", TailscaleHost: &ts}
	s.probe = func(host string, _ int) bool { return host == target.Host }
	d := s.Detect36(target)
	if mode, _ := d.Get("resolvedMode"); mode != "lan" {
		t.Errorf("detect lan = %v", mode)
	}
	s.probe = func(host string, _ int) bool { return host == ts }
	d = s.Detect36(target)
	if mode, _ := d.Get("resolvedMode"); mode != "tailscale" {
		t.Errorf("detect tailscale = %v", mode)
	}
	target.Mode = "tailscale"
	s.probe = func(string, int) bool { return true }
	d = s.Detect36(target)
	if manual, _ := d.Get("isManualOverride"); manual != true {
		t.Errorf("detect manual = %v", manual)
	}
	target.Mode = "tunnel"
	d = s.Detect36(target)
	if mode, _ := d.Get("resolvedMode"); mode != "tunnel" {
		t.Errorf("detect tunnel = %v", mode)
	}
	target.Mode = "lan"
	s.probe = func(string, int) bool { return false }
	d = s.Detect36(target)
	if reason, _ := d.Get("reason"); !strings.Contains(
		reason.(string), "Tidak terjangkau") {
		t.Errorf("detect mati = %v", reason)
	}
}

func TestBatch36ServerStatusFixture(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "releases", "v9.9"),
		filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(shared, ".rollback-target"),
		[]byte("/srv/noc/releases/v9.8\n"), 0o644)
	_ = os.WriteFile(filepath.Join(shared, "server-status.json"),
		[]byte(`{"recentErrors":["galat snapshot sintetis"]}`), 0o644)
	proc := t.TempDir()
	_ = os.WriteFile(filepath.Join(proc, "meminfo"), []byte(
		"MemTotal:       8192000 kB\nMemAvailable:   4096000 kB\n"+
			"SwapTotal:      1048576 kB\nSwapFree:        524288 kB\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proc, "loadavg"),
		[]byte("0.10 0.20 0.30 1/100 123\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proc, "uptime"),
		[]byte("12345.67 9999.0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(proc, "cpuinfo"),
		[]byte("model name\t: CPU Sintetis\n"), 0o644)
	osRelease := filepath.Join(root, "os-release")
	_ = os.WriteFile(osRelease,
		[]byte("PRETTY_NAME=\"OS Sintetis 1\"\n"), 0o644)
	s := envStore36(map[string]string{})
	s.srvRoot, s.procRoot, s.osRelease = root, proc, osRelease
	s.execLocal = func(_ context.Context, cmd string,
		_ time.Duration) string {
		switch {
		case strings.Contains(cmd, "systemctl"):
			return "active\nactive"
		case strings.Contains(cmd, "docker ps"):
			return "noc-postgres\tUp 2 hours\ngenieacs\tUp 2 hours"
		case strings.Contains(cmd, "-p err"):
			return ""
		case strings.Contains(cmd, "journalctl -u"):
			return "baris log sintetis"
		default:
			return ""
		}
	}
	// Pool nil: RecentRuns36 harus [] bukan panic
	// — ganti dengan pool nil guard di bawah.
	obj := s.ServerStatus36(context.Background())
	raw, _ := json.Marshal(obj)
	for _, want := range []string{`"activeVersion":"v9.9"`,
		`"rollbackTarget":"v9.8"`, `"os":"OS Sintetis 1"`,
		`"model":"CPU Sintetis"`, `"web":"active"`,
		`"postgres":"active"`, "galat snapshot sintetis",
		"baris log sintetis"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("server-status kurang %s: %s", want, raw)
		}
	}
}

func TestBatch36FetchRemoteInstall(t *testing.T) {
	var gotToken string
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			gotToken = r.Header.Get("x-monitor-token")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer server.Close()
	s := envStore36(map[string]string{})
	status, body, jsErr := s.FetchRemote36(context.Background(),
		server.URL+"/api/deploy/server-status", "tok-sintetis",
		2*time.Second)
	if status != 200 || jsErr != "" ||
		!bytes.Contains(body, []byte(`"ok":true`)) ||
		gotToken != "tok-sintetis" {
		t.Fatalf("fetch = %d %s %q token=%q", status, body, jsErr, gotToken)
	}
	// Gagal jaringan = fetch failed (hint legacy).
	_, _, jsErr = s.FetchRemote36(context.Background(),
		"http://127.0.0.1:1/x", "", 2*time.Second)
	if jsErr != "fetch failed" {
		t.Errorf("fetch gagal = %q", jsErr)
	}
	// Embed sinkron byte-identik scripts/install.sh
	// bila pohon repo utuh ada.
	repoScript := filepath.Join("..", "..", "..", "scripts",
		"install.sh")
	if raw, err := os.ReadFile(repoScript); err == nil {
		if !bytes.Equal(raw, s.InstallScript36()) {
			t.Errorf("embed install.sh drift dari scripts/install.sh")
		}
	}
	if len(s.InstallScript36()) == 0 {
		t.Errorf("embed install.sh kosong")
	}
}

// Regresi P1/P2 Galang: cap body remote, token
// lepas redirect lintas host (tetap di host sama),
// error parse URL generik tanpa gema canary,
// handshake SSH target diam dibatalkan ctx, cap
// stdout SSH.
func TestBatch36FetchRemoteHardening(t *testing.T) {
	s := envStore36(map[string]string{})
	// Body lewat cap 4 MiB = fetch failed.
	big := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(make([]byte, maxRemoteBody36+1))
		}))
	defer big.Close()
	if _, body, jsErr := s.FetchRemote36(context.Background(),
		big.URL, "", 5*time.Second); jsErr != "fetch failed" ||
		body != nil {
		t.Errorf("cap body remote = %q len=%d", jsErr, len(body))
	}
	// Redirect lintas host: token tidak ikut.
	var crossToken string
	crossSeen := false
	target := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			crossToken, crossSeen = r.Header.Get("x-monitor-token"), true
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer target.Close()
	redir := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/x", http.StatusFound)
		}))
	defer redir.Close()
	if status, _, jsErr := s.FetchRemote36(context.Background(),
		redir.URL, "tok-canary-36", 2*time.Second); status != 200 ||
		jsErr != "" || !crossSeen || crossToken != "" {
		t.Errorf("redirect lintas host = %d %q token=%q seen=%v",
			status, jsErr, crossToken, crossSeen)
	}
	// Redirect host sama: token tetap terkirim.
	var sameToken string
	same := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/awal" {
				http.Redirect(w, r, "/akhir", http.StatusFound)
				return
			}
			sameToken = r.Header.Get("x-monitor-token")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer same.Close()
	if status, _, _ := s.FetchRemote36(context.Background(),
		same.URL+"/awal", "tok-canary-36", 2*time.Second); status != 200 ||
		sameToken != "tok-canary-36" {
		t.Errorf("redirect host sama = %d token=%q", status, sameToken)
	}
	// URL rusak: pesan generik, canary tidak digemakan.
	_, _, jsErr := s.FetchRemote36(context.Background(),
		"http://user:canary-parse-36@%zz/x", "", time.Second)
	if jsErr != "Failed to parse URL" ||
		strings.Contains(jsErr, "canary-parse-36") {
		t.Errorf("parse URL = %q", jsErr)
	}
}

func TestBatch36SSHHandshakeSilent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close() // diam: banner tidak pernah dikirim
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	s := envStore36(map[string]string{})
	ctx, cancel := context.WithTimeout(context.Background(),
		300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = s.sshExecReal36(ctx,
		Target36{Host: "127.0.0.1", Port: port, SSHUser: "operator"},
		Decrypted36{Password: "sandi-sintetis"}, "127.0.0.1", "true")
	if err == nil {
		t.Fatalf("handshake diam harus gagal")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("handshake diam menggantung %v", elapsed)
	}
	// Cap stdout: kelebihan ditandai truncated.
	buf := &cappedBuffer36{limit: 8}
	if n, _ := buf.Write([]byte("123456789012")); n != 12 ||
		buf.buf.Len() != 8 || !buf.truncated {
		t.Errorf("cappedBuffer = n=%d len=%d trunc=%v",
			n, buf.buf.Len(), buf.truncated)
	}
}
