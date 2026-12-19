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

	"noc-isp/backend/internal/store"
)

// Fixture sintetis saja; canary cek bocor shapes/error.
const drawingCanary = "CANARY-BATCH9-DRAWING"

type fakeDrawingWriteStore struct {
	err       error
	exists    bool
	updateNil bool
	deleteOK  bool
	createdBy string
	lastInput store.DrawingLayerInput
	calls     []string
}

func drawingRowObj() *store.Obj {
	o := store.NewObj()
	o.Set("id", "lapisan-sintetis-1")
	o.Set("name", "Lapisan Sintetis")
	o.Set("description", nil)
	o.Set("opacity", 0.5)
	o.Set("zIndex", 1)
	o.Set("isVisible", true)
	o.Set("shapes", []any{})
	o.Set("createdBy", "user-1")
	o.Set("createdAt", "2026-12-17T00:00:00.000Z")
	o.Set("updatedAt", "2026-12-17T00:00:00.000Z")
	return o
}

func (f *fakeDrawingWriteStore) CreateDrawingLayer(_ context.Context,
	in store.DrawingLayerInput, createdBy string, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "create")
	f.lastInput = in
	f.createdBy = createdBy
	return drawingRowObj(), f.err
}
func (f *fakeDrawingWriteStore) DrawingLayerExists(_ context.Context,
	_ string) (bool, error) {
	f.calls = append(f.calls, "exists")
	return f.exists, f.err
}
func (f *fakeDrawingWriteStore) UpdateDrawingLayer(_ context.Context,
	_ string, in store.DrawingLayerInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "update")
	f.lastInput = in
	if f.updateNil {
		return nil, f.err
	}
	return drawingRowObj(), f.err
}
func (f *fakeDrawingWriteStore) DeleteDrawingLayer(_ context.Context,
	_ string) (bool, error) {
	f.calls = append(f.calls, "delete")
	return f.deleteOK, f.err
}
func (f *fakeDrawingWriteStore) BatchSaveDrawingLayers(_ context.Context,
	items []store.DrawingBatchItem, _ func() time.Time) ([]*store.Obj, error) {
	f.calls = append(f.calls, "batch")
	out := []*store.Obj{}
	for range items {
		out = append(out, drawingRowObj())
	}
	return out, f.err
}
func (f *fakeDrawingWriteStore) ReorderDrawingLayers(_ context.Context,
	items []store.DrawingReorderItem, _ func() time.Time) ([]*store.Obj, error) {
	f.calls = append(f.calls, "reorder")
	out := []*store.Obj{}
	for range items {
		out = append(out, drawingRowObj())
	}
	return out, f.err
}
func (f *fakeDrawingWriteStore) UpdateDrawingLayerOpacity(
	_ context.Context, _ string, _ float64, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "opacity")
	if f.updateNil {
		return nil, f.err
	}
	return drawingRowObj(), f.err
}

type drawingFixture struct {
	handler  http.Handler
	fake     *fakeDrawingWriteStore
	recorder *fakeRecorder
}

func newDrawingFixture(t *testing.T, guardStore *fakeGuardStore) *drawingFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeDrawingWriteStore{exists: true, deleteOK: true}
	handler := NewHandler(Options{
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:           guard,
		MapRead:         &fakeMapReadStore{},
		MapDrawingWrite: fake,
		Now:             func() time.Time { return guardTestNow },
	})
	return &drawingFixture{handler, fake, recorder}
}

func (f *drawingFixture) do(method, target, body, user string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+sessionJWT(user))
		req.Header.Set("Origin", guardTestOrigin)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var drawingEndpoints = []struct{ method, target, body string }{
	{"POST", "/api/map/drawing-layers", `{"name":"a"}`},
	{"PUT", "/api/map/drawing-layers", `{"layers":[]}`},
	{"PATCH", "/api/map/drawing-layers/abc", `{}`},
	{"DELETE", "/api/map/drawing-layers/abc", ""},
	{"PATCH", "/api/map/drawing-layers/abc/opacity", `{"opacity":0.5}`},
	{"POST", "/api/map/drawing-layers/reorder",
		`{"layers":[{"id":"a","zIndex":1}]}`},
	{"PATCH", "/api/map/drawing-layers/reorder",
		`{"layers":[{"id":"a","zIndex":1}]}`},
}

func TestBatch9DrawingPermissionMatrix(t *testing.T) {
	f := newDrawingFixture(t, batch8GuardStore())
	for _, ep := range drawingEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, ""); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		// Paritas Q1: role user/kosong lolos semua mutasi.
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec := f.do(ep.method, ep.target, ep.body, uid)
			if rec.Code != 200 && rec.Code != 201 {
				t.Errorf("%s %s %s = %d body=%s", uid, ep.method,
					ep.target, rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "private, no-store" {
				t.Errorf("%s %s Cache-Control=%q", ep.method, ep.target,
					rec.Header().Get("Cache-Control"))
			}
		}
		if rec := f.do(ep.method, ep.target, ep.body, "banned"); rec.Code == 200 || rec.Code == 201 {
			t.Errorf("banned %s %s lolos", ep.method, ep.target)
		}
	}
	// Nol audit 7/7.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	// Origin asing cookie mutasi 403.
	req := httptest.NewRequest("POST", "/api/map/drawing-layers",
		strings.NewReader(`{"name":"a"}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s, want 403 FORBIDDEN_ORIGIN", rec.Code, code)
	}
}

func TestBatch9DrawingAPIKey(t *testing.T) {
	// read-write pemilik role user lolos (Q1), read 403 sebelum handler.
	fake, token := apiKeyStore("read-write", rolePtr("user"), nil)
	f := newDrawingFixture(t, fake)
	for _, ep := range drawingEndpoints {
		var reader io.Reader
		if ep.body != "" {
			reader = strings.NewReader(ep.body)
		}
		req := httptest.NewRequest(ep.method, ep.target, reader)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		if rec.Code != 200 && rec.Code != 201 {
			t.Errorf("api-key read-write %s %s = %d body=%s",
				ep.method, ep.target, rec.Code, rec.Body)
		}
	}
	if f.fake.createdBy != "pemilik-1" {
		t.Errorf("createdBy api-key = %q, want pemilik-1", f.fake.createdBy)
	}
	fake, token = apiKeyStore("read", rolePtr("admin"), nil)
	f = newDrawingFixture(t, fake)
	req := httptest.NewRequest("POST", "/api/map/drawing-layers",
		strings.NewReader(`{"name":"a"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s, want 403 READ_ONLY_API_KEY", rec.Code, code)
	}
}

func TestBatch9DrawingOrderAndShapes(t *testing.T) {
	f := newDrawingFixture(t, batch8GuardStore())
	// Cek-ada sebelum body: id asing + body rusak = 404 datar.
	f.fake.exists = false
	for _, ep := range []struct{ method, target, body string }{
		{"PATCH", "/api/map/drawing-layers/hilang", `{rusak`},
		{"PATCH", "/api/map/drawing-layers/hilang/opacity", `{rusak`},
		{"DELETE", "/api/map/drawing-layers/hilang", `{rusak`},
	} {
		rec := f.do(ep.method, ep.target, ep.body, "user-1")
		if rec.Code != 404 ||
			!strings.Contains(rec.Body.String(),
				`{"ok":false,"error":"Lapisan gambar tidak ditemukan"}`) {
			t.Errorf("%s %s = %d %s, want 404 datar", ep.method,
				ep.target, rec.Code, rec.Body)
		}
	}
	f.fake.exists = true
	// Body rusak POST = details root null; content-type diabaikan.
	req := httptest.NewRequest("POST", "/api/map/drawing-layers",
		strings.NewReader(`{"name":"a"}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Errorf("text/plain JSON sah = %d %s, want 201", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/map/drawing-layers", `{rusak`, "user-1")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		`"details":{"_errors":["Invalid input: expected object, received null"]}`) {
		t.Errorf("body rusak = %d %s", rec.Code, rec.Body)
	}
	// Batch kosong 200 pesan 0; reorder kosong 400.
	rec = f.do("PUT", "/api/map/drawing-layers", `{"layers":[]}`, "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"message":"0 lapisan berhasil disimpan ke PostgreSQL operasional","data":[]`) {
		t.Errorf("batch kosong = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/map/drawing-layers/reorder",
		`{"layers":[]}`, "user-1")
	if rec.Code != 400 {
		t.Errorf("reorder kosong = %d %s, want 400", rec.Code, rec.Body)
	}
	// Balapan hapus: PATCH/opacity data null, DELETE ok false pesan sama.
	f.fake.updateNil = true
	f.fake.deleteOK = false
	for _, ep := range []struct{ method, target, body string }{
		{"PATCH", "/api/map/drawing-layers/abc", `{}`},
		{"PATCH", "/api/map/drawing-layers/abc/opacity", `{"opacity":0.5}`},
	} {
		rec = f.do(ep.method, ep.target, ep.body, "user-1")
		if rec.Code != 200 ||
			!strings.Contains(rec.Body.String(), `"data":null`) {
			t.Errorf("balapan %s = %d %s, want data null", ep.target,
				rec.Code, rec.Body)
		}
	}
	rec = f.do("DELETE", "/api/map/drawing-layers/abc", "", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`{"ok":false,"success":false,"message":"Lapisan gambar berhasil dihapus"}`) {
		t.Errorf("balapan delete = %d %s", rec.Code, rec.Body)
	}
	f.fake.updateNil = false
	f.fake.deleteOK = true
	// Cap 1 MiB 413 datar.
	big := `{"name":"` + strings.Repeat("a", 1<<20) + `"}`
	rec = f.do("POST", "/api/map/drawing-layers", big, "user-1")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(),
		`{"ok":false,"error":"Body permintaan terlalu besar."}`) {
		t.Errorf("cap = %d %s, want 413 datar", rec.Code, rec.Body)
	}
	// Error store 500 generik datar, canary absen.
	f.fake.err = errors.New("db " + drawingCanary)
	rec = f.do("POST", "/api/map/drawing-layers", `{"name":"a"}`, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), drawingCanary) ||
		!strings.Contains(rec.Body.String(),
			`{"ok":false,"error":"Terjadi kesalahan. Silakan coba lagi."}`) {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	f.fake.err = nil
}

func TestBatch9DrawingAllowAndLiteral(t *testing.T) {
	f := newDrawingFixture(t, batch8GuardStore())
	cases := []struct{ method, target, allow string }{
		{"DELETE", "/api/map/drawing-layers", "GET, HEAD, POST, PUT"},
		{"OPTIONS", "/api/map/drawing-layers", "GET, HEAD, POST, PUT"},
		{"POST", "/api/map/drawing-layers/abc", "GET, HEAD, PATCH, DELETE"},
		{"PUT", "/api/map/drawing-layers/reorder", "POST, PATCH"},
		{"GET", "/api/map/drawing-layers/abc/opacity", "PATCH"},
		{"POST", "/api/map/drawing-layers/abc/opacity", "PATCH"},
	}
	for _, c := range cases {
		rec := f.do(c.method, c.target, "", "admin-1")
		if rec.Code != 405 || rec.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s = %d Allow=%q, want 405 %q", c.method,
				c.target, rec.Code, rec.Header().Get("Allow"), c.allow)
		}
	}
	// DELETE reorder jatuh handler {id} id="reorder" (exists+delete).
	f.fake.calls = nil
	rec := f.do("DELETE", "/api/map/drawing-layers/reorder", "", "user-1")
	if rec.Code != 200 {
		t.Errorf("DELETE reorder = %d %s, want 200 handler {id}", rec.Code, rec.Body)
	}
	// GET reorder jatuh GET {id} Batch 8.
	rec = f.do("GET", "/api/map/drawing-layers/reorder", "", "user-1")
	if rec.Code != 200 {
		t.Errorf("GET reorder = %d %s, want 200 GET Batch 8", rec.Code, rec.Body)
	}
}
