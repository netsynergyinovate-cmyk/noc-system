package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 29 bot mutasi non-inbound 11 endpoint Jalur A
// (flag/Q di store bot_write_batch29.go): guard
// sebelum baca body/validasi/DB, cpe:manage 9
// (audit/history/inbox/notices/outbox/retry/phones
// POST+DELETE/sessions), billing:manage 2 (receipts,
// settings) persis legacy, api-key read ditolak
// mutasi guard fondasi, 401/403 mendahului 415/400/
// 422. Proxy Next sisipan per-method mutasi saja, GET
// Batch 28 file campuran utuh, 502 tanpa fallback/
// retry, status sah Go diteruskan. Cap 16 KiB grup
// kecil, 8 MiB query (inbox media sah), retry/DELETE
// body dibuang proxy; timeout proxy 15 dtk ctx Go 12.
// Audit 5 ada 6 nol non-transaksional apa adanya
// (store), header akhir private,no-store semua.
// Log hanya templat path + kelas error, nol PII.

const (
	batch29BodyCap = 16 * 1024
	// Gerbang drill Q7: caption notices sah 2000 code
	// point astral ter-escape JSON +-24 KiB > 16 KiB
	// (legacy nol cap); notices 32 KiB selaras proxy.
	batch29NoticesCap = 32 * 1024
	batch29QueryCap   = 8 * 1024 * 1024
)

type Batch29Store interface {
	BotAudit29(ctx context.Context, userID, action,
		target string, detail any,
		detailLoneSurrogate bool) error
	AppendHistory29(ctx context.Context, phone,
		text string, textLoneSurrogate bool) error
	SaveInbox29(ctx context.Context,
		in store.InboxInput29) (int64, error)
	MarkNotice29(ctx context.Context, invoiceCode, kind,
		phone, caption string,
		captionLoneSurrogate bool) (bool, error)
	MarkOutbox29(ctx context.Context, id string, ok bool,
		errText *string) (*string, error)
	RetryOutbox29(ctx context.Context,
		userID string) (int, error)
	AddPhone29(ctx context.Context, code,
		phone string) (store.AddPhoneResult29, error)
	RemovePhone29(ctx context.Context, phone,
		userID string) (bool, error)
	ResendReceipt29(ctx context.Context, code,
		userID string) (*store.ResendReceipt29, error)
	SetSessionPause29(ctx context.Context, phone, action,
		userID string) (store.SessionPause29, error)
	SetBotSetting29(ctx context.Context, key, value,
		userID string,
		valueLoneSurrogate bool) (store.BotSettings28, error)
}

type batch29API struct {
	store  Batch29Store
	guard  *Guard
	logger *slog.Logger
}

func registerBatch29(mux *http.ServeMux, opts Options) {
	api := &batch29API{store: opts.Batch29,
		guard: opts.Guard, logger: batch2Logger(opts)}
	guard := opts.Guard
	billing := guard.RequirePermission(
		[]auth.Permission{auth.PermBillingManage})
	cpe := guard.RequirePermission(
		[]auth.Permission{auth.PermCPEManage})
	mux.Handle("POST /api/bot/audit",
		cpe(http.HandlerFunc(api.audit)))
	mux.Handle("POST /api/bot/history",
		cpe(http.HandlerFunc(api.history)))
	mux.Handle("POST /api/bot/inbox",
		cpe(http.HandlerFunc(api.inbox)))
	mux.Handle("POST /api/bot/invoices/notices",
		cpe(http.HandlerFunc(api.notices)))
	mux.Handle("POST /api/bot/outbox",
		cpe(http.HandlerFunc(api.outbox)))
	mux.Handle("POST /api/bot/outbox/retry",
		cpe(http.HandlerFunc(api.outboxRetry)))
	mux.Handle("POST /api/bot/phones",
		cpe(http.HandlerFunc(api.phonesPost)))
	mux.Handle("DELETE /api/bot/phones",
		cpe(http.HandlerFunc(api.phonesDelete)))
	mux.Handle("POST /api/bot/receipts",
		billing(http.HandlerFunc(api.receipts)))
	mux.Handle("POST /api/bot/sessions",
		cpe(http.HandlerFunc(api.sessions)))
	mux.Handle("PUT /api/bot/settings",
		billing(http.HandlerFunc(api.settings)))
	// Stub 405 file mutasi-saja persis permukaan Next;
	// file campuran stub Batch 28 sudah mencakup
	// method lain (GET/HEAD + mutasi ini).
	mux.Handle("/api/bot/audit", methodNotAllowed("POST"))
	mux.Handle("/api/bot/history", methodNotAllowed("POST"))
	mux.Handle("/api/bot/inbox", methodNotAllowed("POST"))
	mux.Handle("/api/bot/outbox/retry",
		methodNotAllowed("POST"))
}

func (api *batch29API) internal50029(w http.ResponseWriter,
	template string, err error) {
	api.logger.Error("batch29 handler gagal", "path",
		template, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

func ctx29(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 12*time.Second)
}

func (api *batch29API) readObj29(w http.ResponseWriter,
	r *http.Request, capBytes int64) (*store.Obj, bool) {
	obj, _, ok := api.readObj29Raw(w, r, capBytes)
	return obj, ok
}

func (api *batch29API) readObj29Raw(w http.ResponseWriter,
	r *http.Request, capBytes int64) (*store.Obj,
	map[string]json.RawMessage, bool) {
	values, order, isObject, kind, ok := readBatch3Body(
		w, r, capBytes, api.logger, "batch29")
	if !ok {
		return nil, nil, false
	}
	if !isObject {
		writeDetails25(w, []fieldIssue25{{"",
			"Invalid input: expected object, received " + kind}})
		return nil, nil, false
	}
	return rawMapToObj25(values, order), values, true
}

// rawLoneSurrogate29 mendeteksi escape \\uD800-DFFF tak
// berpasangan di raw JSON field (decode Go mengubahnya
// jadi U+FFFD, legacy jsonb menolaknya 500). limitUnits
// >=0: hanya lone di dalam slice(0,limitUnits) UTF-16
// string field itu (history/caption); -1: di mana pun
// (detail audit/value settings).
func rawLoneSurrogate29(raw json.RawMessage, limitUnits int) bool {
	units := 0
	inStr := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !inStr {
			if c == '"' {
				inStr = true
				units = 0
			}
			continue
		}
		if c == '"' {
			inStr = false
			continue
		}
		if c == '\\' && i+1 < len(raw) {
			if raw[i+1] == 'u' && i+5 < len(raw) {
				v, err := strconv.ParseUint(
					string(raw[i+2:i+6]), 16, 32)
				if err == nil {
					if v >= 0xD800 && v <= 0xDBFF {
						// High: wajib diikuti low escape.
						if i+11 < len(raw) &&
							raw[i+6] == '\\' && raw[i+7] == 'u' {
							v2, err2 := strconv.ParseUint(
								string(raw[i+8:i+12]), 16, 32)
							if err2 == nil && v2 >= 0xDC00 &&
								v2 <= 0xDFFF {
								units += 2
								i += 11
								continue
							}
						}
						if limitUnits < 0 || units < limitUnits {
							return true
						}
					} else if v >= 0xDC00 && v <= 0xDFFF {
						if limitUnits < 0 || units < limitUnits {
							return true
						}
					}
					units++
					i += 5
					continue
				}
			}
			units++
			i++
			continue
		}
		// Byte UTF-8: hitung code unit per rune awal.
		if c&0xC0 != 0x80 {
			if c >= 0xF0 {
				units += 2
			} else {
				units++
			}
		}
	}
	return false
}

// jsNumber29 Number(string) JS untuk refine send_hours:
// ""=0, heksadesimal/biner/oktal, Infinity, sisanya
// ParseFloat; gagal = NaN (perbandingan refine false).
func jsNumber29(s string) float64 {
	t := fase1.JSTrim(s)
	if t == "" {
		return 0
	}
	if t == "Infinity" || t == "+Infinity" {
		return math.Inf(1)
	}
	if t == "-Infinity" {
		return math.Inf(-1)
	}
	for _, p := range []struct {
		prefix string
		base   int
	}{{"0x", 16}, {"0X", 16}, {"0b", 2}, {"0B", 2},
		{"0o", 8}, {"0O", 8}} {
		if strings.HasPrefix(t, p.prefix) {
			v, err := strconv.ParseUint(t[2:], p.base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(v)
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

var (
	phoneRe29       = regexp.MustCompile(`^\d{8,15}$`)
	auditActionRe29 = regexp.MustCompile(`^tg_[a-z_]{2,40}$`)
	invoiceRe29     = regexp.MustCompile(`^[A-Za-z0-9_-]{3,64}$`)
	receiptCodeRe29 = regexp.MustCompile(`^[A-Za-z0-9/_.-]{1,40}$`)
	base64Re29      = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	sendHoursRe29   = regexp.MustCompile(`^\d{1,2}-\d{1,2}$`)
)

// str29 z.string trim opsional min/max code point +
// regex pesan kustom; urutan isu zod: min/max lalu
// regex sesuai rantai validator (trim dulu).
func str29(obj *store.Obj, field string, trim bool,
	minLen, maxLen int, re *regexp.Regexp, reMsg string,
	required bool, issues *[]fieldIssue25) (*string, bool) {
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
		*issues = append(*issues, fieldIssue25{field,
			fmt.Sprintf("Too small: expected string to have >=%d characters", minLen)})
	}
	if maxLen >= 0 && fase1.JSStringLength(s) > maxLen {
		*issues = append(*issues, fieldIssue25{field,
			fmt.Sprintf("Too big: expected string to have <=%d characters", maxLen)})
	}
	if re != nil && !re.MatchString(s) {
		*issues = append(*issues, fieldIssue25{field, reMsg})
	}
	return &s, true
}

func unknown29(obj *store.Obj, known map[string]bool,
	issues *[]fieldIssue25) {
	if unknown := unknownKeys25(obj, known); len(unknown) > 0 {
		*issues = append(*issues, fieldIssue25{"",
			unrecognizedMsg25(unknown)})
	}
}

func enum29(obj *store.Obj, field string, options []string,
	issues *[]fieldIssue25) *string {
	raw, _ := obj.Get(field)
	s, isStr := raw.(string)
	if isStr {
		for _, o := range options {
			if s == o {
				return &s
			}
		}
	}
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = strconv.Quote(o)
	}
	*issues = append(*issues, fieldIssue25{field,
		"Invalid option: expected one of " +
			strings.Join(quoted, "|")})
	return nil
}

func actor29(w http.ResponseWriter, r *http.Request) (string, bool) {
	actor, ok := ActorFromContext(r.Context())
	if !ok {
		writeFase1Error(w, http.StatusInternalServerError,
			"INTERNAL_ERROR", "Something went wrong. Try again.")
		return "", false
	}
	return actor.UserID, true
}

// --- #1 audit ---

func (api *batch29API) audit(w http.ResponseWriter, r *http.Request) {
	obj, rawVals, ok := api.readObj29Raw(w, r, batch29QueryCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	action, _ := str29(obj, "action", false, -1, -1,
		auditActionRe29, "Aksi tidak valid", true, &issues)
	target, _ := str29(obj, "target", true, 1, 120,
		nil, "", true, &issues)
	detail := store.NewObj()
	if raw, present := obj.Get("detail"); present {
		rec, isObj := raw.(*store.Obj)
		if !isObj {
			issues = append(issues, fieldIssue25{"detail",
				"Invalid input: expected record, received " +
					jsKindOf(raw, true)})
		} else {
			detail = rec
			for _, k := range jsObjectKeyOrder(rec.Keys()) {
				v, _ := rec.Get(k)
				switch val := v.(type) {
				case string:
					if fase1.JSStringLength(val) > 300 {
						issues = append(issues, fieldIssue25{
							"detail." + k,
							"Too big: expected string to have <=300 characters"})
					}
				case float64:
					if math.IsNaN(val) || math.IsInf(val, 0) {
						issues = append(issues, fieldIssue25{
							"detail." + k, "Invalid input"})
					}
				case bool:
				default:
					issues = append(issues, fieldIssue25{
						"detail." + k, "Invalid input"})
				}
			}
		}
	}
	unknown29(obj, map[string]bool{
		"action": true, "target": true, "detail": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	if err := api.store.BotAudit29(ctx, userID, *action,
		*target, detail,
		rawLoneSurrogate29(rawVals["detail"], -1)); err != nil {
		api.internal50029(w, "/api/bot/audit", err)
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		OK bool `json:"ok"`
	}{true})
}

// --- #2 history ---

func (api *batch29API) history(w http.ResponseWriter, r *http.Request) {
	obj, rawVals, ok := api.readObj29Raw(w, r, batch29QueryCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	text, _ := str29(obj, "text", false, 1, 4000,
		nil, "", true, &issues)
	unknown29(obj, map[string]bool{
		"phone": true, "text": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	if err := api.store.AppendHistory29(ctx, *phone, *text,
		rawLoneSurrogate29(rawVals["text"], 500)); err != nil {
		api.internal50029(w, "/api/bot/history", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

// --- #3 inbox ---

func (api *batch29API) inbox(w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj29(w, r, batch29QueryCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	name, _ := str29(obj, "name", false, -1, 100,
		nil, "", false, &issues)
	text, _ := str29(obj, "text", false, -1, 4000,
		nil, "", true, &issues)
	media, _ := str29(obj, "mediaBase64", false, -1, -1,
		base64Re29, "Bukan base64 (tanpa awalan data:)",
		false, &issues)
	if media != nil &&
		math.Floor(float64(len(*media))*3/4) > 5*1024*1024 {
		issues = append(issues, fieldIssue25{"mediaBase64",
			"Media maksimal 5 MB"})
	}
	mime, _ := str29(obj, "mediaMime", false, -1, 100,
		nil, "", false, &issues)
	fileName, _ := str29(obj, "fileName", false, -1, 120,
		nil, "", false, &issues)
	unknown29(obj, map[string]bool{
		"phone": true, "name": true, "text": true,
		"mediaBase64": true, "mediaMime": true,
		"fileName": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	id, err := api.store.SaveInbox29(ctx, store.InboxInput29{
		Phone: *phone, Name: name, Text: *text,
		MediaBase64: media, MediaMime: mime,
		FileName: fileName})
	if err != nil {
		api.internal50029(w, "/api/bot/inbox", err)
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		ID int64 `json:"id"`
	}{id})
}

// --- #4 notices ---

func (api *batch29API) notices(w http.ResponseWriter, r *http.Request) {
	obj, rawVals, ok := api.readObj29Raw(w, r, batch29NoticesCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	code, _ := str29(obj, "invoiceCode", false, -1, -1,
		invoiceRe29, "Kode invoice tidak valid", true, &issues)
	kind := enum29(obj, "kind",
		[]string{"reminder", "paid"}, &issues)
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	caption, _ := str29(obj, "caption", false, 1, 2000,
		nil, "", true, &issues)
	unknown29(obj, map[string]bool{
		"invoiceCode": true, "kind": true, "phone": true,
		"caption": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	marked, err := api.store.MarkNotice29(ctx, *code,
		*kind, *phone, *caption,
		rawLoneSurrogate29(rawVals["caption"], 500))
	if err != nil {
		api.internal50029(w, "/api/bot/invoices/notices", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{marked})
}

// --- #5 outbox ---

func (api *batch29API) outbox(w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj29(w, r, batch29BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	id, _ := str29(obj, "id", false, -1, -1,
		nil, "", true, &issues)
	if id != nil && !uuidRe26.MatchString(*id) {
		issues = append(issues, fieldIssue25{"id", "Invalid UUID"})
	}
	var okVal *bool
	if raw, present := obj.Get("ok"); !present {
		issues = append(issues, fieldIssue25{"ok",
			"Invalid input: expected boolean, received undefined"})
	} else if b, isBool := raw.(bool); isBool {
		okVal = &b
	} else {
		issues = append(issues, fieldIssue25{"ok",
			zodInvalidType("boolean", raw, true)})
	}
	errText, _ := str29(obj, "error", false, -1, 500,
		nil, "", false, &issues)
	unknown29(obj, map[string]bool{
		"id": true, "ok": true, "error": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	status, err := api.store.MarkOutbox29(ctx, *id,
		*okVal, errText)
	if err != nil {
		api.internal50029(w, "/api/bot/outbox", err)
		return
	}
	if status == nil {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Pesan tidak ada di antrean.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Status string `json:"status"`
	}{*status})
}

// --- #6 outbox/retry (tanpa body/validator) ---

func (api *batch29API) outboxRetry(w http.ResponseWriter, r *http.Request) {
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	count, err := api.store.RetryOutbox29(ctx, userID)
	if err != nil {
		api.internal50029(w, "/api/bot/outbox/retry", err)
		return
	}
	writeData28(w, struct {
		Count int `json:"count"`
	}{count})
}

// --- #7 phones POST ---

func (api *batch29API) phonesPost(w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj29(w, r, batch29BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	code, _ := str29(obj, "code", true, 2, 64,
		nil, "", true, &issues)
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	unknown29(obj, map[string]bool{
		"code": true, "phone": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	res, err := api.store.AddPhone29(ctx, *code, *phone)
	if err != nil {
		api.internal50029(w, "/api/bot/phones", err)
		return
	}
	if !res.Found {
		writeFase1Error(w, http.StatusNotFound,
			"CUSTOMER_NOT_FOUND",
			"ID pelanggan "+*code+
				" tidak ditemukan (atau ambigu).")
		return
	}
	if !res.OK {
		if res.Reason == "full" {
			writeFase1Error(w, http.StatusConflict,
				"QUOTA_FULL", "Akun ini sudah punya 3 nomor.")
		} else {
			writeFase1Error(w, http.StatusConflict,
				"PHONE_TAKEN",
				"Nomor ini sudah terhubung ke akun lain.")
		}
		return
	}
	writeFase1JSON(w, http.StatusCreated, struct {
		Data struct {
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"data"`
	}{Data: struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}{res.Name, res.Role}})
}

// --- #8 phones DELETE (query saja, body diabaikan) ---

func (api *batch29API) phonesDelete(w http.ResponseWriter, r *http.Request) {
	raw := queryFirst28(r, "phone")
	if raw == nil {
		writeDetails25(w, []fieldIssue25{{"phone",
			"Invalid input: expected string, received null"}})
		return
	}
	if !phoneRe29.MatchString(*raw) {
		writeDetails25(w, []fieldIssue25{{"phone",
			"Nomor tidak valid"}})
		return
	}
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	removed, err := api.store.RemovePhone29(ctx, *raw, userID)
	if err != nil {
		api.internal50029(w, "/api/bot/phones", err)
		return
	}
	if !removed {
		writeFase1Error(w, http.StatusNotFound,
			"PHONE_NOT_FOUND",
			"Nomor tidak terdaftar di akun mana pun.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
	}{true})
}

// --- #9 receipts ---

func (api *batch29API) receipts(w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj29(w, r, batch29BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	code, _ := str29(obj, "code", false, -1, -1,
		receiptCodeRe29, "No. invoice tidak valid",
		true, &issues)
	unknown29(obj, map[string]bool{"code": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	data, err := api.store.ResendReceipt29(ctx, *code, userID)
	if err != nil {
		api.internal50029(w, "/api/bot/receipts", err)
		return
	}
	if data == nil {
		writeFase1Error(w, http.StatusNotFound,
			"RECEIPT_NOT_FOUND", "Struk tidak ditemukan.")
		return
	}
	writeFase1JSON(w, http.StatusAccepted, struct {
		Data *store.ResendReceipt29 `json:"data"`
	}{data})
}

// --- #10 sessions ---

func (api *batch29API) sessions(w http.ResponseWriter, r *http.Request) {
	obj, ok := api.readObj29(w, r, batch29BodyCap)
	if !ok {
		return
	}
	issues := []fieldIssue25{}
	phone, _ := str29(obj, "phone", false, -1, -1,
		phoneRe29, "Nomor tidak valid", true, &issues)
	action := enum29(obj, "action",
		[]string{"pause", "resume"}, &issues)
	unknown29(obj, map[string]bool{
		"phone": true, "action": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	data, err := api.store.SetSessionPause29(ctx, *phone,
		*action, userID)
	if err != nil {
		api.internal50029(w, "/api/bot/sessions", err)
		return
	}
	writeData28(w, data)
}

// --- #11 settings (discriminated union key) ---

func (api *batch29API) settings(w http.ResponseWriter, r *http.Request) {
	obj, rawVals, ok := api.readObj29Raw(w, r, batch29BodyCap)
	if !ok {
		return
	}
	rawKey, _ := obj.Get("key")
	key, isStr := rawKey.(string)
	if !isStr || (key != "brand" && key != "send_hours") {
		writeDetails25(w, []fieldIssue25{{"key",
			"Invalid discriminator value. Expected 'brand' | 'send_hours'"}})
		return
	}
	issues := []fieldIssue25{}
	var value *string
	if key == "brand" {
		value, _ = str29(obj, "value", true, -1, 60,
			nil, "", true, &issues)
	} else {
		value, _ = str29(obj, "value", true, -1, -1,
			sendHoursRe29,
			"Format jam: mulai-selesai, mis. 8-20",
			true, &issues)
		// Refine zod legacy selalu jalan dengan semantik
		// JS: [a,b]=split("-").map(Number), b absen =
		// undefined (perbandingan false), segmen ketiga
		// diabaikan (korpus gerbang Batch 29).
		if value != nil {
			parts := strings.Split(*value, "-")
			a := jsNumber29(parts[0])
			b := math.NaN()
			if len(parts) > 1 {
				b = jsNumber29(parts[1])
			}
			valid := a >= 0 && b <= 24 && a < b
			if !valid {
				issues = append(issues, fieldIssue25{"value",
					"Jam mulai harus lebih kecil dari jam selesai (0-24)"})
			}
		}
	}
	unknown29(obj, map[string]bool{
		"key": true, "value": true}, &issues)
	if len(issues) > 0 {
		writeDetails25(w, issues)
		return
	}
	userID, ok := actor29(w, r)
	if !ok {
		return
	}
	ctx, cancel := ctx29(r)
	defer cancel()
	data, err := api.store.SetBotSetting29(ctx, key,
		*value, userID,
		rawLoneSurrogate29(rawVals["value"], -1))
	if err != nil {
		api.internal50029(w, "/api/bot/settings", err)
		return
	}
	writeData28(w, data)
}
