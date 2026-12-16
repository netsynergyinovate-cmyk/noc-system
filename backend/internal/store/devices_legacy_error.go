package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Pesan galat Drizzle legacy untuk details yang tidak bisa masuk
// jsonb PostgreSQL: string berisi lone surrogate (\ud800-\udfff
// tak berpasangan) atau U+0000. Legacy JSON.parse menerima keduanya,
// JSON.stringify meng-escape-nya, lalu query insert/update Drizzle
// gagal di PG dan route mengembalikan error.message apa adanya:
// "Failed query: <sql>\nparams: <param gabung koma>".
// Go meniru pesan itu persis (SQL + params nilai pengguna sendiri,
// tanpa secret) hanya untuk pemicu ini, sebelum query dijalankan,
// supaya tidak bocor SQLSTATE mentah dan nol baris tertulis sama
// seperti legacy. Galat DB lain tidak diubah.

// legacyDetailsError mengembalikan error pesan Drizzle bila details
// yang akan ditulis memicu kegagalan jsonb di atas; build menyusun
// SQL+params sesuai jalur tulis (insert/upsert/patch). Nil bila aman.
func legacyDetailsError(details json.RawMessage, build func(detailsParam string) string) error {
	if details == nil {
		return nil
	}
	param, bad, ok := jsStringifyDetails(details)
	if !ok || !bad {
		return nil
	}
	return errors.New(build(param))
}

const relationReturning = ` returning "id", "parent_id", "child_id", "relation_type", "parent_port", "child_port", "status", "details", "created_at", "updated_at"`

func drizzleFailedQuery(sql string, params []string) string {
	return "Failed query: " + sql + "\nparams: " + strings.Join(params, ",")
}

func portParam(p *string) string {
	if p == nil {
		return "" // null di Array.toString JS = string kosong
	}
	return *p
}

// drizzleInsertRelationError meniru insert Drizzle createDeviceRelation:
// port absen (undefined) = default tanpa param, id uuid baru param $1.
func drizzleInsertRelationError(id string, in CreateRelationInput, detailsParam string) string {
	values := []string{"$1", "$2", "$3", "$4"}
	params := []string{id, in.ParentID, in.ChildID, in.RelationType}
	next := 5
	for _, port := range []*string{in.ParentPort, in.ChildPort} {
		if port == nil {
			values = append(values, "default")
		} else {
			values = append(values, fmt.Sprintf("$%d", next))
			next++
			params = append(params, *port)
		}
	}
	values = append(values, fmt.Sprintf("$%d", next), fmt.Sprintf("$%d", next+1), "default", "default")
	params = append(params, in.Status, detailsParam)
	sql := `insert into "network_device_relations" ("id", "parent_id", "child_id", "relation_type", "parent_port", "child_port", "status", "details", "created_at", "updated_at") values (` +
		strings.Join(values, ", ") + ")" + relationReturning
	return drizzleFailedQuery(sql, params)
}

// drizzleUpsertRelationError meniru update Drizzle jalur existing
// createDeviceRelation (tanpa relation_type di set).
func drizzleUpsertRelationError(existingID string, parentPort, childPort *string, status, detailsParam string) string {
	sql := `update "network_device_relations" set "parent_port" = $1, "child_port" = $2, "status" = $3, "details" = $4, "updated_at" = $5 where "network_device_relations"."id" = $6` + relationReturning
	return drizzleFailedQuery(sql, []string{
		portParam(parentPort), portParam(childPort), status, detailsParam,
		jsISOString(time.Now()), existingID})
}

// drizzlePatchRelationError meniru update Drizzle updateDeviceRelation.
func drizzlePatchRelationError(id, relationType string, parentPort, childPort *string, status, detailsParam string) string {
	sql := `update "network_device_relations" set "relation_type" = $1, "parent_port" = $2, "child_port" = $3, "status" = $4, "details" = $5, "updated_at" = $6 where "network_device_relations"."id" = $7` + relationReturning
	return drizzleFailedQuery(sql, []string{
		relationType, portParam(parentPort), portParam(childPort), status,
		detailsParam, jsISOString(time.Now()), id})
}

// jsISOString meniru Date.toISOString (param timestamp Drizzle).
func jsISOString(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// --- JSON.stringify nilai details ala JS ---

// jsValue nilai JSON dengan string sebagai unit UTF-16 agar lone
// surrogate tidak hilang seperti decode string Go.
type jsValue struct {
	kind   byte // 'o' objek, 'a' array, 's' string, 'n' angka, 'b' bool, '0' null
	keys   [][]uint16
	values []*jsValue
	items  []*jsValue
	str    []uint16
	num    float64
	b      bool
}

// jsMaxDepth cap rekursi jsParser/writeJSValue, sejajar batas
// nesting encoding/json (10.000) dan v8Parser httpapi. Jalur HTTP
// sudah dibatasi decoder Go di hulu; cap ini pertahanan lapis dua
// agar details bersarang sangat dalam tidak meledakkan stack.
// Di atas cap parse dianggap gagal (ok=false), sama seperti
// details rusak lain.
const jsMaxDepth = 10000

type jsParser struct {
	raw   []byte
	pos   int
	depth int
}

func jsStringifyDetails(raw json.RawMessage) (string, bool, bool) {
	p := &jsParser{raw: raw}
	v := p.value()
	if v == nil {
		return "", false, false
	}
	p.ws()
	if p.pos != len(p.raw) {
		return "", false, false
	}
	var b strings.Builder
	bad := false
	writeJSValue(&b, v, &bad, 0)
	return b.String(), bad, true
}

func (p *jsParser) ws() {
	for p.pos < len(p.raw) {
		switch p.raw[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsParser) value() *jsValue {
	p.ws()
	if p.pos >= len(p.raw) {
		return nil
	}
	if c := p.raw[p.pos]; c == '{' || c == '[' {
		if p.depth >= jsMaxDepth {
			return nil
		}
		p.depth++
		defer func() { p.depth-- }()
	}
	switch c := p.raw[p.pos]; {
	case c == '{':
		p.pos++
		obj := &jsValue{kind: 'o'}
		index := map[string]int{}
		p.ws()
		if p.pos < len(p.raw) && p.raw[p.pos] == '}' {
			p.pos++
			return obj
		}
		for {
			p.ws()
			key := p.str()
			if key == nil {
				return nil
			}
			p.ws()
			if p.pos >= len(p.raw) || p.raw[p.pos] != ':' {
				return nil
			}
			p.pos++
			val := p.value()
			if val == nil {
				return nil
			}
			// Duplikat: nilai terakhir, posisi kunci pertama (objek JS).
			enc := encodeUnits(key)
			if at, seen := index[enc]; seen {
				obj.values[at] = val
			} else {
				index[enc] = len(obj.keys)
				obj.keys = append(obj.keys, key)
				obj.values = append(obj.values, val)
			}
			p.ws()
			if p.pos >= len(p.raw) {
				return nil
			}
			if p.raw[p.pos] == '}' {
				p.pos++
				return obj
			}
			if p.raw[p.pos] != ',' {
				return nil
			}
			p.pos++
		}
	case c == '[':
		p.pos++
		arr := &jsValue{kind: 'a'}
		p.ws()
		if p.pos < len(p.raw) && p.raw[p.pos] == ']' {
			p.pos++
			return arr
		}
		for {
			item := p.value()
			if item == nil {
				return nil
			}
			arr.items = append(arr.items, item)
			p.ws()
			if p.pos >= len(p.raw) {
				return nil
			}
			if p.raw[p.pos] == ']' {
				p.pos++
				return arr
			}
			if p.raw[p.pos] != ',' {
				return nil
			}
			p.pos++
		}
	case c == '"':
		s := p.str()
		if s == nil {
			return nil
		}
		return &jsValue{kind: 's', str: s}
	case c == 't' && p.literal("true"):
		return &jsValue{kind: 'b', b: true}
	case c == 'f' && p.literal("false"):
		return &jsValue{kind: 'b'}
	case c == 'n' && p.literal("null"):
		return &jsValue{kind: '0'}
	default:
		start := p.pos
		for p.pos < len(p.raw) {
			ch := p.raw[p.pos]
			if ch == '-' || ch == '+' || ch == '.' || ch == 'e' || ch == 'E' ||
				(ch >= '0' && ch <= '9') {
				p.pos++
			} else {
				break
			}
		}
		if start == p.pos {
			return nil
		}
		num, err := strconv.ParseFloat(string(p.raw[start:p.pos]), 64)
		if err != nil {
			// Overflow = Infinity di JS; underflow = 0.
			var numErr *strconv.NumError
			if !errors.As(err, &numErr) || numErr.Err != strconv.ErrRange {
				return nil
			}
		}
		return &jsValue{kind: 'n', num: num}
	}
}

func (p *jsParser) literal(word string) bool {
	if p.pos+len(word) > len(p.raw) || string(p.raw[p.pos:p.pos+len(word)]) != word {
		return false
	}
	p.pos += len(word)
	return true
}

// str mem-parse string JSON menjadi unit UTF-16; nil bila rusak.
func (p *jsParser) str() []uint16 {
	if p.pos >= len(p.raw) || p.raw[p.pos] != '"' {
		return nil
	}
	p.pos++
	units := []uint16{}
	for p.pos < len(p.raw) {
		c := p.raw[p.pos]
		switch {
		case c == '"':
			p.pos++
			return units
		case c == '\\':
			p.pos++
			if p.pos >= len(p.raw) {
				return nil
			}
			switch esc := p.raw[p.pos]; esc {
			case '"', '\\', '/':
				units = append(units, uint16(esc))
				p.pos++
			case 'b':
				units = append(units, '\b')
				p.pos++
			case 'f':
				units = append(units, '\f')
				p.pos++
			case 'n':
				units = append(units, '\n')
				p.pos++
			case 'r':
				units = append(units, '\r')
				p.pos++
			case 't':
				units = append(units, '\t')
				p.pos++
			case 'u':
				if p.pos+4 >= len(p.raw) {
					return nil
				}
				n, err := strconv.ParseUint(string(p.raw[p.pos+1:p.pos+5]), 16, 16)
				if err != nil {
					return nil
				}
				units = append(units, uint16(n))
				p.pos += 5
			default:
				return nil
			}
		case c < 0x20:
			return nil
		default:
			r, size := utf8.DecodeRune(p.raw[p.pos:])
			units = utf16.AppendRune(units, r)
			p.pos += size
		}
	}
	return nil
}

func encodeUnits(units []uint16) string {
	var b strings.Builder
	for _, u := range units {
		b.WriteByte(byte(u >> 8))
		b.WriteByte(byte(u))
	}
	return b.String()
}

func writeJSValue(b *strings.Builder, v *jsValue, bad *bool, depth int) {
	if depth > jsMaxDepth {
		return // tak terjangkau: jsParser sudah meng-cap pohonnya
	}
	switch v.kind {
	case 'o':
		b.WriteByte('{')
		for i, at := range jsKeyOrder(v.keys) {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSString(b, v.keys[at], bad)
			b.WriteByte(':')
			writeJSValue(b, v.values[at], bad, depth+1)
		}
		b.WriteByte('}')
	case 'a':
		b.WriteByte('[')
		for i, item := range v.items {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSValue(b, item, bad, depth+1)
		}
		b.WriteByte(']')
	case 's':
		writeJSString(b, v.str, bad)
	case 'n':
		b.WriteString(jsNumberString(v.num))
	case 'b':
		if v.b {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	default:
		b.WriteString("null")
	}
}

// jsKeyOrder urutan kunci objek JS: indeks array kanonik menaik dulu,
// lalu kunci lain urutan sisip.
func jsKeyOrder(keys [][]uint16) []int {
	type indexed struct {
		at  int
		num uint32
	}
	var nums []indexed
	var rest []int
	for i, key := range keys {
		if n, ok := jsArrayIndex(key); ok {
			nums = append(nums, indexed{i, n})
		} else {
			rest = append(rest, i)
		}
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i].num < nums[j].num })
	order := make([]int, 0, len(keys))
	for _, n := range nums {
		order = append(order, n.at)
	}
	return append(order, rest...)
}

func jsArrayIndex(key []uint16) (uint32, bool) {
	if len(key) == 0 || len(key) > 10 {
		return 0, false
	}
	if len(key) > 1 && key[0] == '0' {
		return 0, false
	}
	var n uint64
	for _, u := range key {
		if u < '0' || u > '9' {
			return 0, false
		}
		n = n*10 + uint64(u-'0')
	}
	if n >= 1<<32-1 {
		return 0, false
	}
	return uint32(n), true
}

// writeJSString meniru JSON.stringify string: escape minimal, lone
// surrogate dan U+0000 di-escape \uXXXX (pemicu gagal jsonb ditandai).
func writeJSString(b *strings.Builder, units []uint16, bad *bool) {
	b.WriteByte('"')
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u == '"':
			b.WriteString(`\"`)
		case u == '\\':
			b.WriteString(`\\`)
		case u == '\b':
			b.WriteString(`\b`)
		case u == '\f':
			b.WriteString(`\f`)
		case u == '\n':
			b.WriteString(`\n`)
		case u == '\r':
			b.WriteString(`\r`)
		case u == '\t':
			b.WriteString(`\t`)
		case u < 0x20:
			if u == 0 {
				*bad = true
			}
			fmt.Fprintf(b, `\u%04x`, u)
		case u >= 0xd800 && u <= 0xdbff:
			if i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
				b.WriteRune(utf16.DecodeRune(rune(u), rune(units[i+1])))
				i++
			} else {
				*bad = true
				fmt.Fprintf(b, `\u%04x`, u)
			}
		case u >= 0xdc00 && u <= 0xdfff:
			*bad = true
			fmt.Fprintf(b, `\u%04x`, u)
		default:
			b.WriteRune(rune(u))
		}
	}
	b.WriteByte('"')
}

// jsNumberString meniru Number.prototype.toString ECMAScript;
// NaN/Infinity di JSON.stringify menjadi null.
func jsNumberString(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	if f == 0 {
		return "0"
	}
	sign := ""
	if f < 0 {
		sign = "-"
		f = -f
	}
	// Bentuk eksponen terpendek Go memberi digit + eksponen desimal.
	exp := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, expText, _ := strings.Cut(exp, "e")
	exponent, _ := strconv.Atoi(expText)
	digits := strings.Replace(mantissa, ".", "", 1)
	k := len(digits)
	n := exponent + 1 // nilai = digits * 10^(n-k)
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	default:
		var b strings.Builder
		b.WriteString(sign)
		b.WriteByte(digits[0])
		if k > 1 {
			b.WriteByte('.')
			b.WriteString(digits[1:])
		}
		b.WriteByte('e')
		if n-1 >= 0 {
			b.WriteByte('+')
		}
		b.WriteString(strconv.Itoa(n - 1))
		return b.String()
	}
}
