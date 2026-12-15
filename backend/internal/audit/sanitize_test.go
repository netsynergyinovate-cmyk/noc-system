package audit

import (
	"reflect"
	"strings"
	"testing"
)

func TestSanitizeSecretKeys(t *testing.T) {
	in := map[string]any{
		"password":      "x",
		"newPassword":   "x",
		"token":         "x",
		"refreshToken":  "x",
		"secret":        "x",
		"apiKey":        "x",
		"api_key":       "x",
		"api-key":       "x",
		"apikey":        "x",
		"authorization": "x",
		"auth":          "x",
		"credential":    "x",
		"cookie":        "x",
		"COOKIE":        "x",
		"nama":          "Budi",
		"jumlah":        3,
		"aktif":         true,
		"kosong":        nil,
	}
	out := SanitizeDetail(in)
	for _, key := range []string{
		"password", "newPassword", "token", "refreshToken", "secret",
		"apiKey", "api_key", "api-key", "apikey", "authorization", "auth",
		"credential", "cookie", "COOKIE",
	} {
		if out[key] != Redacted {
			t.Errorf("kunci %q = %v, want [REDACTED]", key, out[key])
		}
	}
	if out["nama"] != "Budi" || out["jumlah"] != 3 || out["aktif"] != true || out["kosong"] != nil {
		t.Errorf("nilai aman berubah: %v", out)
	}
}

func TestSanitizeSecretValues(t *testing.T) {
	redacted := []string{
		"Bearer abcdefghij",
		"header: Bearer abc.def.ghi",
		"sk-12345678",
		"sk_live_12345678",
		"ghp_12345678",
		"gho_12345678",
		"ngpk-12345678",
		"xoxb-12345678",
		"xoxp_12345678",
		"AKIA-12345678",
		"AKIA123456789012",
		"postgres://pengguna:sandi@db:5432/noc",
		strings.Repeat("a", 32),
		strings.Repeat("Ab1-_", 7),             // 35 karakter
		"6f1b2c3d-0000-4000-8000-000000000001", // UUID ikut teredaksi
	}
	for _, s := range redacted {
		out := SanitizeDetail(map[string]any{"nilai": s})
		if out["nilai"] != Redacted {
			t.Errorf("nilai %q = %v, want [REDACTED]", s, out["nilai"])
		}
	}
	safe := []string{
		"",
		"Budi Santoso",
		strings.Repeat("a", 31),
		"sk-1234567", // 7 karakter sesudah awalan: belum pola secret
		"Bearer",     // tanpa token sesudahnya
		"http://localhost:3000/app",
		"router-1",
	}
	for _, s := range safe {
		out := SanitizeDetail(map[string]any{"nilai": s})
		if out["nilai"] != s {
			t.Errorf("nilai aman %q = %v, want apa adanya", s, out["nilai"])
		}
	}
}

// nested membangun {"a":{"a":...{"a":leaf}}} sedalam depth objek di bawah
// kunci terluar "a".
func nested(depth int, leaf any) map[string]any {
	if depth == 0 {
		return map[string]any{"a": leaf}
	}
	return map[string]any{"a": nested(depth-1, leaf)}
}

func dig(t *testing.T, value any, depth int) any {
	t.Helper()
	for i := 0; i < depth; i++ {
		m, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("level %d bukan map: %T %v", i, value, value)
		}
		value = m["a"]
	}
	return value
}

func TestSanitizeDepthFiveVsSix(t *testing.T) {
	// Meniru Next.js persis: clean(value, depth) meredaksi objek/array
	// pada depth >= 6, dan string diperiksa sebelum batas kedalaman.
	// nested(6): objek terdalam {a:"daun"} diperiksa clean pada depth 5
	// -> utuh sampai daunnya.
	out := SanitizeDetail(nested(6, "daun"))
	if got := dig(t, out, 7); got != "daun" {
		t.Errorf("objek depth 5 = %v, want daun", got)
	}
	// nested(7): objek terdalam diperiksa clean pada depth 6 -> [REDACTED],
	// walau daunnya string aman.
	out = SanitizeDetail(nested(7, "daun"))
	if got := dig(t, out, 7); got != Redacted {
		t.Errorf("objek depth 6 = %v, want [REDACTED]", got)
	}
	// Array sama: array ketujuh diperiksa pada depth 6 -> [REDACTED].
	deep := map[string]any{"a": []any{[]any{[]any{[]any{[]any{[]any{[]any{"daun"}}}}}}}}
	out = SanitizeDetail(deep)
	level := out["a"]
	for i := 0; i < 6; i++ {
		arr, ok := level.([]any)
		if !ok || len(arr) != 1 {
			t.Fatalf("array level %d = %v", i, level)
		}
		level = arr[0]
	}
	if level != Redacted {
		t.Errorf("array depth 6 = %v, want [REDACTED]", level)
	}
	// String pada depth >= 6 tetap diperiksa sebagai string lebih dulu:
	// string aman lolos, string secret teredaksi.
	deepString := map[string]any{"a": []any{[]any{[]any{[]any{[]any{[]any{"daun"}}}}}}}
	out = SanitizeDetail(deepString)
	level = out["a"]
	for i := 0; i < 6; i++ {
		level = level.([]any)[0]
	}
	if level != "daun" {
		t.Errorf("string depth 6 = %v, want daun (string dicek sebelum kedalaman)", level)
	}
}

func TestSanitizeProtoAndNestedSecretKeys(t *testing.T) {
	in := map[string]any{
		"__proto__": map[string]any{"admin": true},
		"luar": map[string]any{
			"__proto__": "x",
			"password":  "sandi",
			"daftar":    []any{map[string]any{"__proto__": 1, "nama": "x", "token": "y"}},
		},
	}
	out := SanitizeDetail(in)
	want := map[string]any{
		"luar": map[string]any{
			"password": Redacted,
			"daftar":   []any{map[string]any{"nama": "x", "token": Redacted}},
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("SanitizeDetail = %#v, want %#v", out, want)
	}
}

func TestSanitizeNilAndNonJSONTypes(t *testing.T) {
	if out := SanitizeDetail(nil); out == nil || len(out) != 0 {
		t.Errorf("SanitizeDetail(nil) = %v, want map kosong non-nil", out)
	}
	out := SanitizeDetail(map[string]any{
		"byte":   []byte("halo"),
		"daftar": []string{"satu", "Bearer abcdefghij"},
		"peta":   map[string]string{"nama": "Budi"},
	})
	// []byte adalah bentuk JSON-nya: string base64.
	if out["byte"] != "aGFsbw==" {
		t.Errorf("[]byte = %v, want base64 JSON", out["byte"])
	}
	if !reflect.DeepEqual(out["daftar"], []any{"satu", Redacted}) {
		t.Errorf("[]string = %v", out["daftar"])
	}
	if !reflect.DeepEqual(out["peta"], map[string]any{"nama": "Budi"}) {
		t.Errorf("map[string]string = %v", out["peta"])
	}
}

// --- Regresi putaran perbaikan Batch 1 ---

type typedSecret string
type typedDetail map[string]any

type routerDetail struct {
	Nama     string       `json:"nama"`
	Password string       `json:"password"`
	PSK      string       `json:"psk"`
	Inner    *innerDetail `json:"inner"`
}
type innerDetail struct {
	SessionID string `json:"sessionId"`
	Community string `json:"snmpCommunity"`
	Nilai     string `json:"nilai"`
}

func TestSanitizeExpandedSecretKeys(t *testing.T) {
	out := SanitizeDetail(map[string]any{
		"pwd": "x", "userPwd": "x", "psk": "x", "wifiPsk": "x",
		"sessionId": "x", "session": "x", "jwt": "x", "jwtToken": "x",
		"signature": "x", "privateKey": "x", "private": "x",
		"community": "x", "snmpCommunity": "x",
		"nama": "Budi",
	})
	for key, value := range out {
		if key == "nama" {
			if value != "Budi" {
				t.Errorf("nama = %v", value)
			}
			continue
		}
		if value != Redacted {
			t.Errorf("kunci %q = %v, want [REDACTED]", key, value)
		}
	}
}

func TestSanitizeGoTypesViaJSONRoundTrip(t *testing.T) {
	secret := typedSecret("Bearer abcdefghij")
	out, err := SanitizeDetailE(map[string]any{
		"struct": routerDetail{
			Nama: "R1", Password: "sandi", PSK: "psk-rahasia",
			Inner: &innerDetail{SessionID: "sesi", Community: "public", Nilai: "aman"},
		},
		"pointer":  &routerDetail{Nama: "R2", Password: "sandi2"},
		"typed":    secret,
		"typedPtr": &secret,
		"daftar":   []typedSecret{"aman", "Bearer abcdefghij"},
		"peta":     typedDetail{"token": "x", "nama": "Budi"},
		"structTanpaTag": struct {
			Password string
			Nama     string
		}{Password: "sandi3", Nama: "R3"},
	})
	if err != nil {
		t.Fatalf("SanitizeDetailE: %v", err)
	}
	st, ok := out["struct"].(map[string]any)
	if !ok || st["nama"] != "R1" || st["password"] != Redacted || st["psk"] != Redacted {
		t.Errorf("struct = %#v", out["struct"])
	}
	inner, ok := st["inner"].(map[string]any)
	if !ok || inner["sessionId"] != Redacted || inner["snmpCommunity"] != Redacted || inner["nilai"] != "aman" {
		t.Errorf("struct bersarang pointer = %#v", st["inner"])
	}
	ptr, ok := out["pointer"].(map[string]any)
	if !ok || ptr["nama"] != "R2" || ptr["password"] != Redacted {
		t.Errorf("pointer struct = %#v", out["pointer"])
	}
	if out["typed"] != Redacted || out["typedPtr"] != Redacted {
		t.Errorf("typed-string = %v / %v, want [REDACTED]", out["typed"], out["typedPtr"])
	}
	if !reflect.DeepEqual(out["daftar"], []any{"aman", Redacted}) {
		t.Errorf("[]typed-string = %#v", out["daftar"])
	}
	if !reflect.DeepEqual(out["peta"], map[string]any{"token": Redacted, "nama": "Budi"}) {
		t.Errorf("typed map = %#v", out["peta"])
	}
	noTag, ok := out["structTanpaTag"].(map[string]any)
	if !ok || noTag["Password"] != Redacted || noTag["Nama"] != "R3" {
		t.Errorf("struct tanpa tag = %#v", out["structTanpaTag"])
	}
}

func TestSanitizeUnmarshalableIsError(t *testing.T) {
	cyclic := map[string]any{}
	cyclic["diri"] = cyclic
	for name, detail := range map[string]map[string]any{
		"chan":   {"kanal": make(chan int)},
		"func":   {"fungsi": func() {}},
		"siklik": cyclic,
	} {
		if _, err := SanitizeDetailE(detail); err == nil {
			t.Errorf("%s: SanitizeDetailE tanpa error, want kegagalan audit", name)
		}
		out := SanitizeDetail(detail)
		if len(out) != 1 || out["detail"] != Redacted {
			t.Errorf("%s: SanitizeDetail = %v, want hanya detail [REDACTED]", name, out)
		}
	}
}

func TestSanitizeSecretValuedKeysDropped(t *testing.T) {
	longKey := strings.Repeat("a", 40)
	out := SanitizeDetail(map[string]any{
		longKey:           "nilai",
		"Bearer abcdefgh": "nilai",
		"password=sandi":  "nilai",
		"aman":            map[string]any{longKey: "nilai", "nama": "Budi"},
		"nama":            "Budi",
	})
	if _, ok := out[longKey]; ok {
		t.Errorf("kunci pola secret tidak dibuang: %v", out)
	}
	if _, ok := out["Bearer abcdefgh"]; ok {
		t.Errorf("kunci Bearer tidak dibuang: %v", out)
	}
	if _, ok := out["password=sandi"]; ok {
		t.Errorf("kunci kunci=nilai tidak dibuang: %v", out)
	}
	nested, ok := out["aman"].(map[string]any)
	if !ok || len(nested) != 1 || nested["nama"] != "Budi" {
		t.Errorf("kunci bersarang pola secret = %#v", out["aman"])
	}
	if out["nama"] != "Budi" {
		t.Errorf("nama = %v", out["nama"])
	}
}

func TestSanitizeBearerNBSP(t *testing.T) {
	out := SanitizeDetail(map[string]any{
		"nbsp":   "Bearer\u00a0abcdefghij",
		"campur": "header Bearer \u00a0 abcdefghij",
	})
	if out["nbsp"] != Redacted || out["campur"] != Redacted {
		t.Errorf("Bearer NBSP = %v, want [REDACTED]", out)
	}
}

func TestSanitizeTarget(t *testing.T) {
	if got := SanitizeTarget("/api/routers?token=rahasia&x=1"); got != "/api/routers" {
		t.Errorf("target query = %q, want dipotong", got)
	}
	if got := SanitizeTarget("/api/routers#fragmen"); got != "/api/routers" {
		t.Errorf("target fragment = %q", got)
	}
	if got := SanitizeTarget("/router/Bearer abcdefghij"); got != Redacted {
		t.Errorf("target secret = %q, want [REDACTED]", got)
	}
	if got := SanitizeTarget("/router/" + strings.Repeat("a", 40)); got != Redacted {
		t.Errorf("target pola secret panjang = %q, want [REDACTED]", got)
	}
	// Batas panjang: target aman tetapi panjang dipotong 512 rune.
	safeLong := strings.Repeat("ab.", 300)
	if got := SanitizeTarget(safeLong); len([]rune(got)) != maxTargetRunes {
		t.Errorf("target panjang = %d rune, want %d", len([]rune(got)), maxTargetRunes)
	}
	if got := SanitizeTarget("/router/42"); got != "/router/42" {
		t.Errorf("target aman berubah: %q", got)
	}
	// Path sumber daya ber-UUID (target audit Batch 2) lolos apa adanya,
	// sama seperti pathname yang disimpan Next.
	uuidTarget := "/api/admin/notes/11111111-1111-4111-8111-111111111111"
	if got := SanitizeTarget(uuidTarget); got != uuidTarget {
		t.Errorf("target UUID = %q, want %q", got, uuidTarget)
	}
	// Segmen token panjang bukan UUID tetap diredaksi walau di tengah path.
	if got := SanitizeTarget("/api/notes/" + strings.Repeat("a", 40) + "/x"); got != Redacted {
		t.Errorf("target token tengah = %q, want [REDACTED]", got)
	}
	if got := SanitizeTarget("https://user:pass@host/api/notes"); got != Redacted {
		t.Errorf("target kredensial URL = %q, want [REDACTED]", got)
	}
	// Token 41 karakter ber-"/" dibelah dua segmen 20/20 tetap
	// teredaksi (regresi pelemahan per-segmen Batch 2): pemeriksaan
	// gabungan, hanya segmen UUID persis yang dikecualikan.
	splitToken := "/x/" + strings.Repeat("a", 20) + "/" + strings.Repeat("b", 20)
	if got := SanitizeTarget(splitToken); got != Redacted {
		t.Errorf("target token dibelah segmen = %q, want [REDACTED]", got)
	}
	notesUUID := "/api/notes/11111111-1111-4111-8111-111111111111"
	if got := SanitizeTarget(notesUUID); got != notesUUID {
		t.Errorf("target notes UUID = %q, want %q", got, notesUUID)
	}
}
