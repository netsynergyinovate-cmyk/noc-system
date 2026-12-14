package fase1

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTrafficDemoMockGolden(t *testing.T) {
	repo := &fakeRepo{
		trafficHist: func(TrafficHistoryQuery) ([]HistoryPoint, error) { return nil, errFake },
	}
	svc := newTestService(repo, nil)
	got := svc.Traffic(context.Background(), true, TrafficQuery{Range: "24h"})
	if got.SourceStatus != "dummy" || got.Overview.SourceStatus != "dummy" {
		t.Fatalf("demo source salah: %+v", got.Overview)
	}
	if len(got.Series) != 24 || len(got.Interfaces) != 7 {
		t.Fatalf("mock series/interfaces: %d/%d", len(got.Series), len(got.Interfaces))
	}
	// Golden TS generateTrafficTrendSeries("24h", 1800000000).
	first := got.Series[0]
	if first.Timestamp != 1799917200 || first.TimeLabel != "16:00" || first.DownloadMbps != 623.94 || first.UploadMbps != 121.26 || first.TotalMbps != 745.2 || first.PeakMbps != 890.33 {
		t.Fatalf("golden traffic salah: %+v", first)
	}
	last := got.Series[23]
	if last.Timestamp != testNowSec || last.TimeLabel != "15:00" || last.TotalMbps != 704.66 {
		t.Fatalf("golden traffic akhir salah: %+v", last)
	}
	if got.Interfaces[0].SpeedLimitMbps == nil || *got.Interfaces[0].SpeedLimitMbps != 1000 {
		t.Fatalf("mock speedLimit harus ada: %+v", got.Interfaces[0])
	}
	if got.Overview.ActiveInterfacesCount != 6 || got.Overview.LastSampledAt != "2027-01-15T08:00:00.000Z" {
		t.Fatalf("overview mock salah: %+v", got.Overview)
	}
	// Overview 1h golden.
	got = svc.Traffic(context.Background(), true, TrafficQuery{Range: "1h"})
	ov := got.Overview
	if ov.CurrentDownloadMbps != 591.12 || ov.PeakMbps != 815.09 || ov.AvgMbps != 641.96 || ov.TotalVolumeGb != 288.88 {
		t.Fatalf("golden overview 1h salah: %+v", ov)
	}
	if len(repo.trafficQueries) != 0 {
		t.Fatal("demo tidak boleh query histori")
	}
}

func trafficLiveRepo() *fakeRepo {
	return &fakeRepo{
		trafficHist: func(TrafficHistoryQuery) ([]HistoryPoint, error) {
			return []HistoryPoint{
				{At: testNowSec - 300, RxMbps: 100.04, TxMbps: 50.06},
				{At: testNowSec, RxMbps: 120, TxMbps: 60},
			}, nil
		},
		trafficRtrs: func(string) ([]RouterRef, error) {
			return []RouterRef{{ID: "r1", Name: "RTR-1", Status: "aktif"}}, nil
		},
	}
}

func TestTrafficLiveNyataAndPersist(t *testing.T) {
	repo := trafficLiveRepo()
	router := &fakeRouter{read: func(_, path string) ([]byte, error) {
		if path != "/rest/interface" {
			t.Errorf("path salah %s", path)
		}
		return []byte(`[
			{"name":"ether1","type":"ether","running":"true","disabled":"false","rx-byte":"1000000","tx-byte":"500000"},
			{"name":"sfp1","type":"ether","running":true,"disabled":false,"rx-byte":2000000,"tx-byte":1000000},
			{"name":"wlan1","type":"wlan","running":"false","disabled":"false","rx-byte":"0","tx-byte":"0"}
		]`), nil
	}}
	svc := newTestService(repo, router)
	got := svc.Traffic(context.Background(), false, TrafficQuery{Range: "24h"})
	if got.SourceStatus != "nyata" || len(got.Series) != 2 {
		t.Fatalf("nyata salah: %+v", got)
	}
	p := got.Series[0]
	// rx/tx dibulatkan 0,1 per titik; total 0,01; peak total*1,2.
	if p.DownloadMbps != 100 || p.UploadMbps != 50.1 || p.TotalMbps != 150.1 || p.PeakMbps != 180.12 {
		t.Fatalf("series live salah: %+v", p)
	}
	if p.TimeLabel != "14:55" {
		t.Fatalf("label WIB salah: %s", p.TimeLabel)
	}
	ov := got.Overview
	if ov.CurrentDownloadMbps != 120 || ov.CurrentUploadMbps != 60 || ov.PeakMbps != 216 || ov.AvgMbps != 165.05 {
		t.Fatalf("overview live salah: %+v", ov)
	}
	// volume = round2((150.1+180)*300/8/1000) = round2(12.37875) = 12.38
	if ov.TotalVolumeGb != 12.38 {
		t.Fatalf("volume salah: %v", ov.TotalVolumeGb)
	}
	if ov.ActiveInterfacesCount != 2 || ov.LastSampledAt != "2027-01-15T08:00:00.000Z" {
		t.Fatalf("overview interfaces/last salah: %+v", ov)
	}
	// Interface: peran + estimasi bacaan pertama + tanpa speedLimit.
	if len(got.Interfaces) != 3 {
		t.Fatalf("interfaces %d", len(got.Interfaces))
	}
	wan := got.Interfaces[0]
	if wan.ID != "r1:ether1" || wan.Role != "wan" || wan.Status != "up" || wan.SpeedLimitMbps != nil {
		t.Fatalf("wan salah: %+v", wan)
	}
	// rxByte 1000000 %100=0 -> round((0+10)*10)/100 = 1; tx 40% = 0.4.
	if wan.RxMbps != 1 || wan.TxMbps != 0.4 {
		t.Fatalf("estimasi pertama salah: %+v", wan)
	}
	if got.Interfaces[1].Role != "uplink" || got.Interfaces[2].Role != "hotspot" || got.Interfaces[2].Status != "down" {
		t.Fatalf("peran salah: %+v", got.Interfaces)
	}
	// Persist: total interface running+tidak-disabled, detik terpotong.
	if len(repo.persistCalls) != 1 {
		t.Fatalf("persist calls %d", len(repo.persistCalls))
	}
	pc := repo.persistCalls[0]
	// ether1 1/0.4 + sfp1: rxByte%100=0 -> 1/0.4. Total 2/0.8.
	if pc.routerID != "r1" || pc.rx != 2 || pc.tx != 0.8 {
		t.Fatalf("persist total salah: %+v", pc)
	}
	if pc.insertAt.Unix() != testNowSec || pc.lastSeenAt.Unix() != testNowSec {
		t.Fatalf("persist waktu salah: %+v", pc)
	}
	// Query histori: jendela [from,to+step), step 300 untuk 24h.
	q := repo.trafficQueries[0]
	if q.StepSec != 300 || q.ToSec != testNowSec+300 || q.FromSec != testNowSec-(288-1)*300 {
		t.Fatalf("jendela histori salah: %+v", q)
	}
}

func TestTrafficRateCacheDeltaAndReset(t *testing.T) {
	repo := trafficLiveRepo()
	now := time.Unix(testNowSec, 0).UTC()
	readings := []string{
		`[{"name":"ether1","running":"true","disabled":"false","rx-byte":"1000000","tx-byte":"0"}]`,
		`[{"name":"ether1","running":"true","disabled":"false","rx-byte":"3000000","tx-byte":"1000000"}]`,
		`[{"name":"ether1","running":"true","disabled":"false","rx-byte":"500000","tx-byte":"0"}]`,
	}
	idx := 0
	router := &fakeRouter{read: func(_, _ string) ([]byte, error) {
		r := readings[idx]
		if idx < len(readings)-1 {
			idx++
		}
		return []byte(r), nil
	}}
	svc := NewServiceWithRepository(repo, router, "live", nil)
	svc.Now = func() time.Time { return now }
	_ = svc.Traffic(context.Background(), false, TrafficQuery{Range: "1h"})
	now = now.Add(10 * time.Second)
	got := svc.Traffic(context.Background(), false, TrafficQuery{Range: "1h"})
	// delta rx 2e6 byte /10 dtk = 1.6 Mbps; tx 1e6/10 = 0.8.
	if got.Interfaces[0].RxMbps != 1.6 || got.Interfaces[0].TxMbps != 0.8 {
		t.Fatalf("delta laju salah: %+v", got.Interfaces[0])
	}
	now = now.Add(10 * time.Second)
	got = svc.Traffic(context.Background(), false, TrafficQuery{Range: "1h"})
	// Counter reset: delta = nilai sekarang 500000/10 dtk = 0.4 Mbps.
	if got.Interfaces[0].RxMbps != 0.4 {
		t.Fatalf("counter reset salah: %+v", got.Interfaces[0])
	}
}

func TestTrafficKosongFallbacks(t *testing.T) {
	// Histori kosong -> kosong, interface tetap dicoba.
	repo := trafficLiveRepo()
	repo.trafficHist = func(TrafficHistoryQuery) ([]HistoryPoint, error) { return nil, nil }
	router := &fakeRouter{read: func(_, _ string) ([]byte, error) {
		return []byte(`[{"name":"ether1","running":"true","disabled":"false","rx-byte":"100","tx-byte":"0"}]`), nil
	}}
	svc := newTestService(repo, router)
	got := svc.Traffic(context.Background(), false, TrafficQuery{Range: "6h"})
	if got.SourceStatus != "kosong" || len(got.Series) != 0 || len(got.Interfaces) != 1 {
		t.Fatalf("kosong salah: %+v", got)
	}
	if got.Overview.LastSampledAt != "2027-01-15T08:00:00.000Z" || got.Overview.Range != "6h" {
		t.Fatalf("overview kosong salah: %+v", got.Overview)
	}
	// Histori error -> kosong juga.
	repo.trafficHist = func(TrafficHistoryQuery) ([]HistoryPoint, error) { return nil, errFake }
	got = svc.Traffic(context.Background(), false, TrafficQuery{Range: "6h"})
	if got.SourceStatus != "kosong" {
		t.Fatalf("histori error harus kosong: %+v", got)
	}
	// Interface (daftar router) error di cabang nyata -> jatuh kosong + coba sekali lagi.
	repo2 := trafficLiveRepo()
	calls := 0
	repo2.trafficRtrs = func(string) ([]RouterRef, error) {
		calls++
		return nil, errFake
	}
	svc2 := newTestService(repo2, router)
	got = svc2.Traffic(context.Background(), false, TrafficQuery{Range: "24h"})
	if got.SourceStatus != "kosong" || len(got.Interfaces) != 0 || calls != 2 {
		t.Fatalf("interface error harus kosong + 2x coba: %+v calls=%d", got, calls)
	}
	// Router gagal dihubungi dilewati; nonaktif dilewati tanpa Read.
	repo3 := trafficLiveRepo()
	repo3.trafficRtrs = func(string) ([]RouterRef, error) {
		return []RouterRef{
			{ID: "r-mati", Name: "Mati", Status: "aktif"},
			{ID: "r-off", Name: "Off", Status: "nonaktif"},
		}, nil
	}
	router3 := &fakeRouter{read: func(_, _ string) ([]byte, error) { return nil, errFake }}
	svc3 := newTestService(repo3, router3)
	got = svc3.Traffic(context.Background(), false, TrafficQuery{Range: "24h"})
	if got.SourceStatus != "nyata" || len(got.Interfaces) != 0 {
		t.Fatalf("router gagal harus dilewati: %+v", got)
	}
	if router3.callCount("r-off") != 0 || len(repo3.persistCalls) != 0 {
		t.Fatal("nonaktif/gagal tidak boleh persist")
	}
	// Persist gagal ditelan, respons tetap nyata.
	repo4 := trafficLiveRepo()
	repo4.persist = func(string, time.Time, time.Time, float64, float64) error { return errFake }
	svc4 := newTestService(repo4, router)
	got = svc4.Traffic(context.Background(), false, TrafficQuery{Range: "24h"})
	if got.SourceStatus != "nyata" || len(got.Interfaces) != 1 {
		t.Fatalf("persist gagal harus ditelan: %+v", got)
	}
	if !strings.Contains(got.Interfaces[0].ID, "r1:") {
		t.Fatalf("interface salah: %+v", got.Interfaces[0])
	}
}
