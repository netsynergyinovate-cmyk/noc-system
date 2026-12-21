package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 11 peta devices mutasi 6 Jalur A, flag Next
// GO_PETA_DEVICES_WRITE literal "1" bawaan mati, independen flag
// baca Batch 8. Guard map:manage, nol audit, selalu transaksi +
// undo camelCase multi-change. id min 1 sebelum readJson
// 415/400, 422 path-join urutan skema, PATCH union strict satu
// kunci. Cap 256 KiB 413 bersarang tercatat (geometry maks 2000
// tuple), proxy 30 dtk / handler ctx 25 dtk (getMapData +
// OSRM), 500 bersarang generik persis legacy; error
// terklasifikasi NOT_FOUND/CONFLICT/UPSTREAM_ERROR persis adapter.

const petaDevicesWriteBodyCap = 256 << 10

type PetaDevicesWriteStore interface {
	CreatePetaDevice(ctx context.Context, in store.CreatePetaDeviceInput, now time.Time) (*store.Obj, error)
	UpdatePetaDeviceNotes(ctx context.Context, id, notes string, now time.Time) (string, error)
	SetPetaDeviceType(ctx context.Context, id, typ string, now time.Time) (string, error)
	SetPetaSplitterTap(ctx context.Context, id string, tap *int, now time.Time) (string, error)
	SetPetaCentralOlt(ctx context.Context, id string, oltID *string, now time.Time) (string, error)
	SetPetaSplitterRatio(ctx context.Context, id string, ratio *int, now time.Time) (string, error)
	DeletePetaDevice(ctx context.Context, id string, now time.Time) (string, error)
	UpdatePetaDeviceLocation(ctx context.Context, id string, latitude, longitude float64, now time.Time) (string, error)
	UpdatePetaDeviceParent(ctx context.Context, id string, parentID *string, now time.Time) (string, error)
	SetPetaDevicePort(ctx context.Context, id string, port *int, odcID *string, now time.Time) (string, error)
}

type petaDevicesWriteAPI struct {
	store  PetaDevicesWriteStore
	logger *slog.Logger
	now    func() time.Time
}

func registerPetaDevicesWrite(mux *http.ServeMux, opts Options) {
	api := &petaDevicesWriteAPI{
		store:  opts.PetaDevicesWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	manage := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermMapManage})(h)
	}
	mux.Handle("POST /api/peta/devices", manage(api.create))
	mux.Handle("PATCH /api/peta/devices/{id}", manage(api.patch))
	mux.Handle("DELETE /api/peta/devices/{id}", manage(api.remove))
	mux.Handle("PUT /api/peta/devices/{id}/location", manage(api.location))
	mux.Handle("PUT /api/peta/devices/{id}/parent", manage(api.parent))
	mux.Handle("PUT /api/peta/devices/{id}/port", manage(api.port))
	mux.Handle("/api/peta/devices", methodNotAllowed("POST"))
	mux.Handle("/api/peta/devices/{id}",
		methodNotAllowed("PATCH, DELETE"))
	mux.Handle("/api/peta/devices/{id}/location",
		methodNotAllowed("PUT"))
	mux.Handle("/api/peta/devices/{id}/parent",
		methodNotAllowed("PUT"))
	mux.Handle("/api/peta/devices/{id}/port", methodNotAllowed("PUT"))
}

func (api *petaDevicesWriteAPI) nestedError(w http.ResponseWriter,
	path string, err error) {
	var pe *store.PetaError
	if errors.As(err, &pe) {
		writeFase1Error(w, pe.Status, pe.Code, pe.Message)
		return
	}
	api.logger.Error("peta-devices-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// readPetaDevicesBody = readJson legacy: 415 -> cap 413 -> 400.
func (api *petaDevicesWriteAPI) readPetaDevicesBody(
	w http.ResponseWriter, r *http.Request, path string) (any, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, petaDevicesWriteBodyCap)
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

func (api *petaDevicesWriteAPI) create(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices"
	body, ok := api.readPetaDevicesBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaCreateDevice(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CreatePetaDevice(ctx, in, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	wrapped := store.NewObj()
	wrapped.Set("data", out)
	writeFase1JSON(w, http.StatusCreated, wrapped)
}

func (api *petaDevicesWriteAPI) patch(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices/{id}"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	body, ok := api.readPetaDevicesBody(w, r, path)
	if !ok {
		return
	}
	change, issues := validatePetaPatchDevice(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	var undoID string
	var err error
	switch change.kind {
	case "notes":
		undoID, err = api.store.UpdatePetaDeviceNotes(ctx, id,
			change.notes, api.now())
	case "type":
		undoID, err = api.store.SetPetaDeviceType(ctx, id,
			change.typ, api.now())
	case "splitterTap":
		undoID, err = api.store.SetPetaSplitterTap(ctx, id,
			change.intVal, api.now())
	case "centralOltId":
		undoID, err = api.store.SetPetaCentralOlt(ctx, id,
			change.strVal, api.now())
	default:
		undoID, err = api.store.SetPetaSplitterRatio(ctx, id,
			change.intVal, api.now())
	}
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaDevicesWriteAPI) remove(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices/{id}"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.DeletePetaDevice(ctx, id, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaDevicesWriteAPI) location(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices/{id}/location"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	body, ok := api.readPetaDevicesBody(w, r, path)
	if !ok {
		return
	}
	var issues []zodIssue
	o, isObj := vObject(&issues, nil, body, true)
	if !isObj {
		writePetaValidation(w, issues)
		return
	}
	latRaw, latPresent := objField(o, "latitude")
	latitude, _ := vNumber(&issues, []any{"latitude"}, latRaw,
		latPresent, f64p(-90), f64p(90), "", "")
	lngRaw, lngPresent := objField(o, "longitude")
	longitude, _ := vNumber(&issues, []any{"longitude"}, lngRaw,
		lngPresent, f64p(-180), f64p(180), "", "")
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.UpdatePetaDeviceLocation(ctx, id,
		latitude, longitude, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaDevicesWriteAPI) parent(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices/{id}/parent"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	body, ok := api.readPetaDevicesBody(w, r, path)
	if !ok {
		return
	}
	var issues []zodIssue
	o, isObj := vObject(&issues, nil, body, true)
	if !isObj {
		writePetaValidation(w, issues)
		return
	}
	raw, present := objField(o, "parentDeviceId")
	var parentID *string
	if present && raw == nil {
		parentID = nil
	} else if s, valid := vString(&issues, []any{"parentDeviceId"},
		raw, present, 1, -1, "", ""); valid {
		parentID = &s
	}
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.UpdatePetaDeviceParent(ctx, id,
		parentID, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaDevicesWriteAPI) port(w http.ResponseWriter,
	r *http.Request) {
	path := "/api/peta/devices/{id}/port"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	body, ok := api.readPetaDevicesBody(w, r, path)
	if !ok {
		return
	}
	var issues []zodIssue
	o, isObj := vObject(&issues, nil, body, true)
	if !isObj {
		writePetaValidation(w, issues)
		return
	}
	raw, present := objField(o, "port")
	var port *int
	if present && raw == nil {
		port = nil
	} else {
		n, valid := vInt(&issues, []any{"port"}, raw, present)
		if valid {
			if n < 1 {
				issues = append(issues, zodIssue{[]any{"port"},
					"Nomor port mulai dari 1"})
			}
			if n > 512 {
				issues = append(issues, zodIssue{[]any{"port"},
					"Too big: expected number to be <=512"})
			}
			if len(issues) == 0 {
				p := int(n)
				port = &p
			}
		}
	}
	var odcID *string
	if raw, present := objField(o, "odcId"); present {
		if s, valid := vString(&issues, []any{"odcId"}, raw, true,
			1, -1, "", ""); valid {
			odcID = &s
		}
	}
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.SetPetaDevicePort(ctx, id, port, odcID,
		api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

// --- validasi create persis route schema + refine ---

func validatePetaCreateDevice(body any) (store.CreatePetaDeviceInput,
	[]zodIssue) {
	var in store.CreatePetaDeviceInput
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return in, issues
	}
	raw, present := objField(o, "name")
	if s, valid := vString(&issues, []any{"name"}, raw, present,
		1, -1, "Nama perangkat wajib diisi", ""); valid {
		in.Name = s
	}
	raw, present = objField(o, "type")
	typeValid := false
	if s, valid := vEnum(&issues, []any{"type"}, raw, present,
		[]string{"server", "odc", "odp", "pole"}); valid {
		in.Type = s
		typeValid = true
	}
	raw, present = objField(o, "latitude")
	in.Latitude, _ = vNumber(&issues, []any{"latitude"}, raw, present,
		f64p(-90), f64p(90), "", "")
	raw, present = objField(o, "longitude")
	in.Longitude, _ = vNumber(&issues, []any{"longitude"}, raw, present,
		f64p(-180), f64p(180), "", "")
	// capacity default 0 hanya bila absen; null ditolak.
	if raw, present := objField(o, "capacity"); present {
		in.Capacity, _ = vNumber(&issues, []any{"capacity"}, raw, true,
			nil, nil, "", "")
	}
	if raw, present := objField(o, "parentDeviceId"); present &&
		raw != nil {
		if s, valid := vString(&issues, []any{"parentDeviceId"},
			raw, true, 1, -1, "", ""); valid {
			in.ParentDeviceID = &s
		}
	}
	for _, field := range []string{"centralOltId", "routeId",
		"fromDeviceId"} {
		raw, present := objField(o, field)
		if !present {
			continue
		}
		s, valid := vString(&issues, []any{field}, raw, true,
			1, -1, "", "")
		if !valid {
			continue
		}
		switch field {
		case "centralOltId":
			in.CentralOltID = &s
		case "routeId":
			in.RouteID = &s
		case "fromDeviceId":
			in.FromDeviceID = &s
		}
	}
	if raw, present := objField(o, "geometry"); present {
		in.Geometry = validatePetaGeometry(&issues, raw)
	}
	// Refine zod jalan walau field lain gagal, asal type enum sah
	// (gerbang korpus Batch 11: multi-error memuat issue routeId).
	if typeValid {
		if in.Type != "server" && in.RouteID == nil {
			issues = append(issues, zodIssue{[]any{"routeId"},
				"Pilih jalur kabel lebih dulu untuk ODC/ODP/tiang."})
		}
		if in.Type != "server" && in.CentralOltID != nil {
			issues = append(issues, zodIssue{[]any{"centralOltId"},
				"Hanya titik Server/OLT yang bisa ditautkan ke OLT."})
		}
	}
	return in, issues
}

func validatePetaGeometry(issues *[]zodIssue, raw any) [][]float64 {
	arr, isArr := raw.([]any)
	if !isArr {
		*issues = append(*issues, zodIssue{[]any{"geometry"},
			zodInvalidType("array", raw, true)})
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

// --- validasi PATCH union strict satu kunci ---

type petaPatchChange struct {
	kind   string
	notes  string
	typ    string
	intVal *int
	strVal *string
}

var petaPatchKeys = []string{"notes", "splitterRatio", "type",
	"splitterTap", "centralOltId"}

func validatePetaPatchDevice(body any) (petaPatchChange, []zodIssue) {
	var change petaPatchChange
	o, isObj := body.(*store.Obj)
	if !isObj {
		return change, []zodIssue{{nil, "Invalid input"}}
	}
	keys := o.Keys()
	known := map[string]bool{}
	for _, k := range petaPatchKeys {
		known[k] = true
	}
	var presentKnown []string
	var unknown []string
	for _, k := range keys {
		if known[k] {
			presentKnown = append(presentKnown, k)
		} else {
			unknown = append(unknown, k)
		}
	}
	invalidUnion := []zodIssue{{nil, "Invalid input"}}
	if len(presentKnown) != 1 {
		return change, invalidUnion
	}
	key := presentKnown[0]
	raw, _ := objField(o, key)
	var issues []zodIssue
	switch key {
	case "notes":
		if s, isStr := raw.(string); isStr {
			trimmed := fase1.JSTrim(s)
			if _, valid := vString(&issues, []any{"notes"}, trimmed,
				true, -1, 1000, "",
				"Keterangan maksimal 1000 karakter"); valid {
				change = petaPatchChange{kind: "notes", notes: trimmed}
			}
		} else {
			vString(&issues, []any{"notes"}, raw, true, -1, 1000, "",
				"Keterangan maksimal 1000 karakter")
		}
	case "type":
		if s, valid := vEnum(&issues, []any{"type"}, raw, true,
			[]string{"odp", "odc"}); valid {
			change = petaPatchChange{kind: "type", typ: s}
		}
	case "splitterRatio", "splitterTap":
		if raw == nil {
			change = petaPatchChange{kind: key}
		} else if n, valid := vInt(&issues, []any{key}, raw,
			true); valid {
			v := int(n)
			change = petaPatchChange{kind: key, intVal: &v}
		}
	case "centralOltId":
		if raw == nil {
			change = petaPatchChange{kind: key}
		} else if s, valid := vString(&issues, []any{key}, raw,
			true, 1, -1, "", ""); valid {
			change = petaPatchChange{kind: key, strVal: &s}
		}
	}
	if len(unknown) > 0 {
		if len(issues) == 0 {
			quoted := make([]string, len(unknown))
			for i, k := range unknown {
				quoted[i] = fmt.Sprintf("%q", k)
			}
			noun := "key"
			if len(unknown) > 1 {
				noun = "keys"
			}
			return change, []zodIssue{{nil, "Unrecognized " + noun +
				": " + strings.Join(quoted, ", ")}}
		}
		return change, invalidUnion
	}
	if len(issues) > 0 {
		// Zod union menampilkan issue cabang tunggal hanya untuk
		// too_small/too_big (notes max, centralOltId min); selain
		// itu satu issue invalid_union "Invalid input".
		for _, issue := range issues {
			if !strings.HasPrefix(issue.msg, "Too small:") &&
				!strings.HasPrefix(issue.msg, "Too big:") &&
				issue.msg != "Keterangan maksimal 1000 karakter" {
				return change, invalidUnion
			}
		}
		return change, issues
	}
	return change, nil
}
