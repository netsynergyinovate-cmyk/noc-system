package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 4 alignment 3 endpoint Jalur A. Permission apa adanya (Q2:
// POST semua sesi). Audit service legacy persis di store, tanpa
// WithAudit tambahan (Q3). Overview/jobs mock statis legacy dipindah
// apa adanya (Q6, bukan data hidup).

const alignmentBodyCap = 16 << 10

type AlignmentStore interface {
	ActorName(ctx context.Context, userID string) string
	RecentRuns(ctx context.Context) ([]store.AlignmentRunRow, error)
	RunAlignment(ctx context.Context, actor string, steps []any) store.AlignmentReport
}

type alignmentAPI struct {
	store  AlignmentStore
	logger *slog.Logger
	now    func() time.Time
}

func registerAlignment(mux *http.ServeMux, opts Options) {
	api := &alignmentAPI{store: opts.Alignment,
		logger: batch2Logger(opts), now: batch2Now(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/alignment", guard.RequireSession()(http.HandlerFunc(api.status)))
	mux.Handle("POST /api/alignment", guard.RequireSession()(http.HandlerFunc(api.run)))
	mux.Handle("GET /api/alignment/status", guard.RequireSession()(http.HandlerFunc(api.status)))
	mux.Handle("/api/alignment", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/alignment/status", methodNotAllowed("GET, HEAD"))
}

// Mock persis auto-alignment.ts (tanggal 2026-10-13).
type alignmentOverviewJSON struct {
	SchedulerStatus  string  `json:"schedulerStatus"`
	ActiveWorkers    int     `json:"activeWorkers"`
	TotalJobs        int     `json:"totalJobs"`
	EnabledJobs      int     `json:"enabledJobs"`
	HealthyJobs      int     `json:"healthyJobs"`
	FailingJobs      int     `json:"failingJobs"`
	LastGlobalTickAt *string `json:"lastGlobalTickAt"`
	BackoffMode      bool    `json:"backoffModeActive"`
}

type alignmentJobJSON struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	TargetService        string  `json:"targetService"`
	IntervalSeconds      int     `json:"intervalSeconds"`
	LastRunAt            *string `json:"lastRunAt"`
	NextRunAt            *string `json:"nextRunAt"`
	Status               string  `json:"status"`
	Enabled              bool    `json:"enabled"`
	ConsecutiveSuccesses int     `json:"consecutiveSuccesses"`
	ConsecutiveFailures  int     `json:"consecutiveFailures"`
	AverageLatencyMs     int     `json:"averageLatencyMs"`
	Description          string  `json:"description"`
}

func strPtr(s string) *string { return &s }

var mockAlignmentJobs = []alignmentJobJSON{
	{"align-mikrotik-telemetry", "Telemetri Router MikroTik",
		"Router REST API & Queue Monitor", 15,
		strPtr("2026-10-13T08:50:00.000Z"), strPtr("2026-10-13T08:50:15.000Z"),
		"healthy", true, 1420, 0, 42,
		"Penyelarasan utilisasi CPU, memory, trafik port, dan sesi PPPoE aktif"},
	{"align-olt-optical", "Daya Optik & Sinyal OLT",
		"OLT HSGQ SNMP / Telnet Poller", 30,
		strPtr("2026-10-13T08:49:50.000Z"), strPtr("2026-10-13T08:50:20.000Z"),
		"healthy", true, 710, 0, 85,
		"Penyelarasan status PON port, redaman Rx/Tx ONU, dan deteksi link loss"},
	{"align-billing-status", "Status Pembayaran Pelanggan",
		"Billing Scraper & API Reconciler", 3600,
		strPtr("2026-10-13T08:00:00.000Z"), strPtr("2026-10-13T09:00:00.000Z"),
		"healthy", true, 24, 0, 1420,
		"Penyelarasan otomatis status lunas/isolir tagihan bulanan pelanggan"},
	{"align-anomaly-detector", "Evaluasi Rule Anomali & Alert",
		"Go Rule Engine / Alert Correlation", 10,
		strPtr("2026-10-13T08:50:05.000Z"), strPtr("2026-10-13T08:50:15.000Z"),
		"healthy", true, 2130, 0, 18,
		"Evaluasi ambang batas CPU, antrean, port error, dan pemetaan akar masalah"},
	{"align-log-cleanup", "Rotasi & Pembersihan Log",
		"Database Retention Janitor", 86400,
		strPtr("2026-10-13T00:00:00.000Z"), strPtr("2026-10-14T00:00:00.000Z"),
		"healthy", true, 7, 0, 310,
		"Pembersihan berkala log telemetri dan audit yang melewati batas retensi 30 hari"},
}

type alignmentRunJSON struct {
	ID               string  `json:"id"`
	Module           string  `json:"module"`
	SyncType         string  `json:"sync_type"`
	Direction        string  `json:"direction"`
	Status           string  `json:"status"`
	RecordsProcessed int     `json:"records_processed"`
	RecordsInserted  int     `json:"records_inserted"`
	RecordsUpdated   int     `json:"records_updated"`
	RecordsSkipped   int     `json:"records_skipped"`
	Checksum         *string `json:"checksum"`
	DurationMs       *int    `json:"duration_ms"`
	Actor            *string `json:"actor"`
	SummaryMessage   *string `json:"summary_message"`
	ErrorMessage     *string `json:"error_message"`
	StartedAt        string  `json:"started_at"`
	CompletedAt      *string `json:"completed_at"`
	Metadata         *string `json:"metadata"`
}

func (api *alignmentAPI) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	runs, err := api.store.RecentRuns(ctx)
	if err != nil {
		runs = nil // galat DB ditelan, tetap 200 mock (paritas)
	}
	recent := make([]alignmentRunJSON, 0, len(runs))
	for _, run := range runs {
		recent = append(recent, alignmentRunJSON{
			run.ID, run.Module, run.SyncType, run.Direction, run.Status,
			run.RecordsProcessed, run.RecordsInserted, run.RecordsUpdated,
			run.RecordsSkipped, run.Checksum, run.DurationMs, run.Actor,
			run.SummaryMessage, run.ErrorMessage,
			fase1.FormatISOms(run.StartedAt), isoPtr(run.CompletedAt),
			run.Metadata})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Overview   alignmentOverviewJSON `json:"overview"`
			Jobs       []alignmentJobJSON    `json:"jobs"`
			RecentRuns []alignmentRunJSON    `json:"recentRuns"`
			CheckedAt  string                `json:"checkedAt"`
		} `json:"data"`
	}{Data: struct {
		Overview   alignmentOverviewJSON `json:"overview"`
		Jobs       []alignmentJobJSON    `json:"jobs"`
		RecentRuns []alignmentRunJSON    `json:"recentRuns"`
		CheckedAt  string                `json:"checkedAt"`
	}{
		Overview: alignmentOverviewJSON{
			"running", 4, 5, 5, 5, 0,
			strPtr("2026-10-13T08:50:05.000Z"), false},
		Jobs:       mockAlignmentJobs,
		RecentRuns: recent,
		CheckedAt:  fase1.FormatISOms(api.now()),
	}})
}

// parseAlignmentSteps meniru body janggal legacy:
//   - body kosong/JSON rusak -> {} -> steps bawaan (nil)
//   - body null -> TypeError -> 500 bersarang (ok=false, nullBody)
//   - body array/string/angka/bool -> .steps undefined -> bawaan
//   - steps absen -> bawaan; steps string -> iterasi per karakter
//     (code point; legacy UTF-16 code unit, beda hanya astral)
//   - steps array -> entri apa adanya; steps null/absen -> bawaan
//     (?? di service); steps angka/objek/bool -> for..of TypeError
//     legacy -> 500 bersarang
func parseAlignmentSteps(body []byte) (steps []any, nullBody bool, typeError bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, false, false
	}
	var parsed any
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&parsed); err != nil {
		return nil, false, false
	}
	// Trailing data = JSON rusak di request.json() -> {}.
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, false, false
	}
	if parsed == nil {
		return nil, true, false
	}
	obj, isObject := parsed.(map[string]any)
	if !isObject {
		return nil, false, false
	}
	rawSteps, present := obj["steps"]
	if !present || rawSteps == nil {
		// steps null -> ?? bawaan di service legacy.
		return nil, false, false
	}
	switch s := rawSteps.(type) {
	case []any:
		return s, false, false
	case string:
		out := []any{}
		for _, r := range s {
			out = append(out, string(r))
		}
		return out, false, false
	default:
		// null/angka/bool/objek: for..of TypeError di legacy.
		return nil, false, true
	}
}

type alignmentStepJSON struct {
	Step             any     `json:"step"`
	RecordsProcessed int     `json:"recordsProcessed"`
	RecordsUpdated   int     `json:"recordsUpdated"`
	RecordsInserted  int     `json:"recordsInserted"`
	Status           string  `json:"status"`
	DurationMs       int64   `json:"durationMs"`
	Error            *string `json:"error,omitempty"`
}

func (api *alignmentAPI) run(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	body, tooLarge, err := readCappedBody(r, alignmentBodyCap)
	if err != nil {
		api.logger.Error("alignment handler gagal", "path", "/api/alignment",
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
			"Something went wrong. Try again.")
		return
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			"Body permintaan terlalu besar.")
		return
	}
	steps, nullBody, typeError := parseAlignmentSteps(body)
	if nullBody || typeError {
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
			"Something went wrong. Try again.")
		return
	}
	// Handler ctx 25 detik (Q7); proxy alignment 30 detik.
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	actorName := api.store.ActorName(ctx, actor.UserID)
	report := api.store.RunAlignment(ctx, actorName, steps)

	stepJSON := make([]alignmentStepJSON, 0, len(report.Steps))
	for _, s := range report.Steps {
		stepJSON = append(stepJSON, alignmentStepJSON{
			s.Step, s.RecordsProcessed, s.RecordsUpdated,
			s.RecordsInserted, s.Status, s.DurationMs, s.Error})
	}
	status := http.StatusOK
	if !report.Success {
		status = http.StatusInternalServerError
	}
	writeFase1JSON(w, status, struct {
		Data struct {
			Success               bool                `json:"success"`
			TotalSteps            int                 `json:"totalSteps"`
			TotalRecordsProcessed int                 `json:"totalRecordsProcessed"`
			TotalRecordsUpdated   int                 `json:"totalRecordsUpdated"`
			TotalRecordsInserted  int                 `json:"totalRecordsInserted"`
			DurationMs            int64               `json:"durationMs"`
			Steps                 []alignmentStepJSON `json:"steps"`
			Actor                 string              `json:"actor"`
			ExecutedAt            string              `json:"executedAt"`
			ErrorMessage          *string             `json:"errorMessage,omitempty"`
		} `json:"data"`
	}{Data: struct {
		Success               bool                `json:"success"`
		TotalSteps            int                 `json:"totalSteps"`
		TotalRecordsProcessed int                 `json:"totalRecordsProcessed"`
		TotalRecordsUpdated   int                 `json:"totalRecordsUpdated"`
		TotalRecordsInserted  int                 `json:"totalRecordsInserted"`
		DurationMs            int64               `json:"durationMs"`
		Steps                 []alignmentStepJSON `json:"steps"`
		Actor                 string              `json:"actor"`
		ExecutedAt            string              `json:"executedAt"`
		ErrorMessage          *string             `json:"errorMessage,omitempty"`
	}{
		report.Success, report.TotalSteps, report.TotalRecordsProcessed,
		report.TotalRecordsUpdated, report.TotalRecordsInserted,
		report.DurationMs, stepJSON, report.Actor,
		fase1.FormatISOms(report.ExecutedAt), report.ErrorMessage,
	}})
}
