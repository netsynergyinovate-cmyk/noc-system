package store

import (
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
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"noc-isp/backend/internal/collector"
	"noc-isp/backend/internal/fase1"
)

// Batch 25 billing mutasi 11 endpoint Jalur A: mismatches
// mutasi 6, PUT runsnet/settings, POST
// runsnet/settings/test, POST runsnet/sync (stream NDJSON),
// POST billing/sync, POST billing/test. Flag pecah 6
// literal "1" bawaan mati app-saja, urutan nyala risiko
// naik (sisa 120->109, nama Explorer dipilih konsisten
// atas usulan Pola yang beda nama untuk 4 grup):
// GO_BILLING_MISMATCH_WRITE (6, ->114, wajib berpasangan
// GO_BILLING_MISMATCH_READ Batch 24: Map Go vs Map legacy
// beda proses Q2), GO_BILLING_SYNC (1, ->113),
// GO_BILLING_RUNSNET_SETTINGS_WRITE (1, ->112),
// GO_BILLING_TEST (1, ->111),
// GO_BILLING_RUNSNET_SETTINGS_TEST (1, ->110),
// GO_BILLING_RUNSNET_SYNC (1, ->109 terakhir). Go tidak
// membaca flag. Proxy sisipan mutasi saja, 502 eksplisit
// tanpa fallback/retry (fallback sesudah Go memproses =
// sync/login/settings dobel); runsnet/sync lewat proxy
// streaming NDJSON khusus (502 hanya sebelum byte
// pertama). Guard: mismatches 6 + runsnet/sync sesi-saja
// (Q1: peran user + api-key read-write bisa menulis
// penandaan dan memicu sync massal), settings/test/
// billing-sync/billing-test billing:manage; api-key read
// ditolak 11/11. Audit: mismatch resolve/clear fail-open
// tersanitasi recorder (legacy mentah tanpa sanitasi,
// deviasi aman Q2), billing/sync audit billing-sync
// hanya 2xx, settings/test/runsnet-sync/billing-test nol
// audit persis legacy (Q2). Store mismatch BERSAMA
// Batch24Store yang sama (Map+mismatchIx+mutex identik,
// menutup Q2 Batch 24 antar-Go; flag baca/tulis tetap
// wajib berpasangan). Settings password AES-256-GCM
// DEVICE_SECRET format legacy iv:tag:ciphertext
// (collector.EncryptCredential, terbaca legacy untuk
// rollback); fallback kredensial tertanam legacy TIDAK
// disalin (Q5: insert pertama password kosong tanpa env
// gagal 500 generik, beda legacy). Sync/test RunsNet
// memakai resolve/login/rfetch/scrape pelanggan Batch 7
// + parser live Batch 24; cfg per panggilan (legacy cfg
// global tertimpa login lain, deviasi aman). Scheduler
// RunsNet Next digerbang flag runsnet-sync di
// instrumentation (flag nyala = scheduler Next berhenti;
// sync terjadwal pindah/berhenti keputusan Q3 blocker
// flag, bukan diam-diam dobel). Error upstream/DB
// mentah legacy TIDAK diteruskan: allowlist pesan domain
// aman, sisanya generik (deviasi Q6 Batch 24 diteruskan).
// Log hanya templat path + kelas error; key/notes/
// username/password/host/target tidak masuk log.

type Batch25Store struct {
	base *Batch24Store

	syncMu      sync.Mutex
	syncRunning bool
	// SessionBudget anggaran tahap sessions; 0 = 25 dtk
	// legacy. Tes mengecilkan agar cepat.
	SessionBudget time.Duration
}

// NewBatch25Store membungkus Batch24Store yang SAMA:
// baca Batch 24 dan mutasi Batch 25 berbagi Map mismatch,
// pool, config RunsNet, dan klien live identik.
func NewBatch25Store(base *Batch24Store) *Batch25Store {
	return &Batch25Store{base: base}
}

// Base24 store bersama untuk bukti registrasi identik.
func (s *Batch25Store) Base24() *Batch24Store { return s.base }

func (s *Batch25Store) checkPool25() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool24()
}

func (s *Batch25Store) now25() time.Time { return s.base.now24() }

// --- mismatches mutasi (Map bersama Batch 24) ---

// OperatorName25 resolvedBy legacy: sesi JWT nama sesi
// row.name||claims.sub||"User" lalu name||email||"Petugas"
// (nama kosong = id pengguna); api-key owner mentah
// name||email||"Petugas" (nama kosong = email). Lookup
// gagal/absen = "Petugas" fail-open: legacy membaca nama
// dari sesi tanpa query, mutasi Map tidak boleh gagal
// karena lookup nama (deviasi tercatat).
func (s *Batch25Store) OperatorName25(ctx context.Context,
	userID string, viaAPIKey bool) string {
	if s == nil || s.base == nil || s.base.pool == nil {
		return "Petugas"
	}
	var name, email *string
	err := s.base.pool.QueryRow(ctx,
		`SELECT name, email FROM "user" WHERE id=$1`,
		userID).Scan(&name, &email)
	if err != nil {
		return "Petugas"
	}
	if name != nil && *name != "" {
		return *name
	}
	if !viaAPIKey && userID != "" {
		return userID
	}
	if email != nil && *email != "" {
		return *email
	}
	return "Petugas"
}

// ResolveMismatch25 tulis Map bersama persis
// updateMismatchResolution (timpa key, urutan sisip
// pertama). Audit fail-open oleh handler sesudah ini.
func (s *Batch25Store) ResolveMismatch25(rec MismatchRecord24) {
	s.base.SetMismatch24(rec)
}

// ClearMismatch25 hapus Map bersama; existed menentukan
// audit clear (tidak ada = nol audit persis legacy).
func (s *Batch25Store) ClearMismatch25(key string) bool {
	return s.base.DeleteMismatch24(key)
}

// --- settings PUT ---

type RunsnetSettingsInput25 struct {
	URL      string
	Username string
	// Password nil = kosong/absen = pakai tersimpan
	// (insert pertama: pakai env, tanpa fallback tertanam).
	Password *string
	Target   string
}

var ErrSettingsPassword25 = errors.New(
	"password RunsNet kosong dan belum ada baris tersimpan")

// SaveRunsnetSettings25 persis saveRunsnetSettingsAny:
// baris aktif terbaru di-update saja (baris aktif lain
// tidak disentuh), belum ada = insert baru. Tanpa
// transaksi/kunci persis legacy. Respons baca ulang
// termasking (secret tidak keluar).
func (s *Batch25Store) SaveRunsnetSettings25(ctx context.Context,
	in RunsnetSettingsInput25) (RunsnetSettings24, error) {
	if err := s.checkPool25(); err != nil {
		return RunsnetSettings24{}, err
	}
	now := s.now25()
	var rowID string
	err := s.base.pool.QueryRow(ctx, `SELECT id::text
		FROM billing_credentials WHERE is_active = true
		ORDER BY updated_at DESC LIMIT 1`).Scan(&rowID)
	switch {
	case err == nil:
		if in.Password != nil {
			enc, encErr := collector.EncryptCredential(
				*in.Password, s.base.pull.deviceSecret)
			if encErr != nil {
				return RunsnetSettings24{}, encErr
			}
			_, err = s.base.pool.Exec(ctx, `UPDATE
				billing_credentials SET url=$2, username=$3,
				target=$4, password_enc=$5, updated_at=$6
				WHERE id=$1::uuid`,
				rowID, in.URL, in.Username, in.Target, enc, now)
		} else {
			_, err = s.base.pool.Exec(ctx, `UPDATE
				billing_credentials SET url=$2, username=$3,
				target=$4, updated_at=$5 WHERE id=$1::uuid`,
				rowID, in.URL, in.Username, in.Target, now)
		}
		if err != nil {
			return RunsnetSettings24{}, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		password := ""
		if in.Password != nil {
			password = *in.Password
		}
		if password == "" {
			password = s.base.pull.runsnetEnv.Password
		}
		if password == "" {
			// Legacy memakai fallback tertanam di sini;
			// tidak disalin (Q5 blocker flag).
			return RunsnetSettings24{}, ErrSettingsPassword25
		}
		enc, encErr := collector.EncryptCredential(
			password, s.base.pull.deviceSecret)
		if encErr != nil {
			return RunsnetSettings24{}, encErr
		}
		if _, err := s.base.pool.Exec(ctx, `INSERT INTO
			billing_credentials (url, username, target,
			password_enc, updated_at)
			VALUES ($1,$2,$3,$4,$5)`,
			in.URL, in.Username, in.Target, enc, now); err != nil {
			return RunsnetSettings24{}, err
		}
	default:
		return RunsnetSettings24{}, err
	}
	return s.base.RunsnetSettings24(ctx)
}

// --- runsnet settings/test + sync: pesan aman ---

var runsnetSafeRe25 = regexp.MustCompile(
	`^(konfigurasi RunsNet belum lengkap|Gagal mendapatkan session login dari RunsNet|Tidak dapat menghubungi RunsNet setelah 3 percobaan \((fetch failed|TimeoutError)\)\. Periksa koneksi internet server\.|RunsNet menolak \(HTTP [0-9]+\); periksa akun & ID target\.|Jawaban RunsNet bukan data invoice; kemungkinan login gagal\.|Gagal memuat (pelanggan|invoice|payment) RunsNet HTTP [0-9]+|Data (pelanggan|invoice|pembayaran) RunsNet tidak lengkap: [0-9]+ dari [0-9]+(\.[0-9]+)? baris terbaca\.|Sinkron RunsNet sedang berjalan; coba lagi sebentar\.)$`)

// RunsnetSafeMessage25 allowlist pesan domain aman untuk
// permukaan 502/stream/log sync; pesan DB/dekripsi/
// upstream mentah tidak lolos.
func RunsnetSafeMessage25(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	msg := err.Error()
	if runsnetSafeRe25.MatchString(msg) {
		return msg, true
	}
	return "", false
}

func safeErr25(err error, generic string) string {
	if msg, ok := RunsnetSafeMessage25(err); ok {
		return msg
	}
	return generic
}

// TestRunsnet25 persis testRunsnetConnection: login +
// query invoice length=1, sukses hanya HTTP ok dan
// recordsFiltered angka. Nol tulis DB, nol audit.
func (s *Batch25Store) TestRunsnet25(ctx context.Context) (
	invoices any, target string, err error) {
	if s == nil || s.base == nil || s.base.pull == nil {
		return nil, "", errRunsnetConfig
	}
	pull := s.base.pull
	cfg, err := pull.resolveRunsnetConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	session, err := pull.loginRunsnet(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	url := cfg.url +
		"/view/model/previewc/query/invoice.php?data1=&data2=&data3=&data4=&data5=&target=" +
		url.QueryEscape(cfg.target)
	res, err := pull.rfetch(ctx, http.MethodPost, url,
		map[string]string{
			"Cookie":           "PHPSESSID=" + session,
			"Content-Type":     "application/x-www-form-urlencoded; charset=UTF-8",
			"X-Requested-With": "XMLHttpRequest",
			"User-Agent":       runsnetUserAgent,
		}, buildDtParams(0, 1).Encode())
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil, "", fmt.Errorf(
			"RunsNet menolak (HTTP %d); periksa akun & ID target.",
			res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, runsnetPageCap+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > runsnetPageCap {
		return nil, "", errors.New("respons RunsNet terlalu besar")
	}
	page, err := decodeJSJSON(body)
	if err != nil {
		return nil, "", errors.New(
			"Jawaban RunsNet bukan data invoice; kemungkinan login gagal.")
	}
	obj, isObj := page.(*jsObject)
	if !isObj {
		return nil, "", errors.New(
			"Jawaban RunsNet bukan data invoice; kemungkinan login gagal.")
	}
	raw, seen := obj.vals["recordsFiltered"]
	count, isNum := raw.(float64)
	if !seen || !isNum {
		return nil, "", errors.New(
			"Jawaban RunsNet bukan data invoice; kemungkinan login gagal.")
	}
	// Angka utuh dicetak utuh persis JSON.stringify.
	if count == math.Trunc(count) && !math.IsInf(count, 0) &&
		math.Abs(count) <= 9e15 {
		return int64(count), cfg.target, nil
	}
	return count, cfg.target, nil
}

// --- runsnet/sync mesin penuh ---

type SyncStepEvent25 struct {
	Step   string
	Status string // running|done|error
	Detail *string
}

type SyncSummary25 struct {
	CustomersCount int
	InvoicesCount  int
	PaymentsCount  int
	SessionRead    int
	SessionTotal   int
}

var ErrRunsnetSyncRunning25 = errors.New(
	"Sinkron RunsNet sedang berjalan; coba lagi sebentar.")

type parsedInvoice25 struct {
	invoiceCode     string
	custID          string
	custName        string
	periode         string
	dueDate         string
	amount          float64
	remainingAmount float64
	agent           string
	status          string
	fileURL         *string
}

type parsedPayment25 struct {
	paymentCode string
	invoiceCode *string
	custID      string
	custName    string
	periode     string
	payDate     string
	amount      float64
	method      string
	agent       string
	operator    string
}

var currencyStrip25 = regexp.MustCompile(`[^0-9.\-]`)

// parseCurrency25 persis parseCurrency legacy: buang
// selain [0-9.-], Number(), tak hingga/NaN = 0.
func parseCurrency25(raw any) float64 {
	if raw == nil {
		return 0
	}
	cleaned := currencyStrip25.ReplaceAllString(
		jsCellString(raw), "")
	num := fase1.JSNumberString(cleaned)
	if math.IsNaN(num) || math.IsInf(num, 0) {
		return 0
	}
	return num
}

func paymentTo25(now time.Time) string {
	d := now.AddDate(1, 0, 0)
	return fmt.Sprintf("%02d/%02d/%d",
		int(d.Month()), d.Day(), d.Year())
}

// scrapeRunsnetRows25 pagination DataTables 100, maks
// halaman, assertComplete persis legacy (sebagian =
// gagal, nol upsert tahap save). parseRow false = lewati.
func (s *Batch25Store) scrapeRunsnetRows25(ctx context.Context,
	cfg runsnetConfig, session, path, label string,
	maxPages int, parseRow func(row any, cell func(int) any) bool,
) error {
	pull := s.base.pull
	start := 0
	const length = 100
	total := math.Inf(1)
	pageCount := 0
	for float64(start) < total && pageCount < maxPages {
		pageCount++
		res, err := pull.rfetch(ctx, http.MethodPost,
			cfg.url+path, map[string]string{
				"Cookie":           "PHPSESSID=" + session,
				"Content-Type":     "application/x-www-form-urlencoded; charset=UTF-8",
				"X-Requested-With": "XMLHttpRequest",
				"User-Agent":       runsnetUserAgent,
			}, buildDtParams(start, length).Encode())
		if err != nil {
			return err
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			status := res.StatusCode
			drainAndClose(res)
			return fmt.Errorf("Gagal memuat %s RunsNet HTTP %d",
				label, status)
		}
		body, err := io.ReadAll(io.LimitReader(
			res.Body, runsnetPageCap+1))
		_ = res.Body.Close()
		if err != nil {
			return err
		}
		if int64(len(body)) > runsnetPageCap {
			return errors.New("respons RunsNet terlalu besar")
		}
		page, err := decodeJSJSON(body)
		if err != nil {
			return err
		}
		if page == nil {
			return errors.New("respons RunsNet bukan objek halaman")
		}
		obj, isObj := page.(*jsObject)
		if !isObj {
			total = 0
			break
		}
		total = 0
		if rawTotal, seen := obj.vals["recordsFiltered"]; seen {
			total = jsNumberValue(rawTotal)
		}
		rows, empty, err := jsPageRows(obj.vals["data"])
		if err != nil {
			return err
		}
		if empty {
			break
		}
		for _, row := range rows {
			if row == nil {
				return errors.New("baris RunsNet null")
			}
			var units []uint16
			if text, isText := row.(string); isText {
				units = utf16Encode25(text)
			}
			cell := func(i int) any {
				return rowCell(row, units, i)
			}
			parseRow(row, cell)
		}
		start += length
	}
	if !math.IsInf(total, 0) && float64(start) < total {
		return fmt.Errorf(
			"Data %s RunsNet tidak lengkap: %d dari %s baris terbaca.",
			assertLabel25(label), start, runsnetJSNumber(total))
	}
	return nil
}

func assertLabel25(label string) string {
	if label == "payment" {
		return "pembayaran"
	}
	return label
}

func utf16Encode25(s string) []uint16 {
	out := []uint16{}
	for _, r := range s {
		if r < 0x10000 {
			out = append(out, uint16(r))
		} else {
			r -= 0x10000
			out = append(out, uint16(0xd800+(r>>10)),
				uint16(0xdc00+(r&0x3ff)))
		}
	}
	return out
}

func (s *Batch25Store) scrapeInvoices25(ctx context.Context,
	cfg runsnetConfig, session string) ([]parsedInvoice25, error) {
	result := []parsedInvoice25{}
	path := "/view/model/previewc/query/invoice.php?data1=&data2=&data3=&data4=&data5=&target=" +
		url.QueryEscape(cfg.target)
	err := s.scrapeRunsnetRows25(ctx, cfg, session, path,
		"invoice", 200, func(row any, cell func(int) any) bool {
			code := stripHTML(cell(1))
			if code == "" {
				code = extractAttr(cell(0), "value")
			}
			if code == "" {
				return false
			}
			amount := parseCurrency25(cell(6))
			remaining := parseCurrency25(cell(7))
			status := "unpaid"
			if remaining <= 0 {
				status = "paid"
			} else if remaining < amount {
				status = "partial"
			}
			// Legacy extractAttr: href="" = string
			// kosong disimpan apa adanya, href absen/
			// sel bukan string = null (NULL).
			fileURL := hrefAttr25(cell(10))
			result = append(result, parsedInvoice25{
				invoiceCode: code, custID: stripHTML(cell(2)),
				custName: stripHTML(cell(3)),
				periode:  stripHTML(cell(4)),
				dueDate:  stripHTML(cell(5)),
				amount:   amount, remainingAmount: remaining,
				agent: stripHTML(cell(8)), status: status,
				fileURL: fileURL,
			})
			return true
		})
	return result, err
}

var hrefAttrRe25 = regexp.MustCompile(
	`(?i)href=["']([^"']*)["']`)

// hrefAttr25 persis extractAttr legacy untuk file_url:
// cocok (termasuk href="") = pointer nilai, absen = nil.
func hrefAttr25(raw any) *string {
	text, ok := raw.(string)
	if !ok {
		return nil
	}
	m := hrefAttrRe25.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return &m[1]
}

func (s *Batch25Store) scrapePayments25(ctx context.Context,
	cfg runsnetConfig, session string) ([]parsedPayment25, error) {
	result := []parsedPayment25{}
	path := "/view/model/previewc/query/payment.php?data1=01/01/2020&data2=" +
		url.QueryEscape(paymentTo25(s.now25())) +
		"&data4=&target=" + url.QueryEscape(cfg.target)
	err := s.scrapeRunsnetRows25(ctx, cfg, session, path,
		"payment", 200, func(row any, cell func(int) any) bool {
			code := stripHTML(cell(1))
			if code == "" {
				code = extractAttr(cell(0), "value")
			}
			if code == "" {
				return false
			}
			var invoiceCode *string
			if v := stripHTML(cell(2)); v != "" {
				invoiceCode = &v
			}
			result = append(result, parsedPayment25{
				paymentCode: code, invoiceCode: invoiceCode,
				custID:   stripHTML(cell(3)),
				custName: stripHTML(cell(4)),
				periode:  stripHTML(cell(5)),
				payDate:  stripHTML(cell(6)),
				amount:   parseCurrency25(cell(7)),
				method:   stripHTML(cell(8)),
				agent:    stripHTML(cell(9)),
				operator: stripHTML(cell(10)),
			})
			return true
		})
	return result, err
}

func moneyParam25(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// saveSync25 upsert non-transaksi per baris berurutan
// persis legacy: pelanggan (+ nama/status customers dua
// username), invoice + payment (cust_id TIDAK diperbarui
// saat konflik, persis set onConflictDoUpdate legacy).
// Gagal tengah: baris awal tetap tersimpan. Nol hapus
// baris hilang.
func (s *Batch25Store) saveSync25(ctx context.Context,
	customers []parsedRunsnetCustomer,
	invoices []parsedInvoice25,
	payments []parsedPayment25) error {
	pool := s.base.pool
	for _, c := range customers {
		now := s.now25()
		if _, err := pool.Exec(ctx, `INSERT INTO
			runsnet_customers (cust_id, name, service_profile,
			type, spk_date, active_date, expired_date,
			connectivity, status, raw_json, synced_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (cust_id) DO UPDATE SET
			name=EXCLUDED.name,
			service_profile=EXCLUDED.service_profile,
			type=EXCLUDED.type, spk_date=EXCLUDED.spk_date,
			active_date=EXCLUDED.active_date,
			expired_date=EXCLUDED.expired_date,
			connectivity=EXCLUDED.connectivity,
			status=EXCLUDED.status, raw_json=EXCLUDED.raw_json,
			synced_at=EXCLUDED.synced_at`,
			c.custID, c.name, c.serviceProfile, c.typ,
			c.spkDate, c.activeDate, c.expiredDate,
			c.connectivity, c.status, c.rawJSON, now); err != nil {
			return err
		}
		billingStatus := "lunas"
		if strings.EqualFold(c.status, "isolir") {
			billingStatus = "isolir"
		}
		for _, uname := range []string{c.custID,
			c.custID + "@runsnet.id"} {
			if _, err := pool.Exec(ctx, `UPDATE customers
				SET name=$2, billing_status=$3,
				last_updated_at=$4 WHERE pppoe_username=$1`,
				uname, c.name, billingStatus, s.now25()); err != nil {
				return err
			}
		}
	}
	for _, inv := range invoices {
		if _, err := pool.Exec(ctx, `INSERT INTO
			runsnet_invoices (invoice_code, cust_id, cust_name,
			periode, due_date, amount, remaining_amount, agent,
			status, file_url, synced_at)
			VALUES ($1,$2,$3,$4,$5,$6::numeric,$7::numeric,
			$8,$9,$10,$11)
			ON CONFLICT (invoice_code) DO UPDATE SET
			cust_name=EXCLUDED.cust_name,
			periode=EXCLUDED.periode,
			due_date=EXCLUDED.due_date, amount=EXCLUDED.amount,
			remaining_amount=EXCLUDED.remaining_amount,
			agent=EXCLUDED.agent, status=EXCLUDED.status,
			file_url=EXCLUDED.file_url,
			synced_at=EXCLUDED.synced_at`,
			inv.invoiceCode, inv.custID, inv.custName,
			inv.periode, inv.dueDate, moneyParam25(inv.amount),
			moneyParam25(inv.remainingAmount), inv.agent,
			inv.status, inv.fileURL, s.now25()); err != nil {
			return err
		}
	}
	for _, pay := range payments {
		if _, err := pool.Exec(ctx, `INSERT INTO
			runsnet_payments (payment_code, invoice_code,
			cust_id, cust_name, periode, pay_date, amount,
			method, agent, operator, synced_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7::numeric,$8,$9,$10,$11)
			ON CONFLICT (payment_code) DO UPDATE SET
			invoice_code=EXCLUDED.invoice_code,
			cust_name=EXCLUDED.cust_name,
			periode=EXCLUDED.periode, pay_date=EXCLUDED.pay_date,
			amount=EXCLUDED.amount, method=EXCLUDED.method,
			agent=EXCLUDED.agent, operator=EXCLUDED.operator,
			synced_at=EXCLUDED.synced_at`,
			pay.paymentCode, pay.invoiceCode, pay.custID,
			pay.custName, pay.periode, pay.payDate,
			moneyParam25(pay.amount), pay.method, pay.agent,
			pay.operator, s.now25()); err != nil {
			return err
		}
	}
	return nil
}

var contactLabel25 = regexp.MustCompile(
	`(?i)\b(hp|handphone|telp|telepon|phone|whatsapp|wa|kontak|contact)\b`)
var detailTag25 = regexp.MustCompile(`<[^>]+>`)
var detailColon25 = regexp.MustCompile(`^\s*:\s*`)
var phoneSplit25 = regexp.MustCompile(`[,/;]|\s{2,}`)

// contactPhone25 persis contactPhoneFromDetail: hanya
// label kontak + nomor HP Indonesia sah.
func contactPhone25(html string) *string {
	for _, pair := range detailFields24(html) {
		if !contactLabel25.MatchString(pair[0]) {
			continue
		}
		value := detailTag25.ReplaceAllString(pair[1], " ")
		value = detailColon25.ReplaceAllString(value, "")
		for _, part := range phoneSplit25.Split(value, -1) {
			if phone := normalizePhone24(
				fase1.JSTrim(part)); phone != "" {
				return &phone
			}
		}
	}
	return nil
}

// fetchDetail25 persis fetchLiveWith: POST detail timeout
// 10 dtk tanpa retry; non-OK/gagal = tidak terbaca,
// HTML tanpa ip address = tidak terbaca (sessions
// best-effort, nilai lama dipertahankan).
func (s *Batch25Store) fetchDetail25(ctx context.Context,
	cfg runsnetConfig, session, custID string) (
	RunsnetLive24, *string, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := cfg.url +
		"/view/model/previewc/fungsi/pelanggan_detail.php?data1=" +
		url.QueryEscape(custID)
	req, err := http.NewRequestWithContext(reqCtx,
		http.MethodPost, target, nil)
	if err != nil {
		return RunsnetLive24{}, nil, false
	}
	req.Header.Set("Cookie", "PHPSESSID="+session)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("User-Agent", runsnetUserAgent)
	client := s.base.LiveClient
	if client == nil {
		client = s.base.pull.pullHTTPClient()
	}
	res, err := client.Do(req)
	if err != nil {
		return RunsnetLive24{}, nil, false
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return RunsnetLive24{}, nil, false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, runsnetPageCap))
	if err != nil {
		return RunsnetLive24{}, nil, false
	}
	var payload struct {
		Data *struct {
			DataA *string `json:"data_a"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		payload.Data == nil || payload.Data.DataA == nil {
		return RunsnetLive24{}, nil, false
	}
	html := *payload.Data.DataA
	if !strings.Contains(strings.ToLower(html), "ip address") {
		return RunsnetLive24{}, nil, false
	}
	return parseCustomerLive24(html), contactPhone25(html), true
}

// sessions25 best-effort persis legacy: Terhubung dulu
// (sort stabil), batch 6 paralel, batch baru tidak
// dimulai sesudah anggaran 25 dtk, gagal per pelanggan
// ditelan, phone hanya bila terbaca.
func (s *Batch25Store) sessions25(ctx context.Context,
	cfg runsnetConfig, session string,
	customers []parsedRunsnetCustomer) int {
	ordered := make([]parsedRunsnetCustomer, len(customers))
	copy(ordered, customers)
	sort.SliceStable(ordered, func(i, j int) bool {
		return strings.EqualFold(ordered[i].connectivity,
			"terhubung") && !strings.EqualFold(
			ordered[j].connectivity, "terhubung")
	})
	budget := s.SessionBudget
	if budget <= 0 {
		budget = 25 * time.Second
	}
	deadline := time.Now().Add(budget)
	var mu sync.Mutex
	read := 0
	for i := 0; i < len(ordered) && time.Now().Before(deadline); i += 6 {
		end := i + 6
		if end > len(ordered) {
			end = len(ordered)
		}
		var wg sync.WaitGroup
		for _, c := range ordered[i:end] {
			wg.Add(1)
			go func(c parsedRunsnetCustomer) {
				defer wg.Done()
				live, phone, ok := s.fetchDetail25(
					ctx, cfg, session, c.custID)
				if !ok {
					return
				}
				var err error
				if phone != nil {
					_, err = s.base.pool.Exec(ctx, `UPDATE
						runsnet_customers SET ip_address=$2,
						mac_address=$3, ip_synced_at=$4, phone=$5
						WHERE cust_id=$1`, c.custID,
						live.IPAddress, live.MacAddress,
						s.now25(), phone)
				} else {
					_, err = s.base.pool.Exec(ctx, `UPDATE
						runsnet_customers SET ip_address=$2,
						mac_address=$3, ip_synced_at=$4
						WHERE cust_id=$1`, c.custID,
						live.IPAddress, live.MacAddress,
						s.now25())
				}
				if err != nil {
					return
				}
				mu.Lock()
				read++
				mu.Unlock()
			}(c)
		}
		wg.Wait()
	}
	return read
}

// SyncRunsnet25 persis runRunsnetSync: kunci satu sync
// per proses Go (sudah jalan = error sebelum log/step),
// insert log running, tahap login/customers/invoices/
// payments/save/sessions berurutan, update log
// success/error. onStep dipanggil sinkron per tahap;
// detail error pesan aman (legacy mentah, deviasi Q6).
func (s *Batch25Store) SyncRunsnet25(ctx context.Context,
	onStep func(SyncStepEvent25)) (SyncSummary25, error) {
	if err := s.checkPool25(); err != nil {
		return SyncSummary25{}, err
	}
	s.syncMu.Lock()
	if s.syncRunning {
		s.syncMu.Unlock()
		return SyncSummary25{}, ErrRunsnetSyncRunning25
	}
	s.syncRunning = true
	s.syncMu.Unlock()
	defer func() {
		s.syncMu.Lock()
		s.syncRunning = false
		s.syncMu.Unlock()
	}()

	emit := func(step, status string, detail *string) {
		if onStep != nil {
			onStep(SyncStepEvent25{step, status, detail})
		}
	}
	runStep := func(step string, fn func() (string, error)) error {
		emit(step, "running", nil)
		detail, err := fn()
		if err != nil {
			msg := safeErr25(err, "Sinkron RunsNet gagal.")
			emit(step, "error", &msg)
			return err
		}
		// Legacy step() tanpa callback detail untuk
		// login+save: kunci detail absen, bukan "".
		if step == "save" || step == "login" {
			emit(step, "done", nil)
		} else {
			emit(step, "done", &detail)
		}
		return nil
	}

	var logID string
	if err := s.base.pool.QueryRow(ctx, `INSERT INTO
		runsnet_sync_logs (status) VALUES ('running')
		RETURNING id::text`).Scan(&logID); err != nil {
		return SyncSummary25{}, err
	}

	summary, err := func() (SyncSummary25, error) {
		var cfg runsnetConfig
		var session string
		if err := runStep("login", func() (string, error) {
			var err error
			cfg, err = s.base.pull.resolveRunsnetConfig(ctx)
			if err != nil {
				return "", err
			}
			session, err = s.base.pull.loginRunsnet(ctx, cfg)
			return "", err
		}); err != nil {
			return SyncSummary25{}, err
		}
		var customers []parsedRunsnetCustomer
		if err := runStep("customers", func() (string, error) {
			var err error
			customers, err = s.base.pull.
				scrapeRunsnetCustomers(ctx, cfg, session)
			return fmt.Sprintf("%d pelanggan", len(customers)), err
		}); err != nil {
			return SyncSummary25{}, err
		}
		var invoices []parsedInvoice25
		if err := runStep("invoices", func() (string, error) {
			var err error
			invoices, err = s.scrapeInvoices25(ctx, cfg, session)
			return fmt.Sprintf("%d invoice", len(invoices)), err
		}); err != nil {
			return SyncSummary25{}, err
		}
		var payments []parsedPayment25
		if err := runStep("payments", func() (string, error) {
			var err error
			payments, err = s.scrapePayments25(ctx, cfg, session)
			return fmt.Sprintf("%d pembayaran", len(payments)), err
		}); err != nil {
			return SyncSummary25{}, err
		}
		if err := runStep("save", func() (string, error) {
			return "", s.saveSync25(ctx, customers, invoices, payments)
		}); err != nil {
			return SyncSummary25{}, err
		}
		sessionRead := 0
		if err := runStep("sessions", func() (string, error) {
			sessionRead = s.sessions25(ctx, cfg, session, customers)
			return fmt.Sprintf("%d dari %d pelanggan",
				sessionRead, len(customers)), nil
		}); err != nil {
			return SyncSummary25{}, err
		}
		return SyncSummary25{
			CustomersCount: len(customers),
			InvoicesCount:  len(invoices),
			PaymentsCount:  len(payments),
			SessionRead:    sessionRead,
			SessionTotal:   len(customers),
		}, nil
	}()

	if err != nil {
		msg := safeErr25(err, "Sinkron RunsNet gagal.")
		_, _ = s.base.pool.Exec(
			context.WithoutCancel(ctx), `UPDATE
			runsnet_sync_logs SET status='error',
			error_message=$2, completed_at=$3 WHERE id=$1::uuid`,
			logID, msg, s.now25())
		return SyncSummary25{}, err
	}
	if _, err := s.base.pool.Exec(ctx, `UPDATE
		runsnet_sync_logs SET status='success',
		customers_count=$2, invoices_count=$3,
		payments_count=$4, completed_at=$5 WHERE id=$1::uuid`,
		logID, summary.CustomersCount, summary.InvoicesCount,
		summary.PaymentsCount, s.now25()); err != nil {
		return SyncSummary25{}, err
	}
	return summary, nil
}
