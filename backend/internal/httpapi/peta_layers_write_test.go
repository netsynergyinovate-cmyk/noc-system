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

const petaLayerID = "550e8400-e29b-41d4-a716-446655440000"

type fakePetaWriteStore struct {
	err       error
	lastInput store.PetaLayerInput
	calls     []string
}

func petaRowObj() *store.Obj {
	o := store.NewObj()
	o.Set("id", petaLayerID)
	o.Set("name", "Lapisan Sintetis")
	o.Set("layerOrder", 0)
	o.Set("opacity", 1)
	o.Set("visible", true)
	o.Set("shapes", []any{})
	o.Set("createdAt", "2026-12-17T00:00:00.000Z")
	o.Set("updatedAt", "2026-12-17T00:00:00.000Z")
	o.Set("undoId", "650e8400-e29b-41d4-a716-446655440000")
	return o
}

func (f *fakePetaWriteStore) CreatePetaLayer(_ context.Context,
	in store.PetaLayerInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "create")
	f.lastInput = in
	return petaRowObj(), f.err
}
func (f *fakePetaWriteStore) UpdatePetaLayer(_ context.Context,
	_ string, in store.PetaLayerInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "update")
	f.lastInput = in
	return petaRowObj(), f.err
}
func (f *fakePetaWriteStore) DeletePetaLayer(_ context.Context,
	_ string, _ time.Time) (string, error) {
	f.calls = append(f.calls, "delete")
	return "650e8400-e29b-41d4-a716-446655440000", f.err
}

type petaFixture struct {
	handler  http.Handler
	fake     *fakePetaWriteStore
	recorder *fakeRecorder
}

func newPetaFixture(t *testing.T, guardStore *fakeGuardStore) *petaFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakePetaWriteStore{}
	handler := NewHandler(Options{
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:           guard,
		PetaRead:        &fakePetaReadStore{},
		PetaLayersWrite: fake,
		Now:             func() time.Time { return guardTestNow },
	})
	return &petaFixture{handler, fake, recorder}
}

func (f *petaFixture) do(method, target, body, user, contentType string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+sessionJWT(user))
		req.Header.Set("Origin", guardTestOrigin)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var petaEndpoints = []struct{ method, target, body string }{
	{"POST", "/api/peta/layers", `{"name":"a","shapes":[]}`},
	{"PUT", "/api/peta/layers/" + petaLayerID, `{"name":"b"}`},
	{"DELETE", "/api/peta/layers/" + petaLayerID, ""},
}

func TestBatch9PetaPermissionMatrix(t *testing.T) {
	f := newPetaFixture(t, batch8GuardStore())
	for _, ep := range petaEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, "",
			"application/json"); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		for _, uid := range []string{"user-1", "kosong"} {
			rec := f.do(ep.method, ep.target, ep.body, uid,
				"application/json")
			code, _ := errorCode(t, rec)
			if rec.Code != 403 || code != "FORBIDDEN" {
				t.Errorf("%s %s %s = %d %s, want 403 FORBIDDEN", uid,
					ep.method, ep.target, rec.Code, code)
			}
		}
		rec := f.do(ep.method, ep.target, ep.body, "admin-1",
			"application/json")
		if rec.Code != 200 && rec.Code != 201 {
			t.Errorf("admin %s %s = %d %s", ep.method, ep.target,
				rec.Code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), `"undoId"`) {
			t.Errorf("admin %s %s tanpa undoId: %s", ep.method,
				ep.target, rec.Body)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	// api-key read-write pemilik user 403, pemilik admin lolos,
	// read 403 READ_ONLY sebelum permission.
	fake, token := apiKeyStore("read-write", rolePtr("user"), nil)
	f = newPetaFixture(t, fake)
	req := httptest.NewRequest("POST", "/api/peta/layers",
		strings.NewReader(`{"name":"a","shapes":[]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" {
		t.Errorf("api-key user = %d %s, want 403 FORBIDDEN", rec.Code, code)
	}
	fake, token = apiKeyStore("read", rolePtr("admin"), nil)
	f = newPetaFixture(t, fake)
	req = httptest.NewRequest("POST", "/api/peta/layers",
		strings.NewReader(`{"name":"a","shapes":[]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s, want 403 READ_ONLY_API_KEY", rec.Code, code)
	}
}

func TestBatch9PetaOrderAndValidation(t *testing.T) {
	f := newPetaFixture(t, batch8GuardStore())
	// UUID rusak sebelum content-type: 422 UUID bukan 415.
	rec := f.do("PUT", "/api/peta/layers/reorder", `{}`, "admin-1",
		"text/plain")
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		`"details":[{"field":"","message":"ID layer tidak valid"}]`) {
		t.Errorf("uuid sebelum 415 = %d %s", rec.Code, rec.Body)
	}
	// 415 lalu 400 readJson.
	rec = f.do("POST", "/api/peta/layers", `{}`, "admin-1", "text/plain")
	if rec.Code != 415 || !strings.Contains(rec.Body.String(),
		`"code":"UNSUPPORTED_MEDIA_TYPE","message":"Send an application/json body."`) {
		t.Errorf("415 = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("POST", "/api/peta/layers", `{rusak`, "admin-1",
		"application/json; charset=utf-8")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		`"code":"INVALID_JSON","message":"Send valid JSON."`) {
		t.Errorf("400 = %d %s", rec.Code, rec.Body)
	}
	// 422 path-join bersarang + urutan skema.
	rec = f.do("POST", "/api/peta/layers", `{"name":"   ","shapes":[
		{"id":"","type":"oval","coordinates":[[91,-181,5]],
		 "properties":{"radiusM":-1}}]}`, "admin-1", "application/json")
	body := rec.Body.String()
	if rec.Code != 422 {
		t.Fatalf("422 = %d %s", rec.Code, body)
	}
	for _, want := range []string{
		`{"field":"name","message":"Nama layer wajib diisi"}`,
		`{"field":"shapes.0.id","message":"Too small: expected string to have >=1 characters"}`,
		`{"field":"shapes.0.type","message":"Invalid option: expected one of \"rect\"|\"circle\"|\"arrow\"|\"label\""}`,
		`{"field":"shapes.0.coordinates.0","message":"Too big: expected array to have <=2 items"}`,
		`{"field":"shapes.0.coordinates.0.0","message":"Too big: expected number to be <=90"}`,
		`{"field":"shapes.0.coordinates.0.1","message":"Too small: expected number to be >=-180"}`,
		`{"field":"shapes.0.properties.radiusM","message":"Too small: expected number to be >=0"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("details hilang %s dalam %s", want, body)
		}
	}
	// Refine {} dan hanya field asing.
	for _, b := range []string{`{}`, `{"asing":1}`} {
		rec = f.do("PUT", "/api/peta/layers/"+petaLayerID, b,
			"admin-1", "application/json")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(),
			`{"field":"","message":"Tidak ada field untuk diubah"}`) {
			t.Errorf("refine %s = %d %s", b, rec.Code, rec.Body)
		}
	}
	// Cap 1 MiB 413 bersarang.
	big := `{"name":"` + strings.Repeat("a", 1<<20) + `","shapes":[]}`
	rec = f.do("POST", "/api/peta/layers", big, "admin-1",
		"application/json")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(),
		`"code":"PAYLOAD_TOO_LARGE"`) {
		t.Errorf("cap = %d %s, want 413 bersarang", rec.Code, rec.Body)
	}
	// Tak ketemu 404 bersarang; error lain 500 generik canary absen.
	f.fake.err = store.ErrPetaLayerNotFound
	rec = f.do("PUT", "/api/peta/layers/"+petaLayerID, `{"name":"b"}`,
		"admin-1", "application/json")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(),
		`"code":"NOT_FOUND","message":"Layer tidak ditemukan."`) {
		t.Errorf("404 = %d %s", rec.Code, rec.Body)
	}
	f.fake.err = errors.New("db " + drawingCanary)
	rec = f.do("POST", "/api/peta/layers", `{"name":"a","shapes":[]}`,
		"admin-1", "application/json")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), drawingCanary) ||
		!strings.Contains(rec.Body.String(), `"code":"INTERNAL_ERROR"`) {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	f.fake.err = nil
	// Allow: layers gabungan, {id} PUT/DELETE (GET 405 legacy).
	rec = f.do("DELETE", "/api/peta/layers", "", "admin-1", "")
	if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD, POST" {
		t.Errorf("DELETE layers = %d Allow=%q", rec.Code,
			rec.Header().Get("Allow"))
	}
	rec = f.do("GET", "/api/peta/layers/"+petaLayerID, "", "admin-1", "")
	if rec.Code != 405 || rec.Header().Get("Allow") != "PUT, DELETE" {
		t.Errorf("GET layers/{id} = %d Allow=%q, want 405 PUT, DELETE",
			rec.Code, rec.Header().Get("Allow"))
	}
}
