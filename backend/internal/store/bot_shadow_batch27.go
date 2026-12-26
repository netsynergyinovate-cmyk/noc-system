package store

// Batch 27 fondasi dedupe messageId + shadow bot (0 endpoint publik,
// sisa tetap 103/370). Flag GO_BOT_DEDUPE app-saja (Next menegakkan,
// Go menyediakan klaim yang sama untuk Batch 31 + tes PG), GO_BOT_SHADOW
// app+backend literal "1": rute internal POST /internal/bot/shadow hanya
// terdaftar bila backend menyala. Shadow deps baca read-only
// (facts/findCustomer/pendingRequest/listPhones SELECT saja) + recording
// mock efek/ont/usage: nol kirim WA, nol tulis sesi/tabel apa pun, nol
// LLM, nol GenieACS. Dedupe tabel bot_inbound_dedupe hash sha256 saja.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/botengine"
)

type Batch27ShadowStore struct {
	base *Batch26Store
}

func NewBatch27ShadowStore(base *Batch26Store) *Batch27ShadowStore {
	return &Batch27ShadowStore{base: base}
}

// DedupeHash27 kunci klaim: sha256(phone + "\0" + messageId) hex.
func DedupeHash27(phone, messageID string) string {
	sum := sha256.Sum256([]byte(phone + "\x00" + messageID))
	return hex.EncodeToString(sum[:])
}

const (
	dedupeLease27     = 15 * time.Minute
	dedupeRetention27 = 30 * 24 * time.Hour
)

// pool27 mengembalikan pool atau error bila store/pool kosong (m7).
func (s *Batch27ShadowStore) pool27() (*pgxpool.Pool, error) {
	if s == nil || s.base == nil || s.base.base == nil || s.base.base.base == nil ||
		s.base.base.base.pool == nil {
		return nil, errors.New("database pool nil")
	}
	return s.base.base.base.pool, nil
}

// ClaimDedupe27 klaim-dulu unik ON CONFLICT; klaim processing lewat lease
// boleh direbut tepat satu perebut. Mengembalikan token pemilik acak
// (fencing M1/P1-1): hanya token ini yang boleh complete/release klaim,
// pemilik lama yang direbut tidak bisa menandai/menghapus klaim perebut.
// Cermin claimDedupe Next.
func (s *Batch27ShadowStore) ClaimDedupe27(ctx context.Context, hash string, now time.Time) (string, bool, error) {
	pool, err := s.pool27()
	if err != nil {
		return "", false, err
	}
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", false, err
	}
	ownerToken := hex.EncodeToString(tokenBytes)
	// Cleanup retensi oportunistik terbatas, best-effort.
	_, _ = pool.Exec(ctx, `DELETE FROM bot_inbound_dedupe WHERE dedupe_hash IN
		(SELECT dedupe_hash FROM bot_inbound_dedupe WHERE claimed_at < $1 ORDER BY claimed_at LIMIT 100)`,
		now.Add(-dedupeRetention27))
	var got string
	err = pool.QueryRow(ctx, `INSERT INTO bot_inbound_dedupe (dedupe_hash, owner_token, status, claimed_at)
		VALUES ($1, $2, 'processing', $3) ON CONFLICT (dedupe_hash) DO NOTHING RETURNING dedupe_hash`,
		hash, ownerToken, now).Scan(&got)
	if err == nil {
		return ownerToken, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	err = pool.QueryRow(ctx, `UPDATE bot_inbound_dedupe
		SET claimed_at=$3, owner_token=$2, action=NULL, completed_at=NULL
		WHERE dedupe_hash=$1 AND status='processing' AND claimed_at < $4 RETURNING dedupe_hash`,
		hash, ownerToken, now, now.Add(-dedupeLease27)).Scan(&got)
	if err == nil {
		return ownerToken, true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return "", false, err
}

func isNoRows27(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// CompleteDedupe27 menandai done hanya sebagai pemilik klaim (fencing
// owner_token + status processing). applied=false bila klaim sudah
// direbut/selesai — baris perebut tidak disentuh.
func (s *Batch27ShadowStore) CompleteDedupe27(ctx context.Context, hash, ownerToken, action string) (bool, error) {
	pool, err := s.pool27()
	if err != nil {
		return false, err
	}
	tag, err := pool.Exec(ctx, `UPDATE bot_inbound_dedupe
		SET status='done', action=$3, completed_at=now()
		WHERE dedupe_hash=$1 AND owner_token=$2 AND status='processing'`, hash, ownerToken, action)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ReleaseDedupe27 melepas klaim hanya sebagai pemiliknya (fencing sama).
func (s *Batch27ShadowStore) ReleaseDedupe27(ctx context.Context, hash, ownerToken string) (bool, error) {
	pool, err := s.pool27()
	if err != nil {
		return false, err
	}
	tag, err := pool.Exec(ctx, `DELETE FROM bot_inbound_dedupe
		WHERE dedupe_hash=$1 AND owner_token=$2 AND status='processing'`, hash, ownerToken)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// PreReads27 hasil baca deps legacy pra-keputusan yang ditangkap tap
// Next (M2): listPhones per customerId + pendingRequest per phone apa
// adanya sebelum efek legacy menulis. Bila terisi, shadow memakainya
// sebagai otoritatif (kunci absen = kosong/null) dan tidak membaca
// bot_phones/bot_sessions sesudah efek — bind pertama/IZINKAN tidak
// lagi selisih sistematis. Absen (payload manual lama) = baca hidup.
type PreReads27 struct {
	Phones []struct {
		CustomerID string                 `json:"customerId"`
		Phones     []botengine.PhoneEntry `json:"phones"`
	} `json:"phones"`
	Pending []struct {
		Phone      string  `json:"phone"`
		CustomerID *string `json:"customerId"`
	} `json:"pending"`
}

// ShadowInput27 payload tap Next sesudah hasil legacy. Tanpa messageId
// (tidak dibutuhkan keputusan; field asing ditolak handler P1-2).
type ShadowInput27 struct {
	Input struct {
		Phone     string  `json:"phone"`
		Text      string  `json:"text"`
		Name      *string `json:"name"`
		FromOwner bool    `json:"fromOwner"`
	} `json:"input"`
	Sender   botengine.Sender  `json:"sender"`
	Session  botengine.Session `json:"session"`
	Now      time.Time         `json:"now"`
	Config   botengine.Config  `json:"config"`
	PreReads *PreReads27       `json:"preReads,omitempty"`
	Legacy   botengine.Result  `json:"legacy"`
}

type ShadowOutcome27 struct {
	Same       bool
	DiffFields []string
	Effects    []string
}

// RunShadow27 menjalankan botengine atas snapshot pra-keputusan dan
// membandingkan dengan hasil legacy. Nol tulis: deps efek recording mock.
func (s *Batch27ShadowStore) RunShadow27(ctx context.Context, in ShadowInput27) (ShadowOutcome27, error) {
	deps := s.shadowDeps27(ctx, in.Config, in.Now, in.PreReads)
	got, err := botengine.RunBot(botengine.Input{
		Phone: in.Input.Phone, Text: in.Input.Text, Name: in.Input.Name,
		FromOwner: in.Input.FromOwner, Sender: in.Sender, Session: in.Session, Now: in.Now,
	}, deps)
	if err != nil {
		return ShadowOutcome27{}, err
	}
	diff := botengine.Compare(in.Legacy, got)
	return ShadowOutcome27{Same: len(diff) == 0, DiffFields: diff, Effects: deps.Effects}, nil
}

func (s *Batch27ShadowStore) shadowDeps27(ctx context.Context, cfg botengine.Config, now time.Time, pre *PreReads27) *botengine.RecordingDeps {
	return &botengine.RecordingDeps{
		Cfg: cfg,
		FactsFn: func(customerID string) (*botengine.CustomerFacts, error) {
			return s.facts27(ctx, customerID, now)
		},
		FindCustomerFn: func(code string) (string, string, bool, error) {
			return s.findCustomer27(ctx, code)
		},
		PendingRequestFn: func(phone string) (*string, error) {
			if pre != nil {
				for _, p := range pre.Pending {
					if p.Phone == phone {
						return p.CustomerID, nil
					}
				}
				return nil, nil
			}
			return s.pendingRequest27(ctx, phone, now)
		},
		ListPhonesFn: func(customerID string) ([]botengine.PhoneEntry, error) {
			if pre != nil {
				for _, p := range pre.Phones {
					if p.CustomerID == customerID {
						return p.Phones, nil
					}
				}
				return nil, nil
			}
			return s.listPhones27(ctx, customerID)
		},
		// Ont/UsageFn kosong: recording mock canned, tidak pernah fresh/live.
	}
}

func (s *Batch27ShadowStore) facts27(ctx context.Context, customerID string, now time.Time) (*botengine.CustomerFacts, error) {
	pool, err := s.pool27()
	if err != nil {
		return nil, err
	}
	var f botengine.CustomerFacts
	var pppoe string
	err = pool.QueryRow(ctx, `SELECT name, pppoe_username, is_online, optical_power::float8,
		coalesce(isolir_router, billing_status = 'isolir'), last_updated_at
		FROM customers WHERE id=$1`, customerID).
		Scan(&f.Name, &pppoe, &f.IsOnline, &f.OpticalDbm, &f.Isolir, &f.UpdatedAt)
	if err != nil {
		if isNoRows27(err) {
			return nil, nil
		}
		return nil, err
	}
	f.Code = strings.Split(pppoe, "@")[0]
	rows, err := pool.Query(ctx, `SELECT periode, due_date, remaining_amount::float8 FROM runsnet_invoices
		WHERE cust_id=$1 AND status <> 'paid' ORDER BY due_date ASC`, f.Code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var inv botengine.Invoice
		if err := rows.Scan(&inv.Periode, &inv.DueDate, &inv.Remaining); err != nil {
			return nil, err
		}
		if inv.Remaining > 0 {
			f.Unpaid = append(f.Unpaid, inv)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lp, err := s.lastProof27(ctx, customerID, f.Code, now.Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	f.LastProof = lp
	return &f, nil
}

func rp27(n float64) string {
	// Cermin rp() invoice.ts: Rp + ribuan titik.
	v := int64(math.Floor(n + 0.5))
	s := fmt.Sprint(v)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return "Rp" + b.String()
}

type unpaidRow27 struct {
	code      string
	remaining float64
}

// filterUnpaid27 cermin filter unpaidOf legacy (bot-payment.service):
// remaining > 0 dan invoice yang sudah dilunasi bukti verified dibuang.
func filterUnpaid27(rows []unpaidRow27, verified map[string]bool) []unpaidRow27 {
	out := rows[:0]
	for _, r := range rows {
		if r.remaining > 0 && !verified[r.code] {
			out = append(out, r)
		}
	}
	return out
}

// unpaidOf27 cermin unpaidOf legacy persis (M3): cust_id lower-case
// (bukan persis seperti daftar unpaid facts) + pengecualian invoice
// bukti verified yang RunsNet belum mencatat lunas.
func (s *Batch27ShadowStore) unpaidOf27(ctx context.Context, code string) ([]unpaidRow27, error) {
	pool, err := s.pool27()
	if err != nil {
		return nil, err
	}
	verified := map[string]bool{}
	claimRows, err := pool.Query(ctx, `SELECT invoice_codes FROM bot_payment_claims WHERE status='verified'`)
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
				verified[c] = true
			}
		}
	}
	claimRows.Close()
	if err := claimRows.Err(); err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `SELECT invoice_code, remaining_amount::float8
		FROM runsnet_invoices
		WHERE lower(cust_id) = lower($1) AND status <> 'paid' ORDER BY due_date ASC`, code)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []unpaidRow27
	for rows.Next() {
		var r unpaidRow27
		if err := rows.Scan(&r.code, &r.remaining); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return filterUnpaid27(out, verified), nil
}

func (s *Batch27ShadowStore) lastProof27(ctx context.Context, customerID, code string, since time.Time) (*botengine.LastProof, error) {
	pool, err := s.pool27()
	if err != nil {
		return nil, err
	}
	var lp botengine.LastProof
	var status string
	var reasons []string
	err = pool.QueryRow(ctx, `SELECT p.created_at, p.amount::float8, p.status, p.reasons
		FROM bot_payment_claims p WHERE p.customer_id=$1 AND p.created_at > $2
		ORDER BY p.created_at DESC LIMIT 1`, customerID, since).
		Scan(&lp.At, &lp.Amount, &status, &reasons)
	if err != nil {
		if isNoRows27(err) {
			return nil, nil
		}
		return nil, err
	}
	if status == "verified" {
		lp.Note = "Bukti itu sudah *terverifikasi* dan bukti lunasnya sudah kami kirim di chat ini. ✅"
		return &lp, nil
	}
	amountOnly := len(reasons) > 0
	for _, r := range reasons {
		if !strings.HasPrefix(r, "nominal Rp") {
			amountOnly = false
		}
	}
	// Gap dari unpaidOf legacy (M3), bukan daftar unpaid facts.
	var unpaid []unpaidRow27
	if amountOnly {
		unpaid, err = s.unpaidOf27(ctx, code)
		if err != nil {
			return nil, err
		}
	}
	var gap *float64
	if amountOnly && lp.Amount != nil && *lp.Amount != 0 && len(unpaid) > 0 {
		amount := *lp.Amount
		var g float64
		has := true
		if amount < unpaid[0].remaining {
			g = unpaid[0].remaining - amount
		} else {
			sum := 0.0
			for _, u := range unpaid {
				if sum+u.remaining > amount {
					break
				}
				sum += u.remaining
			}
			if sum == amount {
				has = false
			} else {
				g = sum - amount
			}
		}
		if has {
			gap = &g
		}
	}
	if gap == nil || lp.Amount == nil || *lp.Amount == 0 {
		lp.Note = "Bukti itu sedang dicek petugas, nanti kami kabari di chat ini."
	} else if *gap > 0 {
		lp.Note = fmt.Sprintf("Transfer yang kami terima %s, tagihannya %s, jadi masih *kurang %s*. Silakan transfer kekurangannya lalu kirim buktinya di sini ya, nanti kami gabungkan otomatis.",
			rp27(*lp.Amount), rp27(*lp.Amount+*gap), rp27(*gap))
	} else {
		lp.Note = fmt.Sprintf("Transfer yang kami terima %s, *lebih %s* dari tagihan %s. Petugas kami cek dulu ya.",
			rp27(*lp.Amount), rp27(-*gap), rp27(*lp.Amount+*gap))
	}
	return &lp, nil
}

var codeRe27 = regexp.MustCompile(`^[\w.\-]{2,64}$`)

func (s *Batch27ShadowStore) findCustomer27(ctx context.Context, code string) (string, string, bool, error) {
	clean := strings.ToLower(strings.TrimSpace(code))
	if !codeRe27.MatchString(clean) {
		return "", "", false, nil
	}
	pool, err := s.pool27()
	if err != nil {
		return "", "", false, err
	}
	rows, err := pool.Query(ctx, `SELECT id::text, name FROM customers
		WHERE lower(split_part(pppoe_username, '@', 1)) = $1 LIMIT 2`, clean)
	if err != nil {
		return "", "", false, err
	}
	defer rows.Close()
	var found [][2]string
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return "", "", false, err
		}
		found = append(found, [2]string{id, name})
	}
	if err := rows.Err(); err != nil || len(found) != 1 {
		return "", "", false, err
	}
	return found[0][0], found[0][1], true, nil
}

func (s *Batch27ShadowStore) pendingRequest27(ctx context.Context, phone string, now time.Time) (*string, error) {
	pool, err := s.pool27()
	if err != nil {
		return nil, err
	}
	var customerID *string
	err = pool.QueryRow(ctx, `SELECT data->>'customerId' FROM bot_sessions
		WHERE phone=$1 AND state='bind_wait' AND updated_at > $2`,
		phone, now.Add(-botengine.RequestTimeoutMs*time.Millisecond)).Scan(&customerID)
	if err != nil {
		if isNoRows27(err) {
			return nil, nil
		}
		return nil, err
	}
	return customerID, nil
}

func (s *Batch27ShadowStore) listPhones27(ctx context.Context, customerID string) ([]botengine.PhoneEntry, error) {
	pool, err := s.pool27()
	if err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `SELECT phone, role FROM bot_phones WHERE customer_id=$1 ORDER BY created_at ASC`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []botengine.PhoneEntry
	for rows.Next() {
		var e botengine.PhoneEntry
		if err := rows.Scan(&e.Phone, &e.Role); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
