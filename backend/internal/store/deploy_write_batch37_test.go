package store

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// Batch 37 store unit: fingerprint kunci fixture,
// klasifikasi SSH, sanitasi versi (.. lolos),
// checksum JSON, SFTP tulis mock pipe, build
// bundle prebuilt fixture, upsert SQL config,
// backups/rollback-history in-memory pool nil.
// Nol jaringan keluar, nol host/kredensial asli.

func TestBatch37FingerprintClassifySanitize(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	keyText := string(pem.EncodeToMemory(block))
	fp, err := computeFingerprint37(keyText, "")
	if err != nil || !strings.HasPrefix(fp, "SHA256:") ||
		strings.Contains(fp, "=") {
		t.Fatalf("fingerprint = %q %v", fp, err)
	}
	if _, err := computeFingerprint37("bukan kunci", ""); err == nil {
		t.Error("kunci rusak harus galat")
	}
	for msg, want := range map[string]string{
		"dial tcp: i/o timeout":                         "HOST_UNREACHABLE",
		"ssh: handshake failed: unable to authenticate": "AUTH_FAILED",
		"connection refused":                            "HOST_UNREACHABLE",
		"host key mismatch":                             "HOST_KEY_CHANGED",
		"sesuatu lain":                                  "UNKNOWN",
	} {
		cat, _ := classifySSH37(errors.New(msg), "192.0.2.10", "lan")
		if cat != want {
			t.Errorf("classify %q = %s mau %s", msg, cat, want)
		}
	}
	if v, err := sanitizeVersion37(".."); err != nil || v != ".." {
		t.Errorf("sanitize .. = %q %v (legacy lolos)", v, err)
	}
	if _, err := sanitizeVersion37("v1;rm -rf"); err == nil {
		t.Error("versi ilegal harus galat")
	}
	// Checksum JSON kunci terurut deterministik.
	a := jsJSON37(map[string]any{"b": int64(2), "a": "x"})
	if a != `{"a":"x","b":2}` {
		t.Errorf("jsJSON = %s", a)
	}
	// Cap output SSH 4 MiB galat, bukan potong diam.
	w := &cappedWriter37{limit: 4}
	if _, err := w.Write([]byte("12345")); err != nil || !w.truncated || w.buf.Len() != 4 {
		t.Errorf("cap writer = %v truncated=%v len=%d", err, w.truncated, w.buf.Len())
	}
}

func TestBatch37SftpWriteMock(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "bundle.tar.gz")
	if err := os.WriteFile(local, []byte("isi-bundle-sintetis"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Server SFTP mock: INIT->VERSION, OPEN->HANDLE,
	// WRITE->STATUS ok, CLOSE->STATUS ok.
	clientIn, serverOut := io.Pipe()
	serverIn, clientOut := io.Pipe()
	go func() {
		for {
			typ, payload, err := readSftpPacket37(serverIn)
			if err != nil {
				return
			}
			switch typ {
			case 1: // INIT
				ver := make([]byte, 4)
				binary.BigEndian.PutUint32(ver, 3)
				_, _ = serverOut.Write(sftpPacket37(2, ver))
			case 3: // OPEN
				id := payload[:4]
				resp := append(append([]byte{}, id...),
					sftpString37("handle-1")...)
				_, _ = serverOut.Write(sftpPacket37(102, resp))
			case 6, 4: // WRITE, CLOSE
				id := payload[:4]
				resp := append(append([]byte{}, id...),
					0, 0, 0, 0)
				_, _ = serverOut.Write(sftpPacket37(101, resp))
			}
		}
	}()
	if err := sftpWrite37(clientOut, clientIn, local,
		"/tmp/bundle.tar.gz", func(string) {}); err != nil {
		t.Fatalf("sftpWrite = %v", err)
	}
	_ = clientOut.Close()
	_ = serverOut.Close()
}

func TestBatch37BuildBundlePrebuilt(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"package.json": `{"version":"1.2.3.4"}`,
		"server.js":    "// sintetis",
		"noc-backend":  "binari-sintetis",
	} {
		if err := os.WriteFile(filepath.Join(dir, name),
			[]byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"drizzle", "scripts", "systemd", "public", filepath.Join(".next", "static")} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := NewBatch36Store(nil, func(k string) string {
		if k == "NOC_PREBUILT_RELEASE" {
			return "1"
		}
		return ""
	})
	s.cwd37 = dir
	s.tmpRoot37 = t.TempDir()
	tarPath, size, err := s.buildReleaseBundle37(context.Background(),
		"1.2.3.4+build.sintetis", func(string) {})
	if err != nil || size == 0 {
		t.Fatalf("build = %s %d %v", tarPath, size, err)
	}
	if _, err := os.Stat(tarPath); err != nil {
		t.Errorf("tar tidak ada: %v", err)
	}
}

func TestBatch37UpsertSQLAndMemory(t *testing.T) {
	cfg := syncTables37[0]
	sql := upsertSQL37(cfg, []string{"id", "name"},
		[][]any{{"id-1", "O'Brien"}}, map[string]string{})
	if !strings.Contains(sql, "INSERT INTO") ||
		!strings.Contains(sql, "O''Brien") ||
		!strings.Contains(sql, "ON CONFLICT") {
		t.Errorf("upsert SQL = %s", sql)
	}
	// Backups pool nil: snapshot in-memory prepend.
	s := NewBatch36Store(nil, nil)
	s.now = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local) }
	s.rand37 = func() string { return "abcd1234" }
	obj := s.CreateBackup37(context.Background(), "full_snapshot", true,
		nil, false)
	raw := objJSON37(obj)
	if !strings.Contains(raw, "sha256-") ||
		!strings.Contains(raw, "canRestore") {
		t.Errorf("backup obj = %s", raw)
	}
	if len(s.backupSnapshots) < 1 {
		t.Errorf("snapshot in-memory = %d", len(s.backupSnapshots))
	}
	// Rollback-history pool nil: event in-memory.
	event := NewObj().Set("migrationFile", "0001.sql").
		Set("reason", "uji").Set("status", "sukses")
	out := s.RecordRollback37(context.Background(), event)
	if v, _ := out.Get("migrationFile"); v != "0001.sql" {
		t.Errorf("rollback event = %v", v)
	}
	if len(s.rollbackEvents) < 1 {
		t.Errorf("rollback in-memory = %d", len(s.rollbackEvents))
	}
	// Step logger tail 15000.
	var flushed bytes.Buffer
	_ = flushed
	l := &stepLogger37{s: s, ctx: context.Background(), last: time.Now()}
	l.log(strings.Repeat("x", 20000))
	if len([]rune(l.buf)) > 15000 {
		t.Errorf("tail logger = %d", len([]rune(l.buf)))
	}
}

func objJSON37(o *Obj) string {
	var b strings.Builder
	writeJSJSON37(&b, o)
	return b.String()
}

// --- regresi perbaikan Galang B1/B2 + P2 + Dewi M1 ---

func TestBatch37RunLocalCapEnvTimeout(t *testing.T) {
	dir := t.TempDir()
	// B1: output lewat cap dibunuh + galat, tidak
	// ditampung tanpa batas.
	start := time.Now()
	_, err := runLocalCap37(context.Background(),
		"while :; do printf '0123456789abcdef'; done",
		dir, nil, 1024, 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "maxBuffer") {
		t.Fatalf("cap lokal = %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("cap lokal lambat dibunuh: %v", time.Since(start))
	}
	// B1: build menggantung kena deadline perintah.
	start = time.Now()
	_, err = runLocalCap37(context.Background(),
		"while :; do :; done", dir, nil, 1024, 200*time.Millisecond)
	if err == nil {
		t.Fatal("deadline lokal harus galat")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("deadline lokal tidak membunuh: %v", time.Since(start))
	}
	// B1: env backend utuh tidak diteruskan; hanya
	// allowlist + override eksplisit.
	t.Setenv("SECRET_BACKEND_SINTETIS37", "jangan-bocor")
	out, err := runLocal37(context.Background(),
		"printf '%s|%s|%s' \"$SECRET_BACKEND_SINTETIS37\" \"$PATH\" \"$OVERRIDE37\"",
		dir, map[string]string{"OVERRIDE37": "ya"})
	if err != nil {
		t.Fatalf("env lokal = %v", err)
	}
	if strings.Contains(out, "jangan-bocor") ||
		!strings.HasPrefix(out, "|") ||
		!strings.HasSuffix(out, "|ya") {
		t.Fatalf("env lokal bocor/kurang: %q", out)
	}
}

func TestBatch37CopyTreeSymlink(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	outside := filepath.Join(base, "luar.txt")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("rahasia-luar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "asli.txt"),
		[]byte("isi-asli"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink relatif di dalam akar: disalin sebagai
	// symlink, isi target tidak diduplikasi/diikuti.
	if err := os.Symlink("sub/asli.txt",
		filepath.Join(src, "tautan-dalam")); err != nil {
		t.Fatal(err)
	}
	// Siklus symlink: tidak rekursi tanpa ujung.
	if err := os.Symlink("siklus",
		filepath.Join(src, "siklus")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(base, "dst")
	if err := copyTree37(src, dst); err != nil {
		t.Fatalf("copy dalam+siklus = %v", err)
	}
	if target, err := os.Readlink(
		filepath.Join(dst, "tautan-dalam")); err != nil ||
		target != "sub/asli.txt" {
		t.Fatalf("symlink dalam = %q %v", target, err)
	}
	if _, err := os.Readlink(filepath.Join(dst, "siklus")); err != nil {
		t.Fatalf("symlink siklus = %v", err)
	}
	// Symlink keluar akar (relatif + absolut) ditolak,
	// isi luar tidak ikut tersalin.
	for name, target := range map[string]string{
		"keluar-relatif": "../luar.txt",
		"keluar-absolut": outside,
	} {
		src2 := filepath.Join(base, "src-"+name)
		if err := os.MkdirAll(src2, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target,
			filepath.Join(src2, "tautan")); err != nil {
			t.Fatal(err)
		}
		dst2 := filepath.Join(base, "dst-"+name)
		if err := copyTree37(src2, dst2); err == nil {
			t.Fatalf("%s harus ditolak", name)
		}
		if raw, err := os.ReadFile(
			filepath.Join(dst2, "tautan")); err == nil &&
			strings.Contains(string(raw), "rahasia-luar") {
			t.Fatalf("%s isi luar ikut tersalin", name)
		}
	}
	// Sumber akar symlink ditolak.
	if err := os.Symlink(src, filepath.Join(base, "akar-tautan")); err != nil {
		t.Fatal(err)
	}
	if err := copyTree37(filepath.Join(base, "akar-tautan"),
		filepath.Join(base, "dst-akar")); err == nil {
		t.Fatal("akar symlink harus ditolak")
	}
	// Batas entri/kedalaman ditegakkan.
	if err := copyTreeLimit37(src,
		filepath.Join(base, "dst-limit"), 2, 100); err == nil {
		t.Fatal("batas entri harus galat")
	}
	if err := copyTreeLimit37(src,
		filepath.Join(base, "dst-depth"), 100, 0); err == nil {
		t.Fatal("batas kedalaman harus galat")
	}
	// Bit istimewa tidak diwarisi.
	suid := filepath.Join(src, "sub", "suid.bin")
	if err := os.WriteFile(suid, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(suid, 0o4755); err != nil {
		t.Fatal(err)
	}
	dst3 := filepath.Join(base, "dst-mode")
	if err := copyTree37(src, dst3); err != nil {
		t.Fatalf("copy mode = %v", err)
	}
	if info, err := os.Stat(filepath.Join(dst3, "sub", "suid.bin")); err != nil ||
		info.Mode().Perm() != 0o755 || info.Mode()&os.ModeSetuid != 0 {
		t.Fatalf("mode salinan = %v %v", info.Mode(), err)
	}
}

func TestBatch37CappedWriterOnOutput(t *testing.T) {
	// P2-1: onOutput berhenti di cap, overflow sekali.
	var got []string
	overflows := 0
	w := &cappedWriter37{limit: 4,
		onOutput:   func(s string) { got = append(got, s) },
		onOverflow: func() { overflows++ }}
	_, _ = w.Write([]byte("abcdef"))
	_, _ = w.Write([]byte("ghij"))
	if strings.Join(got, "") != "abcd" || overflows != 1 ||
		!w.isTruncated() || w.buf.String() != "abcd" {
		t.Fatalf("onOutput cap = %q overflow=%d buf=%q",
			got, overflows, w.buf.String())
	}
}

func TestBatch37RedirectDowngradeToken(t *testing.T) {
	// P2-5: https->http host sama melepas token;
	// https->https host sama mempertahankannya;
	// lintas host selalu melepas.
	cases := []struct {
		from, to string
		wantKeep bool
	}{
		{"https://contoh.test/a", "http://contoh.test/b", false},
		{"https://contoh.test/a", "https://contoh.test/b", true},
		{"https://contoh.test/a", "https://lain.test/b", false},
		{"http://contoh.test/a", "http://contoh.test/b", true},
	}
	for _, tc := range cases {
		from := mustReq37(t, tc.from)
		to := mustReq37(t, tc.to)
		to.Header.Set("x-monitor-token", "token-sintetis")
		if err := checkRedirect37(to, []*http.Request{from}); err != nil {
			t.Fatalf("redirect %s->%s = %v", tc.from, tc.to, err)
		}
		kept := to.Header.Get("x-monitor-token") != ""
		if kept != tc.wantKeep {
			t.Errorf("redirect %s->%s token kept=%v mau %v",
				tc.from, tc.to, kept, tc.wantKeep)
		}
	}
}

func TestBatch37GitRevParseTimeoutEnv(t *testing.T) {
	// P2-4: git menggantung kena deadline; env
	// secret backend tidak diteruskan ke git.
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"if [ -n \"$SECRET_BACKEND_SINTETIS37\" ]; then echo bocor; exit 0; fi\n" +
		"while :; do :; done\n"
	if err := os.WriteFile(filepath.Join(bin, "git"),
		[]byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"),
		[]byte(`{"version":"9.9.9.9"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("SECRET_BACKEND_SINTETIS37", "jangan-bocor")
	old := gitTimeout37
	gitTimeout37 = 200 * time.Millisecond
	defer func() { gitTimeout37 = old }()
	s := NewBatch36Store(nil, nil)
	s.cwd37 = dir
	start := time.Now()
	semver, commit := s.appVersionReal37()
	if semver != "9.9.9.9" || commit != "local" {
		t.Fatalf("versi = %s %s", semver, commit)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("git tidak kena deadline: %v", time.Since(start))
	}
}

func mustReq37(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}
