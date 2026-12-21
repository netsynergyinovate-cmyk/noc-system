package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// OLTs 8 + ONUs 4 port persis devices.service + validator +
// classifier/stale/onu-change legacy. Sumber hidup OLT tetap
// HTTP HSGQ legacy (Q4 jangan ganti DB poller diam-diam).

type troubleJSON struct {
	Severity           string  `json:"severity"`
	Category           string  `json:"category"`
	IsTroubled         bool    `json:"isTroubled"`
	BadgeLabel         string  `json:"badgeLabel"`
	TroubleDescription string  `json:"troubleDescription"`
	Recommendation     string  `json:"recommendation"`
	RowClassName       *string `json:"rowClassName,omitempty"`
}

const (
	criticalRow = "bg-destructive/5 border-l-4 border-l-destructive"
	warningRow  = "bg-warning/5 border-l-4 border-l-warning"
)

func classifyTrouble(status string, rx, dist *float64) troubleJSON {
	strp := func(s string) *string { return &s }
	switch {
	case status == "los":
		return troubleJSON{"critical", "optical_los", true,
			"Kabel Putus (LOS)", "ONU kehilangan sinyal optik (LOS).",
			"Periksa sambungan kabel drop/pigtail atau ODP",
			strp(criticalRow)}
	case status == "offline":
		return troubleJSON{"warning", "power_off", true, "Modem Mati",
			"ONU offline, kemungkinan tanpa daya.",
			"Konfirmasi listrik pelanggan atau adaptor ONT",
			strp(warningRow)}
	case rx != nil && *rx < -27:
		return troubleJSON{"critical", "optical_critical", true,
			"Redaman Kritis (< -27 dBm)",
			fmt.Sprintf("RX %s dBm, di bawah batas kritis -27 dBm.",
				jsNum(*rx)),
			"Cleaning patchcord atau fusion ulang splicing optik",
			strp(criticalRow)}
	case rx != nil && *rx < -25:
		return troubleJSON{"warning", "optical_warning", true,
			"Sinyal Lemah (< -25 dBm)",
			fmt.Sprintf("RX %s dBm, di bawah batas -25 dBm.", jsNum(*rx)),
			"Optimasi redaman sebelum pelanggan komplain",
			strp(warningRow)}
	case dist != nil && *dist > 15000:
		return troubleJSON{"warning", "distance_anomaly", true,
			"Jarak Tidak Wajar",
			fmt.Sprintf("Jarak %s m melebihi 15000 m.", jsNum(*dist)),
			"Verifikasi pemetaan ONU ke port PON dan panjang kabel",
			strp(warningRow)}
	}
	return troubleJSON{"normal", "healthy", false, "Normal",
		"Tidak ada masalah terdeteksi.", "Tidak perlu tindakan", nil}
}

func jsNum(n float64) string {
	return store.JSNumberToString(n)
}

type troubleSummaryJSON struct {
	Total         int `json:"total"`
	Troubled      int `json:"troubled"`
	CriticalCount int `json:"criticalCount"`
	WarningCount  int `json:"warningCount"`
	LosCount      int `json:"losCount"`
	HealthyCount  int `json:"healthyCount"`
}

func summarizeTroubles(inputs []struct {
	Status string
	Rx     *float64
	Dist   *float64
}) troubleSummaryJSON {
	s := troubleSummaryJSON{Total: len(inputs)}
	for _, in := range inputs {
		e := classifyTrouble(in.Status, in.Rx, in.Dist)
		if e.IsTroubled {
			s.Troubled++
		} else {
			s.HealthyCount++
		}
		if e.Severity == "critical" {
			s.CriticalCount++
		}
		if e.Severity == "warning" {
			s.WarningCount++
		}
		if e.Category == "optical_los" {
			s.LosCount++
		}
	}
	return s
}

// --- OLT list/detail ---

type oltListJSON struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Host         string  `json:"host"`
	Brand        string  `json:"brand"`
	Driver       string  `json:"driver"`
	Username     string  `json:"username"`
	Status       string  `json:"status"`
	LastSeenAt   *string `json:"lastSeenAt"`
	CreatedAt    string  `json:"createdAt"`
	PonPortCount int64   `json:"ponPortCount"`
	OnuTotal     int64   `json:"onuTotal"`
	OnuOnline    int64   `json:"onuOnline"`
}

func (api *networkReadAPI) oltsList(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts") {
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	_, olts, err := api.store.ListDevices(ctx)
	if err != nil {
		api.internal500(w, "/api/olts", err)
		return
	}
	data := make([]oltListJSON, 0, len(olts))
	for _, o := range olts {
		data = append(data, oltListJSON{o.ID, o.Name, o.Host, o.Brand,
			o.Driver, o.Username, o.Status, isoPtrTime(o.LastSeenAt),
			isoTime(o.CreatedAt), o.PonPortCount, o.OnuTotal, o.OnuOnline})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []oltListJSON `json:"data"`
	}{data})
}

type oltPublicJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Host       string  `json:"host"`
	Brand      string  `json:"brand"`
	Driver     string  `json:"driver"`
	Username   string  `json:"username"`
	Status     string  `json:"status"`
	LastSeenAt *string `json:"lastSeenAt"`
	CreatedAt  string  `json:"createdAt"`
}

func (api *networkReadAPI) oltDetail(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeUUID422(w)
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	olt, err := api.store.OltByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}", err)
		return
	}
	if olt == nil {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"OLT tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data oltPublicJSON `json:"data"`
	}{oltPublicJSON{olt.ID, olt.Name, olt.Host, olt.Brand, olt.Driver,
		olt.Username, olt.Status, isoPtrTime(olt.LastSeenAt),
		isoTime(olt.CreatedAt)}})
}

// --- Live ONUs / optical ---

type liveOnuJSON struct {
	PonIndex       float64  `json:"ponIndex"`
	OnuIndex       float64  `json:"onuIndex"`
	SerialNumber   string   `json:"serialNumber"`
	MacAddress     string   `json:"macAddress"`
	Status         string   `json:"status"`
	RxPowerDbm     *float64 `json:"rxPowerDbm"`
	TxPowerDbm     *float64 `json:"txPowerDbm"`
	DistanceMeters *float64 `json:"distanceMeters"`
}

func toLiveOnu(o store.HsgqOnu) liveOnuJSON {
	return liveOnuJSON{o.PonIndex, o.OnuIndex, o.SerialNumber,
		o.MacAddress, o.Status, o.RxPowerDbm, o.TxPowerDbm,
		o.DistanceMeters}
}

func simOnus(ponIndex *int) []store.HsgqOnu {
	out := []store.HsgqOnu{}
	for p := 1; p <= 8; p++ {
		if ponIndex != nil && p != *ponIndex {
			continue
		}
		for o := 1; o <= 8; o++ {
			status := "online"
			if o%7 == 6 {
				status = "los"
			} else if o%5 == 3 {
				status = "offline"
			}
			onu := store.HsgqOnu{
				PonIndex: float64(p), OnuIndex: float64(o),
				SerialNumber: fmt.Sprintf("HSGQ%02X%04X", p, o),
				MacAddress:   fmt.Sprintf("00:1A:2B:%02X:00:%02X", p, o),
				Status:       status,
			}
			if status == "online" {
				rx := -(18 + float64((p+o)%8) + 0.5)
				tx := 2.1
				dist := float64(300*p + 40*o)
				onu.RxPowerDbm, onu.TxPowerDbm, onu.DistanceMeters =
					&rx, &tx, &dist
			}
			out = append(out, onu)
		}
	}
	return out
}

type liveFilter struct {
	ponIndex *int
	status   string
	q        string
	hasQ     bool
	isWeak   string
}

// parseLiveFilter: strict, Object.fromEntries (terakhir menang),
// gagal -> false (422 tanpa details). q trim maks 100 code unit.
func parseLiveFilter(r *http.Request, opticalOnly bool) (liveFilter, bool) {
	q := queryLast(r)
	var f liveFilter
	for k, v := range q {
		switch k {
		case "ponIndex":
			n := fase1.JSNumberString(v)
			if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) ||
				n < 1 || n > 128 {
				return f, false
			}
			i := int(n)
			f.ponIndex = &i
		case "status":
			if opticalOnly || (v != "online" && v != "offline" && v != "los") {
				return f, false
			}
			f.status = v
		case "q":
			if opticalOnly {
				return f, false
			}
			trimmed := jsTrim(v)
			if len(utf16.Encode([]rune(trimmed))) > 100 {
				return f, false
			}
			f.q, f.hasQ = trimmed, true
		case "isWeak":
			if opticalOnly || (v != "true" && v != "false") {
				return f, false
			}
			f.isWeak = v
		default:
			return f, false
		}
	}
	return f, true
}

type liveResult struct {
	oltID, oltName, source string
	items                  []store.HsgqOnu
}

// loadLiveOnus meniru getOltLiveOnus; found=false -> 404.
func (api *networkReadAPI) loadLiveOnus(r *http.Request, id string, f liveFilter) (*liveResult, bool, error) {
	mock := strings.HasPrefix(id, "olt-")
	if mock && !api.demo {
		return nil, false, nil
	}
	if !mock && !zodUUIDRe.MatchString(id) {
		return nil, false, nil
	}
	if mock || api.demo {
		// Simulator host 10.0.0.1 legacy tidak pernah gagal
		// .0/.255; nama olt-1 khusus, selain itu Pasar Minggu
		// (termasuk UUID asli saat demo).
		name := "OLT Pasar Minggu"
		if id == "olt-1" {
			name = "OLT Utama Kebon Jeruk"
		}
		return &liveResult{id, name, "simulator",
			filterLiveOnus(simOnus(f.ponIndex), f)}, true, nil
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	olt, err := api.store.OltByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if olt == nil {
		return nil, false, nil
	}
	creds, err := api.store.OltCreds(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if creds == nil {
		return nil, false, nil
	}
	onus, err := api.store.HsgqOnus(ctx, *creds, f.ponIndex)
	if err != nil {
		return nil, false, err
	}
	return &liveResult{id, olt.Name, "live",
		filterLiveOnus(onus, f)}, true, nil
}

func filterLiveOnus(onus []store.HsgqOnu, f liveFilter) []store.HsgqOnu {
	q := strings.ToLower(f.q)
	out := []store.HsgqOnu{}
	for _, o := range onus {
		if f.status != "" && o.Status != f.status {
			continue
		}
		if f.hasQ && q != "" &&
			!strings.Contains(strings.ToLower(o.SerialNumber), q) &&
			!strings.Contains(strings.ToLower(o.MacAddress), q) {
			continue
		}
		if f.isWeak != "" {
			weak := o.RxPowerDbm != nil && *o.RxPowerDbm < -27
			if weak != (f.isWeak == "true") {
				continue
			}
		}
		out = append(out, o)
	}
	return out
}

func (api *networkReadAPI) oltLiveOnus(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}/onus") {
		return
	}
	f, ok := parseLiveFilter(r, false)
	if !ok {
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"VALIDATION_ERROR", "Parameter filter tidak valid.")
		return
	}
	result, found, err := api.loadLiveOnus(r, r.PathValue("id"), f)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onus", err)
		return
	}
	if !found {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"OLT tidak ditemukan.")
		return
	}
	items := make([]liveOnuJSON, 0, len(result.items))
	online, offline, los := 0, 0, 0
	for _, o := range result.items {
		items = append(items, toLiveOnu(o))
		switch o.Status {
		case "online":
			online++
		case "offline":
			offline++
		case "los":
			los++
		}
	}
	type summary struct {
		Total   int `json:"total"`
		Online  int `json:"online"`
		Offline int `json:"offline"`
		Los     int `json:"los"`
	}
	type data struct {
		OltID    string        `json:"oltId"`
		OltName  string        `json:"oltName"`
		Source   string        `json:"source"`
		SyncedAt int64         `json:"syncedAt"`
		Summary  summary       `json:"summary"`
		Items    []liveOnuJSON `json:"items"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
		Data    data `json:"data"`
	}{true, data{result.oltID, result.oltName, result.source,
		api.now().Unix(),
		summary{len(items), online, offline, los}, items}})
}

type opticalOnuJSON struct {
	liveOnuJSON
	LossDb     *float64    `json:"lossDb"`
	Category   string      `json:"category"`
	IsWeak     bool        `json:"isWeak"`
	Trouble    troubleJSON `json:"trouble"`
	IsTroubled bool        `json:"isTroubled"`
}

func (api *networkReadAPI) oltOptical(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}/optical") {
		return
	}
	f, ok := parseLiveFilter(r, true)
	if !ok {
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"VALIDATION_ERROR", "Parameter filter tidak valid.")
		return
	}
	result, found, err := api.loadLiveOnus(r, r.PathValue("id"), f)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/optical", err)
		return
	}
	if !found {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"OLT tidak ditemukan.")
		return
	}
	items := make([]opticalOnuJSON, 0, len(result.items))
	var rxs []float64
	online, normal, warning, critical := 0, 0, 0, 0
	for _, o := range result.items {
		category := "normal"
		if o.Status != "online" || o.RxPowerDbm == nil || *o.RxPowerDbm < -30 {
			category = "critical"
		} else if *o.RxPowerDbm < -27 || *o.RxPowerDbm > -8 {
			category = "warning"
		}
		switch category {
		case "normal":
			normal++
		case "warning":
			warning++
		case "critical":
			critical++
		}
		if o.Status == "online" {
			online++
			if o.RxPowerDbm != nil {
				rxs = append(rxs, *o.RxPowerDbm)
			}
		}
		var loss *float64
		if o.TxPowerDbm != nil && o.RxPowerDbm != nil {
			v := jsRoundD(*o.TxPowerDbm-*o.RxPowerDbm, 2)
			loss = &v
		}
		trouble := classifyTrouble(o.Status, o.RxPowerDbm, nil)
		items = append(items, opticalOnuJSON{
			toLiveOnu(o), loss, category,
			o.RxPowerDbm != nil && *o.RxPowerDbm < -27,
			trouble, trouble.IsTroubled})
	}
	var avg, minRx, maxRx *float64
	if len(rxs) > 0 {
		sum, mn, mx := 0.0, rxs[0], rxs[0]
		for _, v := range rxs {
			sum += v
			mn = math.Min(mn, v)
			mx = math.Max(mx, v)
		}
		a := jsRoundD(sum/float64(len(rxs)), 1)
		avg, minRx, maxRx = &a, &mn, &mx
	}
	type summary struct {
		TotalOnus     int      `json:"totalOnus"`
		OnlineOnus    int      `json:"onlineOnus"`
		NormalCount   int      `json:"normalCount"`
		WarningCount  int      `json:"warningCount"`
		CriticalCount int      `json:"criticalCount"`
		AvgRxDbm      *float64 `json:"avgRxDbm"`
		MinRxDbm      *float64 `json:"minRxDbm"`
		MaxRxDbm      *float64 `json:"maxRxDbm"`
	}
	type data struct {
		OltID    string           `json:"oltId"`
		OltName  string           `json:"oltName"`
		Source   string           `json:"source"`
		SyncedAt int64            `json:"syncedAt"`
		Summary  summary          `json:"summary"`
		Items    []opticalOnuJSON `json:"items"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
		Data    data `json:"data"`
	}{true, data{result.oltID, result.oltName, result.source,
		api.now().Unix(),
		summary{len(items), online, normal, warning, critical,
			avg, minRx, maxRx}, items}})
}

// --- PON ports ---

type ponSummaryJSON struct {
	ID             string  `json:"id"`
	OltID          string  `json:"oltId"`
	OltName        string  `json:"oltName"`
	PonIndex       float64 `json:"ponIndex"`
	Name           string  `json:"name"`
	Status         string  `json:"status"`
	Capacity       float64 `json:"capacity"`
	OnuCount       float64 `json:"onuCount"`
	OnlineOnuCount float64 `json:"onlineOnuCount"`
	TxPowerDbm     float64 `json:"txPowerDbm"`
	AvgRxPowerDbm  float64 `json:"avgRxPowerDbm"`
}

// seeded mulberry32 persis pon-ports.ts (charCodeAt UTF-16).
func seededRand(text string) func() float64 {
	var h uint32 = 1779033703
	for _, unit := range utf16.Encode([]rune(text)) {
		h = (h ^ uint32(unit)) * 3432918353
		h = (h << 13) | (h >> 19)
	}
	a := h
	return func() float64 {
		a += 0x6d2b79f5
		t := a
		t = (t ^ (t >> 15)) * (t | 1)
		t ^= t + ((t ^ (t >> 7)) * (t | 61))
		return float64(t^(t>>14)) / 4294967296
	}
}

func round1(n float64) float64 { return jsRoundD(n, 1) }

func mockPonPorts(oltID, oltName string) []ponSummaryJSON {
	capacity := 128.0
	if regexp.MustCompile(`(?i)epon`).MatchString(oltID) {
		capacity = 64
	}
	out := []ponSummaryJSON{}
	for i := 1; i <= 8; i++ {
		rand := seededRand(fmt.Sprintf("%s:%d", oltID, i))
		down := rand() < 0.1
		onuCount, online := 0.0, 0.0
		if !down {
			onuCount = math.Floor(capacity * (0.1 + rand()*0.75))
			online = math.Floor(onuCount * (0.8 + rand()*0.2))
		}
		status := "up"
		if down {
			status = "down"
		}
		out = append(out, ponSummaryJSON{
			ID: fmt.Sprintf("%s-pon-%d", oltID, i), OltID: oltID,
			OltName: oltName, PonIndex: float64(i),
			Name: fmt.Sprintf("PON 1/1/%d", i), Status: status,
			Capacity: capacity, OnuCount: onuCount,
			OnlineOnuCount: online,
			TxPowerDbm:     round1(2 + rand()*1.5),
			AvgRxPowerDbm:  round1(-17 - rand()*10),
		})
	}
	return out
}

func (api *networkReadAPI) oltPonPorts(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}/pon") {
		return
	}
	id := r.PathValue("id")
	write := func(ports []ponSummaryJSON) {
		writeFase1JSON(w, http.StatusOK, struct {
			Success bool             `json:"success"`
			Data    []ponSummaryJSON `json:"data"`
		}{true, ports})
	}
	notFound := func() {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"OLT tidak ditemukan.")
	}
	if strings.HasPrefix(id, "olt-") && !api.demo {
		notFound()
		return
	}
	if strings.HasPrefix(id, "olt-") || api.demo {
		name := "OLT Pasar Minggu"
		if id == "olt-1" {
			name = "OLT Utama Kebon Jeruk"
		}
		write(mockPonPorts(id, name))
		return
	}
	if !zodUUIDRe.MatchString(id) {
		notFound()
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	olt, err := api.store.OltByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon", err)
		return
	}
	if olt == nil {
		notFound()
		return
	}
	rows, totals, err := api.store.PonPortsDB(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon", err)
		return
	}
	if len(rows) > 0 {
		ports := []ponSummaryJSON{}
		for _, p := range rows {
			onuCount := math.Max(float64(totals[p.PonIndex]),
				float64(p.OnuOnlineCount))
			status := "down"
			if p.RxPower != nil || p.OnuOnlineCount > 0 {
				status = "up"
			}
			tx, rx := 0.0, 0.0
			if p.TxPower != nil {
				tx = *p.TxPower
			}
			if p.RxPower != nil {
				rx = *p.RxPower
			}
			ports = append(ports, ponSummaryJSON{
				ID:    fmt.Sprintf("%s-pon-%d", id, p.PonIndex),
				OltID: id, OltName: olt.Name,
				PonIndex: float64(p.PonIndex),
				Name:     fmt.Sprintf("PON %d", p.PonIndex),
				Status:   status, Capacity: 128, OnuCount: onuCount,
				OnlineOnuCount: float64(p.OnuOnlineCount),
				TxPowerDbm:     tx, AvgRxPowerDbm: rx})
		}
		write(ports)
		return
	}
	creds, err := api.store.OltCreds(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon", err)
		return
	}
	if creds == nil {
		notFound()
		return
	}
	livePorts, err := api.store.HsgqPonPorts(ctx, *creds)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon", err)
		return
	}
	ports := []ponSummaryJSON{}
	for _, p := range livePorts {
		tx, rx := 0.0, 0.0
		if p.TxPowerDbm != nil {
			tx = *p.TxPowerDbm
		}
		if p.RxPowerDbm != nil {
			rx = *p.RxPowerDbm
		}
		ports = append(ports, ponSummaryJSON{
			ID:    fmt.Sprintf("%s-pon-%s", id, jsNum(p.PonIndex)),
			OltID: id, OltName: olt.Name, PonIndex: p.PonIndex,
			Name: p.Name, Status: p.Status, Capacity: p.Capacity,
			OnuCount: math.Max(float64(totals[int(p.PonIndex)]),
				p.OnuOnlineCount),
			OnlineOnuCount: p.OnuOnlineCount,
			TxPowerDbm:     tx, AvgRxPowerDbm: rx})
	}
	write(ports)
}

// --- PON port detail ---

type ponOnuJSON struct {
	OnuIndex       int         `json:"onuIndex"`
	CustomerName   *string     `json:"customerName"`
	PppoeUsername  *string     `json:"pppoeUsername"`
	Address        *string     `json:"address"`
	OntModel       *string     `json:"ontModel"`
	SerialNumber   *string     `json:"serialNumber"`
	MacAddress     *string     `json:"macAddress"`
	DistanceMeters *float64    `json:"distanceMeters"`
	RxPowerDbm     *float64    `json:"rxPowerDbm"`
	TxPowerDbm     *float64    `json:"txPowerDbm"`
	Status         string      `json:"status"`
	IsWeak         bool        `json:"isWeak"`
	LastSeenAt     int64       `json:"lastSeenAt"`
	Trouble        troubleJSON `json:"trouble"`
	IsTroubled     bool        `json:"isTroubled"`
	// mock: urutan kunci mock legacy beda dari jalur DB.
	mock bool
}

// MarshalJSON: DB legacy serial/mac/distance sebelum rx;
// mock legacy rx/tx/status sebelum serial (korpus gerbang).
func (o ponOnuJSON) MarshalJSON() ([]byte, error) {
	type kv struct {
		k string
		v any
	}
	fields := []kv{
		{"onuIndex", o.OnuIndex},
		{"customerName", o.CustomerName},
		{"pppoeUsername", o.PppoeUsername},
		{"address", o.Address},
		{"ontModel", o.OntModel},
	}
	if o.mock {
		fields = append(fields,
			kv{"rxPowerDbm", o.RxPowerDbm},
			kv{"txPowerDbm", o.TxPowerDbm},
			kv{"status", o.Status},
			kv{"serialNumber", o.SerialNumber},
			kv{"macAddress", o.MacAddress},
			kv{"distanceMeters", o.DistanceMeters})
	} else {
		fields = append(fields,
			kv{"serialNumber", o.SerialNumber},
			kv{"macAddress", o.MacAddress},
			kv{"distanceMeters", o.DistanceMeters},
			kv{"rxPowerDbm", o.RxPowerDbm},
			kv{"txPowerDbm", o.TxPowerDbm},
			kv{"status", o.Status})
	}
	fields = append(fields,
		kv{"isWeak", o.IsWeak},
		kv{"lastSeenAt", o.LastSeenAt},
		kv{"trouble", o.Trouble},
		kv{"isTroubled", o.IsTroubled})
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

type ponPortJSON struct {
	ID               string             `json:"id"`
	OltName          string             `json:"oltName"`
	OltHost          string             `json:"oltHost"`
	PonIndex         int                `json:"ponIndex"`
	Name             string             `json:"name"`
	Capacity         int                `json:"capacity"`
	Status           string             `json:"status"`
	TxPowerDbm       *float64           `json:"txPowerDbm"`
	RxPowerDbm       *float64           `json:"rxPowerDbm"`
	AttenuationDb    *float64           `json:"attenuationDb"`
	TotalOnu         int                `json:"totalOnu"`
	OnlineOnu        int                `json:"onlineOnu"`
	SyncedAt         int64              `json:"syncedAt"`
	Onus             []ponOnuJSON       `json:"onus"`
	TroubleSummary   troubleSummaryJSON `json:"troubleSummary"`
	TroubledOnuCount int                `json:"troubledOnuCount"`
	WeakOnuCount     int                `json:"weakOnuCount"`
	LosOnuCount      int                `json:"losOnuCount"`
	Source           string             `json:"source"`
}

// MarshalJSON: mock legacy source sebelum weak/los (spread
// mock + troubleSummary), DB legacy source terakhir.
func (p ponPortJSON) MarshalJSON() ([]byte, error) {
	type kv struct {
		k string
		v any
	}
	fields := []kv{
		{"id", p.ID}, {"oltName", p.OltName}, {"oltHost", p.OltHost},
		{"ponIndex", p.PonIndex}, {"name", p.Name},
		{"capacity", p.Capacity}, {"status", p.Status},
		{"txPowerDbm", p.TxPowerDbm}, {"rxPowerDbm", p.RxPowerDbm},
		{"attenuationDb", p.AttenuationDb}, {"totalOnu", p.TotalOnu},
		{"onlineOnu", p.OnlineOnu}, {"syncedAt", p.SyncedAt},
		{"onus", p.Onus}, {"troubleSummary", p.TroubleSummary},
		{"troubledOnuCount", p.TroubledOnuCount},
	}
	if p.Source == "mock" {
		fields = append(fields, kv{"source", p.Source})
	}
	fields = append(fields,
		kv{"weakOnuCount", p.WeakOnuCount},
		kv{"losOnuCount", p.LosOnuCount})
	if p.Source != "mock" {
		fields = append(fields, kv{"source", p.Source})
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

var (
	mockFirst   = []string{"Budi", "Dewi", "Agus", "Siti", "Rudi", "Wati", "Joko", "Rina", "Eko", "Lestari", "Hendra", "Putri"}
	mockLast    = []string{"Santoso", "Wijaya", "Pratama", "Hidayat", "Kusuma", "Lubis", "Nugroho", "Saputra"}
	mockStreets = []string{"Jl. Melati", "Jl. Mawar", "Jl. Kenanga", "Jl. Anggrek", "Jl. Dahlia", "Jl. Flamboyan"}
	mockModels  = []string{"Huawei HG8245H5", "ZTE F609 v3", "Fiberhome AN5506-04", "ZTE F670L DualBand", "Huawei HG8145V5"}
)

func mockPonPort(oltID string, ponIndex int, name, host *string) ponPortJSON {
	const syncedAt = 1760000000
	rand := seededRand(fmt.Sprintf("1:%d", ponIndex))
	hex := func(len int) string {
		var b strings.Builder
		for i := 0; i < len; i++ {
			fmt.Fprintf(&b, "%X", int(math.Floor(rand()*16)))
		}
		return b.String()
	}
	tx := round1(2 + rand()*1.5)
	total := 16 + int(math.Floor(rand()*17))
	onus := []ponOnuJSON{}
	for i := 1; i <= total; i++ {
		weak := i%7 == 0
		los := i%11 == 0
		var rx float64
		if los {
			rx = -38
		} else if weak {
			rx = round1(-27.5 - rand()*2.5)
		} else {
			rx = round1(-17 - rand()*8)
		}
		offline := !los && (i%5 == 3 || rand() < 0.12)
		unseen := los || offline
		first := mockFirst[int(math.Floor(rand()*float64(len(mockFirst))))]
		last := mockLast[int(math.Floor(rand()*float64(len(mockLast))))]
		status := "online"
		if los {
			status = "los"
		} else if offline {
			status = "offline"
		}
		customerName := first + " " + last
		pppoe := fmt.Sprintf("%s.%s1%d%d",
			strings.ToLower(first), strings.ToLower(last), ponIndex, i)
		address := fmt.Sprintf("%s No. %d",
			mockStreets[int(math.Floor(rand()*float64(len(mockStreets))))],
			1+int(math.Floor(rand()*60)))
		model := mockModels[int(math.Floor(rand()*float64(len(mockModels))))]
		onuTx := round1(1.5 + rand()*1.5)
		prefix := "HSGQ"
		if rand() >= 0.5 {
			prefix = "ZTEG"
		}
		serial := prefix + hex(8)
		macParts := make([]string, 6)
		for j := range macParts {
			macParts[j] = hex(2)
		}
		mac := strings.Join(macParts, ":")
		dist := float64(150 + int(math.Floor(rand()*3351)))
		lastSeen := int64(syncedAt)
		if unseen {
			lastSeen = syncedAt - 600 - int64(math.Floor(rand()*86400))
		}
		trouble := classifyTrouble(status, &rx, &dist)
		onus = append(onus, ponOnuJSON{
			OnuIndex: i, CustomerName: &customerName,
			PppoeUsername: &pppoe, Address: &address,
			OntModel: &model, RxPowerDbm: &rx, TxPowerDbm: &onuTx,
			Status: status, SerialNumber: &serial, MacAddress: &mac,
			DistanceMeters: &dist, IsWeak: rx < -27,
			LastSeenAt: lastSeen, Trouble: trouble,
			IsTroubled: trouble.IsTroubled, mock: true})
	}
	online := 0
	rxSum := 0.0
	inputs := make([]struct {
		Status string
		Rx     *float64
		Dist   *float64
	}, 0, len(onus))
	for _, o := range onus {
		if o.Status == "online" {
			online++
			rxSum += *o.RxPowerDbm
		}
		inputs = append(inputs, struct {
			Status string
			Rx     *float64
			Dist   *float64
		}{o.Status, o.RxPowerDbm, o.DistanceMeters})
	}
	avgRx := 0.0
	if online > 0 {
		avgRx = rxSum / float64(online)
	} else {
		for _, o := range onus {
			avgRx += *o.RxPowerDbm
		}
		avgRx /= float64(len(onus))
	}
	summary := summarizeTroubles(inputs)
	oltName, oltHost := "OLT-GPON-CORE-01", "10.10.0.10"
	if name != nil && host != nil {
		oltName, oltHost = *name, *host
	}
	rxRounded := round1(avgRx)
	attenuation := round1(tx - avgRx)
	return ponPortJSON{
		ID:      fmt.Sprintf("%s:%d", oltID, ponIndex),
		OltName: oltName, OltHost: oltHost, PonIndex: ponIndex,
		Name: fmt.Sprintf("PON 1/1/%d", ponIndex), Capacity: 128,
		Status: "up", TxPowerDbm: &tx, RxPowerDbm: &rxRounded,
		AttenuationDb: &attenuation, TotalOnu: len(onus),
		OnlineOnu: online, SyncedAt: syncedAt, Onus: onus,
		TroubleSummary: summary, TroubledOnuCount: summary.Troubled,
		WeakOnuCount: summary.WarningCount,
		LosOnuCount:  summary.LosCount, Source: "mock"}
}

var ponIndexRe = regexp.MustCompile(`^\d{1,6}$`)

func (api *networkReadAPI) oltPonPort(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}/pon/{ponIndex}") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeUUID422(w)
		return
	}
	rawPon := r.PathValue("ponIndex")
	if !ponIndexRe.MatchString(rawPon) {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", `Invalid string: must match pattern /^\d{1,6}$/`}})
		return
	}
	ponIndex, _ := strconv.Atoi(rawPon)
	if ponIndex < 1 {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", "Invalid input"}})
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	olt, err := api.store.OltByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon/{ponIndex}", err)
		return
	}
	write := func(port ponPortJSON) {
		writeFase1JSON(w, http.StatusOK, struct {
			Data ponPortJSON `json:"data"`
		}{port})
	}
	if olt == nil {
		if api.demo {
			write(mockPonPort(id, ponIndex, nil, nil))
			return
		}
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Port PON tidak ditemukan.")
		return
	}
	port, onuRows, err := api.store.PonPortDetailDB(ctx, id, ponIndex)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/pon/{ponIndex}", err)
		return
	}
	if port == nil && len(onuRows) == 0 {
		if api.demo {
			write(mockPonPort(id, ponIndex, &olt.Name, &olt.Host))
			return
		}
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Port PON tidak ditemukan.")
		return
	}
	onus := []ponOnuJSON{}
	inputs := make([]struct {
		Status string
		Rx     *float64
		Dist   *float64
	}, 0, len(onuRows))
	online := 0
	for _, o := range onuRows {
		trouble := classifyTrouble(o.Status, o.Rx, nil)
		if o.Status == "online" {
			online++
		}
		onus = append(onus, ponOnuJSON{
			OnuIndex: o.OnuIndex, CustomerName: o.CustomerName,
			PppoeUsername: o.PppoeUsername, Address: o.Address,
			RxPowerDbm: o.Rx, TxPowerDbm: o.Tx, Status: o.Status,
			SerialNumber: o.SerialNumber,
			IsWeak:       o.Rx != nil && *o.Rx < -27,
			LastSeenAt:   o.CapturedAt.Unix(), Trouble: trouble,
			IsTroubled: trouble.IsTroubled})
		inputs = append(inputs, struct {
			Status string
			Rx     *float64
			Dist   *float64
		}{o.Status, o.Rx, nil})
	}
	summary := summarizeTroubles(inputs)
	var tx, rx, attenuation *float64
	onlineOnu := online
	syncedAt := onuRows[0].CapturedAt.Unix()
	if port != nil {
		tx, rx, attenuation = port.TxPower, port.RxPower, port.Attenuation
		onlineOnu = port.OnuOnlineCount
		syncedAt = port.CapturedAt.Unix()
	}
	write(ponPortJSON{
		ID: fmt.Sprintf("%s:%d", id, ponIndex), OltName: olt.Name,
		OltHost: olt.Host, PonIndex: ponIndex,
		Name: fmt.Sprintf("PON 1/1/%d", ponIndex), Capacity: 128,
		Status: "up", TxPowerDbm: tx, RxPowerDbm: rx,
		AttenuationDb: attenuation, TotalOnu: len(onus),
		OnlineOnu: onlineOnu, SyncedAt: syncedAt, Onus: onus,
		TroubleSummary: summary, TroubledOnuCount: summary.Troubled,
		WeakOnuCount: summary.WarningCount,
		LosOnuCount:  summary.LosCount, Source: "db"})
}

// --- Critical optics ---

func (api *networkReadAPI) criticalOptics(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/critical-optics") {
		return
	}
	raw := r.URL.Query().Get("limit")
	limitF := 6.0
	if raw != "" {
		limitF = fase1.JSNumberString(raw)
	}
	limitF = math.Max(1, math.Min(20, limitF))
	limitNaN := math.IsNaN(limitF)
	limit := 0
	if !limitNaN {
		if limitF != math.Trunc(limitF) {
			// Bukti korpus gerbang: limit=1.5 legacy LIMIT
			// float di PG -> error -> 500 generik.
			api.internal500(w, "/api/olts/critical-optics",
				fmt.Errorf("limit float legacy"))
			return
		}
		limit = int(limitF)
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	rows, err := api.store.CriticalOptics(ctx, limit, limitNaN)
	if err != nil {
		api.internal500(w, "/api/olts/critical-optics", err)
		return
	}
	type item struct {
		ID           string  `json:"id"`
		User         string  `json:"user"`
		Pon          string  `json:"pon"`
		Odp          string  `json:"odp"`
		Rx           float64 `json:"rx"`
		Badge        string  `json:"badge"`
		SerialNumber *string `json:"serialNumber"`
		PonIndex     int     `json:"ponIndex"`
		OnuIndex     int     `json:"onuIndex"`
	}
	data := []item{}
	for _, row := range rows {
		user := ""
		if row.PppoeUsername != nil && *row.PppoeUsername != "" {
			user = *row.PppoeUsername
		} else if row.CustomerName != nil && *row.CustomerName != "" {
			user = *row.CustomerName
		} else if row.SerialNumber != nil && *row.SerialNumber != "" {
			user = "ONT " + *row.SerialNumber
		} else {
			user = fmt.Sprintf("ONU %d/%d", row.PonIndex, row.OnuIndex)
		}
		odp := ""
		if row.OdpName != nil && *row.OdpName != "" {
			odp = *row.OdpName
		} else if row.Address != nil && *row.Address != "" {
			odp = *row.Address
		} else if row.SerialNumber != nil && *row.SerialNumber != "" {
			odp = "SN: " + *row.SerialNumber
		} else {
			odp = "Jaringan Distribusi"
		}
		badge := "Degrading"
		if row.RxPower < -27 {
			badge = "Critical"
		} else if row.RxPower < -26 {
			badge = "High Atten"
		}
		data = append(data, item{row.ID, user,
			fmt.Sprintf("PON %d • ONU %d", row.PonIndex, row.OnuIndex),
			odp, row.RxPower, badge, row.SerialNumber,
			row.PonIndex, row.OnuIndex})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool   `json:"ok"`
		Data []item `json:"data"`
	}{true, data})
}

// --- ONUs DB ---

type onuJSON struct {
	ID            string      `json:"id"`
	Model         *string     `json:"model"`
	OltID         string      `json:"oltId"`
	OltName       string      `json:"oltName"`
	PonIndex      int         `json:"ponIndex"`
	OnuIndex      int         `json:"onuIndex"`
	Description   *string     `json:"description"`
	SerialNumber  *string     `json:"serialNumber"`
	CustomerID    *string     `json:"customerId"`
	CustomerName  *string     `json:"customerName"`
	PppoeUsername *string     `json:"pppoeUsername"`
	RxPower       *float64    `json:"rxPower"`
	TxPower       *float64    `json:"txPower"`
	Attenuation   *float64    `json:"attenuation"`
	Status        string      `json:"status"`
	CapturedAt    string      `json:"capturedAt"`
	OfflineSince  *string     `json:"offlineSince"`
	IsWeak        bool        `json:"isWeak"`
	Trouble       troubleJSON `json:"trouble"`
	IsTroubled    bool        `json:"isTroubled"`
}

func toOnuJSON(o store.OnuRow) onuJSON {
	trouble := classifyTrouble(o.Status, o.RxPower, nil)
	return onuJSON{o.ID, o.Model, o.OltID, o.OltName, o.PonIndex,
		o.OnuIndex, o.Description, o.SerialNumber, o.CustomerID,
		o.CustomerName, o.PppoeUsername, o.RxPower, o.TxPower,
		o.Attenuation, o.Status, isoTime(o.CapturedAt),
		isoPtrTime(o.OfflineSince), o.IsWeak, trouble,
		trouble.IsTroubled}
}

var digit19Re = regexp.MustCompile(`^\d{1,9}$`)

func clampQueryInt(v string, min, max, fallback int) int {
	if !digit19Re.MatchString(v) {
		return fallback
	}
	n, _ := strconv.Atoi(v)
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

func boolQuery(v string, present bool) *bool {
	if !present {
		return nil
	}
	if v == "true" {
		b := true
		return &b
	}
	if v == "false" {
		b := false
		return &b
	}
	return nil
}

func (api *networkReadAPI) onusList(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/onus") {
		return
	}
	q := r.URL.Query()
	get := func(k string) (string, bool) {
		vals, ok := q[k]
		if !ok || len(vals) == 0 {
			return "", false
		}
		return vals[0], true
	}
	var p store.ListOnusParams
	if v, _ := get("oltId"); zodUUIDRe.MatchString(v) {
		p.OltID = v
	}
	if v, _ := get("customerId"); zodUUIDRe.MatchString(v) {
		p.CustomerID = v
	}
	if v, _ := get("status"); v == "online" || v == "offline" {
		p.Status = v
	}
	v, present := get("isWeak")
	p.IsWeak = boolQuery(v, present)
	v, present = get("isTroubled")
	if !present {
		v, present = get("troubled")
	}
	p.IsTroubled = boolQuery(v, present)
	v, present = get("isMapped")
	if !present {
		v, present = get("mapped")
	}
	p.IsMapped = boolQuery(v, present)
	if v, _ := get("q"); true {
		p.Q = jsSlice(jsTrim(v), 100)
	}
	v, _ = get("limit")
	p.Limit = clampQueryInt(v, 1, 200, 50)
	v, _ = get("offset")
	p.Offset = clampQueryInt(v, 0, 1000000, 0)
	ctx, cancel := dbCtx(r)
	defer cancel()
	items, total, err := api.store.ListOnus(ctx, p)
	if err != nil {
		api.internal500(w, "/api/onus", err)
		return
	}
	out := make([]onuJSON, 0, len(items))
	for _, o := range items {
		out = append(out, toOnuJSON(o))
	}
	type data struct {
		Items []onuJSON `json:"items"`
		Total int64     `json:"total"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data data `json:"data"`
	}{data{out, total}})
}

func (api *networkReadAPI) onuDetail(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/onus/{id}") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeUUID422(w)
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	onu, err := api.store.OnuByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/onus/{id}", err)
		return
	}
	if onu == nil {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"ONU tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data onuJSON `json:"data"`
	}{toOnuJSON(*onu)})
}

func (api *networkReadAPI) onuMap(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/onus/{id}/map") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeUUID422(w)
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	onu, err := api.store.OnuByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/onus/{id}/map", err)
		return
	}
	if onu == nil {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"ONU tidak ditemukan.")
		return
	}
	type data struct {
		OnuID         string  `json:"onuId"`
		OltID         string  `json:"oltId"`
		OltName       string  `json:"oltName"`
		PonIndex      int     `json:"ponIndex"`
		OnuIndex      int     `json:"onuIndex"`
		CustomerID    *string `json:"customerId"`
		CustomerName  *string `json:"customerName"`
		PppoeUsername *string `json:"pppoeUsername"`
		SerialNumber  *string `json:"serialNumber"`
		Status        string  `json:"status"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data data `json:"data"`
	}{data{onu.ID, onu.OltID, onu.OltName, onu.PonIndex, onu.OnuIndex,
		onu.CustomerID, onu.CustomerName, onu.PppoeUsername,
		onu.SerialNumber, onu.Status}})
}

// --- Stale ---

var onuNameCodeRe = regexp.MustCompile(`^(\d{3,6})\s*(?:-|$)`)

func onuNameCode(description *string) string {
	if description == nil {
		return ""
	}
	m := onuNameCodeRe.FindStringSubmatch(strings.TrimSpace(*description))
	if m == nil {
		return ""
	}
	return m[1]
}

func pppoeEndsWith(pppoe *string, code string) bool {
	if pppoe == nil {
		return false
	}
	local := strings.Split(*pppoe, "@")[0]
	return regexp.MustCompile(`^\d+$`).MatchString(local) &&
		strings.HasSuffix(local, code)
}

type staleReasonJSON struct {
	Kind            string  `json:"kind"`
	Code            string  `json:"code,omitempty"`
	ByPon           *int    `json:"byPon,omitempty"`
	ByOnu           *int    `json:"byOnu,omitempty"`
	ByDescription   *string `json:"byDescription,omitempty"`
	ByCustomerPppoe *string `json:"byCustomerPppoe"`
	Confirmed       *bool   `json:"confirmed,omitempty"`
	Days            *int64  `json:"days,omitempty"`
}

// MarshalJSON: replaced memuat byCustomerPppoe (null pun
// tampil), inactive hanya kind+days persis legacy.
func (r staleReasonJSON) MarshalJSON() ([]byte, error) {
	if r.Kind == "inactive" {
		return marshalNoEscape(struct {
			Kind string `json:"kind"`
			Days *int64 `json:"days"`
		}{r.Kind, r.Days})
	}
	type alias staleReasonJSON
	return marshalNoEscape((*alias)(&r))
}

func (api *networkReadAPI) onusStale(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/onus/stale") {
		return
	}
	days := 30
	if vals, ok := r.URL.Query()["days"]; ok && len(vals) > 0 {
		n, msgs, usable := coerceIntZod(vals[0], false, false, 365)
		if usable && n < 1 {
			msgs = append(msgs, "Too small: expected number to be >=1")
		}
		if !usable || len(msgs) > 0 {
			details := make([]validationDetail, 0, len(msgs))
			for _, msg := range msgs {
				details = append(details, validationDetail{"", msg})
			}
			writeValidationWithMessage(w, "Check the supplied fields.",
				details)
			return
		}
		days = int(n)
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	inputs, err := api.store.StaleOnuInputs(ctx)
	if err != nil {
		api.internal500(w, "/api/onus/stale", err)
		return
	}
	now := api.now()
	type item struct {
		ID            string            `json:"id"`
		OltID         string            `json:"oltId"`
		Pon           int               `json:"pon"`
		Onu           int               `json:"onu"`
		Mac           string            `json:"mac"`
		Description   *string           `json:"description"`
		OfflineSince  *string           `json:"offlineSince"`
		CustomerPppoe *string           `json:"customerPppoe"`
		Reasons       []staleReasonJSON `json:"reasons"`
	}
	data := []item{}
	for _, o := range inputs {
		if o.Status == "online" || o.SerialNumber == nil ||
			*o.SerialNumber == "" {
			continue
		}
		reasons := []staleReasonJSON{}
		if code := onuNameCode(o.Description); code != "" {
			var twins []store.StaleOnuInput
			for _, y := range inputs {
				if y.Status == "online" && y.OltID == o.OltID &&
					onuNameCode(y.Description) == code {
					twins = append(twins, y)
				}
			}
			sort.SliceStable(twins, func(i, j int) bool {
				return pppoeEndsWith(twins[i].CustomerPppoe, code) &&
					!pppoeEndsWith(twins[j].CustomerPppoe, code)
			})
			if len(twins) > 0 {
				by := twins[0]
				confirmed := pppoeEndsWith(by.CustomerPppoe, code)
				reasons = append(reasons, staleReasonJSON{
					Kind: "replaced", Code: code,
					ByPon: &by.PonIndex, ByOnu: &by.OnuIndex,
					ByDescription:   by.Description,
					ByCustomerPppoe: by.CustomerPppoe,
					Confirmed:       &confirmed})
			}
		}
		if o.OfflineSince != nil {
			d := int64(math.Floor(
				float64(now.Sub(*o.OfflineSince)) / float64(24*time.Hour)))
			if d >= int64(days) {
				reasons = append(reasons, staleReasonJSON{
					Kind: "inactive", Days: &d})
			}
		}
		if len(reasons) == 0 {
			continue
		}
		data = append(data, item{o.ID, o.OltID, o.PonIndex, o.OnuIndex,
			*o.SerialNumber, o.Description,
			isoPtrTime(o.OfflineSince), o.CustomerPppoe, reasons})
	}
	sort.SliceStable(data, func(i, j int) bool {
		if data[i].Pon != data[j].Pon {
			return data[i].Pon < data[j].Pon
		}
		return data[i].Onu < data[j].Onu
	})
	writeFase1JSON(w, http.StatusOK, struct {
		Data        []item `json:"data"`
		OfflineDays int    `json:"offlineDays"`
	}{data, days})
}

// --- ONU changes ---

type billingJSON struct {
	CustID       string  `json:"custId"`
	Name         string  `json:"name"`
	Status       string  `json:"status"`
	Connectivity *string `json:"connectivity"`
}

func codeContradicts(description *string, pppoe string) bool {
	code := onuNameCode(description)
	local := strings.Split(strings.ToLower(strings.TrimSpace(pppoe)), "@")[0]
	return code != "" && regexp.MustCompile(`^\d+$`).MatchString(local) &&
		len(local) >= 8 && !strings.HasSuffix(local, code)
}

func callerAllowed(model *string) bool {
	if model == nil {
		return false
	}
	m := strings.ToUpper(strings.TrimSpace(*model))
	return strings.HasPrefix(m, "CDTC") || strings.HasPrefix(m, "HWTC H113")
}

func macValue(s string) (uint64, bool) {
	hex := strings.NewReplacer(":", "", "-", "").Replace(strings.TrimSpace(s))
	if !regexp.MustCompile(`^[0-9a-fA-F]{12}$`).MatchString(hex) {
		return 0, false
	}
	n, err := strconv.ParseUint(hex, 16, 64)
	return n, err == nil
}

type pppSession struct{ name, callerID, address string }

func sessionNameForOnu(mac *string, sessions []pppSession) string {
	if mac == nil {
		return ""
	}
	want, ok := macValue(*mac)
	if !ok {
		return ""
	}
	found := map[string]bool{}
	for _, s := range sessions {
		got, ok := macValue(s.callerID)
		if !ok || s.name == "" || s.address == "" {
			continue
		}
		delta := int64(got) - int64(want)
		if got/256 == want/256 && delta >= 1 && delta <= 3 {
			found[s.name] = true
		}
	}
	if len(found) != 1 {
		return ""
	}
	for name := range found {
		return name
	}
	return ""
}

func (api *networkReadAPI) onuChanges(w http.ResponseWriter, r *http.Request) {
	if !api.capOK(w, r, "/api/olts/{id}/onu-changes") {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeUUID422(w)
		return
	}
	ctx, cancel := liveCtx(r)
	defer cancel()
	olt, err := api.store.OltByID(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	if olt == nil {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"OLT tidak ditemukan.")
		return
	}
	// Sesi semua router aktif berurutan; satu gagal -> null.
	var sessions []pppSession
	sessionsRead := true
	routerIDs, err := api.store.ActiveRouterIDs(ctx)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	for _, routerID := range routerIDs {
		if api.routers == nil {
			sessionsRead = false
			break
		}
		data, err := api.routers.Read(ctx, routerID,
			"/rest/ppp/active", url.Values{})
		if err == nil && !json.Valid(data) {
			// Legacy res.json() melempar -> sesi null.
			err = fmt.Errorf("jawaban router bukan JSON")
		}
		if err != nil {
			api.logErr("/api/olts/{id}/onu-changes", err)
			sessionsRead = false
			sessions = nil
			break
		}
		for _, d := range rawRows(data) {
			sessions = append(sessions, pppSession{
				rawStr(d, "name", ""), rawStr(d, "caller-id", ""),
				rawStr(d, "address", "")})
		}
	}
	if sessions == nil && sessionsRead {
		sessions = []pppSession{}
	}
	unmapped, err := api.store.UnmappedOnus(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	customers, err := api.store.ChangeCustomers(ctx)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	billingRows, err := api.store.BillingRows(ctx)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	byUser := map[string]store.ChangeCustomer{}
	for _, c := range customers {
		byUser[strings.ToLower(strings.TrimSpace(c.PppoeUsername))] = c
	}
	billingByID := map[string]billingJSON{}
	var billingList []billingJSON
	var billingSyncedAt *time.Time
	for _, b := range billingRows {
		info := billingJSON{b.CustID, b.Name, b.Status, b.Connectivity}
		key := strings.ToLower(strings.TrimSpace(b.CustID))
		if _, exists := billingByID[key]; !exists {
			billingList = append(billingList, info)
		} else {
			for i := range billingList {
				if strings.ToLower(strings.TrimSpace(
					billingList[i].CustID)) == key {
					billingList[i] = info
				}
			}
		}
		billingByID[key] = info
		if b.SyncedAt != nil &&
			(billingSyncedAt == nil || b.SyncedAt.After(*billingSyncedAt)) {
			billingSyncedAt = b.SyncedAt
		}
	}
	billingForCode := func(code string) *billingJSON {
		if code == "" {
			return nil
		}
		var hits []billingJSON
		for _, b := range billingList {
			if regexp.MustCompile(`^\d{8,}$`).MatchString(b.CustID) &&
				strings.HasSuffix(b.CustID, code) {
				hits = append(hits, b)
			}
		}
		if len(hits) != 1 {
			return nil
		}
		return &hits[0]
	}
	type customerRef struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		PppoeUsername string `json:"pppoeUsername"`
	}
	type row struct {
		OnuID       string       `json:"onuId"`
		Pon         int          `json:"pon"`
		Onu         int          `json:"onu"`
		CurrentName *string      `json:"currentName"`
		Model       *string      `json:"model"`
		Mac         *string      `json:"mac"`
		Verdict     onuVerdict   `json:"verdict"`
		Customer    *customerRef `json:"customer"`
		OldOnu      *onuOldRef   `json:"oldOnu"`
		Billing     *billingJSON `json:"billing"`
		LabelOwner  *billingJSON `json:"labelOwner"`
	}
	rows := []row{}
	for _, o := range unmapped {
		var user string
		if sessionsRead {
			user = sessionNameForOnu(o.Mac, sessions)
		}
		var cust *store.ChangeCustomer
		if user != "" {
			if c, ok := byUser[strings.ToLower(strings.TrimSpace(user))]; ok {
				cust = &c
			}
		}
		var old *onuOldRef
		if cust != nil && cust.OnuID != nil && cust.OnuPon != nil &&
			cust.OnuIdx != nil && cust.OnuStatus != nil {
			old = &onuOldRef{*cust.OnuID, *cust.OnuPon, *cust.OnuIdx,
				*cust.OnuStatus}
		}
		labelOwner := billingForCode(onuNameCode(o.Description))
		var v onuVerdict
		if !sessionsRead {
			v = onuVerdict{"tanpa_bukti", false,
				"Sesi PPPoE router tidak terbaca; tidak menebak."}
		} else {
			v = classifyOnuChange(o, user, cust, old, labelOwner)
		}
		var custRef *customerRef
		var billing *billingJSON
		if cust != nil {
			custRef = &customerRef{cust.ID, cust.Name, cust.PppoeUsername}
			local := strings.Split(
				strings.ToLower(strings.TrimSpace(cust.PppoeUsername)),
				"@")[0]
			if b, ok := billingByID[local]; ok {
				billing = &b
			}
		}
		rowOld := old
		if v.Kind != "ont_diganti" {
			rowOld = nil
		}
		rows = append(rows, row{o.ID, o.Pon, o.Onu, o.Description,
			o.Model, o.Mac, v, custRef, rowOld, billing, labelOwner})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Pon != rows[j].Pon {
			return rows[i].Pon < rows[j].Pon
		}
		return rows[i].Onu < rows[j].Onu
	})
	recent, err := api.recentChanges(ctx, id)
	if err != nil {
		api.internal500(w, "/api/olts/{id}/onu-changes", err)
		return
	}
	type data struct {
		Rows            []row              `json:"rows"`
		Recent          []recentChangeJSON `json:"recent"`
		BillingSyncedAt *string            `json:"billingSyncedAt"`
		SessionsRead    bool               `json:"sessionsRead"`
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data data `json:"data"`
	}{data{rows, recent, isoPtrTime(billingSyncedAt), sessionsRead}})
}

type onuVerdict struct {
	Kind     string `json:"kind"`
	AutoSafe bool   `json:"autoSafe"`
	Reason   string `json:"reason"`
}

type onuOldRef struct {
	ID     string `json:"id"`
	Pon    int    `json:"pon"`
	Onu    int    `json:"onu"`
	Status string `json:"status"`
}

func classifyOnuChange(o store.UnmappedOnu, user string, cust *store.ChangeCustomer, old *onuOldRef, labelOwner *billingJSON) onuVerdict {
	if user == "" {
		return onuVerdict{"tanpa_bukti", false,
			"Tidak ada sesi PPPoE yang MAC-nya cocok dengan ONU ini."}
	}
	if cust == nil {
		return onuVerdict{"tanpa_bukti", false,
			fmt.Sprintf("Sesi %s belum ada di data pelanggan.", user)}
	}
	contradicts := codeContradicts(o.Description, cust.PppoeUsername)
	labelStatus := ""
	if labelOwner != nil {
		labelStatus = labelOwner.Status
	}
	reused := contradicts &&
		strings.ToLower(strings.TrimSpace(labelStatus)) == "terminate"
	if contradicts && !reused {
		return onuVerdict{"konflik", false, fmt.Sprintf(
			"Nama ONU berkode %s (pelanggan lain), tetapi sesi PPPoE-nya milik %s. Modem bekas dipakai ulang atau label salah.",
			onuNameCode(o.Description), cust.Name)}
	}
	safe := callerAllowed(o.Model)
	modelNote := ""
	if reused {
		modelNote += fmt.Sprintf(
			" Modem bekas pelanggan %s (Terminate di billing).",
			onuNameCode(o.Description))
	}
	if !safe {
		model := "?"
		if o.Model != nil {
			model = *o.Model
		}
		modelNote += fmt.Sprintf(
			" Model %s belum terukur aman untuk bukti MAC: konfirmasi dulu.",
			model)
	}
	if old == nil {
		return onuVerdict{"pelanggan_baru", safe, fmt.Sprintf(
			"%s belum punya ONU; sesi PPPoE-nya lewat modem ini.%s",
			cust.Name, modelNote)}
	}
	if old.ID == o.ID {
		return onuVerdict{"tanpa_bukti", false, "Sudah terpetakan."}
	}
	if old.Status != "online" {
		return onuVerdict{"ont_diganti", safe, fmt.Sprintf(
			"ONU lama %d/%d %s; sesi PPPoE %s sekarang lewat modem ini.%s",
			old.Pon, old.Onu, old.Status, cust.Name, modelNote)}
	}
	return onuVerdict{"konflik", false, fmt.Sprintf(
		"%s sudah punya ONU online %d/%d; dua modem untuk satu pelanggan.",
		cust.Name, old.Pon, old.Onu)}
}

type recentChangeJSON struct {
	At            string  `json:"at"`
	Kind          string  `json:"kind"`
	Auto          bool    `json:"auto"`
	Onu           *string `json:"onu"`
	OldOnu        *string `json:"oldOnu"`
	CustomerName  *string `json:"customerName"`
	PppoeUsername *string `json:"pppoeUsername"`
}

func (api *networkReadAPI) recentChanges(ctx context.Context, oltID string) ([]recentChangeJSON, error) {
	logs, err := api.store.RecentChangeLogs(ctx, oltID)
	if err != nil {
		return nil, err
	}
	refs, err := api.store.OnuRefs(ctx, oltID)
	if err != nil {
		return nil, err
	}
	custs, err := api.store.CustomerRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := []recentChangeJSON{}
	strField := func(d map[string]any, k string) *string {
		if v, ok := d[k].(string); ok {
			return &v
		}
		return nil
	}
	custFields := func(id any) (*string, *string) {
		c, ok := custs[fmt.Sprint(id)]
		if !ok {
			return nil, nil
		}
		return &c.Name, &c.PppoeUsername
	}
	for _, l := range logs {
		at := isoTime(l.At)
		var d map[string]any
		if len(l.Detail) > 0 {
			_ = json.Unmarshal(l.Detail, &d)
		}
		if d == nil {
			d = map[string]any{}
		}
		if l.Action == "onu-change-applied" {
			kind := "pelanggan_baru"
			if d["kind"] == "ont_diganti" {
				kind = "ont_diganti"
			}
			name, pppoe := custFields(d["customerId"])
			out = append(out, recentChangeJSON{at, kind, false,
				strField(d, "onu"), strField(d, "oldOnu"), name, pppoe})
			continue
		}
		pairs, _ := d["pairs"].([]any)
		for _, raw := range pairs {
			p, _ := raw.(map[string]any)
			if p == nil {
				p = map[string]any{}
			}
			released, _ := p["releasedOnuId"].(string)
			kind := "pelanggan_baru"
			var oldOnu *string
			if released != "" {
				kind = "ont_diganti"
				if ref, ok := refs[released]; ok {
					oldOnu = &ref
				}
			}
			var onu *string
			if ref, ok := refs[fmt.Sprint(p["onuId"])]; ok {
				onu = &ref
			}
			name, pppoe := custFields(p["customerId"])
			out = append(out, recentChangeJSON{at, kind, true,
				onu, oldOnu, name, pppoe})
		}
	}
	return out, nil
}
