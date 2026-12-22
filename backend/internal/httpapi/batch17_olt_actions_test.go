package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

// Batch 17 handler Jalur A 11 endpoint: matriks guard
// cpe:manage 7 + router:manage 4, validasi, shaping/error
// mesin fake, plan/summary sync-names, unbind, ont-web,
// probe fake + SSRF discover, audit persis, stub 405 +
// literal-vs-wildcard, canary secret absen log/respons.

const (
	b17OltID      = "550e8400-e29b-41d4-a716-446655440201"
	b17OnuID      = "550e8400-e29b-41d4-a716-446655440202"
	b17Onu2ID     = "550e8400-e29b-41d4-a716-446655440203"
	b17CustomerID = "550e8400-e29b-41d4-a716-446655440204"
	b17MissingID  = "550e8400-e29b-41d4-a716-446655440299"
)

var b17Now = time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)

type fakeOltActionsStore struct {
	err          error
	syncDescErr  error
	applyErr     error
	deleted      []string
	audits       []string
	auditDetails []any
	records      []store.DeviceTestRecord
	touched      []string
	syncDesc     []string
	appliedItems []store.NameSyncItem
	appliedSaved bool
	probeRow     *store.OltProbeRow
}

func (f *fakeOltActionsStore) OltExists(_ context.Context, id string) (bool, error) {
	return id != b17MissingID, f.err
}
func (f *fakeOltActionsStore) NamePlanData(context.Context, string) ([]store.NamePlanRow, []store.BillingInfoRow, error) {
	rows := []store.NamePlanRow{
		{OnuID: b17OnuID, Pon: 1, Onu: 2, CurrentName: strPtr("1101-LAMA"),
			SerialNumber: strPtr("AA:BB:CC:DD:EE:01"), Status: "online",
			CustomerID: b17CustomerID, CustomerName: "Sintetis Baru",
			PppoeUsername: "17060001101@runsnet.id"},
		{OnuID: b17Onu2ID, Pon: 1, Onu: 3, CurrentName: strPtr("1102-Sama"),
			SerialNumber: strPtr("AA:BB:CC:DD:EE:02"), Status: "online",
			CustomerID: b17CustomerID, CustomerName: "Sama",
			PppoeUsername: "17060001102@runsnet.id"},
	}
	billing := []store.BillingInfoRow{
		// Connectivity nil = runsnet_customers.connectivity NULL (M1).
		{CustID: "17060001101", Name: "Sintetis Baru", Status: "Aktif"},
	}
	return rows, billing, f.err
}
func (f *fakeOltActionsStore) SyncDescriptionDB(_ context.Context, _ string, _, _ int, d string) error {
	f.syncDesc = append(f.syncDesc, d)
	return f.syncDescErr
}
func (f *fakeOltActionsStore) ApplyNameSync(_ context.Context, _, _ string, saved bool, items []store.NameSyncItem) error {
	f.appliedSaved, f.appliedItems = saved, items
	return f.applyErr
}
func (f *fakeOltActionsStore) StaleInputs(context.Context) ([]store.StaleOnuInput, error) {
	since := b17Now.Add(-40 * 24 * time.Hour)
	return []store.StaleOnuInput{
		{ID: b17OnuID, OltID: b17OltID, PonIndex: 1, OnuIndex: 2,
			Description: strPtr("1101-LAMA"), SerialNumber: strPtr("AA:BB:CC:DD:EE:01"),
			Status: "offline", OfflineSince: &since,
			CustomerPppoe: strPtr("17060001101@runsnet.id")},
		{ID: b17Onu2ID, OltID: b17OltID, PonIndex: 1, OnuIndex: 3,
			Description: strPtr("1101-BARU"), SerialNumber: strPtr("AA:BB:CC:DD:EE:02"),
			Status: "online", CustomerPppoe: strPtr("17060001101@runsnet.id")},
	}, f.err
}
func (f *fakeOltActionsStore) DeleteOnu(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return f.err
}
func (f *fakeOltActionsStore) RecordAuditService(_ context.Context, _, action, target string, detail any) error {
	f.audits = append(f.audits, action+" "+target)
	f.auditDetails = append(f.auditDetails, detail)
	return nil
}
func (f *fakeOltActionsStore) OltProbeByID(_ context.Context, id string, _ bool) (*store.OltProbeRow, error) {
	if id == b17MissingID {
		return nil, f.err
	}
	if f.probeRow != nil {
		row := *f.probeRow
		row.ID = id
		return &row, f.err
	}
	return &store.OltProbeRow{ID: id, Name: "OLT Sintetis",
		Host: "10.0.0.2", Driver: "hsgq-telnet", Username: "admin",
		Password: "canary-sandi-olt"}, f.err
}
func (f *fakeOltActionsStore) ActorLabel(context.Context, string) (string, error) {
	return "Admin Sintetis", nil
}
func (f *fakeOltActionsStore) SaveDeviceTest(_ context.Context, r store.DeviceTestRecord) error {
	f.records = append(f.records, r)
	return nil
}
func (f *fakeOltActionsStore) TouchOltLastSeen(_ context.Context, id string, _ time.Time) error {
	f.touched = append(f.touched, id)
	return nil
}

type fakeOltMachine struct {
	results map[string]oltMachineResult
	calls   []string
}

func (f *fakeOltMachine) result(name string) oltMachineResult {
	f.calls = append(f.calls, name)
	if r, ok := f.results[name]; ok {
		return r
	}
	return oltMachineResult{Status: 200, Body: map[string]any{
		"ok": true, "message": "mesin ok", "description": "1101-BARU",
		"changed": true, "informing": false, "host": "172.16.0.9",
		"wanChanged": false, "wanNote": "", "fields": "dibuang",
		"model": "dibuang", "acsUrl": "dibuang",
		"saved": true,
		"results": []any{map[string]any{"pon": float64(1),
			"onu": float64(2), "name": "1101-Sintetis Baru", "ok": true}},
	}}
}
func (f *fakeOltMachine) Bind(context.Context, string, string, int, int) oltMachineResult {
	return f.result("bind")
}
func (f *fakeOltMachine) Reboot(context.Context, string, string, int, int) oltMachineResult {
	return f.result("reboot")
}
func (f *fakeOltMachine) Description(context.Context, string, string, int, int, string) oltMachineResult {
	return f.result("description")
}
func (f *fakeOltMachine) Names(context.Context, string, string, []oltNameItemIn) oltMachineResult {
	return f.result("names")
}
func (f *fakeOltMachine) Unbind(context.Context, string, string, int, int, string) oltMachineResult {
	return f.result("unbind")
}
func (f *fakeOltMachine) OntWebTr069(context.Context, string, map[string]any) oltMachineResult {
	return f.result("ontweb")
}

type b17Fixture struct {
	handler  http.Handler
	store    *fakeOltActionsStore
	machine  *fakeOltMachine
	recorder *fakeRecorder
	logs     *bytes.Buffer
}

func newB17Fixture(t *testing.T, guardStore *fakeGuardStore) *b17Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, guardStore)
	fake := &fakeOltActionsStore{}
	machine := &fakeOltMachine{results: map[string]oltMachineResult{}}
	logs := &bytes.Buffer{}
	probe := &oltProber{
		Ping: func(context.Context, string, int) pingResult {
			return pingResult{OK: true, LatencyMs: 3}
		},
		TelnetLogin: func(context.Context, string, string, string) telnetLoginResult {
			return telnetLoginResult{OK: true, Code: "OK",
				Message: "Login ke OLT berhasil.", LatencyMs: 9}
		},
		HTTPTest: func(_ context.Context, host string, _ int, _, _, mode string) (hsgqHTTPResult, error) {
			if strings.Contains(host, "buruk") {
				return hsgqHTTPResult{}, &invalidHostError{"Host tidak boleh memuat path."}
			}
			data := store.NewObj()
			data.Set("model", "HSGQ-SINTETIS")
			return hsgqHTTPResult{OK: true, LatencyMs: 7,
				Message: "Koneksi ke OLT berhasil.", Data: data}, nil
		},
		ResolveScan: func(_ context.Context, host string) (string, error) {
			if host == "127.0.0.1" {
				return "", errors.New("Alamat ini tidak boleh dipindai (loopback, link-local, atau multicast).")
			}
			return "10.0.0.2", nil
		},
		Scan: func(context.Context, string) scanResult {
			return scanResult{
				Telnet:    []scanTelnetPort{{Port: 2323, Banner: "HSGQ Operating System"}},
				OtherOpen: []int{80}}
		},
	}
	h := NewHandler(Options{
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
		Guard:  guard, OltActions: fake, OltActionMachine: machine,
		OltProber: probe, Now: func() time.Time { return b17Now },
	})
	return &b17Fixture{h, fake, machine, recorder, logs}
}

func b17Do(h http.Handler, method, target, auth, body, contentType string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Origin", guardTestOrigin)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var b17Paths = []struct {
	method, path, body, ct string
}{
	{"POST", "/api/olts/" + b17OltID + "/onus/1/2/description", `{"description":"1101-BARU"}`, ""},
	{"POST", "/api/olts/" + b17OltID + "/onus/1/2/reboot", "", ""},
	{"POST", "/api/olts/" + b17OltID + "/onus/1/2/tr069-bind", "", ""},
	{"GET", "/api/olts/" + b17OltID + "/sync-names", "", ""},
	{"POST", "/api/olts/" + b17OltID + "/sync-names", `{}`, "application/json"},
	{"POST", "/api/olts/" + b17OltID + "/ping", "", ""},
	{"POST", "/api/olts/" + b17OltID + "/test", "", ""},
	{"POST", "/api/olts/discover-port", `{"host":"10.0.0.2"}`, "application/json"},
	{"POST", "/api/olts/test", `{"host":"10.0.0.2","username":"admin","password":"canary-sandi-pemanggil","driver":"hsgq-telnet"}`, "application/json"},
	{"POST", "/api/onus/" + b17OnuID + "/unbind", `{}`, "application/json"},
	{"POST", "/api/ont-web/tr069", `{"host":"172.16.0.9"}`, ""},
}

func TestBatch17GuardMatrix11(t *testing.T) {
	if len(b17Paths) != 11 {
		t.Fatalf("path = %d, want 11", len(b17Paths))
	}
	fx := newB17Fixture(t, batch8GuardStore())
	for _, p := range b17Paths {
		if rec := b17Do(fx.handler, p.method, p.path, "", p.body, p.ct); rec.Code != 401 {
			t.Errorf("anon %s %s = %d, want 401", p.method, p.path, rec.Code)
		}
		if rec := b17Do(fx.handler, p.method, p.path, sessionJWT("banned"), p.body, p.ct); rec.Code != 401 {
			t.Errorf("banned %s = %d, want 401", p.path, rec.Code)
		}
		if rec := b17Do(fx.handler, p.method, p.path, sessionJWT("user-1"), p.body, p.ct); rec.Code != 403 {
			t.Errorf("user %s = %d %s, want 403", p.path, rec.Code, rec.Body)
		}
		rec := b17Do(fx.handler, p.method, p.path, sessionJWT("admin-1"), p.body, p.ct)
		if rec.Code != 200 {
			t.Errorf("admin %s %s = %d %s, want 200", p.method, p.path, rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s cache = %q", p.path, rec.Header().Get("Cache-Control"))
		}
		if strings.Contains(rec.Body.String(), "canary-sandi") {
			t.Errorf("canary sandi bocor respons %s: %s", p.path, rec.Body)
		}
	}
	// Permission sebelum validasi.
	for _, path := range []string{
		"/api/olts/bukan-uuid/onus/0/0/reboot",
		"/api/olts/bukan-uuid/sync-names",
		"/api/onus/bukan-uuid/unbind",
	} {
		if rec := b17Do(fx.handler, "POST", path, sessionJWT("user-1"), `{}`, "application/json"); rec.Code != 403 {
			t.Errorf("user %s = %d, want 403 permission dulu", path, rec.Code)
		}
	}
	// Api-key read: POST 403 READ_ONLY, GET sync-names pemilik
	// admin lolos (Q1 PII), pemilik user 403.
	for _, owner := range []string{"user", "admin"} {
		fake, token := apiKeyStore("read", rolePtr(owner), nil)
		fx2 := newB17Fixture(t, fake)
		wantGet := 403
		if owner == "admin" {
			wantGet = 200
		}
		if rec := b17Do(fx2.handler, "GET", "/api/olts/"+b17OltID+"/sync-names", token, "", ""); rec.Code != wantGet {
			t.Errorf("api-key read %s GET sync = %d, want %d", owner, rec.Code, wantGet)
		}
		if rec := b17Do(fx2.handler, "POST", "/api/olts/"+b17OltID+"/onus/1/2/reboot", token, "", ""); rec.Code != 403 {
			t.Errorf("api-key read %s POST reboot = %d, want 403", owner, rec.Code)
		}
	}
	// Api-key read-write pemilik admin lolos aksi (Q3).
	fake, token := apiKeyStore("read-write", rolePtr("admin"), nil)
	fx3 := newB17Fixture(t, fake)
	if rec := b17Do(fx3.handler, "POST", "/api/olts/"+b17OltID+"/onus/1/2/reboot", token, "", ""); rec.Code != 200 {
		t.Errorf("api-key read-write reboot = %d %s", rec.Code, rec.Body)
	}
	// Origin asing sesi POST = 403.
	req := httptest.NewRequest("POST", "/api/olts/"+b17OltID+"/ping", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("admin-1"))
	req.Header.Set("Origin", "https://asing.example.test")
	rec := httptest.NewRecorder()
	fx.handler.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("origin asing = %d, want 403", rec.Code)
	}
	if strings.Contains(fx.logs.String(), "canary-sandi") {
		t.Errorf("canary sandi bocor log: %s", fx.logs)
	}
}

func TestBatch17ActionsValidationShapingAudit(t *testing.T) {
	fx := newB17Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	base := "/api/olts/" + b17OltID + "/onus/"
	// Param: uuid 422, pon 0/-1/1.5/7digit 422, 001 sah.
	for _, path := range []string{
		"/api/olts/bukan-uuid/onus/1/2/reboot", base + "0/2/reboot",
		base + "1/1234567/reboot", base + "1.5/2/reboot",
	} {
		if rec := b17Do(fx.handler, "POST", path, admin, "", ""); rec.Code != 422 {
			t.Errorf("%s = %d %s, want 422", path, rec.Code, rec.Body)
		}
	}
	if rec := b17Do(fx.handler, "POST", base+"001/002/reboot", admin, "", ""); rec.Code != 200 {
		t.Errorf("001/002 reboot = %d %s", rec.Code, rec.Body)
	}
	// Description: JSON rusak 400 khas, schema 400, field asing
	// diabaikan, sinkron DB, audit cpe-changed 2xx saja.
	if rec := b17Do(fx.handler, "POST", base+"1/2/description", admin, "{rusak", ""); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Body JSON tidak sah.") {
		t.Errorf("desc JSON rusak = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", base+"1/2/description", admin,
		`{"description":"  "}`, ""); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "Deskripsi harus 1-32 karakter.") {
		t.Errorf("desc kosong = %d %s", rec.Code, rec.Body)
	}
	auditBefore := len(fx.recorder.entries)
	rec := b17Do(fx.handler, "POST", base+"1/2/description", admin,
		`{"description":" 1101-BARU ","asing":1}`, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"description":"1101-BARU"`) {
		t.Errorf("desc ok = %d %s", rec.Code, rec.Body)
	}
	if len(fx.store.syncDesc) != 1 || fx.store.syncDesc[0] != "1101-BARU" {
		t.Errorf("sinkron DB desc = %v", fx.store.syncDesc)
	}
	if len(fx.recorder.entries) != auditBefore+1 {
		t.Fatalf("audit desc = %d, want +1", len(fx.recorder.entries))
	}
	entry := fx.recorder.entries[len(fx.recorder.entries)-1]
	if entry.Action != "cpe-changed" ||
		entry.Target != "olt/"+b17OltID+"/onu/1/2" {
		t.Errorf("audit entry = %+v", entry)
	}
	// Pemetaan error mesin.
	cases := []struct {
		name, path, body string
		result           oltMachineResult
		wantStatus       int
		wantCode         string
	}{
		{"reboot", base + "1/2/reboot", "", oltMachineResult{429,
			map[string]any{"message": "tunggu"}}, 429, "REBOOT_COOLDOWN"},
		{"reboot", base + "1/2/reboot", "", oltMachineResult{502,
			map[string]any{"message": "rincian rahasia mesin"}}, 502, "REBOOT_FAILED"},
		{"bind", base + "1/2/tr069-bind", "", oltMachineResult{409,
			map[string]any{"message": "mesin"}}, 409, "PROFILE_MISSING"},
		{"description", base + "1/2/description", `{"description":"X"}`,
			oltMachineResult{404, nil}, 404, "OLT_NOT_FOUND"},
		{"description", base + "1/2/description", `{"description":"X"}`,
			oltMachineResult{502, map[string]any{"message": "save gagal"}},
			502, "DESCRIPTION_FAILED"},
	}
	for _, c := range cases {
		fx.machine.results[c.name] = c.result
		rec := b17Do(fx.handler, "POST", c.path, admin, c.body, "")
		code, _ := errorCode(t, rec)
		if rec.Code != c.wantStatus || code != c.wantCode {
			t.Errorf("%s mesin %d = %d %s, want %d %s", c.name,
				c.result.Status, rec.Code, code, c.wantStatus, c.wantCode)
		}
		if strings.Contains(rec.Body.String(), "rincian rahasia") {
			t.Errorf("pesan mesin reboot bocor: %s", rec.Body)
		}
		delete(fx.machine.results, c.name)
	}
	// Cap body 413.
	big := strings.Repeat("x", 17<<10)
	if rec := b17Do(fx.handler, "POST", base+"1/2/reboot", admin, big, ""); rec.Code != 413 {
		t.Errorf("cap reboot = %d, want 413", rec.Code)
	}
}

func TestBatch17SyncNamesPlanAndWrite(t *testing.T) {
	fx := newB17Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	path := "/api/olts/" + b17OltID + "/sync-names"
	rec := b17Do(fx.handler, "GET", path, admin, "", "")
	if rec.Code != 200 {
		t.Fatalf("GET sync = %d %s", rec.Code, rec.Body)
	}
	var plan struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if billing, ok := plan.Data[0]["billing"].(map[string]any); !ok ||
		billing["connectivity"] != nil {
		t.Errorf("billing connectivity NULL harus null: %s", rec.Body)
	}
	if len(plan.Data) != 2 || plan.Data[0]["state"] != "beda" ||
		plan.Data[0]["target"] != "1101-Sintetis Baru" ||
		plan.Data[1]["state"] != "sesuai" {
		t.Errorf("plan = %s", rec.Body)
	}
	if len(fx.machine.calls) != 0 || len(fx.recorder.entries) != 0 ||
		len(fx.store.audits) != 0 {
		t.Errorf("GET sync berefek tulis: calls=%v audit=%d/%v",
			fx.machine.calls, len(fx.recorder.entries), fx.store.audits)
	}
	// 404/422 requireOlt, readJson 415/400, strict 422.
	if rec := b17Do(fx.handler, "GET", "/api/olts/"+b17MissingID+"/sync-names", admin, "", ""); rec.Code != 404 {
		t.Errorf("GET sync missing = %d", rec.Code)
	}
	if rec := b17Do(fx.handler, "POST", path, admin, `{}`, "text/plain"); rec.Code != 415 {
		t.Errorf("POST sync ct = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", path, admin, `{"onuIds":[]}`, "application/json"); rec.Code != 422 {
		t.Errorf("POST sync onuIds kosong = %d", rec.Code)
	}
	if rec := b17Do(fx.handler, "POST", path, admin, `{"asing":1}`, "application/json"); rec.Code != 422 {
		t.Errorf("POST sync strict = %d", rec.Code)
	}
	// POST tulis: summary + transaksi items.
	rec = b17Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(),
		`"attempted":1,"updated":1,"failed":0`) ||
		!strings.Contains(rec.Body.String(), `"saved":true`) {
		t.Errorf("POST sync = %d %s", rec.Code, rec.Body)
	}
	if len(fx.store.appliedItems) != 1 || !fx.store.appliedItems[0].OK {
		t.Errorf("applied = %+v", fx.store.appliedItems)
	}
	// Mesin non-2xx = 502 OLT_NAME_FAILED pesan mesin.
	fx.machine.results["names"] = oltMachineResult{404,
		map[string]any{"message": "OLT tidak ditemukan atau nonaktif"}}
	rec = b17Do(fx.handler, "POST", path, admin, `{}`, "application/json")
	code, _ := errorCode(t, rec)
	if rec.Code != 502 || code != "OLT_NAME_FAILED" {
		t.Errorf("POST sync mesin 404 = %d %s", rec.Code, code)
	}
}

func TestBatch17ProbeDiscoverAdhoc(t *testing.T) {
	fx := newB17Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Ping uuid rusak/missing 404 sama, sukses shaping.
	for _, id := range []string{"bukan-uuid", b17MissingID} {
		if rec := b17Do(fx.handler, "POST", "/api/olts/"+id+"/ping", admin, "", ""); rec.Code != 404 {
			t.Errorf("ping %s = %d", id, rec.Code)
		}
	}
	rec := b17Do(fx.handler, "POST", "/api/olts/"+b17OltID+"/ping", admin, "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"port":23`) ||
		strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("ping = %d %s", rec.Code, rec.Body)
	}
	// {id}/test telnet: record + lastSeen + audit.
	rec = b17Do(fx.handler, "POST", "/api/olts/"+b17OltID+"/test", admin, "", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"code":"OK"`) ||
		!strings.Contains(rec.Body.String(), `"endpointTested":"TELNET 10.0.0.2"`) {
		t.Errorf("test id = %d %s", rec.Code, rec.Body)
	}
	if len(fx.store.records) != 1 || len(fx.store.touched) != 1 ||
		len(fx.store.audits) != 1 ||
		!strings.HasPrefix(fx.store.audits[0], "olt-connection-tested") {
		t.Errorf("record/touch/audit = %d %v %v",
			len(fx.store.records), fx.store.touched, fx.store.audits)
	}
	if fx.store.records[0].DeviceID == nil {
		t.Errorf("record deviceId kosong")
	}
	// Dekripsi gagal / kosong 422.
	fx.store.probeRow = &store.OltProbeRow{Host: "10.0.0.2",
		Driver: "hsgq", Username: "admin", DecryptErr: true}
	if rec := b17Do(fx.handler, "POST", "/api/olts/"+b17OltID+"/test", admin, "", ""); rec.Code != 422 {
		t.Errorf("test decrypt = %d %s", rec.Code, rec.Body)
	}
	fx.store.probeRow.DecryptErr = false
	if rec := b17Do(fx.handler, "POST", "/api/olts/"+b17OltID+"/test", admin, "", ""); rec.Code != 422 {
		t.Errorf("test no creds = %d %s", rec.Code, rec.Body)
	}
	fx.store.probeRow = nil
	// Discover: host berport/skema 422, loopback 422, sukses,
	// rate-limit sesudah 5.
	for _, body := range []string{
		`{"host":"10.0.0.2:23"}`, `{"host":"http://10.0.0.2"}`,
		`{"host":"127.0.0.1"}`, `{"host":""}`,
	} {
		if rec := b17Do(fx.handler, "POST", "/api/olts/discover-port", admin, body, "application/json"); rec.Code != 422 {
			t.Errorf("discover %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	for i := 0; i < 4; i++ { // +1 loopback = 5 jendela
		if rec := b17Do(fx.handler, "POST", "/api/olts/discover-port", admin,
			`{"host":"10.0.0.2"}`, "application/json"); rec.Code != 200 {
			t.Fatalf("discover %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := b17Do(fx.handler, "POST", "/api/olts/discover-port", admin,
		`{"host":"10.0.0.2"}`, "application/json"); rec.Code != 429 {
		t.Errorf("discover rate-limit = %d, want 429", rec.Code)
	}
	// Adhoc HTTP: default model/firmware/ponPortCount Q2,
	// strict gagal 422 tanpa details, INVALID_HOST 422.
	rec = b17Do(fx.handler, "POST", "/api/olts/test", admin,
		`{"host":"10.0.0.2","username":"admin","password":"canary-sandi-pemanggil"}`,
		"application/json")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"model":"HSGQ-SINTETIS"`) ||
		!strings.Contains(rec.Body.String(), `"firmware":"V2.1.5"`) ||
		strings.Contains(rec.Body.String(), "canary-sandi") {
		t.Errorf("adhoc http = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", "/api/olts/test", admin,
		`{"host":"10.0.0.2","username":"admin","password":"x","asing":1}`,
		"application/json"); rec.Code != 422 ||
		strings.Contains(rec.Body.String(), "details") {
		t.Errorf("adhoc strict = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", "/api/olts/test", admin,
		`{"host":"buruk/path","username":"admin","password":"x"}`,
		"application/json"); rec.Code != 422 {
		t.Errorf("adhoc invalid host = %d %s", rec.Code, rec.Body)
	}
	// SSRF guard murni.
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "169.254.169.254": true, "224.0.0.1": true,
		"0.0.0.0": true, "::1": true, "fe80::1": true, "ff02::1": true,
		"10.0.0.2": false, "192.168.1.1": false, "172.16.0.1": false,
	} {
		if got := isForbiddenScanAddress(ip); got != want {
			t.Errorf("isForbiddenScanAddress(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestBatch17UnbindOntWebStubLiteral(t *testing.T) {
	fx := newB17Fixture(t, batch8GuardStore())
	admin := sessionJWT("admin-1")
	// Unbind sukses: hapus DB + audit outcome removed.
	rec := b17Do(fx.handler, "POST", "/api/onus/"+b17OnuID+"/unbind",
		admin, `{"offlineDays":"30"}`, "application/json")
	if rec.Code != 200 || len(fx.store.deleted) != 1 ||
		len(fx.store.audits) != 1 {
		t.Errorf("unbind = %d %s deleted=%v audits=%v",
			rec.Code, rec.Body, fx.store.deleted, fx.store.audits)
	}
	// Target audit format slash agar tidak teredaksi total (S1).
	if want := "cpe-changed olt/" + b17OltID + "/onu/1/2/unbind"; fx.store.audits[0] != want {
		t.Errorf("audit unbind target = %q, want %q", fx.store.audits[0], want)
	}
	// Bukan kandidat 409 NOT_STALE tanpa audit tambahan.
	if rec := b17Do(fx.handler, "POST", "/api/onus/"+b17Onu2ID+"/unbind",
		admin, `{}`, "application/json"); rec.Code != 409 ||
		len(fx.store.audits) != 1 {
		t.Errorf("unbind not stale = %d %s audits=%v", rec.Code, rec.Body, fx.store.audits)
	}
	// not_saved: DB tetap dihapus, respons 502 NOT_SAVED.
	fx.machine.results["unbind"] = oltMachineResult{502,
		map[string]any{"error": "not_saved", "message": "save belum"}}
	rec = b17Do(fx.handler, "POST", "/api/onus/"+b17OnuID+"/unbind",
		admin, `{"offlineDays":true}`, "application/json")
	code, _ := errorCode(t, rec)
	if rec.Code != 502 || code != "NOT_SAVED" || len(fx.store.deleted) != 2 {
		t.Errorf("unbind not_saved = %d %s deleted=%v", rec.Code, code, fx.store.deleted)
	}
	// mac_mismatch: DB tidak dihapus, audit tetap, 409 uppercase.
	fx.machine.results["unbind"] = oltMachineResult{409,
		map[string]any{"error": "mac_mismatch", "message": "ONU lain"}}
	auditsBefore := len(fx.store.audits)
	rec = b17Do(fx.handler, "POST", "/api/onus/"+b17OnuID+"/unbind",
		admin, `{}`, "application/json")
	code, _ = errorCode(t, rec)
	if rec.Code != 409 || code != "MAC_MISMATCH" ||
		len(fx.store.deleted) != 2 || len(fx.store.audits) != auditsBefore+1 {
		t.Errorf("unbind mismatch = %d %s deleted=%v", rec.Code, code, fx.store.deleted)
	}
	delete(fx.machine.results, "unbind")
	// Ont-web: shaping buang fields/model/acsUrl, JSON rusak
	// 422, refine 422, error pass-through code mentah.
	rec = b17Do(fx.handler, "POST", "/api/ont-web/tr069", admin,
		`{"host":"172.16.0.9","ensureWan":true}`, "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "dibuang") ||
		!strings.Contains(rec.Body.String(), `"host":"172.16.0.9"`) {
		t.Errorf("ontweb = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", "/api/ont-web/tr069", admin, "{rusak", ""); rec.Code != 422 {
		t.Errorf("ontweb JSON rusak = %d %s", rec.Code, rec.Body)
	}
	if rec := b17Do(fx.handler, "POST", "/api/ont-web/tr069", admin, `{}`, ""); rec.Code != 422 {
		t.Errorf("ontweb refine = %d", rec.Code)
	}
	fx.machine.results["ontweb"] = oltMachineResult{423,
		map[string]any{"error": "ont_locked", "message": "terkunci"}}
	rec = b17Do(fx.handler, "POST", "/api/ont-web/tr069", admin,
		`{"host":"172.16.0.9"}`, "")
	code, _ = errorCode(t, rec)
	if rec.Code != 423 || code != "ont_locked" {
		t.Errorf("ontweb locked = %d %s", rec.Code, code)
	}
	// Stub 405 + literal menang wildcard (id=test/discover-port
	// tidak tertelan {id}/ping dsb).
	stubs := []struct{ method, path, allow string }{
		{"GET", "/api/olts/" + b17OltID + "/onus/1/2/reboot", "POST"},
		{"DELETE", "/api/olts/" + b17OltID + "/sync-names", "GET, HEAD, POST"},
		{"GET", "/api/olts/discover-port", "POST"},
		{"GET", "/api/olts/test", "POST"},
		{"GET", "/api/onus/" + b17OnuID + "/unbind", "POST"},
		{"GET", "/api/ont-web/tr069", "POST"},
	}
	for _, s := range stubs {
		rec := b17Do(fx.handler, s.method, s.path, admin, "", "")
		if rec.Code != 405 || rec.Header().Get("Allow") != s.allow {
			t.Errorf("stub %s %s = %d Allow=%q, want 405 %q",
				s.method, s.path, rec.Code, rec.Header().Get("Allow"), s.allow)
		}
	}
	// Redaksi logPath.
	for path, want := range map[string]string{
		"/api/olts/" + b17OltID + "/onus/1/2/reboot": "/api/olts/{id}/onus/{pon}/{onu}/reboot",
		"/api/olts/" + b17OltID + "/sync-names":      "/api/olts/{id}/sync-names",
		"/api/olts/discover-port":                    "/api/olts/discover-port",
		"/api/olts/test":                             "/api/olts/test",
		"/api/onus/" + b17OnuID + "/unbind":          "/api/onus/{id}/unbind",
	} {
		if got := logPath(path); got != want {
			t.Errorf("logPath(%s) = %s, want %s", path, got, want)
		}
	}
}

// Gerbang Batch 17: M2 HSGQ 200 non-JSON bukan ok palsu,
// S2 buffer telnet pembanjir berhenti di cap, m2 port host
// >65535 ditolak + user kosong lolos legacy.
func TestBatch17GerbangMayorSecurity(t *testing.T) {
	// M2: portal HTML 200, body kosong, dan body >1 MiB gagal
	// CONNECTION_FAILED; JSON sah tetap ok.
	bodies := []struct {
		name string
		body string
		ok   bool
	}{
		{"html", "<html>portal</html>", false},
		{"kosong", "", false},
		{"raksasa", `{"model":"X"}` + strings.Repeat(" ", (1<<20)+1), false},
		{"json", `{"model":"HSGQ-X","ponPortCount":8}`, true},
		{"skalar", `null`, true},
	}
	for _, c := range bodies {
		srv := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(c.body))
			}))
		host, portStr, _ := net.SplitHostPort(
			strings.TrimPrefix(srv.URL, "http://"))
		var port int
		_, _ = fmt.Sscanf(portStr, "%d", &port)
		res, err := realHsgqHTTPTest(context.Background(), host, port,
			"admin", "sandi-sintetis", "real")
		srv.Close()
		if err != nil || res.OK != c.ok {
			t.Errorf("HSGQ %s = %+v err=%v, want ok=%v", c.name, res, err, c.ok)
			continue
		}
		if !c.ok && (!res.HasCode || res.Code != "CONNECTION_FAILED") {
			t.Errorf("HSGQ %s code = %q has=%v, want CONNECTION_FAILED",
				c.name, res.Code, res.HasCode)
		}
	}
	// m2 sanitizeHostLegacy.
	if _, err := sanitizeHostLegacy("10.0.0.2:99999", 80); err == nil {
		t.Errorf("port URL 99999 harus INVALID_HOST")
	}
	if _, err := sanitizeHostLegacy("http://@10.0.0.2", 80); err != nil {
		t.Errorf("user kosong legacy lolos, dapat %v", err)
	}
	if _, err := sanitizeHostLegacy("http://admin@10.0.0.2", 80); err == nil {
		t.Errorf("username non-kosong harus ditolak")
	}
	// S2 fake pembanjir: >64 KiB tanpa prompt berhenti
	// PROTOCOL_ERROR, bukan menunggu deadline 10 detik.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, aerr := ln.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte(strings.Repeat("A", 128<<10)))
		time.Sleep(2 * time.Second)
	}()
	start := time.Now()
	res := realTelnetLogin(context.Background(), ln.Addr().String(),
		"admin", "sandi-sintetis")
	if res.OK || res.Code != "PROTOCOL_ERROR" {
		t.Errorf("telnet pembanjir = %+v, want PROTOCOL_ERROR", res)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("telnet pembanjir lambat berhenti: %v", time.Since(start))
	}
	// Login telnet normal tetap sukses sesudah cap.
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	go func() {
		conn, aerr := ln2.Accept()
		if aerr != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 256)
		_, _ = conn.Write([]byte("Username: "))
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte("Password: "))
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte("\nOLT> "))
		_, _ = conn.Read(buf)
	}()
	res = realTelnetLogin(context.Background(), ln2.Addr().String(),
		"admin", "sandi-sintetis")
	if !res.OK || res.Code != "OK" {
		t.Errorf("telnet normal = %+v, want OK", res)
	}
}
