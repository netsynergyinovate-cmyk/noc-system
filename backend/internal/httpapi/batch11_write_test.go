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

// --- fake map infrastructure ---

type fakeMapInfraStore struct {
	err       error
	calls     []string
	lastID    string
	lastActor string
	parent    *string
	parentSet bool
}

func (f *fakeMapInfraStore) CreateInfrastructure(_ context.Context,
	actor string, in store.CreateInfraInput) (*store.InfraPoint, error) {
	f.calls = append(f.calls, "create")
	f.lastActor = actor
	return &store.InfraPoint{ID: "odp-sintetis", Name: in.Name,
		Type: in.Type, Status: "active", Latitude: in.Latitude,
		Longitude: in.Longitude}, f.err
}

func (f *fakeMapInfraStore) MoveInfrastructure(_ context.Context,
	actor, id string, in store.MoveInfraInput) (*store.MoveInfraResult, error) {
	f.calls = append(f.calls, "move")
	f.lastActor, f.lastID = actor, id
	return &store.MoveInfraResult{ID: id, Latitude: in.Latitude,
		Longitude: in.Longitude, UpdatedAt: guardTestNow}, f.err
}

func (f *fakeMapInfraStore) DeleteInfrastructure(_ context.Context,
	actor, id string) (*store.DeleteInfraResult, error) {
	f.calls = append(f.calls, "delete")
	f.lastActor, f.lastID = actor, id
	name, typ := "ODP Sintetis", "odp"
	return &store.DeleteInfraResult{ID: id, Name: &name, Type: &typ,
		DeletedAt: guardTestNow}, f.err
}

func (f *fakeMapInfraStore) UpdateInfrastructureParent(
	_ context.Context, id string, parentID *string) error {
	f.calls = append(f.calls, "parent")
	f.lastID, f.parent, f.parentSet = id, parentID, true
	return f.err
}

// --- fake peta devices ---

type fakePetaDevicesStore struct {
	err   error
	calls []string
	last  store.CreatePetaDeviceInput
}

func (f *fakePetaDevicesStore) undo(kind string) (string, error) {
	f.calls = append(f.calls, kind)
	return "650e8400-e29b-41d4-a716-446655440000", f.err
}

func (f *fakePetaDevicesStore) CreatePetaDevice(_ context.Context,
	in store.CreatePetaDeviceInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "create")
	f.last = in
	device := store.NewObj()
	device.Set("id", "650e8400-e29b-41d4-a716-446655440001")
	device.Set("name", in.Name)
	device.Set("type", in.Type)
	out := store.NewObj()
	out.Set("device", device)
	out.Set("segment", nil)
	out.Set("undoId", "650e8400-e29b-41d4-a716-446655440000")
	return out, f.err
}

func (f *fakePetaDevicesStore) UpdatePetaDeviceNotes(context.Context,
	string, string, time.Time) (string, error) {
	return f.undo("notes")
}
func (f *fakePetaDevicesStore) SetPetaDeviceType(context.Context,
	string, string, time.Time) (string, error) {
	return f.undo("type")
}
func (f *fakePetaDevicesStore) SetPetaSplitterTap(context.Context,
	string, *int, time.Time) (string, error) {
	return f.undo("splitterTap")
}
func (f *fakePetaDevicesStore) SetPetaCentralOlt(context.Context,
	string, *string, time.Time) (string, error) {
	return f.undo("centralOltId")
}
func (f *fakePetaDevicesStore) SetPetaSplitterRatio(context.Context,
	string, *int, time.Time) (string, error) {
	return f.undo("splitterRatio")
}
func (f *fakePetaDevicesStore) DeletePetaDevice(context.Context,
	string, time.Time) (string, error) {
	return f.undo("delete")
}
func (f *fakePetaDevicesStore) UpdatePetaDeviceLocation(context.Context,
	string, float64, float64, time.Time) (string, error) {
	return f.undo("location")
}
func (f *fakePetaDevicesStore) UpdatePetaDeviceParent(context.Context,
	string, *string, time.Time) (string, error) {
	return f.undo("parent")
}
func (f *fakePetaDevicesStore) SetPetaDevicePort(context.Context,
	string, *int, *string, time.Time) (string, error) {
	return f.undo("port")
}

type batch11Fixture struct {
	handler  http.Handler
	mapFake  *fakeMapInfraStore
	petaFake *fakePetaDevicesStore
	recorder *fakeRecorder
}

func newBatch11Fixture(t *testing.T, guardStore *fakeGuardStore,
	withMapRead bool) *batch11Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	f := &batch11Fixture{mapFake: &fakeMapInfraStore{},
		petaFake: &fakePetaDevicesStore{}, recorder: recorder}
	opts := Options{
		Logger:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:                  guard,
		MapInfrastructureWrite: f.mapFake,
		PetaDevicesWrite:       f.petaFake,
		Now:                    func() time.Time { return guardTestNow },
	}
	if withMapRead {
		opts.MapRead = &fakeMapReadStore{}
	}
	f.handler = NewHandler(opts)
	return f
}

func (f *batch11Fixture) do(method, target, body, user,
	contentType string) *httptest.ResponseRecorder {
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

var batch11MapEndpoints = []struct{ method, target, body string }{
	{"POST", "/api/map/infrastructure",
		`{"name":"ODP Sintetis","type":"odp","latitude":-2.5,"longitude":101.2}`},
	{"PATCH", "/api/map/infrastructure",
		`{"id":"odp-1","latitude":-2.5,"longitude":101.2}`},
	{"DELETE", "/api/map/infrastructure?id=odp-1", ""},
	{"PATCH", "/api/map/infrastructure/odp-1",
		`{"lat":"-2.5","lng":"101.2"}`},
	{"PUT", "/api/map/infrastructure/odp-1",
		`{"latitude":-2.5,"longitude":101.2}`},
	{"DELETE", "/api/map/infrastructure/odp-1", ""},
	{"PATCH", "/api/map/infrastructure/odp-1/location",
		`{"latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/map/infrastructure/odp-1/location",
		`{"latitude":-2.5,"longitude":101.2}`},
	{"POST", "/api/map/infrastructure/odp-1/location",
		`{"latitude":-2.5,"longitude":101.2}`},
	{"PATCH", "/api/map/infrastructure/odp-1/parent",
		`{"parentId":"odc-1"}`},
}

func TestBatch11MapInfrastructureSessionMatrix(t *testing.T) {
	f := newBatch11Fixture(t, batch8GuardStore(), false)
	for _, ep := range batch11MapEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, "",
			"application/json"); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method,
				ep.target, rec.Code)
		}
		// Sesi-saja persis legacy: user/kosong/admin semua lolos.
		for _, uid := range []string{"user-1", "kosong", "admin-1"} {
			rec := f.do(ep.method, ep.target, ep.body, uid,
				"application/json")
			if rec.Code != 200 {
				t.Errorf("%s %s %s = %d %s", uid, ep.method,
					ep.target, rec.Code, rec.Body)
			}
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	// Origin asing cookie mutasi 403.
	req := httptest.NewRequest("POST", "/api/map/infrastructure",
		strings.NewReader(batch11MapEndpoints[0].body))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin asing = %d %s", rec.Code, code)
	}
	// Api-key read 403 READ_ONLY, read-write user lolos sesi-saja.
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	f = newBatch11Fixture(t, fake, false)
	req = httptest.NewRequest("DELETE", "/api/map/infrastructure/odp-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ = errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s", rec.Code, code)
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newBatch11Fixture(t, fake, false)
	req = httptest.NewRequest("DELETE", "/api/map/infrastructure/odp-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("api-key rw user = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch11MapInfrastructureSemantics(t *testing.T) {
	f := newBatch11Fixture(t, batch8GuardStore(), false)
	// Create tanpa success, pesan ditempatkan di peta.
	rec := f.do("POST", "/api/map/infrastructure",
		batch11MapEndpoints[0].body, "user-1", "text/plain")
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, `"success"`) ||
		!strings.Contains(body, "berhasil ditempatkan di peta") {
		t.Errorf("create = %d %s", rec.Code, body)
	}
	// Location success:true.
	rec = f.do("PATCH", "/api/map/infrastructure/odp-1/location",
		`{"latitude":-2.5,"longitude":101.2}`, "user-1",
		"application/json")
	if !strings.Contains(rec.Body.String(), `"success":true`) ||
		!strings.Contains(rec.Body.String(), "diperbarui di peta") {
		t.Errorf("location = %d %s", rec.Code, rec.Body)
	}
	// Move by-id pesan dipindahkan, tanpa success.
	rec = f.do("PUT", "/api/map/infrastructure/odp-1",
		`{"latitude":-2.5,"longitude":101.2}`, "user-1",
		"application/json")
	if strings.Contains(rec.Body.String(), `"success"`) ||
		!strings.Contains(rec.Body.String(), "berhasil dipindahkan") {
		t.Errorf("moveByID = %d %s", rec.Code, rec.Body)
	}
	// PATCH koleksi ketat: alias + string numerik ditolak 400.
	for _, bad := range []string{
		`{"id":"odp-1","lat":-2.5,"lng":101.2}`,
		`{"id":"odp-1","latitude":"-2.5","longitude":101.2}`,
		`{"id":"  ","latitude":-2.5,"longitude":101.2}`,
		`{"latitude":-91,"longitude":181}`,
	} {
		rec = f.do("PATCH", "/api/map/infrastructure", bad, "user-1",
			"application/json")
		if rec.Code != 400 ||
			!strings.Contains(rec.Body.String(),
				"Koordinat perpindahan perangkat tidak valid.") {
			t.Errorf("patch koleksi %s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	// Id query fallback koleksi.
	rec = f.do("PATCH", "/api/map/infrastructure?id=odp-query",
		`{"latitude":-2.5,"longitude":101.2}`, "user-1",
		"application/json")
	if rec.Code != 200 || f.mapFake.lastID != "odp-query" {
		t.Errorf("query id = %d lastID=%q", rec.Code, f.mapFake.lastID)
	}
	// Tanpa id 400.
	rec = f.do("PATCH", "/api/map/infrastructure",
		`{"latitude":-2.5,"longitude":101.2}`, "user-1",
		"application/json")
	if rec.Code != 400 {
		t.Errorf("tanpa id = %d %s", rec.Code, rec.Body)
	}
	// Delete koleksi body id; query didahulukan.
	rec = f.do("DELETE", "/api/map/infrastructure",
		`{"id":" odp-body "}`, "user-1", "application/json")
	if rec.Code != 200 || f.mapFake.lastID != "odp-body" {
		t.Errorf("delete body = %d lastID=%q", rec.Code, f.mapFake.lastID)
	}
	rec = f.do("DELETE", "/api/map/infrastructure?id=odp-query",
		`{"id":"odp-body"}`, "user-1", "application/json")
	if f.mapFake.lastID != "odp-query" {
		t.Errorf("delete query menang lastID=%q", f.mapFake.lastID)
	}
	rec = f.do("DELETE", "/api/map/infrastructure", `{"id":5}`,
		"user-1", "application/json")
	if rec.Code != 400 {
		t.Errorf("delete tanpa id = %d %s", rec.Code, rec.Body)
	}
	// Parent: body kosong/rusak = lepas, "" lolos, angka 400.
	rec = f.do("PATCH", "/api/map/infrastructure/odp-1/parent", "",
		"user-1", "application/json")
	if rec.Code != 200 || !f.mapFake.parentSet ||
		f.mapFake.parent != nil ||
		!strings.Contains(rec.Body.String(), `"parentId":null`) {
		t.Errorf("parent kosong = %d %s parent=%v", rec.Code,
			rec.Body, f.mapFake.parent)
	}
	rec = f.do("PATCH", "/api/map/infrastructure/odp-1/parent",
		`{"parentId":""}`, "user-1", "application/json")
	if rec.Code != 200 || f.mapFake.parent == nil ||
		*f.mapFake.parent != "" {
		t.Errorf("parent kosong-string = %d %s", rec.Code, rec.Body)
	}
	rec = f.do("PATCH", "/api/map/infrastructure/odp-1/parent",
		`{"parentId":5}`, "user-1", "application/json")
	if rec.Code != 400 ||
		!strings.Contains(rec.Body.String(),
			"parentId harus string atau null.") {
		t.Errorf("parent angka = %d %s", rec.Code, rec.Body)
	}
	// Create tipe server ditolak zod.
	rec = f.do("POST", "/api/map/infrastructure",
		`{"name":"X","type":"server","latitude":0,"longitude":0}`,
		"user-1", "application/json")
	if rec.Code != 400 {
		t.Errorf("create server = %d %s", rec.Code, rec.Body)
	}
	// Cap 256 KiB 413 bersarang.
	big := `{"name":"` + strings.Repeat("x", 300<<10) +
		`","type":"odp","latitude":0,"longitude":0}`
	rec = f.do("POST", "/api/map/infrastructure", big, "user-1",
		"application/json")
	code, _ := errorCode(t, rec)
	if rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap = %d %s", rec.Code, code)
	}
	// Error store 500 datar generik tanpa canary.
	f.mapFake.err = errors.New("canary-rahasia-db")
	rec = f.do("DELETE", "/api/map/infrastructure/odp-1", "",
		"user-1", "application/json")
	if rec.Code != 500 ||
		strings.Contains(rec.Body.String(), "canary") ||
		!strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	f.mapFake.err = nil
	// Allow write-only + gabungan baca.
	for _, tc := range []struct {
		method, target, allow string
	}{
		{"GET", "/api/map/infrastructure", "POST, PATCH, DELETE"},
		{"GET", "/api/map/infrastructure/odp-1", "PATCH, PUT, DELETE"},
		{"GET", "/api/map/infrastructure/odp-1/location",
			"PATCH, PUT, POST"},
		{"GET", "/api/map/infrastructure/odp-1/parent", "PATCH"},
		{"PUT", "/api/map/infrastructure", "POST, PATCH, DELETE"},
	} {
		rec = f.do(tc.method, tc.target, "", "admin-1", "")
		if rec.Code != 405 ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("allow %s %s = %d %q want %q", tc.method,
				tc.target, rec.Code, rec.Header().Get("Allow"), tc.allow)
		}
	}
	f2 := newBatch11Fixture(t, batch8GuardStore(), true)
	rec = f2.do("PUT", "/api/map/infrastructure", "", "admin-1", "")
	if rec.Header().Get("Allow") !=
		"GET, HEAD, POST, PATCH, DELETE" {
		t.Errorf("allow gabungan = %q", rec.Header().Get("Allow"))
	}
	rec = f2.do("GET", "/api/map/infrastructure", "", "admin-1", "")
	if rec.Code != 200 {
		t.Errorf("GET baca tetap = %d %s", rec.Code, rec.Body)
	}
}

var batch11PetaEndpoints = []struct {
	method, target, body string
	want                 int
}{
	{"POST", "/api/peta/devices",
		`{"name":"Server Sintetis","type":"server","latitude":-2.5,"longitude":101.2}`, 201},
	{"PATCH", "/api/peta/devices/dev-1", `{"notes":"catatan"}`, 200},
	{"DELETE", "/api/peta/devices/dev-1", "", 200},
	{"PUT", "/api/peta/devices/dev-1/location",
		`{"latitude":-2.5,"longitude":101.2}`, 200},
	{"PUT", "/api/peta/devices/dev-1/parent",
		`{"parentDeviceId":null}`, 200},
	{"PUT", "/api/peta/devices/dev-1/port", `{"port":3}`, 200},
}

func TestBatch11PetaDevicesPermissionMatrix(t *testing.T) {
	f := newBatch11Fixture(t, batch8GuardStore(), false)
	for _, ep := range batch11PetaEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, "",
			"application/json"); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method,
				ep.target, rec.Code)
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
		if rec.Code != ep.want {
			t.Errorf("admin %s %s = %d %s, want %d", ep.method,
				ep.target, rec.Code, rec.Body, ep.want)
		}
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit entries = %d, want 0", len(f.recorder.entries))
	}
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	f = newBatch11Fixture(t, fake, false)
	req := httptest.NewRequest("DELETE", "/api/peta/devices/dev-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ := errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s", rec.Code, code)
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newBatch11Fixture(t, fake, false)
	req = httptest.NewRequest("DELETE", "/api/peta/devices/dev-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("api-key rw user = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch11PetaDevicesValidation(t *testing.T) {
	f := newBatch11Fixture(t, batch8GuardStore(), false)
	// 415 / 400 JSON.
	rec := f.do("POST", "/api/peta/devices",
		batch11PetaEndpoints[0].body, "admin-1", "text/plain")
	code, _ := errorCode(t, rec)
	if rec.Code != 415 || code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("415 = %d %s", rec.Code, code)
	}
	rec = f.do("POST", "/api/peta/devices", "bukan-json", "admin-1",
		"application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 400 || code != "INVALID_JSON" {
		t.Errorf("400 = %d %s", rec.Code, code)
	}
	cases := []struct{ method, target, body, want string }{
		{"POST", "/api/peta/devices",
			`{"name":"","type":"odp","latitude":0,"longitude":0}`,
			"Nama perangkat wajib diisi"},
		{"POST", "/api/peta/devices",
			`{"name":"ODP","type":"odp","latitude":0,"longitude":0}`,
			"Pilih jalur kabel lebih dulu untuk ODC/ODP/tiang."},
		{"POST", "/api/peta/devices",
			`{"name":"ODP","type":"odp","latitude":0,"longitude":0,"routeId":"r1","centralOltId":"olt1"}`,
			"Hanya titik Server/OLT yang bisa ditautkan ke OLT."},
		{"POST", "/api/peta/devices",
			`{"name":"S","type":"server","latitude":0,"longitude":0,"capacity":null}`,
			"Invalid input: expected number, received null"},
		{"POST", "/api/peta/devices",
			`{"name":"ODP","type":"odp","latitude":0,"longitude":0,"routeId":"r1","geometry":[[-2.5,101.2]]}`,
			"Minimal 2 titik koordinat untuk membentuk jalur"},
		{"POST", "/api/peta/devices",
			`{"name":"ODP","type":"odp","latitude":0,"longitude":0,"routeId":"r1","geometry":[[-91,101.2],[-2.5,101.2]]}`,
			"Too small: expected number to be >=-90"},
		{"PATCH", "/api/peta/devices/dev-1",
			`{"notes":"x","type":"odp"}`, "Invalid input"},
		{"PATCH", "/api/peta/devices/dev-1", `{"foo":1}`,
			"Invalid input"},
		{"PATCH", "/api/peta/devices/dev-1",
			`{"notes":"` + strings.Repeat("x", 1001) + `"}`,
			"Keterangan maksimal 1000 karakter"},
		{"PATCH", "/api/peta/devices/dev-1", `{"centralOltId":""}`,
			"Too small: expected string to have >=1 characters"},
		{"PATCH", "/api/peta/devices/dev-1",
			`{"splitterRatio":null,"foo":1}`,
			`Unrecognized key: \"foo\"`},
		{"PUT", "/api/peta/devices/dev-1/location",
			`{"latitude":-91,"longitude":181}`,
			"Too small: expected number to be >=-90"},
		{"PUT", "/api/peta/devices/dev-1/parent", `{}`,
			"Invalid input: expected string, received undefined"},
		{"PUT", "/api/peta/devices/dev-1/port", `{"port":0}`,
			"Nomor port mulai dari 1"},
		{"PUT", "/api/peta/devices/dev-1/port",
			`{"port":3,"odcId":null}`,
			"Invalid input: expected string, received null"},
	}
	for _, tc := range cases {
		rec = f.do(tc.method, tc.target, tc.body, "admin-1",
			"application/json")
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %s %s = %d %s, want %q", tc.method,
				tc.target, tc.body, rec.Code, rec.Body, tc.want)
		}
	}
	// Dispatch PATCH lima varian tercatat urutan.
	f.petaFake.calls = nil
	for _, body := range []string{
		`{"notes":"  halo  "}`, `{"type":"odc"}`,
		`{"splitterTap":10}`, `{"centralOltId":null}`,
		`{"splitterRatio":8}`,
	} {
		rec = f.do("PATCH", "/api/peta/devices/dev-1", body,
			"admin-1", "application/json")
		if rec.Code != 200 {
			t.Errorf("patch %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	want := "notes,type,splitterTap,centralOltId,splitterRatio"
	if strings.Join(f.petaFake.calls, ",") != want {
		t.Errorf("dispatch = %v want %s", f.petaFake.calls, want)
	}
	// Cap 256 KiB 413 bersarang.
	big := `{"name":"` + strings.Repeat("x", 300<<10) +
		`","type":"server","latitude":0,"longitude":0}`
	rec = f.do("POST", "/api/peta/devices", big, "admin-1",
		"application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap = %d %s", rec.Code, code)
	}
	// PetaError diteruskan persis; error lain 500 generik.
	f.petaFake.err = &store.PetaError{Status: 409, Code: "CONFLICT",
		Message: "Port 3 sudah dipakai Sintetis. Lepas dulu port itu."}
	rec = f.do("PUT", "/api/peta/devices/dev-1/port", `{"port":3}`,
		"admin-1", "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 409 || code != "CONFLICT" {
		t.Errorf("409 = %d %s %s", rec.Code, code, rec.Body)
	}
	f.petaFake.err = errors.New("canary-rahasia-db")
	rec = f.do("DELETE", "/api/peta/devices/dev-1", "", "admin-1",
		"application/json")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "canary") {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	f.petaFake.err = nil
	// Allow.
	for _, tc := range []struct{ method, target, allow string }{
		{"GET", "/api/peta/devices", "POST"},
		{"GET", "/api/peta/devices/dev-1", "PATCH, DELETE"},
		{"GET", "/api/peta/devices/dev-1/location", "PUT"},
		{"GET", "/api/peta/devices/dev-1/parent", "PUT"},
		{"GET", "/api/peta/devices/dev-1/port", "PUT"},
	} {
		rec = f.do(tc.method, tc.target, "", "admin-1", "")
		if rec.Code != 405 || rec.Header().Get("Allow") != tc.allow {
			t.Errorf("allow %s = %d %q want %q", tc.target, rec.Code,
				rec.Header().Get("Allow"), tc.allow)
		}
	}
}
