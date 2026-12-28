package sla

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Store membaca bahan SLA dari PostgreSQL yang sama dengan backend
// Go existing. Tanpa collector/tabel baru: agregat query terindeks
// (customer_connection_events_time_idx) + cache 5 menit per rentang.
type Store struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	now    func() time.Time

	mu    sync.Mutex
	cache map[int]cacheEntry
}

type cacheEntry struct {
	at   time.Time
	page *Page
}

func NewStore(pool *pgxpool.Pool, logger *slog.Logger) *Store {
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{pool: pool, logger: logger, now: time.Now, cache: map[int]cacheEntry{}}
}

var wib = time.FixedZone("WIB", 7*3600)

// RangeFrom: days 0 = hari ini sejak 00.00 WIB; 7/30 = N hari
// terakhir dari sekarang. Nilai lain dipaksa 30 (tab contoh).
func RangeFrom(now time.Time, days int) (time.Time, int) {
	switch days {
	case 0:
		n := now.In(wib)
		return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, wib), 0
	case 7:
		return now.AddDate(0, 0, -7), 7
	default:
		return now.AddDate(0, 0, -30), 30
	}
}

const customersSQL = `
SELECT c.id::text, c.name, c.is_online,
       (c.billing_status = 'isolir' OR COALESCE(c.isolir_router, false)) AS isolir,
       o.pon_index
FROM customers c
LEFT JOIN olt_onus o ON o.customer_id = c.id`

// Event dalam rentang + event terakhir sebelum rentang per pelanggan
// (penentu keadaan di awal jendela).
const eventsSQL = `
SELECT customer_id::text, kind, occurred_at
FROM customer_connection_events
WHERE occurred_at >= $1 AND occurred_at <= $2
UNION ALL
SELECT customer_id::text, kind, occurred_at FROM (
  SELECT DISTINCT ON (customer_id) customer_id, kind, occurred_at
  FROM customer_connection_events
  WHERE occurred_at < $1
  ORDER BY customer_id, occurred_at DESC, id DESC
) last_before`

const coverageSQL = `SELECT min(occurred_at) FROM customer_connection_events`

// Hari kedipan pencatatan terakhir (event/hari > ChurnDayEvents,
// hari WIB) dalam 60 hari; andal mulai hari berikutnya 00.00 WIB.
const reliableSQL = `
SELECT max(day) + interval '1 day' FROM (
  SELECT date_trunc('day', occurred_at AT TIME ZONE 'Asia/Jakarta') AS day
  FROM customer_connection_events
  WHERE occurred_at > now() - interval '60 days'
  GROUP BY 1
  HAVING count(*) > $1
) churn`

const alertsSQL = `
SELECT count(*) FILTER (WHERE a.started_at >= $1 AND a.started_at <= $2),
       count(*) FILTER (WHERE a.status = 'active' AND a.ended_at IS NULL)
FROM alerts a
JOIN customers c ON c.id = a.customer_id
WHERE a.type = 'offline'
  AND c.billing_status <> 'isolir'
  AND NOT COALESCE(c.isolir_router, false)`

// PageData melayani GET /api/v1/sla?days=0|7|30.
func (s *Store) PageData(ctx context.Context, days int) (*Page, error) {
	now := s.now().UTC()
	from, days := RangeFrom(now, days)

	s.mu.Lock()
	if e, ok := s.cache[days]; ok && now.Sub(e.at) < CacheTTL {
		s.mu.Unlock()
		return e.page, nil
	}
	s.mu.Unlock()

	in := Input{Now: now, From: from, Days: days}

	rows, err := s.pool.Query(ctx, customersSQL)
	if err != nil {
		return nil, fmt.Errorf("sla customers: %w", err)
	}
	for rows.Next() {
		var c Customer
		if err := rows.Scan(&c.ID, &c.Name, &c.Online, &c.Isolir, &c.Pon); err != nil {
			rows.Close()
			return nil, fmt.Errorf("sla customers scan: %w", err)
		}
		in.Customers = append(in.Customers, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sla customers: %w", err)
	}

	erows, err := s.pool.Query(ctx, eventsSQL, from, now)
	if err != nil {
		return nil, fmt.Errorf("sla events: %w", err)
	}
	for erows.Next() {
		var e Event
		if err := erows.Scan(&e.CustomerID, &e.Kind, &e.At); err != nil {
			erows.Close()
			return nil, fmt.Errorf("sla events scan: %w", err)
		}
		in.Events = append(in.Events, e)
	}
	erows.Close()
	if err := erows.Err(); err != nil {
		return nil, fmt.Errorf("sla events: %w", err)
	}

	var coverage *time.Time
	if err := s.pool.QueryRow(ctx, coverageSQL).Scan(&coverage); err != nil {
		return nil, fmt.Errorf("sla coverage: %w", err)
	}
	in.CoverageFrom = coverage

	var reliable *time.Time
	if err := s.pool.QueryRow(ctx, reliableSQL, ChurnDayEvents).Scan(&reliable); err != nil {
		s.logger.Warn("sla: cek hari kedipan pencatatan gagal", "error", err)
	} else if reliable != nil {
		// day adalah timestamp lokal WIB tanpa zona; tafsirkan WIB.
		r := time.Date(reliable.Year(), reliable.Month(), reliable.Day(),
			0, 0, 0, 0, wib).UTC()
		in.ReliableFrom = &r
	}

	// Alert pembanding memakai jendela efektif yang sama dengan
	// SLA (sesudah hari kedipan pencatatan), bukan rentang mentah.
	alertFrom := from
	if in.ReliableFrom != nil && in.ReliableFrom.After(alertFrom) {
		alertFrom = *in.ReliableFrom
	}
	if err := s.pool.QueryRow(ctx, alertsSQL, alertFrom, now).
		Scan(&in.AlertOffline, &in.AlertOfflineActive); err != nil {
		// Alerts hanya pembanding; kegagalannya tidak boleh
		// menjatuhkan halaman SLA dari event koneksi.
		s.logger.Warn("sla: hitung alert offline gagal", "error", err)
	}

	page := Compute(in)
	s.mu.Lock()
	s.cache[days] = cacheEntry{at: now, page: page}
	s.mu.Unlock()
	return page, nil
}
