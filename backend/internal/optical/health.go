package optical

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Kesehatan Optik OLT (ACC Revisi B pengguna 28 Des 2026): suhu,
// tegangan, dan arus bias laser ONU dari "show optical-diag" HSGQ,
// disimpan collector OLT ke olt_onus dan disalin snapshot 5 menit
// yang sama dengan Riwayat Redaman. Satu sumber data Go untuk dua
// tampilan: halaman Kesehatan Optik dan bagian Kesehatan Optik di
// detail setiap pelanggan (parameter customer).
//
// FEC/BIP, jarak ONU, dan rogue ONU belum terbukti perintahnya di
// HSGQ-XE08ID ini; dying gasp parser syslog ada tetapi kiriman live
// belum terbukti. Keempatnya tampil sebagai status belum terbukti,
// tidak pernah angka karangan. Ambang suhu/arus belum ada dasar
// datasheet, jadi status hanya dari Rx existing (lemah/kritis).

// HealthQuery adalah parameter GET /api/v1/optical/health.
type HealthQuery struct {
	Pon      int    // 0 = semua PON
	Search   string // potongan nama pelanggan (maks 64 huruf)
	Days     int    // rentang tren terpilih: 1, 7, 30
	Onu      string // uuid ONU terpilih (pop-up); kosong = terburuk
	Customer string // uuid pelanggan (detail pelanggan); menang atas Onu
}

type HealthKPI struct {
	Readable   int      `json:"readable"` // ONU dengan bacaan optik segar
	Total      int      `json:"total"`
	MaxTempC   *float64 `json:"maxTempC"`
	MaxCurrent *float64 `json:"maxCurrentMa"`
	Critical   int      `json:"critical"` // Rx <= -30 dBm
	Weak       int      `json:"weak"`     // Rx <= -26 dBm
}

type HealthRow struct {
	OnuID        string   `json:"onuId"`
	CustomerID   *string  `json:"customerId"`
	CustomerName string   `json:"customerName"`
	Pon          int      `json:"pon"`
	OnuIndex     int      `json:"onuIndex"`
	Rx           *float64 `json:"rx"`
	Tx           *float64 `json:"tx"`
	Attenuation  *float64 `json:"attenuation"`
	TempC        *float64 `json:"tempC"`
	VoltageV     *float64 `json:"voltageV"`
	CurrentMa    *float64 `json:"currentMa"`
	Status       string   `json:"status"` // online/offline/los dari OLT
	Level        string   `json:"level"`  // sehat/pantau/perlu-cek/belum-terbaca
	Fresh        bool     `json:"fresh"`
	CapturedAt   int64    `json:"capturedAt"`
}

type HealthTrendPoint struct {
	At        int64    `json:"at"`
	Rx        *float64 `json:"rx"`
	TempC     *float64 `json:"tempC"`
	CurrentMa *float64 `json:"currentMa"`
}

// ProofStatus adalah status bukti sumber yang belum terbukti.
type ProofStatus struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Status string `json:"status"` // belum-terbukti / live-belum-terbukti
	Note   string `json:"note"`
}

var proofStatuses = []ProofStatus{
	{"fec-bip", "FEC / BIP error", "belum-terbukti", "Belum ada bukti perintah HSGQ-XE08ID untuk nilai ini"},
	{"jarak-rogue", "Jarak ONU · rogue ONU", "belum-terbukti", "Belum ada bukti perintah HSGQ-XE08ID untuk nilai ini"},
	{"dying-gasp", "Dying gasp", "live-belum-terbukti", "Parser syslog Go ada, kiriman asli OLT belum terbukti"},
}

// HealthPage adalah isi GET /api/v1/optical/health.
type HealthPage struct {
	GeneratedAt int64              `json:"generatedAt"`
	PonList     []int              `json:"ponList"`
	KPI         HealthKPI          `json:"kpi"`
	Rows        []HealthRow        `json:"rows"`
	Selected    *HealthRow         `json:"selected"`
	Trend       []HealthTrendPoint `json:"trend"`
	TrendDays   int                `json:"trendDays"`
	Proof       []ProofStatus      `json:"proof"`
	Source      string             `json:"source"`
}

// healthRowsSQL: semua ONU (terbaca atau belum), nama pelanggan
// utama. Pencarian terparameter ILIKE dengan escape; batas 200 baris
// aman untuk 84 ONU dan tetap terbatas bila jaringan membesar.
const healthRowsSQL = `
SELECT o.id::text, o.customer_id::text,
       COALESCE(NULLIF(c.name, ''), NULLIF(o.description, ''),
                'ONU PON' || o.pon_index || ' #' || o.onu_index),
       o.pon_index, o.onu_index,
       o.rx_power::float8, o.tx_power::float8, o.attenuation::float8,
       o.laser_temp_c::float8, o.laser_voltage_v::float8,
       o.laser_current_ma::float8, o.status,
       o.captured_at > $1::timestamptz - interval '10 minutes',
       extract(epoch FROM o.captured_at)::bigint
FROM olt_onus o
LEFT JOIN customers c ON c.id = o.customer_id
WHERE ($2 = 0 OR o.pon_index = $2)
  AND ($3 = '' OR COALESCE(c.name, o.description, '') ILIKE $3 ESCAPE '\')
LIMIT 200`

const healthTrendRawSQL = `
SELECT extract(epoch FROM captured_at)::bigint, rx_power::float8,
       laser_temp_c::float8, laser_current_ma::float8
FROM onu_optical_history
WHERE onu_id = $1::uuid AND captured_at > $2::timestamptz - make_interval(days => $3)
ORDER BY captured_at`

const healthTrendHourlySQL = `
SELECT extract(epoch FROM bucket_hour)::bigint, rx_avg::float8,
       temp_avg::float8, current_avg::float8
FROM onu_optical_hourly
WHERE onu_id = $1::uuid AND bucket_hour > $2::timestamptz - make_interval(days => $3)
ORDER BY bucket_hour`

func healthLevel(rx *float64, fresh bool) string {
	if rx == nil || !fresh {
		return "belum-terbaca"
	}
	switch {
	case *rx <= CriticalDbm:
		return "perlu-cek"
	case *rx <= WeakDbm:
		return "pantau"
	default:
		return "sehat"
	}
}

// sortHealthWorst: Rx terlemah dulu; belum terbaca paling bawah;
// seri dipecah suhu tertinggi (laser paling panas lebih dulu dicek).
func sortHealthWorst(rows []HealthRow) {
	rank := func(r HealthRow) int {
		switch r.Level {
		case "perlu-cek":
			return 0
		case "pantau":
			return 1
		case "sehat":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if a.Rx != nil && b.Rx != nil && *a.Rx != *b.Rx {
			return *a.Rx < *b.Rx
		}
		if a.TempC != nil && b.TempC != nil && *a.TempC != *b.TempC {
			return *a.TempC > *b.TempC
		}
		return a.CustomerName < b.CustomerName
	})
}

func escapeLike(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		return ""
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

func normalizeHealthDays(d int) int {
	switch d {
	case 1, 7, 30:
		return d
	default:
		return 7
	}
}

// HealthData mengambil isi halaman Kesehatan Optik / detail
// pelanggan dalam query kecil terindeks, tanpa fan-out.
func (s *Store) HealthData(ctx context.Context, q HealthQuery) (*HealthPage, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	days := normalizeHealthDays(q.Days)
	page := &HealthPage{
		GeneratedAt: now.Unix(),
		PonList:     []int{},
		Rows:        []HealthRow{},
		Trend:       []HealthTrendPoint{},
		TrendDays:   days,
		Proof:       proofStatuses,
		Source:      "show optical-diag HSGQ-XE08ID · snapshot Go 5 menit",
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

	// Detail pelanggan: saringan PON/cari tidak berlaku, yang dicari
	// ONU milik pelanggan itu saja.
	search := escapeLike(q.Search)
	pon := q.Pon
	if q.Customer != "" {
		pon, search = 0, ""
	}
	rows, err = s.pool.Query(ctx, healthRowsSQL, now, pon, search)
	if err != nil {
		return nil, fmt.Errorf("kesehatan optik ONU: %w", err)
	}
	var all []HealthRow
	for rows.Next() {
		var r HealthRow
		if err := rows.Scan(&r.OnuID, &r.CustomerID, &r.CustomerName,
			&r.Pon, &r.OnuIndex, &r.Rx, &r.Tx, &r.Attenuation,
			&r.TempC, &r.VoltageV, &r.CurrentMa, &r.Status,
			&r.Fresh, &r.CapturedAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.Level = healthLevel(r.Rx, r.Fresh)
		all = append(all, r)
		page.KPI.Total++
		if r.Rx != nil && r.Fresh {
			page.KPI.Readable++
		}
		if r.Level == "perlu-cek" {
			page.KPI.Critical++
		}
		if r.Level == "pantau" || r.Level == "perlu-cek" {
			page.KPI.Weak++
		}
		if r.TempC != nil && (page.KPI.MaxTempC == nil || *r.TempC > *page.KPI.MaxTempC) {
			v := *r.TempC
			page.KPI.MaxTempC = &v
		}
		if r.CurrentMa != nil && (page.KPI.MaxCurrent == nil || *r.CurrentMa > *page.KPI.MaxCurrent) {
			v := *r.CurrentMa
			page.KPI.MaxCurrent = &v
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sortHealthWorst(all)
	if q.Customer != "" {
		// Detail pelanggan hanya baris pelanggan itu (0 atau 1 ONU).
		filtered := all[:0]
		for _, r := range all {
			if r.CustomerID != nil && *r.CustomerID == q.Customer {
				filtered = append(filtered, r)
			}
		}
		all = filtered
	}
	page.Rows = all

	var selected *HealthRow
	for i := range all {
		if q.Customer != "" || (q.Onu != "" && all[i].OnuID == q.Onu) {
			selected = &all[i]
			break
		}
	}
	if selected == nil && len(all) > 0 && q.Customer == "" {
		selected = &all[0]
	}
	page.Selected = selected

	if selected != nil {
		trendSQL := healthTrendRawSQL
		if days > 7 {
			trendSQL = healthTrendHourlySQL
		}
		trows, err := s.pool.Query(ctx, trendSQL, selected.OnuID, now, days)
		if err != nil {
			return nil, fmt.Errorf("tren kesehatan optik: %w", err)
		}
		for trows.Next() {
			var p HealthTrendPoint
			if err := trows.Scan(&p.At, &p.Rx, &p.TempC, &p.CurrentMa); err != nil {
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
	return page, nil
}
