package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/billing"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/wire"
)

// Batch 24 billing baca 9 GET Jalur A: GET /api/billing,
// /history, /sync, /invoice-wa, /mismatches,
// /mismatches/{key}, /runsnet (7 tab), /runsnet/logs,
// /runsnet/settings. Flag pecah 6 literal "1" bawaan mati
// app-saja, urutan nyala (sisa 129->120):
// GO_BILLING_READ (billing/history/sync/logs 4, ->125),
// GO_BILLING_RUNSNET_READ (runsnet tab DB saja; endpoint
// belum tuntas sampai flag live), GO_BILLING_INVOICE_WA
// (1, ->124), GO_BILLING_RUNSNET_SETTINGS (1, ->123),
// GO_BILLING_MISMATCH_READ (2, ->121),
// GO_BILLING_RUNSNET_LIVE (tab customer-live saja, ->120
// terakhir). Go tidak membaca flag. Tidak ada GET yang
// menulis DB/mengirim WA (selain lastUsedAt guard);
// customer-live login keluar RunsNet akun bersama.
// Guard: invoice-wa+settings billing:manage, 7 lain
// sesi-saja (Q1 PII/uang/rawJson/IP/MAC), api-key read
// lolos 9/9 aktor pemilik key. Audit nol 9/9 (Q5).
// Mismatches membaca Map in-memory proses Go (bukan DB):
// tulisan mutasi legacy Batch 25 tidak terlihat Go dan
// sebaliknya, hilang saat restart persis sifat legacy
// tetapi beda proses (Q2 blocker flag mismatch sampai
// store bersama Batch 25). Settings kata sandi tidak
// keluar; kredensial fallback tertanam legacy TIDAK
// disalin (Q4: tanpa DB/env username/target kosong dan
// hasPassword=false, beda legacy selalu true).
// Uang numeric(12,2) diteruskan sebagai JSON number
// eksak dari teks numeric ternormalisasi (tanpa
// float64); agregat overview/delinquent legacy
// sum()::float dipertahankan float untuk overview,
// delinquent totalDebt float persis legacy.

type Batch24Store struct {
	pool *pgxpool.Pool
	// pull memakai ulang loginRunsnet/resolveRunsnetConfig/
	// rfetch Batch 7 (runsnet_pull.go) tanpa fallback
	// tertanam; hanya untuk tab customer-live.
	pull *CustomersWriteStore

	mu         sync.Mutex
	mismatches map[string]MismatchRecord24
	mismatchIx []string
	// liveSem serialisasi login+detail live (kapasitas 1)
	// sadar ctx: pemanggil antre yang ctx-nya batal/
	// kedaluwarsa berhenti menunggu, tidak menumpuk
	// goroutine sampai pemanggil pertama selesai.
	liveSem  chan struct{}
	liveSess *liveSession24
	// Fake tes live; kosong = HTTP nyata ke cfg RunsNet.
	LiveClient *http.Client
	Now        func() time.Time
}

func NewBatch24Store(pool *pgxpool.Pool, deviceSecret string,
	runsnetEnv RunsnetEnvConfig) *Batch24Store {
	return &Batch24Store{
		pool:       pool,
		pull:       NewCustomersWriteStore(pool, deviceSecret, runsnetEnv),
		mismatches: map[string]MismatchRecord24{},
		liveSem:    make(chan struct{}, 1),
	}
}

func (s *Batch24Store) checkPool24() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

func (s *Batch24Store) now24() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Money24 angka uang numeric sebagai JSON number eksak:
// teks numeric PostgreSQL dinormalisasi seperti
// JSON.stringify(Number(numeric)) untuk nilai
// numeric(12,2) (123.40 -> 123.4, 250000.00 -> 250000,
// -0.00 -> 0) tanpa lewat float64.
type Money24 string

func normalizeMoney24(raw string) Money24 {
	s := strings.TrimSpace(raw)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+")
	intPart, fracPart, _ := strings.Cut(s, ".")
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	fracPart = strings.TrimRight(fracPart, "0")
	out := intPart
	if fracPart != "" {
		out += "." + fracPart
	}
	if neg && out != "0" {
		out = "-" + out
	}
	return Money24(out)
}

func (m Money24) MarshalJSON() ([]byte, error) {
	if m == "" {
		return []byte("0"), nil
	}
	return []byte(string(m)), nil
}

// cents24 nilai numeric(12,2) dalam sen eksak (tanda
// remainingAmount untuk planner invoice WA).
func cents24(m Money24) int64 {
	s := string(m)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	intPart, fracPart, _ := strings.Cut(s, ".")
	fracPart = (fracPart + "00")[:2]
	whole, _ := strconv.ParseInt(intPart, 10, 64)
	frac, _ := strconv.ParseInt(fracPart, 10, 64)
	v := whole*100 + frac
	if neg {
		return -v
	}
	return v
}

func iso24(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
func isoPtr24(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := iso24(*t)
	return &s
}

// --- #1/#2 Reader existing + #3 sync longgar persis TS ---

// Overview24 memakai billing.Reader existing (jalur DB
// fallback #1); nextRunAt rumus legacy diberikan handler.
func (s *Batch24Store) Overview24(ctx context.Context,
	nextRunAt time.Time) (wire.BillingOverview, error) {
	if err := s.checkPool24(); err != nil {
		return wire.BillingOverview{}, err
	}
	return billing.NewReader(s.pool).Overview(ctx, nextRunAt)
}

// History24 memakai billing.Reader existing.
func (s *Batch24Store) History24(ctx context.Context,
	limit, offset int) ([]wire.BillingSyncRun, int, error) {
	if err := s.checkPool24(); err != nil {
		return nil, 0, err
	}
	return billing.NewReader(s.pool).Runs(ctx, limit, offset)
}

// SyncRunLoose24 shaping getBillingSyncState TS: status
// cast apa adanya, result hanya success (null -> 0),
// error hanya failed (boleh null).
type SyncRunLoose24 struct {
	ID         string                  `json:"id"`
	StartedAt  int64                   `json:"startedAt"`
	FinishedAt int64                   `json:"finishedAt"`
	Status     string                  `json:"status"`
	Result     *wire.BillingSyncResult `json:"result"`
	Error      *string                 `json:"error"`
}

type SyncState24 struct {
	IntervalSeconds int64                `json:"intervalSeconds"`
	Running         *wire.BillingRunning `json:"running"`
	NextRunAt       int64                `json:"nextRunAt"`
	Runs            []SyncRunLoose24     `json:"runs"`
}

// SyncState24 persis getBillingSyncState: running tanpa
// ORDER BY LIMIT 1, runs finished_at DESC id DESC
// LIMIT 24, nextRunAt rumus menit-5 jam UTC berikutnya.
func (s *Batch24Store) SyncState24(ctx context.Context,
	nowSec int64) (SyncState24, error) {
	if err := s.checkPool24(); err != nil {
		return SyncState24{}, err
	}
	out := SyncState24{
		IntervalSeconds: 3600,
		NextRunAt:       (nowSec/3600+1)*3600 + 300,
		Runs:            []SyncRunLoose24{},
	}
	if nowSec < 0 {
		// Math.floor(now/3600) JS untuk negatif.
		out.NextRunAt = ((nowSec-3599)/3600+1)*3600 + 300
	}
	var runningStart time.Time
	err := s.pool.QueryRow(ctx, `SELECT started_at
		FROM billing_sync_runs WHERE status='running' LIMIT 1`).
		Scan(&runningStart)
	switch {
	case err == nil:
		out.Running = &wire.BillingRunning{StartedAt: runningStart.Unix()}
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return SyncState24{}, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, started_at,
		finished_at, status, error_message, invoices_total,
		matched_exact, matched_normalized, unmatched_unknown,
		unmatched_duplicate, unmatched_ambiguous,
		customers_without_invoice
		FROM billing_sync_runs WHERE finished_at IS NOT NULL
		ORDER BY finished_at DESC, id DESC LIMIT 24`)
	if err != nil {
		return SyncState24{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			run                    SyncRunLoose24
			startedAt              time.Time
			finishedAt             *time.Time
			errMsg                 *string
			inv, exact, norm       *int
			unk, dup, amb, without *int
		)
		if err := rows.Scan(&run.ID, &startedAt, &finishedAt,
			&run.Status, &errMsg, &inv, &exact, &norm, &unk,
			&dup, &amb, &without); err != nil {
			return SyncState24{}, err
		}
		run.StartedAt = startedAt.Unix()
		run.FinishedAt = run.StartedAt
		if finishedAt != nil {
			run.FinishedAt = finishedAt.Unix()
		}
		or0 := func(p *int) int {
			if p == nil {
				return 0
			}
			return *p
		}
		if run.Status == "success" {
			run.Result = &wire.BillingSyncResult{
				Invoices:       or0(inv),
				Matched:        or0(exact) + or0(norm),
				Unmatched:      or0(unk) + or0(dup) + or0(amb),
				WithoutInvoice: or0(without),
			}
		}
		if run.Status == "failed" {
			run.Error = errMsg
		}
		out.Runs = append(out.Runs, run)
	}
	return out, rows.Err()
}

// --- #5/#6 mismatches Map in-memory (Q2) ---

type MismatchRecord24 struct {
	MismatchKey string  `json:"mismatchKey"`
	Action      string  `json:"action"`
	Notes       *string `json:"notes,omitempty"`
	ResolvedBy  string  `json:"resolvedBy"`
	ResolvedAt  string  `json:"resolvedAt"`
}

func (s *Batch24Store) ListMismatches24() []MismatchRecord24 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []MismatchRecord24{}
	for _, k := range s.mismatchIx {
		out = append(out, s.mismatches[k])
	}
	return out
}

func (s *Batch24Store) GetMismatch24(key string) *MismatchRecord24 {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.mismatches[key]
	if !ok {
		return nil
	}
	return &rec
}

// SetMismatch24/DeleteMismatch24 untuk mutasi Batch 25
// kelak berbagi Map yang sama (belum ada rute batch ini);
// urutan sisip pertama persis Map JS.
func (s *Batch24Store) SetMismatch24(rec MismatchRecord24) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mismatches == nil {
		s.mismatches = map[string]MismatchRecord24{}
	}
	if _, ok := s.mismatches[rec.MismatchKey]; !ok {
		s.mismatchIx = append(s.mismatchIx, rec.MismatchKey)
	}
	s.mismatches[rec.MismatchKey] = rec
}

func (s *Batch24Store) DeleteMismatch24(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mismatches[key]; !ok {
		return false
	}
	delete(s.mismatches, key)
	for i, k := range s.mismatchIx {
		if k == key {
			s.mismatchIx = append(s.mismatchIx[:i], s.mismatchIx[i+1:]...)
			break
		}
	}
	return true
}

// --- #8 logs + #7 tab DB ---

type SyncLog24 struct {
	ID             string  `json:"id"`
	Status         string  `json:"status"`
	CustomersCount int     `json:"customersCount"`
	InvoicesCount  int     `json:"invoicesCount"`
	PaymentsCount  int     `json:"paymentsCount"`
	ErrorMessage   *string `json:"errorMessage"`
	StartedAt      string  `json:"startedAt"`
	CompletedAt    *string `json:"completedAt"`
}

const syncLogCols24 = `id::text, status, customers_count,
	invoices_count, payments_count, error_message,
	started_at, completed_at`

func scanSyncLog24(rows pgx.Rows) (SyncLog24, error) {
	var (
		l         SyncLog24
		started   time.Time
		completed *time.Time
	)
	err := rows.Scan(&l.ID, &l.Status, &l.CustomersCount,
		&l.InvoicesCount, &l.PaymentsCount, &l.ErrorMessage,
		&started, &completed)
	l.StartedAt = iso24(started)
	l.CompletedAt = isoPtr24(completed)
	return l, err
}

func (s *Batch24Store) RunsnetLogs24(ctx context.Context) ([]SyncLog24, error) {
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+syncLogCols24+`
		FROM runsnet_sync_logs ORDER BY started_at DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SyncLog24{}
	for rows.Next() {
		l, err := scanSyncLog24(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type RunsnetCustomer24 struct {
	ID             string  `json:"id"`
	CustID         string  `json:"custId"`
	Name           string  `json:"name"`
	ServiceProfile *string `json:"serviceProfile"`
	Type           *string `json:"type"`
	SpkDate        *string `json:"spkDate"`
	ActiveDate     *string `json:"activeDate"`
	ExpiredDate    *string `json:"expiredDate"`
	Connectivity   *string `json:"connectivity"`
	Status         string  `json:"status"`
	RawJSON        *string `json:"rawJson"`
	IPAddress      *string `json:"ipAddress"`
	MacAddress     *string `json:"macAddress"`
	IPSyncedAt     *string `json:"ipSyncedAt"`
	SyncedAt       string  `json:"syncedAt"`
}

// Kolom publik persis legacy: semua kecuali phone (Q9
// rawJson/IP/MAC ikut keluar).
const runsnetCustomerCols24 = `id::text, cust_id, name,
	service_profile, type, spk_date, active_date,
	expired_date, connectivity, status, raw_json,
	ip_address, mac_address, ip_synced_at, synced_at`

func scanRunsnetCustomer24(rows pgx.Rows) (RunsnetCustomer24, error) {
	var (
		c        RunsnetCustomer24
		ipSynced *time.Time
		synced   time.Time
	)
	err := rows.Scan(&c.ID, &c.CustID, &c.Name, &c.ServiceProfile,
		&c.Type, &c.SpkDate, &c.ActiveDate, &c.ExpiredDate,
		&c.Connectivity, &c.Status, &c.RawJSON, &c.IPAddress,
		&c.MacAddress, &ipSynced, &synced)
	c.IPSyncedAt = isoPtr24(ipSynced)
	c.SyncedAt = iso24(synced)
	return c, err
}

type RunsnetInvoice24 struct {
	ID              string  `json:"id"`
	InvoiceCode     string  `json:"invoiceCode"`
	CustID          string  `json:"custId"`
	CustName        string  `json:"custName"`
	Periode         *string `json:"periode"`
	DueDate         *string `json:"dueDate"`
	Amount          Money24 `json:"amount"`
	RemainingAmount Money24 `json:"remainingAmount"`
	Agent           *string `json:"agent"`
	Status          string  `json:"status"`
	FileURL         *string `json:"fileUrl"`
	SyncedAt        string  `json:"syncedAt"`
}

const runsnetInvoiceCols24 = `id::text, invoice_code, cust_id,
	cust_name, periode, due_date, amount::text,
	remaining_amount::text, agent, status, file_url, synced_at`

func scanRunsnetInvoice24(rows pgx.Rows) (RunsnetInvoice24, error) {
	var (
		inv    RunsnetInvoice24
		amount string
		remain string
		synced time.Time
	)
	err := rows.Scan(&inv.ID, &inv.InvoiceCode, &inv.CustID,
		&inv.CustName, &inv.Periode, &inv.DueDate, &amount,
		&remain, &inv.Agent, &inv.Status, &inv.FileURL, &synced)
	inv.Amount = normalizeMoney24(amount)
	inv.RemainingAmount = normalizeMoney24(remain)
	inv.SyncedAt = iso24(synced)
	return inv, err
}

type RunsnetPayment24 struct {
	ID          string  `json:"id"`
	PaymentCode string  `json:"paymentCode"`
	InvoiceCode *string `json:"invoiceCode"`
	CustID      string  `json:"custId"`
	CustName    string  `json:"custName"`
	Periode     *string `json:"periode"`
	PayDate     *string `json:"payDate"`
	Amount      Money24 `json:"amount"`
	Method      *string `json:"method"`
	Agent       *string `json:"agent"`
	Operator    *string `json:"operator"`
	SyncedAt    string  `json:"syncedAt"`
}

const runsnetPaymentCols24 = `id::text, payment_code,
	invoice_code, cust_id, cust_name, periode, pay_date,
	amount::text, method, agent, operator, synced_at`

func scanRunsnetPayment24(rows pgx.Rows) (RunsnetPayment24, error) {
	var (
		p      RunsnetPayment24
		amount string
		synced time.Time
	)
	err := rows.Scan(&p.ID, &p.PaymentCode, &p.InvoiceCode,
		&p.CustID, &p.CustName, &p.Periode, &p.PayDate,
		&amount, &p.Method, &p.Agent, &p.Operator, &synced)
	p.Amount = normalizeMoney24(amount)
	p.SyncedAt = iso24(synced)
	return p, err
}

type RunsnetOverview24 struct {
	AvailablePeriods []string `json:"availablePeriods"`
	SelectedPeriod   string   `json:"selectedPeriod"`
	Customers        struct {
		Total  int `json:"total"`
		Active int `json:"active"`
		Isolir int `json:"isolir"`
	} `json:"customers"`
	Invoices struct {
		Total        int     `json:"total"`
		TotalAmount  float64 `json:"totalAmount"`
		UnpaidAmount float64 `json:"unpaidAmount"`
		UnpaidCount  int     `json:"unpaidCount"`
		PaidCount    int     `json:"paidCount"`
	} `json:"invoices"`
	Payments struct {
		Total     int     `json:"total"`
		TotalPaid float64 `json:"totalPaid"`
	} `json:"payments"`
	DelinquentCustomersCount int        `json:"delinquentCustomersCount"`
	LastSync                 *SyncLog24 `json:"lastSync"`
}

// periodeFilter24: "" / "all" = tanpa filter; selain itu
// pola LIKE periode||'%' (%/_ pemanggil wildcard persis
// legacy Q6).
func periodeArg24(periode string) (string, bool) {
	if periode == "" || periode == "all" {
		return "", false
	}
	return periode + "%", true
}

func (s *Batch24Store) RunsnetOverview24(ctx context.Context,
	periode string) (RunsnetOverview24, error) {
	var out RunsnetOverview24
	out.AvailablePeriods = []string{}
	out.SelectedPeriod = "all"
	if err := s.checkPool24(); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT
		substring(periode,1,7) FROM runsnet_invoices
		WHERE periode IS NOT NULL AND length(periode) >= 7
		ORDER BY substring(periode,1,7) DESC`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p *string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return out, err
		}
		if p != nil && *p != "" {
			out.AvailablePeriods = append(out.AvailablePeriods, *p)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	pattern, filtered := periodeArg24(periode)
	if filtered {
		out.SelectedPeriod = periode
	}
	one := func(sql string, args ...any) pgx.Row {
		return s.pool.QueryRow(ctx, sql, args...)
	}
	if err := one(`SELECT count(*)::int FROM runsnet_customers`).
		Scan(&out.Customers.Total); err != nil {
		return out, err
	}
	if err := one(`SELECT count(*)::int FROM runsnet_customers
		WHERE status='Active'`).Scan(&out.Customers.Active); err != nil {
		return out, err
	}
	if err := one(`SELECT count(*)::int FROM runsnet_customers
		WHERE status='Isolir'`).Scan(&out.Customers.Isolir); err != nil {
		return out, err
	}
	invWhere, payWhere := "1=1", "1=1"
	var invArgs, payArgs []any
	if filtered {
		invWhere, invArgs = "periode LIKE $1", []any{pattern}
		payWhere, payArgs = "pay_date LIKE $1", []any{pattern}
	}
	if err := one(`SELECT count(*)::int,
		coalesce(sum(amount),0)::float,
		coalesce(sum(remaining_amount),0)::float,
		count(*) FILTER (WHERE remaining_amount > 0)::int,
		count(*) FILTER (WHERE remaining_amount <= 0)::int
		FROM runsnet_invoices WHERE `+invWhere, invArgs...).Scan(
		&out.Invoices.Total, &out.Invoices.TotalAmount,
		&out.Invoices.UnpaidAmount, &out.Invoices.UnpaidCount,
		&out.Invoices.PaidCount); err != nil {
		return out, err
	}
	if err := one(`SELECT count(*)::int,
		coalesce(sum(amount),0)::float
		FROM runsnet_payments WHERE `+payWhere, payArgs...).Scan(
		&out.Payments.Total, &out.Payments.TotalPaid); err != nil {
		return out, err
	}
	delWhere := "remaining_amount > 0"
	if filtered {
		delWhere += " AND periode LIKE $1"
	}
	if err := one(`SELECT count(DISTINCT cust_id)::int
		FROM runsnet_invoices WHERE `+delWhere, invArgs...).
		Scan(&out.DelinquentCustomersCount); err != nil {
		return out, err
	}
	logRows, err := s.pool.Query(ctx, `SELECT `+syncLogCols24+`
		FROM runsnet_sync_logs ORDER BY started_at DESC LIMIT 1`)
	if err != nil {
		return out, err
	}
	defer logRows.Close()
	if logRows.Next() {
		l, err := scanSyncLog24(logRows)
		if err != nil {
			return out, err
		}
		out.LastSync = &l
	}
	return out, logRows.Err()
}

func (s *Batch24Store) RunsnetCustomers24(ctx context.Context,
	limit, offset int, status string) ([]RunsnetCustomer24, error) {
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	sql := `SELECT ` + runsnetCustomerCols24 + ` FROM runsnet_customers`
	args := []any{}
	if status != "" && status != "all" {
		sql += ` WHERE status=$1`
		args = append(args, status)
	}
	sql += fmt.Sprintf(` ORDER BY synced_at DESC LIMIT $%d OFFSET $%d`,
		len(args)+1, len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunsnetCustomer24{}
	for rows.Next() {
		c, err := scanRunsnetCustomer24(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Batch24Store) RunsnetInvoices24(ctx context.Context,
	limit, offset int, periode, status string) ([]RunsnetInvoice24, error) {
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	where := []string{"1=1"}
	args := []any{}
	if pattern, ok := periodeArg24(periode); ok {
		args = append(args, pattern)
		where = append(where, fmt.Sprintf("periode LIKE $%d", len(args)))
	}
	if status == "unpaid" {
		where = append(where, "remaining_amount > 0")
	} else if status == "paid" {
		where = append(where, "remaining_amount <= 0")
	}
	sql := `SELECT ` + runsnetInvoiceCols24 + ` FROM runsnet_invoices
		WHERE ` + strings.Join(where, " AND ") +
		fmt.Sprintf(` ORDER BY periode DESC, invoice_code DESC
		LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunsnetInvoice24{}
	for rows.Next() {
		inv, err := scanRunsnetInvoice24(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Batch24Store) RunsnetPayments24(ctx context.Context,
	limit, offset int, periode string) ([]RunsnetPayment24, error) {
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	where := "1=1"
	args := []any{}
	if pattern, ok := periodeArg24(periode); ok {
		args = append(args, pattern)
		where = "pay_date LIKE $1"
	}
	sql := `SELECT ` + runsnetPaymentCols24 + ` FROM runsnet_payments
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY pay_date DESC, payment_code DESC
		LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunsnetPayment24{}
	for rows.Next() {
		p, err := scanRunsnetPayment24(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type DelinquentInvoice24 struct {
	InvoiceCode     string  `json:"invoiceCode"`
	Periode         *string `json:"periode"`
	DueDate         *string `json:"dueDate"`
	Amount          Money24 `json:"amount"`
	RemainingAmount Money24 `json:"remainingAmount"`
}

type Delinquent24 struct {
	CustID         string                `json:"custId"`
	CustName       string                `json:"custName"`
	ServiceProfile *string               `json:"serviceProfile"`
	Status         string                `json:"status"`
	Connectivity   *string               `json:"connectivity"`
	UnpaidCount    int                   `json:"unpaidCount"`
	TotalDebt      float64               `json:"totalDebt"`
	OldestDueDate  *string               `json:"oldestDueDate"`
	Invoices       []DelinquentInvoice24 `json:"invoices"`
}

func (s *Batch24Store) RunsnetDelinquent24(ctx context.Context,
	periode string) ([]Delinquent24, error) {
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	filter := ""
	args := []any{}
	if pattern, ok := periodeArg24(periode); ok {
		filter = " AND i.periode LIKE $1"
		args = append(args, pattern)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT i.cust_id, i.cust_name, c.service_profile,
			coalesce(c.status,'Unknown'), c.connectivity,
			count(i.id)::int, sum(i.remaining_amount)::float,
			min(i.due_date),
			json_agg(json_build_object(
				'invoiceCode', i.invoice_code,
				'periode', i.periode,
				'dueDate', i.due_date,
				'amount', i.amount::text,
				'remainingAmount', i.remaining_amount::text
			) ORDER BY i.due_date ASC)
		FROM runsnet_invoices i
		LEFT JOIN runsnet_customers c ON c.cust_id = i.cust_id
		WHERE i.remaining_amount > 0`+filter+`
		GROUP BY i.cust_id, i.cust_name, c.service_profile,
			c.status, c.connectivity
		ORDER BY sum(i.remaining_amount)::float DESC,
			count(i.id)::int DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delinquent24{}
	for rows.Next() {
		var (
			d       Delinquent24
			rawJSON []byte
		)
		if err := rows.Scan(&d.CustID, &d.CustName,
			&d.ServiceProfile, &d.Status, &d.Connectivity,
			&d.UnpaidCount, &d.TotalDebt, &d.OldestDueDate,
			&rawJSON); err != nil {
			return nil, err
		}
		var raw []struct {
			InvoiceCode     string  `json:"invoiceCode"`
			Periode         *string `json:"periode"`
			DueDate         *string `json:"dueDate"`
			Amount          string  `json:"amount"`
			RemainingAmount string  `json:"remainingAmount"`
		}
		if err := json.Unmarshal(rawJSON, &raw); err != nil {
			return nil, err
		}
		d.Invoices = []DelinquentInvoice24{}
		for _, r := range raw {
			d.Invoices = append(d.Invoices, DelinquentInvoice24{
				InvoiceCode: r.InvoiceCode, Periode: r.Periode,
				DueDate:         r.DueDate,
				Amount:          normalizeMoney24(r.Amount),
				RemainingAmount: normalizeMoney24(r.RemainingAmount),
			})
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type RunsnetDetail24 struct {
	Customer *RunsnetCustomer24 `json:"customer"`
	Invoices []RunsnetInvoice24 `json:"invoices"`
	Payments []RunsnetPayment24 `json:"payments"`
}

func (s *Batch24Store) RunsnetDetail24(ctx context.Context,
	custID string) (RunsnetDetail24, error) {
	out := RunsnetDetail24{
		Invoices: []RunsnetInvoice24{},
		Payments: []RunsnetPayment24{},
	}
	if err := s.checkPool24(); err != nil {
		return out, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+runsnetCustomerCols24+`
		FROM runsnet_customers WHERE cust_id=$1`, custID)
	if err != nil {
		return out, err
	}
	if rows.Next() {
		c, err := scanRunsnetCustomer24(rows)
		rows.Close()
		if err != nil {
			return out, err
		}
		out.Customer = &c
	} else {
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	invRows, err := s.pool.Query(ctx, `SELECT `+runsnetInvoiceCols24+`
		FROM runsnet_invoices WHERE cust_id=$1
		ORDER BY periode DESC`, custID)
	if err != nil {
		return out, err
	}
	defer invRows.Close()
	for invRows.Next() {
		inv, err := scanRunsnetInvoice24(invRows)
		if err != nil {
			return out, err
		}
		out.Invoices = append(out.Invoices, inv)
	}
	if err := invRows.Err(); err != nil {
		return out, err
	}
	payRows, err := s.pool.Query(ctx, `SELECT `+runsnetPaymentCols24+`
		FROM runsnet_payments WHERE cust_id=$1
		ORDER BY pay_date DESC`, custID)
	if err != nil {
		return out, err
	}
	defer payRows.Close()
	for payRows.Next() {
		p, err := scanRunsnetPayment24(payRows)
		if err != nil {
			return out, err
		}
		out.Payments = append(out.Payments, p)
	}
	return out, payRows.Err()
}

// --- #9 settings (tanpa kata sandi, tanpa fallback) ---

type RunsnetSettings24 struct {
	Source      string  `json:"source"`
	URL         string  `json:"url"`
	Username    string  `json:"username"`
	Target      string  `json:"target"`
	HasPassword bool    `json:"hasPassword"`
	UpdatedAt   *string `json:"updatedAt"`
}

func (s *Batch24Store) RunsnetSettings24(ctx context.Context) (RunsnetSettings24, error) {
	if err := s.checkPool24(); err != nil {
		return RunsnetSettings24{}, err
	}
	var (
		rowURL, username string
		target           *string
		updatedAt        time.Time
	)
	// Hanya kolom tampil yang dibaca; password_enc/cookies/
	// csrf tidak pernah dipilih keluar store.
	err := s.pool.QueryRow(ctx, `SELECT url, username, target,
		updated_at FROM billing_credentials
		WHERE is_active = true ORDER BY updated_at DESC LIMIT 1`).
		Scan(&rowURL, &username, &target, &updatedAt)
	switch {
	case err == nil:
		t := ""
		if target != nil {
			t = *target
		}
		return RunsnetSettings24{
			Source: "database", URL: rowURL, Username: username,
			Target: t, HasPassword: true,
			UpdatedAt: isoPtr24(&updatedAt),
		}, nil
	case errors.Is(err, pgx.ErrNoRows):
		env := s.pull.runsnetEnv
		u := strings.TrimRight(env.URL, "/")
		if u == "" {
			u = runsnetDefaultURL
		}
		return RunsnetSettings24{
			Source: "env", URL: u, Username: env.Username,
			Target: env.Target, HasPassword: env.Password != "",
			UpdatedAt: nil,
		}, nil
	default:
		return RunsnetSettings24{}, err
	}
}

// --- #4 invoice-wa log + antrian (baca saja, nol kirim) ---

type InvoiceWASent24 struct {
	InvoiceCode string   `json:"invoiceCode"`
	Kind        string   `json:"kind"`
	Phone       string   `json:"phone"`
	SentAt      string   `json:"sentAt"`
	CustName    *string  `json:"custName"`
	Amount      *Money24 `json:"amount"`
}

type InvoiceWAPending24 struct {
	InvoiceCode string `json:"invoiceCode"`
	Kind        string `json:"kind"`
	Phone       string `json:"phone"`
}

type InvoiceWA24 struct {
	Sent    []InvoiceWASent24    `json:"sent"`
	Pending []InvoiceWAPending24 `json:"pending"`
}

const wibOffset24 = 7 * time.Hour

func wibDate24(now time.Time, addDays int) string {
	return now.Add(wibOffset24).
		AddDate(0, 0, addDays).UTC().Format("2006-01-02")
}

var isoDatePrefix24 = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

func day24(v *string) (string, bool) {
	if v == nil || !isoDatePrefix24.MatchString(*v) {
		return "", false
	}
	return (*v)[:10], true
}

func ymd24(y, m, d int) string {
	// JS Date.UTC(y, m, min(d,last)): m 0-index boleh
	// meluber tahun; Go Month 1-index.
	last := time.Date(y, time.Month(m+2), 0, 0, 0, 0, 0,
		time.UTC).Day()
	if d > last {
		d = last
	}
	return time.Date(y, time.Month(m+1), d, 0, 0, 0, 0,
		time.UTC).Format("2006-01-02")
}

// billingCycle24 persis billingCycle lib/bot/invoice.ts.
func billingCycle24(activeDate, periode *string) (due, start string, ok bool) {
	a, aok := day24(activeDate)
	p, pok := day24(periode)
	if !aok || !pok {
		return "", "", false
	}
	d, _ := strconv.Atoi(a[8:10])
	ay, _ := strconv.Atoi(a[0:4])
	am, _ := strconv.Atoi(a[5:7])
	am--
	py, _ := strconv.Atoi(p[0:4])
	pm, _ := strconv.Atoi(p[5:7])
	n := (py-ay)*12 + pm - 1 - am
	if n < 1 {
		n = 1
	}
	return ymd24(ay, am+n, d), ymd24(ay, am+n-1, d), true
}

var phoneStrip24 = regexp.MustCompile(`[\s().-]`)
var phoneDigits24 = regexp.MustCompile(`^\+?\d+$`)
var phoneValid24 = regexp.MustCompile(`^628\d{7,11}$`)

// normalizePhone24 persis normalizePhone dashboard/whatsapp.
func normalizePhone24(phone string) string {
	digits := phoneStrip24.ReplaceAllString(
		fase1.JSTrim(phone), "")
	if !phoneDigits24.MatchString(digits) {
		return ""
	}
	d := strings.TrimPrefix(digits, "+")
	var out string
	switch {
	case strings.HasPrefix(d, "62"):
		out = d
	case strings.HasPrefix(d, "08"):
		out = "62" + d[1:]
	default:
		return ""
	}
	if !phoneValid24.MatchString(out) {
		return ""
	}
	return out
}

type noticeInvoice24 struct {
	code           string
	custID         string
	periode        *string
	dueDate        *string
	remainingCents int64
	status         string
	customerStatus *string
	payDate        *string
	phones         []string
}

var activeIsolir24 = regexp.MustCompile(`(?i)^(active|isolir)$`)

// noticeKind24 persis noticeKind: paid payDate hari ini
// s.d. 2 hari lalu; reminder jatuh tempo hari ini s.d.
// H+3, remaining>0, status active|isolir.
func noticeKind24(inv noticeInvoice24, now time.Time) string {
	today := wibDate24(now, 0)
	if inv.status == "paid" {
		paid, ok := day24(inv.payDate)
		if ok && paid >= wibDate24(now, -2) && paid <= today {
			return "paid"
		}
		return ""
	}
	due, ok := day24(inv.dueDate)
	custStatus := ""
	if inv.customerStatus != nil {
		custStatus = *inv.customerStatus
	}
	if !ok || inv.remainingCents <= 0 ||
		!activeIsolir24.MatchString(custStatus) {
		return ""
	}
	if due >= today && due <= wibDate24(now, 3) {
		return "reminder"
	}
	return ""
}

func (s *Batch24Store) InvoiceWA24(ctx context.Context,
	now time.Time) (InvoiceWA24, error) {
	out := InvoiceWA24{
		Sent: []InvoiceWASent24{}, Pending: []InvoiceWAPending24{},
	}
	if err := s.checkPool24(); err != nil {
		return out, err
	}
	// sent: maks 200 sent_at DESC, phone penuh (UI masking).
	sentRows, err := s.pool.Query(ctx, `
		SELECT n.invoice_code, n.kind, n.phone, n.sent_at,
			i.cust_name, i.amount::text
		FROM bot_invoice_notices n
		LEFT JOIN runsnet_invoices i
			ON i.invoice_code = n.invoice_code
		ORDER BY n.sent_at DESC LIMIT 200`)
	if err != nil {
		return out, err
	}
	for sentRows.Next() {
		var (
			rec    InvoiceWASent24
			sentAt time.Time
			amount *string
		)
		if err := sentRows.Scan(&rec.InvoiceCode, &rec.Kind,
			&rec.Phone, &sentAt, &rec.CustName, &amount); err != nil {
			sentRows.Close()
			return out, err
		}
		rec.SentAt = iso24(sentAt)
		if amount != nil {
			m := normalizeMoney24(*amount)
			rec.Amount = &m
		}
		out.Sent = append(out.Sent, rec)
	}
	sentRows.Close()
	if err := sentRows.Err(); err != nil {
		return out, err
	}
	pending, err := s.pendingInvoiceWA24(ctx, now)
	if err != nil {
		return out, err
	}
	out.Pending = pending
	return out, nil
}

func (s *Batch24Store) pendingInvoiceWA24(ctx context.Context,
	now time.Time) ([]InvoiceWAPending24, error) {
	pending := []InvoiceWAPending24{}
	// Bukti transfer terverifikasi dikeluarkan.
	proved := map[string]bool{}
	claimRows, err := s.pool.Query(ctx, `SELECT invoice_codes
		FROM bot_payment_claims WHERE status='verified'`)
	if err != nil {
		return nil, err
	}
	for claimRows.Next() {
		var raw []byte
		if err := claimRows.Scan(&raw); err != nil {
			claimRows.Close()
			return nil, err
		}
		var codes []string
		if err := json.Unmarshal(raw, &codes); err == nil {
			for _, c := range codes {
				proved[c] = true
			}
		}
	}
	claimRows.Close()
	if err := claimRows.Err(); err != nil {
		return nil, err
	}
	// Kandidat loadInvoices: belum paid periode >=45 hari
	// lalu, atau paid dengan payment pay_date >=2 hari lalu.
	rows, err := s.pool.Query(ctx, `
		SELECT i.invoice_code, i.cust_id, i.periode, i.due_date,
			i.remaining_amount::text, i.status,
			c.status, c.active_date, c.phone
		FROM runsnet_invoices i
		LEFT JOIN runsnet_customers c ON c.cust_id = i.cust_id
		WHERE (i.status <> 'paid' AND i.periode >= $1)
			OR (i.status = 'paid' AND i.invoice_code IN (
				SELECT invoice_code FROM runsnet_payments
				WHERE pay_date >= $2))`,
		wibDate24(now, -45), wibDate24(now, -2))
	if err != nil {
		return nil, err
	}
	type cand struct {
		inv          noticeInvoice24
		activeDate   *string
		runsnetPhone *string
	}
	var cands []cand
	custIDs := map[string]bool{}
	var codes []string
	for rows.Next() {
		var (
			c       cand
			remain  string
			periode *string
			due     *string
		)
		if err := rows.Scan(&c.inv.code, &c.inv.custID, &periode,
			&due, &remain, &c.inv.status, &c.inv.customerStatus,
			&c.activeDate, &c.runsnetPhone); err != nil {
			rows.Close()
			return nil, err
		}
		c.inv.periode, c.inv.dueDate = periode, due
		c.inv.remainingCents = cents24(normalizeMoney24(remain))
		if proved[c.inv.code] {
			continue
		}
		cands = append(cands, c)
		custIDs[strings.ToLower(c.inv.custID)] = true
		codes = append(codes, c.inv.code)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return pending, nil
	}
	// Nomor bot_phones: PPPoE sebelum @ = cust_id RunsNet
	// case-insensitive.
	linked := map[string][]string{}
	idList := make([]string, 0, len(custIDs))
	for id := range custIDs {
		idList = append(idList, id)
	}
	linkRows, err := s.pool.Query(ctx, `
		SELECT lower(split_part(cu.pppoe_username,'@',1)), bp.phone
		FROM bot_phones bp
		INNER JOIN customers cu ON cu.id = bp.customer_id
		WHERE lower(split_part(cu.pppoe_username,'@',1)) = ANY($1)`,
		idList)
	if err != nil {
		return nil, err
	}
	for linkRows.Next() {
		var id, phone string
		if err := linkRows.Scan(&id, &phone); err != nil {
			linkRows.Close()
			return nil, err
		}
		linked[id] = append(linked[id], phone)
	}
	linkRows.Close()
	if err := linkRows.Err(); err != nil {
		return nil, err
	}
	// Payment terbaru per invoice (pay_date DESC, pertama).
	latestPay := map[string]*string{}
	payRows, err := s.pool.Query(ctx, `
		SELECT invoice_code, pay_date FROM runsnet_payments
		WHERE invoice_code = ANY($1) ORDER BY pay_date DESC`, codes)
	if err != nil {
		return nil, err
	}
	for payRows.Next() {
		var code string
		var payDate *string
		if err := payRows.Scan(&code, &payDate); err != nil {
			payRows.Close()
			return nil, err
		}
		if _, ok := latestPay[code]; !ok {
			latestPay[code] = payDate
		}
	}
	payRows.Close()
	if err := payRows.Err(); err != nil {
		return nil, err
	}
	invoices := make([]noticeInvoice24, 0, len(cands))
	for _, c := range cands {
		inv := c.inv
		if due, start, ok := billingCycle24(c.activeDate,
			inv.periode); ok {
			inv.periode, inv.dueDate = &start, &due
		}
		inv.payDate = latestPay[inv.code]
		phone := ""
		if c.runsnetPhone != nil {
			phone = *c.runsnetPhone
		}
		inv.phones = append([]string{phone},
			linked[strings.ToLower(inv.custID)]...)
		invoices = append(invoices, inv)
	}
	// Sudah terkirim dikeluarkan per invoice|kind|phone.
	sentKeys := map[string]bool{}
	sentRows, err := s.pool.Query(ctx, `
		SELECT invoice_code, kind, phone FROM bot_invoice_notices
		WHERE invoice_code = ANY($1)`, codes)
	if err != nil {
		return nil, err
	}
	for sentRows.Next() {
		var code, kind, phone string
		if err := sentRows.Scan(&code, &kind, &phone); err != nil {
			sentRows.Close()
			return nil, err
		}
		sentKeys[code+"|"+kind+"|"+phone] = true
	}
	sentRows.Close()
	if err := sentRows.Err(); err != nil {
		return nil, err
	}
	// payment_methods + bot_settings dibaca legacy untuk
	// caption/jam kirim; caption dibuang route, jam dipakai.
	var methodCount int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM payment_methods`).
		Scan(&methodCount); err != nil {
		return nil, err
	}
	_ = methodCount
	hours := [2]float64{8, 20}
	settingRows, err := s.pool.Query(ctx,
		`SELECT key, value FROM bot_settings`)
	if err != nil {
		return nil, err
	}
	for settingRows.Next() {
		var k, v string
		if err := settingRows.Scan(&k, &v); err != nil {
			settingRows.Close()
			return nil, err
		}
		if k == "send_hours" {
			parts := strings.Split(v, "-")
			if len(parts) == 2 {
				hours = [2]float64{jsNumberLoose24(parts[0]),
					jsNumberLoose24(parts[1])}
			}
		}
	}
	settingRows.Close()
	if err := settingRows.Err(); err != nil {
		return nil, err
	}
	// planNotices: di luar jam kirim WIB pending kosong.
	hour := float64(now.Add(wibOffset24).UTC().Hour())
	if hour < hours[0] || hour >= hours[1] {
		return pending, nil
	}
	for _, inv := range invoices {
		kind := noticeKind24(inv, now)
		if kind == "" {
			continue
		}
		seen := map[string]bool{}
		for _, rawPhone := range inv.phones {
			phone := normalizePhone24(rawPhone)
			if phone == "" || seen[phone] {
				continue
			}
			seen[phone] = true
			if sentKeys[inv.code+"|"+kind+"|"+phone] {
				continue
			}
			pending = append(pending, InvoiceWAPending24{
				InvoiceCode: inv.code, Kind: kind, Phone: phone,
			})
		}
	}
	return pending, nil
}

// jsNumberLoose24 Number() JS untuk send_hours persis
// fase1.JSNumberString: kosong 0, hex/biner/oktal tanpa
// tanda (0x8=8), Infinity, rusak NaN (perbandingan jam
// selalu false persis JS). ParseFloat saja menolak
// 0x8 sehingga send_hours "0x8-20" menyimpang legacy.
func jsNumberLoose24(s string) float64 {
	return fase1.JSNumberString(s)
}

// --- #7 tab customer-live (login keluar, nyala terakhir) ---

type RunsnetLive24 struct {
	IPAddress     *string `json:"ipAddress"`
	MacAddress    *string `json:"macAddress"`
	LastLogin     *string `json:"lastLogin"`
	LastLogout    *string `json:"lastLogout"`
	SessionTime   *string `json:"sessionTime"`
	StatusLayanan *string `json:"statusLayanan"`
	UploadUsage   *string `json:"uploadUsage"`
	DownloadUsage *string `json:"downloadUsage"`
}

var ErrInvalidCustID24 = errors.New("ID pelanggan tidak valid.")

// ErrLiveUpstream24 membungkus galat config/login RunsNet
// (P2-6): hanya pesan allowlist persis di bawah yang
// boleh sampai ke pemanggil sesi-saja. Error query DB
// billing_credentials, dekripsi, ctx, dan galat lain
// dari resolve/login dipetakan ke pesan generik yang
// sama dengan error runsnet lain; teks aslinya tidak
// masuk Error() maupun respons, hanya kelas cause yang
// boleh dicatat log handler (deviasi aman dari error
// mentah legacy Q6, bentuk {ok:false,error} tetap).
var ErrLiveUpstream24 = errors.New("runsnet live upstream")

const liveGenericMsg24 = "Something went wrong. Try again."

// liveSafeMsg24 allowlist persis pesan domain config/
// login legacy+Go tanpa URL/secret/rincian koneksi.
// Varian rfetch hanya dua kelas penyebab yang benar-
// benar dihasilkan rfetch Go; isi kurung bebas ditolak.
func liveSafeMsg24(msg string) (string, bool) {
	switch msg {
	case "konfigurasi RunsNet belum lengkap",
		"Gagal mendapatkan session login dari RunsNet",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(fetch failed). Periksa koneksi internet server.",
		"Tidak dapat menghubungi RunsNet setelah 3 percobaan " +
			"(TimeoutError). Periksa koneksi internet server.",
		liveGenericMsg24:
		return msg, true
	}
	return "", false
}

type liveUpstreamError24 struct {
	msg   string
	cause error
}

func (e *liveUpstreamError24) Error() string {
	return ErrLiveUpstream24.Error() + ": " + e.msg
}
func (e *liveUpstreamError24) Is(target error) bool {
	return target == ErrLiveUpstream24
}
func (e *liveUpstreamError24) Unwrap() error { return e.cause }

// wrapLive24 memetakan galat resolve/login ke pesan
// allowlist/generik; cause dipertahankan hanya untuk
// kelas error di log, bukan teksnya.
func wrapLive24(err error) error {
	msg, ok := liveSafeMsg24(err.Error())
	if !ok {
		msg = liveGenericMsg24
	}
	return &liveUpstreamError24{msg: msg, cause: err}
}

// LiveSafeMessage24 gerbang terakhir handler: ekstrak
// pesan live hanya bila persis allowlist, selain itu
// tidak aman (handler memakai pesan generik).
func LiveSafeMessage24(err error) (string, bool) {
	var liveErr *liveUpstreamError24
	if errors.As(err, &liveErr) {
		return liveSafeMsg24(liveErr.msg)
	}
	msg := strings.TrimPrefix(err.Error(),
		ErrLiveUpstream24.Error()+": ")
	if msg == err.Error() {
		return "", false
	}
	return liveSafeMsg24(msg)
}

var custIDRe24 = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

type liveSession24 struct {
	id  string
	url string
	at  time.Time
}

const liveSessionTTL24 = 10 * time.Minute

// acquireLive24 mengambil slot serialisasi live atau
// berhenti saat ctx batal/kedaluwarsa selagi antre
// (minor Dewi: mutex lama tidak sadar ctx). Ctx yang
// sudah batal ditolak sebelum antre agar deterministik.
func (s *Batch24Store) acquireLive24(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case s.liveSem <- struct{}{}:
		return func() { <-s.liveSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// RunsnetLive24 persis getRunsnetCustomerLive: regex
// custId (gagal throw), pelanggan tak dikenal = null
// tanpa menghubungi RunsNet, sesi cache 10 menit dibagi
// pemanggil, jawaban tanpa detail = login ulang sekali,
// gagal lain = null. Config DB/env Batch 7 tanpa
// fallback tertanam (Q4/Q8: dua proses login bergantian
// selama transisi bisa memutus sesi sinkron bersama).
func (s *Batch24Store) RunsnetLive24(ctx context.Context,
	custID string) (*RunsnetLive24, error) {
	if !custIDRe24.MatchString(custID) {
		return nil, ErrInvalidCustID24
	}
	if err := s.checkPool24(); err != nil {
		return nil, err
	}
	var known string
	err := s.pool.QueryRow(ctx, `SELECT cust_id
		FROM runsnet_customers WHERE cust_id=$1 LIMIT 1`,
		custID).Scan(&known)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	release, err := s.acquireLive24(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	for _, fresh := range []bool{false, true} {
		if fresh || s.liveSess == nil ||
			s.now24().Sub(s.liveSess.at) > liveSessionTTL24 {
			cfg, err := s.pull.resolveRunsnetConfig(ctx)
			if err != nil {
				return nil, wrapLive24(err)
			}
			id, err := s.pull.loginRunsnet(ctx, cfg)
			if err != nil {
				return nil, wrapLive24(err)
			}
			s.liveSess = &liveSession24{
				id: id, url: cfg.url, at: s.now24()}
		}
		live, expired := s.fetchLive24(ctx, s.liveSess, custID)
		if !expired {
			return live, nil
		}
	}
	return nil, nil
}

// fetchLive24: POST detail timeout 10 dtk tanpa retry;
// non-OK/gagal/JSON rusak = null; HTML tanpa ip address
// = expired (login ulang sekali oleh pemanggil).
func (s *Batch24Store) fetchLive24(ctx context.Context,
	sess *liveSession24, custID string) (*RunsnetLive24, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	target := sess.url +
		"/view/model/previewc/fungsi/pelanggan_detail.php?data1=" +
		url.QueryEscape(custID)
	req, err := http.NewRequestWithContext(reqCtx,
		http.MethodPost, target, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Cookie", "PHPSESSID="+sess.id)
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("User-Agent", runsnetUserAgent)
	client := s.LiveClient
	if client == nil {
		client = s.pull.pullHTTPClient()
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, runsnetPageCap))
	if err != nil {
		return nil, false
	}
	var payload struct {
		Data *struct {
			DataA *string `json:"data_a"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		payload.Data == nil || payload.Data.DataA == nil {
		return nil, true
	}
	html := *payload.Data.DataA
	if !strings.Contains(strings.ToLower(html), "ip address") {
		return nil, true
	}
	live := parseCustomerLive24(html)
	return &live, false
}

var (
	detailRowRe24 = regexp.MustCompile(
		`(?s)<(b|dt)>([^<]+)</(?:b|dt)>\s*(?:</div>\s*<div[^>]*>|<dd[^>]*>)(.*?)</(?:div|dd)>`)
	detailStatRe24 = regexp.MustCompile(
		`(?s)<span>([^<]+)</span>\s*<b>([^<]*)</b>`)
	liveBadgeRe24 = regexp.MustCompile(
		`pld-badge-soft[^>]*>(?:\s*<i[^>]*>\s*</i>)?\s*([^<]+)`)
	colonPrefix24 = regexp.MustCompile(`^:\s*`)
)

// detailFields24 persis detailFields lib/bot/invoice.ts:
// baris b/dt lalu statistik span/b.
func detailFields24(html string) [][2]string {
	out := [][2]string{}
	for _, m := range detailRowRe24.FindAllStringSubmatch(html, -1) {
		out = append(out, [2]string{fase1.JSTrim(m[2]), m[3]})
	}
	for _, m := range detailStatRe24.FindAllStringSubmatch(html, -1) {
		out = append(out, [2]string{fase1.JSTrim(m[1]), m[2]})
	}
	return out
}

// parseCustomerLive24 persis parseCustomerLive: hanya 8
// field teks/null; sandi PPPoE/NIK/kontak dibuang.
func parseCustomerLive24(html string) RunsnetLive24 {
	type field struct{ label, value string }
	fields := []field{}
	index := map[string]int{}
	for _, pair := range detailFields24(html) {
		v := stripHTML(pair[1])
		v = colonPrefix24.ReplaceAllString(v, "")
		if v == "" || v == "-" {
			continue
		}
		label := strings.ToLower(pair[0])
		if i, ok := index[label]; ok {
			fields[i].value = v
		} else {
			index[label] = len(fields)
			fields = append(fields, field{label, v})
		}
	}
	pick := func(test func(string) bool) *string {
		for _, f := range fields {
			if test(f.label) {
				v := f.value
				return &v
			}
		}
		return nil
	}
	var badge *string
	if m := liveBadgeRe24.FindStringSubmatch(html); m != nil {
		if v := fase1.JSTrim(m[1]); v != "" {
			badge = &v
		}
	}
	status := pick(func(l string) bool { return l == "status layanan" })
	if status == nil {
		status = badge
	}
	return RunsnetLive24{
		IPAddress: pick(func(l string) bool { return l == "ip address" }),
		MacAddress: pick(func(l string) bool {
			return l == "mac address"
		}),
		LastLogin: pick(func(l string) bool {
			return l == "last login" || l == "login terakhir"
		}),
		LastLogout: pick(func(l string) bool {
			return l == "last logout" || l == "logout terakhir"
		}),
		SessionTime: pick(func(l string) bool {
			return l == "session time" || l == "sesi aktif"
		}),
		StatusLayanan: status,
		UploadUsage: pick(func(l string) bool {
			return strings.Contains(l, "upload")
		}),
		DownloadUsage: pick(func(l string) bool {
			return strings.Contains(l, "download")
		}),
	}
}
