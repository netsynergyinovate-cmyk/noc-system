package netflow

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Agregat per jam persisten untuk rentang >48 jam (3/7 hari).
//
// Retensi mentah netflow_samples terkunci 48 jam; rentang 3/7 hari
// dibaca dari netflow_hourly_rollups (retensi 8 hari) untuk jam-jam
// sebelum awal jam mentah tertua yang aman, digabung UNION ALL dengan
// mentah sesudahnya. Batasnya satu instant (cutoff), jadi tidak ada
// jam yang terhitung dobel dan tidak ada celah: jam yang memuat
// now-48h utuh ada di rollup, mentah dibaca mulai jam berikutnya.
const (
	// RawRetentionLocked: umur mentah terkunci 48 jam.
	RawRetentionLocked = 48 * time.Hour
	// RollupRetention: umur agregat per jam, cukup untuk 7 hari + margin.
	RollupRetention = 8 * 24 * time.Hour
)

// Grain sama seperti netflow_samples per jam. router_id/customer_id
// boleh NULL, jadi PK memakai router_key/customer_key (” bila NULL)
// dan direction dinormalkan ” (dibaca kembali sebagai NULL).
var rollupDDL = []string{
	`CREATE TABLE IF NOT EXISTS netflow_hourly_rollups (
		bucket_hour timestamptz NOT NULL,
		router_id uuid,
		customer_id uuid,
		router_key text NOT NULL DEFAULT '',
		customer_key text NOT NULL DEFAULT '',
		direction text NOT NULL DEFAULT '',
		src_ip text NOT NULL,
		dst_ip text NOT NULL,
		src_port integer NOT NULL,
		dst_port integer NOT NULL,
		protocol text NOT NULL,
		bytes bigint NOT NULL,
		packets bigint NOT NULL,
		flows bigint NOT NULL,
		PRIMARY KEY (bucket_hour, router_key, customer_key, direction, src_ip, dst_ip, src_port, dst_port, protocol)
	)`,
	`CREATE INDEX IF NOT EXISTS netflow_hourly_rollups_customer_idx
		ON netflow_hourly_rollups (customer_id, bucket_hour)`,
}

var (
	rollupMu    sync.Mutex
	rollupReady bool
)

// ensureRollupDDL membuat tabel rollup bila belum ada (pola
// netflow_peer_domains; migrasi drizzle 0061 juga membuatnya).
func ensureRollupDDL(ctx context.Context, ex Execer) error {
	rollupMu.Lock()
	defer rollupMu.Unlock()
	if rollupReady {
		return nil
	}
	for _, stmt := range rollupDDL {
		if _, err := ex.Exec(ctx, stmt); err != nil {
			return err
		}
	}
	rollupReady = true
	return nil
}

// rawCutoffAt: awal jam pertama yang mentahnya utuh tersimpan
// (ceil jam dari now-48 jam). Rollup dipakai untuk bucket_hour <
// cutoff, mentah untuk captured_at >= cutoff.
func rawCutoffAt(now time.Time) time.Time {
	c := now.UTC().Add(-RawRetentionLocked)
	f := c.Truncate(time.Hour)
	if f.Before(c) {
		f = f.Add(time.Hour)
	}
	return f
}

// sourceSQLAt mengembalikan relasi SQL berkolom sama seperti
// netflow_samples (router_id, customer_id, direction, src_ip, dst_ip,
// src_port, dst_port, protocol, bytes, packets, flows, captured_at)
// untuk dipakai sesudah FROM/JOIN. Rentang <=48 jam: tabel mentah
// persis seperti sebelumnya. Rentang >48 jam: rollup sebelum cutoff
// UNION ALL mentah sesudah cutoff. Filter captured_at >= $1 (awal
// rentang) tetap diterapkan pemanggil pada hasil gabungan.
func sourceSQLAt(from, now time.Time) string {
	if now.Sub(from) <= RawRetentionLocked {
		return "netflow_samples"
	}
	cutoff := rawCutoffAt(now).Format(time.RFC3339)
	return fmt.Sprintf(`(SELECT router_id, customer_id, direction, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows, captured_at
		FROM netflow_samples WHERE captured_at >= '%s'::timestamptz
		UNION ALL
		SELECT router_id, customer_id, NULLIF(direction, '') AS direction, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows, bucket_hour AS captured_at
		FROM netflow_hourly_rollups WHERE bucket_hour < '%s'::timestamptz)`, cutoff, cutoff)
}

func sourceSQL(from time.Time) string {
	return sourceSQLAt(from, time.Now())
}

// ensureRollupForRead membuat tabel rollup sebelum query rentang
// panjang bila migrasi/agregator belum membuatnya. Kegagalan DDL
// tidak menggagalkan pembacaan di sini; query-nya yang akan
// melaporkan bila tabel memang tidak ada.
func (r *Reader) ensureRollupForRead(ctx context.Context, from time.Time) {
	if time.Since(from) <= RawRetentionLocked {
		return
	}
	if ex, ok := r.db.(peerDomainExecer); ok {
		_ = ensureRollupDDL(ctx, ex)
	}
}

type rollupQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// refreshRollups inkremental: hanya jam selesai terakhir + jam yang
// belum ada sesudah bucket rollup terakhir yang diagregat ulang.
// Dulu 48 jam dihapus+diisi ulang tiap jam -> thrash disk ORI dan
// query NetFlow timeout beruntun. Idempoten per jam.
// Jam lebih lama tidak disentuh karena mentahnya sudah terpotong
// retensi — kecuali pengisian pertama (rollup masih kosong, mis.
// sesudah deploy fitur ini saat mentah lama 7 hari masih ada):
// semua jam selesai yang mentahnya ada di-backfill sekali, jam
// tertua yang mungkin terpotong sebagian dilewati.
func refreshRollups(ctx context.Context, db Execer, now time.Time, retention time.Duration) error {
	if err := ensureRollupDDL(ctx, db); err != nil {
		return fmt.Errorf("buat tabel rollup NetFlow: %w", err)
	}
	window := RawRetentionLocked
	if retention > 0 && retention < window {
		window = retention
	}
	start := rawCutoffAt(now.Add(RawRetentionLocked - window))
	end := now.UTC().Truncate(time.Hour)
	if q, ok := db.(rollupQuerier); ok {
		var next *time.Time
		var hasRollup bool
		err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM netflow_hourly_rollups), CASE WHEN EXISTS (SELECT 1 FROM netflow_hourly_rollups)
			THEN (SELECT max(bucket_hour) FROM netflow_hourly_rollups)
			ELSE (SELECT date_trunc('hour', min(captured_at) AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' + interval '1 hour'
				FROM netflow_samples)
			END`).Scan(&hasRollup, &next)
		if err == nil && next != nil {
			// Ulangi 1 jam terakhir (data telat), lalu jam baru saja.
			inc := next.Add(-time.Hour)
			if inc.After(start) {
				start = inc
			} else if !hasRollup && next.Before(start) {
				// Backfill pertama: mulai dari jam mentah tertua utuh.
				start = *next
			}
		}
	}
	if !start.Before(end) {
		return nil
	}
	if _, err := db.Exec(ctx, `DELETE FROM netflow_hourly_rollups
		WHERE bucket_hour >= $1 AND bucket_hour < $2`, start, end); err != nil {
		return fmt.Errorf("bersihkan jendela rollup NetFlow: %w", err)
	}
	_, err := db.Exec(ctx, `INSERT INTO netflow_hourly_rollups
		(bucket_hour, router_id, customer_id, router_key, customer_key, direction,
		 src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, flows)
		SELECT date_trunc('hour', captured_at AT TIME ZONE 'UTC') AT TIME ZONE 'UTC',
			router_id, customer_id,
			COALESCE(router_id::text, ''), COALESCE(customer_id::text, ''),
			COALESCE(direction, ''), src_ip, dst_ip, src_port, dst_port, protocol,
			SUM(bytes)::bigint, SUM(packets)::bigint, SUM(flows)::bigint
		FROM netflow_samples
		WHERE captured_at >= $1 AND captured_at < $2
		GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11
		ON CONFLICT (bucket_hour, router_key, customer_key, direction, src_ip, dst_ip, src_port, dst_port, protocol)
		DO UPDATE SET router_id = EXCLUDED.router_id, customer_id = EXCLUDED.customer_id,
			bytes = EXCLUDED.bytes, packets = EXCLUDED.packets, flows = EXCLUDED.flows`,
		start, end)
	if err != nil {
		return fmt.Errorf("isi rollup NetFlow: %w", err)
	}
	return nil
}

// purgeRollups menghapus agregat per jam lebih lama dari 8 hari.
func purgeRollups(ctx context.Context, db Execer, now time.Time) error {
	_, err := db.Exec(ctx, `DELETE FROM netflow_hourly_rollups WHERE bucket_hour < $1`,
		now.Add(-RollupRetention))
	return err
}
