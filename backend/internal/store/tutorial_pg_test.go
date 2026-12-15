package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
func TestTutorialStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	page := "/uji-tutorial-" + suffix
	seedPage := "/uji-seed-" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM tutorial_content WHERE id IN ($1, $2)`,
			page, seedPage)
	})

	seed := []Tip{{PagePath: seedPage, PageTitle: "Seed", Summary: "s",
		Metrics: json.RawMessage(`[]`), Troubleshooting: json.RawMessage(`[]`)}}
	tutorial := NewTutorialStore(pool, seed)

	// Ensure + upsert + baca kembali.
	tip := Tip{PagePath: page, PageTitle: "Judul", Summary: "Ringkas",
		Metrics:         json.RawMessage(`[{"name":"a","description":"b"}]`),
		Troubleshooting: json.RawMessage(`"teks"`)}
	if err := tutorial.SaveTip(ctx, tip); err != nil {
		t.Fatalf("SaveTip: %v", err)
	}
	got, err := tutorial.GetTip(ctx, page)
	if err != nil || got == nil || got.PageTitle != "Judul" {
		t.Fatalf("GetTip = %+v, %v", got, err)
	}
	var metrics []map[string]string
	if err := json.Unmarshal(got.Metrics, &metrics); err != nil || len(metrics) != 1 {
		t.Errorf("metrics jsonb = %s, %v", got.Metrics, err)
	}
	if string(got.Troubleshooting) != `"teks"` {
		t.Errorf("troubleshooting apa adanya = %s", got.Troubleshooting)
	}

	// Upsert timpa: created_at tetap, isi berubah.
	var createdBefore time.Time
	if err := pool.QueryRow(ctx,
		`SELECT created_at FROM tutorial_content WHERE id = $1`, page).
		Scan(&createdBefore); err != nil {
		t.Fatalf("created_at: %v", err)
	}
	tip.PageTitle = "Judul Timpa"
	if err := tutorial.SaveTip(ctx, tip); err != nil {
		t.Fatalf("SaveTip timpa: %v", err)
	}
	var createdAfter time.Time
	if err := pool.QueryRow(ctx,
		`SELECT created_at FROM tutorial_content WHERE id = $1`, page).
		Scan(&createdAfter); err != nil {
		t.Fatalf("created_at sesudah: %v", err)
	}
	if !createdAfter.Equal(createdBefore) {
		t.Errorf("created_at berubah: %v -> %v", createdBefore, createdAfter)
	}
	got, _ = tutorial.GetTip(ctx, page)
	if got == nil || got.PageTitle != "Judul Timpa" {
		t.Errorf("sesudah timpa = %+v", got)
	}

	// Ensure kedua (proses baru) tidak menimpa data yang ada.
	fresh := NewTutorialStore(pool, seed)
	got, err = fresh.GetTip(ctx, page)
	if err != nil || got == nil || got.PageTitle != "Judul Timpa" {
		t.Errorf("ensure kedua menimpa: %+v, %v", got, err)
	}
	rows, err := fresh.ListTips(ctx)
	if err != nil || len(rows) == 0 {
		t.Errorf("ListTips = %d, %v", len(rows), err)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].PagePath > rows[i].PagePath {
			t.Errorf("ListTips tidak urut id: %q > %q", rows[i-1].PagePath, rows[i].PagePath)
		}
	}
	if missing, err := fresh.GetTip(ctx, "/tidak-ada-"+suffix); err != nil || missing != nil {
		t.Errorf("GetTip hilang = %+v, %v; want nil", missing, err)
	}
}
