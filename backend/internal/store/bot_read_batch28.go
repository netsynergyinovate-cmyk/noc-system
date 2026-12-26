package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"noc-isp/backend/internal/fase1"
)

// Batch 28 bot baca/admin 14 GET Jalur A, flag mati:
// 6 grup Next GO_BOT_READ_BILLING (receipts, report)
// ->101, GO_BOT_READ_ADMIN (chats, search, recipients,
// phones, candidates, sessions) ->95, GO_BOT_READ_QUEUE
// (outbox, outbox/stats, notices) ->92,
// GO_BOT_READ_REMINDER (reminder) ->91,
// GO_BOT_READ_SETTINGS (settings) ->90,
// GO_BOT_INVOICE_IMAGE (image) ->89 terakhir; sisa
// 103->89/370 bila semua menyala. Hanya literal "1"
// app-saja, backend tidak membaca flag. Nol tulis 14/14
// persis legacy: notices/outbox antrean tarik tanpa
// klaim/tanda (poll ganda = pending sama, Q3), audit
// nol (Q8), mutasi file campuran Batch 29 tetap legacy.
// Guard per endpoint cpe:manage vs billing:manage
// persis (Q5), api-key read boleh GET. PII massal
// tanpa limit candidates/recipients/sessions persis
// (Q4). BETTER_AUTH_SECRET backend whitelist kosong
// compose (nilai tidak disalin; Q2 nilai efektif
// app=backend sama, ori beda backup, kosong = token
// kunci kosong persis legacy). PNG Go varian belum
// lunas + tabel cara bayar + tinggi dinamis setara
// visual invoice-image.tsx, byte beda Satori (Q1:
// font bitmap, logo teks brand, cap/watermark tidak
// miring, mask QR bisa beda isi sama).

type Batch28Store struct {
	base *Batch26Store
	// Now jam baca (notices/chats/stats/report/sessions);
	// kosong = jam Batch26Store.
	Now func() time.Time
	// ImageRender fake tes gagal render; kosong =
	// renderInvoicePNG28 stdlib.
	ImageRender func(inv invoice28, brand string,
		methods []PaymentMethod26, verifyURL string) ([]byte, error)
}

func NewBatch28Store(base *Batch26Store) *Batch28Store {
	return &Batch28Store{base: base}
}

func (s *Batch28Store) Base26() *Batch26Store { return s.base }

func (s *Batch28Store) checkPool28() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool26()
}

func (s *Batch28Store) pool28() interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
} {
	return s.base.base.base.pool
}

func (s *Batch28Store) now28() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return s.base.now26()
}

// --- settings (#14) + fondasi brand/jam ---

type BotSettings28 struct {
	Brand     string      `json:"brand"`
	SendHours [2]*float64 `json:"sendHours"`
}

// settingsRaw28 persis getBotSettingsAny: baris
// tersimpan menang (brand "" tersimpan menang atas
// env), send_hours tepat 2 segmen Number() JS (rusak
// NaN/Infinity -> null JSON), selain itu [8,20].
func (s *Batch28Store) settingsRaw28(ctx context.Context) (string, [2]float64, error) {
	rows, err := s.pool28().Query(ctx,
		`SELECT key, value FROM bot_settings`)
	if err != nil {
		return "", [2]float64{}, err
	}
	defer rows.Close()
	var brand *string
	hours := [2]float64{8, 20}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return "", [2]float64{}, err
		}
		switch k {
		case "brand":
			if brand == nil {
				vv := v
				brand = &vv
			}
		case "send_hours":
			if parts := strings.Split(v, "-"); len(parts) == 2 {
				hours = [2]float64{
					fase1.JSNumberString(parts[0]),
					fase1.JSNumberString(parts[1])}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return "", [2]float64{}, err
	}
	if brand != nil {
		return *brand, hours, nil
	}
	// env bot-admin: trim saja (tanpa \n literal).
	return strings.TrimSpace(s.base.env26("BOT_BRAND")), hours, nil
}

func (s *Batch28Store) BotSettings28(ctx context.Context) (BotSettings28, error) {
	if err := s.checkPool28(); err != nil {
		return BotSettings28{}, err
	}
	brand, hours, err := s.settingsRaw28(ctx)
	if err != nil {
		return BotSettings28{}, err
	}
	out := BotSettings28{Brand: brand}
	for i, h := range hours {
		if !math.IsNaN(h) && !math.IsInf(h, 0) {
			hh := h
			out.SendHours[i] = &hh
		}
	}
	return out, nil
}

// --- fondasi invoice (#2/#3/#4) ---

type invoice28 struct {
	invoiceCode    string
	custID         string
	custName       string
	periode        *string
	periodEnd      *string
	dueDate        *string
	amountCents    int64
	remainingCents int64
	status         string
	customerStatus *string
	serviceProfile *string
	activeDate     *string
	runsnetPhone   *string
	payDate        *string
	payMethod      *string
	phones         []string
}

// loadInvoices28 persis loadInvoices: codes = invoice
// tertentu, kosong = kandidat (belum lunas periode
// >=45 hari lalu ATAU lunas pembayaran >=2 hari lalu),
// join runsnet_customers cust_id persis, tanpa ORDER
// BY (Q6), nomor bot lower(split_part) + pembayaran
// terbaru pay_date desc pertama, billingCycle menimpa
// periode/periodEnd/dueDate.
func (s *Batch28Store) loadInvoices28(ctx context.Context,
	now time.Time, codes []string) ([]invoice28, error) {
	pool := s.pool28()
	query := `SELECT i.invoice_code, i.cust_id, i.cust_name,
		i.periode, i.due_date, i.amount::text,
		i.remaining_amount::text, i.status, c.status,
		c.service_profile, c.active_date, c.phone
		FROM runsnet_invoices i
		LEFT JOIN runsnet_customers c ON c.cust_id = i.cust_id `
	var rows pgx.Rows
	var err error
	if codes != nil {
		rows, err = pool.Query(ctx, query+
			`WHERE i.invoice_code = ANY($1)`, codes)
	} else {
		rows, err = pool.Query(ctx, query+`WHERE
			(i.status <> 'paid' AND i.periode >= $1)
			OR (i.status = 'paid' AND i.invoice_code IN
				(SELECT invoice_code FROM runsnet_payments
				 WHERE pay_date >= $2))`,
			wibDate24(now, -45), wibDate24(now, -2))
	}
	if err != nil {
		return nil, err
	}
	var out []invoice28
	for rows.Next() {
		var inv invoice28
		var amount, remaining string
		if err := rows.Scan(&inv.invoiceCode, &inv.custID,
			&inv.custName, &inv.periode, &inv.dueDate,
			&amount, &remaining, &inv.status,
			&inv.customerStatus, &inv.serviceProfile,
			&inv.activeDate, &inv.runsnetPhone); err != nil {
			rows.Close()
			return nil, err
		}
		inv.amountCents = cents24(normalizeMoney24(amount))
		inv.remainingCents = cents24(normalizeMoney24(remaining))
		out = append(out, inv)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []invoice28{}, nil
	}
	custIDSet := map[string]bool{}
	var custIDs, invCodes []string
	for _, inv := range out {
		lower := strings.ToLower(inv.custID)
		if !custIDSet[lower] {
			custIDSet[lower] = true
			custIDs = append(custIDs, lower)
		}
		invCodes = append(invCodes, inv.invoiceCode)
	}
	linked := map[string][]string{}
	linkRows, err := pool.Query(ctx, `SELECT
		lower(split_part(cu.pppoe_username,'@',1)), bp.phone
		FROM bot_phones bp
		INNER JOIN customers cu ON cu.id = bp.customer_id
		WHERE lower(split_part(cu.pppoe_username,'@',1)) = ANY($1)`,
		custIDs)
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
	type pay struct{ date, method *string }
	latest := map[string]pay{}
	payRows, err := pool.Query(ctx, `SELECT invoice_code,
		pay_date, method FROM runsnet_payments
		WHERE invoice_code = ANY($1)
		ORDER BY pay_date DESC`, invCodes)
	if err != nil {
		return nil, err
	}
	for payRows.Next() {
		var code string
		var p pay
		if err := payRows.Scan(&code, &p.date, &p.method); err != nil {
			payRows.Close()
			return nil, err
		}
		if _, ok := latest[code]; !ok {
			latest[code] = p
		}
	}
	payRows.Close()
	if err := payRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		inv := &out[i]
		if due, start, ok := billingCycle24(inv.activeDate,
			inv.periode); ok {
			inv.periode, inv.dueDate = &start, &due
			if dueTime, perr := time.Parse("2006-01-02", due); perr == nil {
				end := dueTime.AddDate(0, 0, -1).Format("2006-01-02")
				inv.periodEnd = &end
			}
		}
		if p, ok := latest[inv.invoiceCode]; ok {
			inv.payDate, inv.payMethod = p.date, p.method
		}
		phone := ""
		if inv.runsnetPhone != nil {
			phone = *inv.runsnetPhone
		}
		inv.phones = append([]string{phone},
			linked[strings.ToLower(inv.custID)]...)
	}
	return out, nil
}

func rupiahCents28(cents int64) string {
	return rupiah26(float64(cents) / 100)
}

var shortDateRe28 = regexp.MustCompile(`^(\d+ \S{3})\S*`)

func shortDate28(v *string) string {
	return shortDateRe28.ReplaceAllString(dateLabel26(v), "$1")
}

func periodLabel28(inv invoice28) string {
	if inv.periode != nil && *inv.periode != "" &&
		inv.periodEnd != nil {
		if _, ok := day24(inv.periode); ok {
			return shortDate28(inv.periode) + " – " +
				shortDate28(inv.periodEnd)
		}
	}
	return monthLabel26(inv.periode)
}

// noticeCaption28 persis noticeCaption invoice.ts.
func noticeCaption28(inv invoice28, kind string,
	hasPaymentInfo bool) string {
	name := ""
	if fields := strings.Fields(inv.custName); len(fields) > 0 {
		name = fields[0]
	}
	hi := "Halo Kak"
	if name != "" {
		runes := []rune(name)
		capped := string(unicode.ToUpper(runes[0])) +
			strings.ToLower(string(runes[1:]))
		hi = "Halo Kak " + capped
	}
	if kind == "paid" {
		s := "✅ *Pembayaran Diterima*\n" + hi +
			", terima kasih! 🙏 Tagihan internet periode *" +
			periodLabel28(inv) + "* sebesar *" +
			rupiahCents28(inv.amountCents) + "* sudah *LUNAS*"
		if inv.payMethod != nil && *inv.payMethod != "" {
			s += " (dibayar " + dateLabel26(inv.payDate) +
				" via *" + *inv.payMethod + "*)"
		}
		return s + ".\nBukti lunasnya ada di gambar ya. 😊"
	}
	s := "🧾 *Pengingat Tagihan*\n" + hi +
		", tagihan internet periode *" + periodLabel28(inv) +
		"* sebesar *" + rupiahCents28(inv.remainingCents) +
		"* jatuh tempo *" + dateLabel26(inv.dueDate) + "*.\n"
	if hasPaymentInfo {
		s += "Rincian dan cara bayar ada di gambar ya. "
	} else {
		s += "Rincian ada di gambar; untuk cara bayar ketik *ADMIN* ya. "
	}
	return s + "\n\nSudah bayar? Balas *SUDAH BAYAR* ya, Kak. Terima kasih 🙏"
}

func noticeKind28(inv invoice28, now time.Time) string {
	return noticeKind24(noticeInvoice24{
		code: inv.invoiceCode, custID: inv.custID,
		periode: inv.periode, dueDate: inv.dueDate,
		remainingCents: inv.remainingCents, status: inv.status,
		customerStatus: inv.customerStatus,
		payDate:        inv.payDate, phones: inv.phones,
	}, now)
}

// branding28 persis invoiceBranding: brand settings/env
// + payment_methods urut created_at.
func (s *Batch28Store) branding28(ctx context.Context) (string, []PaymentMethod26, error) {
	brand, err := s.base.botBrand26(ctx)
	if err != nil {
		return "", nil, err
	}
	methods, err := s.base.ListPaymentMethods26(ctx)
	if err != nil {
		return "", nil, err
	}
	return brand, methods, nil
}

// --- #1 chats ---

type Chat28 struct {
	Phone   string          `json:"phone"`
	Name    *string         `json:"name"`
	Last    json.RawMessage `json:"last"`
	Waiting bool            `json:"waiting"`
	Paused  bool            `json:"paused"`
}

func (s *Batch28Store) Chats28(ctx context.Context) ([]Chat28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	now := s.now28()
	rows, err := s.pool28().Query(ctx, `SELECT s.phone,
		c.name, s.history, s.paused_until
		FROM bot_sessions s
		LEFT JOIN bot_phones bp ON bp.phone = s.phone
		LEFT JOIN customers c ON c.id = bp.customer_id
		WHERE s.updated_at > $1
		ORDER BY s.updated_at DESC LIMIT 20`,
		now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Chat28{}
	for rows.Next() {
		var chat Chat28
		var history []byte
		var pausedUntil *time.Time
		if err := rows.Scan(&chat.Phone, &chat.Name,
			&history, &pausedUntil); err != nil {
			return nil, err
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(history, &entries); err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			chat.Last = entries[len(entries)-1]
			var last struct {
				R string `json:"r"`
			}
			if json.Unmarshal(chat.Last, &last) == nil &&
				last.R == "u" {
				chat.Waiting = true
			}
		}
		chat.Paused = pausedUntil != nil && pausedUntil.After(now)
		out = append(out, chat)
	}
	return out, rows.Err()
}

// --- #2 reminder ---

type Reminder28 struct {
	InvoiceCode string `json:"invoiceCode"`
	Phone       string `json:"phone"`
	Caption     string `json:"caption"`
}

// Reminder28 nil = tidak ada invoice belum lunas (404
// handler); Phone "" = 422 handler. Tanpa cek status/
// jam/bukti terverifikasi persis legacy (Q9).
func (s *Batch28Store) Reminder28(ctx context.Context,
	code string) (*Reminder28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	var invCode string
	err := s.pool28().QueryRow(ctx, `SELECT invoice_code
		FROM runsnet_invoices
		WHERE lower(cust_id) = lower($1)
			AND status <> 'paid' AND remaining_amount > 0
		ORDER BY periode DESC LIMIT 1`, code).Scan(&invCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	invoices, err := s.loadInvoices28(ctx, s.now28(),
		[]string{invCode})
	if err != nil {
		return nil, err
	}
	if len(invoices) == 0 {
		return nil, nil
	}
	inv := invoices[0]
	// Nomor bot terhubung dulu, baru nomor RunsNet.
	ordered := append(append([]string{}, inv.phones[1:]...),
		inv.phones[0])
	phone := ""
	for _, raw := range ordered {
		if n := normalizePhone24(raw); n != "" {
			phone = n
			break
		}
	}
	_, methods, err := s.branding28(ctx)
	if err != nil {
		return nil, err
	}
	return &Reminder28{InvoiceCode: inv.invoiceCode,
		Phone:   phone,
		Caption: noticeCaption28(inv, "reminder", len(methods) > 0)}, nil
}

// --- #3 image ---

// InvoiceImage28 found=false = 404 bentuk beda handler.
func (s *Batch28Store) InvoiceImage28(ctx context.Context,
	code string) ([]byte, bool, error) {
	if err := s.checkPool28(); err != nil {
		return nil, false, err
	}
	invoices, err := s.loadInvoices28(ctx, s.now28(),
		[]string{code})
	if err != nil {
		return nil, false, err
	}
	if len(invoices) == 0 {
		return nil, false, nil
	}
	inv := invoices[0]
	inv.phones = []string{}
	brand, methods, err := s.branding28(ctx)
	if err != nil {
		return nil, false, err
	}
	verifyURL := s.base.invoiceVerifyURL26(code)
	if s.ImageRender != nil {
		pngBytes, err := s.ImageRender(inv, brand, methods, verifyURL)
		return pngBytes, true, err
	}
	pngBytes, err := renderInvoicePNG28(inv, brand, methods, verifyURL)
	return pngBytes, true, err
}

// --- #4 notices ---

type Notice28 struct {
	InvoiceCode string `json:"invoiceCode"`
	Kind        string `json:"kind"`
	Phone       string `json:"phone"`
	Caption     string `json:"caption"`
}

// Notices28 persis pendingInvoiceNoticesAny +
// planNotices: nol klaim/tanda, GET berulang pending
// sama (Q3).
func (s *Batch28Store) Notices28(ctx context.Context) ([]Notice28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	now := s.now28()
	pool := s.pool28()
	proved := map[string]bool{}
	claimRows, err := pool.Query(ctx, `SELECT invoice_codes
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
		if err := json.Unmarshal(raw, &codes); err != nil {
			claimRows.Close()
			return nil, err
		}
		for _, c := range codes {
			proved[c] = true
		}
	}
	claimRows.Close()
	if err := claimRows.Err(); err != nil {
		return nil, err
	}
	all, err := s.loadInvoices28(ctx, now, nil)
	if err != nil {
		return nil, err
	}
	var invoices []invoice28
	var codes []string
	for _, inv := range all {
		if !proved[inv.invoiceCode] {
			invoices = append(invoices, inv)
			codes = append(codes, inv.invoiceCode)
		}
	}
	if len(invoices) == 0 {
		return []Notice28{}, nil
	}
	sent := map[string]bool{}
	sentRows, err := pool.Query(ctx, `SELECT invoice_code,
		kind, phone FROM bot_invoice_notices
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
		sent[code+"|"+kind+"|"+phone] = true
	}
	sentRows.Close()
	if err := sentRows.Err(); err != nil {
		return nil, err
	}
	_, methods, err := s.branding28(ctx)
	if err != nil {
		return nil, err
	}
	_, hours, err := s.settingsRaw28(ctx)
	if err != nil {
		return nil, err
	}
	hour := float64(now.Add(wibOffset24).UTC().Hour())
	if hour < hours[0] || hour >= hours[1] {
		return []Notice28{}, nil
	}
	out := []Notice28{}
	for _, inv := range invoices {
		kind := noticeKind28(inv, now)
		if kind == "" {
			continue
		}
		seen := map[string]bool{}
		for _, raw := range inv.phones {
			phone := normalizePhone24(raw)
			if phone == "" || seen[phone] {
				continue
			}
			seen[phone] = true
			if sent[inv.invoiceCode+"|"+kind+"|"+phone] {
				continue
			}
			out = append(out, Notice28{
				InvoiceCode: inv.invoiceCode, Kind: kind,
				Phone: phone,
				Caption: noticeCaption28(inv, kind,
					len(methods) > 0)})
		}
	}
	return out, nil
}

// --- #5 outbox + #6 stats ---

type Outbox28 struct {
	ID          string  `json:"id"`
	Phone       string  `json:"phone"`
	Text        *string `json:"text"`
	MediaBase64 *string `json:"mediaBase64"`
	MediaMime   *string `json:"mediaMime"`
	FileName    *string `json:"fileName"`
}

func (s *Batch28Store) Outbox28(ctx context.Context) ([]Outbox28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	rows, err := s.pool28().Query(ctx, `SELECT id::text,
		phone, text, media_base64, media_mime, file_name
		FROM wa_outbox WHERE status='pending'
		ORDER BY created_at ASC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Outbox28{}
	for rows.Next() {
		var r Outbox28
		if err := rows.Scan(&r.ID, &r.Phone, &r.Text,
			&r.MediaBase64, &r.MediaMime, &r.FileName); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type OutboxFailed28 struct {
	ID        string  `json:"id"`
	Phone     string  `json:"phone"`
	Ref       *string `json:"ref"`
	Error     *string `json:"error"`
	CreatedAt string  `json:"createdAt"`
}

type OutboxStats28 struct {
	Last24h struct {
		Sent    int64 `json:"sent"`
		Failed  int64 `json:"failed"`
		Pending int64 `json:"pending"`
	} `json:"last24h"`
	PendingTotal int64            `json:"pendingTotal"`
	Failed       []OutboxFailed28 `json:"failed"`
}

func (s *Batch28Store) OutboxStats28(ctx context.Context) (OutboxStats28, error) {
	var out OutboxStats28
	out.Failed = []OutboxFailed28{}
	if err := s.checkPool28(); err != nil {
		return out, err
	}
	now := s.now28()
	pool := s.pool28()
	rows, err := pool.Query(ctx, `SELECT status, count(*)
		FROM wa_outbox WHERE created_at >= $1
		GROUP BY status`, now.Add(-24*time.Hour))
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return out, err
		}
		switch status {
		case "sent":
			out.Last24h.Sent = n
		case "failed":
			out.Last24h.Failed = n
		case "pending":
			out.Last24h.Pending = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if err := pool.QueryRow(ctx, `SELECT count(*)
		FROM wa_outbox WHERE status='pending'`).
		Scan(&out.PendingTotal); err != nil {
		return out, err
	}
	failedRows, err := pool.Query(ctx, `SELECT id::text,
		phone, ref, error, created_at FROM wa_outbox
		WHERE status='failed'
		ORDER BY created_at DESC LIMIT 5`)
	if err != nil {
		return out, err
	}
	defer failedRows.Close()
	for failedRows.Next() {
		var r OutboxFailed28
		var created time.Time
		if err := failedRows.Scan(&r.ID, &r.Phone, &r.Ref,
			&r.Error, &created); err != nil {
			return out, err
		}
		r.CreatedAt = jsISOString26(created)
		out.Failed = append(out.Failed, r)
	}
	return out, failedRows.Err()
}

// --- #7 phones + #8 candidates ---

type BotPhone28 struct {
	Phone string `json:"phone"`
	Role  string `json:"role"`
}

type Phones28 struct {
	Name   string       `json:"name"`
	Phones []BotPhone28 `json:"phones"`
}

var customerCodeRe28 = regexp.MustCompile(`^[\w.-]{2,64}$`)

// Phones28 nil = tidak ada/ambigu/regex service gagal
// (404 handler, bukan 422).
func (s *Batch28Store) Phones28(ctx context.Context,
	code string) (*Phones28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	clean := strings.ToLower(fase1.JSTrim(code))
	if !customerCodeRe28.MatchString(clean) {
		return nil, nil
	}
	pool := s.pool28()
	rows, err := pool.Query(ctx, `SELECT id::text, name
		FROM customers
		WHERE lower(split_part(pppoe_username,'@',1)) = $1
		LIMIT 2`, clean)
	if err != nil {
		return nil, err
	}
	var found []struct{ id, name string }
	for rows.Next() {
		var r struct{ id, name string }
		if err := rows.Scan(&r.id, &r.name); err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(found) != 1 {
		return nil, nil
	}
	phoneRows, err := pool.Query(ctx, `SELECT phone, role
		FROM bot_phones WHERE customer_id = $1
		ORDER BY created_at ASC`, found[0].id)
	if err != nil {
		return nil, err
	}
	defer phoneRows.Close()
	out := &Phones28{Name: found[0].name, Phones: []BotPhone28{}}
	for phoneRows.Next() {
		var p BotPhone28
		if err := phoneRows.Scan(&p.Phone, &p.Role); err != nil {
			return nil, err
		}
		out.Phones = append(out.Phones, p)
	}
	return out, phoneRows.Err()
}

type Candidate28 struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Phone  string `json:"phone"`
	Status string `json:"status"`
}

func (s *Batch28Store) Candidates28(ctx context.Context) ([]Candidate28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	rows, err := s.pool28().Query(ctx, `
		SELECT split_part(c.pppoe_username,'@',1) AS code,
			c.name, rc.phone, rc.status
		FROM customers c
		JOIN runsnet_customers rc
			ON lower(rc.cust_id) =
				lower(split_part(c.pppoe_username,'@',1))
		WHERE rc.phone ~ '^[0-9]{8,15}$'
			AND rc.status <> 'Terminate'
			AND NOT EXISTS (SELECT 1 FROM bot_phones b
				WHERE b.customer_id = c.id OR b.phone = rc.phone)
		UNION
		SELECT split_part(c.pppoe_username,'@',1), c.name,
			p.phone, 'Bukti bayar'
		FROM bot_payment_claims p
		JOIN customers c ON c.id = p.customer_id
		WHERE NOT EXISTS (SELECT 1 FROM bot_phones b
			WHERE b.phone = p.phone)
		ORDER BY 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Candidate28{}
	for rows.Next() {
		var r Candidate28
		if err := rows.Scan(&r.Code, &r.Name, &r.Phone,
			&r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- #9 receipts ---

type Receipt28 struct {
	ID        string  `json:"id"`
	Code      string  `json:"code"`
	Kind      string  `json:"kind"`
	CustName  string  `json:"custName"`
	CustID    *string `json:"custId"`
	Amount    int64   `json:"amount"`
	PaidAt    string  `json:"paidAt"`
	Phone     string  `json:"phone"`
	VerifyURL string  `json:"verifyUrl"`
}

func (s *Batch28Store) Receipts28(ctx context.Context,
	limit, offset int) ([]Receipt28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	rows, err := s.pool28().Query(ctx, `SELECT id::text,
		code, kind, cust_name, cust_id, amount, paid_at,
		phone FROM wa_receipts
		ORDER BY paid_at DESC, created_at DESC
		LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Receipt28{}
	for rows.Next() {
		var r Receipt28
		var paidAt time.Time
		if err := rows.Scan(&r.ID, &r.Code, &r.Kind,
			&r.CustName, &r.CustID, &r.Amount, &paidAt,
			&r.Phone); err != nil {
			return nil, err
		}
		r.PaidAt = jsISOString26(paidAt)
		r.VerifyURL = s.base.invoiceVerifyURL26("kr-" + r.ID)
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- #10 recipients ---

type Recipient28 struct {
	Phone string `json:"phone"`
	Name  string `json:"name"`
}

func (s *Batch28Store) Recipients28(ctx context.Context,
	routerID, odp *string) ([]Recipient28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	query := `SELECT bp.phone, c.name FROM bot_phones bp
		INNER JOIN customers c ON c.id = bp.customer_id
		WHERE bp.role='primary' AND `
	var arg string
	if routerID != nil {
		query += `c.router_id = $1`
		arg = *routerID
	} else {
		query += `c.odp_name = $1`
		arg = *odp
	}
	rows, err := s.pool28().Query(ctx,
		query+` ORDER BY c.name`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recipient28{}
	for rows.Next() {
		var r Recipient28
		if err := rows.Scan(&r.Phone, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- #11 report ---

type Report28 struct {
	Range     string `json:"range"`
	FromDay   string `json:"fromDay"`
	LastDay   string `json:"lastDay"`
	Customers struct {
		Total   int64 `json:"total"`
		Offline int64 `json:"offline"`
	} `json:"customers"`
	Alerts struct {
		Active  int64 `json:"active"`
		Started int64 `json:"started"`
	} `json:"alerts"`
	Kasir struct {
		Count int64   `json:"count"`
		Total Money24 `json:"total"`
	} `json:"kasir"`
	RunsnetPayments struct {
		Count int64   `json:"count"`
		Total Money24 `json:"total"`
	} `json:"runsnetPayments"`
	Unpaid struct {
		Count int64   `json:"count"`
		Total Money24 `json:"total"`
	} `json:"unpaid"`
	BotPhones int64 `json:"botPhones"`
	WhatsApp  struct {
		Sent   int64 `json:"sent"`
		Failed int64 `json:"failed"`
	} `json:"whatsapp"`
}

// reportRange28 persis reportRange WIB.
func reportRange28(rangeName string, now time.Time) (from, to time.Time, fromDay, lastDay string) {
	today := wibDate24(now, 0)
	toDay, _ := time.Parse("2006-01-02", today)
	to = toDay.Add(-wibOffset24)
	days := 1
	if rangeName == "week" {
		days = 7
	}
	from = to.AddDate(0, 0, -days)
	return from, to, wibDate24(from, 0),
		wibDate24(to.Add(-time.Millisecond), 0)
}

func (s *Batch28Store) Report28(ctx context.Context,
	rangeName string) (Report28, error) {
	var out Report28
	out.Range = rangeName
	out.Kasir.Total = "0"
	out.RunsnetPayments.Total = "0"
	out.Unpaid.Total = "0"
	if err := s.checkPool28(); err != nil {
		return out, err
	}
	from, to, fromDay, lastDay := reportRange28(rangeName, s.now28())
	out.FromDay, out.LastDay = fromDay, lastDay
	pool := s.pool28()
	scanCountTotal := func(query string, args ...any) (int64, Money24, error) {
		var n int64
		var total *string
		err := pool.QueryRow(ctx, query, args...).Scan(&n, &total)
		if err != nil {
			return 0, "0", err
		}
		if total == nil {
			return n, "0", nil
		}
		return n, normalizeMoney24(*total), nil
	}
	var err error
	if err = pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE NOT is_online)
		FROM customers`).Scan(&out.Customers.Total,
		&out.Customers.Offline); err != nil {
		return out, err
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM alerts
		WHERE status='active'`).Scan(&out.Alerts.Active); err != nil {
		return out, err
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM alerts
		WHERE started_at >= $1 AND started_at < $2`,
		from, to).Scan(&out.Alerts.Started); err != nil {
		return out, err
	}
	if out.Kasir.Count, out.Kasir.Total, err = scanCountTotal(
		`SELECT count(*), sum(amount)::text FROM wa_receipts
		 WHERE paid_at >= $1 AND paid_at < $2`, from, to); err != nil {
		return out, err
	}
	if out.RunsnetPayments.Count, out.RunsnetPayments.Total, err = scanCountTotal(
		`SELECT count(*), sum(amount)::text
		 FROM runsnet_payments
		 WHERE pay_date >= $1 AND pay_date <= $2`,
		fromDay, lastDay); err != nil {
		return out, err
	}
	if out.Unpaid.Count, out.Unpaid.Total, err = scanCountTotal(
		`SELECT count(*), sum(remaining_amount)::text
		 FROM runsnet_invoices WHERE status <> 'paid'`); err != nil {
		return out, err
	}
	if err = pool.QueryRow(ctx, `SELECT count(*)
		FROM bot_phones`).Scan(&out.BotPhones); err != nil {
		return out, err
	}
	rows, err := pool.Query(ctx, `SELECT status, count(*)
		FROM wa_outbox
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY status`, from, to)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return out, err
		}
		switch status {
		case "sent":
			out.WhatsApp.Sent = n
		case "failed":
			out.WhatsApp.Failed = n
		}
	}
	return out, rows.Err()
}

var csvQuoteRe28 = regexp.MustCompile(`[",\n\r]`)
var csvFormulaRe28 = regexp.MustCompile(`^[=+\-@]`)

func csvCell28(v *string) string {
	s := ""
	if v != nil {
		s = *v
	}
	if csvQuoteRe28.MatchString(s) || csvFormulaRe28.MatchString(s) {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func (s *Batch28Store) ReportCSV28(ctx context.Context,
	rangeName string) (string, string, error) {
	if err := s.checkPool28(); err != nil {
		return "", "", err
	}
	_, _, fromDay, lastDay := reportRange28(rangeName, s.now28())
	rows, err := s.pool28().Query(ctx, `SELECT pay_date,
		payment_code, invoice_code, cust_id, cust_name,
		amount::text, method FROM runsnet_payments
		WHERE pay_date >= $1 AND pay_date <= $2
		ORDER BY pay_date, cust_name`, fromDay, lastDay)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	lines := []string{"tanggal,kode_bayar,invoice,id_pelanggan,nama,nominal,metode"}
	for rows.Next() {
		var payDate, paymentCode, invoiceCode, custID,
			custName, method *string
		var amount string
		if err := rows.Scan(&payDate, &paymentCode,
			&invoiceCode, &custID, &custName, &amount,
			&method); err != nil {
			return "", "", err
		}
		amountStr := string(normalizeMoney24(amount))
		cells := []*string{payDate, paymentCode, invoiceCode,
			custID, custName, &amountStr, method}
		parts := make([]string, len(cells))
		for i, c := range cells {
			parts[i] = csvCell28(c)
		}
		lines = append(lines, strings.Join(parts, ","))
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	return "pembayaran-" + fromDay + "_" + lastDay + ".csv",
		strings.Join(lines, "\n") + "\n", nil
}

// --- #12 search ---

type SearchUnpaid28 struct {
	CustID *string `json:"custId,omitempty"`
	N      int64   `json:"n"`
	Total  Money24 `json:"total"`
}

type SearchCustomer28 struct {
	ID        string         `json:"id"`
	Code      string         `json:"code"`
	Name      string         `json:"name"`
	Online    bool           `json:"online"`
	Billing   string         `json:"billing"`
	BotPhones int64          `json:"botPhones"`
	Unpaid    SearchUnpaid28 `json:"unpaid"`
}

type SearchReceipt28 struct {
	Code     string `json:"code"`
	CustName string `json:"custName"`
	Amount   int64  `json:"amount"`
	PaidAt   string `json:"paidAt"`
}

type Search28 struct {
	Customers []SearchCustomer28 `json:"customers"`
	Receipts  []SearchReceipt28  `json:"receipts"`
}

func (s *Batch28Store) Search28(ctx context.Context,
	q string) (Search28, error) {
	out := Search28{Customers: []SearchCustomer28{},
		Receipts: []SearchReceipt28{}}
	if err := s.checkPool28(); err != nil {
		return out, err
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`,
		`_`, `\_`).Replace(q)
	like := "%" + escaped + "%"
	pool := s.pool28()
	rows, err := pool.Query(ctx, `SELECT id::text,
		split_part(pppoe_username,'@',1), name, is_online,
		CASE WHEN coalesce(isolir_router,
			billing_status='isolir')
			THEN 'isolir' ELSE 'lunas' END
		FROM customers
		WHERE name ILIKE $1 OR pppoe_username ILIKE $1
		ORDER BY name LIMIT 10`, like)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var c SearchCustomer28
		if err := rows.Scan(&c.ID, &c.Code, &c.Name,
			&c.Online, &c.Billing); err != nil {
			rows.Close()
			return out, err
		}
		c.Unpaid = SearchUnpaid28{N: 0, Total: "0"}
		out.Customers = append(out.Customers, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Customers) > 0 {
		ids := make([]string, len(out.Customers))
		codes := make([]string, len(out.Customers))
		for i, c := range out.Customers {
			ids[i] = c.ID
			codes[i] = strings.ToLower(c.Code)
		}
		phoneCounts := map[string]int64{}
		phoneRows, err := pool.Query(ctx, `SELECT
			customer_id::text, count(*) FROM bot_phones
			WHERE customer_id = ANY($1::uuid[])
			GROUP BY customer_id`, ids)
		if err != nil {
			return out, err
		}
		for phoneRows.Next() {
			var id string
			var n int64
			if err := phoneRows.Scan(&id, &n); err != nil {
				phoneRows.Close()
				return out, err
			}
			phoneCounts[id] = n
		}
		phoneRows.Close()
		if err := phoneRows.Err(); err != nil {
			return out, err
		}
		unpaidBy := map[string]SearchUnpaid28{}
		unpaidRows, err := pool.Query(ctx, `SELECT
			lower(cust_id), count(*),
			sum(remaining_amount)::text
			FROM runsnet_invoices
			WHERE status <> 'paid'
				AND lower(cust_id) = ANY($1)
			GROUP BY lower(cust_id)`, codes)
		if err != nil {
			return out, err
		}
		for unpaidRows.Next() {
			var custID string
			var u SearchUnpaid28
			var total *string
			if err := unpaidRows.Scan(&custID, &u.N,
				&total); err != nil {
				unpaidRows.Close()
				return out, err
			}
			u.CustID = &custID
			u.Total = "0"
			if total != nil {
				u.Total = normalizeMoney24(*total)
			}
			unpaidBy[custID] = u
		}
		unpaidRows.Close()
		if err := unpaidRows.Err(); err != nil {
			return out, err
		}
		for i := range out.Customers {
			out.Customers[i].BotPhones =
				phoneCounts[out.Customers[i].ID]
			if u, ok := unpaidBy[strings.ToLower(
				out.Customers[i].Code)]; ok {
				out.Customers[i].Unpaid = u
			}
		}
	}
	receiptRows, err := pool.Query(ctx, `SELECT code,
		cust_name, amount, paid_at FROM wa_receipts
		WHERE code ILIKE $1 OR cust_name ILIKE $1
			OR cust_id ILIKE $1
		ORDER BY paid_at DESC LIMIT 5`, like)
	if err != nil {
		return out, err
	}
	defer receiptRows.Close()
	for receiptRows.Next() {
		var r SearchReceipt28
		var paidAt time.Time
		if err := receiptRows.Scan(&r.Code, &r.CustName,
			&r.Amount, &paidAt); err != nil {
			return out, err
		}
		r.PaidAt = jsISOString26(paidAt)
		out.Receipts = append(out.Receipts, r)
	}
	return out, receiptRows.Err()
}

// --- #13 sessions ---

type PausedSession28 struct {
	Phone       string  `json:"phone"`
	PausedUntil string  `json:"pausedUntil"`
	Name        *string `json:"name"`
}

func (s *Batch28Store) Sessions28(ctx context.Context) ([]PausedSession28, error) {
	if err := s.checkPool28(); err != nil {
		return nil, err
	}
	rows, err := s.pool28().Query(ctx, `SELECT s.phone,
		s.paused_until, c.name FROM bot_sessions s
		LEFT JOIN bot_phones bp ON bp.phone = s.phone
		LEFT JOIN customers c ON c.id = bp.customer_id
		WHERE s.paused_until > $1
		ORDER BY s.paused_until ASC`, s.now28())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PausedSession28{}
	for rows.Next() {
		var r PausedSession28
		var pausedUntil time.Time
		if err := rows.Scan(&r.Phone, &pausedUntil,
			&r.Name); err != nil {
			return nil, err
		}
		r.PausedUntil = jsISOString26(pausedUntil)
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- render PNG invoice (#3) ---

var (
	colRed28       = color.RGBA{0xdc, 0x26, 0x26, 0xff}
	colTintUnpaid  = color.RGBA{0xfe, 0xf2, 0xf2, 0xff}
	colTotalUnpaid = color.RGBA{0xfe, 0xe2, 0xe2, 0xff}
)

// renderInvoicePNG28 layout invoice-image.tsx kedua
// varian: 900 lebar, tinggi 1120 lunas/tanpa metode,
// max(1120,1010+56*metode) belum lunas metode maks 5,
// tabel cara bayar / rincian pembayaran, QR ECC M
// 132px isi verifyUrl, cap + watermark (tidak miring,
// deviasi Q1 sama Batch 26).
func renderInvoicePNG28(inv invoice28, brand string,
	methods []PaymentMethod26, verifyURL string) ([]byte, error) {
	paid := inv.status == "paid"
	if len(methods) > 5 {
		methods = methods[:5]
	}
	height := 1120
	if !paid && len(methods) > 0 {
		if h := 1010 + len(methods)*56; h > height {
			height = h
		}
	}
	company := brand
	if company == "" {
		company = "Net Synergy Inovate"
	}
	accent, tint, totalBg := colGreen26, colTint26, colTotal26
	if !paid {
		accent, tint, totalBg = colRed28, colTintUnpaid, colTotalUnpaid
	}
	qr, err := encodeQR26(verifyURL)
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 900, height))
	c := &canvas26{img}
	c.fillRect(0, 0, 900, height, tint)
	wmText, wmSize, wmSpacing := "LUNAS", 210.0, 12.0
	if !paid {
		wmText, wmSize, wmSpacing = "BELUM LUNAS", 112, 6
	}
	wmW := textWidth26(wmText, wmSize, wmSpacing)
	c.drawText((900-int(wmW))/2, height/2-60, wmText, wmSize,
		blend26(tint, accent, 0.14), true, wmSpacing)
	for x := 0; x < 900; x++ {
		t := float64(x) / 900
		var col color.RGBA
		if t < 0.55 {
			col = blend26(colNavy26, colBlue26, t/0.55)
		} else {
			col = blend26(colBlue26, colOrange26, (t-0.55)/0.45)
		}
		c.fillRect(x, 0, 1, 10, col)
	}
	brandLines := wrapText26(company, 30, 300, 2)
	for i, line := range brandLines {
		c.drawText(48, 52+i*36, line, 30, colNavy26, true, 0)
	}
	c.drawText(48, 52+len(brandLines)*36+6, "Internet Fiber",
		17, colMuted26, false, 0)
	title, badge := "BUKTI LUNAS", "LUNAS"
	if !paid {
		title, badge = "INVOICE", "BELUM DIBAYAR"
	}
	c.drawTextRight(852, 44, title, 46, colNavy26, true, 3)
	c.drawTextRight(852, 102, "No. "+inv.invoiceCode, 19,
		colMuted26, false, 0)
	pillW := int(textWidth26(badge, 17, 1)) + 36
	c.fillRounded(852-pillW, 132, pillW, 34, 17, accent)
	c.drawText(852-pillW+18, 140, badge, 17, colWhite26, true, 1)
	c.fillRect(48, 186, 804, 1, colLine26)
	c.drawLabel(48, 210, "DITAGIHKAN KEPADA")
	nameLines := wrapText26(inv.custName, 26, 412, 2)
	for i, line := range nameLines {
		c.drawText(48, 234+i*31, line, 26, colInk26, true, 0)
	}
	detailY := 234 + len(nameLines)*31 + 4
	c.drawText(48, detailY, truncateText26(
		"ID Pelanggan: "+inv.custID, 19, 412), 19,
		colMuted26, false, 0)
	if inv.serviceProfile != nil && *inv.serviceProfile != "" {
		c.drawText(48, detailY+26, truncateText26(
			"Paket: "+*inv.serviceProfile, 19, 412), 19,
			colMuted26, false, 0)
	}
	c.drawLabel(492, 210, "RINCIAN TAGIHAN")
	pairY := 234
	if inv.activeDate != nil && *inv.activeDate != "" {
		c.drawPair(492, pairY, 360, "Aktif sejak",
			dateLabel26(inv.activeDate), false)
		pairY += 30
	}
	if (inv.dueDate != nil && *inv.dueDate != "") || !paid {
		c.drawPair(492, pairY, 360, "Jatuh tempo",
			dateLabel26(inv.dueDate), true)
		pairY += 30
	}
	method := "-"
	if inv.payMethod != nil && *inv.payMethod != "" {
		method = *inv.payMethod
	}
	if paid {
		c.drawPair(492, pairY, 360, "Tanggal bayar",
			dateLabel26(inv.payDate), true)
		pairY += 30
		c.drawPair(492, pairY, 360, "Metode bayar", method, true)
	}
	tableY := 356
	c.fillRounded(48, tableY, 804, 118, 14, colWhite26)
	c.fillRounded(48, tableY, 804, 44, 14, colNavy26)
	c.fillRect(48, tableY+30, 804, 14, colNavy26)
	c.drawText(66, tableY+13, "DESKRIPSI", 16, colWhite26, true, 1)
	c.drawText(472, tableY+13, "PERIODE LAYANAN", 16,
		colWhite26, true, 1)
	c.drawTextRight(834, tableY+13, "JUMLAH", 16,
		colWhite26, true, 1)
	c.drawText(66, tableY+58, "Layanan Internet Fiber", 20,
		colInk26, true, 0)
	sub := "Langganan bulanan"
	if inv.serviceProfile != nil && *inv.serviceProfile != "" {
		sub = *inv.serviceProfile
	}
	c.drawText(66, tableY+84, truncateText26(sub, 16, 380),
		16, colMuted26, false, 0)
	periodeText := monthLabel26(inv.periode)
	if inv.periodEnd != nil {
		periodeText = dateLabel26(inv.periode)
	}
	c.drawText(472, tableY+58,
		truncateText26(periodeText, 20, 240), 20,
		colInk26, false, 0)
	if inv.periodEnd != nil {
		c.drawText(472, tableY+84, truncateText26(
			"s.d. "+dateLabel26(inv.periodEnd), 16, 240),
			16, colMuted26, false, 0)
	}
	c.drawTextRight(834, tableY+58,
		rupiahCents28(inv.amountCents), 20, colInk26, true, 0)
	totalY := tableY + 132
	c.drawText(440, totalY+8, "Subtotal", 19, colInk26, false, 0)
	c.drawTextRight(834, totalY+8,
		rupiahCents28(inv.amountCents), 19, colInk26, false, 0)
	already := inv.amountCents - inv.remainingCents
	if already < 0 {
		already = 0
	}
	nextY := totalY + 42
	if already > 0 {
		c.drawText(440, nextY+8, "Sudah dibayar", 19,
			colInk26, false, 0)
		c.drawTextRight(834, nextY+8,
			"- "+rupiahCents28(already), 19, colInk26, false, 0)
		nextY += 42
	}
	totalLabel, totalValue := "Total dibayar", inv.amountCents
	if !paid {
		totalLabel, totalValue = "Total tagihan", inv.remainingCents
	}
	c.fillRounded(422, nextY, 430, 54, 10, totalBg)
	c.drawText(440, nextY+14, totalLabel, 24, accent, true, 0)
	c.drawTextRight(834, nextY+14, rupiahCents28(totalValue),
		24, accent, true, 0)
	// Cara bayar / rincian pembayaran.
	boxY := nextY + 74
	sigY := height - 224
	boxH := sigY - 22 - boxY
	if boxH < 120 {
		boxH = 120
	}
	c.fillRounded(48, boxY, 804, boxH, 14, colWhite26)
	c.fillRect(48, boxY+14, 5, boxH-28, accent)
	if paid {
		c.drawLabel(68, boxY+16, "RINCIAN PEMBAYARAN")
		paidY := boxY + 44
		c.fillRect(68, paidY, 764, 36, colHeadBg26)
		c.drawText(82, paidY+10, "TANGGAL BAYAR", 14,
			colMuted26, true, 1)
		c.drawText(312, paidY+10, "METODE PEMBAYARAN", 14,
			colMuted26, true, 1)
		c.drawTextRight(818, paidY+10, "DITERIMA", 14,
			colMuted26, true, 1)
		c.fillRect(68, paidY+36, 764, 1, colLine26)
		c.drawText(82, paidY+50, truncateText26(
			dateLabel26(inv.payDate), 18, 216), 18,
			colInk26, false, 0)
		c.drawText(312, paidY+50,
			truncateText26(method, 18, 330), 18,
			colInk26, true, 0)
		received := already
		if received == 0 {
			received = inv.amountCents
		}
		c.drawTextRight(818, paidY+50, rupiahCents28(received),
			18, colGreen26, true, 0)
		c.fillRect(68, paidY+84, 764, 1, colLine26)
		c.drawText(82, paidY+92,
			"Terima kasih atas pembayaran Anda.", 15,
			colMuted26, false, 0)
	} else {
		c.drawLabel(68, boxY+16, "CARA PEMBAYARAN")
		if len(methods) == 0 {
			c.drawText(68, boxY+48, truncateText26(
				"Ketik ADMIN di WhatsApp ini untuk cara pembayaran.",
				18, 764), 18, colInk26, false, 0)
		} else {
			headY := boxY + 44
			c.fillRect(68, headY, 764, 36, colHeadBg26)
			c.drawText(82, headY+10, "METODE", 14,
				colMuted26, true, 1)
			c.drawText(312, headY+10, "NOMOR / AKUN", 14,
				colMuted26, true, 1)
			c.drawText(562, headY+10, "ATAS NAMA", 14,
				colMuted26, true, 1)
			kindLabel := map[string]string{
				"bank": "Transfer Rekening", "tunai": "Tunai"}
			for i, m := range methods {
				rowY := headY + 36 + i*56
				c.fillRect(68, rowY, 764, 1, colLine26)
				c.drawText(82, rowY+8, truncateText26(
					m.Name, 18, 218), 18, colInk26, true, 0)
				c.drawText(82, rowY+32, kindLabel[m.Kind],
					13, colMuted26, false, 0)
				account, accountName := "-", "-"
				if m.AccountNumber != nil && *m.AccountNumber != "" {
					account = *m.AccountNumber
				}
				if m.AccountName != nil && *m.AccountName != "" {
					accountName = *m.AccountName
				}
				c.drawText(312, rowY+14, truncateText26(
					account, 18, 238), 18, colInk26, true, 0.5)
				c.drawText(562, rowY+14, truncateText26(
					accountName, 18, 256), 18, colInk26, false, 0)
			}
		}
	}
	// Tanda tangan QR + cap.
	c.fillRounded(48, sigY, 390, 164, 14, colWhite26)
	qrSize := 132
	qrX, qrY := 64, sigY+16
	module := float64(qrSize) / float64(len(qr))
	for y, row := range qr {
		for x, dark := range row {
			if dark {
				c.fillRect(qrX+int(float64(x)*module),
					qrY+int(float64(y)*module),
					int(math.Ceil(module)),
					int(math.Ceil(module)), colNavy26)
			}
		}
	}
	c.drawLabel(214, sigY+24, "HORMAT KAMI")
	c.drawText(214, sigY+50, "Customer Service", 20,
		colInk26, true, 0)
	c.drawText(214, sigY+78, truncateText26(company, 17, 208),
		17, colMuted26, false, 0)
	c.drawText(214, sigY+108, "Tanda tangan digital", 15,
		colBlue26, false, 0)
	c.drawText(214, sigY+130, "Pindai untuk verifikasi", 15,
		colMuted26, false, 0)
	c.strokeRounded(462, sigY, 390, 164, 14, 2, accent)
	// strokeRounded mengisi putih di dalam; label sesudahnya.
	c.drawLabel(478, sigY+16, "PELANGGAN")
	stampW := 260
	if paid {
		stampW = 190
	}
	stampX := 462 + (390-stampW)/2
	if paid {
		c.strokeRounded(stampX, sigY+44, stampW, 76, 12, 4,
			colGreen26)
		lunasW := textWidth26("LUNAS", 34, 4)
		c.drawText(stampX+(stampW-int(lunasW))/2, sigY+54,
			"LUNAS", 34, colGreen26, true, 4)
		stampDate := strings.ToUpper(dateLabel26(inv.payDate))
		dateW := textWidth26(stampDate, 14, 0)
		c.drawText(stampX+(stampW-int(dateW))/2, sigY+96,
			stampDate, 14, colGreen26, true, 0)
	} else {
		// Cap dashed BELUM LUNAS + jatuh tempo.
		for x := stampX; x < stampX+stampW; x += 16 {
			c.fillRect(x, sigY+44, 10, 4, colRed28)
			c.fillRect(x, sigY+116, 10, 4, colRed28)
		}
		for y := sigY + 44; y < sigY+120; y += 16 {
			c.fillRect(stampX, y, 4, 10, colRed28)
			c.fillRect(stampX+stampW-4, y, 4, 10, colRed28)
		}
		stampText := "BELUM LUNAS"
		stampTextW := textWidth26(stampText, 28, 3)
		c.drawText(stampX+(stampW-int(stampTextW))/2, sigY+56,
			stampText, 28, colRed28, true, 3)
		stampDate := "JATUH TEMPO " +
			strings.ToUpper(dateLabel26(inv.dueDate))
		dateW := textWidth26(stampDate, 14, 0)
		c.drawText(stampX+(stampW-int(dateW))/2, sigY+96,
			truncateText26(stampDate, 14, float64(stampW-16)),
			14, colRed28, true, 0)
	}
	c.fillRect(478, sigY+132, 358, 1, colMuted26)
	name := truncateText26(inv.custName, 17, 358)
	nameW := textWidth26(name, 17, 0)
	c.drawText(462+(390-int(nameW))/2, sigY+140, name, 17,
		colInk26, false, 0)
	c.fillRect(0, height-48, 900, 48, colNavy26)
	footer := "Dokumen ini sah dan ditandatangani " +
		"secara digital oleh " + company + "."
	c.drawText(48, height-32, truncateText26(footer, 15, 520),
		15, colWhite26, false, 0)
	c.drawTextRight(852, height-32,
		"Innovating Connections Everywhere", 15,
		colOrange26, false, 0)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
