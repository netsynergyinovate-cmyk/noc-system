package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Antrean Kirim Billing (GET /api/billing/invoice-wa, flag Next
// GO_BILLING_WA): log kirim terpadu + antrean kirim + bukti pembayaran
// masuk. Port persis logika legacy Next (bot-invoice.service.ts
// billingQueueAny/invoiceNoticeLogAny + lib/bot/invoice.ts planNotices):
// sent = bot_invoice_notices + wa_receipts + wa_outbox sent, dedup
// invoice|kind|phone; pending = wa_outbox pending/failed + invoice siap
// kirim (pengingat H-3 / bukti lunas pembayaran <=2 hari, jam kirim WIB
// dari bot_settings send_hours, bawaan 08-20); claims =
// bot_payment_claims semua status. Baca-saja, tanpa audit tambahan.

const billingWALimit = 200

type BillingWAActivity struct {
	ID            string     `json:"id"`
	InvoiceCode   string     `json:"invoiceCode"`
	Kind          string     `json:"kind"` // reminder|paid|proof|receipt
	Phone         string     `json:"phone"`
	SentAt        *time.Time `json:"sentAt"`
	CreatedAt     *time.Time `json:"createdAt"`
	CustID        *string    `json:"custId"`
	CustName      *string    `json:"custName"`
	Amount        *float64   `json:"amount"`
	Status        string     `json:"status"`
	Detail        *string    `json:"detail"`
	InvoiceStatus *string    `json:"invoiceStatus"`
	// Khusus claims (bukti pembayaran masuk).
	ClaimStatus  *string    `json:"claimStatus,omitempty"`
	Reasons      []string   `json:"reasons,omitempty"`
	InvoiceCodes []string   `json:"invoiceCodes,omitempty"`
	PaidAt       *time.Time `json:"paidAt,omitempty"`
	BankRef      *string    `json:"bankRef,omitempty"`
}

type BillingWAData struct {
	Sent    []BillingWAActivity `json:"sent"`
	Pending []BillingWAActivity `json:"pending"`
	Claims  []BillingWAActivity `json:"claims"`
}

type BillingWAStore struct{ pool *pgxpool.Pool }

func NewBillingWAStore(pool *pgxpool.Pool) *BillingWAStore {
	return &BillingWAStore{pool: pool}
}

// --- Klasifikasi wa_outbox (persis activityKind/activityCode legacy) ---

func billingActivityKind(text, ref *string) string {
	body := strings.ToLower(strVal(text))
	r := strVal(ref)
	if strings.HasPrefix(r, "proof:") || strings.Contains(body, "pembayaran otomatis diverifikasi") {
		return "proof"
	}
	if strings.Contains(body, "bukti pembayaran resmi") {
		return "receipt"
	}
	if strings.Contains(body, "pengingat tagihan") || strings.Contains(body, "pengingat tagihan isolir") {
		return "reminder"
	}
	if strings.Contains(body, "pembayaran diterima") || strings.Contains(body, "bukti lunas") {
		return "paid"
	}
	return "message"
}

var billingInvoiceCodeRe = regexp.MustCompile(`(?i)INV[A-Z0-9/-]{5,}`)
var billingInvoiceCodeFullRe = regexp.MustCompile(`(?i)^INV[A-Z0-9/-]{5,}$`)

func billingActivityCode(text, ref *string, fallback string) string {
	fromRef := strVal(ref)
	fromRef = strings.TrimPrefix(strings.TrimPrefix(fromRef, "proof:"), "isolir:")
	if billingInvoiceCodeFullRe.MatchString(fromRef) {
		return fromRef
	}
	if m := billingInvoiceCodeRe.FindString(strVal(text)); m != "" {
		return m
	}
	return fallback
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// --- Dedup anti-dobel ---

// billingKey: kunci anti-dobel invoice|kind|phone. Keluarga bukti lunas
// (paid/proof/receipt) adalah peristiwa kirim yang sama untuk invoice+nomor
// yang sama (bot_invoice_notices mencatat "paid", wa_outbox "proof:"),
// jadi kuncinya disatukan; baris terbaru yang tampil.
func billingKey(a BillingWAActivity) string {
	kind := a.Kind
	if kind == "proof" || kind == "receipt" {
		kind = "paid"
	}
	return a.InvoiceCode + "|" + kind + "|" + a.Phone
}

func mergeMissing(dst *BillingWAActivity, src BillingWAActivity) {
	if dst.CustID == nil {
		dst.CustID = src.CustID
	}
	if dst.CustName == nil {
		dst.CustName = src.CustName
	}
	if dst.Amount == nil {
		dst.Amount = src.Amount
	}
	if dst.Detail == nil {
		dst.Detail = src.Detail
	}
	if dst.InvoiceStatus == nil {
		dst.InvoiceStatus = src.InvoiceStatus
	}
	if dst.CreatedAt == nil {
		dst.CreatedAt = src.CreatedAt
	}
}

// dedupBillingSent menyatukan baris invoice|kind|phone yang sama:
// yang terkirim paling baru menang, field kosong dilengkapi dari baris
// lain (legacy hanya mengganti bila lebih baru dan bisa kehilangan
// nama/nominal dari bot_invoice_notices).
func dedupBillingSent(rows []BillingWAActivity) []BillingWAActivity {
	byKey := map[string]BillingWAActivity{}
	order := []string{}
	for _, row := range rows {
		key := billingKey(row)
		old, ok := byKey[key]
		if !ok {
			byKey[key] = row
			order = append(order, key)
			continue
		}
		if row.SentAt != nil && (old.SentAt == nil || row.SentAt.After(*old.SentAt)) {
			mergeMissing(&row, old)
			byKey[key] = row
		} else {
			mergeMissing(&old, row)
			byKey[key] = old
		}
	}
	out := make([]BillingWAActivity, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	sort.SliceStable(out, func(i, j int) bool {
		return timeAfter(out[i].SentAt, out[j].SentAt)
	})
	if len(out) > billingWALimit {
		out = out[:billingWALimit]
	}
	return out
}

func timeAfter(a, b *time.Time) bool {
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	return a.After(*b)
}

// dedupBillingPending: satu invoice|kind|phone hanya tampil sekali di
// antrean. Baris wa_outbox nyata menang atas rencana kirim; rencana yang
// sudah tercatat terkirim (sent) dibuang. Urutan masukan: outbox dulu,
// lalu rencana.
func dedupBillingPending(rows []BillingWAActivity, sent []BillingWAActivity) []BillingWAActivity {
	sentKeys := map[string]bool{}
	for _, s := range sent {
		sentKeys[billingKey(s)] = true
	}
	seen := map[string]bool{}
	out := []BillingWAActivity{}
	for _, row := range rows {
		key := billingKey(row)
		if seen[key] {
			continue
		}
		if strings.HasPrefix(row.ID, "notice:") && sentKeys[key] {
			continue
		}
		seen[key] = true
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return timeAfter(out[i].CreatedAt, out[j].CreatedAt)
	})
	return out
}

// --- Port lib/bot/invoice.ts (planNotices) ---

var wibZone = time.FixedZone("WIB", 7*3600)

func billingWibDate(now time.Time, addDays int) string {
	return now.In(wibZone).AddDate(0, 0, addDays).Format("2006-01-02")
}

var isoDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

func dayPrefix(v *string) string {
	if v == nil || !isoDateRe.MatchString(*v) {
		return ""
	}
	return (*v)[:10]
}

// billingCycle persis legacy: jatuh tempo = hari aktif di bulan invoice
// RunsNet (minimal sebulan sesudah aktif).
func billingCycle(activeDate, periode *string) (due, start string, ok bool) {
	a, p := dayPrefix(activeDate), dayPrefix(periode)
	if a == "" || p == "" {
		return "", "", false
	}
	d, _ := strconv.Atoi(a[8:10])
	ay, _ := strconv.Atoi(a[0:4])
	am, _ := strconv.Atoi(a[5:7])
	py, _ := strconv.Atoi(p[0:4])
	pm, _ := strconv.Atoi(p[5:7])
	n := (py-ay)*12 + pm - am
	if n < 1 {
		n = 1
	}
	ymd := func(monthOffset int) string {
		// Bulan ke-(am-1+monthOffset) sejak Januari tahun aktif.
		total := (am - 1) + monthOffset
		y := ay + total/12
		m := time.Month(total%12 + 1)
		last := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		day := d
		if day > last {
			day = last
		}
		return time.Date(y, m, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	return ymd(n), ymd(n - 1), true
}

var phoneStripRe = regexp.MustCompile(`[\s().-]`)
var phoneValidRe = regexp.MustCompile(`^628\d{7,11}$`)

// normalizePhoneID persis normalizePhone legacy.
func normalizePhoneID(phone string) string {
	digits := phoneStripRe.ReplaceAllString(strings.TrimSpace(phone), "")
	if digits == "" {
		return ""
	}
	body := strings.TrimPrefix(digits, "+")
	for _, c := range body {
		if c < '0' || c > '9' {
			return ""
		}
	}
	var out string
	switch {
	case strings.HasPrefix(body, "62"):
		out = body
	case strings.HasPrefix(body, "08"):
		out = "62" + body[1:]
	default:
		return ""
	}
	if !phoneValidRe.MatchString(out) {
		return ""
	}
	return out
}

type billingNoticeInvoice struct {
	InvoiceCode     string
	CustID          string
	CustName        string
	Periode         *string
	DueDate         *string
	Amount          float64
	RemainingAmount float64
	Status          string
	CustomerStatus  *string
	ActiveDate      *string
	PayDate         *string
	Phones          []string
}

const (
	billingReminderDays    = 3
	billingPaidLookbackDay = 2
)

func billingNoticeKind(inv billingNoticeInvoice, now time.Time) string {
	today := billingWibDate(now, 0)
	if inv.Status == "paid" {
		paid := dayPrefix(inv.PayDate)
		if paid != "" && paid >= billingWibDate(now, -billingPaidLookbackDay) && paid <= today {
			return "paid"
		}
		return ""
	}
	due := dayPrefix(inv.DueDate)
	cs := strings.ToLower(strVal(inv.CustomerStatus))
	if due == "" || inv.RemainingAmount <= 0 || (cs != "active" && cs != "isolir") {
		return ""
	}
	if due >= today && due <= billingWibDate(now, billingReminderDays) {
		return "reminder"
	}
	return ""
}

type billingPlannedNotice struct {
	Invoice billingNoticeInvoice
	Kind    string
	Phone   string
}

// planBillingNotices persis planNotices legacy (tanpa caption: antrean
// hanya menampilkan baris, teks kirim tetap dibuat jalur pengirim).
func planBillingNotices(invoices []billingNoticeInvoice, sent map[string]bool, now time.Time, hours [2]int) []billingPlannedNotice {
	hour := now.In(wibZone).Hour()
	if hour < hours[0] || hour >= hours[1] {
		return nil
	}
	out := []billingPlannedNotice{}
	for _, inv := range invoices {
		kind := billingNoticeKind(inv, now)
		if kind == "" {
			continue
		}
		seen := map[string]bool{}
		for _, raw := range inv.Phones {
			phone := normalizePhoneID(raw)
			if phone == "" || seen[phone] {
				continue
			}
			seen[phone] = true
			if sent[inv.InvoiceCode+"|"+kind+"|"+phone] {
				continue
			}
			out = append(out, billingPlannedNotice{Invoice: inv, Kind: kind, Phone: phone})
		}
	}
	return out
}

// --- Query ---

type invoiceInfo struct {
	CustID   *string
	CustName *string
	Amount   *float64
	Status   *string
}

func (s *BillingWAStore) invoiceInfos(ctx context.Context, codes []string) (map[string]invoiceInfo, error) {
	out := map[string]invoiceInfo{}
	uniq := map[string]bool{}
	list := []string{}
	for _, c := range codes {
		if c != "" && !uniq[c] {
			uniq[c] = true
			list = append(list, c)
		}
	}
	if len(list) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		select invoice_code, cust_id, cust_name, amount::float8, status
		from runsnet_invoices where invoice_code = any($1)`, list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var info invoiceInfo
		if err := rows.Scan(&code, &info.CustID, &info.CustName, &info.Amount, &info.Status); err != nil {
			return nil, err
		}
		out[code] = info
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Kode struk Kasir tidak ada di RunsNet: lengkapi dari wa_receipts.
	missing := []string{}
	for _, c := range list {
		if _, ok := out[c]; !ok {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		rrows, err := s.pool.Query(ctx, `
			select code, cust_id, cust_name, amount::float8
			from wa_receipts where code = any($1)`, missing)
		if err != nil {
			return nil, err
		}
		defer rrows.Close()
		for rrows.Next() {
			var code string
			var info invoiceInfo
			if err := rrows.Scan(&code, &info.CustID, &info.CustName, &info.Amount); err != nil {
				return nil, err
			}
			paid := "paid"
			info.Status = &paid
			out[code] = info
		}
		if err := rrows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func enrichBilling(rows []BillingWAActivity, infos map[string]invoiceInfo) {
	for i := range rows {
		info, ok := infos[rows[i].InvoiceCode]
		if !ok {
			continue
		}
		if rows[i].CustID == nil {
			rows[i].CustID = info.CustID
		}
		if rows[i].CustName == nil {
			rows[i].CustName = info.CustName
		}
		if rows[i].Amount == nil {
			rows[i].Amount = info.Amount
		}
		if rows[i].InvoiceStatus == nil {
			rows[i].InvoiceStatus = info.Status
		}
	}
}

func (s *BillingWAStore) sentRows(ctx context.Context) ([]BillingWAActivity, error) {
	rows := []BillingWAActivity{}
	nrows, err := s.pool.Query(ctx, `
		select n.invoice_code, n.kind, n.phone, n.sent_at,
		       i.cust_id, i.cust_name, i.amount::float8, i.status
		from bot_invoice_notices n
		left join runsnet_invoices i on i.invoice_code = n.invoice_code
		order by n.sent_at desc limit $1`, billingWALimit)
	if err != nil {
		return nil, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var a BillingWAActivity
		if err := nrows.Scan(&a.InvoiceCode, &a.Kind, &a.Phone, &a.SentAt,
			&a.CustID, &a.CustName, &a.Amount, &a.InvoiceStatus); err != nil {
			return nil, err
		}
		a.ID = "notice:" + billingKey(a)
		a.Status = "Terkirim"
		rows = append(rows, a)
	}
	if err := nrows.Err(); err != nil {
		return nil, err
	}

	rrows, err := s.pool.Query(ctx, `
		select id::text, code, kind, phone, cust_id, cust_name,
		       amount::float8, created_at
		from wa_receipts order by created_at desc limit $1`, billingWALimit)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var a BillingWAActivity
		var id, kind string
		if err := rrows.Scan(&id, &a.InvoiceCode, &kind, &a.Phone,
			&a.CustID, &a.CustName, &a.Amount, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.ID = "receipt:" + id
		a.SentAt = a.CreatedAt
		a.Status = "Terkirim"
		paid := "paid"
		a.InvoiceStatus = &paid
		if kind == "transfer" {
			a.Kind = "proof"
			a.Detail = strPtr("Bukti transfer terverifikasi")
		} else {
			a.Kind = "receipt"
			a.Detail = strPtr("Bukti pembayaran Kasir")
		}
		rows = append(rows, a)
	}
	if err := rrows.Err(); err != nil {
		return nil, err
	}

	orows, err := s.pool.Query(ctx, `
		select id::text, phone, text, ref, created_at, sent_at
		from wa_outbox where status = 'sent'
		order by sent_at desc nulls last limit $1`, billingWALimit)
	if err != nil {
		return nil, err
	}
	defer orows.Close()
	outbox := []BillingWAActivity{}
	codes := []string{}
	for orows.Next() {
		var a BillingWAActivity
		var id string
		var text, ref *string
		if err := orows.Scan(&id, &a.Phone, &text, &ref, &a.CreatedAt, &a.SentAt); err != nil {
			return nil, err
		}
		a.Kind = billingActivityKind(text, ref)
		if a.Kind == "message" {
			continue
		}
		a.ID = "outbox:" + id
		a.InvoiceCode = billingActivityCode(text, ref, "WhatsApp billing")
		if a.SentAt == nil {
			a.SentAt = a.CreatedAt
		}
		a.Status = "Terkirim"
		outbox = append(outbox, a)
		codes = append(codes, a.InvoiceCode)
	}
	if err := orows.Err(); err != nil {
		return nil, err
	}
	infos, err := s.invoiceInfos(ctx, codes)
	if err != nil {
		return nil, err
	}
	enrichBilling(outbox, infos)
	rows = append(rows, outbox...)
	return dedupBillingSent(rows), nil
}

func (s *BillingWAStore) pendingOutbox(ctx context.Context) ([]BillingWAActivity, error) {
	rows, err := s.pool.Query(ctx, `
		select id::text, phone, text, ref, status, attempts, error, created_at
		from wa_outbox where status in ('pending', 'failed')
		order by created_at desc limit $1`, billingWALimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BillingWAActivity{}
	codes := []string{}
	for rows.Next() {
		var a BillingWAActivity
		var id, status string
		var text, ref, errText *string
		var attempts int
		if err := rows.Scan(&id, &a.Phone, &text, &ref, &status, &attempts, &errText, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Kind = billingActivityKind(text, ref)
		if a.Kind == "message" {
			continue
		}
		a.ID = "outbox:" + id
		a.InvoiceCode = billingActivityCode(text, ref, "WhatsApp billing")
		if status == "failed" {
			a.Status = "Gagal kirim"
		} else {
			a.Status = "Menunggu kirim"
		}
		if errText != nil {
			a.Detail = errText
		} else if attempts > 0 {
			a.Detail = strPtr(fmt.Sprintf("Percobaan %d", attempts))
		}
		out = append(out, a)
		codes = append(codes, a.InvoiceCode)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	infos, err := s.invoiceInfos(ctx, codes)
	if err != nil {
		return nil, err
	}
	enrichBilling(out, infos)
	return out, nil
}

// plannedRows = pendingInvoiceNoticesAny legacy: invoice kandidat hari
// ini dikurangi yang sudah dilunasi bukti transfer terverifikasi dan
// yang sudah terkirim, disaring planNotices + jam kirim.
func (s *BillingWAStore) plannedRows(ctx context.Context, now time.Time) ([]BillingWAActivity, error) {
	// Invoice yang sudah dilunasi bukti terverifikasi tidak dikirim lagi.
	proved := map[string]bool{}
	prows, err := s.pool.Query(ctx, `
		select invoice_codes from bot_payment_claims where status = 'verified'`)
	if err != nil {
		return nil, err
	}
	for prows.Next() {
		var codes []string
		if err := prows.Scan(&codes); err != nil {
			prows.Close()
			return nil, err
		}
		for _, c := range codes {
			proved[c] = true
		}
	}
	prows.Close()
	if err := prows.Err(); err != nil {
		return nil, err
	}

	irows, err := s.pool.Query(ctx, `
		select i.invoice_code, i.cust_id, i.cust_name, i.periode, i.due_date,
		       i.amount::float8, i.remaining_amount::float8, i.status,
		       c.status, c.active_date, c.phone
		from runsnet_invoices i
		left join runsnet_customers c on c.cust_id = i.cust_id
		where (i.status <> 'paid' and i.periode >= $1)
		   or (i.status = 'paid' and i.invoice_code in (
		         select invoice_code from runsnet_payments
		         where pay_date >= $2 and invoice_code is not null))`,
		billingWibDate(now, -45), billingWibDate(now, -billingPaidLookbackDay))
	if err != nil {
		return nil, err
	}
	defer irows.Close()
	invoices := []billingNoticeInvoice{}
	for irows.Next() {
		var inv billingNoticeInvoice
		var runsnetPhone *string
		if err := irows.Scan(&inv.InvoiceCode, &inv.CustID, &inv.CustName,
			&inv.Periode, &inv.DueDate, &inv.Amount, &inv.RemainingAmount,
			&inv.Status, &inv.CustomerStatus, &inv.ActiveDate, &runsnetPhone); err != nil {
			return nil, err
		}
		if proved[inv.InvoiceCode] {
			continue
		}
		inv.Phones = []string{strVal(runsnetPhone)}
		invoices = append(invoices, inv)
	}
	if err := irows.Err(); err != nil {
		return nil, err
	}
	if len(invoices) == 0 {
		return []BillingWAActivity{}, nil
	}

	custIDs := map[string]bool{}
	codes := []string{}
	for _, inv := range invoices {
		custIDs[strings.ToLower(inv.CustID)] = true
		codes = append(codes, inv.InvoiceCode)
	}
	custList := make([]string, 0, len(custIDs))
	for id := range custIDs {
		custList = append(custList, id)
	}

	// Nomor DAFTAR NOMOR: PPPoE username tanpa @domain = ID RunsNet.
	linked := map[string][]string{}
	lrows, err := s.pool.Query(ctx, `
		select lower(split_part(c.pppoe_username, '@', 1)), b.phone
		from bot_phones b
		join customers c on c.id = b.customer_id
		where lower(split_part(c.pppoe_username, '@', 1)) = any($1)`, custList)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var custID, phone string
		if err := lrows.Scan(&custID, &phone); err != nil {
			lrows.Close()
			return nil, err
		}
		linked[custID] = append(linked[custID], phone)
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return nil, err
	}

	// Pembayaran terbaru per invoice.
	payDate := map[string]*string{}
	payrows, err := s.pool.Query(ctx, `
		select invoice_code, pay_date from runsnet_payments
		where invoice_code = any($1) order by pay_date desc nulls last`, codes)
	if err != nil {
		return nil, err
	}
	for payrows.Next() {
		var code string
		var date *string
		if err := payrows.Scan(&code, &date); err != nil {
			payrows.Close()
			return nil, err
		}
		if _, ok := payDate[code]; !ok {
			payDate[code] = date
		}
	}
	payrows.Close()
	if err := payrows.Err(); err != nil {
		return nil, err
	}

	for i := range invoices {
		inv := &invoices[i]
		if due, start, ok := billingCycle(inv.ActiveDate, inv.Periode); ok {
			inv.Periode = &start
			inv.DueDate = &due
		}
		inv.PayDate = payDate[inv.InvoiceCode]
		inv.Phones = append(inv.Phones, linked[strings.ToLower(inv.CustID)]...)
	}

	sentKeys := map[string]bool{}
	srows, err := s.pool.Query(ctx, `
		select invoice_code, kind, phone from bot_invoice_notices
		where invoice_code = any($1)`, codes)
	if err != nil {
		return nil, err
	}
	for srows.Next() {
		var code, kind, phone string
		if err := srows.Scan(&code, &kind, &phone); err != nil {
			srows.Close()
			return nil, err
		}
		sentKeys[code+"|"+kind+"|"+phone] = true
	}
	srows.Close()
	if err := srows.Err(); err != nil {
		return nil, err
	}

	hours := [2]int{8, 20}
	var sendHours *string
	err = s.pool.QueryRow(ctx, `
		select value from bot_settings where key = 'send_hours'`).Scan(&sendHours)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if sendHours != nil {
		parts := strings.Split(*sendHours, "-")
		if len(parts) == 2 {
			start, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			end, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err1 == nil && err2 == nil {
				hours = [2]int{start, end}
			}
		}
	}

	planned := planBillingNotices(invoices, sentKeys, now, hours)
	out := make([]BillingWAActivity, 0, len(planned))
	for _, p := range planned {
		amount := p.Invoice.Amount
		if p.Kind == "reminder" {
			amount = p.Invoice.RemainingAmount
		}
		a := BillingWAActivity{
			InvoiceCode:   p.Invoice.InvoiceCode,
			Kind:          p.Kind,
			Phone:         p.Phone,
			CustID:        strPtr(p.Invoice.CustID),
			CustName:      strPtr(p.Invoice.CustName),
			Amount:        &amount,
			Status:        "Siap kirim",
			Detail:        strPtr(fmt.Sprintf("Jam kirim %02d.00–%02d.00 WIB", hours[0], hours[1])),
			InvoiceStatus: strPtr(p.Invoice.Status),
		}
		a.ID = "notice:" + billingKey(a)
		out = append(out, a)
	}
	return out, nil
}

func (s *BillingWAStore) claimRows(ctx context.Context) ([]BillingWAActivity, error) {
	rows, err := s.pool.Query(ctx, `
		select c.id::text, c.phone, c.status, c.amount::float8, c.reasons,
		       c.invoice_codes, c.paid_at, c.bank_ref, c.created_at,
		       coalesce(nullif(split_part(cu.pppoe_username, '@', 1), ''), i.cust_id),
		       coalesce(cu.name, i.cust_name), i.status
		from bot_payment_claims c
		left join customers cu on cu.id = c.customer_id
		left join runsnet_invoices i on i.invoice_code = (c.invoice_codes->>0)
		order by c.created_at desc limit $1`, billingWALimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BillingWAActivity{}
	for rows.Next() {
		var a BillingWAActivity
		var id, status string
		if err := rows.Scan(&id, &a.Phone, &status, &a.Amount, &a.Reasons,
			&a.InvoiceCodes, &a.PaidAt, &a.BankRef, &a.CreatedAt,
			&a.CustID, &a.CustName, &a.InvoiceStatus); err != nil {
			return nil, err
		}
		a.ID = "claim:" + id
		a.Kind = "proof"
		a.ClaimStatus = &status
		if len(a.InvoiceCodes) > 0 {
			a.InvoiceCode = a.InvoiceCodes[0]
		} else {
			a.InvoiceCode = "Bukti transfer"
		}
		if a.Reasons == nil {
			a.Reasons = []string{}
		}
		if a.InvoiceCodes == nil {
			a.InvoiceCodes = []string{}
		}
		switch status {
		case "verified":
			a.Status = "Terverifikasi"
		case "waiting_name":
			a.Status = "Menunggu nama"
		default:
			a.Status = "Perlu dicek"
		}
		if len(a.Reasons) > 0 {
			a.Detail = strPtr(strings.Join(a.Reasons, "; "))
		} else {
			a.Detail = strPtr("Bukti pembayaran pelanggan masuk")
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// InvoiceWA mengambil ketiga daftar untuk halaman Antrean Kirim.
func (s *BillingWAStore) InvoiceWA(ctx context.Context, now time.Time) (BillingWAData, error) {
	sent, err := s.sentRows(ctx)
	if err != nil {
		return BillingWAData{}, err
	}
	outbox, err := s.pendingOutbox(ctx)
	if err != nil {
		return BillingWAData{}, err
	}
	planned, err := s.plannedRows(ctx, now)
	if err != nil {
		return BillingWAData{}, err
	}
	claims, err := s.claimRows(ctx)
	if err != nil {
		return BillingWAData{}, err
	}
	pending := dedupBillingPending(append(outbox, planned...), sent)
	if sent == nil {
		sent = []BillingWAActivity{}
	}
	if pending == nil {
		pending = []BillingWAActivity{}
	}
	if claims == nil {
		claims = []BillingWAActivity{}
	}
	return BillingWAData{Sent: sent, Pending: pending, Claims: claims}, nil
}
