package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
func TestFeatureMarkersStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	userID := "uji-fm-" + suffix
	email := userID + "@uji.local"
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
		 VALUES ($1, 'Uji FM', $2, false, 'user,developer', now(), now())`,
		userID, email); err != nil {
		t.Fatalf("buat user uji: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	s := NewFeatureMarkersStore(pool)
	created, err := s.CreateFeatureMarker(ctx, userID, "user,developer",
		CreateFeatureMarkerInput{
			PagePath: "/app/uji-" + suffix, FeatureName: "Fitur Uji " + suffix,
			Category: "bug_issue", Frequency: "daily", Notes: "rusak_100%",
		})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.UserEmail != email || created.UserRole != "user,developer" ||
		created.Status != "baru" || created.DeveloperNotes != "" {
		t.Errorf("created snapshot = %+v", created)
	}
	// Email user berubah sesudahnya: snapshot marker tetap.
	if _, err := pool.Exec(ctx,
		`UPDATE "user" SET email = $2 WHERE id = $1`, userID, "baru@uji.local"); err != nil {
		t.Fatalf("ubah email: %v", err)
	}
	got, err := s.GetFeatureMarker(ctx, created.ID)
	if err != nil || got == nil || got.UserEmail != email {
		t.Errorf("snapshot email berubah: %+v, %v", got, err)
	}
	// List filter + search wildcard + stats.
	list, err := s.ListFeatureMarkers(ctx,
		FeatureMarkerFilter{PagePath: "/app/uji-" + suffix}, 51, 0)
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Errorf("list filter = %v, %v", list, err)
	}
	list, err = s.ListFeatureMarkers(ctx,
		FeatureMarkerFilter{Search: "rusak_100"}, 51, 0)
	found := false
	for _, m := range list {
		if m.ID == created.ID {
			found = true
		}
	}
	if err != nil || !found {
		t.Errorf("search wildcard tidak menemukan: %v", err)
	}
	stats, err := s.FeatureMarkerStats(ctx)
	if err != nil || stats.Total < 1 || stats.BugIssues < 1 || stats.Unreviewed < 1 {
		t.Errorf("stats = %+v, %v", stats, err)
	}
	// Seri created_at sama: tiebreak id DESC.
	var idA, idB string
	for _, dst := range []*string{&idA, &idB} {
		if err := pool.QueryRow(ctx,
			`INSERT INTO feature_markers
			   (user_id, user_email, user_role, page_path, feature_name, created_at, updated_at)
			 VALUES ($1, $2, 'user', $3, 'Seri', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
			 RETURNING id::text`,
			userID, email, "/app/seri-"+suffix).Scan(dst); err != nil {
			t.Fatalf("insert seri: %v", err)
		}
	}
	list, err = s.ListFeatureMarkers(ctx,
		FeatureMarkerFilter{PagePath: "/app/seri-" + suffix}, 51, 0)
	if err != nil || len(list) != 2 {
		t.Fatalf("list seri = %v, %v", list, err)
	}
	wantFirst := idA
	if idB > idA {
		wantFirst = idB
	}
	if list[0].ID != wantFirst {
		t.Errorf("tiebreak id DESC: %s dulu, want %s", list[0].ID, wantFirst)
	}
	// PATCH nilai sama: updated_at jam aplikasi maju.
	status := "baru"
	now := time.Now().Add(time.Hour)
	updated, err := s.UpdateFeatureMarker(ctx, created.ID, &status, nil, now)
	if err != nil || updated == nil || !updated.UpdatedAt.Equal(now.Truncate(time.Microsecond)) {
		t.Errorf("patch sama = %+v, %v", updated, err)
	}
	if missing, err := s.UpdateFeatureMarker(ctx,
		"00000000-0000-0000-0000-000000000000", &status, nil, now); err != nil || missing != nil {
		t.Errorf("patch tak ada = %+v, %v", missing, err)
	}
	// Role koma >50 char: error PG (500 di handler), tidak truncate.
	if _, err := s.CreateFeatureMarker(ctx, userID, strings.Repeat("a", 51),
		CreateFeatureMarkerInput{PagePath: "/a", FeatureName: "F",
			Category: "used_frequently", Frequency: "daily"}); err == nil {
		t.Error("role 51 char harus error")
	}
	// User hilang: error, bukan marker yatim.
	if _, err := s.CreateFeatureMarker(ctx, "tidak-ada-"+suffix, "user",
		CreateFeatureMarkerInput{PagePath: "/a", FeatureName: "F",
			Category: "used_frequently", Frequency: "daily"}); err == nil {
		t.Error("user hilang harus error")
	}
	// Audit 1 baris nyata (jalur WithAudit handler).
	entry, err := audit.BuildEntry(userID, "feature-markers.create",
		"/api/feature-markers/"+created.ID,
		map[string]any{"category": "bug_issue"}, "POST", "session", "req-uji", "")
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if err := audit.NewPGRecorder(pool).Record(ctx, entry); err != nil {
		t.Fatalf("Record audit: %v", err)
	}
	var auditCount int
	var auditTarget string
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*), max(target) FROM audit_log
		 WHERE user_id = $1 AND action = 'feature-markers.create'`,
		userID).Scan(&auditCount, &auditTarget); err != nil ||
		auditCount != 1 || auditTarget != "/api/feature-markers/"+created.ID {
		t.Errorf("audit FM count %d target %q, %v", auditCount, auditTarget, err)
	}
	// Delete + ulang false; cascade user menghapus marker sisa.
	deleted, err := s.DeleteFeatureMarker(ctx, created.ID)
	if err != nil || !deleted {
		t.Errorf("delete = %v, %v", deleted, err)
	}
	deleted, err = s.DeleteFeatureMarker(ctx, created.ID)
	if err != nil || deleted {
		t.Errorf("delete ulang = %v, %v", deleted, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID); err != nil {
		t.Fatalf("hapus user: %v", err)
	}
	var markerCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM feature_markers WHERE user_id = $1`, userID).Scan(&markerCount); err != nil || markerCount != 0 {
		t.Errorf("cascade marker count = %d, %v", markerCount, err)
	}
}
