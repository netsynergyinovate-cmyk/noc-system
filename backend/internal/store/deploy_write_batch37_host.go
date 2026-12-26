package store

// Batch 37 sisi host: SSH test/exec/script, dry-run,
// rollback manual, execute runner 9 langkah, build
// bundle lokal, upload SFTP, sinkron config, versi
// app, fetch remote feature-markers write. Semua
// persis legacy termasuk sudoers NOPASSWD, host-key
// TOFU bila fingerprint kosong, perintah bebas,
// keluaran step tail 15000. Cap stdout/stderr SSH
// 4 MiB per aliran (Q11 deviasi tercatat, legacy
// tanpa cap; lewat cap = galat, bukan potong
// diam-diam). Seam mock di Batch36Store khusus tes.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"noc-isp/backend/internal/fase1"
)

const maxSSHOutput37 = 4 << 20

// --- fingerprint kunci privat ---

// parseSigner37: passphrase pada kunci tak
// terenkripsi diabaikan ssh2 legacy; Go menolak
// "key is not password protected" (korpus
// key-sah-passphrase + cred-key).
func parseSigner37(keyText, passphrase string) (ssh.Signer, error) {
	if passphrase == "" {
		return ssh.ParsePrivateKey([]byte(keyText))
	}
	signer, err := ssh.ParsePrivateKeyWithPassphrase(
		[]byte(keyText), []byte(passphrase))
	if err != nil && strings.Contains(err.Error(),
		"key is not password protected") {
		return ssh.ParsePrivateKey([]byte(keyText))
	}
	return signer, err
}

func computeFingerprint37(keyText, passphrase string) (string, error) {
	signer, err := parseSigner37(keyText, passphrase)
	if err != nil {
		return "", fmt.Errorf(
			"Kunci privat SSH tidak valid atau passphrase salah: %s",
			err.Error())
	}
	sum := sha256.Sum256(signer.PublicKey().Marshal())
	return "SHA256:" + strings.TrimRight(
		base64.StdEncoding.EncodeToString(sum[:]), "="), nil
}

// --- SSH client bersama ---

func sshConfig37(t Target36, c Decrypted36, readyTimeout time.Duration,
	seen *string) (*ssh.ClientConfig, error) {
	var methods []ssh.AuthMethod
	if c.PrivateKey != "" {
		signer, err := parseSigner37(c.PrivateKey, c.Passphrase)
		if err != nil {
			return nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		methods = append(methods, ssh.Password(c.Password),
			ssh.KeyboardInteractive(func(_, _ string,
				questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = c.Password
				}
				return answers, nil
			}))
	}
	return &ssh.ClientConfig{
		User: t.SSHUser, Auth: methods, Timeout: readyTimeout,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			sum := sha256.Sum256(key.Marshal())
			fp := "SHA256:" + strings.TrimRight(
				base64.StdEncoding.EncodeToString(sum[:]), "=")
			if seen != nil {
				*seen = fp
			}
			if t.HostKeyFingerprint != nil &&
				*t.HostKeyFingerprint != "" &&
				fp != *t.HostKeyFingerprint {
				return errors.New("host key berubah: " + fp)
			}
			return nil
		},
	}, nil
}

// sshErrorText37 memetakan galat Go ke teks ssh2/
// Node legacy yang keluar di details/error route
// (korpus host-mati/sandi-salah/key-rusak/
// fingerprint/port-negatif).
func sshErrorText37(err error, host string, port int) string {
	msg := err.Error()
	switch {
	case port < 0 || port > 65535:
		return fmt.Sprintf("Port should be >= 0 and < 65536. Received type number (%d).", port)
	case strings.Contains(msg, "connection refused"):
		return fmt.Sprintf("connect ECONNREFUSED %s:%d", host, port)
	case strings.Contains(msg, "unable to authenticate") ||
		strings.Contains(msg, "no supported methods remain"):
		return "All configured authentication methods failed"
	case strings.Contains(msg, "host key berubah"):
		return "Host denied (verification failed)"
	case msg == "ssh: no key found":
		return "Cannot parse privateKey: Unsupported key format"
	default:
		return msg
	}
}

func dialSSH37(ctx context.Context, t Target36, c Decrypted36,
	host string, readyTimeout time.Duration,
	seen *string) (*ssh.Client, net.Conn, error) {
	if t.Port < 0 || t.Port > 65535 {
		return nil, nil, errors.New(sshErrorText37(
			errors.New("invalid port"), host, t.Port))
	}
	config, err := sshConfig37(t, c, readyTimeout, seen)
	if err != nil {
		return nil, nil, err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(t.Port))
	dialer := net.Dialer{Timeout: readyTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(readyTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	close(done)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return ssh.NewClient(sshConn, chans, reqs), conn, nil
}

// classifySSH37 persis classifySshError (pesan/
// kategori), pemetaan galat Go ke kelas ssh2.
func classifySSH37(err error, host, mode string) (string, string) {
	msg := err.Error()
	lower := strings.ToLower(msg)
	isTailscale := mode == "tailscale" ||
		strings.HasPrefix(host, "100.") ||
		strings.Contains(host, ".ts.net") ||
		strings.Contains(host, "tailscale")
	if strings.Contains(lower, "hostkey") ||
		strings.Contains(lower, "host key") {
		return "HOST_KEY_CHANGED",
			"Host key SERVER NATIVE berubah dari yang tercatat sebelumnya. Kemungkinan adanya serangan spoofing/MITM atau server telah diinstal ulang."
	}
	if strings.Contains(msg, "authentication methods failed") ||
		strings.Contains(lower, "unable to authenticate") ||
		strings.Contains(msg, "Encrypted private key") ||
		strings.Contains(msg, "Bad passphrase") ||
		strings.Contains(lower, "passphrase") ||
		strings.Contains(msg, "Permission denied") ||
		strings.Contains(lower, "no supported methods remain") {
		return "AUTH_FAILED",
			"Kunci SSH atau passphrase ditolak oleh SERVER NATIVE. Periksa user SSH dan pastikan public key sudah ada di ~/.ssh/authorized_keys server."
	}
	unreachable := strings.Contains(lower, "timed out") ||
		strings.Contains(lower, "timeout") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "no such host") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "i/o timeout")
	if isTailscale && unreachable {
		return "TAILSCALE_INACTIVE",
			"Tailscale tidak aktif atau tidak terhubung. Antarmuka Tailscale lokal belum menyala, MagicDNS tidak merespons, atau SERVER NATIVE offline dari tailnet."
	}
	if unreachable {
		return "HOST_UNREACHABLE",
			fmt.Sprintf("Host %s tidak terjangkau. Periksa kabel LAN, subnet, firewall, atau apakah server tujuan dalam keadaan menyala.", host)
	}
	return "UNKNOWN", "Koneksi SSH gagal: " + msg
}

// sshTestReal37 persis testSshConnection: timeout
// 7 dtk, TOFU bila fingerprint kosong (ssh/test
// target rakitan selalu tanpa fingerprint),
// fingerprint hasil tidak disimpan route.
func (s *Batch36Store) sshTestReal37(ctx context.Context, t Target36,
	c Decrypted36, host string, timeout time.Duration) *Obj {
	start := time.Now()
	latency := func() int64 { return time.Since(start).Milliseconds() }
	testCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	seen := ""
	client, _, err := dialSSH37(testCtx, t, c, host, timeout, &seen)
	if err != nil {
		if testCtx.Err() != nil && ctx.Err() == nil {
			isTailscale := t.Mode == "tailscale" ||
				strings.HasPrefix(host, "100.")
			if isTailscale {
				return NewObj().Set("success", false).
					Set("category", "TAILSCALE_INACTIVE").
					Set("message", "Waktu koneksi SSH ke Tailscale habis (timeout 7s). Tailscale mungkin tidak aktif.").
					Set("latencyMs", latency())
			}
			return NewObj().Set("success", false).
				Set("category", "HOST_UNREACHABLE").
				Set("message", fmt.Sprintf("Waktu koneksi SSH ke %s:%d habis (timeout 7s). Host tidak merespons.", host, t.Port)).
				Set("latencyMs", latency())
		}
		category, message := classifySSH37(err, host, t.Mode)
		details := sshErrorText37(err, host, t.Port)
		if category == "UNKNOWN" {
			message = "Koneksi SSH gagal: " + details
		}
		return NewObj().Set("success", false).
			Set("category", category).Set("message", message).
			Set("details", details).Set("latencyMs", latency())
	}
	_ = client.Close()
	obj := NewObj().Set("success", true).
		Set("message", fmt.Sprintf("Koneksi SSH berhasil ke %s@%s:%d.",
			t.SSHUser, host, t.Port)).
		Set("latencyMs", latency())
	if seen != "" {
		obj.Set("serverHostKeyFingerprint", seen)
	}
	return obj
}

// TestSSH37 lewat seam.
func (s *Batch36Store) TestSSH37(ctx context.Context, t *Target36,
	c *Decrypted36, host string) *Obj {
	return s.sshTest37(ctx, *t, *c, host, 7*time.Second)
}

type cappedWriter37 struct {
	buf        bytes.Buffer
	limit      int
	truncated  bool
	onOutput   func(string)
	onOverflow func()
	mu         sync.Mutex
}

// Write membatasi buffer DAN onOutput pada limit
// yang sama (P2-1 Galang): potongan sesudah cap
// tidak diteruskan ke stepLogger, dan onOverflow
// (tutup sesi SSH) dipanggil sekali saat cap
// terlampaui supaya remote pembanjir diputus,
// bukan ditampung sampai timeout.
func (c *cappedWriter37) Write(p []byte) (int, error) {
	c.mu.Lock()
	var forward []byte
	overflow := false
	if room := c.limit - c.buf.Len(); room > 0 {
		if len(p) > room {
			forward = p[:room]
			overflow = !c.truncated
			c.truncated = true
		} else {
			forward = p
		}
		c.buf.Write(forward)
	} else if len(p) > 0 {
		overflow = !c.truncated
		c.truncated = true
	}
	onOutput, onOverflow := c.onOutput, c.onOverflow
	c.mu.Unlock()
	if onOutput != nil && len(forward) > 0 {
		onOutput(string(forward))
	}
	if overflow && onOverflow != nil {
		onOverflow()
	}
	return len(p), nil
}

func (c *cappedWriter37) isTruncated() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.truncated
}

// sshRunReal37 persis executeSshCommand/Script:
// timer timeout sejak connect (readyTimeout 10
// dtk), kode keluar bukan nol tetap resolve,
// timeout error menyertakan perintah (exec) /
// tanpa perintah (script stdin).
func (s *Batch36Store) sshRunReal37(ctx context.Context, t Target36,
	c Decrypted36, host, command string, stdin *string,
	timeout time.Duration, onOutput func(string)) (int, string, string, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, _, err := dialSSH37(runCtx, t, c, host, 10*time.Second, nil)
	if err != nil {
		if runCtx.Err() != nil && ctx.Err() == nil {
			return 0, "", "", timeoutError37(command, stdin, timeout)
		}
		return 0, "", "", errors.New(sshErrorText37(err, host, t.Port))
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return 0, "", "", err
	}
	defer session.Close()
	var closeOnce sync.Once
	closeSession := func() {
		closeOnce.Do(func() {
			_ = session.Close()
			_ = client.Close()
		})
	}
	stdout := &cappedWriter37{limit: maxSSHOutput37,
		onOutput: onOutput, onOverflow: closeSession}
	stderr := &cappedWriter37{limit: maxSSHOutput37,
		onOutput: onOutput, onOverflow: closeSession}
	session.Stdout = stdout
	session.Stderr = stderr
	if stdin != nil {
		session.Stdin = strings.NewReader(*stdin)
	}
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case <-runCtx.Done():
		_ = session.Close()
		_ = client.Close()
		if ctx.Err() != nil {
			return 0, "", "", ctx.Err()
		}
		return 0, "", "", timeoutError37(command, stdin, timeout)
	case err := <-done:
		if stdout.isTruncated() || stderr.isTruncated() {
			return 0, "", "", errors.New(
				"keluaran SSH melebihi cap 4 MiB")
		}
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				return exitErr.ExitStatus(), stdout.buf.String(),
					stderr.buf.String(), nil
			}
			return 0, "", "", err
		}
		return 0, stdout.buf.String(), stderr.buf.String(), nil
	}
}

func timeoutError37(command string, stdin *string,
	timeout time.Duration) error {
	secs := strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64)
	if stdin != nil {
		return fmt.Errorf("Skrip SSH melampaui batas waktu (%s detik)", secs)
	}
	return fmt.Errorf("Perintah SSH melampaui batas waktu (%s detik): %s",
		secs, command)
}

// ExecSSH37 / ScriptSSH37 lewat seam.
func (s *Batch36Store) ExecSSH37(ctx context.Context, t *Target36,
	c *Decrypted36, host, command string, timeout time.Duration,
	onOutput func(string)) (int, string, string, error) {
	return s.sshRun37(ctx, *t, *c, host, command, nil, timeout, onOutput)
}
func (s *Batch36Store) ScriptSSH37(ctx context.Context, t *Target36,
	c *Decrypted36, host, command, stdin string, timeout time.Duration,
	onOutput func(string)) (int, string, string, error) {
	return s.sshRun37(ctx, *t, *c, host, command, &stdin, timeout, onOutput)
}

// --- fetch remote feature-markers write ---

// checkRedirect37: redirect diikuti maks 20;
// token dilepas lintas host DAN pada downgrade
// https->http host sama (P2-5 Galang, deviasi
// aman: token tidak pernah plaintext sesudah
// pernah https).
func checkRedirect37(req *http.Request,
	via []*http.Request) error {
	if len(via) >= 21 {
		return errors.New("fetch failed")
	}
	// Fetch legacy: 301/302 hanya POST yang menjadi
	// GET; PATCH/DELETE dipertahankan beserta body
	// (korpus redirect-same/loop). Go bawaan
	// mengubah semua method menjadi GET.
	if len(via) > 0 && req.Response != nil &&
		(req.Response.StatusCode == http.StatusMovedPermanently ||
			req.Response.StatusCode == http.StatusFound) &&
		(via[0].Method == http.MethodPatch ||
			via[0].Method == http.MethodDelete) {
		req.Method = via[0].Method
		if via[0].GetBody != nil {
			body, err := via[0].GetBody()
			if err == nil {
				req.Body = body
				req.ContentLength = via[0].ContentLength
				req.GetBody = via[0].GetBody
			}
		}
		if ct := via[0].Header.Get("Content-Type"); ct != "" {
			req.Header.Set("Content-Type", ct)
		}
	}
	if len(via) > 0 {
		prev := via[len(via)-1].URL
		if req.URL.Host != via[0].URL.Host ||
			(prev.Scheme == "https" && req.URL.Scheme == "http") ||
			(via[0].URL.Scheme == "https" &&
				req.URL.Scheme == "http") {
			req.Header.Del("x-monitor-token")
		}
	}
	return nil
}

// fetchRemote37 PATCH/DELETE persis fetch legacy:
// tanpa timeout khusus (ctx pemanggil/proxy yang
// membatasi), redirect diikuti maks 20, token
// dilepas lintas host/downgrade skema (deviasi
// aman), cap body 4 MiB.
func (s *Batch36Store) fetchRemote37(ctx context.Context, method,
	rawURL, token string, body []byte) (int, []byte, string) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil || req.URL.Host == "" || req.URL.User != nil {
		return 0, nil, "Failed to parse URL"
	}
	if body != nil {
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
	}
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("x-monitor-token", token)
	}
	client := &http.Client{CheckRedirect: checkRedirect37}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, "fetch failed"
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxRemoteBody36+1))
	if err != nil || len(raw) > maxRemoteBody36 {
		return 0, nil, "fetch failed"
	}
	return res.StatusCode, raw, ""
}

func (s *Batch36Store) FetchRemoteWrite37(ctx context.Context, method,
	rawURL, token string, body []byte) (int, []byte, string) {
	return s.fetch37(ctx, method, rawURL, token, body)
}

// --- versi app ---

// appVersionReal37 persis getAppVersion: package.json
// cwd (fallback 1.0.0.0), git rev-parse --short
// HEAD (fallback local), fullVersion = semver.
func (s *Batch36Store) appVersionReal37() (string, string) {
	semver := "1.0.0.0"
	root := s.cwd37
	if root == "" {
		root, _ = os.Getwd()
	}
	if raw, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &pkg) == nil && pkg.Version != "" {
			semver = pkg.Version
		}
	}
	commit := "local"
	// P2-4 Galang: git ber-deadline + env allowlist,
	// git menggantung tidak menahan handler.
	ctx, cancel := context.WithTimeout(
		context.Background(), gitTimeout37)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git",
		"rev-parse", "--short", "HEAD")
	cmd.Dir = root
	cmd.Env = buildEnv37(nil)
	cmd.WaitDelay = 2 * time.Second
	if out, err := cmd.Output(); err == nil &&
		strings.TrimSpace(string(out)) != "" {
		commit = strings.TrimSpace(string(out))
	}
	return semver, commit
}

func (s *Batch36Store) AppVersion37() string {
	semver, _ := s.appVersion37()
	return semver
}

var versionRegex37 = regexp.MustCompile(`^[a-zA-Z0-9._+-]+$`)

func sanitizeVersion37(v string) (string, error) {
	clean := fase1.JSTrim(v)
	if clean == "" {
		return "", nil
	}
	if !versionRegex37.MatchString(clean) {
		return "", fmt.Errorf("Format versi %q tidak aman.", clean)
	}
	return clean, nil
}

// --- dry-run ---

// DryRun37 persis runDryRun: INSERT run uji/
// berjalan (memblokir execute), test SSH 7 dtk,
// 6 cek berurutan, UPDATE berhasil/gagal,
// pendingMigrations selalu [].
func (s *Batch36Store) DryRun37(ctx context.Context, t *Target36,
	c *Decrypted36, host string) (*Obj, error) {
	version := s.AppVersion37()
	var runID string
	err := s.pool.QueryRow(ctx,
		`INSERT INTO deploy_runs (target_id, versi, jenis, status,
		 dijalankan_oleh) VALUES ($1,$2,'uji','berjalan','Operator')
		 RETURNING id::text`, t.ID, version).Scan(&runID)
	if err != nil {
		return nil, err
	}
	checks := []any{}
	ready := true
	add := func(id, name, status, detail string) {
		checks = append(checks, NewObj().Set("id", id).
			Set("name", name).Set("status", status).
			Set("detail", detail))
	}
	sshTest := s.TestSSH37(ctx, t, c, host)
	success, _ := sshTest.Get("success")
	if success != true {
		ready = false
		msg, _ := sshTest.Get("message")
		add("check-ssh", "Koneksi SSH ke SERVER NATIVE", "gagal",
			fmt.Sprint(msg))
		_, _ = s.pool.Exec(ctx,
			`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
			runID, s.now())
		return NewObj().Set("ready", false).Set("version", version).
			Set("checks", checks).Set("pendingMigrations", []any{}).
			Set("evaluatedAt", iso36(s.now())), nil
	}
	latency, _ := sshTest.Get("latencyMs")
	add("check-ssh", "Koneksi SSH ke SERVER NATIVE", "lulus",
		fmt.Sprintf("Koneksi SSH berhasil (%vms).", latency))
	exec60 := func(command string) (int, string, string, error) {
		return s.ExecSSH37(ctx, t, c, host, command,
			60*time.Second, nil)
	}
	// 2. Runtime
	if _, stdout, stderr, err := exec60("node -v; go version"); err != nil {
		ready = false
		add("check-runtimes", "Runtime Native (Node.js & Go)", "gagal",
			err.Error())
	} else {
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		nodeVer := "tidak ditemukan"
		goVer := "tidak ditemukan"
		if len(lines) > 0 && lines[0] != "" {
			nodeVer = lines[0]
		}
		if len(lines) > 1 && lines[1] != "" {
			goVer = lines[1]
		}
		if strings.HasPrefix(nodeVer, "v") {
			add("check-runtimes", "Runtime Native (Node.js & Go)",
				"lulus", fmt.Sprintf("Node: %s, Go: %s", nodeVer, goVer))
		} else {
			ready = false
			detail := stderr
			if detail == "" {
				detail = nodeVer
			}
			add("check-runtimes", "Runtime Native (Node.js & Go)",
				"gagal", "Node.js tidak terdeteksi di server: "+detail)
		}
	}
	// 3. Disk
	diskSpaceMb := int64(0)
	if _, stdout, _, err := exec60("df -m /srv/noc 2>/dev/null || df -m /"); err != nil {
		add("check-disk", "Ruang Disk Server", "peringatan",
			"Tidak dapat memeriksa disk: "+err.Error())
	} else {
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) > 1 {
			parts := strings.Fields(strings.TrimSpace(lines[1]))
			if len(parts) > 3 {
				diskSpaceMb, _ = strconv.ParseInt(parts[3], 10, 64)
			}
		}
		switch {
		case diskSpaceMb >= 2000:
			add("check-disk", "Ruang Disk Server", "lulus",
				fmt.Sprintf("Tersedia %d MB (cukup untuk rilis baru dan backup database).", diskSpaceMb))
		case diskSpaceMb >= 800:
			add("check-disk", "Ruang Disk Server", "peringatan",
				fmt.Sprintf("Tersedia %d MB (mendekati batas minimum 1000 MB).", diskSpaceMb))
		default:
			ready = false
			add("check-disk", "Ruang Disk Server", "gagal",
				fmt.Sprintf("Ruang disk tidak mencukupi: hanya %d MB tersedia (minimal 1000 MB).", diskSpaceMb))
		}
	}
	// 4. Direktori
	dirCmd := "test -d /srv/noc/releases && test -d /srv/noc/shared && test -d /srv/noc/backups && test -w /srv/noc/releases && echo 'OK' || echo 'FAIL'"
	if _, stdout, _, err := exec60(dirCmd); err != nil {
		ready = false
		add("check-dirs", "Direktori & Izin Tulis (/srv/noc)", "gagal",
			err.Error())
	} else if strings.Contains(stdout, "OK") {
		add("check-dirs", "Direktori & Izin Tulis (/srv/noc)", "lulus",
			"Direktori releases, shared, dan backups tersedia dan dapat ditulis.")
	} else {
		ready = false
		add("check-dirs", "Direktori & Izin Tulis (/srv/noc)", "gagal",
			"Direktori /srv/noc/releases, shared, atau backups belum ada atau izin tulis ditolak.")
	}
	// 5. PostgreSQL docker
	dbCmd := strings.Join([]string{
		`PG_CONTAINER=$(grep -E "^POSTGRES_CONTAINER=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`if [ -z "$PG_CONTAINER" ]; then PG_CONTAINER=$(docker ps --filter "name=noc-postgres" --format "{{.Names}}" | head -n1); fi`,
		`if [ -z "$PG_CONTAINER" ]; then PG_CONTAINER=$(docker ps --filter "publish=5432" --format "{{.Names}}" | head -n1); fi`,
		`if [ -n "$PG_CONTAINER" ]; then`,
		`  echo "CONTAINER:$PG_CONTAINER"`,
		`  docker exec "$PG_CONTAINER" pg_isready 2>/dev/null || echo "NOT_READY"`,
		`else`,
		`  echo "NO_CONTAINER"`,
		`fi`,
	}, "\n")
	if _, stdout, _, err := s.ScriptSSH37(ctx, t, c, host, "bash -s",
		dbCmd, 60*time.Second, nil); err != nil {
		ready = false
		add("check-db", "PostgreSQL di Docker Server", "gagal", err.Error())
	} else if strings.Contains(stdout, "CONTAINER:") &&
		!strings.Contains(stdout, "NOT_READY") {
		cName := ""
		if parts := strings.SplitN(stdout, "CONTAINER:", 2); len(parts) == 2 {
			cName = strings.TrimSpace(strings.SplitN(parts[1], "\n", 2)[0])
		}
		add("check-db", "PostgreSQL di Docker Server", "lulus",
			fmt.Sprintf("Kontainer PostgreSQL terdeteksi aktif dan menerima koneksi (%s).", cName))
	} else {
		ready = false
		add("check-db", "PostgreSQL di Docker Server", "gagal",
			"Kontainer Docker PostgreSQL (noc-postgres / port 5432) tidak ditemukan atau belum siap menerima koneksi di server.")
	}
	// 6. DEVICE_SECRET (nilai remote hanya di memori,
	// dibandingkan hash 8 hex, tidak keluar respons)
	if local := s.env("DEVICE_SECRET"); local != "" {
		func() {
			localSum := sha256.Sum256([]byte(local))
			localHash := hex.EncodeToString(localSum[:])[:8]
			_, stdout, _, err := exec60(
				"grep -E '^DEVICE_SECRET=' /srv/noc/shared/.env 2>/dev/null || true")
			if err != nil {
				return // non-fatal persis legacy
			}
			if strings.HasPrefix(stdout, "DEVICE_SECRET=") {
				remote := strings.TrimSpace(
					strings.TrimPrefix(stdout, "DEVICE_SECRET="))
				remoteSum := sha256.Sum256([]byte(remote))
				remoteHash := hex.EncodeToString(remoteSum[:])[:8]
				if localHash == remoteHash {
					add("check-device-secret",
						"Konsistensi Kunci Enkripsi DEVICE_SECRET", "lulus",
						"Kunci DEVICE_SECRET di server selaras dengan localhost (kredensial terenkripsi aman ditransfer).")
				} else {
					ready = false
					add("check-device-secret",
						"Konsistensi Kunci Enkripsi DEVICE_SECRET", "gagal",
						"DEVICE_SECRET di /srv/noc/shared/.env berbeda dengan localhost. Sandi perangkat router/OLT akan gagal didekripsi di server.")
				}
			} else {
				ready = false
				add("check-device-secret",
					"Konsistensi Kunci Enkripsi DEVICE_SECRET", "gagal",
					"DEVICE_SECRET belum disetel di /srv/noc/shared/.env. Server tidak akan bisa mendekripsi password router dan OLT.")
			}
		}()
	}
	// 7. systemd
	if _, stdout, _, err := exec60(
		"sudo -n systemctl is-enabled noc-web noc-backend 2>/dev/null || true"); err != nil {
		add("check-systemd", "Unit systemd (noc-web & noc-backend)",
			"lulus", "Unit systemd akan dipasang/di-restart saat deploy rilis.")
	} else {
		detail := strings.ReplaceAll(strings.TrimSpace(stdout), "\n", ", ")
		if detail == "" {
			detail = "tersedia"
		}
		add("check-systemd", "Unit systemd (noc-web & noc-backend)",
			"lulus", "Status unit systemd: "+detail)
	}
	status := "gagal"
	if ready {
		status = "berhasil"
	}
	_, _ = s.pool.Exec(ctx,
		`UPDATE deploy_runs SET status=$2, selesai=$3 WHERE id=$1`,
		runID, status, s.now())
	return NewObj().Set("ready", ready).Set("version", version).
		Set("checks", checks).Set("pendingMigrations", []any{}).
		Set("diskSpaceMb", diskSpaceMb).
		Set("evaluatedAt", iso36(s.now())), nil
}

// --- single-flight + rollback manual ---

func (s *Batch36Store) tryDeployLock37() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deployInProgress {
		return false
	}
	s.deployInProgress = true
	return true
}
func (s *Batch36Store) deployUnlock37() {
	s.mu.Lock()
	s.deployInProgress = false
	s.mu.Unlock()
}

// Rollback37 persis executeManualRollback: boolean
// memori sibuk = throw (500 envelope route), versi
// ilegal throw, .. lolos regex, cek dir, swap,
// restart, INSERT run + releases aktif semua baris
// versi itu lintas target, tanpa health check.
func (s *Batch36Store) Rollback37(ctx context.Context, t *Target36,
	c *Decrypted36, targetVersion, userEmail, host string) (bool, string, error) {
	if !s.tryDeployLock37() {
		return false, "", errors.New(
			"Proses deploy atau rollback lain sedang berlangsung. Tunggu hingga selesai.")
	}
	defer s.deployUnlock37()
	version, err := sanitizeVersion37(targetVersion)
	if err != nil {
		return false, "", err
	}
	if version == "" {
		return false, "Nomor versi rollback tidak valid.", nil
	}
	releasePath := "/srv/noc/releases/" + version
	_, stdout, _, err := s.ExecSSH37(ctx, t, c, host,
		fmt.Sprintf("test -d %q && echo 'EXISTS' || echo 'MISSING'", releasePath),
		60*time.Second, nil)
	if err != nil {
		return false, "", err
	}
	if !strings.Contains(stdout, "EXISTS") {
		return false, fmt.Sprintf(
			"Direktori rilis %s tidak ditemukan di server.", releasePath), nil
	}
	code, _, stderr, err := s.ExecSSH37(ctx, t, c, host,
		fmt.Sprintf("ln -sfn %q /srv/noc/current.tmp && mv -Tf /srv/noc/current.tmp /srv/noc/current", releasePath),
		60*time.Second, nil)
	if err != nil {
		return false, "", err
	}
	if code != 0 {
		return false, "Gagal menukar symlink: " + stderr, nil
	}
	code, _, stderr, err = s.ExecSSH37(ctx, t, c, host,
		"sudo -n systemctl restart noc-web noc-backend",
		60*time.Second, nil)
	if err != nil {
		return false, "", err
	}
	if code != 0 {
		return false, "Gagal me-restart layanan: " + stderr, nil
	}
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO deploy_runs (target_id, versi, jenis, status,
		 otomatis, dijalankan_oleh, selesai)
		 VALUES ($1,$2,'rollback','berhasil',false,$3,$4)`,
		t.ID, version, userEmail, s.now()); err != nil {
		return false, "", err
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE deploy_releases SET aktif=false WHERE target_id=$1`,
		t.ID); err != nil {
		return false, "", err
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE deploy_releases SET aktif=true WHERE versi=$1`,
		version); err != nil {
		return false, "", err
	}
	return true, fmt.Sprintf(
		"Rollback manual ke versi %s berhasil. Symlink dan layanan telah diarahkan kembali (Skema database tetap pada migrasi terakhir).",
		version), nil
}

// --- execute runner ---

type stepLogger37 struct {
	s      *Batch36Store
	ctx    context.Context
	stepID string
	mu     sync.Mutex
	buf    string
	last   time.Time
	timer  *time.Timer
}

func (l *stepLogger37) flushLocked() {
	if l.buf == "" || l.s.pool == nil {
		return
	}
	_, _ = l.s.pool.Exec(l.ctx,
		`UPDATE deploy_steps SET keluaran=$2 WHERE id=$1`,
		l.stepID, l.buf)
}
func (l *stepLogger37) log(chunk string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf += chunk
	if len(l.buf) > 15000 {
		l.buf = l.buf[len(l.buf)-15000:]
	}
	if time.Since(l.last) > 300*time.Millisecond {
		l.last = time.Now()
		l.flushLocked()
	} else if l.timer == nil {
		l.timer = time.AfterFunc(300*time.Millisecond, func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.timer = nil
			l.last = time.Now()
			l.flushLocked()
		})
	}
}
func (l *stepLogger37) finalize(status, summary string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	final := l.buf
	if summary != "" {
		final += "\n" + summary
	}
	final = strings.TrimSpace(final)
	if l.s.pool != nil {
		_, _ = l.s.pool.Exec(l.ctx,
			`UPDATE deploy_steps SET status=$2, keluaran=$3, selesai=$4
		 WHERE id=$1`, l.stepID, status, final, l.s.now())
	}
	l.s.mu.Lock()
	if l.s.activeStepID == l.stepID && status != "berjalan" {
		l.s.activeStepID = ""
	}
	l.s.mu.Unlock()
}

// ExecuteRun37 persis executeDeployRun 9 langkah.
// Dipanggil background sesudah 202; galat sebelum
// langkah (versi/lock) = throw ke catch route yang
// menandai run gagal. Konteks background terpisah
// dari request (proxy timeout tidak membatalkan).
func (s *Batch36Store) ExecuteRun37(ctx context.Context, t *Target36,
	c *Decrypted36, userEmail, host, existingRunID string) (bool, string, string, bool, string, error) {
	// B1 Galang: runner background wajib deadline
	// keseluruhan; konteks tanpa deadline diberi
	// batas supaya build/langkah menggantung tidak
	// memegang single-flight selamanya.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, executeTimeout37)
		defer cancel()
	}
	versionInfo := s.AppVersion37()
	buildSuffix := s.now().UTC().Format("20060102150405")
	version, err := sanitizeVersion37(
		versionInfo + "+build." + buildSuffix)
	if err != nil {
		return false, "", "", false, "", err
	}
	if version == "" {
		return false, "", "", false, "",
			errors.New("Nomor versi tidak valid.")
	}
	if !s.tryDeployLock37() {
		return false, "", version, false, "", errors.New(
			"Proses deploy atau rollback lain sedang berlangsung. Tunggu hingga selesai.")
	}
	runID := existingRunID
	defer func() {
		s.mu.Lock()
		s.activeRunID = ""
		s.activeStepID = ""
		s.deployInProgress = false
		s.mu.Unlock()
	}()
	if runID == "" {
		err := s.pool.QueryRow(ctx,
			`INSERT INTO deploy_runs (target_id, versi, jenis, status,
			 dijalankan_oleh) VALUES ($1,$2,'deploy','berjalan',$3)
			 RETURNING id::text`, t.ID, version, userEmail).Scan(&runID)
		if err != nil {
			return false, "", version, false, "", err
		}
	}
	s.mu.Lock()
	s.activeRunID = runID
	s.mu.Unlock()
	var titikBalik *string
	addStep := func(urutan int, nama, status string,
		keluaran *string) (string, error) {
		var id string
		var selesai *time.Time
		if status != "berjalan" {
			now := s.now()
			selesai = &now
		}
		err := s.pool.QueryRow(ctx,
			`INSERT INTO deploy_steps (run_id, urutan, nama, status,
			 keluaran, mulai, selesai) VALUES ($1,$2,$3,$4,$5,$6,$7)
			 RETURNING id::text`,
			runID, urutan, nama, status, keluaran, s.now(),
			selesai).Scan(&id)
		if err != nil {
			return "", err
		}
		s.mu.Lock()
		s.activeStepID = id
		s.mu.Unlock()
		return id, nil
	}
	updateStep := func(stepID, status, keluaran string) {
		_, _ = s.pool.Exec(ctx,
			`UPDATE deploy_steps SET status=$2, keluaran=$3, selesai=$4
			 WHERE id=$1`, stepID, status, keluaran, s.now())
		s.mu.Lock()
		if s.activeStepID == stepID && status != "berjalan" {
			s.activeStepID = ""
		}
		s.mu.Unlock()
	}
	newLogger := func(stepID, prefix string) *stepLogger37 {
		l := &stepLogger37{s: s, ctx: ctx, stepID: stepID,
			buf: prefix, last: time.Now()}
		if prefix != "" {
			l.flushLocked()
		}
		return l
	}
	fail := func(err error) (bool, string, string, bool, string, error) {
		msg := err.Error()
		s.mu.Lock()
		activeStep := s.activeStepID
		s.mu.Unlock()
		if activeStep != "" {
			_, _ = s.pool.Exec(ctx,
				`UPDATE deploy_steps SET status='gagal', keluaran=$2,
				 selesai=$3 WHERE id=$1`,
				activeStep, "Gagal pada langkah ini: "+msg, s.now())
		}
		_, _ = s.pool.Exec(ctx,
			`UPDATE deploy_steps SET status='gagal', keluaran=$2,
			 selesai=$3 WHERE run_id=$1 AND status='berjalan'`,
			runID, "Deploy terhenti: "+msg, s.now())
		_, _ = s.pool.Exec(ctx,
			`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
			runID, s.now())
		return false, runID, version, false,
			"Deploy terhenti: " + msg, nil
	}
	exec60 := func(command string, onOutput func(string)) (int, string, string, error) {
		return s.ExecSSH37(ctx, t, c, host, command, 60*time.Second, onOutput)
	}
	script60 := func(command, stdin string, onOutput func(string)) (int, string, string, error) {
		return s.ScriptSSH37(ctx, t, c, host, command, stdin,
			60*time.Second, onOutput)
	}

	// 1. Pre-flight & SSH (+ sudoers NOPASSWD password)
	step1, err := addStep(1, "Pre-flight & Koneksi SSH", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	log1 := newLogger(step1, fmt.Sprintf(
		"ssh -p %d %s@%s\nMemeriksa latensi dan autentikasi...\n",
		t.Port, t.SSHUser, host))
	connTest := s.TestSSH37(ctx, t, c, host)
	if ok, _ := connTest.Get("success"); ok != true {
		msg, _ := connTest.Get("message")
		log1.finalize("gagal", fmt.Sprint(msg))
		return fail(fmt.Errorf("Pre-flight koneksi SSH gagal: %v", msg))
	}
	if c.Password != "" {
		log1.log("$ Menyelaraskan izin sudo non-interaktif di server...\n")
		escaped := strings.ReplaceAll(c.Password, "'", "'\\''")
		sudoScript := strings.Join([]string{
			"if ! sudo -n true 2>/dev/null; then",
			fmt.Sprintf("  echo '%s' | sudo -S bash -c 'echo \"%s ALL=(ALL) NOPASSWD: ALL\" > /etc/sudoers.d/noc-nopasswd && chmod 0440 /etc/sudoers.d/noc-nopasswd' 2>/dev/null || true", escaped, t.SSHUser),
			"fi",
		}, "\n")
		_, _, _, _ = s.ScriptSSH37(ctx, t, c, host, "bash -s",
			sudoScript, 60*time.Second, nil)
	}
	latency, _ := connTest.Get("latencyMs")
	log1.finalize("berhasil", fmt.Sprintf(
		"✓ Terhubung ke %s@%s:%d (latensi %vms)",
		t.SSHUser, host, t.Port, latency))

	// 2. Backup database remote
	step2, err := addStep(2, "Backup Database Server", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	timestamp := strings.NewReplacer(":", "-", ".", "-").
		Replace(iso36(s.now()))
	backupFile := "/srv/noc/backups/backup-" + timestamp + ".sql.gz"
	log2 := newLogger(step2, fmt.Sprintf(
		"$ docker exec <postgres> pg_dump -U starter -d starter | gzip > %s\n",
		backupFile))
	backupScript := strings.Join([]string{
		"set -euo pipefail",
		"mkdir -p /srv/noc/backups",
		`DOCKER="docker"`,
		`$DOCKER info >/dev/null 2>&1 || DOCKER="sudo -n docker"`,
		`PG_CID=$(grep -E "^POSTGRES_CONTAINER=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`if [ -z "$PG_CID" ]; then PG_CID=$($DOCKER ps --filter "name=noc-postgres" --format "{{.Names}}" | head -n1); fi`,
		`if [ -z "$PG_CID" ]; then PG_CID=$($DOCKER ps --filter "publish=5432" --format "{{.Names}}" | head -n1); fi`,
		`if [ -z "$PG_CID" ]; then echo "Kontainer postgres tidak ditemukan di server"; exit 1; fi`,
		`DB_URL=$(grep -E "^DATABASE_URL=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`DB_USER=$(echo "$DB_URL" | sed -E 's|^.*://([^:]+):.*$|\1|')`,
		`DB_NAME=$(echo "$DB_URL" | sed -E 's|^.*/([^?]+).*$|\1|')`,
		`if [ -z "$DB_USER" ] || [ "$DB_USER" = "$DB_URL" ]; then DB_USER="starter"; fi`,
		`if [ -z "$DB_NAME" ] || [ "$DB_NAME" = "$DB_URL" ]; then DB_NAME="starter"; fi`,
		fmt.Sprintf(`$DOCKER exec "$PG_CID" pg_dump -U "$DB_USER" -d "$DB_NAME" | gzip > %q`, backupFile),
		fmt.Sprintf(`test -s %q || (echo "File backup kosong atau gagal dibuat"; exit 1)`, backupFile),
		fmt.Sprintf(`ls -lh %q`, backupFile),
	}, "\n")
	code, stdout, stderr, err := script60("bash -s", backupScript, log2.log)
	if err != nil {
		log2.finalize("gagal", err.Error())
		return fail(err)
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		log2.finalize("gagal", detail)
		return fail(fmt.Errorf("Backup database gagal: %s", detail))
	}
	log2.finalize("berhasil", fmt.Sprintf(
		"Backup berhasil disimpan di %s (%s)",
		backupFile, strings.TrimSpace(stdout)))

	// 3. Build lokal + upload SFTP + ekstrak
	step3, err := addStep(3, "Bangun Artefak Rilis & Unggah", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	releasePath := "/srv/noc/releases/" + version
	if _, _, _, err := exec60(fmt.Sprintf(
		"mkdir -p %q /srv/noc/shared", releasePath), nil); err != nil {
		return fail(err)
	}
	log3 := newLogger(step3, fmt.Sprintf(
		"Mempersiapkan artefak rilis terisolasi untuk %s...\n", version))
	tarPath, sizeBytes, err := s.build37(ctx, version, func(msg string) {
		log3.log("[BUILD] " + msg + "\n")
	})
	if err != nil {
		return fail(err)
	}
	if err := s.upload37(ctx, *t, *c, tarPath, releasePath, host,
		func(msg string) { log3.log("[SFTP] " + msg + "\n") }); err != nil {
		return fail(err)
	}
	log3.finalize("berhasil", fmt.Sprintf(
		"Artefak rilis %.2f MB berhasil diunggah dan diekstrak di %s",
		float64(sizeBytes)/1024/1024, releasePath))

	// 4. Migrasi remote
	step4, err := addStep(4, "Migrasi Skema Database", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	migScript := strings.Join([]string{
		"set -euo pipefail",
		fmt.Sprintf("cd %q", releasePath),
		`DB_URL=$(grep -E "^DATABASE_URL=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`if [ -f "scripts/migrate-server.mjs" ]; then`,
		`  DATABASE_URL="$DB_URL" node scripts/migrate-server.mjs`,
		`else`,
		`  echo "Skrip migrasi tidak ditemukan, melewati."`,
		`fi`,
	}, "\n")
	log4 := newLogger(step4, fmt.Sprintf(
		"$ cd %s && node scripts/migrate-server.mjs\n", releasePath))
	code, stdout, stderr, err = script60("bash -s", migScript, log4.log)
	if err != nil {
		log4.finalize("gagal", err.Error())
		return fail(err)
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		log4.finalize("gagal", detail)
		return fail(fmt.Errorf("Migrasi database gagal: %s", detail))
	}
	migOut := strings.TrimSpace(stdout)
	if migOut == "" {
		migOut = "OK"
	}
	log4.finalize("berhasil",
		"Migrasi database sukses dieksekusi: "+migOut)

	// 5. Sinkron config lokal -> remote
	step5, err := addStep(5, "Pemindahan Konfigurasi Localhost -> Server",
		"berjalan", nil)
	if err != nil {
		return fail(err)
	}
	if err := s.syncConfig37(ctx, t, c, host, runID, step5,
		newLogger); err != nil {
		updateStep(step5, "gagal", err.Error())
		return fail(fmt.Errorf("Pemindahan konfigurasi gagal: %s",
			err.Error()))
	}

	// 6. Titik balik
	step6, err := addStep(6, "Pencatatan Titik Balik Versi", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	_, stdout, _, err = exec60(
		"test -L /srv/noc/current && readlink -f /srv/noc/current || echo 'NONE'",
		nil)
	if err != nil {
		return fail(err)
	}
	activePath := strings.TrimSpace(stdout)
	if activePath != "" && activePath != "NONE" {
		parts := strings.Split(activePath, "/")
		rawOld := parts[len(parts)-1]
		v, err := sanitizeVersion37(rawOld)
		if err != nil {
			return fail(err)
		}
		if v != "" {
			titikBalik = &v
		}
	}
	_, _ = s.pool.Exec(ctx,
		`UPDATE deploy_runs SET titik_balik_versi=$2 WHERE id=$1`,
		runID, titikBalik)
	if titikBalik != nil {
		updateStep(step6, "berhasil",
			"Titik balik tercatat: versi "+*titikBalik)
	} else {
		updateStep(step6, "berhasil",
			"Rilis pertama (belum ada symlink current sebelumnya).")
	}

	// 7. Swap symlink atomik
	step7, err := addStep(7, "Penukaran Symlink current (Atomik)",
		"berjalan", nil)
	if err != nil {
		return fail(err)
	}
	code, stdout, stderr, err = exec60(fmt.Sprintf(
		"ln -sfn %q /srv/noc/current.tmp && mv -Tf /srv/noc/current.tmp /srv/noc/current",
		releasePath), nil)
	if err != nil {
		return fail(err)
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		updateStep(step7, "gagal", detail)
		return fail(fmt.Errorf("Penukaran symlink current gagal: %s", stderr))
	}
	updateStep(step7, "berhasil",
		"Symlink /srv/noc/current -> "+releasePath)

	// 8. Restart systemd
	step8, err := addStep(8, "Restart Layanan systemd", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	log8 := newLogger(step8,
		"$ sudo -n systemctl restart noc-web noc-backend\n")
	restartCmd := strings.Join([]string{
		`if [ -f /srv/noc/shared/.env ]; then sudo -n sed -i -E 's/^PORT=8080/PORT=3000/' /srv/noc/shared/.env 2>/dev/null || true; fi`,
		fmt.Sprintf(`if [ -d %q ]; then sudo -n cp -f %q/etc/systemd/system/ 2>/dev/null && sudo -n systemctl daemon-reload || true; fi`,
			releasePath+"/systemd", releasePath+"/systemd/"),
		"sudo -n systemctl restart noc-web noc-backend",
	}, " && ")
	// Perbaiki segmen cp persis legacy (glob *.service).
	restartCmd = strings.Replace(restartCmd,
		fmt.Sprintf("cp -f %q/etc/systemd/system/",
			releasePath+"/systemd/"),
		fmt.Sprintf("cp -f %q/*.service /etc/systemd/system/",
			releasePath+"/systemd"), 1)
	code, stdout, stderr, err = exec60(restartCmd, log8.log)
	if err != nil {
		log8.finalize("gagal", err.Error())
		return fail(err)
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		log8.finalize("gagal", detail)
		if titikBalik != nil {
			_, _, _, _ = exec60(fmt.Sprintf(
				"ln -sfn %q /srv/noc/current.tmp && mv -Tf /srv/noc/current.tmp /srv/noc/current && sudo -n systemctl restart noc-web noc-backend",
				"/srv/noc/releases/"+*titikBalik), nil)
		}
		return fail(fmt.Errorf("Restart unit systemd gagal: %s", detail))
	}
	log8.finalize("berhasil",
		"Layanan noc-web dan noc-backend berhasil di-restart.")

	// 9. Health check + auto-rollback
	step9, err := addStep(9, "Health Check Pasca-Deploy", "berjalan", nil)
	if err != nil {
		return fail(err)
	}
	log9 := newLogger(step9, "")
	healthy := false
	healthOutput := ""
	for i := 0; i < 15; i++ {
		_, nextOut, _, _ := exec60(
			"curl -s -o /dev/null -w '%{http_code}' --max-time 5 http://127.0.0.1:3000/api/health", nil)
		_, goOut, _, _ := exec60(
			"curl -s -o /dev/null -w '%{http_code}' --max-time 5 http://127.0.0.1:8080/healthz", nil)
		nextCode := strings.TrimSpace(nextOut)
		goCode := strings.TrimSpace(goOut)
		displayNext, displayGo := nextCode, goCode
		if displayNext == "" {
			displayNext = "ERR"
		}
		if displayGo == "" {
			displayGo = "ERR"
		}
		log9.log(fmt.Sprintf("Percobaan %d/15: curl :3000 -> HTTP %s, curl :8080 -> HTTP %s\n",
			i+1, displayNext, displayGo))
		if nextCode == "200" && goCode == "200" {
			healthy = true
			healthOutput = "Next.js (:3000) dan Backend Go (:8080) keduanya merespons HTTP 200 OK."
			break
		}
		healthOutput = fmt.Sprintf(
			"Percobaan %d/15: Next.js HTTP %s, Go HTTP %s",
			i+1, nextCode, goCode)
		s.sleep37(2 * time.Second)
	}
	if !healthy {
		journal := ""
		if _, jOut, _, err := s.ExecSSH37(ctx, t, c, host,
			"sudo -n journalctl -u noc-web --no-pager -n 30 2>&1 || sudo -n systemctl status noc-web --no-pager 2>&1",
			10*time.Second, nil); err == nil {
			journal = strings.TrimSpace(jOut)
		}
		if journal == "" {
			journal = "(Log tidak tersedia)"
		}
		log9.finalize("gagal", fmt.Sprintf(
			"Health check gagal: %s\n\n[LOG SYSTEMD NOC-WEB]:\n%s",
			healthOutput, journal))
		if titikBalik != nil {
			rbCode, _, _, _ := s.ExecSSH37(ctx, t, c, host,
				fmt.Sprintf("ln -sfn %q /srv/noc/current.tmp && mv -Tf /srv/noc/current.tmp /srv/noc/current && sudo -n systemctl restart noc-web noc-backend",
					"/srv/noc/releases/"+*titikBalik),
				30*time.Second, nil)
			rbHealthy := false
			if rbCode == 0 {
				for r := 0; r < 3; r++ {
					s.sleep37(2 * time.Second)
					_, recheck, _, _ := exec60(
						"curl -s -o /dev/null -w '%{http_code}' --max-time 5 http://127.0.0.1:3000/api/health", nil)
					if strings.TrimSpace(recheck) == "200" {
						rbHealthy = true
						break
					}
				}
			}
			rbStatus := "gagal"
			if rbHealthy {
				rbStatus = "berhasil"
			}
			_, _ = s.pool.Exec(ctx,
				`INSERT INTO deploy_runs (target_id, versi, jenis, status,
				 otomatis, titik_balik_versi, dijalankan_oleh, selesai)
				 VALUES ($1,$2,'rollback',$3,true,$4,
				 'Sistem (Rollback Otomatis)',$5)`,
				t.ID, *titikBalik, rbStatus, version, s.now())
			_, _ = s.pool.Exec(ctx,
				`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
				runID, s.now())
			if rbHealthy {
				return false, runID, version, true, fmt.Sprintf(
					"Health check gagal setelah swap. Rollback otomatis ke versi %s berhasil dijalankan dan sehat.",
					*titikBalik), nil
			}
			return false, runID, version, true, fmt.Sprintf(
				"Health check gagal, dan pemulihan otomatis ke versi %s juga gagal. Server membutuhkan tindakan manual segera via SSH!",
				*titikBalik), nil
		}
		_, _ = s.pool.Exec(ctx,
			`UPDATE deploy_runs SET status='gagal', selesai=$2 WHERE id=$1`,
			runID, s.now())
		return false, runID, version, false,
			"Health check gagal dan tidak ada titik balik rilis sebelumnya untuk dipulihkan.", nil
	}
	log9.finalize("berhasil", healthOutput)
	_, _ = s.pool.Exec(ctx,
		`UPDATE deploy_releases SET aktif=false WHERE target_id=$1`, t.ID)
	_, _ = s.pool.Exec(ctx,
		`INSERT INTO deploy_releases (target_id, versi, path, aktif)
		 VALUES ($1,$2,$3,true)`, t.ID, version, releasePath)
	_, _ = s.pool.Exec(ctx,
		`UPDATE deploy_runs SET status='berhasil', selesai=$2 WHERE id=$1`,
		runID, s.now())
	return true, runID, version, false, fmt.Sprintf(
		"Deploy versi %s berhasil terpasang di SERVER NATIVE!", version), nil
}

// --- sinkron config (deploy-config-transfer) ---

type syncTable37 struct {
	table, conflict string
	allowed         []string
}

var syncTables37 = []syncTable37{
	{"routers", `"host"`, []string{"name", "username", "password_enc", "latitude", "longitude"}},
	{"olts", `"host"`, []string{"name", "brand", "driver", "username", "password_enc", "latitude", "longitude", "tr069_autobind_since"}},
	{"alert_thresholds", `"rule_kind"`, []string{"threshold", "for_seconds", "updated_at"}},
	{"ont_web_settings", `"id"`, []string{"acs_url", "acs_username", "acs_password_enc", "inform_interval", "web_username", "web_password_enc", "zimlink_username", "zimlink_password_enc", "ggclink_username", "ggclink_password_enc", "f609_username", "f609_password_enc", "updated_at"}},
	{"whatsapp_recipients", `"target"`, []string{"name", "type", "is_active", "updated_at"}},
	{"network_infrastructure", `"id"`, []string{"name", "category", "type", "model", "latitude", "longitude", "notes"}},
	{"customers", `"pppoe_username"`, []string{"name", "address", "latitude", "longitude", "odp_name"}},
}

func sqlLiteral37(v any) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "TRUE"
		}
		return "FALSE"
	case int64:
		return strconv.FormatInt(t, 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case time.Time:
		return "'" + iso36(t) + "'"
	case [16]byte:
		return "'" + fmt.Sprint(pgJSValue37(t)) + "'"
	case []byte:
		return "'" + strings.ReplaceAll(string(t), "'", "''") + "'::jsonb"
	case []any:
		return "'" + strings.ReplaceAll(jsJSON37(t), "'", "''") + "'::jsonb"
	default:
		return "'" + strings.ReplaceAll(fmt.Sprint(t), "'", "''") + "'"
	}
}

func (s *Batch36Store) syncConfig37(ctx context.Context, t *Target36,
	c *Decrypted36, host, runID, stepID string,
	newLogger func(string, string) *stepLogger37) error {
	// exportLocalConfigData: SELECT * tiap tabel,
	// galat = [] ditelan.
	type tableData struct {
		cfg  syncTable37
		cols []string
		rows [][]any
	}
	var all []tableData
	routerHost := map[string]string{}
	for _, cfg := range syncTables37 {
		td := tableData{cfg: cfg}
		rows, err := s.pool.Query(ctx, `SELECT * FROM "`+cfg.table+`"`)
		if err == nil {
			for _, f := range rows.FieldDescriptions() {
				td.cols = append(td.cols, f.Name)
			}
			for rows.Next() {
				vals, err := rows.Values()
				if err != nil {
					break
				}
				td.rows = append(td.rows, vals)
			}
			rows.Close()
			if rows.Err() != nil {
				td.rows = nil
			}
		}
		if cfg.table == "routers" {
			idIdx, hostIdx := -1, -1
			for i, col := range td.cols {
				if col == "id" {
					idIdx = i
				}
				if col == "host" {
					hostIdx = i
				}
			}
			if idIdx >= 0 && hostIdx >= 0 {
				for _, row := range td.rows {
					routerHost[fmt.Sprint(pgJSValue37(row[idIdx]))] =
						fmt.Sprint(row[hostIdx])
				}
			}
		}
		all = append(all, td)
	}
	statements := []string{"BEGIN;"}
	total := 0
	for _, td := range all {
		if len(td.rows) > 0 {
			if sqlText := upsertSQL37(td.cfg, td.cols, td.rows,
				routerHost); sqlText != "" {
				statements = append(statements, sqlText)
			}
			total += len(td.rows)
			_, _ = s.pool.Exec(ctx,
				`INSERT INTO deploy_config_syncs (run_id, tabel,
				 disisipkan, diperbarui, dilewati, status)
				 VALUES ($1,$2,$3,0,0,'berhasil')`,
				runID, td.cfg.table, len(td.rows))
		} else {
			_, _ = s.pool.Exec(ctx,
				`INSERT INTO deploy_config_syncs (run_id, tabel,
				 disisipkan, diperbarui, dilewati, status)
				 VALUES ($1,$2,0,0,0,'dilewati')`, runID, td.cfg.table)
		}
	}
	statements = append(statements, "COMMIT;")
	if len(statements) <= 2 {
		// Legacy: langkah tetap berjalan tanpa
		// finalize bila tidak ada data (keluaran null).
		return nil
	}
	combined := strings.Join(statements, "\n\n")
	execCmd := strings.Join([]string{
		"set -euo pipefail",
		`DOCKER="docker"`,
		`$DOCKER info >/dev/null 2>&1 || DOCKER="sudo -n docker"`,
		`PG_CID=$(grep -E "^POSTGRES_CONTAINER=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`if [ -z "$PG_CID" ]; then PG_CID=$($DOCKER ps --filter "name=noc-postgres" --format "{{.Names}}" | head -n1); fi`,
		`if [ -z "$PG_CID" ]; then PG_CID=$($DOCKER ps --filter "publish=5432" --format "{{.Names}}" | head -n1); fi`,
		`DB_URL=$(grep -E "^DATABASE_URL=" /srv/noc/shared/.env 2>/dev/null | cut -d= -f2- | tr -d '"\r\n' || true)`,
		`DB_USER=$(echo "$DB_URL" | sed -E 's|^.*://([^:]+):.*$|\1|')`,
		`DB_NAME=$(echo "$DB_URL" | sed -E 's|^.*/([^?]+).*$|\1|')`,
		`if [ -z "$DB_USER" ] || [ "$DB_USER" = "$DB_URL" ]; then DB_USER="starter"; fi`,
		`if [ -z "$DB_NAME" ] || [ "$DB_NAME" = "$DB_URL" ]; then DB_NAME="starter"; fi`,
		`$DOCKER exec -i "$PG_CID" psql -U "$DB_USER" -d "$DB_NAME" -v ON_ERROR_STOP=1 --single-transaction -f -`,
	}, " && ")
	logger := newLogger(stepID, fmt.Sprintf(
		"Menyinkronkan %d baris konfigurasi ke database server...\n", total))
	code, stdout, stderr, err := s.ScriptSSH37(ctx, t, c, host, execCmd,
		combined, 60*time.Second, logger.log)
	if err != nil {
		return err
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		return fmt.Errorf("Sinkronisasi konfigurasi database gagal: %s", detail)
	}
	logger.finalize("berhasil", fmt.Sprintf(
		"Konfigurasi berhasil disinkronkan (%d baris).", total))
	return nil
}

func upsertSQL37(cfg syncTable37, cols []string, rows [][]any,
	routerHost map[string]string) string {
	if len(rows) == 0 || len(cols) == 0 {
		return ""
	}
	colSet := map[string]bool{}
	for _, col := range cols {
		colSet[col] = true
	}
	var valid []string
	for _, col := range cfg.allowed {
		if colSet[col] {
			valid = append(valid, col)
		}
	}
	if len(valid) == 0 {
		return ""
	}
	quotedCols := make([]string, len(cols))
	for i, col := range cols {
		quotedCols[i] = `"` + col + `"`
	}
	updates := make([]string, len(valid))
	for i, col := range valid {
		updates[i] = fmt.Sprintf(`"%s" = EXCLUDED."%s"`, col, col)
	}
	values := make([]string, len(rows))
	for r, row := range rows {
		formatted := make([]string, len(cols))
		for i, col := range cols {
			val := row[i]
			switch {
			case cfg.table == "alert_thresholds" && col == "updated_by":
				formatted[i] = "NULL"
			case cfg.table == "customers" && col == "router_id":
				if host, ok := routerHost[fmt.Sprint(pgJSValue37(val))]; ok {
					formatted[i] = fmt.Sprintf(
						`COALESCE((SELECT "id" FROM "routers" WHERE "host" = '%s' LIMIT 1), '%s')`,
						host, fmt.Sprint(pgJSValue37(val)))
				} else {
					formatted[i] = sqlLiteral37(val)
				}
			default:
				formatted[i] = sqlLiteral37(val)
			}
		}
		values[r] = "(" + strings.Join(formatted, ", ") + ")"
	}
	return fmt.Sprintf("INSERT INTO %q (%s)\nVALUES\n  %s\nON CONFLICT (%s) DO UPDATE SET\n  %s;",
		cfg.table, strings.Join(quotedCols, ", "),
		strings.Join(values, ",\n  "), cfg.conflict,
		strings.Join(updates, ", "))
}

// --- build bundle lokal (deploy-build) ---

// B1 Galang: batas build lokal persis maxBuffer
// legacy 10 MiB per aliran, deadline per perintah,
// env allowlist (env backend utuh TIDAK diteruskan
// ke sh -c build).
const maxLocalOutput37 = 10 << 20

var (
	localTimeout37   = 10 * time.Minute
	executeTimeout37 = 30 * time.Minute
	gitTimeout37     = 5 * time.Second
)

// buildEnv37: hanya variabel toolchain/lokal yang
// diteruskan ke proses build/git; secret backend
// (kredensial DB, token, dsb) tidak ikut. Override
// eksplisit pemanggil (GOOS/GOARCH/NEXT_*) menang.
func buildEnv37(overrides map[string]string) []string {
	allow := []string{
		"PATH", "HOME", "TMPDIR", "LANG", "TZ",
		"USER", "LOGNAME", "SHELL",
		"GOPATH", "GOCACHE", "GOMODCACHE", "GOROOT",
		"npm_config_cache", "COREPACK_HOME",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"NODE_EXTRA_CA_CERTS",
	}
	env := []string{}
	seen := map[string]bool{}
	for _, k := range allow {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
			seen[k] = true
		}
	}
	// LC_* lokal saja.
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "LC_") {
			if k, _, ok := strings.Cut(kv, "="); ok && !seen[k] {
				env = append(env, kv)
				seen[k] = true
			}
		}
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	// Urutan deterministik tanpa sort import baru:
	// override hanya segelintir kunci tetap.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	for _, k := range keys {
		env = append(env, k+"="+overrides[k])
	}
	return env
}

// localWriter37 menampung maks limit byte; lewat
// limit memanggil onOverflow (bunuh grup proses)
// sekali, sisanya dibuang tanpa ditampung.
type localWriter37 struct {
	buf        bytes.Buffer
	limit      int
	overflow   bool
	onOverflow func()
	mu         sync.Mutex
}

func (w *localWriter37) Write(p []byte) (int, error) {
	w.mu.Lock()
	fire := false
	if room := w.limit - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
			fire = !w.overflow
			w.overflow = true
		} else {
			w.buf.Write(p)
		}
	} else if len(p) > 0 {
		fire = !w.overflow
		w.overflow = true
	}
	cb := w.onOverflow
	w.mu.Unlock()
	if fire && cb != nil {
		cb()
	}
	return len(p), nil
}

func runLocal37(ctx context.Context, cmd, cwd string,
	envOverrides map[string]string) (string, error) {
	return runLocalCap37(ctx, cmd, cwd, envOverrides,
		maxLocalOutput37, localTimeout37)
}

func runLocalCap37(ctx context.Context, cmd, cwd string,
	envOverrides map[string]string, limit int,
	timeout time.Duration) (string, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := exec.CommandContext(runCtx, "sh", "-c", cmd)
	c.Dir = cwd
	c.Env = buildEnv37(envOverrides)
	// Grup proses sendiri: overflow/deadline membunuh
	// sh + anaknya (npm/go/tar), bukan sh saja.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error {
		if c.Process != nil {
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	c.WaitDelay = 2 * time.Second
	stdout := &localWriter37{limit: limit, onOverflow: cancel}
	stderr := &localWriter37{limit: limit, onOverflow: cancel}
	c.Stdout = stdout
	c.Stderr = stderr
	err := c.Run()
	if stdout.overflow || stderr.overflow {
		detail := stderr.buf.String()
		if detail == "" {
			detail = stdout.buf.String()
		}
		return "", fmt.Errorf(
			"Command failed: %s\nkeluaran melebihi maxBuffer %d byte\n%s",
			cmd, limit, detail)
	}
	if err != nil {
		detail := stderr.buf.String()
		if detail == "" {
			detail = stdout.buf.String()
		}
		return "", fmt.Errorf("Command failed: %s\n%s", cmd, detail)
	}
	return stdout.buf.String(), nil
}

// B2 Galang: salin pohon tanpa mengikuti symlink.
// Symlink bersarang disalin sebagai symlink hanya
// bila target relatif dan tetap di dalam akar
// salin; symlink absolut/keluar akar/akar itu
// sendiri ditolak. Batas kedalaman + jumlah entri,
// mode tanpa bit istimewa, berkas khusus ditolak.
const (
	maxCopyDepth37   = 100
	maxCopyEntries37 = 500000
)

type copyState37 struct {
	rootAbs string
	entries int
	maxEnt  int
	maxDep  int
}

func copyTree37(src, dst string) error {
	return copyTreeLimit37(src, dst,
		maxCopyEntries37, maxCopyDepth37)
}

func copyTreeLimit37(src, dst string, maxEnt, maxDep int) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf(
			"copyTree37: sumber symlink ditolak: %s", src)
	}
	root := src
	if !info.IsDir() {
		root = filepath.Dir(src)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = resolved
	}
	st := &copyState37{rootAbs: rootAbs, maxEnt: maxEnt, maxDep: maxDep}
	return st.copy(src, dst, 0)
}

func (st *copyState37) copy(src, dst string, depth int) error {
	if depth > st.maxDep {
		return fmt.Errorf("copyTree37: kedalaman melebihi %d: %s",
			st.maxDep, src)
	}
	st.entries++
	if st.entries > st.maxEnt {
		return fmt.Errorf("copyTree37: entri melebihi %d", st.maxEnt)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	// Induk dst symlink = jalur keluar pohon tujuan.
	if parent := filepath.Dir(dst); parent != "." && parent != "/" {
		if pi, err := os.Lstat(parent); err == nil &&
			pi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf(
				"copyTree37: induk tujuan symlink ditolak: %s", parent)
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return st.copySymlink(src, dst)
	}
	if info.IsDir() {
		if di, err := os.Lstat(dst); err == nil &&
			!di.IsDir() {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := st.copy(filepath.Join(src, entry.Name()),
				filepath.Join(dst, entry.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("copyTree37: berkas khusus ditolak: %s", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if di, err := os.Lstat(dst); err == nil && !di.Mode().IsRegular() {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Anti tukar-symlink di tengah salin: inode yang
	// dibuka wajib sama dengan yang di-Lstat.
	if fi, err := in.Stat(); err != nil || !fi.Mode().IsRegular() ||
		!sameInode37(info, fi) {
		return fmt.Errorf("copyTree37: sumber berubah saat disalin: %s", src)
	}
	out, err := os.OpenFile(dst,
		os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm()&0o777)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(info.Mode().Perm() & 0o777); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func sameInode37(a, b os.FileInfo) bool {
	as, aok := a.Sys().(*syscall.Stat_t)
	bs, bok := b.Sys().(*syscall.Stat_t)
	if !aok || !bok {
		return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	}
	return as.Dev == bs.Dev && as.Ino == bs.Ino
}

func (st *copyState37) copySymlink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return err
	}
	if filepath.IsAbs(target) {
		return fmt.Errorf(
			"copyTree37: symlink absolut ditolak: %s -> %s", src, target)
	}
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	// Leksikal: target relatif dari direktori symlink
	// wajib tetap di dalam akar salin.
	lexical := filepath.Clean(filepath.Join(
		filepath.Dir(srcAbs), target))
	// Akar leksikal bisa beda dari akar ter-resolve
	// bila leluhur symlink; bandingkan juga bentuk
	// ter-resolve target bila ada.
	inside := func(p string) bool {
		rel, err := filepath.Rel(st.rootAbs, p)
		return err == nil && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		if !inside(resolved) {
			return fmt.Errorf(
				"copyTree37: symlink keluar akar ditolak: %s -> %s",
				src, target)
		}
	} else if !inside(lexical) {
		// Dangling/siklus: putusan leksikal; siklus
		// disalin sebagai symlink, tidak diikuti,
		// jadi tidak ada rekursi.
		// Akar belum ter-resolve penuh bisa membuat
		// leksikal tampak keluar; cek ulang terhadap
		// direktori sumber ter-resolve.
		dirResolved, derr := filepath.EvalSymlinks(filepath.Dir(srcAbs))
		if derr != nil || !inside(filepath.Clean(
			filepath.Join(dirResolved, target))) {
			return fmt.Errorf(
				"copyTree37: symlink keluar akar ditolak: %s -> %s",
				src, target)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	return os.Symlink(target, dst)
}

func exists37(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// buildReleaseBundle37 persis buildReleaseBundle:
// cwd sumber + toolchain build di mesin backend
// (Q1 permukaan baru), rm tmp cache versi, salin
// prebuilt/go build, standalone/npm build, static/
// public/scripts/drizzle/systemd, shim pg/ssh2, tar.
func (s *Batch36Store) buildReleaseBundle37(ctx context.Context,
	version string, onLog func(string)) (string, int64, error) {
	start := time.Now()
	root := s.cwd37
	if root == "" {
		root, _ = os.Getwd()
	}
	tmpRoot := s.tmpRoot37
	if tmpRoot == "" {
		tmpRoot = os.TempDir()
	}
	cacheDir := filepath.Join(tmpRoot, "noc-deploy-cache")
	distDir := filepath.Join(cacheDir, version)
	tarName := regexp.MustCompile(`[^a-zA-Z0-9._-]`).
		ReplaceAllString(version, "_")
	tarPath := filepath.Join(cacheDir, "release-"+tarName+".tar.gz")
	onLog("Menyiapkan direktori build: " + distDir)
	if err := os.RemoveAll(distDir); err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return "", 0, err
	}
	goOutput := filepath.Join(distDir, "noc-backend")
	prebuiltGo := filepath.Join(root, "noc-backend")
	if exists37(prebuiltGo) {
		onLog("Menyalin biner Go noc-backend linux/amd64 yang sudah terkompilasi...")
		if err := copyTree37(prebuiltGo, goOutput); err != nil {
			return "", 0, err
		}
	} else {
		onLog("Mengompilasi backend Go untuk target linux/amd64...")
		if _, err := runLocal37(ctx, fmt.Sprintf(
			`go build -ldflags="-s -w" -o %q ./cmd/server`, goOutput),
			filepath.Join(root, "backend"),
			map[string]string{"GOOS": "linux", "GOARCH": "amd64",
				"CGO_ENABLED": "0"}); err != nil {
			return "", 0, err
		}
		onLog("Binary Go noc-backend linux/amd64 berhasil dikompilasi.")
	}
	isPrebuilt := s.env("NOC_PREBUILT_RELEASE") == "1" ||
		(exists37(filepath.Join(root, "server.js")) &&
			exists37(filepath.Join(root, "noc-backend")))
	if isPrebuilt {
		onLog("Menyalin artefak Next.js standalone dari kontainer lokal...")
		if err := copyTree37(filepath.Join(root, "server.js"),
			filepath.Join(distDir, "server.js")); err != nil {
			return "", 0, err
		}
		for _, name := range []string{"package.json", "node_modules", ".next"} {
			src := filepath.Join(root, name)
			if exists37(src) {
				if err := copyTree37(src,
					filepath.Join(distDir, name)); err != nil {
					return "", 0, err
				}
			}
		}
	} else {
		onLog("Membangun frontend Next.js standalone...")
		if _, err := runLocal37(ctx, "npm run build", root,
			map[string]string{"NEXT_TELEMETRY_DISABLED": "1"}); err != nil {
			return "", 0, err
		}
		if err := copyTree37(
			filepath.Join(root, ".next", "standalone"), distDir); err != nil {
			return "", 0, err
		}
	}
	if src := filepath.Join(root, ".next", "static"); exists37(src) {
		if err := os.MkdirAll(filepath.Join(distDir, ".next"), 0o755); err != nil {
			return "", 0, err
		}
		if err := copyTree37(src,
			filepath.Join(distDir, ".next", "static")); err != nil {
			return "", 0, err
		}
	}
	if src := filepath.Join(root, "public"); exists37(src) {
		if err := copyTree37(src, filepath.Join(distDir, "public")); err != nil {
			return "", 0, err
		}
	}
	onLog("Menyalin skrip migrasi dan folder drizzle...")
	if src := filepath.Join(root, "scripts"); exists37(src) {
		if err := copyTree37(src, filepath.Join(distDir, "scripts")); err != nil {
			return "", 0, err
		}
	} else if err := os.MkdirAll(
		filepath.Join(distDir, "scripts"), 0o755); err != nil {
		return "", 0, err
	}
	if err := copyTree37(filepath.Join(root, "drizzle"),
		filepath.Join(distDir, "drizzle")); err != nil {
		return "", 0, err
	}
	if src := filepath.Join(root, "systemd"); exists37(src) {
		if err := copyTree37(src, filepath.Join(distDir, "systemd")); err != nil {
			return "", 0, err
		}
	}
	onLog("Menyiapkan shim paket eksternal Turbopack...")
	for _, shim := range []struct{ name, target string }{
		{"pg-587764f78a6c7a9c", "pg"},
		{"ssh2-f3b551c9be6f736f", "ssh2"},
	} {
		sDir := filepath.Join(distDir, "node_modules", shim.name)
		if err := os.MkdirAll(sDir, 0o755); err != nil {
			return "", 0, err
		}
		pkg := fmt.Sprintf(`{"name":%q,"main":"./index.js","module":"./index.mjs","exports":{".":{"import":"./index.mjs","require":"./index.js","default":"./index.js"}}}`,
			shim.name)
		if err := os.WriteFile(filepath.Join(sDir, "package.json"),
			[]byte(pkg), 0o644); err != nil {
			return "", 0, err
		}
		if err := os.WriteFile(filepath.Join(sDir, "index.js"),
			[]byte(fmt.Sprintf("module.exports = require(%q);\n",
				shim.target)), 0o644); err != nil {
			return "", 0, err
		}
		if err := os.WriteFile(filepath.Join(sDir, "index.mjs"),
			[]byte(fmt.Sprintf("export * from %q;\nimport pkg from %q;\nexport default pkg;\n",
				shim.target, shim.target)), 0o644); err != nil {
			return "", 0, err
		}
	}
	onLog("Mengompresi bundle rilis menjadi tar.gz...")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", 0, err
	}
	if _, err := runLocal37(ctx, fmt.Sprintf(
		`tar -czf %q -C %q .`, tarPath, distDir), cacheDir, nil); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(tarPath)
	if err != nil {
		return "", 0, err
	}
	onLog(fmt.Sprintf("Paket rilis selesai (%.2f MB, %dms).",
		float64(info.Size())/1024/1024, time.Since(start).Milliseconds()))
	return tarPath, info.Size(), nil
}

// --- upload SFTP minimal + ekstrak ---

// sftpUpload37: klien SFTP v3 tulis-saja (INIT/
// OPEN/WRITE/CLOSE) di atas sesi SSH; timeout
// 5 menit persis legacy. Galat dibungkus pesan
// legacy uploadReleaseFile.
func (s *Batch36Store) sftpUpload37(ctx context.Context, t Target36,
	c Decrypted36, localPath, remotePath, host string,
	onLog func(string)) error {
	upCtx, cancel := context.WithTimeout(ctx, 300*time.Second)
	defer cancel()
	client, _, err := dialSSH37(upCtx, t, c, host, 15*time.Second, nil)
	if err != nil {
		if upCtx.Err() != nil && ctx.Err() == nil {
			return errors.New("Unggahan SFTP melebihi batas waktu (timeout 5 menit).")
		}
		return fmt.Errorf("Koneksi SSH untuk SFTP gagal: %s", err.Error())
	}
	defer client.Close()
	onLog(fmt.Sprintf("Membuka sesi SFTP ke %s@%s...", t.SSHUser, host))
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("Gagal membuka SFTP: %s", err.Error())
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("Gagal membuka SFTP: %s", err.Error())
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Gagal membuka SFTP: %s", err.Error())
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		return fmt.Errorf("Gagal membuka SFTP: %s", err.Error())
	}
	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		done <- result{sftpWrite37(stdin, stdout, localPath,
			remotePath, onLog)}
	}()
	select {
	case <-upCtx.Done():
		_ = session.Close()
		_ = client.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Unggahan SFTP melebihi batas waktu (timeout 5 menit).")
	case r := <-done:
		return r.err
	}
}

func sftpPacket37(typ byte, payload []byte) []byte {
	out := make([]byte, 5+len(payload))
	binary.BigEndian.PutUint32(out, uint32(1+len(payload)))
	out[4] = typ
	copy(out[5:], payload)
	return out
}
func sftpString37(s string) []byte {
	out := make([]byte, 4+len(s))
	binary.BigEndian.PutUint32(out, uint32(len(s)))
	copy(out[4:], s)
	return out
}
func readSftpPacket37(r io.Reader) (byte, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[:4])
	if length < 1 || length > 1<<20 {
		return 0, nil, errors.New("paket SFTP tidak valid")
	}
	payload := make([]byte, length-1)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return header[4], payload, nil
}
func sftpStatusErr37(payload []byte, fallback string) error {
	// STATUS: id(4) code(4) message(string) lang.
	if len(payload) >= 8 {
		code := binary.BigEndian.Uint32(payload[4:8])
		if code == 0 {
			return nil
		}
		msg := fallback
		if len(payload) >= 12 {
			n := binary.BigEndian.Uint32(payload[8:12])
			if int(n) <= len(payload)-12 {
				msg = string(payload[12 : 12+n])
			}
		}
		return errors.New(msg)
	}
	return errors.New(fallback)
}

func sftpWrite37(stdin io.Writer, stdout io.Reader, localPath,
	remotePath string, onLog func(string)) error {
	// INIT v3
	var initPayload [4]byte
	binary.BigEndian.PutUint32(initPayload[:], 3)
	if _, err := stdin.Write(sftpPacket37(1, initPayload[:])); err != nil {
		return fmt.Errorf("Gagal membuka SFTP: %s", err.Error())
	}
	typ, _, err := readSftpPacket37(stdout)
	if err != nil || typ != 2 { // VERSION
		return errors.New("Gagal membuka SFTP: versi tidak didukung")
	}
	onLog("Mengunggah paket rilis ke " + remotePath + "...")
	// OPEN id=1, pflags WRITE|CREAT|TRUNC = 0x1a
	openPayload := []byte{0, 0, 0, 1}
	openPayload = append(openPayload, sftpString37(remotePath)...)
	openPayload = append(openPayload, 0, 0, 0, 0x1a, 0, 0, 0, 0)
	if _, err := stdin.Write(sftpPacket37(3, openPayload)); err != nil {
		return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
	}
	typ, payload, err := readSftpPacket37(stdout)
	if err != nil {
		return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
	}
	if typ == 101 { // STATUS
		if err := sftpStatusErr37(payload, "open gagal"); err != nil {
			return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
		}
	}
	if typ != 102 || len(payload) < 8 { // HANDLE
		return errors.New("Gagal mengunggah file via SFTP: handle tidak valid")
	}
	handleLen := binary.BigEndian.Uint32(payload[4:8])
	if int(handleLen) > len(payload)-8 {
		return errors.New("Gagal mengunggah file via SFTP: handle tidak valid")
	}
	handle := payload[8 : 8+handleLen]
	file, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("Gagal membaca berkas lokal: %s", err.Error())
	}
	defer file.Close()
	buf := make([]byte, 32768)
	var offset uint64
	id := uint32(2)
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			p := make([]byte, 4)
			binary.BigEndian.PutUint32(p, id)
			p = append(p, sftpString37(string(handle))...)
			var off [8]byte
			binary.BigEndian.PutUint64(off[:], offset)
			p = append(p, off[:]...)
			p = append(p, sftpString37(string(buf[:n]))...)
			if _, err := stdin.Write(sftpPacket37(6, p)); err != nil {
				return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
			}
			typ, payload, err := readSftpPacket37(stdout)
			if err != nil || typ != 101 {
				return errors.New("Gagal mengunggah file via SFTP: status tidak valid")
			}
			if err := sftpStatusErr37(payload, "write gagal"); err != nil {
				return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
			}
			offset += uint64(n)
			id++
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("Gagal membaca berkas lokal: %s", readErr.Error())
		}
	}
	p := make([]byte, 4)
	binary.BigEndian.PutUint32(p, id)
	p = append(p, sftpString37(string(handle))...)
	if _, err := stdin.Write(sftpPacket37(4, p)); err != nil {
		return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
	}
	typ, payload, err = readSftpPacket37(stdout)
	if err != nil || typ != 101 {
		return errors.New("Gagal mengunggah file via SFTP: status tidak valid")
	}
	if err := sftpStatusErr37(payload, "close gagal"); err != nil {
		return fmt.Errorf("Gagal mengunggah file via SFTP: %s", err.Error())
	}
	return nil
}

// uploadAndExtract37 persis uploadAndExtractRelease.
func (s *Batch36Store) uploadAndExtract37(ctx context.Context,
	t Target36, c Decrypted36, tarPath, releasePath, host string,
	onLog func(string)) error {
	remoteTar := releasePath + "/release.tar.gz"
	if err := s.sftpUpload37(ctx, t, c, tarPath, remoteTar, host,
		onLog); err != nil {
		return err
	}
	onLog("Unggahan paket rilis selesai. Mengekstrak paket di server...")
	extractCmd := strings.Join([]string{
		fmt.Sprintf("tar -xzf %q -C %q", remoteTar, releasePath),
		fmt.Sprintf("rm -f %q", remoteTar),
		fmt.Sprintf("chmod +x %q", releasePath+"/noc-backend"),
		fmt.Sprintf("mkdir -p %q", releasePath+"/.next/cache"),
		fmt.Sprintf("chmod -R u+rwX,go+rX %q", releasePath),
		fmt.Sprintf("chmod -R 777 %q 2>/dev/null || true", releasePath+"/.next/cache"),
		fmt.Sprintf("sudo -n chown -R %s:noc %q 2>/dev/null || true", t.SSHUser, releasePath),
		"sudo -n usermod -aG systemd-journal noc 2>/dev/null || true",
		fmt.Sprintf("test -f /srv/noc/shared/.env && ln -sfn /srv/noc/shared/.env %q || true", releasePath+"/.env"),
	}, " && ")
	code, stdout, stderr, err := s.ExecSSH37(ctx, &t, &c, host,
		extractCmd, 60*time.Second, onLog)
	if err != nil {
		return err
	}
	if code != 0 {
		detail := stderr
		if detail == "" {
			detail = stdout
		}
		return fmt.Errorf("Ekstraksi rilis gagal (exit code %d): %s",
			code, detail)
	}
	onLog("Rilis berhasil diekstrak dan disiapkan di " + releasePath + ".")
	return nil
}
