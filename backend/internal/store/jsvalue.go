package store

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"noc-isp/backend/internal/fase1"
)

// Batch 8: nilai JSON semantik JavaScript terurut. Respons map/peta
// legacy adalah objek JS: urutan kunci = urutan sisip (kunci indeks
// integer naik dulu), kunci undefined hilang, angka diformat
// Number::toString, jsonb dibaca JSON.parse (angka ternormalisasi,
// kunci dobel nilai terakhir di posisi pertama). Obj meniru itu
// persis; Set pada kunci lama mempertahankan posisi (spread/
// assignment JS), kunci baru menempel di akhir. Nilai yang didukung:
// nil, bool, string, int, int64, float64, []any, *Obj, []string,
// []*Obj. NaN/Infinity float64 ditulis null persis JSON.stringify.

type Obj struct {
	keys []string
	vals map[string]any
}

func NewObj() *Obj { return &Obj{vals: map[string]any{}} }

// Set meniru assignment JS: posisi kunci lama tetap, baru di akhir.
func (o *Obj) Set(key string, v any) *Obj {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = v
	return o
}

// SetOpt: undefined JS hilang dari JSON; pemanggil memakai ini untuk
// field yang legacy-nya `x ?? undefined` / `x || undefined`.
func (o *Obj) SetOpt(key string, v any, present bool) *Obj {
	if present {
		o.Set(key, v)
	}
	return o
}

func (o *Obj) Get(key string) (any, bool) {
	v, ok := o.vals[key]
	return v, ok
}

func (o *Obj) Keys() []string { return o.keys }

// Clone meniru spread {...o}: urutan sama, nilai dangkal.
func (o *Obj) Clone() *Obj {
	n := NewObj()
	for _, k := range o.keys {
		n.Set(k, o.vals[k])
	}
	return n
}

func (o *Obj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	writeJSVal(&buf, o)
	return buf.Bytes(), nil
}

func writeJSVal(buf *bytes.Buffer, v any) {
	switch t := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeJSONString(buf, t)
	case int:
		buf.WriteString(strconv.Itoa(t))
	case int64:
		buf.WriteString(strconv.FormatInt(t, 10))
	case float64:
		buf.WriteString(JSNumberToString(t))
	case *float64:
		if t == nil {
			buf.WriteString("null")
		} else {
			buf.WriteString(JSNumberToString(*t))
		}
	case *string:
		if t == nil {
			buf.WriteString("null")
		} else {
			writeJSONString(buf, *t)
		}
	case *int:
		if t == nil {
			buf.WriteString("null")
		} else {
			buf.WriteString(strconv.Itoa(*t))
		}
	case *bool:
		if t == nil {
			buf.WriteString("null")
		} else if *t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSVal(buf, e)
		}
		buf.WriteByte(']')
	case []string:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSONString(buf, e)
		}
		buf.WriteByte(']')
	case []*Obj:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSVal(buf, e)
		}
		buf.WriteByte(']')
	case *Obj:
		if t == nil {
			buf.WriteString("null")
			return
		}
		buf.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSONString(buf, k)
			buf.WriteByte(':')
			writeJSVal(buf, t.vals[k])
		}
		buf.WriteByte('}')
	default:
		// Jaring pengaman tipe tak dikenal: marshal standar tanpa
		// escape HTML. Jalur normal tidak sampai sini.
		var tmp bytes.Buffer
		enc := json.NewEncoder(&tmp)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(t); err != nil {
			buf.WriteString("null")
			return
		}
		buf.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
	}
}

// writeJSONString = JSON.stringify string: escape wajib saja,
// tanpa escape HTML/unicode selain kontrol.
func writeJSONString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for i := 0; i < len(s); {
		// Lone surrogate WTF-8 internal (Batch 37):
		// JSON.stringify legacy meng-escape \udXXX.
		if i+2 < len(s) && s[i] == 0xED &&
			s[i+1] >= 0xA0 && s[i+1] <= 0xBF &&
			s[i+2] >= 0x80 && s[i+2] <= 0xBF {
			code := 0xD000 | (int(s[i+1]&0x3F) << 6) | int(s[i+2]&0x3F)
			buf.WriteString("\\u")
			const hexd = "0123456789abcdef"
			for shift := 12; shift >= 0; shift -= 4 {
				buf.WriteByte(hexd[(code>>shift)&0xF])
			}
			i += 3
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		default:
			if r < 0x20 {
				buf.WriteString(`\u00`)
				const hex = "0123456789abcdef"
				buf.WriteByte(hex[byte(r)>>4])
				buf.WriteByte(hex[byte(r)&0xf])
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
}

// JSNumberToString meniru Number::toString(10) ECMAScript persis
// (termasuk ambang eksponen 1e21 / 1e-7 dan -0 -> "0"). NaN dan
// Infinity untuk JSON.stringify menjadi null (pemanggil JSON);
// di sini dikembalikan "null" agar aman dipakai penulis JSON.
func JSNumberToString(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	if f == 0 {
		return "0"
	}
	neg := f < 0
	if neg {
		f = -f
	}
	// Digit terpendek round-trip + eksponen desimal: f = d.ddd x 10^e,
	// k = jumlah digit, n = e+1 (posisi titik desimal dari kiri).
	s := strconv.FormatFloat(f, 'e', -1, 64) // mis. 1.2345e+20 / 5e-07
	mant, expStr, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	n := exp + 1
	var out string
	switch {
	case k <= n && n <= 21:
		out = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		e := n - 1
		sign := "+"
		if e < 0 {
			sign = "-"
			e = -e
		}
		if k == 1 {
			out = digits + "e" + sign + strconv.Itoa(e)
		} else {
			out = digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(e)
		}
	}
	if neg {
		return "-" + out
	}
	return out
}

// ParseJSJSON meniru JSON.parse atas teks jsonb PostgreSQL:
// angka -> float64, objek -> *Obj urutan kunci JS (indeks integer
// 0..2^32-2 naik dulu, sisanya urutan sisip; dobel: nilai terakhir,
// posisi pertama), array -> []any.
func ParseJSJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := decodeJSVal(dec, 0)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func decodeJSVal(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if depth >= jsMaxDepth {
			return nil, errJSJSONTooDeep
		}
		switch t {
		case '{':
			obj := NewObj()
			var intKeys []string
			seen := map[string]bool{}
			for dec.More() {
				ktok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key := ktok.(string)
				val, err := decodeJSVal(dec, depth+1)
				if err != nil {
					return nil, err
				}
				if isJSArrayIndex(key) && !seen[key] {
					intKeys = append(intKeys, key)
				}
				seen[key] = true
				obj.Set(key, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			if len(intKeys) > 0 {
				sort.Slice(intKeys, func(i, j int) bool {
					a, _ := strconv.ParseUint(intKeys[i], 10, 64)
					b, _ := strconv.ParseUint(intKeys[j], 10, 64)
					return a < b
				})
				isInt := map[string]bool{}
				for _, k := range intKeys {
					isInt[k] = true
				}
				rest := []string{}
				for _, k := range obj.keys {
					if !isInt[k] {
						rest = append(rest, k)
					}
				}
				obj.keys = append(intKeys, rest...)
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeJSVal(dec, depth+1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, errJSJSON
	case json.Number:
		f, err := strconv.ParseFloat(t.String(), 64)
		if err != nil {
			// JSON.parse: 1e999 -> Infinity (lalu stringify null).
			if strings.HasPrefix(t.String(), "-") {
				return math.Inf(-1), nil
			}
			return math.Inf(1), nil
		}
		return f, nil
	default:
		return tok, nil // string, bool, nil
	}
}

var (
	errJSJSON        = &jsJSONError{"json tidak sah"}
	errJSJSONTooDeep = &jsJSONError{"json terlalu dalam"}
)

type jsJSONError struct{ msg string }

func (e *jsJSONError) Error() string { return e.msg }

// isJSArrayIndex: kunci properti indeks array ECMAScript
// (integer kanonik 0 <= i < 2^32-1).
func isJSArrayIndex(key string) bool {
	if key == "" || len(key) > 10 {
		return false
	}
	if len(key) > 1 && key[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(key, 10, 64)
	return err == nil && n < 4294967295
}

// --- helper semantik JS kecil ---

// JSRound = Math.round (seri .5 naik ke +inf; -0 dipertahankan
// sebagai 0 untuk JSON).
func JSRound(f float64) float64 {
	r := math.Floor(f + 0.5)
	if r == 0 {
		return 0
	}
	return r
}

// JSTruthy untuk nilai hasil ParseJSJSON / kolom.
func JSTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0 && !math.IsNaN(t)
	case int:
		return t != 0
	case int64:
		return t != 0
	}
	return true
}

// JSString = String(v) untuk nilai JSON sederhana. *string dari
// kolom DB ikut dideref (odpId/customerId peta disimpan *string di
// Obj; tanpa ini hitungan connectedCustomersCount selalu 0 —
// gerbang korpus B3). *string nil = null JS yang di pemanggil
// diperlakukan falsy, jadi "" (bukan "null"): cek `!= ""` di
// pemanggil lalu persis `if (c.odpId)` / `s.customerId ? ... : s`
// legacy, dan segmen tanpa pelanggan tidak berubah bentuk.
func JSString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case *string:
		if t == nil {
			return ""
		}
		return *t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if math.IsNaN(t) {
			return "NaN"
		}
		if math.IsInf(t, 1) {
			return "Infinity"
		}
		if math.IsInf(t, -1) {
			return "-Infinity"
		}
		return JSNumberToString(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if e == nil {
				parts[i] = ""
			} else {
				parts[i] = JSString(e)
			}
		}
		return strings.Join(parts, ",")
	case *Obj:
		return "[object Object]"
	}
	return ""
}

// JSNumberOf = Number(v) untuk nilai JSON.
func JSNumberOf(v any) float64 {
	switch t := v.(type) {
	case nil:
		return 0
	case bool:
		if t {
			return 1
		}
		return 0
	case float64:
		return t
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case string:
		return fase1.JSNumberString(t)
	case []any:
		return fase1.JSNumberString(JSString(t))
	}
	return math.NaN()
}

// JSLower = String.prototype.toLowerCase pendekatan Go Unicode.
// Beda sadar tercatat: pemetaan khusus ICU (mis. İ) bisa berbeda.
func JSLower(s string) string { return strings.ToLower(s) }

// JSLocaleCompare pendekatan kolasi ICU bawaan Node untuk string
// tanggal/kode: bandingkan bentuk lowercase dulu (kekuatan primer),
// lalu string asli. Beda sadar tercatat Q8 explorer (sort
// localeCompare persis butuh ICU); urutan tanggal ISO/kode numerik
// sama hasilnya.
func JSLocaleCompare(a, b string) int {
	la, lb := JSLower(a), JSLower(b)
	if la != lb {
		if la < lb {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
