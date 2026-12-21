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

type fakeMapLocationStore struct {
	err        error
	notFound   bool
	lastActor  string
	lastID     string
	lastLat    float64
	lastLng    float64
	lastReasgn store.HierarchyReassignInput
	calls      []string
}

func (f *fakeMapLocationStore) UpdateCustomerLocation(_ context.Context,
	rawID string, latitude, longitude float64, actorID string,
	_ time.Time) (*store.UpdatedCustomerLocation, error) {
	f.calls = append(f.calls, "location")
	f.lastID, f.lastLat, f.lastLng, f.lastActor = rawID, latitude, longitude, actorID
	if f.err != nil {
		return nil, f.err
	}
	if f.notFound {
		return nil, nil
	}
	return &store.UpdatedCustomerLocation{
		ID:            "550e8400-e29b-41d4-a716-446655440000",
		Name:          "Pelanggan Sintetis",
		PPPoEUsername: "sintetis01",
		Latitude:      latitude,
		Longitude:     longitude,
		LastUpdatedAt: guardTestNow,
	}, nil
}

func (f *fakeMapLocationStore) ReassignHierarchyParent(_ context.Context,
	in store.HierarchyReassignInput, _ time.Time) error {
	f.calls = append(f.calls, "reassign")
	f.lastReasgn = in
	return f.err
}

type mapLocationFixture struct {
	handler  http.Handler
	fake     *fakeMapLocationStore
	recorder *fakeRecorder
}

func newMapLocationFixture(t *testing.T, guardStore *fakeGuardStore,
	withRead bool) *mapLocationFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeMapLocationStore{}
	opts := Options{
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:            guard,
		MapLocationWrite: fake,
		Now:              func() time.Time { return guardTestNow },
	}
	if withRead {
		opts.MapRead = &fakeMapReadStore{}
	}
	return &mapLocationFixture{NewHandler(opts), fake, recorder}
}

func (f *mapLocationFixture) do(method, target, body, user string) *httptest.ResponseRecorder {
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

var mapLocationEndpoints = []struct{ method, target, body string }{
	{"PATCH", "/api/map/customers/sintetis01/location", `{"latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/map/customers/sintetis01/location", `{"lat":"-2.5","lng":"101.2"}`},
	{"POST", "/api/map/customers/sintetis01/location", `{"latitude":0,"longitude":0}`},
	{"POST", "/api/map/hierarchy/reassign", `{"nodeId":"n1","nodeType":"odp","tier":3,"newParentId":"p1","newParentName":"ODC Sintetis"}`},
}

func TestBatch10MapLocationPermissionMatrix(t *testing.T) {
	f := newMapLocationFixture(t, batch8GuardStore(), true)
	for _, ep := range mapLocationEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, ""); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		// Paritas Q1: role user/kosong/admin lolos sesi-saja.
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec := f.do(ep.method, ep.target, ep.body, uid)
			if rec.Code != 200 {
				t.Errorf("%s %s %s = %d body=%s", uid, ep.method,
					ep.target, rec.Code, rec.Body)
			}
		}
		if rec := f.do(ep.method, ep.target, ep.body, "banned"); rec.Code == 200 {
			t.Errorf("banned %s %s lolos", ep.method, ep.target)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit middleware entries = %d, want 0", len(f.recorder.entries))
	}
	// Origin asing cookie mutasi 403.
	req := httptest.NewRequest("POST", "/api/map/hierarchy/reassign",
		strings.NewReader(mapLocationEndpoints[3].body))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s", rec.Code, code)
	}
	// api-key read-write pemilik user lolos, read 403 READ_ONLY.
	fake, token := apiKeyStore("read-write", rolePtr("user"), nil)
	f = newMapLocationFixture(t, fake, true)
	for _, ep := range mapLocationEndpoints {
		req := httptest.NewRequest(ep.method, ep.target,
			strings.NewReader(ep.body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("api-key rw %s %s = %d %s", ep.method, ep.target,
				rec.Code, rec.Body)
		}
	}
	fake, token = apiKeyStore("read", rolePtr("admin"), nil)
	f = newMapLocationFixture(t, fake, true)
	req = httptest.NewRequest("PATCH",
		"/api/map/customers/sintetis01/location",
		strings.NewReader(`{"latitude":0,"longitude":0}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ = errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s", rec.Code, code)
	}
}

func TestBatch10MapLocationSemantics(t *testing.T) {
	f := newMapLocationFixture(t, batch8GuardStore(), true)
	// Sukses persis bungkus/pesan; actor diteruskan ke audit store.
	rec := f.do("PATCH", "/api/map/customers/sintetis01/location",
		`{"latitude":"-2.5786","longitude":101.2185,"asing":1}`, "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"success":true`) || !strings.Contains(rec.Body.String(),
		"Koreksi posisi koordinat pelanggan 'Pelanggan Sintetis' berhasil disimpan.") {
		t.Errorf("sukses = %d %s", rec.Code, rec.Body)
	}
	if f.fake.lastActor != "user-1" || f.fake.lastLat != -2.5786 {
		t.Errorf("actor/lat = %q %v", f.fake.lastActor, f.fake.lastLat)
	}
	// Content-type diabaikan persis legacy.
	req := httptest.NewRequest("PATCH",
		"/api/map/customers/sintetis01/location",
		strings.NewReader(`{"latitude":1,"longitude":2}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("text/plain = %d %s", rec.Code, rec.Body)
	}
	// Validasi 400 datar pesan Batch 10 + details format.
	for _, body := range []string{
		`{}`, `null`, `bukan-json`, `{"latitude":-91,"longitude":181}`,
		`{"latitude":" ","longitude":null}`,
	} {
		rec = f.do("PATCH", "/api/map/customers/sintetis01/location",
			body, "user-1")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(),
			"Format koordinat lokasi pelanggan tidak valid.") ||
			!strings.Contains(rec.Body.String(), `"details"`) {
			t.Errorf("validasi %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	// Tak ketemu 404 pesan legacy; balapan 500 pesan legacy;
	// error DB generik tanpa bocor canary.
	f.fake.notFound = true
	rec = f.do("PATCH", "/api/map/customers/asing01/location",
		`{"latitude":1,"longitude":2}`, "user-1")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(),
		"Pelanggan dengan ID 'asing01' tidak ditemukan di database.") {
		t.Errorf("404 = %d %s", rec.Code, rec.Body)
	}
	f.fake.notFound = false
	f.fake.err = store.ErrLocationUpdateNoRows
	rec = f.do("PATCH", "/api/map/customers/asing01/location",
		`{"latitude":1,"longitude":2}`, "user-1")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(),
		"Gagal memperbarui posisi koordinat pelanggan 'asing01'.") {
		t.Errorf("balapan = %d %s", rec.Code, rec.Body)
	}
	f.fake.err = errors.New("canary-db-rahasia")
	rec = f.do("PATCH", "/api/map/customers/asing01/location",
		`{"latitude":1,"longitude":2}`, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("500 generik = %d %s", rec.Code, rec.Body)
	}
	f.fake.err = nil
	// Cap 413 datar.
	big := `{"latitude":1,"longitude":2,"x":"` + strings.Repeat("a", 17<<10) + `"}`
	rec = f.do("PATCH", "/api/map/customers/sintetis01/location", big, "user-1")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Errorf("cap = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch10HierarchyValidation(t *testing.T) {
	f := newMapLocationFixture(t, batch8GuardStore(), true)
	// Trim + tier string coerce; pesan sukses nilai trim.
	rec := f.do("POST", "/api/map/hierarchy/reassign",
		`{"nodeId":" n1 ","nodeType":"customer","tier":"4","newParentId":" p1 ","newParentName":" ODP Sintetis ","asing":1}`,
		"user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		"Simpul n1 berhasil dipindahkan ke induk 'ODP Sintetis'.") {
		t.Errorf("sukses = %d %s", rec.Code, rec.Body)
	}
	if f.fake.lastReasgn.Tier != 4 || f.fake.lastReasgn.NodeID != "n1" {
		t.Errorf("input = %+v", f.fake.lastReasgn)
	}
	cases := []struct{ body, want string }{
		{`null`, "Invalid input: expected object, received null"},
		{`{}`, "ID simpul anak wajib diisi."},
		{`{}`, "Invalid input: expected number, received NaN"},
		{`{"nodeId":" ","nodeType":"x","tier":"abc","newParentId":1,"newParentName":null}`,
			"ID simpul anak tidak boleh kosong."},
		{`{"nodeId":" ","nodeType":"x","tier":"abc","newParentId":1,"newParentName":null}`,
			"Tipe simpul harus salah satu dari: customer, odp, odc."},
		{`{"nodeId":"a","nodeType":"odp","tier":1,"newParentId":"b","newParentName":"c"}`,
			"Hanya simpul tingkat 2, 3, dan 4 yang memiliki induk."},
		{`{"nodeId":"a","nodeType":"odp","tier":true,"newParentId":"b","newParentName":"c"}`,
			"Hanya simpul tingkat 2, 3, dan 4 yang memiliki induk."},
		{`{"nodeId":"a","nodeType":"odp","tier":5,"newParentId":"b","newParentName":"c"}`,
			"Too big: expected number to be <=4"},
		{`{"nodeId":"a","nodeType":"odp","tier":2.5,"newParentId":"b","newParentName":"c"}`,
			"Invalid input: expected int, received number"},
	}
	for _, c := range cases {
		rec = f.do("POST", "/api/map/hierarchy/reassign", c.body, "user-1")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(),
			"Data pemindahan induk tidak valid.") ||
			!strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("validasi %s = %d %s, want %q", c.body, rec.Code,
				rec.Body, c.want)
		}
	}
	// Error store generik datar.
	f.fake.err = errors.New("canary-db-rahasia")
	rec = f.do("POST", "/api/map/hierarchy/reassign",
		mapLocationEndpoints[3].body, "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch10MapLocationAllow(t *testing.T) {
	// Baca+tulis: Allow gabungan.
	f := newMapLocationFixture(t, batch8GuardStore(), true)
	for _, c := range []struct{ method, target, allow string }{
		{"DELETE", "/api/map/customers/x/location", "GET, HEAD, PATCH, PUT, POST"},
		{"DELETE", "/api/map/hierarchy", "GET, HEAD, POST"},
		{"GET", "/api/map/hierarchy/reassign", "POST"},
	} {
		rec := f.do(c.method, c.target, "", "admin-1")
		if rec.Code != 405 || rec.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s = %d Allow=%q, want %q", c.method, c.target,
				rec.Code, rec.Header().Get("Allow"), c.allow)
		}
	}
	// Tulis saja: Allow tanpa GET.
	f = newMapLocationFixture(t, batch8GuardStore(), false)
	for _, c := range []struct{ method, target, allow string }{
		{"GET", "/api/map/customers/x/location", "PATCH, PUT, POST"},
		{"GET", "/api/map/hierarchy/reassign", "POST"},
	} {
		rec := f.do(c.method, c.target, "", "admin-1")
		if rec.Code != 405 || rec.Header().Get("Allow") != c.allow {
			t.Errorf("write-only %s %s = %d Allow=%q, want %q",
				c.method, c.target, rec.Code,
				rec.Header().Get("Allow"), c.allow)
		}
	}
}
