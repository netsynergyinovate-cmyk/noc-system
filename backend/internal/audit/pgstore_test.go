package audit

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL (dijalankan
// npm test yang menyiapkan database sekali pakai dengan skema proyek).
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat npm test")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestPGRecorderRecordAndRecordTx(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	userID := fmt.Sprintf("uji-audit-%d", time.Now().UnixNano())
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email, email_verified, role, banned, created_at, updated_at)
		 VALUES ($1, 'Uji Audit', $2, false, 'admin', false, now(), now())`,
		userID, userID+"@uji.local"); err != nil {
		t.Fatalf("buat user uji: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	recorder := NewPGRecorder(pool)
	entry := Entry{
		UserID: userID,
		Action: "uji.audit",
		Target: "/uji",
		Detail: BuildDetail(map[string]any{"password": "sandi"}, "POST", "session", "req-uji", ""),
	}
	if err := recorder.Record(ctx, entry); err != nil {
		t.Fatalf("Record: %v", err)
	}

	// RecordTx ikut rollback transaksi domain.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := recorder.RecordTx(ctx, tx, entry); err != nil {
		t.Fatalf("RecordTx: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	var (
		count  int
		action string
		target string
		detail string
	)
	err = pool.QueryRow(ctx,
		`SELECT count(*), max(action), max(target), max(detail::text) FROM audit_log WHERE user_id = $1`,
		userID).Scan(&count, &action, &target, &detail)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || action != "uji.audit" || target != "/uji" {
		t.Errorf("audit_log = %d baris %q %q, want 1 uji.audit /uji (RecordTx rollback)", count, action, target)
	}
	if !strings.Contains(detail, `"password": "[REDACTED]"`) ||
		!strings.Contains(detail, `"requestId": "req-uji"`) ||
		!strings.Contains(detail, `"method": "POST"`) {
		t.Errorf("detail tersimpan = %s", detail)
	}
}

func TestPGRecorderNilPool(t *testing.T) {
	if err := NewPGRecorder(nil).Record(context.Background(), Entry{Action: "x", Target: "/x"}); err == nil {
		t.Error("Record dengan pool nil harus error")
	}
	if err := NewPGRecorder(nil).RecordTx(context.Background(), nil, Entry{}); err == nil {
		t.Error("RecordTx dengan tx nil harus error")
	}
}
