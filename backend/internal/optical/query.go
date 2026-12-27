package optical

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Query adalah parameter halaman Riwayat Redaman.
type Query struct {
	Pon  int    // 0 = semua PON
	Onu  string // uuid ONU terpilih; kosong = paling memburuk/terlemah
	Days int    // rentang tren: 1, 7, 30, 90
}

type KPI struct {
	AvgRx             *float64 `json:"avgRx"`
	AvgDeltaYesterday *float64 `json:"avgDeltaYesterday"`
	Weak              int      `json:"weak"`
	Critical          int      `json:"critical"`
	Worsening         int      `json:"worsening"`
	Total             int      `json:"total"`
	Fresh             int      `json:"fresh"`
}

type Row struct {
	OnuID        string   `json:"onuId"`
	CustomerName string   `json:"customerName"`
	Pon          int      `json:"pon"`
	Rx           float64  `json:"rx"`
	Tx           *float64 `json:"tx"`
	Status       string   `json:"status"`
	Delta7d      *float64 `json:"delta7d"`
}

type TrendPoint struct {
	At int64    `json:"at"` // unix detik
	Rx float64  `json:"rx"`
	Tx *float64 `json:"tx"`
}

type SnapshotInfo struct {
	LatestAt        *int64 `json:"latestAt"`
	Count24h        int64  `json:"count24h"`
	IntervalMinutes int    `json:"intervalMinutes"`
}

// Page adalah isi GET /api/v1/optical/history.
type Page struct {
	GeneratedAt int64        `json:"generatedAt"`
	PonList     []int        `json:"ponList"`
	KPI         KPI          `json:"kpi"`
	Worst       []Row        `json:"worst"`
	Selected    *Row         `json:"selected"`
	Trend       []TrendPoint `json:"trend"`
	TrendDays   int          `json:"trendDays"`
	Snapshot    SnapshotInfo `json:"snapshot"`
}

// currentSQL: keadaan ONU sekarang (nama pelanggan, bukan ID saja)
// + Rx terdekat 7 hari lalu dari riwayat untuk delta memburuk.
// Delta hanya diisi bila ada titik 6–8 hari lalu; sebelum riwayat
// terkumpul delta null (tampil —), tidak dikarang.
const currentSQL = `
SELECT o.id::text,
       COALESCE(NULLIF(c.name, ''), NULLIF(o.description, ''),
                'ONU PON' || o.pon_index || ' #' || o.onu_index),
       o.pon_index, o.rx_power::float8, o.tx_power::float8, o.status,
       o.captured_at > $1::timestamptz - interval '10 minutes',
       (SELECT h.rx_power::float8 FROM onu_optical_history h
         WHERE h.onu_id = o.id
           AND h.captured_at BETWEEN $1::timestamptz - interval '8 days'
                                 AND $1::timestamptz - interval '6 days'
         ORDER BY abs(extract(epoch FROM h.captured_at - ($1::timestamptz - interval '7 days')))
         LIMIT 1)
FROM olt_onus o
LEFT JOIN customers c ON c.id = o.customer_id
WHERE o.rx_power IS NOT NULL
  AND ($2 = 0 OR o.pon_index = $2)`

const ponListSQL = `SELECT DISTINCT pon_index FROM olt_onus ORDER BY pon_index`

const avgYesterdaySQL = `
SELECT avg(rx_power)::float8 FROM onu_optical_history
WHERE captured_at BETWEEN $1::timestamptz - interval '25 hours'
                      AND $1::timestamptz - interval '23 hours'
  AND ($2 = 0 OR pon_index = $2)`

const snapshotInfoSQL = `
SELECT max(captured_at),
       count(*) FILTER (WHERE captured_at > $1::timestamptz - interval '24 hours')
FROM onu_optical_history`

// trendRawSQL untuk rentang ≤7 hari (mentah 5 menit), trendHourlySQL
// untuk rentang lebih panjang (rollup per jam).
const trendRawSQL = `
SELECT extract(epoch FROM captured_at)::bigint, rx_power::float8, tx_power::float8
FROM onu_optical_history
WHERE onu_id = $1::uuid AND captured_at > $2::timestamptz - make_interval(days => $3)
ORDER BY captured_at`

const trendHourlySQL = `
SELECT extract(epoch FROM bucket_hour)::bigint, rx_avg::float8, tx_avg::float8
FROM onu_optical_hourly
WHERE onu_id = $1::uuid AND bucket_hour > $2::timestamptz - make_interval(days => $3)
ORDER BY bucket_hour`

func normalizeDays(d int) int {
	switch d {
	case 1, 7, 30, 90:
		return d
	default:
		return 7
	}
}

// sortWorst: paling memburuk dulu (delta paling negatif), yang belum
// punya delta sesudahnya urut Rx terlemah.
func sortWorst(rows []Row) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch {
		case a.Delta7d != nil && b.Delta7d != nil:
			if *a.Delta7d != *b.Delta7d {
				return *a.Delta7d < *b.Delta7d
			}
			return a.Rx < b.Rx
		case a.Delta7d != nil:
			return true
		case b.Delta7d != nil:
			return false
		default:
			return a.Rx < b.Rx
		}
	})
}

// PageData mengambil seluruh isi halaman dalam beberapa query kecil
// terindeks (tanpa fan-out per pelanggan).
func (s *Store) PageData(ctx context.Context, q Query) (*Page, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	days := normalizeDays(q.Days)
	page := &Page{
		GeneratedAt: now.Unix(),
		PonList:     []int{},
		Worst:       []Row{},
		Trend:       []TrendPoint{},
		TrendDays:   days,
		Snapshot:    SnapshotInfo{IntervalMinutes: int(SnapshotEvery / time.Minute)},
	}

	rows, err := s.pool.Query(ctx, ponListSQL)
	if err != nil {
		return nil, fmt.Errorf("daftar PON: %w", err)
	}
	for rows.Next() {
		var pon int
		if err := rows.Scan(&pon); err != nil {
			rows.Close()
			return nil, err
		}
		page.PonList = append(page.PonList, pon)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, currentSQL, now, q.Pon)
	if err != nil {
		return nil, fmt.Errorf("keadaan ONU: %w", err)
	}
	var all []Row
	var sumRx float64
	for rows.Next() {
		var r Row
		var fresh bool
		var rx7 *float64
		if err := rows.Scan(&r.OnuID, &r.CustomerName, &r.Pon, &r.Rx, &r.Tx,
			&r.Status, &fresh, &rx7); err != nil {
			rows.Close()
			return nil, err
		}
		if rx7 != nil {
			d := round2(r.Rx - *rx7)
			r.Delta7d = &d
		}
		all = append(all, r)
		sumRx += r.Rx
		page.KPI.Total++
		if fresh {
			page.KPI.Fresh++
		}
		if r.Rx <= WeakDbm {
			page.KPI.Weak++
		}
		if r.Rx <= CriticalDbm {
			page.KPI.Critical++
		}
		if r.Delta7d != nil && *r.Delta7d <= -WorseningDb {
			page.KPI.Worsening++
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if page.KPI.Total > 0 {
		avg := round2(sumRx / float64(page.KPI.Total))
		page.KPI.AvgRx = &avg
		var avgY *float64
		if err := s.pool.QueryRow(ctx, avgYesterdaySQL, now, q.Pon).Scan(&avgY); err == nil && avgY != nil {
			d := round2(avg - *avgY)
			page.KPI.AvgDeltaYesterday = &d
		}
	}

	sortWorst(all)
	worst := all
	if len(worst) > 30 {
		worst = worst[:30]
	}
	page.Worst = worst

	// Terpilih: ONU diminta, atau baris pertama paling memburuk.
	var selected *Row
	for i := range all {
		if q.Onu != "" && all[i].OnuID == q.Onu {
			selected = &all[i]
			break
		}
	}
	if selected == nil && len(all) > 0 {
		selected = &all[0]
	}
	page.Selected = selected

	if selected != nil {
		trendSQL := trendRawSQL
		if days > 7 {
			trendSQL = trendHourlySQL
		}
		trows, err := s.pool.Query(ctx, trendSQL, selected.OnuID, now, days)
		if err != nil {
			return nil, fmt.Errorf("tren Rx: %w", err)
		}
		for trows.Next() {
			var p TrendPoint
			if err := trows.Scan(&p.At, &p.Rx, &p.Tx); err != nil {
				trows.Close()
				return nil, err
			}
			page.Trend = append(page.Trend, p)
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return nil, err
		}
	}

	var latest *time.Time
	if err := s.pool.QueryRow(ctx, snapshotInfoSQL, now).
		Scan(&latest, &page.Snapshot.Count24h); err != nil {
		return nil, fmt.Errorf("info snapshot: %w", err)
	}
	if latest != nil {
		v := latest.Unix()
		page.Snapshot.LatestAt = &v
	}
	return page, nil
}

func round2(v float64) float64 {
	return float64(int64(v*100+sign(v)*0.5)) / 100
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}
