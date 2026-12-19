package httpapi

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 9: builder details zod v4 error.format() bersarang penuh
// (Q5 rencana). Helper satu-level existing (zodFormat/
// customersZodFormat) tidak diubah. Issue datar {path, message}
// dalam urutan zod (union sudah diekspansi cabang per cabang oleh
// validator); pohon dibangun persis formatError zod v4: tiap simpul
// {_errors:[...], anak...} urutan sisip issue, lalu serialisasi JS
// menaruh kunci indeks integer naik dulu sebelum kunci string
// (_errors termasuk), persis JSON.stringify objek format().

type zodIssue struct {
	path []any // string | int
	msg  string
}

type zodNode struct {
	errors   []string
	children []zodChild
	index    map[string]*zodNode
}

type zodChild struct {
	key  string
	node *zodNode
}

type zodNestedFormat struct {
	root *zodNode
}

func newZodNode() *zodNode {
	return &zodNode{errors: []string{}, index: map[string]*zodNode{}}
}

func buildZodNestedFormat(issues []zodIssue) zodNestedFormat {
	root := newZodNode()
	for _, issue := range issues {
		curr := root
		for _, el := range issue.path {
			key := fmt.Sprint(el)
			child, ok := curr.index[key]
			if !ok {
				child = newZodNode()
				curr.index[key] = child
				curr.children = append(curr.children, zodChild{key, child})
			}
			curr = child
		}
		curr.errors = append(curr.errors, issue.msg)
	}
	return zodNestedFormat{root: root}
}

func (z zodNestedFormat) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	writeZodNode(&buf, z.root)
	return buf.Bytes(), nil
}

func writeZodNode(buf *bytes.Buffer, n *zodNode) {
	// Urutan kunci JS: indeks array kanonik naik, lalu _errors
	// (disisipkan saat simpul dibuat), lalu anak string urutan sisip.
	var numeric, rest []zodChild
	for _, c := range n.children {
		if isJSIndexKey(c.key) {
			numeric = append(numeric, c)
		} else {
			rest = append(rest, c)
		}
	}
	sort.Slice(numeric, func(i, j int) bool {
		a, _ := strconv.ParseUint(numeric[i].key, 10, 64)
		b, _ := strconv.ParseUint(numeric[j].key, 10, 64)
		return a < b
	})
	buf.WriteByte('{')
	first := true
	writeChild := func(key string, writeVal func()) {
		if !first {
			buf.WriteByte(',')
		}
		first = false
		writeJSONNoEscape(buf, key)
		buf.WriteByte(':')
		writeVal()
	}
	for _, c := range numeric {
		child := c.node
		writeChild(c.key, func() { writeZodNode(buf, child) })
	}
	writeChild("_errors", func() { writeJSONNoEscape(buf, n.errors) })
	for _, c := range rest {
		child := c.node
		writeChild(c.key, func() { writeZodNode(buf, child) })
	}
	buf.WriteByte('}')
}

// isJSIndexKey: kunci indeks array ECMAScript (0 <= i < 2^32-1,
// kanonik tanpa nol depan).
func isJSIndexKey(key string) bool {
	if key == "" || len(key) > 10 {
		return false
	}
	if len(key) > 1 && key[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(key, 10, 64)
	return err == nil && n < 4294967295
}

// --- validator primitif zod v4 atas nilai ParseJSJSON ---
// Nilai: nil, bool, float64, string, []any, *store.Obj. Absen
// dibedakan pemanggil (present=false = undefined JS).

// jsKindOf nama tipe received zod v4.
func jsKindOf(v any, present bool) string {
	if !present {
		return "undefined"
	}
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		switch {
		case math.IsNaN(t):
			return "NaN"
		case math.IsInf(t, 1):
			return "Infinity"
		case math.IsInf(t, -1):
			return "-Infinity"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case *store.Obj:
		return "object"
	}
	return "object"
}

func zodInvalidType(expected string, v any, present bool) string {
	return "Invalid input: expected " + expected + ", received " +
		jsKindOf(v, present)
}

func joinPath(base []any, el any) []any {
	out := make([]any, len(base)+1)
	copy(out, base)
	out[len(base)] = el
	return out
}

// objField mengambil field objek JS; present=false bila absen.
func objField(o *store.Obj, key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	return o.Get(key)
}

// vObject: nilai harus objek; issue tunggal bila bukan.
func vObject(issues *[]zodIssue, path []any, v any, present bool) (*store.Obj, bool) {
	if o, ok := v.(*store.Obj); ok && present {
		return o, true
	}
	*issues = append(*issues, zodIssue{path, zodInvalidType("object", v, present)})
	return nil, false
}

// vString: z.string() min/max code point; pesan min/max khusus
// opsional (kosong = bawaan zod).
func vString(issues *[]zodIssue, path []any, v any, present bool,
	minLen, maxLen int, minMsg, maxMsg string) (string, bool) {
	s, ok := v.(string)
	if !ok || !present {
		*issues = append(*issues, zodIssue{path, zodInvalidType("string", v, present)})
		return "", false
	}
	n := fase1.JSStringLength(s)
	valid := true
	if minLen >= 0 && n < minLen {
		msg := minMsg
		if msg == "" {
			msg = fmt.Sprintf("Too small: expected string to have >=%d characters", minLen)
		}
		*issues = append(*issues, zodIssue{path, msg})
		valid = false
	}
	if maxLen >= 0 && n > maxLen {
		msg := maxMsg
		if msg == "" {
			msg = fmt.Sprintf("Too big: expected string to have <=%d characters", maxLen)
		}
		*issues = append(*issues, zodIssue{path, msg})
		valid = false
	}
	return s, valid
}

// vNumber: z.number() (Infinity/NaN ditolak invalid_type) + batas
// inklusif opsional; pesan batas khusus opsional.
func vNumber(issues *[]zodIssue, path []any, v any, present bool,
	min, max *float64, minMsg, maxMsg string) (float64, bool) {
	n, ok := v.(float64)
	if !ok || !present || math.IsNaN(n) || math.IsInf(n, 0) {
		*issues = append(*issues, zodIssue{path, zodInvalidType("number", v, present)})
		return 0, false
	}
	valid := true
	if min != nil && n < *min {
		msg := minMsg
		if msg == "" {
			msg = "Too small: expected number to be >=" +
				strconv.FormatFloat(*min, 'f', -1, 64)
		}
		*issues = append(*issues, zodIssue{path, msg})
		valid = false
	}
	if max != nil && n > *max {
		msg := maxMsg
		if msg == "" {
			msg = "Too big: expected number to be <=" +
				strconv.FormatFloat(*max, 'f', -1, 64)
		}
		*issues = append(*issues, zodIssue{path, msg})
		valid = false
	}
	return n, valid
}

// vInt: z.number().int() zod v4 = safe integer; bukan integer =
// invalid_type expected int, di luar 2^53-1 = too_small/too_big int.
// Nilai sah zod di luar int4 tetap lolos (500 DB legacy, Q4).
func vInt(issues *[]zodIssue, path []any, v any, present bool) (float64, bool) {
	n, ok := v.(float64)
	if !ok || !present || math.IsNaN(n) || math.IsInf(n, 0) {
		*issues = append(*issues, zodIssue{path, zodInvalidType("number", v, present)})
		return 0, false
	}
	if n != math.Trunc(n) {
		*issues = append(*issues, zodIssue{path,
			"Invalid input: expected int, received number"})
		return 0, false
	}
	if n > 9007199254740991 {
		*issues = append(*issues, zodIssue{path,
			"Too big: expected int to be <=9007199254740991"})
		return 0, false
	}
	if n < -9007199254740991 {
		*issues = append(*issues, zodIssue{path,
			"Too small: expected int to be >=-9007199254740991"})
		return 0, false
	}
	return n, true
}

func vBool(issues *[]zodIssue, path []any, v any, present bool) (bool, bool) {
	b, ok := v.(bool)
	if !ok || !present {
		*issues = append(*issues, zodIssue{path, zodInvalidType("boolean", v, present)})
		return false, false
	}
	return b, true
}

// vEnum: nilai apa pun di luar daftar (termasuk absen) =
// invalid_value pesan yang sama.
func vEnum(issues *[]zodIssue, path []any, v any, present bool,
	options []string) (string, bool) {
	if s, ok := v.(string); ok && present {
		for _, o := range options {
			if s == o {
				return s, true
			}
		}
	}
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = strconv.Quote(o)
	}
	*issues = append(*issues, zodIssue{path,
		"Invalid option: expected one of " + strings.Join(quoted, "|")})
	return "", false
}

// vArrayLen: issue panjang array zod v4; dipanggil SESUDAH elemen
// divalidasi (urutan issue array) kecuali tuple.
func vArrayLen(issues *[]zodIssue, path []any, n, minLen, maxLen int, minMsg string) {
	if minLen >= 0 && n < minLen {
		msg := minMsg
		if msg == "" {
			msg = fmt.Sprintf("Too small: expected array to have >=%d items", minLen)
		}
		*issues = append(*issues, zodIssue{path, msg})
	}
	if maxLen >= 0 && n > maxLen {
		*issues = append(*issues, zodIssue{path,
			fmt.Sprintf("Too big: expected array to have <=%d items", maxLen)})
	}
}
