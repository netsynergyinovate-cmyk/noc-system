package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"noc-isp/backend/internal/sla"
)

// GET /api/v1/sla: SLA & Riwayat Gangguan FTTH tahap 2 (uptime %,
// gangguan asli, flap, MTTR, uptime per PON, pelanggan paling
// sering putus). Seluruh backend Go dari customer_connection_events
// + alerts existing, isolir dipisah, cache agregat 5 menit;
// frontend Next hanya tampilan dan memanggil endpoint ini langsung
// dengan tiket realtime yang sama dengan /api/v1/optical/history.
// Parameter: days (0=hari ini WIB, 7, 30).

type SlaSource interface {
	PageData(ctx context.Context, days int) (*sla.Page, error)
}

type slaAPI struct{ source SlaSource }

func (a slaAPI) register(mux *http.ServeMux) {
	mux.Handle("/api/v1/sla", readOnly(a.page))
}

func (a slaAPI) page(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r, "days")
	if err != nil {
		badRequest(w, err)
		return
	}
	days, _ := strconv.Atoi(q.Get("days"))
	data, err := a.source.PageData(r.Context(), days)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*sla.Page]{Data: data})
}
