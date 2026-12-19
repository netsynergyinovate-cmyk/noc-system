package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 9 peta layers mutasi 3 Jalur A, flag Next
// GO_PETA_LAYERS_WRITE literal "1" bawaan mati, guard
// map:manage. Selalu satu transaksi snapshot+mutasi+saveUndo+
// retensi 24 jam persis legacy adapter/undo.ts. Format undo
// camelCase persis (Q7): undo legacy membaca entri buatan Go.
// Snapshot tanpa FOR UPDATE (balapan terakhir menang, bug
// legacy ditiru). Tak ketemu = throw + rollback, undo tak
// tertulis. layerOrder di luar int4 error DB -> 500 generik.

type PetaLayersWriteStore struct {
	pool *pgxpool.Pool
}

func NewPetaLayersWriteStore(pool *pgxpool.Pool) *PetaLayersWriteStore {
	return &PetaLayersWriteStore{pool: pool}
}

// ErrPetaLayerNotFound = LayerNotFoundError legacy.
var ErrPetaLayerNotFound = errors.New("layer tidak ditemukan")

// PetaLayerInput field hadir hasil validasi handler.
type PetaLayerInput struct {
	Name       *string
	LayerOrder *float64
	Opacity    *float64
	Visible    *bool
	Shapes     []any
	ShapesSet  bool
}

const petaLayerCols = `id::text, name, layer_order, opacity, visible,
	shapes, created_at, updated_at`

type petaLayerRow struct {
	obj  *Obj
	name string
	id   string
}

func scanPetaLayerRow(scan func(...any) error) (petaLayerRow, error) {
	var id, name string
	var order int
	var opacity float64
	var visible bool
	var shapesRaw []byte
	var created, updated time.Time
	err := scan(&id, &name, &order, &opacity, &visible,
		&shapesRaw, &created, &updated)
	if err != nil {
		return petaLayerRow{}, err
	}
	var shapes any
	if shapesRaw != nil {
		v, err := ParseJSJSON(shapesRaw)
		if err != nil {
			return petaLayerRow{}, err
		}
		shapes = v
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("layerOrder", order)
	o.Set("opacity", opacity)
	o.Set("visible", visible)
	o.Set("shapes", shapes)
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return petaLayerRow{obj: o, name: name, id: id}, nil
}

// slice160 = label.slice(0,160) JS (satuan UTF-16; pasangan
// surrogate terpotong jadi U+FFFD persis encoding pg legacy).
func slice160(s string) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= 160 {
		return s
	}
	return string(utf16.Decode(units[:160]))
}

// saveUndo: hapus entri >24 jam semua kind, lalu INSERT entri;
// changes [{kind:"layer",id,before}] before camelCase / null.
func saveUndoLayer(ctx context.Context, tx pgx.Tx, label, id string,
	before *Obj, now time.Time) (string, error) {
	if _, err := tx.Exec(ctx,
		`DELETE FROM map_undo_entries WHERE created_at < $1`,
		now.Add(-24*time.Hour)); err != nil {
		return "", err
	}
	change := NewObj()
	change.Set("kind", "layer")
	change.Set("id", id)
	if before == nil {
		change.Set("before", nil)
	} else {
		change.Set("before", before)
	}
	changes, _ := json.Marshal([]any{change})
	var undoID string
	err := tx.QueryRow(ctx, `
		INSERT INTO map_undo_entries (label, changes)
		VALUES ($1, $2::jsonb) RETURNING id::text`,
		slice160(label), string(changes)).Scan(&undoID)
	return undoID, err
}

func (s *PetaLayersWriteStore) snapshotLayer(ctx context.Context,
	tx pgx.Tx, id string) (*petaLayerRow, error) {
	row := tx.QueryRow(ctx,
		`SELECT `+petaLayerCols+` FROM map_layers
		 WHERE id = $1::uuid LIMIT 1`, id)
	r, err := scanPetaLayerRow(row.Scan)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CreatePetaLayer = POST: INSERT field hadir saja (absen =
// default DB) + saveUndo before null, satu transaksi.
func (s *PetaLayersWriteStore) CreatePetaLayer(ctx context.Context,
	in PetaLayerInput, now time.Time) (*Obj, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	cols := []string{}
	vals := []string{}
	var args []any
	add := func(col, expr string, arg any) {
		args = append(args, arg)
		cols = append(cols, col)
		vals = append(vals, fmt.Sprintf(expr, len(args)))
	}
	if in.Name != nil {
		add("name", "$%d", fase1.JSTrim(*in.Name))
	}
	if in.LayerOrder != nil {
		add("layer_order", "$%d", int64(*in.LayerOrder))
	}
	if in.Opacity != nil {
		add("opacity", "$%d", *in.Opacity)
	}
	if in.Visible != nil {
		add("visible", "$%d", *in.Visible)
	}
	if in.ShapesSet {
		add("shapes", "$%d::jsonb", shapesJSON(in.Shapes))
	}
	row := tx.QueryRow(ctx,
		`INSERT INTO map_layers (`+strings.Join(cols, ", ")+
			`) VALUES (`+strings.Join(vals, ", ")+
			`) RETURNING `+petaLayerCols, args...)
	created, err := scanPetaLayerRow(row.Scan)
	if err != nil {
		return nil, err
	}
	undoID, err := saveUndoLayer(ctx, tx,
		"Buat lapisan "+created.name, created.id, nil, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	created.obj.Set("undoId", undoID)
	return created.obj, nil
}

// UpdatePetaLayer = PUT {id}: snapshot -> UPDATE -> saveUndo;
// tak ketemu rollback ErrPetaLayerNotFound.
func (s *PetaLayersWriteStore) UpdatePetaLayer(ctx context.Context,
	id string, in PetaLayerInput, now time.Time) (*Obj, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	before, err := s.snapshotLayer(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	sets := []string{"updated_at = $1"}
	args := []any{now}
	add := func(expr string, arg any) {
		args = append(args, arg)
		sets = append(sets, fmt.Sprintf(expr, len(args)))
	}
	if in.Name != nil {
		add("name = $%d", fase1.JSTrim(*in.Name))
	}
	if in.LayerOrder != nil {
		add("layer_order = $%d", int64(*in.LayerOrder))
	}
	if in.Opacity != nil {
		add("opacity = $%d", *in.Opacity)
	}
	if in.Visible != nil {
		add("visible = $%d", *in.Visible)
	}
	if in.ShapesSet {
		add("shapes = $%d::jsonb", shapesJSON(in.Shapes))
	}
	args = append(args, id)
	row := tx.QueryRow(ctx,
		`UPDATE map_layers SET `+strings.Join(sets, ", ")+
			` WHERE id = $`+strconv.Itoa(len(args))+`::uuid
			 RETURNING `+petaLayerCols, args...)
	updated, err := scanPetaLayerRow(row.Scan)
	if isNoRows(err) {
		return nil, ErrPetaLayerNotFound
	}
	if err != nil {
		return nil, err
	}
	var beforeObj *Obj
	if before != nil {
		beforeObj = before.obj
	}
	undoID, err := saveUndoLayer(ctx, tx,
		"Ubah lapisan "+updated.name, id, beforeObj, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	updated.obj.Set("undoId", undoID)
	return updated.obj, nil
}

// DeletePetaLayer = DELETE {id}: snapshot -> DELETE -> saveUndo;
// tak ketemu rollback ErrPetaLayerNotFound.
func (s *PetaLayersWriteStore) DeletePetaLayer(ctx context.Context,
	id string, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	before, err := s.snapshotLayer(ctx, tx, id)
	if err != nil {
		return "", err
	}
	var name string
	err = tx.QueryRow(ctx,
		`DELETE FROM map_layers WHERE id = $1::uuid RETURNING name`,
		id).Scan(&name)
	if isNoRows(err) {
		return "", ErrPetaLayerNotFound
	}
	if err != nil {
		return "", err
	}
	var beforeObj *Obj
	if before != nil {
		beforeObj = before.obj
	}
	undoID, err := saveUndoLayer(ctx, tx,
		"Hapus lapisan "+name, id, beforeObj, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}
