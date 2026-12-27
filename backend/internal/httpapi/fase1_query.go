package httpapi

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Parser query Fase 1 meniru parser Next per endpoint persis, termasuk
// keanehannya (koersi zod Number(), parseInt, duplikat pertama/terakhir
// menang, kunci asing strict vs non-strict, before detik vs milidetik).
// Pesan galat bahasa Indonesia; kode/status/field sama dengan legacy.

type validationDetail struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type queryPair struct{ key, value string }

// parseRawQuery meniru URLSearchParams: pasangan dipisah &, + adalah
// spasi, %XX didekode, % tidak sah dibiarkan apa adanya, kunci tanpa =
// bernilai kosong, bagian kosong dilewati.
func parseRawQuery(raw string) []queryPair {
	var pairs []queryPair
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		pairs = append(pairs, queryPair{decodeQueryComponent(key), decodeQueryComponent(value)})
	}
	return pairs
}

func decodeQueryComponent(s string) string {
	if !strings.ContainsAny(s, "+%") {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '+':
			b = append(b, ' ')
		case s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b = append(b, hexVal(s[i+1])<<4|hexVal(s[i+2]))
			i += 2
		default:
			b = append(b, s[i])
		}
	}
	return string(b)
}

func isHex(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

func hexVal(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

func firstValue(pairs []queryPair, key string) (string, bool) {
	for _, p := range pairs {
		if p.key == key {
			return p.value, true
		}
	}
	return "", false
}

// lastNonEmptyMap meniru pola legacy:
// for (const [key, value] of searchParams) if (value.trim() !== "") raw[key] = value;
// Nilai terakhir yang tidak kosong menang; urutan kunci kemunculan pertama.
func lastNonEmptyMap(pairs []queryPair) (map[string]string, []string) {
	raw := map[string]string{}
	var order []string
	for _, p := range pairs {
		if fase1.JSTrim(p.value) == "" {
			continue
		}
		if _, seen := raw[p.key]; !seen {
			order = append(order, p.key)
		}
		raw[p.key] = p.value
	}
	return raw, order
}

// jsObjectKeyOrder meniru urutan kunci objek JS: kunci indeks array
// kanonis menaik lebih dulu, sisanya urutan penyisipan. Dipakai daftar
// kunci asing zod strict.
func jsObjectKeyOrder(order []string) []string {
	var indexed, rest []string
	for _, k := range order {
		if isArrayIndexKey(k) {
			indexed = append(indexed, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.Slice(indexed, func(i, j int) bool {
		a, _ := strconv.ParseUint(indexed[i], 10, 64)
		b, _ := strconv.ParseUint(indexed[j], 10, 64)
		return a < b
	})
	return append(indexed, rest...)
}

func isArrayIndexKey(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n <= 4294967294
}

// coerceIntField meniru z.coerce.number().int().min(min).max(max):
// Number() menerima 1e2/0x10/+5/spasi tepi/10.0; bukan bilangan bulat
// menghasilkan satu galat; terlalu besar untuk int aman + batas rentang
// bisa menghasilkan dua galat (persis zod).
func coerceIntField(field, raw string, min, max float64) (int, []validationDetail) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, []validationDetail{{field, field + " harus angka."}}
	}
	if n != math.Trunc(n) {
		return 0, []validationDetail{{field, field + " harus bilangan bulat."}}
	}
	var details []validationDetail
	if math.Abs(n) > 9007199254740991 {
		details = append(details, validationDetail{field, field + " terlalu besar."})
	}
	if n < min {
		details = append(details, validationDetail{field, fmt.Sprintf("%s minimal %s.", field, trimFloat(min))})
	}
	if n > max {
		details = append(details, validationDetail{field, fmt.Sprintf("%s maksimal %s.", field, trimFloat(max))})
	}
	if len(details) > 0 {
		return 0, details
	}
	return int(n), nil
}

func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// textField meniru z.string().trim().min(1).max(max) (min tidak terjangkau
// lewat parser karena nilai kosong-spasi sudah dibuang, tetap dijaga).
func textField(field, raw string, max int) (string, []validationDetail) {
	trimmed := fase1.JSTrim(raw)
	if fase1.JSStringLength(trimmed) > max {
		return "", []validationDetail{{field, fmt.Sprintf("%s maksimal %d karakter.", field, max)}}
	}
	if trimmed == "" {
		return "", []validationDetail{{field, field + " wajib diisi."}}
	}
	return trimmed, nil
}

// --- GET /api/audit (parser manual, tanpa 422) ---

func parseAuditListQuery(raw string) fase1.AuditListQuery {
	pairs := parseRawQuery(raw)
	q := fase1.AuditListQuery{Limit: 50}
	if v, ok := firstValue(pairs, "limit"); ok && v != "" {
		if parsed, valid := fase1.ParseIntJS(v); valid && parsed >= 1 && parsed <= 500 {
			q.Limit = int(parsed)
		}
	}
	if v, ok := firstValue(pairs, "before"); ok && v != "" {
		if parsed, valid := fase1.ParseIntJS(v); valid && parsed > 0 {
			q.BeforeSec = &parsed
		}
	}
	if v, ok := firstValue(pairs, "action"); ok {
		q.Action = v
	}
	if v, ok := firstValue(pairs, "userId"); ok {
		q.UserID = v
	}
	if v, ok := firstValue(pairs, "q"); ok {
		q.Q = v
	}
	return q
}

// --- GET /api/audit/export (strict) ---

func parseAuditExportQuery(raw string) (fase1.AuditExportQuery, []validationDetail) {
	rawMap, order := lastNonEmptyMap(parseRawQuery(raw))
	q := fase1.AuditExportQuery{Limit: 5000}
	var details []validationDetail

	if v, ok := rawMap["limit"]; ok {
		limit, d := coerceIntField("limit", v, 1, 5000)
		details = append(details, d...)
		if len(d) == 0 {
			q.Limit = limit
		}
	}
	if v, ok := rawMap["before"]; ok {
		before, d := parseBeforeField(v)
		details = append(details, d...)
		if len(d) == 0 {
			q.Before = before
		}
	}
	if v, ok := rawMap["action"]; ok {
		action, d := textField("action", v, 100)
		details = append(details, d...)
		q.Action = action
	}
	if v, ok := rawMap["userId"]; ok {
		userID, d := textField("userId", v, 200)
		details = append(details, d...)
		q.UserID = userID
	}
	if v, ok := rawMap["q"]; ok {
		text, d := textField("q", v, 200)
		details = append(details, d...)
		q.Q = text
	}
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		switch key {
		case "limit", "before", "action", "userId", "q":
		default:
			unknown = append(unknown, strconv.Quote(key))
		}
	}
	if len(unknown) > 0 {
		details = append(details, validationDetail{"", "Parameter tidak dikenal: " + strings.Join(unknown, ", ") + "."})
	}
	return q, details
}

// parseBeforeField meniru beforeSchema: trim 1..40, angka murni = epoch
// milidetik, selain itu tanggal ISO (tanggal-saja UTC, naif dibaca UTC).
func parseBeforeField(raw string) (*time.Time, []validationDetail) {
	trimmed := fase1.JSTrim(raw)
	if fase1.JSStringLength(trimmed) > 40 {
		return nil, []validationDetail{{"before", "before maksimal 40 karakter."}}
	}
	invalid := []validationDetail{{"before", "before harus epoch milidetik atau tanggal ISO yang valid."}}
	if trimmed == "" {
		return nil, invalid
	}
	if isAllDigits(trimmed) {
		ms := fase1.JSNumberString(trimmed)
		if math.IsNaN(ms) || ms > 8.64e15 {
			return nil, invalid
		}
		t := time.UnixMilli(int64(ms)).UTC()
		return &t, nil
	}
	t, ok := parseISODateTime(trimmed)
	if !ok {
		return nil, invalid
	}
	return &t, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseISODateTime menerima ISO 8601/RFC3339: YYYY-MM-DD, opsional
// T HH:MM[:SS[.pecahan]] dengan offset Z atau ±HH:MM; tanpa offset dibaca
// UTC. Kelebihan hari (mis. 30 Feb) bergeser seperti Date JS.
func parseISODateTime(s string) (time.Time, bool) {
	// Pisahkan tanggal dan waktu.
	datePart, timePart, hasTime := s, "", false
	if idx := strings.IndexAny(s, "Tt"); idx >= 0 {
		datePart, timePart, hasTime = s[:idx], s[idx+1:], true
	}
	ymd := strings.Split(datePart, "-")
	if len(ymd) != 3 || len(ymd[0]) != 4 || len(ymd[1]) != 2 || len(ymd[2]) != 2 ||
		!isAllDigits(ymd[0]) || !isAllDigits(ymd[1]) || !isAllDigits(ymd[2]) {
		return time.Time{}, false
	}
	year, _ := strconv.Atoi(ymd[0])
	month, _ := strconv.Atoi(ymd[1])
	day, _ := strconv.Atoi(ymd[2])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, minute, second, ms := 0, 0, 0, 0
	offset := time.Duration(0)
	if hasTime {
		rest := timePart
		// Offset di ujung: Z/z atau ±HH:MM.
		if strings.HasSuffix(rest, "Z") || strings.HasSuffix(rest, "z") {
			rest = rest[:len(rest)-1]
		} else if idx := strings.LastIndexAny(rest, "+-"); idx > 0 {
			off := rest[idx:]
			rest = rest[:idx]
			if len(off) != 6 || off[3] != ':' || !isAllDigits(off[1:3]) || !isAllDigits(off[4:6]) {
				return time.Time{}, false
			}
			oh, _ := strconv.Atoi(off[1:3])
			om, _ := strconv.Atoi(off[4:6])
			if oh > 23 || om > 59 {
				return time.Time{}, false
			}
			offset = time.Duration(oh)*time.Hour + time.Duration(om)*time.Minute
			if off[0] == '-' {
				offset = -offset
			}
		}
		parts := strings.Split(rest, ":")
		if len(parts) < 2 || len(parts) > 3 || len(parts[0]) != 2 || len(parts[1]) != 2 ||
			!isAllDigits(parts[0]) || !isAllDigits(parts[1]) {
			return time.Time{}, false
		}
		hour, _ = strconv.Atoi(parts[0])
		minute, _ = strconv.Atoi(parts[1])
		if len(parts) == 3 {
			secPart := parts[2]
			if dot := strings.IndexByte(secPart, '.'); dot >= 0 {
				frac := secPart[dot+1:]
				secPart = secPart[:dot]
				if !isAllDigits(frac) {
					return time.Time{}, false
				}
				padded := (frac + "000")[:3]
				ms, _ = strconv.Atoi(padded)
			}
			if len(secPart) != 2 || !isAllDigits(secPart) {
				return time.Time{}, false
			}
			second, _ = strconv.Atoi(secPart)
		}
		if minute > 59 || second > 59 || hour > 24 ||
			(hour == 24 && (minute != 0 || second != 0 || ms != 0)) {
			return time.Time{}, false
		}
	}
	// time.Date menormalisasi kelebihan hari/jam seperti Date JS.
	t := time.Date(year, time.Month(month), day, hour, minute, second, ms*1_000_000, time.UTC)
	return t.Add(-offset), true
}

// --- netflow (non-strict) ---

func parseNetflowQuery(raw string) (fase1.NetflowQuery, []validationDetail) {
	rawMap, _ := lastNonEmptyMap(parseRawQuery(raw))
	q := fase1.NetflowQuery{Range: "1h", Limit: 50}
	var details []validationDetail

	if v, ok := rawMap["range"]; ok {
		switch v {
		case "1h", "6h", "12h", "24h", "3d", "7d":
			q.Range = v
		default:
			details = append(details, validationDetail{"range", "Pilih rentang 1h, 6h, 12h, 24h, 3d, atau 7d."})
		}
	}
	if v, ok := rawMap["routerId"]; ok {
		if fase1.ValidZodUUID(v) {
			q.RouterID = v
		} else {
			details = append(details, validationDetail{"routerId", "Format routerId harus UUID."})
		}
	}
	if v, ok := rawMap["protocol"]; ok {
		switch v {
		case "TCP", "UDP", "ICMP", "ALL":
			q.Protocol = v
		default:
			details = append(details, validationDetail{"protocol", "Pilih protokol TCP, UDP, ICMP, atau ALL."})
		}
	}
	if v, ok := rawMap["app"]; ok {
		app, d := textField("app", v, 100)
		// app zod hanya trim+max (tanpa min); nilai kosong-spasi sudah dibuang.
		details = append(details, d...)
		q.App = app
	}
	if v, ok := rawMap["q"]; ok {
		text, d := textField("q", v, 200)
		details = append(details, d...)
		q.Q = text
	}
	if v, ok := rawMap["limit"]; ok {
		limit, d := coerceIntField("limit", v, 1, 500)
		details = append(details, d...)
		if len(d) == 0 {
			q.Limit = limit
		}
	}
	return q, details
}

// --- traffic/trend ---

func parseTrafficQuery(raw string) (fase1.TrafficQuery, []validationDetail) {
	pairs := parseRawQuery(raw)
	q := fase1.TrafficQuery{Range: "24h"}
	var details []validationDetail

	if v, ok := firstValue(pairs, "range"); ok {
		switch v {
		case "1h", "6h", "24h", "7d":
			q.Range = v
		default:
			details = append(details, validationDetail{"range", "Pilih rentang 1h, 6h, 24h, atau 7d."})
		}
	}
	// routerId = routerId || router_id (string kosong jatuh ke alias);
	// keduanya kosong yang terisi tetap gagal UUID (persis legacy).
	routerID, hasRouter := jsOrAlias(pairs, "routerId", "router_id")
	if hasRouter {
		if fase1.ValidZodUUID(routerID) {
			q.RouterID = routerID
		} else {
			details = append(details, validationDetail{"routerId", "Format routerId harus UUID."})
		}
	}
	nowRaw, hasNow := jsOrAlias(pairs, "now", "t")
	if hasNow {
		now, d := coerceNowField(nowRaw)
		details = append(details, d...)
		if len(d) == 0 {
			q.NowSec = &now
		}
	}
	return q, details
}

// jsOrAlias meniru searchParams.get(a) || searchParams.get(b) lalu
// `?? undefined`: hasil null (keduanya absen) berarti tidak ada; string
// kosong yang tersisa tetap diteruskan ke schema.
func jsOrAlias(pairs []queryPair, a, b string) (string, bool) {
	va, hasA := firstValue(pairs, a)
	if hasA && va != "" {
		return va, true
	}
	vb, hasB := firstValue(pairs, b)
	if hasB {
		// va kosong/absen || vb: vb menang walau kosong, kecuali va
		// absen dan vb absen (sudah ditangani hasB).
		return vb, true
	}
	if hasA {
		// va = "" dan b absen (null): "" || null = null -> absen.
		return "", false
	}
	return "", false
}

// coerceNowField meniru z.coerce.number().int().positive() plus batas
// 9999-12-31 (perbedaan disetujui rencana §5.3.5).
func coerceNowField(raw string) (int64, []validationDetail) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, []validationDetail{{"now", "now harus angka."}}
	}
	if n != math.Trunc(n) {
		return 0, []validationDetail{{"now", "now harus bilangan bulat."}}
	}
	var details []validationDetail
	if math.Abs(n) > 9007199254740991 {
		details = append(details, validationDetail{"now", "now terlalu besar."})
	}
	if n <= 0 {
		details = append(details, validationDetail{"now", "now harus lebih besar dari 0."})
	}
	if n > 253402300799 { // 9999-12-31T23:59:59Z
		details = append(details, validationDetail{"now", "now melebihi batas tanggal maksimum."})
	}
	if len(details) > 0 {
		return 0, details
	}
	return int64(n), nil
}
