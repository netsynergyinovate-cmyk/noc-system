package httpapi

// Regresi gerbang korpus Batch 33: minor Dewi m2 UUID
// max, m3 urutan unrecognized-keys integer, m4 nama
// role kosong (sesi sub/api-key mentah), m6
// backendURLs33 ketat+punycode, BOM JSON legacy.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

func sessionJWTSub(userID, subJSON string) string {
	enc := base64.RawURLEncoding.EncodeToString
	input := enc([]byte(`{"alg":"HS256"}`)) + "." + enc([]byte(
		fmt.Sprintf(`{"user_id":%q,"sub":%s,"exp":%d}`,
			userID, subJSON, guardTestNow.Unix()+3600)))
	mac := hmac.New(sha256.New, []byte(guardTestSecret))
	mac.Write([]byte(input))
	return input + "." + enc(mac.Sum(nil))
}

func TestBatch33GerbangKorpusPatch(t *testing.T) {
	// m2: UUID max huruf kecil diterima zod, kapital tidak.
	if !uuidZod33.MatchString("ffffffff-ffff-ffff-ffff-ffffffffffff") {
		t.Fatal("uuid max ditolak")
	}
	if uuidZod33.MatchString("FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF") {
		t.Fatal("uuid max kapital diterima")
	}
	// m3: urutan unrecognized keys JS.
	body := &jObj{keys: []string{"name", "10", "2", "01", "-1",
		"4294967295", "4294967294", "b"},
		vals: map[string]any{"name": "x"}}
	_, _, issues := validateCreateKey33(body)
	want := `Unrecognized keys: "2", "10", "4294967294", "01", "-1", "4294967295", "b"`
	if len(issues) != 1 || issues[0].Message != want {
		t.Fatalf("issues=%+v want %q", issues, want)
	}
	// m6: backendURLs ketat + punycode + port.
	ws, api, err := backendURLs33("http://münchen.uji.local:8080")
	if err != nil || ws != "ws://xn--mnchen-3ya.uji.local:8080/ws" ||
		api != "http://xn--mnchen-3ya.uji.local:8080" {
		t.Fatalf("idn ws=%q api=%q err=%v", ws, api, err)
	}
	for _, raw := range []string{
		"http://user:pass@backend.uji.local:8080",
		"http://backend.uji.local:8080/path",
		"http://backend.uji.local:8080/?x=1",
		"http://backend.uji.local:8080/#frag",
		"http://backend.uji.local:99999",
		"ftp://backend.uji.local",
	} {
		if _, _, err := backendURLs33(raw); err == nil {
			t.Fatalf("backendURLs33(%q) diterima", raw)
		}
	}
	// m4 + BOM lewat handler penuh.
	gs := b33GuardStore()
	gs.users["empty-1"] = &store.GuardUser{ID: "empty-1", RawRole: rolePtr("")}
	gs.keys[auth.HashAPIKey("noc_emptykey33")] = &store.APIKeyRecord{
		ID: "key-empty", Access: "read-write",
		Owner: store.GuardUser{ID: "empty-1", RawRole: rolePtr("")},
	}
	f := newB33Fixture(t, gs, nil, true)
	f.store.users["empty-1"] = &fakeUser33{name: "", email: "kosong@sintetis.test",
		role: rolePtr(""), providers: "credential"}
	rec := f.do("GET", "/api/settings/role",
		sessionJWTSub("empty-1", `"Sub Aneh"`), "")
	if got := data33(t, rec)["name"]; got != "Sub Aneh" {
		t.Fatalf("nama sesi sub=%v", got)
	}
	rec = f.do("GET", "/api/settings/role",
		sessionJWTSub("empty-1", `""`), "")
	if got := data33(t, rec)["name"]; got != "User" {
		t.Fatalf("nama sesi sub kosong=%v", got)
	}
	rec = f.do("GET", "/api/settings/role", "noc_emptykey33", "")
	if got := data33(t, rec)["name"]; got != "" {
		t.Fatalf("nama api-key=%q", got)
	}
	rec = f.do("POST", "/api/settings/users/role", sessionJWT("super-1"),
		"\uFEFF"+`{"userId":"target-1","role":"admin"}`)
	if rec.Code != 200 {
		t.Fatalf("BOM srole status=%d body=%s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/api-keys", sessionJWT("admin-1"),
		"\uFEFF"+`{"name":"kunci-bom"}`)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), "kunci-bom") {
		t.Fatalf("BOM keys status=%d body=%s", rec.Code, rec.Body)
	}
	if got := logPath("/api/api-keys/CANARY33-bukan-uuid"); got != "/api/api-keys/{id}" {
		t.Fatalf("logPath api-keys=%q", got)
	}
	// UUID max DELETE: 404, bukan 422.
	rec = f.do("DELETE", "/api/api-keys/ffffffff-ffff-ffff-ffff-ffffffffffff",
		sessionJWT("admin-1"), "")
	if rec.Code != 404 {
		t.Fatalf("uuid max DELETE status=%d body=%s", rec.Code, rec.Body)
	}
}
