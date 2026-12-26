package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 29 bot mutasi non-inbound 11 endpoint Jalur A,
// flag mati: 6 grup Next urutan nyala
// GO_BOT_WRITE_SESSIONS (sessions POST) ->88,
// GO_BOT_WRITE_PHONES (phones POST+DELETE) ->86,
// GO_BOT_WRITE_SETTINGS (settings PUT) ->85,
// GO_BOT_WRITE_QUERY (audit/history/inbox POST) ->82,
// GO_BOT_WRITE_NOTICES (notices+receipts POST) ->80,
// GO_BOT_WRITE_OUTBOX (outbox POST+retry) ->78
// terakhir; sisa 89->78/370 bila semua menyala. Hanya
// literal "1" app-saja, backend tidak membaca flag.
// Guard cpe:manage 9 vs billing:manage 2 (receipts,
// settings) persis legacy, api-key read ditolak mutasi
// guard fondasi. Audit ada 5 (audit itu sendiri,
// retry, phones DELETE, sessions, settings), nol 6
// (history, inbox, notices, outbox, phones POST,
// receipts) persis legacy: insert audit langsung
// audit_log tanpa sanitizeAuditDetail, sesudah mutasi
// tanpa transaksi (audit gagal = 500, mutasi sudah
// berlaku) — Q3 blocker flag, bukan diperbaiki diam-
// diam. Transaksi sungguhan hanya history + phones
// POST (advisory lock). Nol idempotency-key 11/11:
// replay notices ok:false, settings/sessions resume
// nyaris idempoten, audit/history/inbox/receipts/
// retry menggandakan efek (Q2). Proxy 502 eksplisit
// tanpa fallback/retry, status sah Go diteruskan.
// Cap proxy+Go: 16 KiB grup kecil, 8 MiB query
// (inbox media base64 sah +-6,99 juta char + teks;
// audit detail tak terbatas legacy lewat cap = 413
// tercatat Q7, payload sah inbox tidak dipotong).
// Timeout proxy 15 dtk (ctx Go 12). Retry/DELETE
// phones body dibuang proxy persis legacy.
// BETTER_AUTH_SECRET backend whitelist kosong compose
// (sudah ada Batch 28, nilai app tidak disalin; Q8
// nilai efektif app=backend sama untuk QR receipts).
// Log hanya templat path + kelas error, nol PII.

type Batch29Store struct {
	base *Batch28Store
	// Now jam mutasi (history TTL, pause, retry 7 hari,
	// outbox sent_at, settings updated_at); kosong =
	// jam Batch28Store.
	Now func() time.Time
}

func NewBatch29Store(base *Batch28Store) *Batch29Store {
	return &Batch29Store{base: base}
}

func (s *Batch29Store) Base28() *Batch28Store { return s.base }

func (s *Batch29Store) checkPool29() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool28()
}

func (s *Batch29Store) pool29() *pgxpool.Pool {
	return s.base.base.base.base.pool
}

func (s *Batch29Store) now29() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return s.base.now28()
}

func (s *Batch29Store) audit29(ctx context.Context,
	userID, action, target string, detail any) error {
	raw, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = s.pool29().Exec(ctx, `INSERT INTO audit_log
		(user_id, action, target, detail)
		VALUES ($1,$2,$3,$4::jsonb)`,
		userID, action, target, string(raw))
	return err
}

// --- #1 audit ---

// BotAudit29 persis botAuditAny: satu insert mentah.
func (s *Batch29Store) BotAudit29(ctx context.Context,
	userID, action, target string, detail any,
	detailLoneSurrogate bool) error {
	if err := s.checkPool29(); err != nil {
		return err
	}
	// Lone surrogate di detail ditolak jsonb legacy
	// (500, nol baris); handler mendeteksi dari raw body
	// karena decode Go mengubahnya jadi U+FFFD.
	if detailLoneSurrogate {
		return errors.New("lone surrogate di detail audit")
	}
	return s.audit29(ctx, userID, action, target, detail)
}

// --- #2 history + fondasi appendBotReply ---

// appendHistory29 persis appendHistory engine.ts:
// basis hanya bila turn terakhir <=15 menit, turn
// whitespace dibuang, teks slice 500 code unit UTF-16,
// maks 12 turn. Turn lama dipertahankan apa adanya
// (Obj urutan kunci + field asing utuh).
func appendHistory29(history []any, text string,
	now time.Time) []any {
	base := []any{}
	if len(history) > 0 {
		last, _ := history[len(history)-1].(*Obj)
		atStr := ""
		if last != nil {
			if v, ok := last.Get("at"); ok {
				atStr, _ = v.(string)
			}
		}
		lastAt, err := time.Parse(time.RFC3339Nano, atStr)
		if err == nil && now.Sub(lastAt) <= 15*time.Minute {
			base = history
			if len(base) > 12 {
				base = base[len(base)-12:]
			}
		}
	}
	out := append([]any{}, base...)
	if fase1.JSTrim(text) != "" {
		turn := NewObj()
		turn.Set("r", "b")
		turn.Set("t", jsSlice26(text, 500))
		turn.Set("at", jsISOString26(now))
		out = append(out, turn)
	}
	if len(out) > 12 {
		out = out[len(out)-12:]
	}
	if out == nil {
		out = []any{}
	}
	return out
}

// appendBotReply29 persis appendBotReplyAny: satu
// transaksi select FOR UPDATE + upsert; konflik hanya
// history diperbarui, updated_at tidak ikut (janggal
// legacy dipertahankan).
// historySliceSplitsSurrogate29: slice(0,500) UTF-16
// membelah pasangan surrogate (astral mulai di code
// unit 499) menghasilkan lone surrogate yang ditolak
// jsonb PostgreSQL legacy (500, nol turn tertulis);
// Go meniru hasil itu, bukan U+FFFD diam-diam.
func historySliceSplitsSurrogate29(text string) bool {
	if fase1.JSTrim(text) == "" {
		return false
	}
	units := 0
	for _, r := range text {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > 500 {
			return units < 500
		}
		units += w
	}
	return false
}

func (s *Batch29Store) appendBotReply29(ctx context.Context,
	phone, text string, textLoneSurrogate bool) error {
	if textLoneSurrogate || historySliceSplitsSurrogate29(text) {
		return errors.New("lone surrogate hasil slice history")
	}
	now := s.now29()
	tx, err := s.pool29().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT history FROM bot_sessions
		WHERE phone=$1 FOR UPDATE`, phone).Scan(&raw)
	var history []any
	if err == nil {
		parsed, perr := ParseJSJSON(raw)
		if perr != nil {
			return perr
		}
		if arr, ok := parsed.([]any); ok {
			history = arr
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	next := appendHistory29(history, text, now)
	rawNext, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_sessions
		(phone, history, updated_at) VALUES ($1,$2::jsonb,$3)
		ON CONFLICT (phone) DO UPDATE
		SET history=EXCLUDED.history`,
		phone, string(rawNext), now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Batch29Store) AppendHistory29(ctx context.Context,
	phone, text string, textLoneSurrogate bool) error {
	if err := s.checkPool29(); err != nil {
		return err
	}
	return s.appendBotReply29(ctx, phone, text, textLoneSurrogate)
}

// --- #3 inbox ---

type InboxInput29 struct {
	Phone       string
	Name        *string
	Text        string
	MediaBase64 *string
	MediaMime   *string
	FileName    *string
}

func (s *Batch29Store) SaveInbox29(ctx context.Context,
	in InboxInput29) (int64, error) {
	if err := s.checkPool29(); err != nil {
		return 0, err
	}
	var id int64
	err := s.pool29().QueryRow(ctx, `INSERT INTO wa_inbox
		(phone, name, text, media_base64, media_mime, file_name)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		in.Phone, in.Name, in.Text, in.MediaBase64,
		in.MediaMime, in.FileName).Scan(&id)
	return id, err
}

// --- #4 notices ---

// MarkNotice29 persis markInvoiceNoticeSentAny: tiga
// tulis tanpa transaksi, konflik PK = false tanpa
// langkah berikut.
func (s *Batch29Store) MarkNotice29(ctx context.Context,
	invoiceCode, kind, phone, caption string,
	captionLoneSurrogate bool) (bool, error) {
	if err := s.checkPool29(); err != nil {
		return false, err
	}
	var got string
	err := s.pool29().QueryRow(ctx, `INSERT INTO
		bot_invoice_notices (invoice_code, kind, phone)
		VALUES ($1,$2,$3) ON CONFLICT DO NOTHING
		RETURNING invoice_code`,
		invoiceCode, kind, phone).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := s.pool29().Exec(ctx, `INSERT INTO
		bot_sessions (phone) VALUES ($1)
		ON CONFLICT DO NOTHING`, phone); err != nil {
		return false, err
	}
	if err := s.appendBotReply29(ctx, phone, caption, captionLoneSurrogate); err != nil {
		return false, err
	}
	return true, nil
}

// --- #5 outbox + #6 retry ---

// MarkOutbox29 persis markWaOutboxAny: update hanya
// pending attempts<3; kosong = nil (404 handler).
func (s *Batch29Store) MarkOutbox29(ctx context.Context,
	id string, ok bool, errText *string) (*string, error) {
	if err := s.checkPool29(); err != nil {
		return nil, err
	}
	var status string
	var err error
	if ok {
		err = s.pool29().QueryRow(ctx, `UPDATE wa_outbox
			SET status='sent', sent_at=$2, error=NULL,
			media_base64=NULL
			WHERE id=$1 AND status='pending' AND attempts<3
			RETURNING status`, id, s.now29()).Scan(&status)
	} else {
		msg := "gagal kirim"
		if errText != nil {
			msg = *errText
		}
		err = s.pool29().QueryRow(ctx, `UPDATE wa_outbox
			SET attempts=attempts+1, error=$2,
			status=CASE WHEN attempts+1>=3
				THEN 'failed' ELSE 'pending' END,
			media_base64=CASE WHEN attempts+1>=3
				THEN NULL ELSE media_base64 END
			WHERE id=$1 AND status='pending' AND attempts<3
			RETURNING status`, id, msg).Scan(&status)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &status, nil
}

// RetryOutbox29 persis retryFailedOutboxAny: update
// massal failed 7 hari + audit terpisah (juga count 0).
func (s *Batch29Store) RetryOutbox29(ctx context.Context,
	userID string) (int, error) {
	if err := s.checkPool29(); err != nil {
		return 0, err
	}
	since := s.now29().Add(-7 * 24 * time.Hour)
	rows, err := s.pool29().Query(ctx, `UPDATE wa_outbox
		SET status='pending', attempts=0, error=NULL
		WHERE status='failed' AND created_at>=$1
		RETURNING id::text`, since)
	if err != nil {
		return 0, err
	}
	count := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		count++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	detail := NewObj()
	detail.Set("count", float64(count))
	if err := s.audit29(ctx, userID, "wa_outbox_retry",
		"wa_outbox", detail); err != nil {
		return 0, err
	}
	return count, nil
}

// --- #7 phones POST + #8 DELETE ---

type AddPhoneResult29 struct {
	Found  bool // pelanggan ada & tunggal
	Name   string
	OK     bool
	Reason string // taken|full
	Role   string
}

var customerCodeRe29 = regexp.MustCompile(`^[\w.-]{2,64}$`)

// AddPhone29 persis customerOf + addPhone: code trim+
// lower regex service gagal/ambigu/tidak ada = Found
// false (404 handler); transaksi advisory lock per
// pelanggan, taken sebelum full, primary pertama.
func (s *Batch29Store) AddPhone29(ctx context.Context,
	code, phone string) (AddPhoneResult29, error) {
	if err := s.checkPool29(); err != nil {
		return AddPhoneResult29{}, err
	}
	clean := strings.ToLower(fase1.JSTrim(code))
	if !customerCodeRe29.MatchString(clean) {
		return AddPhoneResult29{}, nil
	}
	rows, err := s.pool29().Query(ctx, `SELECT id::text, name
		FROM customers
		WHERE lower(split_part(pppoe_username,'@',1))=$1
		LIMIT 2`, clean)
	if err != nil {
		return AddPhoneResult29{}, err
	}
	var found []struct{ id, name string }
	for rows.Next() {
		var r struct{ id, name string }
		if err := rows.Scan(&r.id, &r.name); err != nil {
			rows.Close()
			return AddPhoneResult29{}, err
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return AddPhoneResult29{}, err
	}
	if len(found) != 1 {
		return AddPhoneResult29{}, nil
	}
	customerID, name := found[0].id, found[0].name
	tx, err := s.pool29().Begin(ctx)
	if err != nil {
		return AddPhoneResult29{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtext($1))`,
		customerID); err != nil {
		return AddPhoneResult29{}, err
	}
	phoneRows, err := tx.Query(ctx, `SELECT phone, role
		FROM bot_phones WHERE customer_id=$1`, customerID)
	if err != nil {
		return AddPhoneResult29{}, err
	}
	n, hasPrimary := 0, false
	for phoneRows.Next() {
		var p, role string
		if err := phoneRows.Scan(&p, &role); err != nil {
			phoneRows.Close()
			return AddPhoneResult29{}, err
		}
		n++
		if role == "primary" {
			hasPrimary = true
		}
	}
	phoneRows.Close()
	if err := phoneRows.Err(); err != nil {
		return AddPhoneResult29{}, err
	}
	var takenID string
	err = tx.QueryRow(ctx, `SELECT customer_id::text
		FROM bot_phones WHERE phone=$1`, phone).Scan(&takenID)
	if err == nil {
		return AddPhoneResult29{Found: true, Name: name,
			Reason: "taken"}, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return AddPhoneResult29{}, err
	}
	if n >= 3 {
		return AddPhoneResult29{Found: true, Name: name,
			Reason: "full"}, tx.Commit(ctx)
	}
	role := "primary"
	if hasPrimary {
		role = "member"
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_phones
		(phone, customer_id, role) VALUES ($1,$2,$3)`,
		phone, customerID, role); err != nil {
		// Balapan lintas pelanggan: PK phone menahan,
		// unique violation = 500 generik persis legacy.
		return AddPhoneResult29{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AddPhoneResult29{}, err
	}
	return AddPhoneResult29{Found: true, Name: name,
		OK: true, Role: role}, nil
}

// RemovePhone29 persis removeBotPhoneByPhoneAny:
// select, delete returning, promosi tertua, audit —
// tanpa transaksi.
func (s *Batch29Store) RemovePhone29(ctx context.Context,
	phone, userID string) (bool, error) {
	if err := s.checkPool29(); err != nil {
		return false, err
	}
	var customerID string
	err := s.pool29().QueryRow(ctx, `SELECT customer_id::text
		FROM bot_phones WHERE phone=$1`, phone).Scan(&customerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var deleted string
	err = s.pool29().QueryRow(ctx, `DELETE FROM bot_phones
		WHERE customer_id=$1 AND phone=$2 RETURNING phone`,
		customerID, phone).Scan(&deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := s.pool29().Exec(ctx, `
		UPDATE bot_phones SET role='primary'
		WHERE phone=(SELECT phone FROM bot_phones
			WHERE customer_id=$1 ORDER BY created_at LIMIT 1)
		AND NOT EXISTS (SELECT 1 FROM bot_phones
			WHERE customer_id=$1 AND role='primary')`,
		customerID); err != nil {
		return false, err
	}
	detail := NewObj()
	detail.Set("phone", phone)
	if err := s.audit29(ctx, userID, "bot_phone_removed",
		customerID, detail); err != nil {
		return false, err
	}
	return true, nil
}

// --- #9 receipts ---

type ResendReceipt29 struct {
	ID        string  `json:"id"`
	To        string  `json:"to"`
	Ref       *string `json:"ref"`
	Status    string  `json:"status"`
	Error     *string `json:"error"`
	CreatedAt string  `json:"createdAt"`
	SentAt    *string `json:"sentAt"`
	Image     *string `json:"image"`
}

// receiptCaption29 persis receiptCaption kedua kind
// (cashier tanpa company: alamat/telepon absen pada
// kirim ulang). Transfer memakai receiptCaption26.
func receiptCaption29(r receiptInput26, packageName *string,
	brand string) string {
	if r.kind == "transfer" {
		return receiptCaption26(r, packageName, brand)
	}
	compName := brand
	if compName == "" {
		compName = "PT Net Synergy Inovate"
	}
	pkg := "Internet"
	if packageName != nil && *packageName != "" {
		pkg = *packageName
	}
	custID := r.custID
	if custID == "" {
		custID = "-"
	}
	method := r.method
	if method == "" {
		method = "Cash / Tunai"
	}
	cashier := r.cashier
	if cashier == "" {
		cashier = "Admin Kasir"
	}
	return "🧾 *BUKTI PEMBAYARAN RESMI*\n" +
		"*" + strings.ToUpper(compName) + "*\n" +
		"-----------------------------------\n\n" +
		"Yth. Bapak/Ibu *" + r.custName + "*,\n" +
		"Terima kasih! Pembayaran tagihan internet Anda telah " +
		"berhasil kami terima dan dinyatakan *LUNAS*.\n\n" +
		"📋 *RINCIAN PEMBAYARAN:*\n" +
		"• *No. Invoice:* `" + r.code + "`\n" +
		"• *Waktu Bayar:* " + wibDateTime26(r.paidAt) + "\n" +
		"• *ID Pelanggan / PPPoE:* `" + custID + "`\n" +
		"• *Paket Layanan:* *" + pkg + "*\n" +
		"• *Total Dibayar:* *" + rupiahKasir26(r.amount) + "*\n" +
		"• *Metode Bayar:* " + method + "\n" +
		"• *Status Transaksi:* ✅ *LUNAS (TERVERIFIKASI)*\n" +
		"• *Kasir / Penerima:* " + cashier + "\n\n" +
		"-----------------------------------\n" +
		"💡 *Status Layanan:*\n" +
		"Koneksi internet Anda *AKTIF*. Jika sempat mengalami " +
		"kendala sebelumnya, mohon restart router/modem Anda " +
		"selama 1 menit.\n\n" +
		"Simpan pesan WhatsApp ini sebagai bukti pembayaran " +
		"resmi yang sah.\n\n" +
		"Salam hangat,\n" +
		"*" + compName + "*"
}

// ResendReceipt29 persis resendReceiptAny +
// receiptMessageForWa + queueWaMessage: baca struk,
// upsert wa_receipts, render PNG lunas (gagal = skip
// pesan error mentah, caption tetap), antre wa_outbox
// pending baru tiap POST (WA dobel replay, Q4).
// Nil = kode tidak ada (404 handler).
func (s *Batch29Store) ResendReceipt29(ctx context.Context,
	code, userID string) (*ResendReceipt29, error) {
	if err := s.checkPool29(); err != nil {
		return nil, err
	}
	base26 := s.base.base
	var (
		kind, phone, custName       string
		custID, packageName, method *string
		cashier                     *string
		amount                      int64
		paidAt                      time.Time
	)
	err := s.pool29().QueryRow(ctx, `SELECT kind, phone,
		cust_id, cust_name, package_name, amount, paid_at,
		method, cashier FROM wa_receipts WHERE code=$1`,
		code).Scan(&kind, &phone, &custID, &custName,
		&packageName, &amount, &paidAt, &method, &cashier)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := receiptInput26{kind: kind, code: code,
		custName: custName, packageName: packageName,
		amount: amount, paidAt: paidAt}
	if custID != nil {
		r.custID = *custID
	}
	if method != nil {
		r.method = *method
	}
	if cashier != nil {
		r.cashier = *cashier
	}
	var rn *receiptInvoice26
	if r.custID != "" {
		rn, err = base26.runsnetInvoiceForReceipt26(ctx, r.custID)
		if err != nil {
			return nil, err
		}
	}
	pkg := r.packageName
	if rn != nil && rn.serviceProfile != nil &&
		*rn.serviceProfile != "" {
		pkg = rn.serviceProfile
	}
	if pkg != nil && *pkg == "" {
		pkg = nil
	}
	brand, err := base26.botBrand26(ctx)
	if err != nil {
		return nil, err
	}
	caption := receiptCaption29(r, pkg, brand)
	var custPtr, methodPtr, cashierPtr *string
	if r.custID != "" {
		custPtr = &r.custID
	}
	if r.method != "" {
		methodPtr = &r.method
	}
	if r.cashier != "" {
		cashierPtr = &r.cashier
	}
	var periode, periodEnd, dueDate *string
	if rn != nil {
		periode, periodEnd, dueDate = rn.periode,
			rn.periodEnd, rn.dueDate
	}
	var savedID string
	err = s.pool29().QueryRow(ctx, `INSERT INTO wa_receipts
		(code, kind, phone, cust_id, cust_name,
		 package_name, amount, paid_at, method, cashier,
		 periode, period_end, due_date, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (code) DO UPDATE SET
		kind=EXCLUDED.kind, phone=EXCLUDED.phone,
		cust_id=EXCLUDED.cust_id,
		cust_name=EXCLUDED.cust_name,
		package_name=EXCLUDED.package_name,
		amount=EXCLUDED.amount, paid_at=EXCLUDED.paid_at,
		method=EXCLUDED.method, cashier=EXCLUDED.cashier,
		periode=EXCLUDED.periode,
		period_end=EXCLUDED.period_end,
		due_date=EXCLUDED.due_date,
		created_by=EXCLUDED.created_by
		RETURNING id::text`,
		r.code, r.kind, phone, custPtr, r.custName, pkg,
		r.amount, r.paidAt, methodPtr, cashierPtr, periode,
		periodEnd, dueDate, userID).Scan(&savedID)
	if err != nil {
		return nil, err
	}
	pngBytes, rerr := func() ([]byte, error) {
		brand2, err := base26.botBrand26(ctx)
		if err != nil {
			return nil, err
		}
		methods, err := base26.ListPaymentMethods26(ctx)
		if err != nil {
			return nil, err
		}
		cid := r.custID
		if cid == "" {
			cid = "-"
		}
		payDate := wibDateStr26(r.paidAt)
		inv := receiptInvoice26{
			invoiceCode: r.code, custID: cid,
			custName: r.custName, amount: r.amount,
			remaining: 0, serviceProfile: pkg,
			payDate: &payDate, payMethod: methodPtr,
		}
		if rn != nil {
			inv.periode = rn.periode
			inv.periodEnd = rn.periodEnd
			inv.activeDate = rn.activeDate
			inv.dueDate = rn.dueDate
		}
		in := receiptRenderInput26{inv: inv, brand: brand2,
			methods:   methods,
			verifyURL: base26.invoiceVerifyURL26("kr-" + savedID)}
		if base26.ReceiptRender != nil {
			return base26.ReceiptRender(in)
		}
		return renderReceiptPNG26(in)
	}()
	var mediaB64, mediaMime, fileName *string
	var image *string
	if rerr != nil {
		// Log hanya kelas error (legacy console.error
		// objek penuh tidak ditiru; skip memuat pesan
		// mentah persis legacy ke pemanggil).
		base26.logger26().Error("gambar struk gagal dibuat",
			"errorClass", fmt.Sprintf("%T", rerr))
		skip := "gambar gagal dibuat: " + rerr.Error()
		image = &skip
	} else {
		b64 := base64.StdEncoding.EncodeToString(pngBytes)
		mime := "image/png"
		fn := "invoice-" +
			strings.ReplaceAll(code, "/", "-") + ".png"
		mediaB64, mediaMime, fileName = &b64, &mime, &fn
	}
	var out ResendReceipt29
	var createdAt time.Time
	err = s.pool29().QueryRow(ctx, `INSERT INTO wa_outbox
		(phone, text, media_base64, media_mime, file_name,
		 ref, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING id::text, phone, ref, status, error,
		created_at, sent_at`,
		phone, caption, mediaB64, mediaMime, fileName,
		code, userID).Scan(&out.ID, &out.To, &out.Ref,
		&out.Status, &out.Error, &createdAt, &out.SentAt)
	if err != nil {
		return nil, err
	}
	out.CreatedAt = jsISOString26(createdAt)
	out.Image = image
	return &out, nil
}

// --- #10 sessions ---

type SessionPause29 struct {
	Phone       string  `json:"phone"`
	PausedUntil *string `json:"pausedUntil"`
}

// SetSessionPause29 persis setSessionPauseAny: upsert
// memaksa idle/data kosong (bind_wait hancur), audit
// terpisah sesudahnya.
func (s *Batch29Store) SetSessionPause29(ctx context.Context,
	phone, action, userID string) (SessionPause29, error) {
	if err := s.checkPool29(); err != nil {
		return SessionPause29{}, err
	}
	now := s.now29()
	var pausedUntil *time.Time
	if action == "pause" {
		t := now.Add(60 * time.Minute)
		pausedUntil = &t
	}
	if _, err := s.pool29().Exec(ctx, `INSERT INTO
		bot_sessions (phone, state, data, paused_until,
			updated_at)
		VALUES ($1,'idle','{}'::jsonb,$2,$3)
		ON CONFLICT (phone) DO UPDATE SET
		paused_until=EXCLUDED.paused_until, state='idle',
		data='{}'::jsonb, updated_at=EXCLUDED.updated_at`,
		phone, pausedUntil, now); err != nil {
		return SessionPause29{}, err
	}
	if err := s.audit29(ctx, userID, "bot_session_"+action,
		phone, NewObj()); err != nil {
		return SessionPause29{}, err
	}
	out := SessionPause29{Phone: phone}
	if pausedUntil != nil {
		iso := jsISOString26(*pausedUntil)
		out.PausedUntil = &iso
	}
	return out, nil
}

// --- #11 settings ---

// SetBotSetting29 persis setBotSettingAny: upsert,
// audit terpisah, baca ulang semua baris.
func (s *Batch29Store) SetBotSetting29(ctx context.Context,
	key, value, userID string,
	valueLoneSurrogate bool) (BotSettings28, error) {
	if err := s.checkPool29(); err != nil {
		return BotSettings28{}, err
	}
	if _, err := s.pool29().Exec(ctx, `INSERT INTO
		bot_settings (key, value, updated_by)
		VALUES ($1,$2,$3)
		ON CONFLICT (key) DO UPDATE SET
		value=EXCLUDED.value, updated_by=EXCLUDED.updated_by,
		updated_at=$4`, key, value, userID, s.now29()); err != nil {
		return BotSettings28{}, err
	}
	// Upsert teks di atas berlaku (U+FFFD); audit detail
	// jsonb berisi lone surrogate ditolak legacy (500).
	if valueLoneSurrogate {
		return BotSettings28{},
			errors.New("lone surrogate di value settings")
	}
	detail := NewObj()
	detail.Set("value", value)
	if err := s.audit29(ctx, userID, "bot_setting_changed",
		key, detail); err != nil {
		return BotSettings28{}, err
	}
	return s.base.BotSettings28(ctx)
}
