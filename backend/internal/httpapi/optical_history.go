package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"noc-isp/backend/internal/optical"
)

// GET /api/v1/optical/history: Riwayat Redaman FTTH tahap 1 (KPI,
// paling memburuk, tren Rx pelanggan terpilih). Seluruh backend Go:
// collector, rollup, dan API ini; frontend Next hanya tampilan dan
// memanggil endpoint ini langsung dengan tiket realtime yang sama
// dengan /api/v1/dashboard/panels (requireTicket di handler.go).
// Parameter: pon (0=semua), onu (uuid terpilih), days (1|7|30|90).

type OpticalHistorySource interface {
	PageData(ctx context.Context, q optical.Query) (*optical.Page, error)
	HealthData(ctx context.Context, q optical.HealthQuery) (*optical.HealthPage, error)
}

type opticalHistoryAPI struct{ source OpticalHistorySource }

func (a opticalHistoryAPI) register(mux *http.ServeMux) {
	mux.Handle("/api/v1/optical/history", readOnly(a.history))
	mux.Handle("/api/v1/optical/health", readOnly(a.health))
}

func (a opticalHistoryAPI) history(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r, "pon", "onu", "days")
	if err != nil {
		badRequest(w, err)
		return
	}
	pon, _ := strconv.Atoi(q.Get("pon"))
	if pon < 0 || pon > 64 {
		pon = 0
	}
	days, _ := strconv.Atoi(q.Get("days"))
	data, err := a.source.PageData(r.Context(), optical.Query{
		Pon: pon, Onu: q.Get("onu"), Days: days,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*optical.Page]{Data: data})
}

// GET /api/v1/optical/health: Kesehatan Optik OLT (ACC Revisi B) —
// tabel per pelanggan + pop-up, dan bagian Kesehatan Optik detail
// pelanggan (parameter customer). Sumber Go yang sama dengan
// Riwayat Redaman. Parameter: pon, q (cari nama), days (1|7|30),
// onu (uuid pop-up), customer (uuid pelanggan).
func (a opticalHistoryAPI) health(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r, "pon", "q", "days", "onu", "customer")
	if err != nil {
		badRequest(w, err)
		return
	}
	pon, _ := strconv.Atoi(q.Get("pon"))
	if pon < 0 || pon > 64 {
		pon = 0
	}
	days, _ := strconv.Atoi(q.Get("days"))
	data, err := a.source.HealthData(r.Context(), optical.HealthQuery{
		Pon: pon, Search: q.Get("q"), Days: days,
		Onu: q.Get("onu"), Customer: q.Get("customer"),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*optical.HealthPage]{Data: data})
}
