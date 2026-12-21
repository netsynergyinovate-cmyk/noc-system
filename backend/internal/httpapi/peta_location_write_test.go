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

type fakePetaLocationStore struct {
	err      error
	lastID   string
	lastOdp  *string
	lastPort *int
	calls    []string
}

func (f *fakePetaLocationStore) UpdatePetaCustomerLocation(_ context.Context,
	id string, _, _ float64, odpID *string, _ time.Time) (string, error) {
	f.calls = append(f.calls, "location")
	f.lastID, f.lastOdp = id, odpID
	return "650e8400-e29b-41d4-a716-446655440000", f.err
}

func (f *fakePetaLocationStore) SetPetaCustomerPort(_ context.Context,
	id string, port *int, _ time.Time) (string, error) {
	f.calls = append(f.calls, "port")
	f.lastID, f.lastPort = id, port
	return "650e8400-e29b-41d4-a716-446655440000", f.err
}

type petaLocationFixture struct {
	handler  http.Handler
	fake     *fakePetaLocationStore
	recorder *fakeRecorder
}

func newPetaLocationFixture(t *testing.T, guardStore *fakeGuardStore) *petaLocationFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakePetaLocationStore{}
	handler := NewHandler(Options{
		Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:             guard,
		PetaLocationWrite: fake,
		Now:               func() time.Time { return guardTestNow },
	})
	return &petaLocationFixture{handler, fake, recorder}
}

func (f *petaLocationFixture) do(method, target, body, user, contentType string) *httptest.ResponseRecorder {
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

var petaLocationEndpoints = []struct{ method, target, body string }{
	{"PUT", "/api/peta/customers/pelanggan-sintetis/location",
		`{"latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/peta/customers/pelanggan-sintetis/port", `{"port":3}`},
}

func TestBatch10PetaLocationPermissionMatrix(t *testing.T) {
	f := newPetaLocationFixture(t, batch8GuardStore())
	for _, ep := range petaLocationEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, "",
			"application/json"); rec.Code != 401 {
			t.Errorf("anon %s = %d, want 401", ep.target, rec.Code)
		}
		for _, uid := range []string{"user-1", "kosong"} {
			rec := f.do(ep.method, ep.target, ep.body, uid,
				"application/json")
			code, _ := errorCode(t, rec)
			if rec.Code != 403 || code != "FORBIDDEN" {
				t.Errorf("%s %s = %d %s, want 403 FORBIDDEN", uid,
					ep.target, rec.Code, code)
			}
		}
		rec := f.do(ep.method, ep.target, ep.body, "admin-1",
			"application/json")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(),
			`"success":true`) || !strings.Contains(rec.Body.String(),
			`"undoId"`) {
			t.Errorf("admin %s = %d %s", ep.target, rec.Code, rec.Body)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	// api-key read-write pemilik user 403 permission, read 403
	// READ_ONLY sebelum permission.
	fake, token := apiKeyStore("read-write", rolePtr("user"), nil)
	f = newPetaLocationFixture(t, fake)
	req := httptest.NewRequest("PUT", petaLocationEndpoints[0].target,
		strings.NewReader(petaLocationEndpoints[0].body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("api-key rw user = %d %s", rec.Code, rec.Body)
	}
	fake, token = apiKeyStore("read", rolePtr("admin"), nil)
	f = newPetaLocationFixture(t, fake)
	req = httptest.NewRequest("PUT", petaLocationEndpoints[1].target,
		strings.NewReader(petaLocationEndpoints[1].body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s", rec.Code, code)
	}
}

func TestBatch10PetaLocationValidation(t *testing.T) {
	f := newPetaLocationFixture(t, batch8GuardStore())
	loc := "/api/peta/customers/pelanggan-sintetis/location"
	port := "/api/peta/customers/pelanggan-sintetis/port"
	// 415 sebelum validasi, 400 JSON rusak.
	rec := f.do("PUT", loc, `{"latitude":1,"longitude":2}`, "admin-1",
		"text/plain")
	code, _ := errorCode(t, rec)
	if rec.Code != 415 || code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("415 = %d %s", rec.Code, code)
	}
	rec = f.do("PUT", loc, `bukan-json`, "admin-1", "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 400 || code != "INVALID_JSON" {
		t.Errorf("400 = %d %s", rec.Code, code)
	}
	cases := []struct{ target, body, want string }{
		{loc, `null`, "Invalid input: expected object, received null"},
		{loc, `{}`, "Invalid input: expected number, received undefined"},
		{loc, `{"latitude":-91,"longitude":181,"odpId":""}`,
			"Too small: expected number to be >=-90"},
		{loc, `{"latitude":-91,"longitude":181,"odpId":""}`,
			"Longitude harus di antara -180 dan 180"},
		{loc, `{"latitude":91,"longitude":-181}`,
			"Latitude harus di antara -90 dan 90"},
		{loc, `{"latitude":91,"longitude":-181}`,
			"Too small: expected number to be >=-180"},
		{loc, `{"latitude":"1","longitude":null,"odpId":null}`,
			"Invalid input: expected string, received null"},
		{port, `{}`, "Invalid input: expected number, received undefined"},
		{port, `{"port":0}`, "Nomor port mulai dari 1"},
		{port, `{"port":513}`, "Too big: expected number to be <=512"},
		{port, `{"port":1.5}`, "Invalid input: expected int, received number"},
		{port, `{"port":"2"}`, "Invalid input: expected number, received string"},
	}
	for _, c := range cases {
		rec = f.do("PUT", c.target, c.body, "admin-1", "application/json")
		if rec.Code != 422 || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("validasi %s %s = %d %s, want %q", c.target, c.body,
				rec.Code, rec.Body, c.want)
		}
	}
	// odpId tanpa trim diteruskan apa adanya; port null = lepas.
	rec = f.do("PUT", loc,
		`{"latitude":1,"longitude":2,"odpId":" odp-sintetis "}`,
		"admin-1", "application/json")
	if rec.Code != 200 || f.fake.lastOdp == nil ||
		*f.fake.lastOdp != " odp-sintetis " {
		t.Errorf("odpId = %d %s last=%v", rec.Code, rec.Body, f.fake.lastOdp)
	}
	rec = f.do("PUT", port, `{"port":null}`, "admin-1", "application/json")
	if rec.Code != 200 || f.fake.lastPort != nil {
		t.Errorf("port null = %d %s", rec.Code, rec.Body)
	}
	// Cap 413 bersarang.
	big := `{"latitude":1,"longitude":2,"x":"` + strings.Repeat("a", 17<<10) + `"}`
	rec = f.do("PUT", loc, big, "admin-1", "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap = %d %s", rec.Code, code)
	}
	// Error terklasifikasi persis; error lain generik tanpa canary.
	f.fake.err = &store.PetaError{Status: 409, Code: "CONFLICT",
		Message: "Port 3 sudah dipakai Sintetis. Lepas dulu port itu."}
	rec = f.do("PUT", port, `{"port":3}`, "admin-1", "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 409 || code != "CONFLICT" ||
		!strings.Contains(rec.Body.String(), "sudah dipakai") {
		t.Errorf("409 = %d %s %s", rec.Code, code, rec.Body)
	}
	f.fake.err = errors.New("canary-db-rahasia")
	rec = f.do("PUT", loc, `{"latitude":1,"longitude":2}`, "admin-1",
		"application/json")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	// Allow PUT saja.
	for _, target := range []string{loc, port} {
		rec = f.do("GET", target, "", "admin-1", "")
		if rec.Code != 405 || rec.Header().Get("Allow") != "PUT" {
			t.Errorf("GET %s = %d Allow=%q", target, rec.Code,
				rec.Header().Get("Allow"))
		}
	}
}
