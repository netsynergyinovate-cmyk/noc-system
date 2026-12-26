package store

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// Port murni buildOutages (customer-evidence.ts) +
// buildIncidents (customer-incidents.ts) + service
// listCustomerIncidentRows persis legacy: lookback 400
// hari, kluster jeda <=15 menit, verdict kedipan/tidak-
// terbukti/belum-terverifikasi/terbukti, scope massal
// >=3 & >=20%, ringkasan saja yang keluar route (alasan
// verdict TS tidak keluar route, tidak diport).

const (
	incidentLookbackSeconds22       = 400 * 24 * 3600
	incidentMergeGapSeconds22       = 15 * 60
	incidentMinDownSeconds22        = 5 * 60
	incidentMinFlaps22              = 3
	incidentBucketTolerance22       = 60
	incidentBucketTolAlert22        = 180
	incidentEdgeSeconds22           = 10 * 60
	incidentSettleSeconds22         = 10 * 60
	massMinCustomers22              = 3
	massMinShare22                  = 0.2
	wibOffsetSeconds22        int64 = 7 * 3600
)

var peakWindows22 = []struct {
	id       string
	startMin int
	endMin   int
}{
	{"siang", 11 * 60, 12*60 + 30},
	{"pulang-sekolah", 12*60 + 30, 15*60 + 30},
	{"pulang-kerja", 15*60 + 30, 17*60 + 30},
	{"magrib-malam", 17*60 + 30, 23 * 60},
}

func minuteOfDayWib22(epochSec int64) int {
	wib := epochSec + wibOffsetSeconds22
	secOfDay := ((wib % 86400) + 86400) % 86400
	return int(secOfDay / 60)
}

func classifyWibMinute22(minOfDay int) string {
	for _, pw := range peakWindows22 {
		if minOfDay >= pw.startMin && minOfDay < pw.endMin {
			return pw.id
		}
	}
	return "luar"
}

type connectionEvent22 struct {
	at     int64
	kind   string // up|down
	source string // live|alert
}

type rawOutage22 struct {
	realStart int64
	realEnd   *int64
	from      int64
	to        *int64
	seconds   int64
	source    string
}

// buildOutages22 persis buildOutages TS (windows tidak
// dihitung: service customer-incidents tidak memakainya).
func buildOutages22(events []connectionEvent22,
	prior *connectionEvent22, from, to, nowSec int64) []rawOutage22 {
	var currentKind, currentSource string
	hasCurrent := false
	var realDownStart *int64
	if prior != nil {
		currentKind, currentSource, hasCurrent =
			prior.kind, prior.source, true
		if prior.kind == "down" {
			at := prior.at
			realDownStart = &at
		}
	}
	var out []rawOutage22
	for _, ev := range events {
		if hasCurrent && ev.kind == currentKind {
			continue
		}
		if ev.kind == "down" {
			at := ev.at
			realDownStart = &at
			currentSource = ev.source
		} else if ev.kind == "up" {
			if currentKind == "down" && realDownStart != nil {
				outageFrom := max(from, *realDownStart)
				end := ev.at
				src := currentSource
				if src == "" {
					src = ev.source
				}
				out = append(out, rawOutage22{
					realStart: *realDownStart, realEnd: &end,
					from: outageFrom, to: &end,
					seconds: max(0, end-outageFrom),
					source:  src,
				})
				realDownStart = nil
			}
		}
		currentKind, currentSource, hasCurrent =
			ev.kind, ev.source, true
	}
	if currentKind == "down" && realDownStart != nil {
		outageFrom := max(from, *realDownStart)
		src := currentSource
		if src == "" {
			src = "live"
		}
		out = append(out, rawOutage22{
			realStart: *realDownStart, from: outageFrom,
			seconds: max(0, nowSec-outageFrom), source: src,
		})
	}
	return out
}

type interval22 struct{ from, to int64 }

func unionIntervals22(intervals []interval22) []interval22 {
	if len(intervals) == 0 {
		return nil
	}
	sorted := append([]interval22{}, intervals...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].from != sorted[j].from {
			return sorted[i].from < sorted[j].from
		}
		return sorted[i].to < sorted[j].to
	})
	var result []interval22
	current := sorted[0]
	for _, next := range sorted[1:] {
		if next.from <= current.to {
			current.to = max(current.to, next.to)
		} else {
			result = append(result, current)
			current = next
		}
	}
	return append(result, current)
}

type trafficBucket22 struct {
	bucketStart int64
	samples     int
	downAvg     float64
}

type incident22 struct {
	from, to  *int64
	fromSec   int64
	verdict   string
	final     bool
	downSec   int64
	startWin  string
	scopeKind string
}

type IncidentSummary22 struct {
	Real               int
	BelumTerverifikasi int
	TidakTerbukti      int
	Kedipan            int
	RealDownSeconds    int64
	RealByWindow       map[string]int
	RealMassal         int
	LastRealAt         *int64
}

type incidentScope22 struct {
	routerCustomers *int
	others          [][]intervalPtr22
}

type intervalPtr22 struct {
	from int64
	to   *int64
}

// buildIncidents22 port buildIncidents: mengembalikan
// insiden (from/to untuk jendela kandidat + ringkasan);
// field detail lain (windows/avg/queue) tidak keluar
// route customer-incidents, tidak dihitung.
func buildIncidents22(nowSec, from, to int64,
	outages []rawOutage22, buckets []trafficBucket22,
	scope incidentScope22) ([]incident22, IncidentSummary22) {
	sorted := append([]rawOutage22{}, outages...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].realStart != sorted[j].realStart {
			return sorted[i].realStart < sorted[j].realStart
		}
		return sorted[i].from < sorted[j].from
	})
	var clusters [][]rawOutage22
	var current []rawOutage22
	for _, o := range sorted {
		if len(current) == 0 {
			current = append(current, o)
			continue
		}
		prev := current[len(current)-1]
		if prev.to != nil &&
			o.from-*prev.to <= incidentMergeGapSeconds22 {
			current = append(current, o)
		} else {
			clusters = append(clusters, current)
			current = []rawOutage22{o}
		}
	}
	if len(current) > 0 {
		clusters = append(clusters, current)
	}
	bucketMap := map[int64]trafficBucket22{}
	for _, b := range buckets {
		bucketMap[b.bucketStart] = b
	}
	var incidents []incident22
	for _, cluster := range clusters {
		incFrom := cluster[0].realStart
		if incFrom < from || incFrom > to {
			continue
		}
		last := cluster[len(cluster)-1]
		incTo := last.to
		incEnd := nowSec
		if incTo != nil {
			incEnd = *incTo
		}
		outageCount := len(cluster)
		sourcesAlert := false
		for _, o := range cluster {
			if o.source == "alert" {
				sourcesAlert = true
			}
		}
		var rawIntervals []interval22
		for _, o := range cluster {
			end := nowSec
			if o.to != nil {
				end = *o.to
			}
			rawIntervals = append(rawIntervals,
				interval22{o.from, end})
		}
		merged := unionIntervals22(rawIntervals)
		var downSeconds int64
		for _, in := range merged {
			downSeconds += in.to - in.from
		}
		startWindow := classifyWibMinute22(
			minuteOfDayWib22(incFrom))
		isOngoing := incTo == nil
		final := !isOngoing &&
			nowSec-*incTo >= incidentSettleSeconds22
		// Scope massal.
		scopeKind := "sendiri"
		otherDown := 0
		routerCustomers := 0
		if scope.routerCustomers == nil {
			scopeKind = "tidak-diketahui"
		} else {
			routerCustomers = *scope.routerCustomers
			for _, otherIntervals := range scope.others {
				overlap := false
				for _, in := range otherIntervals {
					oEnd := nowSec
					if in.to != nil {
						oEnd = *in.to
					}
					if max(incFrom, in.from) < min(incEnd, oEnd) {
						overlap = true
						break
					}
				}
				if overlap {
					otherDown++
				}
			}
			share := 0.0
			if routerCustomers > 0 {
				share = float64(otherDown) /
					float64(routerCustomers)
			}
			if otherDown >= massMinCustomers22 &&
				share >= massMinShare22 {
				scopeKind = "massal"
			}
		}
		_ = routerCustomers
		var verdict string
		switch {
		case !final:
			verdict = "belum-terverifikasi"
		case downSeconds < incidentMinDownSeconds22 &&
			outageCount < incidentMinFlaps22:
			verdict = "kedipan"
		default:
			contradiction := false
			minBucket := (incFrom / 300) * 300
			if incFrom < 0 && incFrom%300 != 0 {
				minBucket -= 300
			}
			maxBucket := (incEnd / 300) * 300
			if incEnd < 0 && incEnd%300 != 0 {
				maxBucket -= 300
			}
			for bStart := minBucket; bStart <= maxBucket; bStart += 300 {
				bEnd := bStart + 300
				var downInBucket int64
				for _, in := range merged {
					oStart := max(bStart, in.from)
					oEnd := min(bEnd, in.to)
					if oEnd > oStart {
						downInBucket += oEnd - oStart
					}
				}
				if downInBucket > 0 {
					tol := int64(incidentBucketTolerance22)
					if sourcesAlert {
						tol = incidentBucketTolAlert22
					}
					maxAllowed := 300 - downInBucket + tol
					if b, ok := bucketMap[bStart]; ok &&
						int64(b.samples) > maxAllowed {
						contradiction = true
					}
				}
			}
			if contradiction {
				verdict = "tidak-terbukti"
				break
			}
			hasBefore, hasAfter := false, false
			for _, b := range buckets {
				if b.samples > 0 && b.bucketStart < incFrom &&
					b.bucketStart >= incFrom-incidentEdgeSeconds22 {
					hasBefore = true
				}
				if incTo != nil && b.samples > 0 &&
					b.bucketStart+300 > *incTo &&
					b.bucketStart <= *incTo+incidentEdgeSeconds22 {
					hasAfter = true
				}
			}
			if !hasBefore || (incTo != nil && !hasAfter) {
				verdict = "belum-terverifikasi"
			} else {
				verdict = "terbukti"
			}
		}
		incidents = append(incidents, incident22{
			fromSec: incFrom, to: incTo, verdict: verdict,
			final: final, downSec: downSeconds,
			startWin: startWindow, scopeKind: scopeKind,
		})
	}
	summary := IncidentSummary22{RealByWindow: map[string]int{
		"siang": 0, "pulang-sekolah": 0, "pulang-kerja": 0,
		"magrib-malam": 0, "luar": 0,
	}}
	for _, inc := range incidents {
		switch inc.verdict {
		case "belum-terverifikasi":
			summary.BelumTerverifikasi++
		case "tidak-terbukti":
			summary.TidakTerbukti++
		case "kedipan":
			summary.Kedipan++
		}
		if inc.verdict == "terbukti" && inc.final {
			summary.Real++
			summary.RealDownSeconds += inc.downSec
			summary.RealByWindow[inc.startWin]++
			if inc.scopeKind == "massal" {
				summary.RealMassal++
			}
			at := inc.fromSec
			if inc.to != nil {
				at = *inc.to
			}
			if summary.LastRealAt == nil || at > *summary.LastRealAt {
				v := at
				summary.LastRealAt = &v
			}
		}
	}
	// Terbaru dulu maks 500 persis legacy (kandidat jendela
	// memakai daftar terpotong ini).
	sort.SliceStable(incidents, func(i, j int) bool {
		return incidents[i].fromSec > incidents[j].fromSec
	})
	if len(incidents) > 500 {
		incidents = incidents[:500]
	}
	return incidents, summary
}

type CustomerIncidentRow22 struct {
	CustomerID    string
	Name          string
	PPPoEUsername string
	RouterName    *string
	Summary       IncidentSummary22
	IsOnline      bool
	BillingStatus *string
}

type custRow22 struct {
	id, name, pppoe string
	isOnline        bool
	routerID        *string
	routerName      *string
	routerCount     int
	billingStatus   *string
}

// ListCustomerIncidents22 persis listCustomerIncidentRows:
// 3 query batch + kandidat tanpa trafik + 1 query trafik
// jendela kandidat + final. nowSec dari handler (jam
// handler, pola batch2Now).
func (s *Batch22Store) ListCustomerIncidents22(
	ctx context.Context, rangeSeconds, nowSec int64,
) ([]CustomerIncidentRow22, error) {
	out := []CustomerIncidentRow22{}
	if err := s.checkPool(); err != nil {
		return out, err
	}
	from := nowSec - rangeSeconds
	to := nowSec
	lookbackStart := nowSec - incidentLookbackSeconds22
	lookbackFrom := time.Unix(lookbackStart, 0).UTC()
	toDate := time.Unix(to, 0).UTC()

	rows, err := s.pool.Query(ctx, `SELECT c.id::text, c.name,
		c.pppoe_username, c.is_online, c.router_id::text,
		r.name,
		(count(*) OVER (PARTITION BY c.router_id))::int,
		rc.status
		FROM customers c
		LEFT JOIN routers r ON c.router_id = r.id
		LEFT JOIN runsnet_customers rc
			ON split_part(c.pppoe_username, '@', 1) = rc.cust_id`)
	if err != nil {
		return out, err
	}
	var customers []custRow22
	for rows.Next() {
		var c custRow22
		if err := rows.Scan(&c.id, &c.name, &c.pppoe,
			&c.isOnline, &c.routerID, &c.routerName,
			&c.routerCount, &c.billingStatus); err != nil {
			rows.Close()
			return out, err
		}
		customers = append(customers, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	eventsByCust := map[string][]connectionEvent22{}
	erows, err := s.pool.Query(ctx, `SELECT customer_id::text,
		occurred_at, kind, source
		FROM customer_connection_events
		WHERE occurred_at >= $1 AND occurred_at <= $2
		ORDER BY occurred_at ASC`, lookbackFrom, toDate)
	if err != nil {
		return out, err
	}
	for erows.Next() {
		var custID, kind, source string
		var at time.Time
		if err := erows.Scan(&custID, &at, &kind, &source); err != nil {
			erows.Close()
			return out, err
		}
		eventsByCust[custID] = append(eventsByCust[custID],
			connectionEvent22{at: floorSec22(at), kind: kind,
				source: source})
	}
	erows.Close()
	if err := erows.Err(); err != nil {
		return out, err
	}

	priorByCust := map[string]*connectionEvent22{}
	prows, err := s.pool.Query(ctx, `SELECT DISTINCT ON
		(customer_id) customer_id::text, occurred_at, kind, source
		FROM customer_connection_events
		WHERE occurred_at < $1
		ORDER BY customer_id, occurred_at DESC`, lookbackFrom)
	if err != nil {
		return out, err
	}
	for prows.Next() {
		var custID, kind, source string
		var at time.Time
		if err := prows.Scan(&custID, &at, &kind, &source); err != nil {
			prows.Close()
			return out, err
		}
		ev := connectionEvent22{at: floorSec22(at), kind: kind,
			source: source}
		priorByCust[custID] = &ev
	}
	prows.Close()
	if err := prows.Err(); err != nil {
		return out, err
	}

	outagesByCust := map[string][]rawOutage22{}
	for _, cust := range customers {
		outagesByCust[cust.id] = buildOutages22(
			eventsByCust[cust.id], priorByCust[cust.id],
			lookbackStart, to, nowSec)
	}
	custsByRouter := map[string][]string{}
	for _, cust := range customers {
		key := ""
		if cust.routerID != nil {
			key = *cust.routerID
		}
		custsByRouter[key] = append(custsByRouter[key], cust.id)
	}
	scopeFor := func(cust custRow22) incidentScope22 {
		key := ""
		if cust.routerID != nil {
			key = *cust.routerID
		}
		var others [][]intervalPtr22
		for _, otherID := range custsByRouter[key] {
			if otherID == cust.id {
				continue
			}
			var ivs []intervalPtr22
			for _, o := range outagesByCust[otherID] {
				ivs = append(ivs, intervalPtr22{o.from, o.to})
			}
			others = append(others, ivs)
		}
		count := cust.routerCount
		return incidentScope22{routerCustomers: &count,
			others: others}
	}

	type window22 struct {
		customerID string
		start, end int64
	}
	var candidateWindows []window22
	for _, cust := range customers {
		candidate, _ := buildIncidents22(nowSec, from, to,
			outagesByCust[cust.id], nil, scopeFor(cust))
		if len(candidate) > 0 {
			margin := int64(math.Max(3600,
				incidentEdgeSeconds22+30*60))
			var raw []interval22
			for _, inc := range candidate {
				end := nowSec
				if inc.to != nil {
					end = *inc.to
				}
				raw = append(raw, interval22{
					inc.fromSec - margin, end + margin})
			}
			for _, w := range unionIntervals22(raw) {
				candidateWindows = append(candidateWindows,
					window22{cust.id, w.from, w.to})
			}
		}
	}

	bucketsByCustomer := map[string][]trafficBucket22{}
	if len(candidateWindows) > 0 {
		var clauses []string
		var args []any
		for _, w := range candidateWindows {
			base := len(args)
			clauses = append(clauses, fmt.Sprintf(
				"($%d::uuid, $%d::timestamptz, $%d::timestamptz)",
				base+1, base+2, base+3))
			args = append(args, w.customerID,
				time.Unix(w.start, 0).UTC(),
				time.Unix(w.end, 0).UTC())
		}
		trows, err := s.pool.Query(ctx, `WITH w
			(customer_id, window_start, window_end) AS (VALUES `+
			strings.Join(clauses, ", ")+`)
			SELECT t.customer_id::text, t.bucket_start, t.samples
			FROM customer_traffic_samples t
			JOIN w ON t.customer_id = w.customer_id
				AND t.bucket_start >= w.window_start
				AND t.bucket_start <= w.window_end
			ORDER BY t.bucket_start ASC`, args...)
		if err != nil {
			return out, err
		}
		for trows.Next() {
			var custID string
			var bucketStart time.Time
			var samples int
			if err := trows.Scan(&custID, &bucketStart,
				&samples); err != nil {
				trows.Close()
				return out, err
			}
			bucketsByCustomer[custID] = append(
				bucketsByCustomer[custID], trafficBucket22{
					bucketStart: floorSec22(bucketStart),
					samples:     samples})
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return out, err
		}
	}

	for _, cust := range customers {
		_, summary := buildIncidents22(nowSec, from, to,
			outagesByCust[cust.id],
			bucketsByCustomer[cust.id], scopeFor(cust))
		hasIncidents := summary.Real > 0 ||
			summary.BelumTerverifikasi > 0 ||
			summary.TidakTerbukti > 0 || summary.Kedipan > 0
		if hasIncidents || !cust.isOnline {
			out = append(out, CustomerIncidentRow22{
				CustomerID: cust.id, Name: cust.name,
				PPPoEUsername: cust.pppoe,
				RouterName:    cust.routerName,
				Summary:       summary,
				IsOnline:      cust.isOnline,
				BillingStatus: cust.billingStatus,
			})
		}
	}
	collator := collate.New(language.Indonesian)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Summary.Real != b.Summary.Real {
			return a.Summary.Real > b.Summary.Real
		}
		if a.Summary.RealDownSeconds != b.Summary.RealDownSeconds {
			return a.Summary.RealDownSeconds >
				b.Summary.RealDownSeconds
		}
		return collator.CompareString(a.Name, b.Name) < 0
	})
	return out, nil
}

// floorSec22 Math.floor(getTime()/1000) persis.
func floorSec22(t time.Time) int64 {
	ms := t.UnixMilli()
	sec := ms / 1000
	if ms < 0 && ms%1000 != 0 {
		sec--
	}
	return sec
}
