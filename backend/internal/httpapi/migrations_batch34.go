package httpapi

// Batch 34 migrations 7 endpoint-method (sisa
// 46->39/370): list/history/status GET sesi-saja,
// version GET + run/verify/version POST
// router:manage tanpa session-only (api-key
// read-write owner admin bisa menjalankan DDL,
// paritas lama Q2). Flag Next 6 grup app-saja
// literal "1" rekonsiliasi pola 5 vs explorer 4,
// paling aman per kelas risiko: GO_MIGRATIONS_
// STATUS (GET baca murni) -> GO_MIGRATIONS_READ
// (list+history GET-menulis pelacak kegagalan) ->
// GO_MIGRATIONS_VERSION_READ (version GET-menulis)
// -> GO_MIGRATIONS_VERIFY (runner dua kali) ->
// GO_MIGRATIONS_VERSION_APPLY (runner+retry+catat
// versi) -> GO_MIGRATIONS_RUN terakhir (runner+
// retry+timescale). Backend tidak membaca flag;
// rute selalu terdaftar pola batch sebelumnya
// (Q port 8090: run bisa dipanggil langsung dengan
// sesi/kunci sah sebelum flag, bukti port terbatas
// wajib sebelum merge/deploy).
//
// Paritas legacy persis: guard fondasi urutan
// api-key read 403 -> Origin 403 -> permission
// FORBIDDEN -> handler/validator; validator run
// asimetris (body rusak/kosong/salah content-type
// -> {} = run sungguhan non-dry; JSON sah bukan
// objek/null/field asing/non-boolean 422 zod
// strict), verify/version POST body tidak dibaca
// (discard-body proxy, handler nol baca), audit
// nol 7/7, shaping/error persis termasuk data
// karangan overview/item, cap run 16 KiB deviasi
// tercatat (413 sebelum guard DB/tulis di proxy;
// di Go sesudah guard, sebelum validator/run).
// Timeout proxy status/read/version-read 30 dtk,
// verify 120, version-apply/run 300; konteks
// runner POST WithoutCancel agar DDL tidak
// dibatalkan di tengah transaksi karena HTTP/
// proxy habis (502 hasil-tak-diketahui Q5, Go
// menyelesaikan run; rekonsiliasi GET status/
// history/version, jangan POST ulang buta).
// Log hanya templat path + kelas error: SQL/
// statement/secret/PII/body tidak masuk log.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

const batch34BodyCap = 16 << 10

type Batch34Store interface {
	RealData34(ctx context.Context) (store.RealData34, error)
	HistoryRaw34(ctx context.Context) ([]store.AppliedRow34, error)
	Status34(ctx context.Context) (store.Status34, error)
	LatestVersion34(ctx context.Context) (*string, error)
	VersionHistory34(ctx context.Context) ([]store.VersionRow34, error)
	RunWithRetry34(ctx context.Context, dryRun, timescale bool) (store.RunnerResult34, error)
	Verify34(ctx context.Context) (store.VerifyResult34, error)
	ApplyVersion34(ctx context.Context, current string) (store.UpgradeReport34, error)
}

type batch34API struct {
	store  Batch34Store
	env    func(string) string
	logger *slog.Logger
}

func registerBatch34(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch34API{store: opts.Batch34, env: env, logger: batch2Logger(opts)}
	session := opts.Guard.RequireSession()
	manage := opts.Guard.RequirePermission(
		[]auth.Permission{auth.PermRouterManage})
	mux.Handle("GET /api/migrations", session(http.HandlerFunc(api.list)))
	mux.Handle("/api/migrations", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/migrations/history", session(http.HandlerFunc(api.history)))
	mux.Handle("/api/migrations/history", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/migrations/status", session(http.HandlerFunc(api.status)))
	mux.Handle("/api/migrations/status", methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/migrations/version", manage(http.HandlerFunc(api.versionGet)))
	mux.Handle("POST /api/migrations/version", manage(http.HandlerFunc(api.versionPost)))
	mux.Handle("/api/migrations/version", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("POST /api/migrations/run", manage(http.HandlerFunc(api.run)))
	mux.Handle("/api/migrations/run", methodNotAllowed("POST"))
	mux.Handle("POST /api/migrations/verify", manage(http.HandlerFunc(api.verify)))
	mux.Handle("/api/migrations/verify", methodNotAllowed("POST"))
}

func (api *batch34API) logErr(template string, err error) {
	api.logger.Error("batch34 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", err))
}

func (api *batch34API) ctx25(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

// ctxRun34: runner DDL tidak dibatalkan konteks HTTP
// (proxy timeout 300 dtk = 502 hasil-tak-diketahui,
// run Go selesai di belakang; Q5).
func ctxRun34(r *http.Request) context.Context {
	return context.WithoutCancel(r.Context())
}

func write500_34(w http.ResponseWriter) {
	writeGuardError(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func data34(w http.ResponseWriter, data any) {
	writeFase1JSON(w, http.StatusOK, struct {
		Data any `json:"data"`
	}{data})
}

// --- shaping persis urutan kunci legacy ---

func failureObj34(f *store.Failure34) any {
	if f == nil {
		return nil
	}
	return store.NewObj().
		Set("tag", f.Tag).
		Set("name", f.Name).
		Set("error", f.Error).
		Set("failedStatement", strPtr34(f.FailedStatement)).
		Set("at", f.At).
		Set("remediationHint", strPtr34(f.RemediationHint))
}

func strPtr34(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func itemObj34(item store.Item34) *store.Obj {
	obj := store.NewObj().
		SetOpt("idx", item.Idx, item.Idx != nil).
		SetOpt("tag", item.Tag, item.Tag != nil).
		Set("name", item.Name).
		Set("description", item.Description).
		SetOpt("folderMillis", item.FolderMillis, item.FolderMillis != nil).
		Set("appliedAt", item.AppliedAt).
		Set("status", item.Status).
		Set("statementsCount", item.StatementsCount).
		Set("durationMs", item.DurationMs).
		Set("hash", item.Hash).
		Set("batch", item.Batch).
		Set("appliedBy", item.AppliedBy).
		Set("statementsSummary", item.StatementsSummary).
		Set("errorMessage", strPtr34(item.ErrorMessage)).
		Set("failedStatement", strPtr34(item.FailedStatement)).
		Set("remediationHint", strPtr34(item.RemediationHint))
	if item.RollbackExecuted {
		obj.Set("rollbackExecuted", true)
	}
	return obj
}

func itemsObj34(items []store.Item34) []any {
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, itemObj34(item))
	}
	return out
}

func statusObj34(st store.Status34) *store.Obj {
	mismatches := make([]any, 0, len(st.HashMismatches))
	for _, m := range st.HashMismatches {
		mismatches = append(mismatches, store.NewObj().
			Set("tag", m.Tag).Set("expected", m.Expected).Set("actual", m.Actual))
	}
	pending := st.Pending
	if pending == nil {
		pending = []any{}
	}
	return store.NewObj().
		Set("trackerExists", st.TrackerExists).
		Set("totalCount", st.TotalCount).
		Set("appliedCount", st.AppliedCount).
		Set("pendingCount", st.PendingCount).
		Set("pending", pending).
		Set("isUpToDate", st.IsUpToDate).
		Set("lastAppliedAt", strPtr34(st.LastAppliedAt)).
		Set("hashValid", st.HashValid).
		Set("hashMismatches", mismatches).
		Set("advisoryLockKey", store.AdvisoryLockKey34).
		Set("trackerTable", store.TrackerTable34)
}

func runnerObj34(res store.RunnerResult34) *store.Obj {
	pending, applied := res.Pending, res.Applied
	if pending == nil {
		pending = []any{}
	}
	if applied == nil {
		applied = []any{}
	}
	obj := store.NewObj().
		Set("dryRun", res.DryRun).
		Set("pending", pending).
		Set("applied", applied)
	if res.Timescale != nil {
		ts := store.NewObj().Set("enabled", res.Timescale.Enabled)
		if res.Timescale.IsHypertable {
			ts.Set("isHypertable", true)
		}
		if res.Timescale.Reason != nil {
			ts.Set("reason", *res.Timescale.Reason)
		}
		obj.Set("timescale", ts)
	}
	obj.Set("durationMs", res.DurationMs)
	return obj
}

// --- GET list/history/status ---

// filter34 meniru filterSchemaMigrations: status
// persis sama (nilai asing menyaring habis), q
// trim JS + huruf kecil substring 6 field.
func tagStr34(item store.Item34) string {
	tag, _ := item.Tag.(string)
	return tag
}

func filter34(items []store.Item34, status, query string) []store.Item34 {
	q := store.JSLower34(jsTrim33(query))
	out := []store.Item34{}
	for _, item := range items {
		if status != "all" && item.Status != status {
			continue
		}
		if q == "" {
			out = append(out, item)
			continue
		}
		matched := strings.Contains(store.JSLower34(tagStr34(item)), q) ||
			strings.Contains(store.JSLower34(item.Name), q) ||
			strings.Contains(store.JSLower34(item.Description), q) ||
			strings.Contains(store.JSLower34(item.AppliedBy), q) ||
			(item.ErrorMessage != nil &&
				strings.Contains(store.JSLower34(*item.ErrorMessage), q))
		if !matched {
			for _, s := range item.StatementsSummary {
				if strings.Contains(store.JSLower34(s), q) {
					matched = true
					break
				}
			}
		}
		if matched {
			out = append(out, item)
		}
	}
	return out
}

func (api *batch34API) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	statusParam, _ := firstQueryValue(r.URL.RawQuery, "status")
	if statusParam == "" {
		statusParam = "all"
	}
	queryParam, _ := firstQueryValue(r.URL.RawQuery, "q")
	if queryParam == "" {
		queryParam, _ = firstQueryValue(r.URL.RawQuery, "query")
	}
	real, err := api.store.RealData34(ctx)
	if err != nil {
		api.logErr("/api/migrations", err)
		write500_34(w)
		return
	}
	filtered := filter34(real.Items, statusParam, queryParam)
	ov := real.Overview
	data34(w, store.NewObj().
		Set("overview", store.NewObj().
			Set("totalMigrations", ov.TotalMigrations).
			Set("appliedMigrations", ov.AppliedMigrations).
			Set("pendingMigrations", ov.PendingMigrations).
			Set("failedMigrations", ov.FailedMigrations).
			Set("isUpToDate", ov.IsUpToDate).
			Set("status", ov.Status).
			Set("lastAppliedAt", strPtr34(ov.LastAppliedAt)).
			Set("lastFailure", failureObj34(ov.LastFailure)).
			Set("advisoryLockKey", store.AdvisoryLockKey34).
			Set("trackerTable", store.TrackerTable34).
			Set("timescaleStatus", "active").
			Set("timescaleRetentionDays", 30)).
		Set("items", itemsObj34(filtered)).
		Set("totalItems", len(real.Items)).
		Set("filteredCount", len(filtered)))
}

func (api *batch34API) history(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	raw, _ := firstQueryValue(r.URL.RawQuery, "raw")
	if raw == "true" {
		rows, err := api.store.HistoryRaw34(ctx)
		if err != nil {
			api.logErr("/api/migrations/history", err)
			write500_34(w)
			return
		}
		out := make([]any, 0, len(rows))
		for _, row := range rows {
			// created_at bigint keluar string (node-pg).
			out = append(out, store.NewObj().
				Set("id", row.ID).Set("hash", row.Hash).
				Set("created_at", row.CreatedAt))
		}
		data34(w, out)
		return
	}
	real, err := api.store.RealData34(ctx)
	if err != nil {
		api.logErr("/api/migrations/history", err)
		write500_34(w)
		return
	}
	data34(w, itemsObj34(real.Items))
}

func (api *batch34API) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	st, err := api.store.Status34(ctx)
	if err != nil {
		api.logErr("/api/migrations/status", err)
		write500_34(w)
		return
	}
	data34(w, statusObj34(st))
}

// --- version GET/POST ---

// currentVersion34 persis getCurrentAppVersion:
// APP_VERSION trim -> NEXT_PUBLIC_APP_VERSION trim
// -> "1.0.0.0". Catatan Q8: startup Next
// ensureBuildVersion memasang APP_VERSION proses app
// dari deploy_runs bila env kosong; backend tidak
// melihat mutasi proses itu, jadi flag version-read/
// apply wajib APP_VERSION eksplisit sama app=backend
// (atau keputusan sumber versi deploy) sebelum nyala,
// kalau tidak currentVersion Go jatuh 1.0.0.0.
func (api *batch34API) currentVersion34() string {
	if v := jsTrim33(api.env("APP_VERSION")); v != "" {
		return v
	}
	if v := jsTrim33(api.env("NEXT_PUBLIC_APP_VERSION")); v != "" {
		return v
	}
	return "1.0.0.0"
}

func (api *batch34API) versionGet(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := api.ctx25(r)
	defer cancel()
	current := api.currentVersion34()
	recorded, err := api.store.LatestVersion34(ctx)
	if err != nil {
		api.logErr("/api/migrations/version", err)
		write500_34(w)
		return
	}
	history, err := api.store.VersionHistory34(ctx)
	if err != nil {
		api.logErr("/api/migrations/version", err)
		write500_34(w)
		return
	}
	rows := make([]any, 0, len(history))
	for _, row := range history {
		var details any
		if row.Details != nil {
			details = row.Details
		}
		rows = append(rows, store.NewObj().
			Set("id", row.ID).Set("version", row.Version).
			Set("migrated_at", row.MigratedAt).
			Set("migrations_applied", row.MigrationsApplied).
			Set("details", details))
	}
	data34(w, store.NewObj().
		Set("currentVersion", current).
		Set("recordedVersion", strPtr34(recorded)).
		Set("isUpgradePending", recorded != nil && *recorded != current).
		Set("history", rows))
}

func (api *batch34API) versionPost(w http.ResponseWriter, r *http.Request) {
	// Body tidak dibaca legacy sama sekali.
	report, err := api.store.ApplyVersion34(ctxRun34(r), api.currentVersion34())
	if err != nil {
		api.logErr("/api/migrations/version", err)
		write500_34(w)
		return
	}
	applied := report.MigrationsApplied
	if applied == nil {
		applied = []any{}
	}
	data34(w, store.NewObj().
		Set("previousVersion", strPtr34(report.PreviousVersion)).
		Set("currentVersion", report.CurrentVersion).
		Set("isUpgrade", report.IsUpgrade).
		Set("migrationsApplied", applied).
		Set("durationMs", report.DurationMs))
}

// --- verify POST ---

func (api *batch34API) verify(w http.ResponseWriter, r *http.Request) {
	// Body tidak dibaca legacy sama sekali.
	result, err := api.store.Verify34(ctxRun34(r))
	if err != nil {
		api.logErr("/api/migrations/verify", err)
		write500_34(w)
		return
	}
	data34(w, store.NewObj().
		Set("idempotent", result.Idempotent).
		Set("firstRunResult", runnerObj34(result.First)).
		Set("secondRunResult", runnerObj34(result.Second)).
		Set("reAppliedCount", result.ReAppliedCount).
		Set("status", statusObj34(result.Status)))
}

// --- run POST: validator asimetris ---

// readRunBody34 meniru readJson().catch(()=>({})):
// content-type bukan JSON, JSON rusak/kosong, body
// kosong -> {} (run sungguhan). JSON sah diteruskan
// ke zod strict. Cap 16 KiB deviasi tercatat: lewat
// cap 413 (proxy menolak sebelum guard; Go di sini
// sesudah guard sebelum validator/run).
// ok=false = respons 413 sudah ditulis.
func readRunBody34(w http.ResponseWriter, r *http.Request) (any, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, batch34BodyCap+1))
	if err != nil {
		// Baca gagal setara JSON rusak legacy: {}.
		return &jObj{vals: map[string]any{}}, true
	}
	if len(raw) > batch34BodyCap {
		writeGuardError(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	ct := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct != "application/json" {
		return &jObj{vals: map[string]any{}}, true
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(raw))
	val, err := decodeJSONValue(dec)
	if err != nil {
		return &jObj{vals: map[string]any{}}, true
	}
	if _, err := dec.Token(); err != io.EOF {
		return &jObj{vals: map[string]any{}}, true
	}
	return val, true
}

// validateRun34 zod strict {dryRun?, timescale?}
// boolean bawaan false: urutan issue dryRun ->
// timescale -> unrecognized (urutan kunci JS:
// indeks array kanonik naik dulu, lalu sisipan).
func validateRun34(body any) (dryRun, timescale bool, issues []zodIssue33) {
	obj, isObj := body.(*jObj)
	if !isObj {
		return false, false, []zodIssue33{{Field: "", Message: fmt.Sprintf(
			"Invalid input: expected object, received %s",
			zodType33(body, true))}}
	}
	for _, field := range []string{"dryRun", "timescale"} {
		val, present := obj.get(field)
		if !present {
			continue
		}
		b, isBool := val.(bool)
		if !isBool {
			issues = append(issues, zodIssue33{field, fmt.Sprintf(
				"Invalid input: expected boolean, received %s",
				zodType33(val, true))})
			continue
		}
		if field == "dryRun" {
			dryRun = b
		} else {
			timescale = b
		}
	}
	var extra []string
	for _, key := range obj.keys {
		if key != "dryRun" && key != "timescale" {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		// Urutan kunci objek JS: indeks kanonik naik
		// dulu, sisanya urutan sisipan (posisi pertama
		// kunci duplikat, nilai terakhir).
		var indexed, rest []string
		for _, key := range extra {
			if isJSArrayIndex33(key) {
				indexed = append(indexed, key)
			} else {
				rest = append(rest, key)
			}
		}
		sort.Slice(indexed, func(i, j int) bool {
			a, _ := strconv.ParseUint(indexed[i], 10, 64)
			b, _ := strconv.ParseUint(indexed[j], 10, 64)
			return a < b
		})
		quoted := make([]string, 0, len(extra))
		for _, key := range append(indexed, rest...) {
			quoted = append(quoted, strconv.Quote(key))
		}
		if len(quoted) == 1 {
			issues = append(issues, zodIssue33{"",
				"Unrecognized key: " + quoted[0]})
		} else {
			issues = append(issues, zodIssue33{"",
				"Unrecognized keys: " + strings.Join(quoted, ", ")})
		}
	}
	return dryRun, timescale, issues
}

func (api *batch34API) run(w http.ResponseWriter, r *http.Request) {
	body, ok := readRunBody34(w, r)
	if !ok {
		return
	}
	dryRun, timescale, issues := validateRun34(body)
	if len(issues) > 0 {
		writeZod33(w, issues)
		return
	}
	result, err := api.store.RunWithRetry34(ctxRun34(r), dryRun, timescale)
	if err != nil {
		api.logErr("/api/migrations/run", err)
		write500_34(w)
		return
	}
	data34(w, runnerObj34(result))
}
