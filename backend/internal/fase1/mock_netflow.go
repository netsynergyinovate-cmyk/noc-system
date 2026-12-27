package fase1

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Port persis bagian mock deterministik src/lib/dashboard/netflow.ts yang
// dipakai endpoint Fase 1. Perilaku mock saat tabel kosong di mode live
// dipertahankan apa adanya (keputusan produk terpisah, rencana §3.4).

var flowRangeSeconds = map[string]int64{
	"1h": 3600, "6h": 21600, "12h": 43200, "24h": 86400, "3d": 259200, "7d": 604800,
}

var flowHistoryStepSeconds = map[string]int64{
	"1h": 60, "6h": 300, "12h": 600, "24h": 900, "3d": 3600, "7d": 7200,
}

type mockApp struct {
	app      string
	protocol string
	port     int
	weight   int
}

var mockApps = []mockApp{
	{"HTTPS", "TCP", 443, 30},
	{"YouTube", "TCP", 443, 18},
	{"TikTok", "TCP", 443, 12},
	{"DNS", "UDP", 53, 10},
	{"Steam", "UDP", 27015, 6},
	{"HTTP", "TCP", 80, 8},
	{"WhatsApp", "TCP", 5222, 8},
	{"ICMP", "ICMP", 0, 4},
	{"QUIC", "UDP", 443, 4},
}

const mockTotalWeight = 100 // jumlah bobot APPS legacy

const (
	mockSlotSeconds  = 300
	mockFlowsPerSlot = 2
)

// mulberry32 persis rng() legacy; aritmetika uint32 membungkus sama
// dengan Math.imul.
type mulberry32 struct{ a uint32 }

func (r *mulberry32) next() float64 {
	r.a += 0x6d2b79f5
	t := r.a
	t = (t ^ (t >> 15)) * (t | 1)
	t ^= t + (t^(t>>7))*(t|61)
	return float64(t^(t>>14)) / 4294967296
}

func flowInSlot(slot, n int64) NetflowRecord {
	r := &mulberry32{a: uint32(slot*7 + n*104729 + 1)}
	pick := r.next() * mockTotalWeight
	app := mockApps[0]
	for _, a := range mockApps {
		pick -= float64(a.weight)
		if pick < 0 {
			app = a
			break
		}
	}
	durationSec := int64(1 + math.Floor(r.next()*240))
	startedAt := slot*mockSlotSeconds + int64(math.Floor(r.next()*(mockSlotSeconds-1)))
	factor := 1.0
	if app.app == "DNS" {
		factor = 0.01
	}
	bytesVal := math.Floor(math.Pow(2, 12+r.next()*18) * factor)
	srcIP := fmt.Sprintf("10.%d.%d.%d",
		10+int(math.Floor(r.next()*5)),
		int(math.Floor(r.next()*250)),
		2+int(math.Floor(r.next()*250)))
	srcPort := 1024 + int(math.Floor(r.next()*60000))
	dstFirst := []int{8, 13, 31, 104, 142, 172}[int(math.Floor(r.next()*6))]
	dstIP := fmt.Sprintf("%d.%d.%d.%d", dstFirst,
		int(math.Floor(r.next()*250)),
		int(math.Floor(r.next()*250)),
		1+int(math.Floor(r.next()*250)))
	packets := int64(math.Max(1, jsRound(bytesVal/(500+r.next()*900))))
	return NetflowRecord{
		ID:          fmt.Sprintf("flow-%d-%d", slot, n),
		RouterID:    "router-1",
		RouterName:  "RTR-Core",
		SrcIP:       srcIP,
		SrcPort:     srcPort,
		DstIP:       dstIP,
		DstPort:     app.port,
		Protocol:    app.protocol,
		App:         app.app,
		Bytes:       int64(math.Max(64, bytesVal)),
		Packets:     packets,
		StartedAt:   startedAt,
		DurationSec: durationSec,
		EndedAt:     startedAt + durationSec,
	}
}

// mockNetflow: semua flow berakhir dalam windowSeconds terakhir, terbaru dulu.
func mockNetflow(now, windowSeconds int64) []NetflowRecord {
	out := []NetflowRecord{}
	first := floorDiv(now-windowSeconds-300, mockSlotSeconds)
	last := floorDiv(now, mockSlotSeconds)
	for slot := first; slot <= last; slot++ {
		for n := int64(0); n < mockFlowsPerSlot; n++ {
			f := flowInSlot(slot, n)
			if f.EndedAt > now-windowSeconds && f.EndedAt <= now {
				out = append(out, f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].EndedAt != out[j].EndedAt {
			return out[i].EndedAt > out[j].EndedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// MockNetflowFlows meniru getNetflowFlows(now, range).
func MockNetflowFlows(now int64, rangeStr string) []NetflowRecord {
	return mockNetflow(now, flowRangeSeconds[rangeStr])
}

// AppForPort: cocok pertama menurut urutan APPS; ICMP selain itu "ICMP",
// sisanya "Lainnya".
func AppForPort(protocol string, dstPort int) string {
	for _, a := range mockApps {
		if a.protocol == protocol && a.port == dstPort {
			return a.app
		}
	}
	if protocol == "ICMP" {
		return "ICMP"
	}
	return "Lainnya"
}

func filterFlows(flows []NetflowRecord, rangeStr, routerID, protocol string, now int64) []NetflowRecord {
	from := now - flowRangeSeconds[rangeStr]
	out := make([]NetflowRecord, 0, len(flows))
	for _, f := range flows {
		if f.EndedAt <= from || f.EndedAt > now {
			continue
		}
		if routerID != "" && f.RouterID != routerID {
			continue
		}
		if protocol != "" && f.Protocol != protocol {
			continue
		}
		out = append(out, f)
	}
	return out
}

func topFlows(flows []NetflowRecord, limit int) []NetflowRecord {
	out := make([]NetflowRecord, len(flows))
	copy(out, flows)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].ID < out[j].ID
	})
	if limit < len(out) {
		out = out[:limit]
	}
	return out
}

// SelectTopFlows meniru selectTopFlows legacy (sumber mock).
func SelectTopFlows(flows []NetflowRecord, params NetflowQuery, now int64) TopFlowsResult {
	rangeStr := params.Range
	if rangeStr == "" {
		rangeStr = "1h"
	}
	protocol := ""
	if params.Protocol != "" && params.Protocol != "ALL" {
		protocol = params.Protocol
	}
	app := strings.ToLower(JSTrim(params.App))
	filtered := filterFlows(flows, rangeStr, params.RouterID, protocol, now)
	if app != "" {
		kept := filtered[:0]
		for _, f := range filtered {
			if strings.ToLower(f.App) == app {
				kept = append(kept, f)
			}
		}
		filtered = kept
	}
	q := strings.ToLower(JSTrim(params.Q))
	if q != "" {
		kept := make([]NetflowRecord, 0, len(filtered))
		for _, f := range filtered {
			if strings.Contains(f.SrcIP, q) || strings.Contains(f.DstIP, q) ||
				strconv.Itoa(f.SrcPort) == q || strconv.Itoa(f.DstPort) == q {
				kept = append(kept, f)
			}
		}
		filtered = kept
	}
	limit := params.Limit
	if limit == 0 {
		limit = 50
	}
	top := topFlows(filtered, limit)
	if top == nil {
		top = []NetflowRecord{}
	}
	res := TopFlowsResult{Flows: top}
	for _, f := range top {
		res.TotalBytes += f.Bytes
		res.TotalPackets += f.Packets
	}
	return res
}

type flowHistoryItem struct {
	endedAt int64
	bytes   float64
	packets float64
	app     string
}

// maxByBytes: seri -> kunci leksikografis terkecil.
func maxByBytes(m map[string]float64) string {
	best := ""
	bestBytes := -1.0
	for k, v := range m {
		if v > bestBytes || (v == bestBytes && best != "" && k < best) {
			best = k
			bestBytes = v
		}
	}
	return best
}

// buildFlowHistory meniru buildFlowHistory legacy.
func buildFlowHistory(items []flowHistoryItem, rangeStr string, now int64) FlowHistory {
	seconds := flowRangeSeconds[rangeStr]
	step := flowHistoryStepSeconds[rangeStr]
	n := int(seconds / step)
	from := now - seconds
	bytesArr := make([]float64, n)
	packetsArr := make([]float64, n)
	apps := make([]map[string]float64, n)
	for i := range apps {
		apps[i] = map[string]float64{}
	}
	for _, f := range items {
		if f.endedAt <= from || f.endedAt > now {
			continue
		}
		i := int(math.Ceil(float64(f.endedAt-from)/float64(step))) - 1
		if i > n-1 {
			i = n - 1
		}
		bytesArr[i] += f.bytes
		packetsArr[i] += f.packets
		apps[i][f.app] += f.bytes
	}
	points := make([]FlowHistoryPoint, n)
	for i := range points {
		points[i] = FlowHistoryPoint{
			At:            from + int64(i+1)*step,
			BytesPerSec:   bytesArr[i] / float64(step),
			PacketsPerSec: packetsArr[i] / float64(step),
			TopApp:        maxByBytes(apps[i]),
		}
	}
	return FlowHistory{Range: rangeStr, Points: points}
}

// mockNetflowTimeline meniru getNetflowTimeline legacy.
func mockNetflowTimeline(now int64, rangeStr, routerID, protocol string) FlowHistory {
	proto := ""
	if protocol != "" && protocol != "ALL" {
		proto = protocol
	}
	flows := filterFlows(MockNetflowFlows(now, rangeStr), rangeStr, routerID, proto, now)
	items := make([]flowHistoryItem, len(flows))
	for i, f := range flows {
		items[i] = flowHistoryItem{endedAt: f.EndedAt, bytes: float64(f.Bytes), packets: float64(f.Packets), app: f.App}
	}
	return buildFlowHistory(items, rangeStr, now)
}
