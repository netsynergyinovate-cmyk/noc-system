package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 9 wajib PG efemeral nol SKIP. Fixture sintetis
// suffix unik + cleanup; canary cek shapes ter-strip.
func TestMapDrawingWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b9-draw-" + short
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	s := NewMapDrawingWriteStore(pool)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_drawing_layers WHERE name LIKE $1 OR created_by = $2`,
			prefix+"%", prefix)
	})
	str := func(v string) *string { return &v }
	num := func(v float64) *float64 { return &v }
	boolean := func(v bool) *bool { return &v }
	objStr := func(o *Obj) string {
		b, _ := json.Marshal(o)
		return string(b)
	}

	// Create: name spasi -> "", description spasi -> null, opacity
	// 0.999 terbulatkan numeric(3,2) -> 1, shapes ter-strip
	// (handler) tersimpan apa adanya, createdBy aktor.
	shape := NewObj()
	shape.Set("id", "s1")
	shape.Set("type", "line")
	shape.Set("coordinates", []any{float64(1), float64(2)})
	props := NewObj()
	props.Set("width", float64(3))
	shape.Set("properties", props)
	created, err := s.CreateDrawingLayer(ctx, DrawingLayerInput{
		Name: str("   "), Description: str("  "), DescriptionSet: true,
		Opacity: num(0.999), ZIndex: num(5), IsVisible: boolean(true),
		Shapes: []any{shape}, ShapesSet: true,
	}, prefix, now)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	createdID, _ := created.Get("id")
	id, _ := createdID.(string)
	if id == "" {
		t.Fatalf("create tanpa id: %s", objStr(created))
	}
	if name, _ := created.Get("name"); name != "" {
		t.Errorf("name spasi = %q, want kosong", name)
	}
	if desc, _ := created.Get("description"); desc != nil {
		// *string nil terbaca nil interface? scan desc *string.
		if p, ok := desc.(*string); !ok || p != nil {
			t.Errorf("description spasi = %v, want null", desc)
		}
	}
	if op, _ := created.Get("opacity"); op != float64(1) {
		t.Errorf("opacity 0.999 = %v, want 1 terbulatkan", op)
	}
	if by, _ := created.Get("createdBy"); by == nil ||
		*by.(*string) != prefix {
		t.Errorf("createdBy = %v, want %s", by, prefix)
	}
	if !strings.Contains(objStr(created),
		`"shapes":[{"id":"s1","type":"line","properties":{"width":3},"coordinates":[1,2]}]`) {
		t.Errorf("shapes create: %s", objStr(created))
	}

	// Opacity 0.005 -> 0.01.
	row, err := s.UpdateDrawingLayerOpacity(ctx, id, 0.005, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("opacity: %v", err)
	}
	if op, _ := row.Get("opacity"); op != 0.01 {
		t.Errorf("opacity 0.005 = %v, want 0.01", op)
	}

	// PATCH {} hanya bump updatedAt, createdBy tak berubah.
	row, err = s.UpdateDrawingLayer(ctx, id, DrawingLayerInput{},
		now.Add(2*time.Minute))
	if err != nil || row == nil {
		t.Fatalf("patch kosong: row=%v err=%v", row, err)
	}
	if by, _ := row.Get("createdBy"); by == nil ||
		*by.(*string) != prefix {
		t.Errorf("createdBy patch = %v", by)
	}
	if upd, _ := row.Get("updatedAt"); upd != "2026-12-17T01:02:00.000Z" {
		t.Errorf("updatedAt patch = %v", upd)
	}

	// Exists + balapan hapus sesudah delete.
	if exists, err := s.DrawingLayerExists(ctx, id); err != nil || !exists {
		t.Errorf("exists = %v err=%v", exists, err)
	}
	// Batch: id asing dilewati, duplikat snapshot tiap langkah,
	// description null set null, urutan hasil input.
	rows, err := s.BatchSaveDrawingLayers(ctx, []DrawingBatchItem{
		{ID: "asing-" + short, Input: DrawingLayerInput{Name: str(prefix + "-asing")}},
		{ID: id, Input: DrawingLayerInput{
			Name: str(prefix + "-satu"), DescriptionSet: true}},
		{ID: id, Input: DrawingLayerInput{Name: str(prefix + "-dua")}},
	}, func() time.Time { return now.Add(3 * time.Minute) })
	if err != nil {
		t.Fatalf("batch: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("batch rows = %d, want 2 (asing dilewati, duplikat dihitung)", len(rows))
	}
	if n, _ := rows[0].Get("name"); n != prefix+"-satu" {
		t.Errorf("batch snapshot 1 name = %v", n)
	}
	if n, _ := rows[1].Get("name"); n != prefix+"-dua" {
		t.Errorf("batch snapshot 2 name = %v (terakhir menang)", n)
	}

	// Reorder id asing dilewati + urutan input.
	rows, err = s.ReorderDrawingLayers(ctx, []DrawingReorderItem{
		{ID: "asing-" + short, ZIndex: 9},
		{ID: id, ZIndex: 7},
	}, func() time.Time { return now.Add(4 * time.Minute) })
	if err != nil || len(rows) != 1 {
		t.Fatalf("reorder rows=%v err=%v", rows, err)
	}
	if z, _ := rows[0].Get("zIndex"); z != 7 {
		t.Errorf("zIndex reorder = %v, want 7", z)
	}

	// Commit parsial: item tengah zIndex int4-overflow error,
	// item sebelumnya sudah commit, sesudahnya tak diproses.
	_, err = s.BatchSaveDrawingLayers(ctx, []DrawingBatchItem{
		{ID: id, Input: DrawingLayerInput{Name: str(prefix + "-parsial")}},
		{ID: id, Input: DrawingLayerInput{ZIndex: num(2147483648)}},
		{ID: id, Input: DrawingLayerInput{Name: str(prefix + "-takproses")}},
	}, func() time.Time { return now.Add(5 * time.Minute) })
	if err == nil {
		t.Fatal("batch int4-overflow harus error (500 handler)")
	}
	var name string
	if err := pool.QueryRow(ctx,
		`SELECT name FROM map_drawing_layers WHERE id = $1`, id).Scan(&name); err != nil {
		t.Fatalf("cek parsial: %v", err)
	}
	if name != prefix+"-parsial" {
		t.Errorf("commit parsial name = %q, want %s-parsial", name, prefix)
	}

	// Delete + balapan: update/delete sesudah hapus nil/false.
	ok, err := s.DeleteDrawingLayer(ctx, id)
	if err != nil || !ok {
		t.Fatalf("delete = %v err=%v", ok, err)
	}
	row, err = s.UpdateDrawingLayer(ctx, id, DrawingLayerInput{},
		now.Add(6*time.Minute))
	if err != nil || row != nil {
		t.Errorf("update balapan = %v err=%v, want nil", row, err)
	}
	ok, err = s.DeleteDrawingLayer(ctx, id)
	if err != nil || ok {
		t.Errorf("delete balapan = %v err=%v, want false", ok, err)
	}
}
