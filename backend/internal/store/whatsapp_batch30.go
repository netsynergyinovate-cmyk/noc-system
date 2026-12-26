package store

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 30 WhatsApp + v1/wa 12 endpoint Jalur A, flag
// mati: 6 grup Next urutan nyala GO_WHATSAPP_READ
// (logs+recipients GET) ->76, GO_WHATSAPP_RECIPIENTS
// (recipients POST+PUT+DELETE) ->73, GO_V1_WA_READ
// (inbox+media+messages/[id] GET) ->70,
// GO_V1_WA_SEND (v1/wa/messages POST) ->69,
// GO_WHATSAPP_SEND (send+logs POST satu handler)
// ->67, GO_WHATSAPP_RETRY (logs/retry POST) ->66
// terakhir; sisa 78->66/370 bila semua menyala. Hanya
// literal "1" app-saja, backend tidak membaca flag.
// Guard timpang persis legacy (Q1): logs/recipients
// GET + send/logs POST sesi-saja (peran user/api-key
// read-write siapa pun bisa baca PII + broadcast WA),
// retry/recipients tulis threshold:manage, v1/wa
// billing:manage; api-key read ditolak mutasi guard
// fondasi, boleh GET. Dua jalur kirim beda persis:
// send/retry sinkron Fonnte + whatsapp_logs (simulasi
// sukses palsu apiKey kosong/target uji, body 2xx tak
// dibaca Q4), v1 messages hanya antre wa_outbox
// pending Hermes. Audit 3/12 (send whatsapp_send +
// retry whatsapp-logs-retried, sanitasi detail +
// telan gagal recordAudit; nol 9 lain termasuk CRUD
// recipients/antre struk/baca inbox PII) persis
// legacy, beda audit langsung Batch 29. Nol transaksi
// 12/12, nol idempotency-key (Q2): broadcast/retry/
// antre dobel persis legacy; dedupe receipt 24 jam
// upsert-sebelum-antre bisa mengunci kirim + id
// dedupe = id wa_receipts bukan outbox (Q3). Invoice
// v1 refresh RunsNet live dulu (gagal warn lanjut data
// terakhir) + PNG merah/hijau render Batch 28;
// receipt caption format Kasir + PNG lunas Batch
// 26/29 + QR HMAC secret backend. Env backend
// whitelist kosong sudah ada (WHATSAPP_API_KEY/
// BETTER_AUTH_SECRET/BETTER_AUTH_URL/INVOICE_PUBLIC_
// URL/BOT_BRAND/RUNSNET_*), nilai app tidak disalin;
// nilai efektif app=backend wajib sama sebelum flag
// kirim/v1 (Q5/Q6: kosong satu sisi = simulasi palsu
// sisi itu). Cap proxy+Go deviasi tercatat Q7:
// recipients 16 KiB, send 32 KiB (message astral
// +-24 KiB; target padding tak terbatas legacy lewat
// cap = 413), v1-send 8 MiB (media base64 sah
// 6.990.507 char + text astral); baca/DELETE/retry
// body dibuang proxy. Timeout proxy baca/recipients/
// v1-read 15 dtk (ctx 12), v1-send 90 (ctx 85,
// refresh+render), send/retry 180 (ctx 175, gateway
// 10 dtk/pesan berurutan; broadcast >17 penerima
// lambat tetap bisa 502 di tengah tercatat Q2/Q7).
// Proxy 502 tanpa fallback/retry, status sah Go
// diteruskan. Log hanya templat path + kelas error,
// nol nomor/nama/isi/media/secret.

type Batch30Store struct {
	base *Batch29Store
	// Now jam mutasi (retry jendela 1 jam, sent_at,
	// updated_at recipients, dedupe 24 jam, lookback
	// invoice lunas); kosong = jam Batch29Store.
	Now func() time.Time
	// RefreshRunsnet fake tes refresh invoice v1;
	// kosong = refreshRunsnet26 nyata (mock upstream
	// di tes PG lewat config RunsNet Batch 24).
	// Produksi/WA/Kasir/RunsNet asli tidak disentuh
	// tes: hanya mock/fixture lokal.
	RefreshRunsnet func(ctx context.Context,
		search string) (bool, error)
}

func NewBatch30Store(base *Batch29Store) *Batch30Store {
	return &Batch30Store{base: base}
}

func (s *Batch30Store) Base29() *Batch29Store { return s.base }

func (s *Batch30Store) checkPool30() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool29()
}

func (s *Batch30Store) pool30() *pgxpool.Pool {
	return s.base.pool29()
}

func (s *Batch30Store) now30() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return s.base.now29()
}

// --- normalisasi nomor persis dashboard/whatsapp.ts ---

var (
	phoneStrip30  = regexp.MustCompile(`[\s().-]`)
	phoneDigits30 = regexp.MustCompile(`^\+?\d+$`)
	phoneFinal30  = regexp.MustCompile(`^628\d{7,11}$`)
	groupID30     = regexp.MustCompile(
		`^\d{10,25}(-\d{5,})?(@g\.us)?$`)
)

// NormalizePhone30 persis normalizePhone: trim, buang
// [\s().-] di mana pun (padding tak terbatas), terima
// 08/62/+62 hasil akhir ^628\d{7,11}$, selain itu "".
func NormalizePhone30(phone string) string {
	digits := phoneStrip30.ReplaceAllString(
		fase1.JSTrim(phone), "")
	if !phoneDigits30.MatchString(digits) {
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
	if !phoneFinal30.MatchString(out) {
		return ""
	}
	return out
}

// NormalizeTarget30 persis normalizeTarget validator:
// individual -> personal, group -> grup apa adanya
// sesudah trim; "" bila tidak valid.
func NormalizeTarget30(target, typ string) string {
	if typ == "group" {
		g := fase1.JSTrim(target)
		if groupID30.MatchString(g) {
			return g
		}
		return ""
	}
	return NormalizePhone30(target)
}

// --- #1 GET whatsapp/logs ---

type WALogRow30 struct {
	ID              string  `json:"id"`
	RecipientID     *string `json:"recipientId"`
	RecipientTarget string  `json:"recipientTarget"`
	RecipientName   string  `json:"recipientName"`
	Message         string  `json:"message"`
	AlertKind       *string `json:"alertKind"`
	Status          string  `json:"status"`
	Error           *string `json:"error"`
	SentAt          *string `json:"sentAt"`
	CreatedAt       string  `json:"createdAt"`
}

type WALogSummary30 struct {
	TotalSent    int64   `json:"totalSent"`
	TotalFailed  int64   `json:"totalFailed"`
	TotalPending int64   `json:"totalPending"`
	FailureRate  float64 `json:"failureRate"`
}

// ListWALogs30 persis listWhatsappLogs +
// getWhatsappLogSummary: filter status/alertKind
// persis, q trim ILIKE %q% escape \%_ atas
// message/target/name, urut created_at DESC tanpa
// tiebreaker, total terfilter, summary global.
// limit/offset clamp service persis legacy.
func (s *Batch30Store) ListWALogs30(ctx context.Context,
	status, alertKind, q *string,
	limit, offset int64) ([]WALogRow30, int64,
	WALogSummary30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	var conds []string
	var args []any
	add := func(cond string, val any) {
		args = append(args, val)
		conds = append(conds,
			fmt.Sprintf(cond, len(args)))
	}
	if status != nil {
		add("status = $%d", *status)
	}
	if alertKind != nil && *alertKind != "" {
		add("alert_kind = $%d", *alertKind)
	}
	if q != nil {
		if trimmed := fase1.JSTrim(*q); trimmed != "" {
			esc := strings.NewReplacer(
				`\`, `\\`, `%`, `\%`, `_`, `\_`).
				Replace(trimmed)
			add(`(message ILIKE $%[1]d OR `+
				`recipient_target ILIKE $%[1]d OR `+
				`recipient_name ILIKE $%[1]d)`,
				"%"+esc+"%")
		}
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	pool := s.pool30()
	rows, err := pool.Query(ctx, `SELECT id::text,
		recipient_id::text, recipient_target,
		recipient_name, message, alert_kind, status,
		error, sent_at, created_at FROM whatsapp_logs`+
		where+` ORDER BY created_at DESC LIMIT $`+
		fmt.Sprint(len(args)+1)+` OFFSET $`+
		fmt.Sprint(len(args)+2),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	out := []WALogRow30{}
	for rows.Next() {
		var r WALogRow30
		var sentAt *time.Time
		var createdAt time.Time
		if err := rows.Scan(&r.ID, &r.RecipientID,
			&r.RecipientTarget, &r.RecipientName,
			&r.Message, &r.AlertKind, &r.Status,
			&r.Error, &sentAt, &createdAt); err != nil {
			rows.Close()
			return nil, 0, WALogSummary30{}, err
		}
		if sentAt != nil {
			iso := jsISOString26(*sentAt)
			r.SentAt = &iso
		}
		r.CreatedAt = jsISOString26(createdAt)
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	var total int64
	if err := pool.QueryRow(ctx,
		`SELECT count(*)::int FROM whatsapp_logs`+where,
		args...).Scan(&total); err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	sumRows, err := pool.Query(ctx, `SELECT status,
		count(*)::int FROM whatsapp_logs GROUP BY status`)
	if err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	defer sumRows.Close()
	var summary WALogSummary30
	for sumRows.Next() {
		var st string
		var n int64
		if err := sumRows.Scan(&st, &n); err != nil {
			return nil, 0, WALogSummary30{}, err
		}
		switch st {
		case "sent":
			summary.TotalSent = n
		case "failed":
			summary.TotalFailed = n
		case "pending":
			summary.TotalPending = n
		}
	}
	if err := sumRows.Err(); err != nil {
		return nil, 0, WALogSummary30{}, err
	}
	final := summary.TotalSent + summary.TotalFailed
	if final > 0 {
		summary.FailureRate = math.Round(
			float64(summary.TotalFailed)/
				float64(final)*1000) / 10
	}
	return out, total, summary, nil
}

// --- #4-#7 recipients ---

type Recipient30 struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Target    string `json:"target"`
	Type      string `json:"type"`
	IsActive  bool   `json:"isActive"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

const recipientCols30 = `id::text, name, target, type,
	is_active, created_at, updated_at`

func scanRecipient30(row pgx.Row) (*Recipient30, error) {
	var r Recipient30
	var createdAt, updatedAt time.Time
	err := row.Scan(&r.ID, &r.Name, &r.Target, &r.Type,
		&r.IsActive, &createdAt, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.CreatedAt = jsISOString26(createdAt)
	r.UpdatedAt = jsISOString26(updatedAt)
	return &r, nil
}

// ListRecipients30 semua baris urut name ASC kolasi
// DB tanpa tiebreaker/paginasi persis legacy.
func (s *Batch30Store) ListRecipients30(
	ctx context.Context) ([]Recipient30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	rows, err := s.pool30().Query(ctx, `SELECT `+
		recipientCols30+` FROM whatsapp_recipients
		ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recipient30{}
	for rows.Next() {
		r, err := scanRecipient30(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func isDup30(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Hasil tulis recipients persis RecipientError legacy.
const (
	RecipientOK30 = iota
	RecipientNotFound30
	RecipientDup30
	RecipientInvalid30
	// RecipientEmpty30 update returning kosong balapan
	// DELETE: legacy data:undefined -> {} 200 (Q9).
	RecipientEmpty30
)

// CreateRecipient30 target ternormalisasi disimpan;
// duplikat unik lintas tipe = outcome dup (409 kode
// VALIDATION_ERROR di handler persis legacy).
func (s *Batch30Store) CreateRecipient30(
	ctx context.Context, name, target, typ string,
	isActive *bool) (*Recipient30, int, error) {
	if err := s.checkPool30(); err != nil {
		return nil, 0, err
	}
	normalized := NormalizeTarget30(target, typ)
	if normalized == "" {
		return nil, RecipientInvalid30, nil
	}
	active := true
	if isActive != nil {
		active = *isActive
	}
	row, err := scanRecipient30(s.pool30().QueryRow(ctx,
		`INSERT INTO whatsapp_recipients
		 (name, target, type, is_active)
		 VALUES ($1,$2,$3,$4) RETURNING `+recipientCols30,
		name, normalized, typ, active))
	if isDup30(err) {
		return nil, RecipientDup30, nil
	}
	if err != nil {
		return nil, 0, err
	}
	return row, RecipientOK30, nil
}

type UpdateRecipientInput30 struct {
	Name     *string
	Target   *string
	Type     *string
	IsActive *bool
}

// UpdateRecipient30 persis updateRecipient: baca dulu
// (absen 404), tipe efektif input ?? tersimpan, target
// atau type hadir = pasangan divalidasi ulang (target
// absen = tersimpan dinormalisasi ulang tipe baru),
// field absen tak disentuh, updatedAt selalu, tanpa
// kunci/transaksi (balapan last-writer/empty Q9).
func (s *Batch30Store) UpdateRecipient30(
	ctx context.Context, id string,
	in UpdateRecipientInput30) (*Recipient30, int, error) {
	if err := s.checkPool30(); err != nil {
		return nil, 0, err
	}
	pool := s.pool30()
	current, err := scanRecipient30(pool.QueryRow(ctx,
		`SELECT `+recipientCols30+` FROM
		 whatsapp_recipients WHERE id=$1::uuid`, id))
	if err != nil {
		return nil, 0, err
	}
	if current == nil {
		return nil, RecipientNotFound30, nil
	}
	typ := current.Type
	if in.Type != nil {
		typ = *in.Type
	}
	sets := []string{"updated_at = $2"}
	args := []any{id, s.now30()}
	addSet := func(col string, val any) {
		args = append(args, val)
		sets = append(sets,
			fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if in.Name != nil {
		addSet("name", *in.Name)
	}
	if in.IsActive != nil {
		addSet("is_active", *in.IsActive)
	}
	if in.Type != nil {
		addSet("type", *in.Type)
	}
	if in.Target != nil || in.Type != nil {
		raw := current.Target
		if in.Target != nil {
			raw = *in.Target
		}
		normalized := NormalizeTarget30(raw, typ)
		if normalized == "" {
			// Row bawa tipe efektif untuk pesan handler.
			return &Recipient30{Type: typ},
				RecipientInvalid30, nil
		}
		addSet("target", normalized)
	}
	row, err := scanRecipient30(pool.QueryRow(ctx,
		`UPDATE whatsapp_recipients SET `+
			strings.Join(sets, ", ")+
			` WHERE id=$1::uuid RETURNING `+
			recipientCols30, args...))
	if isDup30(err) {
		return nil, RecipientDup30, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if row == nil {
		return nil, RecipientEmpty30, nil
	}
	return row, RecipientOK30, nil
}

// DeleteRecipient30 hapus keras; FK log SET NULL.
// False = nol baris (404 handler, DELETE kedua 404).
func (s *Batch30Store) DeleteRecipient30(
	ctx context.Context, id string) (bool, error) {
	if err := s.checkPool30(); err != nil {
		return false, err
	}
	tag, err := s.pool30().Exec(ctx, `DELETE FROM
		whatsapp_recipients WHERE id=$1::uuid`, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// --- #2/#8 send + #3 retry: log WA mesin Batch 23 ---

// ListActiveRecipients30 semua is_active tanpa orderBy
// persis broadcast legacy (urutan tak tentu Q4).
func (s *Batch30Store) ListActiveRecipients30(
	ctx context.Context) ([]Recipient30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	rows, err := s.pool30().Query(ctx, `SELECT `+
		recipientCols30+` FROM whatsapp_recipients
		WHERE is_active = true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recipient30{}
	for rows.Next() {
		r, err := scanRecipient30(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetRecipient30 satu penerima (single send; nonaktif
// tetap boleh, absen = invalid handler).
func (s *Batch30Store) GetRecipient30(ctx context.Context,
	id string) (*Recipient30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	return scanRecipient30(s.pool30().QueryRow(ctx,
		`SELECT `+recipientCols30+` FROM
		 whatsapp_recipients WHERE id=$1::uuid`, id))
}

// InsertWALog30 log pending dulu persis
// sendWhatsappMessage (crash tengah = pending yatim).
func (s *Batch30Store) InsertWALog30(ctx context.Context,
	recipientID *string, target, name, message string,
	alertKind *string) (string, error) {
	if err := s.checkPool30(); err != nil {
		return "", err
	}
	var id string
	err := s.pool30().QueryRow(ctx, `INSERT INTO
		whatsapp_logs (recipient_id, recipient_target,
		 recipient_name, message, alert_kind, status)
		VALUES ($1::uuid,$2,$3,$4,$5,'pending')
		RETURNING id::text`,
		recipientID, target, name, message,
		alertKind).Scan(&id)
	return id, err
}

// UpdateWALog30 sent+sentAt+error null / failed+error
// (sent_at gagal tak disentuh) persis Batch 23.
func (s *Batch30Store) UpdateWALog30(ctx context.Context,
	id string, ok bool, errMsg string) error {
	if err := s.checkPool30(); err != nil {
		return err
	}
	if ok {
		_, err := s.pool30().Exec(ctx, `UPDATE
			whatsapp_logs SET status='sent', sent_at=$2,
			error=NULL WHERE id=$1::uuid`, id, s.now30())
		return err
	}
	_, err := s.pool30().Exec(ctx, `UPDATE whatsapp_logs
		SET status='failed', error=$2 WHERE id=$1::uuid`,
		id, errMsg)
	return err
}

type WAFailedLog30 struct {
	ID     string
	Target string
	Msg    string
}

// ListFailedWALogs30 maks 10 failed terlama
// created_at >= sekarang-1 jam, tanpa klaim/kunci/
// batas percobaan persis legacy (dobel Q2/Q4).
func (s *Batch30Store) ListFailedWALogs30(
	ctx context.Context) ([]WAFailedLog30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	rows, err := s.pool30().Query(ctx, `SELECT id::text,
		recipient_target, message FROM whatsapp_logs
		WHERE status='failed' AND created_at >= $1
		ORDER BY created_at ASC LIMIT 10`,
		s.now30().Add(-time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WAFailedLog30{}
	for rows.Next() {
		var r WAFailedLog30
		if err := rows.Scan(&r.ID, &r.Target,
			&r.Msg); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRetryWALog30 baris sama: sukses sent+sentAt+
// error null; gagal hanya error diganti (sent_at lama
// tidak dibersihkan) persis retry save legacy.
func (s *Batch30Store) UpdateRetryWALog30(
	ctx context.Context, id string, ok bool,
	errMsg string) error {
	if err := s.checkPool30(); err != nil {
		return err
	}
	if ok {
		_, err := s.pool30().Exec(ctx, `UPDATE
			whatsapp_logs SET status='sent', sent_at=$2,
			error=NULL WHERE id=$1::uuid`, id, s.now30())
		return err
	}
	_, err := s.pool30().Exec(ctx, `UPDATE whatsapp_logs
		SET error=$2 WHERE id=$1::uuid`, id, errMsg)
	return err
}

// RecordAudit30 persis recordAudit: detail disanitasi
// sanitizeAuditDetail, target apa adanya (nomor/grup
// PII target send persis legacy Q6), error naik ke
// handler untuk ditelan (audit gagal != 500).
func (s *Batch30Store) RecordAudit30(ctx context.Context,
	userID, action, target string,
	detail map[string]any) error {
	if err := s.checkPool30(); err != nil {
		return err
	}
	raw, err := sanitizeAuditServiceDetail(detail)
	if err != nil {
		return err
	}
	_, err = s.pool30().Exec(ctx, `INSERT INTO audit_log
		(user_id, action, target, detail)
		VALUES ($1,$2,$3,$4::jsonb)`,
		userID, action, target, string(raw))
	return err
}

// --- #9/#10/#12 v1/wa baca ---

type WaInboxRow30 struct {
	ID         int64   `json:"id"`
	Phone      string  `json:"phone"`
	Name       *string `json:"name"`
	Text       string  `json:"text"`
	MediaMime  *string `json:"mediaMime"`
	FileName   *string `json:"fileName"`
	HasMedia   bool    `json:"hasMedia"`
	ReceivedAt string  `json:"receivedAt"`
}

// ListWaInbox30 id > after urut id ASC, tanpa isi
// media/filter pemilik persis listWaInboxAny.
func (s *Batch30Store) ListWaInbox30(ctx context.Context,
	after, limit int64) ([]WaInboxRow30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	rows, err := s.pool30().Query(ctx, `SELECT id, phone,
		name, text, media_mime, file_name,
		media_base64 IS NOT NULL, received_at
		FROM wa_inbox WHERE id > $1 ORDER BY id ASC
		LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WaInboxRow30{}
	for rows.Next() {
		var r WaInboxRow30
		var receivedAt time.Time
		if err := rows.Scan(&r.ID, &r.Phone, &r.Name,
			&r.Text, &r.MediaMime, &r.FileName,
			&r.HasMedia, &receivedAt); err != nil {
			return nil, err
		}
		r.ReceivedAt = jsISOString26(receivedAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

type WaMedia30 struct {
	Base64   string
	Mime     *string
	FileName *string
}

// GetWaInboxMedia30 baris ada + media_base64 truthy;
// selain itu nil (404 ambigu persis legacy).
func (s *Batch30Store) GetWaInboxMedia30(
	ctx context.Context, id int64) (*WaMedia30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	var base64Val, mime, fileName *string
	err := s.pool30().QueryRow(ctx, `SELECT media_base64,
		media_mime, file_name FROM wa_inbox WHERE id=$1
		LIMIT 1`, id).Scan(&base64Val, &mime, &fileName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if base64Val == nil || *base64Val == "" {
		return nil, nil
	}
	return &WaMedia30{Base64: *base64Val, Mime: mime,
		FileName: fileName}, nil
}

type WaMessage30 struct {
	ID        string  `json:"id"`
	To        string  `json:"to"`
	Ref       *string `json:"ref"`
	Status    string  `json:"status"`
	Error     *string `json:"error"`
	CreatedAt string  `json:"createdAt"`
	SentAt    *string `json:"sentAt"`
}

const waStatusCols30 = `id::text, phone, ref, status,
	error, created_at, sent_at`

func scanWaMessage30(row pgx.Row) (*WaMessage30, error) {
	var m WaMessage30
	var createdAt time.Time
	var sentAt *time.Time
	err := row.Scan(&m.ID, &m.To, &m.Ref, &m.Status,
		&m.Error, &createdAt, &sentAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.CreatedAt = jsISOString26(createdAt)
	if sentAt != nil {
		iso := jsISOString26(*sentAt)
		m.SentAt = &iso
	}
	return &m, nil
}

// GetWaMessage30 hanya created_by pemanggil; milik
// lain/absen/id dedupe receipt = nil 404 ambigu.
func (s *Batch30Store) GetWaMessage30(ctx context.Context,
	userID, id string) (*WaMessage30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	return scanWaMessage30(s.pool30().QueryRow(ctx,
		`SELECT `+waStatusCols30+` FROM wa_outbox
		 WHERE id=$1::uuid AND created_by=$2 LIMIT 1`,
		id, userID))
}

// --- #11 v1/wa/messages POST ---

type WaMediaInput30 struct {
	Base64   string
	Mime     string
	FileName *string
}

// QueueWaMessage30 persis queueWaMessage: insert
// pending statusColumns, text kosong -> null.
func (s *Batch30Store) QueueWaMessage30(
	ctx context.Context, userID, to string,
	text *string, media *WaMediaInput30,
	ref *string) (*WaMessage30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	var textVal, mediaB64, mediaMime, fileName *string
	if text != nil && *text != "" {
		textVal = text
	}
	if media != nil {
		mediaB64 = &media.Base64
		mediaMime = &media.Mime
		fileName = media.FileName
	}
	return scanWaMessage30(s.pool30().QueryRow(ctx,
		`INSERT INTO wa_outbox (phone, text,
		 media_base64, media_mime, file_name, ref,
		 created_by) VALUES ($1,$2,$3,$4,$5,$6,$7)
		 RETURNING `+waStatusCols30,
		to, textVal, mediaB64, mediaMime, fileName, ref,
		userID))
}

type DupReceipt30 struct {
	ID   string
	Code string
}

// FindDupReceipt30 persis findRecentDuplicateReceiptAny
// 24 jam: code sama selalu ATAU custId+amount ATAU
// phone+amount (amount>0 dua terakhir), terbaru dulu.
func (s *Batch30Store) FindDupReceipt30(
	ctx context.Context, code string, custID *string,
	amount int64, phone string) (*DupReceipt30, error) {
	if err := s.checkPool30(); err != nil {
		return nil, err
	}
	conds := []string{"code = $2"}
	args := []any{s.now30().Add(-24 * time.Hour), code}
	cust := ""
	if custID != nil {
		cust = strings.ToLower(fase1.JSTrim(*custID))
	}
	if cust != "" && amount > 0 {
		args = append(args, cust, amount)
		conds = append(conds, fmt.Sprintf(
			`(lower(coalesce(cust_id,'')) = $%d AND `+
				`amount = $%d)`, len(args)-1, len(args)))
	}
	cleanPhone := regexp.MustCompile(`\D+`).
		ReplaceAllString(phone, "")
	if cleanPhone != "" && amount > 0 {
		args = append(args, cleanPhone, amount)
		conds = append(conds, fmt.Sprintf(
			`(phone = $%d AND amount = $%d)`,
			len(args)-1, len(args)))
	}
	var dup DupReceipt30
	err := s.pool30().QueryRow(ctx, `SELECT id::text, code
		FROM wa_receipts WHERE created_at >= $1 AND (`+
		strings.Join(conds, " OR ")+`)
		ORDER BY created_at DESC LIMIT 1`,
		args...).Scan(&dup.ID, &dup.Code)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &dup, nil
}

type ReceiptCompany30 struct {
	Name    string
	Address string
	Phone   string
}

type ReceiptInput30 struct {
	Kind        string
	Cashier     string
	Company     *ReceiptCompany30
	Code        string
	CustName    string
	CustID      string
	PackageName *string
	Amount      int64
	PaidAt      time.Time
	Method      string
}

// receiptCaption30 persis receiptCaption kedua kind
// termasuk company Kasir (nama/alamat/telepon) yang
// absen pada kirim ulang Batch 29.
func receiptCaption30(r ReceiptInput30,
	packageName *string, brand string) string {
	compName := brand
	if r.Company != nil && r.Company.Name != "" {
		compName = r.Company.Name
	}
	if compName == "" {
		compName = "PT Net Synergy Inovate"
	}
	pkg := "Internet"
	if packageName != nil && *packageName != "" {
		pkg = *packageName
	}
	if r.Kind == "transfer" {
		// receiptCaption26 memakai brand apa adanya;
		// company.name menang di legacy kedua kind.
		return receiptCaption26(receiptInput26{
			kind: r.Kind, code: r.Code,
			custName: r.CustName, custID: r.CustID,
			amount: r.Amount, paidAt: r.PaidAt,
			method: r.Method, cashier: r.Cashier,
		}, packageName, compName)
	}
	custID := r.CustID
	if custID == "" {
		custID = "-"
	}
	method := r.Method
	if method == "" {
		method = "Cash / Tunai"
	}
	cashier := r.Cashier
	if cashier == "" {
		cashier = "Admin Kasir"
	}
	address, phone := "", ""
	if r.Company != nil {
		address, phone = r.Company.Address, r.Company.Phone
	}
	out := "🧾 *BUKTI PEMBAYARAN RESMI*\n" +
		"*" + strings.ToUpper(compName) + "*\n"
	if address != "" {
		out += "_" + address + "_\n"
	}
	out += "-----------------------------------\n\n" +
		"Yth. Bapak/Ibu *" + r.CustName + "*,\n" +
		"Terima kasih! Pembayaran tagihan internet Anda telah " +
		"berhasil kami terima dan dinyatakan *LUNAS*.\n\n" +
		"📋 *RINCIAN PEMBAYARAN:*\n" +
		"• *No. Invoice:* `" + r.Code + "`\n" +
		"• *Waktu Bayar:* " + wibDateTime26(r.PaidAt) + "\n" +
		"• *ID Pelanggan / PPPoE:* `" + custID + "`\n" +
		"• *Paket Layanan:* *" + pkg + "*\n" +
		"• *Total Dibayar:* *" + rupiahKasir26(r.Amount) + "*\n" +
		"• *Metode Bayar:* " + method + "\n" +
		"• *Status Transaksi:* ✅ *LUNAS (TERVERIFIKASI)*\n" +
		"• *Kasir / Penerima:* " + cashier + "\n\n" +
		"-----------------------------------\n" +
		"💡 *Status Layanan:*\n" +
		"Koneksi internet Anda *AKTIF*. Jika sempat mengalami " +
		"kendala sebelumnya, mohon restart router/modem Anda " +
		"selama 1 menit.\n\n" +
		"Simpan pesan WhatsApp ini sebagai bukti pembayaran " +
		"resmi yang sah.\n"
	if phone != "" {
		out += "\n📞 *Layanan Bantuan & CS:* " + phone + "\n"
	} else {
		// Legacy: baris kosong tetap ada tanpa phone.
		out += "\n"
	}
	out += "Salam hangat,\n*" + compName + "*"
	return out
}

type ReceiptMessage30 struct {
	Caption string
	Code    string
	Base64  string
	Skip    string
}

// ReceiptMessage30 persis receiptMessageForWa: invoice
// RunsNet pelanggan (tertua belum lunas, selain itu
// terbaru, tanpa refresh), caption, upsert wa_receipts
// by code SEBELUM antre (menimpa struk lama termasuk
// createdBy Q3), render PNG+QR (gagal = skip alasan,
// caption tetap). Brand DB "" menang env (botBrand26).
func (s *Batch30Store) ReceiptMessage30(
	ctx context.Context, r ReceiptInput30, phone,
	userID string) (ReceiptMessage30, error) {
	if err := s.checkPool30(); err != nil {
		return ReceiptMessage30{}, err
	}
	base26 := s.base.base.base
	var rn *receiptInvoice26
	if r.CustID != "" {
		var err error
		rn, err = base26.runsnetInvoiceForReceipt26(
			ctx, r.CustID)
		if err != nil {
			return ReceiptMessage30{}, err
		}
	}
	packageName := r.PackageName
	if rn != nil && rn.serviceProfile != nil &&
		*rn.serviceProfile != "" {
		packageName = rn.serviceProfile
	}
	if packageName != nil && *packageName == "" {
		packageName = nil
	}
	brand, err := base26.botBrand26(ctx)
	if err != nil {
		return ReceiptMessage30{}, err
	}
	caption := receiptCaption30(r, packageName, brand)
	var custPtr, methodPtr, cashierPtr *string
	if r.CustID != "" {
		custPtr = &r.CustID
	}
	if r.Method != "" {
		methodPtr = &r.Method
	}
	if r.Cashier != "" {
		cashierPtr = &r.Cashier
	}
	var periode, periodEnd, dueDate *string
	if rn != nil {
		periode, periodEnd, dueDate = rn.periode,
			rn.periodEnd, rn.dueDate
	}
	var savedID string
	err = s.pool30().QueryRow(ctx, `INSERT INTO wa_receipts
		(code, kind, phone, cust_id, cust_name,
		 package_name, amount, paid_at, method, cashier,
		 periode, period_end, due_date, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,
		 $13,$14)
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
		r.Code, r.Kind, phone, custPtr, r.CustName,
		packageName, r.Amount, r.PaidAt, methodPtr,
		cashierPtr, periode, periodEnd, dueDate,
		userID).Scan(&savedID)
	if err != nil {
		return ReceiptMessage30{}, err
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
		cid := r.CustID
		if cid == "" {
			cid = "-"
		}
		payDate := wibDateStr26(r.PaidAt)
		inv := receiptInvoice26{
			invoiceCode: r.Code, custID: cid,
			custName: r.CustName, amount: r.Amount,
			remaining: 0, serviceProfile: packageName,
			payDate: &payDate, payMethod: methodPtr,
		}
		if rn != nil {
			inv.periode = rn.periode
			inv.periodEnd = rn.periodEnd
			inv.activeDate = rn.activeDate
			inv.dueDate = rn.dueDate
		}
		in := receiptRenderInput26{inv: inv, brand: brand2,
			methods: methods,
			verifyURL: base26.invoiceVerifyURL26(
				"kr-" + savedID)}
		if base26.ReceiptRender != nil {
			return base26.ReceiptRender(in)
		}
		return renderReceiptPNG26(in)
	}()
	if rerr != nil {
		base26.logger26().Error(
			"gambar struk gagal dibuat",
			"errorClass", fmt.Sprintf("%T", rerr))
		return ReceiptMessage30{Caption: caption,
			Skip: "gambar gagal dibuat: " +
				rerr.Error()}, nil
	}
	return ReceiptMessage30{Caption: caption, Code: r.Code,
		Base64: base64.StdEncoding.EncodeToString(
			pngBytes)}, nil
}

type InvoiceRef30 struct {
	Code   *string
	CustID *string
	Expect *string
}

type InvoiceImage30 struct {
	Code   string
	Base64 string
	Skip   string
}

// InvoiceImage30 persis invoiceImageForWaAny: refresh
// RunsNet live dulu (lock/gagal = warn log kelas saja,
// lanjut data terakhir; efek refresh walau akhirnya
// skip/422), pilih invoice code persis / custId+paid
// pembayaran <=2 hari / unpaid tertua belum lunas /
// tanpa expect terbaru, tak ketemu/status tak cocok =
// skip alasan persis, cocok = PNG Batch 28 + QR.
func (s *Batch30Store) InvoiceImage30(
	ctx context.Context,
	ref InvoiceRef30) (InvoiceImage30, error) {
	if err := s.checkPool30(); err != nil {
		return InvoiceImage30{}, err
	}
	base26 := s.base.base.base
	search := ""
	if ref.Code != nil {
		search = *ref.Code
	} else if ref.CustID != nil {
		search = *ref.CustID
	}
	refresh := s.RefreshRunsnet
	if refresh == nil {
		refresh = base26.refreshRunsnet26
	}
	if ok, err := refresh(ctx, search); err != nil {
		// Legacy console.warn pesan mentah; Go hanya
		// kelas error (nol bocor config/secret).
		base26.logger26().Warn(
			"gagal menyegarkan invoice dari RunsNet",
			"errorClass", fmt.Sprintf("%T", err))
	} else if !ok {
		base26.logger26().Warn(
			"sinkron RunsNet sedang berjalan; status " +
				"invoice dari sinkron terakhir")
	}
	pool := s.pool30()
	var code *string
	if ref.Code != nil {
		code = ref.Code
	} else if ref.CustID != nil {
		custID := *ref.CustID
		var found string
		var err error
		switch {
		case ref.Expect != nil && *ref.Expect == "paid":
			err = pool.QueryRow(ctx, `SELECT invoice_code
				FROM runsnet_payments
				WHERE lower(cust_id) = lower($1)
				AND invoice_code IS NOT NULL
				AND pay_date >= $2
				ORDER BY pay_date DESC LIMIT 1`,
				custID,
				wibDate24(s.now30(), -2)).Scan(&found)
		case ref.Expect != nil && *ref.Expect == "unpaid":
			err = pool.QueryRow(ctx, `SELECT invoice_code
				FROM runsnet_invoices
				WHERE lower(cust_id) = lower($1)
				AND status <> 'paid'
				ORDER BY periode ASC LIMIT 1`,
				custID).Scan(&found)
		default:
			err = pool.QueryRow(ctx, `SELECT invoice_code
				FROM runsnet_invoices
				WHERE lower(cust_id) = lower($1)
				ORDER BY periode DESC LIMIT 1`,
				custID).Scan(&found)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return InvoiceImage30{}, err
		}
		if err == nil {
			code = &found
		}
	}
	var inv *invoice28
	if code != nil {
		invoices, err := s.base.base.loadInvoices28(
			ctx, s.now30(), []string{*code})
		if err != nil {
			return InvoiceImage30{}, err
		}
		if len(invoices) > 0 {
			inv = &invoices[0]
			inv.phones = []string{}
		}
	}
	if inv == nil {
		if ref.Expect != nil && *ref.Expect == "paid" &&
			ref.Code == nil {
			return InvoiceImage30{Skip: "RunsNet belum " +
					"mencatat pembayaran baru pelanggan ini"},
				nil
		}
		return InvoiceImage30{
			Skip: "invoice RunsNet tidak ditemukan"}, nil
	}
	if ref.Expect != nil && *ref.Expect == "paid" &&
		inv.status != "paid" {
		return InvoiceImage30{Skip: "RunsNet belum " +
			"mencatat " + inv.invoiceCode + " lunas"}, nil
	}
	if ref.Expect != nil && *ref.Expect == "unpaid" &&
		inv.status == "paid" {
		return InvoiceImage30{Skip: inv.invoiceCode +
			" sudah lunas di RunsNet"}, nil
	}
	brand, methods, err := s.base.base.branding28(ctx)
	if err != nil {
		return InvoiceImage30{}, err
	}
	verifyURL := base26.invoiceVerifyURL26(inv.invoiceCode)
	var pngBytes []byte
	if s.base.base.ImageRender != nil {
		pngBytes, err = s.base.base.ImageRender(
			*inv, brand, methods, verifyURL)
	} else {
		pngBytes, err = renderInvoicePNG28(
			*inv, brand, methods, verifyURL)
	}
	if err != nil {
		return InvoiceImage30{}, err
	}
	return InvoiceImage30{Code: inv.invoiceCode,
		Base64: base64.StdEncoding.EncodeToString(
			pngBytes)}, nil
}
