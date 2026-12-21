package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 12 map cables + routes mutasi 6 Jalur A, flag Next
// GO_MAP_CABLES_ROUTES_WRITE literal "1" bawaan mati,
// independen flag baca Batch 8 + flag peta Batch 12. Guard
// sesi-saja 6/6 persis legacy (Q1 blocker flag, jangan
// diperketat), nol audit, nol undo. Body json-catch-null
// content-type diabaikan kecuali waypoints (JSON rusak = 500
// generik persis legacy), error datar {ok:false,error
// [,details format()]} kecuali waypoints {error,issues
// mentah}. Cap 1 MiB 413 datar tercatat, proxy 12 dtk /
// handler ctx 10 dtk. Error DB generik datar (legacy bocor
// pesan, selisih keamanan tercatat pola batch lama).

const mapCablesRoutesWriteBodyCap = 1 << 20

type MapCablesRoutesWriteStore interface {
	CreateMapCable(ctx context.Context, in store.CreateMapCableInput) (*store.Obj, error)
	UpdateMapCableColor(ctx context.Context, id, color string, now time.Time) error
	DeleteMapCable(ctx context.Context, id string) error
	SaveMapCableWaypoints(ctx context.Context, cableID string, targetID *string, waypoints [][]float64, now time.Time) (float64, error)
	CreateMapRoute(ctx context.Context, in store.CreateMapRouteInput) (*store.Obj, error)
	ConnectMapOdp(ctx context.Context, childID, parentID, routeID string, now time.Time) error
}

type mapCablesRoutesWriteAPI struct {
	store  MapCablesRoutesWriteStore
	logger *slog.Logger
	now    func() time.Time
}

// registerMapCablesRoutesWrite: 6 mutasi. Stub koleksi
// cables/routes Allow gabungan di registerMapRead bila baca
// hidup, di sini bila write saja; {id}/waypoints/connect
// selalu di sini (tanpa GET legacy; literal waypoints/connect
// menang {id}/tail).
func registerMapCablesRoutesWrite(mux *http.ServeMux,
	opts Options, readRegistered bool) {
	api := &mapCablesRoutesWriteAPI{
		store:  opts.MapCablesRoutesWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("POST /api/map/cables", session(api.createCable))
	// Dispatcher methodless: literal waypoints harus menang atas
	// {id} tanpa konflik pola mux (metode+literal vs wildcard).
	mux.Handle("/api/map/cables/{id}", http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPatch:
				session(api.updateCableColor).ServeHTTP(w, r)
			case http.MethodDelete:
				session(api.deleteCable).ServeHTTP(w, r)
			default:
				methodNotAllowed("PATCH, DELETE").
					ServeHTTP(w, r)
			}
		}))
	mux.Handle("/api/map/cables/waypoints", http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				methodNotAllowed("POST").ServeHTTP(w, r)
				return
			}
			session(api.saveWaypoints).ServeHTTP(w, r)
		}))
	mux.Handle("POST /api/map/routes", session(api.createRoute))
	mux.Handle("/api/map/routes/connect", http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				methodNotAllowed("POST").ServeHTTP(w, r)
				return
			}
			session(api.connect).ServeHTTP(w, r)
		}))
	if !readRegistered {
		mux.Handle("/api/map/cables", methodNotAllowed("POST"))
		mux.Handle("/api/map/routes", methodNotAllowed("POST"))
	}
}

func (api *mapCablesRoutesWriteAPI) flatError(
	w http.ResponseWriter, path string, err error) {
	api.logger.Error("map-cables-routes-write handler gagal",
		"path", path, "errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError,
		"Terjadi kesalahan. Silakan coba lagi.")
}

// readMapCablesBody: cap 413 datar; kembalikan nilai JS +
// sah-JSON. Pemanggil json-catch-null memperlakukan tidak sah
// sebagai null, waypoints sebagai 500 persis legacy.
func (api *mapCablesRoutesWriteAPI) readMapCablesBody(
	w http.ResponseWriter, r *http.Request, path string) (any, bool, bool) {
	body, tooLarge, err := readCappedBody(r,
		mapCablesRoutesWriteBodyCap)
	if err != nil {
		api.flatError(w, path, err)
		return nil, false, false
	}
	if tooLarge {
		writeFlatOKError(w, http.StatusRequestEntityTooLarge,
			"Body permintaan terlalu besar.")
		return nil, false, false
	}
	body = trimUTF8BOM(body)
	if _, _, _, valid := parseOrderedJSONObject(body); !valid {
		return nil, false, true
	}
	v, err := store.ParseJSJSON(body)
	if err != nil {
		return nil, false, true
	}
	return v, true, true
}

func mapBodyField(body any, key string) (any, bool) {
	o, ok := body.(*store.Obj)
	if !ok {
		return nil, false
	}
	return o.Get(key)
}

func (api *mapCablesRoutesWriteAPI) createCable(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/map/cables"
	body, valid, ok := api.readMapCablesBody(w, r, path)
	if !ok {
		return
	}
	if !valid {
		body = nil // json().catch(() => null)
	}
	nameRaw, _ := mapBodyField(body, "name")
	sourceRaw, _ := mapBodyField(body, "sourceId")
	polyRaw, _ := mapBodyField(body, "polyline")
	polyline, isArray := polyRaw.([]any)
	if !store.JSTruthy(nameRaw) || !store.JSTruthy(sourceRaw) ||
		!isArray || len(polyline) < 2 {
		writeFlatOKError(w, http.StatusBadRequest,
			"Data tidak lengkap.")
		return
	}
	in := store.CreateMapCableInput{
		Name:     store.JSString(nameRaw),
		SourceID: store.JSString(sourceRaw),
		Polyline: polyline,
	}
	if targetRaw, _ := mapBodyField(body, "targetId"); store.JSTruthy(targetRaw) {
		target := store.JSString(targetRaw)
		in.TargetID = &target
	}
	// cableType/color tidak di-String() legacy: truthy
	// non-string diteruskan ke driver pg, yang mengoersi ke
	// text (angka/bool String(), objek JSON, array literal
	// array PG) dan tersimpan 200 — gerbang korpus Batch 12.
	for _, field := range []struct {
		key string
		dst *string
		def string
	}{
		{"cableType", &in.CableType, "distribution"},
		{"color", &in.Color, "#3b82f6"},
	} {
		raw, _ := mapBodyField(body, field.key)
		if !store.JSTruthy(raw) {
			*field.dst = field.def
			continue
		}
		*field.dst = pgTextValue(raw)
	}
	coreRaw, corePresent := mapBodyField(body, "coreCapacity")
	core := math.NaN() // Number(undefined)
	if corePresent {
		core = store.JSNumberOf(coreRaw)
	}
	if core == 0 || math.IsNaN(core) {
		core = 12 // Number(...) || 12
	}
	in.CoreCapacity = core
	ctx, cancel := batch2Context(r)
	defer cancel()
	row, err := api.store.CreateMapCable(ctx, in)
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", row)
	writeFase1JSON(w, http.StatusOK, out)
}

// pgTextValue meniru prepareValue node-postgres untuk kolom
// text: string apa adanya, angka/bool String(), objek
// JSON.stringify, array literal array PostgreSQL.
func pgTextValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			if e == nil {
				parts[i] = "NULL"
				continue
			}
			s := pgTextValue(e)
			// node-postgres mengutip semua elemen string.
			if _, isString := e.(string); isString ||
				s == "" || strings.ContainsAny(s, ",{}\"\\ \t\n") ||
				strings.EqualFold(s, "NULL") {
				s = "\"" + strings.NewReplacer(
					"\\", "\\\\", "\"", "\\\"").Replace(s) + "\""
			}
			parts[i] = s
		}
		return "{" + strings.Join(parts, ",") + "}"
	case *store.Obj:
		raw, err := json.Marshal(t)
		if err != nil {
			return store.JSString(v)
		}
		return string(raw)
	default:
		return store.JSString(v)
	}
}

var cableColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

func (api *mapCablesRoutesWriteAPI) updateCableColor(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/map/cables/{id}"
	body, valid, ok := api.readMapCablesBody(w, r, path)
	if !ok {
		return
	}
	if !valid {
		body = nil
	}
	colorRaw, _ := mapBodyField(body, "color")
	color, isString := colorRaw.(string)
	if !isString || !cableColorRe.MatchString(color) {
		writeFlatOKError(w, http.StatusBadRequest,
			"Format warna tidak valid.")
		return
	}
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	if err := api.store.UpdateMapCableColor(ctx, id, color,
		api.now()); err != nil {
		api.flatError(w, path, err)
		return
	}
	data := store.NewObj()
	data.Set("id", id)
	data.Set("color", color)
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapCablesRoutesWriteAPI) deleteCable(
	w http.ResponseWriter, r *http.Request) {
	// Body DELETE tidak dibaca persis legacy.
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	if err := api.store.DeleteMapCable(ctx, id); err != nil {
		api.flatError(w, "/api/map/cables/{id}", err)
		return
	}
	data := store.NewObj()
	data.Set("id", id)
	data.Set("deleted", true)
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	out.Set("message", "Jalur kabel berhasil dihapus dari peta.")
	writeFase1JSON(w, http.StatusOK, out)
}

// --- waypoints: issues zod mentah persis ---

func rawZodIssue(pairs ...any) *store.Obj {
	o := store.NewObj()
	for i := 0; i+1 < len(pairs); i += 2 {
		o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func rawInvalidType(expected string, path []any, v any,
	present bool) *store.Obj {
	return rawZodIssue(
		"expected", expected,
		"code", "invalid_type",
		"path", path,
		"message", zodInvalidType(expected, v, present))
}

// validateWaypoints = saveCableWaypointsSchema (non-strict,
// field asing dibuang, sourceId divalidasi lalu diabaikan).
func validateWaypoints(body any) (cableID string,
	targetID *string, waypoints [][]float64, issues []any) {
	o, isObj := body.(*store.Obj)
	if !isObj {
		return "", nil, nil, []any{
			rawInvalidType("object", []any{}, body, true)}
	}
	if raw, present := objField(o, "cableId"); true {
		if s, isString := raw.(string); isString && present {
			cableID = s
			if fase1.JSStringLength(s) < 1 {
				issues = append(issues, rawZodIssue(
					"origin", "string", "code", "too_small",
					"minimum", 1, "inclusive", true,
					"path", []any{"cableId"},
					"message", "ID kabel wajib diisi"))
			}
		} else {
			issues = append(issues, rawInvalidType(
				"string", []any{"cableId"}, raw, present))
		}
	}
	for _, field := range []string{"sourceId", "targetId"} {
		raw, present := objField(o, field)
		if !present {
			continue
		}
		s, isString := raw.(string)
		if !isString {
			issues = append(issues, rawInvalidType(
				"string", []any{field}, raw, true))
			continue
		}
		if field == "targetId" {
			targetID = &s
		}
	}
	raw, present := objField(o, "waypoints")
	arr, isArray := raw.([]any)
	if !isArray || !present {
		issues = append(issues, rawInvalidType(
			"array", []any{"waypoints"}, raw, present))
		return cableID, targetID, nil, issues
	}
	for i, el := range arr {
		tuple, isTuple := el.([]any)
		if !isTuple {
			issues = append(issues, rawInvalidType(
				"tuple", []any{"waypoints", i}, el, true))
			continue
		}
		if len(tuple) < 2 {
			issues = append(issues, rawZodIssue(
				"code", "too_small", "minimum", 2,
				"inclusive", true, "origin", "array",
				"path", []any{"waypoints", i},
				"message",
				"Too small: expected array to have >=2 items"))
			continue
		}
		if len(tuple) > 2 {
			issues = append(issues, rawZodIssue(
				"code", "too_big", "maximum", 2,
				"inclusive", true, "origin", "array",
				"path", []any{"waypoints", i},
				"message",
				"Too big: expected array to have <=2 items"))
		}
		point := []float64{0, 0}
		for j, bounds := range [][2]float64{{-90, 90}, {-180, 180}} {
			v := tuple[j]
			n, isNum := v.(float64)
			if !isNum || math.IsNaN(n) || math.IsInf(n, 0) {
				issues = append(issues, rawInvalidType(
					"number", []any{"waypoints", i, j}, v, true))
				continue
			}
			point[j] = n
			if n < bounds[0] {
				issues = append(issues, rawZodIssue(
					"origin", "number", "code", "too_small",
					"minimum", bounds[0], "inclusive", true,
					"path", []any{"waypoints", i, j},
					"message", fmt.Sprintf(
						"Too small: expected number to be >=%v",
						int(bounds[0]))))
			}
			if n > bounds[1] {
				issues = append(issues, rawZodIssue(
					"origin", "number", "code", "too_big",
					"maximum", bounds[1], "inclusive", true,
					"path", []any{"waypoints", i, j},
					"message", fmt.Sprintf(
						"Too big: expected number to be <=%v",
						int(bounds[1]))))
			}
		}
		waypoints = append(waypoints, point)
	}
	if waypoints == nil {
		waypoints = [][]float64{}
	}
	return cableID, targetID, waypoints, issues
}

func (api *mapCablesRoutesWriteAPI) saveWaypoints(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/map/cables/waypoints"
	body, valid, ok := api.readMapCablesBody(w, r, path)
	if !ok {
		return
	}
	if !valid {
		// request.json() tanpa .catch legacy.
		writePlainError(w, http.StatusInternalServerError,
			"Gagal menyimpan titik belokan jalur kabel")
		return
	}
	cableID, targetID, waypoints, issues := validateWaypoints(body)
	if len(issues) > 0 {
		out := store.NewObj()
		out.Set("error", "Data titik belokan waypoints tidak valid")
		out.Set("issues", issues)
		writeFase1JSON(w, http.StatusBadRequest, out)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	total, dbErr := api.store.SaveMapCableWaypoints(ctx, cableID,
		targetID, waypoints, api.now())
	if dbErr != nil {
		// Fail-open persis legacy: sukses tetap, log kelas saja.
		api.logger.Error("map-cables-routes-write waypoints db",
			"path", path,
			"errorClass", fmt.Sprintf("%T", dbErr))
	}
	wpAny := make([]any, len(waypoints))
	for i, p := range waypoints {
		wpAny[i] = []any{p[0], p[1]}
	}
	out := store.NewObj()
	out.Set("success", true)
	out.Set("cableId", cableID)
	out.Set("waypoints", wpAny)
	out.Set("totalMeters", total)
	writeFase1JSON(w, http.StatusOK, out)
}

// --- routes + connect: zod format() datar ---

// trimStringField: z.string().trim() min/max code point.
func trimStringField(format *zodFormat, o *store.Obj, field string,
	required bool, minLen, maxLen int, minMsg, maxMsg string) *string {
	raw, present := objField(o, field)
	if !present {
		if required {
			zodAdd(format, field, []string{
				"Invalid input: expected string, received undefined"})
		}
		return nil
	}
	s, isString := raw.(string)
	if !isString {
		zodAdd(format, field, []string{
			"Invalid input: expected string, received " +
				jsKindOf(raw, true)})
		return nil
	}
	trimmed := fase1.JSTrim(s)
	n := fase1.JSStringLength(trimmed)
	valid := true
	if minLen >= 0 && n < minLen {
		msg := minMsg
		if msg == "" {
			msg = fmt.Sprintf(
				"Too small: expected string to have >=%d characters",
				minLen)
		}
		zodAdd(format, field, []string{msg})
		valid = false
	}
	if maxLen >= 0 && n > maxLen {
		msg := maxMsg
		if msg == "" {
			msg = fmt.Sprintf(
				"Too big: expected string to have <=%d characters",
				maxLen)
		}
		zodAdd(format, field, []string{msg})
		valid = false
	}
	if !valid {
		return nil
	}
	return &trimmed
}

func (api *mapCablesRoutesWriteAPI) createRoute(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/map/routes"
	body, valid, ok := api.readMapCablesBody(w, r, path)
	if !ok {
		return
	}
	if !valid {
		body = nil
	}
	o, isObj := body.(*store.Obj)
	var format zodFormat
	var in store.CreateMapRouteInput
	if !isObj {
		format.root = []string{"Invalid input: expected object, received " +
			jsKindOf(body, true)}
	} else {
		if name := trimStringField(&format, o, "name", true, 1, 100,
			"Nama jalur wajib diisi.",
			"Nama jalur maksimal 100 karakter."); name != nil {
			in.Name = *name
		}
		in.OltID = trimStringField(&format, o, "oltId", false, 1, -1,
			"", "")
		in.OdcID = trimStringField(&format, o, "odcId", false, 1, -1,
			"", "")
		in.PonPort = trimStringField(&format, o, "ponPort", false,
			-1, -1, "", "")
		in.Description = trimStringField(&format, o, "description",
			false, -1, -1, "", "")
	}
	if format.hasErrors() {
		writeInfraValidation(w, "Data jalur tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	row, err := api.store.CreateMapRoute(ctx, in)
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", row)
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapCablesRoutesWriteAPI) connect(
	w http.ResponseWriter, r *http.Request) {
	path := "/api/map/routes/connect"
	body, valid, ok := api.readMapCablesBody(w, r, path)
	if !ok {
		return
	}
	if !valid {
		body = nil
	}
	o, isObj := body.(*store.Obj)
	var format zodFormat
	var childID, parentID, routeID *string
	if !isObj {
		format.root = []string{"Invalid input: expected object, received " +
			jsKindOf(body, true)}
	} else {
		childID = trimStringField(&format, o, "childId", true, 1, -1,
			"childId wajib diisi.", "")
		parentID = trimStringField(&format, o, "parentId", true, 1, -1,
			"parentId wajib diisi.", "")
		routeID = trimStringField(&format, o, "routeId", true, 1, -1,
			"routeId wajib diisi.", "")
	}
	if format.hasErrors() {
		writeInfraValidation(w, "Data koneksi tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	err := api.store.ConnectMapOdp(ctx, *childID, *parentID,
		*routeID, api.now())
	if errors.Is(err, store.ErrMapConnectLoop) {
		writeFlatOKError(w, http.StatusUnprocessableEntity,
			err.Error())
		return
	}
	if err != nil {
		// Self/FK/DB: 500 persis legacy, pesan generik tercatat.
		api.flatError(w, path, err)
		return
	}
	out := store.NewObj()
	out.Set("ok", true)
	writeFase1JSON(w, http.StatusOK, out)
}
