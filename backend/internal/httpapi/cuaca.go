package httpapi

import (
	"context"
	"net/http"

	"noc-isp/backend/internal/cuaca"
)

// GET /api/v1/cuaca: cuaca real BMKG Tunggal Jaya + frame radar
// hujan (backend Go penuh, cache + fallback basi berlabel di
// backend/internal/cuaca). Frontend Next hanya tampilan, memanggil
// endpoint ini dengan tiket realtime yang sama dengan SLA/redaman.

type CuacaSource interface {
	PageData(ctx context.Context) (*cuaca.Response, error)
}

type cuacaAPI struct{ source CuacaSource }

func (a cuacaAPI) register(mux *http.ServeMux) {
	mux.Handle("/api/v1/cuaca", readOnly(a.page))
}

func (a cuacaAPI) page(w http.ResponseWriter, r *http.Request) {
	if _, err := parseQuery(r); err != nil {
		badRequest(w, err)
		return
	}
	data, err := a.source.PageData(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "cuaca_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*cuaca.Response]{Data: data})
}
