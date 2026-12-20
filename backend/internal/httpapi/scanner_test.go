package httpapi

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func scannerMux() *http.ServeMux {
	mux := http.NewServeMux()
	NewScannerAPI(nil).register(mux)
	return mux
}

func TestScannerImportValidasiTerang(t *testing.T) {
	cases := []struct {
		name, fileName, isi, want string
		code                      int
	}{
		{"bukan pdf", "foto.jpg", "bukan pdf sama sekali", "bukan PDF", http.StatusUnprocessableEntity},
		{"kosong", "kosong.pdf", "", "File kosong", http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", c.fileName)
		fw.Write([]byte(c.isi))
		mw.WriteField("month", "2026-12")
		mw.WriteField("filename", c.fileName)
		mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/scanner/import", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		scannerMux().ServeHTTP(rec, req)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: code=%d body=%s", c.name, rec.Code, rec.Body.String())
		}
	}
}

func TestScannerImportStatusTidakDitemukan(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/scanner/import/status?id=tidakada", nil)
	rec := httptest.NewRecorder()
	scannerMux().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "tidak ditemukan") {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}
