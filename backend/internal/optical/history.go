// Package optical adalah Riwayat Redaman FTTH tahap 1: collector
// snapshot Rx/Tx ONU tiap 5 menit, rollup per jam/per hari, retensi,
// dan query halaman — semuanya backend Go. Frontend Next hanya
// tampilan dan membaca GET /api/v1/optical/history.
//
// Sumber snapshot adalah pembacaan OLT existing di olt_onus (dipoll
// collector OLT tiap 30 detik, satu baris terakhir per ONU). Collector
// ini TIDAK memoll OLT sendiri: ia menyalin baris segar (<10 menit)
// ke onu_optical_history, jadi beban tambahan hanya satu INSERT..SELECT
// kecil tiap 5 menit (80 ONU = ±23 ribu baris/hari mentah).
//
// Retensi: mentah 5 menit 7 hari, rollup per jam 90 hari, rollup per
// hari 1 tahun. Satu penulis: advisory lock transaksi PostgreSQL
// memastikan hanya satu proses backend yang menulis snapshot/rollup
// dalam satu database; BACKUP standby (aplikasi tidak jalan) tidak
// menulis apa pun.
package optical

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// SnapshotEvery adalah jarak snapshot Rx/Tx.
	SnapshotEvery = 5 * time.Minute
	// freshWindow: baris olt_onus lebih tua dari ini tidak disalin,
	// supaya OLT mati tampil sebagai celah jujur, bukan data basi
	// yang diulang-ulang.
	freshWindow = 10 * time.Minute
	// Ambang redaman halaman (sama contoh ACC pengguna).
	WeakDbm     = -26.0
	CriticalDbm = -30.0
	// WorseningDb adalah penurunan Rx 7 hari yang dihitung memburuk.
	WorseningDb = 1.5
)

// schemaSQL idempoten: migrasi drizzle 0062 membuat tabel yang sama,
// jadi urutan deploy backend/app mana pun aman.
var schemaSQL = []string{
	`CREATE TABLE IF NOT EXISTS onu_optical_history (
		onu_id uuid NOT NULL REFERENCES olt_onus(id) ON DELETE CASCADE,
		customer_id uuid,
		pon_index integer NOT NULL,
		rx_power numeric(6,2) NOT NULL,
		tx_power numeric(6,2),
		status text NOT NULL DEFAULT 'online',
		captured_at timestamp with time zone NOT NULL,
		PRIMARY KEY (onu_id, captured_at)
	)`,
	`CREATE INDEX IF NOT EXISTS onu_optical_history_captured_idx
		ON onu_optical_history (captured_at)`,
	`CREATE INDEX IF NOT EXISTS onu_optical_history_customer_idx
		ON onu_optical_history (customer_id, captured_at)`,
	`CREATE TABLE IF NOT EXISTS onu_optical_hourly (
		onu_id uuid NOT NULL REFERENCES olt_onus(id) ON DELETE CASCADE,
		bucket_hour timestamp with time zone NOT NULL,
		customer_id uuid,
		pon_index integer NOT NULL,
		rx_avg numeric(6,2) NOT NULL,
		rx_min numeric(6,2) NOT NULL,
		rx_max numeric(6,2) NOT NULL,
		tx_avg numeric(6,2),
		samples integer NOT NULL,
		PRIMARY KEY (onu_id, bucket_hour)
	)`,
	`CREATE INDEX IF NOT EXISTS onu_optical_hourly_bucket_idx
		ON onu_optical_hourly (bucket_hour)`,
	// Kesehatan Optik OLT (ACC Revisi B 28 Des 2026): kolom laser
	// di olt_onus + riwayat; idempoten, migrasi drizzle 0064 sama.
	`ALTER TABLE olt_onus ADD COLUMN IF NOT EXISTS laser_temp_c numeric(5,1)`,
	`ALTER TABLE olt_onus ADD COLUMN IF NOT EXISTS laser_voltage_v numeric(4,2)`,
	`ALTER TABLE olt_onus ADD COLUMN IF NOT EXISTS laser_current_ma numeric(6,1)`,
	`ALTER TABLE onu_optical_history ADD COLUMN IF NOT EXISTS laser_temp_c numeric(5,1)`,
	`ALTER TABLE onu_optical_history ADD COLUMN IF NOT EXISTS laser_voltage_v numeric(4,2)`,
	`ALTER TABLE onu_optical_history ADD COLUMN IF NOT EXISTS laser_current_ma numeric(6,1)`,
	`ALTER TABLE onu_optical_hourly ADD COLUMN IF NOT EXISTS temp_avg numeric(5,1)`,
	`ALTER TABLE onu_optical_hourly ADD COLUMN IF NOT EXISTS temp_max numeric(5,1)`,
	`ALTER TABLE onu_optical_hourly ADD COLUMN IF NOT EXISTS voltage_avg numeric(4,2)`,
	`ALTER TABLE onu_optical_hourly ADD COLUMN IF NOT EXISTS current_avg numeric(6,1)`,
	`ALTER TABLE onu_optical_hourly ADD COLUMN IF NOT EXISTS current_max numeric(6,1)`,
	`CREATE TABLE IF NOT EXISTS onu_optical_daily (
		onu_id uuid NOT NULL REFERENCES olt_onus(id) ON DELETE CASCADE,
		bucket_day date NOT NULL,
		customer_id uuid,
		pon_index integer NOT NULL,
		rx_avg numeric(6,2) NOT NULL,
		rx_min numeric(6,2) NOT NULL,
		rx_max numeric(6,2) NOT NULL,
		tx_avg numeric(6,2),
		samples integer NOT NULL,
		PRIMARY KEY (onu_id, bucket_day)
	)`,
}

// Store membaca/menulis riwayat redaman dari pool yang sama dengan
// backend lain.
type Store struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	now    func() time.Time
}

func NewStore(pool *pgxpool.Pool, logger *slog.Logger) *Store {
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{pool: pool, logger: logger, now: time.Now}
}

// EnsureSchema membuat tabel riwayat bila belum ada.
func (s *Store) EnsureSchema(ctx context.Context) error {
	for _, q := range schemaSQL {
		if _, err := s.pool.Exec(ctx, q); err != nil {
			return fmt.Errorf("optical schema: %w", err)
		}
	}
	return nil
}

// snapshotSQL menyalin baris olt_onus segar ke riwayat pada bucket
// 5 menit berjalan. PK (onu_id, captured_at) + DO NOTHING membuat
// putaran ganda/restart tidak menggandakan baris.
const snapshotSQL = `
INSERT INTO onu_optical_history (onu_id, customer_id, pon_index, rx_power, tx_power, status, captured_at, laser_temp_c, laser_voltage_v, laser_current_ma)
SELECT o.id, o.customer_id, o.pon_index, o.rx_power, o.tx_power, o.status,
       date_bin('5 minutes', $1::timestamptz, timestamptz 'epoch'),
       o.laser_temp_c, o.laser_voltage_v, o.laser_current_ma
FROM olt_onus o
WHERE o.rx_power IS NOT NULL
  AND o.captured_at > $1::timestamptz - $2::interval
ON CONFLICT (onu_id, captured_at) DO NOTHING`

// rollupHourlySQL mengagregat jam-jam yang sudah selesai (2 hari
// terakhir cukup: mentah hanya 7 hari dan putaran jalan tiap 5 menit,
// jadi jam yang terlewat karena backend mati sebentar tetap terisi).
const rollupHourlySQL = `
INSERT INTO onu_optical_hourly (onu_id, bucket_hour, customer_id, pon_index, rx_avg, rx_min, rx_max, tx_avg, samples, temp_avg, temp_max, voltage_avg, current_avg, current_max)
SELECT onu_id, date_trunc('hour', captured_at),
       (array_agg(customer_id ORDER BY captured_at DESC))[1],
       (array_agg(pon_index ORDER BY captured_at DESC))[1],
       round(avg(rx_power), 2), min(rx_power), max(rx_power),
       round(avg(tx_power), 2), count(*),
       round(avg(laser_temp_c), 1), max(laser_temp_c),
       round(avg(laser_voltage_v), 2),
       round(avg(laser_current_ma), 1), max(laser_current_ma)
FROM onu_optical_history
WHERE captured_at >= date_trunc('hour', $1::timestamptz) - interval '2 days'
  AND captured_at < date_trunc('hour', $1::timestamptz)
GROUP BY onu_id, date_trunc('hour', captured_at)
ON CONFLICT (onu_id, bucket_hour) DO UPDATE SET
  customer_id = EXCLUDED.customer_id, pon_index = EXCLUDED.pon_index,
  rx_avg = EXCLUDED.rx_avg, rx_min = EXCLUDED.rx_min, rx_max = EXCLUDED.rx_max,
  tx_avg = EXCLUDED.tx_avg, samples = EXCLUDED.samples,
  temp_avg = EXCLUDED.temp_avg, temp_max = EXCLUDED.temp_max,
  voltage_avg = EXCLUDED.voltage_avg,
  current_avg = EXCLUDED.current_avg, current_max = EXCLUDED.current_max`

// rollupDailySQL mengagregat hari yang sudah selesai dari rollup jam
// (zona Asia/Jakarta, sama dengan hari operasional pengguna).
const rollupDailySQL = `
INSERT INTO onu_optical_daily (onu_id, bucket_day, customer_id, pon_index, rx_avg, rx_min, rx_max, tx_avg, samples)
SELECT onu_id, (bucket_hour AT TIME ZONE 'Asia/Jakarta')::date,
       (array_agg(customer_id ORDER BY bucket_hour DESC))[1],
       (array_agg(pon_index ORDER BY bucket_hour DESC))[1],
       round(sum(rx_avg * samples) / sum(samples), 2), min(rx_min), max(rx_max),
       round(sum(tx_avg * samples) / NULLIF(sum(samples) FILTER (WHERE tx_avg IS NOT NULL), 0), 2),
       sum(samples)
FROM onu_optical_hourly
WHERE bucket_hour >= $1::timestamptz - interval '4 days'
  AND (bucket_hour AT TIME ZONE 'Asia/Jakarta')::date
      < ($1::timestamptz AT TIME ZONE 'Asia/Jakarta')::date
GROUP BY onu_id, (bucket_hour AT TIME ZONE 'Asia/Jakarta')::date
ON CONFLICT (onu_id, bucket_day) DO UPDATE SET
  customer_id = EXCLUDED.customer_id, pon_index = EXCLUDED.pon_index,
  rx_avg = EXCLUDED.rx_avg, rx_min = EXCLUDED.rx_min, rx_max = EXCLUDED.rx_max,
  tx_avg = EXCLUDED.tx_avg, samples = EXCLUDED.samples`

var retentionSQL = []string{
	`DELETE FROM onu_optical_history WHERE captured_at < $1::timestamptz - interval '7 days'`,
	`DELETE FROM onu_optical_hourly WHERE bucket_hour < $1::timestamptz - interval '90 days'`,
	`DELETE FROM onu_optical_daily WHERE bucket_day < ($1::timestamptz AT TIME ZONE 'Asia/Jakarta')::date - 365`,
}

// CycleResult adalah hasil satu putaran collector (untuk log/tes).
type CycleResult struct {
	Skipped  bool // penulis lain memegang advisory lock
	Snapshot int64
}

// RunCycle menjalankan satu putaran: snapshot + rollup + retensi,
// dalam satu transaksi berkunci advisory (satu penulis per database).
func (s *Store) RunCycle(ctx context.Context) (CycleResult, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return CycleResult{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CycleResult{}, err
	}
	defer tx.Rollback(ctx)
	var locked bool
	if err := tx.QueryRow(ctx,
		`SELECT pg_try_advisory_xact_lock(hashtext('onu_optical_history_collector'))`,
	).Scan(&locked); err != nil {
		return CycleResult{}, err
	}
	if !locked {
		return CycleResult{Skipped: true}, nil
	}
	now := s.now().UTC()
	tag, err := tx.Exec(ctx, snapshotSQL, now, freshWindow.String())
	if err != nil {
		return CycleResult{}, fmt.Errorf("snapshot redaman: %w", err)
	}
	for _, q := range []string{rollupHourlySQL, rollupDailySQL} {
		if _, err := tx.Exec(ctx, q, now); err != nil {
			return CycleResult{}, fmt.Errorf("rollup redaman: %w", err)
		}
	}
	for _, q := range retentionSQL {
		if _, err := tx.Exec(ctx, q, now); err != nil {
			return CycleResult{}, fmt.Errorf("retensi redaman: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return CycleResult{}, err
	}
	return CycleResult{Snapshot: tag.RowsAffected()}, nil
}

// Run menjalankan collector sampai ctx selesai: putaran pertama
// segera (snapshot pertama terbukti sesudah deploy, tidak menunggu
// 5 menit), lalu tiap 5 menit. Kegagalan satu putaran dicatat dan
// dicoba lagi putaran berikut; tidak pernah menjatuhkan backend.
func (s *Store) Run(ctx context.Context) {
	for {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		res, err := s.RunCycle(cctx)
		cancel()
		switch {
		case err != nil && ctx.Err() == nil:
			s.logger.Warn("collector riwayat redaman gagal, coba lagi 5 menit", "error", err)
		case res.Skipped:
			s.logger.Debug("collector riwayat redaman dilewati: penulis lain aktif")
		default:
			s.logger.Info("snapshot riwayat redaman tersimpan", "baris_baru", res.Snapshot)
		}
		t := time.NewTimer(SnapshotEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
