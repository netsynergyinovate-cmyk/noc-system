package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Batch 3 thresholds 3 endpoint Jalur A. Pesan handler persis legacy
// (Inggris zod/readJson + Indonesia service), guard Batch 1 tetap
// Indonesia. Audit dobel dipertahankan: service in-tx (store) +
// WithAudit kebab sesudah 2xx. Bug offline tanpa threshold ditiru
// (Q1): 422 tanpa details dari lapis service.

const thresholdsBodyCap = 16 << 10

type ThresholdsStore interface {
	GetThresholds(ctx context.Context) (store.ThresholdValues, error)
	UpdateThresholds(ctx context.Context, actorID string, patch store.ThresholdPatch) (store.ThresholdValues, error)
	ResetThresholds(ctx context.Context, actorID string) (store.ThresholdValues, error)
}

type thresholdsAPI struct {
	store  ThresholdsStore
	logger *slog.Logger
}

func registerThresholds(mux *http.ServeMux, opts Options) {
	api := &thresholdsAPI{store: opts.Thresholds, logger: batch2Logger(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/thresholds", guard.RequireSession()(http.HandlerFunc(api.get)))
	mux.Handle("PUT /api/thresholds",
		guard.RequirePermission([]auth.Permission{auth.PermThresholdManage})(
			guard.WithAudit(AuditOptions{Action: "threshold-changed"})(
				http.HandlerFunc(api.update))))
	mux.Handle("DELETE /api/thresholds",
		guard.RequirePermission([]auth.Permission{auth.PermThresholdManage})(
			guard.WithAudit(AuditOptions{Action: "threshold-reset"})(
				http.HandlerFunc(api.reset))))
	mux.Handle("/api/thresholds", methodNotAllowed("GET, HEAD, PUT, DELETE"))
}

func (api *thresholdsAPI) internalError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("thresholds handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

type ruleJSON struct {
	Threshold  *float64 `json:"threshold"`
	ForSeconds int      `json:"forSeconds"`
}

type thresholdsJSON struct {
	Queue   ruleJSON `json:"queue"`
	CPU     ruleJSON `json:"cpu"`
	Port    ruleJSON `json:"port"`
	Optical ruleJSON `json:"optical"`
	Offline ruleJSON `json:"offline"`
}

func toThresholdsJSON(v store.ThresholdValues) thresholdsJSON {
	conv := func(r store.RuleValues) ruleJSON {
		return ruleJSON{Threshold: r.Threshold, ForSeconds: r.ForSeconds}
	}
	return thresholdsJSON{
		Queue: conv(v.Queue), CPU: conv(v.CPU), Port: conv(v.Port),
		Optical: conv(v.Optical), Offline: conv(v.Offline),
	}
}

func writeThresholds(w http.ResponseWriter, v store.ThresholdValues) {
	writeFase1JSON(w, http.StatusOK, struct {
		Data thresholdsJSON `json:"data"`
	}{toThresholdsJSON(v)})
}

func (api *thresholdsAPI) get(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	values, err := api.store.GetThresholds(ctx)
	if err != nil {
		api.internalError(w, "/api/thresholds", err)
		return
	}
	writeThresholds(w, values)
}

func (api *thresholdsAPI) update(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, order, isObject, bodyKind, ok := readBatch3Body(w, r, thresholdsBodyCap, api.logger, "thresholds")
	if !ok {
		return
	}
	patch, details := validateThresholdsBody(values, order, isObject, bodyKind)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	updated, err := api.store.UpdateThresholds(ctx, actor.UserID, patch)
	if errors.Is(err, store.ErrThresholdValidation) {
		writeFase1Error(w, http.StatusUnprocessableEntity, "VALIDATION_ERROR",
			"Nilai ambang di luar batas yang diizinkan.")
		return
	}
	if err != nil {
		api.internalError(w, "/api/thresholds", err)
		return
	}
	AnnotateAudit(r.Context(), "/api/thresholds", nil)
	writeThresholds(w, updated)
}

func (api *thresholdsAPI) reset(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	values, err := api.store.ResetThresholds(ctx, actor.UserID)
	if err != nil {
		api.internalError(w, "/api/thresholds", err)
		return
	}
	AnnotateAudit(r.Context(), "/api/thresholds", nil)
	writeThresholds(w, values)
}

// --- helper bersama Batch 3 (dipakai feature_markers.go) ---

// readBatch3Body urutan legacy: Content-Type 415 -> cap 413 -> JSON
// 400, pesan persis readJson. bodyKind nama tipe JSON untuk detail
// zod bukan-objek.
func readBatch3Body(w http.ResponseWriter, r *http.Request, capBytes int64, logger *slog.Logger, domain string) (map[string]json.RawMessage, []string, bool, string, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE",
			"Send an application/json body.")
		return nil, nil, false, "", false
	}
	body, tooLarge, err := readCappedBody(r, capBytes)
	if err != nil {
		logger.Error(domain+" handler gagal", "path", r.URL.Path,
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
			"Something went wrong. Try again.")
		return nil, nil, false, "", false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			"Body permintaan terlalu besar.")
		return nil, nil, false, "", false
	}
	values, order, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_JSON", "Send valid JSON.")
		return nil, nil, false, "", false
	}
	kind := "object"
	if !isObject {
		kind = jsonKind(body)
	}
	return values, order, isObject, kind, true
}

// jsonKind nama tipe ala zod: null/array/string/number/boolean/object.
func jsonKind(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "undefined"
	}
	switch trimmed[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

// unrecognizedKeysDetail detail strict zod: kunci urut objek JS,
// "Unrecognized key(s): ..." di field induk.
func unrecognizedKeysDetail(field string, order []string, known map[string]bool) (validationDetail, bool) {
	var unknown []string
	for _, key := range jsObjectKeyOrder(order) {
		if !known[key] {
			unknown = append(unknown, strconv.Quote(key))
		}
	}
	if len(unknown) == 0 {
		return validationDetail{}, false
	}
	noun := "key"
	if len(unknown) > 1 {
		noun = "keys"
	}
	return validationDetail{field,
		"Unrecognized " + noun + ": " + strings.Join(unknown, ", ")}, true
}

// jsonNumber membaca angka JSON; 1e400 -> +Inf ala JSON.parse.
func jsonNumber(raw json.RawMessage) (float64, bool) {
	if jsonKind(raw) != "number" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
	if err != nil {
		var numErr *strconv.NumError
		if errors.As(err, &numErr) && errors.Is(numErr.Err, strconv.ErrRange) {
			return v, true // ±Inf / 0 underflow, persis JS
		}
		return 0, false
	}
	return v, true
}

func expectedNumberDetail(field string, raw json.RawMessage) validationDetail {
	kind := jsonKind(raw)
	if kind == "number" {
		if v, _ := jsonNumber(raw); math.IsInf(v, 1) {
			kind = "Infinity"
		} else if math.IsInf(v, -1) {
			kind = "-Infinity"
		}
	}
	return validationDetail{field, "Invalid input: expected number, received " + kind}
}

// --- validasi thresholds lapis zod ---

type thresholdRuleSpec struct {
	kind    string
	hasThr  bool
	thrMin  float64
	thrMax  float64
	rangeID string // pesan superRefine rentang
}

var thresholdRuleSpecs = []thresholdRuleSpec{
	{"queue", true, 50, 99, "Ambang harus 50 sampai 99."},
	{"cpu", true, 50, 99, "Ambang harus 50 sampai 99."},
	{"port", true, 1, 1000, "Ambang harus 1 sampai 1000."},
	{"optical", true, -40, -15, "Ambang harus -40 sampai -15."},
	{"offline", false, 0, 0, ""},
}

// validateThresholdsBody meniru updateThresholdsSchema strict dua
// tingkat + superRefine. Urutan detail: per aturan deklarasi
// queue->offline (field threshold, forSeconds, unrecognized
// bersarang, superRefine), unrecognized atas terakhir.
func validateThresholdsBody(values map[string]json.RawMessage, order []string, isObject bool, bodyKind string) (store.ThresholdPatch, []validationDetail) {
	var patch store.ThresholdPatch
	if !isObject {
		return patch, []validationDetail{{"",
			"Invalid input: expected object, received " + bodyKind}}
	}
	var details []validationDetail
	for _, spec := range thresholdRuleSpecs {
		raw, present := values[spec.kind]
		if !present {
			continue
		}
		entry, ruleDetails := validateThresholdRule(spec, raw)
		details = append(details, ruleDetails...)
		if entry != nil {
			switch spec.kind {
			case "queue":
				patch.Queue = entry
			case "cpu":
				patch.CPU = entry
			case "port":
				patch.Port = entry
			case "optical":
				patch.Optical = entry
			case "offline":
				patch.Offline = entry
			}
		}
	}
	known := map[string]bool{}
	for _, spec := range thresholdRuleSpecs {
		known[spec.kind] = true
	}
	if d, ok := unrecognizedKeysDetail("", order, known); ok {
		details = append(details, d)
	}
	return patch, details
}

func validateThresholdRule(spec thresholdRuleSpec, raw json.RawMessage) (*store.ThresholdEntry, []validationDetail) {
	if jsonKind(raw) != "object" {
		return nil, []validationDetail{{spec.kind,
			"Invalid input: expected object, received " + jsonKind(raw)}}
	}
	values, order, _, _ := parseOrderedJSONObject(raw)
	var details []validationDetail
	entry := &store.ThresholdEntry{}
	thrRaw, thrPresent := values["threshold"]
	entry.ThresholdPresent = thrPresent
	thrValid := false // threshold angka finite sah (untuk superRefine)
	abort := false    // error tipe/int zod menghentikan superRefine
	if thrPresent && jsonKind(thrRaw) != "null" {
		if v, isNum := jsonNumber(thrRaw); !isNum || math.IsInf(v, 0) || math.IsNaN(v) {
			abort = true
			details = append(details, expectedNumberDetail(spec.kind+".threshold", thrRaw))
		} else {
			entry.Threshold = &v
			thrValid = true
		}
	}
	fsRaw, fsPresent := values["forSeconds"]
	if !fsPresent {
		abort = true
		details = append(details, validationDetail{spec.kind + ".forSeconds",
			"Invalid input: expected number, received undefined"})
	} else if v, isNum := jsonNumber(fsRaw); !isNum || math.IsInf(v, 0) || math.IsNaN(v) {
		abort = true
		details = append(details, expectedNumberDetail(spec.kind+".forSeconds", fsRaw))
	} else if v != math.Trunc(v) {
		abort = true
		details = append(details, validationDetail{spec.kind + ".forSeconds",
			"Invalid input: expected int, received number"})
	} else {
		entry.ForSeconds = int64(v)
		if v > 9007199254740991 {
			details = append(details, validationDetail{spec.kind + ".forSeconds",
				"Too big: expected int to be <=9007199254740991"})
		}
		if v < -9007199254740991 {
			details = append(details, validationDetail{spec.kind + ".forSeconds",
				"Too small: expected int to be >=-9007199254740991"})
		}
		if v < 0 {
			details = append(details, validationDetail{spec.kind + ".forSeconds",
				"Too small: expected number to be >=0"})
		}
	}
	if d, ok := unrecognizedKeysDetail(spec.kind, order,
		map[string]bool{"threshold": true, "forSeconds": true}); ok {
		details = append(details, d)
	}
	// superRefine jalan sesudah field aturan ini (termasuk unrecognized
	// bersarang), hanya bila threshold absen/null/angka finite: zod
	// tidak menjalankan refine bila field dasar gagal parse.
	if !abort {
		if !spec.hasThr {
			if thrPresent && jsonKind(thrRaw) != "null" {
				details = append(details, validationDetail{spec.kind + ".threshold",
					"Aturan ini tidak punya ambang angka."})
			}
		} else if !thrValid || *entry.Threshold < spec.thrMin || *entry.Threshold > spec.thrMax {
			details = append(details, validationDetail{spec.kind + ".threshold", spec.rangeID})
		}
	}
	if len(details) > 0 {
		return nil, details
	}
	return entry, nil
}
