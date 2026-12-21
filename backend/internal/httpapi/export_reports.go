package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 13 export/reports/v1-export (6) + v1/audit (1) +
// v1/data (1) + config/status (1) Jalur A, empat flag Next
// independen literal "1" bawaan mati: GO_EXPORT_REPORTS,
// GO_V1_AUDIT, GO_V1_DATA, GO_CONFIG_STATUS. Guard
// RequireSession saja kesembilannya persis legacy
// withApiSession tanpa permission (Q-blocker flag: role apa
// pun + api-key valid bisa export/tarik tabel/baca config;
// jangan diperketat diam-diam). POST export TANPA
// ReadsOnly persis legacy: api-key read 403
// READ_ONLY_API_KEY, sesi kena cek Origin. Audit-tulis nol.
// Cap body POST 16 KiB 413 bersarang tercatat (legacy tanpa
// cap); proxy export 30 dtk/handler ctx 25 dtk (full-scan),
// grup lain proxy 12 dtk/ctx 10 dtk. Mock fallback export
// persis legacy: query 0 baris atau error DB apa pun = 200
// kosong isEmpty (DB mati tak terbedakan DB kosong, Q
// tercatat; bukan 502). nowSec klien tidak sah (NaN/di luar
// rentang Date JS) = 500 INTERNAL_ERROR persis legacy.
// v1/audit memakai fase1.AuditEntries existing (tanpa mock
// demo, selisih Fase 1 tercatat); flag GO_V1_AUDIT mati
// jatuh legacy audit yang masih berflag FASE1_GO_AUDIT.
// config/status membaca env proses backend; compose
// meneruskan whitelist yang sama app+backend, secret hanya
// [REDACTED]/password URL *** (tidak pernah keluar/log).

const exportReportsBodyCap = 16 << 10

// ExportReportsStore kebutuhan data handler; *store.
// ExportReportsStore memenuhinya.
type ExportReportsStore interface {
	ExportAlerts(ctx context.Context, since time.Time) ([]*store.Obj, [][]any, error)
	ExportAnomalies(ctx context.Context, since time.Time) ([]*store.Obj, [][]any, error)
	ExportCustomers(ctx context.Context) ([]*store.Obj, [][]any, error)
	ExportBillingOverview(ctx context.Context, nowSec float64) (*store.Obj, [][]any, int, error)
	ReadExternalDataset(ctx context.Context, name string, limit, offset int) ([]*store.Obj, bool, error)
}

type exportReportsAPI struct {
	store  ExportReportsStore
	fase1  *fase1.Service
	logger *slog.Logger
	now    func() time.Time
	getenv func(string) string
}

func newExportReportsAPI(opts Options) *exportReportsAPI {
	getenv := opts.ConfigStatusEnv
	if getenv == nil {
		getenv = os.Getenv
	}
	return &exportReportsAPI{
		store:  opts.ExportReports,
		fase1:  opts.Fase1,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
		getenv: getenv,
	}
}

// registerExportReports: 6 endpoint export-family path
// sendiri-sendiri (alias reports/v1-export bukan sekadar
// re-export ke /api/export) + stub 405 Allow gabungan.
func registerExportReports(mux *http.ServeMux, opts Options) {
	api := newExportReportsAPI(opts)
	session := func(h http.HandlerFunc) http.Handler {
		return opts.Guard.RequireSession()(h)
	}
	for _, path := range []string{
		"/api/export", "/api/reports", "/api/v1/export",
	} {
		mux.Handle("GET "+path, session(api.exportGet))
		// Tanpa ReadsOnly: persis legacy (api-key read 403).
		mux.Handle("POST "+path, session(api.exportPost))
		mux.Handle(path, methodNotAllowed("GET, HEAD, POST"))
	}
}

// registerV1Audit: GET /api/v1/audit di mux induk (bukan
// sub-mux dashboard bertiket /api/v1/); pola spesifik
// menang subtree.
func registerV1Audit(mux *http.ServeMux, opts Options) {
	api := newExportReportsAPI(opts)
	mux.Handle("GET /api/v1/audit",
		opts.Guard.RequireSession()(http.HandlerFunc(api.v1Audit)))
	mux.Handle("/api/v1/audit", methodNotAllowed("GET, HEAD"))
}

func registerV1Data(mux *http.ServeMux, opts Options) {
	api := newExportReportsAPI(opts)
	mux.Handle("GET /api/v1/data",
		opts.Guard.RequireSession()(http.HandlerFunc(api.v1Data)))
	mux.Handle("/api/v1/data", methodNotAllowed("GET, HEAD"))
}

func registerConfigStatus(mux *http.ServeMux, opts Options) {
	api := newExportReportsAPI(opts)
	mux.Handle("GET /api/config/status",
		opts.Guard.RequireSession()(http.HandlerFunc(api.configStatus)))
	mux.Handle("/api/config/status", methodNotAllowed("GET, HEAD"))
}

func (api *exportReportsAPI) internalError(
	w http.ResponseWriter, path string, err error) {
	api.logger.Error("export-reports handler gagal",
		"path", path, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// --- semantik JS kecil (JSON.stringify pretty/compact, CSV) ---

func writeJSString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// jsValueItems menormalkan array JS yang didukung.
func jsValueItems(v any) ([]any, bool) {
	switch t := v.(type) {
	case []any:
		return t, true
	case []*store.Obj:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out, true
	case []string:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = e
		}
		return out, true
	}
	return nil, false
}

func jsScalarString(v any) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "null", true
	case bool:
		if t {
			return "true", true
		}
		return "false", true
	case string:
		var b strings.Builder
		writeJSString(&b, t)
		return b.String(), true
	case float64:
		return store.JSNumberToString(t), true
	case int:
		return strconv.Itoa(t), true
	case int64:
		return strconv.FormatInt(t, 10), true
	case *string:
		if t == nil {
			return "null", true
		}
		return jsScalarString(*t)
	case *float64:
		if t == nil {
			return "null", true
		}
		return jsScalarString(*t)
	case *int64:
		if t == nil {
			return "null", true
		}
		return jsScalarString(*t)
	case *bool:
		if t == nil {
			return "null", true
		}
		return jsScalarString(*t)
	}
	return "", false
}

// jsStringifyCompact = JSON.stringify(v).
func jsStringifyCompact(v any) string {
	if s, ok := jsScalarString(v); ok {
		return s
	}
	if items, ok := jsValueItems(v); ok {
		parts := make([]string, len(items))
		for i, e := range items {
			parts[i] = jsStringifyCompact(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	if o, ok := v.(*store.Obj); ok {
		if o == nil {
			return "null"
		}
		raw, _ := o.MarshalJSON()
		return string(raw)
	}
	return "null"
}

// jsStringifyPretty = JSON.stringify(v, null, 2).
func jsStringifyPretty(v any, indent string) string {
	if s, ok := jsScalarString(v); ok {
		return s
	}
	child := indent + "  "
	if items, ok := jsValueItems(v); ok {
		if len(items) == 0 {
			return "[]"
		}
		parts := make([]string, len(items))
		for i, e := range items {
			parts[i] = child + jsStringifyPretty(e, child)
		}
		return "[\n" + strings.Join(parts, ",\n") +
			"\n" + indent + "]"
	}
	if o, ok := v.(*store.Obj); ok {
		if o == nil {
			return "null"
		}
		keys := o.Keys()
		if len(keys) == 0 {
			return "{}"
		}
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			val, _ := o.Get(k)
			var kb strings.Builder
			writeJSString(&kb, k)
			parts = append(parts, child+kb.String()+": "+
				jsStringifyPretty(val, child))
		}
		return "{\n" + strings.Join(parts, ",\n") +
			"\n" + indent + "}"
	}
	return "null"
}

// escapeCsvCell persis lib/dashboard/export.ts: String(v),
// prefix apostrof anti formula-injection, kutip RFC 4180.
func escapeCsvCell(v any) string {
	if v == nil {
		return ""
	}
	var str string
	switch t := v.(type) {
	case string:
		str = t
	case *store.Obj, []any, []*store.Obj, []string:
		// Sel detail anomalies: JSON.stringify lebih dulu
		// di service legacy, bukan String(objek).
		str = jsStringifyCompact(v)
	case float64:
		str = store.JSString(t)
	case int64:
		str = strconv.FormatInt(t, 10)
	case int:
		str = strconv.Itoa(t)
	case bool:
		str = store.JSString(t)
	default:
		str = store.JSString(v)
	}
	if str != "" && strings.ContainsRune("=+-@\t\r", rune(str[0])) {
		str = "'" + str
	}
	if strings.ContainsAny(str, "\",\r\n") {
		return `"` + strings.ReplaceAll(str, `"`, `""`) + `"`
	}
	return str
}

func toCsv(headers []string, rows [][]any) string {
	lines := make([]string, 0, len(rows)+1)
	head := make([]string, len(headers))
	for i, h := range headers {
		head[i] = escapeCsvCell(h)
	}
	lines = append(lines, strings.Join(head, ","))
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, c := range row {
			cells[i] = escapeCsvCell(c)
		}
		lines = append(lines, strings.Join(cells, ","))
	}
	return strings.Join(lines, "\r\n")
}

// --- export family ---

var exportDatasetAliases = map[string]string{
	"alerts-history": "alerts-history",
	"alerts":         "alerts-history",
	"alert":          "alerts-history",
	"anomalies":      "anomalies",
	"anomali":        "anomalies",
	"customers":      "customers",
	"pelanggan":      "customers",
	"billing":        "billing",
	"tagihan":        "billing",
	"audit-log":      "audit-log",
	"audit":          "audit-log",
}

func canonicalDataset(raw string) string {
	if ds, ok := exportDatasetAliases[store.JSLower(raw)]; ok {
		return ds
	}
	return "alerts-history"
}

func canonicalFormat(raw string) string {
	if store.JSLower(raw) == "json" {
		return "json"
	}
	return "csv"
}

func canonicalRange(raw string) string {
	switch raw {
	case "24h", "7d", "30d", "all":
		return raw
	}
	return "7d"
}

func rangeSeconds(rng string) float64 {
	switch rng {
	case "24h":
		return 86_400
	case "7d":
		return 7 * 86_400
	case "30d":
		return 30 * 86_400
	}
	return math.Inf(1)
}

type exportParams struct {
	dataset    string
	format     string
	rng        string
	nowSec     float64
	download   bool
	allowEmpty bool
}

type exportResult struct {
	filename string
	mimeType string
	content  string
	rowCount int
	isEmpty  *bool // nil = kunci hilang persis legacy
}

func (r exportResult) obj() *store.Obj {
	o := store.NewObj()
	o.Set("filename", r.filename)
	o.Set("mimeType", r.mimeType)
	o.Set("content", r.content)
	o.Set("rowCount", r.rowCount)
	if r.isEmpty != nil {
		o.Set("isEmpty", *r.isEmpty)
	}
	return o
}

var exportFileBase = map[string]string{
	"alerts-history": "laporan-alert",
	"anomalies":      "laporan-anomali",
	"customers":      "data-pelanggan",
	"billing":        "data-billing",
	"audit-log":      "jejak-aktivitas",
}

var exportRealHeaders = map[string][]string{
	"alerts-history": {"ID", "Jenis", "Tingkat",
		"Pelanggan ID / Router", "Mulai", "Mulai (ISO)",
		"Selesai", "Selesai (ISO)", "Sumber Selesai",
		"Ditangani Oleh", "Lokasi", "ODP"},
	"anomalies": {"ID", "Jenis", "Tingkat", "Mulai",
		"Mulai (ISO)", "Detail"},
	"customers": {"ID", "Nama", "PPPoE Username", "Router ID",
		"ODP", "Alamat", "Latitude", "Longitude",
		"Daya Optik (dBm)", "Status Billing"},
	"billing": {"Customer ID", "Nama Pelanggan",
		"PPPoE Username", "Router", "Status Tagihan",
		"Pencocokan", "Invoice Ref"},
	"audit-log": {"ID", "Waktu", "Waktu (ISO)", "Pelaksana",
		"Aksi", "Target", "Ringkasan"},
}

// Header mock kosong: anomalies/customers beda dari nyata
// persis legacy, sisanya sama.
var exportMockHeaders = map[string][]string{
	"alerts-history": exportRealHeaders["alerts-history"],
	"anomalies": {"ID", "Jenis", "Tingkat", "Mulai",
		"Mulai (ISO)", "Selesai", "Selesai (ISO)"},
	"customers": {"ID", "Nama", "PPPoE Username", "Router ID",
		"ODP", "Alamat", "Latitude", "Longitude",
		"Status Online", "Daya Optik (dBm)", "Status Billing"},
	"billing":   exportRealHeaders["billing"],
	"audit-log": exportRealHeaders["audit-log"],
}

func exportFilename(dataset, format, dateStr string) string {
	return exportFileBase[dataset] + "-" + dateStr + "." + format
}

func exportMime(format string) string {
	if format == "json" {
		return "application/json"
	}
	return "text/csv;charset=utf-8"
}

// jsDateStr = new Date(nowSec*1000).toISOString().slice(0,10);
// ok=false bila Date tidak valid (legacy melempar RangeError
// di luar try = 500).
func jsDateStr(nowSec float64) (string, bool) {
	ms := nowSec * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) ||
		math.Abs(ms) > 8.64e15 {
		return "", false
	}
	// TimeClip memotong ke milidetik bulat ke arah nol.
	t := time.UnixMilli(int64(ms)).UTC()
	year := t.Year()
	var ys string
	if year >= 0 && year <= 9999 {
		ys = fmt.Sprintf("%04d", year)
	} else if year > 9999 {
		ys = fmt.Sprintf("+%06d", year)
	} else {
		ys = fmt.Sprintf("-%06d", -year)
	}
	// Legacy: toISOString().slice(0, 10) — tahun melebar (>9999 atau
	// negatif) terpotong 10 karakter, mis. "+010000-01" (gerbang
	// korpus Batch 13).
	s := fmt.Sprintf("%s-%02d-%02d", ys, int(t.Month()), t.Day())
	return s[:10], true
}

// mockBillingOverview persis mockBillingSync: slot per jam
// menit ke-5 UTC, durasi 4 dtk, 24 run sukses hasil nol.
func mockBillingOverview(nowSec float64) *store.Obj {
	slot := math.Floor((nowSec - 300) / 3600)
	started := slot*3600 + 300
	running := started+4 > nowSec
	lastFinished := slot
	if running {
		lastFinished = slot - 1
	}
	runs := []any{}
	for i := 0; i < 24; i++ {
		s := lastFinished - float64(i)
		res := store.NewObj()
		res.Set("invoices", int64(0))
		res.Set("matched", int64(0))
		res.Set("unmatched", int64(0))
		res.Set("withoutInvoice", int64(0))
		run := store.NewObj()
		run.Set("id", "billing-sync-"+store.JSNumberToString(s))
		run.Set("startedAt", s*3600+300)
		run.Set("finishedAt", s*3600+304)
		run.Set("status", "success")
		run.Set("result", res)
		run.Set("error", nil)
		runs = append(runs, run)
	}
	sync := store.NewObj()
	sync.Set("intervalSeconds", int64(3600))
	if running {
		ro := store.NewObj()
		ro.Set("startedAt", started)
		sync.Set("running", ro)
	} else {
		sync.Set("running", nil)
	}
	sync.Set("nextRunAt", (slot+1)*3600+300)
	sync.Set("runs", runs)
	overview := store.NewObj()
	overview.Set("sync", sync)
	overview.Set("rows", []any{})
	overview.Set("unmatched", []any{})
	return overview
}

func mockExportResult(p exportParams, dateStr string) exportResult {
	empty := true
	res := exportResult{
		filename: exportFilename(p.dataset, p.format, dateStr),
		mimeType: exportMime(p.format),
		rowCount: 0,
		isEmpty:  &empty,
	}
	if p.format == "json" {
		if p.dataset == "billing" {
			res.content = jsStringifyPretty(
				mockBillingOverview(p.nowSec), "")
		} else {
			res.content = "[]"
		}
		return res
	}
	res.content = toCsv(exportMockHeaders[p.dataset], nil)
	return res
}

func realExportResult(p exportParams, dateStr string,
	jsonValue any, csvRows [][]any, rowCount int,
	withIsEmpty bool) exportResult {
	res := exportResult{
		filename: exportFilename(p.dataset, p.format, dateStr),
		mimeType: exportMime(p.format),
		rowCount: rowCount,
	}
	if withIsEmpty {
		f := false
		res.isEmpty = &f
	}
	if p.format == "json" {
		res.content = jsStringifyPretty(jsonValue, "")
	} else {
		res.content = toCsv(exportRealHeaders[p.dataset], csvRows)
	}
	return res
}

// generateExport meniru generateRealExportData: query nyata
// di dalam try; 0 baris/error apa pun jatuh mock kosong.
func (api *exportReportsAPI) generateExport(
	ctx context.Context, p exportParams, dateStr string,
) exportResult {
	rangeSec := rangeSeconds(p.rng)
	var since time.Time
	sinceValid := true
	if math.IsInf(rangeSec, 1) {
		since = time.Unix(0, 0).UTC()
	} else {
		sinceMs := (p.nowSec - rangeSec) * 1000
		if math.IsNaN(sinceMs) || math.Abs(sinceMs) > 8.64e15 {
			// new Date invalid -> query legacy error ->
			// ditelan -> mock.
			sinceValid = false
		} else {
			since = time.UnixMilli(int64(sinceMs)).UTC()
		}
	}
	if sinceValid {
		switch p.dataset {
		case "alerts-history":
			objs, csv, err := api.store.ExportAlerts(ctx, since)
			if err == nil && len(objs) > 0 {
				return realExportResult(p, dateStr, objs, csv,
					len(objs), false)
			}
		case "anomalies":
			objs, csv, err := api.store.ExportAnomalies(ctx, since)
			if err == nil && len(objs) > 0 {
				return realExportResult(p, dateStr, objs, csv,
					len(objs), false)
			}
		case "customers":
			objs, csv, err := api.store.ExportCustomers(ctx)
			if err == nil && len(objs) > 0 {
				return realExportResult(p, dateStr, objs, csv,
					len(objs), false)
			}
		case "billing":
			overview, csv, rowCount, err :=
				api.store.ExportBillingOverview(ctx, p.nowSec)
			if err == nil && rowCount > 0 {
				return realExportResult(p, dateStr, overview,
					csv, rowCount, false)
			}
		case "audit-log":
			if entries, csv, ok := api.exportAuditEntries(ctx, p,
				rangeSec); ok && len(entries) > 0 {
				return realExportResult(p, dateStr, entries,
					csv, len(entries), true)
			}
		}
	}
	return mockExportResult(p, dateStr)
}

// exportAuditEntries: getAuditEntries limit 500 before
// nowSec lalu saring memori at <= nowSec && at > sinceSec.
func (api *exportReportsAPI) exportAuditEntries(
	ctx context.Context, p exportParams, rangeSec float64,
) ([]any, [][]any, bool) {
	if api.fase1 == nil {
		return nil, nil, false
	}
	before := p.nowSec
	if before == 0 {
		// Legacy: before 0 falsy -> tanpa filter before
		// (500 terbaru keseluruhan). Batas Date JS maksimum
		// meniru itu lewat AuditEntries existing.
		before = 8.64e12
	}
	raw := api.fase1.AuditEntries(ctx, fase1.AuditListQuery{
		Limit: 500, BeforeSec: &before,
	})
	sinceSec := 0.0
	if !math.IsInf(rangeSec, 1) {
		sinceSec = p.nowSec - rangeSec
	}
	entries := []any{}
	csv := [][]any{}
	for _, e := range raw {
		at := float64(e.At)
		if !(at <= p.nowSec && at > sinceSec) {
			continue
		}
		entries = append(entries, auditEntryObj(e))
		iso := "-"
		if e.At != 0 {
			// formatIso(at number): at 0 falsy -> "-".
			iso = fase1.FormatISOms(time.Unix(e.At, 0).UTC())
		}
		csv = append(csv, []any{
			e.ID, e.At, iso, e.Actor.Name, e.Action, e.Target,
			e.Summary,
		})
	}
	return entries, csv, true
}

func auditEntryObj(e fase1.AuditEntry) *store.Obj {
	actor := store.NewObj()
	actor.Set("id", e.Actor.ID)
	actor.Set("name", e.Actor.Name)
	var changes any = []any{}
	if len(e.Changes) > 0 {
		if parsed, err := store.ParseJSJSON(e.Changes); err == nil {
			changes = parsed
		}
	}
	o := store.NewObj()
	o.Set("id", e.ID)
	o.Set("at", e.At)
	o.Set("actor", actor)
	o.Set("action", e.Action)
	o.Set("target", e.Target)
	o.Set("summary", e.Summary)
	o.Set("changes", changes)
	return o
}

func (api *exportReportsAPI) serveExport(
	w http.ResponseWriter, r *http.Request, p exportParams) {
	dateStr, ok := jsDateStr(p.nowSec)
	if !ok {
		api.internalError(w, r.URL.Path,
			fmt.Errorf("nowSec di luar rentang Date"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		25*time.Second)
	defer cancel()
	result := api.generateExport(ctx, p, dateStr)
	empty := result.rowCount == 0
	if !p.allowEmpty && empty {
		errObj := store.NewObj()
		errObj.Set("code", "NO_DATA")
		errObj.Set("message",
			"Tidak ada data dalam rentang waktu yang dipilih.")
		meta := store.NewObj()
		meta.Set("dataset", p.dataset)
		meta.Set("format", p.format)
		meta.Set("range", p.rng)
		meta.Set("rowCount", 0)
		meta.Set("isEmpty", true)
		body := store.NewObj()
		body.Set("error", errObj)
		body.Set("meta", meta)
		writeFase1JSON(w, http.StatusNotFound, body)
		return
	}
	if p.download {
		w.Header().Set("Content-Type", result.mimeType)
		w.Header().Set("Content-Disposition",
			`attachment; filename="`+result.filename+`"`)
		w.Header().Set("X-Row-Count",
			strconv.Itoa(result.rowCount))
		w.Header().Set("X-Is-Empty", strconv.FormatBool(empty))
		w.Header().Set("Cache-Control", "private, no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(result.content))
		return
	}
	meta := store.NewObj()
	meta.Set("dataset", p.dataset)
	meta.Set("format", p.format)
	meta.Set("range", p.rng)
	meta.Set("rowCount", result.rowCount)
	meta.Set("isEmpty", empty)
	meta.Set("filename", result.filename)
	body := store.NewObj()
	body.Set("ok", true)
	body.Set("data", result.obj())
	body.Set("isEmpty", empty)
	if empty {
		body.Set("message",
			"Tidak ada data dalam rentang waktu yang dipilih.")
	}
	body.Set("meta", meta)
	writeFase1JSON(w, http.StatusOK, body)
}

func (api *exportReportsAPI) exportGet(
	w http.ResponseWriter, r *http.Request) {
	pairs := parseRawQuery(r.URL.RawQuery)
	get := func(key string) string {
		v, _ := firstValue(pairs, key)
		return v
	}
	rawDataset := get("dataset")
	if rawDataset == "" {
		rawDataset = get("type")
	}
	if rawDataset == "" {
		rawDataset = "alerts-history"
	}
	rawFormat := get("format")
	if rawFormat == "" {
		rawFormat = "csv"
	}
	rawRange := get("range")
	if rawRange == "" {
		rawRange = "7d"
	}
	nowSec := float64(api.now().Unix())
	if v := get("nowSec"); v != "" {
		parsed, valid := fase1.ParseIntJS(v)
		if !valid {
			nowSec = math.NaN()
		} else {
			nowSec = parsed
		}
	}
	api.serveExport(w, r, exportParams{
		dataset:    canonicalDataset(rawDataset),
		format:     canonicalFormat(rawFormat),
		rng:        canonicalRange(rawRange),
		nowSec:     nowSec,
		download:   get("download") != "false",
		allowEmpty: get("allowEmpty") != "false",
	})
}

func (api *exportReportsAPI) exportPost(
	w http.ResponseWriter, r *http.Request) {
	body, tooLarge, err := readCappedBody(r, exportReportsBodyCap)
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return
	}
	// request.json().catch(() => ({})): JSON rusak/kosong =
	// default; content-type diabaikan. JSON null sah tetapi
	// body.dataset legacy melempar TypeError = 500.
	var parsed any
	trimmed := trimUTF8BOM(body)
	if _, _, _, valid := parseOrderedJSONObject(trimmed); valid {
		v, err := store.ParseJSJSON(trimmed)
		if err == nil {
			parsed = v
		}
	}
	if parsed == nil {
		// Bedakan JSON null sah dari rusak: null -> 500.
		if strings.TrimSpace(string(trimmed)) == "null" {
			api.internalError(w, r.URL.Path,
				fmt.Errorf("body null"))
			return
		}
		parsed = store.NewObj()
	}
	field := func(key string) any {
		if o, ok := parsed.(*store.Obj); ok {
			v, _ := o.Get(key)
			return v
		}
		return nil // array/string/number/bool: properti undefined
	}
	pickString := func(keys []string, def string) string {
		for _, k := range keys {
			if v := field(k); store.JSTruthy(v) {
				return store.JSString(v)
			}
		}
		return def
	}
	nowSec := float64(api.now().Unix())
	if v, ok := field("nowSec").(float64); ok {
		nowSec = v
	}
	allowEmpty := true
	if v, ok := field("allowEmpty").(bool); ok && !v {
		allowEmpty = false
	}
	api.serveExport(w, r, exportParams{
		dataset: canonicalDataset(pickString(
			[]string{"dataset", "type"}, "alerts-history")),
		format:     canonicalFormat(pickString([]string{"format"}, "csv")),
		rng:        canonicalRange(pickString([]string{"range"}, "7d")),
		nowSec:     nowSec,
		download:   false,
		allowEmpty: allowEmpty,
	})
}

// --- v1/audit ---

func (api *exportReportsAPI) v1Audit(
	w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(),
		10*time.Second)
	defer cancel()
	entries := api.fase1.AuditEntries(ctx,
		parseAuditListQuery(r.URL.RawQuery))
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool               `json:"ok"`
		Entries []fase1.AuditEntry `json:"entries"`
		Data    []fase1.AuditEntry `json:"data"`
		Total   int                `json:"total"`
	}{OK: true, Entries: entries, Data: entries,
		Total: len(entries)})
}

// --- v1/data ---

func (api *exportReportsAPI) v1Data(
	w http.ResponseWriter, r *http.Request) {
	// Object.fromEntries(searchParams): kunci duplikat
	// terakhir menang, urutan kemunculan pertama.
	pairs := parseRawQuery(r.URL.RawQuery)
	raw := map[string]string{}
	var order []string
	for _, p := range pairs {
		if _, seen := raw[p.key]; !seen {
			order = append(order, p.key)
		}
		raw[p.key] = p.value
	}
	var details []validationDetail
	dataset := ""
	hasDataset := false
	if v, ok := raw["dataset"]; ok {
		hasDataset = true
		dataset = fase1.JSTrim(v)
		if fase1.JSStringLength(dataset) < 1 {
			details = append(details, validationDetail{
				"dataset",
				"Too small: expected string to have >=1 characters"})
		} else if fase1.JSStringLength(dataset) > 60 {
			details = append(details, validationDetail{
				"dataset",
				"Too big: expected string to have <=60 characters"})
		}
	}
	limit := 100
	if v, ok := raw["limit"]; ok {
		if n, d := zodCoerceInt("limit", v, 1, 1000); len(d) > 0 {
			details = append(details, d...)
		} else {
			limit = n
		}
	}
	offset := 0
	if v, ok := raw["offset"]; ok {
		if n, d := zodCoerceInt("offset", v, 0, 10_000_000); len(d) > 0 {
			details = append(details, d...)
		} else {
			offset = n
		}
	}
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		switch key {
		case "dataset", "limit", "offset":
		default:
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
		writeValidationWithMessage(w,
			"Check the supplied fields.", details)
		return
	}
	if !hasDataset {
		body := store.NewObj()
		body.Set("data", store.ExternalDatasetNames())
		writeFase1JSON(w, http.StatusOK, body)
		return
	}
	known := false
	for _, name := range store.ExternalDatasetNames() {
		if name == dataset {
			known = true
			break
		}
	}
	if !known {
		writeFase1Error(w, http.StatusNotFound,
			"UNKNOWN_DATASET",
			"Unknown dataset. GET /api/v1/data lists them.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		10*time.Second)
	defer cancel()
	rows, hasMore, err := api.store.ReadExternalDataset(
		ctx, dataset, limit, offset)
	if err != nil {
		// Error DB tidak ditelan persis legacy.
		api.internalError(w, r.URL.Path, err)
		return
	}
	meta := store.NewObj()
	meta.Set("dataset", dataset)
	meta.Set("limit", limit)
	meta.Set("offset", offset)
	if hasMore {
		meta.Set("nextOffset", offset+limit)
	} else {
		meta.Set("nextOffset", nil)
	}
	body := store.NewObj()
	body.Set("data", rows)
	body.Set("meta", meta)
	writeFase1JSON(w, http.StatusOK, body)
}

// zodCoerceInt meniru z.coerce.number().int().min().max()
// termasuk pesan zod 4 persis (terverifikasi empiris).
func zodCoerceInt(field, raw string, min, max float64) (int, []validationDetail) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received NaN"}}
	}
	if math.IsInf(n, 0) {
		received := "Infinity"
		if n < 0 {
			received = "-Infinity"
		}
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received " + received}}
	}
	if n != math.Trunc(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected int, received number"}}
	}
	var details []validationDetail
	if math.Abs(n) > 9007199254740991 {
		details = append(details, validationDetail{field,
			"Too big: expected int to be <=9007199254740991"})
	}
	if n < min {
		details = append(details, validationDetail{field,
			fmt.Sprintf("Too small: expected number to be >=%s",
				trimFloat(min))})
	}
	if n > max {
		details = append(details, validationDetail{field,
			fmt.Sprintf("Too big: expected number to be <=%s",
				trimFloat(max))})
	}
	if len(details) > 0 {
		return 0, details
	}
	return int(n), nil
}

// --- config/status ---

type centralConfig struct {
	databaseURL, migrationURL        *string
	authSecret                       *string
	authURL                          string
	realtimeSecret, deviceSecret     *string
	trustedProxies                   *string
	dataMode, defaultDeviceMode      string
	mikrotikHost, mikrotikUser       *string
	mikrotikPassword                 *string
	mikrotikPort                     float64
	mikrotikMode                     string
	oltHost, oltUser, oltPassword    *string
	oltPort                          float64
	oltMode                          string
	genieURL, genieUser, geniePass   *string
	genieTimeoutMs                   float64
	genieMode                        string
	billingURL, billingPortal        *string
	billingUsername, billingPassword *string
	billingMode                      string
	backendURL                       string
}

func envStr(getenv func(string) string, key string) *string {
	// JS trim memangkas juga U+FEFF dsb; pakai JSTrim
	// persis loader legacy.
	v := fase1.JSTrim(getenv(key))
	if v == "" {
		return nil
	}
	return &v
}

var digitsOnly = regexp.MustCompile(`^\d+$`)

func envPort(getenv func(string) string, key string,
	fallback float64) float64 {
	raw := envStr(getenv, key)
	if raw == nil || !digitsOnly.MatchString(*raw) {
		return fallback
	}
	n, err := strconv.ParseFloat(*raw, 64)
	if err != nil || n < 1 || n > 65535 {
		return fallback
	}
	return n
}

func envPositiveInt(getenv func(string) string, key string,
	fallback float64) float64 {
	raw := envStr(getenv, key)
	if raw == nil || !digitsOnly.MatchString(*raw) {
		return fallback
	}
	n, err := strconv.ParseFloat(*raw, 64)
	if err != nil {
		// Number(digit raksasa) = Infinity, JSON null.
		return math.Inf(1)
	}
	if n < 1 {
		return fallback
	}
	return n
}

func envDeviceMode(getenv func(string) string, key,
	fallback string) string {
	raw := envStr(getenv, key)
	if raw == nil {
		return fallback
	}
	switch store.JSLower(*raw) {
	case "simulator", "real":
		return store.JSLower(*raw)
	}
	return fallback
}

func loadCentralConfig(getenv func(string) string) centralConfig {
	dataMode := "demo"
	if raw := envStr(getenv, "DASHBOARD_DATA"); raw != nil &&
		store.JSLower(*raw) == "live" {
		dataMode = "live"
	}
	defaultMode := envDeviceMode(getenv, "DEVICE_MODE",
		"simulator")
	authURL := "http://localhost:3000"
	if v := envStr(getenv, "BETTER_AUTH_URL"); v != nil {
		authURL = *v
	}
	backendURL := "http://localhost:8080"
	if v := envStr(getenv, "BACKEND_URL"); v != nil {
		backendURL = *v
	}
	return centralConfig{
		databaseURL:       envStr(getenv, "DATABASE_URL"),
		migrationURL:      envStr(getenv, "MIGRATION_DATABASE_URL"),
		authSecret:        envStr(getenv, "BETTER_AUTH_SECRET"),
		authURL:           authURL,
		realtimeSecret:    envStr(getenv, "REALTIME_TOKEN_SECRET"),
		deviceSecret:      envStr(getenv, "DEVICE_SECRET"),
		trustedProxies:    envStr(getenv, "TRUSTED_PROXIES"),
		dataMode:          dataMode,
		defaultDeviceMode: defaultMode,
		mikrotikHost:      envStr(getenv, "MIKROTIK_REST_HOST"),
		mikrotikPort:      envPort(getenv, "MIKROTIK_REST_PORT", 443),
		mikrotikUser:      envStr(getenv, "MIKROTIK_REST_USER"),
		mikrotikPassword: envStr(getenv,
			"MIKROTIK_REST_PASSWORD"),
		mikrotikMode: envDeviceMode(getenv, "MIKROTIK_MODE",
			defaultMode),
		oltHost:     envStr(getenv, "OLT_HSGQ_HOST"),
		oltPort:     envPort(getenv, "OLT_HSGQ_PORT", 80),
		oltUser:     envStr(getenv, "OLT_HSGQ_USER"),
		oltPassword: envStr(getenv, "OLT_HSGQ_PASSWORD"),
		oltMode:     envDeviceMode(getenv, "OLT_MODE", defaultMode),
		genieURL:    envStr(getenv, "GENIEACS_NBI_URL"),
		genieUser:   envStr(getenv, "GENIEACS_NBI_USER"),
		geniePass:   envStr(getenv, "GENIEACS_NBI_PASSWORD"),
		genieTimeoutMs: envPositiveInt(getenv,
			"GENIEACS_TIMEOUT_MS", 5000),
		genieMode: envDeviceMode(getenv, "GENIEACS_MODE",
			defaultMode),
		billingURL:      envStr(getenv, "BILLING_URL"),
		billingPortal:   envStr(getenv, "BILLING_PORTAL_URL"),
		billingUsername: envStr(getenv, "BILLING_USERNAME"),
		billingPassword: envStr(getenv, "BILLING_PASSWORD"),
		billingMode: envDeviceMode(getenv, "BILLING_MODE",
			defaultMode),
		backendURL: backendURL,
	}
}

var connStringFallback = regexp.MustCompile(
	`://([^:/@\s]*):[^@\s]*@`)

// redactConnectionString meniru redactConnectionString
// legacy: URL sah -> password ***, user/host/db tampil;
// tak terparse -> regex. Normalisasi URL JS di luar
// password (host skema khusus huruf kecil, port bawaan
// dibuang) ditiru untuk skema khusus; sisanya apa adanya.
func redactConnectionString(v *string) *string {
	if v == nil {
		return nil
	}
	s := *v
	redacted, ok := redactParsedURL(s)
	if !ok {
		out := connStringFallback.ReplaceAllString(s,
			"://$1:***@")
		return &out
	}
	return &redacted
}

func redactParsedURL(s string) (string, bool) {
	colon := strings.Index(s, ":")
	if colon <= 0 {
		return "", false
	}
	scheme := s[:colon]
	for i, r := range scheme {
		isAlpha := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z')
		isRest := isAlpha || (r >= '0' && r <= '9') ||
			r == '+' || r == '-' || r == '.'
		if (i == 0 && !isAlpha) || (i > 0 && !isRest) {
			return "", false
		}
	}
	rest := s[colon+1:]
	if strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	if !strings.HasPrefix(rest, "//") {
		// URL opaque sah (foo:bar): tanpa password.
		return s, true
	}
	authority := rest[2:]
	end := len(authority)
	for i := 0; i < len(authority); i++ {
		if authority[i] == '/' || authority[i] == '?' ||
			authority[i] == '#' {
			end = i
			break
		}
	}
	auth, tail := authority[:end], authority[end:]
	userinfo, hostport := "", auth
	hasUserinfo := false
	if at := strings.LastIndex(auth, "@"); at >= 0 {
		userinfo, hostport, hasUserinfo = auth[:at], auth[at+1:], true
	}
	// Validasi port: JS URL melempar port > 65535 / bukan digit.
	host := hostport
	if strings.HasPrefix(hostport, "[") {
		close := strings.Index(hostport, "]")
		if close < 0 {
			return "", false
		}
		host = hostport[:close+1]
		if rest := hostport[close+1:]; rest != "" {
			if !strings.HasPrefix(rest, ":") ||
				!validURLPort(rest[1:]) {
				return "", false
			}
		}
	} else if idx := strings.LastIndex(hostport, ":"); idx >= 0 {
		host = hostport[:idx]
		if !validURLPort(hostport[idx+1:]) {
			return "", false
		}
	}
	if host == "" && isSpecialScheme(scheme) {
		return "", false
	}
	// Normalisasi skema khusus persis JS URL.
	if isSpecialScheme(scheme) {
		scheme = strings.ToLower(scheme)
		hostport = normalizeSpecialHostport(scheme, hostport)
	}
	out := scheme + "://"
	if hasUserinfo {
		if pw := strings.Index(userinfo, ":"); pw >= 0 {
			if pw+1 < len(userinfo) {
				userinfo = userinfo[:pw+1] + "***"
			}
			// Password kosong: JS url.password "" tidak
			// diganti (if (url.password)).
		}
		out += userinfo + "@"
	}
	return out + hostport + tail, true
}

func validURLPort(p string) bool {
	if p == "" {
		return true
	}
	if !digitsOnly.MatchString(p) {
		return false
	}
	n, err := strconv.ParseFloat(p, 64)
	return err == nil && n <= 65535
}

func isSpecialScheme(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "http", "https", "ws", "wss", "ftp", "file":
		return true
	}
	return false
}

func normalizeSpecialHostport(scheme, hostport string) string {
	host, port := hostport, ""
	if strings.HasPrefix(hostport, "[") {
		if close := strings.Index(hostport, "]"); close >= 0 {
			host = hostport[:close+1]
			port = strings.TrimPrefix(hostport[close+1:], ":")
		}
	} else if idx := strings.LastIndex(hostport, ":"); idx >= 0 {
		host, port = hostport[:idx], hostport[idx+1:]
	}
	host = strings.ToLower(host)
	defaults := map[string]string{
		"http": "80", "ws": "80", "https": "443",
		"wss": "443", "ftp": "21",
	}
	if port == "" || port == defaults[scheme] {
		return host
	}
	// Port dinormalisasi tanpa nol di depan.
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n)
	}
	return host + ":" + port
}

func maskSecret(v *string) any {
	if v == nil {
		return nil // kunci dihilangkan pemanggil
	}
	return "[REDACTED]"
}

func setOptStr(o *store.Obj, key string, v *string) {
	if v != nil {
		o.Set(key, *v)
	}
}

func setOptMasked(o *store.Obj, key string, v *string) {
	if v != nil {
		o.Set(key, maskSecret(v))
	}
}

func redactedConfigObj(c centralConfig) *store.Obj {
	database := store.NewObj()
	setOptStr(database, "url", redactConnectionString(c.databaseURL))
	setOptStr(database, "migrationUrl",
		redactConnectionString(c.migrationURL))
	auth := store.NewObj()
	setOptMasked(auth, "secret", c.authSecret)
	auth.Set("url", c.authURL)
	setOptMasked(auth, "realtimeTokenSecret", c.realtimeSecret)
	setOptMasked(auth, "deviceSecret", c.deviceSecret)
	setOptStr(auth, "trustedProxies", c.trustedProxies)
	modes := store.NewObj()
	modes.Set("dataMode", c.dataMode)
	modes.Set("defaultDeviceMode", c.defaultDeviceMode)

	mikrotik := store.NewObj()
	setOptStr(mikrotik, "host", c.mikrotikHost)
	mikrotik.Set("port", c.mikrotikPort)
	setOptStr(mikrotik, "user", c.mikrotikUser)
	setOptMasked(mikrotik, "password", c.mikrotikPassword)
	mikrotik.Set("mode", c.mikrotikMode)
	olt := store.NewObj()
	setOptStr(olt, "host", c.oltHost)
	olt.Set("port", c.oltPort)
	setOptStr(olt, "user", c.oltUser)
	setOptMasked(olt, "password", c.oltPassword)
	olt.Set("mode", c.oltMode)
	genie := store.NewObj()
	setOptStr(genie, "url", c.genieURL)
	setOptStr(genie, "user", c.genieUser)
	setOptMasked(genie, "password", c.geniePass)
	genie.Set("timeoutMs", c.genieTimeoutMs)
	genie.Set("mode", c.genieMode)
	billing := store.NewObj()
	setOptStr(billing, "url", c.billingURL)
	setOptStr(billing, "portalUrl", c.billingPortal)
	setOptStr(billing, "username", c.billingUsername)
	setOptMasked(billing, "password", c.billingPassword)
	billing.Set("mode", c.billingMode)
	devices := store.NewObj()
	devices.Set("mikrotik", mikrotik)
	devices.Set("olt", olt)
	devices.Set("genieacs", genie)
	devices.Set("billing", billing)

	config := store.NewObj()
	config.Set("database", database)
	config.Set("auth", auth)
	config.Set("modes", modes)
	config.Set("devices", devices)
	config.Set("backendUrl", c.backendURL)
	return config
}

func validateConfigObj(c centralConfig) *store.Obj {
	errors := []string{}
	missingKeys := []string{}
	missing := func(key, message string) {
		missingKeys = append(missingKeys, key)
		errors = append(errors, message)
	}
	if c.databaseURL == nil {
		missing("DATABASE_URL", "DATABASE_URL wajib diisi.")
	}
	if c.authSecret == nil {
		missing("BETTER_AUTH_SECRET",
			"BETTER_AUTH_SECRET wajib diisi.")
	} else if len(utf16.Encode([]rune(*c.authSecret))) < 32 {
		// .length JS = code unit UTF-16.
		errors = append(errors,
			"BETTER_AUTH_SECRET minimal 32 karakter.")
	}
	if c.dataMode == "live" {
		if c.mikrotikHost == nil {
			missing("MIKROTIK_REST_HOST",
				"Mode live: host router MikroTik wajib diisi.")
		}
		if c.mikrotikUser == nil {
			missing("MIKROTIK_REST_USER",
				"Mode live: user router MikroTik wajib diisi.")
		}
		if c.mikrotikPassword == nil {
			missing("MIKROTIK_REST_PASSWORD",
				"Mode live: password router MikroTik wajib diisi.")
		}
		if c.mikrotikMode == "simulator" {
			errors = append(errors,
				"Mode live aktif namun router MikroTik masih mode simulator")
		}
	}
	valid := len(errors) == 0
	o := store.NewObj()
	o.Set("valid", valid)
	o.Set("errors", errors)
	o.Set("missingKeys", missingKeys)
	o.Set("isGoLiveReady", valid && c.dataMode == "live")
	return o
}

func (api *exportReportsAPI) configStatus(
	w http.ResponseWriter, r *http.Request) {
	// Legacy memuat env dua kali terpisah per request.
	config := redactedConfigObj(loadCentralConfig(api.getenv))
	validation := validateConfigObj(loadCentralConfig(api.getenv))
	data := store.NewObj()
	data.Set("config", config)
	data.Set("validation", validation)
	body := store.NewObj()
	body.Set("success", true)
	body.Set("data", data)
	writeFase1JSON(w, http.StatusOK, body)
}
