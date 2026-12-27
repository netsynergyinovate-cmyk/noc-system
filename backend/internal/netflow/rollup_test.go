package netflow

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseRangeDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"1h":  time.Hour,
		"6h":  6 * time.Hour,
		"12h": 12 * time.Hour,
		"24h": 24 * time.Hour,
		"3d":  3 * 24 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"30d": 30 * 24 * time.Hour,
		"":    time.Hour,
		"9x":  time.Hour,
	}
	for in, want := range cases {
		if got := parseRangeDuration(in); got != want {
			t.Errorf("parseRangeDuration(%q) = %s, mau %s", in, got, want)
		}
	}
}

func TestSourceSQLPilihRollupHanyaDiAtas48Jam(t *testing.T) {
	now := time.Date(2026, 12, 27, 6, 58, 0, 0, time.UTC)
	for _, d := range []time.Duration{time.Hour, 12 * time.Hour, 24 * time.Hour, 48 * time.Hour} {
		if got := sourceSQLAt(now.Add(-d), now); got != "netflow_samples" {
			t.Errorf("rentang %s: sumber %q, mau mentah saja", d, got)
		}
	}
	for _, d := range []time.Duration{3 * 24 * time.Hour, 7 * 24 * time.Hour, 30 * 24 * time.Hour} {
		got := sourceSQLAt(now.Add(-d), now)
		if !strings.Contains(got, "netflow_hourly_rollups") || !strings.Contains(got, "UNION ALL") {
			t.Errorf("rentang %s: sumber tidak memakai rollup: %s", d, got)
		}
		// Cutoff = awal jam sesudah now-48 jam (25 Des 07:00 UTC):
		// mentah >= cutoff, rollup bucket_hour < cutoff, tanpa dobel.
		if !strings.Contains(got, "captured_at >= '2026-12-25T07:00:00Z'") ||
			!strings.Contains(got, "bucket_hour < '2026-12-25T07:00:00Z'") {
			t.Errorf("rentang %s: cutoff salah: %s", d, got)
		}
	}
	if got := rawCutoffAt(now); !got.Equal(time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("rawCutoffAt = %s", got)
	}
	// Tepat di awal jam: cutoff = now-48 jam persis.
	tepat := time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)
	if got := rawCutoffAt(tepat); !got.Equal(time.Date(2026, 12, 25, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("rawCutoffAt tepat jam = %s", got)
	}
}

// Refresh rollup ke PostgreSQL sungguhan: idempoten, jam lama di
// luar jendela mentah tidak ditimpa, gabungan rollup+mentah tidak
// dobel. Dilewati bila TEST_DATABASE_URL tidak diatur.
func TestRefreshRollupsPostgres(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat npm test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var routerID, customerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers (name, host, username, password_enc)
		VALUES ('nf-rollup-uji', 'nf-rollup-' || gen_random_uuid(), 'x', 'x') RETURNING id`).Scan(&routerID); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM routers WHERE id = $1`, routerID)
	if err := pool.QueryRow(ctx, `INSERT INTO customers (name, pppoe_username, router_id)
		VALUES ('nf-rollup', 'nf-rollup-' || gen_random_uuid(), $1) RETURNING id`, routerID).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM customers WHERE id = $1`, customerID)
	defer pool.Exec(ctx, `DELETE FROM netflow_samples WHERE customer_id = $1`, customerID)
	defer pool.Exec(ctx, `DELETE FROM netflow_hourly_rollups WHERE customer_id = $1`, customerID)

	now := time.Now().UTC()
	recent := now.Truncate(time.Hour).Add(-2 * time.Hour) // jam selesai, mentah utuh
	old := now.Truncate(time.Hour).Add(-72 * time.Hour)   // di luar mentah 48 jam
	if _, err := pool.Exec(ctx, `INSERT INTO netflow_samples
		(router_id, customer_id, direction, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows, captured_at)
		VALUES ($1, $2, 'down', '1.1.1.1', '10.0.0.2', 443, 0, 'TCP', 1000, 10, 1, $3),
		       ($1, $2, 'down', '1.1.1.1', '10.0.0.2', 443, 0, 'TCP', 2000, 20, 2, $4)`,
		routerID, customerID, recent.Add(5*time.Minute), recent.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Rollup jam lama seolah hasil refresh sebelum mentahnya terpotong.
	if err := ensureRollupDDL(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO netflow_hourly_rollups
		(bucket_hour, router_id, customer_id, router_key, customer_key, direction, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows)
		VALUES ($1, $2::uuid, $3::uuid, $2::text, $3::text, 'down', '1.1.1.1', '10.0.0.2', 443, 0, 'TCP', 7000, 70, 7)`,
		old, routerID, customerID); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // idempoten
		if err := refreshRollups(ctx, pool, now, RawRetentionLocked); err != nil {
			t.Fatal(err)
		}
	}
	var recentBytes, oldBytes, rows int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(bytes),0), count(*) FROM netflow_hourly_rollups
		WHERE customer_id = $1 AND bucket_hour = $2`, customerID, recent).Scan(&recentBytes, &rows); err != nil {
		t.Fatal(err)
	}
	if recentBytes != 3000 || rows != 1 {
		t.Fatalf("rollup jam terakhir bytes=%d baris=%d, mau 3000/1", recentBytes, rows)
	}
	if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(bytes),0) FROM netflow_hourly_rollups
		WHERE customer_id = $1 AND bucket_hour = $2`, customerID, old).Scan(&oldBytes); err != nil {
		t.Fatal(err)
	}
	if oldBytes != 7000 {
		t.Fatalf("rollup jam lama tertimpa: bytes=%d, mau 7000", oldBytes)
	}
	// Sumber gabungan 3 hari: rollup lama 7000 + mentah terakhir 3000,
	// rollup jam terakhir tidak ikut (sudah diwakili mentah).
	var total int64
	q := "SELECT COALESCE(SUM(bytes),0)::bigint FROM " + sourceSQLAt(now.Add(-73*time.Hour), now) +
		" ns WHERE ns.customer_id = $1 AND ns.captured_at >= $2"
	if err := pool.QueryRow(ctx, q, customerID, now.Add(-73*time.Hour)).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 10000 {
		t.Fatalf("total gabungan 3 hari = %d, mau 10000", total)
	}
}
