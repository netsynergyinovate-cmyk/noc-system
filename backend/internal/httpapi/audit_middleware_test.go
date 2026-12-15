package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/audit"
	"noc-isp/backend/internal/auth"
)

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
				entry.Detail["requestId"] != "req-audit-1" || entry.Detail["password"] != audit.Redacted ||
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
		detail["requestId"] != "req-key-1" {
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
