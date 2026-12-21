package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 11 map infrastructure mutasi 10 Jalur A, flag Next
// GO_MAP_INFRASTRUCTURE_WRITE literal "1" bawaan mati, independen
// flag baca Batch 8. Guard sesi-saja 10/10 persis legacy (Q1
// blocker flag: role user/kosong + api-key write bisa
// create/move/delete/parent). Store Batch 5 dipakai ulang
// (create/move/delete) + parent baru; beda wrapper: success:true
// hanya location, pesan create/move-by-id beda, PATCH koleksi
// skema updatePoint ketat tanpa alias/koersi, tanpa PUT koleksi.
// Body json-catch-null content-type diabaikan, error datar
// {ok:false,error[,details format()]}. Cap 256 KiB 413 bersarang
// + proxy 12 dtk / handler ctx 10 dtk pola infrastructure.
// Error DB generik datar (legacy bocor pesan, Q tercatat).

type MapInfrastructureWriteStore interface {
	CreateInfrastructure(ctx context.Context, actorID string, in store.CreateInfraInput) (*store.InfraPoint, error)
	MoveInfrastructure(ctx context.Context, actorID, id string, in store.MoveInfraInput) (*store.MoveInfraResult, error)
	DeleteInfrastructure(ctx context.Context, actorID, id string) (*store.DeleteInfraResult, error)
	UpdateInfrastructureParent(ctx context.Context, id string, parentID *string) error
}

type mapInfraWriteAPI struct {
	store  MapInfrastructureWriteStore
	infra  *infrastructureAPI
	logger *slog.Logger
}

// registerMapInfrastructureWrite: 10 mutasi. Stub 405 koleksi/
// {id}/location didaftarkan registerMapRead Allow gabungan bila
// baca hidup, di sini bila write saja; parent selalu di sini
// (tanpa GET legacy).
func registerMapInfrastructureWrite(mux *http.ServeMux, opts Options,
	readRegistered bool) {
	api := &mapInfraWriteAPI{
		store: opts.MapInfrastructureWrite,
		infra: &infrastructureAPI{store: opts.Infrastructure,
			logger: batch2Logger(opts), now: batch2Now(opts)},
		logger: batch2Logger(opts),
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("POST /api/map/infrastructure", session(api.create))
	mux.Handle("PATCH /api/map/infrastructure", session(api.moveCollection))
	mux.Handle("DELETE /api/map/infrastructure", session(api.deleteCollection))
	mux.Handle("PATCH /api/map/infrastructure/{id}", session(api.moveByID))
	mux.Handle("PUT /api/map/infrastructure/{id}", session(api.moveByID))
	mux.Handle("DELETE /api/map/infrastructure/{id}", session(api.deleteByID))
	mux.Handle("PATCH /api/map/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("PUT /api/map/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("POST /api/map/infrastructure/{id}/location", session(api.moveLocation))
	mux.Handle("PATCH /api/map/infrastructure/{id}/parent", session(api.parent))
	mux.Handle("/api/map/infrastructure/{id}/parent",
		methodNotAllowed("PATCH"))
	if !readRegistered {
		mux.Handle("/api/map/infrastructure",
			methodNotAllowed("POST, PATCH, DELETE"))
		mux.Handle("/api/map/infrastructure/{id}",
			methodNotAllowed("PATCH, PUT, DELETE"))
		mux.Handle("/api/map/infrastructure/{id}/location",
			methodNotAllowed("PATCH, PUT, POST"))
	}
}

func (api *mapInfraWriteAPI) flatError(w http.ResponseWriter,
	path string, err error) {
	api.logger.Error("map-infrastructure-write handler gagal",
		"path", path, "errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError,
		"Terjadi kesalahan. Silakan coba lagi.")
}

func (api *mapInfraWriteAPI) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	values, isObject, kind, ok := api.infra.readInfraBody(w, r)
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
		api.flatError(w, "/api/map/infrastructure", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool           `json:"ok"`
		Data    infraPointJSON `json:"data"`
		Message string         `json:"message"`
	}{true, toInfraPointJSON(*point),
		fmt.Sprintf("Titik perangkat '%s' (%s) berhasil ditempatkan di peta.",
			point.Name, strings.ToUpper(point.Type))})
}

// validateMoveInfraPoint = updateInfrastructurePointSchema ketat:
// tanpa alias lat/lng, tanpa koersi string, pesan lat/lng bawaan
// zod; name/host/details divalidasi lalu dibuang.
func validateMoveInfraPoint(values map[string]json.RawMessage,
	isObject bool, kind string) (moveInfraParsed, zodFormat) {
	var parsed moveInfraParsed
	if !isObject {
		return parsed, zodFormat{root: []string{
			"Invalid input: expected object, received " + kind}}
	}
	var format zodFormat
	if raw, present := values["id"]; present {
		if s, isString := jsonString(raw); !isString {
			zodAdd(&format, "id", []string{
				"Invalid input: expected string, received " + jsonKind(raw)})
		} else {
			trimmed := fase1.JSTrim(s)
			if fase1.JSStringLength(trimmed) < 1 {
				zodAdd(&format, "id", []string{"ID perangkat wajib diisi."})
			} else {
				parsed.id = &trimmed
			}
		}
	}
	if raw, present := values["name"]; present {
		if s, isString := jsonString(raw); !isString {
			zodAdd(&format, "name", []string{
				"Invalid input: expected string, received " + jsonKind(raw)})
		} else {
			trimmed := fase1.JSTrim(s)
			if fase1.JSStringLength(trimmed) < 1 {
				zodAdd(&format, "name", []string{
					"Too small: expected string to have >=1 characters"})
			} else if fase1.JSStringLength(trimmed) > 100 {
				zodAdd(&format, "name", []string{
					"Too big: expected string to have <=100 characters"})
			}
		}
	}
	coord := func(field string, min, max float64) float64 {
		raw, present := values[field]
		if !present {
			zodAdd(&format, field, []string{
				"Invalid input: expected number, received undefined"})
			return 0
		}
		v, isNum := jsonNumber(raw)
		if !isNum || math.IsNaN(v) || math.IsInf(v, 0) {
			zodAdd(&format, field, []string{
				"Invalid input: expected number, received " + jsonKind(raw)})
			return 0
		}
		if v < min {
			zodAdd(&format, field, []string{fmt.Sprintf(
				"Too small: expected number to be >=%v", int(min))})
		}
		if v > max {
			zodAdd(&format, field, []string{fmt.Sprintf(
				"Too big: expected number to be <=%v", int(max))})
		}
		return v
	}
	parsed.lat = coord("latitude", -90, 90)
	parsed.lng = coord("longitude", -180, 180)
	validateOptionalTrimmed(values, "host", &format)
	if raw, present := values["details"]; present &&
		jsonKind(raw) != "object" {
		zodAdd(&format, "details", []string{
			"Invalid input: expected record, received " + jsonKind(raw)})
	}
	return parsed, format
}

func (api *mapInfraWriteAPI) move(w http.ResponseWriter, r *http.Request,
	parsed moveInfraParsed, id, successMsg string, withSuccess bool) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.MoveInfrastructure(ctx, actor.UserID, id,
		store.MoveInfraInput{Latitude: parsed.lat,
			Longitude: parsed.lng, Address: parsed.address})
	if err != nil {
		api.flatError(w, "/api/map/infrastructure/{id}", err)
		return
	}
	data := store.NewObj()
	data.Set("id", result.ID)
	data.Set("latitude", result.Latitude)
	data.Set("longitude", result.Longitude)
	data.Set("updatedAt", fase1.FormatISOms(result.UpdatedAt))
	out := store.NewObj()
	out.Set("ok", true)
	if withSuccess {
		out.Set("success", true)
	}
	out.Set("data", data)
	out.Set("message", successMsg)
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapInfraWriteAPI) moveCollection(w http.ResponseWriter,
	r *http.Request) {
	values, isObject, kind, ok := api.infra.readInfraBody(w, r)
	if !ok {
		return
	}
	parsed, format := validateMoveInfraPoint(values, isObject, kind)
	if format.hasErrors() {
		writeInfraValidation(w,
			"Koordinat perpindahan perangkat tidak valid.", format)
		return
	}
	id := ""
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
	api.move(w, r, parsed, id,
		"Posisi perangkat infrastruktur berhasil diperbarui.", false)
}

func (api *mapInfraWriteAPI) moveByID(w http.ResponseWriter,
	r *http.Request) {
	values, isObject, kind, ok := api.infra.readInfraBody(w, r)
	if !ok {
		return
	}
	parsed, format := validateMoveInfra(values, isObject, kind)
	if format.hasErrors() {
		writeInfraValidation(w,
			"Format koordinat perangkat tidak valid.", format)
		return
	}
	api.move(w, r, parsed, r.PathValue("id"),
		"Posisi perangkat infrastruktur berhasil dipindahkan.", false)
}

func (api *mapInfraWriteAPI) moveLocation(w http.ResponseWriter,
	r *http.Request) {
	values, isObject, kind, ok := api.infra.readInfraBody(w, r)
	if !ok {
		return
	}
	parsed, format := validateMoveInfra(values, isObject, kind)
	if format.hasErrors() {
		writeInfraValidation(w,
			"Format koordinat perangkat tidak valid.", format)
		return
	}
	api.move(w, r, parsed, r.PathValue("id"),
		"Posisi perangkat infrastruktur berhasil diperbarui di peta.", true)
}

func (api *mapInfraWriteAPI) delete(w http.ResponseWriter,
	r *http.Request, id string) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	ctx, cancel := batch2Context(r)
	defer cancel()
	result, err := api.store.DeleteInfrastructure(ctx, actor.UserID, id)
	if err != nil {
		api.flatError(w, "/api/map/infrastructure/{id}", err)
		return
	}
	data := store.NewObj()
	data.Set("id", result.ID)
	if result.Name != nil {
		data.Set("name", *result.Name)
	}
	if result.Type != nil {
		data.Set("type", *result.Type)
	}
	data.Set("deleted", true)
	data.Set("deletedAt", fase1.FormatISOms(result.DeletedAt))
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	out.Set("message",
		"Perangkat infrastruktur berhasil dihapus dari peta.")
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *mapInfraWriteAPI) deleteCollection(w http.ResponseWriter,
	r *http.Request) {
	id := ""
	if vals, present := r.URL.Query()["id"]; present && len(vals) > 0 {
		id = vals[0]
	}
	if id == "" {
		values, isObject, _, ok := api.infra.readInfraBody(w, r)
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

func (api *mapInfraWriteAPI) deleteByID(w http.ResponseWriter,
	r *http.Request) {
	api.delete(w, r, r.PathValue("id"))
}

// parent: manual tanpa zod, tanpa actor/audit persis legacy.
// Body kosong/rusak/bukan objek/field absen = lepas parent.
func (api *mapInfraWriteAPI) parent(w http.ResponseWriter,
	r *http.Request) {
	values, isObject, _, ok := api.infra.readInfraBody(w, r)
	if !ok {
		return
	}
	var parentID *string
	if isObject {
		if raw, present := values["parentId"]; present &&
			jsonKind(raw) != "null" {
			s, isString := jsonString(raw)
			if !isString {
				writeInfraError(w, http.StatusBadRequest,
					"parentId harus string atau null.")
				return
			}
			parentID = &s
		}
	}
	id := r.PathValue("id")
	ctx, cancel := batch2Context(r)
	defer cancel()
	if err := api.store.UpdateInfrastructureParent(ctx, id,
		parentID); err != nil {
		api.flatError(w, "/api/map/infrastructure/{id}/parent", err)
		return
	}
	data := store.NewObj()
	data.Set("id", id)
	if parentID == nil {
		data.Set("parentId", nil)
	} else {
		data.Set("parentId", *parentID)
	}
	out := store.NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	out.Set("message", "Parent perangkat berhasil diperbarui.")
	writeFase1JSON(w, http.StatusOK, out)
}
