package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 9 drawing-layers mutasi 7 Jalur A, flag Next
// GO_MAP_DRAWING_WRITE literal "1" bawaan mati (Q1 blocker flag:
// sesi-saja tanpa audit persis legacy). Tanpa transaksi batch/
// reorder: loop sekuensial, commit parsial saat gagal tengah
// persis legacy (Q3). Opacity numeric(3,2) dibulatkan DB,
// zIndex di luar int4 error DB -> 500 generik handler (Q4,
// dilarang pra-validasi int4). shapes yang disimpan hasil parse
// ter-strip handler, bukan body mentah.

type MapDrawingWriteStore struct {
	pool *pgxpool.Pool
}

func NewMapDrawingWriteStore(pool *pgxpool.Pool) *MapDrawingWriteStore {
	return &MapDrawingWriteStore{pool: pool}
}

// DrawingLayerInput field hadir hasil validasi handler; pointer
// nil = absen (tak diubah / default create). DescriptionSet
// membedakan description:null batch (set null) dari absen.
type DrawingLayerInput struct {
	Name           *string
	Description    *string
	DescriptionSet bool
	Opacity        *float64
	ZIndex         *float64
	IsVisible      *bool
	Shapes         []any
	ShapesSet      bool
}

type DrawingBatchItem struct {
	ID    string
	Input DrawingLayerInput
}

type DrawingReorderItem struct {
	ID     string
	ZIndex float64
}

func clampOpacity(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// descValue: service legacy trim, kosong/spasi/absen -> null.
func descValue(d *string) *string {
	if d == nil {
		return nil
	}
	t := fase1.JSTrim(*d)
	if t == "" {
		return nil
	}
	return &t
}

func shapesJSON(shapes []any) string {
	if shapes == nil {
		shapes = []any{}
	}
	b, _ := json.Marshal(shapes)
	return string(b)
}

// CreateDrawingLayer = POST: id UUID app-side, createdBy aktor,
// updatedAt jam app, createdAt default DB, default zod/service.
func (s *MapDrawingWriteStore) CreateDrawingLayer(ctx context.Context,
	in DrawingLayerInput, createdBy string, now time.Time) (*Obj, error) {
	name := ""
	if in.Name != nil {
		name = fase1.JSTrim(*in.Name)
	}
	opacity := 1.0
	if in.Opacity != nil {
		opacity = clampOpacity(*in.Opacity)
	}
	zIndex := float64(1)
	if in.ZIndex != nil {
		zIndex = *in.ZIndex
	}
	visible := true
	if in.IsVisible != nil {
		visible = *in.IsVisible
	}
	var createdByArg any
	if createdBy != "" {
		createdByArg = createdBy
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO map_drawing_layers
			(id, name, description, opacity, z_index, is_visible,
			 shapes, created_by, updated_at)
		VALUES ($1, $2, $3, $4::numeric, $5, $6, $7::jsonb, $8, $9)
		RETURNING `+drawingCols,
		newRelationID(), name, descValue(in.Description),
		JSNumberToString(opacity), int64(zIndex), visible,
		shapesJSON(in.Shapes), createdByArg, now)
	r, err := scanDrawingRow(row.Scan)
	if err != nil {
		return nil, err
	}
	return r.obj, nil
}

// DrawingLayerExists cek-ada sebelum body (PATCH/DELETE/opacity).
func (s *MapDrawingWriteStore) DrawingLayerExists(ctx context.Context,
	id string) (bool, error) {
	var found string
	err := s.pool.QueryRow(ctx,
		`SELECT id FROM map_drawing_layers WHERE id = $1 LIMIT 1`,
		id).Scan(&found)
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// updateDrawing satu UPDATE parsial + updated_at selalu;
// nil = baris tak ada (balapan hapus / id asing batch).
func (s *MapDrawingWriteStore) updateDrawing(ctx context.Context,
	id string, in DrawingLayerInput, now time.Time) (*Obj, error) {
	sets := []string{"updated_at = $1"}
	args := []any{now}
	add := func(expr string, arg any) {
		args = append(args, arg)
		sets = append(sets, fmt.Sprintf(expr, len(args)))
	}
	if in.Name != nil {
		add("name = $%d", fase1.JSTrim(*in.Name))
	}
	if in.DescriptionSet {
		add("description = $%d", descValue(in.Description))
	}
	if in.Opacity != nil {
		add("opacity = $%d::numeric",
			JSNumberToString(clampOpacity(*in.Opacity)))
	}
	if in.ZIndex != nil {
		add("z_index = $%d", int64(*in.ZIndex))
	}
	if in.IsVisible != nil {
		add("is_visible = $%d", *in.IsVisible)
	}
	if in.ShapesSet {
		add("shapes = $%d::jsonb", shapesJSON(in.Shapes))
	}
	args = append(args, id)
	q := `UPDATE map_drawing_layers SET ` + strings.Join(sets, ", ") +
		` WHERE id = $` + strconv.Itoa(len(args)) +
		` RETURNING ` + drawingCols
	row := s.pool.QueryRow(ctx, q, args...)
	r, err := scanDrawingRow(row.Scan)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.obj, nil
}

// UpdateDrawingLayer = PATCH {id}; {} hanya bump updatedAt.
func (s *MapDrawingWriteStore) UpdateDrawingLayer(ctx context.Context,
	id string, in DrawingLayerInput, now time.Time) (*Obj, error) {
	return s.updateDrawing(ctx, id, in, now)
}

// UpdateDrawingLayerOpacity = PATCH {id}/opacity.
func (s *MapDrawingWriteStore) UpdateDrawingLayerOpacity(
	ctx context.Context, id string, opacity float64,
	now time.Time) (*Obj, error) {
	return s.updateDrawing(ctx, id,
		DrawingLayerInput{Opacity: &opacity}, now)
}

// DeleteDrawingLayer = DELETE {id}; bool dari baris terhapus.
func (s *MapDrawingWriteStore) DeleteDrawingLayer(ctx context.Context,
	id string) (bool, error) {
	var deleted string
	err := s.pool.QueryRow(ctx, `
		DELETE FROM map_drawing_layers WHERE id = $1 RETURNING id`,
		id).Scan(&deleted)
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// BatchSaveDrawingLayers = PUT batch: loop sekuensial tanpa
// transaksi, id asing dilewati, duplikat snapshot tiap langkah,
// urutan hasil = urutan input yang ketemu.
func (s *MapDrawingWriteStore) BatchSaveDrawingLayers(
	ctx context.Context, items []DrawingBatchItem,
	now func() time.Time) ([]*Obj, error) {
	out := []*Obj{}
	for _, item := range items {
		row, err := s.updateDrawing(ctx, item.ID, item.Input, now())
		if err != nil {
			return nil, err
		}
		if row != nil {
			out = append(out, row)
		}
	}
	return out, nil
}

// ReorderDrawingLayers = POST/PATCH reorder: loop UPDATE z_index
// tanpa transaksi, id asing dilewati, urutan hasil = input.
func (s *MapDrawingWriteStore) ReorderDrawingLayers(
	ctx context.Context, items []DrawingReorderItem,
	now func() time.Time) ([]*Obj, error) {
	out := []*Obj{}
	for _, item := range items {
		z := item.ZIndex
		row, err := s.updateDrawing(ctx, item.ID,
			DrawingLayerInput{ZIndex: &z}, now())
		if err != nil {
			return nil, err
		}
		if row != nil {
			out = append(out, row)
		}
	}
	return out, nil
}
