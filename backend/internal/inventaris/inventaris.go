// Package inventaris adalah halaman Inventaris & IPAM (ACC pengguna
// 28 Des 2026, contoh data asli): inventaris CPE, IPAM lengkap,
// stok material, dan rekonsiliasi pelanggan <-> ONU. Seluruh backend
// Go; frontend Next hanya tampilan (GET /api/v1/inventaris).
//
// Sumber data:
//   - CPE/rekonsiliasi: customers + olt_onus (pembacaan OLT existing),
//     jumlah GenieACS dari NBI bila terhubung.
//   - IPAM: sinkron baca-saja ke MikroTik lewat gerbang routerproxy
//     existing (/ip/pool, /ip/pool/used, /ppp/active, /ppp/profile,
//     /ppp/secret hanya nama/profile). Konfigurasi router TIDAK
//     pernah diubah package ini; tulis ke router digerbang ACC
//     terpisah pengguna.
//   - Reservasi alamat + stok material: catatan di database NOC
//     sendiri (ipam_assignments, inventory_items, stock_movements)
//     dengan audit siapa/kapan.
package inventaris

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SyncEvery adalah jarak sinkron IPAM ke MikroTik.
const SyncEvery = 5 * time.Minute

// RouterReader adalah gerbang baca router existing (routerproxy.Source).
type RouterReader interface {
	Read(ctx context.Context, routerID, restPath string, query url.Values) ([]byte, error)
}

// GenieCounter menghitung modem terdaftar GenieACS; nil = tidak terhubung.
type GenieCounter func(ctx context.Context) (int, error)

type Store struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	router RouterReader
	genie  GenieCounter
	now    func() time.Time
}

func NewStore(pool *pgxpool.Pool, logger *slog.Logger, router RouterReader, genie GenieCounter) *Store {
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{pool: pool, logger: logger, router: router, genie: genie, now: time.Now}
}

// schemaSQL idempoten: migrasi drizzle 0063 membuat tabel yang sama,
// jadi urutan deploy backend/app mana pun aman.
var schemaSQL = []string{
	`CREATE TABLE IF NOT EXISTS ipam_pools (
		router_id uuid NOT NULL, name text NOT NULL, ranges text NOT NULL DEFAULT '',
		total bigint NOT NULL DEFAULT 0, used integer NOT NULL DEFAULT 0,
		next_pool text NOT NULL DEFAULT '', gateway text NOT NULL DEFAULT '',
		profiles text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, name))`,
	`CREATE TABLE IF NOT EXISTS ipam_used_addresses (
		router_id uuid NOT NULL, pool text NOT NULL, address inet NOT NULL,
		owner text NOT NULL DEFAULT '', info text NOT NULL DEFAULT '',
		updated_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, pool, address))`,
	`CREATE TABLE IF NOT EXISTS ipam_sessions (
		router_id uuid NOT NULL, username text NOT NULL, address inet,
		service text NOT NULL DEFAULT '', uptime text NOT NULL DEFAULT '',
		seen_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, username))`,
	`CREATE TABLE IF NOT EXISTS ipam_pool_snapshots (
		router_id uuid NOT NULL, pool text NOT NULL, captured_at timestamptz NOT NULL,
		used integer NOT NULL, total bigint NOT NULL,
		PRIMARY KEY (router_id, pool, captured_at))`,
	`CREATE INDEX IF NOT EXISTS ipam_pool_snapshots_captured_idx
		ON ipam_pool_snapshots (captured_at)`,
	`CREATE TABLE IF NOT EXISTS ipam_assignments (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		address inet NOT NULL, pool_name text NOT NULL DEFAULT '',
		customer_name text NOT NULL, pppoe_username text NOT NULL DEFAULT '',
		reason text NOT NULL, created_by text NOT NULL DEFAULT '',
		created_at timestamptz NOT NULL DEFAULT now(), released_at timestamptz)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS ipam_assignments_active_address_idx
		ON ipam_assignments (address) WHERE released_at IS NULL`,
	`CREATE TABLE IF NOT EXISTS inventory_items (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		name text NOT NULL UNIQUE, unit text NOT NULL DEFAULT 'unit',
		min_stock numeric NOT NULL DEFAULT 0, price numeric,
		created_at timestamptz NOT NULL DEFAULT now())`,
	`CREATE TABLE IF NOT EXISTS stock_movements (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		item_id uuid NOT NULL REFERENCES inventory_items(id) ON DELETE CASCADE,
		kind text NOT NULL CHECK (kind IN ('awal','masuk','keluar')),
		qty numeric NOT NULL CHECK (qty > 0),
		customer_name text NOT NULL DEFAULT '', technician text NOT NULL DEFAULT '',
		note text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '',
		created_at timestamptz NOT NULL DEFAULT now())`,
	`CREATE INDEX IF NOT EXISTS stock_movements_item_idx
		ON stock_movements (item_id, created_at DESC)`,
	`CREATE TABLE IF NOT EXISTS cpe_inventory (
		onu_id uuid PRIMARY KEY, customer_id uuid, customer_name text NOT NULL DEFAULT '',
		pon_index integer NOT NULL, onu_index integer NOT NULL,
		serial_number text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '',
		status text NOT NULL DEFAULT 'offline', rx_power numeric,
		updated_at timestamptz NOT NULL DEFAULT now())`,
	`CREATE TABLE IF NOT EXISTS ipam_audit (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		actor text NOT NULL DEFAULT '', action text NOT NULL,
		detail text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now())`,
}

func (s *Store) EnsureSchema(ctx context.Context) error {
	for _, q := range schemaSQL {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("inventaris schema: %w", err)
		}
	}
	return nil
}

func (s *Store) audit(ctx context.Context, actor, action, detail string) {
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO ipam_audit (actor, action, detail) VALUES ($1,$2,$3)`,
		actor, action, detail); err != nil {
		s.logger.Warn("audit inventaris gagal", "error", err)
	}
}
