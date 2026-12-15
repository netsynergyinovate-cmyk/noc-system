package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// execer dipenuhi *pgxpool.Pool dan pgx.Tx.
type execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// PGRecorder menulis Entry ke tabel audit_log (kolom user_id, action,
// target, detail). id dan created_at memakai default database.
type PGRecorder struct {
	pool *pgxpool.Pool
}

// NewPGRecorder membuat recorder di atas pool bersama backend.
func NewPGRecorder(pool *pgxpool.Pool) *PGRecorder {
	return &PGRecorder{pool: pool}
}

// Record menyimpan satu entry di luar transaksi domain. Entry disanitasi
// ulang di dalam insert (SanitizeEntry): jalur mentah yang melewati
// BuildEntry tidak bisa menulis secret, dan injeksi sistem entry
// terpercaya tidak rusak oleh sanitasi ulang.
func (r *PGRecorder) Record(ctx context.Context, entry Entry) error {
	if r == nil || r.pool == nil {
		return errors.New("audit: database pool nil")
	}
	return insert(ctx, r.pool, entry)
}

// RecordTx menyimpan satu entry di dalam transaksi domain pemanggil, agar
// mutasi dan jejak auditnya commit atau rollback bersama.
func (r *PGRecorder) RecordTx(ctx context.Context, tx pgx.Tx, entry Entry) error {
	if tx == nil {
		return errors.New("audit: transaksi nil")
	}
	return insert(ctx, tx, entry)
}

func insert(ctx context.Context, db execer, entry Entry) error {
	// Sanitasi ulang tepat sebelum menulis, untuk Record maupun RecordTx.
	// Kegagalan normalisasi JSON adalah kegagalan audit: tidak ada baris
	// yang ditulis.
	sanitized, err := SanitizeEntry(entry)
	if err != nil {
		return err
	}
	entry = sanitized
	detail := entry.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	detailJSON, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("audit: marshal detail: %w", err)
	}
	// user_id kosong disimpan NULL (kolomnya nullable, ON DELETE SET NULL)
	// agar tidak melanggar foreign key ke "user".
	var userID any
	if entry.UserID != "" {
		userID = entry.UserID
	}
	if _, err := db.Exec(ctx,
		`INSERT INTO audit_log (user_id, action, target, detail) VALUES ($1, $2, $3, $4::jsonb)`,
		userID, entry.Action, entry.Target, detailJSON); err != nil {
		return fmt.Errorf("audit: insert audit_log: %w", err)
	}
	return nil
}
