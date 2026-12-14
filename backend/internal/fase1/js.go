package fase1

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Helper semantik JavaScript yang ditiru eksplisit agar parser query dan
// pembulatan Go sama dengan zod/legacy Next (rencana §3.0).

// jsWhitespace adalah himpunan WhiteSpace + LineTerminator ECMAScript
// (yang dipangkas String.prototype.trim). Beda dari strings.TrimSpace:
// U+FEFF ikut dipangkas, U+200B tidak.
func isJSWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00a0', '\u1680',
		'\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005',
		'\u2006', '\u2007', '\u2008', '\u2009', '\u200a',
		'\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	}
	return false
}

// JSTrim meniru String.prototype.trim.
func JSTrim(s string) string {
	return strings.TrimFunc(s, isJSWhitespace)
}

// JSStringLength adalah panjang string menurut zod: jumlah code point.
func JSStringLength(s string) int {
	return utf8.RuneCountInString(s)
}

// JSNumberString meniru Number(string) ECMAScript: kosong/spasi -> 0,
// heksadesimal/biner/oktal tanpa tanda, "Infinity", desimal dengan eksponen.
// Selain itu NaN.
func JSNumberString(s string) float64 {
	t := JSTrim(s)
	if t == "" {
		return 0
	}
	switch t {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	// Literal non-desimal tidak boleh bertanda: Number("+0x10") adalah NaN.
	if len(t) > 2 && t[0] == '0' {
		var digits string
		var base int
		switch t[1] {
		case 'x', 'X':
			digits, base = t[2:], 16
		case 'b', 'B':
			digits, base = t[2:], 2
		case 'o', 'O':
			digits, base = t[2:], 8
		}
		if base != 0 {
			if digits == "" {
				return math.NaN()
			}
			var v float64
			for _, c := range digits {
				d, ok := digitValue(c)
				if !ok || d >= base {
					return math.NaN()
				}
				v = v*float64(base) + float64(d)
			}
			return v
		}
	}
	if !isJSDecimal(t) {
		return math.NaN()
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		// ParseFloat mengembalikan ±Inf beserta ErrRange untuk nilai
		// terlalu besar; itu sama dengan Number() di JS.
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return v
		}
		return math.NaN()
	}
	return v
}

func digitValue(c rune) (int, bool) {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0'), true
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10, true
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

// isJSDecimal memeriksa tata bahasa StrDecimalLiteral:
// [+-]? ( Digits [. Digits?] [Exponent] | . Digits [Exponent] )
func isJSDecimal(t string) bool {
	i := 0
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		i++
	}
	intDigits := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
		intDigits++
	}
	fracDigits := 0
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
			fracDigits++
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return false
	}
	if i < len(t) && (t[i] == 'e' || t[i] == 'E') {
		i++
		if i < len(t) && (t[i] == '+' || t[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(t)
}

// JSNumber meniru Number(value) untuk nilai JSON RouterOS.
func JSNumber(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case float64:
		return x
	case string:
		return JSNumberString(x)
	case []any:
		if len(x) == 0 {
			return 0
		}
		if len(x) == 1 {
			return JSNumber(x[0])
		}
		return math.NaN()
	default:
		return math.NaN()
	}
}

// ParseIntJS meniru parseInt(s, 10): spasi tepi dan tanda boleh, digit
// dibaca sampai karakter bukan digit ("10abc" -> 10, "0x10" -> 0).
// ok=false berarti NaN.
func ParseIntJS(s string) (float64, bool) {
	t := strings.TrimLeftFunc(s, isJSWhitespace)
	sign := 1.0
	if strings.HasPrefix(t, "+") {
		t = t[1:]
	} else if strings.HasPrefix(t, "-") {
		sign = -1
		t = t[1:]
	}
	var v float64
	digits := 0
	for digits < len(t) && t[digits] >= '0' && t[digits] <= '9' {
		v = v*10 + float64(t[digits]-'0')
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	return sign * v, true
}

// ValidZodUUID meniru z.string().uuid() zod 4.5.4 (terverifikasi terhadap
// paketnya): bentuk 8-4-4-4-12, versi 1-8, varian 8/9/a/b, ditambah UUID
// nil dan maks yang persis. Tanpa tanda hubung ditolak.
func ValidZodUUID(s string) bool {
	if s == "00000000-0000-0000-0000-000000000000" ||
		strings.EqualFold(s, "ffffffff-ffff-ffff-ffff-ffffffffffff") {
		return true
	}
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		case 14: // versi
			if c < '1' || c > '8' {
				return false
			}
		case 19: // varian
			if !(c == '8' || c == '9' || c == 'a' || c == 'b' || c == 'A' || c == 'B') {
				return false
			}
		default:
			if _, ok := digitValue(rune(c)); !ok {
				return false
			}
		}
	}
	return true
}

// EscapeLike meniru escapeLike legacy: \ % _ di-escape untuk ILIKE.
func EscapeLike(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// jsRound meniru Math.round: floor(x+0.5), termasuk untuk nilai negatif
// (Math.round(-1.5) = -1, sedangkan math.Round memberi -2).
func jsRound(x float64) float64 {
	return math.Floor(x + 0.5)
}

func round1(n float64) float64 { return jsRound(n*10) / 10 }
func round2(n float64) float64 { return jsRound(n*100) / 100 }

// FormatISOms meniru Date.prototype.toISOString: UTC, milidetik 3 digit.
// Tahun 0..9999 empat digit; di luar itu bertanda 6 digit seperti JS.
func FormatISOms(t time.Time) string {
	u := t.UTC()
	year := u.Year()
	var ys string
	if year >= 0 && year <= 9999 {
		ys = fmt.Sprintf("%04d", year)
	} else if year > 9999 {
		ys = fmt.Sprintf("+%06d", year)
	} else {
		ys = fmt.Sprintf("-%06d", -year)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ",
		ys, int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second(),
		u.Nanosecond()/1_000_000)
}
