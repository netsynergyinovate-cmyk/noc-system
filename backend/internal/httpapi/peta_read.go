package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"noc-isp/backend/internal/store"
)

// Batch 8 peta baca 6 GET Jalur A, flag GO_PETA_READ (proxy Next,
// bawaan mati literal "1"). Izin 6/6 sesi-saja persis legacy (PII
// massal, Q blocker flag). GET devices/{id}/olt MENULIS
// vlan_traffic_samples (seed+persist tiap panggil, cache proses)
// persis legacy; collector Next dobel = Q blocker flag. Error
// bersarang wrapper; ClassifiedCentralApiError -> ApiError persis;
// zod id lepas -> 422 details. Cap 16 KiB, proxy 30 dtk / handler
// ctx 25 dtk. Tanpa WithAudit tambahan.

type PetaReadStore interface {
	Config() *store.Obj
	Data(ctx context.Context) (*store.Obj, error)
	Layers(ctx context.Context) (*store.Obj, error)
	CustomerDetail(ctx context.Context, id string) (*store.Obj, error)
	CustomerTraffic(ctx context.Context, id string) (*store.Obj, error)
	OltDetail(ctx context.Context, id, rangeID string) (*store.Obj, error)
}

type petaReadAPI struct {
	store  PetaReadStore
	logger *slog.Logger
}

// petaWriteRegistered (Batch 9): stub layers Allow gabungan
// GET baca + POST tulis.
func registerPetaRead(mux *http.ServeMux, opts Options, petaWriteRegistered bool) {
	api := &petaReadAPI{store: opts.PetaRead, logger: batch2Logger(opts)}
	guard := opts.Guard
	session := func(h http.HandlerFunc) http.Handler {
		return guard.RequireSession()(h)
	}
	mux.Handle("GET /api/peta/config", session(api.config))
	mux.Handle("GET /api/peta/data", session(api.data))
	mux.Handle("GET /api/peta/customers/{id}/detail", session(api.customerDetail))
	mux.Handle("GET /api/peta/customers/{id}/traffic", session(api.customerTraffic))
	mux.Handle("GET /api/peta/devices/{id}/olt", session(api.oltDetail))
	mux.Handle("GET /api/peta/layers", session(api.layers))
	for _, path := range []string{
		"/api/peta/config", "/api/peta/data",
		"/api/peta/customers/{id}/detail",
		"/api/peta/customers/{id}/traffic",
		"/api/peta/devices/{id}/olt",
	} {
		mux.Handle(path, methodNotAllowed("GET, HEAD"))
	}
	allowLayers := "GET, HEAD"
	if petaWriteRegistered {
		allowLayers = "GET, HEAD, POST"
	}
	mux.Handle("/api/peta/layers", methodNotAllowed(allowLayers))
}

// petaError: PetaError -> status/code/message persis; lain generik.
func (api *petaReadAPI) petaError(w http.ResponseWriter, path string, err error) {
	var pe *store.PetaError
	if errors.As(err, &pe) {
		writeFase1Error(w, pe.Status, pe.Code, pe.Message)
		return
	}
	api.logger.Error("peta-read handler gagal", "path", path,
		"errorClass", fmt.Sprintf("%T", err))
	writeFase1Error(w, http.StatusInternalServerError, "INTERNAL_ERROR",
		"Something went wrong. Try again.")
}

// zod id min1 lepas -> 422 wrapper persis (spasi lolos).
func petaIDValid(w http.ResponseWriter, id, message string) bool {
	if id != "" {
		return true
	}
	writeValidationWithMessage(w, "Check the supplied fields.",
		[]validationDetail{{Field: "", Message: message}})
	return false
}

func (api *petaReadAPI) config(w http.ResponseWriter, r *http.Request) {
	writeFase1JSON(w, http.StatusOK, api.store.Config())
}

func (api *petaReadAPI) data(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Data(ctx)
	if err != nil {
		api.petaError(w, "/api/peta/data", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *petaReadAPI) customerDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID pelanggan wajib diisi") {
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomerDetail(ctx, id)
	if err != nil {
		api.petaError(w, "/api/peta/customers/{id}/detail", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *petaReadAPI) customerTraffic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID pelanggan wajib diisi") {
		return
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.CustomerTraffic(ctx, id)
	if err != nil {
		api.petaError(w, "/api/peta/customers/{id}/traffic", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *petaReadAPI) oltDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !petaIDValid(w, id, "ID perangkat wajib diisi") {
		return
	}
	rangeID := "live"
	if v, ok := queryFirst(r, "range"); ok {
		switch v {
		case "live", "1h", "6h", "24h", "7d":
			rangeID = v
		}
	}
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.OltDetail(ctx, id, rangeID)
	if err != nil {
		api.petaError(w, "/api/peta/devices/{id}/olt", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}

func (api *petaReadAPI) layers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := mapContext(r)
	defer cancel()
	out, err := api.store.Layers(ctx)
	if err != nil {
		api.petaError(w, "/api/peta/layers", err)
		return
	}
	writeFase1JSON(w, http.StatusOK, out)
}
