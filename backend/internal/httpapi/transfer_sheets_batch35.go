package httpapi

// Batch 35 transfer + sheets-agent 5 endpoint-
// method (sisa 39->34/370): GET/POST /api/transfer
// + GET/POST /api/transfer/run (satu handler dua
// alias path, sisipan proxy tepat satu titik di
// transfer/run/route.ts) + POST /api/sheets-agent
// SSE. Flag Next 3 grup app-saja literal "1":
// GO_TRANSFER_READ (GET x2) -> GO_TRANSFER_RUN
// (POST x2, simulasi kosong persis Q1) ->
// GO_SHEETS_AGENT terakhir (tanpa auth persis
// legacy Q2 blocker flag). Backend tidak membaca
// flag; rute selalu terdaftar pola batch
// sebelumnya (Q port 8090: rute sheets tanpa auth
// ikut terbuka di port backend, bukti port
// terbatas wajib sebelum merge/deploy/flag).
//
// Paritas: transfer guard system:manage tanpa
// session-only urutan api-key read -> Origin ->
// permission -> validator/config; validator POST
// asimetris (body rusak/kosong/content-type apa
// pun -> {} run bawaan env; JSON sah bukan objek/
// nilai salah 422 zod non-strict field asing
// diabaikan); sheets TANPA auth/origin/api-key
// (prompt string non-kosong, sisanya SSE 200
// event error), cap transfer 16 KiB + sheets
// 64 KiB deviasi tercatat Q8 (413 sebelum efek;
// proxy sebelum guard, Go sesudah guard transfer /
// sebelum validator sheets). Timeout proxy
// read 30 dtk, run/sheets 300 dtk; konteks run/
// sheets WithoutCancel BER-BATAS agar lock/log/
// audit dan tulisan sheet tidak dibatalkan
// tengah jalan karena proxy/klien putus (legacy
// sama Q5, 502 hasil-tak-diketahui, rekonsiliasi
// log/riwayat sheet, jangan POST ulang buta)
// tetapi tidak hidup tanpa batas (review M2/
// security A2): sheets 120 dtk setara
// maxDuration legacy, transfer 300 dtk setara
// timeout proxy-nya.
// Log hanya templat path + kelas error: URL/
// secret/PII/prompt/isi baris tidak masuk log.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

const (
	batch35TransferCap = 16 << 10
	batch35SheetsCap   = 64 << 10
	// Batas konteks run di atas WithoutCancel:
	// sheets setara maxDuration = 120 legacy,
	// transfer setara timeout proxy 300 dtk.
	batch35SheetsTimeout   = 120 * time.Second
	batch35TransferTimeout = 300 * time.Second
)

type Batch35Store interface {
	TransferConfig35() (store.TransferConfig35, error)
	RunTransfer35(ctx context.Context, opts store.TransferOpts35) (store.TransferReport35, error)
	ActorName35(ctx context.Context, userID, subject string, isSession bool) string
	SheetsAgent35(ctx context.Context, prompt string, emit func(store.Trace35)) (string, error)
}

type batch35API struct {
	store  Batch35Store
	logger *slog.Logger
}

func registerBatch35(mux *http.ServeMux, opts Options) {
	api := &batch35API{store: opts.Batch35, logger: batch2Logger(opts)}
	manage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermSystemManage})
	for _, path := range []string{"/api/transfer", "/api/transfer/run"} {
		mux.Handle("GET "+path, manage(http.HandlerFunc(api.transferGet)))
		mux.Handle("POST "+path, manage(http.HandlerFunc(api.transferPost)))
		mux.Handle(path, methodNotAllowed("GET, HEAD, POST"))
	}
	// Sheets-agent TANPA guard persis legacy (Q2).
	mux.Handle("POST /api/sheets-agent", http.HandlerFunc(api.sheetsPost))
	mux.Handle("/api/sheets-agent", methodNotAllowed("POST"))
}

func (api *batch35API) logErr(template string, err error) {
	api.logger.Error("batch35 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func write500_35(w http.ResponseWriter) {
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func data35(w http.ResponseWriter, status int, data any) {
	writeFase1JSON(w, status, struct {
		Data any `json:"data"`
	}{data})
}

func configIssues35(w http.ResponseWriter, err error) bool {
	var cfgErr *store.ConfigError35
	if !errors.As(err, &cfgErr) {
		return false
	}
	issues := make([]zodIssue33, len(cfgErr.Issues))
	for i, issue := range cfgErr.Issues {
		issues[i] = zodIssue33{issue.Field, issue.Message}
	}
	writeZod33(w, issues)
	return true
}

func (api *batch35API) transferGet(w http.ResponseWriter, r *http.Request) {
	cfg, err := api.store.TransferConfig35()
	if err != nil {
		if configIssues35(w, err) {
			return
		}
		api.logErr("/api/transfer", err)
		write500_35(w)
		return
	}
	tables := make([]any, len(store.TransferTables35))
	for i, t := range store.TransferTables35 {
		tables[i] = t
	}
	var target any
	if cfg.TargetMasked != nil {
		target = *cfg.TargetMasked
	}
	data35(w, http.StatusOK, store.NewObj().
		Set("configured", cfg.Configured).
		Set("source", cfg.SourceMasked).
		Set("target", target).
		Set("batchSize", cfg.BatchSize).
		Set("conflictStrategy", cfg.Strategy).
		Set("availableTables", tables))
}

// readBody35 membaca body ber-cap; ok=false = 413
// sudah ditulis. Baca gagal = body rusak legacy.
func readBody35(w http.ResponseWriter, r *http.Request, cap int, flat bool) ([]byte, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(cap)+1))
	if err != nil {
		return nil, true
	}
	if len(raw) > cap {
		if flat {
			writeFlat35(w, http.StatusRequestEntityTooLarge,
				"Body permintaan terlalu besar.")
		} else {
			writeGuardError(w, http.StatusRequestEntityTooLarge,
				"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		}
		return nil, false
	}
	return raw, true
}

// parseJSON35: request.json() legacy (content-type
// tidak diperiksa, BOM ditelan); gagal = ok false.
func parseJSON35(raw []byte) (any, bool) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(raw))
	val, err := decodeJSONValue(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return val, true
}

func enumIssue35(field string, options []string) zodIssue33 {
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = fmt.Sprintf("%q", o)
	}
	return zodIssue33{field, "Invalid option: expected one of " +
		strings.Join(quoted, "|")}
}

// validateTransfer35 zod non-strict {dryRun?,
// conflictStrategy?, tables?}: field asing
// diabaikan, urutan issue dryRun -> strategy ->
// tables (item per indeks).
func validateTransfer35(body any) (store.TransferOpts35, []zodIssue33) {
	var opts store.TransferOpts35
	obj, isObj := body.(*jObj)
	if !isObj {
		return opts, []zodIssue33{{"", fmt.Sprintf(
			"Invalid input: expected object, received %s",
			zodType33(body, true))}}
	}
	var issues []zodIssue33
	if val, present := obj.get("dryRun"); present {
		if b, ok := val.(bool); ok {
			opts.DryRun = &b
		} else {
			issues = append(issues, zodIssue33{"dryRun", fmt.Sprintf(
				"Invalid input: expected boolean, received %s",
				zodType33(val, true))})
		}
	}
	if val, present := obj.get("conflictStrategy"); present {
		if s, ok := val.(string); ok &&
			(s == "upsert" || s == "skip_existing" || s == "overwrite") {
			opts.Strategy = &s
		} else {
			issues = append(issues, enumIssue35("conflictStrategy",
				[]string{"upsert", "skip_existing", "overwrite"}))
		}
	}
	if val, present := obj.get("tables"); present {
		arr, ok := val.([]any)
		if !ok {
			issues = append(issues, zodIssue33{"tables", fmt.Sprintf(
				"Invalid input: expected array, received %s",
				zodType33(val, true))})
		} else {
			tables := make([]string, 0, len(arr))
			for i, item := range arr {
				s, ok := item.(string)
				valid := false
				if ok {
					for _, t := range store.TransferTables35 {
						if s == t {
							valid = true
							break
						}
					}
				}
				if !valid {
					issues = append(issues, enumIssue35(
						fmt.Sprintf("tables.%d", i), store.TransferTables35))
				} else {
					tables = append(tables, s)
				}
			}
			opts.Tables = tables
		}
	}
	return opts, issues
}

func reportObj35(rep store.TransferReport35) *store.Obj {
	items := make([]any, 0, len(rep.Tables))
	for _, item := range rep.Tables {
		obj := store.NewObj().
			Set("table", item.Table).
			Set("recordsRead", item.RecordsRead).
			Set("recordsWritten", item.RecordsWritten).
			Set("status", item.Status).
			Set("durationMs", item.DurationMs).
			Set("checksum", item.Checksum)
		if item.Error != nil {
			obj.Set("error", *item.Error)
		}
		items = append(items, obj)
	}
	obj := store.NewObj().
		Set("success", rep.Success).
		Set("dryRun", rep.DryRun).
		Set("conflictStrategy", rep.Strategy).
		Set("totalTables", rep.TotalTables).
		Set("totalRecordsProcessed", rep.TotalRecords).
		Set("durationMs", rep.DurationMs).
		Set("tables", items).
		Set("sourceMasked", rep.SourceMasked).
		Set("targetMasked", rep.TargetMasked).
		Set("actor", rep.Actor).
		Set("executedAt", rep.ExecutedAt).
		Set("rollbackExecuted", rep.Rollback)
	if rep.ErrorMessage != nil {
		obj.Set("errorMessage", *rep.ErrorMessage)
	}
	if rep.Remediation != nil {
		obj.Set("remediationHint", *rep.Remediation)
	}
	if rep.ErrorCategory != nil {
		obj.Set("errorCategory", *rep.ErrorCategory)
	}
	return obj
}

func (api *batch35API) transferPost(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody35(w, r, batch35TransferCap, false)
	if !ok {
		return
	}
	body, parsed := parseJSON35(raw)
	if !parsed {
		// Body kosong/rusak = {} bawaan env (run
		// nyata bila dry-run env mati).
		body = &jObj{vals: map[string]any{}}
	}
	opts, issues := validateTransfer35(body)
	if len(issues) > 0 {
		writeZod33(w, issues)
		return
	}
	actor, _ := ActorFromContext(r.Context())
	subject, _ := actor.Subject.(string)
	opts.Actor = api.store.ActorName35(r.Context(), actor.UserID,
		subject, !actor.IsAPIKey())
	// WithoutCancel ber-batas 300 dtk: lock/log/
	// audit selesai walau proxy/klien putus (502
	// hasil-tak-diketahui), run menggantung tidak
	// memegang advisory lock tanpa batas (A2).
	runCtx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()), batch35TransferTimeout)
	defer cancel()
	report, err := api.store.RunTransfer35(runCtx, opts)
	if err != nil {
		if configIssues35(w, err) {
			return
		}
		api.logErr("/api/transfer", err)
		write500_35(w)
		return
	}
	status := http.StatusOK
	if !report.Success {
		status = http.StatusBadRequest
	}
	data35(w, status, reportObj35(report))
}

// writeFlat35: bentuk error datar sheets legacy
// {error:"..."} tanpa Cache-Control wrapper.
func writeFlat35(w http.ResponseWriter, status int, message string) {
	body, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{message})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (api *batch35API) sheetsPost(w http.ResponseWriter, r *http.Request) {
	raw, ok := readBody35(w, r, batch35SheetsCap, true)
	if !ok {
		return
	}
	body, parsed := parseJSON35(raw)
	var prompt string
	if parsed {
		if obj, isObj := body.(*jObj); isObj {
			if val, present := obj.get("prompt"); present {
				if s, isStr := val.(string); isStr {
					prompt = s
				}
			}
		}
	}
	if prompt == "" {
		writeFlat35(w, http.StatusBadRequest,
			"Parameter 'prompt' wajib diisi (string).")
		return
	}
	flusher, canFlush := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if canFlush {
		flusher.Flush()
	}
	var mu sync.Mutex
	closed := false
	send := func(payload any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			closed = true
			return
		}
		if canFlush {
			flusher.Flush()
		}
	}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				mu.Lock()
				if !closed {
					if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
						closed = true
					} else if canFlush {
						flusher.Flush()
					}
				}
				mu.Unlock()
			}
		}
	}()
	defer close(done)
	// WithoutCancel ber-batas 120 dtk setara
	// maxDuration legacy: klien putus tidak
	// membatalkan agent/tulisan sheet yang sudah
	// jalan persis legacy (Q5), tetapi upstream
	// menggantung berakhir di batas ini dan
	// goroutine ping ikut berhenti (M2/A2).
	agentCtx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()), batch35SheetsTimeout)
	defer cancel()
	answer, err := api.store.SheetsAgent35(
		agentCtx, prompt,
		func(trace store.Trace35) {
			traceObj := store.NewObj().
				Set("timestamp", trace.Timestamp).
				Set("stepType", trace.StepType)
			if trace.ToolName != "" {
				traceObj.Set("toolName", trace.ToolName)
			}
			traceObj.Set("title", trace.Title)
			if trace.Detail != "" {
				traceObj.Set("detail", trace.Detail)
			}
			send(store.NewObj().Set("type", "trace").Set("trace", traceObj))
		})
	if err != nil {
		send(store.NewObj().Set("type", "error").Set("message", err.Error()))
		return
	}
	send(store.NewObj().Set("type", "done").Set("answer", answer))
}
