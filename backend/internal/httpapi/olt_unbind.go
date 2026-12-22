package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"noc-isp/backend/internal/olt"
)

type unbindRequest struct {
	// MAC yang diharapkan di slot (olt_onus.serial_number); OLT dicek dulu supaya slot yang sudah dipakai ONU
	// lain tidak ikut terhapus.
	MAC string `json:"mac"`
}

// unbind melayani POST /api/v1/olts/{oltId}/onus/{pon}/{onu}/unbind: menghapus binding SATU ONU basi di OLT
// ("no bind-onu onu-id N") lalu menyimpan konfigurasi. Izin dan tiket sama dengan bind/reboot.
func (a *OltBindAPI) unbind(w http.ResponseWriter, r *http.Request) {
	identity, ok := identityFrom(r.Context())
	if !ok {
		unauthorized(w)
		return
	}
	if !identity.Can(cpeManagePerm) {
		forbidden(w)
		return
	}

	oltID := r.PathValue("oltId")
	pon, errP := strconv.Atoi(r.PathValue("pon"))
	onu, errO := strconv.Atoi(r.PathValue("onu"))
	var req unbindRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	errB := json.NewDecoder(r.Body).Decode(&req)
	if oltID == "" || errP != nil || errO != nil || errB != nil || pon < 1 || onu < 1 || req.MAC == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request", Message: "oltId/pon/onu/mac tidak sah"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), oltBindTimeout)
	defer cancel()

	host, driverName, username, password, err := a.lookupOlt(ctx, oltID)
	if errors.Is(err, errOltNotFound) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "olt_not_found", Message: "OLT tidak ditemukan atau nonaktif"})
		return
	}
	if err != nil {
		a.logger.Error("hapus binding ONU: baca kredensial OLT gagal", "errorClass", fmt.Sprintf("%T", err))
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
		return
	}

	drv, err := olt.Get(driverName, olt.Config{Host: host, Username: username, Password: password, Timeout: oltBindTimeout})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "driver_unsupported", Message: err.Error()})
		return
	}
	defer drv.Close()

	err = olt.UnbindOne(ctx, drv, olt.OnuRef{Pon: pon, Onu: onu}, req.MAC)
	// Log-saja: olt id/MAC/oleh tidak dicatat (temuan drill
	// gerbang Batch 17); slot pon/onu tetap untuk operasi.
	log := a.logger.With("pon", pon, "onu", onu)
	conflict := func(code, msg string) { writeJSON(w, http.StatusConflict, errorResponse{Error: code, Message: msg}) }
	switch {
	case err == nil:
		log.Info("binding ONU dihapus dari OLT dan disimpan")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("Binding ONU %d/%d dihapus dan disimpan di OLT", pon, onu)})
	case errors.Is(err, olt.ErrOnuNotBound):
		conflict("not_bound", "Slot ONU sudah kosong di OLT")
	case errors.Is(err, olt.ErrUnbindMismatch):
		log.Warn("hapus binding dibatalkan: MAC berbeda", "errorClass", fmt.Sprintf("%T", err))
		conflict("mac_mismatch", "Slot ini sekarang berisi ONU lain; tidak ada yang dihapus")
	case errors.Is(err, olt.ErrUnbindOnline):
		conflict("onu_online", "ONU sedang online; tidak ada yang dihapus")
	case errors.Is(err, olt.ErrUnbindNotSaved):
		log.Error("binding terhapus tetapi save tidak dikonfirmasi", "errorClass", fmt.Sprintf("%T", err))
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "not_saved", Message: "Binding terhapus, tetapi OLT tidak mengonfirmasi save; jalankan save di OLT"})
	case errors.Is(err, olt.ErrUnbindRejected):
		log.Warn("hapus binding ditolak OLT", "errorClass", fmt.Sprintf("%T", err))
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "unbind_rejected", Message: "OLT menolak penghapusan binding"})
	case errors.Is(err, olt.ErrNotSupported):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "driver_unsupported", Message: err.Error()})
	default:
		if r.Context().Err() != nil {
			return
		}
		log.Error("hapus binding ONU gagal", "errorClass", fmt.Sprintf("%T", err))
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "unbind_failed", Message: "Gagal menghapus binding di OLT"})
	}
}
