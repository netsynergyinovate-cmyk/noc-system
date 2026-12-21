package fase1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoDB: pool database tidak terkonfigurasi. Dipetakan per endpoint
// sesuai semantik legacy, bukan 503 baru.
var ErrNoDB = errors.New("fase1: database tidak terkonfigurasi")

// Service mengorkestrasi endpoint Fase 1 di atas Repository + gateway
// router. Aman dipakai bersamaan.
type Service struct {
	// Now adalah jam injeksi (bawaan time.Now).
	Now func() time.Time
	// Dial mengukur latensi TCP (bawaan net.Dialer). Tes mengisinya.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)

	repo        Repository
	routers     RouterReader
	defaultDemo bool
	logger      *slog.Logger

	latencyMu     sync.Mutex
	latencyCache  *LatencyData
	latencyCached time.Time // waktu pengukuran dimulai

	ifaceMu    sync.Mutex
	ifaceCache map[string]interfaceReading
}

type interfaceReading struct {
	rxByte float64
	txByte float64
	tsMs   int64
}

// NewService merakit service dari pool yang sama dengan main.go. Pool nil
// tetap membuat service (repository ErrNoDB) agar semantik error per
// endpoint yang memutuskan.
func NewService(pool *pgxpool.Pool, routers RouterReader, dashboardMode string, logger *slog.Logger) *Service {
	return NewServiceWithRepository(NewPGStore(pool), routers, dashboardMode, logger)
}

// NewServiceWithRepository seperti NewService dengan repository eksplisit
// (tes fake source).
func NewServiceWithRepository(repo Repository, routers RouterReader, dashboardMode string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Service{
		Now:         time.Now,
		repo:        repo,
		routers:     routers,
		defaultDemo: dashboardMode == "demo",
		logger:      logger,
		ifaceCache:  map[string]interfaceReading{},
	}
}

// Demo menyelesaikan mode dari header X-Dashboard-Mode proxy Next (hanya
// pemegang tiket fase1:proxy yang bisa menyetelnya): nilai sah menang,
// selain itu mode bawaan konfigurasi Go.
func (s *Service) Demo(header string) bool {
	switch header {
	case "demo":
		return true
	case "live":
		return false
	default:
		return s.defaultDemo
	}
}

// NowTime adalah jam service saat ini.
func (s *Service) NowTime() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) nowSec() int64 {
	return floorDiv(s.NowTime().UnixMilli(), 1000)
}

// --- setup/status ---

func (s *Service) Setup(ctx context.Context, demo bool) (SetupData, error) {
	routers, olts, err := s.repo.ConnectedDevices(ctx)
	if err != nil {
		return SetupData{}, err
	}
	hasDevices := routers+olts > 0
	canEnter := demo || hasDevices
	redirect := "/setup"
	if canEnter {
		redirect = "/app"
	}
	return SetupData{
		IsDemo:            demo,
		Connected:         ConnectedDevices{Routers: routers, Olts: olts},
		HasDevices:        hasDevices,
		CanEnterDashboard: canEnter,
		RedirectURL:       redirect,
	}, nil
}

// --- audit ---

func clampAuditLimit(limit, max int) int {
	// clampAuditLimit legacy: Math.min(Math.max(Math.trunc(limit) || 50, 1), max)
	if limit == 0 {
		limit = 50
	}
	if limit < 1 {
		limit = 1
	}
	if limit > max {
		limit = max
	}
	return limit
}

// AuditEntries meniru getAuditEntries: DB gagal -> daftar kosong (200).
func (s *Service) AuditEntries(ctx context.Context, q AuditListQuery) []AuditEntry {
	beforeSec := float64(s.nowSec())
	if q.BeforeSec != nil {
		beforeSec = *q.BeforeSec
	}
	// new Date(beforeSec*1000) tidak valid di luar ±8,64e15 ms; query
	// legacy lalu gagal dan ditelan menjadi []. Tahun >= 10000 juga
	// gagal di driver pg legacy (ISO bertahun 6 digit ditolak
	// PostgreSQL) dan ditelan sama: before milidetik yang dikirim
	// klien sebagai detik menghasilkan [] di legacy, bukan semua
	// entri. Batas 253402300800 = 10000-01-01T00:00:00Z (gerbang
	// korpus Batch 13).
	if math.IsNaN(beforeSec) || math.Abs(beforeSec*1000) > 8.64e15 ||
		beforeSec >= 253402300800 {
		return []AuditEntry{}
	}
	before := time.UnixMilli(int64(beforeSec * 1000)).UTC()
	rows, err := s.repo.AuditRows(ctx, AuditRowsQuery{
		Limit:  clampAuditLimit(q.Limit, 500),
		Before: &before,
		Action: q.Action,
		UserID: q.UserID,
		Q:      q.Q,
	})
	if err != nil {
		s.logger.Warn("fase1 audit gagal dibaca", "errorClass", fmt.Sprintf("%T", err))
		return []AuditEntry{}
	}
	entries := make([]AuditEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, auditEntryFromRow(r))
	}
	return entries
}

func auditEntryFromRow(r AuditRow) AuditEntry {
	actorName := ""
	if r.ActorName != nil {
		actorName = *r.ActorName
	}
	if actorName == "" && r.ActorEmail != nil {
		actorName = *r.ActorEmail
	}
	if actorName == "" {
		if r.UserID != nil && *r.UserID != "" {
			actorName = "Operator"
		} else {
			actorName = "Sistem"
		}
	}
	summary := ""
	changes := json.RawMessage("[]")
	if len(r.Detail) > 0 {
		var detail map[string]json.RawMessage
		if err := json.Unmarshal(r.Detail, &detail); err == nil {
			if raw, ok := detail["summary"]; ok {
				var str string
				if err := json.Unmarshal(raw, &str); err == nil && str != "" {
					summary = str
				}
			}
			if raw, ok := detail["changes"]; ok {
				trimmed := bytes.TrimSpace(raw)
				if len(trimmed) > 0 && trimmed[0] == '[' {
					var buf bytes.Buffer
					if err := json.Compact(&buf, raw); err == nil {
						changes = buf.Bytes()
					}
				}
			}
		}
	}
	if summary == "" {
		summary = actorName + " melakukan " + r.Action + " pada " + r.Target
	}
	actorID := "system"
	if r.UserID != nil && *r.UserID != "" {
		actorID = *r.UserID
	}
	return AuditEntry{
		ID:      r.ID,
		At:      floorDiv(r.CreatedAt.UnixMilli(), 1000),
		Actor:   AuditActor{ID: actorID, Name: actorName},
		Action:  r.Action,
		Target:  r.Target,
		Summary: summary,
		Changes: changes,
	}
}

// AuditExportRows meniru listAuditLogs untuk export: DB gagal -> error
// (500), beda dari daftar audit.
func (s *Service) AuditExportRows(ctx context.Context, q AuditExportQuery) ([]AuditRow, error) {
	return s.repo.AuditRows(ctx, AuditRowsQuery{
		Limit:  clampAuditLimit(q.Limit, 5000),
		Before: q.Before,
		Action: q.Action,
		UserID: q.UserID,
		Q:      q.Q,
	})
}

// --- netflow ---

const netflowFreshMs = 15 * 60 * 1000

func (s *Service) NetflowFlows(ctx context.Context, demo bool, q NetflowQuery) (TopFlowsResult, error) {
	rangeStr := q.Range
	if rangeStr == "" {
		rangeStr = "1h"
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	nowMs := s.NowTime().UnixMilli()
	nowSec := floorDiv(nowMs, 1000)
	mock := func() TopFlowsResult {
		params := q
		params.Range = rangeStr
		params.Limit = limit
		return SelectTopFlows(MockNetflowFlows(nowSec, rangeStr), params, nowSec)
	}
	if demo {
		return mock(), nil
	}
	protocol := ""
	if q.Protocol != "" && q.Protocol != "ALL" {
		protocol = q.Protocol
	}
	appFilter := strings.ToLower(JSTrim(q.App))
	fetchLimit := limit
	if appFilter != "" {
		fetchLimit = 5000
	}
	rows, err := s.repo.NetflowFlows(ctx, NetflowFlowsQuery{
		Since:    time.UnixMilli(nowMs - flowRangeSeconds[rangeStr]*1000).UTC(),
		RouterID: q.RouterID,
		Protocol: protocol,
		Q:        JSTrim(q.Q),
		Limit:    fetchLimit,
	})
	if err != nil {
		return TopFlowsResult{}, err
	}
	if len(rows) == 0 {
		any, err := s.repo.NetflowAny(ctx)
		if err != nil {
			return TopFlowsResult{}, err
		}
		if !any {
			return mock(), nil
		}
		return TopFlowsResult{Flows: []NetflowRecord{}}, nil
	}
	flows := make([]NetflowRecord, 0, len(rows))
	for _, r := range rows {
		endedAt := floorDiv(r.CapturedAt.UnixMilli(), 1000)
		routerID := ""
		if r.RouterID != nil {
			routerID = *r.RouterID
		}
		routerName := "Tidak diketahui"
		if r.RouterName != nil {
			routerName = *r.RouterName
		}
		flows = append(flows, NetflowRecord{
			ID: r.ID, RouterID: routerID, RouterName: routerName,
			SrcIP: r.SrcIP, SrcPort: r.SrcPort, DstIP: r.DstIP, DstPort: r.DstPort,
			Protocol: r.Protocol, App: AppForPort(r.Protocol, r.DstPort),
			Bytes: r.Bytes, Packets: r.Packets,
			StartedAt: endedAt, DurationSec: 0, EndedAt: endedAt,
		})
	}
	if appFilter != "" {
		kept := flows[:0]
		for _, f := range flows {
			if strings.ToLower(f.App) == appFilter {
				kept = append(kept, f)
			}
		}
		flows = kept
	}
	if limit < len(flows) {
		flows = flows[:limit]
	}
	res := TopFlowsResult{Flows: flows}
	for _, f := range flows {
		res.TotalBytes += f.Bytes
		res.TotalPackets += f.Packets
	}
	return res, nil
}

func (s *Service) NetflowHistory(ctx context.Context, demo bool, q NetflowQuery) (FlowHistory, error) {
	rangeStr := q.Range
	if rangeStr == "" {
		rangeStr = "1h"
	}
	nowSec := s.nowSec()
	if demo {
		return mockNetflowTimeline(nowSec, rangeStr, q.RouterID, q.Protocol), nil
	}
	seconds := flowRangeSeconds[rangeStr]
	step := flowHistoryStepSeconds[rangeStr]
	from := nowSec - seconds
	protocol := ""
	if q.Protocol != "" && q.Protocol != "ALL" {
		protocol = q.Protocol
	}
	rows, err := s.repo.NetflowHistoryRows(ctx, NetflowHistoryQuery{
		FromSec: from, NowSec: nowSec, StepSec: step,
		RouterID: q.RouterID, Protocol: protocol,
	})
	if err != nil {
		return FlowHistory{}, err
	}
	if len(rows) == 0 {
		any, err := s.repo.NetflowAny(ctx)
		if err != nil {
			return FlowHistory{}, err
		}
		if !any {
			return mockNetflowTimeline(nowSec, rangeStr, q.RouterID, q.Protocol), nil
		}
	}
	items := make([]flowHistoryItem, len(rows))
	for i, r := range rows {
		items[i] = flowHistoryItem{
			endedAt: from + r.Bucket*step,
			bytes:   r.Bytes,
			packets: r.Packets,
			app:     AppForPort(r.Protocol, r.DstPort),
		}
	}
	return buildFlowHistory(items, rangeStr, nowSec), nil
}

func (s *Service) NetflowStatus(ctx context.Context, demo bool) (NetflowStatusData, error) {
	nowMs := s.NowTime().UnixMilli()
	total, last, activeRouters, err := s.repo.NetflowStatus(ctx,
		time.UnixMilli(nowMs-netflowFreshMs).UTC())
	if err != nil {
		return NetflowStatusData{}, err
	}
	isDemo := demo || total == 0
	ageMs := math.Inf(1)
	var lastStr *string
	if last != nil {
		ageMs = float64(nowMs - last.UnixMilli())
		str := FormatISOms(*last)
		lastStr = &str
	}
	return NetflowStatusData{
		IsDemo:             isDemo,
		TotalSamples:       total,
		LastCapturedAt:     lastStr,
		IsActive:           isDemo || ageMs <= netflowFreshMs,
		ActiveRoutersCount: activeRouters,
	}, nil
}

// --- network/latency ---

// Target hardcoded persis DEFAULT_LATENCY_TARGETS legacy; tidak ada target
// dari input pengguna.
var latencyTargets = []struct {
	name string
	host string
	port int
}{
	{"Core CIARA", "103.167.70.136", 80},
	{"HSGQ OLT", "103.167.70.136", 2323},
	{"Cloudflare DNS", "1.1.1.1", 53},
	{"Google DNS", "8.8.8.8", 53},
}

const (
	latencyDialTimeout = 2500 * time.Millisecond
	latencyCacheTTL    = 3 * time.Second
)

func (s *Service) Latency(ctx context.Context) LatencyData {
	started := s.NowTime()
	s.latencyMu.Lock()
	if s.latencyCache != nil && started.Sub(s.latencyCached) < latencyCacheTTL {
		cached := *s.latencyCache
		s.latencyMu.Unlock()
		return cached
	}
	s.latencyMu.Unlock()

	// Permintaan bersamaan saat cache basi sama-sama mengukur (tanpa
	// singleflight, persis legacy); akses cache aman race.
	items := make([]LatencyItem, len(latencyTargets))
	var wg sync.WaitGroup
	for i, target := range latencyTargets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items[i] = s.measureLatency(ctx, target.name, target.host, target.port)
		}()
	}
	wg.Wait()

	online := 0
	sum := 0.0
	for _, item := range items {
		if item.Status == "online" && item.LatencyMs != nil {
			online++
			sum += *item.LatencyMs
		}
	}
	var avg *float64
	if online > 0 {
		v := round1(sum / float64(online))
		avg = &v
	}
	summary := LatencyData{
		AvgLatencyMs: avg,
		OnlineCount:  online,
		TotalCount:   len(items),
		Items:        items,
		MeasuredAt:   FormatISOms(s.NowTime()),
	}
	s.latencyMu.Lock()
	s.latencyCache = &summary
	s.latencyCached = started
	s.latencyMu.Unlock()
	return summary
}

func (s *Service) measureLatency(ctx context.Context, name, host string, port int) LatencyItem {
	dial := s.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: latencyDialTimeout}
		dial = d.DialContext
	}
	dialCtx, cancel := context.WithTimeout(ctx, latencyDialTimeout)
	defer cancel()
	t0 := time.Now()
	conn, err := dial(dialCtx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	item := LatencyItem{Name: name, Host: host, Port: port, CheckedAt: FormatISOms(s.NowTime())}
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			item.Status = "timeout"
		} else {
			item.Status = "error"
		}
		return item
	}
	_ = conn.Close()
	elapsed := round1(float64(time.Since(t0)) / float64(time.Millisecond))
	item.LatencyMs = &elapsed
	item.Status = "online"
	return item
}

// --- dashboard/metrics ---

// Metrics meniru getDashboardKpiMetrics: agregat DB gagal -> semua 0
// (tetap 200, sourceStatus "nyata"), router tidak di-polling.
func (s *Service) Metrics(ctx context.Context, demo bool) DashboardKpiMetrics {
	now := s.NowTime()
	agg, err := s.repo.MetricsAggregates(ctx, now)
	if err != nil {
		s.logger.Warn("fase1 metrics agregat gagal", "errorClass", fmt.Sprintf("%T", err))
		return DashboardKpiMetrics{SourceStatus: "nyata", GeneratedAt: FormatISOms(now)}
	}
	var cpuLoads []float64
	if !demo {
		cpuLoads = s.routerCPULoads(ctx)
	}
	return buildDashboardKpiMetrics(agg, cpuLoads, now)
}

func buildDashboardKpiMetrics(agg MetricsAggregates, cpuLoads []float64, now time.Time) DashboardKpiMetrics {
	percent := 0
	if agg.CustTotal != 0 {
		percent = int(jsRound(float64(agg.CustOnline) / float64(agg.CustTotal) * 100))
	}
	cpuAvg := 0.0
	if len(cpuLoads) > 0 {
		sum := 0.0
		for _, v := range cpuLoads {
			sum += v
		}
		cpuAvg = round1(sum / float64(len(cpuLoads)))
	}
	rxSum, txSum := 0.0, 0.0
	for _, t := range agg.Traffic {
		rxSum += t.RxMbps
		txSum += t.TxMbps
	}
	return DashboardKpiMetrics{
		OnlineCount:           agg.CustOnline,
		OfflineCount:          agg.CustTotal - agg.CustOnline,
		TotalCustomers:        agg.CustTotal,
		PercentOnline:         percent,
		WeakSignalCount:       agg.CustWeak,
		CriticalSignalCount:   agg.CustCritical,
		ActiveRouterCount:     agg.RoutersActive,
		TotalRouters:          agg.RoutersTotal,
		RouterCPUAverage:      cpuAvg,
		TotalBandwidthInMbps:  round1(rxSum),
		TotalBandwidthOutMbps: round1(txSum),
		ActiveAlertsCount:     agg.AlertsActive,
		CriticalAlertsCount:   agg.AlertsCritical,
		WarningAlertsCount:    agg.AlertsWarning,
		BillingPaidCount:      agg.CustPaid,
		BillingIsolatedCount:  agg.CustIsolated,
		SourceStatus:          "nyata",
		GeneratedAt:           FormatISOms(now),
	}
}

// routerCPULoads membaca /rest/system/resource router aktif paralel
// (semaphore maks 8, context 8 detik per router). Router gagal/JSON rusak
// dikeluarkan dari rata-rata; cpu-load tidak valid -> 0 tetapi tetap
// dihitung aktif (persis legacy).
func (s *Service) routerCPULoads(ctx context.Context) []float64 {
	if s.routers == nil {
		return nil
	}
	routers, err := s.repo.RoutersForCPU(ctx)
	if err != nil {
		s.logger.Warn("fase1 metrics daftar router gagal", "errorClass", fmt.Sprintf("%T", err))
		return nil
	}
	type result struct {
		load float64
		ok   bool
	}
	results := make([]result, len(routers))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, r := range routers {
		if r.Status != "aktif" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			data, err := s.routers.Read(readCtx, r.ID, "/rest/system/resource", nil)
			if err != nil {
				return
			}
			load, ok := parseCPULoad(data)
			results[i] = result{load: load, ok: ok}
		}()
	}
	wg.Wait()
	loads := make([]float64, 0, len(routers))
	for _, res := range results {
		if res.ok {
			loads = append(loads, res.load)
		}
	}
	return loads
}

// parseCPULoad meniru getResource+toResource+clampPct legacy: array ->
// elemen pertama, objek -> dirinya, selain itu {}; cpu-load Number(),
// tidak finite -> 0, clamp bulat 0..100. JSON rusak -> tidak ok.
func parseCPULoad(data []byte) (float64, bool) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return 0, false
	}
	if arr, isArr := v.([]any); isArr {
		if len(arr) == 0 {
			v = nil
		} else {
			v = arr[0]
		}
	}
	obj, _ := v.(map[string]any)
	load := JSNumber(obj["cpu-load"])
	if math.IsNaN(load) || math.IsInf(load, 0) {
		load = 0
	}
	clamped := math.Min(100, math.Max(0, jsRound(load)))
	return clamped, true
}
