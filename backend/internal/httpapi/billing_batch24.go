package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
	"noc-isp/backend/internal/wire"
)

// Batch 24 billing baca 9 GET Jalur A (lihat store
// billing_batch24.go untuk flag/Q lengkap): guard
// invoice-wa+settings billing:manage, 7 lain sesi-saja
// sebelum validasi, api-key read lolos 9/9 aktor pemilik
// key, audit nol 9/9 persis legacy (Q5). Proxy baca
// 15 dtk (ctx Go 12), runsnet-live 780 dtk (ctx 770:
// login rfetch legacy teoretis 2x3x120 dtk + jeda +
// detail 2x10 dtk), 502 eksplisit tanpa fallback/retry
// di proxy; fallback demo/mock/source #1/#2 hidup di
// handler ini persis legacy (Q3). Error runsnet legacy
// pesan mentah + log objek penuh TIDAK ditiru: bentuk
// {ok:false,error} sama, pesan generik aman kecuali
// pesan domain aman persis (custId invalid, config/
// login RunsNet tanpa URL/secret) — deviasi tercatat
// Q6. Log hanya templat path + kelas error, tanpa
// custId/key/nomor/username/query.

type Batch24Store interface {
	Overview24(ctx context.Context, nextRunAt time.Time) (wire.BillingOverview, error)
	History24(ctx context.Context, limit, offset int) ([]wire.BillingSyncRun, int, error)
	SyncState24(ctx context.Context, nowSec int64) (store.SyncState24, error)
	InvoiceWA24(ctx context.Context, now time.Time) (store.InvoiceWA24, error)
	ListMismatches24() []store.MismatchRecord24
	GetMismatch24(key string) *store.MismatchRecord24
	RunsnetOverview24(ctx context.Context, periode string) (store.RunsnetOverview24, error)
	RunsnetCustomers24(ctx context.Context, limit, offset int, status string) ([]store.RunsnetCustomer24, error)
	RunsnetInvoices24(ctx context.Context, limit, offset int, periode, status string) ([]store.RunsnetInvoice24, error)
	RunsnetPayments24(ctx context.Context, limit, offset int, periode string) ([]store.RunsnetPayment24, error)
	RunsnetDelinquent24(ctx context.Context, periode string) ([]store.Delinquent24, error)
	RunsnetDetail24(ctx context.Context, custID string) (store.RunsnetDetail24, error)
	RunsnetLive24(ctx context.Context, custID string) (*store.RunsnetLive24, error)
	RunsnetLogs24(ctx context.Context) ([]store.SyncLog24, error)
	RunsnetSettings24(ctx context.Context) (store.RunsnetSettings24, error)
}

type batch24API struct {
	store   Batch24Store
	billing BillingSource
	nextRun func(now time.Time) time.Time
	logger  *slog.Logger
	now     func() time.Time
	env     func(string) string
}

func registerBatch24(mux *http.ServeMux, opts Options, batch25Registered bool) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch24API{
		store: opts.Batch24, billing: opts.Billing,
		nextRun: opts.BillingNextRun,
		logger:  batch2Logger(opts), now: batch2Now(opts),
		env: env,
	}
	guard := opts.Guard
	session := guard.RequireSession()
	billingManage := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	routes := []struct {
		path    string
		handler http.Handler
		allow25 string
	}{
		{"/api/billing", session(http.HandlerFunc(api.overview)), ""},
		{"/api/billing/history", session(http.HandlerFunc(api.history)), ""},
		{"/api/billing/sync", session(http.HandlerFunc(api.syncState)), "POST"},
		{"/api/billing/mismatches", session(http.HandlerFunc(api.mismatches)), "POST, PATCH, PUT"},
		{"/api/billing/mismatches/{key}", session(http.HandlerFunc(api.mismatch)), "PATCH, PUT, DELETE"},
		{"/api/billing/runsnet", session(http.HandlerFunc(api.runsnet)), ""},
		{"/api/billing/runsnet/logs", session(http.HandlerFunc(api.runsnetLogs)), ""},
		{"/api/billing/runsnet/settings", billingManage(http.HandlerFunc(api.runsnetSettings)), "PUT"},
	}
	// Union f279: GET /api/billing/invoice-wa sudah dimiliki
	// registerBillingWA (Antrean Kirim, bentuk {sent,pending,claims}
	// lebih baru dari bentuk Batch 24 {sent,pending}). Daftarkan
	// handler Batch 24 hanya bila BillingWA kosong (tes Batch 24),
	// agar tidak panic pola mux dobel dan perilaku live utuh.
	// Q: tegaskan flag GO_BILLING_WA vs GO_BILLING_INVOICE_WA.
	if opts.BillingWA == nil {
		routes = append(routes, struct {
			path    string
			handler http.Handler
			allow25 string
		}{"/api/billing/invoice-wa", billingManage(http.HandlerFunc(api.invoiceWA)), ""})
	}
	for _, rt := range routes {
		mux.Handle("GET "+rt.path, rt.handler)
		// Stub method lain eksplisit 405; Batch 25 ada =
		// Allow gabungan path campuran (mutasi terdaftar
		// registerBatch25, stub ini hanya method sisa).
		allow := "GET, HEAD"
		if batch25Registered && rt.allow25 != "" {
			allow += ", " + rt.allow25
		}
		mux.Handle(rt.path, methodNotAllowed(allow))
	}
}

func (api *batch24API) logErr(template string, err error) {
	// Hanya kelas cause terdalam, tanpa teks error:
	// pesan DB/dekripsi/config tidak masuk log (P2-6).
	cause := err
	for {
		unwrapped := errors.Unwrap(cause)
		if unwrapped == nil {
			break
		}
		cause = unwrapped
	}
	api.logger.Error("batch24 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", cause))
}

func (api *batch24API) internal500(w http.ResponseWriter,
	template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx24(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// demo24 resolusi DASHBOARD_DATA legacy sama demo23.
func (api *batch24API) demo24() bool {
	mode := api.env("DASHBOARD_DATA")
	if mode == "" {
		mode = api.env("DATA_MODE")
	}
	switch mode {
	case "live", "nyata":
		return false
	case "demo", "dummy":
		return true
	}
	return fase1.JSTrim(api.env("DASHBOARD_DATA")) != "live"
}

func (api *batch24API) billingEnabled24() bool {
	return api.billing != nil && api.nextRun != nil
}

// formulaNext24 nextRunAt rumus legacy menit-5 jam UTC
// berikutnya (fallback DB #1 + #3; #1 live memakai
// jadwal scheduler asli Q7).
func formulaNext24(nowSec int64) time.Time {
	next := (nowSec/3600+1)*3600 + 300
	if nowSec < 0 {
		next = ((nowSec-3599)/3600+1)*3600 + 300
	}
	return time.Unix(next, 0).UTC()
}

// mockSync24 persis mockBillingSync: 24 slot per jam
// menit-5 UTC, selalu success durasi 4 dtk, result 0.
func mockSync24(nowSec int64) wire.BillingSyncState {
	latest := floorDiv24(nowSec-300, 3600)
	run := func(slot int64) wire.BillingSyncRun {
		started := slot*3600 + 300
		return wire.BillingSyncRun{
			ID:        fmt.Sprintf("billing-sync-%d", slot),
			StartedAt: started, FinishedAt: started + 4,
			Status: "success",
			Result: &wire.BillingSyncResult{},
			Error:  nil,
		}
	}
	current := run(latest)
	running := current.FinishedAt > nowSec
	lastFinished := latest
	var runningState *wire.BillingRunning
	if running {
		lastFinished = latest - 1
		runningState = &wire.BillingRunning{StartedAt: current.StartedAt}
	}
	runs := make([]wire.BillingSyncRun, 0, 24)
	for i := int64(0); i < 24; i++ {
		runs = append(runs, run(lastFinished-i))
	}
	return wire.BillingSyncState{
		IntervalSeconds: 3600,
		Running:         runningState,
		NextRunAt:       (latest+1)*3600 + 300,
		Runs:            runs,
	}
}

func floorDiv24(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

type syncWithSource24 struct {
	wire.BillingSyncState
	Source string `json:"source"`
}

type overviewResponse24 struct {
	Sync      syncWithSource24        `json:"sync"`
	Rows      []wire.BillingRow       `json:"rows"`
	Unmatched []wire.BillingUnmatched `json:"unmatched"`
	Source    string                  `json:"source"`
}

func overviewResp24(ov wire.BillingOverview, source string) overviewResponse24 {
	rows := ov.Rows
	if rows == nil {
		rows = []wire.BillingRow{}
	}
	unmatched := ov.Unmatched
	if unmatched == nil {
		unmatched = []wire.BillingUnmatched{}
	}
	sync := ov.Sync
	if sync.Runs == nil {
		sync.Runs = []wire.BillingSyncRun{}
	}
	return overviewResponse24{
		Sync:      syncWithSource24{sync, source},
		Rows:      rows,
		Unmatched: unmatched,
		Source:    source,
	}
}

// #1 GET /api/billing: live scheduler -> DB fallback
// (source live) -> mock (source mock), persis
// proxyBilling; demo tetap membaca DB lebih dulu (Q3).
// Reader Go ketat vs cast longgar fallback TS dicatat
// Q7 (data tak konsisten jatuh mock, bukan 200 longgar).
func (api *batch24API) overview(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	now := api.now()
	nowSec := now.Unix()
	if !api.demo24() && api.billingEnabled24() {
		if ov, err := api.billing.Overview(ctx, api.nextRun(now)); err == nil {
			writeFase1JSON(w, http.StatusOK, overviewResp24(ov, "live"))
			return
		} else {
			api.logErr("/api/billing", err)
		}
	}
	if ov, err := api.store.Overview24(ctx, formulaNext24(nowSec)); err == nil {
		writeFase1JSON(w, http.StatusOK, overviewResp24(ov, "live"))
		return
	} else {
		api.logErr("/api/billing", err)
	}
	writeFase1JSON(w, http.StatusOK, overviewResp24(wire.BillingOverview{
		Sync: mockSync24(nowSec), Rows: []wire.BillingRow{},
		Unmatched: []wire.BillingUnmatched{},
	}, "mock"))
}

var digits24 = regexp.MustCompile(`^\d+$`)

// intParam24 persis intParam history legacy: kosong =
// default, selain itu ^\d+$ dan dalam rentang.
func intParam24(raw string, present bool, fallback, min, max int) (int, bool) {
	if !present || raw == "" {
		return fallback, true
	}
	if !digits24.MatchString(raw) {
		return 0, false
	}
	trimmed := strings.TrimLeft(raw, "0")
	if trimmed == "" {
		trimmed = "0"
	}
	if len(trimmed) > 7 {
		return 0, false
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// #2 GET /api/billing/history: live -> mock langsung
// tanpa fallback DB (beda #1), total mock 24.
func (api *batch24API) history(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limitRaw, limitPresent := firstQuery24(q, "limit")
	offsetRaw, offsetPresent := firstQuery24(q, "offset")
	limit, okLimit := intParam24(limitRaw, limitPresent, 24, 1, 100)
	offset, okOffset := intParam24(offsetRaw, offsetPresent, 0, 0, 1_000_000)
	if !okLimit || !okOffset {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_REQUEST",
			"limit harus 1-100 dan offset bilangan bulat >= 0.")
		return
	}
	type historyResp struct {
		Data   []wire.BillingSyncRun `json:"data"`
		Total  int                   `json:"total"`
		Limit  int                   `json:"limit"`
		Offset int                   `json:"offset"`
		Source string                `json:"source"`
	}
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	if !api.demo24() && api.billingEnabled24() {
		if runs, total, err := api.billing.Runs(ctx, limit, offset); err == nil {
			if runs == nil {
				runs = []wire.BillingSyncRun{}
			}
			writeFase1JSON(w, http.StatusOK, historyResp{
				runs, total, limit, offset, "live"})
			return
		} else {
			api.logErr("/api/billing/history", err)
		}
	}
	mockRuns := mockSync24(api.now().Unix()).Runs
	data := []wire.BillingSyncRun{}
	if offset < len(mockRuns) {
		end := offset + limit
		if end > len(mockRuns) {
			end = len(mockRuns)
		}
		data = mockRuns[offset:end]
	}
	writeFase1JSON(w, http.StatusOK, historyResp{
		data, len(mockRuns), limit, offset, "mock"})
}

func firstQuery24(q url.Values, key string) (string, bool) {
	vals, ok := q[key]
	if !ok || len(vals) == 0 {
		return "", false
	}
	return vals[0], true
}

// #3 GET /api/billing/sync: DB langsung selalu live,
// error DB 500 generik (tidak ditelan mock).
func (api *batch24API) syncState(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	state, err := api.store.SyncState24(ctx, api.now().Unix())
	if err != nil {
		api.internal500(w, "/api/billing/sync", err)
		return
	}
	if state.Runs == nil {
		state.Runs = []store.SyncRunLoose24{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		store.SyncState24
		Source string `json:"source"`
	}{state, "live"})
}

// #4 GET /api/billing/invoice-wa: billing:manage, log +
// antrian baca saja (caption dibuang store), nol kirim.
func (api *batch24API) invoiceWA(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	data, err := api.store.InvoiceWA24(ctx, api.now())
	if err != nil {
		api.internal500(w, "/api/billing/invoice-wa", err)
		return
	}
	if data.Sent == nil {
		data.Sent = []store.InvoiceWASent24{}
	}
	if data.Pending == nil {
		data.Pending = []store.InvoiceWAPending24{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data store.InvoiceWA24 `json:"data"`
	}{data})
}

// #5 GET /api/billing/mismatches: Map proses Go (Q2).
func (api *batch24API) mismatches(w http.ResponseWriter, r *http.Request) {
	data := api.store.ListMismatches24()
	if data == nil {
		data = []store.MismatchRecord24{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool                     `json:"ok"`
		Data []store.MismatchRecord24 `json:"data"`
	}{true, data})
}

// #6 GET /api/billing/mismatches/{key}: decode kedua
// persis legacy (%252F -> kunci %2F sesudah proxy; di
// sini PathValue sudah decode pertama). Persen rusak:
// legacy URIError 500 sebelum guard, Go guard dulu
// lalu 500 generik (deviasi Q6). Tak dikenal = 200 null.
func (api *batch24API) mismatch(w http.ResponseWriter, r *http.Request) {
	key, err := url.PathUnescape(r.PathValue("key"))
	if err != nil {
		api.internal500(w, "/api/billing/mismatches/{key}", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool                    `json:"ok"`
		Data *store.MismatchRecord24 `json:"data"`
	}{true, api.store.GetMismatch24(key)})
}

func runsnetError24(w http.ResponseWriter, status int, msg string) {
	writeFase1JSON(w, status, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, msg})
}

func runsnetOK24(w http.ResponseWriter, data any) {
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data any  `json:"data"`
	}{true, data})
}

// limitOffset24 persis route runsnet: limit =
// min(Number(limit||100),5000) tanpa batas bawah,
// offset = max(Number(offset||0),0). Semantik Drizzle
// legacy terbukti korpus gerbang: limit NaN/negatif
// (termasuk desimal negatif/-Infinity) = tanpa limit
// 200 semua baris, offset NaN = 0; desimal positif/
// offset Infinity/terlalu besar diteruskan ke PG ->
// 500, di sini bentuk sama pesan generik aman (Q6).
func limitOffset24(q url.Values) (int, int, bool) {
	limitRaw, _ := firstQuery24(q, "limit")
	offsetRaw, _ := firstQuery24(q, "offset")
	parse := func(raw string, fallback float64) float64 {
		if raw == "" {
			return fallback
		}
		n, ok := jsNumber23(raw)
		if !ok {
			return math.NaN() // Number() JS = NaN
		}
		return n
	}
	limitF := math.Min(parse(limitRaw, 100), 5000)
	offsetF := math.Max(parse(offsetRaw, 0), 0)
	limit := math.MaxInt32 // tanpa limit persis legacy
	if !math.IsNaN(limitF) && limitF >= 0 {
		if limitF != math.Trunc(limitF) {
			return 0, 0, false
		}
		limit = int(limitF)
	}
	if math.IsNaN(offsetF) {
		offsetF = 0
	}
	if math.IsInf(offsetF, 0) || offsetF != math.Trunc(offsetF) ||
		offsetF > 9e18 {
		return 0, 0, false
	}
	return limit, int(offsetF), true
}

// #7 GET /api/billing/runsnet?tab=: 6 tab DB + 1 tab
// customer-live login keluar; tab tak dikenal = overview.
func (api *batch24API) runsnet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tab, _ := firstQuery24(q, "tab")
	if tab == "" {
		tab = "overview"
	}
	periode, _ := firstQuery24(q, "periode")
	status, _ := firstQuery24(q, "status")
	custID, _ := firstQuery24(q, "custId")
	fail := func(err error) {
		api.logErr("/api/billing/runsnet", err)
		runsnetError24(w, http.StatusInternalServerError,
			"Something went wrong. Try again.")
	}
	switch tab {
	case "customers", "invoices", "payments":
		limit, offset, ok := limitOffset24(q)
		if !ok {
			fail(errors.New("limit/offset runsnet tidak sah"))
			return
		}
		ctx, cancel := ctx24(r, 12*time.Second)
		defer cancel()
		switch tab {
		case "customers":
			data, err := api.store.RunsnetCustomers24(ctx, limit, offset, status)
			if err != nil {
				fail(err)
				return
			}
			if data == nil {
				data = []store.RunsnetCustomer24{}
			}
			runsnetOK24(w, data)
		case "invoices":
			data, err := api.store.RunsnetInvoices24(ctx, limit, offset, periode, status)
			if err != nil {
				fail(err)
				return
			}
			if data == nil {
				data = []store.RunsnetInvoice24{}
			}
			runsnetOK24(w, data)
		case "payments":
			data, err := api.store.RunsnetPayments24(ctx, limit, offset, periode)
			if err != nil {
				fail(err)
				return
			}
			if data == nil {
				data = []store.RunsnetPayment24{}
			}
			runsnetOK24(w, data)
		}
	case "delinquent":
		ctx, cancel := ctx24(r, 12*time.Second)
		defer cancel()
		data, err := api.store.RunsnetDelinquent24(ctx, periode)
		if err != nil {
			fail(err)
			return
		}
		if data == nil {
			data = []store.Delinquent24{}
		}
		runsnetOK24(w, data)
	case "customer-detail":
		if custID == "" {
			runsnetError24(w, http.StatusBadRequest,
				"Parameter custId diperlukan")
			return
		}
		ctx, cancel := ctx24(r, 12*time.Second)
		defer cancel()
		data, err := api.store.RunsnetDetail24(ctx, custID)
		if err != nil {
			fail(err)
			return
		}
		if data.Invoices == nil {
			data.Invoices = []store.RunsnetInvoice24{}
		}
		if data.Payments == nil {
			data.Payments = []store.RunsnetPayment24{}
		}
		runsnetOK24(w, data)
	case "customer-live":
		if custID == "" {
			runsnetError24(w, http.StatusBadRequest,
				"Parameter custId diperlukan")
			return
		}
		ctx, cancel := ctx24(r, 770*time.Second)
		defer cancel()
		data, err := api.store.RunsnetLive24(ctx, custID)
		if err != nil {
			if errors.Is(err, store.ErrInvalidCustID24) {
				runsnetError24(w, http.StatusInternalServerError,
					"ID pelanggan tidak valid.")
				return
			}
			if errors.Is(err, store.ErrLiveUpstream24) {
				api.logErr("/api/billing/runsnet", err)
				// P2-6 allowlist persis: pesan DB/dekripsi
				// resolve tidak diteruskan apa adanya ke
				// pemanggil sesi-saja, sisanya generik
				// bentuk {ok:false,error} legacy.
				msg, ok := store.LiveSafeMessage24(err)
				if !ok {
					msg = "Something went wrong. Try again."
				}
				runsnetError24(w, http.StatusInternalServerError, msg)
				return
			}
			fail(err)
			return
		}
		runsnetOK24(w, data)
	default:
		ctx, cancel := ctx24(r, 12*time.Second)
		defer cancel()
		data, err := api.store.RunsnetOverview24(ctx, periode)
		if err != nil {
			fail(err)
			return
		}
		if data.AvailablePeriods == nil {
			data.AvailablePeriods = []string{}
		}
		runsnetOK24(w, data)
	}
}

// #8 GET /api/billing/runsnet/logs: 50 terbaru.
func (api *batch24API) runsnetLogs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	data, err := api.store.RunsnetLogs24(ctx)
	if err != nil {
		api.internal500(w, "/api/billing/runsnet/logs", err)
		return
	}
	if data == nil {
		data = []store.SyncLog24{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []store.SyncLog24 `json:"data"`
	}{data})
}

// #9 GET /api/billing/runsnet/settings: billing:manage,
// kata sandi tidak keluar (Q4 fallback tidak disalin).
func (api *batch24API) runsnetSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx24(r, 12*time.Second)
	defer cancel()
	data, err := api.store.RunsnetSettings24(ctx)
	if err != nil {
		api.internal500(w, "/api/billing/runsnet/settings", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data store.RunsnetSettings24 `json:"data"`
	}{data})
}
