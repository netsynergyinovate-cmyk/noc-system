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

// Batch 9 peta layers mutasi 3 Jalur A, flag Next
// GO_PETA_LAYERS_WRITE literal "1" bawaan mati, independen flag
// baca Batch 8 dan drawing. Guard map:manage, nol audit, selalu
// transaksi + undo camelCase (Q7). readJson 415/400, 422
// path-join, UUID path sebelum body PUT. Cap 1 MiB 413 bersarang
// tercatat (Q2), proxy 30 dtk / handler ctx 25 dtk, 500
// bersarang generik persis legacy.

const petaLayersWriteBodyCap = 1 << 20

type PetaLayersWriteStore interface {
	CreatePetaLayer(ctx context.Context, in store.PetaLayerInput, now time.Time) (*store.Obj, error)
	UpdatePetaLayer(ctx context.Context, id string, in store.PetaLayerInput, now time.Time) (*store.Obj, error)
	DeletePetaLayer(ctx context.Context, id string, now time.Time) (string, error)
}

type petaLayersWriteAPI struct {
	store  PetaLayersWriteStore
	logger *slog.Logger
	now    func() time.Time
}

// registerPetaLayersWrite: 3 mutasi + stub 405 {id} (GET {id}
// tetap 405 legacy). Stub layers didaftarkan registerPetaRead
// Allow gabungan bila baca hidup, di sini bila write saja.
func registerPetaLayersWrite(mux *http.ServeMux, opts Options, readRegistered bool) {
	api := &petaLayersWriteAPI{
		store:  opts.PetaLayersWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	manage := func(h http.HandlerFunc) http.Handler {
		return guard.RequirePermission(
			[]auth.Permission{auth.PermMapManage})(h)
	}
	mux.Handle("POST /api/peta/layers", manage(api.create))
	mux.Handle("PUT /api/peta/layers/{id}", manage(api.update))
	mux.Handle("DELETE /api/peta/layers/{id}", manage(api.remove))
	if !readRegistered {
		mux.Handle("/api/peta/layers", methodNotAllowed("POST"))
	}
	mux.Handle("/api/peta/layers/{id}",
		methodNotAllowed("PUT, DELETE"))
}

func (api *petaLayersWriteAPI) nestedError(w http.ResponseWriter, path string, err error) {
	if errors.Is(err, store.ErrPetaLayerNotFound) {
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Layer tidak ditemukan.")
		return
	}
	api.logger.Error("peta-layers-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// readPetaBody = readJson legacy: content-type 415 -> cap 413
// tercatat -> JSON 400. Pesan Inggris persis legacy.
func (api *petaLayersWriteAPI) readPetaBody(w http.ResponseWriter,
	r *http.Request, path string) (any, bool) {
	contentType := strings.ToLower(strings.TrimSpace(
		strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		writeFase1Error(w, http.StatusUnsupportedMediaType,
			"UNSUPPORTED_MEDIA_TYPE", "Send an application/json body.")
		return nil, false
	}
	body, tooLarge, err := readCappedBody(r, petaLayersWriteBodyCap)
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

// petaUUIDValid: idSchema uuid 422 sebelum body/DB.
func petaUUIDValid(w http.ResponseWriter, id string) bool {
	if zodUUIDRe.MatchString(id) {
		return true
	}
	writeValidationWithMessage(w, "Check the supplied fields.",
		[]validationDetail{{Field: "", Message: "ID layer tidak valid"}})
	return false
}

// writePetaValidation: 422 details path-join urutan issue skema.
func writePetaValidation(w http.ResponseWriter, issues []zodIssue) {
	details := make([]validationDetail, 0, len(issues))
	for _, issue := range issues {
		parts := make([]string, len(issue.path))
		for i, el := range issue.path {
			parts[i] = fmt.Sprint(el)
		}
		details = append(details, validationDetail{
			Field:   strings.Join(parts, "."),
			Message: issue.msg,
		})
	}
	writeValidationWithMessage(w, "Check the supplied fields.", details)
}

func (api *petaLayersWriteAPI) create(w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/layers"
	body, ok := api.readPetaBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaCreate(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	row, err := api.store.CreatePetaLayer(ctx, in, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	o := store.NewObj()
	o.Set("data", row)
	writeFase1JSON(w, http.StatusCreated, o)
}

func (api *petaLayersWriteAPI) update(w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/layers/{id}"
	id := r.PathValue("id")
	if !petaUUIDValid(w, id) {
		return
	}
	body, ok := api.readPetaBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validatePetaUpdate(body)
	if len(issues) > 0 {
		writePetaValidation(w, issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	row, err := api.store.UpdatePetaLayer(ctx, id, in, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	o := store.NewObj()
	o.Set("data", row)
	writeFase1JSON(w, http.StatusOK, o)
}

func (api *petaLayersWriteAPI) remove(w http.ResponseWriter, r *http.Request) {
	path := "/api/peta/layers/{id}"
	id := r.PathValue("id")
	if !petaUUIDValid(w, id) {
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	undoID, err := api.store.DeletePetaLayer(ctx, id, api.now())
	if err != nil {
		api.nestedError(w, path, err)
		return
	}
	o := store.NewObj()
	o.Set("success", true)
	o.Set("undoId", undoID)
	writeFase1JSON(w, http.StatusOK, o)
}

// --- validasi peta persis app/api/peta/layers/schema.ts ---

var petaShapeTypes = []string{"rect", "circle", "arrow", "label"}

// validatePetaCoordTuple: tuple [lat -90..90, lng -180..180];
// panjang issue dulu, elemen dicek bila len >= 2.
func validatePetaCoordTuple(issues *[]zodIssue, path []any, v any) {
	arr, isArr := v.([]any)
	if !isArr {
		*issues = append(*issues, zodIssue{path,
			zodInvalidType("tuple", v, true)})
		return
	}
	if len(arr) < 2 {
		*issues = append(*issues, zodIssue{path,
			"Too small: expected array to have >=2 items"})
		return
	}
	if len(arr) > 2 {
		*issues = append(*issues, zodIssue{path,
			"Too big: expected array to have <=2 items"})
	}
	vNumber(issues, joinPath(path, 0), arr[0], true,
		f64p(-90), f64p(90), "", "")
	vNumber(issues, joinPath(path, 1), arr[1], true,
		f64p(-180), f64p(180), "", "")
}

func validatePetaShape(issues *[]zodIssue, path []any, v any) *store.Obj {
	o, ok := vObject(issues, path, v, true)
	if !ok {
		return nil
	}
	out := store.NewObj()
	idRaw, idPresent := objField(o, "id")
	if id, valid := vString(issues, joinPath(path, "id"),
		idRaw, idPresent, 1, 100, "", ""); valid {
		out.Set("id", id)
	}
	typeRaw, typePresent := objField(o, "type")
	if typ, valid := vEnum(issues, joinPath(path, "type"),
		typeRaw, typePresent, petaShapeTypes); valid {
		out.Set("type", typ)
	}
	coordPath := joinPath(path, "coordinates")
	coordRaw, coordPresent := objField(o, "coordinates")
	if arr, isArr := coordRaw.([]any); isArr && coordPresent {
		for i, el := range arr {
			validatePetaCoordTuple(issues, joinPath(coordPath, i), el)
		}
		vArrayLen(issues, coordPath, len(arr), 1, 1000, "")
		out.Set("coordinates", coordRaw)
	} else {
		*issues = append(*issues, zodIssue{coordPath,
			zodInvalidType("array", coordRaw, coordPresent)})
	}
	if propsRaw, present := objField(o, "properties"); present {
		propsPath := joinPath(path, "properties")
		if props, ok := vObject(issues, propsPath, propsRaw, true); ok {
			propsOut := store.NewObj()
			if raw, p := objField(props, "text"); p {
				if s, valid := vString(issues,
					joinPath(propsPath, "text"), raw, true,
					-1, 500, "", ""); valid {
					propsOut.Set("text", s)
				}
			}
			if raw, p := objField(props, "color"); p {
				if s, valid := vString(issues,
					joinPath(propsPath, "color"), raw, true,
					-1, 50, "", ""); valid {
					propsOut.Set("color", s)
				}
			}
			if raw, p := objField(props, "radiusM"); p {
				if n, valid := vNumber(issues,
					joinPath(propsPath, "radiusM"), raw, true,
					f64p(0), nil, "", ""); valid {
					propsOut.Set("radiusM", n)
				}
			}
			if raw, p := objField(props, "strokeWidth"); p {
				if n, valid := vNumber(issues,
					joinPath(propsPath, "strokeWidth"), raw, true,
					f64p(0), f64p(100), "", ""); valid {
					propsOut.Set("strokeWidth", n)
				}
			}
			out.Set("properties", propsOut)
		}
	}
	return out
}

func validatePetaShapes(issues *[]zodIssue, path []any,
	v any, present bool) []any {
	arr, isArr := v.([]any)
	if !isArr || !present {
		*issues = append(*issues, zodIssue{path,
			zodInvalidType("array", v, present)})
		return nil
	}
	out := []any{}
	for i, el := range arr {
		out = append(out, validatePetaShape(issues, joinPath(path, i), el))
	}
	vArrayLen(issues, path, len(arr), -1, 2000, "")
	return out
}

// validatePetaFields urutan skema name, layerOrder, opacity,
// visible, shapes. create: name+shapes wajib; update: semua
// opsional. Mengembalikan jumlah field dikenal yang hadir.
func validatePetaFields(issues *[]zodIssue, o *store.Obj,
	create bool) (store.PetaLayerInput, int) {
	var in store.PetaLayerInput
	presentCount := 0
	if raw, present := objField(o, "name"); present || create {
		if present {
			presentCount++
		}
		// trim di zod lalu min/max atas hasil trim.
		if s, isStr := raw.(string); isStr && present {
			trimmed := fase1.JSTrim(s)
			if _, valid := vString(issues, []any{"name"}, trimmed, true,
				1, 160, "Nama layer wajib diisi", ""); valid {
				in.Name = &trimmed
			}
		} else {
			vString(issues, []any{"name"}, raw, present,
				1, 160, "Nama layer wajib diisi", "")
		}
	}
	if raw, present := objField(o, "layerOrder"); present {
		presentCount++
		if n, valid := vInt(issues, []any{"layerOrder"}, raw, true); valid {
			in.LayerOrder = &n
		}
	}
	if raw, present := objField(o, "opacity"); present {
		presentCount++
		if n, valid := vNumber(issues, []any{"opacity"}, raw, true,
			f64p(0), f64p(1), "", ""); valid {
			in.Opacity = &n
		}
	}
	if raw, present := objField(o, "visible"); present {
		presentCount++
		if b, valid := vBool(issues, []any{"visible"}, raw, true); valid {
			in.Visible = &b
		}
	}
	if raw, present := objField(o, "shapes"); present || create {
		if present {
			presentCount++
		}
		in.ShapesSet = present
		in.Shapes = validatePetaShapes(issues, []any{"shapes"}, raw, present)
	}
	return in, presentCount
}

func validatePetaCreate(body any) (store.PetaLayerInput, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return store.PetaLayerInput{}, issues
	}
	in, _ := validatePetaFields(&issues, o, true)
	return in, issues
}

func validatePetaUpdate(body any) (store.PetaLayerInput, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return store.PetaLayerInput{}, issues
	}
	in, presentCount := validatePetaFields(&issues, o, false)
	// Refine hanya bila parse objek lolos (field asing terbuang).
	if len(issues) == 0 && presentCount == 0 {
		issues = append(issues, zodIssue{nil, "Tidak ada field untuk diubah"})
	}
	return in, issues
}
