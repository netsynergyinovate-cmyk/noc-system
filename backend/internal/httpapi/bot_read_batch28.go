package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 28 bot baca/admin 14 GET Jalur A (flag/Q di
// store bot_read_batch28.go): guard sebelum validasi/
// DB, cpe:manage chats/image/notices/outbox/stats/
// phones/candidates/recipients/search/sessions,
// billing:manage reminder/receipts/report/settings
// persis legacy (jangan diseragamkan), api-key read
// boleh GET (method aman), 403 mendahului 422. Proxy
// Next sisipan GET saja 6 grup, mutasi file campuran
// tetap legacy, 502 tanpa fallback/retry. Cap nominal
// 16 KiB (GET body dibuang proxy), timeout proxy 15
// dtk (ctx Go 12), image 60 (ctx 55). Header akhir
// private,no-store semua termasuk PNG/CSV/error
// (writeFase1JSON + header eksplisit di bawah).
// Error #3 404 bentuk beda {error:"not_found"} persis.
// Audit nol 14/14. Log hanya templat path + kelas
// error, nol PII/query/code/token.

type Batch28Store interface {
	Chats28(ctx context.Context) ([]store.Chat28, error)
	Reminder28(ctx context.Context, code string) (*store.Reminder28, error)
	InvoiceImage28(ctx context.Context, code string) ([]byte, bool, error)
	Notices28(ctx context.Context) ([]store.Notice28, error)
	Outbox28(ctx context.Context) ([]store.Outbox28, error)
	OutboxStats28(ctx context.Context) (store.OutboxStats28, error)
	Phones28(ctx context.Context, code string) (*store.Phones28, error)
	Candidates28(ctx context.Context) ([]store.Candidate28, error)
	Receipts28(ctx context.Context, limit, offset int) ([]store.Receipt28, error)
	Recipients28(ctx context.Context, routerID, odp *string) ([]store.Recipient28, error)
	Report28(ctx context.Context, rangeName string) (store.Report28, error)
	ReportCSV28(ctx context.Context, rangeName string) (string, string, error)
	Search28(ctx context.Context, q string) (store.Search28, error)
	Sessions28(ctx context.Context) ([]store.PausedSession28, error)
	BotSettings28(ctx context.Context) (store.BotSettings28, error)
}

type batch28API struct {
	store  Batch28Store
	guard  *Guard
	logger *slog.Logger
}

func registerBatch28(mux *http.ServeMux, opts Options) {
	api := &batch28API{store: opts.Batch28,
		guard: opts.Guard, logger: batch2Logger(opts)}
	guard := opts.Guard
	billing := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	cpe := guard.RequirePermission(
		[]auth.Permission{auth.PermCPEManage})
	get := func(pattern string, mw func(http.Handler) http.Handler,
		fn http.HandlerFunc) {
		mux.Handle("GET "+pattern, mw(fn))
	}
	get("/api/bot/chats", cpe, api.chats)
	get("/api/bot/customers/{code}/reminder", billing, api.reminder)
	get("/api/bot/invoices/{code}/image", cpe, api.image)
	get("/api/bot/invoices/notices", cpe, api.notices)
	get("/api/bot/outbox", cpe, api.outbox)
	get("/api/bot/outbox/stats", cpe, api.outboxStats)
	get("/api/bot/phones", cpe, api.phones)
	get("/api/bot/phones/candidates", cpe, api.candidates)
	get("/api/bot/receipts", billing, api.receipts)
	get("/api/bot/recipients", cpe, api.recipients)
	get("/api/bot/report", billing, api.report)
	get("/api/bot/search", cpe, api.search)
	get("/api/bot/sessions", cpe, api.sessions)
	get("/api/bot/settings", billing, api.settings)
	// Stub 405 method lain persis permukaan Next file
	// campuran (mutasi legacy Batch 29 tidak di Go).
	mux.Handle("/api/bot/chats", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/customers/{code}/reminder",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/invoices/{code}/image",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/invoices/notices",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/bot/outbox",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/bot/outbox/stats",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/phones",
		methodNotAllowed("GET, HEAD, POST, DELETE"))
	mux.Handle("/api/bot/phones/candidates",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/receipts",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/bot/recipients",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/report", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/search", methodNotAllowed("GET, HEAD"))
	mux.Handle("/api/bot/sessions",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/bot/settings",
		methodNotAllowed("GET, HEAD, PUT"))
}

func (api *batch28API) internal50028(w http.ResponseWriter,
	template string, err error) {
	api.logger.Error("batch28 handler gagal", "path",
		template, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx28(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 12*time.Second)
}

func writeData28[T any](w http.ResponseWriter, data T) {
	writeFase1JSON(w, http.StatusOK, struct {
		Data T `json:"data"`
	}{data})
}

func (api *batch28API) chats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Chats28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/chats", err)
		return
	}
	if data == nil {
		data = []store.Chat28{}
	}
	writeData28(w, data)
}

var reminderCodeRe28 = regexp.MustCompile(`^[A-Za-z0-9._-]{1,60}$`)
var invoiceCodeRe28 = regexp.MustCompile(`^[A-Za-z0-9_-]{3,64}$`)

func (api *batch28API) reminder(w http.ResponseWriter, r *http.Request) {
	code := fase1.JSTrim(r.PathValue("code"))
	if !reminderCodeRe28.MatchString(code) {
		writeDetails25(w, []fieldIssue25{
			{"", "ID pelanggan tidak valid"}})
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Reminder28(ctx, code)
	if err != nil {
		api.internal50028(w,
			"/api/bot/customers/{code}/reminder", err)
		return
	}
	if data == nil {
		writeFase1Error(w, http.StatusNotFound, "NO_UNPAID",
			"Pelanggan ini tidak punya tagihan belum lunas.")
		return
	}
	if data.Phone == "" {
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"NO_PHONE",
			"Pelanggan ini belum punya nomor WhatsApp.")
		return
	}
	writeData28(w, data)
}

func (api *batch28API) image(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !invoiceCodeRe28.MatchString(code) {
		writeDetails25(w, []fieldIssue25{
			{"", "Kode invoice tidak valid"}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(),
		55*time.Second)
	defer cancel()
	pngBytes, found, err := api.store.InvoiceImage28(ctx, code)
	if err != nil {
		api.internal50028(w, "/api/bot/invoices/{code}/image", err)
		return
	}
	if !found {
		// Bentuk error beda persis legacy route.tsx.
		writeFase1JSON(w, http.StatusNotFound, struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}{"not_found", "Invoice tidak ditemukan."})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(pngBytes)
	}
}

func (api *batch28API) notices(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Notices28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/invoices/notices", err)
		return
	}
	if data == nil {
		data = []store.Notice28{}
	}
	writeData28(w, data)
}

func (api *batch28API) outbox(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Outbox28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/outbox", err)
		return
	}
	if data == nil {
		data = []store.Outbox28{}
	}
	writeData28(w, data)
}

func (api *batch28API) outboxStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.OutboxStats28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/outbox/stats", err)
		return
	}
	writeData28(w, data)
}

// queryFirst28 searchParams.get: nilai pertama,
// absen = nil.
func queryFirst28(r *http.Request, key string) *string {
	values, ok := r.URL.Query()[key]
	if !ok || len(values) == 0 {
		return nil
	}
	v := values[0]
	return &v
}

func (api *batch28API) phones(w http.ResponseWriter, r *http.Request) {
	raw := queryFirst28(r, "code")
	if raw == nil {
		writeDetails25(w, []fieldIssue25{{"code",
			"Invalid input: expected string, received null"}})
		return
	}
	code := fase1.JSTrim(*raw)
	if fase1.JSStringLength(code) < 2 {
		writeDetails25(w, []fieldIssue25{{"code",
			"Too small: expected string to have >=2 characters"}})
		return
	}
	if fase1.JSStringLength(code) > 64 {
		writeDetails25(w, []fieldIssue25{{"code",
			"Too big: expected string to have <=64 characters"}})
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Phones28(ctx, code)
	if err != nil {
		api.internal50028(w, "/api/bot/phones", err)
		return
	}
	if data == nil {
		writeFase1Error(w, http.StatusNotFound,
			"CUSTOMER_NOT_FOUND",
			"ID pelanggan "+code+" tidak ditemukan (atau ambigu).")
		return
	}
	writeData28(w, data)
}

func (api *batch28API) candidates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Candidates28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/phones/candidates", err)
		return
	}
	if data == nil {
		data = []store.Candidate28{}
	}
	writeData28(w, data)
}

// coerceInt28 z.coerce.number().int().min.max: Number()
// JS persis (abc NaN, "" 0, 0x10 16, 010 10, Infinity).
func coerceInt28(raw *string, def, minV, maxV float64) (int, *fieldIssue25) {
	if raw == nil {
		return int(def), nil
	}
	n := fase1.JSNumberString(*raw)
	if math.IsNaN(n) {
		return 0, &fieldIssue25{"",
			"Invalid input: expected number, received NaN"}
	}
	if math.IsInf(n, 0) {
		received := "Infinity"
		if n < 0 {
			received = "-Infinity"
		}
		return 0, &fieldIssue25{"",
			"Invalid input: expected number, received " + received}
	}
	if n != math.Trunc(n) {
		return 0, &fieldIssue25{"",
			"Invalid input: expected int, received number"}
	}
	if n < minV {
		return 0, &fieldIssue25{"", fmt.Sprintf(
			"Too small: expected number to be >=%s",
			jsNum26(minV))}
	}
	if n > maxV {
		return 0, &fieldIssue25{"", fmt.Sprintf(
			"Too big: expected number to be <=%s",
			jsNum26(maxV))}
	}
	return int(n), nil
}

func (api *batch28API) receipts(w http.ResponseWriter, r *http.Request) {
	// Route legacy parse limit dulu, lalu offset:
	// kegagalan pertama yang keluar.
	limit, issue := coerceInt28(queryFirst28(r, "limit"),
		10, 1, 50)
	if issue != nil {
		writeDetails25(w, []fieldIssue25{*issue})
		return
	}
	offset, issue := coerceInt28(queryFirst28(r, "offset"),
		0, 0, 100000)
	if issue != nil {
		writeDetails25(w, []fieldIssue25{*issue})
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Receipts28(ctx, limit, offset)
	if err != nil {
		api.internal50028(w, "/api/bot/receipts", err)
		return
	}
	if data == nil {
		data = []store.Receipt28{}
	}
	writeData28(w, data)
}

func (api *batch28API) recipients(w http.ResponseWriter, r *http.Request) {
	// Object.fromEntries(searchParams): kunci urutan
	// kemunculan pertama, nilai terakhir menang.
	values := map[string]string{}
	var keys []string
	// Query() kehilangan urutan; parse RawQuery manual.
	parsed, _ := url.ParseQuery(r.URL.RawQuery)
	seen := map[string]bool{}
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		if pair == "" {
			continue
		}
		k, _, _ := strings.Cut(pair, "=")
		decoded, err := url.QueryUnescape(
			strings.ReplaceAll(k, "+", " "))
		if err != nil {
			decoded = k
		}
		if !seen[decoded] {
			seen[decoded] = true
			keys = append(keys, decoded)
		}
	}
	for _, k := range keys {
		vals := parsed[k]
		if len(vals) > 0 {
			values[k] = vals[len(vals)-1]
		}
	}
	routerID, hasRouter := values["routerId"]
	odp, hasODP := values["odp"]
	if hasRouter == hasODP {
		writeDetails25(w, []fieldIssue25{{"", "Invalid input"}})
		return
	}
	var issues []fieldIssue25
	var routerPtr, odpPtr *string
	if hasRouter {
		if !uuidRe26.MatchString(routerID) {
			issues = append(issues,
				fieldIssue25{"routerId", "Invalid UUID"})
		} else {
			routerPtr = &routerID
		}
	} else {
		trimmed := fase1.JSTrim(odp)
		if fase1.JSStringLength(trimmed) < 1 {
			issues = append(issues, fieldIssue25{"odp",
				"Too small: expected string to have >=1 characters"})
		} else if fase1.JSStringLength(trimmed) > 100 {
			issues = append(issues, fieldIssue25{"odp",
				"Too big: expected string to have <=100 characters"})
		} else {
			odpPtr = &trimmed
		}
	}
	var unknown []string
	for _, k := range keys {
		if k != "routerId" && k != "odp" {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		issues = append(issues, fieldIssue25{"",
			unrecognizedMsg25(unknown)})
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Recipients28(ctx, routerPtr, odpPtr)
	if err != nil {
		api.internal50028(w, "/api/bot/recipients", err)
		return
	}
	if data == nil {
		data = []store.Recipient28{}
	}
	writeData28(w, data)
}

func (api *batch28API) report(w http.ResponseWriter, r *http.Request) {
	rangeName, format := "day", "json"
	var issues []fieldIssue25
	if raw := queryFirst28(r, "range"); raw != nil {
		if *raw == "day" || *raw == "week" {
			rangeName = *raw
		} else {
			issues = append(issues, fieldIssue25{"range",
				`Invalid option: expected one of "day"|"week"`})
		}
	}
	if raw := queryFirst28(r, "format"); raw != nil {
		if *raw == "json" || *raw == "csv" {
			format = *raw
		} else {
			issues = append(issues, fieldIssue25{"format",
				`Invalid option: expected one of "json"|"csv"`})
		}
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	if format == "json" {
		data, err := api.store.Report28(ctx, rangeName)
		if err != nil {
			api.internal50028(w, "/api/bot/report", err)
			return
		}
		writeData28(w, data)
		return
	}
	fileName, csv, err := api.store.ReportCSV28(ctx, rangeName)
	if err != nil {
		api.internal50028(w, "/api/bot/report", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		`attachment; filename="`+fileName+`"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(csv))
	}
}

func (api *batch28API) search(w http.ResponseWriter, r *http.Request) {
	raw := ""
	if v := queryFirst28(r, "q"); v != nil {
		raw = *v
	}
	q := fase1.JSTrim(raw)
	if fase1.JSStringLength(q) < 2 {
		writeDetails25(w, []fieldIssue25{{"q", "Minimal 2 huruf"}})
		return
	}
	if fase1.JSStringLength(q) > 60 {
		writeDetails25(w, []fieldIssue25{{"q",
			"Too big: expected string to have <=60 characters"}})
		return
	}
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Search28(ctx, q)
	if err != nil {
		api.internal50028(w, "/api/bot/search", err)
		return
	}
	writeData28(w, data)
}

func (api *batch28API) sessions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.Sessions28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/sessions", err)
		return
	}
	if data == nil {
		data = []store.PausedSession28{}
	}
	writeData28(w, data)
}

func (api *batch28API) settings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx28(r)
	defer cancel()
	data, err := api.store.BotSettings28(ctx)
	if err != nil {
		api.internal50028(w, "/api/bot/settings", err)
		return
	}
	writeData28(w, data)
}
