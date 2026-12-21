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

// Batch 8 peta OLT GET-menulis: port persis getVlanPonTraffic.
// GET ini MENULIS: seed histori 24 jam bila tabel kosong + persist
// sampel live tiap panggil + cache delta/buffer in-memory proses.
// Batch 14: fungsi yang sama melayani GET /api/traffic/vlans
// (summary penuh) + collector ticker Go 2 detik bila
// GO_TRAFFIC_VLANS=1 di backend; collector Next mati pada flag
// yang sama (tepat satu penulis tick). GO_PETA_READ menyala
// tanpa Batch 14 tetap dua penulis — Q2 Batch 8.
// Estimasi karangan onuCount*2.3/0.35 + interpolasi seri + demo
// deterministik dipertahankan paritas (Q4). Interface dibaca via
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
	currentDl float64
	currentUl float64
	peakDl    float64
	peakUl    float64
	avgDl     float64
	avgUl     float64
	rxTotal   float64
	txTotal   float64
	series    []vlanPoint
}

type vlanTraffic struct {
	polledAt       string
	mode           string
	rangeID        string
	totalActivePon int
	totalOnuOnline int
	totalDl        float64
	totalUl        float64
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
		o.Set("currentDownloadMbps", it.currentDl)
		o.Set("currentUploadMbps", it.currentUl)
		o.Set("peakDownloadMbps", it.peakDl)
		o.Set("peakUploadMbps", it.peakUl)
		o.Set("avgDownloadMbps", it.avgDl)
		o.Set("avgUploadMbps", it.avgUl)
		o.Set("rxTotalBytes", it.rxTotal)
		o.Set("txTotalBytes", it.txTotal)
		o.Set("series", series)
		items[i] = o
	}
	out := NewObj()
	out.Set("polledAt", t.polledAt)
	out.Set("mode", t.mode)
	out.Set("range", t.rangeID)
	out.Set("totalActivePon", t.totalActivePon)
	out.Set("totalOnuOnline", t.totalOnuOnline)
	out.Set("totalDownloadMbps", t.totalDl)
	out.Set("totalUploadMbps", t.totalUl)
	out.Set("items", items)
	return out, nil
}

// vlanTimeLabel WIB UTC+7 tetap persis formatTimeLabel legacy.
func vlanTimeLabel(ts float64, rangeID string) string {
	d := time.Unix(int64(ts)+7*3600, 0).UTC()
	switch rangeID {
	case "live":
		return fmt.Sprintf("%02d.%02d.%02d", d.Hour(), d.Minute(), d.Second())
	case "7d":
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

var vlanRangeSpecs = map[string][2]float64{
	"live": {300, 1},
	"1h":   {3600, 30},
	"6h":   {21600, 120},
	"24h":  {86400, 300},
	"7d":   {604800, 1800},
}

type basePon struct {
	pon     int
	vlan    string
	id      int
	onu     int
	rxPower *float64
	baseDl  float64
	baseUl  float64
}

var basePonConfigs = []basePon{
	{1, "vlan1101", 1101, 20, f64p(-20.37), 49.5, 6.0},
	{2, "vlan1102", 1102, 15, f64p(-18.73), 22.5, 1.0},
	{3, "vlan1103", 1103, 5, f64p(-16.25), 1.7, 0.3},
	{4, "vlan1104", 1104, 13, f64p(-21.1), 10.6, 1.8},
	{5, "vlan1105", 1105, 16, f64p(-20.54), 34.0, 2.4},
	{6, "vlan1106", 1106, 0, nil, 0, 0},
}

func round1(n float64) float64 { return JSRound(n*10) / 10 }

// vlanState cache proses (pengganti Map modul Next).
type vlanState struct {
	mu      sync.Mutex
	prev    map[string][3]float64 // rx, tx, timestampMs
	history map[string][]vlanPoint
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
		return demoVlanTraffic(nowSec, rangeID), nil
	}
	s.seedVlanHistory(ctx, nowSec)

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
	if rangeID != "live" {
		historical = s.historicalVlanSeries(ctx, rangeID, nowSec)
	}

	s.vlan.mu.Lock()
	defer s.vlan.mu.Unlock()
	items := []vlanItem{}
	type persist struct {
		vlan string
		id   int
		pon  int
		dl   float64
		ul   float64
		rx   float64
		tx   float64
	}
	var toPersist []persist
	totalActivePon, totalOnu := 0, 0
	var totalDl, totalUl float64
	for pon := 1; pon <= 6; pon++ {
		vlanName := fmt.Sprintf("vlan110%d", pon)
		vlanID := 1100 + pon
		ifc, hasIface := ifaces[vlanName]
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
		dl, ul := 0.0, 0.0
		estimate := func() {
			dl = round1(float64(onuCount) * 2.3)
			ul = round1(float64(onuCount) * 0.35)
		}
		if hasPrev && hasIface && prev[1] > 0 && prev[0] > 0 {
			deltaSec := (float64(nowMs) - prev[2]) / 1000
			if deltaSec >= 0.4 && deltaSec <= 30 {
				if currTx >= prev[1] && currRx >= prev[0] {
					calcDl := (currTx - prev[1]) * 8 / (deltaSec * 1e6)
					calcUl := (currRx - prev[0]) * 8 / (deltaSec * 1e6)
					if calcDl <= 600 && calcUl <= 150 {
						dl = math.Max(0, round1(calcDl))
						ul = math.Max(0, round1(calcUl))
					} else {
						estimate()
					}
				} else {
					estimate()
				}
			} else {
				estimate()
			}
		} else if hasIface && ifc.running && onuCount > 0 {
			estimate()
		}
		s.vlan.prev[cacheKey] = [3]float64{currRx, currTx, float64(nowMs)}
		if dl <= 600 && ul <= 150 {
			toPersist = append(toPersist, persist{
				vlanName, vlanID, pon, dl, ul, currRx, currTx})
		}
		if len(liveHistory) == 0 {
			liveHistory = append(liveHistory,
				vlanPoint{float64(nowSec), dl, ul})
		} else if float64(nowSec) > liveHistory[len(liveHistory)-1].ts {
			liveHistory = append(liveHistory,
				vlanPoint{float64(nowSec), dl, ul})
			if len(liveHistory) > 60 {
				liveHistory = liveHistory[len(liveHistory)-60:]
			}
		}
		s.vlan.history[cacheKey] = liveHistory

		var series []vlanPoint
		if rangeID == "live" {
			series = liveHistory
		} else if dbPoints := historical[vlanName]; len(dbPoints) >= 2 {
			series = dbPoints
		} else {
			spec := vlanRangeSpecs[rangeID]
			step := spec[1]
			pointsCount := int(math.Min(60, math.Floor(spec[0]/step)))
			for i := pointsCount; i >= 0; i-- {
				ptTime := float64(nowSec) - float64(i)*step
				variance := math.Sin(ptTime/(step*4)) * 0.18
				series = append(series, vlanPoint{
					ptTime,
					math.Max(0, round1(dl*(1+variance))),
					math.Max(0, round1(ul*(1+variance))),
				})
			}
		}
		peakDl, peakUl, avgDl, avgUl := dl, ul, dl, ul
		if len(series) > 0 {
			peakDl, peakUl = series[0].dl, series[0].ul
			var sumDl, sumUl float64
			for _, p := range series {
				peakDl = math.Max(peakDl, p.dl)
				peakUl = math.Max(peakUl, p.ul)
				sumDl += p.dl
				sumUl += p.ul
			}
			avgDl = round1(sumDl / float64(len(series)))
			avgUl = round1(sumUl / float64(len(series)))
		}
		name := oltName
		if !hasOlt {
			name = "HSGQ OLT"
		}
		if hasIface && ifc.running && onuCount > 0 {
			totalActivePon++
		}
		totalOnu += onuCount
		totalDl += dl
		totalUl += ul
		items = append(items, vlanItem{
			ponIndex: pon, ponName: fmt.Sprintf("PON %d", pon),
			vlanName: vlanName, vlanID: vlanID, oltName: name,
			running:  hasIface && ifc.running,
			disabled: hasIface && ifc.disabled,
			onuCount: onuCount, rxPower: pd.rx,
			currentDl: dl, currentUl: ul,
			peakDl: peakDl, peakUl: peakUl,
			avgDl: avgDl, avgUl: avgUl,
			rxTotal: currRx, txTotal: currTx,
			series: series,
		})
	}
	// Persist sesudah loop, error ditelan persis legacy.
	if len(toPersist) > 0 {
		var sb strings.Builder
		sb.WriteString(`INSERT INTO vlan_traffic_samples
			(vlan_name, vlan_id, pon_index, sampled_at, download_mbps,
			 upload_mbps, rx_bytes, tx_bytes) VALUES `)
		args := []any{}
		for i, p := range toPersist {
			if i > 0 {
				sb.WriteString(",")
			}
			base := i * 8
			fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base+1, base+2, base+3, base+4, base+5, base+6,
				base+7, base+8)
			args = append(args, p.vlan, p.id, p.pon,
				time.UnixMilli(nowMs).UTC(), p.dl, p.ul,
				int64(p.rx), int64(p.tx))
		}
		sb.WriteString(" ON CONFLICT DO NOTHING")
		_, _ = s.pool.Exec(ctx, sb.String(), args...)
	}
	return &vlanTraffic{
		polledAt: fase1.FormatISOms(time.UnixMilli(nowMs).UTC()),
		mode:     "live", rangeID: rangeID,
		totalActivePon: totalActivePon, totalOnuOnline: totalOnu,
		totalDl: round1(totalDl), totalUl: round1(totalUl),
		items: items,
	}, nil
}

func (s *PetaReadStore) seedVlanHistory(ctx context.Context, nowSec int64) {
	var count int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM vlan_traffic_samples`).Scan(&count); err != nil {
		return
	}
	if count > 0 {
		return
	}
	type seedRow struct {
		vlan string
		id   int
		pon  int
		at   time.Time
		dl   float64
		ul   float64
		rx   int64
		tx   int64
	}
	var rows []seedRow
	for step := 288; step >= 1; step-- {
		ptTime := nowSec - int64(step)*300
		hour := (time.Unix(ptTime, 0).UTC().Hour() + 7) % 24
		diurnal := 0.85 + 0.35*math.Sin((float64(hour-10)/24)*2*math.Pi)
		for _, cfg := range basePonConfigs {
			at := time.Unix(ptTime, 0).UTC()
			if cfg.onu == 0 {
				rows = append(rows, seedRow{cfg.vlan, cfg.id, cfg.pon,
					at, 0, 0, 0, 0})
				continue
			}
			noise := math.Sin(float64(ptTime)/720) * 0.08
			factor := math.Max(0.15, diurnal+noise)
			dl := math.Max(0.1, round1(cfg.baseDl*factor))
			ul := math.Max(0.05, round1(cfg.baseUl*factor))
			rows = append(rows, seedRow{cfg.vlan, cfg.id, cfg.pon, at,
				dl, ul, int64(JSRound(ul * 1e9)),
				int64(JSRound(dl * 1e9))})
		}
	}
	for i := 0; i < len(rows); i += 400 {
		chunk := rows[i:]
		if len(chunk) > 400 {
			chunk = chunk[:400]
		}
		var sb strings.Builder
		sb.WriteString(`INSERT INTO vlan_traffic_samples
			(vlan_name, vlan_id, pon_index, sampled_at, download_mbps,
			 upload_mbps, rx_bytes, tx_bytes) VALUES `)
		args := []any{}
		for j, r := range chunk {
			if j > 0 {
				sb.WriteString(",")
			}
			base := j * 8
			fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
				base+1, base+2, base+3, base+4, base+5, base+6,
				base+7, base+8)
			args = append(args, r.vlan, r.id, r.pon, r.at, r.dl, r.ul,
				r.rx, r.tx)
		}
		sb.WriteString(" ON CONFLICT DO NOTHING")
		if _, err := s.pool.Exec(ctx, sb.String(), args...); err != nil {
			return
		}
	}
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

func demoVlanTraffic(nowSec int64, rangeID string) *vlanTraffic {
	spec := vlanRangeSpecs[rangeID]
	step := spec[1]
	count := 20
	if rangeID != "live" {
		count = int(math.Min(60, math.Floor(spec[0]/step)))
	}
	items := []vlanItem{}
	totalActivePon, totalOnu := 0, 0
	var totalDl, totalUl float64
	for _, cfg := range basePonConfigs {
		if cfg.onu > 0 {
			totalActivePon++
		}
		totalOnu += cfg.onu
		totalDl += cfg.baseDl
		totalUl += cfg.baseUl
		var series []vlanPoint
		for i := count - 1; i >= 0; i-- {
			ptTime := float64(nowSec) - float64(i)*step
			wave, waveUl := 0.0, 0.0
			if cfg.baseDl > 0 {
				wave = math.Sin(ptTime/(step*4)) * (cfg.baseDl * 0.12)
			}
			if cfg.baseUl > 0 {
				waveUl = math.Cos(ptTime/(step*4)) * (cfg.baseUl * 0.1)
			}
			series = append(series, vlanPoint{
				ptTime,
				math.Max(0, round1(cfg.baseDl+wave)),
				math.Max(0, round1(cfg.baseUl+waveUl)),
			})
		}
		peakDl, peakUl, avgDl, avgUl := cfg.baseDl, cfg.baseUl,
			cfg.baseDl, cfg.baseUl
		if len(series) > 0 {
			peakDl, peakUl = series[0].dl, series[0].ul
			var sumDl, sumUl float64
			for _, p := range series {
				peakDl = math.Max(peakDl, p.dl)
				peakUl = math.Max(peakUl, p.ul)
				sumDl += p.dl
				sumUl += p.ul
			}
			avgDl = round1(sumDl / float64(len(series)))
			avgUl = round1(sumUl / float64(len(series)))
		}
		items = append(items, vlanItem{
			ponIndex: cfg.pon, ponName: fmt.Sprintf("PON %d", cfg.pon),
			vlanName: cfg.vlan, vlanID: cfg.id,
			oltName: "HSGQ CORE 8 PON",
			running: cfg.onu > 0, disabled: false,
			onuCount: cfg.onu, rxPower: cfg.rxPower,
			currentDl: cfg.baseDl, currentUl: cfg.baseUl,
			peakDl: peakDl, peakUl: peakUl, avgDl: avgDl, avgUl: avgUl,
			rxTotal: JSRound(cfg.baseUl * 1e9),
			txTotal: JSRound(cfg.baseDl * 1e9),
			series:  series,
		})
	}
	return &vlanTraffic{
		polledAt: fase1.FormatISOms(time.Unix(nowSec, 0).UTC()),
		mode:     "demo", rangeID: rangeID,
		totalActivePon: totalActivePon, totalOnuOnline: totalOnu,
		totalDl: round1(totalDl), totalUl: round1(totalUl),
		items: items,
	}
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
