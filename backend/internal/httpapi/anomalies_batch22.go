package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"noc-isp/backend/internal/diagnostics"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 22 anomalies inti 9 endpoint Jalur A: GET+POST
// /api/anomalies, GET+PATCH+PUT /api/anomalies/{id}
// (PUT alias persis PATCH), GET+POST /detect, GET
// /customer-incidents, GET /diagnostics/compare (sisa
// Batch 15, literal menang {runId}). Flag pecah 5 literal
// "1" bawaan mati app-saja, urutan nyala (sisa 147->138):
// GO_ANOMALIES_READ (2, ->145), GO_DIAGNOSTICS_COMPARE
// (1, ->144; pisah dari customer-incidents karena compare
// ringan mesin Batch 15 sedangkan customer-incidents
// agregat 400 hari PII massal), GO_ANOMALIES_DETECT (2,
// ->142), GO_CUSTOMER_INCIDENTS (1, ->141), GO_ANOMALIES_
// WRITE (3, ->138 terakhir satu-satunya penulis alerts).
// Go tidak membaca flag. Guard sesi-saja 9/9 persis legacy
// (Q1: role apa pun + api-key read baca PII, api-key
// write/user biasa tulis; POST detect guard mutasi Q3).
// Audit hanya PATCH/PUT alert-handled target tetap
// /api/anomalies fail-open 2xx (detail fondasi method+
// actorType+requestId warisan tercatat, legacy {method}
// saja); 7 lain nol audit Q2/Q4. Detect read-only persist
// diabaikan, nol evaluasi/persist baru (engine existing
// pemilik deteksi). Reviewed in-memory proses Go meniru
// markAnomalyReviewed Next persis (hilang restart, tidak
// lintas replika, reviewed:false tidak menghapus, Q5).
// Cap body 16 KiB create+PATCH+PUT (detail bebas legacy
// tak berbatas = deviasi Q5 pola); detect POST body
// dibuang proxy. Proxy read/detect/compare/write 15 dtk
// (ctx handler 12), customer-incidents 30 dtk (ctx 25).
// Log hanya templat path + kelas error, tanpa id/nama/
// note/detail. Compare memakai diagnostics.Service.Get
// existing (query firewall legacy terbuang, hasil sama).

const batch22BodyCap = 16 << 10

var (
	anomalyKinds22      = []string{"queue", "cpu", "optical", "offline", "port"}
	anomalySeverities22 = []string{"info", "warning", "critical"}
	anomalyIDRe22       = regexp.MustCompile(
		`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

type Batch22Store interface {
	ListAnomalies22(ctx context.Context, q store.AnomalyListQuery22) (store.AnomalyListResult22, error)
	GetAnomaly22(ctx context.Context, id string) (*store.AnomalyRow22, error)
	CreateAnomaly22(ctx context.Context, in store.CreateAnomaly22) (*store.AnomalyRow22, error)
	UpdateAnomaly22(ctx context.Context, id string, up store.UpdateAnomaly22) error
	OperatorName22(ctx context.Context, userID string,
		viaAPIKey bool) (string, error)
	ListCustomerIncidents22(ctx context.Context, rangeSeconds, nowSec int64) ([]store.CustomerIncidentRow22, error)
}

type batch22API struct {
	store  Batch22Store
	diag   DiagnosticsService
	logger *slog.Logger
	now    func() time.Time

	mu       sync.Mutex
	reviewed map[string]bool
}

func registerBatch22(mux *http.ServeMux, opts Options) {
	api := &batch22API{
		store: opts.Batch22, diag: opts.Diagnostics,
		logger: batch2Logger(opts), now: batch2Now(opts),
		reviewed: map[string]bool{},
	}
	guard := opts.Guard
	session := guard.RequireSession()
	audit := guard.WithAudit(AuditOptions{
		Action: "alert-handled", Target: "/api/anomalies"})
	mux.Handle("GET /api/anomalies",
		session(http.HandlerFunc(api.list)))
	mux.Handle("POST /api/anomalies",
		session(http.HandlerFunc(api.create)))
	mux.Handle("/api/anomalies",
		methodNotAllowed("GET, HEAD, POST"))
	// Literal detect/customer-incidents vs {id}: stub method
	// eksplisit (methodless literal konflik wildcard).
	mux.Handle("GET /api/anomalies/detect",
		session(http.HandlerFunc(api.detect)))
	mux.Handle("POST /api/anomalies/detect",
		session(http.HandlerFunc(api.detect)))
	for _, m := range []string{"PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/anomalies/detect",
			methodNotAllowed("GET, HEAD, POST"))
	}
	mux.Handle("GET /api/anomalies/customer-incidents",
		session(http.HandlerFunc(api.customerIncidents)))
	for _, m := range []string{"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/anomalies/customer-incidents",
			methodNotAllowed("GET, HEAD"))
	}
	// Compare hanya bila mesin diagnostics terisi; absen =
	// rute absen (flag menyala proxy 502, tanpa fallback).
	// Literal compare menang {runId} Batch 15.
	if opts.Diagnostics != nil {
		mux.Handle("GET /api/anomalies/diagnostics/compare",
			session(http.HandlerFunc(api.compare)))
		for _, m := range []string{"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
			mux.Handle(m+" /api/anomalies/diagnostics/compare",
				methodNotAllowed("GET, HEAD"))
		}
	}
	mux.Handle("GET /api/anomalies/{id}",
		session(http.HandlerFunc(api.detail)))
	mux.Handle("PATCH /api/anomalies/{id}",
		session(audit(http.HandlerFunc(api.patch))))
	mux.Handle("PUT /api/anomalies/{id}",
		session(audit(http.HandlerFunc(api.patch))))
	for _, m := range []string{"POST", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/anomalies/{id}",
			methodNotAllowed("GET, HEAD, PATCH, PUT"))
	}
}

func (api *batch22API) logErr(template string, err error) {
	api.logger.Error("batch22 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch22API) internal500(w http.ResponseWriter,
	template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx22(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// --- shaping persis mapLogToAnomaly + rules + troubleshooting ---

type anomalyItem22 struct {
	ID                string   `json:"id"`
	Kind              string   `json:"kind"`
	Severity          string   `json:"severity"`
	StartedAt         int64    `json:"startedAt"`
	EndedAt           *int64   `json:"endedAt"`
	RouterID          string   `json:"routerId"`
	CustomerID        *string  `json:"customerId"`
	InterfaceName     any      `json:"interfaceName"`
	Measured          *float64 `json:"measured"`
	RootSource        any      `json:"rootSource"`
	AffectedCustomers float64  `json:"affectedCustomers"`
	ServedCustomers   float64  `json:"servedCustomers"`
	CorrelationID     any      `json:"correlationId"`
	RouterName        *string  `json:"routerName,omitempty"`
	CustomerName      *string  `json:"customerName,omitempty"`
}

func shapeAnomaly22(row store.AnomalyRow22) anomalyItem22 {
	detail := row.DetailMap22()
	// loneImpact: pelanggan akar customer 1/1, router akar
	// router 0/0 (customersOnRouter stub 0 legacy).
	var defRoot map[string]any
	var defAffected, defServed float64
	if row.CustomerID != nil {
		name := *row.CustomerID
		if row.CustomerName != nil {
			name = *row.CustomerName
		}
		defRoot = map[string]any{"kind": "customer",
			"id": *row.CustomerID, "name": name}
		defAffected, defServed = 1, 1
	} else {
		routerID := ""
		if row.RouterID != nil {
			routerID = *row.RouterID
		}
		name := routerID
		if row.RouterName != nil {
			name = *row.RouterName
		}
		defRoot = map[string]any{"kind": "router",
			"id": routerID, "name": name}
	}
	// Cast TS apa adanya: nilai non-null detail lolos
	// verbatim (interfaceName/rootSource/correlationId),
	// measured/affected/served hanya number.
	interfaceName := detail["interfaceName"]
	var measured *float64
	if v, ok := detail["measured"].(float64); ok {
		measured = &v
	}
	rootSource := detail["rootSource"]
	if rootSource == nil {
		rootSource = defRoot
	}
	affected, served := defAffected, defServed
	if v, ok := detail["affectedCustomers"].(float64); ok {
		affected = v
	}
	if v, ok := detail["servedCustomers"].(float64); ok {
		served = v
	}
	correlationID := detail["correlationId"]
	routerID := ""
	if row.RouterID != nil {
		routerID = *row.RouterID
	}
	var endedAt *int64
	if row.EndedAt != nil {
		v := floorSecHTTP22(*row.EndedAt)
		endedAt = &v
	}
	return anomalyItem22{
		ID: row.ID, Kind: row.Type, Severity: row.Severity,
		StartedAt: floorSecHTTP22(row.StartedAt),
		EndedAt:   endedAt, RouterID: routerID,
		CustomerID: row.CustomerID, InterfaceName: interfaceName,
		Measured: measured, RootSource: rootSource,
		AffectedCustomers: affected, ServedCustomers: served,
		CorrelationID: correlationID,
		RouterName:    row.RouterName, CustomerName: row.CustomerName,
	}
}

func floorSecHTTP22(t time.Time) int64 {
	ms := t.UnixMilli()
	sec := ms / 1000
	if ms < 0 && ms%1000 != 0 {
		sec--
	}
	return sec
}

type anomalyRule22 struct {
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Threshold   *float64 `json:"threshold"`
	Unit        string   `json:"unit"`
	ForSeconds  int      `json:"forSeconds"`
	Limit       string   `json:"limit"`
}

func f64p22(v float64) *float64 { return &v }

var anomalyRules22 = []anomalyRule22{
	{"queue", "Jalur traffic penuh",
		"Pemakaian antrean di atas 95% selama 30 detik",
		f64p22(95), "%", 30, "> 95% selama 30 detik"},
	{"cpu", "Beban router tinggi",
		"CPU router di atas 85% selama 3 menit",
		f64p22(85), "%", 180, "> 85% selama 3 menit"},
	{"port", "Error pada port",
		"Error interface naik lebih dari 20 per menit",
		f64p22(20), "error/menit", 60, "> 20 error per menit"},
	{"optical", "Sinyal optik lemah",
		"Rx ONU di bawah -25 dBm (bukan CCQ)",
		f64p22(-25), "dBm", 0, "Rx < -25 dBm"},
	{"offline", "Pelanggan offline",
		"Pelanggan terputus lebih dari 30 detik",
		nil, "", 30, "> 30 detik terputus"},
}

type troubleshooting22 struct {
	RootCauseHypothesis string   `json:"rootCauseHypothesis"`
	Steps               []string `json:"steps"`
	CLIHelp             string   `json:"cliHelp,omitempty"`
}

func troubleshootingFor22(kind string) troubleshooting22 {
	switch kind {
	case "queue":
		return troubleshooting22{
			"Antrean penuh: bandwidth plan pelanggan terlalu kecil atau ada bottleneck pada queue tree / simple queue.",
			[]string{
				"Periksa bandwidth plan pelanggan, cek bottleneck queue tree / simple queue",
				"Cari pelanggan dengan pemakaian tertinggi pada antrean itu",
				"Bandingkan max-limit antrean dengan paket langganan"},
			"/queue simple print"}
	case "cpu":
		return troubleshooting22{
			"CPU router tinggi: kemungkinan loop aturan firewall atau serangan SYN flood.",
			[]string{
				"Periksa process list di MikroTik, firewall rules loop, attack SYN flood",
				"Lihat proses yang memakai CPU terbanyak",
				"Blokir sumber serangan bila terbukti"},
			"/tool profile"}
	case "port":
		return troubleshooting22{
			"Error pada port: kabel/SFP bermasalah atau duplex tidak cocok.",
			[]string{
				"Cek fisik kabel UTP/SFP, duplex mismatch, penggantian patchcord optik",
				"Bersihkan konektor dan pasang ulang modul SFP",
				"Pantau counter error setelah perbaikan"},
			"/interface ethernet monitor [find]"}
	case "optical":
		return troubleshooting22{
			"Redaman Rx ONU terlalu besar: kabel drop, splitter ODP, atau fiber tertekuk.",
			[]string{
				"Redaman RX drop, cek kabel drop, ODP splitter, atau bending fiber",
				"Ukur daya optik di ODP dan di ONU, bandingkan",
				"Bersihkan konektor atau ganti kabel drop bila perlu"},
			"show pon power olt"}
	default: // offline + kind asing (switch TS undefined;
		// kind DB tercek 5 nilai, offline panduan terdekat)
		return troubleshooting22{
			"Pelanggan offline: listrik padam, ONT mati, atau kabel putus.",
			[]string{
				"Pelanggan offline, konfirmasi listrik padam, cek ONT power atau kabel putus",
				"Hubungi pelanggan untuk memastikan lampu ONT",
				"Jadwalkan teknisi bila kabel putus"},
			""}
	}
}

type anomalyDetail22 struct {
	Anomaly         anomalyItem22     `json:"anomaly"`
	Troubleshooting troubleshooting22 `json:"troubleshooting"`
	Reviewed        bool              `json:"reviewed"`
	ReviewedBy      any               `json:"reviewedBy"`
	ReviewedAt      any               `json:"reviewedAt"`
	Note            any               `json:"note"`
	SourceStatus    string            `json:"sourceStatus"`
}

func (api *batch22API) shapeDetail22(row store.AnomalyRow22) anomalyDetail22 {
	detail := row.DetailMap22()
	item := shapeAnomaly22(row)
	api.mu.Lock()
	marked := api.reviewed[row.ID]
	api.mu.Unlock()
	return anomalyDetail22{
		Anomaly:         item,
		Troubleshooting: troubleshootingFor22(item.Kind),
		Reviewed:        jsTruthy22(detail["reviewed"]) || marked,
		ReviewedBy:      detail["reviewedBy"],
		ReviewedAt:      detail["reviewedAt"],
		Note:            detail["note"],
		SourceStatus:    "nyata",
	}
}

func jsTruthy22(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	default:
		return true
	}
}

// --- validasi query zod setara ---

func enumDetail22(field string, options []string) validationDetail {
	return validationDetail{field, enumMessage(options)}
}

func inOptions22(v string, options []string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

// coerceIntQuery22 z.coerce.number().int() + min/max
// opsional (max<0 absen), pesan zod v4 persis.
func coerceIntQuery22(field, raw string, min, max float64,
	hasMin bool) (int64, []validationDetail) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received NaN"}}
	}
	if math.IsInf(n, 1) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received Infinity"}}
	}
	if math.IsInf(n, -1) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received -Infinity"}}
	}
	if n != math.Trunc(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected int, received number"}}
	}
	var details []validationDetail
	if n > 9007199254740991 {
		details = append(details, validationDetail{field,
			"Too big: expected int to be <=9007199254740991"})
	}
	if n < -9007199254740991 {
		details = append(details, validationDetail{field,
			"Too small: expected int to be >=-9007199254740991"})
	}
	if hasMin && n < min {
		details = append(details, validationDetail{field,
			"Too small: expected number to be >=" +
				strconv.FormatFloat(min, 'f', -1, 64)})
	}
	if max >= 0 && n > max {
		details = append(details, validationDetail{field,
			"Too big: expected number to be <=" +
				strconv.FormatFloat(max, 'f', -1, 64)})
	}
	if len(details) > 0 {
		return 0, details
	}
	return int64(n), nil
}

// lastWinsMap22 Object.fromEntries(searchParams): terakhir
// menang, tanpa trim/buang kosong, urutan kemunculan pertama.
func lastWinsMap22(pairs []queryPair) (map[string]string, []string) {
	raw := map[string]string{}
	var order []string
	for _, p := range pairs {
		if _, seen := raw[p.key]; !seen {
			order = append(order, p.key)
		}
		raw[p.key] = p.value
	}
	return raw, order
}

// --- GET /api/anomalies ---

func (api *batch22API) list(w http.ResponseWriter, r *http.Request) {
	// parseAnomalyQuery: trim, buang kosong, terakhir menang.
	raw := map[string]string{}
	for _, p := range parseRawQuery(r.URL.RawQuery) {
		if v := fase1.JSTrim(p.value); v != "" {
			raw[p.key] = v
		}
	}
	q := store.AnomalyListQuery22{Status: "all", Limit: 50}
	var details []validationDetail
	if v, ok := raw["status"]; ok {
		if inOptions22(v, []string{"active", "resolved", "all"}) {
			q.Status = v
		} else {
			details = append(details, enumDetail22("status",
				[]string{"active", "resolved", "all"}))
		}
	}
	kindVal, hasKind := raw["kind"]
	typeVal, hasType := raw["type"]
	if hasKind {
		if inOptions22(kindVal, anomalyKinds22) {
			q.Kind = kindVal
		} else {
			details = append(details,
				enumDetail22("kind", anomalyKinds22))
		}
	}
	if hasType {
		if inOptions22(typeVal, anomalyKinds22) {
			if !hasKind {
				q.Kind = typeVal
			}
		} else {
			details = append(details,
				enumDetail22("type", anomalyKinds22))
		}
	}
	if v, ok := raw["severity"]; ok {
		if inOptions22(v, anomalySeverities22) {
			q.Severity = v
		} else {
			details = append(details,
				enumDetail22("severity", anomalySeverities22))
		}
	}
	for _, f := range []string{"routerId", "customerId"} {
		if v, ok := raw[f]; ok {
			if !zodUUIDRe.MatchString(v) {
				details = append(details,
					validationDetail{f, "Invalid UUID"})
			} else if f == "routerId" {
				q.RouterID = v
			} else {
				q.CustomerID = v
			}
		}
	}
	for _, f := range []string{"from", "to"} {
		if v, ok := raw[f]; ok {
			n, d := coerceIntQuery22(f, v, 0, -1, true)
			details = append(details, d...)
			if len(d) == 0 && n != 0 {
				// Nilai 0 falsy diabaikan service legacy.
				if f == "from" {
					q.FromSec = &n
				} else {
					q.ToSec = &n
				}
			}
		}
	}
	if v, ok := raw["limit"]; ok {
		n, d := coerceIntQuery22("limit", v, 1, 500, true)
		details = append(details, d...)
		if len(d) == 0 {
			q.Limit = int(n)
		}
	}
	if v, ok := raw["offset"]; ok {
		n, d := coerceIntQuery22("offset", v, 0, -1, true)
		details = append(details, d...)
		if len(d) == 0 {
			q.Offset = int(n)
		}
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	res, err := api.store.ListAnomalies22(ctx, q)
	if err != nil {
		api.internal500(w, "/api/anomalies", err)
		return
	}
	items := make([]anomalyItem22, 0, len(res.Rows))
	for _, row := range res.Rows {
		items = append(items, shapeAnomaly22(row))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Anomalies     []anomalyItem22 `json:"anomalies"`
			Total         int64           `json:"total"`
			ActiveCount   int64           `json:"activeCount"`
			ResolvedCount int64           `json:"resolvedCount"`
			Rules         []anomalyRule22 `json:"rules"`
			SourceStatus  string          `json:"sourceStatus"`
		} `json:"data"`
	}{Data: struct {
		Anomalies     []anomalyItem22 `json:"anomalies"`
		Total         int64           `json:"total"`
		ActiveCount   int64           `json:"activeCount"`
		ResolvedCount int64           `json:"resolvedCount"`
		Rules         []anomalyRule22 `json:"rules"`
		SourceStatus  string          `json:"sourceStatus"`
	}{items, res.Total, res.Active, res.Resolved,
		anomalyRules22, "nyata"}})
}

// --- body bersama create/patch ---

func (api *batch22API) readJson22(w http.ResponseWriter,
	r *http.Request, template string) (any, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, batch22BodyCap)
	if err != nil {
		api.internal500(w, template, err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		writeFase1Error(w, 400, "INVALID_JSON", "Send valid JSON.")
		return nil, false
	}
	return raw, true
}

func uuidBody22(obj map[string]any, field string, required,
	nullable bool) (*string, []validationDetail) {
	v, present := obj[field]
	if !present {
		if required {
			return nil, []validationDetail{{field,
				"Invalid input: expected string, received undefined"}}
		}
		return nil, nil
	}
	if v == nil && nullable {
		return nil, nil
	}
	s, isStr := v.(string)
	if !isStr {
		return nil, []validationDetail{{field,
			"Invalid input: expected string, received " +
				jsTypeName(v)}}
	}
	if !zodUUIDRe.MatchString(s) {
		return nil, []validationDetail{{field, "Invalid UUID"}}
	}
	return &s, nil
}

func enumBody22(obj map[string]any, field string,
	options []string, required bool) (*string, []validationDetail) {
	v, present := obj[field]
	if !present {
		if required {
			return nil, []validationDetail{
				enumDetail22(field, options)}
		}
		return nil, nil
	}
	if s, isStr := v.(string); isStr && inOptions22(s, options) {
		return &s, nil
	}
	return nil, []validationDetail{enumDetail22(field, options)}
}

// coerceDate22 z.coerce.date() dari nilai JSON: number ms,
// bool 0/1, null epoch, string Date.parse (ISO/tanggal/
// tahun; naif dibaca UTC, deviasi tercatat), lain invalid.
func coerceDate22(v any) (time.Time, bool) {
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) ||
			math.Abs(t) > 8.64e15 {
			return time.Time{}, false
		}
		return time.UnixMilli(int64(math.Trunc(t))).UTC(), true
	case bool:
		if t {
			return time.UnixMilli(1).UTC(), true
		}
		return time.UnixMilli(0).UTC(), true
	case nil:
		return time.UnixMilli(0).UTC(), true
	case string:
		return parseJSDateString22(t)
	default:
		return time.Time{}, false
	}
}

func parseJSDateString22(s string) (time.Time, bool) {
	trimmed := fase1.JSTrim(s)
	if trimmed == "" {
		return time.Time{}, false
	}
	// Tahun / tahun-bulan / tahun angka pendek: Date.parse
	// "2026" & "123" = 1 Jan tahun itu UTC.
	if isAllDigits(trimmed) && len(trimmed) <= 4 {
		year, _ := strconv.Atoi(trimmed)
		return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC), true
	}
	candidate := trimmed
	// Pemisah spasi tanggal-waktu -> T; offset +0700 -> +07:00.
	if len(candidate) > 10 && candidate[10] == ' ' {
		candidate = candidate[:10] + "T" + candidate[11:]
	}
	if n := len(candidate); n > 5 {
		tail := candidate[n-5:]
		if (tail[0] == '+' || tail[0] == '-') &&
			isAllDigits(tail[1:]) {
			candidate = candidate[:n-5] + tail[:3] + ":" + tail[3:]
		}
	}
	if t, ok := parseISODateTime(candidate); ok {
		if t.Year() < -271821 || t.Year() > 275760 {
			return time.Time{}, false
		}
		return t, true
	}
	// YYYY-MM
	if len(candidate) == 7 && candidate[4] == '-' &&
		isAllDigits(candidate[:4]) && isAllDigits(candidate[5:]) {
		year, _ := strconv.Atoi(candidate[:4])
		month, _ := strconv.Atoi(candidate[5:])
		if month >= 1 && month <= 12 {
			return time.Date(year, time.Month(month), 1,
				0, 0, 0, 0, time.UTC), true
		}
	}
	return time.Time{}, false
}

func dateBody22(obj map[string]any, field string,
	nullable bool) (val *time.Time, present bool,
	details []validationDetail) {
	v, present := obj[field]
	if !present {
		return nil, false, nil
	}
	if v == nil && nullable {
		return nil, true, nil
	}
	t, ok := coerceDate22(v)
	if !ok {
		return nil, true, []validationDetail{{field,
			"Invalid input: expected date, received Date"}}
	}
	return &t, true, nil
}

// --- POST /api/anomalies ---

func (api *batch22API) create(w http.ResponseWriter, r *http.Request) {
	raw, ok := api.readJson22(w, r, "/api/anomalies")
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	if !isObj {
		write422(w, []validationDetail{expectedObjectDetail(raw)})
		return
	}
	var details []validationDetail
	routerID, d := uuidBody22(obj, "routerId", true, false)
	details = append(details, d...)
	customerID, d := uuidBody22(obj, "customerId", false, true)
	details = append(details, d...)
	kind, d := enumBody22(obj, "type", anomalyKinds22, true)
	details = append(details, d...)
	severity, d := enumBody22(obj, "severity",
		anomalySeverities22, false)
	details = append(details, d...)
	// interfaceName trim maks 100 nullable opsional.
	var interfaceName any
	if v, present := obj["interfaceName"]; present && v != nil {
		s, isStr := v.(string)
		if !isStr {
			details = append(details, validationDetail{
				"interfaceName",
				"Invalid input: expected string, received " +
					jsTypeName(v)})
		} else {
			s = fase1.JSTrim(s)
			if fase1.JSStringLength(s) > 100 {
				details = append(details, validationDetail{
					"interfaceName",
					"Too big: expected string to have <=100 characters"})
			}
			interfaceName = s
		}
	}
	var measured any
	if v, present := obj["measured"]; present && v != nil {
		if _, isNum := v.(float64); !isNum {
			details = append(details, validationDetail{
				"measured",
				"Invalid input: expected number, received " +
					jsTypeName(v)})
		} else {
			measured = v
		}
	}
	startedAt, _, d := dateBody22(obj, "startedAt", false)
	details = append(details, d...)
	endedAt, endedPresent, d := dateBody22(obj, "endedAt", true)
	details = append(details, d...)
	var detailIn map[string]any
	if v, present := obj["detail"]; present {
		m, isMap := v.(map[string]any)
		if !isMap {
			details = append(details, validationDetail{
				"detail",
				"Invalid input: expected record, received " +
					jsTypeName(v)})
		} else {
			detailIn = m
		}
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	// detail pemanggil menimpa interfaceName/measured (Q4).
	detail := map[string]any{
		"interfaceName": interfaceName, "measured": measured}
	for k, v := range detailIn {
		detail[k] = v
	}
	start := api.now()
	if startedAt != nil {
		start = *startedAt
	}
	status := "active"
	var ended *time.Time
	if endedPresent && endedAt != nil {
		status = "resolved"
		ended = endedAt
	}
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	created, err := api.store.CreateAnomaly22(ctx,
		store.CreateAnomaly22{
			RouterID: *routerID, CustomerID: customerID,
			Type: *kind, Severity: strOr22(severity, "warning"),
			Status: status, StartedAt: start, EndedAt: ended,
			Detail: detail,
		})
	if err != nil {
		api.internal500(w, "/api/anomalies", err)
		return
	}
	if created == nil {
		writeFase1Error(w, http.StatusInternalServerError,
			"CREATE_ANOMALY_FAILED", "Gagal menyimpan anomali.")
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		Success bool          `json:"success"`
		Data    anomalyItem22 `json:"data"`
	}{true, shapeAnomaly22(*created)})
}

func strOr22(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// --- GET /api/anomalies/{id} ---

func (api *batch22API) detail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !anomalyIDRe22.MatchString(id) {
		writeFase1Error(w, http.StatusNotFound,
			"ANOMALY_NOT_FOUND", "Anomali tidak ditemukan.")
		return
	}
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	row, err := api.store.GetAnomaly22(ctx, id)
	if err != nil {
		api.internal500(w, "/api/anomalies/{id}", err)
		return
	}
	if row == nil {
		writeFase1Error(w, http.StatusNotFound,
			"ANOMALY_NOT_FOUND", "Anomali tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data anomalyDetail22 `json:"data"`
	}{api.shapeDetail22(*row)})
}

// --- PATCH|PUT /api/anomalies/{id} ---

func (api *batch22API) patch(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	raw, ok := api.readJson22(w, r, "/api/anomalies/{id}")
	if !ok {
		return
	}
	obj, isObj := raw.(map[string]any)
	if !isObj {
		write422(w, []validationDetail{expectedObjectDetail(raw)})
		return
	}
	var details []validationDetail
	status, d := enumBody22(obj, "status",
		[]string{"active", "resolved", "reviewed"}, false)
	details = append(details, d...)
	var reviewed *bool
	if v, present := obj["reviewed"]; present {
		if b, isBool := v.(bool); isBool {
			reviewed = &b
		} else {
			details = append(details, validationDetail{
				"reviewed",
				"Invalid input: expected boolean, received " +
					jsTypeName(v)})
		}
	}
	operator := ""
	if v, present := obj["operator"]; present {
		s, isStr := v.(string)
		if !isStr {
			details = append(details, validationDetail{
				"operator",
				"Invalid input: expected string, received " +
					jsTypeName(v)})
		} else {
			operator = fase1.JSTrim(s)
			if fase1.JSStringLength(operator) > 100 {
				details = append(details, validationDetail{
					"operator",
					"Too big: expected string to have <=100 characters"})
			}
		}
	}
	endedAt, endedPresent, d := dateBody22(obj, "endedAt", true)
	details = append(details, d...)
	severity, d := enumBody22(obj, "severity",
		anomalySeverities22, false)
	details = append(details, d...)
	var note *string
	if v, present := obj["note"]; present {
		s, isStr := v.(string)
		if !isStr {
			details = append(details, validationDetail{
				"note",
				"Invalid input: expected string, received " +
					jsTypeName(v)})
		} else {
			s = fase1.JSTrim(s)
			if fase1.JSStringLength(s) > 500 {
				details = append(details, validationDetail{
					"note",
					"Too big: expected string to have <=500 characters"})
			}
			note = &s
		}
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	// Urutan legacy: zod -> cek UUID/eksistensi service.
	id := r.PathValue("id")
	if !anomalyIDRe22.MatchString(id) {
		writeFase1Error(w, http.StatusNotFound,
			"ANOMALY_NOT_FOUND", "Anomali tidak ditemukan.")
		return
	}
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	existing, err := api.store.GetAnomaly22(ctx, id)
	if err != nil {
		api.internal500(w, "/api/anomalies/{id}", err)
		return
	}
	if existing == nil {
		writeFase1Error(w, http.StatusNotFound,
			"ANOMALY_NOT_FOUND", "Anomali tidak ditemukan.")
		return
	}
	now := api.now()
	newDetail := existing.DetailMap22()
	if note != nil {
		newDetail["note"] = *note
	}
	markReviewed := (reviewed != nil && *reviewed) ||
		(status != nil && *status == "reviewed")
	if markReviewed {
		if operator == "" {
			name, err := api.store.OperatorName22(ctx,
				actor.UserID, actor.IsAPIKey())
			if err != nil {
				api.internal500(w, "/api/anomalies/{id}", err)
				return
			}
			operator = name
		}
		if operator == "" {
			operator = "Operator"
		}
		newDetail["reviewed"] = true
		newDetail["reviewedBy"] = operator
		newDetail["reviewedAt"] = fase1.FormatISOms(now)
		// Penanda in-memory sebelum UPDATE persis legacy:
		// tetap tercatat walau UPDATE gagal (Q5).
		api.mu.Lock()
		api.reviewed[id] = true
		api.mu.Unlock()
	} else if reviewed != nil && !*reviewed {
		newDetail["reviewed"] = false
		newDetail["reviewedBy"] = nil
		newDetail["reviewedAt"] = nil
		// Penanda in-memory TIDAK dihapus persis legacy.
	}
	up := store.UpdateAnomaly22{Detail: newDetail,
		UpdatedAt: now, Severity: severity}
	switch {
	case status != nil && *status == "resolved":
		end := now
		if endedAt != nil {
			end = *endedAt
		}
		up.EndedAtSet, up.EndedAt = true, &end
		s := "resolved"
		up.Status = &s
	case status != nil && *status == "active":
		up.EndedAtSet, up.EndedAt = true, nil
		s := "active"
		up.Status = &s
	case endedPresent:
		up.EndedAtSet, up.EndedAt = true, endedAt
		s := "active"
		if endedAt != nil {
			s = "resolved"
		}
		up.Status = &s
	}
	if err := api.store.UpdateAnomaly22(ctx, id, up); err != nil {
		api.internal500(w, "/api/anomalies/{id}", err)
		return
	}
	row, err := api.store.GetAnomaly22(ctx, id)
	if err != nil {
		api.internal500(w, "/api/anomalies/{id}", err)
		return
	}
	if row == nil {
		writeFase1Error(w, http.StatusNotFound,
			"ANOMALY_NOT_FOUND", "Anomali tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool            `json:"success"`
		Data    anomalyDetail22 `json:"data"`
	}{true, api.shapeDetail22(*row)})
}

// --- GET|POST /api/anomalies/detect ---

func (api *batch22API) detect(w http.ResponseWriter, r *http.Request) {
	raw, _ := lastWinsMap22(parseRawQuery(r.URL.RawQuery))
	var details []validationDetail
	routerID := ""
	if v, ok := raw["routerId"]; ok {
		if !zodUUIDRe.MatchString(v) {
			details = append(details,
				validationDetail{"routerId", "Invalid UUID"})
		} else {
			routerID = v
		}
	}
	if v, ok := raw["persist"]; ok &&
		!inOptions22(v, []string{"true", "false"}) {
		details = append(details, enumDetail22("persist",
			[]string{"true", "false"}))
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	// persist diabaikan total persis legacy: baca aktif
	// maks 50, nol evaluasi/tulisan.
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	res, err := api.store.ListAnomalies22(ctx,
		store.AnomalyListQuery22{Status: "active",
			RouterID: routerID, Limit: 50, Offset: 0})
	if err != nil {
		api.internal500(w, "/api/anomalies/detect", err)
		return
	}
	items := make([]anomalyItem22, 0, len(res.Rows))
	for _, row := range res.Rows {
		items = append(items, shapeAnomaly22(row))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
		Data    struct {
			Detected        int             `json:"detected"`
			ActiveAnomalies []anomalyItem22 `json:"activeAnomalies"`
			RulesEvaluated  int             `json:"rulesEvaluated"`
			SourceStatus    string          `json:"sourceStatus"`
		} `json:"data"`
	}{true, struct {
		Detected        int             `json:"detected"`
		ActiveAnomalies []anomalyItem22 `json:"activeAnomalies"`
		RulesEvaluated  int             `json:"rulesEvaluated"`
		SourceStatus    string          `json:"sourceStatus"`
	}{len(items), items, len(anomalyRules22), "nyata"}})
}

// --- GET /api/anomalies/customer-incidents ---

var evidenceRanges22 = map[string]int64{
	"24h": 86400, "3d": 259200, "7d": 604800,
	"30d": 2592000, "90d": 7776000,
}

func (api *batch22API) customerIncidents(w http.ResponseWriter,
	r *http.Request) {
	pairs := parseRawQuery(r.URL.RawQuery)
	rangeID := "24h"
	if v, ok := firstValue(pairs, "range"); ok {
		if _, valid := evidenceRanges22[v]; !valid {
			write422(w, []validationDetail{enumDetail22("range",
				[]string{"24h", "3d", "7d", "30d", "90d"})})
			return
		}
		rangeID = v
	}
	ctx, cancel := ctx22(r, 25*time.Second)
	defer cancel()
	rows, err := api.store.ListCustomerIncidents22(ctx,
		evidenceRanges22[rangeID], api.now().Unix())
	if err != nil {
		api.internal500(w, "/api/anomalies/customer-incidents", err)
		return
	}
	type summaryJSON struct {
		Real               int            `json:"real"`
		BelumTerverifikasi int            `json:"belumTerverifikasi"`
		TidakTerbukti      int            `json:"tidakTerbukti"`
		Kedipan            int            `json:"kedipan"`
		RealDownSeconds    int64          `json:"realDownSeconds"`
		RealByWindow       map[string]int `json:"realByWindow"`
		RealMassal         int            `json:"realMassal"`
		LastRealAt         *int64         `json:"lastRealAt"`
	}
	type rowJSON struct {
		CustomerID    string      `json:"customerId"`
		Name          string      `json:"name"`
		PPPoEUsername string      `json:"pppoeUsername"`
		RouterName    *string     `json:"routerName"`
		Summary       summaryJSON `json:"summary"`
		IsOnline      bool        `json:"isOnline"`
		BillingStatus *string     `json:"billingStatus"`
	}
	data := make([]rowJSON, 0, len(rows))
	for _, row := range rows {
		s := row.Summary
		data = append(data, rowJSON{
			CustomerID: row.CustomerID, Name: row.Name,
			PPPoEUsername: row.PPPoEUsername,
			RouterName:    row.RouterName,
			Summary: summaryJSON{s.Real, s.BelumTerverifikasi,
				s.TidakTerbukti, s.Kedipan, s.RealDownSeconds,
				s.RealByWindow, s.RealMassal, s.LastRealAt},
			IsOnline: row.IsOnline, BillingStatus: row.BillingStatus,
		})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []rowJSON `json:"data"`
	}{data})
}

// --- GET /api/anomalies/diagnostics/compare ---

type findingSnapshot22 struct {
	Status    string  `json:"status"`
	Value     *string `json:"value"`
	Threshold *string `json:"threshold"`
}

type findingChange22 struct {
	Layer  string             `json:"layer"`
	Metric string             `json:"metric"`
	Label  string             `json:"label"`
	Before *findingSnapshot22 `json:"before"`
	After  *findingSnapshot22 `json:"after"`
	Kind   string             `json:"kind"`
}

var diagnosticLayerOrder22 = map[string]int{
	"hulu": 0, "mikrotik": 1, "log": 2, "firewall": 3,
	"optik": 4, "ont": 5, "trafik": 6, "aktif": 7,
	"billing": 8,
}

func findingChangeKind22(before, after *findingSnapshot22) string {
	if before == nil && after != nil {
		return "new"
	}
	if before != nil && after == nil {
		return "gone"
	}
	if before == nil || after == nil {
		return "same"
	}
	s1, s2 := before.Status, after.Status
	if s1 == s2 {
		if !strPtrEq22(before.Threshold, after.Threshold) {
			return "changed"
		}
		return "same"
	}
	if s1 == "unchecked" || s2 == "unchecked" {
		return "changed"
	}
	switch s1 {
	case "ok":
		if s2 == "warn" || s2 == "fail" {
			return "worse"
		}
	case "warn":
		if s2 == "fail" {
			return "worse"
		}
		if s2 == "ok" {
			return "better"
		}
	case "fail":
		if s2 == "warn" || s2 == "ok" {
			return "better"
		}
	}
	return "changed"
}

func strPtrEq22(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// compareRuns22 port murni compareRuns TS: kunci
// layer:metric dobel terakhir menang, value-saja = same,
// changes urut layer lalu metric localeCompare.
func compareRuns22(before, after diagnostics.Run,
	beforeFindings, afterFindings []diagnostics.Finding) map[string]any {
	beforeMap := map[string]diagnostics.Finding{}
	for _, f := range beforeFindings {
		beforeMap[string(f.Layer)+":"+f.Metric] = f
	}
	afterMap := map[string]diagnostics.Finding{}
	for _, f := range afterFindings {
		afterMap[string(f.Layer)+":"+f.Metric] = f
	}
	keySet := map[string]bool{}
	for k := range beforeMap {
		keySet[k] = true
	}
	for k := range afterMap {
		keySet[k] = true
	}
	changes := []findingChange22{}
	sameCount := 0
	for key := range keySet {
		b, hasB := beforeMap[key]
		a, hasA := afterMap[key]
		layer, metric, label := "", "", ""
		if hasA {
			layer, metric, label = string(a.Layer), a.Metric, a.Label
		} else {
			layer, metric, label = string(b.Layer), b.Metric, b.Label
		}
		var bSnap, aSnap *findingSnapshot22
		if hasB {
			bSnap = &findingSnapshot22{string(b.Status),
				b.Value, b.Threshold}
		}
		if hasA {
			aSnap = &findingSnapshot22{string(a.Status),
				a.Value, a.Threshold}
		}
		kind := findingChangeKind22(bSnap, aSnap)
		if kind == "same" {
			sameCount++
		} else {
			changes = append(changes, findingChange22{
				layer, metric, label, bSnap, aSnap, kind})
		}
	}
	collator := collate.New(language.English)
	sort.SliceStable(changes, func(i, j int) bool {
		oi, okI := diagnosticLayerOrder22[changes[i].Layer]
		if !okI {
			oi = 999
		}
		oj, okJ := diagnosticLayerOrder22[changes[j].Layer]
		if !okJ {
			oj = 999
		}
		if oi != oj {
			return oi < oj
		}
		return collator.CompareString(changes[i].Metric,
			changes[j].Metric) < 0
	})
	beforeAt := runAt22(before)
	afterAt := runAt22(after)
	verdictChanged := !strPtrEq22(before.VerdictLayer,
		after.VerdictLayer) ||
		!strPtrEq22(before.VerdictScope, after.VerdictScope)
	return map[string]any{
		"beforeId": before.ID, "afterId": after.ID,
		"beforeAt": beforeAt, "afterAt": afterAt,
		"verdictBefore": map[string]any{
			"layer": before.VerdictLayer,
			"scope": before.VerdictScope},
		"verdictAfter": map[string]any{
			"layer": after.VerdictLayer,
			"scope": after.VerdictScope},
		"verdictChanged": verdictChanged,
		"changes":        changes,
		"sameCount":      sameCount,
	}
}

func runAt22(run diagnostics.Run) any {
	if run.FinishedAt != nil {
		return fase1.FormatISOms(*run.FinishedAt)
	}
	return fase1.FormatISOms(run.CreatedAt)
}

func (api *batch22API) compare(w http.ResponseWriter, r *http.Request) {
	raw, order := lastWinsMap22(parseRawQuery(r.URL.RawQuery))
	var details []validationDetail
	for _, f := range []string{"before", "after"} {
		v, ok := raw[f]
		if !ok {
			details = append(details, validationDetail{f,
				"Invalid input: expected string, received undefined"})
		} else if !zodUUIDRe.MatchString(v) {
			details = append(details,
				validationDetail{f, "Invalid UUID"})
		}
	}
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		if key != "before" && key != "after" {
			unknown = append(unknown, strconv.Quote(key))
		}
	}
	if len(unknown) > 0 {
		noun := "key"
		if len(unknown) > 1 {
			noun = "keys"
		}
		details = append(details, validationDetail{"",
			"Unrecognized " + noun + ": " +
				strings.Join(unknown, ", ")})
	}
	if len(details) > 0 {
		write422(w, details)
		return
	}
	ctx, cancel := ctx22(r, 12*time.Second)
	defer cancel()
	before, beforeFindings, errB := api.diag.Get(ctx, raw["before"])
	after, afterFindings, errA := api.diag.Get(ctx, raw["after"])
	if errB != nil || errA != nil || before == nil || after == nil {
		// Legacy getDiagnosticRun null -> 404; error DB
		// legacy 500 generik, Go Get menyatukan no-rows+error:
		// pola Batch 15 detail memetakan semua ke 404.
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Diagnosa tidak ditemukan.")
		return
	}
	if !strPtrEq22(before.CustomerID, after.CustomerID) {
		writeFase1Error(w, 422, "CUSTOMER_MISMATCH",
			"Hanya diagnosa dari pelanggan yang sama yang dapat dibandingkan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data map[string]any `json:"data"`
	}{compareRuns22(*before, *after, beforeFindings, afterFindings)})
}
