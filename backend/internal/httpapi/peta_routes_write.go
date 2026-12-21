package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 12 peta routes/segments/snap/undo mutasi 6 Jalur A,
// flag Next GO_PETA_ROUTES_WRITE literal "1" bawaan mati,
// independen flag baca/devices. Guard map:manage keenamnya
// (snap+undo ikut mutasi persis legacy), nol audit, undo
// global semua kind. readJson 415/400 (undo tanpa body),
// zod strict 422 path-join urutan skema + unrecognized keys
// terakhir, id min1/UUID sebelum body. Cap 256 KiB 413
// bersarang tercatat (berlaku juga undo), proxy 30 dtk /
// handler ctx 25 dtk, 500 bersarang generik persis legacy;
// error terklasifikasi NOT_FOUND/CONFLICT/UPSTREAM_ERROR
// persis adapter.

const petaRoutesWriteBodyCap = 256 << 10

type PetaRoutesWriteStore interface {
	CreatePetaRoute(ctx context.Context, in store.CreatePetaRouteInput, now time.Time) (*store.Obj, error)
	UpdatePetaRoute(ctx context.Context, id string, in store.UpdatePetaRouteInput, now time.Time) (string, error)
	CreatePetaSegment(ctx context.Context, in store.CreatePetaSegmentInput, now time.Time) (*store.Obj, error)
	UpdatePetaSegment(ctx context.Context, routeID, segmentID string, geometry [][]float64, now time.Time) (*store.Obj, error)
	PreviewPetaSegment(ctx context.Context, geometry [][]float64) (*store.Obj, error)
	ApplyPetaUndo(ctx context.Context, id string) (string, error)
}

type petaRoutesWriteAPI struct {
	store  PetaRoutesWriteStore
	logger *slog.Logger
	now    func() time.Time
}

func registerPetaRoutesWrite(mux *http.ServeMux, opts Options) {
	api := &petaRoutesWriteAPI{
		store:  opts.PetaRoutesWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	manage := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermMapManage})(h)
	}
	mux.Handle("POST /api/peta/routes", manage(api.createRoute))
	mux.Handle("/api/peta/routes", methodNotAllowed("POST"))
	// Dispatcher methodless: literal snap harus menang atas {id}
	// tanpa konflik pola mux.
	dispatch := func(allow, method string,
		fn http.HandlerFunc) http.Handler {
		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method {
					methodNotAllowed(allow).
						ServeHTTP(w, r)
					return
				}
				manage(fn).ServeHTTP(w, r)
			})
	}
	mux.Handle("/api/peta/routes/{id}",
		dispatch("PATCH", http.MethodPatch, api.updateRoute))
	mux.Handle("/api/peta/routes/{id}/segments",
		dispatch("POST", http.MethodPost, api.createSegment))
	mux.Handle(
		"/api/peta/routes/{id}/segments/{segmentId}",
		dispatch("PUT", http.MethodPut, api.updateSegment))
	mux.Handle("/api/peta/routes/snap",
		dispatch("POST", http.MethodPost, api.snap))
	mux.Handle("/api/peta/undo/{id}",
		dispatch("POST", http.MethodPost, api.undo))
}

func (api *petaRoutesWriteAPI) nestedError(w http.ResponseWriter,
	path string, err error) {
	var pe *store.PetaError
	if errors.As(err, &pe) {
		writeFase1Error(w, pe.Status, pe.Code, pe.Message)
		return
	}
	api.logger.Error("peta-routes-write handler gagal",
		"path", path, "errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError,
		"INTERNAL_ERROR", "Something went wrong. Try again.")
}

// readPetaRoutesBody = readJson legacy: 415 -> cap 413 -> 400.
func (api *petaRoutesWriteAPI) readPetaRoutesBody(
	w http.ResponseWriter, r *http.Request, path string) (any, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, petaRoutesWriteBodyCap)
	if err != nil {
		api.nestedError(w, path, err)
		return nil, false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false
	}
	body = trimUTF8BOM(body)
	if _, _, _, valid := parseOrderedJSONObject(body); !valid {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, false
	}
	v, err := store.ParseJSJSON(body)
	if err != nil {
		writeFase1Error(w, http.StatusBadRequest, "INVALID_JSON",
			"Send valid JSON.")
		return nil, false
	}
	return v, true
}

func writePetaData(w http.ResponseWriter, status int,
	data *store.Obj) {
	out := store.NewObj()
	out.Set("data", data)
	writeFase1JSON(w, status, out)
}

func (api *petaRoutesWriteAPI) createRoute(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/routes"
	body, ok := api.readPetaRoutesBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaCreateRoute(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CreatePetaRoute(ctx, in, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaData(w, http.StatusCreated, out)
}

func (api *petaRoutesWriteAPI) updateRoute(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/routes/{id}"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID jalur wajib diisi") {
		return
	}
	body, ok := api.readPetaRoutesBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaUpdateRoute(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.UpdatePetaRoute(ctx, id, in,
		api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaRoutesWriteAPI) createSegment(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/routes/{id}/segments"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID rute wajib diisi") {
		return
	}
	body, ok := api.readPetaRoutesBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaCreateSegment(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	in.RouteID = id
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CreatePetaSegment(ctx, in, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaData(w, http.StatusCreated, out)
}

func (api *petaRoutesWriteAPI) updateSegment(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/routes/{id}/segments/{segmentId}"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID wajib diisi") {
		return
	}
	segmentID := r.PathValue("segmentId")
	if !petaIDValid(w, segmentID, "ID wajib diisi") {
		return
	}
	body, ok := api.readPetaRoutesBody(w, r, path)
	if !ok {
		return
	}
	geometry, issues := validatePetaGeometryBody(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.UpdatePetaSegment(ctx, id, segmentID,
		geometry, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaData(w, http.StatusOK, out)
}

func (api *petaRoutesWriteAPI) snap(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/routes/snap"
	body, ok := api.readPetaRoutesBody(w, r, path)
	if !ok {
		return
	}
	geometry, issues := validatePetaGeometryBody(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.PreviewPetaSegment(ctx, geometry)
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaData(w, http.StatusOK, out)
}

func (api *petaRoutesWriteAPI) undo(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/undo/{id}"
	id := r.PathValue("id")
	if !zodUUIDRe.MatchString(id) {
		writeValidationWithMessage(w,
			"Check the supplied fields.",
			[]validationDetail{{Field: "",
				Message: "ID undo tidak valid"}})
		return
	}
	// Body/content-type diabaikan total persis legacy (cap
	// proxy tetap berlaku, perbedaan tercatat).
	ctx, cancel := mapContext(r)
	defer cancel()
	label, err := api.store.ApplyPetaUndo(ctx, id)
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	data := store.NewObj()
	data.Set("label", label)
	writePetaData(w, http.StatusOK, data)
}

// --- validasi strict persis route schema ---

var petaRouteColors = []string{
	"#3b82f6", "#6366f1", "#a855f7", "#06b6d4",
	"#ea580c", "#78350f", "#64748b", "#f8fafc",
}

// strictUnknown: issue unrecognized_keys terakhir persis zod
// strict; urutan kunci JS (indeks integer naik dulu).
func strictUnknown(issues *[]zodIssue, o *store.Obj,
	known ...string) {
	knownSet := map[string]bool{}
	for _, k := range known {
		knownSet[k] = true
	}
	var unknown []string
	for _, k := range o.Keys() {
		if !knownSet[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return
	}
	sort.SliceStable(unknown, func(i, j int) bool {
		iIdx, jIdx := isJSIndexKey(unknown[i]),
			isJSIndexKey(unknown[j])
		if iIdx && jIdx {
			a, _ := strconv.ParseUint(unknown[i], 10, 64)
			b, _ := strconv.ParseUint(unknown[j], 10, 64)
			return a < b
		}
		return iIdx && !jIdx
	})
	quoted := make([]string, len(unknown))
	for i, k := range unknown {
		quoted[i] = fmt.Sprintf("%q", k)
	}
	noun := "key"
	if len(unknown) > 1 {
		noun = "keys"
	}
	*issues = append(*issues, zodIssue{nil,
		"Unrecognized " + noun + ": " + strings.Join(quoted, ", ")})
}

func vRouteColor(issues *[]zodIssue, o *store.Obj) *string {
	raw, present := objField(o, "color")
	if !present {
		return nil
	}
	if s, ok := raw.(string); ok {
		for _, c := range petaRouteColors {
			if s == c {
				return &s
			}
		}
	}
	*issues = append(*issues, zodIssue{[]any{"color"},
		"Warna jalur tidak tersedia di palet."})
	return nil
}

// vPositiveInt: z.number().int().positive(msg).
func vPositiveInt(issues *[]zodIssue, field string, raw any,
	present bool, msg string) *float64 {
	n, valid := vInt(issues, []any{field}, raw, present)
	if !valid {
		return nil
	}
	if n <= 0 {
		*issues = append(*issues, zodIssue{[]any{field}, msg})
		return nil
	}
	return &n
}

func validatePetaCreateRoute(body any) (
	store.CreatePetaRouteInput, []zodIssue) {
	var in store.CreatePetaRouteInput
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return in, issues
	}
	raw, present := objField(o, "code")
	if s, valid := vString(&issues, []any{"code"}, raw, present,
		1, -1, "Kode jalur kabel wajib diisi", ""); valid {
		in.Code = s
	}
	raw, present = objField(o, "name")
	if s, valid := vString(&issues, []any{"name"}, raw, present,
		1, -1, "Nama jalur wajib diisi", ""); valid {
		in.Name = s
	}
	raw, present = objField(o, "cableType")
	if s, valid := vString(&issues, []any{"cableType"}, raw,
		present, 1, -1, "Tipe kabel wajib diisi", ""); valid {
		in.CableType = s
	}
	raw, present = objField(o, "fiberCapacity")
	if n := vPositiveInt(&issues, "fiberCapacity", raw, present,
		"Kapasitas serat harus lebih dari 0"); n != nil {
		in.FiberCapacity = *n
	}
	raw, present = objField(o, "fromDeviceId")
	if s, valid := vString(&issues, []any{"fromDeviceId"}, raw,
		present, 1, -1, "ID perangkat asal tidak valid", ""); valid {
		in.FromDeviceID = s
	}
	if raw, present := objField(o, "toDeviceId"); present {
		if s, valid := vString(&issues, []any{"toDeviceId"}, raw,
			true, 1, -1, "ID perangkat tujuan tidak valid",
			""); valid {
			in.ToDeviceID = &s
		}
	}
	in.Color = vRouteColor(&issues, o)
	strictUnknown(&issues, o, "code", "name", "cableType",
		"fiberCapacity", "fromDeviceId", "toDeviceId", "color")
	return in, issues
}

// vTrimmedOptional: z.string().trim().min().max().optional().
func vTrimmedOptional(issues *[]zodIssue, o *store.Obj,
	field string, minLen, maxLen int, minMsg string) *string {
	raw, present := objField(o, field)
	if !present {
		return nil
	}
	s, isString := raw.(string)
	if !isString {
		*issues = append(*issues, zodIssue{[]any{field},
			zodInvalidType("string", raw, true)})
		return nil
	}
	trimmed := fase1.JSTrim(s)
	if _, valid := vString(issues, []any{field}, trimmed, true,
		minLen, maxLen, minMsg, ""); !valid {
		return nil
	}
	return &trimmed
}

func validatePetaUpdateRoute(body any) (
	store.UpdatePetaRouteInput, []zodIssue) {
	var in store.UpdatePetaRouteInput
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return in, issues
	}
	in.Name = vTrimmedOptional(&issues, o, "name", 1, 160,
		"Nama jalur wajib diisi")
	in.Color = vRouteColor(&issues, o)
	in.CableType = vTrimmedOptional(&issues, o, "cableType", 1,
		64, "Tipe kabel wajib diisi")
	if raw, present := objField(o, "fiberCapacity"); present {
		in.FiberCapacity = vPositiveInt(&issues,
			"fiberCapacity", raw, true,
			"Kapasitas serat harus lebih dari 0")
	}
	if raw, present := objField(o, "pon"); present {
		in.Pon = vPositiveInt(&issues, "pon", raw, true,
			"PON harus angka 1 ke atas")
	}
	strictUnknown(&issues, o, "name", "color", "cableType",
		"fiberCapacity", "pon")
	return in, issues
}

// validatePetaRoutesGeometry = geometrySchema: tuple elemen
// dulu, panjang array sesudahnya; non-array ber-length (string/
// objek length) ikut issue min/max persis zod v4.
func validatePetaRoutesGeometry(issues *[]zodIssue, raw any,
	present bool) [][]float64 {
	arr, isArray := raw.([]any)
	if !isArray || !present {
		*issues = append(*issues, zodIssue{[]any{"geometry"},
			zodInvalidType("array", raw, present)})
		if present {
			length, hasLength := jsLengthOf(raw)
			if hasLength && length < 2 {
				*issues = append(*issues, zodIssue{
					[]any{"geometry"},
					"Minimal 2 titik koordinat untuk membentuk jalur"})
			}
			if hasLength && length > 2000 {
				*issues = append(*issues, zodIssue{
					[]any{"geometry"},
					"Maksimal 2000 titik per segmen"})
			}
		}
		return nil
	}
	out := make([][]float64, 0, len(arr))
	for i, el := range arr {
		validatePetaCoordTuple(issues, []any{"geometry", i}, el)
		if tuple, ok := el.([]any); ok && len(tuple) >= 2 {
			lat, _ := tuple[0].(float64)
			lng, _ := tuple[1].(float64)
			out = append(out, []float64{lat, lng})
		}
	}
	if len(arr) < 2 {
		*issues = append(*issues, zodIssue{[]any{"geometry"},
			"Minimal 2 titik koordinat untuk membentuk jalur"})
	}
	if len(arr) > 2000 {
		*issues = append(*issues, zodIssue{[]any{"geometry"},
			"Maksimal 2000 titik per segmen"})
	}
	return out
}

func jsLengthOf(v any) (float64, bool) {
	switch t := v.(type) {
	case string:
		return float64(len(utf16.Encode([]rune(t)))), true
	case *store.Obj:
		if raw, ok := t.Get("length"); ok {
			if n, isNum := raw.(float64); isNum {
				return n, true
			}
		}
	}
	return 0, false
}

func validatePetaCreateSegment(body any) (
	store.CreatePetaSegmentInput, []zodIssue) {
	var in store.CreatePetaSegmentInput
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return in, issues
	}
	raw, present := objField(o, "fromDeviceId")
	if s, valid := vString(&issues, []any{"fromDeviceId"}, raw,
		present, 1, -1, "ID perangkat asal tidak valid", ""); valid {
		in.FromDeviceID = s
	}
	if raw, present := objField(o, "toDeviceId"); present {
		if s, valid := vString(&issues, []any{"toDeviceId"}, raw,
			true, 1, -1, "ID perangkat tujuan tidak valid",
			""); valid {
			in.ToDeviceID = &s
		}
	}
	if raw, present := objField(o, "customerId"); present {
		if s, valid := vString(&issues, []any{"customerId"}, raw,
			true, 1, -1, "ID pelanggan tidak valid", ""); valid {
			in.CustomerID = &s
		}
	}
	raw, present = objField(o, "geometry")
	in.Geometry = validatePetaRoutesGeometry(&issues, raw, present)
	strictUnknown(&issues, o, "fromDeviceId", "toDeviceId",
		"customerId", "geometry")
	return in, issues
}

func validatePetaGeometryBody(body any) ([][]float64, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return nil, issues
	}
	raw, present := objField(o, "geometry")
	geometry := validatePetaRoutesGeometry(&issues, raw, present)
	strictUnknown(&issues, o, "geometry")
	return geometry, issues
}
