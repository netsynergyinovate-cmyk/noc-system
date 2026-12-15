package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
func TestNotesStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	userID := "uji-notes-" + suffix
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
		 VALUES ($1, 'Uji Notes', $2, false, 'user', now(), now())`,
		userID, userID+"@uji.local"); err != nil {
		t.Fatalf("buat user uji: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	notes := NewNotesStore(pool)
	created, err := notes.CreateNote(ctx, userID, "Judul PG", "isi")
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if created.ID == "" || created.Title != "Judul PG" {
		t.Errorf("created = %+v", created)
	}
	got, err := notes.GetNote(ctx, userID, created.ID)
	if err != nil || got == nil || got.Content != "isi" {
		t.Errorf("GetNote = %+v, %v", got, err)
	}
	if other, err := notes.GetNote(ctx, "bukan-pemilik", created.ID); err != nil || other != nil {
		t.Errorf("GetNote bukan milik = %+v, %v; want nil", other, err)
	}
	newTitle := "Judul Baru"
	updated, err := notes.UpdateNote(ctx, userID, created.ID, &newTitle, nil,
		time.Now().Add(time.Hour))
	if err != nil || updated == nil || updated.Title != newTitle || updated.Content != "isi" {
		t.Errorf("UpdateNote parsial = %+v, %v", updated, err)
	}
	list, err := notes.ListNotes(ctx, userID, 21, 0)
	if err != nil || len(list) != 1 {
		t.Errorf("ListNotes = %d, %v", len(list), err)
	}
	anyList, err := notes.ListAnyNotes(ctx, 100, 0)
	if err != nil {
		t.Fatalf("ListAnyNotes: %v", err)
	}
	found := false
	for _, row := range anyList {
		if row.ID == created.ID {
			found = true
			if row.OwnerName == nil || *row.OwnerName != "Uji Notes" {
				t.Errorf("ownerName = %v", row.OwnerName)
			}
		}
	}
	if !found {
		t.Error("note tidak ada di daftar admin")
	}

	// Audit 1 baris nyata lewat recorder PG.
	entry, err := audit.BuildEntry(userID, "notes-created",
		"/api/notes/"+created.ID, nil, "POST", "user", "req-uji", "")
	if err != nil {
		t.Fatalf("BuildEntry: %v", err)
	}
	if err := audit.NewPGRecorder(pool).Record(ctx, entry); err != nil {
		t.Fatalf("Record audit: %v", err)
	}
	var auditCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM audit_log WHERE user_id = $1 AND action = 'notes-created'`,
		userID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Errorf("audit_log count = %d, %v; want 1", auditCount, err)
	}

	// Cascade: user dihapus -> notes ikut hilang.
	if _, err := pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID); err != nil {
		t.Fatalf("hapus user: %v", err)
	}
	var noteCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM notes WHERE id = $1::uuid`, created.ID).Scan(&noteCount); err != nil || noteCount != 0 {
		t.Errorf("cascade notes count = %d, %v; want 0", noteCount, err)
	}
}
