package store

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/audit"
)

// Batch 3 thresholds: nilai/batas/bawaan persis Explorer §4.1
// (anomalyRules + thresholdLimits Next). GET meniru applyRows Next,
// bukan loader engine. PUT/DELETE advisory lock + audit service in-tx
// (dobel dengan WithAudit handler, paritas legacy).

type RuleValues struct {
	Threshold  *float64
	ForSeconds int
}

// ThresholdValues urut queue,cpu,port,optical,offline.
type ThresholdValues struct {
	Queue   RuleValues
	CPU     RuleValues
	Port    RuleValues
	Optical RuleValues
	Offline RuleValues
}

func (v ThresholdValues) rule(kind string) RuleValues {
	switch kind {
	case "queue":
		return v.Queue
	case "cpu":
		return v.CPU
	case "port":
		return v.Port
	case "optical":
		return v.Optical
	default:
		return v.Offline
	}
}

func (v *ThresholdValues) setRule(kind string, r RuleValues) {
	switch kind {
	case "queue":
		v.Queue = r
	case "cpu":
		v.CPU = r
	case "port":
		v.Port = r
	case "optical":
		v.Optical = r
	case "offline":
		v.Offline = r
	}
}

var thresholdKinds = []string{"queue", "cpu", "port", "optical", "offline"}

type ruleLimit struct {
	defThr   *float64
	defFor   int
	hasThr   bool
	thrMin   float64
	thrMax   float64
	thrStep  float64
	forMin   int
	forMax   int
	forFixed bool // optical forSeconds tetap 0
}

func f64(v float64) *float64 { return &v }

var thresholdLimits = map[string]ruleLimit{
	"queue":   {defThr: f64(95), defFor: 30, hasThr: true, thrMin: 50, thrMax: 99, thrStep: 1, forMin: 10, forMax: 600},
	"cpu":     {defThr: f64(85), defFor: 180, hasThr: true, thrMin: 50, thrMax: 99, thrStep: 1, forMin: 30, forMax: 1800},
	"port":    {defThr: f64(20), defFor: 60, hasThr: true, thrMin: 1, thrMax: 1000, thrStep: 1, forMin: 30, forMax: 600},
	"optical": {defThr: f64(-25), defFor: 0, hasThr: true, thrMin: -40, thrMax: -15, thrStep: 0.5, forMin: 0, forMax: 0, forFixed: true},
	"offline": {defThr: nil, defFor: 30, hasThr: false, forMin: 10, forMax: 3600},
}

// DefaultThresholds salinan baru nilai bawaan.
func DefaultThresholds() ThresholdValues {
	var v ThresholdValues
	for _, kind := range thresholdKinds {
		lim := thresholdLimits[kind]
		r := RuleValues{ForSeconds: lim.defFor}
		if lim.defThr != nil {
			r.Threshold = f64(*lim.defThr)
		}
		v.setRule(kind, r)
	}
	return v
}

func onStep(value, min, step float64) bool {
	steps := (value - min) / step
	return math.Abs(steps-math.Round(steps)) <= 1e-9
}

// validRule meniru validateRule Next untuk satu aturan. thresholdAbsent
// membedakan field absen (undefined JS, bug offline Q1) dari null.
func validRule(kind string, thr *float64, thrAbsent bool, forSeconds int) bool {
	lim := thresholdLimits[kind]
	if !lim.hasThr {
		if thrAbsent || thr != nil {
			return false
		}
	} else {
		if thrAbsent || thr == nil || math.IsNaN(*thr) || math.IsInf(*thr, 0) {
			return false
		}
		if *thr < lim.thrMin || *thr > lim.thrMax || !onStep(*thr, lim.thrMin, lim.thrStep) {
			return false
		}
	}
	if lim.forFixed {
		return forSeconds == lim.defFor
	}
	return forSeconds >= lim.forMin && forSeconds <= lim.forMax
}

func validThresholds(v ThresholdValues) bool {
	for _, kind := range thresholdKinds {
		r := v.rule(kind)
		if !validRule(kind, r.Threshold, false, r.ForSeconds) {
			return false
		}
	}
	return true
}

type thresholdRow struct {
	kind       string
	threshold  *float64
	forSeconds int
}

// applyThresholdRows persis applyRows: baris asing/tak sah -> aturan
// itu bawaan, aturan lain tetap.
func applyThresholdRows(rows []thresholdRow) ThresholdValues {
	result := DefaultThresholds()
	for _, row := range rows {
		if _, ok := thresholdLimits[row.kind]; !ok {
			continue
		}
		if !validRule(row.kind, row.threshold, false, row.forSeconds) {
			continue
		}
		r := RuleValues{ForSeconds: row.forSeconds}
		if row.threshold != nil {
			r.Threshold = f64(*row.threshold)
		}
		result.setRule(row.kind, r)
	}
	return result
}

// ThresholdEntry satu aturan hadir di patch PUT. ThresholdPresent
// false = field threshold absen (hanya offline lolos zod; lapis
// service menolaknya, bug Q1 ditiru).
type ThresholdEntry struct {
	Threshold        *float64
	ThresholdPresent bool
	ForSeconds       int64
}

// ThresholdPatch parsial sejati; nil = aturan absen.
type ThresholdPatch struct {
	Queue   *ThresholdEntry
	CPU     *ThresholdEntry
	Port    *ThresholdEntry
	Optical *ThresholdEntry
	Offline *ThresholdEntry
}

func (p ThresholdPatch) entry(kind string) *ThresholdEntry {
	switch kind {
	case "queue":
		return p.Queue
	case "cpu":
		return p.CPU
	case "port":
		return p.Port
	case "optical":
		return p.Optical
	default:
		return p.Offline
	}
}

// ErrThresholdValidation = lapis service menolak hasil merge
// (422 tanpa details).
var ErrThresholdValidation = errors.New("nilai ambang di luar batas")

type ThresholdsStore struct {
	pool     *pgxpool.Pool
	recorder *audit.PGRecorder
}

func NewThresholdsStore(pool *pgxpool.Pool) *ThresholdsStore {
	return &ThresholdsStore{pool: pool, recorder: audit.NewPGRecorder(pool)}
}

func (s *ThresholdsStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func readThresholdRows(ctx context.Context, q rowQuerier) ([]thresholdRow, error) {
	rows, err := q.Query(ctx,
		`SELECT rule_kind, threshold, for_seconds FROM alert_thresholds`)
	if err != nil {
		return nil, fmt.Errorf("query alert_thresholds: %w", err)
	}
	defer rows.Close()
	var out []thresholdRow
	for rows.Next() {
		var row thresholdRow
		if err := rows.Scan(&row.kind, &row.threshold, &row.forSeconds); err != nil {
			return nil, fmt.Errorf("scan alert_thresholds: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query alert_thresholds: %w", err)
	}
	return out, nil
}

func (s *ThresholdsStore) GetThresholds(ctx context.Context) (ThresholdValues, error) {
	if err := s.checkPool(); err != nil {
		return ThresholdValues{}, err
	}
	rows, err := readThresholdRows(ctx, s.pool)
	if err != nil {
		return ThresholdValues{}, err
	}
	return applyThresholdRows(rows), nil
}

// thresholdChanges diff urut aturan lalu threshold->forSeconds,
// bentuk {kind,field,from,to} persis audit service legacy.
func thresholdChanges(from, to ThresholdValues) []any {
	changes := []any{}
	for _, kind := range thresholdKinds {
		a, b := from.rule(kind), to.rule(kind)
		if !sameThreshold(a.Threshold, b.Threshold) {
			changes = append(changes, map[string]any{
				"kind": kind, "field": "threshold",
				"from": thresholdAny(a.Threshold), "to": thresholdAny(b.Threshold),
			})
		}
		if a.ForSeconds != b.ForSeconds {
			changes = append(changes, map[string]any{
				"kind": kind, "field": "forSeconds",
				"from": a.ForSeconds, "to": b.ForSeconds,
			})
		}
	}
	return changes
}

func sameThreshold(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func thresholdAny(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// UpdateThresholds: advisory lock, baca-merge-validasi-diff di dalam
// tx. Tanpa perubahan = commit tanpa tulis/audit service. Berubah =
// upsert kelima baris + audit service in-tx (gagal = rollback).
func (s *ThresholdsStore) UpdateThresholds(ctx context.Context, actorID string, patch ThresholdPatch) (ThresholdValues, error) {
	if err := s.checkPool(); err != nil {
		return ThresholdValues{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ThresholdValues{}, fmt.Errorf("begin thresholds: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtext('alert_thresholds'))`); err != nil {
		return ThresholdValues{}, fmt.Errorf("advisory lock thresholds: %w", err)
	}
	rows, err := readThresholdRows(ctx, tx)
	if err != nil {
		return ThresholdValues{}, err
	}
	current := applyThresholdRows(rows)
	merged := current
	for _, kind := range thresholdKinds {
		entry := patch.entry(kind)
		if entry == nil {
			continue
		}
		// Validasi lapis service atas entri hadir (kedua field
		// diganti); forSeconds int64 raksasa di luar rentang.
		if entry.ForSeconds < -1_000_000 || entry.ForSeconds > 1_000_000 ||
			!validRule(kind, entry.Threshold, !entry.ThresholdPresent, int(entry.ForSeconds)) {
			return ThresholdValues{}, ErrThresholdValidation
		}
		r := RuleValues{ForSeconds: int(entry.ForSeconds)}
		if entry.Threshold != nil {
			r.Threshold = f64(*entry.Threshold)
		}
		merged.setRule(kind, r)
	}
	if !validThresholds(merged) {
		return ThresholdValues{}, ErrThresholdValidation
	}
	changes := thresholdChanges(current, merged)
	if len(changes) == 0 {
		if err := tx.Commit(ctx); err != nil {
			return ThresholdValues{}, fmt.Errorf("commit thresholds: %w", err)
		}
		return current, nil
	}
	for _, kind := range thresholdKinds {
		r := merged.rule(kind)
		if _, err := tx.Exec(ctx,
			`INSERT INTO alert_thresholds (rule_kind, threshold, for_seconds, updated_by, updated_at)
			 VALUES ($1, $2, $3, $4, now())
			 ON CONFLICT (rule_kind) DO UPDATE
			   SET threshold = EXCLUDED.threshold,
			       for_seconds = EXCLUDED.for_seconds,
			       updated_by = EXCLUDED.updated_by,
			       updated_at = now()`,
			kind, r.Threshold, r.ForSeconds, actorID); err != nil {
			return ThresholdValues{}, fmt.Errorf("upsert alert_thresholds: %w", err)
		}
	}
	if err := s.recorder.RecordTx(ctx, tx, audit.Entry{
		UserID: actorID, Action: "update_thresholds", Target: "alert_thresholds",
		Detail: map[string]any{"changes": changes},
	}); err != nil {
		return ThresholdValues{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ThresholdValues{}, fmt.Errorf("commit thresholds: %w", err)
	}
	return merged, nil
}

// ResetThresholds: advisory lock, hapus semua baris + audit service
// in-tx selalu (walau kosong, changes []).
func (s *ThresholdsStore) ResetThresholds(ctx context.Context, actorID string) (ThresholdValues, error) {
	if err := s.checkPool(); err != nil {
		return ThresholdValues{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ThresholdValues{}, fmt.Errorf("begin thresholds: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtext('alert_thresholds'))`); err != nil {
		return ThresholdValues{}, fmt.Errorf("advisory lock thresholds: %w", err)
	}
	rows, err := readThresholdRows(ctx, tx)
	if err != nil {
		return ThresholdValues{}, err
	}
	current := applyThresholdRows(rows)
	defaults := DefaultThresholds()
	if _, err := tx.Exec(ctx, `DELETE FROM alert_thresholds`); err != nil {
		return ThresholdValues{}, fmt.Errorf("delete alert_thresholds: %w", err)
	}
	if err := s.recorder.RecordTx(ctx, tx, audit.Entry{
		UserID: actorID, Action: "reset_thresholds", Target: "alert_thresholds",
		Detail: map[string]any{"changes": thresholdChanges(current, defaults)},
	}); err != nil {
		return ThresholdValues{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ThresholdValues{}, fmt.Errorf("commit thresholds: %w", err)
	}
	return defaults, nil
}
