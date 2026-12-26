package store

// Batch 36 sisi host: server-status (filesystem
// /srv/noc + /proc + exec lokal persis legacy),
// fetch remote proxy-status/feature-markers
// (SSRF persis legacy Q6), SSH exec access-info,
// embed install.sh byte-identik. Di compose
// backend kontainer tanpa mount /srv/systemd/
// docker/journal: spek/log/layanan menggambarkan
// kontainer, versi Tidak diketahui (Q10) —
// native systemd setara legacy.

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

//go:embed install_batch36.sh
var installScript36 []byte

// InstallScript36 isi embed byte-identik
// scripts/install.sh repo (tes sinkron menjaga);
// deviasi Q9: berkas lokal operator yang diubah
// di filesystem app tidak ikut tersebar.
func (s *Batch36Store) InstallScript36() []byte {
	return installScript36
}

// Cap ketahanan kode baru (P1 Galang, deviasi
// aman tercatat Q13): body remote maks 4 MiB,
// stdout SSH maks 64 KiB; lewat cap = gagal
// (fetch failed / token kosong), bukan OOM.
const (
	maxRemoteBody36 = 4 << 20
	maxSSHStdout36  = 64 << 10
)

// FetchRemote36 GET URL bebas pemanggil persis
// fetch legacy: redirect diikuti (maks 20),
// timeout hanya sampai header diterima (timer
// dibersihkan; baca body dibatasi ctx pemanggil
// + cap maxRemoteBody36), header Accept +
// x-monitor-token bila token terisi — token
// dilepas pada redirect lintas host (P2 Galang,
// deviasi aman Q13). jsErr meniru pesan Error
// JS: timeout abort, jaringan "fetch failed",
// URL rusak "Failed to parse URL" generik tanpa
// menggemakan URL pemanggil (P2 Galang, Q13).
func (s *Batch36Store) FetchRemote36(ctx context.Context, rawURL,
	token string, timeout time.Duration) (int, []byte, string) {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		rawURL, nil)
	if err != nil || req.URL.Host == "" || req.URL.User != nil {
		// URL beruserinfo ditolak fetch legacy;
		// pesan generik tanpa gema kredensial (Q13).
		return 0, nil, "Failed to parse URL"
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("x-monitor-token", token)
	}
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 21 {
				return errors.New("fetch failed")
			}
			if len(via) > 0 && req.URL.Host != via[0].URL.Host {
				req.Header.Del("x-monitor-token")
			}
			return nil
		},
	}
	timer := time.AfterFunc(timeout, cancel)
	res, err := client.Do(req)
	timer.Stop()
	if err != nil {
		if reqCtx.Err() != nil && ctx.Err() == nil {
			return 0, nil, "This operation was aborted"
		}
		return 0, nil, "fetch failed"
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body,
		maxRemoteBody36+1))
	if err != nil || len(body) > maxRemoteBody36 {
		return 0, nil, "fetch failed"
	}
	return res.StatusCode, body, ""
}

// sshExecReal36 persis executeSshCommand: ready
// timeout 10 dtk, host-key diverifikasi hanya
// bila fingerprint tersimpan (selain itu TOFU),
// password + keyboard-interactive + private key.
func (s *Batch36Store) sshExecReal36(ctx context.Context, t Target36,
	c Decrypted36, host, command string) (string, error) {
	var methods []ssh.AuthMethod
	if c.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if c.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(
				[]byte(c.PrivateKey), []byte(c.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(c.PrivateKey))
		}
		if err != nil {
			return "", err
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
	config := &ssh.ClientConfig{
		User:    t.SSHUser,
		Auth:    methods,
		Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if t.HostKeyFingerprint == nil ||
				*t.HostKeyFingerprint == "" {
				return nil
			}
			sum := sha256.Sum256(key.Marshal())
			fp := "SHA256:" + strings.TrimRight(
				base64.StdEncoding.EncodeToString(sum[:]), "=")
			if fp != *t.HostKeyFingerprint {
				return errors.New("host key berubah")
			}
			return nil
		},
	}
	addr := net.JoinHostPort(host, strconv.Itoa(t.Port))
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	// Handshake+NewSession wajib menghormati ctx
	// dan deadline 10 dtk (P1 Galang): target yang
	// menerima TCP lalu diam tidak menggantung
	// goroutine/FD. Watcher menutup conn saat ctx
	// batal; deadline conn jadi batas keras.
	deadline := time.Now().Add(10 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)
	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-handshakeDone:
		}
	}()
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		close(handshakeDone)
		_ = conn.Close()
		return "", err
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	defer client.Close()
	session, err := client.NewSession()
	close(handshakeDone)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		return "", err
	}
	defer session.Close()
	stdout := &cappedBuffer36{limit: maxSSHStdout36}
	session.Stdout = stdout
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case <-ctx.Done():
		_ = session.Close()
		_ = client.Close()
		return "", ctx.Err()
	case err := <-done:
		// Kode keluar bukan nol tetap resolve
		// persis legacy (close code diteruskan).
		var exitErr *ssh.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			return "", err
		}
		if stdout.truncated {
			return "", errors.New("stdout SSH melebihi cap")
		}
		return stdout.buf.String(), nil
	}
}

// cappedBuffer36 menampung stdout SSH sampai
// limit; kelebihan dibuang (Write tetap sukses
// agar sesi tidak macet) dan ditandai truncated
// supaya pemanggil gagal, bukan token parsial.
type cappedBuffer36 struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer36) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
			c.truncated = true
		} else {
			c.buf.Write(p)
		}
	} else if len(p) > 0 {
		c.truncated = true
	}
	return len(p), nil
}

func execLocal36(ctx context.Context, command string,
	timeout time.Duration) string {
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, _ := exec.CommandContext(cmdCtx, "sh", "-c", command).Output()
	return strings.TrimSpace(string(out))
}

func readFile36(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

var (
	memAvail36   = regexp.MustCompile(`(?i)MemAvailable:\s+(\d+)\s+kB`)
	memTotal36   = regexp.MustCompile(`(?i)MemTotal:\s+(\d+)\s+kB`)
	swapTotal36  = regexp.MustCompile(`(?i)SwapTotal:\s+(\d+)\s+kB`)
	swapFree36   = regexp.MustCompile(`(?i)SwapFree:\s+(\d+)\s+kB`)
	prettyName36 = regexp.MustCompile(`PRETTY_NAME="?([^"\n]+)"?`)
	cpuModel36   = regexp.MustCompile(`(?m)^model name\s*:\s*(.+)$`)
)

func roundDiv36(kb int64) int64 { return (kb + 512) / 1024 }

// ServerStatus36 persis route server-status:
// snapshot file, symlink versi, spek host, lock
// pid, exec paralel, runs DB (galat []), log
// journal/snapshot, diagnostik OOM.
func (s *Batch36Store) ServerStatus36(ctx context.Context) *Obj {
	shared := filepath.Join(s.srvRoot, "shared")
	var fileStatus map[string]any
	if raw, ok := readFile36(filepath.Join(shared,
		"server-status.json")); ok {
		_ = json.Unmarshal([]byte(raw), &fileStatus)
	}
	activeVersion := "Tidak diketahui"
	if target, err := os.Readlink(filepath.Join(s.srvRoot,
		"current")); err == nil {
		parts := strings.Split(target, "/")
		activeVersion = parts[len(parts)-1]
		if activeVersion == "" {
			activeVersion = target
		}
	}
	var rollbackTarget any
	if raw, ok := readFile36(filepath.Join(shared,
		".rollback-target")); ok {
		parts := strings.Split(strings.TrimSpace(raw), "/")
		if last := parts[len(parts)-1]; last != "" {
			rollbackTarget = last
		}
	}
	// Spek CPU/RAM/swap/OS/disk.
	cores := runtime.NumCPU()
	model := "Standard vCPU"
	if raw, ok := readFile36(filepath.Join(s.procRoot,
		"cpuinfo")); ok {
		if m := cpuModel36.FindStringSubmatch(raw); m != nil {
			model = strings.TrimSpace(m[1])
		}
	}
	loadAvg := []any{0.0, 0.0, 0.0}
	if raw, ok := readFile36(filepath.Join(s.procRoot,
		"loadavg")); ok {
		fields := strings.Fields(raw)
		for i := 0; i < 3 && i < len(fields); i++ {
			if v, err := strconv.ParseFloat(fields[i], 64); err == nil {
				loadAvg[i] = v
			}
		}
	}
	var totalMemMb, freeMemMb int64
	swap := NewObj().Set("totalMb", int64(0)).Set("usedMb", int64(0)).
		Set("freeMb", int64(0)).Set("usePercent", int64(0)).
		Set("active", false)
	if raw, ok := readFile36(filepath.Join(s.procRoot,
		"meminfo")); ok {
		if m := memTotal36.FindStringSubmatch(raw); m != nil {
			kb, _ := strconv.ParseInt(m[1], 10, 64)
			totalMemMb = roundDiv36(kb)
		}
		if m := memAvail36.FindStringSubmatch(raw); m != nil {
			kb, _ := strconv.ParseInt(m[1], 10, 64)
			freeMemMb = roundDiv36(kb)
		}
		if m := swapTotal36.FindStringSubmatch(raw); m != nil {
			totalKb, _ := strconv.ParseInt(m[1], 10, 64)
			var freeKb int64
			if mf := swapFree36.FindStringSubmatch(raw); mf != nil {
				freeKb, _ = strconv.ParseInt(mf[1], 10, 64)
			}
			total, free := roundDiv36(totalKb), roundDiv36(freeKb)
			used := total - free
			if used < 0 {
				used = 0
			}
			pct := int64(0)
			if total > 0 {
				pct = (used*100 + total/2) / total
			}
			swap = NewObj().Set("totalMb", total).Set("usedMb", used).
				Set("freeMb", free).Set("usePercent", pct).
				Set("active", total > 0)
		}
	}
	usedMemMb := totalMemMb - freeMemMb
	if usedMemMb < 0 {
		usedMemMb = 0
	}
	memPct := int64(0)
	if totalMemMb > 0 {
		memPct = (usedMemMb*100 + totalMemMb/2) / totalMemMb
	}
	osDistro := ""
	if raw, ok := readFile36(s.osRelease); ok {
		if m := prettyName36.FindStringSubmatch(raw); m != nil {
			osDistro = m[1]
		}
	}
	if osDistro == "" {
		release := ""
		if raw, ok := readFile36(filepath.Join(s.procRoot, "sys",
			"kernel", "osrelease")); ok {
			release = strings.TrimSpace(raw)
		}
		osType := runtime.GOOS
		if osType == "linux" {
			osType = "Linux"
		}
		osDistro = strings.TrimSpace(osType + " " + release)
	}
	hostname, _ := os.Hostname()
	uptimeSec := int64(0)
	if raw, ok := readFile36(filepath.Join(s.procRoot,
		"uptime")); ok {
		if fields := strings.Fields(raw); len(fields) > 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
				uptimeSec = int64(v + 0.5)
			}
		}
	}
	disk := NewObj().Set("totalMb", int64(0)).Set("usedMb", int64(0)).
		Set("freeMb", int64(0)).Set("usePercent", int64(0)).
		Set("path", "/")
	diskPath := "/"
	if _, err := os.Stat(s.srvRoot); err == nil {
		diskPath = s.srvRoot
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &stat); err == nil {
		total := int64((stat.Blocks*uint64(stat.Bsize) +
			512*1024) / 1024 / 1024)
		free := int64((stat.Bavail*uint64(stat.Bsize) +
			512*1024) / 1024 / 1024)
		used := total - free
		if used < 0 {
			used = 0
		}
		pct := int64(0)
		if total > 0 {
			pct = (used*100 + total/2) / total
		}
		disk = NewObj().Set("totalMb", total).Set("usedMb", used).
			Set("freeMb", free).Set("usePercent", pct).
			Set("path", diskPath)
	}
	// Proses aktif dari lock pid.
	activeProcess := NewObj().Set("running", false)
	if raw, ok := readFile36(filepath.Join(shared,
		".deploy-lock")); ok {
		var lock struct {
			PID       *float64 `json:"pid"`
			Command   string   `json:"command"`
			StartedAt string   `json:"startedAt"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(raw)),
			&lock) == nil && lock.PID != nil {
			pid := int(*lock.PID)
			alive := false
			if _, err := os.Stat(filepath.Join(s.procRoot,
				strconv.Itoa(pid))); err == nil {
				alive = true
			} else if proc, err := os.FindProcess(pid); err == nil {
				err = proc.Signal(syscall.Signal(0))
				alive = err == nil ||
					errors.Is(err, syscall.EPERM)
			}
			if alive {
				command := lock.Command
				if command == "" {
					command = "noc-system deploy"
				}
				started := lock.StartedAt
				if started == "" {
					started = iso36(s.now())
				}
				activeProcess = NewObj().Set("running", true).
					Set("command", command).
					Set("startedAt", started)
			}
		}
	}
	// Exec paralel persis legacy.
	commands := []struct {
		cmd     string
		timeout time.Duration
	}{
		{"systemctl is-active noc-web noc-backend 2>/dev/null || true", 1500 * time.Millisecond},
		{`docker ps --format "{{.Names}}\t{{.Status}}" 2>/dev/null`, 1500 * time.Millisecond},
		{"journalctl -u noc-web -u noc-backend -n 50 --no-pager 2>/dev/null", 2 * time.Second},
		{"journalctl -u noc-web -u noc-backend -p err -n 50 --no-pager 2>/dev/null", 2 * time.Second},
		{`dmesg -T 2>/dev/null | grep -iE "oom[- ]killer|out of memory" | tail -n 5 2>/dev/null`, 1500 * time.Millisecond},
	}
	outs := make([]string, len(commands))
	var wg sync.WaitGroup
	for i, c := range commands {
		wg.Add(1)
		go func(i int, cmd string, timeout time.Duration) {
			defer wg.Done()
			outs[i] = s.execLocal(ctx, cmd, timeout)
		}(i, c.cmd, c.timeout)
	}
	wg.Wait()
	systemdOut, dockerPs, liveLogs, errLogs, oomDmesg :=
		outs[0], outs[1], outs[2], outs[3], outs[4]
	webStatus, beStatus := "inactive", "inactive"
	if systemdOut != "" {
		lines := strings.Split(systemdOut, "\n")
		if len(lines) > 0 && strings.TrimSpace(lines[0]) == "active" {
			webStatus = "active"
		}
		if len(lines) > 1 && strings.TrimSpace(lines[1]) == "active" {
			beStatus = "active"
		}
	}
	pgStatus, genieStatus := "inactive", "inactive"
	osrmStatus, nineStatus := "inactive", "inactive"
	if dockerPs != "" {
		for _, line := range strings.Split(dockerPs, "\n") {
			if line == "" {
				continue
			}
			name, status, _ := strings.Cut(line, "\t")
			st := "inactive"
			if status != "" {
				st = "active"
			}
			switch {
			case strings.Contains(name, "noc-postgres") ||
				strings.Contains(name, "postgres"):
				pgStatus = st
			case strings.Contains(name, "genieacs"):
				genieStatus = st
			case strings.Contains(name, "osrm"):
				osrmStatus = st
			case strings.Contains(name, "9router") ||
				strings.Contains(name, "simulator"):
				nineStatus = st
			}
		}
	}
	runs := s.RecentRuns36(ctx)
	splitLines := func(out string) []any {
		lines := []any{}
		if out != "" {
			for _, l := range strings.Split(out, "\n") {
				if l != "" {
					lines = append(lines, l)
				}
			}
		}
		return lines
	}
	terminalLogs := splitLines(liveLogs)
	recentErrors := splitLines(errLogs)
	if len(recentErrors) == 0 && fileStatus != nil {
		if arr, ok := fileStatus["recentErrors"].([]any); ok {
			recentErrors = arr
		}
	}
	if len(terminalLogs) == 0 && fileStatus != nil {
		if arr, ok := fileStatus["terminalLogs"].([]any); ok {
			terminalLogs = arr
		}
	}
	swapFree, _ := swap.Get("freeMb")
	swapActive, _ := swap.Get("active")
	diskTotal, _ := disk.Get("totalMb")
	diskFree, _ := disk.Get("freeMb")
	warnings := []any{}
	if freeMemMb < 500 &&
		(swapActive != true || swapFree.(int64) < 256) {
		warnings = append(warnings, fmt.Sprintf(
			"RAM bebas sangat tipis (%d MB tersedia) tanpa swap memadai (%d MB bebas). Risiko tinggi OOM Killer menghentikan build/deploy secara senyap.",
			freeMemMb, swapFree))
	}
	if diskTotal.(int64) > 0 && diskFree.(int64) < 2048 {
		warnings = append(warnings, fmt.Sprintf(
			"Ruang disk tersisa sangat sedikit (%d MB bebas dari %d MB). Harap bersihkan rilis lama atau cache docker.",
			diskFree, diskTotal))
	}
	oomCheck := oomDmesg
	if oomCheck == "" {
		oomCheck = s.execLocal(ctx,
			`journalctl -k -n 50 --no-pager 2>/dev/null | grep -iE "oom[- ]killer|out of memory" | tail -n 5 2>/dev/null`,
			1500*time.Millisecond)
	}
	oomDetected := false
	oomDetails := []any{}
	if oomCheck != "" {
		oomDetected = true
		oomDetails = splitLines(oomCheck)
		warnings = append(warnings,
			"Terdeteksi peristiwa Linux OOM Killer di kernel log baru-baru ini.")
	}
	version := any(activeVersion)
	if fileStatus != nil {
		if v, ok := fileStatus["version"]; ok && v != nil && v != "" {
			version = v
		}
		if v, ok := fileStatus["rollbackTarget"]; ok && v != nil && v != "" {
			rollbackTarget = v
		}
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "ia32"
	}
	feature := func(status string, port any, name string) *Obj {
		o := NewObj().Set("status", status)
		if ports, ok := port.([]any); ok {
			o.Set("ports", ports)
		} else {
			o.Set("port", port)
		}
		return o.Set("name", name)
	}
	netflowStatus := "inactive"
	if beStatus == "active" {
		netflowStatus = "active"
	}
	return NewObj().Set("ok", true).
		Set("activeVersion", version).
		Set("rollbackTarget", rollbackTarget).
		Set("specs", NewObj().Set("os", osDistro).Set("arch", arch).
			Set("hostname", hostname).
			Set("uptimeSeconds", uptimeSec).
			Set("cpu", NewObj().Set("cores", cores).
				Set("model", model).Set("loadAvg", loadAvg)).
			Set("memory", NewObj().Set("totalMb", totalMemMb).
				Set("freeMb", freeMemMb).Set("usedMb", usedMemMb).
				Set("usedPercent", memPct)).
			Set("swap", swap).Set("disk", disk)).
		Set("activeProcess", activeProcess).
		Set("services", NewObj().Set("web", webStatus).
			Set("backend", beStatus).Set("postgres", pgStatus)).
		Set("features", NewObj().
			Set("web", feature(webStatus, 3000,
				"NOC Web Dashboard (Next.js 16)")).
			Set("backend", feature(beStatus, 8080,
				"NOC Backend Engine (Go)")).
			Set("postgres", feature(pgStatus, 5432,
				"Database PostgreSQL & TimescaleDB")).
			Set("genieacs", feature(genieStatus,
				[]any{7547, 7557, 7558},
				"GenieACS TR-069 CPE (CWMP :7547, NBI :7557, UI :7558)")).
			Set("osrm", feature(osrmStatus, 5000,
				"OSRM Road Snap & Fiber Routing (:5000)")).
			Set("nineRouter", feature(nineStatus, 20128,
				"9router Decolua AI Proxy & Lab (:20128)")).
			Set("netflow", feature(netflowStatus, 2055,
				"NetFlow Collector (UDP IPFIX)"))).
		Set("recentRuns", runs).
		Set("recentErrors", recentErrors).
		Set("terminalLogs", terminalLogs).
		Set("diagnostics", NewObj().Set("warnings", warnings).
			Set("oomDetected", oomDetected).
			Set("oomDetails", oomDetails)).
		Set("updatedAt", iso36(s.now()))
}
