package audit

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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
	entry, err := BuildEntry(userID, "uji.audit", "/uji",
		map[string]any{"password": "sandi"}, "POST", "session", "req-uji", "")
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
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

// --- Regresi putaran perbaikan Batch 1: sanitasi ulang di recorder ---

type fakeExecer struct {
	calls int
	args  []any
}

func (f *fakeExecer) Exec(_ context.Context, _ string, arguments ...any) (pgconn.CommandTag, error) {
	f.calls++
	f.args = arguments
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func TestInsertResanitizesRawAndTrustedEntries(t *testing.T) {
	uuid := "6f1b2c3d-0000-4000-8000-000000000001"
	// Jalur mentah melewati BuildEntry: secret tidak tertulis, kunci
	// sistem palsu dibuang, target dipotong querynya.
	raw := Entry{
		UserID: "user-1", Action: "x.y", Target: "/api/routers?token=rahasia",
		Detail: map[string]any{
			"nama": "R1", "password": "sandi-mentah",
			"requestId": uuid, "apiKeyId": uuid, "method": "DELETE",
		},
	}
	fake := &fakeExecer{}
	if err := insert(context.Background(), fake, raw); err != nil {
		t.Fatalf("insert mentah: %v", err)
	}
	if fake.calls != 1 {
		t.Fatalf("exec calls = %d", fake.calls)
	}
	detailJSON := string(fake.args[3].([]byte))
	if strings.Contains(detailJSON, "sandi-mentah") || strings.Contains(detailJSON, uuid) ||
		strings.Contains(detailJSON, "DELETE") || !strings.Contains(detailJSON, "[REDACTED]") {
		t.Errorf("detail mentah tertulis = %s", detailJSON)
	}
	if fake.args[2] != "/api/routers" {
		t.Errorf("target mentah tertulis = %v", fake.args[2])
	}
	// Jalur terpercaya: injeksi sistem utuh sesudah sanitasi ulang.
	trusted, err := BuildEntry("user-1", "x.y", "/api/routers",
		map[string]any{"nama": "R1", "password": "sandi"}, "POST", "api-key", uuid, uuid)
	if err != nil {
		t.Fatal(err)
	}
	fake = &fakeExecer{}
	if err := insert(context.Background(), fake, trusted); err != nil {
		t.Fatalf("insert terpercaya: %v", err)
	}
	detailJSON = string(fake.args[3].([]byte))
	if !strings.Contains(detailJSON, `"requestId":"`+uuid+`"`) ||
		!strings.Contains(detailJSON, `"apiKeyId":"`+uuid+`"`) ||
		strings.Contains(detailJSON, `"password":"sandi"`) {
		t.Errorf("detail terpercaya tertulis = %s", detailJSON)
	}
	// Detail tak bisa marshal: error dan tidak ada tulisan.
	fake = &fakeExecer{}
	if err := insert(context.Background(), fake,
		Entry{Action: "x", Detail: map[string]any{"kanal": make(chan int)}}); err == nil {
		t.Error("insert detail chan tanpa error")
	}
	if fake.calls != 0 {
		t.Errorf("insert gagal sanitasi tetap menulis: calls=%d", fake.calls)
	}
}
