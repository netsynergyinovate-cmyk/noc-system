package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 3 feature-markers 5 endpoint Jalur A. Permission apa adanya
// (Q5): GET/POST semua sesi, PATCH/DELETE cek role manual
// developer/superadmin (admin ditolak 403). Audit ditambah 1 baris
// per mutasi (Q2, perbedaan disetujui; deploy kembar tetap nol).

const featureMarkersBodyCap = 512 << 10

type FeatureMarkersStore interface {
	ListFeatureMarkers(ctx context.Context, filter store.FeatureMarkerFilter, limit, offset int) ([]store.FeatureMarker, error)
	FeatureMarkerStats(ctx context.Context) (store.FeatureMarkerStats, error)
	CreateFeatureMarker(ctx context.Context, actorID, roleSnapshot string, in store.CreateFeatureMarkerInput) (*store.FeatureMarker, error)
	GetFeatureMarker(ctx context.Context, id string) (*store.FeatureMarker, error)
	UpdateFeatureMarker(ctx context.Context, id string, status, developerNotes *string, now time.Time) (*store.FeatureMarker, error)
	DeleteFeatureMarker(ctx context.Context, id string) (bool, error)
}

type featureMarkersAPI struct {
	store  FeatureMarkersStore
	logger *slog.Logger
	now    func() time.Time
}

func registerFeatureMarkers(mux *http.ServeMux, opts Options) {
	api := &featureMarkersAPI{store: opts.FeatureMarkers,
		logger: batch2Logger(opts), now: batch2Now(opts)}
	guard := opts.Guard
	mux.Handle("GET /api/feature-markers", guard.RequireSession()(http.HandlerFunc(api.list)))
	mux.Handle("POST /api/feature-markers", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "feature-markers.create"})(
			http.HandlerFunc(api.create))))
	mux.Handle("GET /api/feature-markers/{id}", guard.RequireSession()(http.HandlerFunc(api.get)))
	mux.Handle("PATCH /api/feature-markers/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "feature-markers.update"})(
			http.HandlerFunc(api.update))))
	mux.Handle("DELETE /api/feature-markers/{id}", guard.RequireSession()(
		guard.WithAudit(AuditOptions{Action: "feature-markers.delete"})(
			http.HandlerFunc(api.remove))))
	mux.Handle("/api/feature-markers", methodNotAllowed("GET, HEAD, POST"))
	mux.Handle("/api/feature-markers/{id}", methodNotAllowed("GET, HEAD, PATCH, DELETE"))
}

func (api *featureMarkersAPI) internalError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("feature-markers handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

type featureMarkerJSON struct {
	ID              string `json:"id"`
	UserID          string `json:"userId"`
	UserEmail       string `json:"userEmail"`
	UserRole        string `json:"userRole"`
	PagePath        string `json:"pagePath"`
	PageTitle       string `json:"pageTitle"`
	ElementSelector string `json:"elementSelector"`
	ElementText     string `json:"elementText"`
	FeatureName     string `json:"featureName"`
	Category        string `json:"category"`
	Frequency       string `json:"frequency"`
	Notes           string `json:"notes"`
	Status          string `json:"status"`
	DeveloperNotes  string `json:"developerNotes"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

func toFeatureMarkerJSON(m store.FeatureMarker) featureMarkerJSON {
	return featureMarkerJSON{
		ID: m.ID, UserID: m.UserID, UserEmail: m.UserEmail, UserRole: m.UserRole,
		PagePath: m.PagePath, PageTitle: m.PageTitle,
		ElementSelector: m.ElementSelector, ElementText: m.ElementText,
		FeatureName: m.FeatureName, Category: m.Category, Frequency: m.Frequency,
		Notes: m.Notes, Status: m.Status, DeveloperNotes: m.DeveloperNotes,
		CreatedAt: fase1.FormatISOms(m.CreatedAt),
		UpdatedAt: fase1.FormatISOms(m.UpdatedAt),
	}
}

func writeFeatureMarker(w http.ResponseWriter, status int, m store.FeatureMarker) {
	writeFase1JSON(w, status, struct {
		Data featureMarkerJSON `json:"data"`
	}{toFeatureMarkerJSON(m)})
}

func writeFeatureMarkerNotFound(w http.ResponseWriter) {
	writeFase1Error(w, http.StatusNotFound, "NOT_FOUND", "Tanda fitur tidak ditemukan.")
}

// featureMarkerIDParam 422 sebelum body; kanonik huruf kecil.
func featureMarkerIDParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !fase1.ValidZodUUID(id) {
		writeValidationWithMessage(w, "Check the supplied fields.",
			[]validationDetail{{"", "ID tanda fitur tidak valid"}})
		return "", false
	}
	return strings.ToLower(id), true
}

// requireDeveloperRole cek role manual legacy: role || "user", split
// koma tanpa trim, developer/superadmin saja. Sebelum id/body.
func requireDeveloperRole(w http.ResponseWriter, r *http.Request, verb string) bool {
	actor, ok := actorOr500(w, r)
	if !ok {
		return false
	}
	role := "user"
	if actor.RawRole != nil && *actor.RawRole != "" {
		role = *actor.RawRole
	}
	for _, name := range strings.Split(role, ",") {
		if name == "developer" || name == "superadmin" {
			return true
		}
	}
	writeFase1Error(w, http.StatusForbidden, "FORBIDDEN",
		"Hanya developer atau superadmin yang dapat "+verb+" tanda fitur.")
	return false
}

var (
	featureMarkerCategories  = []string{"used_frequently", "rarely_used", "bug_issue", "improvement"}
	featureMarkerFrequencies = []string{"daily", "weekly", "monthly", "occasional"}
	featureMarkerStatuses    = []string{"baru", "ditinjau", "dikerjakan", "selesai"}
)

func enumDetail(field string, options []string) validationDetail {
	quoted := make([]string, len(options))
	for i, o := range options {
		quoted[i] = strconv.Quote(o)
	}
	return validationDetail{field,
		"Invalid option: expected one of " + strings.Join(quoted, "|")}
}

func inEnum(v string, options []string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}

// stringFieldDetail validasi string zod: tipe, trim opsional, min
// (pesan khusus, tanpa titik), max code point.
func stringFieldDetail(field string, raw json.RawMessage, trim bool, min int, minMsg string, max int) (string, []validationDetail) {
	s, isString := jsonString(raw)
	if !isString {
		return "", []validationDetail{{field,
			"Invalid input: expected string, received " + jsonKind(raw)}}
	}
	if trim {
		s = fase1.JSTrim(s)
	}
	var details []validationDetail
	if fase1.JSStringLength(s) < min {
		details = append(details, validationDetail{field, minMsg})
	}
	if fase1.JSStringLength(s) > max {
		details = append(details, validationDetail{field, fmt.Sprintf(
			"Too big: expected string to have <=%d characters", max)})
	}
	return s, details
}

func (api *featureMarkersAPI) list(w http.ResponseWriter, r *http.Request) {
	filter, limit, offset, details := parseFeatureMarkersListQuery(r.URL.RawQuery)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	rows, err := api.store.ListFeatureMarkers(ctx, filter, limit+1, offset)
	if err != nil {
		api.internalError(w, "/api/feature-markers", err)
		return
	}
	stats, err := api.store.FeatureMarkerStats(ctx)
	if err != nil {
		api.internalError(w, "/api/feature-markers", err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	data := make([]featureMarkerJSON, 0, len(rows))
	for _, row := range rows {
		data = append(data, toFeatureMarkerJSON(row))
	}
	writeFase1JSON(w, http.StatusOK, struct {
		Data  []featureMarkerJSON `json:"data"`
		Meta  listMetaJSON        `json:"meta"`
		Stats struct {
			Total          int64 `json:"total"`
			FrequentlyUsed int64 `json:"frequentlyUsed"`
			RarelyUsed     int64 `json:"rarelyUsed"`
			BugIssues      int64 `json:"bugIssues"`
			Improvements   int64 `json:"improvements"`
			Unreviewed     int64 `json:"unreviewed"`
		} `json:"stats"`
	}{
		Data: data,
		Meta: listMetaJSON{limit, offset, hasMore},
		Stats: struct {
			Total          int64 `json:"total"`
			FrequentlyUsed int64 `json:"frequentlyUsed"`
			RarelyUsed     int64 `json:"rarelyUsed"`
			BugIssues      int64 `json:"bugIssues"`
			Improvements   int64 `json:"improvements"`
			Unreviewed     int64 `json:"unreviewed"`
		}{stats.Total, stats.FrequentlyUsed, stats.RarelyUsed,
			stats.BugIssues, stats.Improvements, stats.Unreviewed},
	})
}

// parseFeatureMarkersListQuery meniru listFeatureMarkersSchema atas
// Object.fromEntries: duplikat terakhir menang, strict, urutan
// detail deklarasi pagePath,category,userRole,status,search,limit,
// offset, unrecognized terakhir. Pesan persis zod legacy.
func parseFeatureMarkersListQuery(raw string) (store.FeatureMarkerFilter, int, int, []validationDetail) {
	var filter store.FeatureMarkerFilter
	limit, offset := 50, 0
	values := map[string]string{}
	var order []string
	for _, p := range parseRawQuery(raw) {
		if _, seen := values[p.key]; !seen {
			order = append(order, p.key)
		}
		values[p.key] = p.value
	}
	var details []validationDetail
	if v, ok := values["pagePath"]; ok {
		filter.PagePath = fase1.JSTrim(v)
	}
	if v, ok := values["category"]; ok {
		if inEnum(v, featureMarkerCategories) {
			filter.Category = v
		} else {
			details = append(details, enumDetail("category", featureMarkerCategories))
		}
	}
	if v, ok := values["userRole"]; ok {
		filter.UserRole = fase1.JSTrim(v)
	}
	if v, ok := values["status"]; ok {
		if inEnum(v, featureMarkerStatuses) {
			filter.Status = v
		} else {
			details = append(details, enumDetail("status", featureMarkerStatuses))
		}
	}
	if v, ok := values["search"]; ok {
		filter.Search = fase1.JSTrim(v)
	}
	if v, ok := values["limit"]; ok {
		parsed, d := coerceIntFieldLegacy("limit", v, 1, 200)
		details = append(details, d...)
		if len(d) == 0 {
			limit = parsed
		}
	}
	if v, ok := values["offset"]; ok {
		parsed, d := coerceIntFieldLegacy("offset", v, 0, 1_000_000)
		details = append(details, d...)
		if len(d) == 0 {
			offset = parsed
		}
	}
	known := map[string]bool{"pagePath": true, "category": true,
		"userRole": true, "status": true, "search": true,
		"limit": true, "offset": true}
	if d, ok := unrecognizedKeysDetail("", order, known); ok {
		details = append(details, d)
	}
	return filter, limit, offset, details
}

// coerceIntFieldLegacy = coerceIntField dengan pesan zod Inggris
// persis (helper existing berbunyi Indonesia untuk Fase 1).
func coerceIntFieldLegacy(field, raw string, min, max float64) (int, []validationDetail) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received NaN"}}
	}
	if math.IsInf(n, 1) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received Infinity"}}
	}
	if math.IsInf(n, -1) {
		return 0, []validationDetail{{field,
			"Invalid input: expected number, received -Infinity"}}
	}
	if n != math.Trunc(n) {
		return 0, []validationDetail{{field,
			"Invalid input: expected int, received number"}}
	}
	var details []validationDetail
	if n > 9007199254740991 {
		details = append(details, validationDetail{field,
			"Too big: expected int to be <=9007199254740991"})
	}
	if n < -9007199254740991 {
		details = append(details, validationDetail{field,
			"Too small: expected int to be >=-9007199254740991"})
	}
	if n < min {
		details = append(details, validationDetail{field, fmt.Sprintf(
			"Too small: expected number to be >=%s", trimFloat(min))})
	}
	if n > max {
		details = append(details, validationDetail{field, fmt.Sprintf(
			"Too big: expected number to be <=%s", trimFloat(max))})
	}
	if len(details) > 0 {
		return 0, details
	}
	return int(n), nil
}

func (api *featureMarkersAPI) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, order, isObject, bodyKind, ok := readBatch3Body(w, r, featureMarkersBodyCap, api.logger, "feature-markers")
	if !ok {
		return
	}
	input, details := validateCreateFeatureMarker(values, order, isObject, bodyKind)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	role := "user"
	if actor.RawRole != nil && *actor.RawRole != "" {
		role = *actor.RawRole
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	marker, err := api.store.CreateFeatureMarker(ctx, actor.UserID, role, input)
	if err != nil {
		api.internalError(w, "/api/feature-markers", err)
		return
	}
	AnnotateAudit(r.Context(), "/api/feature-markers/"+marker.ID,
		map[string]any{"category": marker.Category})
	w.Header().Set("Location", "/api/feature-markers/"+marker.ID)
	writeFeatureMarker(w, http.StatusCreated, *marker)
}

// validateCreateFeatureMarker strict 8 field urut deklarasi;
// default hanya bila absen, null ditolak.
func validateCreateFeatureMarker(values map[string]json.RawMessage, order []string, isObject bool, bodyKind string) (store.CreateFeatureMarkerInput, []validationDetail) {
	input := store.CreateFeatureMarkerInput{
		Category: "used_frequently", Frequency: "daily",
	}
	if !isObject {
		return input, []validationDetail{{"",
			"Invalid input: expected object, received " + bodyKind}}
	}
	var details []validationDetail
	type strSpec struct {
		field  string
		trim   bool
		min    int
		minMsg string
		max    int
		set    func(string)
	}
	specs := []strSpec{
		{"pagePath", true, 1, "Lokasi halaman wajib diisi", 255,
			func(s string) { input.PagePath = s }},
		{"pageTitle", false, 0, "", 255, func(s string) { input.PageTitle = s }},
		{"elementSelector", false, 0, "", 500,
			func(s string) { input.ElementSelector = s }},
		{"elementText", false, 0, "", 10_000,
			func(s string) { input.ElementText = s }},
		{"featureName", true, 1, "Nama fitur wajib diisi", 255,
			func(s string) { input.FeatureName = s }},
	}
	for _, spec := range specs {
		raw, present := values[spec.field]
		if !present {
			if spec.min > 0 {
				details = append(details, validationDetail{spec.field,
					"Invalid input: expected string, received undefined"})
			}
			continue
		}
		s, d := stringFieldDetail(spec.field, raw, spec.trim, spec.min, spec.minMsg, spec.max)
		details = append(details, d...)
		if len(d) == 0 {
			spec.set(s)
		}
	}
	if raw, present := values["category"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, featureMarkerCategories) {
			input.Category = s
		} else {
			details = append(details, enumDetail("category", featureMarkerCategories))
		}
	}
	if raw, present := values["frequency"]; present {
		if s, isString := jsonString(raw); isString && inEnum(s, featureMarkerFrequencies) {
			input.Frequency = s
		} else {
			details = append(details, enumDetail("frequency", featureMarkerFrequencies))
		}
	}
	if raw, present := values["notes"]; present {
		s, d := stringFieldDetail("notes", raw, false, 0, "", 10_000)
		details = append(details, d...)
		if len(d) == 0 {
			input.Notes = s
		}
	}
	known := map[string]bool{"pagePath": true, "pageTitle": true,
		"elementSelector": true, "elementText": true, "featureName": true,
		"category": true, "frequency": true, "notes": true}
	if d, ok := unrecognizedKeysDetail("", order, known); ok {
		details = append(details, d)
	}
	return input, details
}

func (api *featureMarkersAPI) get(w http.ResponseWriter, r *http.Request) {
	id, ok := featureMarkerIDParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	marker, err := api.store.GetFeatureMarker(ctx, id)
	if err != nil {
		api.internalError(w, "/api/feature-markers/{id}", err)
		return
	}
	if marker == nil {
		writeFeatureMarkerNotFound(w)
		return
	}
	writeFeatureMarker(w, http.StatusOK, *marker)
}

func (api *featureMarkersAPI) update(w http.ResponseWriter, r *http.Request) {
	if !requireDeveloperRole(w, r, "memperbarui") {
		return
	}
	id, ok := featureMarkerIDParam(w, r)
	if !ok {
		return
	}
	values, order, isObject, bodyKind, ok := readBatch3Body(w, r, featureMarkersBodyCap, api.logger, "feature-markers")
	if !ok {
		return
	}
	status, developerNotes, fields, details := validateUpdateFeatureMarker(values, order, isObject, bodyKind)
	if len(details) > 0 {
		writeValidationWithMessage(w, "Check the supplied fields.", details)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	marker, err := api.store.UpdateFeatureMarker(ctx, id, status, developerNotes, api.now())
	if err != nil {
		api.internalError(w, "/api/feature-markers/{id}", err)
		return
	}
	if marker == nil {
		writeFeatureMarkerNotFound(w)
		return
	}
	fieldAny := make([]any, len(fields))
	for i, f := range fields {
		fieldAny[i] = f
	}
	AnnotateAudit(r.Context(), "/api/feature-markers/"+id,
		map[string]any{"fields": fieldAny})
	writeFeatureMarker(w, http.StatusOK, *marker)
}

// validateUpdateFeatureMarker strict {status?, developerNotes?} +
// refine minimal satu hadir (sesudah unrecognized, persis zod).
func validateUpdateFeatureMarker(values map[string]json.RawMessage, order []string, isObject bool, bodyKind string) (*string, *string, []string, []validationDetail) {
	if !isObject {
		return nil, nil, nil, []validationDetail{{"",
			"Invalid input: expected object, received " + bodyKind}}
	}
	var details []validationDetail
	var status, developerNotes *string
	var fields []string
	statusRaw, statusPresent := values["status"]
	if statusPresent {
		fields = append(fields, "status")
		if s, isString := jsonString(statusRaw); isString && inEnum(s, featureMarkerStatuses) {
			status = &s
		} else {
			details = append(details, enumDetail("status", featureMarkerStatuses))
		}
	}
	dnRaw, dnPresent := values["developerNotes"]
	if dnPresent {
		fields = append(fields, "developerNotes")
		s, d := stringFieldDetail("developerNotes", dnRaw, false, 0, "", 10_000)
		details = append(details, d...)
		if len(d) == 0 {
			developerNotes = &s
		}
	}
	if d, ok := unrecognizedKeysDetail("", order,
		map[string]bool{"status": true, "developerNotes": true}); ok {
		details = append(details, d)
	}
	if !statusPresent && !dnPresent {
		details = append(details, validationDetail{"",
			"Sertakan status atau catatan developer untuk memperbarui tanda."})
	}
	return status, developerNotes, fields, details
}

func (api *featureMarkersAPI) remove(w http.ResponseWriter, r *http.Request) {
	if !requireDeveloperRole(w, r, "menghapus") {
		return
	}
	id, ok := featureMarkerIDParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	deleted, err := api.store.DeleteFeatureMarker(ctx, id)
	if err != nil {
		api.internalError(w, "/api/feature-markers/{id}", err)
		return
	}
	if !deleted {
		writeFeatureMarkerNotFound(w)
		return
	}
	AnnotateAudit(r.Context(), "/api/feature-markers/"+id, nil)
	writeFase1JSON(w, http.StatusOK, struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}{true, "Tanda fitur berhasil dihapus."})
}
