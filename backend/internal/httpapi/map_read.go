package httpapi

import (
	"context"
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

// Batch 8 map baca 21 GET Jalur A, flag GO_MAP_READ (proxy Next,
// bawaan mati literal "1"). Izin 21/21 sesi-saja persis legacy
// (PII massal ke role user/kosong + api-key read, Q blocker flag).
// Mock/fallback sintesis persis legacy (Q tercatat). Error bentuk
// persis per endpoint; pesan DB generik (selisih disetujui pola
// batch lama). Cap grup nominal 16 KiB, timeout proxy 30 dtk /
// handler ctx 25 dtk. Tanpa WithAudit tambahan. Mutasi file route
// sama tetap legacy (proxy sisipan GET saja).

type MapReadStore interface {
	Cables(ctx context.Context) (*store.Obj, error)
	CablesByZoom(ctx context.Context, q store.CableZoomQuery) (*store.Obj, error)
	CustomersMap(ctx context.Context, q store.CustomerMapQuery, viewport bool) (*store.Obj, error)
	CustomerMapDetail(ctx context.Context, id string) (*store.Obj, error)
	CustomerLocation(ctx context.Context, id string) (*store.Obj, error)
	MapConfig(includeLegend bool) *store.Obj
	Legend() *store.Obj
	DataSource(ctx context.Context) *store.Obj
	DrawingLayers(ctx context.Context, visibleOnly bool, search string) (*store.Obj, error)
	DrawingLayer(ctx context.Context, id string) (*store.Obj, error)
	Routes(ctx context.Context) (*store.Obj, error)
	RouteTail(ctx context.Context, id string) (*store.Obj, error)
	InfrastructureList(ctx context.Context, q store.MapInfraListQuery) *store.Obj
	InfrastructureDetail(ctx context.Context, idOrName string, forceMock bool) *store.Obj
	Hierarchy(ctx context.Context) *store.Obj
	Layers(ctx context.Context, layer *string) (*store.Obj, error)
	Markers(ctx context.Context, typ, status, search string) (*store.Obj, error)
	Network(ctx context.Context, q store.NetworkQuery) (*store.Obj, error)
}

type mapReadAPI struct {
	store  MapReadStore
	logger *slog.Logger
}

func mapContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 25*time.Second)
}

// drawingWriteRegistered (Batch 9) + locationWriteRegistered
// (Batch 10) + infraWriteRegistered (Batch 11) +
// cablesRoutesWriteRegistered (Batch 12): stub path sama
// Allow gabungan GET baca + mutasi tulis.
func registerMapRead(mux *http.ServeMux, opts Options, drawingWriteRegistered, locationWriteRegistered, infraWriteRegistered, cablesRoutesWriteRegistered bool) {
	api := &mapReadAPI{store: opts.MapRead, logger: batch2Logger(opts)}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	// Literal menang {id} (mux Go): customers/viewport literal.
	mux.Handle("GET /api/map/cables", session(api.cables))
	mux.Handle("GET /api/map/cables/zoom", session(api.cablesZoom))
	mux.Handle("GET /api/map/config", session(api.config))
	mux.Handle("GET /api/map/customers", session(api.customers))
	mux.Handle("GET /api/map/customers/viewport", session(api.viewport))
	mux.Handle("GET /api/map/customers/{id}", session(api.customerDetail))
	mux.Handle("GET /api/map/customers/{id}/location", session(api.customerLocation))
	mux.Handle("GET /api/map/data-source", session(api.dataSource))
	mux.Handle("GET /api/map/drawing-layers", session(api.drawingLayers))
	mux.Handle("GET /api/map/drawing-layers/{id}", session(api.drawingLayer))
	mux.Handle("GET /api/map/hierarchy", session(api.hierarchy))
	mux.Handle("GET /api/map/infrastructure", session(api.infrastructure))
	mux.Handle("GET /api/map/infrastructure/{id}", session(api.infrastructureDetail))
	mux.Handle("GET /api/map/infrastructure/{id}/location", session(api.infrastructureLocation))
	mux.Handle("GET /api/map/layers", session(api.layers))
	mux.Handle("GET /api/map/legend", session(api.legend))
	mux.Handle("GET /api/map/markers", session(api.markers))
	mux.Handle("GET /api/map/network", session(api.network))
	mux.Handle("GET /api/map/routes", session(api.routes))
	mux.Handle("GET /api/map/routes/{id}/tail", session(api.routeTail))
	mux.Handle("GET /api/map/unified", session(api.network))
	// Method lain Go-direct 405 tercatat; mutasi legacy tetap jalan
	// lewat proxy Next (sisipan GET saja). Methodless literal/{id}
	// konflik mux: method eksplisit untuk keduanya (pola Batch 6).
	for _, path := range []string{
		"/api/map/customers/viewport", "/api/map/customers/{id}",
	} {
		for _, method := range []string{
			"POST", "PATCH", "PUT", "DELETE", "OPTIONS"} {
			mux.Handle(method+" "+path, methodNotAllowed("GET, HEAD"))
		}
	}
	for _, path := range []string{
		"/api/map/cables/zoom", "/api/map/config",
		"/api/map/customers",
		"/api/map/data-source",
		"/api/map/layers",
		"/api/map/legend", "/api/map/markers", "/api/map/network",
		"/api/map/routes/{id}/tail",
		"/api/map/unified",
	} {
		mux.Handle(path, methodNotAllowed("GET, HEAD"))
	}
	allowCablesRoutes := "GET, HEAD"
	if cablesRoutesWriteRegistered {
		allowCablesRoutes = "GET, HEAD, POST"
	}
	mux.Handle("/api/map/cables", methodNotAllowed(allowCablesRoutes))
	mux.Handle("/api/map/routes", methodNotAllowed(allowCablesRoutes))
	allowInfra := "GET, HEAD"
	allowInfraID := "GET, HEAD"
	allowInfraLocation := "GET, HEAD"
	if infraWriteRegistered {
		allowInfra = "GET, HEAD, POST, PATCH, DELETE"
		allowInfraID = "GET, HEAD, PATCH, PUT, DELETE"
		allowInfraLocation = "GET, HEAD, PATCH, PUT, POST"
	}
	mux.Handle("/api/map/infrastructure", methodNotAllowed(allowInfra))
	mux.Handle("/api/map/infrastructure/{id}",
		methodNotAllowed(allowInfraID))
	mux.Handle("/api/map/infrastructure/{id}/location",
		methodNotAllowed(allowInfraLocation))
	allowLocation := "GET, HEAD"
	allowHierarchy := "GET, HEAD"
	if locationWriteRegistered {
		allowLocation = "GET, HEAD, PATCH, PUT, POST"
		allowHierarchy = "GET, HEAD, POST"
		mux.Handle("/api/map/hierarchy/reassign",
			methodNotAllowed("POST"))
	}
	mux.Handle("/api/map/customers/{id}/location",
		methodNotAllowed(allowLocation))
	mux.Handle("/api/map/hierarchy", methodNotAllowed(allowHierarchy))
	allowDrawing := "GET, HEAD"
	allowDrawingID := "GET, HEAD"
	if drawingWriteRegistered {
		allowDrawing = "GET, HEAD, POST, PUT"
		allowDrawingID = "GET, HEAD, PATCH, DELETE"
	}
	mux.Handle("/api/map/drawing-layers", methodNotAllowed(allowDrawing))
	mux.Handle("/api/map/drawing-layers/{id}",
		methodNotAllowed(allowDrawingID))
}

// --- error helpers bentuk persis legacy, pesan DB generik ---

const mapGenericMsg = "Terjadi kesalahan. Silakan coba lagi."

func (api *mapReadAPI) flatError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("map-read handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError, mapGenericMsg)
}

func (api *mapReadAPI) nestedError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("map-read handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

func writeMapFlatValidation(w http.ResponseWriter, message string, details customersZodFormat) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		OK      bool               `json:"ok"`
		Error   string             `json:"error"`
		Details customersZodFormat `json:"details"`
	}{false, message, details})
}

// --- parsing zod coerce persis urutan schema ---

type zodParse struct {
	details customersZodFormat
}

func (z *zodParse) add(field string, msgs []string) {
	if len(msgs) > 0 {
		z.details.fields = append(z.details.fields,
			zodFieldErrors{field, msgs})
	}
}

// coerceNumberZod: z.coerce.number() + min/max opsional, pesan v4.
func coerceNumberZod(raw string, min, max *float64) (float64, []string, bool) {
	n := fase1.JSNumberString(raw)
	if math.IsNaN(n) {
		return 0, []string{"Invalid input: expected number, received NaN"}, false
	}
	if math.IsInf(n, 1) {
		return 0, []string{"Invalid input: expected number, received Infinity"}, false
	}
	if math.IsInf(n, -1) {
		return 0, []string{"Invalid input: expected number, received -Infinity"}, false
	}
	var msgs []string
	if min != nil && n < *min {
		msgs = append(msgs, "Too small: expected number to be >="+
			strconv.FormatFloat(*min, 'f', -1, 64))
	}
	if max != nil && n > *max {
		msgs = append(msgs, "Too big: expected number to be <="+
			strconv.FormatFloat(*max, 'f', -1, 64))
	}
	return n, msgs, true
}

func f64p(v float64) *float64 { return &v }

// optNumber: field opsional; absen -> nil. Nilai tetap terpakai
// walau batas dilanggar (zod refine), NaN/Inf abort nil.
func (z *zodParse) optNumber(r *http.Request, field string, min, max *float64) *float64 {
	raw, ok := queryFirst(r, field)
	if !ok {
		return nil
	}
	n, msgs, usable := coerceNumberZod(raw, min, max)
	z.add(field, msgs)
	if !usable {
		return nil
	}
	return &n
}

func (z *zodParse) bounds(r *http.Request) store.BoundsQuery {
	var b store.BoundsQuery
	b.MinLat = z.optNumber(r, "minLat", f64p(-90), f64p(90))
	b.MaxLat = z.optNumber(r, "maxLat", f64p(-90), f64p(90))
	b.MinLng = z.optNumber(r, "minLng", f64p(-180), f64p(180))
	b.MaxLng = z.optNumber(r, "maxLng", f64p(-180), f64p(180))
	b.South = z.optNumber(r, "south", f64p(-90), f64p(90))
	b.North = z.optNumber(r, "north", f64p(-90), f64p(90))
	b.West = z.optNumber(r, "west", f64p(-180), f64p(180))
	b.East = z.optNumber(r, "east", f64p(-180), f64p(180))
	if raw, ok := queryFirst(r, "bbox"); ok {
		b.BBox = &raw
	}
	b.Buffer = 0.15
	if raw, ok := queryFirst(r, "buffer"); ok {
		n, msgs, usable := coerceNumberZod(raw, f64p(0), f64p(1))
		z.add("buffer", msgs)
		if usable {
			b.Buffer = n
		}
	}
	return b
}

func (z *zodParse) enumField(r *http.Request, field string, options []string, def string) string {
	raw, ok := queryFirst(r, field)
	if !ok {
		return def
	}
	for _, o := range options {
		if raw == o {
			return raw
		}
	}
	z.add(field, []string{enumMessage(options)})
	return def
}

func (z *zodParse) trimString(r *http.Request, field string) *string {
	raw, ok := queryFirst(r, field)
	if !ok {
		return nil
	}
	t := fase1.JSTrim(raw)
	return &t
}

// intField: z.coerce.number().int() batas; def bila absen/abort.
func (z *zodParse) intField(r *http.Request, field string, positive, nonnegative bool, max float64, def float64) float64 {
	raw, ok := queryFirst(r, field)
	if !ok {
		return def
	}
	n, msgs, usable := coerceIntZod(raw, positive, nonnegative, max)
	// zoom min 1 memakai pesan >=1, bukan positive >0.
	z.add(field, msgs)
	if !usable {
		return def
	}
	return n
}

// zoomField: int min1 max22 (pesan >=1/<=22 persis zod).
func (z *zodParse) zoomField(r *http.Request, def *float64) *float64 {
	raw, ok := queryFirst(r, "zoom")
	if !ok {
		return def
	}
	n := fase1.JSNumberString(raw)
	var msgs []string
	usable := true
	switch {
	case math.IsNaN(n):
		msgs = []string{"Invalid input: expected number, received NaN"}
		usable = false
	case math.IsInf(n, 1):
		msgs = []string{"Invalid input: expected number, received Infinity"}
		usable = false
	case math.IsInf(n, -1):
		msgs = []string{"Invalid input: expected number, received -Infinity"}
		usable = false
	case n != math.Trunc(n):
		msgs = []string{"Invalid input: expected int, received number"}
		usable = false
	default:
		if n < 1 {
			msgs = append(msgs, "Too small: expected number to be >=1")
		}
		if n > 22 {
			msgs = append(msgs, "Too big: expected number to be <=22")
		}
	}
	z.add("zoom", msgs)
	if !usable {
		return def
	}
	return &n
}

// coerceBool: z.coerce.boolean string non-kosong apa pun true.
func coerceBool(r *http.Request, field string) (bool, bool) {
	raw, ok := queryFirst(r, field)
	if !ok {
		return false, false
	}
	return raw != "", true
}

func parseCableZoom(r *http.Request) (store.CableZoomQuery, customersZodFormat) {
	var z zodParse
	var q store.CableZoomQuery
	zoom := z.zoomField(r, f64p(15))
	q.Zoom = *zoom
	q.Bounds = z.bounds(r)
	q.Type = z.enumField(r, "type",
		[]string{"all", "backbone", "feeder", "distribution", "drop"}, "all")
	q.Status = z.enumField(r, "status",
		[]string{"all", "active", "warning", "offline"}, "all")
	if v, present := coerceBool(r, "includeDrop"); present {
		q.IncludeDrop = &v
	}
	q.ForceMock, _ = coerceBool(r, "forceMock")
	return q, z.details
}

var mapStatusOptions = []string{
	"all", "online", "offline", "weak", "isolir", "geocoded",
	"warning", "normal",
}

func parseCustomersMap(r *http.Request, viewport bool) (store.CustomerMapQuery, customersZodFormat) {
	var z zodParse
	var q store.CustomerMapQuery
	defLimit := 500.0
	if viewport {
		defLimit = 1000
		// Urutan schema viewport: bounds, buffer, zoom, status...
		q.Bounds = z.bounds(r)
		z.zoomField(r, nil)
		q.Status = z.enumField(r, "status", mapStatusOptions, "all")
		q.Odp = z.trimString(r, "odp")
		q.Region = z.trimString(r, "region")
		q.Search = z.trimString(r, "search")
		q.Q = z.trimString(r, "q")
		q.RouterID = z.trimString(r, "routerId")
		q.BillingStatus = z.enumField(r, "billingStatus",
			[]string{"all", "lunas", "isolir"}, "all")
		q.OpticalStatus = z.enumField(r, "opticalStatus",
			[]string{"all", "normal", "warning", "critical"}, "all")
		q.Limit = z.intField(r, "limit", true, false, 2000, defLimit)
		q.Offset = z.intField(r, "offset", false, true, -1, 0)
		coerceBool(r, "forceMock") // diteruskan legacy, diabaikan service
		return q, z.details
	}
	q.Status = z.enumField(r, "status", mapStatusOptions, "all")
	q.Odp = z.trimString(r, "odp")
	q.Region = z.trimString(r, "region")
	q.Search = z.trimString(r, "search")
	q.Q = z.trimString(r, "q")
	q.RouterID = z.trimString(r, "routerId")
	q.BillingStatus = z.enumField(r, "billingStatus",
		[]string{"all", "lunas", "isolir"}, "all")
	q.OpticalStatus = z.enumField(r, "opticalStatus",
		[]string{"all", "normal", "warning", "critical"}, "all")
	q.Bounds = z.bounds(r)
	z.zoomField(r, nil)
	q.Limit = z.intField(r, "limit", true, false, 2000, defLimit)
	q.Offset = z.intField(r, "offset", false, true, -1, 0)
	// forceMock tidak diteruskan route customers: diabaikan.
	return q, z.details
}

// --- handler 21 ---

func (api *mapReadAPI) cables(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	if _, hasZoom := queryFirst(r, "zoom"); hasZoom {
		q, details := parseCableZoom(r)
		if !details.hasErrors() {
			out, err := api.store.CablesByZoom(ctx, q)
			if err != nil {
				api.cablesError(w, err)
				return
			}
			writeFase1JSON(w, http.StatusOK, out)
			return
		}
		// Invalid diam-diam jatuh data penuh 200 persis legacy.
	}
	out, err := api.store.Cables(ctx)
	if err != nil {
		api.cablesError(w, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) cablesError(w http.ResponseWriter, err error) {
	api.logger.Error("map-read handler gagal", "path", "/api/map/cables",
		"errorClass", fmt.Sprintf("%T", err))
	writePlainError(w, http.StatusInternalServerError, mapGenericMsg)
}

func (api *mapReadAPI) cablesZoom(w http.ResponseWriter, r *http.Request) {
	q, details := parseCableZoom(r)
	if details.hasErrors() {
		writeMapFlatValidation(w,
			"Parameter query jalur kabel per zoom tidak valid", details)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CablesByZoom(ctx, q)
	if err != nil {
		api.flatError(w, "/api/map/cables/zoom", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) config(w http.ResponseWriter, r *http.Request) {
	includeLegend := false
	if v, ok := queryFirst(r, "includeLegend"); ok && v == "true" {
		includeLegend = true
	}
	if _, ok := queryFirst(r, "legend"); ok {
		includeLegend = true
	}
	writeFase1JSON(w, http.StatusOK, api.store.MapConfig(includeLegend))
}

func (api *mapReadAPI) customers(w http.ResponseWriter, r *http.Request) {
	q, details := parseCustomersMap(r, false)
	if details.hasErrors() {
		writeMapFlatValidation(w,
			"Parameter query penanda pelanggan peta tidak valid.", details)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomersMap(ctx, q, false)
	if err != nil {
		api.flatError(w, "/api/map/customers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) viewport(w http.ResponseWriter, r *http.Request) {
	q, details := parseCustomersMap(r, true)
	if details.hasErrors() {
		writeMapFlatValidation(w,
			"Parameter query viewport pelanggan peta tidak valid.", details)
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomersMap(ctx, q, true)
	if err != nil {
		api.flatError(w, "/api/map/customers/viewport", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) customerDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if fase1.JSTrim(id) == "" {
		writeFlatOKError(w, http.StatusBadRequest,
			"ID pelanggan peta wajib disertakan.")
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomerMapDetail(ctx, fase1.JSTrim(id))
	if err != nil {
		api.flatError(w, "/api/map/customers/{id}", err)
		return
	}
	if out == nil {
		writeFlatOKError(w, http.StatusNotFound,
			"Titik pelanggan '"+id+"' tidak ditemukan di sistem peta.")
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) customerLocation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomerLocation(ctx, id)
	if err != nil {
		api.flatError(w, "/api/map/customers/{id}/location", err)
		return
	}
	if out == nil {
		writeFlatOKError(w, http.StatusNotFound,
			"Titik pelanggan '"+id+"' tidak ditemukan di sistem peta.")
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) dataSource(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	writeFase1JSON(w, http.StatusOK, api.store.DataSource(ctx))
}

func (api *mapReadAPI) drawingLayers(w http.ResponseWriter, r *http.Request) {
	visibleOnly := false
	if v, ok := queryFirst(r, "visible"); ok && v == "true" {
		visibleOnly = true
	}
	search := ""
	if v, ok := queryFirst(r, "search"); ok {
		search = fase1.JSTrim(v)
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.DrawingLayers(ctx, visibleOnly, search)
	if err != nil {
		api.flatError(w, "/api/map/drawing-layers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) drawingLayer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.DrawingLayer(ctx, r.PathValue("id"))
	if err != nil {
		api.flatError(w, "/api/map/drawing-layers/{id}", err)
		return
	}
	if out == nil {
		writeFlatOKError(w, http.StatusNotFound,
			"Lapisan gambar tidak ditemukan")
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) hierarchy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	writeFase1JSON(w, http.StatusOK, api.store.Hierarchy(ctx))
}

func (api *mapReadAPI) infrastructure(w http.ResponseWriter, r *http.Request) {
	var z zodParse
	q := store.MapInfraListQuery{Valid: true}
	q.Type = z.enumField(r, "type",
		[]string{"all", "router", "olt", "odp", "odc", "pole"}, "all")
	q.Status = z.enumField(r, "status",
		[]string{"all", "active", "inactive", "maintenance"}, "all")
	q.Search = z.trimString(r, "search")
	q.Q = z.trimString(r, "q")
	q.Limit = z.intField(r, "limit", true, false, 1000, 500)
	q.Offset = z.intField(r, "offset", false, true, -1, 0)
	if z.details.hasErrors() {
		// Invalid diam-diam default semua persis legacy.
		q = store.MapInfraListQuery{Valid: false}
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	writeFase1JSON(w, http.StatusOK, api.store.InfrastructureList(ctx, q))
}

func infraForceMock(r *http.Request) bool {
	if v, ok := queryFirst(r, "forceMock"); ok && v == "true" {
		return true
	}
	if v, ok := queryFirst(r, "mode"); ok && v == "mock" {
		return true
	}
	return false
}

func (api *mapReadAPI) infrastructureDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := mapContext(r)
	defer cancel()
	detail := api.store.InfrastructureDetail(ctx, id, infraForceMock(r))
	if detail == nil {
		writeFlatOKError(w, http.StatusNotFound,
			"Perangkat infrastruktur dengan ID atau nama '"+id+
				"' tidak ditemukan.")
		return
	}
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", detail)
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) infrastructureLocation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := mapContext(r)
	defer cancel()
	detail := api.store.InfrastructureDetail(ctx, id, infraForceMock(r))
	if detail == nil {
		writeFlatOKError(w, http.StatusNotFound,
			"Perangkat infrastruktur dengan ID atau nama '"+id+
				"' tidak ditemukan.")
		return
	}
	dev, _ := detail.Get("device")
	devObj, _ := dev.(*store.Obj)
	data := store.NewObj()
	for _, key := range []string{
		"id", "name", "type", "latitude", "longitude", "address"} {
		if devObj != nil {
			if v, ok := devObj.Get(key); ok {
				data.Set(key, v)
				continue
			}
		}
		// address mock hilang tetap hilang; kunci lain selalu ada.
		if key != "address" {
			data.Set(key, nil)
		}
	}
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) layers(w http.ResponseWriter, r *http.Request) {
	var layer *string
	if v, ok := queryFirst(r, "layer"); ok {
		layer = &v
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Layers(ctx, layer)
	if err != nil {
		api.nestedError(w, "/api/map/layers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) legend(w http.ResponseWriter, r *http.Request) {
	writeFase1JSON(w, http.StatusOK, api.store.Legend())
}

func (api *mapReadAPI) markers(w http.ResponseWriter, r *http.Request) {
	typ, _ := queryFirst(r, "type")
	if typ == "" {
		typ = "all"
	}
	status, _ := queryFirst(r, "status")
	if status == "" {
		status = "all"
	}
	search, _ := queryFirst(r, "search")
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Markers(ctx, typ, status, search)
	if err != nil {
		api.nestedError(w, "/api/map/markers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) network(w http.ResponseWriter, r *http.Request) {
	q := store.NetworkQuery{IncludeCables: true}
	if v, ok := queryFirst(r, "cables"); ok && v == "false" {
		q.IncludeCables = false
	}
	if v, ok := queryFirst(r, "hierarchy"); ok && v == "true" {
		q.IncludeHierarchy = true
	}
	q.Search, _ = queryFirst(r, "search")
	q.Status, _ = queryFirst(r, "status")
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Network(ctx, q)
	if err != nil {
		api.nestedError(w, "/api/map/network", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) routes(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Routes(ctx)
	if err != nil {
		api.flatError(w, "/api/map/routes", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapReadAPI) routeTail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if strings.TrimSpace(id) == "" {
		writeFlatOKError(w, http.StatusBadRequest,
			"Route ID wajib ditentukan.")
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.RouteTail(ctx, id)
	if err != nil {
		api.flatError(w, "/api/map/routes/{id}/tail", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}
