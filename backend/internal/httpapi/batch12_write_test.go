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

// --- fake map cables/routes ---

type fakeMapCablesRoutesStore struct {
	err       error
	calls     []string
	lastCable store.CreateMapCableInput
	lastRoute store.CreateMapRouteInput
	lastID    string
	waypoints [][]float64
}

func (f *fakeMapCablesRoutesStore) CreateMapCable(
	_ context.Context, in store.CreateMapCableInput) (*store.Obj, error) {
	f.calls = append(f.calls, "createCable")
	f.lastCable = in
	o := store.NewObj()
	o.Set("id", "650e8400-e29b-41d4-a716-446655440010")
	o.Set("name", in.Name)
	o.Set("sourceId", in.SourceID)
	return o, f.err
}
func (f *fakeMapCablesRoutesStore) UpdateMapCableColor(
	_ context.Context, id, color string, _ time.Time) error {
	f.calls = append(f.calls, "color")
	f.lastID = id
	return f.err
}
func (f *fakeMapCablesRoutesStore) DeleteMapCable(
	_ context.Context, id string) error {
	f.calls = append(f.calls, "deleteCable")
	f.lastID = id
	return f.err
}
func (f *fakeMapCablesRoutesStore) SaveMapCableWaypoints(
	_ context.Context, cableID string, targetID *string,
	waypoints [][]float64, _ time.Time) (float64, error) {
	f.calls = append(f.calls, "waypoints")
	f.lastID = cableID
	f.waypoints = waypoints
	return 111, f.err
}
func (f *fakeMapCablesRoutesStore) CreateMapRoute(
	_ context.Context, in store.CreateMapRouteInput) (*store.Obj, error) {
	f.calls = append(f.calls, "createRoute")
	f.lastRoute = in
	o := store.NewObj()
	o.Set("id", "650e8400-e29b-41d4-a716-446655440011")
	o.Set("name", in.Name)
	return o, f.err
}
func (f *fakeMapCablesRoutesStore) ConnectMapOdp(
	_ context.Context, childID, parentID, routeID string,
	_ time.Time) error {
	f.calls = append(f.calls, "connect")
	f.lastID = childID
	return f.err
}

// --- fake peta routes ---

type fakePetaRoutesStore struct {
	err       error
	calls     []string
	lastRoute store.CreatePetaRouteInput
	lastPatch store.UpdatePetaRouteInput
	lastSeg   store.CreatePetaSegmentInput
}

func (f *fakePetaRoutesStore) CreatePetaRoute(_ context.Context,
	in store.CreatePetaRouteInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "createRoute")
	f.lastRoute = in
	o := store.NewObj()
	o.Set("undoId", "650e8400-e29b-41d4-a716-446655440000")
	o.Set("id", "650e8400-e29b-41d4-a716-446655440001")
	o.Set("code", in.Code)
	return o, f.err
}
func (f *fakePetaRoutesStore) UpdatePetaRoute(_ context.Context,
	id string, in store.UpdatePetaRouteInput,
	_ time.Time) (string, error) {
	f.calls = append(f.calls, "updateRoute")
	f.lastPatch = in
	return "650e8400-e29b-41d4-a716-446655440000", f.err
}
func (f *fakePetaRoutesStore) CreatePetaSegment(_ context.Context,
	in store.CreatePetaSegmentInput, _ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "createSegment")
	f.lastSeg = in
	o := store.NewObj()
	o.Set("totalLengthM", 111.1)
	o.Set("undoId", "650e8400-e29b-41d4-a716-446655440000")
	return o, f.err
}
func (f *fakePetaRoutesStore) UpdatePetaSegment(_ context.Context,
	routeID, segmentID string, geometry [][]float64,
	_ time.Time) (*store.Obj, error) {
	f.calls = append(f.calls, "updateSegment")
	o := store.NewObj()
	o.Set("totalLengthM", 222.2)
	o.Set("undoId", "650e8400-e29b-41d4-a716-446655440000")
	return o, f.err
}
func (f *fakePetaRoutesStore) PreviewPetaSegment(
	_ context.Context, geometry [][]float64) (*store.Obj, error) {
	f.calls = append(f.calls, "snap")
	o := store.NewObj()
	o.Set("snapped", false)
	o.Set("snapProvider", "manual")
	o.Set("reason",
		"Tidak ada jalan dalam radius 30 m dari titik jalur.")
	o.Set("lengthM", 111.1)
	return o, f.err
}
func (f *fakePetaRoutesStore) ApplyPetaUndo(_ context.Context,
	id string) (string, error) {
	f.calls = append(f.calls, "undo")
	return "Tambah segmen kabel", f.err
}

type batch12Fixture struct {
	handler  http.Handler
	mapFake  *fakeMapCablesRoutesStore
	petaFake *fakePetaRoutesStore
	recorder *fakeRecorder
}

func newBatch12Fixture(t *testing.T, guardStore *fakeGuardStore,
	withMapRead bool) *batch12Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	f := &batch12Fixture{mapFake: &fakeMapCablesRoutesStore{},
		petaFake: &fakePetaRoutesStore{}, recorder: recorder}
	opts := Options{
		Logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:                guard,
		MapCablesRoutesWrite: f.mapFake,
		PetaRoutesWrite:      f.petaFake,
		Now:                  func() time.Time { return guardTestNow },
	}
	if withMapRead {
		opts.MapRead = &fakeMapReadStore{}
	}
	f.handler = NewHandler(opts)
	return f
}

func (f *batch12Fixture) do(method, target, body, user,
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

var batch12MapEndpoints = []struct{ method, target, body string }{
	{"POST", "/api/map/cables",
		`{"name":"Kabel Sintetis","sourceId":"odc-1","targetId":"odp-1","polyline":[[-2.5,101.2],[-2.501,101.201]]}`},
	{"PATCH", "/api/map/cables/kabel-1", `{"color":"#f59e0b"}`},
	{"DELETE", "/api/map/cables/kabel-1", ""},
	{"POST", "/api/map/cables/waypoints",
		`{"cableId":"kabel-1","targetId":"odp-1","waypoints":[[-2.5,101.2],[-2.501,101.201]]}`},
	{"POST", "/api/map/routes", `{"name":"Jalur Sintetis"}`},
	{"POST", "/api/map/routes/connect",
		`{"childId":"odp-1","parentId":"odc-1","routeId":"rute-1"}`},
}

func TestBatch12MapCablesRoutesSessionMatrix(t *testing.T) {
	f := newBatch12Fixture(t, batch8GuardStore(), false)
	for _, ep := range batch12MapEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, "",
			"application/json"); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method,
				ep.target, rec.Code)
		}
		// Sesi-saja persis legacy Q1: user/kosong/admin lolos.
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
		t.Errorf("audit entries = %d, want 0",
			len(f.recorder.entries))
	}
	// Origin asing cookie mutasi 403.
	req := httptest.NewRequest("POST", "/api/map/cables",
		strings.NewReader(batch12MapEndpoints[0].body))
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
	f = newBatch12Fixture(t, fake, false)
	req = httptest.NewRequest("DELETE", "/api/map/cables/kabel-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	code, _ = errorCode(t, rec)
	if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("api-key read = %d %s", rec.Code, code)
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newBatch12Fixture(t, fake, false)
	req = httptest.NewRequest("DELETE", "/api/map/cables/kabel-1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("api-key rw user = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch12MapCablesRoutesSemantics(t *testing.T) {
	f := newBatch12Fixture(t, batch8GuardStore(), false)
	// Koersi JS create: angka/bool/objek/array kosong.
	rec := f.do("POST", "/api/map/cables",
		`{"name":123,"sourceId":true,"targetId":0,"coreCapacity":"24","polyline":[[0,0],[0,0.001]]}`,
		"user-1", "text/plain")
	if rec.Code != 200 || f.mapFake.lastCable.Name != "123" ||
		f.mapFake.lastCable.SourceID != "true" ||
		f.mapFake.lastCable.TargetID != nil ||
		f.mapFake.lastCable.CoreCapacity != 24 ||
		f.mapFake.lastCable.CableType != "distribution" ||
		f.mapFake.lastCable.Color != "#3b82f6" {
		t.Errorf("koersi = %d %s in=%+v", rec.Code, rec.Body,
			f.mapFake.lastCable)
	}
	rec = f.do("POST", "/api/map/cables",
		`{"name":{},"sourceId":[],"coreCapacity":"abc","polyline":[[0,0],[0,0.001]]}`,
		"user-1", "application/json")
	if rec.Code != 200 ||
		f.mapFake.lastCable.Name != "[object Object]" ||
		f.mapFake.lastCable.SourceID != "" ||
		f.mapFake.lastCable.CoreCapacity != 12 {
		t.Errorf("koersi2 = %d %s in=%+v", rec.Code, rec.Body,
			f.mapFake.lastCable)
	}
	// Validasi manual + JSON rusak = null.
	for _, bad := range []string{
		``, `bukan-json`, `null`, `{}`,
		`{"name":"x","sourceId":"y","polyline":[[0,0]]}`,
		`{"name":"","sourceId":"y","polyline":[[0,0],[1,1]]}`,
	} {
		rec = f.do("POST", "/api/map/cables", bad, "user-1",
			"application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(),
			"Data tidak lengkap.") {
			t.Errorf("create bad %q = %d %s", bad, rec.Code,
				rec.Body)
		}
	}
	// cableType/color truthy non-string: driver pg legacy
	// mengoersi ke text dan tersimpan 200 (gerbang korpus
	// Batch 12), bukan 500.
	for _, good := range []string{
		`{"name":"x","sourceId":"y","cableType":5,"polyline":[[0,0],[1,1]]}`,
		`{"name":"x","sourceId":"y","color":{},"polyline":[[0,0],[1,1]]}`,
		`{"name":"x","sourceId":"y","cableType":["a","b"],"polyline":["ab","cd"]}`,
	} {
		rec = f.do("POST", "/api/map/cables", good, "user-1",
			"application/json")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(),
			`"ok":true`) {
			t.Errorf("create tipe %s = %d %s", good, rec.Code,
				rec.Body)
		}
	}
	// Warna PATCH: 3-8 hex lolos termasuk 5/7, lain 400.
	for _, good := range []string{"#abc", "#abcde", "#abcdef0",
		"#ABCDEF12"} {
		rec = f.do("PATCH", "/api/map/cables/kabel-1",
			`{"color":"`+good+`"}`, "user-1", "application/json")
		if rec.Code != 200 {
			t.Errorf("warna %s = %d %s", good, rec.Code, rec.Body)
		}
	}
	for _, bad := range []string{`{}`, `{"color":"red"}`,
		`{"color":"#ab"}`, `{"color":"#abcdef123"}`,
		`{"color":5}`, `bukan-json`} {
		rec = f.do("PATCH", "/api/map/cables/kabel-1", bad,
			"user-1", "application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(),
			"Format warna tidak valid.") {
			t.Errorf("warna bad %s = %d %s", bad, rec.Code,
				rec.Body)
		}
	}
	// Delete bentuk + message.
	rec = f.do("DELETE", "/api/map/cables/kabel-1", "", "user-1", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"deleted":true`) || !strings.Contains(rec.Body.String(),
		"Jalur kabel berhasil dihapus dari peta.") {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	// Waypoints sukses bentuk success tanpa ok/data.
	rec = f.do("POST", "/api/map/cables/waypoints",
		`{"cableId":"kabel-1","waypoints":[]}`, "user-1",
		"application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"success":true`) || strings.Contains(rec.Body.String(),
		`"ok"`) {
		t.Errorf("waypoints = %d %s", rec.Code, rec.Body)
	}
	// Waypoints JSON rusak = 500 tanpa ok persis legacy.
	rec = f.do("POST", "/api/map/cables/waypoints", "bukan-json",
		"user-1", "application/json")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(),
		"Gagal menyimpan titik belokan jalur kabel") ||
		strings.Contains(rec.Body.String(), `"ok"`) {
		t.Errorf("waypoints rusak = %d %s", rec.Code, rec.Body)
	}
	// Waypoints issues mentah bentuk zod persis.
	rec = f.do("POST", "/api/map/cables/waypoints",
		`{"cableId":"","sourceId":5,"waypoints":[[1],[-91,181],[5,5,5],"x"]}`,
		"user-1", "application/json")
	body := rec.Body.String()
	for _, want := range []string{
		`"error":"Data titik belokan waypoints tidak valid"`,
		`"origin":"string","code":"too_small","minimum":1`,
		`"message":"ID kabel wajib diisi"`,
		`"expected":"string","code":"invalid_type","path":["sourceId"]`,
		`"code":"too_small","minimum":2,"inclusive":true,"origin":"array","path":["waypoints",0]`,
		`"origin":"number","code":"too_small","minimum":-90`,
		`"code":"too_big","maximum":2`,
		`"expected":"tuple","code":"invalid_type","path":["waypoints",3]`,
	} {
		if rec.Code != 400 || !strings.Contains(body, want) {
			t.Errorf("issues %d %s, want %q", rec.Code, body, want)
		}
	}
	// Routes zod format + trim + ponPort "" tersimpan.
	rec = f.do("POST", "/api/map/routes",
		`{"name":"  Jalur  ","oltId":" olt-1 ","ponPort":"","description":"  ket "}`,
		"user-1", "application/json")
	if rec.Code != 200 || f.mapFake.lastRoute.Name != "Jalur" ||
		f.mapFake.lastRoute.PonPort == nil ||
		*f.mapFake.lastRoute.PonPort != "" ||
		f.mapFake.lastRoute.Description == nil ||
		*f.mapFake.lastRoute.Description != "ket" {
		t.Errorf("route trim = %d %s in=%+v", rec.Code, rec.Body,
			f.mapFake.lastRoute)
	}
	for _, tc := range []struct{ body, want string }{
		{`{}`, "Invalid input: expected string, received undefined"},
		{`{"name":"  "}`, "Nama jalur wajib diisi."},
		{`{"name":"` + strings.Repeat("x", 101) + `"}`,
			"Nama jalur maksimal 100 karakter."},
		{`{"name":"x","oltId":" "}`,
			"Too small: expected string to have"},
		{`null`, "Invalid input: expected object, received null"},
	} {
		rec = f.do("POST", "/api/map/routes", tc.body, "user-1",
			"application/json")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(),
			"Data jalur tidak valid.") ||
			!strings.Contains(rec.Body.String(), tc.want) ||
			!strings.Contains(rec.Body.String(), `"_errors"`) {
			t.Errorf("route bad %s = %d %s want %q", tc.body,
				rec.Code, rec.Body, tc.want)
		}
	}
	// Nama 100 code point astral lolos (hitung code point).
	rec = f.do("POST", "/api/map/routes",
		`{"name":"`+strings.Repeat("😀", 100)+`"}`,
		"user-1", "application/json")
	if rec.Code != 200 {
		t.Errorf("route astral 100 = %d %s", rec.Code, rec.Body)
	}
	// Connect validasi + trim.
	rec = f.do("POST", "/api/map/routes/connect",
		`{"childId":" odp-1 ","parentId":"odc-1","routeId":"rute-1"}`,
		"user-1", "application/json")
	if rec.Code != 200 || rec.Body.String() != "{\"ok\":true}" ||
		f.mapFake.lastID != "odp-1" {
		t.Errorf("connect = %d %q last=%q", rec.Code, rec.Body,
			f.mapFake.lastID)
	}
	rec = f.do("POST", "/api/map/routes/connect",
		`{"childId":" "}`, "user-1", "application/json")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(),
		"childId wajib diisi.") || !strings.Contains(
		rec.Body.String(), "parentId") {
		t.Errorf("connect bad = %d %s", rec.Code, rec.Body)
	}
	// Loop 422 persis, self/DB 500 generik tanpa canary.
	f.mapFake.err = store.ErrMapConnectLoop
	rec = f.do("POST", "/api/map/routes/connect",
		batch12MapEndpoints[5].body, "user-1", "application/json")
	if rec.Code != 422 || !strings.Contains(rec.Body.String(),
		"Koneksi membentuk loop") {
		t.Errorf("loop = %d %s", rec.Code, rec.Body)
	}
	f.mapFake.err = errors.New("canary-rahasia-db")
	rec = f.do("POST", "/api/map/routes/connect",
		batch12MapEndpoints[5].body, "user-1", "application/json")
	if rec.Code != 500 || strings.Contains(rec.Body.String(),
		"canary") {
		t.Errorf("connect 500 = %d %s", rec.Code, rec.Body)
	}
	f.mapFake.err = nil
	// Cap 1 MiB 413 datar.
	big := `{"name":"` + strings.Repeat("x", 1100<<10) +
		`","sourceId":"y","polyline":[[0,0],[1,1]]}`
	rec = f.do("POST", "/api/map/cables", big, "user-1",
		"application/json")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(),
		`"ok":false`) || !strings.Contains(rec.Body.String(),
		"Body permintaan terlalu besar.") {
		t.Errorf("cap = %d %s", rec.Code, rec.Body)
	}
	// Allow write-only + gabungan baca.
	for _, tc := range []struct{ method, target, allow string }{
		{"GET", "/api/map/cables", "POST"},
		{"GET", "/api/map/cables/kabel-1", "PATCH, DELETE"},
		{"GET", "/api/map/cables/waypoints", "POST"},
		{"GET", "/api/map/routes", "POST"},
		{"GET", "/api/map/routes/connect", "POST"},
		{"PUT", "/api/map/cables", "POST"},
	} {
		rec = f.do(tc.method, tc.target, "", "admin-1", "")
		if rec.Code != 405 ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("allow %s %s = %d %q want %q", tc.method,
				tc.target, rec.Code, rec.Header().Get("Allow"),
				tc.allow)
		}
	}
	f2 := newBatch12Fixture(t, batch8GuardStore(), true)
	for _, target := range []string{"/api/map/cables",
		"/api/map/routes"} {
		rec = f2.do("PUT", target, "", "admin-1", "")
		if rec.Header().Get("Allow") != "GET, HEAD, POST" {
			t.Errorf("allow gabungan %s = %q", target,
				rec.Header().Get("Allow"))
		}
		rec = f2.do("GET", target, "", "admin-1", "")
		if rec.Code != 200 {
			t.Errorf("GET baca %s = %d %s", target, rec.Code,
				rec.Body)
		}
	}
}

var batch12PetaEndpoints = []struct {
	method, target, body string
	want                 int
}{
	{"POST", "/api/peta/routes",
		`{"code":"JLR-1","name":"Jalur Sintetis","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1"}`, 201},
	{"PATCH", "/api/peta/routes/650e8400-e29b-41d4-a716-446655440001",
		`{}`, 200},
	{"POST", "/api/peta/routes/650e8400-e29b-41d4-a716-446655440001/segments",
		`{"fromDeviceId":"dev-1","geometry":[[-2.5,101.2],[-2.501,101.201]]}`, 201},
	{"PUT", "/api/peta/routes/650e8400-e29b-41d4-a716-446655440001/segments/650e8400-e29b-41d4-a716-446655440002",
		`{"geometry":[[-2.5,101.2],[-2.501,101.201]]}`, 200},
	{"POST", "/api/peta/routes/snap",
		`{"geometry":[[-2.5,101.2],[-2.501,101.201]]}`, 200},
	{"POST", "/api/peta/undo/650e8400-e29b-41d4-a716-446655440000",
		"", 200},
}

func TestBatch12PetaRoutesPermissionMatrix(t *testing.T) {
	f := newBatch12Fixture(t, batch8GuardStore(), false)
	for _, ep := range batch12PetaEndpoints {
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
				t.Errorf("%s %s = %d %s, want 403 FORBIDDEN",
					uid, ep.target, rec.Code, code)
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
		t.Errorf("audit entries = %d, want 0",
			len(f.recorder.entries))
	}
	// Snap + undo ikut mutasi: api-key read ditolak.
	fake, token := apiKeyStore("read", rolePtr("admin"), nil)
	f = newBatch12Fixture(t, fake, false)
	for _, target := range []string{"/api/peta/routes/snap",
		"/api/peta/undo/650e8400-e29b-41d4-a716-446655440000"} {
		req := httptest.NewRequest("POST", target,
			strings.NewReader(`{"geometry":[[0,0],[1,1]]}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		code, _ := errorCode(t, rec)
		if rec.Code != 403 || code != "READ_ONLY_API_KEY" {
			t.Errorf("api-key read %s = %d %s", target, rec.Code,
				code)
		}
	}
	fake, token = apiKeyStore("read-write", rolePtr("user"), nil)
	f = newBatch12Fixture(t, fake, false)
	req := httptest.NewRequest("POST", "/api/peta/routes/snap",
		strings.NewReader(`{"geometry":[[0,0],[1,1]]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("api-key rw user snap = %d %s", rec.Code, rec.Body)
	}
}

func TestBatch12PetaRoutesValidation(t *testing.T) {
	f := newBatch12Fixture(t, batch8GuardStore(), false)
	// 415 / 400 JSON.
	rec := f.do("POST", "/api/peta/routes",
		batch12PetaEndpoints[0].body, "admin-1", "text/plain")
	code, _ := errorCode(t, rec)
	if rec.Code != 415 || code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("415 = %d %s", rec.Code, code)
	}
	rec = f.do("POST", "/api/peta/routes", "bukan-json", "admin-1",
		"application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 400 || code != "INVALID_JSON" {
		t.Errorf("400 = %d %s", rec.Code, code)
	}
	cases := []struct{ method, target, body, want string }{
		{"POST", "/api/peta/routes", `{}`, "Invalid input: expected string, received undefined"},
		{"POST", "/api/peta/routes",
			`{"code":"","name":"B","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1"}`,
			"Kode jalur kabel wajib diisi"},
		{"POST", "/api/peta/routes",
			`{"code":" ","name":" ","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1"}`,
			"__OK__"}, // spasi lolos zod, store yang menolak code
		{"POST", "/api/peta/routes",
			`{"code":"A","name":"B","cableType":"drop","fiberCapacity":0,"fromDeviceId":"dev-1"}`,
			"Kapasitas serat harus lebih dari 0"},
		{"POST", "/api/peta/routes",
			`{"code":"A","name":"B","cableType":"drop","fiberCapacity":1.5,"fromDeviceId":"dev-1"}`,
			"Invalid input: expected int, received number"},
		{"POST", "/api/peta/routes",
			`{"code":"A","name":"B","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1","color":"#fff"}`,
			"Warna jalur tidak tersedia di palet."},
		{"POST", "/api/peta/routes",
			`{"code":"A","name":"B","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1","totalLengthM":5}`,
			`Unrecognized key: \"totalLengthM\"`},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"name":" "}`, "Nama jalur wajib diisi"},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"name":"` + strings.Repeat("x", 161) + `"}`,
			"Too big: expected string to have <=160 characters"},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"cableType":"` + strings.Repeat("x", 65) + `"}`,
			"Too big: expected string to have <=64 characters"},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"pon":0}`, "PON harus angka 1 ke atas"},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"color":null}`, "Warna jalur tidak tersedia di palet."},
		{"PATCH", batch12PetaEndpoints[1].target,
			`{"foo":1,"bar":2}`, `Unrecognized keys: \"foo\", \"bar\"`},
		{"POST", batch12PetaEndpoints[2].target,
			`{"fromDeviceId":"dev-1","geometry":[[-2.5,101.2]]}`,
			"Minimal 2 titik koordinat untuk membentuk jalur"},
		{"POST", batch12PetaEndpoints[2].target,
			`{"fromDeviceId":"dev-1","geometry":"x"}`,
			"Minimal 2 titik koordinat untuk membentuk jalur"},
		{"POST", batch12PetaEndpoints[2].target,
			`{"fromDeviceId":"dev-1","geometry":[[-91,181],[0,0]]}`,
			"geometry.0.0"},
		{"POST", batch12PetaEndpoints[2].target,
			`{"fromDeviceId":"dev-1","toDeviceId":null,"geometry":[[0,0],[1,1]]}`,
			"Invalid input: expected string, received null"},
		{"PUT", batch12PetaEndpoints[3].target,
			`{"geometry":[[0,0],[1,1]],"lengthM":5}`,
			`Unrecognized key: \"lengthM\"`},
		{"POST", "/api/peta/routes/snap", `{}`,
			"Invalid input: expected array, received undefined"},
		{"POST", "/api/peta/undo/bukan-uuid", "",
			"ID undo tidak valid"},
	}
	for _, tc := range cases {
		rec = f.do(tc.method, tc.target, tc.body, "admin-1",
			"application/json")
		if tc.want == "__OK__" {
			if rec.Code != 201 {
				t.Errorf("%s %s spasi = %d %s, want 201",
					tc.method, tc.target, rec.Code, rec.Body)
			}
			continue
		}
		if rec.Code != 422 ||
			!strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s %s %s = %d %s, want %q", tc.method,
				tc.target, tc.body, rec.Code, rec.Body, tc.want)
		}
	}
	// PATCH trim name/cableType diteruskan ter-trim.
	rec = f.do("PATCH", batch12PetaEndpoints[1].target,
		`{"name":"  Jalur Baru  ","cableType":" drop ","pon":3}`,
		"admin-1", "application/json")
	if rec.Code != 200 || f.petaFake.lastPatch.Name == nil ||
		*f.petaFake.lastPatch.Name != "Jalur Baru" ||
		f.petaFake.lastPatch.CableType == nil ||
		*f.petaFake.lastPatch.CableType != "drop" ||
		f.petaFake.lastPatch.Pon == nil ||
		*f.petaFake.lastPatch.Pon != 3 {
		t.Errorf("patch trim = %d %s in=%+v", rec.Code, rec.Body,
			f.petaFake.lastPatch)
	}
	// Undo body diabaikan total.
	rec = f.do("POST",
		"/api/peta/undo/650e8400-e29b-41d4-a716-446655440000",
		"bukan-json", "admin-1", "text/plain")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		"Tambah segmen kabel") {
		t.Errorf("undo body abaikan = %d %s", rec.Code, rec.Body)
	}
	// Cap 256 KiB 413 bersarang.
	big := `{"code":"` + strings.Repeat("x", 300<<10) +
		`","name":"B","cableType":"drop","fiberCapacity":12,"fromDeviceId":"dev-1"}`
	rec = f.do("POST", "/api/peta/routes", big, "admin-1",
		"application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("cap = %d %s", rec.Code, code)
	}
	// PetaError diteruskan persis; error lain 500 generik.
	f.petaFake.err = &store.PetaError{Status: 404,
		Code: "NOT_FOUND", Message: "Perangkat tidak ditemukan."}
	rec = f.do("POST", "/api/peta/routes",
		batch12PetaEndpoints[0].body, "admin-1", "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 404 || code != "NOT_FOUND" {
		t.Errorf("404 = %d %s %s", rec.Code, code, rec.Body)
	}
	f.petaFake.err = errors.New("canary-rahasia-db")
	rec = f.do("POST",
		"/api/peta/undo/650e8400-e29b-41d4-a716-446655440000",
		"", "admin-1", "application/json")
	if rec.Code != 500 || strings.Contains(rec.Body.String(),
		"canary") {
		t.Errorf("500 = %d %s", rec.Code, rec.Body)
	}
	f.petaFake.err = nil
	// Allow.
	for _, tc := range []struct{ method, target, allow string }{
		{"GET", "/api/peta/routes", "POST"},
		{"GET", "/api/peta/routes/dev-1", "PATCH"},
		{"GET", "/api/peta/routes/dev-1/segments", "POST"},
		{"GET", "/api/peta/routes/dev-1/segments/seg-1", "PUT"},
		{"GET", "/api/peta/routes/snap", "POST"},
		{"GET", "/api/peta/undo/dev-1", "POST"},
	} {
		rec = f.do(tc.method, tc.target, "", "admin-1", "")
		if rec.Code != 405 ||
			rec.Header().Get("Allow") != tc.allow {
			t.Errorf("allow %s = %d %q want %q", tc.target,
				rec.Code, rec.Header().Get("Allow"), tc.allow)
		}
	}
}
