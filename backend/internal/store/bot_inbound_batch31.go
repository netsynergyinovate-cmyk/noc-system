package store

// Batch 31 bot inbound cutover 1 endpoint POST
// /api/bot/inbound (sisa 66->65/370 sesudah flag
// GO_BOT_INBOUND literal "1" app-saja menyala, paling
// akhir sesudah shadow selisih-nol + dedupe legacy
// terbukti). Handler Go Jalur A paritas legacy
// handleInbound: klaim dedupe tabel bot_inbound_dedupe
// yang sama bila messageId terisi (selalu ditegakkan
// di Go selama inbound Go melayani, pola Q2: flag
// GO_BOT_DEDUPE app-saja tidak sampai backend;
// mematikan dedupe sendirian tidak mematikan dedupe
// era Go, urutan mati inbound dulu), baca sender +
// sesi, paymentInfo + brand, engine botengine
// existing, upsert sesi selalu, tandai klaim done /
// lepas klaim saat error (finalisasi dedupe ctx
// terlepas WithoutCancel+5 dtk, M1/P1-5). Nol tap
// shadow dari jalur Go, nol kirim WA langsung,
// nol LLM (reply/mute/llm
// dikembalikan ke gateway persis legacy). Deps baca
// pakai ulang shadow Batch 27 (facts/findCustomer/
// pendingRequest/listPhones); deps efek nyata di
// sini (clear/add/remove phone, proofName->settle26)
// + efek keluar wifi/reboot/ont/usage-live lewat
// InboundEffects31 (httpapi, mesin GenieACS/router
// existing). Audit hanya 2 persis legacy:
// bot_wifi_changed + cpe_diagnostic_reboot_device.
// Urutan tulis rapuh legacy dipertahankan (efek deps
// sebelum upsert sesi, nol transaksi lintas langkah).
// Env BOT_PACKAGE_INFO dibaca per panggilan (whitelist
// kosong app+backend, nilai tidak disalin; nilai
// efektif wajib sama sebelum flag Q9). Log hanya hash
// pendek + kelas error, nol PII/teks/sandi/messageId.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/botengine"
	"noc-isp/backend/internal/fase1"
)

type Batch31Store struct {
	base *Batch30Store
	// Now jam inbound (klaim dedupe, sesi, engine);
	// kosong = jam Batch30Store.
	Now func() time.Time
	// Env sumber BOT_PACKAGE_INFO; kosong = env
	// Batch26Store/os.Getenv. Nilai tidak dilog.
	Env func(string) string
}

func NewBatch31Store(base *Batch30Store) *Batch31Store {
	return &Batch31Store{base: base}
}

func (s *Batch31Store) Base30() *Batch30Store { return s.base }

func (s *Batch31Store) checkPool31() error {
	if s == nil || s.base == nil {
		return errors.New("database pool nil")
	}
	return s.base.checkPool30()
}

func (s *Batch31Store) pool31() *pgxpool.Pool {
	return s.base.pool30()
}

func (s *Batch31Store) base26() *Batch26Store {
	return s.base.base.base.base
}

func (s *Batch31Store) now31() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return s.base.now30()
}

func (s *Batch31Store) packageInfo31() string {
	if s.Env != nil {
		return strings.TrimSpace(strings.ReplaceAll(
			s.Env("BOT_PACKAGE_INFO"), `\n`, "\n"))
	}
	return s.base26().envBot26("BOT_PACKAGE_INFO")
}

// ErrCustomerNotFound31 cermin ApiError 404
// CUSTOMER_NOT_FOUND enqueueDiagnosticTask legacy
// yang lolos wrapper route apa adanya (bukan 500).
var ErrCustomerNotFound31 = errors.New("CUSTOMER_NOT_FOUND")

type InboundInput31 struct {
	Phone     string
	Text      string
	Name      *string
	FromOwner bool
	MessageID *string
	// Text/NameLoneSurrogate: escape \\uD800-DFFF tak
	// berpasangan di raw JSON (handler). Decode Go
	// mengubahnya jadi U+FFFD; legacy jsonb menolak
	// lone surrogate di history/data sesi = 500
	// sesudah efek, sesi tidak ter-upsert.
	TextLoneSurrogate bool
	NameLoneSurrogate bool
}

// InboundResult31 hasil legacy minus session; field
// opsional absen persis undefined JSON legacy.
type InboundResult31 struct {
	Action      string             `json:"action"`
	Text        *string            `json:"text,omitempty"`
	Fallback    *string            `json:"fallback,omitempty"`
	AdminNotice *string            `json:"adminNotice,omitempty"`
	Notify      []botengine.Notify `json:"notify,omitempty"`
}

// LiveUsage31 laju queue router pelanggan (bagian live
// UsageInfo engine).
type LiveUsage31 struct {
	DownloadBps    float64
	UploadBps      float64
	MaxDownloadBps float64
	MaxUploadBps   float64
}

// InboundEffects31 efek keluar nyata (GenieACS/router)
// yang diimplementasikan httpapi di atas mesin
// existing. Semantik error persis deps legacy:
// ChangeWifi/Reboot memetakan kegagalan modem jadi
// teks (error hanya untuk kegagalan di luar try
// legacy / ApiError), Ont melempar error baca detail,
// UsageLive error ditelan pemanggil jadi liveError.
type InboundEffects31 interface {
	ChangeWifi31(ctx context.Context, customerID string,
		ssid *string, password, userID string) (string, error)
	Reboot31(ctx context.Context, customerID,
		userID string) (string, error)
	Ont31(ctx context.Context, customerID string,
		fresh bool) (*botengine.OntInfo, string, error)
	UsageLive31(ctx context.Context,
		customer *Customer31) (*LiveUsage31, error)
}

// Customer31 baris pelanggan untuk resolve device /
// queue live / task reboot.
type Customer31 struct {
	ID       string
	Name     string
	Pppoe    string
	RouterID string
}

// Customer31ByID select pelanggan; id bukan UUID =
// error cast Postgres persis legacy (500).
func (s *Batch31Store) Customer31ByID(ctx context.Context,
	id string) (*Customer31, error) {
	if err := s.checkPool31(); err != nil {
		return nil, err
	}
	var c Customer31
	err := s.pool31().QueryRow(ctx, `SELECT id::text, name,
		pppoe_username, router_id::text FROM customers
		WHERE id=$1::uuid`, id).Scan(
		&c.ID, &c.Name, &c.Pppoe, &c.RouterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// paymentMethodsText31 cermin paymentMethodsText
// invoice.ts (kind asing = "(undefined)" persis JS).
func paymentMethodsText31(methods []PaymentMethod26) string {
	labels := map[string]string{
		"bank": "Transfer Rekening", "tunai": "Tunai"}
	lines := make([]string, len(methods))
	for i, m := range methods {
		label, ok := labels[m.Kind]
		if !ok {
			label = "undefined"
		}
		line := "• " + m.Name + " (" + label + ")"
		if m.AccountNumber != nil && *m.AccountNumber != "" {
			line += " " + *m.AccountNumber
		}
		if m.AccountName != nil && *m.AccountName != "" {
			line += " a.n. " + *m.AccountName
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// HandleInbound31 persis handleInbound legacy (tanpa
// tap shadow: jalur Go tidak men-tap dirinya).
func (s *Batch31Store) HandleInbound31(ctx context.Context,
	in InboundInput31, userID string,
	effects InboundEffects31) (InboundResult31, error) {
	if err := s.checkPool31(); err != nil {
		return InboundResult31{}, err
	}
	pool := s.pool31()
	shadow := NewBatch27ShadowStore(s.base26())
	now := s.now31()
	var claimHash, claimToken string
	if in.MessageID != nil && *in.MessageID != "" {
		claimHash = DedupeHash27(in.Phone, *in.MessageID)
		token, claimed, err := shadow.ClaimDedupe27(
			ctx, claimHash, now)
		if err != nil {
			return InboundResult31{}, err
		}
		if !claimed {
			return InboundResult31{Action: "mute"}, nil
		}
		claimToken = token
	}
	result, err := s.runInbound31(ctx, pool, shadow,
		in, userID, effects, now)
	if err != nil {
		// Error sesudah klaim: klaim dilepas hanya
		// sebagai pemiliknya agar retry boleh proses
		// ulang; gagal lepas ditelan persis legacy.
		if claimHash != "" {
			s.releaseDedupe31(ctx, shadow,
				claimHash, claimToken)
		}
		return InboundResult31{}, err
	}
	if claimHash != "" {
		// Tandai done hanya sebagai pemilik; gagal
		// tidak melepas klaim (efek sudah terjadi).
		s.completeDedupe31(ctx, shadow,
			claimHash, claimToken, result.Action)
	}
	return result, nil
}

// dedupeFinalizeTimeout31 batas lepas/tandai klaim
// dedupe (M1 review Dewi/P1-5 Galang): konteks
// handler bisa sudah timeout/batal persis saat
// finalisasi dibutuhkan (engine/deps gagal karena
// ctx mati, atau sukses mepet deadline 175 dtk),
// jadi finalisasi memakai konteks terlepas
// berbatas pendek pola existing repo
// (context.WithoutCancel + timeout, pola audit
// middleware/unlock alignment), bukan ctx handler
// apa adanya. Tanpa ini klaim tertinggal
// processing sampai lease 15 menit: retry sah
// dijawab mute padahal belum tentu selesai, dan
// replay sesudah lease bisa memproses ulang efek.
const dedupeFinalizeTimeout31 = 5 * time.Second

func dedupeFinalizeCtx31(ctx context.Context) (
	context.Context, context.CancelFunc) {
	return context.WithTimeout(
		context.WithoutCancel(ctx),
		dedupeFinalizeTimeout31)
}

// releaseDedupe31 melepas klaim sebagai pemilik
// (fencing owner_token) dengan ctx terlepas; gagal
// ditelan (hasil inbound tidak berubah) tetapi
// di-warn hash pendek saja, nol PII/messageId.
func (s *Batch31Store) releaseDedupe31(
	ctx context.Context, shadow *Batch27ShadowStore,
	claimHash, claimToken string) {
	fctx, cancel := dedupeFinalizeCtx31(ctx)
	defer cancel()
	applied, err := shadow.ReleaseDedupe27(
		fctx, claimHash, claimToken)
	if err != nil || !applied {
		s.base26().logger26().Warn(
			"batch31 lepas dedupe gagal/direbut",
			"hash", claimHash[:12])
	}
}

// completeDedupe31 menandai klaim done sebagai
// pemilik dengan ctx terlepas; gagal tidak melepas
// klaim (efek sudah terjadi), warn hash pendek.
func (s *Batch31Store) completeDedupe31(
	ctx context.Context, shadow *Batch27ShadowStore,
	claimHash, claimToken, action string) {
	fctx, cancel := dedupeFinalizeCtx31(ctx)
	defer cancel()
	applied, err := shadow.CompleteDedupe27(
		fctx, claimHash, claimToken, action)
	if err != nil || !applied {
		s.base26().logger26().Warn(
			"batch31 tandai dedupe done gagal/direbut",
			"hash", claimHash[:12])
	}
}

func (s *Batch31Store) runInbound31(ctx context.Context,
	pool *pgxpool.Pool, shadow *Batch27ShadowStore,
	in InboundInput31, userID string,
	effects InboundEffects31,
	now time.Time) (InboundResult31, error) {
	var sender botengine.Sender
	var boundID, boundRole *string
	err := pool.QueryRow(ctx, `SELECT customer_id::text, role
		FROM bot_phones WHERE phone=$1`, in.Phone).Scan(
		&boundID, &boundRole)
	switch {
	case err == nil:
		sender = botengine.Sender{Kind: "customer",
			CustomerID: *boundID, Role: *boundRole}
	case errors.Is(err, pgx.ErrNoRows):
		sender = botengine.Sender{Kind: "guest"}
	default:
		return InboundResult31{}, err
	}
	session, err := s.readSession31(ctx, pool, in.Phone, now)
	if err != nil {
		return InboundResult31{}, err
	}
	methods, err := s.base26().ListPaymentMethods26(ctx)
	if err != nil {
		return InboundResult31{}, err
	}
	paymentInfo := paymentMethodsText31(methods)
	brand, err := s.base26().botBrand26(ctx)
	if err != nil {
		return InboundResult31{}, err
	}
	deps := &inboundDeps31{
		s: s, ctx: ctx, shadow: shadow, userID: userID,
		effects: effects, now: now,
		cfg: botengine.Config{Brand: brand,
			PaymentInfo: paymentInfo,
			PackageInfo: s.packageInfo31()},
	}
	got, err := botengine.RunBot(botengine.Input{
		Phone: in.Phone, Text: in.Text, Name: in.Name,
		FromOwner: in.FromOwner, Sender: sender,
		Session: session, Now: now,
	}, deps)
	if err != nil {
		return InboundResult31{}, err
	}
	// Slice history 500 UTF-16 membelah surrogate
	// (mis. menu greeted fallback 502 unit, emoji di
	// batas) = lone surrogate ditolak jsonb legacy
	// 500 sesudah efek; Go meniru, bukan FFFD diam.
	said31 := fase1.JSTrim(in.Text)
	if session.State == "wifi_pass" ||
		session.State == "wifi_confirm" {
		said31 = "[sandi disembunyikan]"
	}
	if historySliceSplitsSurrogate29(said31) ||
		(got.Action == "reply" && got.Text != nil &&
			historySliceSplitsSurrogate29(*got.Text)) {
		return InboundResult31{},
			errors.New("lone surrogate hasil slice history")
	}
	if (in.TextLoneSurrogate || in.NameLoneSurrogate) &&
		sessionNewFFFD31(session, got.Session) {
		// Cermin penolakan jsonb legacy: efek engine
		// sudah terjadi, upsert sesi gagal 500,
		// klaim dedupe dilepas pemanggil.
		return InboundResult31{},
			errors.New("lone surrogate di sesi bot")
	}
	if err := s.upsertSession31(ctx, pool, in.Phone,
		got.Session); err != nil {
		return InboundResult31{}, err
	}
	return InboundResult31{
		Action: got.Action, Text: got.Text,
		Fallback:    got.Fallback,
		AdminNotice: got.AdminNotice, Notify: got.Notify,
	}, nil
}

func (s *Batch31Store) readSession31(ctx context.Context,
	pool *pgxpool.Pool, phone string,
	now time.Time) (botengine.Session, error) {
	var sess botengine.Session
	var dataRaw, historyRaw []byte
	err := pool.QueryRow(ctx, `SELECT state, data, history,
		pin_failed, pin_locked_until, paused_until, updated_at
		FROM bot_sessions WHERE phone=$1`, phone).Scan(
		&sess.State, &dataRaw, &historyRaw, &sess.PinFailed,
		&sess.PinLockedUntil, &sess.PausedUntil, &sess.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return botengine.IdleSession(now), nil
	}
	if err != nil {
		return botengine.Session{}, err
	}
	if len(dataRaw) > 0 {
		if err := json.Unmarshal(dataRaw, &sess.Data); err != nil {
			return botengine.Session{}, err
		}
	}
	if sess.Data == nil {
		sess.Data = map[string]string{}
	}
	if len(historyRaw) > 0 {
		if err := json.Unmarshal(historyRaw,
			&sess.History); err != nil {
			return botengine.Session{}, err
		}
	}
	return sess, nil
}

func (s *Batch31Store) upsertSession31(ctx context.Context,
	pool *pgxpool.Pool, phone string,
	sess botengine.Session) error {
	data := sess.Data
	if data == nil {
		data = map[string]string{}
	}
	history := sess.History
	if history == nil {
		history = []botengine.Turn{}
	}
	dataJSON, err := json.Marshal(data)
	if err != nil {
		return err
	}
	historyJSON, err := json.Marshal(history)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO bot_sessions
		(phone, state, data, history, pin_failed,
		 pin_locked_until, paused_until, updated_at)
		VALUES ($1,$2,$3::jsonb,$4::jsonb,$5,$6,$7,$8)
		ON CONFLICT (phone) DO UPDATE SET
		 state=EXCLUDED.state, data=EXCLUDED.data,
		 history=EXCLUDED.history,
		 pin_failed=EXCLUDED.pin_failed,
		 pin_locked_until=EXCLUDED.pin_locked_until,
		 paused_until=EXCLUDED.paused_until,
		 updated_at=EXCLUDED.updated_at`,
		phone, sess.State, string(dataJSON),
		string(historyJSON), sess.PinFailed,
		sess.PinLockedUntil, sess.PausedUntil, sess.UpdatedAt)
	return err
}

// sessionNewFFFD31: U+FFFD hasil decode lone
// surrogate masuk turn history baru (2 turn terakhir)
// atau data sesi yang berubah. U+FFFD sah tanpa raw
// lone tidak pernah sampai sini (flag handler).
func sessionNewFFFD31(before, after botengine.Session) bool {
	h := after.History
	if len(h) > 2 {
		h = h[len(h)-2:]
	}
	for _, turn := range h {
		if strings.ContainsRune(turn.T, '\uFFFD') {
			return true
		}
	}
	for k, v := range after.Data {
		if before.Data[k] != v &&
			strings.ContainsRune(v, '\uFFFD') {
			return true
		}
	}
	return false
}

// --- deps nyata ---

type inboundDeps31 struct {
	s       *Batch31Store
	ctx     context.Context
	shadow  *Batch27ShadowStore
	userID  string
	effects InboundEffects31
	now     time.Time
	cfg     botengine.Config
}

func (d *inboundDeps31) Facts(id string) (
	*botengine.CustomerFacts, error) {
	return d.shadow.facts27(d.ctx, id, d.now)
}

func (d *inboundDeps31) FindCustomer(code string) (
	string, string, bool, error) {
	return d.shadow.findCustomer27(d.ctx, code)
}

func (d *inboundDeps31) PendingRequest(phone string) (
	*string, error) {
	return d.shadow.pendingRequest27(d.ctx, phone, d.now)
}

func (d *inboundDeps31) ListPhones(id string) (
	[]botengine.PhoneEntry, error) {
	return d.shadow.listPhones27(d.ctx, id)
}

func (d *inboundDeps31) ClearRequest(phone string) error {
	_, err := d.s.pool31().Exec(d.ctx, `UPDATE bot_sessions
		SET state='idle', data='{}'::jsonb, updated_at=$2
		WHERE phone=$1 AND state='bind_wait'`,
		phone, d.s.now31())
	return err
}

// AddPhone persis addPhone legacy: transaksi + advisory
// lock per pelanggan, taken sebelum full, role primary
// bila belum ada. Nol audit jalur inbound.
func (d *inboundDeps31) AddPhone(customerID, phone string) (
	botengine.PhoneChange, error) {
	pool := d.s.pool31()
	tx, err := pool.Begin(d.ctx)
	if err != nil {
		return botengine.PhoneChange{}, err
	}
	defer tx.Rollback(d.ctx)
	if _, err := tx.Exec(d.ctx,
		`SELECT pg_advisory_xact_lock(hashtext($1))`,
		customerID); err != nil {
		return botengine.PhoneChange{}, err
	}
	rows, err := tx.Query(d.ctx, `SELECT phone, role
		FROM bot_phones WHERE customer_id=$1::uuid`, customerID)
	if err != nil {
		return botengine.PhoneChange{}, err
	}
	var existing []botengine.PhoneEntry
	for rows.Next() {
		var e botengine.PhoneEntry
		if err := rows.Scan(&e.Phone, &e.Role); err != nil {
			rows.Close()
			return botengine.PhoneChange{}, err
		}
		existing = append(existing, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return botengine.PhoneChange{}, err
	}
	var takenID string
	err = tx.QueryRow(d.ctx, `SELECT customer_id::text
		FROM bot_phones WHERE phone=$1`, phone).Scan(&takenID)
	switch {
	case err == nil:
		return botengine.PhoneChange{Reason: "taken"}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return botengine.PhoneChange{}, err
	}
	if len(existing) >= botengine.MaxPhones {
		return botengine.PhoneChange{Reason: "full"}, nil
	}
	role := "primary"
	var primaryPhone *string
	for _, e := range existing {
		if e.Role == "primary" {
			role = "member"
			p := e.Phone
			primaryPhone = &p
		}
	}
	if _, err := tx.Exec(d.ctx, `INSERT INTO bot_phones
		(phone, customer_id, role) VALUES ($1,$2::uuid,$3)`,
		phone, customerID, role); err != nil {
		return botengine.PhoneChange{}, err
	}
	if err := tx.Commit(d.ctx); err != nil {
		return botengine.PhoneChange{}, err
	}
	return botengine.PhoneChange{OK: true, Role: role,
		PrimaryPhone: primaryPhone}, nil
}

// RemovePhone persis deps legacy: primary ditolak, nol
// audit, nol promosi member (beda hapus-admin).
func (d *inboundDeps31) RemovePhone(customerID,
	phone string) (string, error) {
	pool := d.s.pool31()
	var role string
	err := pool.QueryRow(d.ctx, `SELECT role FROM bot_phones
		WHERE customer_id=$1::uuid AND phone=$2`,
		customerID, phone).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "notfound", nil
	}
	if err != nil {
		return "", err
	}
	if role == "primary" {
		return "primary", nil
	}
	if _, err := pool.Exec(d.ctx,
		`DELETE FROM bot_phones WHERE phone=$1`, phone); err != nil {
		return "", err
	}
	return "ok", nil
}

func (d *inboundDeps31) ChangeWifi(customerID string,
	ssid *string, password string) (string, error) {
	if d.effects == nil {
		return "", errors.New("efek inbound kosong")
	}
	return d.effects.ChangeWifi31(d.ctx, customerID,
		ssid, password, d.userID)
}

func (d *inboundDeps31) Reboot(customerID string) (
	string, error) {
	if d.effects == nil {
		return "", errors.New("efek inbound kosong")
	}
	return d.effects.Reboot31(d.ctx, customerID, d.userID)
}

func (d *inboundDeps31) Ont(customerID string, fresh bool) (
	*botengine.OntInfo, string, error) {
	if d.effects == nil {
		return nil, "", errors.New("efek inbound kosong")
	}
	return d.effects.Ont31(d.ctx, customerID, fresh)
}

// Usage persis deps legacy: arsip 24 jam (agregat
// today/7d/month + since) + laju live bila diminta;
// gagal live ditelan jadi liveError.
func (d *inboundDeps31) Usage(customerID string,
	live bool) (*botengine.UsageInfo, error) {
	pool := d.s.pool31()
	var todayDL, todayUL, weekDL, weekUL,
		monthDL, monthUL, since *float64
	err := pool.QueryRow(d.ctx, `
		WITH b AS (
			SELECT date_trunc('day', now() AT TIME ZONE 'Asia/Jakarta') AT TIME ZONE 'Asia/Jakarta' AS day,
				date_trunc('month', now() AT TIME ZONE 'Asia/Jakarta') AT TIME ZONE 'Asia/Jakarta' AS month
		)
		SELECT
			sum(download_bytes) FILTER (WHERE bucket_start >= b.day)::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= b.day)::float8,
			sum(download_bytes) FILTER (WHERE bucket_start >= now() - interval '7 days')::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= now() - interval '7 days')::float8,
			sum(download_bytes) FILTER (WHERE bucket_start >= b.month)::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= b.month)::float8,
			extract(epoch FROM min(bucket_start))::float8
		FROM customer_traffic_samples, b
		WHERE customer_id = $1::uuid`, customerID).Scan(
		&todayDL, &todayUL, &weekDL, &weekUL,
		&monthDL, &monthUL, &since)
	if err != nil {
		return nil, err
	}
	out := &botengine.UsageInfo{
		Today: botengine.ByteUse{Download: derefF(todayDL),
			Upload: derefF(todayUL)},
		Last7d: botengine.ByteUse{Download: derefF(weekDL),
			Upload: derefF(weekUL)},
		ThisMonth: botengine.ByteUse{
			Download: derefF(monthDL),
			Upload:   derefF(monthUL)},
	}
	if since != nil {
		v := float64(int64(*since))
		out.Since = &v
	}
	if live {
		customer, err := d.s.Customer31ByID(d.ctx, customerID)
		if err != nil {
			return nil, err
		}
		if customer != nil && d.effects != nil {
			liveRate, lerr := d.effects.UsageLive31(
				d.ctx, customer)
			if lerr != nil {
				d.s.base26().logger26().Warn(
					"batch31 laju pelanggan gagal dibaca",
					"errorClass", fmt.Sprintf("%T", lerr))
				out.LiveError = true
			} else if liveRate != nil {
				out.Live = &struct {
					DownloadBps    float64 `json:"downloadBps"`
					UploadBps      float64 `json:"uploadBps"`
					MaxDownloadBps float64 `json:"maxDownloadBps"`
					MaxUploadBps   float64 `json:"maxUploadBps"`
				}{liveRate.DownloadBps, liveRate.UploadBps,
					liveRate.MaxDownloadBps,
					liveRate.MaxUploadBps}
			}
		}
	}
	return out, nil
}

func (d *inboundDeps31) Hash(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func (d *inboundDeps31) Config() botengine.Config {
	return d.cfg
}

// --- proofName (proofByNameAny legacy) ---

var nameFiller31 = map[string]bool{
	"ATAS": true, "NAMA": true, "NAMANYA": true, "PAK": true,
	"BAPAK": true, "IBU": true, "KAK": true, "MAS": true,
	"MBAK": true, "SAYA": true, "DAFTAR": true, "WIFI": true,
	"YANG": true, "DULU": true, "PEMASANGAN": true,
}

var nonNameRe31 = regexp.MustCompile(`[^A-Z ]+`)
var uuidRe31 = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (d *inboundDeps31) customersByName31(text string) (
	[]customer26, error) {
	words := []string{}
	for _, w := range strings.Fields(nonNameRe31.ReplaceAllString(
		strings.ToUpper(text), " ")) {
		if len(w) >= 3 && !nameFiller31[w] {
			words = append(words, w)
		}
	}
	if len(words) > 5 {
		words = words[:5]
	}
	if len(words) == 0 {
		return nil, nil
	}
	conds := make([]string, len(words))
	args := make([]any, len(words))
	for i, w := range words {
		conds[i] = fmt.Sprintf(`(upper(c.name) LIKE $%d OR `+
			`upper(coalesce(rc.name, '')) LIKE $%d)`, i+1, i+1)
		args[i] = "%" + w + "%"
	}
	rows, err := d.s.pool31().Query(d.ctx, `SELECT c.id::text,
		c.name, split_part(c.pppoe_username, '@', 1)
		FROM customers c
		LEFT JOIN runsnet_customers rc
			ON lower(rc.cust_id) =
				lower(split_part(c.pppoe_username, '@', 1))
		WHERE `+strings.Join(conds, " AND ")+` LIMIT 10`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []customer26
	for rows.Next() {
		var c customer26
		if err := rows.Scan(&c.id, &c.name, &c.code); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ProofName persis proofByNameAny: klaim waiting_name,
// cari ID/nama, nama kembar dipilah nominal, cocok
// tunggal settle26 (trigger Kasir + struk + antre
// wa_outbox), 3x gagal klaim review + adminNotice.
func (d *inboundDeps31) ProofName(phone, text,
	claimID string, tries int) (botengine.ProofResult, error) {
	if !uuidRe31.MatchString(claimID) {
		// Legacy eq kolom uuid: id rusak = error PG 500.
		return botengine.ProofResult{},
			errors.New("claim id bukan uuid")
	}
	pool := d.s.pool31()
	var readRaw []byte
	var status string
	err := pool.QueryRow(d.ctx, `SELECT read, status
		FROM bot_payment_claims WHERE id=$1::uuid AND phone=$2`,
		claimID, phone).Scan(&readRaw, &status)
	if errors.Is(err, pgx.ErrNoRows) || status != "waiting_name" {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return botengine.ProofResult{}, err
		}
		return botengine.ProofResult{Done: true,
			Text: "🙏 Baik, Kak. Ada lagi yang bisa kami bantu? Ketik *MENU* ya."}, nil
	}
	if err != nil {
		return botengine.ProofResult{}, err
	}
	var read ReceiptRead26
	if err := json.Unmarshal(readRaw, &read); err != nil {
		return botengine.ProofResult{}, err
	}
	var found []customer26
	if id, name, ok, ferr := d.shadow.findCustomer27(
		d.ctx, text); ferr != nil {
		return botengine.ProofResult{}, ferr
	} else if ok {
		found = []customer26{{id: id, name: name,
			code: strings.ToLower(strings.TrimSpace(text))}}
	} else {
		found, err = d.customersByName31(text)
		if err != nil {
			return botengine.ProofResult{}, err
		}
	}
	if len(found) > 1 && read.Amount != nil &&
		*read.Amount != 0 {
		var fits []customer26
		for _, c := range found {
			unpaid, uerr := d.s.base26().unpaidOf26(d.ctx, c.code)
			if uerr != nil {
				return botengine.ProofResult{}, uerr
			}
			if invoicesForAmount26(
				float64(*read.Amount), unpaid) != nil {
				fits = append(fits, c)
			}
		}
		found = fits
	}
	if len(found) == 1 {
		c := found[0]
		note := fmt.Sprintf("\n📱 Nomor %s belum terdaftar, "+
			"mengaku %q → %s (ID %s). Diusulkan di Telegram: "+
			"Verifikasi nomor.", phone, jsSlice26(text, 60),
			c.name, c.code)
		// %q Go meng-escape beda dari kutip JS legacy;
		// bangun persis legacy.
		note = "\n📱 Nomor " + phone + " belum terdaftar, " +
			"mengaku \"" + jsSlice26(text, 60) + "\" → " +
			c.name + " (ID " + c.code + "). Diusulkan di " +
			"Telegram: Verifikasi nomor."
		reply, serr := d.s.base26().settle26(d.ctx, claimID,
			&c, phone, read, d.userID, note)
		if serr != nil {
			return botengine.ProofResult{}, serr
		}
		return botengine.ProofResult{Text: reply.Text,
			AdminNotice: reply.AdminNotice, Done: reply.Done}, nil
	}
	if tries+1 < 3 {
		detail := "belum ketemu"
		if len(found) > 0 {
			detail = "cocok dengan beberapa pelanggan"
		}
		return botengine.ProofResult{Done: false,
			Text: "🙏 Maaf Kak, nama itu " + detail +
				" di data kami.\nBoleh tulis *nama lengkap* " +
				"sesuai pendaftaran WiFi, atau *ID pelanggan* " +
				"(ada di invoice)?"}, nil
	}
	reasonsJSON, _ := json.Marshal(
		[]string{"nama pendaftaran tidak ditemukan"})
	if _, err := pool.Exec(d.ctx, `UPDATE bot_payment_claims
		SET status='review', reasons=$2::jsonb WHERE id=$1::uuid`,
		claimID, string(reasonsJSON)); err != nil {
		return botengine.ProofResult{}, err
	}
	amountText := "nominal tak terbaca"
	if read.Amount != nil && *read.Amount != 0 {
		amountText = rupiah26(float64(*read.Amount))
	}
	bankText := read.Bank
	if bankText == "" {
		bankText = "?"
	}
	senderText := read.SenderName
	if senderText == "" {
		senderText = "?"
	}
	notice := "🧾 BUKTI TRANSFER dari nomor belum terdaftar " +
		phone + " (" + amountText + " via " + bankText +
		", pengirim \"" + senderText + "\"): nama \"" +
		jsSlice26(text, 60) +
		"\" tidak ditemukan / kembar. Mohon cek manual."
	return botengine.ProofResult{Done: true,
		Text: "🙏 Terima kasih, Kak. Datanya kami teruskan " +
			"ke *petugas* untuk dicek manual ya, nanti kami " +
			"kabari lewat WhatsApp ini. 😊",
		AdminNotice: &notice}, nil
}

// --- helper DB efek httpapi (audit/task reboot) ---

// AuditWifi31 audit bot_wifi_changed persis legacy
// (target customerId, detail fields+status, nol sandi).
func (s *Batch31Store) AuditWifi31(ctx context.Context,
	userID, customerID string, ssidPresent bool,
	status string) error {
	if err := s.checkPool31(); err != nil {
		return err
	}
	fields := []string{"sandi"}
	if ssidPresent {
		fields = []string{"ssid", "sandi"}
	}
	detail, _ := json.Marshal(map[string]any{
		"fields": fields, "status": status})
	_, err := s.pool31().Exec(ctx, `INSERT INTO audit_log
		(user_id, action, target, detail)
		VALUES ($1, 'bot_wifi_changed', $2, $3::jsonb)`,
		userID, customerID, string(detail))
	return err
}

// RebootRecent31 jeda reboot 5 menit dari cpe_tasks.
func (s *Batch31Store) RebootRecent31(ctx context.Context,
	customerID string, now time.Time) (bool, error) {
	if err := s.checkPool31(); err != nil {
		return false, err
	}
	var n int64
	err := s.pool31().QueryRow(ctx, `SELECT count(*)
		FROM cpe_tasks WHERE customer_id=$1::uuid
		AND action='reboot_device' AND created_at > $2`,
		customerID, now.Add(-5*time.Minute)).Scan(&n)
	return n > 0, err
}

type RebootTask31 struct {
	ID      string
	Payload json.RawMessage
}

// CreateRebootTask31 transaksi enqueueDiagnosticTask
// reboot_device: insert cpe_tasks pending + audit
// cpe_diagnostic_reboot_device detail persis legacy
// (tanpa sanitasi Batch 18: audit inbound persis).
func (s *Batch31Store) CreateRebootTask31(
	ctx context.Context, userID string,
	customer *Customer31) (*RebootTask31, error) {
	if err := s.checkPool31(); err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{
		"parameters":    map[string]any{},
		"customerName":  customer.Name,
		"pppoeUsername": customer.Pppoe,
	})
	tx, err := s.pool31().Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var task RebootTask31
	if err := tx.QueryRow(ctx, `INSERT INTO cpe_tasks
		(customer_id, action, payload, created_by, status)
		VALUES ($1::uuid, 'reboot_device', $2::jsonb, $3,
			'pending')
		RETURNING id::text, payload`,
		customer.ID, string(payload), userID).Scan(
		&task.ID, &task.Payload); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(map[string]any{
		"taskId":     task.ID,
		"action":     "reboot_device",
		"parameters": map[string]any{},
	})
	if _, err := tx.Exec(ctx, `INSERT INTO audit_log
		(user_id, action, target, detail)
		VALUES ($1, 'cpe_diagnostic_reboot_device', $2,
			$3::jsonb)`, userID, customer.ID,
		string(detail)); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &task, nil
}

// FinishRebootTask31 update final task persis legacy.
func (s *Batch31Store) FinishRebootTask31(
	ctx context.Context, taskID, status string,
	payload json.RawMessage, now time.Time) error {
	if err := s.checkPool31(); err != nil {
		return err
	}
	_, err := s.pool31().Exec(ctx, `UPDATE cpe_tasks
		SET status=$2, payload=$3::jsonb, updated_at=$4
		WHERE id=$1::uuid`, taskID, status,
		string(payload), now)
	return err
}
