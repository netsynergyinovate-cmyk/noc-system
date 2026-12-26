package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 23 alerts + tickets 9 endpoint Jalur A: GET+POST
// /api/alerts, POST /api/alerts/{id}/handle, POST
// /api/alerts/{id}/notify, GET+POST
// /api/alerts/{id}/ticket, POST
// /api/alerts/whatsapp/resend, GET+POST /api/tickets.
// Flag pecah 4 literal "1" bawaan mati app-saja, urutan
// nyala (sisa 138->129): GO_ALERTS_READ (GET daftar, 1,
// ->137), GO_ALERTS_TICKET (ticket dua permukaan, 4,
// ->133), GO_ALERTS_HANDLE (create+handle, 2, ->131),
// GO_ALERTS_NOTIFY (notify+resend WA, 2, ->129 terakhir).
// Go tidak membaca flag. Guard persis legacy: create+
// handle alert:handle, resend threshold:manage, 6 lain
// sesi-saja (Q1: notify broadcast + ubah tiket oleh peran
// user/api-key write siapa pun; api-key read baca daftar/
// tiket). Audit hanya handle alert_handle + ticket
// ticket_update di transaksi DB (rollback) dan resend
// whatsapp-logs-retried fail-open 2xx target tetap;
// create/notify/GET nol audit (Q2). WhatsApp persis
// legacy: broadcast semua penerima aktif paralel, log
// pending->sent/failed, simulasi sukses diam-diam bila
// WHATSAPP_API_KEY kosong/target uji 628000000000 (Q8),
// fonnte form target,message timeout 10 dtk, nol
// idempotensi/dedup/cooldown (Q3). Diagnosa otomatis
// in-process hanya POST alerts/{id}/ticket sukses
// (fire-and-forget, gagal diam; POST /api/tickets tidak,
// Q6). Demo mock legacy array kosong: demo+tabel kosong
// atau error DB demo = daftar kosong/tiket null (Q4).
// Cap body 16 KiB create+ticket proxy+Go (legacy tanpa
// cap Q5); handle/notify/resend body tidak dibaca legacy
// = dibuang proxy. Proxy read/ticket 15 dtk (ctx 12),
// handle/notify 30 dtk (ctx 27, menunggu WA). Log hanya
// templat path + kelas error, tanpa id/nomor/nama/isi.

const batch23BodyCap = 16 << 10

var (
	alertKinds23       = []string{"queue", "cpu", "port", "optical", "offline"}
	alertSeverities23  = []string{"info", "warning", "critical"}
	ticketStatuses23   = []string{"open", "in_progress", "resolved", "escalated"}
	ticketPriorities23 = []string{"low", "medium", "high", "critical"}
	alertUUIDRe23      = regexp.MustCompile(
		`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

type Batch23Store interface {
	ListAlerts23(ctx context.Context, q store.AlertListQuery23) (store.AlertListResult23, error)
	CountAlerts23(ctx context.Context) (int64, error)
	GetAlert23(ctx context.Context, id string) (*store.AlertRow23, error)
	CreateAlert23(ctx context.Context, in store.CreateAlert23) (*store.AlertRow23, error)
	HandleAlert23(ctx context.Context, id, operator, userID string, now time.Time) (*store.AlertRow23, store.HandleOutcome23, error)
	UpdateTicket23(ctx context.Context, id string, up store.UpdateTicket23, operator, userID string, now time.Time) (*store.AlertRow23, bool, error)
	OperatorName23(ctx context.Context, userID string, viaAPIKey bool) (string, error)
	RouterName23(ctx context.Context, routerID string) (*string, error)
	ListActiveRecipients23(ctx context.Context) ([]store.WARecipient23, error)
	InsertWALog23(ctx context.Context, recipientID *string, target, name, message string, alertKind *string) (string, error)
	UpdateWALog23(ctx context.Context, id string, ok bool, errMsg string, now time.Time) error
	ListFailedWALogs23(ctx context.Context, since time.Time, limit int) ([]store.WAFailedLog23, error)
	UpdateRetryWALog23(ctx context.Context, id string, ok bool, errMsg string, now time.Time) error
}

// WASendResult23 hasil satu kirim gateway (dispatchGateway
// legacy tidak pernah melempar).
type WASendResult23 struct {
	OK    bool
	Error string
}

type batch23API struct {
	store  Batch23Store
	diag   DiagnosticsService
	logger *slog.Logger
	now    func() time.Time
	env    func(string) string
	// sendWA pengirim gateway; kosong = fonnte nyata
	// (apiKey dari env WHATSAPP_API_KEY per permintaan).
	// Tes menyuntik mock: nol kirim asli.
	sendWA func(ctx context.Context, apiKey, target, message string) WASendResult23
}

func registerBatch23(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch23API{
		store: opts.Batch23, diag: opts.Diagnostics,
		logger: batch2Logger(opts), now: batch2Now(opts),
		env: env, sendWA: opts.Batch23WASender,
	}
	guard := opts.Guard
	session := guard.RequireSession()
	alertHandle := guard.RequirePermission(
		[]auth.Permission{auth.PermAlertHandle})
	thresholdManage := guard.RequirePermission(
		[]auth.Permission{auth.PermThresholdManage})
	auditResend := guard.WithAudit(AuditOptions{
		Action: "whatsapp-logs-retried",
		Target: "/api/alerts/whatsapp/resend"})
	// Literal whatsapp/resend menang wildcard {id}: stub
	// method eksplisit (methodless literal konflik).
	mux.Handle("POST /api/alerts/whatsapp/resend",
		thresholdManage(auditResend(
			http.HandlerFunc(api.resend))))
	for _, m := range []string{"GET", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/alerts/whatsapp/resend",
			methodNotAllowed("POST"))
	}
	mux.Handle("GET /api/alerts",
		session(http.HandlerFunc(api.list)))
	mux.Handle("POST /api/alerts",
		alertHandle(http.HandlerFunc(api.create)))
	mux.Handle("/api/alerts",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("POST /api/alerts/{id}/handle",
		alertHandle(http.HandlerFunc(api.handle)))
	mux.Handle("POST /api/alerts/{id}/notify",
		session(http.HandlerFunc(api.notify)))
	mux.Handle("GET /api/alerts/{id}/ticket",
		session(http.HandlerFunc(api.getTicketPath)))
	mux.Handle("POST /api/alerts/{id}/ticket",
		session(http.HandlerFunc(api.postTicketPath)))
	for _, m := range []string{"GET", "PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/alerts/{id}/handle",
			methodNotAllowed("POST"))
		mux.Handle(m+" /api/alerts/{id}/notify",
			methodNotAllowed("POST"))
	}
	for _, m := range []string{"PATCH", "PUT", "DELETE", "OPTIONS"} {
		mux.Handle(m+" /api/alerts/{id}/ticket",
			methodNotAllowed("GET, HEAD, POST"))
	}
	mux.Handle("GET /api/tickets",
		session(http.HandlerFunc(api.getTicketQuery)))
	mux.Handle("POST /api/tickets",
		session(http.HandlerFunc(api.postTicketBody)))
	mux.Handle("/api/tickets",
		methodNotAllowed("GET, HEAD, POST"))
}

func (api *batch23API) logErr(template string, err error) {
	api.logger.Error("batch23 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch23API) internal500(w http.ResponseWriter,
	template string, err error) {
	api.logErr(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx23(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// demo23 resolusi env.DASHBOARD_DATA legacy (env.ts):
// mode = DASHBOARD_DATA || DATA_MODE mentah; live/nyata =
// live, demo/dummy = demo, selain itu nilai ter-trim
// DASHBOARD_DATA (zod demo|live) atau bawaan demo.
func (api *batch23API) demo23() bool {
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

func inList23(v string, options []string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

func flatError23(w http.ResponseWriter, status int,
	code, message string) {
	writeFase1JSON(w, status, struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{code, message})
}

func validationError23(w http.ResponseWriter, details []string) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		Error   string   `json:"error"`
		Details []string `json:"details"`
	}{"validation_error", details})
}

// readJson23 readJson legacy (415/400 pesan Inggris persis
// api.ts) + cap 16 KiB pola batch (413 tercatat Q5).
func (api *batch23API) readJson23(w http.ResponseWriter,
	r *http.Request, template string) (any, bool) {
	ct := r.Header.Get("Content-Type")
	media := strings.ToLower(fase1.JSTrim(strings.Split(ct, ";")[0]))
	if media != "application/json" {
		writeFase1Error(w, 415, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, batch23BodyCap)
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

func bodyObj23(raw any) map[string]any {
	if obj, ok := raw.(map[string]any); ok {
		return obj
	}
	return map[string]any{}
}

func strField23(obj map[string]any, key string) *string {
	if s, ok := obj[key].(string); ok {
		return &s
	}
	return nil
}

// --- shaping AlertItem + ticket record ---

type alertItem23 struct {
	ID                       string   `json:"id"`
	Type                     string   `json:"type"`
	Severity                 string   `json:"severity"`
	Status                   string   `json:"status"`
	RouterID                 *string  `json:"routerId"`
	CustomerID               *string  `json:"customerId"`
	Title                    *string  `json:"title"`
	Message                  *string  `json:"message"`
	StartedAt                int64    `json:"startedAt"`
	DetectedAt               int64    `json:"detectedAt"`
	EndedAt                  *int64   `json:"endedAt"`
	TimeSource               string   `json:"timeSource"`
	TimeUncertaintySeconds   int64    `json:"timeUncertaintySeconds"`
	EndTimeSource            *string  `json:"endTimeSource"`
	EndTimeUncertaintySecond *int64   `json:"endTimeUncertaintySeconds"`
	HandledBy                *string  `json:"handledBy"`
	HandledAt                *int64   `json:"handledAt"`
	OpticalPowerDbm          *float64 `json:"opticalPowerDbm"`
	OfflineCause             *string  `json:"offlineCause"`
	OfflineEvidence          *string  `json:"offlineEvidence"`
	CPULoad                  *float64 `json:"cpuLoad"`
	QueueUpRatio             *float64 `json:"queueUpRatio"`
	QueueDownRatio           *float64 `json:"queueDownRatio"`
	ErrorsPerMinute          *float64 `json:"errorsPerMinute"`
	InterfaceName            *string  `json:"interfaceName"`
	Location                 struct {
		Name      string   `json:"name"`
		Address   *string  `json:"address"`
		OdpName   *string  `json:"odpName"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
	} `json:"location"`
	Ticket struct {
		Status             string  `json:"status"`
		Priority           string  `json:"priority"`
		Notes              *string `json:"notes"`
		ActionTaken        *string `json:"actionTaken"`
		DispatchTechnician bool    `json:"dispatchTechnician"`
		TechnicianName     *string `json:"technicianName"`
	} `json:"ticket"`
}

func floorSec23(t time.Time) int64 {
	return int64(math.Floor(float64(t.UnixMilli()) / 1000))
}

func floorSecPtr23(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := floorSec23(*t)
	return &v
}

func detailNum23(detail map[string]any, key string) *float64 {
	if v, ok := detail[key].(float64); ok &&
		!math.IsNaN(v) && !math.IsInf(v, 0) {
		return &v
	}
	return nil
}

func detailStr23(detail map[string]any, key string) *string {
	if v, ok := detail[key].(string); ok {
		return &v
	}
	return nil
}

func shapeAlert23(r *store.AlertRow23) alertItem23 {
	detail := r.DetailMap23()
	item := alertItem23{
		ID: r.ID, Type: r.Type, Severity: r.Severity,
		Status: r.Status, RouterID: r.RouterID,
		CustomerID: r.CustomerID, Title: r.Title,
		Message: r.Message, StartedAt: floorSec23(r.StartedAt),
		DetectedAt:               floorSec23(r.DetectedAt),
		EndedAt:                  floorSecPtr23(r.EndedAt),
		TimeSource:               r.TimeSource,
		TimeUncertaintySeconds:   r.TimeUncertaintySeconds,
		EndTimeSource:            r.EndTimeSource,
		EndTimeUncertaintySecond: r.EndTimeUncertaintySecond,
		HandledBy:                r.HandledBy,
		HandledAt:                floorSecPtr23(r.HandledAt),
		OpticalPowerDbm:          detailNum23(detail, "opticalPowerDbm"),
		OfflineCause:             detailStr23(detail, "offlineCause"),
		OfflineEvidence:          detailStr23(detail, "offlineEvidence"),
		CPULoad:                  detailNum23(detail, "cpuLoad"),
		QueueUpRatio:             detailNum23(detail, "upRatio"),
		QueueDownRatio:           detailNum23(detail, "downRatio"),
		ErrorsPerMinute:          detailNum23(detail, "errorsPerMinute"),
		InterfaceName:            detailStr23(detail, "interface"),
	}
	// location.name: locationName ?? locationOdp ??
	// locationAddress ?? bawaan (kosong dipertahankan).
	name := "Lokasi belum diketahui"
	for _, p := range []*string{r.LocationName, r.LocationOdp,
		r.LocationAddress} {
		if p != nil {
			name = *p
			break
		}
	}
	item.Location.Name = name
	item.Location.Address = r.LocationAddress
	item.Location.OdpName = r.LocationOdp
	item.Location.Latitude = r.Latitude
	item.Location.Longitude = r.Longitude
	item.Ticket.Status = r.TicketStatus
	item.Ticket.Priority = r.TicketPriority
	item.Ticket.Notes = r.TicketNotes
	item.Ticket.ActionTaken = r.ActionTaken
	item.Ticket.DispatchTechnician =
		r.DispatchTechnician != nil && *r.DispatchTechnician
	item.Ticket.TechnicianName = r.TechnicianName
	return item
}

type ticketRecord23 struct {
	ID                 string  `json:"id"`
	AlertID            string  `json:"alertId"`
	Status             string  `json:"status"`
	Priority           string  `json:"priority"`
	Operator           string  `json:"operator"`
	Notes              string  `json:"notes"`
	RespondedAt        string  `json:"respondedAt"`
	ActionTaken        *string `json:"actionTaken,omitempty"`
	DispatchTechnician bool    `json:"dispatchTechnician"`
	TechnicianName     *string `json:"technicianName,omitempty"`
}

func isoMs23(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func shapeTicket23(r *store.AlertRow23) ticketRecord23 {
	operator := "Operator"
	if r.HandledBy != nil && *r.HandledBy != "" {
		operator = *r.HandledBy
	}
	notes := ""
	if r.TicketNotes != nil {
		notes = *r.TicketNotes
	}
	responded := r.CreatedAt
	if r.UpdatedAt != nil {
		responded = *r.UpdatedAt
	}
	rec := ticketRecord23{
		ID: r.ID, AlertID: r.ID, Status: r.TicketStatus,
		Priority: r.TicketPriority, Operator: operator,
		Notes: notes, RespondedAt: isoMs23(responded),
		DispatchTechnician: r.DispatchTechnician != nil &&
			*r.DispatchTechnician,
	}
	if r.ActionTaken != nil && *r.ActionTaken != "" {
		rec.ActionTaken = r.ActionTaken
	}
	if r.TechnicianName != nil && *r.TechnicianName != "" {
		rec.TechnicianName = r.TechnicianName
	}
	return rec
}

// --- WhatsApp mesin bersama (mock-able) ---

const waTestTarget23 = "628000000000"

// dispatchWA23 dispatchGateway fonnte legacy: POST form
// target,message ke api.fonnte.com/send, Authorization =
// api key, timeout 10 dtk, redirect error, non-2xx gagal.
// Tidak pernah melempar; pesan error fetch JS tidak
// terport persis (kelas sama, tercatat Q8).
func dispatchWA23(ctx context.Context, apiKey, target,
	message string) WASendResult23 {
	form := url.Values{"target": {target}, "message": {message}}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx,
		http.MethodPost, "https://api.fonnte.com/send",
		strings.NewReader(form.Encode()))
	if err != nil {
		return WASendResult23{Error: "Gateway tidak terjangkau."}
	}
	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Content-Type",
		"application/x-www-form-urlencoded")
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return WASendResult23{Error: "Gateway tidak terjangkau."}
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return WASendResult23{Error: fmt.Sprintf(
			"Gateway membalas HTTP %d.", res.StatusCode)}
	}
	return WASendResult23{OK: true}
}

// sendOneWA23 sendWhatsappMessage legacy: INSERT log
// pending, kirim/simulasi, UPDATE hasil. Error DB
// merambat (broadcast menghitungnya failed; gateway
// sukses + UPDATE gagal = log pending yatim Q8).
func (api *batch23API) sendOneWA23(ctx context.Context,
	recipientID *string, target, name, message string,
	alertKind *string) (bool, error) {
	logID, err := api.store.InsertWALog23(ctx, recipientID,
		target, name, message, alertKind)
	if err != nil {
		return false, err
	}
	apiKey := api.env("WHATSAPP_API_KEY")
	var result WASendResult23
	if apiKey == "" || target == waTestTarget23 {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
		}
		result = WASendResult23{OK: true}
	} else if api.sendWA != nil {
		result = api.sendWA(ctx, apiKey, target, message)
	} else {
		result = dispatchWA23(ctx, apiKey, target, message)
	}
	errMsg := result.Error
	if !result.OK && errMsg == "" {
		errMsg = "Gagal mengirim."
	}
	if err := api.store.UpdateWALog23(ctx, logID, result.OK,
		errMsg, api.now()); err != nil {
		return false, err
	}
	return result.OK, nil
}

// broadcastWA23 broadcastWhatsappMessage legacy: semua
// penerima aktif paralel allSettled, sent = fulfilled+ok.
func (api *batch23API) broadcastWA23(ctx context.Context,
	message string, alertKind *string) (int, int, error) {
	recipients, err := api.store.ListActiveRecipients23(ctx)
	if err != nil {
		return 0, 0, err
	}
	results := make([]bool, len(recipients))
	var wg sync.WaitGroup
	for i, r := range recipients {
		wg.Add(1)
		go func(i int, r store.WARecipient23) {
			defer wg.Done()
			id := r.ID
			ok, err := api.sendOneWA23(ctx, &id, r.Target,
				r.Name, message, alertKind)
			results[i] = err == nil && ok
		}(i, r)
	}
	wg.Wait()
	sent := 0
	for _, ok := range results {
		if ok {
			sent++
		}
	}
	return sent, len(recipients) - sent, nil
}

func severityLabel23(severity string) string {
	switch severity {
	case "critical":
		return "\U0001F6A8 KRITIS"
	case "warning":
		return "⚠️ PERINGATAN"
	case "info":
		return "ℹ️ INFO"
	}
	return severity
}

var waTemplateRe23 = regexp.MustCompile(`\{(\w+)\}`)

// alertWAMessage23 templat bawaan beku + substitusi satu
// lintasan renderWhatsappMessage legacy.
func (api *batch23API) alertWAMessage23(ctx context.Context,
	row *store.AlertRow23) (string, error) {
	router := "-"
	if row.RouterID != nil {
		name, err := api.store.RouterName23(ctx, *row.RouterID)
		if err != nil {
			return "", err
		}
		if name != nil && *name != "" {
			router = *name
		}
	}
	subject := "-"
	for _, p := range []*string{row.LocationName, row.Title,
		row.LocationOdp, row.LocationAddress} {
		if p != nil {
			subject = *p
			break
		}
	}
	message := "-"
	if row.Message != nil {
		message = *row.Message
	} else if row.Title != nil {
		message = *row.Title
	}
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		jakarta = time.FixedZone("WIB", 7*3600)
	}
	// toLocaleString id-ID: "20/12/2026, 14.33.33" + WIB.
	local := row.StartedAt.In(jakarta)
	timeText := fmt.Sprintf("%d/%d/%d, %02d.%02d.%02d WIB",
		local.Day(), int(local.Month()), local.Year(),
		local.Hour(), local.Minute(), local.Second())
	values := map[string]string{
		"severity": severityLabel23(row.Severity),
		"kind":     row.Type,
		"subject":  subject,
		"router":   router,
		"time":     timeText,
		"message":  message,
	}
	template := "🚨 *NOC ALERT [{severity}]*\nJenis: {kind}\n" +
		"Perangkat: {subject}\nRouter: {router}\n" +
		"Waktu: {time}\nKondisi: {message}"
	return waTemplateRe23.ReplaceAllStringFunc(template,
		func(match string) string {
			key := match[1 : len(match)-1]
			if v, ok := values[key]; ok {
				return v
			}
			return match
		}), nil
}

// notifyRowWA23 notifyAlertViaWhatsapp legacy.
func (api *batch23API) notifyRowWA23(ctx context.Context,
	row *store.AlertRow23) (int, int, error) {
	message, err := api.alertWAMessage23(ctx, row)
	if err != nil {
		return 0, 0, err
	}
	kind := row.Type
	return api.broadcastWA23(ctx, message, &kind)
}

func (api *batch23API) operator23(ctx context.Context,
	r *http.Request) (string, string, error) {
	actor, _ := ActorFromContext(r.Context())
	name, err := api.store.OperatorName23(ctx, actor.UserID,
		actor.IsAPIKey())
	return name, actor.UserID, err
}

// --- #2 GET /api/alerts ---

// jsNumber23 Number(raw) JS untuk intParam legacy:
// kosong sudah ditangani pemanggil; heksadesimal/biner/
// oktal, eksponen, spasi, +tanda lolos; Infinity/NaN
// gagal integer di pemanggil. Underscore + hex-float
// bertanda (0x1p4 lolos ParseFloat Go) = NaN di JS,
// ditolak (korpus gerbang Batch 23).
func jsNumber23(raw string) (float64, bool) {
	s := fase1.JSTrim(raw)
	if s == "" {
		return 0, true // Number("") = 0, tak terpakai
	}
	if strings.Contains(s, "_") {
		return 0, false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "+0x") ||
		strings.HasPrefix(lower, "-0x") {
		return 0, false
	}
	for _, p := range []struct {
		prefix string
		base   int
	}{{"0x", 16}, {"0b", 2}, {"0o", 8}} {
		if strings.HasPrefix(lower, p.prefix) {
			n, err := strconv.ParseInt(s[2:], p.base, 64)
			if err != nil {
				return 0, false
			}
			return float64(n), true
		}
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (api *batch23API) list(w http.ResponseWriter, r *http.Request) {
	// URLSearchParams.get = kemunculan pertama.
	first := map[string]string{}
	for _, p := range parseRawQuery(r.URL.RawQuery) {
		if _, ok := first[p.key]; !ok {
			first[p.key] = p.value
		}
	}
	invalid := func(name string) {
		writeFase1Error(w, 400, "INVALID_QUERY",
			"Parameter "+name+" tidak valid.")
	}
	status := first["status"]
	if status == "" {
		status = "all"
	}
	if !inList23(status, []string{"active", "resolved", "all"}) {
		invalid("status")
		return
	}
	q := store.AlertListQuery23{Status: status, Limit: 50}
	if v := first["type"]; v != "" {
		if !inList23(v, alertKinds23) {
			invalid("type")
			return
		}
		q.Type = v
	}
	if v := first["exclude"]; v != "" {
		if !inList23(v, alertKinds23) {
			invalid("exclude")
			return
		}
		q.Exclude = v
	}
	if v := first["severity"]; v != "" {
		if !inList23(v, alertSeverities23) {
			invalid("severity")
			return
		}
		q.Severity = v
	}
	intParam := func(name string, min, max float64) (*int64, bool) {
		raw, ok := first[name]
		if !ok || raw == "" {
			return nil, true
		}
		n, okNum := jsNumber23(raw)
		if !okNum || n != math.Trunc(n) ||
			math.IsInf(n, 0) || n < min || n > max {
			invalid(name)
			return nil, false
		}
		v := int64(n)
		return &v, true
	}
	var ok bool
	if q.FromSec, ok = intParam("from", 0,
		9007199254740991); !ok {
		return
	}
	if q.ToSec, ok = intParam("to", 0, 9007199254740991); !ok {
		return
	}
	if limit, ok := intParam("limit", 1, 200); !ok {
		return
	} else if limit != nil {
		q.Limit = int(*limit)
	}
	if offset, ok := intParam("offset", 0,
		9007199254740991); !ok {
		return
	} else if offset != nil {
		q.Offset = *offset
	}
	ctx, cancel := ctx23(r, 12*time.Second)
	defer cancel()
	empty := func() {
		writeFase1JSON(w, http.StatusOK, struct {
			Data []alertItem23 `json:"data"`
			Meta struct {
				Total  int64  `json:"total"`
				Status string `json:"status"`
				Limit  int    `json:"limit"`
				Offset int64  `json:"offset"`
			} `json:"meta"`
		}{Data: []alertItem23{}, Meta: struct {
			Total  int64  `json:"total"`
			Status string `json:"status"`
			Limit  int    `json:"limit"`
			Offset int64  `json:"offset"`
		}{0, status, q.Limit, q.Offset}})
	}
	demo := api.demo23()
	if demo {
		n, err := api.store.CountAlerts23(ctx)
		if err != nil {
			// Demo error DB = mock (kosong) legacy.
			empty()
			return
		}
		if n == 0 {
			empty()
			return
		}
	}
	res, err := api.store.ListAlerts23(ctx, q)
	if err != nil {
		if demo {
			empty()
			return
		}
		api.internal500(w, "/api/alerts", err)
		return
	}
	items := make([]alertItem23, 0, len(res.Rows))
	for i := range res.Rows {
		items = append(items, shapeAlert23(&res.Rows[i]))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []alertItem23 `json:"data"`
		Meta struct {
			Total  int64  `json:"total"`
			Status string `json:"status"`
			Limit  int    `json:"limit"`
			Offset int64  `json:"offset"`
		} `json:"meta"`
	}{Data: items, Meta: struct {
		Total  int64  `json:"total"`
		Status string `json:"status"`
		Limit  int    `json:"limit"`
		Offset int64  `json:"offset"`
	}{res.Total, status, q.Limit, q.Offset}})
}

// --- #1 POST /api/alerts ---

func (api *batch23API) create(w http.ResponseWriter, r *http.Request) {
	raw, ok := api.readJson23(w, r, "/api/alerts")
	if !ok {
		return
	}
	obj := bodyObj23(raw)
	var details []string
	typeVal, _ := obj["type"].(string)
	if !inList23(typeVal, alertKinds23) {
		details = append(details, "type tidak valid.")
	}
	severityVal, _ := obj["severity"].(string)
	if !inList23(severityVal, alertSeverities23) {
		details = append(details, "severity tidak valid.")
	}
	title := ""
	if s := strField23(obj, "title"); s != nil {
		title = fase1.JSTrim(*s)
	}
	if title == "" {
		details = append(details, "title wajib diisi.")
	}
	message := ""
	if s := strField23(obj, "message"); s != nil {
		message = fase1.JSTrim(*s)
	}
	if message == "" {
		details = append(details, "message wajib diisi.")
	}
	routerID := strField23(obj, "routerId")
	if routerID != nil && *routerID != "" &&
		!alertUUIDRe23.MatchString(*routerID) {
		details = append(details, "routerId bukan UUID.")
	}
	customerID := strField23(obj, "customerId")
	if customerID != nil && *customerID != "" &&
		!alertUUIDRe23.MatchString(*customerID) {
		details = append(details, "customerId bukan UUID.")
	}
	if len(details) > 0 {
		validationError23(w, details)
		return
	}
	if routerID != nil && *routerID == "" {
		routerID = nil
	}
	if customerID != nil && *customerID == "" {
		customerID = nil
	}
	numField := func(key string) *float64 {
		if v, ok := obj[key].(float64); ok {
			return &v
		}
		return nil
	}
	ctx, cancel := ctx23(r, 27*time.Second)
	defer cancel()
	row, err := api.store.CreateAlert23(ctx, store.CreateAlert23{
		Type: typeVal, Severity: severityVal, Title: title,
		Message: message, RouterID: routerID,
		CustomerID:      customerID,
		LocationName:    strField23(obj, "locationName"),
		LocationAddress: strField23(obj, "locationAddress"),
		LocationOdp:     strField23(obj, "locationOdp"),
		Latitude:        numField("latitude"),
		Longitude:       numField("longitude"),
	})
	if err != nil {
		api.internal500(w, "/api/alerts", err)
		return
	}
	sent, failed := 0, 0
	if row.Severity == "critical" || row.Severity == "warning" {
		s, f, err := api.notifyRowWA23(ctx, row)
		if err != nil {
			// Alert tersimpan; gagal broadcast ditelan
			// legacy, notification tetap {0,0}.
			api.logErr("/api/alerts", err)
		} else {
			sent, failed = s, f
		}
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		OK           bool        `json:"ok"`
		Data         alertItem23 `json:"data"`
		Notification struct {
			Sent   int `json:"sent"`
			Failed int `json:"failed"`
		} `json:"notification"`
	}{true, shapeAlert23(row), struct {
		Sent   int `json:"sent"`
		Failed int `json:"failed"`
	}{sent, failed}})
}

// --- #3 POST /api/alerts/{id}/handle ---

func (api *batch23API) handle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !alertUUIDRe23.MatchString(id) {
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
		return
	}
	ctx, cancel := ctx23(r, 27*time.Second)
	defer cancel()
	operator, userID, err := api.operator23(ctx, r)
	if err != nil {
		api.internal500(w, "/api/alerts/{id}/handle", err)
		return
	}
	row, outcome, err := api.store.HandleAlert23(ctx, id,
		operator, userID, api.now())
	if err != nil {
		api.internal500(w, "/api/alerts/{id}/handle", err)
		return
	}
	switch outcome {
	case store.HandleNotFound23:
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
	case store.HandleNotActive23:
		flatError23(w, 409, "not_active",
			"Alert sudah tidak aktif.")
	default:
		writeFase1JSON(w, http.StatusOK, struct {
			Data alertItem23 `json:"data"`
		}{shapeAlert23(row)})
	}
}

// --- #4 POST /api/alerts/{id}/notify ---

func (api *batch23API) notify(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !alertUUIDRe23.MatchString(id) {
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
		return
	}
	ctx, cancel := ctx23(r, 27*time.Second)
	defer cancel()
	row, err := api.store.GetAlert23(ctx, id)
	if err != nil {
		api.internal500(w, "/api/alerts/{id}/notify", err)
		return
	}
	if row == nil {
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
		return
	}
	// Error query router/penerima merambat 500 legacy
	// (beda create yang menelan).
	sent, failed, err := api.notifyRowWA23(ctx, row)
	if err != nil {
		api.internal500(w, "/api/alerts/{id}/notify", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK     bool `json:"ok"`
		Sent   int  `json:"sent"`
		Failed int  `json:"failed"`
	}{true, sent, failed})
}

// --- #5/#8 GET ticket ---

func (api *batch23API) getTicket(w http.ResponseWriter,
	r *http.Request, id, notFoundMsg, template string) {
	ctx, cancel := ctx23(r, 12*time.Second)
	defer cancel()
	demo := api.demo23()
	if demo {
		n, err := api.store.CountAlerts23(ctx)
		if err != nil || n == 0 {
			// Mock kosong: tiket tiruan selalu null.
			flatError23(w, 404, "not_found", notFoundMsg)
			return
		}
	}
	if !alertUUIDRe23.MatchString(id) {
		flatError23(w, 404, "not_found", notFoundMsg)
		return
	}
	row, err := api.store.GetAlert23(ctx, id)
	if err != nil {
		if demo {
			flatError23(w, 404, "not_found", notFoundMsg)
			return
		}
		api.internal500(w, template, err)
		return
	}
	if row == nil {
		flatError23(w, 404, "not_found", notFoundMsg)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data ticketRecord23 `json:"data"`
	}{shapeTicket23(row)})
}

func (api *batch23API) getTicketPath(w http.ResponseWriter,
	r *http.Request) {
	api.getTicket(w, r, r.PathValue("id"),
		"Alert tidak ditemukan.", "/api/alerts/{id}/ticket")
}

func (api *batch23API) getTicketQuery(w http.ResponseWriter,
	r *http.Request) {
	alertID := ""
	for _, p := range parseRawQuery(r.URL.RawQuery) {
		if p.key == "alertId" {
			alertID = p.value
			break
		}
	}
	if alertID == "" {
		flatError23(w, 400, "missing_alert_id",
			"Parameter alertId diperlukan.")
		return
	}
	api.getTicket(w, r, alertID, "Tiket tidak ditemukan.",
		"/api/tickets")
}

// --- #6/#9 POST ticket ---

func jsLen23(s string) int {
	return len(utf16.Encode([]rune(s)))
}

// updateTicket23 updateAlertTicket legacy bersama dua
// permukaan. fireDiag hanya permukaan path (#6).
func (api *batch23API) updateTicket23(w http.ResponseWriter,
	r *http.Request, id string, obj map[string]any,
	fireDiag bool, template string) {
	ctx, cancel := ctx23(r, 12*time.Second)
	defer cancel()
	operator, userID, err := api.operator23(ctx, r)
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	// validateTicketActionInput: alertId/operator trim
	// non-kosong, notes string trim >=5 UTF-16,
	// dispatch===true mewajibkan technicianName trim >=2.
	// technicianName non-string saat dispatch = TypeError
	// legacy 500 (Q5 paritas, sebelum error lain? urutan
	// validator: alertId, operator, notes, lalu trim
	// technicianName melempar — error terkumpul hilang).
	var details []string
	if fase1.JSTrim(id) == "" {
		details = append(details, "ID alert wajib ada.")
	}
	if fase1.JSTrim(operator) == "" {
		details = append(details, "Operator wajib ada.")
	}
	notes := ""
	if s, ok := obj["notes"].(string); ok {
		notes = s
	}
	if jsLen23(fase1.JSTrim(notes)) < 5 {
		details = append(details,
			"Catatan wajib diisi, minimal 5 karakter.")
	}
	dispatch := obj["dispatchTechnician"] == true
	var technicianName *string
	if dispatch {
		rawTech, present := obj["technicianName"]
		if present && rawTech != nil {
			s, isStr := rawTech.(string)
			if !isStr {
				api.internal500(w, template,
					fmt.Errorf("technicianName bukan string"))
				return
			}
			trimmed := fase1.JSTrim(s)
			technicianName = &trimmed
			if jsLen23(trimmed) < 2 {
				details = append(details,
					"Nama teknisi wajib diisi, minimal 2 karakter.")
			}
		} else {
			details = append(details,
				"Nama teknisi wajib diisi, minimal 2 karakter.")
		}
	}
	statusVal, _ := obj["status"].(string)
	if !inList23(statusVal, ticketStatuses23) {
		details = append(details, "Status tiket tidak valid.")
	}
	priorityVal, _ := obj["priority"].(string)
	if !inList23(priorityVal, ticketPriorities23) {
		details = append(details, "Prioritas tiket tidak valid.")
	}
	if len(details) > 0 {
		validationError23(w, details)
		return
	}
	if !alertUUIDRe23.MatchString(id) {
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
		return
	}
	var actionTaken *string
	if s, ok := obj["actionTaken"].(string); ok &&
		fase1.JSTrim(s) != "" {
		trimmed := fase1.JSTrim(s)
		actionTaken = &trimmed
	}
	row, found, err := api.store.UpdateTicket23(ctx, id,
		store.UpdateTicket23{
			Status: statusVal, Priority: priorityVal,
			Notes: fase1.JSTrim(notes), ActionTaken: actionTaken,
			DispatchTechnician: dispatch,
			TechnicianName:     technicianName,
		}, operator, userID, api.now())
	if err != nil {
		api.internal500(w, template, err)
		return
	}
	if !found {
		flatError23(w, 404, "not_found", "Alert tidak ditemukan.")
		return
	}
	// Sesudah commit: broadcast dispatch, gagal ditelan.
	if dispatch {
		name := ""
		if technicianName != nil {
			name = *technicianName
		}
		kind := row.Type
		msg := fmt.Sprintf("📋 *PENUGASAN TEKNISI NOC*\n"+
			"Alert: %s (%s)\nTeknisi: %s\nCatatan: %s",
			row.Type, row.Severity, name, fase1.JSTrim(notes))
		if _, _, err := api.broadcastWA23(ctx, msg,
			&kind); err != nil {
			api.logErr(template, err)
		}
	}
	if fireDiag && api.diag != nil {
		// Fire-and-forget diagnosa otomatis Go existing;
		// gagal hanya log kelas, respons tetap 200.
		diag := api.diag
		logger := api.logger
		go func() {
			dctx, dcancel := context.WithTimeout(
				context.Background(), 30*time.Second)
			defer dcancel()
			if _, _, err := diag.StartAutoForAlert(dctx, id,
				"ticket"); err != nil {
				logger.Error("diagnosa tiket gagal",
					"path", "/api/alerts/{id}/ticket",
					"errorClass", fmt.Sprintf("%T", err))
			}
		}()
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool           `json:"ok"`
		Data ticketRecord23 `json:"data"`
	}{true, shapeTicket23(row)})
}

func (api *batch23API) postTicketPath(w http.ResponseWriter,
	r *http.Request) {
	raw, ok := api.readJson23(w, r, "/api/alerts/{id}/ticket")
	if !ok {
		return
	}
	api.updateTicket23(w, r, r.PathValue("id"), bodyObj23(raw),
		true, "/api/alerts/{id}/ticket")
}

func (api *batch23API) postTicketBody(w http.ResponseWriter,
	r *http.Request) {
	raw, ok := api.readJson23(w, r, "/api/tickets")
	if !ok {
		return
	}
	obj := bodyObj23(raw)
	alertID, _ := obj["alertId"].(string)
	if alertID == "" {
		validationError23(w, []string{"ID alert wajib diisi."})
		return
	}
	api.updateTicket23(w, r, alertID, obj, false, "/api/tickets")
}

// --- #7 POST /api/alerts/whatsapp/resend ---

func (api *batch23API) resend(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx23(r, 27*time.Second)
	defer cancel()
	rows, err := api.store.ListFailedWALogs23(ctx,
		api.now().Add(-time.Hour), 10)
	if err != nil {
		api.internal500(w, "/api/alerts/whatsapp/resend", err)
		return
	}
	apiKey := api.env("WHATSAPP_API_KEY")
	retried, succeeded, failed := 0, 0, 0
	// Berurutan persis retryRows legacy; simpan hasil
	// gagal merambat 500 (baris tetap failed, Q3/Q8).
	for _, row := range rows {
		var result WASendResult23
		if apiKey == "" || row.Target == waTestTarget23 {
			result = WASendResult23{OK: true}
		} else if api.sendWA != nil {
			result = api.sendWA(ctx, apiKey, row.Target, row.Msg)
		} else {
			result = dispatchWA23(ctx, apiKey, row.Target, row.Msg)
		}
		errMsg := result.Error
		if !result.OK && errMsg == "" {
			errMsg = "Gagal mengirim."
		}
		if err := api.store.UpdateRetryWALog23(ctx, row.ID,
			result.OK, errMsg, api.now()); err != nil {
			api.internal500(w, "/api/alerts/whatsapp/resend", err)
			return
		}
		retried++
		if result.OK {
			succeeded++
		} else {
			failed++
		}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data struct {
			Retried   int `json:"retried"`
			Succeeded int `json:"succeeded"`
			Failed    int `json:"failed"`
		} `json:"data"`
	}{true, struct {
		Retried   int `json:"retried"`
		Succeeded int `json:"succeeded"`
		Failed    int `json:"failed"`
	}{retried, succeeded, failed}})
}
