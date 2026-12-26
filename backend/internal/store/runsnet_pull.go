package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/fase1"
)

// Batch 7 pullFresh=true: port loginRunsnet + scrapeRunsnetCustomers
// + upsert runsnet_customers legacy (pelanggan saja, bukan
// invoice/payment). Config billing_credentials aktif terbaru
// (password terenkripsi format collector.DecryptCredential) dulu,
// cadangan env RUNSNET_* backend. Fallback kredensial tertanam
// legacy TIDAK disalin ke Go (Q2 temuan Galang): tanpa config
// DB/env pullFresh gagal, nilai secret tidak pernah masuk
// log/respons/tes. URL config DB/env adalah permukaan SSRF legacy:
// skema wajib http/https, host wajib, userinfo/query/fragment
// ditolak; batas host lebih ketat keputusan Galang sebelum flag.
// Urutan non-atomik persis legacy: kumpul semua halaman dulu
// (assertComplete, sebagian = gagal nol upsert), lalu upsert per
// baris berurutan (gagal tengah: baris awal tetap, sync nama tidak
// jalan). Tanpa kunci sinkron penuh persis legacy (Q8 dicatat).
// Parsing halaman longgar ala JS legacy (gerbang korpus Batch 7):
// recordsFiltered dikoersi Number(), baris non-array diindeks
// seperti JS, raw_json = JSON.stringify(row) termasuk urutan kunci
// objek bersarang. Kedalaman JSON dicap 10.000 persis
// maxNestingDepth Unmarshal lama (Token() tidak menerapkannya):
// nesting lebih dalam ditolak error generik, bukan stack overflow.
// Satu selisih disengaja tercatat: target config
// di-QueryEscape utuh, bukan interpolasi mentah legacy yang
// memotong nilai bersimbol dan membuka injeksi parameter query;
// target alfanumerik normal identik, server menerima nilai utuh.
// Deviasi aman Batch 25 (P2-3 Galang): redirect beda host
// berbody/berkredensial tidak diikuti (legacy fetch mengikuti),
// lihat pullHTTPClient; berlaku semua pemakai klien ini
// (pullFresh Batch 7, live Batch 24, sync/test Batch 25).

// RunsnetEnvConfig adalah cadangan env RUNSNET_* backend (diisi
// main dari os.Getenv, whitelist compose kosong bawaan).
type RunsnetEnvConfig struct {
	URL      string
	Username string
	Password string
	Target   string
}

type runsnetConfig struct {
	url      string
	username string
	password string
	target   string
}

const runsnetDefaultURL = "https://app.runsnet.id"
const runsnetUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36"

// Batas per percobaan rfetch legacy 120 detik; ctx handler
// pullFresh 170 detik (Q3) membatasi totalnya.
const runsnetRequestTimeout = 120 * time.Second

// Cap baca respons scrape per halaman (100 baris): legacy tanpa
// cap; batas longgar ini hanya mencegah respons config-URL
// menghabiskan memori backend.
const runsnetPageCap = 32 << 20

var errRunsnetConfig = errors.New("konfigurasi RunsNet belum lengkap")

// resolveRunsnetConfig meniru resolveRunsnetConfig legacy tanpa
// fallback tertanam: baris DB aktif dulu, env cadangan, target DB
// kosong jatuh env. Pool nil (tes fake server) = env saja.
func (s *CustomersWriteStore) resolveRunsnetConfig(ctx context.Context) (runsnetConfig, error) {
	env := runsnetConfig{
		url:      strings.TrimRight(s.runsnetEnv.URL, "/"),
		username: s.runsnetEnv.Username,
		password: s.runsnetEnv.Password,
		target:   s.runsnetEnv.Target,
	}
	if env.url == "" {
		env.url = runsnetDefaultURL
	}
	cfg := env
	if s.pool != nil {
		var rowURL, rowUsername, passwordEnc string
		var rowTarget *string
		err := s.pool.QueryRow(ctx, `
			SELECT url, username, target, password_enc
			FROM billing_credentials
			WHERE is_active = true
			ORDER BY updated_at DESC
			LIMIT 1`).Scan(&rowURL, &rowUsername, &rowTarget, &passwordEnc)
		switch {
		case err == nil:
			password, derr := collector.DecryptCredential(passwordEnc, s.deviceSecret)
			if derr != nil {
				return runsnetConfig{}, derr
			}
			cfg = runsnetConfig{
				url:      strings.TrimRight(rowURL, "/"),
				username: rowUsername,
				password: password,
				target:   env.target,
			}
			if rowTarget != nil && *rowTarget != "" {
				cfg.target = *rowTarget
			}
		case errors.Is(err, pgx.ErrNoRows):
			// Env cadangan.
		default:
			return runsnetConfig{}, err
		}
	}
	if cfg.username == "" || cfg.password == "" {
		return runsnetConfig{}, errRunsnetConfig
	}
	if err := validateRunsnetURL(cfg.url); err != nil {
		return runsnetConfig{}, err
	}
	return cfg, nil
}

func validateRunsnetURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errRunsnetConfig
	}
	return nil
}

// pullHTTPClient: klien suntikan/default dikloning (jangan
// ubah http.DefaultClient) dengan pagar redirect P2-3:
// redirect beda host (host:port persis) tidak diikuti bila
// permintaan awal membawa body (form login berisi password,
// scrape) atau header Cookie/Authorization (sesi PHPSESSID)
// — Go meneruskan body 307/308 + Cookie manual lintas host.
// Redirect host sama + GET tanpa kredensial persis lama;
// cap 10 redirect bawaan Go dipertahankan; CheckRedirect
// suntikan tetap dihormati sesudah pagar ini.
func (s *CustomersWriteStore) pullHTTPClient() *http.Client {
	base := s.pullClient
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	prev := base.CheckRedirect
	client.CheckRedirect = func(req *http.Request,
		via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		first := via[0]
		if !strings.EqualFold(req.URL.Host, first.URL.Host) &&
			((first.Body != nil && first.Body != http.NoBody) ||
				first.Header.Get("Cookie") != "" ||
				first.Header.Get("Authorization") != "") {
			return errors.New(
				"redirect RunsNet beda host ditolak")
		}
		if prev != nil {
			return prev(req, via)
		}
		return nil
	}
	return &client
}

func (s *CustomersWriteStore) sleepPull(ctx context.Context, d time.Duration) error {
	if s.pullSleep != nil {
		return s.pullSleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// rfetch meniru rfetch legacy: 3 percobaan, timeout per percobaan,
// retry hanya 502-504/jaringan, jeda attempt*1 detik. Pesan galat
// tidak memuat URL/secret (kelas penyebab saja).
func (s *CustomersWriteStore) rfetch(ctx context.Context, method, target string, headers map[string]string, body string) (*http.Response, error) {
	timeout := s.pullTimeout
	if timeout <= 0 {
		timeout = runsnetRequestTimeout
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequestWithContext(reqCtx, method, target, reader)
		if err != nil {
			cancel()
			return nil, errRunsnetConfig
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := s.pullHTTPClient().Do(req)
		if err == nil {
			if res.StatusCode < 502 || res.StatusCode > 504 || attempt == 3 {
				// Cancel sesudah body dibaca pemanggil: bungkus body.
				res.Body = &cancelBody{ReadCloser: res.Body, cancel: cancel}
				return res, nil
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
			_ = res.Body.Close()
			cancel()
		} else {
			lastErr = err
			cancel()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		if err := s.sleepPull(ctx, time.Duration(attempt)*time.Second); err != nil {
			return nil, err
		}
	}
	cause := "fetch failed"
	if errors.Is(lastErr, context.DeadlineExceeded) {
		cause = "TimeoutError"
	}
	return nil, fmt.Errorf(
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan (%s). Periksa koneksi internet server.",
		cause)
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

var phpsessidRe = regexp.MustCompile(`PHPSESSID=([^;]+)`)

func sessionFromCookies(res *http.Response) string {
	for _, cookie := range res.Header.Values("Set-Cookie") {
		if m := phpsessidRe.FindStringSubmatch(cookie); m != nil {
			return m[1]
		}
	}
	return ""
}

func drainAndClose(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	_ = res.Body.Close()
}

// loginRunsnet meniru loginRunsnet legacy: GET login.php ambil
// PHPSESSID, POST bagan_login.php form username/password/simpan.
// Status HTTP tidak dicek legacy (sandi salah pun dapat cookie,
// kegagalan ketahuan saat scrape); hanya sesi kosong yang gagal.
func (s *CustomersWriteStore) loginRunsnet(ctx context.Context, cfg runsnetConfig) (string, error) {
	getLogin, err := s.rfetch(ctx, http.MethodGet, cfg.url+"/login.php",
		map[string]string{"User-Agent": runsnetUserAgent}, "")
	if err != nil {
		return "", err
	}
	phpsessid := sessionFromCookies(getLogin)
	drainAndClose(getLogin)

	form := url.Values{}
	form.Set("username", cfg.username)
	form.Set("password", cfg.password)
	form.Set("simpan", "")
	postLogin, err := s.rfetch(ctx, http.MethodPost,
		cfg.url+"/view/control/bagan_login.php",
		map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"Cookie":       "PHPSESSID=" + phpsessid,
			"Referer":      cfg.url + "/login.php",
			"User-Agent":   runsnetUserAgent,
		}, form.Encode())
	if err != nil {
		return "", err
	}
	finalSession := sessionFromCookies(postLogin)
	drainAndClose(postLogin)
	if finalSession == "" {
		finalSession = phpsessid
	}
	if finalSession == "" {
		return "", errors.New("Gagal mendapatkan session login dari RunsNet")
	}
	return finalSession, nil
}

type parsedRunsnetCustomer struct {
	custID         string
	name           string
	serviceProfile string
	typ            string
	spkDate        string
	activeDate     string
	expiredDate    string
	connectivity   string
	status         string
	rawJSON        string
}

func stripHTML(raw any) string {
	if raw == nil {
		return ""
	}
	text := jsCellString(raw)
	text = htmlTagRe.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "&nbsp;", " ")
	return fase1.JSTrim(text)
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// jsObject adalah objek JSON dengan urutan kunci sisip dipertahankan
// (map Go mengurut abjad saat marshal, legacy JSON.stringify tidak).
// Nilai JSON hasil decodeJSJSON hanya: nil, bool, float64, string,
// []any, *jsObject, kedalaman kontainer ≤ jsMaxDepth.
// Rekursi jsCellString/writeJSJSON hanya menerima nilai hasil
// decode itu (sel/baris halaman scrape), jadi ikut tertutup cap
// yang sama; jangan beri nilai bangun manual yang lebih dalam.
type jsObject struct {
	keys []string
	vals map[string]any
}

// Cap kedalaman memakai jsMaxDepth paket ini (10.000), persis
// maxNestingDepth encoding/json yang diterapkan Unmarshal lama:
// 10.000 kontainer bersarang lolos, kontainer ke-10.001 ditolak.
// Decoder.Token() tidak menerapkan cap itu, jadi decode rekursif
// di bawah menegakkannya sendiri; tanpa cap body nesting sangat
// dalam di bawah runsnetPageCap bisa fatal stack overflow Go.
var errRunsnetJSONUtuh = errors.New("respons RunsNet bukan JSON utuh")

// decodeJSJSON meniru JSON.parse legacy: kunci dobel nilai terakhir
// menang di posisi sisip pertama, angka meluber jadi ±Infinity.
// Kedalaman melebihi jsMaxDepth ditolak error generik
// yang sama seperti JSON rusak, tanpa rincian isi respons.
func decodeJSJSON(body []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	value, err := decodeJSValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errRunsnetJSONUtuh
	}
	return value, nil
}

// decodeJSValue membaca satu nilai; depth = jumlah kontainer
// pembungkus nilai ini (0 di akar).
func decodeJSValue(dec *json.Decoder, depth int) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := token.(type) {
	case json.Delim:
		if v == '{' || v == '[' {
			depth++
			if depth > jsMaxDepth {
				return nil, errRunsnetJSONUtuh
			}
		}
		switch v {
		case '{':
			obj := &jsObject{vals: map[string]any{}}
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := keyToken.(string)
				item, err := decodeJSValue(dec, depth)
				if err != nil {
					return nil, err
				}
				if _, seen := obj.vals[key]; !seen {
					obj.keys = append(obj.keys, key)
				}
				obj.vals[key] = item
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			var arr []any
			for dec.More() {
				item, err := decodeJSValue(dec, depth)
				if err != nil {
					return nil, err
				}
				arr = append(arr, item)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			if arr == nil {
				arr = []any{}
			}
			return arr, nil
		}
		return nil, errRunsnetJSONUtuh
	case json.Number:
		// ErrRange memberi ±Inf/0 persis Number JSON.parse.
		f, _ := strconv.ParseFloat(string(v), 64)
		return f, nil
	default:
		return token, nil
	}
}

// jsCellString meniru String(raw) untuk sel DataTables.
func jsCellString(raw any) string {
	switch v := raw.(type) {
	case nil:
		return "null"
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		return runsnetJSNumber(v)
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			if item != nil {
				parts[i] = jsCellString(item)
			}
		}
		return strings.Join(parts, ",")
	case *jsObject:
		return "[object Object]"
	default:
		return fmt.Sprint(v)
	}
}

// jsNumberValue meniru Number(value) legacy untuk recordsFiltered
// yang bukan angka (string "3", bool, array, objek).
func jsNumberValue(raw any) float64 {
	switch v := raw.(type) {
	case nil:
		return 0
	case bool:
		if v {
			return 1
		}
		return 0
	case float64:
		return v
	case string:
		return fase1.JSNumberString(v)
	case []any:
		return fase1.JSNumberString(jsCellString(v))
	default:
		return math.NaN()
	}
}

// runsnetJSNumber meniru Number::toString ECMAScript (String(n) dan
// JSON.stringify(n) untuk n hingga): 1e21 -> "1e+21", 1e-7 -> "1e-7",
// 0.000001 tetap desimal, -0 -> "0".
func runsnetJSNumber(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	case v == 0:
		return "0"
	}
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	// Digit terpendek + eksponen dari bentuk saintifik Go:
	// d.dddde±xx berarti nilai = digits * 10^(n-k).
	sci := strconv.FormatFloat(v, 'e', -1, 64)
	mantissa, expText, _ := strings.Cut(sci, "e")
	exp, _ := strconv.Atoi(expText)
	digits := strings.Replace(mantissa, ".", "", 1)
	k := len(digits)
	n := exp + 1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	case k == 1:
		return sign + digits + "e" + jsExponent(n-1)
	default:
		return sign + digits[:1] + "." + digits[1:] + "e" + jsExponent(n-1)
	}
}

func jsExponent(e int) string {
	if e >= 0 {
		return "+" + strconv.Itoa(e)
	}
	return strconv.Itoa(e)
}

// jsJSONStringify meniru JSON.stringify(row) legacy persis untuk
// nilai hasil JSON.parse: urutan kunci objek sisip (kunci indeks
// integer naik lebih dulu, aturan properti JS), angka tak hingga
// jadi null, string tanpa escape HTML/unicode selain wajib JSON.
func jsJSONStringify(raw any) string {
	var b strings.Builder
	writeJSJSON(&b, raw)
	return b.String()
}

func writeJSJSON(b *strings.Builder, raw any) {
	switch v := raw.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(runsnetJSNumber(v))
		}
	case string:
		writeJSJSONString(b, v)
	case []any:
		b.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSJSON(b, item)
		}
		b.WriteByte(']')
	case *jsObject:
		b.WriteByte('{')
		for i, key := range jsPropertyOrder(v.keys) {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSJSONString(b, key)
			b.WriteByte(':')
			writeJSJSON(b, v.vals[key])
		}
		b.WriteByte('}')
	}
}

func writeJSJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// jsPropertyOrder: kunci indeks array kanonik (0..2^32-2) naik
// numerik dulu, sisanya urutan sisip — urutan Object.keys JS.
func jsPropertyOrder(keys []string) []string {
	var indexed, rest []string
	for _, key := range keys {
		if _, ok := runsnetArrayIndexKey(key); ok {
			indexed = append(indexed, key)
		} else {
			rest = append(rest, key)
		}
	}
	sort.Slice(indexed, func(i, j int) bool {
		a, _ := runsnetArrayIndexKey(indexed[i])
		c, _ := runsnetArrayIndexKey(indexed[j])
		return a < c
	})
	return append(indexed, rest...)
}

func runsnetArrayIndexKey(key string) (uint64, bool) {
	if key == "" || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(key, 10, 64)
	if err != nil || n >= 1<<32-1 || strconv.FormatUint(n, 10) != key {
		return 0, false
	}
	return n, true
}

func extractAttr(raw any, attr string) string {
	text, ok := raw.(string)
	if !ok {
		return ""
	}
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(attr) + `=["']([^"']*)["']`)
	if m := re.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// buildDtParams meniru buildDtParams legacy (DataTables server-side).
func buildDtParams(start, length int) url.Values {
	p := url.Values{}
	p.Set("draw", "1")
	p.Set("start", strconv.Itoa(start))
	p.Set("length", strconv.Itoa(length))
	p.Set("search[value]", "")
	p.Set("search[regex]", "false")
	p.Set("order[0][column]", "1")
	p.Set("order[0][dir]", "desc")
	for i := 0; i < 12; i++ {
		prefix := fmt.Sprintf("columns[%d]", i)
		p.Set(prefix+"[data]", strconv.Itoa(i))
		p.Set(prefix+"[name]", "")
		p.Set(prefix+"[searchable]", "true")
		orderable := "true"
		if i == 0 || i == 11 {
			orderable = "false"
		}
		p.Set(prefix+"[orderable]", orderable)
		p.Set(prefix+"[search][value]", "")
		p.Set(prefix+"[search][regex]", "false")
	}
	return p
}

// rowCell meniru row[i] JS legacy untuk baris apa pun: array per
// indeks, string per code unit UTF-16 (baris "bukan-array" jadi
// custId "u", nama "k", dst; belahan pasangan surrogate jadi
// U+FFFD seperti terkirim ke DB), objek per kunci "i", angka/bool
// undefined. Baris null ditolak pemanggil (legacy TypeError).
func rowCell(row any, units []uint16, i int) any {
	switch v := row.(type) {
	case []any:
		if i < len(v) {
			return v[i]
		}
	case string:
		if i < len(units) {
			if u := units[i]; u < 0xd800 || u > 0xdfff {
				return string(rune(u))
			}
			return "\ufffd"
		}
	case *jsObject:
		return v.vals[strconv.Itoa(i)]
	}
	return nil
}

// jsPageRows meniru `if (!json.data || json.data.length === 0)
// break; for (const row of json.data)` legacy. Data string tak
// kosong diiterasi per code point dan tiap baris 1 karakter selalu
// custId kosong, jadi nol baris tetapi start tetap maju; data
// angka/bool/objek (selain length 0) tidak iterable: TypeError.
func jsPageRows(data any) (rows []any, empty bool, err error) {
	switch v := data.(type) {
	case nil:
		return nil, true, nil
	case bool:
		if !v {
			return nil, true, nil
		}
	case float64:
		if v == 0 {
			return nil, true, nil
		}
	case string:
		return nil, v == "", nil
	case []any:
		return v, len(v) == 0, nil
	case *jsObject:
		if length, ok := v.vals["length"].(float64); ok && length == 0 {
			return nil, true, nil
		}
	}
	return nil, false, errors.New("data RunsNet tidak iterable")
}

// scrapeRunsnetCustomers menarik semua pelanggan pagination 100,
// assertComplete persis legacy (sebagian = throw, nol upsert).
func (s *CustomersWriteStore) scrapeRunsnetCustomers(ctx context.Context, cfg runsnetConfig, session string) ([]parsedRunsnetCustomer, error) {
	var result []parsedRunsnetCustomer
	start := 0
	const length = 100
	total := math.Inf(1)
	for float64(start) < total {
		// QueryEscape disengaja (selisih disetujui tercatat, lihat
		// kepala file): jangan kembalikan interpolasi mentah legacy.
		target := cfg.url + "/view/model/previewc/query/pelanggan.php?data1=&data2=&data3=&data4=&target=" +
			url.QueryEscape(cfg.target) + "&data6="
		res, err := s.rfetch(ctx, http.MethodPost, target,
			map[string]string{
				"Cookie":           "PHPSESSID=" + session,
				"Content-Type":     "application/x-www-form-urlencoded; charset=UTF-8",
				"X-Requested-With": "XMLHttpRequest",
				"User-Agent":       runsnetUserAgent,
			}, buildDtParams(start, length).Encode())
		if err != nil {
			return nil, err
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			status := res.StatusCode
			drainAndClose(res)
			return nil, fmt.Errorf("Gagal memuat pelanggan RunsNet HTTP %d", status)
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, runsnetPageCap+1))
		_ = res.Body.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > runsnetPageCap {
			return nil, errors.New("respons RunsNet terlalu besar")
		}
		page, err := decodeJSJSON(body)
		if err != nil {
			return nil, err
		}
		if page == nil {
			// Legacy json.recordsFiltered pada null: TypeError.
			return nil, errors.New("respons RunsNet bukan objek halaman")
		}
		obj, isObj := page.(*jsObject)
		if !isObj {
			// Legacy: recordsFiltered/data undefined, total 0, break.
			total = 0
			break
		}
		// Legacy total = recordsFiltered || 0 lalu dibandingkan
		// numerik; Number() menyamakan string "3"/bool/array dan
		// membuat assertComplete ikut memeriksa total string tak
		// lengkap (legacy menerimanya parsial; ini lebih aman).
		total = 0
		if rawTotal, seen := obj.vals["recordsFiltered"]; seen {
			total = jsNumberValue(rawTotal)
		}
		rows, empty, err := jsPageRows(obj.vals["data"])
		if err != nil {
			return nil, err
		}
		if empty {
			break
		}
		for _, row := range rows {
			if row == nil {
				// Legacy row[1] pada null: TypeError, nol upsert.
				return nil, errors.New("baris RunsNet null")
			}
			var units []uint16
			if text, isText := row.(string); isText {
				units = utf16.Encode([]rune(text))
			}
			cell := func(i int) any { return rowCell(row, units, i) }
			custID := stripHTML(cell(1))
			if custID == "" {
				custID = extractAttr(cell(0), "value")
			}
			if custID == "" {
				continue
			}
			name := stripHTML(cell(2))
			if name == "" {
				name = custID
			}
			status := stripHTML(cell(10))
			if status == "" {
				status = "Active"
			}
			result = append(result, parsedRunsnetCustomer{
				custID:         custID,
				name:           name,
				serviceProfile: stripHTML(cell(3)),
				typ:            stripHTML(cell(5)),
				spkDate:        stripHTML(cell(6)),
				activeDate:     stripHTML(cell(7)),
				expiredDate:    stripHTML(cell(8)),
				connectivity:   stripHTML(cell(9)),
				status:         status,
				rawJSON:        jsJSONStringify(row),
			})
		}
		start += length
	}
	if !math.IsInf(total, 0) && float64(start) < total {
		return nil, fmt.Errorf(
			"Data pelanggan RunsNet tidak lengkap: %d dari %s baris terbaca.",
			start, runsnetJSNumber(total))
	}
	return result, nil
}

// PullFreshRunsnet: config -> login -> scrape lengkap -> upsert
// per baris berurutan tanpa transaksi. Kolom phone/ip/mac/
// ip_synced_at tidak disentuh (insert baru NULL); pelanggan hilang
// dari RunsNet tidak dihapus. CustId dobel: baris akhir menang.
func (s *CustomersWriteStore) PullFreshRunsnet(ctx context.Context, now time.Time) error {
	cfg, err := s.resolveRunsnetConfig(ctx)
	if err != nil {
		return err
	}
	session, err := s.loginRunsnet(ctx, cfg)
	if err != nil {
		return err
	}
	fresh, err := s.scrapeRunsnetCustomers(ctx, cfg, session)
	if err != nil {
		return err
	}
	for _, c := range fresh {
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO runsnet_customers
				(cust_id, name, service_profile, type, spk_date,
				 active_date, expired_date, connectivity, status,
				 raw_json, synced_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (cust_id) DO UPDATE SET
				name = EXCLUDED.name,
				service_profile = EXCLUDED.service_profile,
				type = EXCLUDED.type,
				spk_date = EXCLUDED.spk_date,
				active_date = EXCLUDED.active_date,
				expired_date = EXCLUDED.expired_date,
				connectivity = EXCLUDED.connectivity,
				status = EXCLUDED.status,
				raw_json = EXCLUDED.raw_json,
				synced_at = EXCLUDED.synced_at`,
			c.custID, c.name, c.serviceProfile, c.typ, c.spkDate,
			c.activeDate, c.expiredDate, c.connectivity, c.status,
			c.rawJSON, now); err != nil {
			return err
		}
	}
	return nil
}
