package httpapi

import (
	"context"
	"encoding/json"
	"strconv"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noc-isp/backend/internal/scanner"
)

// Scanner Audit Invoice (Go): GET /api/v1/scanner?month=YYYY-MM,
// POST /api/v1/scanner/import (multipart: file PDF, month, note, by,
// filename) -> {jobId} async, GET /api/v1/scanner/import/status?id=
// progres nyata, GET /api/v1/scanner/history?month=,
// GET /api/v1/scanner/accumulation. Semua di belakang requireTicket
// (tiket realtime); tanpa tiket dijawab 401 oleh guard induk.
type ScannerAPI struct {
	Store *scanner.Store
	mu    sync.Mutex
	jobs  map[string]*importJob
}

type importJob struct {
	JobID     string         `json:"jobId"`
	Stage     string         `json:"stage"`
	Percent   int            `json:"percent"`
	RowsRead  int            `json:"rowsRead"`
	FileName  string         `json:"fileName"`
	FileSize  int64          `json:"fileSize"`
	Month     string         `json:"month"`
	Message   string         `json:"message"`
	Error     string         `json:"error,omitempty"`
	Audit     *scanner.Audit `json:"audit,omitempty"`
	UpdatedAt time.Time      `json:"updatedAt"`
	createdAt time.Time
}

const maxScannerPDF = 20 << 20 // 20 MB

func NewScannerAPI(s *scanner.Store) *ScannerAPI {
	return &ScannerAPI{Store: s, jobs: map[string]*importJob{}}
}

func (a *ScannerAPI) register(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/scanner", readOnly(a.latest))
	mux.Handle("GET /api/v1/scanner/history", readOnly(a.history))
	mux.Handle("GET /api/v1/scanner/accumulation", readOnly(a.accumulation))
	mux.Handle("GET /api/v1/scanner/import/status", readOnly(a.importStatus))
	mux.HandleFunc("POST /api/v1/scanner/import", a.importPDF)
	mux.Handle("GET /api/v1/scanner/expenses", readOnly(a.expenses))
	mux.HandleFunc("POST /api/v1/scanner/kasir-sync", a.kasirSync)
	mux.HandleFunc("POST /api/v1/scanner/expenses", a.createExpense)
	mux.HandleFunc("PUT /api/v1/scanner/expenses/{id}", a.updateExpense)
	mux.HandleFunc("DELETE /api/v1/scanner/expenses/{id}", a.deleteExpense)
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

func (a *ScannerAPI) pruneJobsLocked() {
	cutoff := time.Now().Add(-30 * time.Minute)
	for id, j := range a.jobs {
		if j.createdAt.Before(cutoff) {
			delete(a.jobs, id)
		}
	}
}

func (a *ScannerAPI) importStatus(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	a.mu.Lock()
	a.pruneJobsLocked()
	j, ok := a.jobs[id]
	var snap importJob
	if ok {
		snap = *j
	}
	a.mu.Unlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "Job impor tidak ditemukan (mungkin backend baru restart). Impor ulang file PDF-nya; hasil yang sudah tersimpan tetap ada di database."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": &snap})
}

func (a *ScannerAPI) importPDF(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxScannerPDF+(1<<20))
	if err := r.ParseMultipartForm(maxScannerPDF); err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "File terlalu besar atau unggahan tidak lengkap. Maksimal PDF 20 MB; kompres/ekspor ulang PDF invoice lalu coba lagi."})
		return
	}
	f, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "File PDF belum dipilih. Pilih file PDF invoice CS/Admin dulu."})
		return
	}
	defer f.Close()
	pdf, err := io.ReadAll(io.LimitReader(f, maxScannerPDF+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "File gagal dibaca saat diunggah. Coba unggah ulang."})
		return
	}
	fileName := strings.TrimSpace(r.FormValue("filename"))
	if fileName == "" && header != nil {
		fileName = header.Filename
	}
	fileName = filepath.Base(fileName)
	if len(pdf) > maxScannerPDF {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: fmt.Sprintf("File %s terlalu besar (%d MB), maksimal 20 MB. Kompres/ekspor ulang PDF invoice lalu coba lagi.", fileName, len(pdf)>>20)})
		return
	}
	if err := scanner.ValidatePDF(pdf); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	month := r.FormValue("month")
	if len(month) != 7 {
		month = time.Now().Format("2006-01")
	}
	note, by := r.FormValue("note"), r.FormValue("by")
	if by == "" {
		by = "CS"
	}

	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: errInternal})
		return
	}
	job := &importJob{
		JobID: hex.EncodeToString(raw), Stage: "mengunggah", Percent: 10,
		FileName: fileName, FileSize: int64(len(pdf)), Month: month,
		Message:   "File diterima server, antre dibaca",
		UpdatedAt: time.Now(), createdAt: time.Now(),
	}
	a.mu.Lock()
	if a.jobs == nil {
		a.jobs = map[string]*importJob{}
	}
	a.pruneJobsLocked()
	a.jobs[job.JobID] = job
	a.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		audit, err := scanner.ImportPDFProgress(ctx, a.Store, month, note, by, fileName, int64(len(pdf)), pdf,
			func(pr scanner.Progress) {
				a.mu.Lock()
				job.Stage, job.Percent, job.RowsRead = pr.Stage, pr.Percent, pr.RowsRead
				job.Message, job.UpdatedAt = pr.Message, time.Now()
				a.mu.Unlock()
			})
		a.mu.Lock()
		defer a.mu.Unlock()
		job.UpdatedAt = time.Now()
		if err != nil {
			job.Stage = "gagal"
			job.Error = err.Error()
			job.Message = err.Error()
			return
		}
		job.Stage, job.Percent, job.RowsRead = "selesai", 100, audit.RowCount
		job.Audit = audit
		job.Message = fmt.Sprintf("Selesai: %d baris tersimpan ke database sebagai versi v%d", audit.RowCount, audit.Version)
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"data": map[string]any{
		"jobId": job.JobID, "stage": job.Stage, "percent": job.Percent,
		"fileName": job.FileName, "fileSize": job.FileSize, "month": month,
	}})
}

func (a *ScannerAPI) expenses(w http.ResponseWriter, r *http.Request) {
	sum, err := a.Store.ExpenseSummaryForMonth(r.Context(), monthParam(r))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: errInternal})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": sum})
}

func decodeExpense(w http.ResponseWriter, r *http.Request) (*scanner.Expense, bool) {
	var e scanner.Expense
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&e); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "Data pengeluaran tidak terbaca. Isi kategori, nama, nominal, dan bulan."})
		return nil, false
	}
	return &e, true
}

func (a *ScannerAPI) createExpense(w http.ResponseWriter, r *http.Request) {
	e, ok := decodeExpense(w, r)
	if !ok {
		return
	}
	if err := a.Store.CreateExpense(r.Context(), e); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": e})
}

func (a *ScannerAPI) updateExpense(w http.ResponseWriter, r *http.Request) {
	e, ok := decodeExpense(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "ID pengeluaran tidak valid."})
		return
	}
	e.ID = id
	if err := a.Store.UpdateExpense(r.Context(), e); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": e})
}

func (a *ScannerAPI) deleteExpense(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "ID pengeluaran tidak valid."})
		return
	}
	if err := a.Store.DeleteExpense(r.Context(), id); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"deleted": id}})
}

// kasirSync: tombol "Samakan Kasir sekarang" — menambahkan data Kasir ke
// Pendapatan + Pengeluaran (anti-dobel), mengembalikan ringkasan terbaru.
func (a *ScannerAPI) kasirSync(w http.ResponseWriter, r *http.Request) {
	sum, err := a.Store.ExpenseSummaryForMonth(r.Context(), monthParam(r))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: errInternal})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": sum})
}
