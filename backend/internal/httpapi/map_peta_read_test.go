package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Fixture sintetis saja; canary memastikan PII/secret tidak bocor
// ke error/log.
const mapCanary = "CANARY-PII-BATCH8"

type fakeMapReadStore struct {
	err       error
	zoomQ     store.CableZoomQuery
	custQ     store.CustomerMapQuery
	viewport  bool
	infraQ    store.MapInfraListQuery
	forceMock bool
	detailID  string
}

func okObj() *store.Obj {
	o := store.NewObj()
	o.Set("ok", true)
	return o
}

func (f *fakeMapReadStore) Cables(context.Context) (*store.Obj, error) {
	o := okObj()
	o.Set("cables", []any{})
	return o, f.err
}
func (f *fakeMapReadStore) CablesByZoom(_ context.Context, q store.CableZoomQuery) (*store.Obj, error) {
	f.zoomQ = q
	o := okObj()
	o.Set("zoom", q.Zoom)
	return o, f.err
}
func (f *fakeMapReadStore) CustomersMap(_ context.Context, q store.CustomerMapQuery, viewport bool) (*store.Obj, error) {
	f.custQ = q
	f.viewport = viewport
	return okObj(), f.err
}
func (f *fakeMapReadStore) CustomerMapDetail(_ context.Context, id string) (*store.Obj, error) {
	f.detailID = id
	if id == "hilang@uji" {
		return nil, f.err
	}
	return okObj(), f.err
}
func (f *fakeMapReadStore) CustomerLocation(_ context.Context, id string) (*store.Obj, error) {
	if id == "hilang" {
		return nil, f.err
	}
	return okObj(), f.err
}
func (f *fakeMapReadStore) MapConfig(bool) *store.Obj { return okObj() }
func (f *fakeMapReadStore) Legend() *store.Obj        { return okObj() }
func (f *fakeMapReadStore) DataSource(context.Context) *store.Obj {
	return okObj()
}
func (f *fakeMapReadStore) DrawingLayers(context.Context, bool, string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakeMapReadStore) DrawingLayer(_ context.Context, id string) (*store.Obj, error) {
	if id == "hilang" {
		return nil, f.err
	}
	return okObj(), f.err
}
func (f *fakeMapReadStore) Routes(context.Context) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakeMapReadStore) RouteTail(context.Context, string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakeMapReadStore) InfrastructureList(_ context.Context, q store.MapInfraListQuery) *store.Obj {
	f.infraQ = q
	return okObj()
}
func (f *fakeMapReadStore) InfrastructureDetail(_ context.Context, id string, forceMock bool) *store.Obj {
	f.forceMock = forceMock
	if id == "hilang" {
		return nil
	}
	dev := store.NewObj()
	dev.Set("id", "dev-1")
	dev.Set("name", "ODP Sintetis")
	dev.Set("type", "odp")
	dev.Set("latitude", -2.5)
	dev.Set("longitude", 101.2)
	// address sengaja hilang (mock): location harus tetap hilang.
	out := store.NewObj()
	out.Set("device", dev)
	return out
}
func (f *fakeMapReadStore) Hierarchy(context.Context) *store.Obj {
	return okObj()
}
func (f *fakeMapReadStore) Layers(context.Context, *string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakeMapReadStore) Markers(context.Context, string, string, string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakeMapReadStore) Network(context.Context, store.NetworkQuery) (*store.Obj, error) {
	return okObj(), f.err
}

type fakePetaReadStore struct {
	err     error
	rangeID string
}

func (f *fakePetaReadStore) Config() *store.Obj { return okObj() }
func (f *fakePetaReadStore) Data(context.Context) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakePetaReadStore) Layers(context.Context) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakePetaReadStore) CustomerDetail(context.Context, string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakePetaReadStore) CustomerTraffic(context.Context, string) (*store.Obj, error) {
	return okObj(), f.err
}
func (f *fakePetaReadStore) OltDetail(_ context.Context, _, rangeID string) (*store.Obj, error) {
	f.rangeID = rangeID
	return okObj(), f.err
}

var batch8Paths = []string{
	"/api/map/cables", "/api/map/cables/zoom", "/api/map/config",
	"/api/map/customers", "/api/map/customers/viewport",
	"/api/map/customers/titik.satu%40uji",
	"/api/map/customers/11111111-1111-4111-8111-111111111111/location",
	"/api/map/data-source", "/api/map/drawing-layers",
	"/api/map/drawing-layers/abc", "/api/map/hierarchy",
	"/api/map/infrastructure", "/api/map/infrastructure/ODP-Sintetis",
	"/api/map/infrastructure/ODP-Sintetis/location",
	"/api/map/layers", "/api/map/legend", "/api/map/markers",
	"/api/map/network", "/api/map/routes", "/api/map/routes/abc/tail",
	"/api/map/unified",
	"/api/peta/config", "/api/peta/data",
	"/api/peta/customers/abc/detail", "/api/peta/customers/abc/traffic",
	"/api/peta/devices/abc/olt", "/api/peta/layers",
}

func batch8Handler(t *testing.T, fake *fakeGuardStore,
	mapStore *fakeMapReadStore, petaStore *fakePetaReadStore) http.Handler {
	t.Helper()
	guard, _ := newTestGuard(t, fake)
	return NewHandler(Options{
		Guard:    guard,
		MapRead:  mapStore,
		PetaRead: petaStore,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func batch8GuardStore() *fakeGuardStore {
	return &fakeGuardStore{
		users: map[string]*store.GuardUser{
			"user-1":  {ID: "user-1", RawRole: rolePtr("user")},
			"kosong":  {ID: "kosong", RawRole: nil},
			"banned":  {ID: "banned", RawRole: rolePtr("user"), Banned: true},
			"admin-1": {ID: "admin-1", RawRole: rolePtr("admin")},
		},
		keys: map[string]*store.APIKeyRecord{},
	}
}

func TestBatch8PermissionMatrix27(t *testing.T) {
	if len(batch8Paths) != 27 {
		t.Fatalf("path = %d, want 27", len(batch8Paths))
	}
	handler := batch8Handler(t, batch8GuardStore(),
		&fakeMapReadStore{}, &fakePetaReadStore{})
	for _, path := range batch8Paths {
		// Anonim 401.
		rec := doRequest(handler, http.MethodGet, path, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s anonim = %d, want 401 body=%s", path, rec.Code, rec.Body)
		}
		// Role user + kosong lolos (paritas sesi-saja Q).
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec = doRequest(handler, http.MethodGet, path, map[string]string{
				"Authorization": "Bearer " + sessionJWT(uid),
				"Origin":        "https://asing.example.test",
			})
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s = %d, want 200 body=%s", path, uid, rec.Code, rec.Body)
			}
		}
		// Banned ditolak.
		rec = doRequest(handler, http.MethodGet, path, map[string]string{
			"Authorization": "Bearer " + sessionJWT("banned"),
		})
		if rec.Code == http.StatusOK {
			t.Errorf("%s banned lolos", path)
		}
		// Method lain 405 + Allow.
		rec = doRequest(handler, http.MethodPost, path, map[string]string{
			"Authorization": "Bearer " + sessionJWT("admin-1"),
			"Origin":        guardTestOrigin,
		})
		if rec.Code != http.StatusMethodNotAllowed ||
			rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s POST = %d Allow=%q, want 405 GET, HEAD",
				path, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestBatch8APIKeyReadWriteAndRevoked(t *testing.T) {
	for _, access := range []string{"read", "read-write"} {
		fake, token := apiKeyStore(access, rolePtr("user"), nil)
		handler := batch8Handler(t, fake,
			&fakeMapReadStore{}, &fakePetaReadStore{})
		for _, path := range batch8Paths {
			rec := doRequest(handler, http.MethodGet, path, map[string]string{
				"Authorization": "Bearer " + token,
			})
			if rec.Code != http.StatusOK {
				t.Errorf("%s api-key %s = %d body=%s", path, access, rec.Code, rec.Body)
			}
		}
	}
	// Key dicabut/tidak dikenal 401 INVALID_API_KEY.
	fake, _ := apiKeyStore("read", rolePtr("user"), nil)
	handler := batch8Handler(t, fake, &fakeMapReadStore{}, &fakePetaReadStore{})
	rec := doRequest(handler, http.MethodGet, "/api/map/customers",
		map[string]string{"Authorization": "Bearer noc_" + strings.Repeat("x", 40)})
	code, _ := errorCode(t, rec)
	if rec.Code != http.StatusUnauthorized || code != "INVALID_API_KEY" {
		t.Errorf("key asing = %d %s, want 401 INVALID_API_KEY", rec.Code, code)
	}
	_ = auth.HashAPIKey
}

func TestBatch8ValidationAndFallbacks(t *testing.T) {
	mapStore := &fakeMapReadStore{}
	petaStore := &fakePetaReadStore{}
	handler := batch8Handler(t, batch8GuardStore(), mapStore, petaStore)
	authH := map[string]string{
		"Authorization": "Bearer " + sessionJWT("user-1")}

	// cables zoom invalid diam-diam data penuh 200.
	rec := doRequest(handler, http.MethodGet, "/api/map/cables?zoom=0", authH)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"cables"`) {
		t.Errorf("cables?zoom=0 = %d %s, want 200 data penuh", rec.Code, rec.Body)
	}
	// cables/zoom invalid 400 details urutan schema.
	rec = doRequest(handler, http.MethodGet,
		"/api/map/cables/zoom?zoom=23&buffer=2&type=salah", authH)
	body := rec.Body.String()
	if rec.Code != 400 ||
		!strings.Contains(body, "Parameter query jalur kabel per zoom tidak valid") ||
		!strings.Contains(body, `"zoom":{"_errors":["Too big: expected number to be <=22"]}`) ||
		!strings.Contains(body, `"buffer":{"_errors":["Too big: expected number to be <=1"]}`) ||
		strings.Index(body, `"zoom"`) > strings.Index(body, `"buffer"`) ||
		strings.Index(body, `"buffer"`) > strings.Index(body, `"type"`) {
		t.Errorf("cables/zoom invalid = %d %s", rec.Code, body)
	}
	// forceMock=false tetap mock (coerce boolean).
	rec = doRequest(handler, http.MethodGet,
		"/api/map/cables/zoom?forceMock=false&includeDrop=0", authH)
	if rec.Code != 200 || !mapStore.zoomQ.ForceMock ||
		mapStore.zoomQ.IncludeDrop == nil || !*mapStore.zoomQ.IncludeDrop {
		t.Errorf("coerce boolean: %d %+v", rec.Code, mapStore.zoomQ)
	}
	// customers invalid pesan + details; parameter asing diabaikan,
	// duplikat ambil pertama.
	rec = doRequest(handler, http.MethodGet,
		"/api/map/customers?status=salah&asing=1", authH)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Parameter query penanda pelanggan peta tidak valid.") {
		t.Errorf("customers invalid = %d %s", rec.Code, rec.Body)
	}
	rec = doRequest(handler, http.MethodGet,
		"/api/map/customers/viewport?limit=5&limit=9&zoom=abc", authH)
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Parameter query viewport pelanggan peta tidak valid.") ||
		!strings.Contains(rec.Body.String(), "received NaN") {
		t.Errorf("viewport invalid = %d %s", rec.Code, rec.Body)
	}
	rec = doRequest(handler, http.MethodGet,
		"/api/map/customers?limit=5&limit=9&search=%20sintetis%20", authH)
	if rec.Code != 200 || mapStore.custQ.Limit != 5 ||
		mapStore.custQ.Search == nil || *mapStore.custQ.Search != "sintetis" {
		t.Errorf("duplikat/trim: %d %+v", rec.Code, mapStore.custQ)
	}
	// infrastructure invalid diam-diam default.
	rec = doRequest(handler, http.MethodGet,
		"/api/map/infrastructure?type=server", authH)
	if rec.Code != 200 || mapStore.infraQ.Valid {
		t.Errorf("infra invalid = %d valid=%v, want 200 default",
			rec.Code, mapStore.infraQ.Valid)
	}
	// infra detail forceMock hanya true/mode=mock persis.
	doRequest(handler, http.MethodGet,
		"/api/map/infrastructure/ODP?forceMock=false", authH)
	if mapStore.forceMock {
		t.Errorf("forceMock=false infra harus false")
	}
	doRequest(handler, http.MethodGet,
		"/api/map/infrastructure/ODP?mode=mock", authH)
	if !mapStore.forceMock {
		t.Errorf("mode=mock infra harus true")
	}
	// location address hilang tetap hilang.
	rec = doRequest(handler, http.MethodGet,
		"/api/map/infrastructure/ODP/location", authH)
	if strings.Contains(rec.Body.String(), "address") {
		t.Errorf("location address harus hilang: %s", rec.Body)
	}
	// 404 echo id domain.
	rec = doRequest(handler, http.MethodGet,
		"/api/map/customers/hilang%40uji", authH)
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Titik pelanggan 'hilang@uji'") {
		t.Errorf("detail 404 = %d %s", rec.Code, rec.Body)
	}
	rec = doRequest(handler, http.MethodGet,
		"/api/map/drawing-layers/hilang", authH)
	if rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), "Lapisan gambar tidak ditemukan") {
		t.Errorf("drawing 404 = %d %s", rec.Code, rec.Body)
	}
	// peta range invalid -> live.
	doRequest(handler, http.MethodGet, "/api/peta/devices/abc/olt?range=salah", authH)
	if petaStore.rangeID != "live" {
		t.Errorf("range invalid = %q, want live", petaStore.rangeID)
	}
	doRequest(handler, http.MethodGet, "/api/peta/devices/abc/olt?range=7d", authH)
	if petaStore.rangeID != "7d" {
		t.Errorf("range 7d = %q", petaStore.rangeID)
	}
}

func TestBatch8ErrorShapesNoCanary(t *testing.T) {
	mapStore := &fakeMapReadStore{err: errors.New(mapCanary)}
	petaStore := &fakePetaReadStore{err: errors.New(mapCanary)}
	handler := batch8Handler(t, batch8GuardStore(), mapStore, petaStore)
	authH := map[string]string{
		"Authorization": "Bearer " + sessionJWT("user-1")}
	cases := []struct{ path, want string }{
		{"/api/map/cables", `{"error":"Terjadi kesalahan. Silakan coba lagi."}`},
		{"/api/map/customers", `{"ok":false,"error":"Terjadi kesalahan. Silakan coba lagi."}`},
		{"/api/map/layers", `"code":"INTERNAL_ERROR"`},
		{"/api/map/markers", `"code":"INTERNAL_ERROR"`},
		{"/api/map/network", `"code":"INTERNAL_ERROR"`},
		{"/api/peta/data", `"code":"INTERNAL_ERROR"`},
		{"/api/peta/layers", `"code":"INTERNAL_ERROR"`},
	}
	for _, tc := range cases {
		rec := doRequest(handler, http.MethodGet, tc.path, authH)
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), tc.want) ||
			strings.Contains(rec.Body.String(), mapCanary) {
			t.Errorf("%s = %d %s, want 500 %s tanpa canary",
				tc.path, rec.Code, rec.Body, tc.want)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s Cache-Control = %q", tc.path,
				rec.Header().Get("Cache-Control"))
		}
	}
	// PetaError terklasifikasi diteruskan persis.
	petaStore.err = &store.PetaError{Status: 502, Code: "UPSTREAM_ERROR",
		Message: "Gagal memuat data peta dari database NOC."}
	rec := doRequest(handler, http.MethodGet, "/api/peta/data", authH)
	if rec.Code != 502 ||
		!strings.Contains(rec.Body.String(), `"code":"UPSTREAM_ERROR"`) {
		t.Errorf("peta upstream = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch8LogPathRedaction(t *testing.T) {
	cases := map[string]string{
		"/api/map/customers/titik.satu@uji":    "/api/map/customers/{id}",
		"/api/map/customers/viewport":          "/api/map/customers/viewport",
		"/api/map/customers/abc/location":      "/api/map/customers/{id}/location",
		"/api/map/customers/abc/asing/ekor":    "/api/map/customers/{id}",
		"/api/map/infrastructure/ODP Nama":     "/api/map/infrastructure/{id}",
		"/api/map/infrastructure/ODP/location": "/api/map/infrastructure/{id}/location",
		"/api/map/drawing-layers/abc":          "/api/map/drawing-layers/{id}",
		"/api/map/routes/abc/tail":             "/api/map/routes/{id}/tail",
		"/api/peta/customers/abc/detail":       "/api/peta/customers/{id}/detail",
		"/api/peta/customers/abc/traffic":      "/api/peta/customers/{id}/traffic",
		"/api/peta/devices/abc/olt":            "/api/peta/devices/{id}/olt",
		"/api/map/customers":                   "/api/map/customers",
		"/api/customers/titik.satu@uji":        "/api/customers/{id}",
		"/api/customers/geocoded":              "/api/customers/geocoded",
	}
	for in, want := range cases {
		if got := logPath(in); got != want {
			t.Errorf("logPath(%q) = %q, want %q", in, got, want)
		}
	}
}
