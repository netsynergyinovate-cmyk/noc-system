package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 9 wajib PG efemeral nol SKIP. Fixture sintetis
// suffix unik + cleanup; bentuk jsonb undo camelCase persis Q7.
func TestPetaLayersWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b9-peta-" + short
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	s := NewPetaLayersWriteStore(pool)
	var layerIDs []string
	var undoIDs []string
	t.Cleanup(func() {
		for _, id := range layerIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM map_layers WHERE id = $1::uuid`, id)
		}
		for _, id := range undoIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM map_undo_entries WHERE id = $1::uuid`, id)
		}
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_undo_entries WHERE label LIKE $1`, "%"+prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_layers WHERE name LIKE $1`, prefix+"%")
	})
	str := func(v string) *string { return &v }
	num := func(v float64) *float64 { return &v }
	objStr := func(o *Obj) string {
		b, _ := json.Marshal(o)
		return string(b)
	}
	undoRow := func(undoID string) (string, string) {
		t.Helper()
		var label string
		var changes []byte
		if err := pool.QueryRow(ctx,
			`SELECT label, changes FROM map_undo_entries WHERE id = $1::uuid`,
			undoID).Scan(&label, &changes); err != nil {
			t.Fatalf("baca undo %s: %v", undoID, err)
		}
		// jsonb PG menormalisasi spasi/urutan kunci; parse lalu
		// marshal Obj urutan sisip JSON.parse untuk banding isi.
		v, err := ParseJSJSON(changes)
		if err != nil {
			t.Fatalf("parse changes: %v", err)
		}
		b, _ := json.Marshal(v)
		return label, string(b)
	}

	// Entri undo lama >24 jam semua kind + segar: retensi tiap mutasi.
	var staleID, freshID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO map_undo_entries (label, changes, created_at)
		VALUES ($1, '[{"kind":"device","id":"x","before":null}]'::jsonb, $2)
		RETURNING id::text`, prefix+"-stale",
		now.Add(-25*time.Hour)).Scan(&staleID); err != nil {
		t.Fatalf("fixture stale: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO map_undo_entries (label, changes, created_at)
		VALUES ($1, '[{"kind":"route","id":"y","before":null}]'::jsonb, $2)
		RETURNING id::text`, prefix+"-fresh",
		now.Add(-time.Hour)).Scan(&freshID); err != nil {
		t.Fatalf("fixture fresh: %v", err)
	}
	undoIDs = append(undoIDs, staleID, freshID)

	// Create: default DB layerOrder 0/opacity 1/visible true,
	// opacity tanpa pembulatan, undo before null + retensi.
	shape := NewObj()
	shape.Set("id", "s1")
	shape.Set("type", "rect")
	shape.Set("coordinates", []any{[]any{-2.5, 101.25}})
	created, err := s.CreatePetaLayer(ctx, PetaLayerInput{
		Name: str("  " + prefix + "-satu  "), Opacity: num(0.123456),
		Shapes: []any{shape}, ShapesSet: true,
	}, now)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	idVal, _ := created.Get("id")
	id, _ := idVal.(string)
	layerIDs = append(layerIDs, id)
	undoVal, _ := created.Get("undoId")
	undoID, _ := undoVal.(string)
	undoIDs = append(undoIDs, undoID)
	if n, _ := created.Get("name"); n != prefix+"-satu" {
		t.Errorf("name trim = %v", n)
	}
	if op, _ := created.Get("opacity"); op != 0.123456 {
		t.Errorf("opacity tanpa pembulatan = %v, want 0.123456", op)
	}
	if lo, _ := created.Get("layerOrder"); lo != 0 {
		t.Errorf("layerOrder default = %v, want 0", lo)
	}
	label, changes := undoRow(undoID)
	if label != "Buat lapisan "+prefix+"-satu" {
		t.Errorf("label create = %q", label)
	}
	wantChanges := `[{"kind":"layer","id":"` + id + `","before":null}]`
	// Urutan kunci jsonb PG: kind,id,before bisa berubah; banding
	// isi terparse per kunci.
	var parsed []map[string]any
	_ = json.Unmarshal([]byte(changes), &parsed)
	if len(parsed) != 1 || parsed[0]["kind"] != "layer" ||
		parsed[0]["id"] != id || parsed[0]["before"] != nil {
		t.Errorf("changes create = %s, want %s", changes, wantChanges)
	}
	var staleCount, freshCount int
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM map_undo_entries WHERE id = $1::uuid`,
		staleID).Scan(&staleCount)
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM map_undo_entries WHERE id = $1::uuid`,
		freshID).Scan(&freshCount)
	if staleCount != 0 || freshCount != 1 {
		t.Errorf("retensi stale=%d fresh=%d, want 0/1", staleCount, freshCount)
	}

	// Update: snapshot before camelCase + ISO, label Ubah.
	updated, err := s.UpdatePetaLayer(ctx, strings.ToUpper(id),
		PetaLayerInput{Name: str(prefix + "-dua"), LayerOrder: num(3)},
		now.Add(time.Minute))
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	undoVal, _ = updated.Get("undoId")
	undoID, _ = undoVal.(string)
	undoIDs = append(undoIDs, undoID)
	label, changes = undoRow(undoID)
	if label != "Ubah lapisan "+prefix+"-dua" {
		t.Errorf("label update = %q", label)
	}
	parsed = nil
	_ = json.Unmarshal([]byte(changes), &parsed)
	if len(parsed) != 1 {
		t.Fatalf("changes update = %s", changes)
	}
	// changes.id = id path apa adanya (kapital), before.id kanonik.
	if parsed[0]["id"] != strings.ToUpper(id) {
		t.Errorf("changes.id = %v, want id path kapital", parsed[0]["id"])
	}
	before, _ := parsed[0]["before"].(map[string]any)
	for _, key := range []string{"id", "name", "layerOrder", "opacity",
		"visible", "shapes", "createdAt", "updatedAt"} {
		if _, ok := before[key]; !ok {
			t.Errorf("before hilang kunci camelCase %s: %s", key, changes)
		}
	}
	if before["name"] != prefix+"-satu" || before["id"] != id {
		t.Errorf("before isi = %v", before)
	}
	if ca, _ := before["createdAt"].(string); !strings.HasSuffix(ca, "Z") {
		t.Errorf("before.createdAt bukan ISO: %v", before["createdAt"])
	}

	// Tak ketemu: rollback, undo tak tertulis.
	var undoBefore int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM map_undo_entries`).Scan(&undoBefore)
	_, err = s.UpdatePetaLayer(ctx,
		"00000000-0000-4000-8000-000000000099",
		PetaLayerInput{Name: str(prefix + "-hilang")}, now.Add(2*time.Minute))
	if !errors.Is(err, ErrPetaLayerNotFound) {
		t.Fatalf("update hilang err = %v, want ErrPetaLayerNotFound", err)
	}
	var undoAfter int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM map_undo_entries`).Scan(&undoAfter)
	if undoAfter != undoBefore {
		t.Errorf("undo rollback: sebelum=%d sesudah=%d", undoBefore, undoAfter)
	}

	// layerOrder int4-overflow: error + rollback baris utuh.
	_, err = s.UpdatePetaLayer(ctx, id,
		PetaLayerInput{LayerOrder: num(2147483648)}, now.Add(3*time.Minute))
	if err == nil {
		t.Fatal("layerOrder int4-overflow harus error")
	}
	var order int
	if err := pool.QueryRow(ctx,
		`SELECT layer_order FROM map_layers WHERE id = $1::uuid`,
		id).Scan(&order); err != nil || order != 3 {
		t.Errorf("rollback layerOrder = %d err=%v, want 3", order, err)
	}

	// Label potong 160: nama panjang ascii; potong astral
	// slice160 diuji unit di bawah (DB efemeral locale C
	// menghitung byte varchar, produksi UTF8 menghitung char).
	longName := prefix + strings.Repeat("a", 140)
	created2, err := s.CreatePetaLayer(ctx, PetaLayerInput{
		Name: str(longName), Shapes: []any{}, ShapesSet: true,
	}, now.Add(4*time.Minute))
	if err != nil {
		t.Fatalf("create nama panjang: %v", err)
	}
	id2Val, _ := created2.Get("id")
	id2, _ := id2Val.(string)
	layerIDs = append(layerIDs, id2)
	undoVal, _ = created2.Get("undoId")
	undoID2, _ := undoVal.(string)
	undoIDs = append(undoIDs, undoID2)
	label, _ = undoRow(undoID2)
	if len([]rune(label)) != 160 {
		t.Errorf("label potong = %d rune, want 160", len([]rune(label)))
	}
	// slice(0,160) JS satuan UTF-16: emoji di unit 160-161
	// terpotong jadi U+FFFD.
	astral := slice160(strings.Repeat("a", 159) + "😀b")
	if len([]rune(astral)) != 160 || !strings.HasSuffix(astral, "�") {
		t.Errorf("slice160 astral = %q", astral)
	}
	if !strings.HasPrefix(label, "Buat lapisan "+prefix) {
		t.Errorf("label panjang = %q", label)
	}
	_ = objStr(created2)

	// Delete: label Hapus + before utuh; delete ulang not found.
	undoID, err = s.DeletePetaLayer(ctx, id, now.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	undoIDs = append(undoIDs, undoID)
	label, changes = undoRow(undoID)
	if label != "Hapus lapisan "+prefix+"-dua" {
		t.Errorf("label delete = %q", label)
	}
	if !strings.Contains(changes, `"kind":"layer"`) {
		t.Errorf("changes delete = %s", changes)
	}
	if _, err := s.DeletePetaLayer(ctx, id,
		now.Add(6*time.Minute)); !errors.Is(err, ErrPetaLayerNotFound) {
		t.Errorf("delete ulang err = %v, want ErrPetaLayerNotFound", err)
	}
}
