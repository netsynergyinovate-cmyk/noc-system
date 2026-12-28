// Package sla adalah SLA & Riwayat Gangguan FTTH tahap 2 (contoh ACC
// pengguna 28 Des 2026): uptime %, gangguan asli, putus-nyambung
// (flap), MTTR, uptime per PON, dan pelanggan paling sering putus.
//
// Seluruh backend Go. Sumber data existing, tanpa collector baru:
//   - customer_connection_events (up/down per pelanggan; ditulis
//     backend Go, pelanggan isolir tidak dicatat saat isolir, plus
//     backfill alert "offline" lama source='alert'),
//   - alerts type='offline' sebagai pembanding jumlah kejadian,
//   - customers (nama pelanggan, status isolir sekarang) dan
//     olt_onus (pemetaan pelanggan -> PON).
//
// Definisi jujur yang dipakai halaman:
//   - Pelanggan yang SEKARANG isolir (billing_status='isolir' atau
//     isolir_router) dipisah dari SLA: tidak masuk penyebut uptime,
//     gangguan, flap, maupun MTTR. Riwayat interval isolir/cuti
//     masa lalu tidak tersimpan, jadi pemisahan memakai status
//     sekarang + event live yang memang tidak ditulis saat isolir.
//   - Jendela efektif mulai dari max(awal rentang, event pertama
//     tercatat). Bila riwayat belum sepanjang rentang (mis. 30 hari
//     padahal event baru tercatat 12 hari), uptime dihitung dari
//     jendela efektif itu dan halamannya menyebut sejak kapan data
//     tercatat — tidak mengarang 100% untuk masa tanpa catatan.
//   - Gangguan asli = interval down yang digabung bila jeda pulih
//     <= 15 menit (aturan insiden existing), lalu dihitung bila
//     total down >= 5 menit atau putus >= 3x. Kedipan di bawah itu
//     tidak dihitung kejadian, tetapi detik down-nya tetap masuk
//     uptime.
//   - MTTR = rata-rata lama gangguan asli yang sudah pulih, dari
//     down pertama sampai up terakhir insiden gabungan itu.
//     Gangguan yang masih berlangsung tidak masuk MTTR.
//   - Flap = pelanggan dengan down >= 5x dalam rentang.
//   - Keandalan pencatatan: hari dengan event > 2000 (72 pelanggan,
//     hari gangguan massal nyata teramati < 1400) adalah kedipan
//     pencatatan writer, bukan putus nyata (teramati 1-12 Des 2026:
//     7-18 ribu event/hari, interval median 10 detik, jeda pulih
//     0 detik). Jendela efektif mulai sesudah hari kedipan terakhir
//     dan halaman menyebutnya jujur, tidak menampilkan putus
//     ribuan kali yang bohong.
package sla

import (
	"sort"
	"time"
)

const (
	// MergeGapSeconds: jeda pulih maksimum agar dua down dianggap
	// satu gangguan (sama aturan insiden existing).
	MergeGapSeconds = 15 * 60
	// MinDownSeconds: total down minimum gangguan asli.
	MinDownSeconds = 5 * 60
	// MinFlapsIncident: putus minimum agar insiden pendek tetap
	// dihitung gangguan asli.
	MinFlapsIncident = 3
	// FlapThreshold: down minimum pelanggan disebut flap.
	FlapThreshold = 5
	// ChurnDayEvents: event per hari di atas ini = kedipan
	// pencatatan, bukan gangguan nyata.
	ChurnDayEvents = 2000
	// CacheTTL: agregat SLA di-cache 5 menit (desain collector ACC).
	CacheTTL = 5 * time.Minute
)

// Customer adalah satu pelanggan untuk hitungan SLA.
type Customer struct {
	ID     string
	Name   string
	Pon    *int // nil = belum terpetakan ke ONU/PON
	Online bool
	Isolir bool
}

// Event adalah satu perpindahan up/down pelanggan.
type Event struct {
	CustomerID string
	Kind       string // "up" | "down"
	At         time.Time
}

// Input adalah bahan hitungan murni Compute.
type Input struct {
	Now       time.Time
	From      time.Time // awal rentang diminta
	Days      int       // 0 = hari ini (sejak 00.00 WIB), selain itu jumlah hari
	Customers []Customer
	Events    []Event // termasuk event terakhir sebelum From per pelanggan
	// CoverageFrom: event pertama tercatat (global); nil bila belum ada.
	CoverageFrom *time.Time
	// ReliableFrom: awal pencatatan andal sesudah hari kedipan
	// pencatatan terakhir; nil bila tidak ada hari kedipan.
	ReliableFrom *time.Time
	// AlertOffline: jumlah alert offline mulai dalam rentang
	// (pelanggan tidak isolir), pembanding dari tabel alerts.
	AlertOffline int
	// AlertOfflineActive: alert offline yang masih aktif sekarang.
	AlertOfflineActive int
}

type KPI struct {
	UptimePct      *float64 `json:"uptimePct"`
	GangguanAsli   int      `json:"gangguanAsli"`
	Kedipan        int      `json:"kedipan"`
	FlapCustomers  int      `json:"flapCustomers"`
	MttrSeconds    *int64   `json:"mttrSeconds"`
	Ongoing        int      `json:"ongoing"`
	Eligible       int      `json:"eligible"`
	ExcludedIsolir int      `json:"excludedIsolir"`
	AlertOffline   int      `json:"alertOffline"`
	AlertActive    int      `json:"alertActive"`
	DowntimeSec    int64    `json:"downtimeSec"`
}

type PonRow struct {
	Pon         int      `json:"pon"` // 0 = belum terpetakan
	Label       string   `json:"label"`
	Customers   int      `json:"customers"`
	UptimePct   *float64 `json:"uptimePct"`
	Gangguan    int      `json:"gangguan"`
	DowntimeSec int64    `json:"downtimeSec"`
}

type CustomerRow struct {
	Name        string   `json:"name"`
	Pon         *int     `json:"pon"`
	Online      bool     `json:"online"`
	Putus       int      `json:"putus"`
	Gangguan    int      `json:"gangguan"`
	UptimePct   *float64 `json:"uptimePct"`
	DowntimeSec int64    `json:"downtimeSec"`
	LastDownAt  *int64   `json:"lastDownAt"`
}

type IncidentRow struct {
	Name        string `json:"name"`
	Pon         *int   `json:"pon"`
	StartedAt   int64  `json:"startedAt"`
	EndedAt     *int64 `json:"endedAt"` // nil = masih berlangsung
	DurationSec int64  `json:"durationSec"`
	Flaps       int    `json:"flaps"`
}

// Page adalah isi GET /api/v1/sla.
type Page struct {
	GeneratedAt   int64         `json:"generatedAt"`
	Days          int           `json:"days"`
	From          int64         `json:"from"`
	EffectiveFrom int64         `json:"effectiveFrom"`
	CoverageFrom  *int64        `json:"coverageFrom"`
	ReliableFrom  *int64        `json:"reliableFrom"`
	WindowSec     int64         `json:"windowSec"`
	KPI           KPI           `json:"kpi"`
	PerPon        []PonRow      `json:"perPon"`
	TopCustomers  []CustomerRow `json:"topCustomers"`
	CustomersDown int           `json:"customersDown"`
	Incidents     []IncidentRow `json:"incidents"`
}

type interval struct {
	start, end time.Time
	ongoing    bool
}

type incident struct {
	customer Customer
	start    time.Time
	end      time.Time
	downSec  int64
	flaps    int
	ongoing  bool
}

func (i incident) meaningful() bool {
	return i.downSec >= MinDownSeconds || i.flaps >= MinFlapsIncident
}

func pct(downSec, denomSec int64) *float64 {
	if denomSec <= 0 {
		return nil
	}
	v := 100 * (1 - float64(downSec)/float64(denomSec))
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	// Dua desimal, sama tampilan contoh (99,21%).
	v = float64(int64(v*100+0.5)) / 100
	return &v
}

// Compute menghitung halaman SLA dari bahan mentah. Murni, tanpa I/O.
func Compute(in Input) *Page {
	now := in.Now
	effectiveFrom := in.From
	if in.CoverageFrom != nil && in.CoverageFrom.After(effectiveFrom) {
		effectiveFrom = *in.CoverageFrom
	}
	if in.ReliableFrom != nil && in.ReliableFrom.After(effectiveFrom) {
		effectiveFrom = *in.ReliableFrom
	}
	if effectiveFrom.After(now) {
		effectiveFrom = now
	}
	windowSec := int64(now.Sub(effectiveFrom).Seconds())

	eligible := make(map[string]Customer, len(in.Customers))
	excluded := 0
	for _, c := range in.Customers {
		if c.Isolir {
			excluded++
			continue
		}
		eligible[c.ID] = c
	}

	eventsBy := make(map[string][]Event)
	for _, e := range in.Events {
		if _, ok := eligible[e.CustomerID]; !ok {
			continue
		}
		if e.At.After(now) {
			continue
		}
		eventsBy[e.CustomerID] = append(eventsBy[e.CustomerID], e)
	}

	page := &Page{
		GeneratedAt:   now.Unix(),
		Days:          in.Days,
		From:          in.From.Unix(),
		EffectiveFrom: effectiveFrom.Unix(),
		WindowSec:     windowSec,
		PerPon:        []PonRow{},
		TopCustomers:  []CustomerRow{},
		Incidents:     []IncidentRow{},
	}
	if in.CoverageFrom != nil {
		v := in.CoverageFrom.Unix()
		page.CoverageFrom = &v
	}
	if in.ReliableFrom != nil {
		v := in.ReliableFrom.Unix()
		page.ReliableFrom = &v
	}
	page.KPI.Eligible = len(eligible)
	page.KPI.ExcludedIsolir = excluded
	page.KPI.AlertOffline = in.AlertOffline
	page.KPI.AlertActive = in.AlertOfflineActive

	type ponAgg struct {
		customers, gangguan int
		downSec             int64
	}
	pons := map[int]*ponAgg{}
	ponOf := func(c Customer) int {
		if c.Pon == nil {
			return 0
		}
		return *c.Pon
	}
	for _, c := range eligible {
		p := ponOf(c)
		if pons[p] == nil {
			pons[p] = &ponAgg{}
		}
		pons[p].customers++
	}

	var allIncidents []incident
	var mttrSum, mttrCount int64
	var totalDown int64

	// Urut pelanggan stabil agar hasil deterministik.
	ids := make([]string, 0, len(eligible))
	for id := range eligible {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		c := eligible[id]
		evs := eventsBy[id]
		sort.Slice(evs, func(i, j int) bool { return evs[i].At.Before(evs[j].At) })

		// Interval down di dalam jendela efektif. Keadaan sebelum
		// jendela ditentukan event terakhir sebelum effectiveFrom.
		var ivs []interval
		down := false
		var start time.Time
		putus := 0
		var lastDown *time.Time
		for _, e := range evs {
			if e.At.Before(effectiveFrom) {
				down = e.Kind == "down"
				if down {
					start = effectiveFrom
				}
				continue
			}
			switch {
			case e.Kind == "down" && !down:
				down = true
				start = e.At
				putus++
				t := e.At
				lastDown = &t
			case e.Kind == "up" && down:
				down = false
				if e.At.After(start) {
					ivs = append(ivs, interval{start: start, end: e.At})
				}
			}
		}
		ongoing := false
		if down {
			ongoing = true
			if now.After(start) {
				ivs = append(ivs, interval{start: start, end: now, ongoing: true})
			} else {
				ivs = append(ivs, interval{start: start, end: start, ongoing: true})
			}
		}

		var downSec int64
		for _, iv := range ivs {
			downSec += int64(iv.end.Sub(iv.start).Seconds())
		}
		totalDown += downSec
		pons[ponOf(c)].downSec += downSec

		// Gabung interval berjeda pulih <= 15 menit jadi insiden.
		var incs []incident
		for _, iv := range ivs {
			ivSec := int64(iv.end.Sub(iv.start).Seconds())
			if n := len(incs); n > 0 && iv.start.Sub(incs[n-1].end).Seconds() <= MergeGapSeconds {
				incs[n-1].end = iv.end
				incs[n-1].downSec += ivSec
				incs[n-1].flaps++
				incs[n-1].ongoing = iv.ongoing
			} else {
				incs = append(incs, incident{
					customer: c, start: iv.start, end: iv.end,
					downSec: ivSec, flaps: 1, ongoing: iv.ongoing,
				})
			}
		}
		gangguan := 0
		for _, inc := range incs {
			if !inc.meaningful() {
				page.KPI.Kedipan++
				continue
			}
			gangguan++
			page.KPI.GangguanAsli++
			pons[ponOf(c)].gangguan++
			if inc.ongoing {
				page.KPI.Ongoing++
			} else {
				mttrSum += int64(inc.end.Sub(inc.start).Seconds())
				mttrCount++
			}
			allIncidents = append(allIncidents, inc)
		}
		_ = ongoing

		if putus >= FlapThreshold {
			page.KPI.FlapCustomers++
		}
		if putus > 0 || downSec > 0 {
			row := CustomerRow{
				Name: c.Name, Pon: c.Pon, Online: c.Online,
				Putus: putus, Gangguan: gangguan,
				UptimePct: pct(downSec, windowSec), DowntimeSec: downSec,
			}
			if lastDown != nil {
				v := lastDown.Unix()
				row.LastDownAt = &v
			}
			page.TopCustomers = append(page.TopCustomers, row)
		}
	}

	page.KPI.DowntimeSec = totalDown
	page.KPI.UptimePct = pct(totalDown, windowSec*int64(len(eligible)))
	if mttrCount > 0 {
		v := mttrSum / mttrCount
		page.KPI.MttrSeconds = &v
	}

	ponKeys := make([]int, 0, len(pons))
	for p := range pons {
		ponKeys = append(ponKeys, p)
	}
	sort.Ints(ponKeys)
	for _, p := range ponKeys {
		a := pons[p]
		label := "Belum terpetakan"
		if p > 0 {
			label = "PON" + itoa(p)
		}
		page.PerPon = append(page.PerPon, PonRow{
			Pon: p, Label: label, Customers: a.customers,
			UptimePct:   pct(a.downSec, windowSec*int64(a.customers)),
			Gangguan:    a.gangguan,
			DowntimeSec: a.downSec,
		})
	}

	sort.Slice(page.TopCustomers, func(i, j int) bool {
		a, b := page.TopCustomers[i], page.TopCustomers[j]
		if a.Putus != b.Putus {
			return a.Putus > b.Putus
		}
		if a.DowntimeSec != b.DowntimeSec {
			return a.DowntimeSec > b.DowntimeSec
		}
		return a.Name < b.Name
	})
	page.CustomersDown = len(page.TopCustomers)
	if len(page.TopCustomers) > 50 {
		page.TopCustomers = page.TopCustomers[:50]
	}

	sort.Slice(allIncidents, func(i, j int) bool {
		return allIncidents[i].start.After(allIncidents[j].start)
	})
	for _, inc := range allIncidents {
		row := IncidentRow{
			Name: inc.customer.Name, Pon: inc.customer.Pon,
			StartedAt: inc.start.Unix(), Flaps: inc.flaps,
			DurationSec: int64(inc.end.Sub(inc.start).Seconds()),
		}
		if !inc.ongoing {
			v := inc.end.Unix()
			row.EndedAt = &v
		}
		page.Incidents = append(page.Incidents, row)
		if len(page.Incidents) >= 50 {
			break
		}
	}
	return page
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [12]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
