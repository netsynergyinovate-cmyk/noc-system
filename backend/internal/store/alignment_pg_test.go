package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 4 wajib menjalankannya dengan PG efemeral nol SKIP.
func TestAlignmentStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	actor := "uji4-" + fmt.Sprint(time.Now().UnixNano()%1_000_000)
	s := NewAlignmentStore(pool)

	if _, err := pool.Exec(ctx,
		`DELETE FROM alert_thresholds WHERE rule_kind IN ('cpu','queue','port','optical','offline')`); err != nil {
		t.Fatal(err)
	}
	// Ambang kustom cpu tidak boleh tertimpa.
	if _, err := pool.Exec(ctx, `
		INSERT INTO alert_thresholds (rule_kind, threshold, for_seconds, updated_at)
		VALUES ('cpu', 99, 111, now())`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM data_sync_runs WHERE actor = $1`, actor)
		_, _ = pool.Exec(ctx,
			`DELETE FROM audit_log WHERE action = 'sync:alignment' AND detail->>'actor' = $1`, actor)
	})

	auditCount := func() int {
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM audit_log
			WHERE action = 'sync:alignment' AND target = 'data_alignment'
			  AND user_id IS NULL AND detail->>'actor' = $1`, actor).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	historyCount := func() int {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM data_sync_runs WHERE actor = $1`, actor).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Jalan bawaan: billing failed (bug ditiru), thresholds 4 baru
	// (cpu kustom utuh), routers 0, sukses bohong, audit+riwayat 1.
	report := s.RunAlignment(ctx, actor, nil)
	if !report.Success || report.TotalSteps != 3 {
		t.Fatalf("report = %+v", report)
	}
	if report.Steps[0].Status != "failed" || report.Steps[0].Error == nil ||
		!strings.Contains(*report.Steps[0].Error, "pppoe_username") {
		t.Errorf("step billing = %+v, want failed kolom hilang", report.Steps[0])
	}
	if report.Steps[1].Status != "completed" ||
		report.Steps[1].RecordsProcessed != 5 ||
		report.Steps[1].RecordsInserted != 4 {
		t.Errorf("step thresholds = %+v", report.Steps[1])
	}
	if report.Steps[2].Status != "completed" || report.Steps[2].RecordsUpdated != 0 {
		t.Errorf("step routers = %+v", report.Steps[2])
	}
	var cpuThreshold int
	if err := pool.QueryRow(ctx,
		`SELECT threshold FROM alert_thresholds WHERE rule_kind = 'cpu'`).Scan(&cpuThreshold); err != nil || cpuThreshold != 99 {
		t.Errorf("ambang kustom tertimpa: %d, %v", cpuThreshold, err)
	}
	if auditCount() != 1 || historyCount() != 1 {
		t.Errorf("audit/riwayat = %d/%d, want 1/1", auditCount(), historyCount())
	}

	// Idempoten: jalan kedua nol insert thresholds.
	report = s.RunAlignment(ctx, actor, []any{"thresholds"})
	if !report.Success || len(report.Steps) != 1 ||
		report.Steps[0].RecordsInserted != 0 {
		t.Errorf("idempoten = %+v", report)
	}
	if auditCount() != 2 || historyCount() != 2 {
		t.Errorf("audit/riwayat kedua = %d/%d, want 2/2", auditCount(), historyCount())
	}

	// steps kosong tetap riwayat+audit; customers/tak dikenal hilang.
	report = s.RunAlignment(ctx, actor, []any{})
	if !report.Success || report.TotalSteps != 0 || len(report.Steps) != 0 {
		t.Errorf("steps kosong = %+v", report)
	}
	report = s.RunAlignment(ctx, actor, []any{"customers", "asing", 5, nil, "routers", "routers"})
	if !report.Success || len(report.Steps) != 2 {
		t.Errorf("customers/asing/dobel = %+v", report)
	}
	if auditCount() != 4 || historyCount() != 4 {
		t.Errorf("audit/riwayat = %d/%d, want 4/4", auditCount(), historyCount())
	}

	// Lock dipegang koneksi lain: skip sukses, nol tulis/audit.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var acquired bool
	if err := conn.QueryRow(ctx,
		`SELECT pg_try_advisory_lock($1)`, AlignmentLockKey).Scan(&acquired); err != nil || !acquired {
		t.Fatalf("ambil lock uji: %v %v", acquired, err)
	}
	report = s.RunAlignment(ctx, actor, nil)
	if !report.Success || report.TotalSteps != 0 || len(report.Steps) != 0 ||
		report.ErrorMessage == nil ||
		!strings.Contains(*report.ErrorMessage, "proses lain") {
		t.Errorf("lock sibuk = %+v", report)
	}
	if auditCount() != 4 || historyCount() != 4 {
		t.Errorf("lock sibuk menulis: audit/riwayat %d/%d", auditCount(), historyCount())
	}
	if _, err := conn.Exec(ctx,
		`SELECT pg_advisory_unlock($1)`, AlignmentLockKey); err != nil {
		t.Fatal(err)
	}
	conn.Release()

	// RecentRuns memuat riwayat actor ini, snake_case di handler.
	runs, err := s.RecentRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, run := range runs {
		if run.Actor != nil && *run.Actor == actor {
			found = true
			if run.SyncType != "alignment" || run.Status != "completed" {
				t.Errorf("run = %+v", run)
			}
		}
	}
	if !found {
		t.Errorf("recentRuns tidak memuat actor uji (total %d)", len(runs))
	}

	// Pool nil = report gagal, steps skipped semua entri.
	report = NewAlignmentStore(nil).RunAlignment(ctx, actor, []any{"routers", 5})
	if report.Success || len(report.Steps) != 2 ||
		report.Steps[0].Status != "skipped" || report.ErrorMessage == nil {
		t.Errorf("db gagal = %+v", report)
	}
}
