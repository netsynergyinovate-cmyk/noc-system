package httpapi

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"noc-isp/backend/internal/inventaris"
)

// Inventaris & IPAM (ACC pengguna 28 Des 2026): backend Go penuh,
// Next hanya tampilan. Baca memakai tiket login existing; mutasi
// (reservasi IP, stok material, sinkron manual) wajib izin
// inventaris:manage pada tiket. Konfigurasi MikroTik tidak pernah
// diubah dari sini.
type InventarisSource interface {
	PageData(ctx context.Context) (*inventaris.Page, error)
	SubnetCheck(ctx context.Context, input string) (*inventaris.SubnetResult, error)
	Reserve(ctx context.Context, actor string, in inventaris.ReservationInput) error
	ReleaseReservation(ctx context.Context, actor, id string) error
	CreateStockItem(ctx context.Context, actor string, in inventaris.StockItemInput) error
	MoveStock(ctx context.Context, actor string, in inventaris.StockMovementInput) error
	SyncOnce(ctx context.Context) (inventaris.SyncResult, error)
}

const inventarisManagePerm = "inventaris:manage"

type inventarisAPI struct{ source InventarisSource }

func (a inventarisAPI) register(mux *http.ServeMux) {
	mux.Handle("/api/v1/inventaris", readOnly(a.page))
	mux.Handle("/api/v1/inventaris/subnet", readOnly(a.subnet))
	mux.Handle("/api/v1/inventaris/export.csv", readOnly(a.exportCSV))
	mux.HandleFunc("/api/v1/inventaris/reservations", a.reserve)
	mux.HandleFunc("/api/v1/inventaris/reservations/release", a.release)
	mux.HandleFunc("/api/v1/inventaris/stock/items", a.stockItem)
	mux.HandleFunc("/api/v1/inventaris/stock/movements", a.stockMovement)
	mux.HandleFunc("/api/v1/inventaris/sync", a.sync)
}

func (a inventarisAPI) page(w http.ResponseWriter, r *http.Request) {
	if _, err := parseQuery(r); err != nil {
		badRequest(w, err)
		return
	}
	data, err := a.source.PageData(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*inventaris.Page]{Data: data})
}

func (a inventarisAPI) subnet(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r, "cidr")
	if err != nil {
		badRequest(w, err)
		return
	}
	res, err := a.source.SubnetCheck(r.Context(), q.Get("cidr"))
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "invalid_input", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[*inventaris.SubnetResult]{Data: res})
}

func (a inventarisAPI) exportCSV(w http.ResponseWriter, r *http.Request) {
	q, err := parseQuery(r, "kind")
	if err != nil {
		badRequest(w, err)
		return
	}
	data, err := a.source.PageData(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=inventaris-ipam-%s.csv", q.Get("kind")))
	cw := csv.NewWriter(w)
	defer cw.Flush()
	if q.Get("kind") == "used" {
		_ = cw.Write([]string{"pool", "alamat", "pelanggan", "pppoe", "pon", "jenis", "uptime"})
		for _, u := range data.Used {
			pon := ""
			if u.Pon != nil {
				pon = strconv.Itoa(*u.Pon)
			}
			_ = cw.Write([]string{u.Pool, u.Address, u.CustomerName, u.Username, pon, u.Kind, u.Uptime})
		}
		return
	}
	_ = cw.Write([]string{"pool", "rentang", "total", "terpakai", "bebas", "persen", "gateway", "profile", "jenis"})
	for _, p := range data.Pools {
		_ = cw.Write([]string{p.Name, p.Ranges, strconv.FormatInt(p.Total, 10),
			strconv.Itoa(p.Used), strconv.FormatInt(p.Free, 10),
			strconv.FormatFloat(p.Percent, 'f', 2, 64), p.Gateway, p.Profiles, p.Kind})
	}
}

// actor memeriksa izin mutasi dan mengembalikan id pengguna tiket.
func (a inventarisAPI) actor(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method_not_allowed"})
		return "", false
	}
	identity, ok := identityFrom(r.Context())
	if !ok {
		unauthorized(w)
		return "", false
	}
	if !identity.Can(inventarisManagePerm) {
		forbidden(w)
		return "", false
	}
	return identity.UserID, true
}

func decodeInventarisBody(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "invalid_input", Message: "isi permintaan tidak valid"})
		return false
	}
	return true
}

func (a inventarisAPI) finish(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case errors.Is(err, inventaris.ErrInvalid):
		writeJSON(w, http.StatusUnprocessableEntity,
			errorResponse{Error: "invalid_input", Message: err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
	}
}

func (a inventarisAPI) reserve(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.actor(w, r)
	if !ok {
		return
	}
	var in inventaris.ReservationInput
	if decodeInventarisBody(w, r, &in) {
		a.finish(w, a.source.Reserve(r.Context(), actor, in))
	}
}

func (a inventarisAPI) release(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.actor(w, r)
	if !ok {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if decodeInventarisBody(w, r, &in) {
		a.finish(w, a.source.ReleaseReservation(r.Context(), actor, in.ID))
	}
}

func (a inventarisAPI) stockItem(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.actor(w, r)
	if !ok {
		return
	}
	var in inventaris.StockItemInput
	if decodeInventarisBody(w, r, &in) {
		a.finish(w, a.source.CreateStockItem(r.Context(), actor, in))
	}
}

func (a inventarisAPI) stockMovement(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.actor(w, r)
	if !ok {
		return
	}
	var in inventaris.StockMovementInput
	if decodeInventarisBody(w, r, &in) {
		a.finish(w, a.source.MoveStock(r.Context(), actor, in))
	}
}

func (a inventarisAPI) sync(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.actor(w, r); !ok {
		return
	}
	res, err := a.source.SyncOnce(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "sync_failed"})
		return
	}
	writeJSON(w, http.StatusOK, dataResponse[inventaris.SyncResult]{Data: res})
}
