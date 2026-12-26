package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 22 anomalies inti Jalur A: CRUD/list/detail/detect
// atas tabel alerts (sama Batch 23 alerts), customer-
// incidents agregat, compare memakai diagnostics.Service
// existing di handler. Nol skema baru. Semantik persis
// legacy anomalies.service.ts + customer-incidents.
// service.ts: status daftar dari ended_at (bukan kolom
// status), create tanpa dedupe/audit, PATCH gabung detail
// baca-ubah-tulis tanpa transaksi (race Q6 paritas),
// detect read-only persist diabaikan handler.

type Batch22Store struct {
	pool *pgxpool.Pool
}

func NewBatch22Store(pool *pgxpool.Pool) *Batch22Store {
	return &Batch22Store{pool: pool}
}

func (s *Batch22Store) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// AnomalyRow22 satu baris alerts + nama join (nama nil bila
// tanpa join / join kosong; handler shaping mapLogToAnomaly).
type AnomalyRow22 struct {
	ID           string
	RouterID     *string
	CustomerID   *string
	Type         string
	Severity     string
	StartedAt    time.Time
	EndedAt      *time.Time
	DetailRaw    []byte
	RouterName   *string
	CustomerName *string
}

// DetailMap22 detail jsonb sebagai map; bukan objek = map
// kosong (legacy cast Record, akses field undefined).
func (r *AnomalyRow22) DetailMap22() map[string]any {
	out := map[string]any{}
	if len(r.DetailRaw) == 0 {
		return out
	}
	var m map[string]any
	if err := json.Unmarshal(r.DetailRaw, &m); err != nil || m == nil {
		return out
	}
	return m
}

type AnomalyListQuery22 struct {
	Status     string // active|resolved|all
	Kind       string // "" absen
	Severity   string
	RouterID   string
	CustomerID string
	FromSec    *int64 // nil absen/0 (falsy legacy diabaikan handler)
	ToSec      *int64
	Limit      int
	Offset     int
}

type AnomalyListResult22 struct {
	Rows     []AnomalyRow22
	Total    int64
	Active   int64
	Resolved int64
}

const anomalyCols22 = `a.id::text, a.router_id::text,
	a.customer_id::text, a.type, a.severity, a.started_at,
	a.ended_at, a.detail`

func scanAnomaly22(row pgx.Row, withNames bool) (*AnomalyRow22, error) {
	var r AnomalyRow22
	var detail []byte
	var err error
	if withNames {
		err = row.Scan(&r.ID, &r.RouterID, &r.CustomerID,
			&r.Type, &r.Severity, &r.StartedAt, &r.EndedAt,
			&detail, &r.RouterName, &r.CustomerName)
	} else {
		err = row.Scan(&r.ID, &r.RouterID, &r.CustomerID,
			&r.Type, &r.Severity, &r.StartedAt, &r.EndedAt,
			&detail)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.DetailRaw = detail
	return &r, nil
}

// ListAnomalies22 persis getAnomaliesList: totals dulu
// (total 0 = tanpa query baris), filter sama, urut
// started_at DESC tanpa tiebreak, limit/offset.
func (s *Batch22Store) ListAnomalies22(ctx context.Context,
	q AnomalyListQuery22) (AnomalyListResult22, error) {
	var out AnomalyListResult22
	out.Rows = []AnomalyRow22{}
	if err := s.checkPool(); err != nil {
		return out, err
	}
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	switch q.Status {
	case "active":
		conds = append(conds, "a.ended_at IS NULL")
	case "resolved":
		conds = append(conds, "a.ended_at IS NOT NULL")
	}
	if q.Kind != "" {
		add("a.type = $%d", q.Kind)
	}
	if q.Severity != "" {
		add("a.severity = $%d", q.Severity)
	}
	if q.RouterID != "" {
		add("a.router_id = $%d::uuid", q.RouterID)
	}
	if q.CustomerID != "" {
		add("a.customer_id = $%d::uuid", q.CustomerID)
	}
	if q.FromSec != nil {
		add("a.started_at >= $%d", time.Unix(*q.FromSec, 0).UTC())
	}
	if q.ToSec != nil {
		add("a.started_at <= $%d", time.Unix(*q.ToSec, 0).UTC())
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE a.ended_at IS NULL),
		count(*) FILTER (WHERE a.ended_at IS NOT NULL)
		FROM alerts a`+where, args...).
		Scan(&out.Total, &out.Active, &out.Resolved)
	if err != nil {
		return out, err
	}
	if out.Total == 0 {
		out.Active, out.Resolved = 0, 0
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+anomalyCols22+`,
		r.name, c.name FROM alerts a
		LEFT JOIN routers r ON a.router_id = r.id
		LEFT JOIN customers c ON a.customer_id = c.id`+where+`
		ORDER BY a.started_at DESC LIMIT $`+
		fmt.Sprint(len(args)+1)+` OFFSET $`+
		fmt.Sprint(len(args)+2),
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanAnomaly22(rows, true)
		if err != nil {
			return out, err
		}
		out.Rows = append(out.Rows, *r)
	}
	return out, rows.Err()
}

// GetAnomaly22 detail + nama join; nil,nil bila tidak ada.
func (s *Batch22Store) GetAnomaly22(ctx context.Context,
	id string) (*AnomalyRow22, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	return scanAnomaly22(s.pool.QueryRow(ctx, `SELECT `+
		anomalyCols22+`, r.name, c.name FROM alerts a
		LEFT JOIN routers r ON a.router_id = r.id
		LEFT JOIN customers c ON a.customer_id = c.id
		WHERE a.id = $1::uuid LIMIT 1`, id), true)
}

type CreateAnomaly22 struct {
	RouterID   string
	CustomerID *string
	Type       string
	Severity   string
	Status     string // resolved bila endedAt terisi, selain itu active
	StartedAt  time.Time
	EndedAt    *time.Time
	Detail     map[string]any
}

// CreateAnomaly22 satu INSERT alerts persis legacy (kolom
// lain default DB, tanpa dedupe, FK rusak = error DB).
// Returning tanpa join: nama absen di respons.
func (s *Batch22Store) CreateAnomaly22(ctx context.Context,
	in CreateAnomaly22) (*AnomalyRow22, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	detail, err := json.Marshal(in.Detail)
	if err != nil {
		return nil, err
	}
	var customerID any
	if in.CustomerID != nil {
		customerID = *in.CustomerID
	}
	return scanAnomaly22(s.pool.QueryRow(ctx, `INSERT INTO alerts
		(router_id, customer_id, type, severity, status,
		 started_at, ended_at, detail)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::jsonb)
		RETURNING id::text, router_id::text, customer_id::text,
		type, severity, started_at, ended_at, detail`,
		in.RouterID, customerID, in.Type, in.Severity, in.Status,
		in.StartedAt, in.EndedAt, detail), false)
}

type UpdateAnomaly22 struct {
	Detail     map[string]any
	UpdatedAt  time.Time
	EndedAtSet bool
	EndedAt    *time.Time
	Status     *string
	Severity   *string
}

// UpdateAnomaly22 satu UPDATE persis setValues legacy:
// detail+updated_at selalu, ended_at+status berpasangan
// bila ditentukan, severity bila terisi, end_time_source
// tidak disentuh. Baris hilang di tengah = 0 baris (handler
// baca ulang -> 404 persis legacy).
func (s *Batch22Store) UpdateAnomaly22(ctx context.Context,
	id string, up UpdateAnomaly22) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	detail, err := json.Marshal(up.Detail)
	if err != nil {
		return err
	}
	sets := []string{"detail = $2::jsonb", "updated_at = $3"}
	args := []any{id, detail, up.UpdatedAt}
	if up.EndedAtSet {
		args = append(args, up.EndedAt)
		sets = append(sets, fmt.Sprintf("ended_at = $%d", len(args)))
	}
	if up.Status != nil {
		args = append(args, *up.Status)
		sets = append(sets, fmt.Sprintf("status = $%d", len(args)))
	}
	if up.Severity != nil {
		args = append(args, *up.Severity)
		sets = append(sets, fmt.Sprintf("severity = $%d", len(args)))
	}
	_, err = s.pool.Exec(ctx, `UPDATE alerts SET `+
		strings.Join(sets, ", ")+` WHERE id = $1::uuid`, args...)
	return err
}

// OperatorName22 nama operator legacy per jalur auth:
// sesi cookie/JWT session.user.name = user.name ||
// claims.sub (id user) || "User", jadi email tidak pernah
// dipakai; api-key owner.name || owner.email. Keduanya
// kosong -> "" (handler jatuh ke "Operator"). Tidak
// ditemukan = "" tanpa error.
func (s *Batch22Store) OperatorName22(ctx context.Context,
	userID string, viaAPIKey bool) (string, error) {
	if err := s.checkPool(); err != nil {
		return "", err
	}
	var name, email *string
	err := s.pool.QueryRow(ctx,
		`SELECT name, email FROM "user" WHERE id = $1`, userID).
		Scan(&name, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if name != nil && *name != "" {
		return *name, nil
	}
	if viaAPIKey {
		if email != nil {
			return *email, nil
		}
		return "", nil
	}
	return userID, nil
}
