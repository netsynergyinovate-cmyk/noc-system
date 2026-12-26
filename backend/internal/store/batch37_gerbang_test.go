package store

// Tes regresi gerbang korpus Batch 37: koersi pg
// rollback-history, pesan galat SSH ssh2, redirect
// remote mempertahankan PATCH/DELETE, passphrase
// kunci tak terenkripsi, penulis JSON surrogate.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestBatch37GerbangPgKoersi(t *testing.T) {
	if got := pgText37(float64(42)); got != "42" {
		t.Fatalf("pgText angka=%v", got)
	}
	if got := pgText37(true); got != "true" {
		t.Fatalf("pgText bool=%v", got)
	}
	if got := pgText37("\xed\xa0\x80"); got != "\uFFFD" {
		t.Fatalf("pgText surrogate=%q", got)
	}
	arr := pgTextArray37([]any{float64(1), float64(2)})
	if got := strings.Join(arr.([]string), ","); got != "1,2" {
		t.Fatalf("pgTextArray angka=%q", got)
	}
	if got := pgInt37(float64(150)); got != int64(150) {
		t.Fatalf("pgInt bulat=%v", got)
	}
	if got := pgInt37(1.5); got != "1.5" {
		t.Fatalf("pgInt pecahan=%v, mau teks ditolak PG", got)
	}
}

func TestBatch37GerbangSSHErrorText(t *testing.T) {
	cases := []struct {
		err  error
		host string
		port int
		want string
	}{
		{errors.New("dial tcp 127.0.0.1:8948: connect: connection refused"),
			"127.0.0.1", 8948, "connect ECONNREFUSED 127.0.0.1:8948"},
		{errors.New("ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain"),
			"127.0.0.1", 8947, "All configured authentication methods failed"},
		{errors.New("ssh: handshake failed: host key berubah: SHA256:x"),
			"127.0.0.1", 8947, "Host denied (verification failed)"},
		{errors.New("ssh: no key found"),
			"127.0.0.1", 8947, "Cannot parse privateKey: Unsupported key format"},
		{errors.New("invalid port"), "127.0.0.1", -1,
			"Port should be >= 0 and < 65536. Received type number (-1)."},
	}
	for _, c := range cases {
		if got := sshErrorText37(c.err, c.host, c.port); got != c.want {
			t.Fatalf("sshErrorText=%q mau %q", got, c.want)
		}
	}
}

func TestBatch37GerbangPassphraseKunciPolos(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	keyText := string(pem.EncodeToMemory(block))
	signer, err := parseSigner37(keyText, "frasa-uji")
	if err != nil || signer == nil {
		t.Fatalf("passphrase kunci polos harus diabaikan: %v", err)
	}
	fp, err := computeFingerprint37(keyText, "frasa-uji")
	if err != nil || !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("fingerprint=%q err=%v", fp, err)
	}
}

func TestBatch37GerbangRedirectPertahankanMethod(t *testing.T) {
	var methods []string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			methods = append(methods, r.Method)
			bodies = append(bodies, string(raw))
			if r.URL.Path == "/awal" {
				http.Redirect(w, r, "/tujuan", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
	defer srv.Close()
	s := &Batch36Store{}
	status, raw, errText := s.fetchRemote37(context.Background(),
		http.MethodPatch, srv.URL+"/awal", "tok-uji",
		[]byte(`{"status":"baru"}`))
	if status != 200 || errText != "" || string(raw) != `{"ok":true}` {
		t.Fatalf("status=%d raw=%s err=%q", status, raw, errText)
	}
	if strings.Join(methods, ",") != "PATCH,PATCH" {
		t.Fatalf("methods=%v, mau PATCH,PATCH", methods)
	}
	if bodies[1] != `{"status":"baru"}` {
		t.Fatalf("body redirect=%q", bodies[1])
	}
}

func TestBatch37GerbangJSONStringSurrogate(t *testing.T) {
	obj := NewObj().Set("label", "\xed\xa0\x80")
	raw, err := obj.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"label":"\ud800"}` {
		t.Fatalf("json=%s", raw)
	}
}
