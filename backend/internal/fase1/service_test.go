package fase1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

var errFake = errors.New("db gagal")

type fakeRepo struct {
	connected    func() (int, int, error)
	auditRows    func(AuditRowsQuery) ([]AuditRow, error)
	netflowFlows func(NetflowFlowsQuery) ([]NetflowRow, error)
	historyRows  func(NetflowHistoryQuery) ([]NetflowHistoryRow, error)
	any          func() (bool, error)
	status       func(time.Time) (int, *time.Time, int, error)
	metrics      func(time.Time) (MetricsAggregates, error)
	cpuRouters   func() ([]RouterRef, error)
	trafficHist  func(TrafficHistoryQuery) ([]HistoryPoint, error)
	trafficRtrs  func(string) ([]RouterRef, error)
	persist      func(string, time.Time, time.Time, float64, float64) error

	auditQueries   []AuditRowsQuery
	flowQueries    []NetflowFlowsQuery
	histQueries    []NetflowHistoryQuery
	trafficQueries []TrafficHistoryQuery
	persistCalls   []persistCall
	anyCalls       int
	statusCalls    int
}

type persistCall struct {
	routerID   string
	insertAt   time.Time
	lastSeenAt time.Time
	rx, tx     float64
}

func (f *fakeRepo) ConnectedDevices(context.Context) (int, int, error) {
	if f.connected != nil {
		return f.connected()
	}
	return 0, 0, nil
}
func (f *fakeRepo) AuditRows(_ context.Context, q AuditRowsQuery) ([]AuditRow, error) {
	f.auditQueries = append(f.auditQueries, q)
	if f.auditRows != nil {
		return f.auditRows(q)
	}
	return nil, nil
}
func (f *fakeRepo) NetflowFlows(_ context.Context, q NetflowFlowsQuery) ([]NetflowRow, error) {
	f.flowQueries = append(f.flowQueries, q)
	if f.netflowFlows != nil {
		return f.netflowFlows(q)
	}
	return nil, nil
}
func (f *fakeRepo) NetflowHistoryRows(_ context.Context, q NetflowHistoryQuery) ([]NetflowHistoryRow, error) {
	f.histQueries = append(f.histQueries, q)
	if f.historyRows != nil {
		return f.historyRows(q)
	}
	return nil, nil
}
func (f *fakeRepo) NetflowAny(context.Context) (bool, error) {
	f.anyCalls++
	if f.any != nil {
		return f.any()
	}
	return false, nil
}
func (f *fakeRepo) NetflowStatus(_ context.Context, fresh time.Time) (int, *time.Time, int, error) {
	f.statusCalls++
	if f.status != nil {
		return f.status(fresh)
	}
	return 0, nil, 0, nil
}
func (f *fakeRepo) MetricsAggregates(_ context.Context, now time.Time) (MetricsAggregates, error) {
	if f.metrics != nil {
		return f.metrics(now)
	}
	return MetricsAggregates{}, nil
}
func (f *fakeRepo) RoutersForCPU(context.Context) ([]RouterRef, error) {
	if f.cpuRouters != nil {
		return f.cpuRouters()
	}
	return nil, nil
}
func (f *fakeRepo) TrafficHistory(_ context.Context, q TrafficHistoryQuery) ([]HistoryPoint, error) {
	f.trafficQueries = append(f.trafficQueries, q)
	if f.trafficHist != nil {
		return f.trafficHist(q)
	}
	return nil, nil
}
func (f *fakeRepo) TrafficRouters(_ context.Context, routerID string) ([]RouterRef, error) {
	if f.trafficRtrs != nil {
		return f.trafficRtrs(routerID)
	}
	return nil, nil
}
func (f *fakeRepo) PersistTrafficSample(_ context.Context, routerID string, insertAt, lastSeenAt time.Time, rx, tx float64) error {
	f.persistCalls = append(f.persistCalls, persistCall{routerID, insertAt, lastSeenAt, rx, tx})
	if f.persist != nil {
		return f.persist(routerID, insertAt, lastSeenAt, rx, tx)
	}
	return nil
}

type fakeRouter struct {
	mu    sync.Mutex
	calls []string
	read  func(routerID, path string) ([]byte, error)
}

func (f *fakeRouter) Read(_ context.Context, routerID, path string, _ url.Values) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, routerID+" "+path)
	f.mu.Unlock()
	if f.read != nil {
		return f.read(routerID, path)
	}
	return nil, errFake
}
func (f *fakeRouter) callCount(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			n++
		}
	}
	return n
}

const testNowSec = int64(1_800_000_000)

func newTestService(repo Repository, routers RouterReader) *Service {
	svc := NewServiceWithRepository(repo, routers, "live", nil)
	svc.Now = func() time.Time { return time.Unix(testNowSec, 0).UTC() }
	return svc
}

func strptr(s string) *string { return &s }

func TestSetupGate(t *testing.T) {
	repo := &fakeRepo{connected: func() (int, int, error) { return 2, 0, nil }}
	svc := newTestService(repo, nil)
	got, err := svc.Setup(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	want := SetupData{IsDemo: false, Connected: ConnectedDevices{Routers: 2, Olts: 0}, HasDevices: true, CanEnterDashboard: true, RedirectURL: "/app"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	// Demo tetap menghitung count nyata, gate selalu lolos.
	repo.connected = func() (int, int, error) { return 0, 0, nil }
	got, _ = svc.Setup(context.Background(), true)
	if !got.IsDemo || got.HasDevices || !got.CanEnterDashboard || got.RedirectURL != "/app" {
		t.Fatalf("demo gate salah: %+v", got)
	}
	got, _ = svc.Setup(context.Background(), false)
	if got.CanEnterDashboard || got.RedirectURL != "/setup" {
		t.Fatalf("live kosong harus ke /setup: %+v", got)
	}
	repo.connected = func() (int, int, error) { return 0, 0, errFake }
	if _, err := svc.Setup(context.Background(), false); err == nil {
		t.Fatal("DB gagal harus error (500)")
	}
}

func TestDemoHeaderResolution(t *testing.T) {
	svc := NewServiceWithRepository(&fakeRepo{}, nil, "demo", nil)
	if !svc.Demo("") || !svc.Demo("aneh") || svc.Demo("live") || !svc.Demo("demo") {
		t.Fatal("header sah menang, selain itu mode bawaan")
	}
	svc2 := NewServiceWithRepository(&fakeRepo{}, nil, "live", nil)
	if svc2.Demo("") || !svc2.Demo("demo") {
		t.Fatal("mode bawaan live")
	}
}

func auditRowFixture() []AuditRow {
	return []AuditRow{
		{
			ID: "a1", UserID: strptr("u1"), Action: "router.create", Target: "router-1",
			Detail:    json.RawMessage(`{"summary":"Membuat router","changes":[{"field":"name"}]}`),
			CreatedAt: time.Unix(testNowSec-10, 500_000_000).UTC(),
			ActorName: strptr("Budi"), ActorEmail: strptr("budi@example.id"),
		},
		{
			ID: "a2", UserID: nil, Action: "sync:seed", Target: "db",
			Detail:    json.RawMessage(`{"changes":"bukan-array"}`),
			CreatedAt: time.Unix(testNowSec-20, 0).UTC(),
		},
		{
			ID: "a3", UserID: strptr("u2"), Action: "login", Target: "sesi",
			Detail:    json.RawMessage(`null`),
			CreatedAt: time.Unix(testNowSec-30, 0).UTC(),
			ActorName: strptr(""), ActorEmail: strptr("sari@example.id"),
		},
	}
}

func TestAuditEntriesMapping(t *testing.T) {
	repo := &fakeRepo{auditRows: func(AuditRowsQuery) ([]AuditRow, error) { return auditRowFixture(), nil }}
	svc := newTestService(repo, nil)
	entries := svc.AuditEntries(context.Background(), AuditListQuery{Limit: 50})
	if len(entries) != 3 {
		t.Fatalf("entries %d", len(entries))
	}
	e := entries[0]
	if e.At != testNowSec-10 || e.Actor.ID != "u1" || e.Actor.Name != "Budi" || e.Summary != "Membuat router" {
		t.Fatalf("entri 0 salah: %+v", e)
	}
	if string(e.Changes) != `[{"field":"name"}]` {
		t.Fatalf("changes mentah berubah: %s", e.Changes)
	}
	e = entries[1]
	if e.Actor.ID != "system" || e.Actor.Name != "Sistem" || e.Summary != "Sistem melakukan sync:seed pada db" || string(e.Changes) != "[]" {
		t.Fatalf("entri sistem salah: %+v changes=%s", e, e.Changes)
	}
	e = entries[2]
	if e.Actor.Name != "sari@example.id" || e.Summary != "sari@example.id melakukan login pada sesi" {
		t.Fatalf("fallback email salah: %+v", e)
	}
	// before bawaan = detik sekarang (hanya entri < before).
	if len(repo.auditQueries) != 1 || repo.auditQueries[0].Before == nil || repo.auditQueries[0].Before.Unix() != testNowSec {
		t.Fatalf("before bawaan salah: %+v", repo.auditQueries)
	}
	// DB gagal -> [] (200), bukan error.
	repo.auditRows = func(AuditRowsQuery) ([]AuditRow, error) { return nil, errFake }
	if got := svc.AuditEntries(context.Background(), AuditListQuery{Limit: 50}); len(got) != 0 {
		t.Fatalf("DB gagal harus kosong, dapat %v", got)
	}
	// before tahun >= 10000 (mis. milidetik dikirim sebagai detik):
	// query legacy gagal di driver pg dan ditelan menjadi [], repo
	// tidak boleh ditanya (gerbang korpus Batch 13).
	repo.auditRows = func(AuditRowsQuery) ([]AuditRow, error) {
		t.Fatal("before tahun >=10000 tidak boleh query")
		return nil, nil
	}
	for _, before := range []float64{253402300800, 1797336000000} {
		if got := svc.AuditEntries(context.Background(),
			AuditListQuery{Limit: 50, BeforeSec: &before}); len(got) != 0 {
			t.Fatalf("before %v harus kosong, dapat %v", before, got)
		}
	}
}

func TestAuditExportRowsErrorPropagates(t *testing.T) {
	repo := &fakeRepo{auditRows: func(AuditRowsQuery) ([]AuditRow, error) { return nil, errFake }}
	svc := newTestService(repo, nil)
	if _, err := svc.AuditExportRows(context.Background(), AuditExportQuery{Limit: 5000}); err == nil {
		t.Fatal("export DB gagal harus error (500), beda dari daftar audit")
	}
	// Tanpa before: tidak ada filter waktu bawaan.
	repo.auditRows = func(AuditRowsQuery) ([]AuditRow, error) { return nil, nil }
	if _, err := svc.AuditExportRows(context.Background(), AuditExportQuery{Limit: 5000}); err != nil {
		t.Fatal(err)
	}
	if repo.auditQueries[len(repo.auditQueries)-1].Before != nil {
		t.Fatal("export tanpa before tidak boleh mengisi before=sekarang")
	}
}

func TestNetflowFlowsLiveMappingAndAppFilter(t *testing.T) {
	rows := []NetflowRow{
		{ID: "f1", RouterID: strptr("r1"), RouterName: strptr("RTR"), SrcIP: "10.0.0.2", SrcPort: 1234, DstIP: "8.8.8.8", DstPort: 443, Protocol: "TCP", Bytes: 1000, Packets: 10, CapturedAt: time.Unix(testNowSec-60, 900_000_000).UTC()},
		{ID: "f2", RouterID: nil, RouterName: nil, SrcIP: "10.0.0.3", SrcPort: 53, DstIP: "1.1.1.1", DstPort: 53, Protocol: "UDP", Bytes: 500, Packets: 5, CapturedAt: time.Unix(testNowSec-30, 0).UTC()},
	}
	repo := &fakeRepo{netflowFlows: func(NetflowFlowsQuery) ([]NetflowRow, error) { return rows, nil }}
	svc := newTestService(repo, nil)
	got, err := svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Flows) != 2 || got.TotalBytes != 1500 || got.TotalPackets != 15 {
		t.Fatalf("hasil salah: %+v", got)
	}
	f := got.Flows[0]
	if f.App != "HTTPS" || f.StartedAt != testNowSec-60 || f.EndedAt != f.StartedAt || f.DurationSec != 0 {
		t.Fatalf("pemetaan flow salah: %+v", f)
	}
	if got.Flows[1].RouterID != "" || got.Flows[1].RouterName != "Tidak diketahui" || got.Flows[1].App != "DNS" {
		t.Fatalf("null router salah: %+v", got.Flows[1])
	}
	// Filter app: ambil 5000 teratas, saring di memori.
	got, _ = svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 50, App: "dns"})
	if len(got.Flows) != 1 || got.Flows[0].ID != "f2" {
		t.Fatalf("filter app salah: %+v", got)
	}
	if q := repo.flowQueries[len(repo.flowQueries)-1]; q.Limit != 5000 {
		t.Fatalf("fetch limit app harus 5000, dapat %d", q.Limit)
	}
	// App mengosongkan -> kosong, BUKAN mock.
	got, _ = svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 50, App: "Steam"})
	if len(got.Flows) != 0 || got.TotalBytes != 0 {
		t.Fatalf("app kosong harus kosong: %+v", got)
	}
	if repo.anyCalls != 0 {
		t.Fatal("cek tabel kosong tidak boleh jalan bila baris ada")
	}
}

func TestNetflowFlowsEmptyTableMockVsEmptyRange(t *testing.T) {
	repo := &fakeRepo{
		netflowFlows: func(NetflowFlowsQuery) ([]NetflowRow, error) { return nil, nil },
		any:          func() (bool, error) { return false, nil },
	}
	svc := newTestService(repo, nil)
	got, err := svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	// Golden dari TS selectTopFlows(getNetflowFlows(1800000000,"1h"),limit 3).
	if len(got.Flows) != 3 || got.Flows[0].ID != "flow-5999991-0" || got.TotalBytes != 1218877606 || got.TotalPackets != 914534 {
		t.Fatalf("mock tabel kosong tidak cocok golden: %+v", got)
	}
	// Tabel ada isi tetapi rentang kosong -> kosong.
	repo.any = func() (bool, error) { return true, nil }
	got, _ = svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 3})
	if len(got.Flows) != 0 {
		t.Fatalf("kosong di rentang harus kosong: %+v", got)
	}
	// Demo -> mock tanpa menyentuh DB.
	repo.netflowFlows = func(NetflowFlowsQuery) ([]NetflowRow, error) { return nil, errFake }
	got, err = svc.NetflowFlows(context.Background(), true, NetflowQuery{Range: "1h", Limit: 3})
	if err != nil || len(got.Flows) != 3 {
		t.Fatalf("demo mock gagal: %v %+v", err, got)
	}
	// Live DB gagal -> error.
	if _, err := svc.NetflowFlows(context.Background(), false, NetflowQuery{Range: "1h", Limit: 3}); err == nil {
		t.Fatal("live DB gagal harus error")
	}
}

func TestNetflowHistoryLiveAndMock(t *testing.T) {
	repo := &fakeRepo{historyRows: func(NetflowHistoryQuery) ([]NetflowHistoryRow, error) {
		return []NetflowHistoryRow{
			{Bucket: 60, Protocol: "TCP", DstPort: 443, Bytes: 3600, Packets: 60},
			{Bucket: 60, Protocol: "UDP", DstPort: 53, Bytes: 600, Packets: 12},
		}, nil
	}}
	svc := newTestService(repo, nil)
	got, err := svc.NetflowHistory(context.Background(), false, NetflowQuery{Range: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Range != "1h" || len(got.Points) != 60 {
		t.Fatalf("points salah: %d", len(got.Points))
	}
	last := got.Points[59]
	if last.At != testNowSec || last.BytesPerSec != 70 || last.PacketsPerSec != 1.2 || last.TopApp != "HTTPS" {
		t.Fatalf("titik terakhir salah: %+v", last)
	}
	if got.Points[0].TopApp != "" {
		t.Fatalf("bucket kosong topApp harus absen: %+v", got.Points[0])
	}
	q := repo.histQueries[0]
	if q.FromSec != testNowSec-3600 || q.NowSec != testNowSec || q.StepSec != 60 {
		t.Fatalf("query history salah: %+v", q)
	}
	// Demo golden timeline 1h titik ke-17 (indeks 16).
	demo, err := svc.NetflowHistory(context.Background(), true, NetflowQuery{Range: "1h"})
	if err != nil {
		t.Fatal(err)
	}
	p := demo.Points[16]
	if p.At != 1799997420 || p.TopApp != "ICMP" || fmt.Sprintf("%.2f", p.BytesPerSec) != "13923531.55" {
		t.Fatalf("golden timeline salah: %+v", p)
	}
	// Kosong + tabel kosong -> mock; kosong + tabel isi -> titik nol.
	repo.historyRows = func(NetflowHistoryQuery) ([]NetflowHistoryRow, error) { return nil, nil }
	repo.any = func() (bool, error) { return false, nil }
	got, _ = svc.NetflowHistory(context.Background(), false, NetflowQuery{Range: "1h"})
	if got.Points[16].TopApp != "ICMP" {
		t.Fatal("tabel kosong harus mock")
	}
	repo.any = func() (bool, error) { return true, nil }
	got, _ = svc.NetflowHistory(context.Background(), false, NetflowQuery{Range: "1h"})
	if got.Points[16].BytesPerSec != 0 || got.Points[16].TopApp != "" {
		t.Fatalf("tabel isi rentang kosong harus nol: %+v", got.Points[16])
	}
}

func TestNetflowStatus(t *testing.T) {
	last := time.Unix(testNowSec-60, 0).UTC()
	repo := &fakeRepo{status: func(time.Time) (int, *time.Time, int, error) { return 10, &last, 2, nil }}
	svc := newTestService(repo, nil)
	got, err := svc.NetflowStatus(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsDemo || !got.IsActive || got.TotalSamples != 10 || got.ActiveRoutersCount != 2 || got.LastCapturedAt == nil || *got.LastCapturedAt != "2027-01-15T07:59:00.000Z" {
		t.Fatalf("status salah: %+v last=%v", got, got.LastCapturedAt)
	}
	// Tabel kosong -> isDemo + aktif walau mode live.
	repo.status = func(time.Time) (int, *time.Time, int, error) { return 0, nil, 0, nil }
	got, _ = svc.NetflowStatus(context.Background(), false)
	if !got.IsDemo || !got.IsActive || got.LastCapturedAt != nil {
		t.Fatalf("tabel kosong salah: %+v", got)
	}
	// Sampel lama -> tidak aktif; sampel masa depan -> aktif.
	old := time.Unix(testNowSec-16*60, 0).UTC()
	repo.status = func(time.Time) (int, *time.Time, int, error) { return 5, &old, 0, nil }
	got, _ = svc.NetflowStatus(context.Background(), false)
	if got.IsActive {
		t.Fatal("sampel 16 menit harus tidak aktif")
	}
	future := time.Unix(testNowSec+3600, 0).UTC()
	repo.status = func(time.Time) (int, *time.Time, int, error) { return 5, &future, 1, nil }
	got, _ = svc.NetflowStatus(context.Background(), false)
	if !got.IsActive {
		t.Fatal("sampel masa depan aktif (persis legacy)")
	}
	// Demo tetap query DB; DB gagal -> error.
	repo.status = func(time.Time) (int, *time.Time, int, error) { return 0, nil, 0, errFake }
	if _, err := svc.NetflowStatus(context.Background(), true); err == nil {
		t.Fatal("demo status DB gagal harus error")
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

var _ net.Error = timeoutError{}

func TestLatencyMeasureAndCache(t *testing.T) {
	now := time.Unix(testNowSec, 0).UTC()
	svc := NewServiceWithRepository(&fakeRepo{}, nil, "live", nil)
	svc.Now = func() time.Time { return now }
	calls := 0
	svc.Dial = func(_ context.Context, _, address string) (net.Conn, error) {
		calls++
		switch {
		case strings.HasSuffix(address, ":80"):
			time.Sleep(6 * time.Millisecond)
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		case strings.HasSuffix(address, ":2323"):
			return nil, timeoutError{}
		default:
			return nil, errors.New("connection refused")
		}
	}
	got := svc.Latency(context.Background())
	if got.TotalCount != 4 || got.OnlineCount != 1 || got.AvgLatencyMs == nil {
		t.Fatalf("latency salah: %+v", got)
	}
	if got.Items[0].Status != "online" || got.Items[0].LatencyMs == nil || *got.Items[0].LatencyMs < 1 {
		t.Fatalf("item online salah: %+v", got.Items[0])
	}
	if got.Items[1].Status != "timeout" || got.Items[1].LatencyMs != nil {
		t.Fatalf("item timeout salah: %+v", got.Items[1])
	}
	if got.Items[2].Status != "error" || got.Items[3].Status != "error" {
		t.Fatalf("item error salah: %+v", got.Items)
	}
	if calls != 4 {
		t.Fatalf("dial calls %d", calls)
	}
	// Cache 3 detik sejak pengukuran dimulai.
	now = now.Add(2 * time.Second)
	again := svc.Latency(context.Background())
	if calls != 4 || again.MeasuredAt != got.MeasuredAt {
		t.Fatal("cache 3 detik tidak bekerja")
	}
	now = now.Add(2 * time.Second)
	_ = svc.Latency(context.Background())
	if calls != 8 {
		t.Fatalf("cache basi harus ukur lagi, calls %d", calls)
	}
}

func TestMetricsAggregatesAndCPU(t *testing.T) {
	repo := &fakeRepo{
		metrics: func(time.Time) (MetricsAggregates, error) {
			return MetricsAggregates{
				CustTotal: 100, CustOnline: 80, CustWeak: 5, CustCritical: 2, CustPaid: 90, CustIsolated: 8,
				RoutersTotal: 3, RoutersActive: 2,
				AlertsActive: 4, AlertsCritical: 1, AlertsWarning: 2,
				Traffic: []TrafficRate{{RxMbps: 10.04, TxMbps: 5.06}, {RxMbps: 20, TxMbps: 5}},
			}, nil
		},
		cpuRouters: func() ([]RouterRef, error) {
			return []RouterRef{
				{ID: "r1", Status: "aktif"}, {ID: "r2", Status: "aktif"},
				{ID: "r3", Status: "aktif"}, {ID: "r4", Status: "nonaktif"},
			}, nil
		},
	}
	router := &fakeRouter{read: func(id, path string) ([]byte, error) {
		if path != "/rest/system/resource" {
			t.Errorf("path CPU salah %s", path)
		}
		switch id {
		case "r1":
			return []byte(`{"cpu-load":"40"}`), nil
		case "r2":
			return []byte(`[{"cpu-load":61}]`), nil
		default:
			return nil, errFake // r3 gagal -> dikeluarkan dari rata-rata
		}
	}}
	svc := newTestService(repo, router)
	got := svc.Metrics(context.Background(), false)
	if got.OnlineCount != 80 || got.OfflineCount != 20 || got.PercentOnline != 80 || got.WeakSignalCount != 5 || got.CriticalSignalCount != 2 {
		t.Fatalf("kpi pelanggan salah: %+v", got)
	}
	if got.RouterCPUAverage != 50.5 {
		t.Fatalf("cpu rata-rata (40+61)/2=50.5, dapat %v", got.RouterCPUAverage)
	}
	if got.TotalBandwidthInMbps != 30 || got.TotalBandwidthOutMbps != 10.1 {
		t.Fatalf("bandwidth salah: %+v", got)
	}
	if got.BillingPaidCount != 90 || got.BillingIsolatedCount != 8 || got.SourceStatus != "nyata" || got.GeneratedAt != "2027-01-15T08:00:00.000Z" {
		t.Fatalf("billing/source salah: %+v", got)
	}
	if router.callCount("r4") != 0 {
		t.Fatal("router nonaktif tidak boleh di-polling")
	}
	// Demo: CPU dikecualikan, agregat tetap nyata.
	got = svc.Metrics(context.Background(), true)
	if got.RouterCPUAverage != 0 || got.OnlineCount != 80 {
		t.Fatalf("demo cpu harus 0: %+v", got)
	}
	// Gateway tidak terkonfigurasi -> cpu 0, metrik DB jalan.
	svcNoGw := newTestService(repo, nil)
	if got := svcNoGw.Metrics(context.Background(), false); got.RouterCPUAverage != 0 || got.TotalCustomers != 100 {
		t.Fatalf("tanpa gateway salah: %+v", got)
	}
	// CPU tidak valid -> 0 tetapi tetap dihitung aktif; clamp 0..100.
	router.read = func(id, _ string) ([]byte, error) {
		if id == "r1" {
			return []byte(`{"cpu-load":"abc"}`), nil
		}
		return []byte(`{"cpu-load":250}`), nil
	}
	repo.cpuRouters = func() ([]RouterRef, error) {
		return []RouterRef{{ID: "r1", Status: "aktif"}, {ID: "r2", Status: "aktif"}}, nil
	}
	if got := svc.Metrics(context.Background(), false); got.RouterCPUAverage != 50 {
		t.Fatalf("cpu invalid/clamp salah: %v", got.RouterCPUAverage)
	}
	// Agregat DB gagal -> semua 0, source nyata, router tidak di-polling.
	repo.metrics = func(time.Time) (MetricsAggregates, error) { return MetricsAggregates{}, errFake }
	before := router.callCount("resource")
	got = svc.Metrics(context.Background(), false)
	if got.TotalCustomers != 0 || got.SourceStatus != "nyata" || got.GeneratedAt == "" {
		t.Fatalf("fallback kosong salah: %+v", got)
	}
	if router.callCount("resource") != before {
		t.Fatal("DB gagal: router tidak boleh di-polling")
	}
}
