package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Batch 6 seri: traffic histori, evidence, incidents, incident-series.
// Port murni customer-evidence.ts + customer-incidents.ts +
// customer-evidence-types.ts + service-nya; angka/teks Indonesia
// deterministik identik. Waktu epoch detik; hari/jam WIB (UTC+7).

// --- JS number helpers ---

// jsRound2 = Math.round(v*100)/100 (Math.round = floor(x+0.5)).
func jsRound2(v float64) float64 {
	return math.Floor(v*100+0.5) / 100
}

// jsToFixed2 = Number(v.toFixed(2)) persis ECMAScript: tanda dipisah
// dulu, lalu n/100 terdekat ke |v| dengan seri eksak memilih n lebih
// besar. FormatFloat Go tidak bisa dipakai (half-even: 0.125 -> 0.12,
// JS -> 0.13). Hitung eksak dari nilai biner float64 via big.Rat:
// n = floor(|v|*100 + 1/2), lalu parse string desimal n/100 (parse
// float Go benar-terbulat, sama Number(string) JS). |v| >= 1e21:
// toFixed JS jatuh ke Number::toString, Number(...) = v utuh.
func jsToFixed2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) >= 1e21 {
		return v
	}
	scaled := new(big.Rat).SetFloat64(math.Abs(v))
	scaled.Mul(scaled, big.NewRat(100, 1))
	scaled.Add(scaled, big.NewRat(1, 2))
	// scaled >= 0, jadi pembagian Int truncating = floor.
	n := new(big.Int).Quo(scaled.Num(), scaled.Denom())
	digits := n.String()
	for len(digits) < 3 {
		digits = "0" + digits
	}
	s := digits[:len(digits)-2] + "." + digits[len(digits)-2:]
	if v < 0 {
		s = "-" + s
	}
	out, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return v
	}
	return out
}

// jsNumberString dipakai ulang dari devices_legacy_error.go.

var wibMonths = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun",
	"Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// formatWib = Intl id-ID medium+short Asia/Jakarta + " WIB".
func formatWib(epochSec int64) string {
	t := time.Unix(epochSec, 0).UTC().Add(7 * time.Hour)
	return fmt.Sprintf("%d %s %d, %02d.%02d WIB",
		t.Day(), wibMonths[int(t.Month())-1], t.Year(), t.Hour(), t.Minute())
}

func formatDuration(sec int64) string {
	if sec <= 0 {
		return "0 detik"
	}
	d := sec / 86400
	h := (sec % 86400) / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	var parts []string
	if d > 0 {
		parts = append(parts, fmt.Sprintf("%d hari", d))
	}
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%d jam", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%d menit", m))
	}
	if s > 0 && d == 0 && h == 0 {
		parts = append(parts, fmt.Sprintf("%d detik", s))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%d detik", sec)
	}
	return strings.Join(parts, " ")
}

const wibOffsetSeconds = 7 * 3600

func wibDateString(epochSec int64) string {
	return time.Unix(epochSec+wibOffsetSeconds, 0).UTC().Format("2006-01-02")
}

func minuteOfDayWib(epochSec int64) int {
	wibSec := epochSec + wibOffsetSeconds
	secOfDay := ((wibSec % 86400) + 86400) % 86400
	return int(secOfDay / 60)
}

type peakWindow struct {
	id, label      string
	startMin, endM int
}

var peakWindows = []peakWindow{
	{"siang", "Siang", 11 * 60, 12*60 + 30},
	{"pulang-sekolah", "Pulang sekolah", 12*60 + 30, 15*60 + 30},
	{"pulang-kerja", "Sore pulang kerja", 15*60 + 30, 17*60 + 30},
	{"magrib-malam", "Menjelang magrib – malam", 17*60 + 30, 23 * 60},
}

const offPeakID = "luar"
const offPeakLabel = "Di luar jam sibuk"

var windowOrder = []string{"siang", "pulang-sekolah", "pulang-kerja",
	"magrib-malam", offPeakID}

func classifyWibMinute(minOfDay int) string {
	for _, pw := range peakWindows {
		if minOfDay >= pw.startMin && minOfDay < pw.endM {
			return pw.id
		}
	}
	return offPeakID
}

var dayBoundariesMin = []int{
	0, 60, 120, 180, 240, 300, 360, 420, 480, 540, 600, 660, 720, 750,
	780, 840, 900, 930, 960, 1020, 1050, 1080, 1140, 1200, 1260, 1320,
	1380, 1440,
}

// --- traffic histori ---

type ByteTotals struct {
	Download float64 `json:"download"`
	Upload   float64 `json:"upload"`
}

type TrafficHistory struct {
	Series struct {
		Times []float64 `json:"times"`
		Rx    []float64 `json:"rx"`
		Tx    []float64 `json:"tx"`
	} `json:"series"`
	From  int64 `json:"from"`
	To    int64 `json:"to"`
	Usage struct {
		Today     ByteTotals `json:"today"`
		Last7d    ByteTotals `json:"last7d"`
		ThisMonth ByteTotals `json:"thisMonth"`
	} `json:"usage"`
	Since *int64 `json:"since"`
}

var trafficHistoryRanges = map[string]struct{ seconds, step int64 }{
	"1h":  {3600, 300},
	"6h":  {6 * 3600, 300},
	"24h": {24 * 3600, 300},
	"3d":  {3 * 24 * 3600, 900},
	"7d":  {7 * 24 * 3600, 1800},
	"30d": {30 * 24 * 3600, 7200},
	"90d": {90 * 24 * 3600, 21600},
}

// TrafficHistory = getCustomerTrafficHistory persis (SQL sama;
// batas hari/bulan now() DB Asia/Jakarta, from/to nowSec handler).
func (s *CustomersReadStore) TrafficHistory(ctx context.Context, customerID, rangeID string, nowSec int64) (*TrafficHistory, error) {
	cfg := trafficHistoryRanges[rangeID]
	from := nowSec - cfg.seconds
	out := &TrafficHistory{From: from, To: nowSec}
	out.Series.Times = []float64{}
	out.Series.Rx = []float64{}
	out.Series.Tx = []float64{}

	rows, err := s.pool.Query(ctx, `
		SELECT (floor(extract(epoch FROM bucket_start))::bigint / $2::bigint) * $2::bigint AS t,
			sum(download_mbps_avg * samples) / sum(samples) AS rx,
			sum(upload_mbps_avg * samples) / sum(samples) AS tx
		FROM customer_traffic_samples
		WHERE customer_id = $1::uuid AND bucket_start >= to_timestamp($3)
		GROUP BY 1 ORDER BY 1`, customerID, cfg.step, from)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t int64
		var rx, tx *float64
		if err := rows.Scan(&t, &rx, &tx); err != nil {
			rows.Close()
			return nil, err
		}
		out.Series.Times = append(out.Series.Times, float64(t))
		out.Series.Rx = append(out.Series.Rx, derefF(rx))
		out.Series.Tx = append(out.Series.Tx, derefF(tx))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var todayDL, todayUL, weekDL, weekUL, monthDL, monthUL *float64
	var since *float64
	err = s.pool.QueryRow(ctx, `
		WITH b AS (
			SELECT date_trunc('day', now() AT TIME ZONE 'Asia/Jakarta') AT TIME ZONE 'Asia/Jakarta' AS day,
				date_trunc('month', now() AT TIME ZONE 'Asia/Jakarta') AT TIME ZONE 'Asia/Jakarta' AS month
		)
		SELECT
			sum(download_bytes) FILTER (WHERE bucket_start >= b.day)::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= b.day)::float8,
			sum(download_bytes) FILTER (WHERE bucket_start >= now() - interval '7 days')::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= now() - interval '7 days')::float8,
			sum(download_bytes) FILTER (WHERE bucket_start >= b.month)::float8,
			sum(upload_bytes) FILTER (WHERE bucket_start >= b.month)::float8,
			extract(epoch FROM min(bucket_start))::float8
		FROM customer_traffic_samples, b
		WHERE customer_id = $1::uuid`, customerID).Scan(
		&todayDL, &todayUL, &weekDL, &weekUL, &monthDL, &monthUL, &since)
	if err != nil {
		return nil, err
	}
	out.Usage.Today = ByteTotals{derefF(todayDL), derefF(todayUL)}
	out.Usage.Last7d = ByteTotals{derefF(weekDL), derefF(weekUL)}
	out.Usage.ThisMonth = ByteTotals{derefF(monthDL), derefF(monthUL)}
	if since != nil {
		v := int64(math.Floor(*since))
		out.Since = &v
	}
	return out, nil
}

func derefF(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// --- incident-series ---

type IncidentSeriesPoint struct {
	T           int64   `json:"t"`
	Samples     int     `json:"samples"`
	DownMbps    float64 `json:"downMbps"`
	UpMbps      float64 `json:"upMbps"`
	DownMaxMbps float64 `json:"downMaxMbps"`
	UpMaxMbps   float64 `json:"upMaxMbps"`
}

// IncidentSeries = getIncidentSeries persis (jendela ±1 jam, >600
// titik digabung berurutan). Validasi 90 hari di handler (zod refine);
// service legacy juga melempar — handler memetakannya 422 refine.
func (s *CustomersReadStore) IncidentSeries(ctx context.Context, customerID string, fromSec, toSec int64) ([]IncidentSeriesPoint, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT bucket_start, samples, download_mbps_avg, upload_mbps_avg,
			download_mbps_max, upload_mbps_max
		FROM customer_traffic_samples
		WHERE customer_id = $1::uuid
			AND bucket_start >= to_timestamp($2)
			AND bucket_start <= to_timestamp($3)
		ORDER BY bucket_start ASC`, customerID, fromSec-3600, toSec+3600)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []IncidentSeriesPoint{}
	for rows.Next() {
		var bucket time.Time
		var p IncidentSeriesPoint
		var downAvg, upAvg, downMax, upMax float64
		if err := rows.Scan(&bucket, &p.Samples, &downAvg, &upAvg,
			&downMax, &upMax); err != nil {
			return nil, err
		}
		p.T = bucket.Unix()
		p.DownMbps = jsRound2(downAvg)
		p.UpMbps = jsRound2(upAvg)
		p.DownMaxMbps = jsRound2(downMax)
		p.UpMaxMbps = jsRound2(upMax)
		points = append(points, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(points) > 600 {
		step := (len(points) + 599) / 600
		merged := []IncidentSeriesPoint{}
		for i := 0; i < len(points); i += step {
			end := i + step
			if end > len(points) {
				end = len(points)
			}
			chunk := points[i:end]
			var totalSamples int
			var weightedDown, weightedUp, maxDown, maxUp float64
			for _, p := range chunk {
				totalSamples += p.Samples
				weightedDown += p.DownMbps * float64(p.Samples)
				weightedUp += p.UpMbps * float64(p.Samples)
				if p.DownMaxMbps > maxDown {
					maxDown = p.DownMaxMbps
				}
				if p.UpMaxMbps > maxUp {
					maxUp = p.UpMaxMbps
				}
			}
			mp := IncidentSeriesPoint{T: chunk[0].T, Samples: totalSamples,
				DownMaxMbps: jsRound2(maxDown), UpMaxMbps: jsRound2(maxUp)}
			if totalSamples > 0 {
				mp.DownMbps = jsRound2(weightedDown / float64(totalSamples))
				mp.UpMbps = jsRound2(weightedUp / float64(totalSamples))
			}
			merged = append(merged, mp)
		}
		points = merged
	}
	return points, nil
}

// --- evidence + incidents (port murni) ---

type trafficBucket struct {
	bucketStart int64
	samples     int
	downAvg     float64
	upAvg       float64
	downMax     float64
	upMax       float64
}

type connectionEvent struct {
	At     int64  `json:"at"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

type rawOutage struct {
	realStart int64
	realEnd   *int64
	from      int64
	to        *int64
	seconds   int64
	source    string
	windows   []string
}

func buildOutages(events []connectionEvent, prior *connectionEvent, from, to, nowSec int64) []rawOutage {
	var currentKind, currentSource string
	var realDownStart *int64
	if prior != nil {
		currentKind = prior.Kind
		currentSource = prior.Source
		if prior.Kind == "down" {
			v := prior.At
			realDownStart = &v
		}
	}
	outages := []rawOutage{}
	for _, ev := range events {
		if currentKind != "" && ev.Kind == currentKind {
			continue
		}
		if ev.Kind == "down" {
			v := ev.At
			realDownStart = &v
			currentSource = ev.Source
		} else if ev.Kind == "up" {
			if currentKind == "down" && realDownStart != nil {
				outageFrom := max64(from, *realDownStart)
				toV := ev.At
				seconds := max64(0, ev.At-outageFrom)
				src := currentSource
				if src == "" {
					src = ev.Source
				}
				endV := ev.At
				outages = append(outages, rawOutage{
					realStart: *realDownStart, realEnd: &endV,
					from: outageFrom, to: &toV, seconds: seconds,
					source: src, windows: []string{},
				})
				realDownStart = nil
			}
		}
		currentKind = ev.Kind
		currentSource = ev.Source
	}
	if currentKind == "down" && realDownStart != nil {
		outageFrom := max64(from, *realDownStart)
		src := currentSource
		if src == "" {
			src = "live"
		}
		outages = append(outages, rawOutage{
			realStart: *realDownStart, from: outageFrom, to: nil,
			seconds: max64(0, nowSec-outageFrom), source: src,
			windows: []string{},
		})
	}
	return outages
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// incident constants (customer-evidence-types.ts)
const (
	incidentMergeGapSeconds     = 15 * 60
	incidentMinDownSeconds      = 5 * 60
	incidentMinFlaps            = 3
	incidentBucketTolerance     = 60
	incidentBucketToleranceAlrt = 180
	incidentEdgeSeconds         = 10 * 60
	incidentSettleSeconds       = 10 * 60
	massMinCustomers            = 3
	massMinShare                = 0.2
	incidentLookbackSeconds     = 400 * 24 * 3600
)

type incidentScope struct {
	routerCustomers *int
	others          [][]interval
}

type interval struct {
	from int64
	to   *int64
}

type CustomerIncident struct {
	ID                   string   `json:"id"`
	From                 int64    `json:"from"`
	To                   *int64   `json:"to"`
	DownSeconds          int64    `json:"downSeconds"`
	OutageCount          int      `json:"outageCount"`
	LongestOutageSeconds int64    `json:"longestOutageSeconds"`
	Sources              []string `json:"sources"`
	Verdict              string   `json:"verdict"`
	VerdictReason        string   `json:"verdictReason"`
	Final                bool     `json:"final"`
	Windows              []string `json:"windows"`
	StartWindow          string   `json:"startWindow"`
	Outages              []struct {
		From int64  `json:"from"`
		To   *int64 `json:"to"`
	} `json:"outages"`
	BeforeAvgDownMbps  *float64 `json:"beforeAvgDownMbps"`
	AfterAvgDownMbps   *float64 `json:"afterAvgDownMbps"`
	QueueSecondsDuring *int64   `json:"queueSecondsDuring"`
	Scope              struct {
		Kind            string `json:"kind"`
		OtherDown       int    `json:"otherDown"`
		RouterCustomers int    `json:"routerCustomers"`
	} `json:"scope"`
}

type IncidentSummary struct {
	Real               int          `json:"real"`
	BelumTerverifikasi int          `json:"belumTerverifikasi"`
	TidakTerbukti      int          `json:"tidakTerbukti"`
	Kedipan            int          `json:"kedipan"`
	RealDownSeconds    int64        `json:"realDownSeconds"`
	RealByWindow       realByWindow `json:"realByWindow"`
	RealMassal         int          `json:"realMassal"`
	LastRealAt         *int64       `json:"lastRealAt"`
}

// realByWindow urutan kunci JSON legacy: siang, pulang-sekolah,
// pulang-kerja, magrib-malam, luar. Map Go terurut abjad saat
// marshal — beda urutan kunci. Pakai struct berurutan.
type realByWindow struct {
	Siang         int `json:"siang"`
	PulangSekolah int `json:"pulang-sekolah"`
	PulangKerja   int `json:"pulang-kerja"`
	MagribMalam   int `json:"magrib-malam"`
	Luar          int `json:"luar"`
}

func unionIntervals(intervals []struct{ from, to int64 }) []struct{ from, to int64 } {
	if len(intervals) == 0 {
		return nil
	}
	sorted := append([]struct{ from, to int64 }{}, intervals...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].from != sorted[j].from {
			return sorted[i].from < sorted[j].from
		}
		return sorted[i].to < sorted[j].to
	})
	result := []struct{ from, to int64 }{}
	current := sorted[0]
	for _, next := range sorted[1:] {
		if next.from <= current.to {
			current.to = max64(current.to, next.to)
		} else {
			result = append(result, current)
			current = next
		}
	}
	return append(result, current)
}

func touchedWindows(fromSec, toSec int64) []string {
	if toSec <= fromSec {
		return []string{classifyWibMinute(minuteOfDayWib(fromSec))}
	}
	touched := map[string]bool{}
	t := fromSec
	for t < toSec {
		minOfDay := minuteOfDayWib(t)
		touched[classifyWibMinute(minOfDay)] = true
		nextBoundaryMin := 1440
		for _, b := range dayBoundariesMin {
			if b > minOfDay {
				nextBoundaryMin = b
				break
			}
		}
		secUntilBoundary := int64(nextBoundaryMin-minOfDay) * 60
		step := min64(secUntilBoundary, toSec-t)
		if step < 60 {
			step = 60
		}
		t += step
	}
	result := []string{}
	for _, id := range windowOrder {
		if touched[id] {
			result = append(result, id)
		}
	}
	return result
}

func computeAvgDown(buckets []trafficBucket, startSec, endSec int64) *float64 {
	var totalWeighted float64
	var totalSamples int
	for _, b := range buckets {
		if b.bucketStart >= startSec && b.bucketStart < endSec && b.samples > 0 {
			totalWeighted += b.downAvg * float64(b.samples)
			totalSamples += b.samples
		}
	}
	if totalSamples == 0 {
		return nil
	}
	v := math.Floor(totalWeighted/float64(totalSamples)*100+0.5) / 100
	return &v
}

func buildIncidents(nowSec, from, to int64, outages []rawOutage,
	buckets []trafficBucket, scope incidentScope) ([]CustomerIncident, IncidentSummary) {
	sortedOutages := append([]rawOutage{}, outages...)
	sort.SliceStable(sortedOutages, func(i, j int) bool {
		if sortedOutages[i].realStart != sortedOutages[j].realStart {
			return sortedOutages[i].realStart < sortedOutages[j].realStart
		}
		return sortedOutages[i].from < sortedOutages[j].from
	})
	var clusters [][]rawOutage
	for _, o := range sortedOutages {
		if len(clusters) == 0 {
			clusters = append(clusters, []rawOutage{o})
			continue
		}
		last := &clusters[len(clusters)-1]
		prev := (*last)[len(*last)-1]
		if prev.to != nil && o.from-*prev.to <= incidentMergeGapSeconds {
			*last = append(*last, o)
		} else {
			clusters = append(clusters, []rawOutage{o})
		}
	}
	bucketMap := map[int64]trafficBucket{}
	for _, b := range buckets {
		bucketMap[b.bucketStart] = b
	}

	incidents := []CustomerIncident{}
	for _, cluster := range clusters {
		incFrom := cluster[0].realStart
		if incFrom < from || incFrom > to {
			continue
		}
		lastOutage := cluster[len(cluster)-1]
		incTo := lastOutage.to
		incEnd := nowSec
		if incTo != nil {
			incEnd = *incTo
		}
		outageCount := len(cluster)
		var longest int64
		for i, o := range cluster {
			end := nowSec
			if o.realEnd != nil {
				end = *o.realEnd
			} else if o.to != nil {
				end = *o.to
			}
			if i == 0 || end-o.realStart > longest {
				longest = end - o.realStart
			}
		}
		sources := []string{}
		seenSrc := map[string]bool{}
		for _, o := range cluster {
			if !seenSrc[o.source] {
				seenSrc[o.source] = true
				sources = append(sources, o.source)
			}
		}
		rawIntervals := make([]struct{ from, to int64 }, 0, len(cluster))
		for _, o := range cluster {
			end := nowSec
			if o.to != nil {
				end = *o.to
			}
			rawIntervals = append(rawIntervals,
				struct{ from, to int64 }{o.from, end})
		}
		merged := unionIntervals(rawIntervals)
		var downSeconds int64
		for _, intv := range merged {
			downSeconds += intv.to - intv.from
		}
		startWindow := classifyWibMinute(minuteOfDayWib(incFrom))
		windows := touchedWindows(incFrom, incEnd)
		isOngoing := incTo == nil
		isSettled := !isOngoing && nowSec-*incTo >= incidentSettleSeconds
		final := !isOngoing && isSettled

		var queueSeconds *int64
		var queueSum int64
		overlapCount := 0
		for _, b := range buckets {
			if max64(b.bucketStart, incFrom) < min64(b.bucketStart+300, incEnd) {
				overlapCount++
				queueSum += min64(int64(b.samples), 300)
			}
		}
		if overlapCount > 0 {
			queueSeconds = &queueSum
		}
		beforeAvg := computeAvgDown(buckets, incFrom-1800, incFrom)
		var afterAvg *float64
		if incTo != nil {
			afterAvg = computeAvgDown(buckets, *incTo, *incTo+1800)
		}

		scopeKind := ""
		otherDown := 0
		routerCustomers := 0
		if scope.routerCustomers == nil {
			scopeKind = "tidak-diketahui"
		} else {
			routerCustomers = *scope.routerCustomers
			for _, otherIntervals := range scope.others {
				hasOverlap := false
				for _, intv := range otherIntervals {
					oEnd := nowSec
					if intv.to != nil {
						oEnd = *intv.to
					}
					if max64(incFrom, intv.from) < min64(incEnd, oEnd) {
						hasOverlap = true
						break
					}
				}
				if hasOverlap {
					otherDown++
				}
			}
			share := 0.0
			if routerCustomers > 0 {
				share = float64(otherDown) / float64(routerCustomers)
			}
			if otherDown >= massMinCustomers && share >= massMinShare {
				scopeKind = "massal"
			} else {
				scopeKind = "sendiri"
			}
		}

		var verdict, verdictReason string
		if !final {
			verdict = "belum-terverifikasi"
			if incTo == nil {
				verdictReason = "Belum final: gangguan masih berlangsung."
			} else {
				settleMin := int64(math.Floor(
					float64(incidentSettleSeconds)/60 + 0.5))
				verdictReason = fmt.Sprintf(
					"Belum final: gangguan baru selesai kurang dari %d menit lalu (data trafik sedang ditulis).",
					settleMin)
			}
		} else if downSeconds < incidentMinDownSeconds &&
			outageCount < incidentMinFlaps {
			verdict = "kedipan"
			verdictReason = fmt.Sprintf(
				"Terlalu singkat (%d kali putus, %s): kedipan.",
				outageCount, formatDuration(downSeconds))
		} else {
			type contradictionT struct{ samples, maxAllowed int64 }
			var contradiction *contradictionT
			var maxBucketSamples int64
			maxBucketLimit := int64(60)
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
				for _, intv := range merged {
					oStart := max64(bStart, intv.from)
					oEnd := min64(bEnd, intv.to)
					if oEnd > oStart {
						downInBucket += oEnd - oStart
					}
				}
				if downInBucket > 0 {
					tolerance := int64(incidentBucketTolerance)
					if seenSrc["alert"] {
						tolerance = incidentBucketToleranceAlrt
					}
					maxAllowed := 300 - downInBucket + tolerance
					b, hasBucket := bucketMap[bStart]
					var s int64
					if hasBucket {
						s = int64(b.samples)
					}
					if s >= maxBucketSamples {
						maxBucketSamples = s
						maxBucketLimit = maxAllowed
					}
					if hasBucket && int64(b.samples) > maxAllowed {
						if contradiction == nil ||
							int64(b.samples)-maxAllowed >
								contradiction.samples-contradiction.maxAllowed {
							contradiction = &contradictionT{
								int64(b.samples), maxAllowed}
						}
					}
				}
			}
			if contradiction != nil {
				verdict = "tidak-terbukti"
				verdictReason = fmt.Sprintf(
					"Trafik tetap mengalir: %d sampel di bucket yang seharusnya down (batas %d).",
					contradiction.samples, contradiction.maxAllowed)
			} else {
				hasBefore := false
				for _, b := range buckets {
					if b.samples > 0 && b.bucketStart < incFrom &&
						b.bucketStart >= incFrom-incidentEdgeSeconds {
						hasBefore = true
						break
					}
				}
				hasAfter := false
				if incTo != nil {
					for _, b := range buckets {
						if b.samples > 0 && b.bucketStart+300 > *incTo &&
							b.bucketStart <= *incTo+incidentEdgeSeconds {
							hasAfter = true
							break
						}
					}
				}
				if !hasBefore {
					verdict = "belum-terverifikasi"
					var earliest *trafficBucket
					for i := range buckets {
						b := &buckets[i]
						if b.samples > 0 && (earliest == nil ||
							b.bucketStart < earliest.bucketStart) {
							earliest = b
						}
					}
					if earliest != nil {
						verdictReason = fmt.Sprintf(
							"Belum ada data trafik tepat sebelum gangguan (data trafik baru ada sejak %s), tidak bisa diverifikasi.",
							formatWib(earliest.bucketStart))
					} else {
						verdictReason = "Belum ada data trafik tepat sebelum gangguan, tidak bisa diverifikasi."
					}
				} else if incTo != nil && !hasAfter {
					verdict = "belum-terverifikasi"
					verdictReason = "Belum ada data trafik setelah gangguan selesai, tidak bisa diverifikasi."
				} else {
					verdict = "terbukti"
					verdictReason = fmt.Sprintf(
						"Trafik berhenti selama gangguan: sampel antrean di bucket yang tumpang tindih tidak melebihi batas (terbesar %d, batas %d); ada sampel sebelum dan sesudahnya.",
						maxBucketSamples, maxBucketLimit)
				}
			}
		}

		inc := CustomerIncident{
			ID: strconv.FormatInt(incFrom, 10), From: incFrom, To: incTo,
			DownSeconds: downSeconds, OutageCount: outageCount,
			LongestOutageSeconds: longest, Sources: sources,
			Verdict: verdict, VerdictReason: verdictReason, Final: final,
			Windows: windows, StartWindow: startWindow,
			BeforeAvgDownMbps: beforeAvg, AfterAvgDownMbps: afterAvg,
			QueueSecondsDuring: queueSeconds,
		}
		inc.Scope.Kind = scopeKind
		inc.Scope.OtherDown = otherDown
		inc.Scope.RouterCustomers = routerCustomers
		tail := cluster
		if len(tail) > 300 {
			tail = tail[len(tail)-300:]
		}
		inc.Outages = make([]struct {
			From int64  `json:"from"`
			To   *int64 `json:"to"`
		}, 0, len(tail))
		for _, o := range tail {
			inc.Outages = append(inc.Outages, struct {
				From int64  `json:"from"`
				To   *int64 `json:"to"`
			}{o.from, o.to})
		}
		incidents = append(incidents, inc)
	}

	summary := IncidentSummary{}
	rbw := realByWindow{}
	for _, inc := range incidents {
		switch inc.Verdict {
		case "belum-terverifikasi":
			summary.BelumTerverifikasi++
		case "tidak-terbukti":
			summary.TidakTerbukti++
		case "kedipan":
			summary.Kedipan++
		}
		if inc.Verdict == "terbukti" && inc.Final {
			summary.Real++
			summary.RealDownSeconds += inc.DownSeconds
			switch inc.StartWindow {
			case "siang":
				rbw.Siang++
			case "pulang-sekolah":
				rbw.PulangSekolah++
			case "pulang-kerja":
				rbw.PulangKerja++
			case "magrib-malam":
				rbw.MagribMalam++
			default:
				rbw.Luar++
			}
			if inc.Scope.Kind == "massal" {
				summary.RealMassal++
			}
			last := inc.From
			if inc.To != nil {
				last = *inc.To
			}
			if summary.LastRealAt == nil || last > *summary.LastRealAt {
				v := last
				summary.LastRealAt = &v
			}
		}
	}
	summary.RealByWindow = rbw

	sort.SliceStable(incidents, func(i, j int) bool {
		return incidents[i].From > incidents[j].From
	})
	if len(incidents) > 500 {
		incidents = incidents[:500]
	}
	if incidents == nil {
		incidents = []CustomerIncident{}
	}
	return incidents, summary
}

// --- CustomerEvidence ---

type evidenceWindowStat struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	BucketCount  int      `json:"bucketCount"`
	AvgDownMbps  *float64 `json:"avgDownMbps"`
	AvgUpMbps    *float64 `json:"avgUpMbps"`
	P95DownMbps  *float64 `json:"p95DownMbps"`
	MaxDownMbps  *float64 `json:"maxDownMbps"`
	MaxUpMbps    *float64 `json:"maxUpMbps"`
	DownSeconds  int64    `json:"downSeconds"`
	OutageStarts int      `json:"outageStarts"`
}

type dayWindowStat struct {
	AvgDownMbps *float64 `json:"avgDownMbps"`
	AvgUpMbps   *float64 `json:"avgUpMbps"`
	MaxDownMbps *float64 `json:"maxDownMbps"`
	DownSeconds int64    `json:"downSeconds"`
}

// dayWindows urutan kunci legacy: siang, pulang-sekolah,
// pulang-kerja, magrib-malam, luar.
type dayWindows struct {
	Siang         dayWindowStat `json:"siang"`
	PulangSekolah dayWindowStat `json:"pulang-sekolah"`
	PulangKerja   dayWindowStat `json:"pulang-kerja"`
	MagribMalam   dayWindowStat `json:"magrib-malam"`
	Luar          dayWindowStat `json:"luar"`
}

func (d *dayWindows) get(id string) *dayWindowStat {
	switch id {
	case "siang":
		return &d.Siang
	case "pulang-sekolah":
		return &d.PulangSekolah
	case "pulang-kerja":
		return &d.PulangKerja
	case "magrib-malam":
		return &d.MagribMalam
	default:
		return &d.Luar
	}
}

type evidenceDayStat struct {
	Date         string     `json:"date"`
	DownSeconds  int64      `json:"downSeconds"`
	OutageStarts int        `json:"outageStarts"`
	Windows      dayWindows `json:"windows"`
}

type evidenceHourStat struct {
	Hour        int      `json:"hour"`
	BucketCount int      `json:"bucketCount"`
	AvgDownMbps *float64 `json:"avgDownMbps"`
	AvgUpMbps   *float64 `json:"avgUpMbps"`
	DownSeconds int64    `json:"downSeconds"`
}

type evidenceOutage struct {
	From    int64    `json:"from"`
	To      *int64   `json:"to"`
	Seconds int64    `json:"seconds"`
	Source  string   `json:"source"`
	Windows []string `json:"windows"`
}

type CustomerEvidence struct {
	Range    string `json:"range"`
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	Coverage struct {
		TrafficSince     *int64   `json:"trafficSince"`
		EventsSince      *int64   `json:"eventsSince"`
		TrafficBuckets   int      `json:"trafficBuckets"`
		ExpectedBuckets  int64    `json:"expectedBuckets"`
		EventsCoverRange bool     `json:"eventsCoverRange"`
		Notes            []string `json:"notes"`
	} `json:"coverage"`
	Connection struct {
		State   string            `json:"state"`
		Since   *int64            `json:"since"`
		Events  []connectionEvent `json:"events"`
		Outages []evidenceOutage  `json:"outages"`
		Summary struct {
			OutageCount          int      `json:"outageCount"`
			DownSeconds          int64    `json:"downSeconds"`
			UptimePct            *float64 `json:"uptimePct"`
			LongestOutageSeconds int64    `json:"longestOutageSeconds"`
			FlapCount            int      `json:"flapCount"`
		} `json:"summary"`
	} `json:"connection"`
	Windows  []evidenceWindowStat `json:"windows"`
	Daily    []evidenceDayStat    `json:"daily"`
	Hourly   []evidenceHourStat   `json:"hourly"`
	Findings []struct {
		Severity string `json:"severity"`
		Text     string `json:"text"`
	} `json:"findings"`
	Incidents       []CustomerIncident `json:"incidents"`
	IncidentSummary IncidentSummary    `json:"incidentSummary"`
}

var evidenceRangeSeconds = map[string]int64{
	"1h": 3600, "6h": 6 * 3600,
	"24h": 24 * 3600, "3d": 3 * 24 * 3600, "7d": 7 * 24 * 3600,
	"30d": 30 * 24 * 3600, "90d": 90 * 24 * 3600,
}

type bucketAgg struct {
	count           int
	totalSamples    int
	downWeightedSum float64
	upWeightedSum   float64
	maxDown         float64
	maxUp           float64
	downAvgs        []float64
}

func (a *bucketAgg) add(b trafficBucket) {
	a.count++
	a.totalSamples += b.samples
	a.downWeightedSum += b.downAvg * float64(b.samples)
	a.upWeightedSum += b.upAvg * float64(b.samples)
	if b.downMax > a.maxDown {
		a.maxDown = b.downMax
	}
	if b.upMax > a.maxUp {
		a.maxUp = b.upMax
	}
	a.downAvgs = append(a.downAvgs, b.downAvg)
}

func avgPtr(a *bucketAgg, weighted float64) *float64 {
	if a.count == 0 || a.totalSamples == 0 {
		return nil
	}
	v := jsToFixed2(weighted / float64(a.totalSamples))
	return &v
}

func buildCustomerEvidence(rangeID string, nowSec int64,
	buckets, incidentBuckets []trafficBucket,
	rawEvents []connectionEvent, priorEvent *connectionEvent,
	lookbackEvents []connectionEvent, lookbackPrior *connectionEvent,
	trafficSince, eventsSince *int64, scope incidentScope) *CustomerEvidence {
	rangeSeconds := evidenceRangeSeconds[rangeID]
	if rangeSeconds == 0 {
		rangeSeconds = 24 * 3600
	}
	to := nowSec
	from := nowSec - rangeSeconds

	currentKind := ""
	var currentStateStart *int64
	if priorEvent != nil {
		currentKind = priorEvent.Kind
		v := priorEvent.At
		currentStateStart = &v
	}
	deduped := []connectionEvent{}
	for _, ev := range rawEvents {
		if currentKind != "" && ev.Kind == currentKind {
			continue
		}
		deduped = append(deduped, ev)
		currentKind = ev.Kind
		v := ev.At
		currentStateStart = &v
	}
	rawOutages := buildOutages(rawEvents, priorEvent, from, to, nowSec)

	startDayWibSec := floorDiv(from+wibOffsetSeconds, 86400) * 86400
	endDayWibSec := floorDiv(to+wibOffsetSeconds, 86400) * 86400
	var dayOrder []string
	dayMap := map[string]*evidenceDayStat{}
	for sec := startDayWibSec; sec <= endDayWibSec; sec += 86400 {
		dateStr := time.Unix(sec, 0).UTC().Format("2006-01-02")
		dayMap[dateStr] = &evidenceDayStat{Date: dateStr}
		dayOrder = append(dayOrder, dateStr)
	}
	windowDownSec := map[string]int64{}
	hourDownSec := make([]int64, 24)

	for i := range rawOutages {
		outage := &rawOutages[i]
		outageStart := max64(from, outage.from)
		outageEnd := to
		if outage.to != nil {
			outageEnd = min64(to, *outage.to)
		}
		touched := map[string]bool{}
		t := outageStart
		for t < outageEnd {
			wibSec := t + wibOffsetSeconds
			secOfDay := ((wibSec % 86400) + 86400) % 86400
			minOfDay := int(secOfDay / 60)
			hour := minOfDay / 60
			windowID := classifyWibMinute(minOfDay)
			dateStr := time.Unix(wibSec-secOfDay, 0).UTC().Format("2006-01-02")
			nextBoundary := int64(86400)
			for _, b := range dayBoundariesMin {
				if int64(b*60) > secOfDay {
					nextBoundary = int64(b * 60)
					break
				}
			}
			sliceSec := min64(outageEnd-t, nextBoundary-secOfDay)
			windowDownSec[windowID] += sliceSec
			hourDownSec[hour] += sliceSec
			touched[windowID] = true
			if day, ok := dayMap[dateStr]; ok {
				day.DownSeconds += sliceSec
				day.Windows.get(windowID).DownSeconds += sliceSec
			}
			t += sliceSec
		}
		outage.windows = []string{}
		for _, id := range windowOrder {
			if touched[id] {
				outage.windows = append(outage.windows, id)
			}
		}
	}

	windowOutageStarts := map[string]int{}
	for _, outage := range rawOutages {
		if outage.realStart >= from && outage.realStart <= to {
			windowID := classifyWibMinute(minuteOfDayWib(outage.realStart))
			windowOutageStarts[windowID]++
			if day, ok := dayMap[wibDateString(outage.realStart)]; ok {
				day.OutageStarts++
			}
		}
	}

	windowAggs := map[string]*bucketAgg{}
	for _, id := range windowOrder {
		windowAggs[id] = &bucketAgg{}
	}
	hourAggs := make([]*bucketAgg, 24)
	for i := range hourAggs {
		hourAggs[i] = &bucketAgg{}
	}
	dayWindowAggs := map[string]map[string]*bucketAgg{}
	for _, dateStr := range dayOrder {
		dayWindowAggs[dateStr] = map[string]*bucketAgg{}
		for _, id := range windowOrder {
			dayWindowAggs[dateStr][id] = &bucketAgg{}
		}
	}
	for _, b := range buckets {
		if b.bucketStart < from || b.bucketStart >= to {
			continue
		}
		minOfDay := minuteOfDayWib(b.bucketStart)
		windowID := classifyWibMinute(minOfDay)
		hour := minOfDay / 60
		dateStr := wibDateString(b.bucketStart)
		windowAggs[windowID].add(b)
		hourAggs[hour].add(b)
		if dwMap, ok := dayWindowAggs[dateStr]; ok {
			dwMap[windowID].add(b)
		}
	}
	for _, dateStr := range dayOrder {
		day := dayMap[dateStr]
		for _, id := range windowOrder {
			agg := dayWindowAggs[dateStr][id]
			if agg.count > 0 && agg.totalSamples > 0 {
				stat := day.Windows.get(id)
				stat.AvgDownMbps = avgPtr(agg, agg.downWeightedSum)
				stat.AvgUpMbps = avgPtr(agg, agg.upWeightedSum)
				v := jsToFixed2(agg.maxDown)
				stat.MaxDownMbps = &v
			}
		}
	}

	windowDefs := []struct{ id, label string }{}
	for _, pw := range peakWindows {
		windowDefs = append(windowDefs, struct{ id, label string }{pw.id, pw.label})
	}
	windowDefs = append(windowDefs,
		struct{ id, label string }{offPeakID, offPeakLabel})
	windows := []evidenceWindowStat{}
	for _, def := range windowDefs {
		agg := windowAggs[def.id]
		var p95 *float64
		if len(agg.downAvgs) > 0 {
			sorted := append([]float64{}, agg.downAvgs...)
			sort.Float64s(sorted)
			k := int(math.Ceil(0.95 * float64(len(sorted))))
			idx := k - 1
			if idx > len(sorted)-1 {
				idx = len(sorted) - 1
			}
			if idx < 0 {
				idx = 0
			}
			v := jsToFixed2(sorted[idx])
			p95 = &v
		}
		stat := evidenceWindowStat{
			ID: def.id, Label: def.label, BucketCount: agg.count,
			AvgDownMbps:  avgPtr(agg, agg.downWeightedSum),
			AvgUpMbps:    avgPtr(agg, agg.upWeightedSum),
			P95DownMbps:  p95,
			DownSeconds:  windowDownSec[def.id],
			OutageStarts: windowOutageStarts[def.id],
		}
		if agg.count > 0 {
			d := jsToFixed2(agg.maxDown)
			u := jsToFixed2(agg.maxUp)
			stat.MaxDownMbps = &d
			stat.MaxUpMbps = &u
		}
		windows = append(windows, stat)
	}

	hourly := []evidenceHourStat{}
	for h := 0; h < 24; h++ {
		agg := hourAggs[h]
		hourly = append(hourly, evidenceHourStat{
			Hour: h, BucketCount: agg.count,
			AvgDownMbps: avgPtr(agg, agg.downWeightedSum),
			AvgUpMbps:   avgPtr(agg, agg.upWeightedSum),
			DownSeconds: hourDownSec[h],
		})
	}
	daily := []evidenceDayStat{}
	for _, dateStr := range dayOrder {
		daily = append(daily, *dayMap[dateStr])
	}

	var totalDown, longest int64
	flapCount := 0
	for _, o := range rawOutages {
		totalDown += o.seconds
		if o.seconds > longest {
			longest = o.seconds
		}
		if o.seconds < 300 {
			flapCount++
		}
	}
	var uptimePct *float64
	if !(priorEvent == nil && len(rawEvents) == 0) {
		evalStart := from
		if priorEvent == nil {
			evalStart = rawEvents[0].At
		}
		evalDuration := to - evalStart
		var v float64
		if evalDuration <= 0 {
			v = 100
		} else {
			uptimeSec := max64(0, evalDuration-totalDown)
			v = math.Min(100, math.Max(0,
				jsToFixed2(float64(uptimeSec)/float64(evalDuration)*100)))
		}
		uptimePct = &v
	}

	effTrafficStart := from
	if trafficSince != nil {
		effTrafficStart = max64(from, *trafficSince)
	}
	expectedBuckets := max64(0, floorDiv(to-effTrafficStart, 300))
	eventsCoverRange := priorEvent != nil ||
		(len(rawEvents) > 0 && rawEvents[0].At <= from+300)

	notes := []string{}
	if trafficSince != nil && *trafficSince > from {
		notes = append(notes, fmt.Sprintf(
			"Data trafik baru tersimpan sejak %s; sebelum itu tidak ada bukti.",
			formatWib(*trafficSince)))
	} else if trafficSince == nil {
		notes = append(notes,
			"Belum ada data sampel trafik yang tersimpan untuk pelanggan ini.")
	}
	if eventsSince != nil && *eventsSince > from {
		notes = append(notes, fmt.Sprintf(
			"Catatan kejadian koneksi baru tersimpan sejak %s; status sebelum itu tidak tercatat.",
			formatWib(*eventsSince)))
	} else if eventsSince == nil && priorEvent == nil && len(rawEvents) == 0 {
		notes = append(notes,
			"Belum ada riwayat kejadian koneksi yang tercatat untuk pelanggan ini.")
	}
	for _, o := range rawOutages {
		if o.source == "alert" {
			notes = append(notes,
				"Sebagian gangguan disusun dari alert lama; waktunya mengikuti deteksi alert.")
			break
		}
	}
	notes = append(notes,
		"Latensi dan packet loss pelanggan tidak direkam terus-menerus; bukti ini hanya putus-nyambung dan trafik. Penurunan trafik bisa berarti jaringan lambat atau pelanggan memang kurang memakai.",
		"Catatan kejadian koneksi dapat berlubang jika backend pemantau sempat berhenti berjalan.")

	incidentOutages := buildOutages(lookbackEvents, lookbackPrior,
		nowSec-incidentLookbackSeconds, to, nowSec)
	incidents, incidentSummary := buildIncidents(nowSec, from, to,
		incidentOutages, incidentBuckets, scope)

	findings := []struct {
		Severity string `json:"severity"`
		Text     string `json:"text"`
	}{}
	addFinding := func(severity, text string) {
		findings = append(findings, struct {
			Severity string `json:"severity"`
			Text     string `json:"text"`
		}{severity, text})
	}
	hasAnyData := len(buckets) > 0 || len(rawEvents) > 0 || priorEvent != nil
	if !hasAnyData {
		addFinding("info",
			"Tidak ada data sampel trafik maupun riwayat koneksi pada rentang waktu ini.")
	} else {
		if currentKind == "down" {
			sinceText := ""
			if currentStateStart != nil {
				sinceText = " sejak " + formatWib(*currentStateStart)
			}
			addFinding("warn", fmt.Sprintf(
				"Koneksi pelanggan saat ini sedang terputus (down%s).", sinceText))
		}
		if incidentSummary.Real > 0 {
			massalText := ""
			if incidentSummary.RealMassal > 0 {
				massalText = fmt.Sprintf(", %d di antaranya gangguan massal",
					incidentSummary.RealMassal)
			}
			addFinding("warn", fmt.Sprintf(
				"%d gangguan nyata terverifikasi (total durasi %s)%s.",
				incidentSummary.Real,
				formatDuration(incidentSummary.RealDownSeconds), massalText))
		}
		if len(rawOutages) > 0 {
			addFinding("info", fmt.Sprintf(
				"Kejadian putus mentah (belum digabung): %d kali, total down %s, terlama %s. Angka gangguan nyata ada di ringkasan.",
				len(rawOutages), formatDuration(totalDown),
				formatDuration(longest)))
		}
		if len(rawOutages) == 0 && currentKind == "up" {
			up := 100.0
			if uptimePct != nil {
				up = *uptimePct
			}
			addFinding("info", fmt.Sprintf(
				"Koneksi stabil tanpa gangguan yang tercatat selama rentang ini (uptime %s%%).",
				jsNumberString(up)))
		}
		if flapCount >= 3 {
			addFinding("warn", fmt.Sprintf(
				"Terdeteksi flapping: ada %d kali gangguan singkat (< 5 menit), menandakan koneksi tidak stabil.",
				flapCount))
		}
		var peakOutages []rawOutage
		for _, o := range rawOutages {
			for _, w := range o.windows {
				if w != offPeakID {
					peakOutages = append(peakOutages, o)
					break
				}
			}
		}
		if len(peakOutages) > 0 {
			var touchedIDs []string
			seen := map[string]bool{}
			for _, o := range peakOutages {
				for _, w := range o.windows {
					if w != offPeakID && !seen[w] {
						seen[w] = true
						touchedIDs = append(touchedIDs, w)
					}
				}
			}
			labels := []string{}
			for _, id := range touchedIDs {
				label := id
				for _, pw := range peakWindows {
					if pw.id == id {
						label = pw.label
					}
				}
				labels = append(labels, label)
			}
			addFinding("warn", fmt.Sprintf(
				"%d dari %d kejadian putus mentah menyentuh jam sibuk (%s); kolom \"mulai gangguan\" di tabel hanya menghitung yang dimulai di jam itu.",
				len(peakOutages), len(rawOutages), strings.Join(labels, ", ")))
		}
		var luarStat *evidenceWindowStat
		for i := range windows {
			if windows[i].ID == offPeakID {
				luarStat = &windows[i]
			}
		}
		if luarStat != nil && luarStat.AvgDownMbps != nil &&
			*luarStat.AvgDownMbps > 0 {
			for _, pw := range peakWindows {
				for i := range windows {
					stat := &windows[i]
					if stat.ID == pw.id && stat.BucketCount >= 12 &&
						stat.AvgDownMbps != nil &&
						*stat.AvgDownMbps < 0.5**luarStat.AvgDownMbps {
						addFinding("warn", fmt.Sprintf(
							"Trafik turun di jam sibuk (%s): rata-rata unduh hanya %s Mbps (< 50%% dari rata-rata luar jam sibuk %s Mbps).",
							stat.Label, jsNumberString(*stat.AvgDownMbps),
							jsNumberString(*luarStat.AvgDownMbps)))
					}
				}
			}
		}
	}

	outages := []evidenceOutage{}
	for i := len(rawOutages) - 1; i >= 0; i-- {
		o := rawOutages[i]
		wins := o.windows
		if wins == nil {
			wins = []string{}
		}
		outages = append(outages, evidenceOutage{
			From: o.from, To: o.to, Seconds: o.seconds,
			Source: o.source, Windows: wins,
		})
	}
	events := []connectionEvent{}
	for i := len(deduped) - 1; i >= 0 && len(events) < 200; i-- {
		events = append(events, deduped[i])
	}

	ev := &CustomerEvidence{Range: rangeID, From: from, To: to,
		Windows: windows, Daily: daily, Hourly: hourly,
		Findings: findings, Incidents: incidents,
		IncidentSummary: incidentSummary}
	ev.Coverage.TrafficSince = trafficSince
	ev.Coverage.EventsSince = eventsSince
	ev.Coverage.TrafficBuckets = len(buckets)
	ev.Coverage.ExpectedBuckets = expectedBuckets
	ev.Coverage.EventsCoverRange = eventsCoverRange
	ev.Coverage.Notes = notes
	state := currentKind
	if state == "" {
		state = "unknown"
	}
	ev.Connection.State = state
	ev.Connection.Since = currentStateStart
	ev.Connection.Events = events
	ev.Connection.Outages = outages
	ev.Connection.Summary.OutageCount = len(rawOutages)
	ev.Connection.Summary.DownSeconds = totalDown
	ev.Connection.Summary.UptimePct = uptimePct
	ev.Connection.Summary.LongestOutageSeconds = longest
	ev.Connection.Summary.FlapCount = flapCount
	return ev
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// Evidence = getCustomerEvidence service persis (query sama).
func (s *CustomersReadStore) Evidence(ctx context.Context, customerID, rangeID string, nowSec int64) (*CustomerEvidence, error) {
	seconds := evidenceRangeSeconds[rangeID]
	if seconds == 0 {
		seconds = 24 * 3600
	}
	from := nowSec - seconds
	to := nowSec
	lookbackStart := nowSec - incidentLookbackSeconds

	bucketRows, err := s.pool.Query(ctx, `
		SELECT bucket_start, samples, download_mbps_avg, upload_mbps_avg,
			download_mbps_max, upload_mbps_max
		FROM customer_traffic_samples
		WHERE customer_id = $1::uuid
			AND bucket_start >= to_timestamp($2)
			AND bucket_start < to_timestamp($3)
		ORDER BY bucket_start ASC, customer_id ASC`,
		customerID, from-3600, to)
	if err != nil {
		return nil, err
	}
	allBuckets := []trafficBucket{}
	for bucketRows.Next() {
		var bucket time.Time
		var b trafficBucket
		if err := bucketRows.Scan(&bucket, &b.samples, &b.downAvg, &b.upAvg,
			&b.downMax, &b.upMax); err != nil {
			bucketRows.Close()
			return nil, err
		}
		b.bucketStart = bucket.Unix()
		allBuckets = append(allBuckets, b)
	}
	bucketRows.Close()
	if err := bucketRows.Err(); err != nil {
		return nil, err
	}
	buckets := []trafficBucket{}
	for _, b := range allBuckets {
		if b.bucketStart >= from {
			buckets = append(buckets, b)
		}
	}

	lookbackEvents, err := s.queryEvents(ctx, customerID, lookbackStart, to)
	if err != nil {
		return nil, err
	}
	lookbackPrior, err := s.queryPriorEvent(ctx, customerID, lookbackStart)
	if err != nil {
		return nil, err
	}
	var trafficSince, eventsSince *int64
	var minBucket, minEvent *time.Time
	if err := s.pool.QueryRow(ctx, `
		SELECT min(bucket_start) FROM customer_traffic_samples
		WHERE customer_id = $1::uuid`, customerID).Scan(&minBucket); err != nil {
		return nil, err
	}
	if minBucket != nil {
		v := minBucket.Unix()
		trafficSince = &v
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT min(occurred_at) FROM customer_connection_events
		WHERE customer_id = $1::uuid`, customerID).Scan(&minEvent); err != nil {
		return nil, err
	}
	if minEvent != nil {
		v := minEvent.Unix()
		eventsSince = &v
	}
	var routerID *string
	err = s.pool.QueryRow(ctx, `
		SELECT router_id::text FROM customers WHERE id = $1::uuid LIMIT 1`,
		customerID).Scan(&routerID)
	if err != nil {
		return nil, err
	}

	events := []connectionEvent{}
	var eventsBeforeFrom []connectionEvent
	for _, e := range lookbackEvents {
		if e.At >= from {
			events = append(events, e)
		} else {
			eventsBeforeFrom = append(eventsBeforeFrom, e)
		}
	}
	priorEvent := lookbackPrior
	if len(eventsBeforeFrom) > 0 {
		last := eventsBeforeFrom[len(eventsBeforeFrom)-1]
		priorEvent = &last
	}

	scope := incidentScope{routerCustomers: nil, others: [][]interval{}}
	if routerID != nil {
		custRows, err := s.pool.Query(ctx, `
			SELECT id::text FROM customers WHERE router_id = $1::uuid
			ORDER BY id ASC`, *routerID)
		if err != nil {
			return nil, err
		}
		var otherIDs []string
		routerCustomers := 0
		for custRows.Next() {
			var id string
			if err := custRows.Scan(&id); err != nil {
				custRows.Close()
				return nil, err
			}
			routerCustomers++
			if id != customerID {
				otherIDs = append(otherIDs, id)
			}
		}
		custRows.Close()
		if err := custRows.Err(); err != nil {
			return nil, err
		}
		scope.routerCustomers = &routerCustomers
		if len(otherIDs) > 0 {
			otherEvents, err := s.queryOtherEvents(ctx, otherIDs,
				lookbackStart, to)
			if err != nil {
				return nil, err
			}
			otherPriors, err := s.queryOtherPriors(ctx, otherIDs, lookbackStart)
			if err != nil {
				return nil, err
			}
			for _, oID := range otherIDs {
				var prior *connectionEvent
				if p, ok := otherPriors[oID]; ok {
					prior = &p
				}
				cOutages := buildOutages(otherEvents[oID], prior,
					lookbackStart, to, nowSec)
				intervals := []interval{}
				for _, o := range cOutages {
					intervals = append(intervals, interval{o.from, o.to})
				}
				scope.others = append(scope.others, intervals)
			}
		}
	}

	return buildCustomerEvidence(rangeID, nowSec, buckets, allBuckets,
		events, priorEvent, lookbackEvents, lookbackPrior,
		trafficSince, eventsSince, scope), nil
}

func (s *CustomersReadStore) queryEvents(ctx context.Context, customerID string, fromSec, toSec int64) ([]connectionEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT occurred_at, kind, source FROM customer_connection_events
		WHERE customer_id = $1::uuid
			AND occurred_at >= to_timestamp($2)
			AND occurred_at <= to_timestamp($3)
		ORDER BY occurred_at ASC, id ASC`, customerID, fromSec, toSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []connectionEvent{}
	for rows.Next() {
		var at time.Time
		var e connectionEvent
		if err := rows.Scan(&at, &e.Kind, &e.Source); err != nil {
			return nil, err
		}
		e.At = at.Unix()
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *CustomersReadStore) queryPriorEvent(ctx context.Context, customerID string, beforeSec int64) (*connectionEvent, error) {
	var at time.Time
	var e connectionEvent
	err := s.pool.QueryRow(ctx, `
		SELECT occurred_at, kind, source FROM customer_connection_events
		WHERE customer_id = $1::uuid AND occurred_at < to_timestamp($2)
		ORDER BY occurred_at DESC, id DESC LIMIT 1`,
		customerID, beforeSec).Scan(&at, &e.Kind, &e.Source)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.At = at.Unix()
	return &e, nil
}

func (s *CustomersReadStore) queryOtherEvents(ctx context.Context, otherIDs []string, fromSec, toSec int64) (map[string][]connectionEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT customer_id::text, occurred_at, kind, source
		FROM customer_connection_events
		WHERE customer_id = ANY($1::uuid[])
			AND occurred_at >= to_timestamp($2)
			AND occurred_at <= to_timestamp($3)
		ORDER BY occurred_at ASC, id ASC`, otherIDs, fromSec, toSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]connectionEvent{}
	for rows.Next() {
		var custID string
		var at time.Time
		var e connectionEvent
		if err := rows.Scan(&custID, &at, &e.Kind, &e.Source); err != nil {
			return nil, err
		}
		e.At = at.Unix()
		out[custID] = append(out[custID], e)
	}
	return out, rows.Err()
}

func (s *CustomersReadStore) queryOtherPriors(ctx context.Context, otherIDs []string, beforeSec int64) (map[string]connectionEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (customer_id) customer_id::text, occurred_at,
			kind, source
		FROM customer_connection_events
		WHERE customer_id = ANY($1::uuid[])
			AND occurred_at < to_timestamp($2)
		ORDER BY customer_id, occurred_at DESC, id DESC`,
		otherIDs, beforeSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]connectionEvent{}
	for rows.Next() {
		var custID string
		var at time.Time
		var e connectionEvent
		if err := rows.Scan(&custID, &at, &e.Kind, &e.Source); err != nil {
			return nil, err
		}
		e.At = at.Unix()
		out[custID] = e
	}
	return out, rows.Err()
}
