// Package audit menulis jejak aktivitas ke tabel audit_log dengan redaksi
// secret. Pola dasarnya sama dengan sisi Next.js
// (src/lib/audit-sanitize.ts); putaran perbaikan Batch 1 memperluas kunci
// sensitif dan menormalisasi tipe Go lewat JSON sebelum penyaringan,
// karena struct/pointer/typed-string Go tidak berbentuk JSON dan dulu
// bisa melewati sanitasi apa adanya.
package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Redacted menggantikan nilai yang terdeteksi secret atau terlalu dalam.
const Redacted = "[REDACTED]"

// maxDepth sama dengan MAX_DEPTH di audit-sanitize.ts.
const maxDepth = 6

// maxTargetRunes membatasi panjang target audit yang disimpan.
const maxTargetRunes = 512

var (
	// secretKey: nama kunci yang nilainya selalu diredaksi. Selain pola
	// Next.js (pass/token/secret/api-key/auth/credential/cookie) ditambah
	// pwd, psk, session, jwt, signature, private, dan community (SNMP).
	secretKey = regexp.MustCompile(`(?i)pass|pwd|psk|token|secret|api[-_]?key|auth|credential|cookie|session|jwt|signature|private|community`)
	// secretValue: pola nilai secret di dalam string mana pun. Alternatif
	// terakhir ([A-Za-z0-9+/_-]{32,}) ikut meredaksi UUID dan string panjang
	// lain; karena itu requestId/apiKeyId disuntikkan SETELAH sanitasi
	// (lihat BuildDetail) dan dilindungi saat sanitasi ulang (SanitizeEntry).
	// Sesudah "Bearer" diterima spasi biasa maupun NBSP (U+00A0, ditulis \x{00a0} dalam sintaks regexp Go), yang
	// tidak termasuk \s.
	secretValue = regexp.MustCompile(
		"\\bBearer[\\s\\x{00a0}]+\\S+|\\b(?:sk|ghp|gho|ngpk|xox[bp]|AKIA)[-_][A-Za-z0-9_-]{8,}|\\bAKIA[0-9A-Z]{12,}|://[^\\s/:@]+:[^\\s/@]+@|[A-Za-z0-9+/_-]{32,}")
)

// SanitizeDetail membersihkan detail audit sebelum disimpan:
//
//   - detail dinormalisasi dulu lewat JSON round-trip, sehingga struct,
//     pointer, typed-string/map/slice, dan tipe Go lain menjadi bentuk
//     JSON (map berkunci string, slice, string, angka, bool, nil) lalu
//     disaring per kunci; []byte menjadi string base64 bentuk JSON-nya;
//   - kunci __proto__ dibuang di semua level;
//   - kunci yang namanya sendiri cocok pola nilai secret atau memuat "="
//     dibuang seluruhnya (nama kunci bisa memuat token/nilai);
//   - nilai kunci berbau secret (lihat secretKey) menjadi [REDACTED];
//   - string yang cocok pola secret menjadi [REDACTED] seluruhnya;
//     pemeriksaan string berjalan SEBELUM batas kedalaman;
//   - objek/array pada kedalaman >= 6 menjadi [REDACTED].
//
// Masukan nil menghasilkan map kosong non-nil. Tipe yang tidak bisa
// di-marshal JSON (chan, func, nilai siklik, NaN/Inf) adalah kegagalan
// audit: SanitizeDetailE mengembalikan error dan pemanggil wajib
// memperlakukannya sebagai audit gagal, bukan menyimpan detail mentah.
// SanitizeDetail adalah pembungkus tanpa error untuk pemanggil lama; pada
// kegagalan marshal ia mengembalikan hanya {"detail": [REDACTED]} agar
// tidak ada yang bocor, tetapi jalur audit sungguhan memakai varian E.
func SanitizeDetail(detail map[string]any) map[string]any {
	out, err := SanitizeDetailE(detail)
	if err != nil {
		return map[string]any{"detail": Redacted}
	}
	return out
}

// SanitizeDetailE sama dengan SanitizeDetail, tetapi kegagalan normalisasi
// JSON dikembalikan sebagai error (kegagalan audit).
func SanitizeDetailE(detail map[string]any) (map[string]any, error) {
	if detail == nil {
		return map[string]any{}, nil
	}
	normalized, err := normalizeJSON(detail)
	if err != nil {
		return nil, err
	}
	m, ok := normalized.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("audit: detail bukan objek JSON")
	}
	return sanitizeMap(m, 0), nil
}

// normalizeJSON mengubah nilai Go apa pun menjadi bentuk JSON-nya lewat
// marshal lalu unmarshal. Angka dibaca dengan UseNumber agar integer
// besar tidak kehilangan presisi, lalu dikembalikan ke int/int64/float64.
func normalizeJSON(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("audit: normalisasi detail JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("audit: normalisasi detail JSON: %w", err)
	}
	return convertNumbers(out), nil
}

func convertNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			if int64(int(i)) == i {
				return int(i)
			}
			return i
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
		return Redacted
	case map[string]any:
		for key, item := range v {
			v[key] = convertNumbers(item)
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = convertNumbers(item)
		}
		return v
	default:
		return value
	}
}

func sanitizeMap(detail map[string]any, depth int) map[string]any {
	out := make(map[string]any, len(detail))
	for key, value := range detail {
		if key == "__proto__" {
			continue
		}
		if secretValue.MatchString(key) || strings.Contains(key, "=") {
			// Nama kunci sendiri memuat pola secret (mis. token sebagai
			// kunci) atau pasangan kunci=nilai: buang seluruh pasangan,
			// jangan simpan namanya.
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

// clean menyaring nilai yang SUDAH berbentuk JSON (hasil normalizeJSON):
// hanya map[string]any, []any, string, angka, bool, dan nil.
func clean(value any, depth int) any {
	switch v := value.(type) {
	case string:
		if secretValue.MatchString(v) {
			return Redacted
		}
		return v
	case map[string]any:
		if depth >= maxDepth {
			return Redacted
		}
		return sanitizeMap(v, depth+1)
	case []any:
		if depth >= maxDepth {
			return Redacted
		}
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = clean(item, depth+1)
		}
		return out
	default:
		// Angka, bool, nil lolos apa adanya.
		return value
	}
}

// uuidSegment adalah segmen path berbentuk UUID (id sumber daya, mis.
// /api/notes/{uuid}); Next menyimpan pathname seperti itu apa adanya di
// target audit, jadi segmen ini tidak dianggap token secret.
var uuidSegment = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// SanitizeTarget membersihkan target audit sebelum disimpan: query string
// dan fragment dipotong (target bawaan middleware adalah r.URL.Path tanpa
// query, tetapi target dari AnnotateAudit bisa memuatnya), target yang
// memuat pola nilai secret menjadi [REDACTED] seluruhnya, dan panjangnya
// dibatasi maxTargetRunes rune. Satu-satunya pengecualian dari
// pemeriksaan utuh secretValue adalah segmen UUID persis (id sumber
// daya, mis. /api/notes/{uuid}, yang disimpan Next apa adanya): segmen
// itu diganti "." sebelum pemeriksaan, sisanya diperiksa gabungan
// sehingga token panjang yang ber-"/" atau dibelah segmen tetap
// teredaksi seperti sebelum Batch 2.
func SanitizeTarget(target string) string {
	if i := strings.IndexAny(target, "?#"); i >= 0 {
		target = target[:i]
	}
	segments := strings.Split(target, "/")
	for i, segment := range segments {
		if uuidSegment.MatchString(segment) {
			segments[i] = "."
		}
	}
	if secretValue.MatchString(strings.Join(segments, "/")) {
		return Redacted
	}
	if runes := []rune(target); len(runes) > maxTargetRunes {
		target = string(runes[:maxTargetRunes])
	}
	return target
}
