package collector

import (
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

// Batch 19 fondasi enkripsi perangkat tulis (0 endpoint, tanpa flag):
// EncryptCredential harus cermin persis format legacy Node
// (src/lib/encryption-core.ts): base64(iv12):base64(tag16):base64(ct).

var b19Format = regexp.MustCompile(`^[A-Za-z0-9+/]{16}:[A-Za-z0-9+/]{22}==:[A-Za-z0-9+/]*={0,2}$`)

func TestBatch19EncryptRoundtrip(t *testing.T) {
	secrets := map[string]string{
		"kunci 32 byte":        "noc-device-secret-key-32chars-ok",
		"kunci pendek":         "kunci-pendek",
		"kunci lebih 32 byte":  strings.Repeat("k", 64),
		"kunci unicode":        "kunci-🔐-é-日本語",
		"kunci 32 karakter mb": strings.Repeat("é", 32), // 64 byte -> SHA-256
		"kunci spasi tepi":     " kunci-berspasi ",
	}
	plains := []string{
		"",
		"abc123",
		"P@ss w0rd!#$%^&*()",
		"  spasi tepi  ",
		"a:b:c",
		"sandi-ÄÖü-日本語-🔐",
		strings.Repeat("x", 100),
	}
	for sName, secret := range secrets {
		for _, plain := range plains {
			enc, err := EncryptCredential(plain, secret)
			if err != nil {
				t.Fatalf("%s plain %q: encrypt err %v", sName, plain, err)
			}
			if !b19Format.MatchString(enc) {
				t.Fatalf("%s plain %q: format %q tidak cocok regex legacy", sName, plain, enc)
			}
			parts := strings.Split(enc, ":")
			if len(parts) != 3 {
				t.Fatalf("%s: segmen %d, mau 3", sName, len(parts))
			}
			iv, err1 := base64.StdEncoding.DecodeString(parts[0])
			tag, err2 := base64.StdEncoding.DecodeString(parts[1])
			ct, err3 := base64.StdEncoding.DecodeString(parts[2])
			if err1 != nil || err2 != nil || err3 != nil {
				t.Fatalf("%s: base64 tidak kanonis: %v %v %v", sName, err1, err2, err3)
			}
			if len(iv) != 12 || len(tag) != 16 || len(ct) != len([]byte(plain)) {
				t.Fatalf("%s plain %q: iv=%d tag=%d ct=%d", sName, plain, len(iv), len(tag), len(ct))
			}
			// Re-encode harus identik (base64 standar ber-padding).
			if base64.StdEncoding.EncodeToString(iv) != parts[0] ||
				base64.StdEncoding.EncodeToString(tag) != parts[1] ||
				base64.StdEncoding.EncodeToString(ct) != parts[2] {
				t.Fatalf("%s: segmen bukan base64 kanonis: %q", sName, enc)
			}
			if plain == "" && parts[2] != "" {
				t.Fatalf("%s: plaintext kosong harus segmen ketiga kosong: %q", sName, enc)
			}
			if plain != "" && strings.Contains(enc, plain) {
				t.Fatalf("%s: plaintext muncul di ciphertext", sName)
			}
			got, err := DecryptCredential(enc, secret)
			if err != nil || got != plain {
				t.Fatalf("%s plain %q: roundtrip got %q err %v", sName, plain, got, err)
			}
		}
	}
}

func TestBatch19EncryptIVUnique(t *testing.T) {
	seen := map[string]bool{}
	ivs := map[string]bool{}
	for i := 0; i < 50; i++ {
		enc, err := EncryptCredential("plaintext-sama", "kunci-pendek")
		if err != nil {
			t.Fatalf("encrypt %d: %v", i, err)
		}
		if seen[enc] {
			t.Fatalf("ciphertext berulang pada iterasi %d", i)
		}
		seen[enc] = true
		iv := strings.Split(enc, ":")[0]
		if ivs[iv] {
			t.Fatalf("IV berulang pada iterasi %d", i)
		}
		ivs[iv] = true
	}
	if len(seen) != 50 || len(ivs) != 50 {
		t.Fatalf("unik ciphertext=%d iv=%d, mau 50/50", len(seen), len(ivs))
	}
}

func TestBatch19EncryptRejectsEmptySecretWithoutLeaking(t *testing.T) {
	for _, secret := range []string{"", " ", "  \t\n "} {
		enc, err := EncryptCredential("canary-plain-b19", secret)
		if err == nil || enc != "" {
			t.Fatalf("secret %q: harus gagal tanpa keluaran, enc=%q err=%v", secret, enc, err)
		}
		if strings.Contains(err.Error(), "canary-plain-b19") {
			t.Fatalf("pesan galat membocorkan plaintext: %v", err)
		}
	}
}

func TestBatch19DecryptTamperAndBadFormat(t *testing.T) {
	secret := "noc-device-secret-key-32chars-ok"
	enc, err := EncryptCredential("canary-plain-b19", secret)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	parts := strings.Split(enc, ":")
	flip := func(seg string) string {
		b, _ := base64.StdEncoding.DecodeString(seg)
		b[0] ^= 1
		return base64.StdEncoding.EncodeToString(b)
	}
	cases := map[string]string{
		"iv diubah":         flip(parts[0]) + ":" + parts[1] + ":" + parts[2],
		"tag diubah":        parts[0] + ":" + flip(parts[1]) + ":" + parts[2],
		"ciphertext diubah": parts[0] + ":" + parts[1] + ":" + flip(parts[2]),
		"segmen kurang":     parts[0] + ":" + parts[1],
		"segmen lebih":      enc + ":ekstra",
		"base64 rusak":      "@@:@@:@@",
		"iv pendek":         base64.StdEncoding.EncodeToString([]byte("pendek")) + ":" + parts[1] + ":" + parts[2],
		"tag pendek":        parts[0] + ":" + base64.StdEncoding.EncodeToString([]byte("pendek")) + ":" + parts[2],
		"tanpa padding":     strings.TrimRight(parts[0], "=") + ":" + strings.TrimRight(parts[1], "=") + ":" + strings.TrimRight(parts[2], "="),
		"kosong":            "",
		"bukan format":      "bukan-format",
	}
	for name, data := range cases {
		got, err := DecryptCredential(data, secret)
		if err == nil || got != "" {
			t.Errorf("%s: harus gagal, got %q err %v", name, got, err)
			continue
		}
		if strings.Contains(err.Error(), "canary-plain-b19") || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: pesan galat membocorkan rahasia: %v", name, err)
		}
	}
	// Kunci salah (termasuk varian spasi tepi = kunci beda) harus gagal.
	for _, wrong := range []string{"kunci-lain", " " + secret, secret + " "} {
		if got, err := DecryptCredential(enc, wrong); err == nil || got != "" {
			t.Errorf("kunci salah %q: harus gagal, got %q err %v", wrong, got, err)
		}
	}
}
