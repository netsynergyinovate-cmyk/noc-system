package httpapi

import (
	"context"
	"encoding/json"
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

type fakeInfraStore struct {
	err        error
	listQuery  store.InfraListQuery
	created    *store.CreateInfraInput
	actor      string
	moveID     string
	moveIn     store.MoveInfraInput
	deletedID  string
	detailID   string
	detailMock bool
	hierMock   bool
}

func (f *fakeInfraStore) ListInfrastructure(_ context.Context, q store.InfraListQuery) (*store.InfraListResult, error) {
	f.listQuery = q
	return &store.InfraListResult{
		Items: []store.InfraPoint{{ID: "odp-1", Name: "ODP-1", Type: "odp",
			Status: "active", Latitude: -2.5, Longitude: 101.2}},
		Summary: store.InfraSummary{Total: 1, TotalOdps: 1, ActiveCount: 1,
			FilteredCount: 1, Limit: q.Limit, Offset: q.Offset},
		Mock: q.ForceMock,
	}, f.err
}

func (f *fakeInfraStore) CreateInfrastructure(_ context.Context, actorID string, in store.CreateInfraInput) (*store.InfraPoint, error) {
	f.actor, f.created = actorID, &in
	return &store.InfraPoint{ID: "odp-baru", Name: in.Name, Type: in.Type,
		Host: in.Host, Status: "active", Latitude: in.Latitude,
		Longitude: in.Longitude, Details: in.Details}, f.err
}

func (f *fakeInfraStore) MoveInfrastructure(_ context.Context, actorID, id string, in store.MoveInfraInput) (*store.MoveInfraResult, error) {
	f.actor, f.moveID, f.moveIn = actorID, id, in
	return &store.MoveInfraResult{ID: id, Latitude: in.Latitude,
		Longitude: in.Longitude,
		UpdatedAt: time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)}, f.err
}

func (f *fakeInfraStore) DeleteInfrastructure(_ context.Context, actorID, id string) (*store.DeleteInfraResult, error) {
	f.actor, f.deletedID = actorID, id
	name, typ := "ODP-1", "odp"
	return &store.DeleteInfraResult{ID: id, Name: &name, Type: &typ,
		DeletedAt: time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)}, f.err
}

func (f *fakeInfraStore) DetailInfrastructure(_ context.Context, id string, forceMock bool) (*store.InfraDetail, error) {
	f.detailID, f.detailMock = id, forceMock
	if id == "hilang" {
		return nil, f.err
	}
	detail := &store.InfraDetail{Children: []store.InfraNode{},
		Cables: []store.InfraCable{}, Customers: []store.InfraCustomer{}}
	detail.Device.ID, detail.Device.Name = "odp-1", "ODP-1"
	detail.Device.Type, detail.Device.Status = "odp", "active"
	detail.Device.Latitude, detail.Device.Longitude = -2.5, 101.2
	return detail, f.err
}

func (f *fakeInfraStore) HierarchyInfrastructure(_ context.Context, forceMock bool) (*store.HierarchyData, error) {
	f.hierMock = forceMock
	data := &store.HierarchyData{Mock: forceMock, Links: []store.HierarchyLink{}}
	data.Roots = []store.HierarchyRoot{{ID: "core-server-01",
		Name: "Core Gateway & BGP Server", Type: "server",
		Status: "active", Latitude: -2.5786, Longitude: 101.2185,
		Odcs: []store.HierarchyOdc{}, DirectOdps: []store.HierarchyOdp{}}}
	data.AllNodesCount = 1
	data.Summary.TotalRoots = 1
	return data, f.err
}

type infraFixture struct {
	handler  http.Handler
	store    *fakeInfraStore
	recorder *fakeRecorder
}

func newInfraFixture(t *testing.T) *infraFixture {
	t.Helper()
	guard, recorder := newTestGuard(t, batch2GuardStore())
	fake := &fakeInfraStore{}
	handler := NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:          guard,
		Infrastructure: fake,
		Now: func() time.Time {
			return time.Date(2026, 12, 16, 2, 0, 0, 123_000_000, time.UTC)
		},
	})
	return &infraFixture{handler, fake, recorder}
}

func (f *infraFixture) do(method, target, body, user string) *httptest.ResponseRecorder {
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

func (f *infraFixture) doKey(method, target, body, token string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

var infraEndpoints = []struct{ method, target, body string }{
	{"GET", "/api/infrastructure", ""},
	{"POST", "/api/infrastructure", `{"name":"ODP Baru","type":"odp","latitude":-2.5,"longitude":101.2}`},
	{"PATCH", "/api/infrastructure", `{"id":"odp-1","latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/infrastructure", `{"id":"odp-1","latitude":-2.5,"longitude":101.2}`},
	{"DELETE", "/api/infrastructure?id=odp-1", ""},
	{"GET", "/api/infrastructure/odp-1", ""},
	{"PATCH", "/api/infrastructure/odp-1", `{"latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/infrastructure/odp-1", `{"latitude":-2.5,"longitude":101.2}`},
	{"DELETE", "/api/infrastructure/odp-1", ""},
	{"GET", "/api/infrastructure/odp-1/location", ""},
	{"PATCH", "/api/infrastructure/odp-1/location", `{"latitude":-2.5,"longitude":101.2}`},
	{"PUT", "/api/infrastructure/odp-1/location", `{"latitude":-2.5,"longitude":101.2}`},
	{"POST", "/api/infrastructure/odp-1/location", `{"latitude":-2.5,"longitude":101.2}`},
	{"GET", "/api/infrastructure/hierarchy", ""},
}

func TestInfrastructurePermissionParityQ1(t *testing.T) {
	f := newInfraFixture(t)
	for _, ep := range infraEndpoints {
		if rec := f.do(ep.method, ep.target, ep.body, ""); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
		// Q1 paritas longgar: user/kosong role/null lolos 14/14.
		for _, user := range []string{"user-1", "null-1", "admin-1", "dev-1", "super-1"} {
			if rec := f.do(ep.method, ep.target, ep.body, user); rec.Code != 200 {
				t.Errorf("%s %s %s = %d %s", user, ep.method, ep.target, rec.Code, rec.Body)
			}
		}
		if rec := f.do(ep.method, ep.target, ep.body, "banned-1"); rec.Code != 401 {
			t.Errorf("banned %s %s = %d, want 401", ep.method, ep.target, rec.Code)
		}
	}
	// Api-key read: GET lolos, mutasi 403 termasuk POST location.
	if rec := f.doKey("GET", "/api/infrastructure", "", "noc_readkey"); rec.Code != 200 {
		t.Errorf("key read GET = %d", rec.Code)
	}
	for _, ep := range []struct{ method, target, body string }{
		{"POST", "/api/infrastructure", infraEndpoints[1].body},
		{"POST", "/api/infrastructure/odp-1/location", infraEndpoints[12].body},
		{"DELETE", "/api/infrastructure/odp-1", ""},
	} {
		if rec := f.doKey(ep.method, ep.target, ep.body, "noc_readkey"); rec.Code != 403 ||
			!strings.Contains(rec.Body.String(), "READ_ONLY_API_KEY") {
			t.Errorf("key read %s %s = %d %s", ep.method, ep.target, rec.Code, rec.Body)
		}
	}
	// Api-key write milik user biasa: mutasi lolos (Q1), aktor pemilik.
	if rec := f.doKey("DELETE", "/api/infrastructure/odp-1", "", "noc_writekey"); rec.Code != 200 {
		t.Errorf("key write user DELETE = %d %s", rec.Code, rec.Body)
	}
	if f.store.actor != "user-1" {
		t.Errorf("aktor api-key = %q, want pemilik user-1", f.store.actor)
	}
	// Origin asing mutasi cookie 403 sebelum validasi.
	req := httptest.NewRequest("POST", "/api/infrastructure",
		strings.NewReader(`{rusak`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://jahat.example")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Errorf("origin asing = %d %s", rec.Code, rec.Body)
	}
	// Tanpa WithAudit: audit legacy di store, recorder middleware 0.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit middleware = %d, want 0", len(f.recorder.entries))
	}
}

func TestInfrastructureValidationShapes(t *testing.T) {
	f := newInfraFixture(t)
	cases := []struct {
		method, target, body string
		status               int
		contains             string
	}{
		{"POST", "/api/infrastructure", `null`, 400,
			`"details":{"_errors":["Invalid input: expected object, received null"]}`},
		{"POST", "/api/infrastructure", `{rusak`, 400,
			`"error":"Format data titik perangkat infrastruktur tidak valid."`},
		{"POST", "/api/infrastructure", `{}`, 400,
			`"name":{"_errors":["Nama perangkat wajib diisi."]},"type":{"_errors":["Jenis perangkat harus salah satu dari: router, olt, odp, odc, pole."]},"latitude":{"_errors":["Latitude harus berupa angka numerik valid."]}`},
		{"POST", "/api/infrastructure",
			`{"name":"  ","type":"server","latitude":"-2","longitude":181,"host":5,"routeId":" ","details":[]}`,
			400, `"name":{"_errors":["Nama perangkat tidak boleh kosong."]}`},
		{"POST", "/api/infrastructure",
			`{"name":"` + strings.Repeat("🙂", 101) + `","type":"odp","latitude":91,"longitude":0}`,
			400, `"Nama perangkat maksimal 100 karakter."`},
		{"PATCH", "/api/infrastructure", `{"lat":"abc","lng":""}`, 400,
			`"error":"Koordinat perpindahan perangkat tidak valid."`},
		{"PATCH", "/api/infrastructure/odp-1", `[]`, 400,
			`"error":"Format koordinat perangkat tidak valid.","details":{"_errors":[],"latitude"`},
		{"PATCH", "/api/infrastructure", `{"latitude":1,"longitude":2}`, 400,
			`{"ok":false,"error":"ID perangkat infrastruktur wajib ditentukan."}`},
		{"PATCH", "/api/infrastructure?id=dari-query", `{"latitude":1,"longitude":2}`, 200,
			`"id":"dari-query"`},
		{"PATCH", "/api/infrastructure?id=dari-query", `{"id":"dari-body","latitude":1,"longitude":2}`, 200,
			`"id":"dari-body"`},
		{"PATCH", "/api/infrastructure/odp-1/location",
			`{"lat":" -2.5 ","lng":"0x10","notes":"diabaikan","address":" Jl. X "}`, 200,
			`"latitude":-2.5,"longitude":16`},
		{"DELETE", "/api/infrastructure", ``, 400,
			`{"ok":false,"error":"ID perangkat yang akan dihapus wajib ditentukan."}`},
		{"DELETE", "/api/infrastructure", `{"id":" odp-9 "}`, 200, `"id":"odp-9"`},
		{"DELETE", "/api/infrastructure?id=menang", `{"id":"kalah"}`, 200, `"id":"menang"`},
		{"GET", "/api/infrastructure/hilang", ``, 404,
			`Perangkat infrastruktur dengan ID atau nama 'hilang' tidak ditemukan.`},
		{"GET", "/api/infrastructure/hilang/location", ``, 404, `"ok":false`},
	}
	for _, c := range cases {
		rec := f.do(c.method, c.target, c.body, "user-1")
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.contains) {
			t.Errorf("%s %s %q = %d %s, want %d mengandung %q",
				c.method, c.target, c.body, rec.Code, rec.Body, c.status, c.contains)
		}
	}
	// 100 emoji (code point) lolos.
	rec := f.do("POST", "/api/infrastructure",
		`{"name":"`+strings.Repeat("🙂", 100)+
			`","type":"pole","latitude":0,"longitude":0,"asing":1}`, "user-1")
	if rec.Code != 200 {
		t.Errorf("100 emoji = %d %s", rec.Code, rec.Body)
	}
	// Cap 413 bersarang.
	big := `{"name":"` + strings.Repeat("a", infrastructureBodyCap) +
		`","type":"odp","latitude":0,"longitude":0}`
	rec = f.do("POST", "/api/infrastructure", big, "user-1")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Errorf("cap = %d %s", rec.Code, rec.Body)
	}
	// Content-Type asing diabaikan legacy.
	req := httptest.NewRequest("POST", "/api/infrastructure",
		strings.NewReader(infraEndpoints[1].body))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec2 := httptest.NewRecorder()
	f.handler.ServeHTTP(rec2, req)
	if rec2.Code != 200 {
		t.Errorf("content-type asing = %d %s", rec2.Code, rec2.Body)
	}
}

func TestInfrastructureListQuerySemantics(t *testing.T) {
	f := newInfraFixture(t)
	// Query rusak satu field: semua default, forceMock ikut hilang.
	f.do("GET", "/api/infrastructure?type=foo&limit=5&forceMock=true", "", "user-1")
	if q := f.store.listQuery; q.Type != "all" || q.Limit != 500 || q.ForceMock {
		t.Errorf("query rusak = %+v, want semua default", q)
	}
	f.do("GET", "/api/infrastructure?type=odp&status=active&search=%20ODP%20&limit=0x10&offset=5.0", "", "user-1")
	if q := f.store.listQuery; q.Type != "odp" || q.Search != "ODP" ||
		q.Limit != 16 || q.Offset != 5 {
		t.Errorf("query sah = %+v", q)
	}
	// forceMock longgar list; mode hanya bila forceMock absen.
	for target, want := range map[string]bool{
		"/api/infrastructure?forceMock=TRUE":            true,
		"/api/infrastructure?forceMock=1":               true,
		"/api/infrastructure?forceMock=yes":             false,
		"/api/infrastructure?mode=mock":                 true,
		"/api/infrastructure?forceMock=false&mode=mock": false,
	} {
		f.do("GET", target, "", "user-1")
		if f.store.listQuery.ForceMock != want {
			t.Errorf("%s forceMock=%v want %v", target, f.store.listQuery.ForceMock, want)
		}
	}
	// Detail/hierarchy forceMock persis "true"/mode mock.
	f.do("GET", "/api/infrastructure/odp-1?forceMock=1", "", "user-1")
	if f.store.detailMock {
		t.Errorf("detail forceMock=1 harus false")
	}
	f.do("GET", "/api/infrastructure/odp-1?mode=mock", "", "user-1")
	if !f.store.detailMock {
		t.Errorf("detail mode=mock harus true")
	}
	f.do("GET", "/api/infrastructure/hierarchy?forceMock=true", "", "user-1")
	if !f.store.hierMock {
		t.Errorf("hierarchy forceMock=true harus true")
	}
}

func TestInfrastructureMuxEdgesAndErrorHonest(t *testing.T) {
	f := newInfraFixture(t)
	// Hierarchy method lain 405, hierarchy/location 404 eksplisit.
	if rec := f.do("PATCH", "/api/infrastructure/hierarchy",
		`{"latitude":1,"longitude":2}`, "user-1"); rec.Code != 405 {
		t.Errorf("PATCH hierarchy = %d %s, want 405", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/api/infrastructure/hierarchy/location", "", "user-1"); rec.Code != 404 {
		t.Errorf("GET hierarchy/location = %d, want 404", rec.Code)
	}
	if rec := f.do("POST", "/api/infrastructure/odp-1", `{}`, "user-1"); rec.Code != 405 {
		t.Errorf("POST {id} = %d, want 405", rec.Code)
	}
	// Q3: error store = 500 datar generik, pesan DB tidak bocor.
	f.store.err = errors.New("pq: password authentication failed secret")
	rec := f.do("GET", "/api/infrastructure", "", "user-1")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret") ||
		!strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Errorf("error jujur = %d %s", rec.Code, rec.Body)
	}
	// Tanpa guard: rute tidak terdaftar.
	handler := NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Infrastructure: &fakeInfraStore{},
	})
	req := httptest.NewRequest("GET", "/api/infrastructure", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req)
	if rec2.Code != 404 {
		t.Errorf("tanpa guard = %d, want 404", rec2.Code)
	}
	// Bentuk sukses create 200 + pesan persis.
	f.store.err = nil
	rec = f.do("POST", "/api/infrastructure", infraEndpoints[1].body, "user-1")
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || body["message"] !=
		"Titik perangkat 'ODP Baru' (ODP) berhasil ditambahkan." {
		t.Errorf("create = %d %s", rec.Code, rec.Body)
	}
}

// Id teks bebas ber-titik dari proxy (titik %2E tunggal) harus
// terbaca PathValue persis "titik.satu" di detail/location/move/
// delete; bentuk dobel-encode lama terbaca "%2E" literal.
func TestInfrastructureDottedIDPathDecoding(t *testing.T) {
	f := newInfraFixture(t)
	if rec := f.do("GET", "/api/infrastructure/titik%2Esatu", "", "user-1"); rec.Code != 200 || f.store.detailID != "titik.satu" {
		t.Errorf("detail titik = %d id=%q, want 200 titik.satu", rec.Code, f.store.detailID)
	}
	if rec := f.do("GET", "/api/infrastructure/titik%2Esatu/location", "", "user-1"); rec.Code != 200 || f.store.detailID != "titik.satu" {
		t.Errorf("location titik = %d id=%q, want 200 titik.satu", rec.Code, f.store.detailID)
	}
	if rec := f.do("PATCH", "/api/infrastructure/titik%2Esatu",
		`{"latitude":-2.64,"longitude":101.28}`, "user-1"); rec.Code != 200 || f.store.moveID != "titik.satu" {
		t.Errorf("move titik = %d id=%q, want 200 titik.satu", rec.Code, f.store.moveID)
	}
	if rec := f.do("DELETE", "/api/infrastructure/titik%2Esatu", "", "user-1"); rec.Code != 200 || f.store.deletedID != "titik.satu" {
		t.Errorf("delete titik = %d id=%q, want 200 titik.satu", rec.Code, f.store.deletedID)
	}
	// Id literal "%2E"/"%2E%2E" (proxy mengirim %252E...) tetap literal,
	// dan "hierarchy.location" bukan rute hierarchy/location.
	for target, want := range map[string]string{
		"/api/infrastructure/%252E":                "%2E",
		"/api/infrastructure/%252E%252E":           "%2E%2E",
		"/api/infrastructure/hierarchy%2Elocation": "hierarchy.location",
		"/api/infrastructure/%2E%2E%2Ftitik":       "../titik",
		"/api/infrastructure/router-11111111-1111": "router-11111111-1111",
	} {
		if rec := f.do("GET", target, "", "user-1"); rec.Code != 200 || f.store.detailID != want {
			t.Errorf("GET %s = %d id=%q, want 200 %q", target, rec.Code, f.store.detailID, want)
		}
	}
}
