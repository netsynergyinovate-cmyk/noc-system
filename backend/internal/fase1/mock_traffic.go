package fase1

import (
	"fmt"
	"math"
	"time"
)

// Port persis src/lib/dashboard/traffic-trend-data.ts (mock demo traffic).

var trafficMockConfig = map[string]struct{ points, stepSec int64 }{
	"1h":  {12, 300},
	"6h":  {24, 900},
	"24h": {24, 3600},
	"7d":  {28, 21600},
}

// unitHash meniru unit() legacy: hash bilangan bulat -> [0,1).
func unitHash(n int64) float64 {
	x := uint32(n) ^ 0x9e3779b9
	x = (x ^ (x >> 16)) * 0x85ebca6b
	x = (x ^ (x >> 13)) * 0xc2b2ae35
	x = x ^ (x >> 16)
	return float64(x) / 4294967296
}

// timeLabelWIB: label WIB (UTC+7 tetap); 7d "DD/MM HH:MM", selain itu "HH:MM".
func timeLabelWIB(ts int64, rangeStr string) string {
	d := time.Unix(ts+7*3600, 0).UTC()
	hm := fmt.Sprintf("%02d:%02d", d.Hour(), d.Minute())
	if rangeStr == "7d" {
		return fmt.Sprintf("%02d/%02d %s", d.Day(), int(d.Month()), hm)
	}
	return hm
}

func dailyFactor(ts int64) float64 {
	hourUTC := float64(ts%86400) / 3600
	return 0.55 + 0.35*math.Cos(((hourUTC-13)/24)*2*math.Pi)
}

func generateTrafficTrendSeries(rangeStr string, nowSec int64) []TrafficTrendPoint {
	cfg := trafficMockConfig[rangeStr]
	end := floorDiv(nowSec, cfg.stepSec) * cfg.stepSec
	out := make([]TrafficTrendPoint, 0, cfg.points)
	for i := cfg.points - 1; i >= 0; i-- {
		ts := end - i*cfg.stepSec
		f := dailyFactor(ts)
		noise := 0.9 + unitHash(ts)*0.2
		download := round2(math.Max(0, 900*f*noise))
		upload := round2(math.Max(0, 180*f*(0.9+unitHash(ts+7)*0.2)))
		total := round2(download + upload)
		out = append(out, TrafficTrendPoint{
			Timestamp:    ts,
			TimeLabel:    timeLabelWIB(ts, rangeStr),
			DownloadMbps: download,
			UploadMbps:   upload,
			TotalMbps:    total,
			PeakMbps:     round2(total * (1.05 + unitHash(ts+13)*0.15)),
		})
	}
	return out
}

func f64ptr(v float64) *float64 { return &v }

func mockInterfaceSamples() []TrafficInterfaceSample {
	return []TrafficInterfaceSample{
		{ID: "if-1", RouterID: "rtr-core-1", RouterName: "RTR-CORE-01", InterfaceName: "ether1-WAN-Indosat", Role: "wan", RxMbps: 412.6, TxMbps: 88.4, Status: "up", SpeedLimitMbps: f64ptr(1000)},
		{ID: "if-2", RouterID: "rtr-core-1", RouterName: "RTR-CORE-01", InterfaceName: "ether2-WAN-Telkom", Role: "wan", RxMbps: 356.1, TxMbps: 71.9, RxErrorsPerMin: 2, Status: "up", SpeedLimitMbps: f64ptr(1000)},
		{ID: "if-3", RouterID: "rtr-core-1", RouterName: "RTR-CORE-01", InterfaceName: "sfp-plus1-CORE", Role: "uplink", RxMbps: 1840.3, TxMbps: 702.8, Status: "up", SpeedLimitMbps: f64ptr(10000)},
		{ID: "if-4", RouterID: "rtr-dist-1", RouterName: "RTR-DIST-01", InterfaceName: "ether3-LAN-OLT1", Role: "lan", RxMbps: 523.7, TxMbps: 109.2, RxErrorsPerMin: 1, Status: "up", SpeedLimitMbps: f64ptr(1000)},
		{ID: "if-5", RouterID: "rtr-dist-1", RouterName: "RTR-DIST-01", InterfaceName: "ether4-LAN-OLT2", Role: "lan", RxMbps: 468.9, TxMbps: 95.5, TxErrorsPerMin: 1, Status: "up", SpeedLimitMbps: f64ptr(1000)},
		{ID: "if-6", RouterID: "rtr-dist-1", RouterName: "RTR-DIST-01", InterfaceName: "ether5-LAN-OLT3", Role: "lan", RxMbps: 0, TxMbps: 0, Status: "down", SpeedLimitMbps: f64ptr(1000)},
		{ID: "if-7", RouterID: "rtr-hotspot-1", RouterName: "RTR-HOTSPOT-01", InterfaceName: "bridge-hotspot", Role: "hotspot", RxMbps: 64.2, TxMbps: 12.7, Status: "up", SpeedLimitMbps: f64ptr(200)},
	}
}

func mockTrafficOverview(rangeStr string, nowSec int64) TrafficOverview {
	series := generateTrafficTrendSeries(rangeStr, nowSec)
	last := series[len(series)-1]
	cfg := trafficMockConfig[rangeStr]
	sumTotal := 0.0
	peak := 0.0
	for _, p := range series {
		sumTotal += p.TotalMbps
		if p.PeakMbps > peak {
			peak = p.PeakMbps
		}
	}
	active := 0
	for _, i := range mockInterfaceSamples() {
		if i.Status == "up" {
			active++
		}
	}
	return TrafficOverview{
		CurrentDownloadMbps:   last.DownloadMbps,
		CurrentUploadMbps:     last.UploadMbps,
		PeakMbps:              peak,
		AvgMbps:               round2(sumTotal / float64(len(series))),
		TotalVolumeGb:         round2(sumTotal * float64(cfg.stepSec) / 8 / 1000),
		ActiveInterfacesCount: active,
		Range:                 rangeStr,
		SourceStatus:          "dummy",
		LastSampledAt:         FormatISOms(time.Unix(last.Timestamp, 0).UTC()),
	}
}
