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
	"noc-isp/backend/internal/store"
)

// Batch 10 peta customer location + port mutasi 2 Jalur A, flag
// Next GO_PETA_LOCATION_WRITE literal "1" bawaan mati, independen
// flag baca Batch 8 dan map. Guard map:manage, nol audit, selalu
// transaksi + undo camelCase (Q6). id min 1 sebelum readJson
// 415/400, 422 path-join. Cap 16 KiB 413 bersarang tercatat (Q3),
// proxy 30 dtk / handler ctx 25 dtk, 500 bersarang generik persis
// legacy; error terklasifikasi NOT_FOUND/CONFLICT/UPSTREAM_ERROR
// persis adapter.

const petaLocationWriteBodyCap = 16 << 10

type PetaLocationWriteStore interface {
	UpdatePetaCustomerLocation(ctx context.Context, id string, latitude, longitude float64, odpID *string, now time.Time) (string, error)
	SetPetaCustomerPort(ctx context.Context, id string, port *int, now time.Time) (string, error)
}

type petaLocationWriteAPI struct {
	store  PetaLocationWriteStore
	logger *slog.Logger
	now    func() time.Time
}

func registerPetaLocationWrite(mux *http.ServeMux, opts Options) {
	api := &petaLocationWriteAPI{
		store:  opts.PetaLocationWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	manage := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermMapManage})(h)
	}
	mux.Handle("PUT /api/peta/customers/{id}/location", manage(api.location))
	mux.Handle("PUT /api/peta/customers/{id}/port", manage(api.port))
	mux.Handle("/api/peta/customers/{id}/location", methodNotAllowed("PUT"))
	mux.Handle("/api/peta/customers/{id}/port", methodNotAllowed("PUT"))
}

func (api *petaLocationWriteAPI) nestedError(w http.ResponseWriter, path string, err error) {
	var pe *store.PetaError
	if errors.As(err, &pe) {
		writeFase1Error(w, pe.Status, pe.Code, pe.Message)
		return
	}
	api.logger.Error("peta-location-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// readPetaLocationBody = readJson legacy: content-type 415 -> cap
// 413 tercatat -> JSON 400.
func (api *petaLocationWriteAPI) readPetaLocationBody(w http.ResponseWriter,
	r *http.Request, path string) (any, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, petaLocationWriteBodyCap)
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

func writePetaUndo(w http.ResponseWriter, undoID string) {
	o := store.NewObj()
	o.Set("success", true)
	o.Set("undoId", undoID)
	writeFase1JSON(w, http.StatusOK, o)
}

func (api *petaLocationWriteAPI) location(w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/customers/{id}/location"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID pelanggan wajib diisi") {
		return
	}
	body, ok := api.readPetaLocationBody(w, r, path)
	if !ok {
		return
	}
	latitude, longitude, odpID, issues := validatePetaCustomerLocation(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.UpdatePetaCustomerLocation(ctx, id,
		latitude, longitude, odpID, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

func (api *petaLocationWriteAPI) port(w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/customers/{id}/port"
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID pelanggan wajib diisi") {
		return
	}
	body, ok := api.readPetaLocationBody(w, r, path)
	if !ok {
		return
	}
	port, issues := validatePetaCustomerPort(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.SetPetaCustomerPort(ctx, id, port, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	writePetaUndo(w, undoID)
}

// validatePetaCustomerLocation persis skema route: latitude
// -90..90 (min bawaan, max khusus), longitude -180..180 (min
// bawaan, max khusus), odpId string min 1 opsional tanpa trim.
func validatePetaCustomerLocation(body any) (float64, float64, *string, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return 0, 0, nil, issues
	}
	latRaw, latPresent := objField(o, "latitude")
	latitude, _ := vNumber(&issues, []any{"latitude"}, latRaw, latPresent,
		f64p(-90), f64p(90), "", "Latitude harus di antara -90 dan 90")
	lngRaw, lngPresent := objField(o, "longitude")
	longitude, _ := vNumber(&issues, []any{"longitude"}, lngRaw, lngPresent,
		f64p(-180), f64p(180), "", "Longitude harus di antara -180 dan 180")
	var odpID *string
	if raw, present := objField(o, "odpId"); present {
		if s, valid := vString(&issues, []any{"odpId"}, raw, true,
			1, -1, "", ""); valid {
			odpID = &s
		}
	}
	return latitude, longitude, odpID, issues
}

// validatePetaCustomerPort persis skema route: port int 1..512
// nullable wajib (min khusus, max/int bawaan zod).
func validatePetaCustomerPort(body any) (*int, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return nil, issues
	}
	raw, present := objField(o, "port")
	if present && raw == nil {
		return nil, issues
	}
	n, valid := vInt(&issues, []any{"port"}, raw, present)
	if !valid {
		return nil, issues
	}
	if n < 1 {
		issues = append(issues, zodIssue{[]any{"port"},
			"Nomor port mulai dari 1"})
	}
	if n > 512 {
		issues = append(issues, zodIssue{[]any{"port"},
			"Too big: expected number to be <=512"})
	}
	if len(issues) > 0 {
		return nil, issues
	}
	p := int(n)
	return &p, issues
}
