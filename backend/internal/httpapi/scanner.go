package httpapi

import (
	"io"
	"net/http"
	"time"

	"noc-isp/backend/internal/scanner"
)

// Scanner Audit Invoice (Go): GET /api/v1/scanner?month=YYYY-MM,
// POST /api/v1/scanner/import (multipart: file PDF, month, note, by),
// GET /api/v1/scanner/history?month=, GET /api/v1/scanner/accumulation.
type ScannerAPI struct{ Store *scanner.Store }

func NewScannerAPI(s *scanner.Store) *ScannerAPI { return &ScannerAPI{Store: s} }

func (a *ScannerAPI) register(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/scanner", readOnly(a.latest))
	mux.Handle("GET /api/v1/scanner/history", readOnly(a.history))
	mux.Handle("GET /api/v1/scanner/accumulation", readOnly(a.accumulation))
	mux.HandleFunc("POST /api/v1/scanner/import", a.importPDF)
}

func monthParam(r *http.Request) string {
	m := r.URL.Query().Get("month")
	if len(m) != 7 {
		return time.Now().Format("2006-01")
	}
	return m
}

func (a *ScannerAPI) latest(w http.ResponseWriter, r *http.Request) {
	audit, err := a.Store.Latest(r.Context(), monthParam(r))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"data": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": audit})
}

func (a *ScannerAPI) history(w http.ResponseWriter, r *http.Request) {
	h, err := a.Store.History(r.Context(), monthParam(r))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: errInternal})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": h})
}

func (a *ScannerAPI) accumulation(w http.ResponseWriter, r *http.Request) {
	acc, err := a.Store.Accumulation(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: errInternal})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": acc})
}

func (a *ScannerAPI) importPDF(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "multipart_invalid"})
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "file_missing"})
		return
	}
	defer f.Close()
	pdf, err := io.ReadAll(io.LimitReader(f, 20<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "file_read_failed"})
		return
	}
	month := r.FormValue("month")
	if len(month) != 7 {
		month = time.Now().Format("2006-01")
	}
	audit, err := scanner.ImportPDF(r.Context(), a.Store, month, r.FormValue("note"), r.FormValue("by"), pdf)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": audit})
}
