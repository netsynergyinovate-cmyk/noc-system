// Package audit menulis jejak aktivitas ke tabel audit_log dengan redaksi
// secret yang persis sama dengan sisi Next.js (src/lib/audit-sanitize.ts).
package audit

import (
	"reflect"
	"regexp"
)

// Redacted menggantikan nilai yang terdeteksi secret atau terlalu dalam.
const Redacted = "[REDACTED]"

// maxDepth sama dengan MAX_DEPTH di audit-sanitize.ts.
const maxDepth = 6

var (
	// secretKey: nama kunci yang nilainya selalu diredaksi.
	secretKey = regexp.MustCompile(`(?i)pass|token|secret|api[-_]?key|auth|credential|cookie`)
	// secretValue: pola nilai secret di dalam string mana pun. Alternatif
	// terakhir ([A-Za-z0-9+/_-]{32,}) ikut meredaksi UUID dan string panjang
	// lain; karena itu requestId/apiKeyId disuntikkan SETELAH sanitasi
	// (lihat BuildDetail).
	secretValue = regexp.MustCompile(
		`\bBearer\s+\S+|\b(?:sk|ghp|gho|ngpk|xox[bp]|AKIA)[-_][A-Za-z0-9_-]{8,}|\bAKIA[0-9A-Z]{12,}|://[^\s/:@]+:[^\s/@]+@|[A-Za-z0-9+/_-]{32,}`)
)

// SanitizeDetail membersihkan detail audit sebelum disimpan, meniru
// sanitizeAuditDetail di Next.js persis:
//
//   - kunci __proto__ dibuang di semua level;
//   - nilai kunci berbau secret (pass/token/secret/api-key/auth/
//     credential/cookie) menjadi [REDACTED];
//   - string yang cocok pola secret menjadi [REDACTED] seluruhnya;
//     pemeriksaan string berjalan SEBELUM batas kedalaman;
//   - objek/array pada kedalaman >= 6 menjadi [REDACTED].
//
// Masukan nil menghasilkan map kosong non-nil. Nilai yang didukung adalah
// bentuk JSON (map berkunci string, slice/array, string, angka, bool, nil);
// []byte diperlakukan sebagai string.
func SanitizeDetail(detail map[string]any) map[string]any {
	return sanitizeMap(detail, 0)
}

func sanitizeMap(detail map[string]any, depth int) map[string]any {
	out := make(map[string]any, len(detail))
	for key, value := range detail {
		if key == "__proto__" {
			continue
		}
		if secretKey.MatchString(key) {
			out[key] = Redacted
			continue
		}
		out[key] = clean(value, depth)
	}
	return out
}

func clean(value any, depth int) any {
	if s, ok := value.(string); ok {
		if secretValue.MatchString(s) {
			return Redacted
		}
		return s
	}
	if b, ok := value.([]byte); ok {
		return clean(string(b), depth)
	}
	if value == nil {
		return nil
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			// Kunci non-string tidak berbentuk JSON; redaksi demi aman.
			return Redacted
		}
		if depth >= maxDepth {
			return Redacted
		}
		m := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			m[iter.Key().String()] = iter.Value().Interface()
		}
		return sanitizeMap(m, depth+1)
	case reflect.Slice, reflect.Array:
		if depth >= maxDepth {
			return Redacted
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = clean(v.Index(i).Interface(), depth+1)
		}
		return out
	default:
		// Angka, bool, dan tipe skalar lain lolos apa adanya, sama seperti
		// typeof !== "object" di Next.js.
		return value
	}
}
