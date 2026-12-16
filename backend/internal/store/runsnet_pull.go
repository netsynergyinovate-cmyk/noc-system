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
	"strconv"
	"strings"
	"time"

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

func (s *CustomersWriteStore) pullHTTPClient() *http.Client {
	if s.pullClient != nil {
		return s.pullClient
	}
	return http.DefaultClient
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

// jsCellString meniru String(raw) untuk sel DataTables.
func jsCellString(raw any) string {
	switch v := raw.(type) {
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
	case map[string]any:
		return "[object Object]"
	default:
		return fmt.Sprint(v)
	}
}

func runsnetJSNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e21 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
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

func cellAt(row []any, i int) any {
	if i < len(row) {
		return row[i]
	}
	return nil
}

// scrapeRunsnetCustomers menarik semua pelanggan pagination 100,
// assertComplete persis legacy (sebagian = throw, nol upsert).
func (s *CustomersWriteStore) scrapeRunsnetCustomers(ctx context.Context, cfg runsnetConfig, session string) ([]parsedRunsnetCustomer, error) {
	var result []parsedRunsnetCustomer
	start := 0
	const length = 100
	total := math.Inf(1)
	for float64(start) < total {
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
		var page struct {
			RecordsFiltered *float64 `json:"recordsFiltered"`
			Data            [][]any  `json:"data"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		total = 0
		if page.RecordsFiltered != nil {
			total = *page.RecordsFiltered
		}
		if len(page.Data) == 0 {
			break
		}
		for _, row := range page.Data {
			custID := stripHTML(cellAt(row, 1))
			if custID == "" {
				custID = extractAttr(cellAt(row, 0), "value")
			}
			if custID == "" {
				continue
			}
			name := stripHTML(cellAt(row, 2))
			if name == "" {
				name = custID
			}
			status := stripHTML(cellAt(row, 10))
			if status == "" {
				status = "Active"
			}
			var rawBuf bytes.Buffer
			enc := json.NewEncoder(&rawBuf)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(row)
			result = append(result, parsedRunsnetCustomer{
				custID:         custID,
				name:           name,
				serviceProfile: stripHTML(cellAt(row, 3)),
				typ:            stripHTML(cellAt(row, 5)),
				spkDate:        stripHTML(cellAt(row, 6)),
				activeDate:     stripHTML(cellAt(row, 7)),
				expiredDate:    stripHTML(cellAt(row, 8)),
				connectivity:   stripHTML(cellAt(row, 9)),
				status:         status,
				rawJSON:        strings.TrimRight(rawBuf.String(), "\n"),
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
