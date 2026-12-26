package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Batch 38: paritas legacy GET /api/health, Options
// kosong total membuktikan nol store/guard/DB/env.
func TestBatch38HealthParitasLegacy(t *testing.T) {
	old := healthNowBatch38
	healthNowBatch38 = func() time.Time {
		return time.Date(2026, 12, 21, 3, 55, 8, 123456789, time.UTC)
	}
	defer func() { healthNowBatch38 = old }()
	// Logger discard saja (middleware log existing);
	// store/guard/Options domain kosong total.
	h := NewHandler(Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	want := `{"status":"ok","timestamp":"2026-12-21T03:55:08.123Z"}`

	for _, tc := range []struct {
		name, url string
		headers   map[string]string
	}{
		{"tanpa auth", "/api/health", nil},
		{"query diabaikan", "/api/health?x=1&x=2", nil},
		{"cookie asal diabaikan", "/api/health", map[string]string{"Cookie": "sesi=asal"}},
		{"api-key asal diabaikan", "/api/health", map[string]string{"Authorization": "Bearer asal"}},
		{"origin asal diabaikan", "/api/health", map[string]string{"Origin": "https://asal.test"}},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Body.String() != want {
			t.Fatalf("%s: %d %q", tc.name, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s cache-control %q", tc.name, rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s content-type %q", tc.name, rec.Header().Get("Content-Type"))
		}
	}

	// HEAD: header sama, body kosong.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/api/health", nil))
	if rec.Code != 200 || rec.Body.Len() != 0 ||
		rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("HEAD %d body=%q header=%v", rec.Code, rec.Body.String(), rec.Header())
	}

	// Method lain langsung ke Go: 405 Allow GET, HEAD.
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/api/health", nil))
		if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s %d allow=%q", m, rec.Code, rec.Header().Get("Allow"))
		}
	}

	// /healthz existing tidak berubah bentuknya.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("healthz %d", rec.Code)
	}
}
