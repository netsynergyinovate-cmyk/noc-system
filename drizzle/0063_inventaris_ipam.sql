-- Inventaris & IPAM lengkap (ACC pengguna 28 Des 2026): pool/sesi
-- MikroTik tersinkron baca-saja, reservasi alamat, stok material,
-- inventaris CPE, audit. Backend Go (backend/internal/inventaris)
-- juga membuat tabel ini bila belum ada, jadi migrasi idempoten
-- terhadap urutan deploy mana pun.
CREATE TABLE IF NOT EXISTS ipam_pools (
		router_id uuid NOT NULL, name text NOT NULL, ranges text NOT NULL DEFAULT '',
		total bigint NOT NULL DEFAULT 0, used integer NOT NULL DEFAULT 0,
		next_pool text NOT NULL DEFAULT '', gateway text NOT NULL DEFAULT '',
		profiles text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, name));
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS ipam_used_addresses (
		router_id uuid NOT NULL, pool text NOT NULL, address inet NOT NULL,
		owner text NOT NULL DEFAULT '', info text NOT NULL DEFAULT '',
		updated_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, pool, address));
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS ipam_sessions (
		router_id uuid NOT NULL, username text NOT NULL, address inet,
		service text NOT NULL DEFAULT '', uptime text NOT NULL DEFAULT '',
		seen_at timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (router_id, username));
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS ipam_pool_snapshots (
		router_id uuid NOT NULL, pool text NOT NULL, captured_at timestamptz NOT NULL,
		used integer NOT NULL, total bigint NOT NULL,
		PRIMARY KEY (router_id, pool, captured_at));
--> statement-breakpoint
CREATE INDEX IF NOT EXISTS ipam_pool_snapshots_captured_idx
		ON ipam_pool_snapshots (captured_at);
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS ipam_assignments (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		address inet NOT NULL, pool_name text NOT NULL DEFAULT '',
		customer_name text NOT NULL, pppoe_username text NOT NULL DEFAULT '',
		reason text NOT NULL, created_by text NOT NULL DEFAULT '',
		created_at timestamptz NOT NULL DEFAULT now(), released_at timestamptz);
--> statement-breakpoint
CREATE UNIQUE INDEX IF NOT EXISTS ipam_assignments_active_address_idx
		ON ipam_assignments (address) WHERE released_at IS NULL;
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS inventory_items (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		name text NOT NULL UNIQUE, unit text NOT NULL DEFAULT 'unit',
		min_stock numeric NOT NULL DEFAULT 0, price numeric,
		created_at timestamptz NOT NULL DEFAULT now());
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS stock_movements (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		item_id uuid NOT NULL REFERENCES inventory_items(id) ON DELETE CASCADE,
		kind text NOT NULL CHECK (kind IN ('awal','masuk','keluar')),
		qty numeric NOT NULL CHECK (qty > 0),
		customer_name text NOT NULL DEFAULT '', technician text NOT NULL DEFAULT '',
		note text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '',
		created_at timestamptz NOT NULL DEFAULT now());
--> statement-breakpoint
CREATE INDEX IF NOT EXISTS stock_movements_item_idx
		ON stock_movements (item_id, created_at DESC);
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS cpe_inventory (
		onu_id uuid PRIMARY KEY, customer_id uuid, customer_name text NOT NULL DEFAULT '',
		pon_index integer NOT NULL, onu_index integer NOT NULL,
		serial_number text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '',
		status text NOT NULL DEFAULT 'offline', rx_power numeric,
		updated_at timestamptz NOT NULL DEFAULT now());
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS ipam_audit (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		actor text NOT NULL DEFAULT '', action text NOT NULL,
		detail text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
