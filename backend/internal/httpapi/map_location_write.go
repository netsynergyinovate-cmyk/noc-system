package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"time"

	"noc-isp/backend/internal/fase1"
	"noc-isp/backend/internal/store"
)

// Batch 10 map location 3 + hierarchy reassign 1 mutasi Jalur A,
// flag Next GO_MAP_LOCATION_WRITE literal "1" bawaan mati,
// independen flag baca Batch 8 dan peta. Guard sesi-saja 4/4
// persis legacy (Q1 blocker flag). Body json-catch-null,
// content-type diabaikan, error datar {ok:false,error[,details
// format()]}. Cap 16 KiB 413 datar tercatat (Q3), proxy 30 dtk /
// handler ctx 25 dtk, error DB generik datar (Q4).

const mapLocationWriteBodyCap = 16 << 10

type MapLocationWriteStore interface {
	UpdateCustomerLocation(ctx context.Context, rawID string, latitude, longitude float64, actorID string, now time.Time) (*store.UpdatedCustomerLocation, error)
	ReassignHierarchyParent(ctx context.Context, in store.HierarchyReassignInput, now time.Time) error
}

type mapLocationWriteAPI struct {
	store  MapLocationWriteStore
	logger *slog.Logger
	now    func() time.Time
}

// registerMapLocationWrite: 4 mutasi. Stub 405 location/hierarchy
// didaftarkan registerMapRead Allow gabungan bila baca hidup, di
// sini bila write saja.
func registerMapLocationWrite(mux *http.ServeMux, opts Options, readRegistered bool) {
	api := &mapLocationWriteAPI{
		store:  opts.MapLocationWrite,
		logger: batch2Logger(opts),
		now:    batch2Now(opts),
	}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("PATCH /api/map/customers/{id}/location", session(api.location))
	mux.Handle("PUT /api/map/customers/{id}/location", session(api.location))
	mux.Handle("POST /api/map/customers/{id}/location", session(api.location))
	mux.Handle("POST /api/map/hierarchy/reassign", session(api.reassign))
	if !readRegistered {
		mux.Handle("/api/map/customers/{id}/location",
			methodNotAllowed("PATCH, PUT, POST"))
		mux.Handle("/api/map/hierarchy/reassign",
			methodNotAllowed("POST"))
	}
}

func (api *mapLocationWriteAPI) flatError(w http.ResponseWriter, path string, err error) {
	api.logger.Error("map-location-write handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFlatOKError(w, http.StatusInternalServerError,
		"Terjadi kesalahan. Silakan coba lagi.")
}

// readMapLocationBody: cap 16 KiB 413 datar tercatat; gagal baca =
// 500 generik datar. Content-Type diabaikan persis legacy.
func (api *mapLocationWriteAPI) readMapLocationBody(w http.ResponseWriter,
	r *http.Request, path string) ([]byte, bool) {
	body, tooLarge, err := readCappedBody(r, mapLocationWriteBodyCap)
	if err != nil {
		api.flatError(w, path, err)
		return nil, false
	}
	if tooLarge {
		writeFlatOKError(w, http.StatusRequestEntityTooLarge,
			"Body permintaan terlalu besar.")
		return nil, false
	}
	return trimUTF8BOM(body), true
}

func (api *mapLocationWriteAPI) location(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorOr500(w, r)
	if !ok {
		return
	}
	path := "/api/map/customers/{id}/location"
	body, ok := api.readMapLocationBody(w, r, path)
	if !ok {
		return
	}
	latitude, longitude, details := parseLocationBody(body)
	if details.hasErrors() {
		writeFase1JSON(w, http.StatusBadRequest, struct {
			OK      bool      `json:"ok"`
			Error   string    `json:"error"`
			Details zodFormat `json:"details"`
		}{false, "Format koordinat lokasi pelanggan tidak valid.", details})
		return
	}
	id := r.PathValue("id")
	ctx, cancel := mapContext(r)
	defer cancel()
	updated, err := api.store.UpdateCustomerLocation(ctx, id,
		latitude, longitude, actor.UserID, api.now())
	if errors.Is(err, store.ErrLocationUpdateNoRows) {
		writeFlatOKError(w, http.StatusInternalServerError, fmt.Sprintf(
			"Gagal memperbarui posisi koordinat pelanggan '%s'.", id))
		return
	}
	if err != nil {
		api.flatError(w, path, err)
		return
	}
	if updated == nil {
		writeFlatOKError(w, http.StatusNotFound, fmt.Sprintf(
			"Pelanggan dengan ID '%s' tidak ditemukan di database.", id))
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool                `json:"ok"`
		Success bool                `json:"success"`
		Data    updatedLocationJSON `json:"data"`
		Message string              `json:"message"`
	}{true, true, toUpdatedLocationJSON(updated), fmt.Sprintf(
		"Koreksi posisi koordinat pelanggan '%s' berhasil disimpan.",
		updated.Name)})
}

func (api *mapLocationWriteAPI) reassign(w http.ResponseWriter, r *http.Request) {
	path := "/api/map/hierarchy/reassign"
	body, ok := api.readMapLocationBody(w, r, path)
	if !ok {
		return
	}
	in, issues := validateHierarchyReassign(body)
	if len(issues) > 0 {
		writeFase1JSON(w, http.StatusBadRequest, struct {
			OK      bool            `json:"ok"`
			Error   string          `json:"error"`
			Details zodNestedFormat `json:"details"`
		}{false, "Data pemindahan induk tidak valid.",
			buildZodNestedFormat(issues)})
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	if err := api.store.ReassignHierarchyParent(ctx, in, api.now()); err != nil {
		api.flatError(w, path, err)
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK      bool   `json:"ok"`
		Success bool   `json:"success"`
		Message string `json:"message"`
	}{true, true, fmt.Sprintf(
		"Simpul %s berhasil dipindahkan ke induk '%s'.",
		in.NodeID, in.NewParentName)})
}

// validateHierarchyReassign persis reassignHierarchyParentSchema:
// string trim min 1 pesan khusus (bukan string = pesan wajib yang
// sama), enum pesan khusus, tier coerce Number JS lalu int 2..4.
// Body JSON rusak = null persis request.json().catch(()=>null).
func validateHierarchyReassign(body []byte) (store.HierarchyReassignInput, []zodIssue) {
	var in store.HierarchyReassignInput
	var issues []zodIssue
	v, err := store.ParseJSJSON(body)
	if err != nil {
		v = nil
	}
	o, ok := vObject(&issues, nil, v, true)
	if !ok {
		return in, issues
	}
	trimmedString := func(field, requiredMsg, emptyMsg string) string {
		raw, present := objField(o, field)
		s, isStr := raw.(string)
		if !isStr || !present {
			issues = append(issues, zodIssue{[]any{field}, requiredMsg})
			return ""
		}
		t := fase1.JSTrim(s)
		if fase1.JSStringLength(t) < 1 {
			issues = append(issues, zodIssue{[]any{field}, emptyMsg})
			return ""
		}
		return t
	}
	in.NodeID = trimmedString("nodeId",
		"ID simpul anak wajib diisi.", "ID simpul anak tidak boleh kosong.")
	if raw, present := objField(o, "nodeType"); true {
		s, isStr := raw.(string)
		if isStr && present &&
			(s == "customer" || s == "odp" || s == "odc") {
			in.NodeType = s
		} else {
			issues = append(issues, zodIssue{[]any{"nodeType"},
				"Tipe simpul harus salah satu dari: customer, odp, odc."})
		}
	}
	// tier: z.coerce.number() = Number(v); absen = NaN.
	rawTier, tierPresent := objField(o, "tier")
	var tier float64
	if !tierPresent {
		tier = math.NaN()
	} else {
		tier = store.JSNumberOf(rawTier)
	}
	switch {
	case math.IsNaN(tier):
		issues = append(issues, zodIssue{[]any{"tier"},
			"Invalid input: expected number, received NaN"})
	case math.IsInf(tier, 1):
		issues = append(issues, zodIssue{[]any{"tier"},
			"Invalid input: expected number, received Infinity"})
	case math.IsInf(tier, -1):
		issues = append(issues, zodIssue{[]any{"tier"},
			"Invalid input: expected number, received -Infinity"})
	case tier != math.Trunc(tier):
		issues = append(issues, zodIssue{[]any{"tier"},
			"Invalid input: expected int, received number"})
	case tier > 9007199254740991:
		issues = append(issues, zodIssue{[]any{"tier"},
			"Too big: expected int to be <=9007199254740991"})
	case tier < -9007199254740991:
		issues = append(issues, zodIssue{[]any{"tier"},
			"Too small: expected int to be >=-9007199254740991"})
	default:
		if tier < 2 {
			issues = append(issues, zodIssue{[]any{"tier"},
				"Hanya simpul tingkat 2, 3, dan 4 yang memiliki induk."})
		}
		if tier > 4 {
			issues = append(issues, zodIssue{[]any{"tier"},
				"Too big: expected number to be <=4"})
		}
		in.Tier = int(tier)
	}
	in.NewParentID = trimmedString("newParentId",
		"ID induk baru wajib diisi.", "ID induk baru tidak boleh kosong.")
	in.NewParentName = trimmedString("newParentName",
		"Nama induk baru wajib diisi.", "Nama induk baru tidak boleh kosong.")
	return in, issues
}
