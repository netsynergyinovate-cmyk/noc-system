package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"noc-isp/backend/internal/store"
)

// Batch 9 drawing-layers mutasi 7 Jalur A, flag Next
// GO_MAP_DRAWING_WRITE literal "1" bawaan mati, independen flag
// baca Batch 8. Izin 7/7 sesi-saja tanpa permission/audit persis
// legacy (Q1 blocker flag: role user/kosong/asing + api-key
// read-write bisa ubah/hapus semua lapisan; flag ditahan sampai
// penegasan pengguna). Cap body 1 MiB 413 datar tercatat (Q2),
// proxy 30 dtk / handler ctx 25 dtk, batch/reorder tanpa
// transaksi commit parsial persis legacy (Q3), 500 datar generik
// tanpa bocor DB (Q4), details format() bersarang penuh (Q5).
// Content-type diabaikan, field asing dibuang semua level,
// shapes disimpan hasil strip.

const drawingWriteBodyCap = 1 << 20

type MapDrawingWriteStore interface {
	CreateDrawingLayer(ctx context.Context, in store.DrawingLayerInput, createdBy string, now time.Time) (*store.Obj, error)
	DrawingLayerExists(ctx context.Context, id string) (bool, error)
	UpdateDrawingLayer(ctx context.Context, id string, in store.DrawingLayerInput, now time.Time) (*store.Obj, error)
	DeleteDrawingLayer(ctx context.Context, id string) (bool, error)
	BatchSaveDrawingLayers(ctx context.Context, items []store.DrawingBatchItem, now func() time.Time) ([]*store.Obj, error)
	ReorderDrawingLayers(ctx context.Context, items []store.DrawingReorderItem, now func() time.Time) ([]*store.Obj, error)
	UpdateDrawingLayerOpacity(ctx context.Context, id string, opacity float64, now time.Time) (*store.Obj, error)
}

type mapDrawingWriteAPI struct {
	store  MapDrawingWriteStore
	logger *slog.Logger
	now    func() time.Time
}

// registerMapDrawingWrite: 7 mutasi + stub 405. readRegistered =
// GET Batch 8 hidup; stub collection/{id} didaftarkan registerMapRead
// dengan Allow gabungan bila keduanya hidup, di sini bila write saja.
// Literal reorder menang {id} POST/PATCH; GET/DELETE reorder jatuh
// ke handler/stub {id} persis Next (stub reorder method eksplisit).
func registerMapDrawingWrite(mux *http.ServeMux, opts Options, readRegistered bool) {
	api := &mapDrawingWriteAPI{
		store:  opts.MapDrawingWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("POST /api/map/drawing-layers", session(api.create))
	mux.Handle("PUT /api/map/drawing-layers", session(api.batch))
	mux.Handle("PATCH /api/map/drawing-layers/{id}", session(api.patch))
	mux.Handle("DELETE /api/map/drawing-layers/{id}", session(api.remove))
	mux.Handle("PATCH /api/map/drawing-layers/{id}/opacity",
		session(api.opacity))
	mux.Handle("POST /api/map/drawing-layers/reorder",
		session(api.reorder))
	mux.Handle("PATCH /api/map/drawing-layers/reorder",
		session(api.reorder))
	if !readRegistered {
		mux.Handle("/api/map/drawing-layers",
			methodNotAllowed("POST, PUT"))
		mux.Handle("/api/map/drawing-layers/{id}",
			methodNotAllowed("PATCH, DELETE"))
	}
	for _, method := range []string{"PUT", "OPTIONS"} {
		mux.Handle(method+" /api/map/drawing-layers/reorder",
			methodNotAllowed("POST, PATCH"))
	}
	mux.Handle("/api/map/drawing-layers/{id}/opacity",
		methodNotAllowed("PATCH"))
}

func (api *mapDrawingWriteAPI) flatError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("map-drawing-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError, mapGenericMsg)
}

func writeDrawingValidation(w http.ResponseWriter, message string, issues []zodIssue) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		OK      bool            `json:"ok"`
		Error   string          `json:"error"`
		Details zodNestedFormat `json:"details"`
	}{false, message, buildZodNestedFormat(issues)})
}

// readDrawingBody: cap 1 MiB 413 datar (Q2); content-type
// diabaikan; JSON rusak/kosong = null persis request.json().catch.
func (api *mapDrawingWriteAPI) readDrawingBody(w http.ResponseWriter,
	r *http.Request, path string) (any, bool) {
	body, tooLarge, err := readCappedBody(r, drawingWriteBodyCap)
	if err != nil {
		api.flatError(w, path, err)
		return nil, false
	}
	if tooLarge {
		writeFlatOKError(w, http.StatusRequestEntityTooLarge,
			"Body permintaan terlalu besar.")
		return nil, false
	}
	body = trimUTF8BOM(body)
	if _, _, _, valid := parseOrderedJSONObject(body); !valid {
		return nil, true // null
	}
	v, err := store.ParseJSJSON(body)
	if err != nil {
		return nil, true
	}
	return v, true
}

func drawingEnvelope(data any) *store.Obj {
	o := store.NewObj()
	o.Set("ok", true)
	o.Set("success", true)
	o.Set("data", data)
	return o
}

func (api *mapDrawingWriteAPI) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	body, ok := api.readDrawingBody(w, r, "/api/map/drawing-layers")
	if !ok {
		return
	}
	in, issues := validateDrawingCreate(body)
	if len(issues) > 0 {
		writeDrawingValidation(w,
			"Data masukan lapisan gambar tidak valid", issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	row, err := api.store.CreateDrawingLayer(ctx, in, actor.UserID, api.now())
	if err != nil {
		api.flatError(w, "/api/map/drawing-layers", err)
		return
	}
	writeFase1JSON(w, http.StatusCreated, drawingEnvelope(row))
}

func (api *mapDrawingWriteAPI) batch(w http.ResponseWriter, r *http.Request) {
	body, ok := api.readDrawingBody(w, r, "/api/map/drawing-layers")
	if !ok {
		return
	}
	items, issues := validateDrawingBatch(body)
	if len(issues) > 0 {
		writeDrawingValidation(w,
			"Data batch simpan lapisan tidak valid", issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	rows, err := api.store.BatchSaveDrawingLayers(ctx, items, api.now)
	if err != nil {
		api.flatError(w, "/api/map/drawing-layers", err)
		return
	}
	o := store.NewObj()
	o.Set("ok", true)
	o.Set("success", true)
	o.Set("message", fmt.Sprintf(
		"%d lapisan berhasil disimpan ke PostgreSQL operasional",
		len(rows)))
	o.Set("data", rows)
	writeFase1JSON(w, http.StatusOK, o)
}

// existsFirst: cek-ada sebelum body dibaca/divalidasi (id asing +
// body rusak = 404 datar persis legacy).
func (api *mapDrawingWriteAPI) existsFirst(w http.ResponseWriter,
	r *http.Request, path string) (string, bool) {
	id := r.PathValue("id")
	ctx, cancel := mapContext(r)
	defer cancel()
	exists, err := api.store.DrawingLayerExists(ctx, id)
	if err != nil {
		api.flatError(w, path, err)
		return "", false
	}
	if !exists {
		writeFlatOKError(w, http.StatusNotFound,
			"Lapisan gambar tidak ditemukan")
		return "", false
	}
	return id, true
}

func (api *mapDrawingWriteAPI) patch(w http.ResponseWriter, r *http.Request) {
	path := "/api/map/drawing-layers/{id}"
	id, ok := api.existsFirst(w, r, path)
	if !ok {
		return
	}
	body, ok := api.readDrawingBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validateDrawingUpdate(body)
	if len(issues) > 0 {
		writeDrawingValidation(w,
			"Data pembaruan lapisan gambar tidak valid", issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	row, err := api.store.UpdateDrawingLayer(ctx, id, in, api.now())
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	// Balapan hapus: data null tetap 200 persis legacy.
	writeFase1JSON(w, http.StatusOK, drawingEnvelope(row))
}

func (api *mapDrawingWriteAPI) remove(w http.ResponseWriter, r *http.Request) {
	path := "/api/map/drawing-layers/{id}"
	id, ok := api.existsFirst(w, r, path)
	if !ok {
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	success, err := api.store.DeleteDrawingLayer(ctx, id)
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	// Balapan hapus: ok/success false, pesan tetap sama, 200.
	o := store.NewObj()
	o.Set("ok", success)
	o.Set("success", success)
	o.Set("message", "Lapisan gambar berhasil dihapus")
	writeFase1JSON(w, http.StatusOK, o)
}

func (api *mapDrawingWriteAPI) opacity(w http.ResponseWriter, r *http.Request) {
	path := "/api/map/drawing-layers/{id}/opacity"
	id, ok := api.existsFirst(w, r, path)
	if !ok {
		return
	}
	body, ok := api.readDrawingBody(w, r, path)
	if !ok {
		return
	}
	opacity, issues := validateDrawingOpacity(body)
	if len(issues) > 0 {
		writeDrawingValidation(w,
			"Nilai transparansi tidak valid (harus berada di rentang 0.0 hingga 1.0)",
			issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	row, err := api.store.UpdateDrawingLayerOpacity(ctx, id, opacity, api.now())
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, drawingEnvelope(row))
}

func (api *mapDrawingWriteAPI) reorder(w http.ResponseWriter, r *http.Request) {
	path := "/api/map/drawing-layers/reorder"
	body, ok := api.readDrawingBody(w, r, path)
	if !ok {
		return
	}
	items, issues := validateDrawingReorder(body)
	if len(issues) > 0 {
		writeDrawingValidation(w,
			"Data urutan lapisan gambar tidak valid", issues)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	rows, err := api.store.ReorderDrawingLayers(ctx, items, api.now)
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	o := drawingEnvelope(rows)
	o.Set("count", len(rows))
	writeFase1JSON(w, http.StatusOK, o)
}

// --- validasi drawing persis validators/map-drawing-layers.ts ---

var drawingShapeTypes = []string{
	"rectangle", "circle", "arrow", "line", "text", "polygon",
}

// validateCoordUnion: union tuple [n,n] | array tuple; issue =
// gabungan cabang tuple lalu cabang array (format() ekspansi).
func validateCoordUnion(path []any, v any, present bool) []zodIssue {
	tupleIssues := validateNumberTuple(path, v, present)
	if len(tupleIssues) == 0 {
		return nil
	}
	var arrayIssues []zodIssue
	arr, isArr := v.([]any)
	if !isArr || !present {
		arrayIssues = append(arrayIssues, zodIssue{path,
			zodInvalidType("array", v, present)})
	} else {
		for i, el := range arr {
			arrayIssues = append(arrayIssues,
				validateNumberTuple(joinPath(path, i), el, true)...)
		}
	}
	if len(arrayIssues) == 0 {
		return nil
	}
	return append(tupleIssues, arrayIssues...)
}

// validateNumberTuple: z.tuple([z.number(), z.number()]); panjang
// issue dulu, elemen dicek hanya bila len >= 2 (dua pertama).
func validateNumberTuple(path []any, v any, present bool) []zodIssue {
	arr, isArr := v.([]any)
	if !isArr || !present {
		return []zodIssue{{path, zodInvalidType("tuple", v, present)}}
	}
	var issues []zodIssue
	if len(arr) < 2 {
		issues = append(issues, zodIssue{path,
			"Too small: expected array to have >=2 items"})
		return issues
	}
	if len(arr) > 2 {
		issues = append(issues, zodIssue{path,
			"Too big: expected array to have <=2 items"})
	}
	for i := 0; i < 2; i++ {
		vNumber(&issues, joinPath(path, i), arr[i], true, nil, nil, "", "")
	}
	return issues
}

type drawingPropField struct {
	name    string
	numeric bool
}

var drawingPropFields = []drawingPropField{
	{"width", true}, {"height", true}, {"radius", true},
	{"color", false}, {"fillColor", false}, {"strokeWidth", true},
	{"text", false}, {"fontSize", true}, {"rotation", true},
	{"geoCoordinates", false}, {"geoRadius", true},
}

// validateDrawingShape: strip field asing semua level, urutan
// kunci hasil = urutan skema.
func validateDrawingShape(issues *[]zodIssue, path []any, v any) *store.Obj {
	o, ok := vObject(issues, path, v, true)
	if !ok {
		return nil
	}
	out := store.NewObj()
	idRaw, idPresent := objField(o, "id")
	if id, valid := vString(issues, joinPath(path, "id"),
		idRaw, idPresent, 1, -1, "", ""); valid {
		out.Set("id", id)
	}
	typeRaw, typePresent := objField(o, "type")
	if typ, valid := vEnum(issues, joinPath(path, "type"),
		typeRaw, typePresent, drawingShapeTypes); valid {
		out.Set("type", typ)
	}
	coordRaw, coordPresent := objField(o, "coordinates")
	coordIssues := validateCoordUnion(
		joinPath(path, "coordinates"), coordRaw, coordPresent)
	*issues = append(*issues, coordIssues...)
	if len(coordIssues) == 0 {
		out.Set("coordinates", coordRaw)
	}
	propsRaw, propsPresent := objField(o, "properties")
	propsPath := joinPath(path, "properties")
	if props, ok := vObject(issues, propsPath, propsRaw, propsPresent); ok {
		propsOut := store.NewObj()
		for _, f := range drawingPropFields {
			raw, present := objField(props, f.name)
			if !present {
				continue
			}
			fieldPath := joinPath(propsPath, f.name)
			switch {
			case f.name == "geoCoordinates":
				geoIssues := validateCoordUnion(fieldPath, raw, true)
				*issues = append(*issues, geoIssues...)
				if len(geoIssues) == 0 {
					propsOut.Set(f.name, raw)
				}
			case f.numeric:
				if n, valid := vNumber(issues, fieldPath, raw, true,
					nil, nil, "", ""); valid {
					propsOut.Set(f.name, n)
				}
			default:
				if s, valid := vString(issues, fieldPath, raw, true,
					-1, -1, "", ""); valid {
					propsOut.Set(f.name, s)
				}
			}
		}
		out.Set("properties", propsOut)
	}
	return out
}

func validateDrawingShapes(issues *[]zodIssue, path []any,
	v any, present bool) []any {
	arr, isArr := v.([]any)
	if !isArr || !present {
		*issues = append(*issues, zodIssue{path,
			zodInvalidType("array", v, present)})
		return nil
	}
	out := []any{}
	for i, el := range arr {
		out = append(out,
			validateDrawingShape(issues, joinPath(path, i), el))
	}
	return out
}

// validateDrawingFields field bersama create/update/batch item.
// mode: "create" (name wajib pesan khusus + default), "update"
// (semua opsional), "batch" (opsional + description nullable).
func validateDrawingFields(issues *[]zodIssue, path []any,
	o *store.Obj, mode string) store.DrawingLayerInput {
	var in store.DrawingLayerInput
	// name
	if raw, present := objField(o, "name"); present || mode == "create" {
		minMsg := ""
		if mode == "create" {
			minMsg = "Nama lapisan gambar wajib diisi"
		}
		if s, valid := vString(issues, joinPath(path, "name"),
			raw, present, 1, 100, minMsg, ""); valid {
			in.Name = &s
		}
	}
	// description
	if raw, present := objField(o, "description"); present {
		in.DescriptionSet = true
		if raw == nil && mode == "batch" {
			in.Description = nil
		} else if s, valid := vString(issues,
			joinPath(path, "description"), raw, true, -1, 500, "", ""); valid {
			in.Description = &s
		}
	}
	// opacity
	if raw, present := objField(o, "opacity"); present {
		if n, valid := vNumber(issues, joinPath(path, "opacity"),
			raw, true, f64p(0), f64p(1), "", ""); valid {
			in.Opacity = &n
		}
	} else if mode == "create" {
		in.Opacity = f64p(1)
	}
	// zIndex
	if raw, present := objField(o, "zIndex"); present {
		if n, valid := vInt(issues, joinPath(path, "zIndex"),
			raw, true); valid {
			in.ZIndex = &n
		}
	} else if mode == "create" {
		in.ZIndex = f64p(1)
	}
	// isVisible
	if raw, present := objField(o, "isVisible"); present {
		if b, valid := vBool(issues, joinPath(path, "isVisible"),
			raw, true); valid {
			in.IsVisible = &b
		}
	} else if mode == "create" {
		visible := true
		in.IsVisible = &visible
	}
	// shapes
	if raw, present := objField(o, "shapes"); present {
		in.ShapesSet = true
		in.Shapes = validateDrawingShapes(issues,
			joinPath(path, "shapes"), raw, true)
	} else if mode == "create" {
		in.ShapesSet = true
		in.Shapes = []any{}
	}
	return in
}

func validateDrawingCreate(body any) (store.DrawingLayerInput, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return store.DrawingLayerInput{}, issues
	}
	return validateDrawingFields(&issues, nil, o, "create"), issues
}

func validateDrawingUpdate(body any) (store.DrawingLayerInput, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return store.DrawingLayerInput{}, issues
	}
	return validateDrawingFields(&issues, nil, o, "update"), issues
}

func validateDrawingBatch(body any) ([]store.DrawingBatchItem, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return nil, issues
	}
	raw, present := objField(o, "layers")
	arr, isArr := raw.([]any)
	if !isArr || !present {
		issues = append(issues, zodIssue{[]any{"layers"},
			zodInvalidType("array", raw, present)})
		return nil, issues
	}
	items := []store.DrawingBatchItem{}
	for i, el := range arr {
		itemPath := []any{"layers", i}
		item, ok := vObject(&issues, itemPath, el, true)
		if !ok {
			continue
		}
		var batchItem store.DrawingBatchItem
		idRaw, idPresent := objField(item, "id")
		if id, valid := vString(&issues, joinPath(itemPath, "id"),
			idRaw, idPresent, 1, -1, "", ""); valid {
			batchItem.ID = id
		}
		batchItem.Input = validateDrawingFields(
			&issues, itemPath, item, "batch")
		items = append(items, batchItem)
	}
	return items, issues
}

func validateDrawingReorder(body any) ([]store.DrawingReorderItem, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return nil, issues
	}
	raw, present := objField(o, "layers")
	arr, isArr := raw.([]any)
	if !isArr || !present {
		issues = append(issues, zodIssue{[]any{"layers"},
			zodInvalidType("array", raw, present)})
		return nil, issues
	}
	items := []store.DrawingReorderItem{}
	for i, el := range arr {
		itemPath := []any{"layers", i}
		item, ok := vObject(&issues, itemPath, el, true)
		if !ok {
			continue
		}
		var reorderItem store.DrawingReorderItem
		idRaw, idPresent := objField(item, "id")
		if id, valid := vString(&issues, joinPath(itemPath, "id"),
			idRaw, idPresent, 1, -1, "ID lapisan wajib diisi", ""); valid {
			reorderItem.ID = id
		}
		zRaw, zPresent := objField(item, "zIndex")
		if n, valid := vInt(&issues, joinPath(itemPath, "zIndex"),
			zRaw, zPresent); valid {
			reorderItem.ZIndex = n
		}
		items = append(items, reorderItem)
	}
	vArrayLen(&issues, []any{"layers"}, len(arr), 1, -1,
		"Minimal satu lapisan untuk diurutkan")
	return items, issues
}

func validateDrawingOpacity(body any) (float64, []zodIssue) {
	var issues []zodIssue
	o, ok := vObject(&issues, nil, body, true)
	if !ok {
		return 0, issues
	}
	raw, present := objField(o, "opacity")
	n, _ := vNumber(&issues, []any{"opacity"}, raw, present,
		f64p(0), f64p(1),
		"Transparansi minimal 0.0", "Transparansi maksimal 1.0")
	return n, issues
}
