package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Batch 26 payment 6 endpoint Jalur A: GET/POST
// /api/payment-methods, DELETE
// /api/payment-methods/{id}, PUT
// /api/v1/kasir/customers, POST /api/bot/payment-proof,
// POST /api/bot/payment-proof/sync-kasir. Flag pecah 5
// literal "1" bawaan mati app-saja, urutan nyala risiko
// naik (sisa 109->103; rekonsiliasi usulan Explorer 4
// grup vs Pola 5 grup: baca metode bayar dipisah tulis
// rekening tujuan pola batch sebelumnya, payment-proof
// pencipta klaim+trigger+WA paling akhir):
// GO_PAYMENT_METHODS_READ (1, ->108),
// GO_PAYMENT_METHODS_WRITE (2, ->106),
// GO_KASIR_CUSTOMERS_PUT (1, ->105), GO_KASIR_SYNC (1,
// ->104), GO_BOT_PAYMENT_PROOF (1, ->103 terakhir). Go
// tidak membaca flag. Proxy sisipan per method, 502
// eksplisit tanpa fallback/retry (fallback sesudah Go
// memproses = trigger Kasir/WA dobel). Guard persis
// legacy: #1 sesi-saja readsOnly (api-key read boleh,
// peran user membaca nomor rekening Q2), #2-#4
// billing:manage, #5-#6 cpe:manage (nama timpang Q2,
// peran pemberi hari ini sama); api-key read ditolak
// mutasi 5/5 sebelum Origin/permission/body. Audit NOL
// 6/6 persis legacy (Q1 blocker flag: ubah rekening
// tujuan, upsert pelanggan Kasir, klaim
// verified/review, trigger Kasir, sync ulang tanpa
// baris audit; menambah audit = deviasi sadar
// keputusan pengguna, tidak ditambah diam-diam).
// Idempotensi payment-proof bertumpu image_hash unik +
// ON CONFLICT DO NOTHING (replay tidak settle/trigger/
// antre ulang) dan bank_ref unik (balapan ref sama bisa
// 500 klaim tertinggal persis legacy Q5); trigger Kasir
// tanpa kunci sisi NOC (ganda #5+#6/ulang #6 aman hanya
// bila Kasir idempoten per claimId, Q5). Dua mesin
// settle hidup bersama sampai Batch 31 (inbound Next
// proofByNameAny tetap legacy di DB sama, Q3): klaim
// verified lintas mesin bisa di-sync mesin lain, aturan
// cek di sini tiruan persis lib/bot/payment-proof.ts.
// Env Kasir KASIR_API_URL + KASIR_WEBHOOK_SECRET
// (fallback env NOC_PAYMENT_SECRET persis legacy;
// fallback secret TERTANAM tidak ada/tidak disalin)
// dibaca per panggilan dari env proses backend; belum
// ada di compose backend = Q6/Q7 blocker flag (env
// kosong = verified tanpa trigger persis legacy, rute
// Go selalu terdaftar + port backend terbuka =
// pelunasan langsung melewati flag). Struk PNG render
// Go stdlib setara isi/layout/warna + QR ECC M encoder
// sendiri (receipt_batch26.go); font Geist/logo
// next/og tidak persis tanpa dependensi baru (Q4
// deviasi tercatat, blocker flag payment-proof).
// Refresh RunsNet latar belakang sesudah cache paid
// persis legacy (fire-and-forget lepas ctx request,
// error ditelan; scrape basi bisa mengembalikan
// invoice unpaid Q8, tidak diperbaiki diam-diam).
// Log hanya templat path + kelas error; phone/
// imageHash/claimId/rekening/secret tidak masuk log.

type Batch26Store struct {
	base *Batch25Store

	// Env sumber env Kasir/brand/verify; kosong =
	// os.Getenv. Nilai tidak dicatat log.
	Env func(string) string
	// HTTPClient trigger Kasir; kosong = klien bawaan
	// dengan timeout ctx per panggilan (45 dtk legacy).
	HTTPClient *http.Client
	// KasirTimeout 0 = 45 detik legacy; tes mengecilkan.
	KasirTimeout time.Duration
	// Refresh fake tes refresh RunsNet latar belakang;
	// kosong = refreshRunsnet26 nyata (mock upstream di
	// tes PG lewat config RunsNet Batch 24).
	Refresh func(ctx context.Context, code string)
	// Now jam settle; kosong = jam Batch24Store.
	Now    func() time.Time
	Logger *slog.Logger
	// ReceiptRender fake tes gagal render struk; kosong
	// = renderReceiptPNG26 stdlib.
	ReceiptRender func(in receiptRenderInput26) ([]byte, error)
}

// NewBatch26Store membungkus Batch25Store yang SAMA:
// pool, config/login RunsNet, sesi live, dan kunci sync
// identik mesin Batch 24/25.
func NewBatch26Store(base *Batch25Store) *Batch26Store {
	return &Batch26Store{base: base}
}

// Base25 store bersama untuk bukti registrasi identik.
func (s *Batch26Store) Base25() *Batch25Store { return s.base }

func (s *Batch26Store) checkPool26() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool25()
}

func (s *Batch26Store) now26() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return s.base.now25()
}

func (s *Batch26Store) env26(key string) string {
	if s.Env != nil {
		return s.Env(key)
	}
	return os.Getenv(key)
}

// envBot26 persis helper env bot-invoice.service:
// literal \n jadi baris baru lalu trim.
func (s *Batch26Store) envBot26(key string) string {
	return strings.TrimSpace(strings.ReplaceAll(
		s.env26(key), `\n`, "\n"))
}

func (s *Batch26Store) logger26() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// --- payment-methods ---

type PaymentMethod26 struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	Name          string  `json:"name"`
	AccountNumber *string `json:"accountNumber"`
	AccountName   *string `json:"accountName"`
	// CreatedAt hanya respons POST returning() utuh;
	// GET legacy tidak memilihnya.
	CreatedAt *string `json:"createdAt,omitempty"`
}

type PaymentMethodInput26 struct {
	Kind          string
	Name          string
	AccountNumber *string
	AccountName   *string
}

// ListPaymentMethods26 persis listPaymentMethods:
// urut created_at naik tanpa tie-break kedua.
func (s *Batch26Store) ListPaymentMethods26(
	ctx context.Context) ([]PaymentMethod26, error) {
	if err := s.checkPool26(); err != nil {
		return nil, err
	}
	rows, err := s.base.base.pool.Query(ctx, `SELECT
		id::text, kind, name, account_number, account_name
		FROM payment_methods ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PaymentMethod26{}
	for rows.Next() {
		var m PaymentMethod26
		if err := rows.Scan(&m.ID, &m.Kind, &m.Name,
			&m.AccountNumber, &m.AccountName); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreatePaymentMethod26 insert + returning utuh
// (createdAt ISO persis serialisasi Date legacy).
func (s *Batch26Store) CreatePaymentMethod26(
	ctx context.Context,
	in PaymentMethodInput26) (PaymentMethod26, error) {
	if err := s.checkPool26(); err != nil {
		return PaymentMethod26{}, err
	}
	var m PaymentMethod26
	var created time.Time
	err := s.base.base.pool.QueryRow(ctx, `INSERT INTO
		payment_methods (kind, name, account_number,
		account_name) VALUES ($1,$2,$3,$4)
		RETURNING id::text, kind, name, account_number,
		account_name, created_at`,
		in.Kind, in.Name, in.AccountNumber,
		in.AccountName).Scan(&m.ID, &m.Kind, &m.Name,
		&m.AccountNumber, &m.AccountName, &created)
	if err != nil {
		return PaymentMethod26{}, err
	}
	iso := jsISOString26(created)
	m.CreatedAt = &iso
	return m, nil
}

// DeletePaymentMethod26 delete returning id; false =
// tidak ada (404 handler), DELETE ulang 404 persis.
func (s *Batch26Store) DeletePaymentMethod26(
	ctx context.Context, id string) (bool, error) {
	if err := s.checkPool26(); err != nil {
		return false, err
	}
	tag, err := s.base.base.pool.Exec(ctx,
		`DELETE FROM payment_methods WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// jsISOString26 Date.toISOString: UTC milidetik Z.
func jsISOString26(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// --- kasir customers PUT ---

type KasirCustomer26 struct {
	KasirID       string
	Name          string
	Phone         *string
	Address       *string
	PackageName   *string
	Price         *int64
	PppoeUsername *string
	Latitude      *float64
	Longitude     *float64
	KasirStatus   *string
	Overwrite     bool
}

type KasirUpsertResult26 struct {
	Received       int64 `json:"received"`
	FilledLocation int64 `json:"filledLocation"`
	FilledAddress  int64 `json:"filledAddress"`
	Overwritten    int64 `json:"overwritten"`
}

// UpsertKasirCustomers26 persis upsertKasirCustomers:
// satu transaksi, upsert semua kolom ditimpa excluded
// (termasuk null), isi lokasi/alamat kosong saja cocok
// PPPoE lower(split_part), lalu overwrite tanpa syarat
// kosong. Duplikat kasirId se-panggilan = error DB
// transaksi batal (500 handler) persis legacy.
func (s *Batch26Store) UpsertKasirCustomers26(
	ctx context.Context,
	input []KasirCustomer26) (KasirUpsertResult26, error) {
	if len(input) == 0 {
		return KasirUpsertResult26{}, nil
	}
	if err := s.checkPool26(); err != nil {
		return KasirUpsertResult26{}, err
	}
	pool := s.base.base.pool
	tx, err := pool.Begin(ctx)
	if err != nil {
		return KasirUpsertResult26{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var sb strings.Builder
	sb.WriteString(`INSERT INTO kasir_registrations
		(kasir_id, name, phone, address, package_name,
		price, pppoe_username, latitude, longitude,
		kasir_status) VALUES `)
	args := make([]any, 0, len(input)*10)
	ids := make([]string, 0, len(input))
	var overwriteIDs []string
	for i, r := range input {
		if i > 0 {
			sb.WriteString(",")
		}
		base := i * 10
		fmt.Fprintf(&sb,
			"($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base+1, base+2, base+3, base+4, base+5,
			base+6, base+7, base+8, base+9, base+10)
		args = append(args, r.KasirID, r.Name, r.Phone,
			r.Address, r.PackageName, r.Price,
			r.PppoeUsername, r.Latitude, r.Longitude,
			r.KasirStatus)
		ids = append(ids, r.KasirID)
		if r.Overwrite {
			overwriteIDs = append(overwriteIDs, r.KasirID)
		}
	}
	sb.WriteString(` ON CONFLICT (kasir_id) DO UPDATE SET
		name=EXCLUDED.name, phone=EXCLUDED.phone,
		address=EXCLUDED.address,
		package_name=EXCLUDED.package_name,
		price=EXCLUDED.price,
		pppoe_username=EXCLUDED.pppoe_username,
		latitude=EXCLUDED.latitude,
		longitude=EXCLUDED.longitude,
		kasir_status=EXCLUDED.kasir_status,
		updated_at=now()`)
	if _, err := tx.Exec(ctx, sb.String(), args...); err != nil {
		return KasirUpsertResult26{}, err
	}
	location, err := tx.Exec(ctx, `UPDATE customers c SET
		latitude=r.latitude, longitude=r.longitude,
		last_updated_at=now()
		FROM kasir_registrations r
		WHERE r.kasir_id = ANY($1)
		AND r.latitude IS NOT NULL
		AND r.longitude IS NOT NULL
		AND c.latitude IS NULL
		AND lower(split_part(c.pppoe_username,'@',1)) =
		lower(r.pppoe_username)`, ids)
	if err != nil {
		return KasirUpsertResult26{}, err
	}
	address, err := tx.Exec(ctx, `UPDATE customers c SET
		address=r.address, last_updated_at=now()
		FROM kasir_registrations r
		WHERE r.kasir_id = ANY($1)
		AND coalesce(btrim(r.address),'') <> ''
		AND coalesce(btrim(c.address),'') = ''
		AND lower(split_part(c.pppoe_username,'@',1)) =
		lower(r.pppoe_username)`, ids)
	if err != nil {
		return KasirUpsertResult26{}, err
	}
	var overwritten int64
	if len(overwriteIDs) > 0 {
		res, err := tx.Exec(ctx, `UPDATE customers c SET
			latitude=CASE WHEN r.latitude IS NOT NULL
			AND r.longitude IS NOT NULL THEN r.latitude
			ELSE c.latitude END,
			longitude=CASE WHEN r.latitude IS NOT NULL
			AND r.longitude IS NOT NULL THEN r.longitude
			ELSE c.longitude END,
			address=coalesce(nullif(btrim(r.address),''),
			c.address), last_updated_at=now()
			FROM kasir_registrations r
			WHERE r.kasir_id = ANY($1)
			AND lower(split_part(c.pppoe_username,'@',1)) =
			lower(r.pppoe_username)`, overwriteIDs)
		if err != nil {
			return KasirUpsertResult26{}, err
		}
		overwritten = res.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return KasirUpsertResult26{}, err
	}
	return KasirUpsertResult26{
		Received:       int64(len(input)),
		FilledLocation: location.RowsAffected(),
		FilledAddress:  address.RowsAffected(),
		Overwritten:    overwritten,
	}, nil
}

// --- cek murni bukti transfer (lib/bot/payment-proof) ---

const proofMaxAgeDays26 = 7

type ReceiptRead26 struct {
	Success          bool    `json:"success"`
	Amount           *int64  `json:"amount"`
	RecipientName    string  `json:"recipientName"`
	RecipientAccount string  `json:"recipientAccount"`
	SenderName       string  `json:"senderName"`
	Bank             string  `json:"bank"`
	Reference        string  `json:"reference"`
	PaidAt           *string `json:"paidAt"`
}

type bankAccount26 struct {
	accountName   *string
	accountNumber *string
}

type unpaidInvoice26 struct {
	code      string
	remaining float64
}

type proofCheck26 struct {
	ok       bool
	invoices []string
	paidAt   time.Time
	reasons  []string
}

var (
	wordsRe26  = regexp.MustCompile(`[^A-Z]+`)
	digitsRe26 = regexp.MustCompile(`\D+`)
	refRe26    = regexp.MustCompile(`[^A-Z0-9]`)
	paidAtRe26 = regexp.MustCompile(
		`^(\d{4}-\d{2}-\d{2})(?:[T ](\d{2}:\d{2}))?`)
)

func words26(s string) string {
	// JS toUpperCase: ß -> SS (Go ToUpper membiarkan ß).
	s = strings.ReplaceAll(s, "ß", "SS")
	return strings.TrimSpace(wordsRe26.ReplaceAllString(
		strings.ToUpper(s), " "))
}

func digits26(s string) string {
	return digitsRe26.ReplaceAllString(s, "")
}

func cleanRef26(s string) string {
	s = strings.ReplaceAll(s, "ß", "SS")
	return refRe26.ReplaceAllString(strings.ToUpper(s), "")
}

// wibToDate26 persis wibToDate + aturan Date ISO JS:
// bulan 1-12, hari 1-31 (luapan hari dalam bulan
// bergeser, mis. 2026-02-31 -> 3 Mar), jam 0-24
// (24 hanya :00), menit 0-59; selain itu null.
func wibToDate26(v *string) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	m := paidAtRe26.FindStringSubmatch(*v)
	if m == nil {
		return time.Time{}, false
	}
	date := m[1]
	hm := m[2]
	if hm == "" {
		hm = "12:00"
	}
	year, _ := strconv.Atoi(date[0:4])
	month, _ := strconv.Atoi(date[5:7])
	day, _ := strconv.Atoi(date[8:10])
	hour, _ := strconv.Atoi(hm[0:2])
	minute, _ := strconv.Atoi(hm[3:5])
	if month < 1 || month > 12 || day < 1 || day > 31 ||
		hour > 24 || minute > 59 ||
		(hour == 24 && minute != 0) {
		return time.Time{}, false
	}
	// time.Date menormalisasi luapan hari/jam persis JS.
	return time.Date(year, time.Month(month), day, hour,
		minute, 0, 0, time.FixedZone("WIB", 7*3600)), true
}

func recipientMatches26(r ReceiptRead26, a bankAccount26) bool {
	name := words26(r.RecipientName)
	own := ""
	if a.accountName != nil {
		own = words26(*a.accountName)
	}
	tail := digits26(r.RecipientAccount)
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	nameOk := len(name) >= 8 && own != "" &&
		(strings.HasPrefix(own, name) ||
			strings.HasPrefix(name, own))
	ownDigits := ""
	if a.accountNumber != nil {
		ownDigits = digits26(*a.accountNumber)
	}
	numberOk := len(tail) < 4 ||
		(strings.HasSuffix(ownDigits, tail) && ownDigits != "")
	return nameOk && numberOk
}

func invoicesForAmount26(amount float64,
	unpaid []unpaidInvoice26) []string {
	sum := 0.0
	for i, u := range unpaid {
		sum += u.remaining
		if sum == amount {
			out := make([]string, i+1)
			for j := 0; j <= i; j++ {
				out[j] = unpaid[j].code
			}
			return out
		}
		if sum > amount {
			return nil
		}
	}
	return nil
}

func checkProof26(r ReceiptRead26, accounts []bankAccount26,
	unpaid []unpaidInvoice26, now time.Time,
	referenceUsed bool) proofCheck26 {
	var reasons []string
	if !r.Success {
		reasons = append(reasons,
			"struk tidak menyatakan transaksi berhasil")
	}
	if len(accounts) == 0 {
		reasons = append(reasons,
			"rekening tujuan belum diatur di Metode bayar")
	} else {
		matched := false
		for _, a := range accounts {
			if recipientMatches26(r, a) {
				matched = true
				break
			}
		}
		if !matched {
			name := r.RecipientName
			if name == "" {
				name = "-"
			}
			reasons = append(reasons, strings.TrimSpace(
				fmt.Sprintf("penerima \"%s\" %s bukan rekening kita",
					name, r.RecipientAccount)))
		}
	}
	paidAt, paidOk := wibToDate26(r.PaidAt)
	if !paidOk {
		reasons = append(reasons,
			"tanggal transfer tidak terbaca")
	} else if paidAt.After(now.Add(10 * time.Minute)) {
		reasons = append(reasons,
			"tanggal transfer di masa depan")
	} else if now.Sub(paidAt) >
		proofMaxAgeDays26*24*time.Hour {
		reasons = append(reasons, fmt.Sprintf(
			"transfer lebih dari %d hari lalu",
			proofMaxAgeDays26))
	}
	if len(digits26(r.Reference)) < 6 {
		reasons = append(reasons,
			"no. transaksi tidak terbaca")
	} else if referenceUsed {
		reasons = append(reasons,
			"no. transaksi sudah pernah dipakai")
	}
	var invoices []string
	if r.Amount == nil || *r.Amount <= 0 {
		reasons = append(reasons, "nominal tidak terbaca")
	} else if len(unpaid) == 0 {
		reasons = append(reasons,
			"tidak ada tagihan yang belum dibayar")
	} else if invoices = invoicesForAmount26(
		float64(*r.Amount), unpaid); invoices == nil {
		reasons = append(reasons, fmt.Sprintf(
			"nominal %s tidak sama dengan tagihan",
			rupiah26(float64(*r.Amount))))
	}
	if len(reasons) == 0 && invoices != nil && paidOk {
		return proofCheck26{ok: true, invoices: invoices,
			paidAt: paidAt}
	}
	return proofCheck26{reasons: reasons}
}

func amountOnly26(reasons []string) bool {
	if len(reasons) == 0 {
		return false
	}
	for _, r := range reasons {
		if !strings.HasPrefix(r, "nominal Rp") {
			return false
		}
	}
	return true
}

// amountGap26 >0 kurang, <0 lebih, nil pas/tak terbaca.
func amountGap26(amount *int64,
	unpaid []unpaidInvoice26) *float64 {
	if amount == nil || *amount == 0 || len(unpaid) == 0 {
		return nil
	}
	amt := float64(*amount)
	if amt < unpaid[0].remaining {
		gap := unpaid[0].remaining - amt
		return &gap
	}
	sum := 0.0
	for _, u := range unpaid {
		if sum+u.remaining > amt {
			break
		}
		sum += u.remaining
	}
	if sum == amt {
		return nil
	}
	gap := sum - amt
	return &gap
}

func gapText26(paid int64, gap float64) string {
	if gap > 0 {
		return fmt.Sprintf("Transfer yang kami terima %s, "+
			"tagihannya %s, jadi masih *kurang %s*. "+
			"Silakan transfer kekurangannya lalu kirim "+
			"buktinya di sini ya, nanti kami gabungkan "+
			"otomatis.", rupiah26(float64(paid)),
			rupiah26(float64(paid)+gap), rupiah26(gap))
	}
	return fmt.Sprintf("Transfer yang kami terima %s, "+
		"*lebih %s* dari tagihan %s. Petugas kami cek "+
		"dulu ya.", rupiah26(float64(paid)),
		rupiah26(-gap), rupiah26(float64(paid)+gap))
}

// groupID26 toLocaleString id-ID bilangan bulat:
// pemisah ribuan titik, tanda minus di depan.
func groupID26(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	out := strings.Join(parts, ".")
	if neg {
		return "-" + out
	}
	return out
}

// rupiah26 persis rupiah lib/bot/invoice:
// Rp + Math.round + grouping id-ID.
func rupiah26(n float64) string {
	return "Rp" + groupID26(int64(math.Floor(n+0.5)))
}

// jsSlice26 String.slice(0,n) satuan code unit UTF-16;
// belahan pasangan surrogate jadi U+FFFD (JS lone
// surrogate tidak terwakili string Go, deviasi tepi).
func jsSlice26(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			if units < n {
				return s[:i] + "�"
			}
			return s[:i]
		}
		units += w
	}
	return s
}

// --- trigger Kasir (lib/bot/kasir-payment.ts) ---

type KasirInvoice26 struct {
	Code   string `json:"code"`
	Amount int64  `json:"amount"`
}

type kasirPayload26 struct {
	claimID       string
	customerCode  string
	customerName  string
	nocCustomerID string
	phone         string
	invoices      []KasirInvoice26
	amount        int64
	bank          string
	bankRef       string
	paidAt        string
}

// KasirInvoiceResult26 item results Kasir diteruskan
// mentah persis legacy (kunci asing ikut), field
// terbaca untuk cache lokal + pesan.
type KasirInvoiceResult26 struct {
	InvoiceCode   string
	RunsnetStatus string
	RunsnetRef    string
	Message       string
	hasMessage    bool
	Raw           json.RawMessage
}

func (r KasirInvoiceResult26) MarshalJSON() ([]byte, error) {
	if len(r.Raw) > 0 {
		return r.Raw, nil
	}
	obj := NewObj()
	obj.Set("invoiceCode", r.InvoiceCode)
	obj.Set("runsnetStatus", r.RunsnetStatus)
	return json.Marshal(obj)
}

type KasirTriggerResult26 struct {
	Configured bool                   `json:"configured"`
	OK         bool                   `json:"ok"`
	AllPaid    bool                   `json:"allPaid"`
	Results    []KasirInvoiceResult26 `json:"results"`
	Message    string                 `json:"message"`
}

func kasirFail26(configured bool, msg string) KasirTriggerResult26 {
	return KasirTriggerResult26{Configured: configured,
		Results: []KasirInvoiceResult26{}, Message: msg}
}

// jsString26 String(v) JS untuk nilai JSON.
func jsString26(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return jsNumberString26(t)
	case []any:
		parts := make([]string, len(t))
		for i, el := range t {
			if el == nil {
				parts[i] = ""
			} else {
				parts[i] = jsString26(el)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// jsNumberString26 Number.toString untuk nilai umum
// (bilangan bulat tanpa desimal; pecahan terpendek).
func jsNumberString26(n float64) string {
	if math.IsNaN(n) {
		return "NaN"
	}
	if math.IsInf(n, 1) {
		return "Infinity"
	}
	if math.IsInf(n, -1) {
		return "-Infinity"
	}
	if n == math.Trunc(n) && math.Abs(n) < 1e21 {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return strconv.FormatFloat(n, 'g', -1, 64)
}

func jsTruthy26(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	default:
		return true
	}
}

// kasirConfig26 readKasirConfig: url trim; secret
// KASIR_WEBHOOK_SECRET || NOC_PAYMENT_SECRET (semantik
// || JS: string kosong jatuh fallback, spasi tidak)
// lalu trim. Fallback tertanam tidak disalin.
func (s *Batch26Store) kasirConfig26() (string, string) {
	secret := s.env26("KASIR_WEBHOOK_SECRET")
	if secret == "" {
		secret = s.env26("NOC_PAYMENT_SECRET")
	}
	return strings.TrimSpace(s.env26("KASIR_API_URL")),
		strings.TrimSpace(secret)
}

var trailingSlash26 = regexp.MustCompile(`/+$`)

// validateKasirURL26 (P2-1 Galang, deviasi aman
// tercatat): KASIR_API_URL wajib https (secret +
// PII tidak plaintext), kecuali http loopback
// lokal (localhost/127.0.0.0/8/::1, untuk mock/
// Kasir lokal tercatat); userinfo/query/fragment/
// opaque/backslash/host kosong ditolak sebelum
// panggilan apa pun, jadi secret nol terkirim ke
// URL salah konfigurasi/metadata. Legacy fetch
// menerima semua; URL sah https sukses tidak
// berubah perilakunya.
func validateKasirURL26(raw string) (*url.URL, bool) {
	if strings.Contains(raw, "\\") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil ||
		u.Opaque != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" ||
		u.RawFragment != "" {
		return nil, false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		host := u.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") &&
			(ip == nil || !ip.IsLoopback()) {
			return nil, false
		}
	default:
		return nil, false
	}
	return u, true
}

// kasirHTTPClient26 (P2-1): salinan klien dengan
// Proxy nil (env proxy tidak mengalihkan secret/
// PII; transport bawaan/custom *http.Transport
// di-clone, RoundTripper suntikan tes dipertahankan)
// dan redirect hanya sama skema+host+path persis
// endpoint awal tanpa userinfo/query/fragment,
// maks 20: downgrade https->http se-host dan
// pindah path se-host ditolak sebelum secret/body
// terkirim ulang (deviasi aman; legacy fetch
// mengikuti redirect apa pun).
func kasirHTTPClient26(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	clone := *client
	switch tr := clone.Transport.(type) {
	case nil:
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			ct := dt.Clone()
			ct.Proxy = nil
			clone.Transport = ct
		}
	case *http.Transport:
		ct := tr.Clone()
		ct.Proxy = nil
		clone.Transport = ct
	}
	clone.CheckRedirect = func(r *http.Request,
		via []*http.Request) error {
		if len(via) >= 20 {
			return errors.New("terlalu banyak redirect")
		}
		first := via[0].URL
		if r.URL.User != nil || r.URL.RawQuery != "" ||
			r.URL.ForceQuery || r.URL.Fragment != "" ||
			!strings.EqualFold(r.URL.Scheme, first.Scheme) ||
			!strings.EqualFold(r.URL.Host, first.Host) ||
			r.URL.Path != first.Path {
			return errors.New("redirect trigger Kasir ditolak")
		}
		return nil
	}
	return &clone
}

// triggerKasir26 persis triggerKasirPayment: env
// kosong configured:false tanpa panggilan; POST
// {url}/api/whatsapp (tidak didobel) header
// x-noc-secret, timeout 45 dtk, tanpa retry; gagal
// apa pun ok:false pesan saja. Deviasi aman:
// validasi URL + redirect sama skema/host/path +
// Proxy nil (P2-1, lihat helper di atas), pesan
// error jaringan dipetakan pesan Node
// ("fetch failed"/timeout) tanpa URL/host bocor,
// badan respons dibatasi 4 MiB.
func (s *Batch26Store) triggerKasir26(ctx context.Context,
	p kasirPayload26) KasirTriggerResult26 {
	baseURL, secret := s.kasirConfig26()
	baseURL = trailingSlash26.ReplaceAllString(
		strings.TrimSpace(baseURL), "")
	if baseURL == "" || secret == "" {
		return kasirFail26(false,
			"KASIR_API_URL / KASIR_WEBHOOK_SECRET belum diatur di NOC")
	}
	parsed, valid := validateKasirURL26(baseURL)
	if !valid {
		// Shaping sama gagal jaringan legacy, tanpa
		// URL/host/secret bocor dan nol panggilan.
		return kasirFail26(true,
			"Gagal menghubungi API Kasir: fetch failed")
	}
	parsed.Path = trailingSlash26.ReplaceAllString(
		parsed.Path, "")
	if !strings.HasSuffix(parsed.Path, "/api/whatsapp") {
		parsed.Path += "/api/whatsapp"
	}
	parsed.RawPath = ""
	endpoint := parsed.String()
	codes := make([]string, len(p.invoices))
	for i, inv := range p.invoices {
		codes[i] = inv.Code
	}
	bodyObj := NewObj()
	bodyObj.Set("action", "noc-verified-payment")
	bodyObj.Set("claimId", p.claimID)
	bodyObj.Set("customerCode", p.customerCode)
	bodyObj.Set("customerName", p.customerName)
	bodyObj.Set("nocCustomerId", p.nocCustomerID)
	bodyObj.Set("phone", p.phone)
	bodyObj.Set("invoices", p.invoices)
	bodyObj.Set("invoiceCodes", codes)
	bodyObj.Set("amount", p.amount)
	bodyObj.Set("bank", p.bank)
	bodyObj.Set("bankRef", p.bankRef)
	bodyObj.Set("paidAt", p.paidAt)
	body, err := json.Marshal(bodyObj)
	if err != nil {
		return kasirFail26(true,
			"Gagal menghubungi API Kasir: fetch failed")
	}
	timeout := s.KasirTimeout
	if timeout == 0 {
		timeout = 45 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx,
		http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return kasirFail26(true,
			"Gagal menghubungi API Kasir: fetch failed")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-noc-secret", secret)
	res, err := kasirHTTPClient26(s.HTTPClient).Do(req)
	if err != nil {
		msg := "fetch failed"
		if errors.Is(err, context.DeadlineExceeded) ||
			reqCtx.Err() == context.DeadlineExceeded {
			msg = "The operation was aborted due to timeout"
		}
		return kasirFail26(true,
			"Gagal menghubungi API Kasir: "+msg)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return kasirFail26(true, fmt.Sprintf(
			"Kasir membalas HTTP %d non-JSON", res.StatusCode))
	}
	var data any = map[string]any{}
	if len(raw) > 0 { // whitespace saja: JSON.parse legacy gagal -> non-JSON
		parsed, perr := ParseJSJSON(raw)
		if perr != nil {
			return kasirFail26(true, fmt.Sprintf(
				"Kasir membalas HTTP %d non-JSON",
				res.StatusCode))
		}
		data = parsed
	}
	if data == nil {
		// Legacy data.ok pada null melempar TypeError
		// tertangkap catch yang sama.
		return kasirFail26(true, "Gagal menghubungi API "+
			"Kasir: Cannot read properties of null "+
			"(reading 'ok')")
	}
	dataObj, _ := data.(*Obj)
	get := func(key string) (any, bool) {
		if dataObj == nil {
			return nil, false
		}
		return dataObj.Get(key)
	}
	okVal, _ := get("ok")
	if res.StatusCode < 200 || res.StatusCode >= 300 ||
		okVal == false {
		errMsg := fmt.Sprintf("HTTP %d", res.StatusCode)
		if ev, seen := get("error"); seen {
			if es, isStr := ev.(string); isStr {
				errMsg = es
			}
		}
		return kasirFail26(true,
			"Kasir menolak permintaan ("+errMsg+")")
	}
	var rawResults []any
	if rv, seen := get("results"); seen {
		if arr, isArr := rv.([]any); isArr {
			rawResults = arr
		}
	}
	results := []KasirInvoiceResult26{}
	for _, item := range rawResults {
		if item == nil {
			return kasirFail26(true, "Gagal menghubungi "+
				"API Kasir: Cannot read properties of "+
				"null (reading 'runsnetStatus')")
		}
		itemRaw, _ := json.Marshal(item)
		parsed := KasirInvoiceResult26{Raw: itemRaw}
		if io2, isObj := item.(*Obj); isObj {
			if v, seen := io2.Get("invoiceCode"); seen &&
				jsTruthy26(v) {
				if str, isStr := v.(string); isStr {
					parsed.InvoiceCode = str
				}
			}
			if v, seen := io2.Get("runsnetStatus"); seen {
				parsed.RunsnetStatus = jsString26(v)
				if v == nil {
					parsed.RunsnetStatus = ""
				}
			}
			if v, seen := io2.Get("runsnetRef"); seen &&
				jsTruthy26(v) {
				parsed.RunsnetRef = jsString26(v)
			}
			if v, seen := io2.Get("message"); seen &&
				jsTruthy26(v) {
				parsed.Message = jsString26(v)
				parsed.hasMessage = true
			}
		}
		results = append(results, parsed)
	}
	allPaidVal, _ := get("allPaid")
	allPaid := allPaidVal == true && len(results) > 0
	if allPaid {
		for _, r := range results {
			if r.RunsnetStatus != "success" {
				allPaid = false
				break
			}
		}
	}
	message := ""
	if allPaid {
		refs := make([]string, len(results))
		for i, r := range results {
			refs[i] = r.RunsnetRef
			if refs[i] == "" {
				refs[i] = r.InvoiceCode
			}
		}
		message = "Tercatat LUNAS di Kasir & PAID di " +
			"RunsNet (" + strings.Join(refs, ", ") + ")"
	} else {
		for _, r := range results {
			if r.RunsnetStatus != "success" && r.hasMessage {
				message = r.Message
				break
			}
		}
		if message == "" {
			// Legacy firstErr message kosong/absen jatuh
			// ke kalimat bawaan (||).
			message = "Tercatat di Kasir, tetapi status " +
				"RunsNet belum PAID"
		}
	}
	return KasirTriggerResult26{Configured: true, OK: true,
		AllPaid: allPaid, Results: results, Message: message}
}

func formatKasirSyncNotice26(res KasirTriggerResult26) string {
	if res.AllPaid {
		return "LUNAS otomatis di Kasir + RunsNet " +
			"(isolir/billing otomatis diperbarui)."
	}
	if !res.Configured {
		return "Sinkron otomatis ke Kasir belum aktif " +
			"(KASIR_API_URL/KASIR_WEBHOOK_SECRET kosong); " +
			"mohon catat di RunsNet."
	}
	return "Sinkron otomatis ke Kasir/RunsNet belum " +
		"selesai (" + res.Message + "); mohon cek di " +
		"Kasir/RunsNet."
}

// --- settle / payment-proof ---

type ProofInput26 struct {
	Phone     string
	Name      *string
	ImageHash string
	Read      ReceiptRead26
}

type ProofReply26 struct {
	Text        string  `json:"text"`
	AdminNotice *string `json:"adminNotice,omitempty"`
	Done        bool    `json:"done"`
}

type customer26 struct {
	id   string
	name string
	code string
}

func (s *Batch26Store) customerByID26(ctx context.Context,
	id string) (*customer26, error) {
	var c customer26
	err := s.base.base.pool.QueryRow(ctx, `SELECT
		id::text, name, split_part(pppoe_username,'@',1)
		FROM customers WHERE id=$1`, id).Scan(
		&c.id, &c.name, &c.code)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Batch26Store) verifiedProofInvoices26(
	ctx context.Context) (map[string]bool, error) {
	rows, err := s.base.base.pool.Query(ctx, `SELECT
		invoice_codes FROM bot_payment_claims
		WHERE status='verified'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var codes []string
		_ = json.Unmarshal(raw, &codes)
		for _, code := range codes {
			out[code] = true
		}
	}
	return out, rows.Err()
}

// unpaidOf26 tagihan belum lunas tertua dulu tanpa
// yang sudah dilunasi klaim verified.
func (s *Batch26Store) unpaidOf26(ctx context.Context,
	code string) ([]unpaidInvoice26, error) {
	done, err := s.verifiedProofInvoices26(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.base.base.pool.Query(ctx, `SELECT
		invoice_code, remaining_amount::float8
		FROM runsnet_invoices
		WHERE lower(cust_id)=lower($1) AND status<>'paid'
		ORDER BY due_date ASC`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []unpaidInvoice26{}
	for rows.Next() {
		var u unpaidInvoice26
		if err := rows.Scan(&u.code, &u.remaining); err != nil {
			return nil, err
		}
		if u.remaining > 0 && !done[u.code] {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// lastProof26 catatan status bukti terbaru pelanggan
// untuk balasan replay.
func (s *Batch26Store) lastProof26(ctx context.Context,
	customerID string) (string, bool, error) {
	var amount *int64
	var status string
	var reasonsRaw []byte
	var code string
	err := s.base.base.pool.QueryRow(ctx, `SELECT
		p.amount, p.status, p.reasons, c.pppoe_username
		FROM bot_payment_claims p
		INNER JOIN customers c ON c.id=p.customer_id
		WHERE p.customer_id=$1
		AND p.created_at > 'epoch'::timestamptz
		ORDER BY p.created_at DESC LIMIT 1`,
		customerID).Scan(&amount, &status, &reasonsRaw, &code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if status == "verified" {
		return "Bukti itu sudah *terverifikasi* dan bukti " +
			"lunasnya sudah kami kirim di chat ini. ✅", true, nil
	}
	var reasons []string
	_ = json.Unmarshal(reasonsRaw, &reasons)
	var gap *float64
	if amountOnly26(reasons) {
		unpaid, err := s.unpaidOf26(ctx,
			strings.Split(code, "@")[0])
		if err != nil {
			return "", false, err
		}
		gap = amountGap26(amount, unpaid)
	}
	if gap == nil || amount == nil || *amount == 0 {
		return "Bukti itu sedang dicek petugas, nanti " +
			"kami kabari di chat ini.", true, nil
	}
	return gapText26(*amount, *gap), true, nil
}

// applyPaidBillingLocally26 cache lokal sesudah
// trigger, best-effort persis legacy: invoice success
// jadi paid, tanpa tunggakan lain billing lunas +
// isolir jadi Active, refresh RunsNet latar belakang
// tidak ditunggu error ditelan.
func (s *Batch26Store) applyPaidBillingLocally26(
	ctx context.Context, c *customer26,
	kasirSync KasirTriggerResult26) {
	var paidCodes []string
	anySuccess := false
	for _, r := range kasirSync.Results {
		if r.RunsnetStatus == "success" {
			anySuccess = true
			// Result success tanpa invoiceCode tidak
			// masuk update cache, tetapi legacy tetap
			// lanjut cek tunggakan + refresh latar
			// belakang (paidCodes [undefined] update
			// no-op; gerbang korpus Batch 26).
			if r.InvoiceCode != "" {
				paidCodes = append(paidCodes, r.InvoiceCode)
			}
		}
	}
	if !anySuccess || s == nil || s.base == nil ||
		s.base.base == nil || s.base.base.pool == nil {
		return
	}
	pool := s.base.base.pool
	if err := func() error {
		if _, err := pool.Exec(ctx, `UPDATE
			runsnet_invoices SET status='paid',
			remaining_amount=0
			WHERE invoice_code = ANY($1)`, paidCodes); err != nil {
			return err
		}
		var still string
		err := pool.QueryRow(ctx, `SELECT invoice_code
			FROM runsnet_invoices
			WHERE lower(cust_id)=lower($1)
			AND status<>'paid' AND remaining_amount>0
			LIMIT 1`, c.code).Scan(&still)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := pool.Exec(ctx, `UPDATE customers
				SET billing_status='lunas' WHERE id=$1`,
				c.id); err != nil {
				return err
			}
			if _, err := pool.Exec(ctx, `UPDATE
				runsnet_customers SET status='Active',
				connectivity='Terhubung'
				WHERE lower(cust_id)=lower($1)
				AND lower(status)='isolir'`, c.code); err != nil {
				return err
			}
		}
		// Refresh latar belakang lepas ctx request agar
		// tidak mati saat respons terkirim.
		refreshCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), 10*time.Minute)
		go func() {
			defer cancel()
			if s.Refresh != nil {
				s.Refresh(refreshCtx, c.code)
				return
			}
			_, _ = s.refreshRunsnet26(refreshCtx, c.code)
		}()
		return nil
	}(); err != nil {
		s.logger26().Warn(
			"cache billing lokal sesudah Kasir gagal",
			"errorClass", fmt.Sprintf("%T", err))
	}
}

// settle26 persis settle legacy: cek, gabungan partial
// nominal-saja, review/verified tersimpan sebelum
// trigger, trigger Kasir, cache lokal, struk + antre
// WA, balasan + adminNotice.
func (s *Batch26Store) settle26(ctx context.Context,
	claimID string, c *customer26, phone string,
	r ReceiptRead26, userID, note string) (ProofReply26, error) {
	pool := s.base.base.pool
	ref := cleanRef26(r.Reference)
	used := false
	if ref != "" {
		var id string
		err := pool.QueryRow(ctx, `SELECT id::text FROM
			bot_payment_claims WHERE bank_ref=$1
			AND id<>$2`, ref, claimID).Scan(&id)
		switch {
		case err == nil:
			used = true
		case errors.Is(err, pgx.ErrNoRows):
		default:
			return ProofReply26{}, err
		}
	}
	methods, err := s.ListPaymentMethods26(ctx)
	if err != nil {
		return ProofReply26{}, err
	}
	var accounts []bankAccount26
	for _, m := range methods {
		if m.Kind == "bank" {
			accounts = append(accounts, bankAccount26{
				m.AccountName, m.AccountNumber})
		}
	}
	unpaid, err := s.unpaidOf26(ctx, c.code)
	if err != nil {
		return ProofReply26{}, err
	}
	now := s.now26()
	check := checkProof26(r, accounts, unpaid, now, used)
	type partial struct {
		id     string
		amount *int64
	}
	var merged []partial
	if !check.ok && amountOnly26(check.reasons) {
		rows, err := pool.Query(ctx, `SELECT id::text,
			amount, reasons FROM bot_payment_claims
			WHERE customer_id=$1 AND status='review'
			AND id<>$2 AND created_at>$3`,
			c.id, claimID,
			now.Add(-proofMaxAgeDays26*24*time.Hour))
		if err != nil {
			return ProofReply26{}, err
		}
		var partials []partial
		for rows.Next() {
			var p partial
			var reasonsRaw []byte
			if err := rows.Scan(&p.id, &p.amount,
				&reasonsRaw); err != nil {
				rows.Close()
				return ProofReply26{}, err
			}
			var reasons []string
			_ = json.Unmarshal(reasonsRaw, &reasons)
			if p.amount != nil && *p.amount != 0 &&
				amountOnly26(reasons) {
				partials = append(partials, p)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return ProofReply26{}, err
		}
		rows.Close()
		var earlier int64
		for _, p := range partials {
			earlier += *p.amount
		}
		if earlier != 0 {
			bothRead := r
			total := earlier
			if r.Amount != nil {
				total += *r.Amount
			}
			bothRead.Amount = &total
			both := checkProof26(bothRead, accounts,
				unpaid, now, used)
			if both.ok || amountOnly26(both.reasons) {
				check, merged = both, partials
			}
		}
	}
	var paid int64
	if r.Amount != nil {
		paid = *r.Amount
	}
	for _, p := range merged {
		paid += *p.amount
	}
	who := fmt.Sprintf("%s (ID %s, %s)", c.name, c.code, phone)
	amountText := "nominal tak terbaca"
	if r.Amount != nil && *r.Amount != 0 {
		amountText = rupiah26(float64(*r.Amount))
	}
	joined := ""
	if len(merged) > 0 {
		joined = fmt.Sprintf(" (digabung dengan %d bukti "+
			"sebelumnya, total %s)", len(merged),
			rupiah26(float64(paid)))
	}
	bankText := r.Bank
	if bankText == "" {
		bankText = "?"
	}
	if !check.ok {
		reasonsJSON, _ := json.Marshal(check.reasons)
		var bankRef *string
		if !used && ref != "" {
			bankRef = &ref
		}
		if _, err := pool.Exec(ctx, `UPDATE
			bot_payment_claims SET customer_id=$2,
			status='review', reasons=$3::jsonb, bank_ref=$4
			WHERE id=$1`, claimID, c.id,
			string(reasonsJSON), bankRef); err != nil {
			return ProofReply26{}, err
		}
		var gap *float64
		if amountOnly26(check.reasons) {
			paidPtr := paid
			gap = amountGap26(&paidPtr, unpaid)
		}
		detail := "Petugas kami cek dulu sebentar ya, " +
			"nanti kami kabari lewat WhatsApp ini."
		if gap != nil {
			detail = gapText26(paid, *gap)
		}
		notice := fmt.Sprintf("🧾 BUKTI TRANSFER perlu "+
			"dicek — %s, %s via %s%s: %s.%s", who,
			amountText, bankText, joined,
			strings.Join(check.reasons, "; "), note)
		return ProofReply26{
			Done: true,
			Text: fmt.Sprintf("🙏 Terima kasih, Kak %s! "+
				"Bukti transfernya sudah kami terima.\n"+
				"%s 😊", c.name, detail),
			AdminNotice: &notice,
		}, nil
	}
	codesJSON, _ := json.Marshal(check.invoices)
	if _, err := pool.Exec(ctx, `UPDATE bot_payment_claims
		SET customer_id=$2, status='verified',
		reasons='[]'::jsonb, bank_ref=$3,
		invoice_codes=$4::jsonb, paid_at=$5
		WHERE id=$1`, claimID, c.id, ref,
		string(codesJSON), check.paidAt); err != nil {
		return ProofReply26{}, err
	}
	for _, p := range merged {
		if _, err := pool.Exec(ctx, `UPDATE
			bot_payment_claims SET status='verified',
			reasons='[]'::jsonb, invoice_codes=$2::jsonb,
			paid_at=$3 WHERE id=$1`, p.id,
			string(codesJSON), check.paidAt); err != nil {
			return ProofReply26{}, err
		}
	}
	invoiceItems := make([]KasirInvoice26, len(check.invoices))
	for i, code := range check.invoices {
		var remaining float64
		for _, u := range unpaid {
			if u.code == code {
				remaining = u.remaining
				break
			}
		}
		invoiceItems[i] = KasirInvoice26{Code: code,
			Amount: int64(math.Floor(remaining + 0.5))}
	}
	kasirSync := s.triggerKasir26(ctx, kasirPayload26{
		claimID: claimID, customerCode: c.code,
		customerName: c.name, nocCustomerID: c.id,
		phone: phone, invoices: invoiceItems,
		amount: paid, bank: r.Bank, bankRef: ref,
		paidAt: jsISOString26(check.paidAt),
	})
	s.applyPaidBillingLocally26(ctx, c, kasirSync)
	receipt, err := s.receiptMessage26(ctx, receiptInput26{
		kind: "transfer", code: check.invoices[0],
		custName: c.name, custID: c.code, amount: paid,
		paidAt:  check.paidAt,
		method:  jsSlice26("Transfer "+r.Bank, 40),
		cashier: "Verifikasi otomatis",
	}, phone, userID)
	if err != nil {
		return ProofReply26{}, err
	}
	var mediaBase64, mediaMime, fileName *string
	if receipt.base64 != "" {
		mediaBase64 = &receipt.base64
		mime := "image/png"
		mediaMime = &mime
		name := "bukti-lunas-" + receipt.code + ".png"
		fileName = &name
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wa_outbox
		(phone, text, media_base64, media_mime, file_name,
		ref, created_by) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		phone, receipt.caption, mediaBase64, mediaMime,
		fileName, "proof:"+claimID, userID); err != nil {
		return ProofReply26{}, err
	}
	text := fmt.Sprintf("✅ Terima kasih banyak, Kak %s! "+
		"Pembayaran %s sudah kami cek dan *cocok*.\n"+
		"🧾 Bukti lunasnya kami kirim sebentar lagi ya. 🙏",
		c.name, rupiah26(float64(paid)))
	if kasirSync.AllPaid {
		text = fmt.Sprintf("✅ Terima kasih banyak, Kak %s! "+
			"Pembayaran %s sudah kami cek, *cocok*, dan "+
			"sudah tercatat lunas di sistem billing kami.\n"+
			"🧾 Bukti lunasnya kami kirim sebentar lagi "+
			"ya. 🙏", c.name, rupiah26(float64(paid)))
	}
	notice := fmt.Sprintf("✅ BUKTI TRANSFER terverifikasi "+
		"otomatis — %s, %s via %s (no. %s)%s untuk %s. %s",
		who, amountText, bankText, ref, joined,
		strings.Join(check.invoices, ", "),
		formatKasirSyncNotice26(kasirSync))
	if receipt.skip != "" {
		notice += " Gambar bukti lunas gagal: " +
			receipt.skip + "."
	}
	notice += note
	return ProofReply26{Done: true, Text: text,
		AdminNotice: &notice}, nil
}

// HandlePaymentProof26 persis handlePaymentProofAny:
// insert klaim onConflictDoNothing image_hash, replay
// balas status lama tanpa settle/trigger/antre ulang,
// nomor terikat settle, belum terikat sesi proof_name.
func (s *Batch26Store) HandlePaymentProof26(
	ctx context.Context, in ProofInput26,
	userID string) (ProofReply26, error) {
	if err := s.checkPool26(); err != nil {
		return ProofReply26{}, err
	}
	pool := s.base.base.pool
	var boundID *string
	err := pool.QueryRow(ctx, `SELECT customer_id::text
		FROM bot_phones WHERE phone=$1`, in.Phone).Scan(&boundID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ProofReply26{}, err
	}
	status := "waiting_name"
	if boundID != nil {
		status = "review"
	}
	readJSON, _ := json.Marshal(in.Read)
	var claimID string
	err = pool.QueryRow(ctx, `INSERT INTO
		bot_payment_claims (phone, status, amount,
		image_hash, read) VALUES ($1,$2,$3,$4,$5::jsonb)
		ON CONFLICT (image_hash) DO NOTHING
		RETURNING id::text`, in.Phone, status,
		in.Read.Amount, in.ImageHash,
		string(readJSON)).Scan(&claimID)
	if errors.Is(err, pgx.ErrNoRows) {
		var oldCustomerID *string
		err := pool.QueryRow(ctx, `SELECT
			customer_id::text FROM bot_payment_claims
			WHERE image_hash=$1`, in.ImageHash).Scan(
			&oldCustomerID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return ProofReply26{}, err
		}
		text := "🙏 Bukti transfer ini sudah kami terima " +
			"sebelumnya, Kak."
		if oldCustomerID != nil {
			noteText, found, err := s.lastProof26(ctx,
				*oldCustomerID)
			if err != nil {
				return ProofReply26{}, err
			}
			if found {
				text += "\n" + noteText
			}
		}
		text += "\nKalau ada yang belum beres, ketik " +
			"*ADMIN* ya."
		return ProofReply26{Done: true, Text: text}, nil
	}
	if err != nil {
		return ProofReply26{}, err
	}
	if boundID != nil {
		c, err := s.customerByID26(ctx, *boundID)
		if err != nil {
			return ProofReply26{}, err
		}
		if c != nil {
			return s.settle26(ctx, claimID, c, in.Phone,
				in.Read, userID, "")
		}
	}
	dataJSON, _ := json.Marshal(map[string]string{
		"claimId": claimID, "tries": "0"})
	if _, err := pool.Exec(ctx, `INSERT INTO bot_sessions
		(phone, state, data, updated_at)
		VALUES ($1,'proof_name',$2::jsonb,$3)
		ON CONFLICT (phone) DO UPDATE SET
		state='proof_name', data=$2::jsonb,
		updated_at=$3`, in.Phone, string(dataJSON),
		s.now26()); err != nil {
		return ProofReply26{}, err
	}
	greeting := ", Kak"
	if in.Name != nil && *in.Name != "" {
		greeting = ", Kak " + jsSlice26(*in.Name, 40)
	}
	return ProofReply26{
		Done: false,
		Text: "🙏 Terima kasih" + greeting + "! Bukti " +
			"transfernya sudah kami terima.\nNomor ini " +
			"belum terdaftar di sistem kami. Boleh tahu " +
			"*nama yang didaftarkan untuk WiFi* waktu " +
			"pemasangan dulu? (atau *ID pelanggan* kalau " +
			"Kakak tahu) 😊",
	}, nil
}

// --- sync-kasir ---

type SyncKasirItem26 struct {
	ClaimID      string               `json:"claimId"`
	Customer     string               `json:"customer"`
	InvoiceCodes []string             `json:"invoiceCodes"`
	Result       KasirTriggerResult26 `json:"result"`
}

type claimRow26 struct {
	id           string
	phone        string
	customerID   *string
	amount       *int64
	bankRef      *string
	readRaw      []byte
	invoiceCodes []string
	paidAt       *time.Time
	createdAt    time.Time
}

// SyncVerifiedClaims26 persis
// syncVerifiedClaimsToKasirAny: claimId satu klaim
// verified tanpa cek masih-unpaid; tanpa claimId 20
// verified terbaru lewati yang invoicenya sudah paid
// semua/tanpa customer/invoice; sekuensial per klaim.
func (s *Batch26Store) SyncVerifiedClaims26(
	ctx context.Context,
	claimID *string) ([]SyncKasirItem26, error) {
	if err := s.checkPool26(); err != nil {
		return nil, err
	}
	pool := s.base.base.pool
	query := `SELECT id::text, phone, customer_id::text,
		amount, bank_ref, read, invoice_codes, paid_at,
		created_at FROM bot_payment_claims
		WHERE status='verified'`
	var args []any
	if claimID != nil {
		query += ` AND id=$1`
		args = append(args, *claimID)
	} else {
		query += ` ORDER BY created_at DESC LIMIT 20`
	}
	rows, err := pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var claims []claimRow26
	for rows.Next() {
		var cl claimRow26
		var codesRaw []byte
		if err := rows.Scan(&cl.id, &cl.phone,
			&cl.customerID, &cl.amount, &cl.bankRef,
			&cl.readRaw, &codesRaw, &cl.paidAt,
			&cl.createdAt); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(codesRaw, &cl.invoiceCodes)
		claims = append(claims, cl)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := []SyncKasirItem26{}
	for _, cl := range claims {
		if cl.customerID == nil || len(cl.invoiceCodes) == 0 {
			continue
		}
		c, err := s.customerByID26(ctx, *cl.customerID)
		if err != nil {
			return nil, err
		}
		if c == nil {
			continue
		}
		if claimID == nil {
			var code string
			err := pool.QueryRow(ctx, `SELECT invoice_code
				FROM runsnet_invoices
				WHERE invoice_code = ANY($1)
				AND status<>'paid' LIMIT 1`,
				cl.invoiceCodes).Scan(&code)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		type invRow struct {
			amount    float64
			remaining float64
		}
		invByCode := map[string]invRow{}
		invRows, err := pool.Query(ctx, `SELECT
			invoice_code, amount::float8,
			remaining_amount::float8 FROM runsnet_invoices
			WHERE invoice_code = ANY($1)`, cl.invoiceCodes)
		if err != nil {
			return nil, err
		}
		for invRows.Next() {
			var code string
			var row invRow
			if err := invRows.Scan(&code, &row.amount,
				&row.remaining); err != nil {
				invRows.Close()
				return nil, err
			}
			if _, seen := invByCode[code]; !seen {
				invByCode[code] = row
			}
		}
		if err := invRows.Err(); err != nil {
			invRows.Close()
			return nil, err
		}
		invRows.Close()
		invoices := make([]KasirInvoice26, len(cl.invoiceCodes))
		var sumInvoices int64
		for i, code := range cl.invoiceCodes {
			row := invByCode[code]
			base := row.remaining
			if base == 0 {
				base = row.amount
			}
			amt := int64(math.Floor(base + 0.5))
			if amt <= 0 {
				var claimAmount int64
				if cl.amount != nil {
					claimAmount = *cl.amount
				}
				amt = int64(math.Floor(
					float64(claimAmount)/
						float64(len(cl.invoiceCodes)) + 0.5))
			}
			invoices[i] = KasirInvoice26{Code: code, Amount: amt}
			sumInvoices += amt
		}
		bank := ""
		if parsed, perr := ParseJSJSON(cl.readRaw); perr == nil {
			if obj, isObj := parsed.(*Obj); isObj {
				if v, seen := obj.Get("bank"); seen &&
					jsTruthy26(v) {
					bank = jsString26(v)
				}
			}
		}
		amount := sumInvoices
		if cl.amount != nil {
			amount = *cl.amount
		}
		bankRef := ""
		if cl.bankRef != nil {
			bankRef = *cl.bankRef
		}
		paidAt := cl.createdAt
		if cl.paidAt != nil {
			paidAt = *cl.paidAt
		}
		result := s.triggerKasir26(ctx, kasirPayload26{
			claimID: cl.id, customerCode: c.code,
			customerName: c.name, nocCustomerID: c.id,
			phone: cl.phone, invoices: invoices,
			amount: amount, bank: bank, bankRef: bankRef,
			paidAt: jsISOString26(paidAt),
		})
		s.applyPaidBillingLocally26(ctx, c, result)
		out = append(out, SyncKasirItem26{
			ClaimID: cl.id, Customer: c.name,
			InvoiceCodes: cl.invoiceCodes, Result: result})
	}
	return out, nil
}

// --- refresh RunsNet latar belakang ---

// scrapeRowsSearch26 scrapeRunsnetRows25 varian
// search + maks 1 halaman persis refresh legacy
// scrapeRunsnetInvoices(session,1,search): assert
// kelengkapan tetap (total >100 = gagal).
func (s *Batch26Store) scrapeRowsSearch26(
	ctx context.Context, cfg runsnetConfig, session, path,
	label, search string,
	parseRow func(row any, cell func(int) any) bool) error {
	pull := s.base.base.pull
	params := buildDtParams(0, 100)
	params.Set("search[value]", search)
	res, err := pull.rfetch(ctx, http.MethodPost,
		cfg.url+path, map[string]string{
			"Cookie":           "PHPSESSID=" + session,
			"Content-Type":     "application/x-www-form-urlencoded; charset=UTF-8",
			"X-Requested-With": "XMLHttpRequest",
			"User-Agent":       runsnetUserAgent,
		}, params.Encode())
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		status := res.StatusCode
		drainAndClose(res)
		return fmt.Errorf("Gagal memuat %s RunsNet HTTP %d",
			label, status)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body,
		runsnetPageCap+1))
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
		return nil
	}
	total := 0.0
	if rawTotal, seen := obj.vals["recordsFiltered"]; seen {
		total = jsNumberValue(rawTotal)
	}
	rows, empty, err := jsPageRows(obj.vals["data"])
	if err != nil {
		return err
	}
	if !empty {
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
	}
	if !math.IsInf(total, 0) && 100 < total {
		return fmt.Errorf("Data %s RunsNet tidak lengkap: "+
			"%d dari %s baris terbaca.",
			assertLabel25(label), 100, runsnetJSNumber(total))
	}
	return nil
}

// refreshRunsnet26 persis refreshRunsnetInvoicesAny:
// kunci sync berjalan = false tanpa panggilan; sesi
// live cache 10 menit bersama Batch 24, gagal scrape
// coba sekali login baru; invoice+payment halaman 1
// search kode lalu upsert (cust_id tidak ditimpa).
// Urutan invoice lalu payment sekuensial (legacy
// Promise.all; hasil DB sama, gagal = nol upsert).
func (s *Batch26Store) refreshRunsnet26(ctx context.Context,
	search string) (bool, error) {
	base := s.base
	base.syncMu.Lock()
	running := base.syncRunning
	base.syncMu.Unlock()
	if running {
		return false, nil
	}
	pool := base.base.pool
	for _, fresh := range []bool{false, true} {
		base.syncMu.Lock()
		running = base.syncRunning
		base.syncMu.Unlock()
		if running {
			return false, nil
		}
		var cfg runsnetConfig
		var session string
		if fresh || base.base.liveSess == nil ||
			s.now26().Sub(base.base.liveSess.at) >
				liveSessionTTL24 {
			var err error
			cfg, err = base.base.pull.resolveRunsnetConfig(ctx)
			if err != nil {
				return false, err
			}
			session, err = base.base.pull.loginRunsnet(ctx, cfg)
			if err != nil {
				return false, err
			}
			base.base.liveSess = &liveSession24{
				id: session, url: cfg.url, at: s.now26()}
		} else {
			var err error
			cfg, err = base.base.pull.resolveRunsnetConfig(ctx)
			if err != nil {
				return false, err
			}
			session = base.base.liveSess.id
			cfg.url = base.base.liveSess.url
		}
		err := func() error {
			var invoices []parsedInvoice25
			invPath := "/view/model/previewc/query/invoice.php?data1=&data2=&data3=&data4=&data5=&target=" +
				url.QueryEscape(cfg.target)
			if err := s.scrapeRowsSearch26(ctx, cfg, session,
				invPath, "invoice", search,
				func(row any, cell func(int) any) bool {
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
					invoices = append(invoices,
						parsedInvoice25{
							invoiceCode:     code,
							custID:          stripHTML(cell(2)),
							custName:        stripHTML(cell(3)),
							periode:         stripHTML(cell(4)),
							dueDate:         stripHTML(cell(5)),
							amount:          amount,
							remainingAmount: remaining,
							agent:           stripHTML(cell(8)),
							status:          status,
							fileURL:         hrefAttr25(cell(10)),
						})
					return true
				}); err != nil {
				return err
			}
			var payments []parsedPayment25
			payPath := "/view/model/previewc/query/payment.php?data1=01/01/2020&data2=" +
				url.QueryEscape(paymentTo25(s.now26())) +
				"&data4=&target=" + url.QueryEscape(cfg.target)
			if err := s.scrapeRowsSearch26(ctx, cfg, session,
				payPath, "payment", search,
				func(row any, cell func(int) any) bool {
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
					payments = append(payments,
						parsedPayment25{
							paymentCode: code,
							invoiceCode: invoiceCode,
							custID:      stripHTML(cell(3)),
							custName:    stripHTML(cell(4)),
							periode:     stripHTML(cell(5)),
							payDate:     stripHTML(cell(6)),
							amount:      parseCurrency25(cell(7)),
							method:      stripHTML(cell(8)),
							agent:       stripHTML(cell(9)),
							operator:    stripHTML(cell(10)),
						})
					return true
				}); err != nil {
				return err
			}
			for _, inv := range invoices {
				if _, err := pool.Exec(ctx, `INSERT INTO
					runsnet_invoices (invoice_code, cust_id,
					cust_name, periode, due_date, amount,
					remaining_amount, agent, status,
					file_url, synced_at)
					VALUES ($1,$2,$3,$4,$5,$6::numeric,
					$7::numeric,$8,$9,$10,$11)
					ON CONFLICT (invoice_code) DO UPDATE SET
					cust_name=EXCLUDED.cust_name,
					periode=EXCLUDED.periode,
					due_date=EXCLUDED.due_date,
					amount=EXCLUDED.amount,
					remaining_amount=EXCLUDED.remaining_amount,
					agent=EXCLUDED.agent,
					status=EXCLUDED.status,
					file_url=EXCLUDED.file_url,
					synced_at=EXCLUDED.synced_at`,
					inv.invoiceCode, inv.custID, inv.custName,
					inv.periode, inv.dueDate,
					moneyParam25(inv.amount),
					moneyParam25(inv.remainingAmount),
					inv.agent, inv.status, inv.fileURL,
					s.now26()); err != nil {
					return err
				}
			}
			for _, pay := range payments {
				if _, err := pool.Exec(ctx, `INSERT INTO
					runsnet_payments (payment_code,
					invoice_code, cust_id, cust_name,
					periode, pay_date, amount, method,
					agent, operator, synced_at)
					VALUES ($1,$2,$3,$4,$5,$6,$7::numeric,
					$8,$9,$10,$11)
					ON CONFLICT (payment_code) DO UPDATE SET
					invoice_code=EXCLUDED.invoice_code,
					cust_name=EXCLUDED.cust_name,
					periode=EXCLUDED.periode,
					pay_date=EXCLUDED.pay_date,
					amount=EXCLUDED.amount,
					method=EXCLUDED.method,
					agent=EXCLUDED.agent,
					operator=EXCLUDED.operator,
					synced_at=EXCLUDED.synced_at`,
					pay.paymentCode, pay.invoiceCode,
					pay.custID, pay.custName, pay.periode,
					pay.payDate, moneyParam25(pay.amount),
					pay.method, pay.agent, pay.operator,
					s.now26()); err != nil {
					return err
				}
			}
			return nil
		}()
		if err == nil {
			return true, nil
		}
		if fresh {
			return false, err
		}
	}
	return false, nil
}
