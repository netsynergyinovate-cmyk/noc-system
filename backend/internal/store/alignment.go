package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/audit"
)

// Batch 4 alignment: paritas persis data-alignment.service.ts
// termasuk bug billing_status (kolom tak ada -> step selalu failed),
// customers tanpa implementasi, sukses bohong, mock GET di handler.
// Advisory lock sesi kunci sama 727274003 supaya Next/Go saling
// mengecualikan. Tiap step autocommit sendiri (bukan satu transaksi).

const AlignmentLockKey = 727274003

type AlignmentStepResult struct {
	Step             any // nilai mentah steps[] (bisa bukan string saat DB gagal)
	RecordsProcessed int
	RecordsUpdated   int
	RecordsInserted  int
	Status           string
	DurationMs       int64
	Error            *string
}

type AlignmentReport struct {
	Success               bool
	TotalSteps            int
	TotalRecordsProcessed int
	TotalRecordsUpdated   int
	TotalRecordsInserted  int
	DurationMs            int64
	Steps                 []AlignmentStepResult
	Actor                 string
	ExecutedAt            time.Time
	ErrorMessage          *string
}

// AlignmentRunRow baris mentah data_sync_runs snake_case persis
// SELECT * legacy, urutan kolom skema.
type AlignmentRunRow struct {
	ID               string
	Module           string
	SyncType         string
	Direction        string
	Status           string
	RecordsProcessed int
	RecordsInserted  int
	RecordsUpdated   int
	RecordsSkipped   int
	Checksum         *string
	DurationMs       *int
	Actor            *string
	SummaryMessage   *string
	ErrorMessage     *string
	StartedAt        time.Time
	CompletedAt      *time.Time
	Metadata         *string
}

type AlignmentStore struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

func NewAlignmentStore(pool *pgxpool.Pool) *AlignmentStore {
	return &AlignmentStore{pool: pool, now: time.Now}
}

func (s *AlignmentStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// ActorName meniru session.user.name || email || "operator".
func (s *AlignmentStore) ActorName(ctx context.Context, userID string) string {
	if s.checkPool() != nil {
		return "operator"
	}
	var name, email *string
	err := s.pool.QueryRow(ctx,
		`SELECT name, email FROM "user" WHERE id = $1`, userID).Scan(&name, &email)
	if err != nil {
		return "operator"
	}
	if name != nil && *name != "" {
		return *name
	}
	if email != nil && *email != "" {
		return *email
	}
	return "operator"
}

// RecentRuns galat apa pun ditelan pemanggil (legacy []).
func (s *AlignmentStore) RecentRuns(ctx context.Context) ([]AlignmentRunRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, module, sync_type, direction, status,
		       records_processed, records_inserted, records_updated,
		       records_skipped, checksum, duration_ms, actor,
		       summary_message, error_message, started_at, completed_at,
		       metadata
		FROM data_sync_runs WHERE sync_type = 'alignment'
		ORDER BY started_at DESC, id DESC LIMIT 10`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlignmentRunRow{}
	for rows.Next() {
		var r AlignmentRunRow
		if err := rows.Scan(&r.ID, &r.Module, &r.SyncType, &r.Direction,
			&r.Status, &r.RecordsProcessed, &r.RecordsInserted,
			&r.RecordsUpdated, &r.RecordsSkipped, &r.Checksum,
			&r.DurationMs, &r.Actor, &r.SummaryMessage, &r.ErrorMessage,
			&r.StartedAt, &r.CompletedAt, &r.Metadata); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

var defaultAlignmentSteps = []any{"billing_status", "thresholds", "routers"}

// RunAlignment steps nil = bawaan; entri tak dikenal/bukan string
// dilewati tanpa baris hasil (kecuali laporan DB gagal: semua entri
// jadi skipped persis legacy). Tidak pernah mengembalikan error:
// kegagalan konek = report success:false (HTTP 500 di handler).
func (s *AlignmentStore) RunAlignment(ctx context.Context, actor string, steps []any) AlignmentReport {
	start := s.now()
	active := steps
	if active == nil {
		active = defaultAlignmentSteps
	}
	duration := func() int64 { return s.now().Sub(start).Milliseconds() }

	if err := s.checkPool(); err != nil {
		return s.dbFailedReport(actor, active, start, err)
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return s.dbFailedReport(actor, active, start, err)
	}
	defer conn.Release()

	var acquired bool
	if err := conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock($1)`, AlignmentLockKey).Scan(&acquired); err != nil {
		// Legacy: galat lock sesudah connect melempar ke route ->
		// 500 bersarang. Di sini report gagal agar handler memetakan
		// success:false; beda bentuk dicatat di laporan developer.
		return s.dbFailedReport(actor, active, start, err)
	}
	if !acquired {
		msg := "Penyelarasan dilewati: proses lain sedang berjalan."
		return AlignmentReport{
			Success: true, TotalSteps: 0, DurationMs: duration(),
			Steps: []AlignmentStepResult{}, Actor: actor,
			ExecutedAt: s.now(), ErrorMessage: &msg,
		}
	}
	defer func() {
		// Unlock koneksi yang sama; gagal ditelan (paritas). Konteks
		// lepas dari batal agar lock tidak tertinggal di pool.
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, AlignmentLockKey)
	}()

	results := []AlignmentStepResult{}
	totalProcessed, totalUpdated, totalInserted := 0, 0, 0
	for _, rawStep := range active {
		step, isString := rawStep.(string)
		if !isString {
			continue
		}
		stepStart := s.now()
		var processed, updated, inserted int
		var stepErr error
		known := true
		switch step {
		case "billing_status":
			// SQL persis legacy (bug: kolom pppoe_username/updated_at
			// tidak ada di skema -> selalu failed, ditiru Q6).
			var tag interface{ RowsAffected() int64 }
			tag, stepErr = conn.Exec(ctx, `
				INSERT INTO billing_status (pppoe_username, status, updated_at)
				SELECT c.pppoe_username, 'lunas', NOW()
				FROM customers c
				ON CONFLICT (pppoe_username) DO NOTHING`)
			if stepErr == nil {
				inserted = int(tag.RowsAffected())
				processed = inserted
			}
		case "thresholds":
			rules := []struct {
				kind string
				val  *int
				sec  int
			}{
				{"cpu", intPtrLocal(85), 300},
				{"queue", intPtrLocal(90), 180},
				{"port", intPtrLocal(50), 60},
				{"optical", intPtrLocal(-27), 0},
				{"offline", nil, 60},
			}
			for _, rule := range rules {
				tag, err := conn.Exec(ctx, `
					INSERT INTO alert_thresholds (rule_kind, threshold, for_seconds, updated_at)
					VALUES ($1, $2, $3, NOW())
					ON CONFLICT (rule_kind) DO NOTHING`,
					rule.kind, rule.val, rule.sec)
				if err != nil {
					stepErr = err
					break
				}
				inserted += int(tag.RowsAffected())
			}
			if stepErr == nil {
				processed = len(rules)
			}
		case "routers":
			tag, err := conn.Exec(ctx, `
				UPDATE routers SET status = 'aktif' WHERE status IS NULL`)
			if err != nil {
				stepErr = err
			} else {
				updated = int(tag.RowsAffected())
				processed = updated
			}
		default:
			known = false // customers + tak dikenal: hilang dari hasil
		}
		if !known {
			continue
		}
		result := AlignmentStepResult{
			Step: step, DurationMs: s.now().Sub(stepStart).Milliseconds(),
		}
		if stepErr != nil {
			msg := pgErrorMessage(stepErr)
			result.Status = "failed"
			result.Error = &msg
		} else {
			result.Status = "completed"
			result.RecordsProcessed = processed
			result.RecordsUpdated = updated
			result.RecordsInserted = inserted
			totalProcessed += processed
			totalUpdated += updated
			totalInserted += inserted
		}
		results = append(results, result)
	}

	summary := fmt.Sprintf("Penyelarasan otomatis selesai: %d baru, %d diperbarui.",
		totalInserted, totalUpdated)
	// Riwayat: gagal ditelan.
	_, _ = conn.Exec(ctx, `
		INSERT INTO data_sync_runs (module, sync_type, direction, status,
		  records_processed, records_inserted, records_updated, duration_ms,
		  actor, summary_message, completed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())`,
		"data_alignment", "alignment", "bidirectional", "completed",
		totalProcessed, totalInserted, totalUpdated, duration(), actor, summary)
	// Audit service legacy persis: user_id NULL, sync:alignment,
	// target data_alignment, detail tersanitasi; gagal ditelan.
	detail := audit.SanitizeDetail(map[string]any{
		"stepsCount":    len(results),
		"actor":         actor,
		"totalUpdated":  totalUpdated,
		"totalInserted": totalInserted,
		"summary":       summary,
		"success":       true,
		"recordsCount":  totalProcessed,
		"durationMs":    duration(),
	})
	detailJSON, _ := json.Marshal(detail)
	_, _ = conn.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail)
		VALUES (NULL, 'sync:alignment', 'data_alignment', $1)`, detailJSON)

	return AlignmentReport{
		Success: true, TotalSteps: len(results),
		TotalRecordsProcessed: totalProcessed,
		TotalRecordsUpdated:   totalUpdated,
		TotalRecordsInserted:  totalInserted,
		DurationMs:            duration(),
		Steps:                 results,
		Actor:                 actor,
		ExecutedAt:            s.now(),
	}
}

func (s *AlignmentStore) dbFailedReport(actor string, active []any, start time.Time, err error) AlignmentReport {
	msg := pgErrorMessage(err)
	steps := make([]AlignmentStepResult, 0, len(active))
	for _, step := range active {
		errText := "Database tidak terjangkau"
		steps = append(steps, AlignmentStepResult{
			Step: step, Status: "skipped", DurationMs: 0, Error: &errText,
		})
	}
	return AlignmentReport{
		Success: false, TotalSteps: len(active),
		DurationMs: s.now().Sub(start).Milliseconds(),
		Steps:      steps, Actor: actor, ExecutedAt: s.now(),
		ErrorMessage: &msg,
	}
}

// pgErrorMessage pesan DB mentah ala pg driver Node (message saja,
// tanpa detail/hint/kode tambahan pgx).
func pgErrorMessage(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Message
	}
	return err.Error()
}

func intPtrLocal(v int) *int { return &v }
