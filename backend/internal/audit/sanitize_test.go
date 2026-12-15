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
	if out["byte"] != "halo" {
		t.Errorf("[]byte = %v", out["byte"])
	}
	if !reflect.DeepEqual(out["daftar"], []any{"satu", Redacted}) {
		t.Errorf("[]string = %v", out["daftar"])
	}
	if !reflect.DeepEqual(out["peta"], map[string]any{"nama": "Budi"}) {
		t.Errorf("map[string]string = %v", out["peta"])
	}
}
