package store

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Batch 8 peta OLT GET-menulis: port getVlanPonTraffic.
// GET ini MENULIS: persist sampel live NYATA tiap panggil (hanya
// laju hasil delta counter router) + cache delta/buffer proses.
// Perintah pengguna 27 Des 2026: tidak ada estimasi/seed/sinus/demo
// di jalur ini; laju yang belum terhitung = null + rateReason.
// Batch 14: fungsi yang sama melayani GET /api/traffic/vlans
// (summary penuh) + collector ticker Go 2 detik bila
// GO_TRAFFIC_VLANS=1 di backend; collector Next mati pada flag
// yang sama (tepat satu penulis tick). GO_PETA_READ menyala
// tanpa Batch 14 tetap dua penulis — Q2 Batch 8.
// Interface dibaca via
// routerproxy.Read existing (timeout ctx 8 detik persis legacy);
// error router ditelan jadi daftar kosong. Query OLT/router aktif
// + PON ports tidak ditelan (bagian traffic unavailable).

type vlanPoint struct {
	ts float64
	dl float64
	ul float64
}

type vlanItem struct {
	ponIndex  int
	ponName   string
	vlanName  string
	vlanID    int
	oltName   string
	running   bool
	disabled  bool
	onuCount  int
	rxPower   *float64
	currentDl *float64
	currentUl *float64
	peakDl    *float64
	peakUl    *float64
	avgDl     *float64
	avgUl     *float64
	// rateReason: alasan laju null (kosong bila laju nyata ada).
	rateReason string
	rxTotal    float64
	txTotal    float64
	series     []vlanPoint
	// Arsip rollup 1 menit (rentang histori saja; live = nil).
	coveragePct *float64
	gapMinutes  *float64
	volumeBytes *float64
}

type vlanTraffic struct {
	polledAt       string
	mode           string
	rangeID        string
	totalActivePon int
	totalOnuOnline int
	totalDl        *float64
	totalUl        *float64
	items          []vlanItem
}

// TrafficVlans summary penuh Batch 14 (bentuk VlanPonTrafficSummary
// legacy, urutan kunci persis) dari mesin yang sama dengan peta.
func (s *PetaReadStore) TrafficVlans(ctx context.Context, rangeID string) (*Obj, error) {
	t, err := s.vlanPonTraffic(ctx, rangeID)
	if err != nil {
		return nil, err
	}
	items := make([]*Obj, len(t.items))
	for i, it := range t.items {
		series := make([]*Obj, len(it.series))
		for j, p := range it.series {
			so := NewObj()
			so.Set("timestamp", p.ts)
			so.Set("timeLabel", vlanTimeLabel(p.ts, t.rangeID))
			so.Set("downloadMbps", p.dl)
			so.Set("uploadMbps", p.ul)
			series[j] = so
		}
		var rx any
		if it.rxPower != nil {
			rx = *it.rxPower
		}
		o := NewObj()
		o.Set("ponIndex", it.ponIndex)
		o.Set("ponName", it.ponName)
		o.Set("vlanName", it.vlanName)
		o.Set("vlanId", it.vlanID)
		o.Set("oltName", it.oltName)
		o.Set("running", it.running)
		o.Set("disabled", it.disabled)
		o.Set("onuCount", it.onuCount)
		o.Set("rxPowerDbm", rx)
		o.Set("currentDownloadMbps", f64OrNil(it.currentDl))
		o.Set("currentUploadMbps", f64OrNil(it.currentUl))
		o.Set("peakDownloadMbps", f64OrNil(it.peakDl))
		o.Set("peakUploadMbps", f64OrNil(it.peakUl))
		o.Set("avgDownloadMbps", f64OrNil(it.avgDl))
		o.Set("avgUploadMbps", f64OrNil(it.avgUl))
		o.Set("rateReason", it.rateReason)
		o.Set("rxTotalBytes", it.rxTotal)
		o.Set("txTotalBytes", it.txTotal)
		o.Set("coveragePct", f64OrNil(it.coveragePct))
		o.Set("gapTerpanjangMenit", f64OrNil(it.gapMinutes))
		o.Set("volumeBytes", f64OrNil(it.volumeBytes))
		o.Set("series", series)
		items[i] = o
	}
	out := NewObj()
	out.Set("polledAt", t.polledAt)
	out.Set("mode", t.mode)
	out.Set("range", t.rangeID)
	out.Set("totalActivePon", t.totalActivePon)
	out.Set("totalOnuOnline", t.totalOnuOnline)
	out.Set("totalDownloadMbps", f64OrNil(t.totalDl))
	out.Set("totalUploadMbps", f64OrNil(t.totalUl))
	out.Set("items", items)
	return out, nil
}

// vlanTimeLabel WIB UTC+7 tetap persis formatTimeLabel legacy.
func vlanTimeLabel(ts float64, rangeID string) string {
	d := time.Unix(int64(ts)+7*3600, 0).UTC()
	switch rangeID {
	case "live":
		return fmt.Sprintf("%02d.%02d.%02d", d.Hour(), d.Minute(), d.Second())
	case "7d", "3d":
		return fmt.Sprintf("%02d/%02d %02d.%02d", d.Day(), int(d.Month()), d.Hour(), d.Minute())
	default:
		return fmt.Sprintf("%02d.%02d", d.Hour(), d.Minute())
	}
}

// vlanDemoMode resolusi env persis src/lib/env.ts: DASHBOARD_DATA
// dulu, alias DATA_MODE dummy/nyata; selain live/nyata = demo
// (bawaan zod demo). Compose mengisi live eksplisit dua sisi.
func vlanDemoMode() bool {
	mode := os.Getenv("DASHBOARD_DATA")
	if mode == "" {
		mode = os.Getenv("DATA_MODE")
	}
	return mode != "live" && mode != "nyata"
}

// Step histori dari rollup 1 menit (ACC 28 Des 2026): isi beda
// nyata per rentang, titik dibatasi ±60-336 per PON.
var vlanRangeSpecs = map[string][2]float64{
	"live": {300, 1},
	"1h":   {3600, 60},
	"6h":   {21600, 300},
	"12h":  {43200, 300},
	"24h":  {86400, 300},
	"3d":   {259200, 900},
	"7d":   {604800, 1800},
}

func round1(n float64) float64 { return JSRound(n*10) / 10 }

// f64OrNil: null JSON untuk laju yang belum terhitung, bukan 0 palsu.
func f64OrNil(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// vlanState cache proses (pengganti Map modul Next).
type vlanState struct {
	mu         sync.Mutex
	prev       map[string][3]float64 // rx, tx, timestampMs
	history    map[string][]vlanPoint
	rollupOnce sync.Once // ensure skema + backfill rollup 1 menit
}

func newVlanState() *vlanState {
	return &vlanState{
		prev:    map[string][3]float64{},
		history: map[string][]vlanPoint{},
	}
}

func (s *PetaReadStore) vlanPonTraffic(ctx context.Context, rangeID string) (*vlanTraffic, error) {
	now := s.now()
	nowMs := now.UnixMilli()
	nowSec := now.Unix()
	if vlanDemoMode() {
		// Mode demo tidak lagi mengarang angka PON (27 Des 2026):
		// kosong berlabel demo, frontend menampilkan — + alasan.
		return &vlanTraffic{
			polledAt: fase1.FormatISOms(time.UnixMilli(nowMs).UTC()),
			mode:     "demo", rangeID: rangeID, items: []vlanItem{},
		}, nil
	}

	var oltID, oltName string
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name FROM olts WHERE status = 'aktif' LIMIT 1`).
		Scan(&oltID, &oltName)
	if err != nil && !isNoRows(err) {
		return nil, err
	}
	hasOlt := err == nil
	type ponData struct {
		rx  *float64
		onu int
	}
	ponMap := map[int]ponData{}
	if hasOlt {
		rows, err := s.pool.Query(ctx, `
			SELECT pon_index, rx_power::float8, onu_online_count
			FROM olt_pon_ports WHERE olt_id = $1::uuid
			ORDER BY pon_index ASC`, oltID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var pon, onu int
			var rx *float64
			if err := rows.Scan(&pon, &rx, &onu); err != nil {
				rows.Close()
				return nil, err
			}
			ponMap[pon] = ponData{rx, onu}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	var routerID string
	err = s.pool.QueryRow(ctx, `
		SELECT id::text FROM routers WHERE status = 'aktif' LIMIT 1`).
		Scan(&routerID)
	if err != nil && !isNoRows(err) {
		return nil, err
	}
	ifaces := map[string]vlanIface{}
	if err == nil && s.router != nil {
		rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, rerr := s.router.Read(rctx, routerID, "/rest/interface", nil)
		cancel()
		if rerr == nil {
			ifaces = parseVlanIfaces(raw)
		}
	}
	var historical map[string][]vlanPoint
	var archiveStats map[string]vlanArchiveStats
	if rangeID != "live" {
		historical, archiveStats = s.historicalVlanArchive(ctx, rangeID, nowSec)
		if len(historical) == 0 {
			// Rollup belum terisi (backfill gagal/belum jalan):
			// arsip sampel lama tetap tampil, bukan kosong.
			historical = s.historicalVlanSeries(ctx, rangeID, nowSec)
		}
	}

	s.vlan.mu.Lock()
	defer s.vlan.mu.Unlock()
	items := []vlanItem{}
	var toRollup []vlanRollupDelta
	totalActivePon, totalOnu := 0, 0
	var totalDl, totalUl *float64
	for pon := 1; pon <= 6; pon++ {
		vlanName := fmt.Sprintf("vlan110%d", pon)
		vlanID := 1100 + pon
		ifc, hasIface := ifaces[vlanName]
		if !hasIface {
			// Nama nyata di router: vlan1101-PON1 (sufiks label PON).
			for name, cand := range ifaces {
				if strings.HasPrefix(name, vlanName+"-") {
					ifc, hasIface = cand, true
					break
				}
			}
		}
		pd := ponMap[pon]
		onuCount := pd.onu
		currRx, currTx := 0.0, 0.0
		if hasIface {
			currRx, currTx = ifc.rx, ifc.tx
		}
		cacheKey := "vlan:" + vlanName
		prev, hasPrev := s.vlan.prev[cacheKey]
		var liveHistory []vlanPoint
		for _, pt := range s.vlan.history[cacheKey] {
			if pt.dl <= 600 && pt.ul <= 150 {
				liveHistory = append(liveHistory, pt)
			}
		}
		if len(liveHistory) == 0 {
			points, lastRx, lastTx, lastTsMs, hasLast :=
				s.recentLiveVlanSamples(ctx, vlanName)
			if len(points) > 0 {
				liveHistory = points
			}
			if !hasPrev && hasLast {
				prev = [3]float64{lastRx, lastTx, lastTsMs}
				hasPrev = true
				s.vlan.prev[cacheKey] = prev
			}
		}
		var dl, ul *float64
		var deltaDlBytes, deltaUlBytes int64
		var deltaCoveredSec float64
		rateReason := ""
		switch {
		case !hasIface:
			rateReason = "interface VLAN tidak terbaca dari router"
		case !hasPrev || prev[1] <= 0 || prev[0] <= 0:
			rateReason = "menunggu sampel counter router berikutnya"
		default:
			deltaSec := (float64(nowMs) - prev[2]) / 1000
			switch {
			case deltaSec < 0.4 || deltaSec > 30:
				rateReason = "selang sampel counter tidak valid"
			case currTx < prev[1] || currRx < prev[0]:
				rateReason = "counter router reset, menunggu sampel berikutnya"
			default:
				calcDl := (currTx - prev[1]) * 8 / (deltaSec * 1e6)
				calcUl := (currRx - prev[0]) * 8 / (deltaSec * 1e6)
				if calcDl <= 600 && calcUl <= 150 {
					d := math.Max(0, round1(calcDl))
					u := math.Max(0, round1(calcUl))
					dl, ul = &d, &u
					if dlB, ulB, ok := counterDeltaBytes(prev[0], prev[1], currRx, currTx, deltaSec); ok {
						deltaDlBytes, deltaUlBytes, deltaCoveredSec = dlB, ulB, deltaSec
					}
				} else {
					rateReason = "laju di luar batas wajar, sampel ditolak"
				}
			}
		}
		s.vlan.prev[cacheKey] = [3]float64{currRx, currTx, float64(nowMs)}
		if dl != nil && ul != nil && deltaCoveredSec > 0 {
			toRollup = append(toRollup, vlanRollupDelta{
				vlan: vlanName, pon: pon,
				dlBytes: deltaDlBytes, ulBytes: deltaUlBytes,
				dlPeakMbps: *dl, ulPeakMbps: *ul,
				coveredSec: deltaCoveredSec})
		}
		if dl != nil && ul != nil && len(liveHistory) == 0 {
			liveHistory = append(liveHistory,
				vlanPoint{float64(nowSec), *dl, *ul})
		} else if dl != nil && ul != nil &&
			float64(nowSec) > liveHistory[len(liveHistory)-1].ts {
			liveHistory = append(liveHistory,
				vlanPoint{float64(nowSec), *dl, *ul})
			if len(liveHistory) > 60 {
				liveHistory = liveHistory[len(liveHistory)-60:]
			}
		}
		s.vlan.history[cacheKey] = liveHistory

		var series []vlanPoint
		if rangeID == "live" {
			series = liveHistory
		} else if dbPoints := historical[vlanName]; len(dbPoints) >= 1 {
			// Arsip hanya dari vlan_traffic_samples nyata; kosong =
			// kosong (frontend — + alasan), bukan interpolasi sinus.
			series = dbPoints
		}
		var peakDl, peakUl, avgDl, avgUl *float64
		if dl != nil && ul != nil {
			peakDl, peakUl, avgDl, avgUl = dl, ul, dl, ul
		}
		var coveragePct, gapMinutes, volumeBytes *float64
		if st, ok := archiveStats[vlanName]; ok && st.hasData {
			// Puncak dari peak bucket rollup, rata-rata dari total
			// byte ÷ durasi tercakup — bukan rata-rata titik grafik.
			pd, pu, ad, au := st.peakDl, st.peakUl, st.avgDl, st.avgUl
			peakDl, peakUl, avgDl, avgUl = &pd, &pu, &ad, &au
			cp, gm, vb := st.coveragePct, st.gapMinutes, st.volumeBytes
			coveragePct, gapMinutes, volumeBytes = &cp, &gm, &vb
		} else if len(series) > 0 {
			pd, pu := series[0].dl, series[0].ul
			var sumDl, sumUl float64
			for _, pt := range series {
				pd = math.Max(pd, pt.dl)
				pu = math.Max(pu, pt.ul)
				sumDl += pt.dl
				sumUl += pt.ul
			}
			ad := round1(sumDl / float64(len(series)))
			au := round1(sumUl / float64(len(series)))
			peakDl, peakUl, avgDl, avgUl = &pd, &pu, &ad, &au
		}
		name := oltName
		if !hasOlt {
			name = "HSGQ OLT"
		}
		if hasIface && ifc.running {
			totalActivePon++
		}
		totalOnu += onuCount
		if dl != nil && ul != nil {
			if totalDl == nil {
				d, u := *dl, *ul
				totalDl, totalUl = &d, &u
			} else {
				*totalDl += *dl
				*totalUl += *ul
			}
		}
		items = append(items, vlanItem{
			ponIndex: pon, ponName: fmt.Sprintf("PON %d", pon),
			vlanName: vlanName, vlanID: vlanID, oltName: name,
			running:  hasIface && ifc.running,
			disabled: hasIface && ifc.disabled,
			onuCount: onuCount, rxPower: pd.rx,
			currentDl: dl, currentUl: ul,
			peakDl: peakDl, peakUl: peakUl,
			avgDl: avgDl, avgUl: avgUl, rateReason: rateReason,
			rxTotal: currRx, txTotal: currTx,
			series:      series,
			coveragePct: coveragePct, gapMinutes: gapMinutes,
			volumeBytes: volumeBytes,
		})
	}
	// Arsip rollup 1 menit sesudah loop; live tidak ditulis per
	// detik lagi. Error ditelan: arsip gagal tidak menjatuhkan live.
	s.upsertVlanRollup(ctx, now, toRollup)
	return &vlanTraffic{
		polledAt: fase1.FormatISOms(time.UnixMilli(nowMs).UTC()),
		mode:     "live", rangeID: rangeID,
		totalActivePon: totalActivePon, totalOnuOnline: totalOnu,
		totalDl: totalDl, totalUl: totalUl,
		items: items,
	}, nil
}

func (s *PetaReadStore) historicalVlanSeries(ctx context.Context, rangeID string, nowSec int64) map[string][]vlanPoint {
	spec := vlanRangeSpecs[rangeID]
	step := int64(spec[1])
	from := time.Unix(nowSec-int64(spec[0]), 0).UTC()
	to := time.Unix(nowSec, 0).UTC()
	out := map[string][]vlanPoint{}
	rows, err := s.pool.Query(ctx, `
		SELECT vlan_name,
			(floor(extract(epoch FROM sampled_at))::bigint / $3::bigint)
				* $3::bigint AS bucket,
			round(avg(download_mbps)::numeric, 1)::float8,
			round(avg(upload_mbps)::numeric, 1)::float8
		FROM vlan_traffic_samples
		WHERE sampled_at >= $1 AND sampled_at <= $2
			AND download_mbps <= 600 AND upload_mbps <= 150
		GROUP BY vlan_name, bucket
		ORDER BY bucket ASC`, from, to, step)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var vlan string
		var bucket int64
		var dl, ul float64
		if err := rows.Scan(&vlan, &bucket, &dl, &ul); err != nil {
			return map[string][]vlanPoint{}
		}
		out[vlan] = append(out[vlan],
			vlanPoint{float64(bucket), dl, ul})
	}
	if rows.Err() != nil {
		return map[string][]vlanPoint{}
	}
	return out
}

func (s *PetaReadStore) recentLiveVlanSamples(ctx context.Context, vlanName string) ([]vlanPoint, float64, float64, float64, bool) {
	rows, err := s.pool.Query(ctx, `
		SELECT floor(extract(epoch FROM sampled_at))::bigint,
			download_mbps, upload_mbps, rx_bytes, tx_bytes
		FROM vlan_traffic_samples
		WHERE vlan_name = $1 AND download_mbps <= 600
			AND upload_mbps <= 150
		ORDER BY sampled_at DESC LIMIT 60`, vlanName)
	if err != nil {
		return nil, 0, 0, 0, false
	}
	defer rows.Close()
	type raw struct {
		ts     int64
		dl, ul float64
		rx, tx int64
	}
	var raws []raw
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.ts, &r.dl, &r.ul, &r.rx, &r.tx); err != nil {
			return nil, 0, 0, 0, false
		}
		raws = append(raws, r)
	}
	if rows.Err() != nil || len(raws) == 0 {
		return nil, 0, 0, 0, false
	}
	last := raws[0]
	points := make([]vlanPoint, len(raws))
	for i, r := range raws {
		points[len(raws)-1-i] = vlanPoint{float64(r.ts), r.dl, r.ul}
	}
	return points, float64(last.rx), float64(last.tx),
		float64(last.ts) * 1000, true
}

type vlanIface struct {
	running, disabled bool
	rx, tx            float64
}

// parseVlanIfaces memetakan /rest/interface persis legacy:
// type vlan atau nama berawalan vlan110, kunci nama lowercase,
// duplikat terakhir menang. Item null membuat toInterface legacy
// melempar dan seluruh bacaan router ditelan jadi daftar kosong
// (gerbang korpus Batch 14); item non-objek lain dilewati.
func parseVlanIfaces(raw []byte) map[string]vlanIface {
	ifaces := map[string]vlanIface{}
	parsed, err := ParseJSJSON(raw)
	if err != nil {
		return ifaces
	}
	arr, ok := parsed.([]any)
	if !ok {
		return ifaces
	}
	for _, item := range arr {
		if item == nil {
			return map[string]vlanIface{}
		}
		o, ok := item.(*Obj)
		if !ok {
			continue
		}
		name := objStr(o, "name")
		typ := objStr(o, "type")
		if typ == "vlan" || strings.HasPrefix(name, "vlan110") {
			ifaces[JSLower(name)] = vlanIface{
				running:  routerBool(o, "running"),
				disabled: routerBool(o, "disabled"),
				rx:       routerNum(o, "rx-byte"),
				tx:       routerNum(o, "tx-byte"),
			}
		}
	}
	return ifaces
}

// routerBool/Num = bool()/num() klien MikroTik legacy atas JSON
// RouterOS (boolean string "true"/"false", angka string).
func routerBool(o *Obj, key string) bool {
	v, ok := o.Get(key)
	if !ok {
		return false
	}
	if b, isBool := v.(bool); isBool {
		return b
	}
	return v == "true"
}

func routerNum(o *Obj, key string) float64 {
	v, ok := o.Get(key)
	if !ok {
		return 0
	}
	n := JSNumberOf(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	return n
}
