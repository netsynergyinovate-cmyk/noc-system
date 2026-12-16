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

	"noc-isp/backend/internal/deviceprobe"
	"noc-isp/backend/internal/store"
)

type fakeDevicesStore struct {
	routers   []store.RouterDevice
	olts      []store.OltDevice
	status    *store.DevicesStatus
	relations []store.DeviceRelationDetail
	tree      []*store.HierarchyNode
	err       error
	treeErr   error
	created   *store.CreateRelationInput
	updated   *store.UpdateRelationInput
	deletedID string
	saved     []store.TestResultRow
	saveErr   error
	result    *store.RelationResult
}

func (f *fakeDevicesStore) ListDevices(context.Context) ([]store.RouterDevice, []store.OltDevice, error) {
	return f.routers, f.olts, f.err
}
func (f *fakeDevicesStore) DevicesStatus(context.Context, time.Time) (*store.DevicesStatus, error) {
	return f.status, f.err
}
func (f *fakeDevicesStore) ListRelations(context.Context, store.RelationFilter) ([]store.DeviceRelationDetail, error) {
	return f.relations, f.err
}
func (f *fakeDevicesStore) CreateRelation(_ context.Context, in store.CreateRelationInput) (*store.RelationResult, error) {
	f.created = &in
	if f.result != nil {
		return f.result, f.err
	}
	rel := store.DeviceRelation{ID: "rel-1", ParentID: in.ParentID, ChildID: in.ChildID,
		RelationType: in.RelationType, ParentPort: in.ParentPort, ChildPort: in.ChildPort,
		Status: in.Status, Details: in.Details,
		CreatedAt: time.Unix(1_800_000_000, 0), UpdatedAt: time.Unix(1_800_000_000, 0)}
	if rel.Details == nil {
		rel.Details = json.RawMessage(`{}`)
	}
	return &store.RelationResult{Relation: &rel,
		Message: "Relasi " + in.RelationType + " antara 'Induk' dan 'Anak' berhasil disimpan."}, f.err
}
func (f *fakeDevicesStore) UpdateRelation(_ context.Context, id string, in store.UpdateRelationInput) (*store.RelationResult, error) {
	f.updated = &in
	if f.result != nil {
		return f.result, f.err
	}
	rel := store.DeviceRelation{ID: id, ParentID: "p", ChildID: "c",
		RelationType: "hierarchy", Status: "active", Details: json.RawMessage(`{}`),
		CreatedAt: time.Unix(1_800_000_000, 0), UpdatedAt: time.Unix(1_800_000_000, 0)}
	return &store.RelationResult{Relation: &rel,
		Message: "Relasi '" + id + "' berhasil diperbarui."}, f.err
}
func (f *fakeDevicesStore) DeleteRelation(_ context.Context, id string) (*store.RelationResult, error) {
	f.deletedID = id
	if f.result != nil {
		return f.result, f.err
	}
	rel := store.DeviceRelation{ID: id, ParentID: "p", ChildID: "c",
		RelationType: "hierarchy", Status: "active"}
	return &store.RelationResult{Relation: &rel,
		Message: "Relasi '" + id + "' berhasil dihapus."}, f.err
}
func (f *fakeDevicesStore) HierarchyTree(context.Context, string) ([]*store.HierarchyNode, error) {
	if f.treeErr != nil {
		return nil, f.treeErr
	}
	return f.tree, f.err
}
func (f *fakeDevicesStore) SaveTestResult(_ context.Context, row store.TestResultRow) error {
	f.saved = append(f.saved, row)
	return f.saveErr
}

type fakeProber struct {
	calls  int
	result deviceprobe.Result
	last   deviceprobe.Request
}

func (f *fakeProber) Probe(_ context.Context, req deviceprobe.Request) deviceprobe.Result {
	f.calls++
	f.last = req
	return f.result
}

type fakeAlignmentStore struct {
	actor  string
	runs   []store.AlignmentRunRow
	runErr error
	report store.AlignmentReport
	steps  []any
	calls  int
}

func (f *fakeAlignmentStore) ActorName(context.Context, string) string { return f.actor }
func (f *fakeAlignmentStore) RecentRuns(context.Context) ([]store.AlignmentRunRow, error) {
	return f.runs, f.runErr
}
func (f *fakeAlignmentStore) RunAlignment(_ context.Context, actor string, steps []any) store.AlignmentReport {
	f.calls++
	f.steps = steps
	report := f.report
	report.Actor = actor
	if report.Steps == nil {
		report.Steps = []store.AlignmentStepResult{}
	}
	if report.ExecutedAt.IsZero() {
		report.ExecutedAt = time.Unix(1_800_000_000, 0)
	}
	return report
}

type batch4Fixture struct {
	handler   http.Handler
	devices   *fakeDevicesStore
	alignment *fakeAlignmentStore
	prober    *fakeProber
	recorder  *fakeRecorder
}

func newBatch4Fixture(t *testing.T) *batch4Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, &fakeGuardStore{
		users: map[string]*store.GuardUser{
			"admin-1": {ID: "admin-1", RawRole: rolePtr("admin")},
			"user-1":  {ID: "user-1", RawRole: rolePtr("user")},
			"dev-1":   {ID: "dev-1", RawRole: rolePtr("developer")},
			"super-1": {ID: "super-1", RawRole: rolePtr("superadmin")},
			"kosong":  {ID: "kosong", RawRole: rolePtr("")},
			"null-1":  {ID: "null-1", RawRole: nil},
			"banned":  {ID: "banned", RawRole: rolePtr("admin"), Banned: true},
		},
		keys: map[string]*store.APIKeyRecord{},
	})
	base := time.Date(2026, 12, 15, 10, 0, 0, 123_000_000, time.UTC)
	devices := &fakeDevicesStore{
		routers: []store.RouterDevice{{ID: "r1", Name: "Router A", Host: "10.0.0.1",
			Username: "admin", Status: "aktif", CreatedAt: base}},
		olts: []store.OltDevice{{ID: "o1", Name: "OLT A", Host: "10.0.0.2",
			Brand: "hsgq", Driver: "hsgq-telnet", Username: "admin", Status: "aktif",
			CreatedAt: base, PonPortCount: 8, OnuTotal: 10, OnuOnline: 7}},
		status: &store.DevicesStatus{
			Routers: []store.DeviceStatusItem{{ID: "r1", Name: "Router A",
				Host: "10.0.0.1", Status: "aktif", Reachability: "unknown"}},
			Olts: []store.DeviceStatusItem{},
			Summary: store.DevicesStatusSummary{TotalRouters: 1, TotalDevices: 1,
				CheckedAt: base},
		},
		relations: []store.DeviceRelationDetail{},
		tree:      []*store.HierarchyNode{},
	}
	alignment := &fakeAlignmentStore{actor: "Operator Uji",
		report: store.AlignmentReport{Success: true}}
	latency := 12
	statusCode := 200
	prober := &fakeProber{result: deviceprobe.Result{
		OK: true, Status: "connected", Code: "OK", StatusCode: &statusCode,
		Message:   "Sukses: koneksi ke router (simulator) berhasil.",
		LatencyMs: &latency, EndpointTested: "GET http://10.0.0.1:80/rest/system/resource",
		Timestamp:  1_800_000_000,
		Data:       deviceprobe.OrderedMap{{Key: "version", Value: "7.14 (stable)"}},
		ProbedHost: "10.0.0.1", ProbedPort: 80, ParsedOK: true,
	}}
	handler := NewHandler(Options{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:        guard,
		Devices:      devices,
		Alignment:    alignment,
		DeviceProber: prober,
		Now:          func() time.Time { return base },
	})
	return &batch4Fixture{handler, devices, alignment, prober, recorder}
}

func (f *batch4Fixture) do(method, target, body, user string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+sessionJWT(user))
		req.Header.Set("Origin", guardTestOrigin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestDevicesPermissionMatrix(t *testing.T) {
	f := newBatch4Fixture(t)
	gets := []string{"/api/devices", "/api/devices/status",
		"/api/devices/hierarchy/tree", "/api/devices/relations",
		"/api/alignment", "/api/alignment/status"}
	for _, path := range gets {
		if rec := f.do("GET", path, "", ""); rec.Code != 401 {
			t.Errorf("anon GET %s = %d, want 401", path, rec.Code)
		}
		// Permission longgar apa adanya: user/kosong/null lolos.
		for _, user := range []string{"user-1", "kosong", "null-1", "admin-1"} {
			if rec := f.do("GET", path, "", user); rec.Code != 200 {
				t.Errorf("%s GET %s = %d body=%s", user, path, rec.Code, rec.Body)
			}
		}
		if rec := f.do("GET", path, "", "banned"); rec.Code != 401 {
			t.Errorf("banned GET %s = %d, want 401", path, rec.Code)
		}
	}
	// Mutasi relations + alignment: user boleh (Q2 dicatat).
	if rec := f.do("POST", "/api/devices/relations",
		`{"parentId":"p","childId":"c"}`, "user-1"); rec.Code != 201 {
		t.Errorf("user POST relations = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("PATCH", "/api/devices/relations/rel-1", `{}`, "user-1"); rec.Code != 200 {
		t.Errorf("user PATCH relations = %d", rec.Code)
	}
	if rec := f.do("DELETE", "/api/devices/relations/rel-1", "", "user-1"); rec.Code != 200 {
		t.Errorf("user DELETE relations = %d", rec.Code)
	}
	if rec := f.do("POST", "/api/alignment", `{"steps":[]}`, "user-1"); rec.Code != 200 {
		t.Errorf("user POST alignment = %d", rec.Code)
	}
	// Test: hanya router:manage; user 403 + nol dial.
	before := f.prober.calls
	if rec := f.do("POST", "/api/devices/test",
		`{"type":"mikrotik","host":"10.0.0.1","mode":"simulator"}`, "user-1"); rec.Code != 403 {
		t.Errorf("user POST test = %d, want 403", rec.Code)
	}
	if f.prober.calls != before {
		t.Errorf("prober dipanggil tanpa permission")
	}
	for _, user := range []string{"admin-1", "dev-1", "super-1"} {
		if rec := f.do("POST", "/api/devices/test",
			`{"type":"mikrotik","host":"10.0.0.1","mode":"simulator"}`, user); rec.Code != 200 {
			t.Errorf("%s POST test = %d %s", user, rec.Code, rec.Body)
		}
	}
	// Origin asing mutasi menang atas permission.
	req := httptest.NewRequest("POST", "/api/devices/test",
		strings.NewReader(`{"type":"mikrotik","host":"10.0.0.1"}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	req.Header.Set("Origin", "https://jahat.example")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "FORBIDDEN_ORIGIN") {
		t.Errorf("origin asing = %d %s", rec.Code, rec.Body)
	}
}

func TestDevicesAuditCounts(t *testing.T) {
	f := newBatch4Fixture(t)
	f.do("GET", "/api/devices", "", "user-1")
	f.do("POST", "/api/devices/relations", `{"parentId":"p","childId":"c","details":{"rahasia":"x"}}`, "user-1")
	f.do("PATCH", "/api/devices/relations/rel-1", `{"status":"standby"}`, "user-1")
	f.do("DELETE", "/api/devices/relations/rel-1", "", "user-1")
	f.do("POST", "/api/devices/test", `{"type":"mikrotik","host":"10.0.0.1","mode":"simulator","username":"admin","password":"s3cret"}`, "admin-1")
	// Gagal validasi: nol audit baru.
	f.do("POST", "/api/devices/relations", `{}`, "user-1")
	f.do("POST", "/api/devices/test", `{"type":"x"}`, "admin-1")
	if len(f.recorder.entries) != 4 {
		t.Fatalf("audit = %d, want 4: %+v", len(f.recorder.entries), f.recorder.entries)
	}
	actions := []string{"devices.relations.create", "devices.relations.update",
		"devices.relations.delete", "devices.test"}
	for i, want := range actions {
		if f.recorder.entries[i].Action != want {
			t.Errorf("audit[%d] = %s, want %s", i, f.recorder.entries[i].Action, want)
		}
	}
	detail, _ := json.Marshal(f.recorder.entries[0].Detail)
	if strings.Contains(string(detail), "rahasia") || strings.Contains(string(detail), "details") {
		t.Errorf("audit relations memuat details: %s", detail)
	}
	detail, _ = json.Marshal(f.recorder.entries[3].Detail)
	if strings.Contains(string(detail), "s3cret") || strings.Contains(string(detail), "admin") {
		t.Errorf("audit test memuat kredensial: %s", detail)
	}
	if len(f.devices.saved) != 1 || f.devices.saved[0].Host != "10.0.0.1" {
		t.Errorf("riwayat uji = %+v", f.devices.saved)
	}
	// Alignment: tanpa WithAudit tambahan (audit service di store).
	before := len(f.recorder.entries)
	f.do("POST", "/api/alignment", `{}`, "user-1")
	if len(f.recorder.entries) != before {
		t.Errorf("alignment audit middleware dobel")
	}
}

func TestRelationsValidationShapes(t *testing.T) {
	f := newBatch4Fixture(t)
	cases := []struct {
		method, target, body string
		status               int
		contains             string
	}{
		{"POST", "/api/devices/relations", `{}`, 400,
			`{"error":"Data relasi perangkat tidak valid.","details":{"_errors":[],"parentId":{"_errors":["ID perangkat induk (parent) wajib diisi."]},"childId":{"_errors":["ID perangkat anak (child) wajib diisi."]}}}`},
		{"POST", "/api/devices/relations", `{"parentId":" a ","childId":"a"}`, 400,
			"self-reference dilarang"},
		{"POST", "/api/devices/relations", `[]`, 400,
			`"Invalid input: expected object, received array"`},
		{"POST", "/api/devices/relations", `{rusak`, 500,
			`{"error":"Gagal menyimpan relasi perangkat.","message":"Expected property name or '}' in JSON at position 1 (line 1 column 2)"}`},
		{"POST", "/api/devices/relations", ``, 500,
			`"message":"Unexpected end of JSON input"`},
		{"PATCH", "/api/devices/relations/rel-1", `{"relationType":"x"}`, 400,
			`Invalid option: expected one of \"hierarchy\"|\"feeder\"|\"backup\"|\"distribution\"`},
		{"GET", "/api/devices/relations?relationType=x&status=y", ``, 400,
			`{"error":"Parameter filter relasi tidak valid.","details":{"_errors":[],"relationType":`},
	}
	for _, c := range cases {
		rec := f.do(c.method, c.target, c.body, "user-1")
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.contains) {
			t.Errorf("%s %s %q = %d %s, want %d mengandung %q",
				c.method, c.target, c.body, rec.Code, rec.Body, c.status, c.contains)
		}
	}
	// Port code point: 100 emoji lolos, 101 gagal.
	emoji100 := strings.Repeat("🙂", 100)
	body := `{"parentId":"p","childId":"c","parentPort":"` + emoji100 + `"}`
	if rec := f.do("POST", "/api/devices/relations", body, "user-1"); rec.Code != 201 {
		t.Errorf("port 100 emoji = %d %s", rec.Code, rec.Body)
	}
	body = `{"parentId":"p","childId":"c","parentPort":"` + emoji100 + `🙂"}`
	if rec := f.do("POST", "/api/devices/relations", body, "user-1"); rec.Code != 400 {
		t.Errorf("port 101 emoji = %d", rec.Code)
	}
	// Default hierarchy/active + trim.
	f.do("POST", "/api/devices/relations", `{"parentId":" p ","childId":" c "}`, "user-1")
	if f.devices.created.ParentID != "p" || f.devices.created.RelationType != "hierarchy" ||
		f.devices.created.Status != "active" {
		t.Errorf("default/trim = %+v", f.devices.created)
	}
	// PATCH port null = hapus (pointer ke nil).
	f.do("PATCH", "/api/devices/relations/rel-1", `{"parentPort":null}`, "user-1")
	if f.devices.updated.ParentPort == nil || *f.devices.updated.ParentPort != nil {
		t.Errorf("patch port null = %+v", f.devices.updated.ParentPort)
	}
	// Cap 256 KiB -> 413 bersarang.
	big := `{"parentId":"p","childId":"c","details":{"x":"` + strings.Repeat("a", 300_000) + `"}}`
	rec := f.do("POST", "/api/devices/relations", big, "user-1")
	if rec.Code != 413 || !strings.Contains(rec.Body.String(), "PAYLOAD_TOO_LARGE") {
		t.Errorf("cap devices = %d %s", rec.Code, rec.Body)
	}
}

func TestDevicesTestValidationAndWrapper(t *testing.T) {
	f := newBatch4Fixture(t)
	// Content-Type wajib JSON (415), JSON rusak 400, zod 422 tanpa details.
	req := httptest.NewRequest("POST", "/api/devices/test", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", guardTestOrigin)
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 415 {
		t.Errorf("content-type = %d", rec.Code)
	}
	if rec := f.do("POST", "/api/devices/test", `{rusak`, "admin-1"); rec.Code != 400 {
		t.Errorf("json rusak = %d", rec.Code)
	}
	for _, body := range []string{
		`{"type":"mikrotik"}`, `{"type":"x","host":"h"}`,
		`{"type":"olt","host":"h","port":0}`,
		`{"type":"olt","host":"h","port":1.5}`,
		`{"type":"olt","host":"h","asing":1}`,
		`{"type":"olt","host":"h","mode":"x"}`,
	} {
		rec := f.do("POST", "/api/devices/test", body, "admin-1")
		if rec.Code != 422 || strings.Contains(rec.Body.String(), "details") {
			t.Errorf("validasi %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	// brand/driver diterima lalu dibuang; port wrapper eksplisit menang
	// untuk riwayat, host tertanam diteruskan mentah ke prober.
	rec = f.do("POST", "/api/devices/test",
		`{"type":"olt","host":"olt.lan:9999","port":80,"brand":"hsgq","driver":"x","mode":"simulator"}`,
		"admin-1")
	if rec.Code != 200 {
		t.Fatalf("test wrapper = %d %s", rec.Code, rec.Body)
	}
	if f.prober.last.Port != 80 || f.prober.last.Host != "olt.lan:9999" {
		t.Errorf("prober req = %+v", f.prober.last)
	}
	saved := f.devices.saved[len(f.devices.saved)-1]
	if saved.Host != "olt.lan" || saved.Port != 80 {
		t.Errorf("riwayat wrapper = %+v", saved)
	}
	if !strings.HasPrefix(rec.Body.String(), `{"success":true,"data":{"ok":true,`) ||
		!strings.HasSuffix(rec.Body.String(), `,"type":"olt","mode":"simulator"}}`) {
		t.Errorf("bentuk respons test = %s", rec.Body)
	}
	// Gagal simpan riwayat ditelan, tetap 200.
	f.devices.saveErr = errors.New("db mati")
	if rec := f.do("POST", "/api/devices/test",
		`{"type":"olt","host":"olt.lan","mode":"simulator"}`, "admin-1"); rec.Code != 200 {
		t.Errorf("gagal simpan riwayat = %d", rec.Code)
	}
}

func TestTreeCycleAndListShapes(t *testing.T) {
	f := newBatch4Fixture(t)
	rec := f.do("GET", "/api/devices", "", "user-1")
	if !strings.Contains(rec.Body.String(), `"ponPortCount":8`) ||
		strings.Contains(rec.Body.String(), "password") {
		t.Errorf("list devices = %s", rec.Body)
	}
	f.devices.treeErr = store.ErrHierarchyCycle
	rec = f.do("GET", "/api/devices/hierarchy/tree?rootId=siklus", "", "user-1")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(),
		"Converting circular structure to JSON") {
		t.Errorf("tree siklus = %d %s", rec.Code, rec.Body)
	}
	// Method lain Go-direct 405.
	if rec := f.do("POST", "/api/devices", `{}`, "admin-1"); rec.Code != 405 {
		t.Errorf("POST /api/devices = %d, want 405", rec.Code)
	}
}

func TestBatch4RegistrationWithoutGuard(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewHandler(Options{Logger: logger,
		Devices: &fakeDevicesStore{}, Alignment: &fakeAlignmentStore{}})
	for _, path := range []string{"/api/devices", "/api/alignment"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 404 {
			t.Errorf("tanpa guard %s = %d, want 404", path, rec.Code)
		}
	}
}
