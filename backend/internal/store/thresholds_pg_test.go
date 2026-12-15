package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL (gerbang
// PG efemeral wajib nol SKIP sebelum PR).
func TestThresholdsStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	userID := "uji-thresholds-" + suffix
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
		 VALUES ($1, 'Uji Thresholds', $2, false, 'admin', now(), now())`,
		userID, userID+"@uji.local"); err != nil {
		t.Fatalf("buat user uji: %v", err)
	}
	// Simpan baris lama, mulai kosong, pulihkan sesudahnya.
	type savedRow struct {
		kind string
		thr  *float64
		forS int
		by   *string
	}
	var saved []savedRow
	rows, err := pool.Query(ctx,
		`SELECT rule_kind, threshold, for_seconds, updated_by FROM alert_thresholds`)
	if err != nil {
		t.Fatalf("baca baris lama: %v", err)
	}
	for rows.Next() {
		var r savedRow
		if err := rows.Scan(&r.kind, &r.thr, &r.forS, &r.by); err != nil {
			t.Fatalf("scan baris lama: %v", err)
		}
		saved = append(saved, r)
	}
	rows.Close()
	if _, err := pool.Exec(ctx, `DELETE FROM alert_thresholds`); err != nil {
		t.Fatalf("kosongkan thresholds: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM alert_thresholds`)
		for _, r := range saved {
			_, _ = pool.Exec(ctx,
				`INSERT INTO alert_thresholds (rule_kind, threshold, for_seconds, updated_by)
				 VALUES ($1, $2, $3, $4)`, r.kind, r.thr, r.forS, r.by)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	s := NewThresholdsStore(pool)
	auditCount := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM audit_log WHERE user_id = $1 AND action = $2`,
			userID, action).Scan(&n); err != nil {
			t.Fatalf("hitung audit %s: %v", action, err)
		}
		return n
	}
	rowCount := func() int {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM alert_thresholds`).Scan(&n); err != nil {
			t.Fatalf("hitung baris: %v", err)
		}
		return n
	}

	// Kosong -> bawaan.
	got, err := s.GetThresholds(ctx)
	if err != nil || !sameThresholdValuesPG(got, DefaultThresholds()) {
		t.Fatalf("Get kosong = %+v, %v", got, err)
	}
	// PUT berubah: 5 baris, audit service 1, detail changes tanpa kunci sistem.
	q90 := 90.0
	updated, err := s.UpdateThresholds(ctx, userID, ThresholdPatch{
		Queue: &ThresholdEntry{Threshold: &q90, ThresholdPresent: true, ForSeconds: 30},
	})
	if err != nil || *updated.Queue.Threshold != 90 || rowCount() != 5 {
		t.Fatalf("Update = %+v, %v, baris %d", updated, err, rowCount())
	}
	if auditCount("update_thresholds") != 1 {
		t.Fatalf("audit update = %d, want 1", auditCount("update_thresholds"))
	}
	var detailRaw []byte
	var target string
	if err := pool.QueryRow(ctx,
		`SELECT target, detail FROM audit_log WHERE user_id = $1 AND action = 'update_thresholds'`,
		userID).Scan(&target, &detailRaw); err != nil {
		t.Fatalf("baca audit: %v", err)
	}
	var detail map[string]any
	if err := json.Unmarshal(detailRaw, &detail); err != nil {
		t.Fatalf("detail audit bukan JSON: %v", err)
	}
	changes, _ := detail["changes"].([]any)
	if target != "alert_thresholds" || len(detail) != 1 || len(changes) != 1 {
		t.Errorf("audit target/detail = %q %s", target, detailRaw)
	} else if ch := changes[0].(map[string]any); ch["kind"] != "queue" ||
		ch["field"] != "threshold" || ch["from"] != float64(95) || ch["to"] != float64(90) {
		t.Errorf("changes = %v", ch)
	}
	// id baris lama dipertahankan + updated_by aktor.
	var queueID string
	if err := pool.QueryRow(ctx,
		`SELECT id::text FROM alert_thresholds WHERE rule_kind = 'queue' AND updated_by = $1`,
		userID).Scan(&queueID); err != nil {
		t.Fatalf("queue row: %v", err)
	}
	q91 := 91.0
	if _, err := s.UpdateThresholds(ctx, userID, ThresholdPatch{
		Queue: &ThresholdEntry{Threshold: &q91, ThresholdPresent: true, ForSeconds: 30},
	}); err != nil {
		t.Fatalf("Update kedua: %v", err)
	}
	var queueID2 string
	_ = pool.QueryRow(ctx,
		`SELECT id::text FROM alert_thresholds WHERE rule_kind = 'queue'`).Scan(&queueID2)
	if queueID != queueID2 {
		t.Errorf("id queue berubah %s -> %s", queueID, queueID2)
	}
	// PUT tanpa perubahan: nol audit service baru.
	before := auditCount("update_thresholds")
	if _, err := s.UpdateThresholds(ctx, userID, ThresholdPatch{}); err != nil {
		t.Fatalf("Update kosong: %v", err)
	}
	if auditCount("update_thresholds") != before {
		t.Error("PUT tanpa perubahan menulis audit service")
	}
	// Q1 offline tanpa threshold: error validasi, nol tulis/audit.
	if _, err := s.UpdateThresholds(ctx, userID, ThresholdPatch{
		Offline: &ThresholdEntry{ThresholdPresent: false, ForSeconds: 120},
	}); !errors.Is(err, ErrThresholdValidation) {
		t.Errorf("Q1 err = %v, want ErrThresholdValidation", err)
	}
	if auditCount("update_thresholds") != before {
		t.Error("Q1 menulis audit")
	}
	// Baris rusak: GET bawaan per aturan, PUT menyembuhkan.
	if _, err := pool.Exec(ctx,
		`UPDATE alert_thresholds SET threshold = 1, for_seconds = 5 WHERE rule_kind = 'cpu'`); err != nil {
		t.Fatalf("rusakkan cpu: %v", err)
	}
	got, err = s.GetThresholds(ctx)
	if err != nil || *got.CPU.Threshold != 85 || *got.Queue.Threshold != 91 {
		t.Errorf("applyRows rusak = %+v, %v", got, err)
	}
	c80 := 80.0
	if _, err := s.UpdateThresholds(ctx, userID, ThresholdPatch{
		CPU: &ThresholdEntry{Threshold: &c80, ThresholdPresent: true, ForSeconds: 180},
	}); err != nil {
		t.Fatalf("sembuhkan: %v", err)
	}
	var cpuThr float64
	_ = pool.QueryRow(ctx,
		`SELECT threshold FROM alert_thresholds WHERE rule_kind = 'cpu'`).Scan(&cpuThr)
	if cpuThr != 80 {
		t.Errorf("cpu sesudah sembuh = %v", cpuThr)
	}
	// Audit service gagal -> rollback semua (trigger penolak audit).
	if _, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION uji_tolak_audit() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'uji tolak audit'; END; $$ LANGUAGE plpgsql;
		CREATE TRIGGER uji_tolak_audit_trg BEFORE INSERT ON audit_log
		FOR EACH ROW WHEN (NEW.action = 'update_thresholds')
		EXECUTE FUNCTION uji_tolak_audit()`); err != nil {
		t.Fatalf("buat trigger uji: %v", err)
	}
	q92 := 92.0
	_, err = s.UpdateThresholds(ctx, userID, ThresholdPatch{
		Queue: &ThresholdEntry{Threshold: &q92, ThresholdPresent: true, ForSeconds: 30},
	})
	_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS uji_tolak_audit_trg ON audit_log;
		DROP FUNCTION IF EXISTS uji_tolak_audit()`)
	if err == nil {
		t.Error("audit gagal harus error")
	}
	got, _ = s.GetThresholds(ctx)
	if *got.Queue.Threshold != 91 {
		t.Errorf("rollback gagal: queue = %v, want 91", *got.Queue.Threshold)
	}
	// Dua PUT penuh bersamaan: hasil snapshot utuh satu penulis.
	full := func(queue, cpu float64) ThresholdPatch {
		return ThresholdPatch{
			Queue:   &ThresholdEntry{Threshold: &queue, ThresholdPresent: true, ForSeconds: 30},
			CPU:     &ThresholdEntry{Threshold: &cpu, ThresholdPresent: true, ForSeconds: 180},
			Port:    &ThresholdEntry{Threshold: f64(20), ThresholdPresent: true, ForSeconds: 60},
			Optical: &ThresholdEntry{Threshold: f64(-25), ThresholdPresent: true, ForSeconds: 0},
			Offline: &ThresholdEntry{ThresholdPresent: true, ForSeconds: 30},
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, p := range []ThresholdPatch{full(70, 60), full(71, 61)} {
		wg.Add(1)
		go func(i int, p ThresholdPatch) {
			defer wg.Done()
			_, errs[i] = s.UpdateThresholds(ctx, userID, p)
		}(i, p)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("PUT bersamaan: %v %v", errs[0], errs[1])
	}
	got, _ = s.GetThresholds(ctx)
	if !((*got.Queue.Threshold == 70 && *got.CPU.Threshold == 60) ||
		(*got.Queue.Threshold == 71 && *got.CPU.Threshold == 61)) {
		t.Errorf("snapshot campuran: queue %v cpu %v",
			*got.Queue.Threshold, *got.CPU.Threshold)
	}
	// Reset: 0 baris, audit reset, changes terisi; reset lagi changes [].
	if _, err := s.ResetThresholds(ctx, userID); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if rowCount() != 0 || auditCount("reset_thresholds") != 1 {
		t.Errorf("reset baris %d audit %d", rowCount(), auditCount("reset_thresholds"))
	}
	if _, err := s.ResetThresholds(ctx, userID); err != nil {
		t.Fatalf("Reset kosong: %v", err)
	}
	var lastDetail []byte
	if err := pool.QueryRow(ctx,
		`SELECT detail FROM audit_log WHERE user_id = $1 AND action = 'reset_thresholds'
		 ORDER BY created_at DESC, id DESC LIMIT 1`, userID).Scan(&lastDetail); err != nil {
		t.Fatalf("baca audit reset: %v", err)
	}
	if string(lastDetail) != `{"changes": []}` && string(lastDetail) != `{"changes":[]}` {
		t.Errorf("detail reset kosong = %s, want changes []", lastDetail)
	}
}

func sameThresholdValuesPG(a, b ThresholdValues) bool {
	for _, kind := range thresholdKinds {
		ra, rb := a.rule(kind), b.rule(kind)
		if ra.ForSeconds != rb.ForSeconds || !sameThreshold(ra.Threshold, rb.Threshold) {
			return false
		}
	}
	return true
}
