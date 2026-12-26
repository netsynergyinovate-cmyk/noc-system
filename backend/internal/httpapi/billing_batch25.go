package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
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

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/billing"
	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 25 billing mutasi 11 endpoint Jalur A (flag/Q
// lengkap di store billing_batch25.go): guard
// mismatches 6 + runsnet/sync sesi-saja, settings/test/
// billing-sync/billing-test billing:manage, sebelum baca
// body/validasi/efek/koneksi keluar; api-key read
// ditolak 11/11 guard fondasi. Cap body 16 KiB grup
// berbody (proxy+Go, deviasi tercatat legacy tanpa cap);
// endpoint tanpa-body body dibuang proxy discardBody.
// Timeout proxy/ctx: mismatch+settings+billing-test
// proxy 15 dtk ctx 12, billing-sync proxy 670 ctx tanpa
// batas sendiri (syncer 10 menit membatasi),
// runsnet-settings-test proxy 1100 ctx 1090 (3x rfetch
// 120 dtk teoretis), runsnet-sync proxy stream 1800 ctx
// mesin lepas putus-klien batas 1790. Audit mismatch
// fail-open tersanitasi sesudah Map (legacy mentah,
// deviasi aman), billing-sync WithAudit 2xx saja,
// sisanya nol audit persis legacy. Pesan guard Go
// Indonesia vs legacy Inggris deviasi fondasi; error
// upstream/DB generik/allowlist, secret/host/key/notes
// tidak masuk log/respons error.

const batch25BodyCap = 16 * 1024

type Batch25Store interface {
	OperatorName25(ctx context.Context, userID string, viaAPIKey bool) string
	ResolveMismatch25(rec store.MismatchRecord24)
	ClearMismatch25(key string) bool
	SaveRunsnetSettings25(ctx context.Context,
		in store.RunsnetSettingsInput25) (store.RunsnetSettings24, error)
	TestRunsnet25(ctx context.Context) (any, string, error)
	SyncRunsnet25(ctx context.Context,
		onStep func(store.SyncStepEvent25)) (store.SyncSummary25, error)
}

type batch25API struct {
	store   Batch25Store
	trigger BillingTrigger
	prober  DeviceProber
	guard   *Guard
	logger  *slog.Logger
	now     func() time.Time
	env     func(string) string
}

// registerBatch25 memasang 11 mutasi; stub 405 path
// campuran dikoordinasikan registerBatch24 (batch25 ada
// = Allow gabungan di sana), path baru stub di sini.
func registerBatch25(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	prober := opts.DeviceProber
	if prober == nil {
		prober = deviceprobe.New()
	}
	api := &batch25API{
		store: opts.Batch25, trigger: opts.BillingTrigger,
		prober: prober, guard: opts.Guard,
		logger: batch2Logger(opts), now: batch2Now(opts),
		env: env,
	}
	guard := opts.Guard
	session := guard.RequireSession()
	manage := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	mismatch := session(http.HandlerFunc(api.mismatchWrite))
	mismatchKey := session(http.HandlerFunc(api.mismatchKeyWrite))
	mux.Handle("POST /api/billing/mismatches", mismatch)
	mux.Handle("PATCH /api/billing/mismatches", mismatch)
	mux.Handle("PUT /api/billing/mismatches", mismatch)
	mux.Handle("PATCH /api/billing/mismatches/{key}", mismatchKey)
	mux.Handle("PUT /api/billing/mismatches/{key}", mismatchKey)
	mux.Handle("DELETE /api/billing/mismatches/{key}",
		session(http.HandlerFunc(api.mismatchDelete)))
	mux.Handle("PUT /api/billing/runsnet/settings",
		manage(http.HandlerFunc(api.settingsWrite)))
	mux.Handle("POST /api/billing/runsnet/settings/test",
		manage(http.HandlerFunc(api.runsnetTest)))
	mux.Handle("POST /api/billing/runsnet/sync",
		session(http.HandlerFunc(api.runsnetSync)))
	auditSync := guard.WithAudit(AuditOptions{
		Action: "billing-sync", Target: "/api/billing/sync",
	})
	mux.Handle("POST /api/billing/sync",
		manage(auditSync(http.HandlerFunc(api.billingSync))))
	mux.Handle("POST /api/billing/test",
		manage(http.HandlerFunc(api.billingTest)))
	// Path baru: stub method lain 405 + Allow persis.
	mux.Handle("/api/billing/runsnet/settings/test",
		methodNotAllowed("POST"))
	mux.Handle("/api/billing/runsnet/sync",
		methodNotAllowed("POST"))
	mux.Handle("/api/billing/test", methodNotAllowed("POST"))
	// Path campuran tanpa Batch24: stub sendiri agar
	// method lain 405 (bukan 404). Batch24 ada = stub
	// gabungan di registerBatch24, jangan dobel.
	if opts.Batch24 == nil {
		mux.Handle("/api/billing/mismatches",
			methodNotAllowed("POST, PATCH, PUT"))
		mux.Handle("/api/billing/mismatches/{key}",
			methodNotAllowed("PATCH, PUT, DELETE"))
		mux.Handle("/api/billing/runsnet/settings",
			methodNotAllowed("PUT"))
		mux.Handle("/api/billing/sync",
			methodNotAllowed("POST"))
	}
}

func (api *batch25API) logErr25(template string, err error) {
	cause := err
	for {
		unwrapped := errors.Unwrap(cause)
		if unwrapped == nil {
			break
		}
		cause = unwrapped
	}
	api.logger.Error("batch25 handler gagal", "path", template,
		"errorClass", fmt.Sprintf("%T", cause))
}

func (api *batch25API) internal50025(w http.ResponseWriter,
	template string, err error) {
	api.logErr25(template, err)
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// readBody25 cap 16 KiB; terlalu besar 413 bersarang.
func (api *batch25API) readBody25(w http.ResponseWriter,
	r *http.Request, template string) ([]byte, bool) {
	body, tooLarge, err := readCappedBody(r, batch25BodyCap)
	if err != nil {
		api.internal50025(w, template, err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	return body, true
}

// auditMismatch25 fail-open tersanitasi sesudah Map
// berubah persis urutan legacy (sanitasi + kunci sistem
// deviasi aman pola fondasi).
func (api *batch25API) auditMismatch25(r *http.Request,
	action, target string, detail map[string]any) {
	actor, ok := ActorFromContext(r.Context())
	if !ok || api.guard == nil || api.guard.audit == nil {
		return
	}
	entry, err := audit.BuildEntry(actor.UserID, action,
		target, detail, r.Method, string(actor.Type),
		RequestIDFromContext(r.Context()), actor.APIKeyID)
	if err != nil {
		api.logger.Error("audit gagal dicatat", "action", action,
			"errorClass", fmt.Sprintf("%T", err))
		return
	}
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if err := api.guard.audit.Record(ctx, entry); err != nil {
		api.logger.Error("audit gagal dicatat", "action", action,
			"errorClass", fmt.Sprintf("%T", err))
	}
}

// --- mismatches mutasi 6 ---

var mismatchActions25 = []string{
	"investigate", "ignore", "followup_customer", "manual_pair",
}

// validateMismatch25 updateMismatchSchema non-strict:
// issues zod mentah urutan schema. Panjang notes code
// point persis zod 4 (terverifikasi lokal; explorer
// menyebut UTF-16, koreksi tercatat).
func validateMismatch25(values map[string]any,
	present map[string]bool) (key, action string,
	notes *string, issues []any) {
	if raw, ok := values["mismatchKey"]; ok && present["mismatchKey"] {
		if s, isStr := raw.(string); isStr {
			key = s
			if fase1.JSStringLength(s) < 1 {
				issues = append(issues, rawZodIssue(
					"origin", "string", "code", "too_small",
					"minimum", 1, "inclusive", true,
					"path", []any{"mismatchKey"},
					"message", "Kunci mismatch tidak boleh kosong"))
			}
		} else {
			issues = append(issues, rawInvalidType(
				"string", []any{"mismatchKey"}, raw, true))
		}
	} else {
		issues = append(issues, rawInvalidType(
			"string", []any{"mismatchKey"}, nil, false))
	}
	actionRaw, actionPresent := values["action"]
	actionStr, actionIsStr := actionRaw.(string)
	validAction := false
	if actionPresent && actionIsStr {
		for _, a := range mismatchActions25 {
			if actionStr == a {
				validAction = true
				action = a
			}
		}
	}
	if !validAction {
		vals := make([]any, len(mismatchActions25))
		for i, a := range mismatchActions25 {
			vals[i] = a
		}
		issues = append(issues, rawZodIssue(
			"code", "invalid_value", "values", vals,
			"path", []any{"action"},
			"message", "Tindakan penandaan tidak valid"))
	}
	if raw, ok := values["notes"]; ok && present["notes"] {
		if s, isStr := raw.(string); isStr {
			if fase1.JSStringLength(s) > 500 {
				issues = append(issues, rawZodIssue(
					"origin", "string", "code", "too_big",
					"maximum", 500, "inclusive", true,
					"path", []any{"notes"},
					"message", "Catatan maksimal 500 karakter"))
			} else {
				notes = &s
			}
		} else {
			issues = append(issues, rawInvalidType(
				"string", []any{"notes"}, raw, true))
		}
	}
	return key, action, notes, issues
}

func writeMismatchIssues25(w http.ResponseWriter, issues []any) {
	first := "Data tidak valid"
	if len(issues) > 0 {
		if obj, ok := issues[0].(*store.Obj); ok {
			if msg, seen := obj.Get("message"); seen {
				if s, isStr := msg.(string); isStr {
					first = s
				}
			}
		}
	}
	errObj := store.NewObj()
	errObj.Set("code", "VALIDATION_ERROR")
	errObj.Set("message", first)
	errObj.Set("issues", issues)
	out := store.NewObj()
	out.Set("error", errObj)
	writeFase1JSON(w, http.StatusUnprocessableEntity, out)
}

// mismatchWrite POST/PATCH/PUT koleksi alias persis:
// tanpa cek content-type, JSON rusak 400, kunci asing
// dibuang, key karangan diterima.
func (api *batch25API) mismatchWrite(w http.ResponseWriter,
	r *http.Request) {
	api.mismatchResolve(w, r, "", false)
}

// mismatchKeyWrite PATCH/PUT {key}: payload
// {mismatchKey: path, ...body}, body menimpa path.
func (api *batch25API) mismatchKeyWrite(w http.ResponseWriter,
	r *http.Request) {
	key, err := url.PathUnescape(r.PathValue("key"))
	if err != nil {
		// Legacy decode sebelum guard 500; Go guard dulu
		// lalu 500 generik (deviasi aman Batch 24).
		api.internal50025(w, "/api/billing/mismatches/{key}", err)
		return
	}
	api.mismatchResolve(w, r, key, true)
}

func (api *batch25API) mismatchResolve(w http.ResponseWriter,
	r *http.Request, pathKey string, hasPathKey bool) {
	template := "/api/billing/mismatches"
	if hasPathKey {
		template = "/api/billing/mismatches/{key}"
	}
	body, ok := api.readBody25(w, r, template)
	if !ok {
		return
	}
	parsed, err := store.ParseJSJSON(body)
	if err != nil {
		writeFase1Error(w, http.StatusBadRequest, "BAD_REQUEST",
			"Body JSON tidak valid")
		return
	}
	values := map[string]any{}
	present := map[string]bool{}
	if obj, isObj := parsed.(*store.Obj); isObj {
		for _, k := range obj.Keys() {
			v, _ := obj.Get(k)
			values[k] = v
			present[k] = true
		}
	} else if !hasPathKey {
		writeMismatchIssues25(w, []any{
			rawInvalidType("object", []any{}, parsed, true)})
		return
	}
	// Spread {key}: body bukan objek jadi kunci indeks
	// (dibuang schema) / {} — payload hanya mismatchKey
	// path; body objek menimpa mismatchKey path.
	if hasPathKey && !present["mismatchKey"] {
		values["mismatchKey"] = pathKey
		present["mismatchKey"] = true
	}
	key, action, notes, issues := validateMismatch25(values, present)
	if len(issues) > 0 {
		writeMismatchIssues25(w, issues)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	actor, _ := ActorFromContext(r.Context())
	rec := store.MismatchRecord24{
		MismatchKey: key,
		Action:      action,
		ResolvedBy:  api.store.OperatorName25(ctx, actor.UserID, actor.IsAPIKey()),
		ResolvedAt:  api.now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if notes != nil {
		if trimmed := fase1.JSTrim(*notes); trimmed != "" {
			rec.Notes = &trimmed
		}
	}
	api.store.ResolveMismatch25(rec)
	detail := map[string]any{
		"mismatchKey": rec.MismatchKey,
		"action":      rec.Action,
		"resolvedBy":  rec.ResolvedBy,
		"resolvedAt":  rec.ResolvedAt,
	}
	if rec.Notes != nil {
		detail["notes"] = *rec.Notes
	}
	api.auditMismatch25(r, "billing_mismatch_resolve",
		rec.MismatchKey, detail)
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool                   `json:"ok"`
		Data store.MismatchRecord24 `json:"data"`
	}{true, rec})
}

func (api *batch25API) mismatchDelete(w http.ResponseWriter,
	r *http.Request) {
	key, err := url.PathUnescape(r.PathValue("key"))
	if err != nil {
		api.internal50025(w, "/api/billing/mismatches/{key}", err)
		return
	}
	deleted := api.store.ClearMismatch25(key)
	if deleted {
		api.auditMismatch25(r, "billing_mismatch_clear", key,
			map[string]any{"mismatchKey": key})
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Deleted bool `json:"deleted"`
	}{true, deleted})
}

// --- validasi strict settings/billing-test ---

type fieldIssue25 struct {
	field string
	msg   string
}

func writeDetails25(w http.ResponseWriter, issues []fieldIssue25) {
	details := make([]validationDetail, len(issues))
	for i, issue := range issues {
		details[i] = validationDetail{issue.field, issue.msg}
	}
	writeValidationWithMessage(w,
		"Check the supplied fields.", details)
}

func unknownKeys25(obj *store.Obj, known map[string]bool) []string {
	var unknown []string
	for _, k := range jsObjectKeyOrder(obj.Keys()) {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	return unknown
}

func unrecognizedMsg25(unknown []string) string {
	quoted := make([]string, len(unknown))
	for i, k := range unknown {
		quoted[i] = strconv.Quote(k)
	}
	noun := "key"
	if len(unknown) > 1 {
		noun = "keys"
	}
	return "Unrecognized " + noun + ": " + strings.Join(quoted, ", ")
}

// stringField25 z.string() trim opsional + min/max code
// point; pesan bawaan zod persis.
func stringField25(obj *store.Obj, field string, trim bool,
	minLen, maxLen int, required bool,
	issues *[]fieldIssue25) (*string, bool) {
	raw, present := obj.Get(field)
	if !present {
		if required {
			*issues = append(*issues, fieldIssue25{field,
				"Invalid input: expected string, received undefined"})
		}
		return nil, false
	}
	s, isStr := raw.(string)
	if !isStr {
		*issues = append(*issues, fieldIssue25{field,
			zodInvalidType("string", raw, true)})
		return nil, true
	}
	if trim {
		s = fase1.JSTrim(s)
	}
	if minLen >= 0 && fase1.JSStringLength(s) < minLen {
		*issues = append(*issues, fieldIssue25{field, fmt.Sprintf(
			"Too small: expected string to have >=%d characters",
			minLen)})
	}
	if maxLen >= 0 && fase1.JSStringLength(s) > maxLen {
		*issues = append(*issues, fieldIssue25{field, fmt.Sprintf(
			"Too big: expected string to have <=%d characters",
			maxLen)})
	}
	return &s, true
}

var settingsTargetRe25 = regexp.MustCompile(
	`^[A-Za-z0-9_-]{1,40}$`)
var settingsSchemeRe25 = regexp.MustCompile(`(?i)^https?://`)

// validURL25 z.string().url() zod (new URL()): URL
// absolut; skema khusus http/https/ws/wss/ftp wajib host
// tak kosong (http:// dan http://?x ditolak legacy 422),
// port bila ada wajib 0-65535 (99999 ditolak). Refine
// http(s) terpisah di pemanggil. Sisa beda tepi tercatat:
// backslash host legacy sah, url.Parse menolak (m4).
func validURL25(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" ||
		strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss", "ftp":
		if u.Hostname() == "" {
			return false
		}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 {
			return false
		}
	}
	return true
}

func (api *batch25API) settingsWrite(w http.ResponseWriter,
	r *http.Request) {
	template := "/api/billing/runsnet/settings"
	values, order, isObject, kind, ok := readBatch3Body(w, r,
		batch25BodyCap, api.logger, "batch25")
	if !ok {
		return
	}
	api.settingsWriteParsed(w, r, template, values, order,
		isObject, kind)
}

func (api *batch25API) settingsWriteParsed(w http.ResponseWriter,
	r *http.Request, template string,
	values map[string]json.RawMessage, order []string,
	isObject bool, kind string) {
	if !isObject {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid input: expected object, received " + kind}})
		return
	}
	obj := rawMapToObj25(values, order)
	issues := []fieldIssue25{}
	urlVal, _ := stringField25(obj, "url", true, -1, 200, true, &issues)
	if urlVal != nil {
		if !validURL25(*urlVal) {
			issues = append(issues, fieldIssue25{"url", "Invalid URL"})
		}
		if !settingsSchemeRe25.MatchString(*urlVal) {
			issues = append(issues, fieldIssue25{"url",
				"URL harus http(s)"})
		}
	}
	username, _ := stringField25(obj, "username", true, 1, 120,
		true, &issues)
	password, _ := stringField25(obj, "password", false, -1, 200,
		false, &issues)
	target, _ := stringField25(obj, "target", true, -1, -1,
		true, &issues)
	if target != nil && !settingsTargetRe25.MatchString(*target) {
		issues = append(issues, fieldIssue25{"target",
			"ID target hanya huruf/angka"})
	}
	if unknown := unknownKeys25(obj, map[string]bool{
		"url": true, "username": true, "password": true,
		"target": true,
	}); len(unknown) > 0 {
		issues = append(issues, fieldIssue25{"",
			unrecognizedMsg25(unknown)})
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	var passwordPtr *string
	if password != nil && *password != "" {
		passwordPtr = password
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	data, err := api.store.SaveRunsnetSettings25(ctx,
		store.RunsnetSettingsInput25{
			URL: *urlVal, Username: *username,
			Password: passwordPtr, Target: *target,
		})
	if err != nil {
		api.internal50025(w, template, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data store.RunsnetSettings24 `json:"data"`
	}{data})
}

func rawMapToObj25(values map[string]json.RawMessage,
	order []string) *store.Obj {
	obj := store.NewObj()
	for _, k := range order {
		v, err := store.ParseJSJSON(values[k])
		if err != nil {
			v = nil
		}
		obj.Set(k, v)
	}
	return obj
}

// --- runsnet settings/test ---

func (api *batch25API) runsnetTest(w http.ResponseWriter,
	r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(),
		1090*time.Second)
	defer cancel()
	invoices, target, err := api.store.TestRunsnet25(ctx)
	if err != nil {
		api.logErr25("/api/billing/runsnet/settings/test", err)
		msg := "Koneksi RunsNet gagal."
		if safe, ok := store.RunsnetSafeMessage25(err); ok {
			msg = safe
		}
		writeFase1Error(w, http.StatusBadGateway,
			"RUNSNET_FAILED", msg)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Invoices any    `json:"invoices"`
			Target   string `json:"target"`
		} `json:"data"`
	}{Data: struct {
		Invoices any    `json:"invoices"`
		Target   string `json:"target"`
	}{invoices, target}})
}

// --- runsnet/sync stream NDJSON ---

func (api *batch25API) runsnetSync(w http.ResponseWriter,
	r *http.Request) {
	// Mesin lepas dari putus-klien persis legacy (sync
	// diteruskan + tercatat), batas total eksplisit.
	ctx, cancel := context.WithTimeout(
		context.WithoutCancel(r.Context()), 1790*time.Second)
	defer cancel()
	flusher, _ := w.(http.Flusher)
	started := false
	send := func(line any) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(line); err != nil {
			return
		}
		if !started {
			h := w.Header()
			h.Set("Content-Type",
				"application/x-ndjson; charset=utf-8")
			h.Set("Cache-Control", "private, no-store")
			h.Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			started = true
		}
		_, _ = w.Write(buf.Bytes())
		if flusher != nil {
			flusher.Flush()
		}
	}
	summary, err := api.store.SyncRunsnet25(ctx,
		func(e store.SyncStepEvent25) {
			line := store.NewObj()
			line.Set("type", "step")
			line.Set("step", e.Step)
			line.Set("status", e.Status)
			if e.Detail != nil {
				line.Set("detail", *e.Detail)
			}
			send(line)
		})
	if err != nil {
		api.logErr25("/api/billing/runsnet/sync", err)
		msg := "Sinkron RunsNet gagal."
		if safe, ok := store.RunsnetSafeMessage25(err); ok {
			msg = safe
		}
		line := store.NewObj()
		line.Set("type", "error")
		line.Set("error", msg)
		send(line)
		return
	}
	line := store.NewObj()
	line.Set("type", "done")
	line.Set("message", fmt.Sprintf(
		"Berhasil menyinkronkan %d pelanggan, %d invoice, dan %d riwayat pembayaran dari RunsNet ke database. IP/MAC terbaca %d dari %d pelanggan.",
		summary.CustomersCount, summary.InvoicesCount,
		summary.PaymentsCount, summary.SessionRead,
		summary.SessionTotal))
	send(line)
}

// --- billing/sync ---

func (api *batch25API) billingSync(w http.ResponseWriter,
	r *http.Request) {
	// Simulasi demo persis legacy DASHBOARD_DATA!=="live".
	// Legacy juga simulasi bila URL backend/secret tiket
	// kosong; Jalur A tidak butuh keduanya (Q7 blocker
	// flag: instalasi tanpa secret berubah perilaku).
	if api.env("DASHBOARD_DATA") != "live" {
		writeFase1JSON(w, http.StatusOK, struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}{true, "Sinkronisasi billing (simulasi) berhasil."})
		return
	}
	if api.trigger == nil {
		writeFase1Error(w, http.StatusServiceUnavailable,
			"BILLING_DISABLED", "Sinkron billing tidak aktif.")
		return
	}
	// Tanpa timeout handler sendiri: syncer 10 menit
	// membatasi, proxy 670 dtk.
	_, err := api.trigger.TriggerManual(r.Context())
	switch {
	case err == nil:
		writeFase1JSON(w, http.StatusOK, struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}{true, "sinkronisasi manual berhasil dijalankan"})
	case errors.Is(err, billing.ErrRunInProgress):
		writeFase1Error(w, http.StatusConflict,
			"SYNC_IN_PROGRESS", "sinkronisasi sedang berjalan")
	default:
		if r.Context().Err() != nil {
			return
		}
		api.logErr25("/api/billing/sync", err)
		writeFase1Error(w, http.StatusBadGateway, "SYNC_FAILED",
			"Sinkronisasi billing gagal.")
	}
}

// --- billing/test ---

func (api *batch25API) billingTest(w http.ResponseWriter,
	r *http.Request) {
	template := "/api/billing/test"
	body, ok := api.readBody25(w, r, template)
	if !ok {
		return
	}
	obj := store.NewObj()
	if fase1.JSTrim(string(body)) != "" {
		contentType := strings.ToLower(strings.TrimSpace(
			strings.Split(r.Header.Get("Content-Type"), ";")[0]))
		if contentType != "application/json" {
			writeFase1Error(w, http.StatusUnsupportedMediaType,
				"UNSUPPORTED_MEDIA_TYPE",
				"Send an application/json body.")
			return
		}
		parsed, err := store.ParseJSJSON(body)
		if err != nil {
			writeFase1Error(w, http.StatusBadRequest,
				"INVALID_JSON", "Send valid JSON.")
			return
		}
		parsedObj, isObj := parsed.(*store.Obj)
		if !isObj {
			writeFase1Error(w, http.StatusUnprocessableEntity,
				"VALIDATION_ERROR", "Check the supplied fields.")
			return
		}
		obj = parsedObj
	}
	issues := []fieldIssue25{}
	host, hostPresent := stringField25(obj, "host", true, 1, 255,
		false, &issues)
	var port *int
	if raw, present := obj.Get("port"); present {
		if n, isNum := raw.(float64); isNum &&
			!math.IsNaN(n) && !math.IsInf(n, 0) &&
			n == math.Trunc(n) && math.Abs(n) <= 9e15 {
			v := int(n)
			port = &v
			if v < 1 {
				issues = append(issues, fieldIssue25{"port",
					"Too small: expected number to be >=1"})
			}
			if v > 65535 {
				issues = append(issues, fieldIssue25{"port",
					"Too big: expected number to be <=65535"})
			}
		} else {
			issues = append(issues, fieldIssue25{"port",
				"Invalid input: expected int, received " +
					jsKindOf(raw, true)})
		}
	}
	username, usernamePresent := stringField25(obj, "username",
		true, -1, 100, false, &issues)
	password, passwordPresent := stringField25(obj, "password",
		false, -1, 100, false, &issues)
	mode := "real"
	if raw, present := obj.Get("mode"); present {
		if s, isStr := raw.(string); isStr &&
			(s == "simulator" || s == "real") {
			mode = s
		} else {
			issues = append(issues, fieldIssue25{"mode",
				`Invalid option: expected one of "simulator"|"real"`})
		}
	}
	var useTLS *bool
	if raw, present := obj.Get("useTls"); present {
		if b, isBool := raw.(bool); isBool {
			useTLS = &b
		} else {
			issues = append(issues, fieldIssue25{"useTls",
				zodInvalidType("boolean", raw, true)})
		}
	}
	if unknown := unknownKeys25(obj, map[string]bool{
		"host": true, "port": true, "username": true,
		"password": true, "mode": true, "useTls": true,
	}); len(unknown) > 0 {
		issues = append(issues, fieldIssue25{"",
			unrecognizedMsg25(unknown)})
	}
	if len(issues) > 0 {
		// Legacy tanpa details/issues.
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"VALIDATION_ERROR", "Check the supplied fields.")
		return
	}

	hostVal := ""
	if hostPresent && host != nil {
		hostVal = *host
	}
	if hostVal == "" && api.env("BILLING_URL") != "" {
		u, err := url.Parse(api.env("BILLING_URL"))
		if err != nil || u.Scheme == "" {
			api.internal50025(w, template,
				errors.New("BILLING_URL tidak valid"))
			return
		}
		hostVal = u.Hostname()
		if port == nil && u.Port() != "" {
			if p, perr := strconv.Atoi(u.Port()); perr == nil {
				port = &p
			}
		}
		if useTLS == nil {
			v := u.Scheme == "https"
			useTLS = &v
		}
	}
	if hostVal == "" {
		writeFase1Error(w, http.StatusUnprocessableEntity,
			"VALIDATION_ERROR",
			"Isi host billing atau set BILLING_URL.")
		return
	}
	// Presedensi janggal route persis legacy; Probe
	// mem-parse ulang host (target.port mengalahkan
	// port route, pagar SSRF deviceprobe tercatat).
	target := deviceprobe.ParseTarget(hostVal)
	tls := port != nil && *port == 443
	if useTLS != nil {
		tls = *useTLS
	}
	if target != nil && target.UseTLS != nil {
		tls = *target.UseTLS
	}
	portFinal := deviceprobe.DefaultPortFor("billing", tls)
	if target != nil && target.Port != nil {
		portFinal = *target.Port
	}
	if port != nil {
		portFinal = *port
	}
	usernameVal := api.env("BILLING_USERNAME")
	if usernamePresent && username != nil {
		usernameVal = *username
	}
	passwordVal := api.env("BILLING_PASSWORD")
	if passwordPresent && password != nil {
		passwordVal = *password
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	result := api.prober.Probe(ctx, deviceprobe.Request{
		Type: "billing", Host: hostVal, Port: portFinal,
		Username: usernameVal, Password: passwordVal,
		Mode: mode, UseTLS: useTLS,
	})
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool               `json:"success"`
		Data    deviceprobe.Result `json:"data"`
	}{true, result})
}
