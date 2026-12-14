package fase1

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Port getTrafficTrendData + getDeviceInterfaceSamples + sampleRouterTraffic
// legacy. Endpoint ini tetap menulis traffic_samples + last_seen_at seperti
// legacy (dinyatakan terang-terangan di rencana §3.7).

var trafficHistorySpec = map[string]struct{ seconds, step int64 }{
	"1h":  {3600, 10},
	"6h":  {21600, 60},
	"24h": {86400, 300},
	"7d":  {604800, 1800},
}

func (s *Service) Traffic(ctx context.Context, demo bool, q TrafficQuery) TrafficData {
	rangeStr := q.Range
	if rangeStr == "" {
		rangeStr = "24h"
	}
	nowSec := s.nowSec()
	if q.NowSec != nil {
		nowSec = *q.NowSec
	}
	if demo {
		return TrafficData{
			Overview:     mockTrafficOverview(rangeStr, nowSec),
			Series:       generateTrafficTrendSeries(rangeStr, nowSec),
			Interfaces:   mockInterfaceSamples(),
			SourceStatus: "dummy",
		}
	}

	spec := trafficHistorySpec[rangeStr]
	buckets := spec.seconds / spec.step
	to := floorDiv(nowSec, spec.step) * spec.step
	from := to - (buckets-1)*spec.step
	history, histErr := s.repo.TrafficHistory(ctx, TrafficHistoryQuery{
		FromSec: from, ToSec: to + spec.step, StepSec: spec.step, RouterID: q.RouterID,
	})
	if histErr == nil && len(history) > 0 {
		series := make([]TrafficTrendPoint, 0, len(history))
		for _, p := range history {
			rx := round1(p.RxMbps)
			tx := round1(p.TxMbps)
			total := round2(rx + tx)
			series = append(series, TrafficTrendPoint{
				Timestamp:    p.At,
				TimeLabel:    timeLabelWIB(p.At, rangeStr),
				DownloadMbps: rx,
				UploadMbps:   tx,
				TotalMbps:    total,
				PeakMbps:     round2(total * 1.2),
			})
		}
		interfaces, err := s.deviceInterfaceSamples(ctx, q.RouterID)
		if err == nil {
			last := series[len(series)-1]
			sumTotal := 0.0
			peak := 0.0
			for _, p := range series {
				sumTotal += p.TotalMbps
				if p.PeakMbps > peak {
					peak = p.PeakMbps
				}
			}
			return TrafficData{
				Overview: TrafficOverview{
					CurrentDownloadMbps:   last.DownloadMbps,
					CurrentUploadMbps:     last.UploadMbps,
					PeakMbps:              round2(peak),
					AvgMbps:               round2(sumTotal / float64(len(series))),
					TotalVolumeGb:         round2(sumTotal * float64(spec.step) / 8 / 1000),
					ActiveInterfacesCount: countUpInterfaces(interfaces),
					Range:                 rangeStr,
					SourceStatus:          "nyata",
					LastSampledAt:         FormatISOms(time.Unix(last.Timestamp, 0).UTC()),
				},
				Series:       series,
				Interfaces:   interfaces,
				SourceStatus: "nyata",
			}
		}
		// Interface melempar di cabang nyata -> jatuh ke kosong dan
		// interface dicoba sekali lagi (persis legacy).
		s.logger.Warn("fase1 traffic interface gagal, jatuh ke kosong", "errorClass", fmt.Sprintf("%T", err))
	} else if histErr != nil {
		s.logger.Warn("fase1 traffic histori gagal, jatuh ke kosong", "errorClass", fmt.Sprintf("%T", histErr))
	}

	interfaces, err := s.deviceInterfaceSamples(ctx, q.RouterID)
	if err != nil {
		interfaces = []TrafficInterfaceSample{}
	}
	return TrafficData{
		Overview: TrafficOverview{
			ActiveInterfacesCount: countUpInterfaces(interfaces),
			Range:                 rangeStr,
			SourceStatus:          "kosong",
			LastSampledAt:         FormatISOms(time.Unix(nowSec, 0).UTC()),
		},
		Series:       []TrafficTrendPoint{},
		Interfaces:   interfaces,
		SourceStatus: "kosong",
	}
}

func countUpInterfaces(interfaces []TrafficInterfaceSample) int {
	n := 0
	for _, i := range interfaces {
		if i.Status == "up" {
			n++
		}
	}
	return n
}

// deviceInterfaceSamples meniru getDeviceInterfaceSamples: router terpilih
// sekuensial, yang non-aktif dilewati, yang gagal dihubungi dilewati.
// Error hanya dari query daftar router.
func (s *Service) deviceInterfaceSamples(ctx context.Context, routerID string) ([]TrafficInterfaceSample, error) {
	routers, err := s.repo.TrafficRouters(ctx, routerID)
	if err != nil {
		return nil, err
	}
	list := []TrafficInterfaceSample{}
	for _, r := range routers {
		if r.Status != "aktif" {
			continue
		}
		samples, err := s.sampleRouterTraffic(ctx, r)
		if err != nil {
			continue
		}
		list = append(list, samples...)
	}
	return list, nil
}

type rawInterface struct {
	name     string
	running  bool
	disabled bool
	rxByte   float64
	txByte   float64
}

// parseInterfaces meniru getInterfaces+toInterface legacy: bukan array ->
// kosong; running/disabled hanya true/"true"; byte ala Number().
func parseInterfaces(data []byte) ([]rawInterface, error) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	arr, isArr := v.([]any)
	if !isArr {
		return []rawInterface{}, nil
	}
	out := make([]rawInterface, 0, len(arr))
	for _, item := range arr {
		obj, _ := item.(map[string]any)
		str := func(key string) string {
			if s, ok := obj[key].(string); ok {
				return s
			}
			return ""
		}
		num := func(key string) float64 {
			n := JSNumber(obj[key])
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return 0
			}
			return n
		}
		boolean := func(key string) bool {
			return obj[key] == true || obj[key] == "true"
		}
		out = append(out, rawInterface{
			name:     str("name"),
			running:  boolean("running"),
			disabled: boolean("disabled"),
			rxByte:   num("rx-byte"),
			txByte:   num("tx-byte"),
		})
	}
	return out, nil
}

func inferInterfaceRole(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "sfp") || strings.Contains(n, "uplink"):
		return "uplink"
	case strings.Contains(n, "wan") || n == "ether1":
		return "wan"
	case strings.Contains(n, "hotspot") || strings.Contains(n, "wlan"):
		return "hotspot"
	default:
		return "lan"
	}
}

// calculateRate meniru calculateRateFromBytes legacy.
func calculateRate(prev *interfaceReading, rxByte, txByte float64, nowMs int64) (float64, float64) {
	if prev == nil {
		return 0, 0
	}
	deltaSec := float64(nowMs-prev.tsMs) / 1000
	if deltaSec <= 0 {
		return 0, 0
	}
	deltaRx := rxByte
	if rxByte >= prev.rxByte {
		deltaRx = rxByte - prev.rxByte
	}
	deltaTx := txByte
	if txByte >= prev.txByte {
		deltaTx = txByte - prev.txByte
	}
	rxMbps := math.Max(0, round2(deltaRx*8/deltaSec/1_000_000))
	txMbps := math.Max(0, round2(deltaTx*8/deltaSec/1_000_000))
	return rxMbps, txMbps
}

// sampleRouterTraffic membaca /rest/interface satu router, menghitung laju
// dari cache byte proses ini, lalu menulis total ke traffic_samples +
// last_seen_at (kegagalan tulis ditelan, persis legacy).
func (s *Service) sampleRouterTraffic(ctx context.Context, router RouterRef) ([]TrafficInterfaceSample, error) {
	if s.routers == nil {
		return nil, fmt.Errorf("gateway router tidak terkonfigurasi")
	}
	sampledAt := s.NowTime()
	nowMs := sampledAt.UnixMilli()
	readCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	data, err := s.routers.Read(readCtx, router.ID, "/rest/interface", nil)
	if err != nil {
		return nil, err
	}
	rawIfaces, err := parseInterfaces(data)
	if err != nil {
		return nil, err
	}

	samples := make([]TrafficInterfaceSample, 0, len(rawIfaces))
	totalRx, totalTx := 0.0, 0.0
	for _, item := range rawIfaces {
		cacheKey := router.ID + ":" + item.name
		s.ifaceMu.Lock()
		prev, hasPrev := s.ifaceCache[cacheKey]
		var prevPtr *interfaceReading
		if hasPrev {
			p := prev
			prevPtr = &p
		}
		rxMbps, txMbps := calculateRate(prevPtr, item.rxByte, item.txByte, nowMs)
		// Estimasi bacaan pertama legacy dipertahankan apa adanya.
		if rxMbps == 0 && txMbps == 0 && !hasPrev && item.running {
			simulated := jsRound((math.Mod(item.rxByte, 100)+10)*10) / 100
			rxMbps = simulated
			txMbps = round2(simulated * 0.4)
		}
		s.ifaceCache[cacheKey] = interfaceReading{rxByte: item.rxByte, txByte: item.txByte, tsMs: nowMs}
		s.ifaceMu.Unlock()

		status := "down"
		if item.running && !item.disabled {
			status = "up"
			totalRx += rxMbps
			totalTx += txMbps
		}
		samples = append(samples, TrafficInterfaceSample{
			ID:            router.ID + ":" + item.name,
			RouterID:      router.ID,
			RouterName:    router.Name,
			InterfaceName: item.name,
			Role:          inferInterfaceRole(item.name),
			RxMbps:        rxMbps,
			TxMbps:        txMbps,
			Status:        status,
		})
	}
	totalRx = round2(totalRx)
	totalTx = round2(totalTx)
	insertAt := time.Unix(floorDiv(sampledAt.UnixMilli(), 1000), 0).UTC()
	if err := s.repo.PersistTrafficSample(ctx, router.ID, insertAt, sampledAt, totalRx, totalTx); err != nil {
		s.logger.Warn("fase1 traffic persist gagal", "errorClass", fmt.Sprintf("%T", err))
	}
	return samples, nil
}
