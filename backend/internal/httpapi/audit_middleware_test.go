package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
)

func testLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, nil))
}

// guardWithRecorder memasang guard sesi admin + recorder yang bisa diatur.
func guardWithRecorder(t *testing.T, recorder *fakeRecorder) *Guard {
	t.Helper()
	guard, err := NewGuard(GuardConfig{
		Store:     adminStore(),
		Audit:     recorder,
		JWTSecret: guardTestSecret,
		AppOrigin: guardTestOrigin,
		Now:       func() time.Time { return guardTestNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	return guard
}

func sessionHeaders() map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + sessionJWT("admin-1"),
		"Origin":        guardTestOrigin,
		"X-Request-Id":  "req-audit-1",
	}
}

func TestWithAuditRecordsOnly2xx(t *testing.T) {
	for _, status := range []int{200, 201, 204, 299, 300, 400, 404, 500} {
		recorder := &fakeRecorder{}
		guard := guardWithRecorder(t, recorder)
		handler := guard.RequireSession()(guard.WithAudit(AuditOptions{
			Action: "router.buat",
			Detail: map[string]any{"nama": "R1", "password": "sandi", "method": "DELETE"},
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("isi"))
		})))
		rec := doRequest(handler, http.MethodPost, "/api/routers?x=1", sessionHeaders())
		if rec.Code != status || rec.Body.String() != "isi" {
			t.Errorf("status %d: respons %d %q", status, rec.Code, rec.Body)
		}
		wantEntries := 0
		if status >= 200 && status < 300 {
			wantEntries = 1
		}
		if len(recorder.entries) != wantEntries {
			t.Errorf("status %d: entries=%d want %d", status, len(recorder.entries), wantEntries)
			continue
		}
		if wantEntries == 1 {
			entry := recorder.entries[0]
			if entry.UserID != "admin-1" || entry.Action != "router.buat" || entry.Target != "/api/routers" {
				t.Errorf("entry = %+v (target tanpa query)", entry)
			}
			if entry.Detail["method"] != "POST" || entry.Detail["actorType"] != "session" ||
				entry.Detail["requestId"] != rec.Header().Get("X-Request-Id") ||
				entry.Detail["requestId"] == "req-audit-1" ||
				entry.Detail["password"] != audit.Redacted ||
				entry.Detail["nama"] != "R1" {
				t.Errorf("detail = %v", entry.Detail)
			}
			if _, ok := entry.Detail["apiKeyId"]; ok {
				t.Errorf("sesi tidak boleh apiKeyId: %v", entry.Detail)
			}
		}
	}
}

func TestWithAuditFailureIsSwallowed(t *testing.T) {
	recorder := &fakeRecorder{err: errors.New("insert gagal")}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Uji", "1")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("dibuat"))
		})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if rec.Code != 201 || rec.Body.String() != "dibuat" || rec.Header().Get("X-Uji") != "1" {
		t.Errorf("gagal-aman harus pass-through: %d %q", rec.Code, rec.Body)
	}
	assertGuardHeaders(t, rec)
}

func TestWithAuditAnnotateOverrides(t *testing.T) {
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAudit(AuditOptions{
		Action: "router.ubah",
		Target: "/target-bawaan",
		Detail: map[string]any{"lama": true},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		AnnotateAudit(r.Context(), "/router/42", map[string]any{"baru": true})
		w.WriteHeader(http.StatusOK)
	})))
	doRequest(handler, http.MethodPut, "/api/routers/42", sessionHeaders())
	if len(recorder.entries) != 1 {
		t.Fatalf("entries=%d", len(recorder.entries))
	}
	entry := recorder.entries[0]
	if entry.Target != "/router/42" || entry.Detail["baru"] != true {
		t.Errorf("annotate tidak menang: %+v", entry)
	}
	if _, ok := entry.Detail["lama"]; ok {
		t.Errorf("detail bawaan harus tertimpa annotate: %v", entry.Detail)
	}
	// Annotate tanpa middleware tidak panic.
	AnnotateAudit(context.Background(), "/x", nil)
}

func TestWithAuditAPIKeyDetail(t *testing.T) {
	fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	recorder := &fakeRecorder{}
	guard, err := NewGuard(GuardConfig{
		Store: fake, Audit: recorder, JWTSecret: guardTestSecret,
		AppOrigin: guardTestOrigin, Now: func() time.Time { return guardTestNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := guard.RequirePermission([]auth.Permission{auth.PermRouterManage})(
		guard.WithAudit(AuditOptions{Action: "router.buat"})(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			})))
	rec := doRequest(handler, http.MethodPost, "/api/routers", map[string]string{
		"Authorization": "Bearer " + token,
		"X-Request-Id":  "req-key-1",
	})
	if rec.Code != 200 || len(recorder.entries) != 1 {
		t.Fatalf("status=%d entries=%d", rec.Code, len(recorder.entries))
	}
	detail := recorder.entries[0].Detail
	if detail["actorType"] != "api-key" ||
		detail["apiKeyId"] != "6f1b2c3d-0000-4000-8000-000000000001" ||
		detail["requestId"] != rec.Header().Get("X-Request-Id") ||
		detail["requestId"] == "req-key-1" {
		t.Errorf("detail api-key = %v", detail)
	}
	if recorder.entries[0].UserID != "pemilik-1" {
		t.Errorf("userId audit = %q", recorder.entries[0].UserID)
	}
}

func TestWithAuditRequiredSuccessFlushesAfterInsert(t *testing.T) {
	var events []string
	recorder := &fakeRecorder{events: &events}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Writer buffering: tanpa Flusher/Hijacker/Unwrap.
			if _, ok := w.(http.Flusher); ok {
				t.Error("writer required tidak boleh Flusher")
			}
			if _, ok := w.(http.Hijacker); ok {
				t.Error("writer required tidak boleh Hijacker")
			}
			if _, ok := w.(interface{ Unwrap() http.ResponseWriter }); ok {
				t.Error("writer required tidak boleh Unwrap")
			}
			w.Header().Set("X-Uji", "1")
			w.Header().Set("Cache-Control", "public") // harus ditimpa guard
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("dibuat"))
			events = append(events, "handler-selesai")
		})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if rec.Code != 201 || rec.Body.String() != "dibuat" || rec.Header().Get("X-Uji") != "1" {
		t.Errorf("flush required: %d %q", rec.Code, rec.Body)
	}
	assertGuardHeaders(t, rec)
	if len(events) != 2 || events[0] != "handler-selesai" || events[1] != "audit" {
		t.Errorf("urutan handler->audit: %v", events)
	}
}

func TestWithAuditRequiredFailureHidesBody(t *testing.T) {
	recorder := &fakeRecorder{err: errors.New("insert gagal rahasia")}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Rahasia-Handler", "jangan-bocor")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("body-rahasia-handler"))
		})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	code, msg := errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" || msg != "Terjadi kesalahan. Silakan coba lagi." {
		t.Errorf("audit wajib gagal: %d %s %q", rec.Code, code, msg)
	}
	if strings.Contains(rec.Body.String(), "rahasia") || rec.Header().Get("X-Rahasia-Handler") != "" {
		t.Errorf("body/header handler bocor: %s %v", rec.Body, rec.Header())
	}
	assertGuardHeaders(t, rec)
}

func TestWithAuditRequiredNon2xxPassesWithoutAudit(t *testing.T) {
	recorder := &fakeRecorder{err: errors.New("tidak boleh dipanggil")}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"validasi"}`))
		})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if rec.Code != 422 || rec.Body.String() != `{"error":"validasi"}` {
		t.Errorf("non-2xx required: %d %q", rec.Code, rec.Body)
	}
	if len(recorder.entries) != 0 {
		t.Errorf("non-2xx tidak boleh audit: %v", recorder.entries)
	}
	assertGuardHeaders(t, rec)
}

func TestWithAuditRequiredBufferCap(t *testing.T) {
	// Tepat cap lolos; cap+1 -> 500 tanpa bocor, mutasi 2xx tetap diaudit.
	for _, size := range []int{16, 17} {
		recorder := &fakeRecorder{}
		guard := guardWithRecorder(t, recorder)
		handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{
			Action: "x.y", MaxBufferBytes: 16,
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat("a", size)))
		})))
		rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
		if size == 16 && (rec.Code != 200 || rec.Body.Len() != 16) {
			t.Errorf("tepat cap: %d len=%d", rec.Code, rec.Body.Len())
		}
		if size == 17 {
			code, _ := errorCode(t, rec)
			if rec.Code != 500 || code != "INTERNAL_ERROR" {
				t.Errorf("lewat cap: %d %s", rec.Code, code)
			}
			if strings.Contains(rec.Body.String(), strings.Repeat("a", 17)) {
				t.Errorf("body lewat cap bocor: %s", rec.Body)
			}
		}
		if len(recorder.entries) != 1 {
			t.Errorf("size %d: entries=%d, want 1 (mutasi tetap diaudit)", size, len(recorder.entries))
		}
		assertGuardHeaders(t, rec)
	}
	// Bawaan cap 1 MiB.
	if defaultAuditBufferCap != 1<<20 {
		t.Errorf("defaultAuditBufferCap = %d", defaultAuditBufferCap)
	}
}

func TestAuditOptionsActionRequired(t *testing.T) {
	guard := guardWithRecorder(t, &fakeRecorder{})
	for name, build := range map[string]func(){
		"WithAudit":         func() { guard.WithAudit(AuditOptions{}) },
		"WithAuditRequired": func() { guard.WithAuditRequired(AuditOptions{}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s tanpa Action tidak panic", name)
				}
			}()
			build()
		}()
	}
}

func TestWithAuditPassThroughWriterCapabilities(t *testing.T) {
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := w.(http.Flusher); !ok {
				t.Error("writer pass-through harus Flusher")
			}
			if _, ok := w.(http.Hijacker); !ok {
				t.Error("writer pass-through harus Hijacker")
			}
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("stream"))
		})))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "stream" || !rec.Flushed {
		t.Errorf("pass-through flush: %d %q flushed=%v", rec.Code, rec.Body, rec.Flushed)
	}
}

// --- Regresi putaran perbaikan Batch 1 ---

// captureWriter mencatat urutan WriteHeader apa adanya (httptest.Recorder
// mengunci Code pada 1xx pertama, jadi tidak cocok untuk tes 103 -> final).
type captureWriter struct {
	header   http.Header
	statuses []int
	body     strings.Builder
}

func newCaptureWriter() *captureWriter { return &captureWriter{header: http.Header{}} }
func (w *captureWriter) Header() http.Header {
	return w.header
}
func (w *captureWriter) WriteHeader(status int) { w.statuses = append(w.statuses, status) }
func (w *captureWriter) Write(p []byte) (int, error) {
	if len(w.statuses) == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(p)
}

func serveCapture(handler http.Handler, method, target string, headers map[string]string) *captureWriter {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := newCaptureWriter()
	handler.ServeHTTP(w, req)
	return w
}

func TestWithAuditRequiredNon2xxOverflowStreamsThrough(t *testing.T) {
	body := strings.Repeat("validasi-", 10) // 90 byte, cap 16
	for name, write := range map[string]func(w http.ResponseWriter){
		"satu Write besar": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(body))
		},
		"banyak Write kecil": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			for i := 0; i < len(body); i += 7 {
				end := i + 7
				if end > len(body) {
					end = len(body)
				}
				_, _ = w.Write([]byte(body[i:end]))
			}
		},
	} {
		recorder := &fakeRecorder{err: errors.New("audit tidak boleh dipanggil untuk non-2xx")}
		guard := guardWithRecorder(t, recorder)
		handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{
			Action: "x.y", MaxBufferBytes: 16,
		})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public") // harus kalah dari guard
			w.Header().Set("X-Request-Id", "palsu")
			w.Header().Set("X-Uji", "1")
			write(w)
		})))
		rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
		if rec.Code != 422 || rec.Body.String() != body {
			t.Errorf("%s: status=%d body len=%d, want 422 utuh %d byte", name, rec.Code, rec.Body.Len(), len(body))
		}
		if len(recorder.entries) != 0 {
			t.Errorf("%s: non-2xx overflow tidak boleh audit: %v", name, recorder.entries)
		}
		assertGuardHeaders(t, rec)
		if rec.Header().Get("X-Uji") != "1" || rec.Header().Get("X-Request-Id") == "palsu" {
			t.Errorf("%s: header = %v", name, rec.Header())
		}
	}
}

func TestWithAuditRequiredOverflow2xxRecordFailureLogged(t *testing.T) {
	var logBuf strings.Builder
	recorder := &fakeRecorder{err: errors.New("insert gagal dengan rahasia")}
	guard, err := NewGuard(GuardConfig{
		Store: adminStore(), Audit: recorder, JWTSecret: guardTestSecret,
		AppOrigin: guardTestOrigin, Now: func() time.Time { return guardTestNow },
		Logger: testLogger(&logBuf),
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{
		Action: "x.y", MaxBufferBytes: 4,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("lebih-dari-cap"))
	})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	code, _ := errorCode(t, rec)
	if rec.Code != 500 || code != "INTERNAL_ERROR" {
		t.Errorf("overflow 2xx: status=%d code=%s, want 500 INTERNAL_ERROR", rec.Code, code)
	}
	if len(recorder.entries) != 1 {
		t.Errorf("overflow 2xx tetap diaudit: entries=%d", len(recorder.entries))
	}
	if !strings.Contains(logBuf.String(), "audit gagal dicatat") ||
		!strings.Contains(logBuf.String(), "errorClass") {
		t.Errorf("kegagalan record overflow harus terlog kelasnya: %q", logBuf.String())
	}
	if strings.Contains(logBuf.String(), "rahasia") {
		t.Errorf("pesan error bocor ke log: %q", logBuf.String())
	}
	assertGuardHeaders(t, rec)
}

func TestAuditCompositionReversedRejectedBeforeHandler(t *testing.T) {
	for name, build := range map[string]func(g *Guard, h http.Handler) http.Handler{
		"WithAudit di luar guard": func(g *Guard, h http.Handler) http.Handler {
			return g.WithAudit(AuditOptions{Action: "x.y"})(g.RequireSession()(h))
		},
		"WithAuditRequired di luar guard": func(g *Guard, h http.Handler) http.Handler {
			return g.WithAuditRequired(AuditOptions{Action: "x.y"})(g.RequireSession()(h))
		},
		"WithAudit tanpa guard": func(g *Guard, h http.Handler) http.Handler {
			return g.WithAudit(AuditOptions{Action: "x.y"})(h)
		},
		"WithAuditRequired tanpa guard": func(g *Guard, h http.Handler) http.Handler {
			return g.WithAuditRequired(AuditOptions{Action: "x.y"})(h)
		},
	} {
		recorder := &fakeRecorder{}
		guard := guardWithRecorder(t, recorder)
		called := false
		handler := build(guard, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))
		rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
		code, _ := errorCode(t, rec)
		if rec.Code != 500 || code != "INTERNAL_ERROR" || called {
			t.Errorf("%s: status=%d code=%s called=%v, want 500 sebelum handler",
				name, rec.Code, code, called)
		}
		if len(recorder.entries) != 0 {
			t.Errorf("%s: tidak boleh ada entry audit: %v", name, recorder.entries)
		}
		assertGuardHeaders(t, rec)
	}
}

func TestAuditInformationalStatusForwarded(t *testing.T) {
	// Pass-through: 103 diteruskan, audit berdasarkan status final 201.
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Set("Cache-Control", "public") // kalah dari guard di final
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("dibuat"))
		})))
	w := serveCapture(handler, http.MethodPost, "/x", sessionHeaders())
	if len(w.statuses) != 2 || w.statuses[0] != 103 || w.statuses[1] != 201 || w.body.String() != "dibuat" {
		t.Errorf("pass-through 1xx: statuses=%v body=%q", w.statuses, w.body.String())
	}
	if w.header.Get("Cache-Control") != "private, no-store" ||
		!uuidPattern.MatchString(w.header.Get("X-Request-Id")) {
		t.Errorf("pass-through 1xx header guard: %v", w.header)
	}
	if len(recorder.entries) != 1 {
		t.Errorf("audit berdasarkan final 201: entries=%d", len(recorder.entries))
	}
	// Pass-through 103 -> 422: tidak diaudit.
	recorder = &fakeRecorder{}
	guard = guardWithRecorder(t, recorder)
	handler = guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusUnprocessableEntity)
		})))
	w = serveCapture(handler, http.MethodPost, "/x", sessionHeaders())
	if len(w.statuses) != 2 || w.statuses[1] != 422 || len(recorder.entries) != 0 {
		t.Errorf("pass-through 103->422: statuses=%v entries=%d", w.statuses, len(recorder.entries))
	}
	// Required: 103 di-buffer lalu diputar sebelum final 200 sesudah audit.
	recorder = &fakeRecorder{}
	guard = guardWithRecorder(t, recorder)
	handler = guard.RequireSession()(guard.WithAuditRequired(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		})))
	w = serveCapture(handler, http.MethodPost, "/x", sessionHeaders())
	if len(w.statuses) != 2 || w.statuses[0] != 103 || w.statuses[1] != 200 || w.body.String() != "ok" {
		t.Errorf("required 1xx: statuses=%v body=%q", w.statuses, w.body.String())
	}
	if len(recorder.entries) != 1 {
		t.Errorf("required audit final 200: entries=%d", len(recorder.entries))
	}
	// Required non-2xx overflow sesudah 103: stream 103 lalu 422 utuh.
	recorder = &fakeRecorder{}
	guard = guardWithRecorder(t, recorder)
	big := strings.Repeat("e", 64)
	handler = guard.RequireSession()(guard.WithAuditRequired(AuditOptions{
		Action: "x.y", MaxBufferBytes: 8,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(big))
	})))
	w = serveCapture(handler, http.MethodPost, "/x", sessionHeaders())
	if len(w.statuses) != 2 || w.statuses[0] != 103 || w.statuses[1] != 422 || w.body.String() != big {
		t.Errorf("required 103->422 overflow: statuses=%v body len=%d", w.statuses, w.body.Len())
	}
	if len(recorder.entries) != 0 {
		t.Errorf("required non-2xx tidak diaudit: %v", recorder.entries)
	}
}

// TestAuditFlushAfterInformationalRealServer adalah regresi server nyata:
// Flush sesudah 103 tidak boleh mengirim 200 implisit final (yang membuat
// WriteHeader final handler superfluous dan status klien menyimpang dari
// audit). httptest.Recorder tidak menangkap ini; hanya server sungguhan.
func TestAuditFlushAfterInformationalRealServer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		finalStatus int
		body        string
		wantEntries int
	}{
		{"103 flush 422 tanpa audit", http.StatusUnprocessableEntity, `{"error":"validasi"}`, 0},
		{"103 flush 201 audit status final", http.StatusCreated, "dibuat", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &fakeRecorder{}
			guard := guardWithRecorder(t, recorder)
			handler := guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusEarlyHints)
					w.Header().Set("Cache-Control", "public") // kalah dari guard
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Errorf("flush sesudah 103: %v", err)
					}
					w.WriteHeader(tc.finalStatus)
					_, _ = w.Write([]byte(tc.body))
				})))
			srv := httptest.NewServer(handler)
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/x", nil)
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			for k, v := range sessionHeaders() {
				req.Header.Set(k, v)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				srv.Close()
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			// Close menunggu handler selesai, jadi entries audit aman dibaca.
			srv.Close()
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.finalStatus || string(body) != tc.body {
				t.Errorf("klien menerima %d %q, want %d %q utuh",
					resp.StatusCode, body, tc.finalStatus, tc.body)
			}
			if resp.Header.Get("Cache-Control") != "private, no-store" ||
				!uuidPattern.MatchString(resp.Header.Get("X-Request-Id")) {
				t.Errorf("header guard di kawat: %v", resp.Header)
			}
			if len(recorder.entries) != tc.wantEntries {
				t.Errorf("entries=%d, want %d (audit berdasarkan status final %d)",
					len(recorder.entries), tc.wantEntries, tc.finalStatus)
			}
			if tc.wantEntries == 1 && recorder.entries[0].Action != "x.y" {
				t.Errorf("entry audit = %+v", recorder.entries[0])
			}
		})
	}
	// Jalur guard saja (tanpa audit): guardHeaderWriter.Flush sesudah 103
	// juga tidak boleh mengunci 200 implisit.
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.(http.Flusher).Flush()
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("guard-saja"))
	}))
	srv := httptest.NewServer(handler)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/x", nil)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	for k, v := range sessionHeaders() {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	srv.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnprocessableEntity || string(body) != "guard-saja" {
		t.Errorf("guard saja: klien menerima %d %q, want 422 %q",
			resp.StatusCode, body, "guard-saja")
	}
}

func TestAnnotateAuditCopiesDetail(t *testing.T) {
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAudit(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			detail := map[string]any{"nama": "Asli"}
			AnnotateAudit(r.Context(), "/target", detail)
			detail["nama"] = "Diubah"
			detail["tambahan"] = true
			w.WriteHeader(http.StatusOK)
		})))
	doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if len(recorder.entries) != 1 {
		t.Fatalf("entries=%d", len(recorder.entries))
	}
	detail := recorder.entries[0].Detail
	if detail["nama"] != "Asli" {
		t.Errorf("detail annotate harus salinan saat dipanggil: %v", detail)
	}
	if _, ok := detail["tambahan"]; ok {
		t.Errorf("mutasi sesudah AnnotateAudit bocor: %v", detail)
	}
}

func TestAuditUnmarshalableDetailIsAuditFailure(t *testing.T) {
	// Required: detail chan -> 500, body handler tidak diteruskan.
	recorder := &fakeRecorder{}
	guard := guardWithRecorder(t, recorder)
	handler := guard.RequireSession()(guard.WithAuditRequired(AuditOptions{Action: "x.y"})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			AnnotateAudit(r.Context(), "", map[string]any{"kanal": make(chan int)})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("body-handler"))
		})))
	rec := doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "body-handler") {
		t.Errorf("required detail tak bisa marshal: status=%d body=%q", rec.Code, rec.Body)
	}
	if len(recorder.entries) != 0 {
		t.Errorf("tidak boleh record: %v", recorder.entries)
	}
	// Pass-through gagal-aman: respons tetap lewat, audit gagal terlog saja.
	recorder = &fakeRecorder{}
	guard = guardWithRecorder(t, recorder)
	handler = guard.RequireSession()(guard.WithAudit(AuditOptions{
		Action: "x.y", Detail: map[string]any{"fungsi": func() {}},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})))
	rec = doRequest(handler, http.MethodPost, "/x", sessionHeaders())
	if rec.Code != 200 || rec.Body.String() != "ok" || len(recorder.entries) != 0 {
		t.Errorf("pass-through detail tak bisa marshal: status=%d entries=%d", rec.Code, len(recorder.entries))
	}
}
