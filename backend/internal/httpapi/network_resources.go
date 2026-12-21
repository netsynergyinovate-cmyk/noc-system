package httpapi

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/store"
)

// GET /api/routers/resources port persis
// getRouterResourcesSummary + summarizeRouterResources +
// defaultRouterDetails legacy. Cache laju per interface
// pindah proses Next -> Go (Q9: panggilan pertama sesudah
// flag nyala/rollback lambat 400 ms lagi). Semua router
// paralel allSettled; per router resource dulu, extras
// (queues/suhu/interfaces) paralel sesudahnya.

type routerInterfaceJSON struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Type    string  `json:"type"`
	Running bool    `json:"running"`
	RxByte  float64 `json:"rxByte"`
	TxByte  float64 `json:"txByte"`
	RxMbps  float64 `json:"rxMbps"`
	TxMbps  float64 `json:"txMbps"`
	Comment string  `json:"comment"`
}

type routerResourceJSON struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Host         string                 `json:"host"`
	Protocol     *string                `json:"protocol,omitempty"`
	Role         string                 `json:"role"`
	BoardModel   string                 `json:"boardModel"`
	RosVersion   string                 `json:"rosVersion"`
	CpuLoad      float64                `json:"cpuLoad"`
	MemoryUsage  float64                `json:"memoryUsage"`
	Uptime       string                 `json:"uptime"`
	Active       bool                   `json:"active"`
	QueueCount   *int                   `json:"queueCount,omitempty"`
	Temperature  *float64               `json:"temperature,omitempty"`
	PppoeCount   *int                   `json:"pppoeCount,omitempty"`
	LatencyMs    *float64               `json:"latencyMs,omitempty"`
	DownloadMbps *float64               `json:"currentDownloadMbps,omitempty"`
	UploadMbps   *float64               `json:"currentUploadMbps,omitempty"`
	PeakMbps     *float64               `json:"peakMbps,omitempty"`
	Interfaces   *[]routerInterfaceJSON `json:"interfaces,omitempty"`
}

// MarshalJSON: urutan kunci legacy beda per varian (spread
// base+extras vs offline vs mock demo); korpus gerbang
// membandingkan body utuh termasuk urutan kunci.
func (r routerResourceJSON) MarshalJSON() ([]byte, error) {
	type kv struct {
		k string
		v any
	}
	var fields []kv
	add := func(k string, v any) { fields = append(fields, kv{k, v}) }
	addOpt := func(k string, v any, present bool) {
		if present {
			add(k, v)
		}
	}
	switch {
	case r.Protocol == nil:
		// Mock demo defaultRouterDetails.
		add("id", r.ID)
		add("name", r.Name)
		add("host", r.Host)
		add("boardModel", r.BoardModel)
		add("rosVersion", r.RosVersion)
		add("role", r.Role)
		add("cpuLoad", r.CpuLoad)
		add("memoryUsage", r.MemoryUsage)
		add("uptime", r.Uptime)
		add("active", r.Active)
		addOpt("queueCount", r.QueueCount, r.QueueCount != nil)
		addOpt("temperature", r.Temperature, r.Temperature != nil)
		addOpt("pppoeCount", r.PppoeCount, r.PppoeCount != nil)
		addOpt("latencyMs", r.LatencyMs, r.LatencyMs != nil)
		addOpt("currentDownloadMbps", r.DownloadMbps, r.DownloadMbps != nil)
		addOpt("currentUploadMbps", r.UploadMbps, r.UploadMbps != nil)
		addOpt("peakMbps", r.PeakMbps, r.PeakMbps != nil)
		addOpt("interfaces", r.Interfaces, r.Interfaces != nil)
	case r.Active:
		add("id", r.ID)
		add("name", r.Name)
		add("host", r.Host)
		add("protocol", r.Protocol)
		add("role", r.Role)
		addOpt("queueCount", r.QueueCount, r.QueueCount != nil)
		addOpt("temperature", r.Temperature, r.Temperature != nil)
		addOpt("pppoeCount", r.PppoeCount, r.PppoeCount != nil)
		addOpt("latencyMs", r.LatencyMs, r.LatencyMs != nil)
		addOpt("currentDownloadMbps", r.DownloadMbps, r.DownloadMbps != nil)
		addOpt("currentUploadMbps", r.UploadMbps, r.UploadMbps != nil)
		addOpt("peakMbps", r.PeakMbps, r.PeakMbps != nil)
		addOpt("interfaces", r.Interfaces, r.Interfaces != nil)
		add("boardModel", r.BoardModel)
		add("rosVersion", r.RosVersion)
		add("cpuLoad", r.CpuLoad)
		add("memoryUsage", r.MemoryUsage)
		add("uptime", r.Uptime)
		add("active", r.Active)
	default:
		add("id", r.ID)
		add("name", r.Name)
		add("host", r.Host)
		add("protocol", r.Protocol)
		add("role", r.Role)
		add("boardModel", r.BoardModel)
		add("rosVersion", r.RosVersion)
		add("cpuLoad", r.CpuLoad)
		add("memoryUsage", r.MemoryUsage)
		add("uptime", r.Uptime)
		add("active", r.Active)
		addOpt("queueCount", r.QueueCount, r.QueueCount != nil)
		addOpt("temperature", r.Temperature, r.Temperature != nil)
		addOpt("pppoeCount", r.PppoeCount, r.PppoeCount != nil)
		addOpt("latencyMs", r.LatencyMs, r.LatencyMs != nil)
		addOpt("currentDownloadMbps", r.DownloadMbps, r.DownloadMbps != nil)
		addOpt("currentUploadMbps", r.UploadMbps, r.UploadMbps != nil)
		addOpt("peakMbps", r.PeakMbps, r.PeakMbps != nil)
		addOpt("interfaces", r.Interfaces, r.Interfaces != nil)
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := marshalNoEscape(f.k)
		if err != nil {
			return nil, err
		}
		val, err := marshalNoEscape(f.v)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(val)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

type peakCpuJSON struct {
	RouterName string  `json:"routerName"`
	Value      float64 `json:"value"`
}

type resourcesSummaryJSON struct {
	TotalRouters   int          `json:"totalRouters"`
	ActiveRouters  int          `json:"activeRouters"`
	OfflineRouters int          `json:"offlineRouters"`
	WarningRouters int          `json:"warningRouters"`
	AvgCpuLoad     float64      `json:"avgCpuLoad"`
	PeakCpuLoad    *peakCpuJSON `json:"peakCpuLoad"`
	AvgMemoryUsage float64      `json:"avgMemoryUsage"`
	TotalQueues    int          `json:"totalQueues"`
	TotalPppoe     int          `json:"totalPppoe"`
}

func summarizeResources(items []routerResourceJSON) resourcesSummaryJSON {
	active, warning, queues, pppoe := 0, 0, 0, 0
	var cpu, mem float64
	var peak *peakCpuJSON
	for _, item := range items {
		if item.QueueCount != nil {
			queues += *item.QueueCount
		}
		if item.PppoeCount != nil {
			pppoe += *item.PppoeCount
		}
		if !item.Active {
			continue
		}
		active++
		if item.CpuLoad > 80 {
			warning++
		}
		cpu += item.CpuLoad
		mem += item.MemoryUsage
		if peak == nil || item.CpuLoad > peak.Value {
			peak = &peakCpuJSON{item.Name, item.CpuLoad}
		}
	}
	avgCpu, avgMem := 0.0, 0.0
	if active > 0 {
		avgCpu = jsRound(cpu / float64(active))
		avgMem = jsRound(mem / float64(active))
	}
	return resourcesSummaryJSON{
		TotalRouters: len(items), ActiveRouters: active,
		OfflineRouters: len(items) - active, WarningRouters: warning,
		AvgCpuLoad: avgCpu, PeakCpuLoad: peak,
		AvgMemoryUsage: avgMem, TotalQueues: queues, TotalPppoe: pppoe,
	}
}

func mockResources() []routerResourceJSON {
	intp := func(n int) *int { return &n }
	fp := func(n float64) *float64 { return &n }
	return []routerResourceJSON{
		{ID: "router-1", Name: "RTR-Core-CCR2004", Host: "10.10.0.1",
			BoardModel: "CCR2004-1G-12S+2XS", RosVersion: "RouterOS v7.15.3",
			Role: "Core / BGP Edge", CpuLoad: 34, MemoryUsage: 41,
			Uptime: "48 hari", Active: true, QueueCount: intp(128),
			Temperature: fp(42), PppoeCount: intp(0)},
		{ID: "router-2", Name: "RTR-Distribusi-RB5009", Host: "10.10.0.2",
			BoardModel: "RB5009UG+S+IN", RosVersion: "RouterOS v7.16.1",
			Role: "Distribusi / PPPoE BRAS", CpuLoad: 88, MemoryUsage: 63,
			Uptime: "21 hari", Active: true, QueueCount: intp(64),
			Temperature: fp(51), PppoeCount: intp(0)},
		{ID: "router-3", Name: "RTR-Agg-CRS326", Host: "10.10.0.3",
			BoardModel: "CRS326-24G-2S+RM", RosVersion: "RouterOS v7.14.2",
			Role: "Aggregasi OLT", CpuLoad: 22, MemoryUsage: 37,
			Uptime: "92 hari", Active: true, QueueCount: intp(16),
			Temperature: fp(38), PppoeCount: intp(0)},
	}
}

func offlineResource(r store.ResourceRouter) routerResourceJSON {
	return routerResourceJSON{
		ID: r.ID, Name: r.Name, Host: r.Host, Protocol: &r.Protocol,
		Role: "Gateway Utama + BRAS", BoardModel: "-",
		RosVersion: "-", CpuLoad: 0, MemoryUsage: 0,
		Uptime: "Offline", Active: false,
	}
}

func clampPct(n float64) float64 {
	return math.Min(100, math.Max(0, jsRound(n)))
}

func (api *networkReadAPI) routersResources(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/routers/resources") {
		return
	}
	var items []routerResourceJSON
	if api.demo {
		items = mockResources()
	} else {
		ctx, cancel := liveCtx(r)
		defer cancel()
		routers, err := api.store.ResourceRouters(ctx)
		if err != nil {
			api.internal500(w, "/api/routers/resources", err)
			return
		}
		items = make([]routerResourceJSON, len(routers))
		var wg sync.WaitGroup
		for i, router := range routers {
			wg.Add(1)
			go func(i int, router store.ResourceRouter) {
				defer wg.Done()
				items[i] = api.resourceOne(ctx, router)
			}(i, router)
		}
		wg.Wait()
	}
	if items == nil {
		items = []routerResourceJSON{}
	}
	type data struct {
		Summary resourcesSummaryJSON `json:"summary"`
		Items   []routerResourceJSON `json:"items"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data data `json:"data"`
	}{data{summarizeResources(items), items}})
}

type rawIface struct {
	id, name, typ, comment string
	running, disabled      bool
	rxByte, txByte         float64
}

func toRawIfaces(data []byte) []rawIface {
	out := []rawIface{}
	for _, d := range rawRows(data) {
		out = append(out, rawIface{
			id: rawStr(d, ".id", ""), name: rawStr(d, "name", ""),
			typ: rawStr(d, "type", ""), comment: rawStr(d, "comment", ""),
			running: rawBool(d, "running"), disabled: rawBool(d, "disabled"),
			rxByte: rawNum(d, "rx-byte"), txByte: rawNum(d, "tx-byte"),
		})
	}
	return out
}

var tempNameRe = regexp.MustCompile(`^(cpu-)?temperature$`)

// resourceObject meniru getResource legacy persis:
// Array.isArray(data) ? data[0] : data, lalu non-objek
// menjadi {} (di sini nil, rawStr/rawNum aman atas nil).
// RouterOS REST /rest/system/resource membalas SATU
// OBJEK dan protokol api biner dinormalisasi collector
// menjadi objek singleton yang sama; bentuk array tetap
// diterima. Extras queues/interfaces legacy array-saja
// (getQueues/getInterfaces) dan health sudah
// objek-atau-array di parseTemperature, jadi ketiganya
// tidak diubah.
func resourceObject(data []byte) map[string]any {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		if len(arr) == 0 {
			return nil
		}
		v = arr[0]
	}
	obj, _ := v.(map[string]any)
	return obj
}

func (api *networkReadAPI) resourceOne(ctx context.Context, router store.ResourceRouter) routerResourceJSON {
	if router.Status != "aktif" || api.routers == nil {
		return offlineResource(router)
	}
	start := time.Now()
	resourceData, err := api.routers.Read(ctx, router.ID,
		"/rest/system/resource", url.Values{})
	if err != nil || !json.Valid(resourceData) {
		// Legacy res.json() melempar -> rejected ->
		// offline, extras tidak dibaca.
		return offlineResource(router)
	}
	latency := math.Max(0.8,
		jsRoundD(float64(time.Since(start).Microseconds())/1000, 1))
	d := resourceObject(resourceData)
	// Extras paralel: queues/suhu/interfaces, gagal -> 0/0/[].
	queueCh := make(chan int, 1)
	tempCh := make(chan float64, 1)
	ifaceCh := make(chan []routerInterfaceJSON, 1)
	go func() {
		data, err := api.routers.Read(ctx, router.ID,
			"/rest/queue/simple", url.Values{})
		if err != nil {
			queueCh <- 0
			return
		}
		queueCh <- len(rawRows(data))
	}()
	go func() {
		data, err := api.routers.Read(ctx, router.ID,
			"/rest/system/health", url.Values{})
		if err != nil {
			tempCh <- 0
			return
		}
		tempCh <- parseTemperature(data)
	}()
	go func() {
		ifaceCh <- api.resourceInterfaces(ctx, router.ID)
	}()
	queueCount := <-queueCh
	temperature := <-tempCh
	interfaces := <-ifaceCh

	var download, upload *float64
	for _, iface := range interfaces {
		if strings.Contains(strings.ToUpper(iface.Comment), "UPLINK") ||
			iface.Name == "ether2-lan0" {
			dl, ul := iface.RxMbps, iface.TxMbps
			download, upload = &dl, &ul
			break
		}
	}
	if rx, tx, ok, err := api.store.LatestTrafficMbps(ctx, router.ID); err == nil && ok {
		if download == nil || *download == 0 {
			v := jsRoundD(rx, 1)
			download = &v
		}
		if upload == nil || *upload == 0 {
			v := jsRoundD(tx, 1)
			upload = &v
		}
	}
	totalMemory := rawNum(d, "total-memory")
	freeMemory := rawNum(d, "free-memory")
	memoryUsage := 0.0
	if totalMemory > 0 {
		memoryUsage = clampPct((totalMemory - freeMemory) / totalMemory * 100)
	}
	return routerResourceJSON{
		ID: router.ID, Name: router.Name, Host: router.Host,
		Protocol: &router.Protocol, Role: "Gateway Utama + BRAS",
		BoardModel:  rawStr(d, "board-name", ""),
		RosVersion:  rawStr(d, "version", ""),
		CpuLoad:     clampPct(rawNum(d, "cpu-load")),
		MemoryUsage: memoryUsage,
		Uptime:      formatRouterOsUptime(rawStr(d, "uptime", "")),
		Active:      true, QueueCount: &queueCount,
		Temperature: &temperature, LatencyMs: &latency,
		DownloadMbps: download, UploadMbps: upload,
		Interfaces: &interfaces,
	}
}

func parseTemperature(data []byte) float64 {
	rows := rawRows(data)
	for _, row := range rows {
		if tempNameRe.MatchString(rawStr(row, "name", "")) {
			n := rawNum(row, "value")
			if n > 0 {
				return jsRound(n)
			}
			return 0
		}
	}
	// Bentuk lama satu objek {temperature:"43"}: rawRows
	// mengembalikan [] untuk objek; urai manual.
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err == nil {
		n := rawNum(obj, "temperature")
		if n > 0 {
			return jsRound(n)
		}
	}
	return 0
}

func (api *networkReadAPI) resourceInterfaces(ctx context.Context, routerID string) []routerInterfaceJSON {
	data, err := api.routers.Read(ctx, routerID, "/rest/interface", url.Values{})
	if err != nil {
		return []routerInterfaceJSON{}
	}
	list := toRawIfaces(data)
	tNow := api.now()
	api.ifaceMu.Lock()
	_, hasPrior := api.ifaceCache[routerID+":ether2-lan0"]
	api.ifaceMu.Unlock()
	if !hasPrior && len(list) > 0 {
		api.ifaceMu.Lock()
		for _, it := range list {
			api.ifaceCache[routerID+":"+it.name] =
				ifaceSample{it.rxByte, it.txByte, tNow}
		}
		api.ifaceMu.Unlock()
		select {
		case <-ctx.Done():
		case <-time.After(400 * time.Millisecond):
		}
		if data2, err := api.routers.Read(ctx, routerID,
			"/rest/interface", url.Values{}); err == nil {
			if second := toRawIfaces(data2); len(second) > 0 {
				list = second
				tNow = api.now()
			}
		}
	}
	out := []routerInterfaceJSON{}
	for _, it := range list {
		if it.disabled || strings.HasPrefix(it.name, "<pppoe-") {
			continue
		}
		key := routerID + ":" + it.name
		api.ifaceMu.Lock()
		prev, hasPrev := api.ifaceCache[key]
		api.ifaceCache[key] = ifaceSample{it.rxByte, it.txByte, tNow}
		api.ifaceMu.Unlock()
		rxMbps, txMbps := 0.0, 0.0
		if hasPrev && tNow.After(prev.ts) {
			dt := tNow.Sub(prev.ts).Seconds()
			if dt >= 0.35 && dt <= 30 {
				dRx := it.rxByte - prev.rxByte
				if dRx < 0 {
					dRx = it.rxByte
				}
				dTx := it.txByte - prev.txByte
				if dTx < 0 {
					dTx = it.txByte
				}
				rxMbps = math.Max(0, jsRoundD(dRx*8/(dt*1e6), 1))
				txMbps = math.Max(0, jsRoundD(dTx*8/(dt*1e6), 1))
			}
		}
		out = append(out, routerInterfaceJSON{
			ID: it.id, Name: it.name, Type: it.typ,
			Running: it.running, RxByte: it.rxByte, TxByte: it.txByte,
			RxMbps: rxMbps, TxMbps: txMbps, Comment: it.comment,
		})
	}
	return out
}
