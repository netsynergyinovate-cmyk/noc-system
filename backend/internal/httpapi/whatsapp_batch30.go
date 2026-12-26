package httpapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 30 WhatsApp + v1/wa 12 endpoint Jalur A
// (flag/Q di store whatsapp_batch30.go): guard
// sebelum baca body/validasi/DB/kirim, timpang persis
// legacy — sesi-saja logs/recipients GET + send/logs
// POST, threshold:manage retry + recipients tulis,
// billing:manage v1/wa 4; api-key read ditolak
// mutasi guard fondasi, boleh GET; 401/403 mendahului
// 415/400/422 (PUT recipients id uuid 422 sesudah
// guard sebelum body). Validasi zod persis: strict
// recipients + waSend berlapis, send tidak strict
// error pipih 400 isu pertama, coerce query/param
// Number() JS, trim/code point, pesan kustom persis.
// Audit 3/12 sanitasi+telan gagal, nol 9. Proxy
// sisipan per-method, 502 tanpa fallback/retry,
// status sah Go diteruskan, biner media persis.
// Cap recipients 16 KiB, send 32 KiB, v1-send 8 MiB;
// baca/DELETE/retry body dibuang proxy. Timeout ctx
// baca/recipients/v1-read 12 dtk, v1-send 85,
// send/retry 175 (gateway 10 dtk/pesan berurutan).
// Sender Fonnte/simulasi pakai ulang Batch 23 persis
// (dispatchWA23 + mock suntik yang sama); produksi/
// WA asli tidak disentuh tes. Log hanya templat path
// + kelas error, nol PII/secret.

const (
	batch30RecipientsCap = 16 * 1024
	batch30SendCap       = 32 * 1024
	batch30V1SendCap     = 8 * 1024 * 1024
)

type Batch30Store interface {
	ListWALogs30(ctx context.Context, status, alertKind,
		q *string, limit, offset int64) ([]store.WALogRow30,
		int64, store.WALogSummary30, error)
	ListRecipients30(ctx context.Context) (
		[]store.Recipient30, error)
	CreateRecipient30(ctx context.Context, name, target,
		typ string, isActive *bool) (*store.Recipient30,
		int, error)
	UpdateRecipient30(ctx context.Context, id string,
		in store.UpdateRecipientInput30) (
		*store.Recipient30, int, error)
	DeleteRecipient30(ctx context.Context, id string) (
		bool, error)
	ListActiveRecipients30(ctx context.Context) (
		[]store.Recipient30, error)
	GetRecipient30(ctx context.Context, id string) (
		*store.Recipient30, error)
	InsertWALog30(ctx context.Context,
		recipientID *string, target, name, message string,
		alertKind *string) (string, error)
	UpdateWALog30(ctx context.Context, id string,
		ok bool, errMsg string) error
	ListFailedWALogs30(ctx context.Context) (
		[]store.WAFailedLog30, error)
	UpdateRetryWALog30(ctx context.Context, id string,
		ok bool, errMsg string) error
	RecordAudit30(ctx context.Context, userID, action,
		target string, detail map[string]any) error
	ListWaInbox30(ctx context.Context, after,
		limit int64) ([]store.WaInboxRow30, error)
	GetWaInboxMedia30(ctx context.Context, id int64) (
		*store.WaMedia30, error)
	GetWaMessage30(ctx context.Context, userID,
		id string) (*store.WaMessage30, error)
	QueueWaMessage30(ctx context.Context, userID,
		to string, text *string,
		media *store.WaMediaInput30, ref *string) (
		*store.WaMessage30, error)
	FindDupReceipt30(ctx context.Context, code string,
		custID *string, amount int64, phone string) (
		*store.DupReceipt30, error)
	ReceiptMessage30(ctx context.Context,
		r store.ReceiptInput30, phone, userID string) (
		store.ReceiptMessage30, error)
	InvoiceImage30(ctx context.Context,
		ref store.InvoiceRef30) (store.InvoiceImage30,
		error)
}

type batch30API struct {
	store  Batch30Store
	logger *slog.Logger
	env    func(string) string
	// sendWA pengirim gateway mock tes yang sama
	// Batch 23; kosong = fonnte nyata dispatchWA23
	// (simulasi legacy bila WHATSAPP_API_KEY kosong).
	sendWA func(ctx context.Context, apiKey, target,
		message string) WASendResult23
}

func registerBatch30(mux *http.ServeMux, opts Options) {
	env := opts.NetworkReadEnv
	if env == nil {
		env = os.Getenv
	}
	api := &batch30API{store: opts.Batch30,
		logger: batch2Logger(opts), env: env,
		sendWA: opts.Batch23WASender}
	guard := opts.Guard
	session := guard.RequireSession()
	threshold := guard.RequirePermission(
		[]auth.Permission{auth.PermThresholdManage})
	billing := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	// Literal logs/retry menang pola lain; file
	// campuran stub 405 mencakup method di luar
	// permukaan Next persis legacy.
	mux.Handle("GET /api/whatsapp/logs",
		session(http.HandlerFunc(api.logsGet)))
	mux.Handle("POST /api/whatsapp/logs",
		session(http.HandlerFunc(api.send)))
	mux.Handle("/api/whatsapp/logs",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("POST /api/whatsapp/logs/retry",
		threshold(http.HandlerFunc(api.retry)))
	mux.Handle("/api/whatsapp/logs/retry",
		methodNotAllowed("POST"))
	mux.Handle("GET /api/whatsapp/recipients",
		session(http.HandlerFunc(api.recipientsGet)))
	mux.Handle("POST /api/whatsapp/recipients",
		threshold(http.HandlerFunc(api.recipientsPost)))
	mux.Handle("/api/whatsapp/recipients",
		methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("PUT /api/whatsapp/recipients/{id}",
		threshold(http.HandlerFunc(api.recipientPut)))
	mux.Handle("DELETE /api/whatsapp/recipients/{id}",
		threshold(http.HandlerFunc(api.recipientDelete)))
	mux.Handle("/api/whatsapp/recipients/{id}",
		methodNotAllowed("PUT, DELETE"))
	mux.Handle("POST /api/whatsapp/send",
		session(http.HandlerFunc(api.send)))
	mux.Handle("/api/whatsapp/send",
		methodNotAllowed("POST"))
	mux.Handle("GET /api/v1/wa/inbox",
		billing(http.HandlerFunc(api.inboxGet)))
	mux.Handle("/api/v1/wa/inbox",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("GET /api/v1/wa/inbox/{id}/media",
		billing(http.HandlerFunc(api.inboxMedia)))
	mux.Handle("/api/v1/wa/inbox/{id}/media",
		methodNotAllowed("GET, HEAD"))
	mux.Handle("POST /api/v1/wa/messages",
		billing(http.HandlerFunc(api.messagesPost)))
	mux.Handle("/api/v1/wa/messages",
		methodNotAllowed("POST"))
	mux.Handle("GET /api/v1/wa/messages/{id}",
		billing(http.HandlerFunc(api.messageGet)))
	mux.Handle("/api/v1/wa/messages/{id}",
		methodNotAllowed("GET, HEAD"))
}

func (api *batch30API) internal50030(w http.ResponseWriter,
	template string, err error) {
	api.logger.Error("batch30 handler gagal", "path",
		template, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx30(r *http.Request, d time.Duration) (
	context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// readObj30 body objek 422 bersama; send memakai
// varian pipih sendiri.
func (api *batch30API) readObj30(w http.ResponseWriter,
	r *http.Request, capBytes int64) (*store.Obj, bool) {
	values, order, isObject, kind, ok := readBatch3Body(
		w, r, capBytes, api.logger, "batch30")
	if !ok {
		return nil, false
	}
	if !isObject {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid input: expected object, received " +
				kind}})
		return nil, false
	}
	return rawMapToObj25(values, order), true
}

// queryLast30 Object.fromEntries(searchParams):
// duplikat terakhir menang, ekstra dibuang pemanggil.
func queryLast30(r *http.Request) map[string]string {
	out := map[string]string{}
	for _, p := range parseRawQuery(r.URL.RawQuery) {
		out[p.key] = p.value
	}
	return out
}

// coerceQuery30 z.coerce.number().int() min/max +
// default; isu field persis nama query.
func coerceQuery30(q map[string]string, field string,
	def, min, max float64) (int64, []fieldIssue25) {
	raw, present := q[field]
	if !present {
		return int64(def), nil
	}
	n, details := coerceIntQuery22(field, raw, min, max,
		true)
	issues := make([]fieldIssue25, len(details))
	for i, d := range details {
		issues[i] = fieldIssue25{d.Field, d.Message}
	}
	return n, issues
}

func boolField30(obj *store.Obj, field string,
	issues *[]fieldIssue25) (*bool, bool) {
	raw, present := obj.Get(field)
	if !present {
		return nil, false
	}
	b, isBool := raw.(bool)
	if !isBool {
		*issues = append(*issues, fieldIssue25{field,
			zodInvalidType("boolean", raw, true)})
		return nil, true
	}
	return &b, true
}

// prefixIssues30 isu objek bersarang -> path titik.
func prefixIssues30(prefix string,
	sub []fieldIssue25) []fieldIssue25 {
	out := make([]fieldIssue25, len(sub))
	for i, is := range sub {
		field := prefix
		if is.field != "" {
			field = prefix + "." + is.field
		}
		out[i] = fieldIssue25{field, is.msg}
	}
	return out
}

// --- #1 GET /api/whatsapp/logs ---

func (api *batch30API) logsGet(w http.ResponseWriter,
	r *http.Request) {
	q := queryLast30(r)
	issues := []fieldIssue25{}
	var status, alertKind, query *string
	if raw, present := q["status"]; present {
		if raw == "pending" || raw == "sent" ||
			raw == "failed" {
			status = &raw
		} else {
			issues = append(issues, fieldIssue25{
				"status", enumMessage([]string{
					"pending", "sent", "failed"})})
		}
	}
	if raw, present := q["alertKind"]; present {
		alertKind = &raw
	}
	if raw, present := q["q"]; present {
		query = &raw
	}
	limit, iss := coerceQuery30(q, "limit", 50, 1, 200)
	issues = append(issues, iss...)
	offset, iss := coerceQuery30(q, "offset", 0, 0, -1)
	issues = append(issues, iss...)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	logs, total, summary, err := api.store.ListWALogs30(
		ctx, status, alertKind, query, limit, offset)
	if err != nil {
		api.internal50030(w, "/api/whatsapp/logs", err)
		return
	}
	if logs == nil {
		logs = []store.WALogRow30{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Logs    []store.WALogRow30   `json:"logs"`
			Total   int64                `json:"total"`
			Summary store.WALogSummary30 `json:"summary"`
		} `json:"data"`
	}{Data: struct {
		Logs    []store.WALogRow30   `json:"logs"`
		Total   int64                `json:"total"`
		Summary store.WALogSummary30 `json:"summary"`
	}{logs, total, summary}})
}

// --- #4 GET /api/whatsapp/recipients ---

func (api *batch30API) recipientsGet(
	w http.ResponseWriter, r *http.Request) {
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	data, err := api.store.ListRecipients30(ctx)
	if err != nil {
		api.internal50030(w, "/api/whatsapp/recipients",
			err)
		return
	}
	if data == nil {
		data = []store.Recipient30{}
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []store.Recipient30 `json:"data"`
	}{data})
}

// recipientFields30 base recipients: name/target/type/
// isActive urutan skema; partial = semua opsional.
func recipientFields30(obj *store.Obj, partial bool,
	issues *[]fieldIssue25) (name, target, typ *string,
	isActive *bool) {
	name, _ = str29(obj, "name", true, 1, 100, nil, "",
		!partial, issues)
	target, _ = str29(obj, "target", true, 1, -1, nil,
		"", !partial, issues)
	if _, present := obj.Get("type"); present ||
		!partial {
		typ = enum29(obj, "type",
			[]string{"individual", "group"}, issues)
	}
	isActive, _ = boolField30(obj, "isActive", issues)
	unknown29(obj, map[string]bool{"name": true,
		"target": true, "type": true,
		"isActive": true}, issues)
	return name, target, typ, isActive
}

func recipientInvalidMsg30(typ string) string {
	if typ == "group" {
		return "ID grup tidak valid."
	}
	return "Nomor telepon tidak valid."
}

// --- #5 POST /api/whatsapp/recipients ---

func (api *batch30API) recipientsPost(
	w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj30(w, r, batch30RecipientsCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	name, target, typ, isActive := recipientFields30(
		obj, false, &issues)
	// superRefine sesudah field+strict persis zod:
	// hanya bila target+type terbaca sah bentuknya.
	if target != nil && typ != nil &&
		store.NormalizeTarget30(*target, *typ) == "" {
		issues = append(issues, fieldIssue25{"target",
			recipientInvalidMsg30(*typ)})
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	row, outcome, err := api.store.CreateRecipient30(
		ctx, *name, *target, *typ, isActive)
	if err != nil {
		api.internal50030(w, "/api/whatsapp/recipients",
			err)
		return
	}
	switch outcome {
	case store.RecipientDup30:
		// 409 berkode VALIDATION_ERROR janggal legacy.
		writeFase1Error(w, http.StatusConflict,
			"VALIDATION_ERROR", "Target sudah terdaftar.")
		return
	case store.RecipientInvalid30:
		writeFase1Error(w,
			http.StatusUnprocessableEntity,
			"VALIDATION_ERROR",
			recipientInvalidMsg30(*typ))
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		Data *store.Recipient30 `json:"data"`
	}{row})
}

// --- #6 PUT /api/whatsapp/recipients/[id] ---

func (api *batch30API) recipientPut(
	w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid UUID"}})
		return
	}
	obj, ok := api.readObj30(w, r, batch30RecipientsCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	name, target, typ, isActive := recipientFields30(
		obj, true, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	row, outcome, err := api.store.UpdateRecipient30(
		ctx, id, store.UpdateRecipientInput30{
			Name: name, Target: target, Type: typ,
			IsActive: isActive})
	if err != nil {
		api.internal50030(w,
			"/api/whatsapp/recipients/{id}", err)
		return
	}
	switch outcome {
	case store.RecipientNotFound30:
		writeFase1Error(w, http.StatusNotFound,
			"NOT_FOUND", "Penerima tidak ditemukan.")
		return
	case store.RecipientDup30:
		writeFase1Error(w, http.StatusConflict,
			"VALIDATION_ERROR", "Target sudah terdaftar.")
		return
	case store.RecipientInvalid30:
		// Tipe efektif (input ?? tersimpan) dari store.
		effType := "individual"
		if row != nil && row.Type != "" {
			effType = row.Type
		} else if typ != nil {
			effType = *typ
		}
		writeFase1Error(w,
			http.StatusUnprocessableEntity,
			"VALIDATION_ERROR",
			recipientInvalidMsg30(effType))
		return
	case store.RecipientEmpty30:
		// Balapan DELETE: data undefined hilang {} 200.
		writeFase1JSON(w, http.StatusOK, struct{}{})
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data *store.Recipient30 `json:"data"`
	}{row})
}

// --- #7 DELETE /api/whatsapp/recipients/[id] ---

func (api *batch30API) recipientDelete(
	w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid UUID"}})
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	deleted, err := api.store.DeleteRecipient30(ctx, id)
	if err != nil {
		api.internal50030(w,
			"/api/whatsapp/recipients/{id}", err)
		return
	}
	if !deleted {
		writeFase1Error(w, http.StatusNotFound,
			"NOT_FOUND", "Penerima tidak ditemukan.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNoContent)
}

// --- mesin kirim langsung #2/#8 + #3 ---

// dispatch30 simulasi/gateway persis Batch 23:
// apiKey kosong/target uji = ok (jeda 50 ms hanya
// jalur send, retry tanpa jeda), selain itu mock
// suntik/dispatchWA23 fonnte.
func (api *batch30API) dispatch30(ctx context.Context,
	target, message string, delay bool) WASendResult23 {
	apiKey := api.env("WHATSAPP_API_KEY")
	if apiKey == "" || target == waTestTarget23 {
		if delay {
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
			}
		}
		return WASendResult23{OK: true}
	}
	if api.sendWA != nil {
		return api.sendWA(ctx, apiKey, target, message)
	}
	return dispatchWA23(ctx, apiKey, target, message)
}

type sendOneResult30 struct {
	ok    bool
	logID string
	err   string
}

// sendOne30 sendWhatsappMessage: insert pending,
// simulasi/dispatch, update hasil. Error DB merambat
// (500 handler; broadcast legacy juga merambat —
// sendWhatsappRequest tanpa allSettled).
func (api *batch30API) sendOne30(ctx context.Context,
	recipientID *string, target, name, message string,
	alertKind *string) (sendOneResult30, error) {
	logID, err := api.store.InsertWALog30(ctx,
		recipientID, target, name, message, alertKind)
	if err != nil {
		return sendOneResult30{}, err
	}
	result := api.dispatch30(ctx, target, message, true)
	errMsg := result.Error
	if !result.OK && errMsg == "" {
		errMsg = "Gagal mengirim."
	}
	if err := api.store.UpdateWALog30(ctx, logID,
		result.OK, errMsg); err != nil {
		return sendOneResult30{}, err
	}
	return sendOneResult30{ok: result.OK, logID: logID,
		err: result.Error}, nil
}

// audit30 recordAudit sanitasi+telan gagal: respons
// tidak berubah, log hanya kelas error.
func (api *batch30API) audit30(ctx context.Context,
	userID, action, target string,
	detail map[string]any) {
	actx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := api.store.RecordAudit30(actx, userID,
		action, target, detail); err != nil {
		api.logger.Error("audit gagal dicatat",
			"action", action,
			"errorClass", fmt.Sprintf("%T", err))
	}
}

// --- #3 POST /api/whatsapp/logs/retry ---

func (api *batch30API) retry(w http.ResponseWriter,
	r *http.Request) {
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx30(r, 175*time.Second)
	defer cancel()
	rows, err := api.store.ListFailedWALogs30(ctx)
	if err != nil {
		api.internal50030(w, "/api/whatsapp/logs/retry",
			err)
		return
	}
	retried, succeeded, failed := 0, 0, 0
	for _, row := range rows {
		result := api.dispatch30(ctx, row.Target,
			row.Msg, false)
		errMsg := result.Error
		if !result.OK && errMsg == "" {
			errMsg = "Gagal mengirim."
		}
		if err := api.store.UpdateRetryWALog30(ctx,
			row.ID, result.OK, errMsg); err != nil {
			api.internal50030(w,
				"/api/whatsapp/logs/retry", err)
			return
		}
		retried++
		if result.OK {
			succeeded++
		} else {
			failed++
		}
	}
	// withAudit legacy: hanya 2xx, detail {method}.
	api.audit30(ctx, userID, "whatsapp-logs-retried",
		"/api/whatsapp/logs/retry",
		map[string]any{"method": "POST"})
	writeFase1JSON(w, http.StatusOK, struct {
		Data struct {
			Retried   int `json:"retried"`
			Succeeded int `json:"succeeded"`
			Failed    int `json:"failed"`
		} `json:"data"`
	}{Data: struct {
		Retried   int `json:"retried"`
		Succeeded int `json:"succeeded"`
		Failed    int `json:"failed"`
	}{retried, succeeded, failed}})
}

// --- #2/#8 POST send + logs (satu handler) ---

func badSend30(w http.ResponseWriter, message string) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{"validation_error", message})
}

type broadcastLog30 struct {
	LogID         string  `json:"logId"`
	Target        string  `json:"target"`
	RecipientName string  `json:"recipientName"`
	OK            bool    `json:"ok"`
	Error         *string `json:"error,omitempty"`
}

func (api *batch30API) send(w http.ResponseWriter,
	r *http.Request) {
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	values, order, isObject, kind, okBody :=
		readBatch3Body(w, r, batch30SendCap,
			api.logger, "batch30")
	if !okBody {
		return
	}
	if !isObject {
		badSend30(w, "Invalid input: expected object, "+
			"received "+kind)
		return
	}
	obj := rawMapToObj25(values, order)
	issues := []fieldIssue25{}
	// message trim 1-2000 pesan kustom.
	var message *string
	if raw, present := obj.Get("message"); !present {
		issues = append(issues, fieldIssue25{"message",
			"Invalid input: expected string, " +
				"received undefined"})
	} else if s, isStr := raw.(string); !isStr {
		issues = append(issues, fieldIssue25{"message",
			zodInvalidType("string", raw, true)})
	} else {
		s = fase1.JSTrim(s)
		if fase1.JSStringLength(s) < 1 {
			issues = append(issues,
				fieldIssue25{"message",
					"Pesan wajib diisi."})
		}
		if fase1.JSStringLength(s) > 2000 {
			issues = append(issues,
				fieldIssue25{"message",
					"Pesan maksimal 2000 karakter."})
		}
		message = &s
	}
	var target *string
	if raw, present := obj.Get("target"); present {
		if s, isStr := raw.(string); !isStr {
			issues = append(issues,
				fieldIssue25{"target",
					zodInvalidType("string", raw, true)})
		} else {
			s = fase1.JSTrim(s)
			if fase1.JSStringLength(s) < 1 {
				issues = append(issues,
					fieldIssue25{"target",
						"Target tidak boleh kosong."})
			}
			target = &s
		}
	}
	var recipientID *string
	if raw, present := obj.Get("recipientId"); present {
		if s, isStr := raw.(string); !isStr {
			issues = append(issues,
				fieldIssue25{"recipientId",
					zodInvalidType("string", raw, true)})
		} else {
			if !zodUUIDRe.MatchString(s) {
				issues = append(issues,
					fieldIssue25{"recipientId",
						"recipientId harus UUID."})
			}
			recipientID = &s
		}
	}
	alertKind, _ := str29(obj, "alertKind", true, 1, 50,
		nil, "", false, &issues)
	broadcast := false
	if b, present := boolField30(obj, "broadcast",
		&issues); present && b != nil {
		broadcast = *b
	}
	// superRefine sesudah field persis zod; kunci asing
	// dibuang (tidak strict).
	if !broadcast && target == nil && recipientID == nil {
		issues = append(issues, fieldIssue25{"target",
			"Isi target atau recipientId, atau set " +
				"broadcast = true."})
	}
	if len(issues) > 0 {
		badSend30(w, issues[0].msg)
		return
	}
	ctx, cancel := ctx30(r, 175*time.Second)
	defer cancel()
	if broadcast {
		recipients, err := api.store.
			ListActiveRecipients30(ctx)
		if err != nil {
			api.internal50030(w, "/api/whatsapp/send", err)
			return
		}
		logs := []broadcastLog30{}
		totalSent := 0
		for _, rec := range recipients {
			id := rec.ID
			res, err := api.sendOne30(ctx, &id,
				rec.Target, rec.Name, *message,
				alertKind)
			if err != nil {
				api.internal50030(w,
					"/api/whatsapp/send", err)
				return
			}
			entry := broadcastLog30{LogID: res.logID,
				Target:        rec.Target,
				RecipientName: rec.Name, OK: res.ok}
			if res.err != "" {
				e := res.err
				entry.Error = &e
			}
			logs = append(logs, entry)
			if res.ok {
				totalSent++
			}
		}
		totalFailed := len(logs) - totalSent
		var alertVal any
		if alertKind != nil {
			alertVal = *alertKind
		}
		api.audit30(ctx, userID, "whatsapp_send",
			"broadcast", map[string]any{
				"alertKind":   alertVal,
				"totalSent":   totalSent,
				"totalFailed": totalFailed})
		writeFase1JSON(w, http.StatusOK, struct {
			OK   bool `json:"ok"`
			Data struct {
				Broadcast   bool             `json:"broadcast"`
				TotalSent   int              `json:"totalSent"`
				TotalFailed int              `json:"totalFailed"`
				Logs        []broadcastLog30 `json:"logs"`
			} `json:"data"`
		}{true, struct {
			Broadcast   bool             `json:"broadcast"`
			TotalSent   int              `json:"totalSent"`
			TotalFailed int              `json:"totalFailed"`
			Logs        []broadcastLog30 `json:"logs"`
		}{true, totalSent, totalFailed, logs}})
		return
	}
	// Single: recipientId wajib ada, target menang
	// tujuan tetapi nama/id log milik penerima.
	effectiveTarget := ""
	if target != nil {
		effectiveTarget = fase1.JSTrim(*target)
	}
	var recipientName *string
	if recipientID != nil {
		rec, err := api.store.GetRecipient30(ctx,
			*recipientID)
		if err != nil {
			api.internal50030(w, "/api/whatsapp/send", err)
			return
		}
		if rec == nil {
			badSend30(w, "Penerima tidak ditemukan.")
			return
		}
		if target == nil {
			effectiveTarget = rec.Target
		}
		recipientName = &rec.Name
	}
	normalized := store.NormalizeTarget30(
		effectiveTarget, "individual")
	if normalized == "" {
		normalized = store.NormalizeTarget30(
			effectiveTarget, "group")
	}
	if normalized == "" {
		badSend30(w,
			"Nomor telepon atau ID grup tidak valid.")
		return
	}
	name := normalized
	if recipientName != nil {
		name = *recipientName
	}
	res, err := api.sendOne30(ctx, recipientID,
		normalized, name, *message, alertKind)
	if err != nil {
		api.internal50030(w, "/api/whatsapp/send", err)
		return
	}
	var alertVal, errVal any
	if alertKind != nil {
		alertVal = *alertKind
	}
	if res.err != "" {
		errVal = res.err
	}
	api.audit30(ctx, userID, "whatsapp_send", normalized,
		map[string]any{"logId": res.logID,
			"alertKind": alertVal, "ok": res.ok,
			"error": errVal})
	// error undefined hilang dari JSON persis legacy;
	// urutan kunci logId,target,message,error.
	if res.err != "" {
		writeFase1JSON(w, http.StatusOK, struct {
			OK   bool `json:"ok"`
			Data struct {
				LogID   string `json:"logId"`
				Target  string `json:"target"`
				Message string `json:"message"`
				Error   string `json:"error"`
			} `json:"data"`
		}{res.ok, struct {
			LogID   string `json:"logId"`
			Target  string `json:"target"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}{res.logID, normalized, *message, res.err}})
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool `json:"ok"`
		Data struct {
			LogID   string `json:"logId"`
			Target  string `json:"target"`
			Message string `json:"message"`
		} `json:"data"`
	}{res.ok, struct {
		LogID   string `json:"logId"`
		Target  string `json:"target"`
		Message string `json:"message"`
	}{res.logID, normalized, *message}})
}

// --- #9 GET /api/v1/wa/inbox ---

func (api *batch30API) inboxGet(w http.ResponseWriter,
	r *http.Request) {
	q := queryLast30(r)
	issues := []fieldIssue25{}
	after, iss := coerceQuery30(q, "after", 0, 0, -1)
	issues = append(issues, iss...)
	limit, iss := coerceQuery30(q, "limit", 50, 1, 100)
	issues = append(issues, iss...)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	data, err := api.store.ListWaInbox30(ctx, after, limit)
	if err != nil {
		api.internal50030(w, "/api/v1/wa/inbox", err)
		return
	}
	if data == nil {
		data = []store.WaInboxRow30{}
	}
	next := after
	if len(data) > 0 {
		next = data[len(data)-1].ID
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data []store.WaInboxRow30 `json:"data"`
		Next int64                `json:"next"`
	}{data, next})
}

// --- #10 GET /api/v1/wa/inbox/[id]/media ---

var (
	mediaBase64Re30 = regexp.MustCompile(
		`^[A-Za-z0-9+/]+={0,2}$`)
	invoiceCodeRe30 = regexp.MustCompile(
		`^[A-Za-z0-9_-]{3,64}$`)
	custIDRe30 = regexp.MustCompile(
		`^[A-Za-z0-9_-]{1,32}$`)
	receiptCodeRe30 = regexp.MustCompile(
		`^[A-Za-z0-9/_.-]{1,40}$`)
)

// encodeURIComponent30 persis JS: tidak meng-escape
// A-Za-z0-9 - _ . ! ~ * ' ( ).
func encodeURIComponent30(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
			c >= '0' && c <= '9' ||
			strings.ContainsRune("-_.!~*'()",
				rune(c)) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (api *batch30API) inboxMedia(w http.ResponseWriter,
	r *http.Request) {
	raw := r.PathValue("id")
	n := fase1.JSNumberString(raw)
	issues := []fieldIssue25{}
	switch {
	case math.IsNaN(n):
		issues = append(issues, fieldIssue25{"",
			"Invalid input: expected number, received NaN"})
	case math.IsInf(n, 1):
		issues = append(issues, fieldIssue25{"",
			"Invalid input: expected number, " +
				"received Infinity"})
	case math.IsInf(n, -1):
		issues = append(issues, fieldIssue25{"",
			"Invalid input: expected number, " +
				"received -Infinity"})
	case n != math.Trunc(n):
		issues = append(issues, fieldIssue25{"",
			"Invalid input: expected int, received number"})
	default:
		if n > 9007199254740991 {
			issues = append(issues, fieldIssue25{"",
				"Too big: expected int to be " +
					"<=9007199254740991"})
		}
		if n <= 0 {
			issues = append(issues, fieldIssue25{"",
				"Too small: expected number to be >0"})
		}
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	media, err := api.store.GetWaInboxMedia30(ctx,
		int64(n))
	if err != nil {
		api.internal50030(w,
			"/api/v1/wa/inbox/{id}/media", err)
		return
	}
	if media == nil {
		writeFase1Error(w, http.StatusNotFound,
			"NOT_FOUND", "Media tidak ditemukan.")
		return
	}
	mime := "application/octet-stream"
	if media.Mime != nil && *media.Mime != "" {
		mime = *media.Mime
	}
	// Mime CRLF/kontrol: konstruksi header legacy
	// melempar -> 500 bersama (Q9 tiru persis).
	if strings.ContainsAny(mime, "\r\n\x00") {
		api.internal50030(w,
			"/api/v1/wa/inbox/{id}/media",
			fmt.Errorf("mime header tidak valid"))
		return
	}
	// Mime kontrol lain (mis. \x01): legacy 500 body
	// kosong + Content-Disposition tetap terkirim.
	for i := 0; i < len(mime); i++ {
		if mime[i] < 0x20 && mime[i] != '\t' || mime[i] == 0x7f {
			if media.FileName != nil && *media.FileName != "" {
				w.Header().Set("Content-Disposition",
					"inline; filename*=UTF-8''"+
						encodeURIComponent30(*media.FileName))
			}
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header()["Content-Type"] = nil
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	// Buffer.from(base64) longgar: karakter invalid
	// diabaikan, padding rusak ditoleransi.
	body := decodeBase64Loose30(media.Base64)
	w.Header().Set("Content-Type", mime)
	if media.FileName != nil && *media.FileName != "" {
		w.Header().Set("Content-Disposition",
			"inline; filename*=UTF-8''"+
				encodeURIComponent30(*media.FileName))
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// decodeBase64Loose30 meniru Buffer.from(s,"base64"):
// buang karakter di luar alfabet, dekode grup 4,
// sisa 2-3 char didekode sebagian, 1 char dibuang.
func decodeBase64Loose30(s string) []byte {
	// Buffer.from: padding pertama mengakhiri data.
	if i := strings.IndexByte(s, '='); i >= 0 {
		s = s[:i]
	}
	var clean []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
			c >= '0' && c <= '9' || c == '+' || c == '/' {
			clean = append(clean, c)
		}
	}
	var out []byte
	for len(clean) >= 4 {
		chunk, err := base64.StdEncoding.DecodeString(
			string(clean[:4]))
		if err != nil {
			break
		}
		out = append(out, chunk...)
		clean = clean[4:]
	}
	if len(clean) == 2 || len(clean) == 3 {
		padded := string(clean) +
			strings.Repeat("=", 4-len(clean))
		if chunk, err := base64.StdEncoding.
			DecodeString(padded); err == nil {
			out = append(out, chunk...)
		}
	}
	return out
}

// --- #12 GET /api/v1/wa/messages/[id] ---

func (api *batch30API) messageGet(w http.ResponseWriter,
	r *http.Request) {
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid UUID"}})
		return
	}
	ctx, cancel := ctx30(r, 12*time.Second)
	defer cancel()
	row, err := api.store.GetWaMessage30(ctx, userID, id)
	if err != nil {
		api.internal50030(w, "/api/v1/wa/messages/{id}",
			err)
		return
	}
	if row == nil {
		writeFase1Error(w, http.StatusNotFound,
			"NOT_FOUND", "Pesan tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data *store.WaMessage30 `json:"data"`
	}{row})
}

// --- #11 POST /api/v1/wa/messages ---

type waSendInput30 struct {
	to      string
	text    *string
	media   *store.WaMediaInput30
	invoice *store.InvoiceRef30
	receipt *store.ReceiptInput30
	ref     *string
}

// nestedObj30 objek bersarang strict: bukan objek =
// isu tipe di path induk.
func nestedObj30(obj *store.Obj, field string,
	issues *[]fieldIssue25) (*store.Obj, bool) {
	raw, present := obj.Get(field)
	if !present {
		return nil, false
	}
	sub, isObj := raw.(*store.Obj)
	if !isObj {
		*issues = append(*issues, fieldIssue25{field,
			zodInvalidType("object", raw, true)})
		return nil, true
	}
	return sub, true
}

// utf16Len30 panjang string JS (code unit UTF-16).
func utf16Len30(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// parsePaidAt30 Date.parse legacy: ISO warisan +
// format bulan-nama/slash longgar (naif = UTC server).
func parsePaidAt30(s string) (time.Time, bool) {
	if t, ok := parseJSDateString22(s); ok {
		return t, true
	}
	trimmed := fase1.JSTrim(s)
	layouts := []string{
		"January 2, 2006 15:04:05", "January 2, 2006 15:04",
		"January 2, 2006", "Jan 2, 2006 15:04:05",
		"Jan 2, 2006 15:04", "Jan 2, 2006",
		"2 January 2006 15:04:05", "2 January 2006",
		"2006/01/02 15:04:05", "2006/01/02",
		"01/02/2006 15:04:05", "01/02/2006",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, trimmed,
			time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (api *batch30API) messagesPost(
	w http.ResponseWriter, r *http.Request) {
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	obj, ok := api.readObj30(w, r, batch30V1SendCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	var in waSendInput30
	// to: transform normalizePhone, gagal isu kustom.
	if raw, present := obj.Get("to"); !present {
		issues = append(issues, fieldIssue25{"to",
			"Invalid input: expected string, " +
				"received undefined"})
	} else if s, isStr := raw.(string); !isStr {
		issues = append(issues, fieldIssue25{"to",
			zodInvalidType("string", raw, true)})
	} else if normalized := store.NormalizePhone30(s); normalized == "" {
		issues = append(issues, fieldIssue25{"to",
			"Nomor HP tidak valid"})
	} else {
		in.to = normalized
	}
	in.text, _ = str29(obj, "text", true, -1, 4000,
		nil, "", false, &issues)
	// media strict.
	if sub, present := nestedObj30(obj, "media",
		&issues); present && sub != nil {
		subIssues := []fieldIssue25{}
		b64, _ := str29(sub, "base64", false, -1, -1,
			mediaBase64Re30,
			"Bukan base64 (tanpa awalan data:)",
			true, &subIssues)
		if b64 != nil && utf16Len30(*b64)*3/4 > 5*1024*1024 {
			subIssues = append(subIssues,
				fieldIssue25{"base64",
					"Media maksimal 5 MB"})
		}
		mime := enum29(sub, "mime", []string{
			"image/jpeg", "image/png", "image/webp",
			"application/pdf"}, &subIssues)
		fileName, _ := str29(sub, "fileName", true, 1,
			120, nil, "", false, &subIssues)
		unknown29(sub, map[string]bool{"base64": true,
			"mime": true, "fileName": true}, &subIssues)
		issues = append(issues,
			prefixIssues30("media", subIssues)...)
		if b64 != nil && mime != nil {
			in.media = &store.WaMediaInput30{
				Base64: *b64, Mime: *mime,
				FileName: fileName}
		}
	}
	// invoice strict + refine code/custId.
	if sub, present := nestedObj30(obj, "invoice",
		&issues); present && sub != nil {
		subIssues := []fieldIssue25{}
		code, _ := str29(sub, "code", false, -1, -1,
			invoiceCodeRe30, "Kode invoice tidak valid",
			false, &subIssues)
		var custID *string
		if raw, has := sub.Get("custId"); has {
			if s, isStr := raw.(string); !isStr {
				subIssues = append(subIssues,
					fieldIssue25{"custId",
						zodInvalidType("string", raw,
							true)})
			} else {
				cut := strings.Split(
					fase1.JSTrim(s), "@")[0]
				if !custIDRe30.MatchString(cut) {
					subIssues = append(subIssues,
						fieldIssue25{"custId",
							"ID pelanggan tidak valid"})
				} else {
					custID = &cut
				}
			}
		}
		var expect *string
		if _, has := sub.Get("expect"); has {
			expect = enum29(sub, "expect",
				[]string{"paid", "unpaid"}, &subIssues)
		}
		unknown29(sub, map[string]bool{"code": true,
			"custId": true, "expect": true}, &subIssues)
		issues = append(issues,
			prefixIssues30("invoice", subIssues)...)
		// Refine invoice sesudah field persis zod:
		// hanya bila objek terbaca (code/custId hasil
		// parse; custId gagal regex = absen di sini,
		// isu field-nya sudah tercatat).
		// Refine zod tetap jalan sesudah unknown-key /
		// custId pipe-regex; tertahan isu code/expect/
		// custId tipe.
		refineOK := true
		for _, is := range subIssues {
			if is.field == "code" || is.field == "expect" ||
				is.field == "custId" &&
					!strings.Contains(is.msg, "ID pelanggan") {
				refineOK = false
			}
		}
		if code == nil && custID == nil && refineOK {
			issues = append(issues, fieldIssue25{
				"invoice",
				"Isi invoice.code atau invoice.custId"})
		}
		in.invoice = &store.InvoiceRef30{Code: code,
			CustID: custID, Expect: expect}
	}
	// receipt strict berlapis.
	if sub, present := nestedObj30(obj, "receipt",
		&issues); present && sub != nil {
		subIssues := []fieldIssue25{}
		kind := "cashier"
		if _, has := sub.Get("kind"); has {
			if k := enum29(sub, "kind",
				[]string{"cashier", "transfer"},
				&subIssues); k != nil {
				kind = *k
			}
		}
		cashier, _ := str29(sub, "cashier", true, -1, 60,
			nil, "", false, &subIssues)
		var company *store.ReceiptCompany30
		if csub, has := nestedObj30(sub, "company",
			&subIssues); has && csub != nil {
			cIssues := []fieldIssue25{}
			cName, _ := str29(csub, "name", true, -1,
				120, nil, "", false, &cIssues)
			cAddr, _ := str29(csub, "address", true, -1,
				240, nil, "", false, &cIssues)
			cPhone, _ := str29(csub, "phone", true, -1,
				40, nil, "", false, &cIssues)
			unknown29(csub, map[string]bool{
				"name": true, "address": true,
				"phone": true}, &cIssues)
			subIssues = append(subIssues,
				prefixIssues30("company", cIssues)...)
			company = &store.ReceiptCompany30{}
			if cName != nil {
				company.Name = *cName
			}
			if cAddr != nil {
				company.Address = *cAddr
			}
			if cPhone != nil {
				company.Phone = *cPhone
			}
		}
		code, _ := str29(sub, "code", true, -1, -1,
			receiptCodeRe30, "No. invoice tidak valid",
			true, &subIssues)
		custName, _ := str29(sub, "custName", true, 1, 80,
			nil, "", true, &subIssues)
		custID, _ := str29(sub, "custId", true, -1, 40,
			nil, "", false, &subIssues)
		packageName, _ := str29(sub, "packageName", true,
			-1, 80, nil, "", false, &subIssues)
		var amount int64
		if raw, has := sub.Get("amount"); !has {
			subIssues = append(subIssues,
				fieldIssue25{"amount",
					"Invalid input: expected number, " +
						"received undefined"})
		} else if n, isNum := raw.(float64); !isNum {
			subIssues = append(subIssues,
				fieldIssue25{"amount",
					zodInvalidType("number", raw, true)})
		} else {
			switch {
			case math.IsNaN(n):
				subIssues = append(subIssues,
					fieldIssue25{"amount",
						"Invalid input: expected " +
							"number, received NaN"})
			case math.IsInf(n, 0):
				recv := "Infinity"
				if n < 0 {
					recv = "-Infinity"
				}
				subIssues = append(subIssues,
					fieldIssue25{"amount",
						"Invalid input: expected " +
							"number, received " + recv})
			case n != math.Trunc(n):
				subIssues = append(subIssues,
					fieldIssue25{"amount",
						"Invalid input: expected int, " +
							"received number"})
			default:
				if n > 9007199254740991 {
					subIssues = append(subIssues,
						fieldIssue25{"amount",
							"Too big: expected int to " +
								"be <=9007199254740991"})
				}
				if n < -9007199254740991 {
					subIssues = append(subIssues,
						fieldIssue25{"amount",
							"Too small: expected int " +
								"to be >=-9007199254740991"})
				}
				if n < 0 {
					subIssues = append(subIssues,
						fieldIssue25{"amount",
							"Too small: expected " +
								"number to be >=0"})
				}
				if n > 100000000 {
					subIssues = append(subIssues,
						fieldIssue25{"amount",
							"Too big: expected number " +
								"to be <=100000000"})
				}
				amount = int64(n)
			}
		}
		var paidAt time.Time
		if raw, has := sub.Get("paidAt"); !has {
			subIssues = append(subIssues,
				fieldIssue25{"paidAt",
					"Invalid input: expected string, " +
						"received undefined"})
		} else if s, isStr := raw.(string); !isStr {
			subIssues = append(subIssues,
				fieldIssue25{"paidAt",
					zodInvalidType("string", raw, true)})
		} else if t, okDate := parsePaidAt30(s); !okDate {
			subIssues = append(subIssues,
				fieldIssue25{"paidAt",
					"Waktu bayar tidak valid"})
		} else {
			paidAt = t
		}
		method, _ := str29(sub, "method", true, -1, 40,
			nil, "", false, &subIssues)
		unknown29(sub, map[string]bool{"kind": true,
			"cashier": true, "company": true,
			"code": true, "custName": true,
			"custId": true, "packageName": true,
			"amount": true, "paidAt": true,
			"method": true}, &subIssues)
		issues = append(issues,
			prefixIssues30("receipt", subIssues)...)
		rec := &store.ReceiptInput30{Kind: kind,
			Company: company, Amount: amount,
			PaidAt: paidAt, PackageName: packageName}
		if cashier != nil {
			rec.Cashier = *cashier
		}
		if code != nil {
			rec.Code = *code
		}
		if custName != nil {
			rec.CustName = *custName
		}
		if custID != nil {
			rec.CustID = *custID
		}
		if method != nil {
			rec.Method = *method
		}
		in.receipt = rec
	}
	in.ref, _ = str29(obj, "ref", true, 1, 100, nil, "",
		false, &issues)
	unknown29(obj, map[string]bool{"to": true,
		"text": true, "media": true, "invoice": true,
		"receipt": true, "ref": true}, &issues)
	// Refine akar sesudah field+strict persis zod:
	// tidak jalan bila ada isu field/strict/refine
	// bersarang (korpus zod v4).
	hasText := in.text != nil && *in.text != ""
	_, hasMedia := obj.Get("media")
	_, hasInvoice := obj.Get("invoice")
	_, hasReceipt := obj.Get("receipt")
	onlyUnknown := true
	for _, is := range issues {
		if !(is.field == "" &&
			strings.HasPrefix(is.msg, "Unrecognized key")) {
			onlyUnknown = false
		}
	}
	if onlyUnknown && !hasText && !hasMedia &&
		!hasInvoice && !hasReceipt {
		issues = append(issues, fieldIssue25{"text",
			"Isi text, media, invoice, atau receipt"})
	}
	count := 0
	for _, has := range []bool{hasMedia, hasInvoice,
		hasReceipt} {
		if has {
			count++
		}
	}
	if onlyUnknown && count > 1 {
		issues = append(issues, fieldIssue25{"invoice",
			"Pilih salah satu: media, invoice, atau " +
				"receipt"})
	}
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx30(r, 85*time.Second)
	defer cancel()
	// Dedupe receipt dulu sebelum upsert/antre (Q3).
	if in.receipt != nil {
		var custPtr *string
		if in.receipt.CustID != "" {
			custPtr = &in.receipt.CustID
		}
		dup, err := api.store.FindDupReceipt30(ctx,
			in.receipt.Code, custPtr,
			in.receipt.Amount, in.to)
		if err != nil {
			api.internal50030(w, "/api/v1/wa/messages",
				err)
			return
		}
		if dup != nil {
			writeFase1JSON(w, http.StatusAccepted,
				struct {
					Data struct {
						ID           string `json:"id"`
						Deduplicated bool   `json:"deduplicated"`
						Image        string `json:"image"`
					} `json:"data"`
				}{Data: struct {
					ID           string `json:"id"`
					Deduplicated bool   `json:"deduplicated"`
					Image        string `json:"image"`
				}{dup.ID, true,
					"bukti lunas sudah terkirim " +
						"sebelumnya (" + dup.Code + ")"}})
			return
		}
	}
	var caption *string
	var imgCode, imgB64, imgSkip *string
	hasImg := false
	if in.receipt != nil {
		msg, err := api.store.ReceiptMessage30(ctx,
			*in.receipt, in.to, userID)
		if err != nil {
			api.internal50030(w, "/api/v1/wa/messages",
				err)
			return
		}
		caption = &msg.Caption
		hasImg = true
		if msg.Skip != "" {
			imgSkip = &msg.Skip
		} else {
			imgCode, imgB64 = &msg.Code, &msg.Base64
		}
	} else if in.invoice != nil {
		img, err := api.store.InvoiceImage30(ctx,
			*in.invoice)
		if err != nil {
			api.internal50030(w, "/api/v1/wa/messages",
				err)
			return
		}
		hasImg = true
		if img.Skip != "" {
			imgSkip = &img.Skip
		} else {
			imgCode, imgB64 = &img.Code, &img.Base64
		}
	}
	text := in.text
	if text == nil || *text == "" {
		if caption != nil {
			text = caption
		}
	}
	if imgSkip != nil && (text == nil || *text == "") {
		writeFase1Error(w,
			http.StatusUnprocessableEntity,
			"INVOICE_IMAGE_SKIPPED", *imgSkip)
		return
	}
	var media *store.WaMediaInput30
	if imgB64 != nil {
		fn := "invoice-" + strings.ReplaceAll(
			*imgCode, "/", "-") + ".png"
		media = &store.WaMediaInput30{Base64: *imgB64,
			Mime: "image/png", FileName: &fn}
	}
	textStr := ""
	if text != nil {
		textStr = *text
	}
	together := media != nil &&
		fase1.JSStringLength(textStr) <= 1024
	var data *store.WaMessage30
	if textStr != "" || in.media != nil || together {
		queueMedia := in.media
		if together {
			queueMedia = media
		}
		var err error
		data, err = api.store.QueueWaMessage30(ctx,
			userID, in.to, text, queueMedia, in.ref)
		if err != nil {
			api.internal50030(w, "/api/v1/wa/messages",
				err)
			return
		}
	}
	var image any
	switch {
	case !hasImg:
		image = nil
	case imgSkip != nil:
		image = *imgSkip
	case together:
		image = data.ID
	default:
		second, err := api.store.QueueWaMessage30(ctx,
			userID, in.to, nil, media, in.ref)
		if err != nil {
			api.internal50030(w, "/api/v1/wa/messages",
				err)
			return
		}
		image = second.ID
	}
	// data {...statusColumns, id, image} urutan legacy;
	// data null (gambar saja teks panjang) = {id,image}.
	if data == nil {
		writeFase1JSON(w, http.StatusAccepted, struct {
			Data struct {
				ID    any `json:"id"`
				Image any `json:"image"`
			} `json:"data"`
		}{Data: struct {
			ID    any `json:"id"`
			Image any `json:"image"`
		}{image, image}})
		return
	}
	writeFase1JSON(w, http.StatusAccepted, struct {
		Data struct {
			ID        string  `json:"id"`
			To        string  `json:"to"`
			Ref       *string `json:"ref"`
			Status    string  `json:"status"`
			Error     *string `json:"error"`
			CreatedAt string  `json:"createdAt"`
			SentAt    *string `json:"sentAt"`
			Image     any     `json:"image"`
		} `json:"data"`
	}{Data: struct {
		ID        string  `json:"id"`
		To        string  `json:"to"`
		Ref       *string `json:"ref"`
		Status    string  `json:"status"`
		Error     *string `json:"error"`
		CreatedAt string  `json:"createdAt"`
		SentAt    *string `json:"sentAt"`
		Image     any     `json:"image"`
	}{data.ID, data.To, data.Ref, data.Status,
		data.Error, data.CreatedAt, data.SentAt, image}})
}
