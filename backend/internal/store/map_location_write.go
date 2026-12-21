package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 10 map location 3 + hierarchy reassign 1 mutasi Jalur A,
// flag Next GO_MAP_LOCATION_WRITE literal "1" bawaan mati. Guard
// sesi-saja 4/4 persis legacy (Q1 blocker flag: role user/kosong +
// api-key read-write; location diaudit fail-open, hierarchy nol
// audit tanpa cek keberadaan/induk/siklus).

type MapLocationWriteStore struct {
	pool *pgxpool.Pool
	cw   *CustomersWriteStore
	demo bool
}

// NewMapLocationWriteStore: demo = env mentah
// DASHBOARD_DATA=="demo" persis service legacy (bukan normalisasi
// config Go); hanya hierarchy yang melewati tulis saat demo.
func NewMapLocationWriteStore(pool *pgxpool.Pool, demo bool) *MapLocationWriteStore {
	return &MapLocationWriteStore{
		pool: pool,
		cw:   NewCustomersWriteStore(pool, "", RunsnetEnvConfig{}),
		demo: demo,
	}
}

// UpdateCustomerLocation dipakai ulang Batch 7 apa adanya (service
// legacy yang sama): resolusi UUID/PPPoE, numeric(9,6), audit
// fail-open. nil,nil = tidak ketemu.
func (s *MapLocationWriteStore) UpdateCustomerLocation(ctx context.Context, rawID string, latitude, longitude float64, actorID string, now time.Time) (*UpdatedCustomerLocation, error) {
	return s.cw.UpdateCustomerLocation(ctx, rawID, latitude, longitude, actorID, now)
}

// HierarchyReassignInput hasil validasi handler (sudah trim).
type HierarchyReassignInput struct {
	NodeID        string
	NodeType      string
	Tier          int
	NewParentID   string
	NewParentName string
}

// ReassignHierarchyParent persis legacy: demo lewati tulis; tier 4
// atau customer -> customers.odp_name, selain itu
// network_infrastructure.parent_id. Tanpa cek keberadaan: update
// 0 baris tetap sukses. nodeId bukan UUID pada jalur customer dan
// odp_name >100 char = error DB naik (handler generik, Q4).
func (s *MapLocationWriteStore) ReassignHierarchyParent(ctx context.Context, in HierarchyReassignInput, now time.Time) error {
	if s.demo {
		return nil
	}
	if in.Tier == 4 || in.NodeType == "customer" {
		_, err := s.pool.Exec(ctx, `
			UPDATE customers
			SET odp_name = $2, last_updated_at = $3
			WHERE id = $1::uuid`, in.NodeID, in.NewParentName, now)
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE network_infrastructure
		SET parent_id = $2, updated_at = $3
		WHERE id = $1`, in.NodeID, in.NewParentID, now)
	return err
}
