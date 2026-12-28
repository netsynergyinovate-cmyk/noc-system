package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"noc-isp/backend/internal/store"
)

// Batch 14 GET /api/traffic/vlans Jalur A, flag GO_TRAFFIC_VLANS
// literal "1" bawaan mati dibaca app+backend (kepemilikan
// collector: app proxy + collector Next mati, backend ticker Go
// hidup; tepat satu penulis tick, rollback restart keduanya).
// Guard RequireSession saja persis legacy withApiSession tanpa
// permission/audit (Q ditegaskan sebelum flag: role apa pun +
// api-key read bisa memicu GET yang menulis sampel + polling
// router, tanpa rate-limit). Sukses {ok:true,data} summary penuh;
// range 5m/asing/kosong -> live tanpa 422. Error query OLT/PON/
// router-aktif = 500 INTERNAL_ERROR persis legacy; error router/
// seed/persist/histori ditelan di store. Cap proxy 16 KiB,
// proxy 30 dtk/handler ctx 25 dtk pola map-read.

type TrafficVlansStore interface {
	TrafficVlans(ctx context.Context, rangeID string) (*store.Obj, error)
}

type trafficVlansAPI struct {
	store  TrafficVlansStore
	logger *slog.Logger
}

func registerTrafficVlans(mux *http.ServeMux, opts Options) {
	api := &trafficVlansAPI{store: opts.TrafficVlans, logger: batch2Logger(opts)}
	mux.Handle("GET /api/traffic/vlans",
		opts.Guard.RequireSession()(http.HandlerFunc(api.get)))
	mux.Handle("/api/traffic/vlans", methodNotAllowed("GET, HEAD"))
}

func normalizeVlanRange(raw string) string {
	switch raw {
	case "live", "1h", "6h", "12h", "24h", "3d", "7d":
		return raw
	default: // "5m", kosong, asing: diam-diam live persis legacy
		return "live"
	}
}

func (api *trafficVlansAPI) get(w http.ResponseWriter, r *http.Request) {
	rangeID := normalizeVlanRange(r.URL.Query().Get("range"))
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	data, err := api.store.TrafficVlans(ctx, rangeID)
	if err != nil {
		api.logger.Error("traffic-vlans handler gagal",
			"path", "/api/traffic/vlans",
			"errorClass", fmt.Sprintf("%T", err))
		writeFase1Error(w, http.StatusInternalServerError,
			"INTERNAL_ERROR", "Something went wrong. Try again.")
		return
	}
	writeFase1JSON(w, http.StatusOK, struct {
		OK   bool       `json:"ok"`
		Data *store.Obj `json:"data"`
	}{OK: true, Data: data})
}
