package httpapi

import (
	"net/http"
	"strconv"
	"time"
)

// Batch 38: GET /api/health endpoint terakhir migrasi Go.
// Paritas legacy Next persis: tanpa auth, tanpa DB/env,
// body {"status":"ok","timestamp":"<ISO ms Z>"} urutan
// kunci itu, Cache-Control no-store, Content-Type
// application/json (Response.json, tanpa charset dan
// tanpa newline penutup writeJSON). Query diabaikan.
// Terdaftar tanpa syarat di samping /healthz; bentuk
// /healthz (version/uptimeSeconds) tidak diubah.

// Seam jam khusus tes se-paket agar korpus deterministik.
var healthNowBatch38 = time.Now

func handleHealthBatch38(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method_not_allowed"})
		return
	}
	timestamp := healthNowBatch38().UTC().Format("2006-01-02T15:04:05.000Z")
	body := `{"status":"ok","timestamp":"` + timestamp + `"}`
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(body))
}
