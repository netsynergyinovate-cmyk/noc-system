package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

var jwtTestNow = time.Unix(1_800_000_000, 0)

func signJWT(header, payload string, secret []byte) string {
	enc := base64.RawURLEncoding.EncodeToString
	input := enc([]byte(header)) + "." + enc([]byte(payload))
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(input))
	return input + "." + enc(mac.Sum(nil))
}

func TestVerifySessionJWTValid(t *testing.T) {
	secret := []byte("rahasia-uji-jwt")
	exp := jwtTestNow.Unix() + 3600
	token := signJWT(`{"alg":"HS256","typ":"JWT"}`,
		fmt.Sprintf(`{"user_id":"user-1","sub":"lain","role":"developer","exp":%d}`, exp), secret)
	userID, err := VerifySessionJWT(token, secret, jwtTestNow)
	if err != nil || userID != "user-1" {
		t.Fatalf("VerifySessionJWT = %q, %v; want user-1, nil", userID, err)
	}
	// exp == now masih lolos.
	token = signJWT(`{"alg":"HS256"}`,
		fmt.Sprintf(`{"user_id":"user-1","exp":%d}`, jwtTestNow.Unix()), secret)
	if _, err := VerifySessionJWT(token, secret, jwtTestNow); err != nil {
		t.Errorf("exp == now ditolak: %v", err)
	}
	// exp pecahan di masa depan lolos.
	token = signJWT(`{"alg":"HS256"}`,
		fmt.Sprintf(`{"user_id":"user-1","exp":%d.5}`, jwtTestNow.Unix()), secret)
	if _, err := VerifySessionJWT(token, secret, jwtTestNow); err != nil {
		t.Errorf("exp pecahan ditolak: %v", err)
	}
}

func TestVerifySessionJWTStrictVectors(t *testing.T) {
	secret := []byte("rahasia-uji-jwt")
	exp := jwtTestNow.Unix() + 3600
	validPayload := fmt.Sprintf(`{"user_id":"user-1","exp":%d}`, exp)
	valid := signJWT(`{"alg":"HS256"}`, validPayload, secret)
	parts := strings.Split(valid, ".")

	cases := map[string]string{
		"kosong":             "",
		"dua bagian":         parts[0] + "." + parts[1],
		"empat bagian":       valid + ".ekstra",
		"bagian kosong":      parts[0] + ".." + parts[2],
		"alg none":           signJWT(`{"alg":"none"}`, validPayload, secret),
		"alg HS384":          signJWT(`{"alg":"HS384"}`, validPayload, secret),
		"alg huruf kecil":    signJWT(`{"alg":"hs256"}`, validPayload, secret),
		"alg hilang":         signJWT(`{"typ":"JWT"}`, validPayload, secret),
		"header bukan json":  signJWT(`bukan-json`, validPayload, secret),
		"header array":       signJWT(`["HS256"]`, validPayload, secret),
		"payload bukan json": signJWT(`{"alg":"HS256"}`, `bukan-json`, secret),
		"exp hilang":         signJWT(`{"alg":"HS256"}`, `{"user_id":"user-1"}`, secret),
		"exp string":         signJWT(`{"alg":"HS256"}`, fmt.Sprintf(`{"user_id":"user-1","exp":"%d"}`, exp), secret),
		"exp bool":           signJWT(`{"alg":"HS256"}`, `{"user_id":"user-1","exp":true}`, secret),
		"exp null":           signJWT(`{"alg":"HS256"}`, `{"user_id":"user-1","exp":null}`, secret),
		"exp lewat":          signJWT(`{"alg":"HS256"}`, fmt.Sprintf(`{"user_id":"user-1","exp":%d}`, jwtTestNow.Unix()-1), secret),
		"user_id hilang sub ada": signJWT(`{"alg":"HS256"}`,
			fmt.Sprintf(`{"sub":"user-1","exp":%d}`, exp), secret),
		"user_id kosong": signJWT(`{"alg":"HS256"}`, fmt.Sprintf(`{"user_id":"","sub":"user-1","exp":%d}`, exp), secret),
		"user_id angka":  signJWT(`{"alg":"HS256"}`, fmt.Sprintf(`{"user_id":42,"exp":%d}`, exp), secret),
		"secret salah":   signJWT(`{"alg":"HS256"}`, validPayload, []byte("secret-lain")),
		"tanda tangan rusak": parts[0] + "." + parts[1] + "." +
			base64.RawURLEncoding.EncodeToString([]byte("tanda-tangan-palsu-32-byte-panjang!")),
		"padding base64": parts[0] + "=." + parts[1] + "." + parts[2],
		"payload diubah": parts[0] + "." +
			base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"user_id":"admin","exp":%d}`, exp))) +
			"." + parts[2],
	}
	for name, token := range cases {
		if userID, err := VerifySessionJWT(token, secret, jwtTestNow); err == nil {
			t.Errorf("%s: diterima sebagai %q, want error", name, userID)
		}
	}
	if _, err := VerifySessionJWT(valid, nil, jwtTestNow); err == nil {
		t.Error("secret kosong diterima")
	}
	if _, err := VerifySessionJWT(valid, []byte{}, jwtTestNow); err == nil {
		t.Error("secret nol byte diterima")
	}
}

// Regresi: exp dibandingkan dengan waktu pecahan; token yang baru lewat
// < 1 detik ditolak (dulu now dibulatkan ke detik).
func TestVerifySessionJWTFractionalExp(t *testing.T) {
	secret := []byte("rahasia-uji-jwt-strict-0123456789")
	now := jwtTestNow.Add(500 * time.Millisecond)
	base := jwtTestNow.Unix()
	cases := []struct {
		name string
		exp  string
		ok   bool
	}{
		{"baru lewat 0,25 detik", fmt.Sprintf("%d.25", base), false},
		{"tepat now pecahan", fmt.Sprintf("%d.5", base), true},
		{"masih 0,25 detik lagi", fmt.Sprintf("%d.75", base), true},
		{"detik bulat sudah lewat", fmt.Sprintf("%d", base), false},
	}
	for _, tc := range cases {
		token := signJWT(`{"alg":"HS256"}`,
			fmt.Sprintf(`{"user_id":"user-1","exp":%s}`, tc.exp), secret)
		_, err := VerifySessionJWT(token, secret, now)
		if tc.ok && err != nil {
			t.Errorf("%s: ditolak %v, want lolos", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: diterima, want ditolak", tc.name)
		}
	}
}
