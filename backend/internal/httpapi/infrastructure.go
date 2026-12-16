package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 5 infrastructure 14 endpoint Jalur A. Q1 paritas izin
// longgar: 14/14 RequireSession saja (termasuk user/api-key write
// bisa hapus) — wajib ditegaskan ke pengguna sebelum flag, jangan
// diketatkan diam-diam. Q2 escape wildcard + Q3 error DB jujur
// 500 generik di store. Audit legacy di store, tanpa WithAudit.
// Bentuk datar {ok,success,data,message?} / {ok:false,error,
// details?} persis legacy; cap 256 KiB 413 bersarang tercatat.

const infrastructureBodyCap = 256 << 10

type InfrastructureStore interface {
	ListInfrastructure(ctx context.Context, q store.InfraListQuery) (*store.InfraListResult, error)
	CreateInfrastructure(ctx context.Context, actorID string, in store.CreateInfraInput) (*store.InfraPoint, error)
	MoveInfrastructure(ctx context.Context, actorID, id string, in store.MoveInfraInput) (*store.MoveInfraResult, error)
	DeleteInfrastructure(ctx context.Context, actorID, id string) (*store.DeleteInfraResult, error)
	DetailInfrastructure(ctx context.Context, idOrName string, forceMock bool) (*store.InfraDetail, error)
	HierarchyInfrastructure(ctx context.Context, forceMock bool) (*store.HierarchyData, error)
}

type infrastructureAPI struct {
	store  InfrastructureStore
	logger *slog.Logger
	now    func() time.Time
}

func registerInfrastructure(mux *http.ServeMux, opts Options) {
	api := &infrastructureAPI{store: opts.Infrastructure,
		logger: batch2Logger(opts), now: batch2Now(opts)}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("GET /api/infrastructure", session(api.list))
	mux.Handle("POST /api/infrastructure", session(api.create))
	mux.Handle("PATCH /api/infrastructure", session(api.moveCollection))
	mux.Handle("PUT /api/infrastructure", session(api.moveCollection))
	mux.Handle("DELETE /api/infrastructure", session(api.deleteCollection))
	// Literal hierarchy menang atas {id}; method lain 405 eksplisit
	// (Next route hierarchy hanya GET), hierarchy/location 404
	// eksplisit (Next tak ada route; {id}/location menangkapnya).
	mux.Handle("GET /api/infrastructure/hierarchy", session(api.hierarchy))
	for _, method := range []string{"POST", "PATCH", "PUT", "DELETE"} {
		mux.Handle(method+" /api/infrastructure/hierarchy",
			methodNotAllowed("GET, HEAD"))
	}
	notFound := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		writeFase1Error(w, http.StatusNotFound, "NOT_FOUND",
			"Data tidak ditemukan.")
	})
	for _, method := range []string{"GET", "POST", "PATCH", "PUT", "DELETE"} {
		mux.Handle(method+" /api/infrastructure/hierarchy/location", notFound)
	}
	mux.Handle("GET /api/infrastructure/{id}", session(api.detail))
	mux.Handle("PATCH /api/infrastructure/{id}", session(api.moveByID))
	mux.Handle("PUT /api/infrastructure/{id}", session(api.moveByID))
	mux.Handle("DELETE /api/infrastructure/{id}", session(api.deleteByID))
	mux.Handle("GET /api/infrastructure/{id}/location", session(api.location))
	mux.Handle("PATCH /api/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("PUT /api/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("POST /api/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("/api/infrastructure", methodNotAllowed("GET, HEAD, POST, PATCH, PUT, DELETE"))
	mux.Handle("/api/infrastructure/{id}", methodNotAllowed("GET, HEAD, PATCH, PUT, DELETE"))
	mux.Handle("/api/infrastructure/{id}/location", methodNotAllowed("GET, HEAD, PATCH, PUT, POST"))
}

func (api *infrastructureAPI) internalError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("infrastructure handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1JSON(w, http.StatusInternalServerError, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, "Terjadi kesalahan. Silakan coba lagi."})
}

func writeInfraError(w http.ResponseWriter, status int, message string) {
	writeFase1JSON(w, status, struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{false, message})
}

func writeInfraValidation(w http.ResponseWriter, message string, details zodFormat) {
	writeFase1JSON(w, http.StatusBadRequest, struct {
		OK      bool      `json:"ok"`
		Error   string    `json:"error"`
		Details zodFormat `json:"details"`
	}{false, message, details})
}

type infraDataSource struct {
	Provider           string `json:"provider"`
	IsRealData         bool   `json:"isRealData"`
	LastSynchronizedAt string `json:"lastSynchronizedAt"`
}

func (api *infrastructureAPI) dataSource(mock bool) infraDataSource {
	if mock {
		return infraDataSource{"Mock Simulation Demo", false,
			fase1.FormatISOms(api.now())}
	}
	return infraDataSource{"PostgreSQL Live", true,
		fase1.FormatISOms(api.now())}
}

type infraPointJSON struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Host      *string         `json:"host,omitempty"`
	Status    string          `json:"status"`
	Latitude  float64         `json:"latitude"`
	Longitude float64         `json:"longitude"`
	Details   json.RawMessage `json:"details,omitempty"`
}

func toInfraPointJSON(p store.InfraPoint) infraPointJSON {
	return infraPointJSON{p.ID, p.Name, p.Type, p.Host, p.Status,
		p.Latitude, p.Longitude, p.Details}
}

// readInfraBody: Content-Type diabaikan persis legacy, cap 413
// bersarang, JSON rusak/absen -> body null (validasi yang menolak).
func (api *infrastructureAPI) readInfraBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool, string, bool) {
	body, tooLarge, err := readCappedBody(r, infrastructureBodyCap)
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return nil, false, "", false
	}
	if tooLarge {
		writeFase1Error(w, http.StatusRequestEntityTooLarge,
			"PAYLOAD_TOO_LARGE", "Body permintaan terlalu besar.")
		return nil, false, "", false
	}
	body = trimUTF8BOM(body)
	values, _, isObject, valid := parseOrderedJSONObject(body)
	if !valid {
		// request.json().catch(() => null) legacy.
		return nil, false, "null", true
	}
	kind := "object"
	if !isObject {
		kind = jsonKind(body)
	}
	return values, isObject, kind, true
}

// --- GET list ---

func parseInfraListQuery(r *http.Request) store.InfraListQuery {
	q := store.InfraListQuery{Type: "all", Status: "all", Limit: 500}
	get := func(name string) (string, bool) {
		vals, ok := r.URL.Query()[name]
		if !ok || len(vals) == 0 {
			return "", false
		}
		return vals[0], true
	}
	// Satu field rusak membuang semua filter (legacy parsed.data
	// undefined -> default service).
	valid := true
	if v, ok := get("type"); ok {
		if inEnum(v, []string{"all", "router", "olt", "odp", "odc", "pole"}) {
			q.Type = v
		} else {
			valid = false
		}
	}
	if v, ok := get("status"); ok {
		if inEnum(v, []string{"all", "active", "inactive", "maintenance"}) {
			q.Status = v
		} else {
			valid = false
		}
	}
	if v, ok := get("search"); ok {
		q.Search = fase1.JSTrim(v)
	}
	if v, ok := get("q"); ok {
		q.Q = fase1.JSTrim(v)
	}
	if v, ok := get("limit"); ok {
		n := fase1.JSNumberString(v)
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) ||
			n <= 0 || n > 1000 {
			valid = false
		} else {
			q.Limit = int(n)
		}
	}
	if v, ok := get("offset"); ok {
		n := fase1.JSNumberString(v)
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n < 0 {
			valid = false
		} else if n > 1_000_000_000 {
			q.Offset = 1_000_000_000 // clamp slice; summary beda tercatat
		} else {
			q.Offset = int(n)
		}
	}
	// forceMock longgar; mode=mock hanya bila forceMock absen.
	if v, ok := get("forceMock"); ok {
		lower := strings.ToLower(fase1.JSTrim(v))
		q.ForceMock = lower == "true" || lower == "1"
	} else if v, ok := get("mode"); ok && v == "mock" {
		q.ForceMock = true
	}
	if !valid {
		return store.InfraListQuery{Type: "all", Status: "all", Limit: 500}
	}
	return q
}

func (api *infrastructureAPI) list(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.ListInfrastructure(ctx, parseInfraListQuery(r))
	if err != nil {
		api.internalError(w, "/api/infrastructure", err)
		return
	}
	items := make([]infraPointJSON, 0, len(result.Items))
	for _, item := range result.Items {
		items = append(items, toInfraPointJSON(item))
	}
	s := result.Summary
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool             `json:"ok"`
		Success bool             `json:"success"`
		Data    []infraPointJSON `json:"data"`
		Summary struct {
			Total         int `json:"total"`
			TotalRouters  int `json:"totalRouters"`
			TotalOlts     int `json:"totalOlts"`
			TotalOdps     int `json:"totalOdps"`
			TotalOdcs     int `json:"totalOdcs"`
			TotalPoles    int `json:"totalPoles"`
			ActiveCount   int `json:"activeCount"`
			InactiveCount int `json:"inactiveCount"`
			FilteredCount int `json:"filteredCount"`
			Limit         int `json:"limit"`
			Offset        int `json:"offset"`
		} `json:"summary"`
		DataSource infraDataSource `json:"dataSource"`
	}{true, true, items, struct {
		Total         int `json:"total"`
		TotalRouters  int `json:"totalRouters"`
		TotalOlts     int `json:"totalOlts"`
		TotalOdps     int `json:"totalOdps"`
		TotalOdcs     int `json:"totalOdcs"`
		TotalPoles    int `json:"totalPoles"`
		ActiveCount   int `json:"activeCount"`
		InactiveCount int `json:"inactiveCount"`
		FilteredCount int `json:"filteredCount"`
		Limit         int `json:"limit"`
		Offset        int `json:"offset"`
	}{s.Total, s.TotalRouters, s.TotalOlts, s.TotalOdps, s.TotalOdcs,
		s.TotalPoles, s.ActiveCount, s.InactiveCount, s.FilteredCount,
		s.Limit, s.Offset}, api.dataSource(result.Mock)})
}

// --- validasi ---

func zodAdd(format *zodFormat, field string, errs []string) {
	if len(errs) > 0 {
		format.fields = append(format.fields, zodFieldErrors{field, errs})
	}
}

func validateCoord(values map[string]json.RawMessage, field string,
	min, max float64, typeMsg, minMsg, maxMsg string,
	format *zodFormat) (float64, bool) {
	raw, present := values[field]
	if !present {
		zodAdd(format, field, []string{typeMsg})
		return 0, false
	}
	v, isNum := jsonNumber(raw)
	if !isNum || math.IsNaN(v) || math.IsInf(v, 0) {
		zodAdd(format, field, []string{typeMsg})
		return 0, false
	}
	if v < min {
		zodAdd(format, field, []string{minMsg})
		return 0, false
	}
	if v > max {
		zodAdd(format, field, []string{maxMsg})
		return 0, false
	}
	return v, true
}

func validateOptionalTrimmed(values map[string]json.RawMessage, field string,
	format *zodFormat) *string {
	raw, present := values[field]
	if !present {
		return nil
	}
	s, isString := jsonString(raw)
	if !isString {
		zodAdd(format, field, []string{
			"Invalid input: expected string, received " + jsonKind(raw)})
		return nil
	}
	trimmed := fase1.JSTrim(s)
	return &trimmed
}

func validateCreateInfra(values map[string]json.RawMessage, isObject bool, kind string) (store.CreateInfraInput, zodFormat) {
	var input store.CreateInfraInput
	if !isObject {
		return input, zodFormat{root: []string{
			"Invalid input: expected object, received " + kind}}
	}
	var format zodFormat
	// name: panjang code point sesudah trim (zod 4).
	if raw, present := values["name"]; !present {
		zodAdd(&format, "name", []string{"Nama perangkat wajib diisi."})
	} else if s, isString := jsonString(raw); !isString {
		zodAdd(&format, "name", []string{"Nama perangkat wajib diisi."})
	} else {
		input.Name = fase1.JSTrim(s)
		if fase1.JSStringLength(input.Name) < 1 {
			zodAdd(&format, "name", []string{"Nama perangkat tidak boleh kosong."})
		} else if fase1.JSStringLength(input.Name) > 100 {
			zodAdd(&format, "name", []string{"Nama perangkat maksimal 100 karakter."})
		}
	}
	if raw, present := values["type"]; !present {
		zodAdd(&format, "type", []string{
			"Jenis perangkat harus salah satu dari: router, olt, odp, odc, pole."})
	} else if s, isString := jsonString(raw); !isString ||
		!inEnum(s, []string{"router", "olt", "odp", "odc", "pole"}) {
		zodAdd(&format, "type", []string{
			"Jenis perangkat harus salah satu dari: router, olt, odp, odc, pole."})
	} else {
		input.Type = s
	}
	input.Latitude, _ = validateCoord(values, "latitude", -90, 90,
		"Latitude harus berupa angka numerik valid.",
		"Latitude tidak boleh kurang dari -90 derajat.",
		"Latitude tidak boleh lebih dari 90 derajat.", &format)
	input.Longitude, _ = validateCoord(values, "longitude", -180, 180,
		"Longitude harus berupa angka numerik valid.",
		"Longitude tidak boleh kurang dari -180 derajat.",
		"Longitude tidak boleh lebih dari 180 derajat.", &format)
	input.Host = validateOptionalTrimmed(values, "host", &format)
	if raw, present := values["routeId"]; present {
		if s, isString := jsonString(raw); !isString {
			zodAdd(&format, "routeId", []string{
				"Invalid input: expected string, received " + jsonKind(raw)})
		} else {
			trimmed := fase1.JSTrim(s)
			if fase1.JSStringLength(trimmed) < 1 {
				zodAdd(&format, "routeId", []string{
					"Too small: expected string to have >=1 characters"})
			} else {
				input.RouteID = &trimmed
			}
		}
	}
	if raw, present := values["details"]; present {
		if jsonKind(raw) != "object" {
			zodAdd(&format, "details", []string{
				"Invalid input: expected record, received " + jsonKind(raw)})
		} else {
			input.Details = raw
		}
	}
	return input, format
}

type moveInfraParsed struct {
	id      *string
	lat     float64
	lng     float64
	address *string
}

func validateMoveInfra(values map[string]json.RawMessage, isObject bool, kind string) (moveInfraParsed, zodFormat) {
	var parsed moveInfraParsed
	// Preprocess legacy: array ikut object (latitude absen),
	// selain object/array -> root error.
	if !isObject && kind != "array" {
		return parsed, zodFormat{root: []string{
			"Invalid input: expected object, received " + kind}}
	}
	if values == nil {
		values = map[string]json.RawMessage{}
	}
	// Alias lat/lng + koersi string tak-kosong Number(...).
	effective := map[string]json.RawMessage{}
	for k, v := range values {
		effective[k] = v
	}
	for _, pair := range [][2]string{{"latitude", "lat"}, {"longitude", "lng"}} {
		raw, present := values[pair[0]]
		if !present {
			raw, present = values[pair[1]]
		}
		if !present {
			continue
		}
		if s, isString := jsonString(raw); isString &&
			fase1.JSTrim(s) != "" {
			n := fase1.JSNumberString(s)
			if math.IsNaN(n) || math.IsInf(n, 0) {
				// NaN/Infinity zod number menolak; tandai string
				// agar pesan tipe yang keluar.
				effective[pair[0]] = json.RawMessage(`"NaN"`)
			} else {
				rawNum, _ := json.Marshal(n)
				effective[pair[0]] = rawNum
			}
		} else {
			effective[pair[0]] = raw
		}
	}
	var format zodFormat
	parsed.id = validateOptionalTrimmed(effective, "id", &format)
	parsed.lat, _ = validateCoord(effective, "latitude", -90, 90,
		"Latitude harus berupa angka numerik valid.",
		"Latitude tidak boleh kurang dari -90 derajat.",
		"Latitude tidak boleh lebih dari 90 derajat.", &format)
	parsed.lng, _ = validateCoord(effective, "longitude", -180, 180,
		"Longitude harus berupa angka numerik valid.",
		"Longitude tidak boleh kurang dari -180 derajat.",
		"Longitude tidak boleh lebih dari 180 derajat.", &format)
	parsed.address = validateOptionalTrimmed(effective, "address", &format)
	// notes diterima lalu diabaikan, tetap divalidasi string.
	validateOptionalTrimmed(effective, "notes", &format)
	return parsed, format
}

// --- mutasi ---

func (api *infrastructureAPI) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, isObject, kind, ok := api.readInfraBody(w, r)
	if !ok {
		return
	}
	input, format := validateCreateInfra(values, isObject, kind)
	if format.hasErrors() {
		writeInfraValidation(w,
			"Format data titik perangkat infrastruktur tidak valid.", format)
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	point, err := api.store.CreateInfrastructure(ctx, actor.UserID, input)
	if err != nil {
		api.internalError(w, "/api/infrastructure", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool           `json:"ok"`
		Success bool           `json:"success"`
		Data    infraPointJSON `json:"data"`
		Message string         `json:"message"`
	}{true, true, toInfraPointJSON(*point),
		fmt.Sprintf("Titik perangkat '%s' (%s) berhasil ditambahkan.",
			point.Name, strings.ToUpper(point.Type))})
}

func (api *infrastructureAPI) move(w http.ResponseWriter, r *http.Request,
	pathID, validationMsg, successMsg string, collection bool) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, isObject, kind, ok := api.readInfraBody(w, r)
	if !ok {
		return
	}
	parsed, format := validateMoveInfra(values, isObject, kind)
	if format.hasErrors() {
		writeInfraValidation(w, validationMsg, format)
		return
	}
	id := pathID
	if collection {
		id = ""
		if parsed.id != nil {
			id = *parsed.id
		}
		if id == "" {
			if vals, present := r.URL.Query()["id"]; present && len(vals) > 0 {
				id = vals[0]
			}
		}
		if id == "" {
			writeInfraError(w, http.StatusBadRequest,
				"ID perangkat infrastruktur wajib ditentukan.")
			return
		}
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.MoveInfrastructure(ctx, actor.UserID, id,
		store.MoveInfraInput{Latitude: parsed.lat, Longitude: parsed.lng,
			Address: parsed.address})
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			ID        string  `json:"id"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			UpdatedAt string  `json:"updatedAt"`
		} `json:"data"`
		Message string `json:"message"`
	}{true, true, struct {
		ID        string  `json:"id"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
		UpdatedAt string  `json:"updatedAt"`
	}{result.ID, result.Latitude, result.Longitude,
		fase1.FormatISOms(result.UpdatedAt)}, successMsg})
}

func (api *infrastructureAPI) moveCollection(w http.ResponseWriter, r *http.Request) {
	api.move(w, r, "", "Koordinat perpindahan perangkat tidak valid.",
		"Posisi perangkat infrastruktur berhasil diperbarui.", true)
}

func (api *infrastructureAPI) moveByID(w http.ResponseWriter, r *http.Request) {
	api.move(w, r, r.PathValue("id"),
		"Format koordinat perangkat tidak valid.",
		"Posisi perangkat infrastruktur berhasil diperbarui.", false)
}

func (api *infrastructureAPI) moveLocation(w http.ResponseWriter, r *http.Request) {
	api.move(w, r, r.PathValue("id"),
		"Format koordinat perangkat tidak valid.",
		"Posisi perangkat infrastruktur berhasil diperbarui di peta.", false)
}

func (api *infrastructureAPI) delete(w http.ResponseWriter, r *http.Request, id string) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.DeleteInfrastructure(ctx, actor.UserID, id)
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			ID        string  `json:"id"`
			Name      *string `json:"name,omitempty"`
			Type      *string `json:"type,omitempty"`
			Deleted   bool    `json:"deleted"`
			DeletedAt string  `json:"deletedAt"`
		} `json:"data"`
		Message string `json:"message"`
	}{true, true, struct {
		ID        string  `json:"id"`
		Name      *string `json:"name,omitempty"`
		Type      *string `json:"type,omitempty"`
		Deleted   bool    `json:"deleted"`
		DeletedAt string  `json:"deletedAt"`
	}{result.ID, result.Name, result.Type, true,
		fase1.FormatISOms(result.DeletedAt)},
		"Perangkat infrastruktur berhasil dihapus dari peta."})
}

func (api *infrastructureAPI) deleteCollection(w http.ResponseWriter, r *http.Request) {
	id := ""
	if vals, present := r.URL.Query()["id"]; present && len(vals) > 0 {
		id = vals[0]
	}
	if id == "" {
		values, isObject, _, ok := api.readInfraBody(w, r)
		if !ok {
			return
		}
		if isObject {
			if raw, present := values["id"]; present {
				if s, isString := jsonString(raw); isString {
					if trimmed := fase1.JSTrim(s); trimmed != "" {
						id = trimmed
					}
				}
			}
		}
	}
	if id == "" {
		writeInfraError(w, http.StatusBadRequest,
			"ID perangkat yang akan dihapus wajib ditentukan.")
		return
	}
	api.delete(w, r, id)
}

func (api *infrastructureAPI) deleteByID(w http.ResponseWriter, r *http.Request) {
	api.delete(w, r, r.PathValue("id"))
}

// --- detail + location ---

func forceMockStrict(r *http.Request) bool {
	q := r.URL.Query()
	return q.Get("forceMock") == "true" || q.Get("mode") == "mock"
}

func (api *infrastructureAPI) getDetail(w http.ResponseWriter, r *http.Request) (*store.InfraDetail, bool) {
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	detail, err := api.store.DetailInfrastructure(ctx, id, forceMockStrict(r))
	if err != nil {
		api.internalError(w, r.URL.Path, err)
		return nil, false
	}
	if detail == nil {
		writeInfraError(w, http.StatusNotFound, fmt.Sprintf(
			"Perangkat infrastruktur dengan ID atau nama '%s' tidak ditemukan.", id))
		return nil, false
	}
	return detail, true
}

type infraNodeJSON struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Status    string  `json:"status"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func toInfraNodeJSON(n store.InfraNode) infraNodeJSON {
	return infraNodeJSON{n.ID, n.Name, n.Type, n.Status, n.Latitude, n.Longitude}
}

func (api *infrastructureAPI) detail(w http.ResponseWriter, r *http.Request) {
	detail, ok := api.getDetail(w, r)
	if !ok {
		return
	}
	d := detail.Device
	var parent *infraNodeJSON
	if detail.Parent != nil {
		p := toInfraNodeJSON(*detail.Parent)
		parent = &p
	}
	children := make([]infraNodeJSON, 0, len(detail.Children))
	for _, c := range detail.Children {
		children = append(children, toInfraNodeJSON(c))
	}
	type cableJSON struct {
		ID              string          `json:"id"`
		Name            string          `json:"name"`
		CableType       string          `json:"cableType"`
		CoreCapacity    int             `json:"coreCapacity"`
		Color           string          `json:"color"`
		LengthMeters    *float64        `json:"lengthMeters"`
		Polyline        json.RawMessage `json:"polyline"`
		Status          string          `json:"status"`
		Direction       string          `json:"direction"`
		ConnectedNodeID string          `json:"connectedNodeId"`
	}
	cables := make([]cableJSON, 0, len(detail.Cables))
	for _, c := range detail.Cables {
		cables = append(cables, cableJSON{c.ID, c.Name, c.CableType,
			c.CoreCapacity, c.Color, c.LengthMeters, c.Polyline, c.Status,
			c.Direction, c.ConnectedNodeID})
	}
	type customerJSON struct {
		ID            string   `json:"id"`
		Name          string   `json:"name"`
		PPPoEUsername string   `json:"pppoeUsername"`
		IsOnline      bool     `json:"isOnline"`
		OpticalPower  *float64 `json:"opticalPower"`
		BillingStatus string   `json:"billingStatus"`
		Address       *string  `json:"address"`
		Coordinates   struct {
			Latitude  *float64 `json:"latitude"`
			Longitude *float64 `json:"longitude"`
		} `json:"coordinates"`
	}
	customers := make([]customerJSON, 0, len(detail.Customers))
	for _, c := range detail.Customers {
		var cj customerJSON
		cj.ID, cj.Name, cj.PPPoEUsername = c.ID, c.Name, c.PPPoEUsername
		cj.IsOnline, cj.OpticalPower = c.IsOnline, c.OpticalPower
		cj.BillingStatus, cj.Address = c.BillingStatus, c.Address
		cj.Coordinates.Latitude, cj.Coordinates.Longitude = c.Latitude, c.Longitude
		customers = append(customers, cj)
	}
	// hardwareStats urutan kunci beda router vs olt: bangun manual.
	var hardware json.RawMessage
	if detail.Hardware == nil {
		hardware = json.RawMessage(`null`)
	} else {
		hw := detail.Hardware
		var buf strings.Builder
		buf.WriteString(`{"linkedDeviceId":`)
		raw, _ := json.Marshal(hw.LinkedDeviceID)
		buf.Write(raw)
		if hw.Brand != nil {
			raw, _ = json.Marshal(*hw.Brand)
			buf.WriteString(`,"brand":`)
			buf.Write(raw)
		}
		raw, _ = json.Marshal(hw.Status)
		buf.WriteString(`,"status":`)
		buf.Write(raw)
		if hw.Model != nil {
			buf.WriteString(`,"model":`)
			buf.Write(hw.Model)
		}
		if hw.LastSeenAt != nil {
			raw, _ = json.Marshal(fase1.FormatISOms(*hw.LastSeenAt))
			buf.WriteString(`,"lastSeenAt":`)
			buf.Write(raw)
		}
		buf.WriteByte('}')
		hardware = json.RawMessage(buf.String())
	}
	var createdAt, updatedAt *string
	if d.CreatedAt != nil {
		s := fase1.FormatISOms(*d.CreatedAt)
		createdAt = &s
	}
	if d.UpdatedAt != nil {
		s := fase1.FormatISOms(*d.UpdatedAt)
		updatedAt = &s
	}
	stats := detail.CustomerStats
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			Device struct {
				ID                 string          `json:"id"`
				Name               string          `json:"name"`
				Type               string          `json:"type"`
				Host               *string         `json:"host,omitempty"`
				Status             string          `json:"status"`
				Latitude           float64         `json:"latitude"`
				Longitude          float64         `json:"longitude"`
				ParentID           *string         `json:"parentId"`
				Capacity           *int            `json:"capacity"`
				UsedCapacity       int             `json:"usedCapacity"`
				AvailableCapacity  *int            `json:"availableCapacity"`
				UtilizationPercent *int            `json:"utilizationPercent"`
				Description        *string         `json:"description"`
				Address            *string         `json:"address"`
				Details            json.RawMessage `json:"details,omitempty"`
				CreatedAt          *string         `json:"createdAt,omitempty"`
				UpdatedAt          *string         `json:"updatedAt,omitempty"`
			} `json:"device"`
			Parent        *infraNodeJSON  `json:"parent"`
			Children      []infraNodeJSON `json:"children"`
			Cables        []cableJSON     `json:"cables"`
			Customers     []customerJSON  `json:"customers"`
			CustomerStats struct {
				Total           int `json:"total"`
				Online          int `json:"online"`
				Offline         int `json:"offline"`
				ActiveBilling   int `json:"activeBilling"`
				IsolatedBilling int `json:"isolatedBilling"`
			} `json:"customerStats"`
			HardwareStats json.RawMessage `json:"hardwareStats"`
			DataSource    infraDataSource `json:"dataSource"`
		} `json:"data"`
	}{true, true, struct {
		Device struct {
			ID                 string          `json:"id"`
			Name               string          `json:"name"`
			Type               string          `json:"type"`
			Host               *string         `json:"host,omitempty"`
			Status             string          `json:"status"`
			Latitude           float64         `json:"latitude"`
			Longitude          float64         `json:"longitude"`
			ParentID           *string         `json:"parentId"`
			Capacity           *int            `json:"capacity"`
			UsedCapacity       int             `json:"usedCapacity"`
			AvailableCapacity  *int            `json:"availableCapacity"`
			UtilizationPercent *int            `json:"utilizationPercent"`
			Description        *string         `json:"description"`
			Address            *string         `json:"address"`
			Details            json.RawMessage `json:"details,omitempty"`
			CreatedAt          *string         `json:"createdAt,omitempty"`
			UpdatedAt          *string         `json:"updatedAt,omitempty"`
		} `json:"device"`
		Parent        *infraNodeJSON  `json:"parent"`
		Children      []infraNodeJSON `json:"children"`
		Cables        []cableJSON     `json:"cables"`
		Customers     []customerJSON  `json:"customers"`
		CustomerStats struct {
			Total           int `json:"total"`
			Online          int `json:"online"`
			Offline         int `json:"offline"`
			ActiveBilling   int `json:"activeBilling"`
			IsolatedBilling int `json:"isolatedBilling"`
		} `json:"customerStats"`
		HardwareStats json.RawMessage `json:"hardwareStats"`
		DataSource    infraDataSource `json:"dataSource"`
	}{
		Device: struct {
			ID                 string          `json:"id"`
			Name               string          `json:"name"`
			Type               string          `json:"type"`
			Host               *string         `json:"host,omitempty"`
			Status             string          `json:"status"`
			Latitude           float64         `json:"latitude"`
			Longitude          float64         `json:"longitude"`
			ParentID           *string         `json:"parentId"`
			Capacity           *int            `json:"capacity"`
			UsedCapacity       int             `json:"usedCapacity"`
			AvailableCapacity  *int            `json:"availableCapacity"`
			UtilizationPercent *int            `json:"utilizationPercent"`
			Description        *string         `json:"description"`
			Address            *string         `json:"address"`
			Details            json.RawMessage `json:"details,omitempty"`
			CreatedAt          *string         `json:"createdAt,omitempty"`
			UpdatedAt          *string         `json:"updatedAt,omitempty"`
		}{d.ID, d.Name, d.Type, d.Host, d.Status, d.Latitude, d.Longitude,
			d.ParentID, d.Capacity, d.UsedCapacity, d.AvailableCapacity,
			d.UtilizationPercent, d.Description, d.Address, d.Details,
			createdAt, updatedAt},
		Parent: parent, Children: children, Cables: cables,
		Customers: customers,
		CustomerStats: struct {
			Total           int `json:"total"`
			Online          int `json:"online"`
			Offline         int `json:"offline"`
			ActiveBilling   int `json:"activeBilling"`
			IsolatedBilling int `json:"isolatedBilling"`
		}{stats.Total, stats.Online, stats.Offline, stats.ActiveBilling,
			stats.IsolatedBilling},
		HardwareStats: hardware,
		DataSource:    api.dataSource(detail.Mock),
	}})
}

func (api *infrastructureAPI) location(w http.ResponseWriter, r *http.Request) {
	detail, ok := api.getDetail(w, r)
	if !ok {
		return
	}
	d := detail.Device
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			Type      string  `json:"type"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			Address   *string `json:"address"`
		} `json:"data"`
	}{true, true, struct {
		ID        string  `json:"id"`
		Name      string  `json:"name"`
		Type      string  `json:"type"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
		Address   *string `json:"address"`
	}{d.ID, d.Name, d.Type, d.Latitude, d.Longitude, d.Address}})
}

// --- hierarchy ---

type hierarchyCustomerJSON struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	PPPoEUsername string   `json:"pppoeUsername"`
	IsOnline      bool     `json:"isOnline"`
	OpticalPower  *float64 `json:"opticalPower"`
	BillingStatus string   `json:"billingStatus"`
	Latitude      *float64 `json:"latitude"`
	Longitude     *float64 `json:"longitude"`
	OdpName       string   `json:"odpName"`
}

type hierarchyOdpJSON struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	Type         string                  `json:"type"`
	Status       string                  `json:"status"`
	Latitude     float64                 `json:"latitude"`
	Longitude    float64                 `json:"longitude"`
	Capacity     int                     `json:"capacity"`
	UsedCapacity int                     `json:"usedCapacity"`
	ParentID     *string                 `json:"parentId"`
	Customers    []hierarchyCustomerJSON `json:"customers"`
}

func toHierarchyOdpJSON(o store.HierarchyOdp) hierarchyOdpJSON {
	customers := make([]hierarchyCustomerJSON, 0, len(o.Customers))
	for _, c := range o.Customers {
		customers = append(customers, hierarchyCustomerJSON{
			c.ID, c.Name, c.PPPoEUsername, c.IsOnline, c.OpticalPower,
			c.BillingStatus, c.Latitude, c.Longitude, c.OdpName})
	}
	return hierarchyOdpJSON{o.ID, o.Name, "odp", o.Status, o.Latitude,
		o.Longitude, o.Capacity, o.UsedCapacity, o.ParentID, customers}
}

// ODC JSON manual: parentId absen untuk ODC virtual.
func hierarchyOdcRaw(o store.HierarchyOdc) json.RawMessage {
	odps := make([]hierarchyOdpJSON, 0, len(o.Odps))
	for _, odp := range o.Odps {
		odps = append(odps, toHierarchyOdpJSON(odp))
	}
	if o.ParentAbsent {
		raw, _ := json.Marshal(struct {
			ID           string             `json:"id"`
			Name         string             `json:"name"`
			Type         string             `json:"type"`
			Status       string             `json:"status"`
			Latitude     float64            `json:"latitude"`
			Longitude    float64            `json:"longitude"`
			Capacity     int                `json:"capacity"`
			UsedCapacity int                `json:"usedCapacity"`
			Odps         []hierarchyOdpJSON `json:"odps"`
		}{o.ID, o.Name, "odc", o.Status, o.Latitude, o.Longitude,
			o.Capacity, o.UsedCapacity, odps})
		return raw
	}
	raw, _ := json.Marshal(struct {
		ID           string             `json:"id"`
		Name         string             `json:"name"`
		Type         string             `json:"type"`
		Status       string             `json:"status"`
		Latitude     float64            `json:"latitude"`
		Longitude    float64            `json:"longitude"`
		Capacity     int                `json:"capacity"`
		UsedCapacity int                `json:"usedCapacity"`
		ParentID     *string            `json:"parentId"`
		Odps         []hierarchyOdpJSON `json:"odps"`
	}{o.ID, o.Name, "odc", o.Status, o.Latitude, o.Longitude,
		o.Capacity, o.UsedCapacity, o.ParentID, odps})
	return raw
}

func (api *infrastructureAPI) hierarchy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := batch2Context(r)
	defer cancel()
	data, err := api.store.HierarchyInfrastructure(ctx, forceMockStrict(r))
	if err != nil {
		api.internalError(w, "/api/infrastructure/hierarchy", err)
		return
	}
	type rootJSON struct {
		ID         string             `json:"id"`
		Name       string             `json:"name"`
		Type       string             `json:"type"`
		Host       *string            `json:"host,omitempty"`
		Status     string             `json:"status"`
		Latitude   float64            `json:"latitude"`
		Longitude  float64            `json:"longitude"`
		Odcs       []json.RawMessage  `json:"odcs"`
		DirectOdps []hierarchyOdpJSON `json:"directOdps"`
	}
	roots := make([]rootJSON, 0, len(data.Roots))
	for _, root := range data.Roots {
		odcs := make([]json.RawMessage, 0, len(root.Odcs))
		for _, odc := range root.Odcs {
			odcs = append(odcs, hierarchyOdcRaw(odc))
		}
		direct := make([]hierarchyOdpJSON, 0, len(root.DirectOdps))
		for _, odp := range root.DirectOdps {
			direct = append(direct, toHierarchyOdpJSON(odp))
		}
		roots = append(roots, rootJSON{root.ID, root.Name, root.Type,
			root.Host, root.Status, root.Latitude, root.Longitude,
			odcs, direct})
	}
	type linkJSON struct {
		ID           string     `json:"id"`
		SourceID     string     `json:"sourceId"`
		SourceName   string     `json:"sourceName"`
		SourceType   string     `json:"sourceType"`
		TargetID     string     `json:"targetId"`
		TargetName   string     `json:"targetName"`
		TargetType   string     `json:"targetType"`
		SourceCoords [2]float64 `json:"sourceCoords"`
		TargetCoords [2]float64 `json:"targetCoords"`
		Tier         int        `json:"tier"`
		Color        string     `json:"color"`
		Status       string     `json:"status"`
	}
	links := make([]linkJSON, 0, len(data.Links))
	for _, l := range data.Links {
		links = append(links, linkJSON{l.ID, l.SourceID, l.SourceName,
			l.SourceType, l.TargetID, l.TargetName, l.TargetType,
			l.SourceCoords, l.TargetCoords, l.Tier, l.Color, l.Status})
	}
	s := data.Summary
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool `json:"ok"`
		Success bool `json:"success"`
		Data    struct {
			Roots         []rootJSON `json:"roots"`
			AllNodesCount int        `json:"allNodesCount"`
			Links         []linkJSON `json:"links"`
			Summary       struct {
				TotalRoots       int `json:"totalRoots"`
				TotalOdcs        int `json:"totalOdcs"`
				TotalOdps        int `json:"totalOdps"`
				TotalCustomers   int `json:"totalCustomers"`
				OnlineCustomers  int `json:"onlineCustomers"`
				OfflineCustomers int `json:"offlineCustomers"`
			} `json:"summary"`
			DataSource infraDataSource `json:"dataSource"`
		} `json:"data"`
	}{true, true, struct {
		Roots         []rootJSON `json:"roots"`
		AllNodesCount int        `json:"allNodesCount"`
		Links         []linkJSON `json:"links"`
		Summary       struct {
			TotalRoots       int `json:"totalRoots"`
			TotalOdcs        int `json:"totalOdcs"`
			TotalOdps        int `json:"totalOdps"`
			TotalCustomers   int `json:"totalCustomers"`
			OnlineCustomers  int `json:"onlineCustomers"`
			OfflineCustomers int `json:"offlineCustomers"`
		} `json:"summary"`
		DataSource infraDataSource `json:"dataSource"`
	}{roots, data.AllNodesCount, links, struct {
		TotalRoots       int `json:"totalRoots"`
		TotalOdcs        int `json:"totalOdcs"`
		TotalOdps        int `json:"totalOdps"`
		TotalCustomers   int `json:"totalCustomers"`
		OnlineCustomers  int `json:"onlineCustomers"`
		OfflineCustomers int `json:"offlineCustomers"`
	}{s.TotalRoots, s.TotalOdcs, s.TotalOdps, s.TotalCustomers,
		s.OnlineCustomers, s.OfflineCustomers},
		api.dataSource(data.Mock)}})
}
