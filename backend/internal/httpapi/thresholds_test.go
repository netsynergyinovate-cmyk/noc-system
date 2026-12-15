package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Fake ThresholdsStore: semantik merge/validasi lapis 2/diff disederhanakan
// persis kasus uji; serviceAudit menghitung baris audit service in-tx
// (store PG asli diuji di thresholds_pg_test.go).
type fakeThresholdsStore struct {
	current      store.ThresholdValues
	serviceAudit int
	err          error
}

func newFakeThresholdsStore() *fakeThresholdsStore {
	return &fakeThresholdsStore{current: store.DefaultThresholds()}
}

func (f *fakeThresholdsStore) GetThresholds(context.Context) (store.ThresholdValues, error) {
	return f.current, f.err
}

func (f *fakeThresholdsStore) UpdateThresholds(_ context.Context, _ string, patch store.ThresholdPatch) (store.ThresholdValues, error) {
	if f.err != nil {
		return store.ThresholdValues{}, f.err
	}
	merged := f.current
	apply := func(dst *store.RuleValues, e *store.ThresholdEntry, kind string) error {
		if e == nil {
			return nil
		}
		// Lapis service: offline threshold wajib null persis (Q1),
		// step/rentang forSeconds per aturan.
		switch kind {
		case "offline":
			if !e.ThresholdPresent || e.Threshold != nil ||
				e.ForSeconds < 10 || e.ForSeconds > 3600 {
				return store.ErrThresholdValidation
			}
		case "optical":
			if e.ForSeconds != 0 || math.Abs(*e.Threshold*2-math.Round(*e.Threshold*2)) > 1e-9 {
				return store.ErrThresholdValidation
			}
		case "queue":
			if *e.Threshold != math.Trunc(*e.Threshold) ||
				e.ForSeconds < 10 || e.ForSeconds > 600 {
				return store.ErrThresholdValidation
			}
		case "cpu":
			if *e.Threshold != math.Trunc(*e.Threshold) ||
				e.ForSeconds < 30 || e.ForSeconds > 1800 {
				return store.ErrThresholdValidation
			}
		case "port":
			if *e.Threshold != math.Trunc(*e.Threshold) ||
				e.ForSeconds < 30 || e.ForSeconds > 600 {
				return store.ErrThresholdValidation
			}
		}
		dst.ForSeconds = int(e.ForSeconds)
		if e.Threshold != nil {
			v := *e.Threshold
			dst.Threshold = &v
		} else {
			dst.Threshold = nil
		}
		return nil
	}
	for _, step := range []struct {
		dst  *store.RuleValues
		e    *store.ThresholdEntry
		kind string
	}{
		{&merged.Queue, patch.Queue, "queue"},
		{&merged.CPU, patch.CPU, "cpu"},
		{&merged.Port, patch.Port, "port"},
		{&merged.Optical, patch.Optical, "optical"},
		{&merged.Offline, patch.Offline, "offline"},
	} {
		if err := apply(step.dst, step.e, step.kind); err != nil {
			return store.ThresholdValues{}, err
		}
	}
	if merged == f.current || sameThresholdValues(merged, f.current) {
		return f.current, nil
	}
	f.current = merged
	f.serviceAudit++
	return merged, nil
}

func sameThresholdValues(a, b store.ThresholdValues) bool {
	pairs := [][2]store.RuleValues{{a.Queue, b.Queue}, {a.CPU, b.CPU},
		{a.Port, b.Port}, {a.Optical, b.Optical}, {a.Offline, b.Offline}}
	for _, p := range pairs {
		if p[0].ForSeconds != p[1].ForSeconds {
			return false
		}
		if (p[0].Threshold == nil) != (p[1].Threshold == nil) {
			return false
		}
		if p[0].Threshold != nil && *p[0].Threshold != *p[1].Threshold {
			return false
		}
	}
	return true
}

func (f *fakeThresholdsStore) ResetThresholds(context.Context, string) (store.ThresholdValues, error) {
	if f.err != nil {
		return store.ThresholdValues{}, f.err
	}
	f.current = store.DefaultThresholds()
	f.serviceAudit++
	return f.current, nil
}

type batch3Fixture struct {
	handler    http.Handler
	thresholds *fakeThresholdsStore
	markers    *fakeFeatureMarkersStore
	recorder   *fakeRecorder
}

func newBatch3Fixture(t *testing.T) *batch3Fixture {
	t.Helper()
	gs := batch2GuardStore()
	for id, role := range map[string]*string{
		"devcombo-1":   rolePtr("user,developer"),
		"adminsuper-1": rolePtr("admin,superadmin"),
		"spacedev-1":   rolePtr(" developer"),
		"capdev-1":     rolePtr("Developer"),
		"empty-1":      rolePtr(""),
	} {
		gs.users[id] = &store.GuardUser{ID: id, RawRole: role}
	}
	addKey := func(token, id, access string, owner *store.GuardUser) {
		gs.keys[auth.HashAPIKey(token)] = &store.APIKeyRecord{
			ID: id, UserID: owner.ID, Access: access, Owner: *owner}
	}
	addKey("noc_devkey", "key-dev", "read-write", gs.users["dev-1"])
	guard, recorder := newTestGuard(t, gs)
	thresholds := newFakeThresholdsStore()
	markers := newFakeFeatureMarkersStore()
	base := time.Date(2026, 12, 15, 10, 0, 0, 123_000_000, time.UTC)
	handler := NewHandler(Options{
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:          guard,
		Thresholds:     thresholds,
		FeatureMarkers: markers,
		Now:            func() time.Time { return base.Add(2 * time.Hour) },
	})
	return &batch3Fixture{handler, thresholds, markers, recorder}
}

func (f *batch3Fixture) do(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func (f *batch3Fixture) auditTotal() int {
	return f.thresholds.serviceAudit + len(f.recorder.entries)
}

func TestThresholdsGetAndPermission(t *testing.T) {
	f := newBatch3Fixture(t)
	// Anonim 401.
	rec := f.do("GET", "/api/thresholds", "", nil)
	if rec.Code != 401 {
		t.Errorf("anon GET %d", rec.Code)
	}
	// user GET lolos, bentuk+urutan persis.
	rec = f.do("GET", "/api/thresholds?foo=1", "", batch2SessionHeaders("user-1"))
	want := `{"data":{"queue":{"threshold":95,"forSeconds":30},"cpu":{"threshold":85,"forSeconds":180},"port":{"threshold":20,"forSeconds":60},"optical":{"threshold":-25,"forSeconds":0},"offline":{"threshold":null,"forSeconds":30}}}`
	if rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("GET user %d %s", rec.Code, rec.Body.String())
	}
	assertGuardHeaders(t, rec)
	// user PUT/DELETE 403; admin/super/dev/combo lolos; spasi/kapital/null ditolak.
	rec = f.do("PUT", "/api/thresholds", `{}`, jsonHeaders("user-1"))
	if rec.Code != 403 {
		t.Errorf("user PUT %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{"admin-1", "super-1", "dev-1", "combo-1"} {
		rec = f.do("PUT", "/api/thresholds", `{}`, jsonHeaders(id))
		if rec.Code != 200 {
			t.Errorf("%s PUT {} %d %s", id, rec.Code, rec.Body.String())
		}
	}
	for _, id := range []string{"space-1", "cap-1", "null-1", "empty-1"} {
		rec = f.do("DELETE", "/api/thresholds", "", batch2SessionHeaders(id))
		if rec.Code != 403 {
			t.Errorf("%s DELETE %d, want 403", id, rec.Code)
		}
	}
	// Origin salah menang atas permission.
	h := jsonHeaders("user-1")
	h["Origin"] = "https://jahat.example.test"
	rec = f.do("PUT", "/api/thresholds", `{}`, h)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin %d %s", rec.Code, code)
	}
	// Api-key read PUT 403 READ_ONLY, GET lolos; read-write admin PUT lolos;
	// key salah 401; pemilik banned 401; banned sesi 401.
	rec = f.do("PUT", "/api/thresholds", `{}`, apiKeyHeaders("noc_readkey"))
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("read key PUT %d %s", rec.Code, code)
	}
	rec = f.do("GET", "/api/thresholds", "", apiKeyHeaders("noc_readkey"))
	if rec.Code != 200 {
		t.Errorf("read key GET %d", rec.Code)
	}
	rec = f.do("PUT", "/api/thresholds", `{}`, apiKeyHeaders("noc_adminkey"))
	if rec.Code != 200 {
		t.Errorf("admin key PUT %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do("PUT", "/api/thresholds", `{}`, apiKeyHeaders("noc_writekey"))
	if rec.Code != 403 {
		t.Errorf("user write key PUT %d, want 403 permission", rec.Code)
	}
	for _, tok := range []string{"noc_salah", "noc_bannedkey"} {
		rec = f.do("GET", "/api/thresholds", "", apiKeyHeaders(tok))
		if rec.Code != 401 {
			t.Errorf("key %s GET %d, want 401", tok, rec.Code)
		}
	}
	rec = f.do("GET", "/api/thresholds", "", batch2SessionHeaders("banned-1"))
	if rec.Code != 401 {
		t.Errorf("banned sesi %d, want 401", rec.Code)
	}
}

func TestThresholdsPutValidation(t *testing.T) {
	f := newBatch3Fixture(t)
	cases := []struct {
		name string
		body string
		want []validationDetail // nil = 200; khusus "SERVICE" = 422 tanpa details
	}{
		{"kosong", `{}`, nil},
		{"asing atas", `{"bogus":1}`, []validationDetail{{"", `Unrecognized key: "bogus"`}}},
		{"asing dua", `{"bogus":1,"zzz":2}`, []validationDetail{{"", `Unrecognized keys: "bogus", "zzz"`}}},
		{"aturan null", `{"queue":null}`, []validationDetail{{"queue", "Invalid input: expected object, received null"}}},
		{"body array", `[]`, []validationDetail{{"", "Invalid input: expected object, received array"}}},
		{"body null", `null`, []validationDetail{{"", "Invalid input: expected object, received null"}}},
		{"fs absen", `{"queue":{}}`, []validationDetail{{"queue.forSeconds", "Invalid input: expected number, received undefined"}}},
		{"asing bersarang", `{"queue":{"threshold":90,"forSeconds":30,"x":1,"y":2}}`,
			[]validationDetail{{"queue", `Unrecognized keys: "x", "y"`}}},
		{"thr string", `{"queue":{"threshold":"90","forSeconds":30}}`,
			[]validationDetail{{"queue.threshold", "Invalid input: expected number, received string"}}},
		{"fs pecahan", `{"queue":{"threshold":90,"forSeconds":30.5}}`,
			[]validationDetail{{"queue.forSeconds", "Invalid input: expected int, received number"}}},
		{"fs negatif", `{"queue":{"threshold":90,"forSeconds":-1}}`,
			[]validationDetail{{"queue.forSeconds", "Too small: expected number to be >=0"}}},
		{"fs raksasa", `{"queue":{"threshold":90,"forSeconds":9007199254740992}}`,
			[]validationDetail{{"queue.forSeconds", "Too big: expected int to be <=9007199254740991"}}},
		{"thr absen numeric", `{"queue":{"forSeconds":30}}`,
			[]validationDetail{{"queue.threshold", "Ambang harus 50 sampai 99."}}},
		{"thr null numeric", `{"queue":{"threshold":null,"forSeconds":30}}`,
			[]validationDetail{{"queue.threshold", "Ambang harus 50 sampai 99."}}},
		{"optical rentang", `{"optical":{"threshold":-41,"forSeconds":0}}`,
			[]validationDetail{{"optical.threshold", "Ambang harus -40 sampai -15."}}},
		{"offline berangka", `{"offline":{"threshold":5,"forSeconds":30}}`,
			[]validationDetail{{"offline.threshold", "Aturan ini tidak punya ambang angka."}}},
		{"combo urutan", `{"offline":{"threshold":5,"forSeconds":-1},"queue":{"threshold":1},"bogus":1,"cpu":null}`,
			[]validationDetail{
				{"queue.forSeconds", "Invalid input: expected number, received undefined"},
				{"cpu", "Invalid input: expected object, received null"},
				{"offline.forSeconds", "Too small: expected number to be >=0"},
				{"offline.threshold", "Aturan ini tidak punya ambang angka."},
				{"", `Unrecognized key: "bogus"`},
			}},
		{"thr inf", `{"queue":{"threshold":1e400,"forSeconds":30}}`,
			[]validationDetail{{"queue.threshold", "Invalid input: expected number, received Infinity"}}},
		// Lapis service tanpa details.
		{"queue 50.5", `{"queue":{"threshold":50.5,"forSeconds":30}}`, []validationDetail{{"SERVICE", ""}}},
		{"optical -25.3", `{"optical":{"threshold":-25.3,"forSeconds":0}}`, []validationDetail{{"SERVICE", ""}}},
		{"optical fs 5", `{"optical":{"threshold":-25,"forSeconds":5}}`, []validationDetail{{"SERVICE", ""}}},
		{"queue fs 5", `{"queue":{"threshold":90,"forSeconds":5}}`, []validationDetail{{"SERVICE", ""}}},
		{"Q1 offline tanpa threshold", `{"offline":{"forSeconds":120}}`, []validationDetail{{"SERVICE", ""}}},
		{"offline null lolos", `{"offline":{"threshold":null,"forSeconds":120}}`, nil},
	}
	for _, tc := range cases {
		before := f.auditTotal()
		rec := f.do("PUT", "/api/thresholds", tc.body, jsonHeaders("admin-1"))
		switch {
		case tc.want == nil:
			if rec.Code != 200 {
				t.Errorf("%s: %d %s, want 200", tc.name, rec.Code, rec.Body.String())
			}
		case tc.want[0].Field == "SERVICE":
			if rec.Code != 422 || strings.Contains(rec.Body.String(), "details") ||
				!strings.Contains(rec.Body.String(), "Nilai ambang di luar batas yang diizinkan.") {
				t.Errorf("%s: %d %s, want 422 service tanpa details", tc.name, rec.Code, rec.Body.String())
			}
			if f.auditTotal() != before {
				t.Errorf("%s: audit bertambah pada gagal", tc.name)
			}
		default:
			if rec.Code != 422 {
				t.Errorf("%s: %d %s, want 422", tc.name, rec.Code, rec.Body.String())
				continue
			}
			got := validationDetails(t, rec)
			if len(got) != len(tc.want) {
				t.Errorf("%s: details %v want %v", tc.name, got, tc.want)
				continue
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("%s: detail[%d] %v want %v", tc.name, i, got[i], tc.want[i])
				}
			}
			if !strings.Contains(rec.Body.String(), `"message":"Check the supplied fields."`) {
				t.Errorf("%s: pesan envelope bukan legacy: %s", tc.name, rec.Body.String())
			}
			if f.auditTotal() != before {
				t.Errorf("%s: audit bertambah pada 422", tc.name)
			}
		}
	}
}

func TestThresholdsAuditCountsAndBodyErrors(t *testing.T) {
	f := newBatch3Fixture(t)
	// PUT berubah: service 1 + kebab 1 = 2.
	rec := f.do("PUT", "/api/thresholds?foo=1",
		`{"queue":{"threshold":90,"forSeconds":30}}`, jsonHeaders("admin-1"))
	if rec.Code != 200 || f.auditTotal() != 2 {
		t.Fatalf("PUT berubah %d audit %d %s", rec.Code, f.auditTotal(), rec.Body.String())
	}
	if got := f.recorder.entries[0]; got.Action != "threshold-changed" ||
		got.Target != "/api/thresholds" || got.UserID != "admin-1" {
		t.Errorf("audit kebab = %+v", got)
	}
	if !strings.Contains(rec.Body.String(), `"queue":{"threshold":90,"forSeconds":30}`) ||
		!strings.Contains(rec.Body.String(), `"cpu":{"threshold":85,"forSeconds":180}`) {
		t.Errorf("parsial mengubah aturan lain: %s", rec.Body.String())
	}
	// PUT sama + {}: hanya kebab (+1 tiap).
	f.do("PUT", "/api/thresholds", `{"queue":{"threshold":90,"forSeconds":30}}`, jsonHeaders("admin-1"))
	if f.auditTotal() != 3 {
		t.Errorf("PUT sama audit %d, want 3", f.auditTotal())
	}
	f.do("PUT", "/api/thresholds", `{}`, jsonHeaders("admin-1"))
	if f.auditTotal() != 4 {
		t.Errorf("PUT {} audit %d, want 4", f.auditTotal())
	}
	// DELETE selalu +2, walau sudah bawaan.
	rec = f.do("DELETE", "/api/thresholds", "", batch2SessionHeaders("admin-1"))
	if rec.Code != 200 || f.auditTotal() != 6 {
		t.Errorf("DELETE %d audit %d", rec.Code, f.auditTotal())
	}
	f.do("DELETE", "/api/thresholds", "", batch2SessionHeaders("admin-1"))
	if f.auditTotal() != 8 {
		t.Errorf("DELETE kosong audit %d, want 8", f.auditTotal())
	}
	if got := f.recorder.entries[len(f.recorder.entries)-1]; got.Action != "threshold-reset" {
		t.Errorf("audit reset = %+v", got)
	}
	// GET nol audit.
	f.do("GET", "/api/thresholds", "", batch2SessionHeaders("admin-1"))
	if f.auditTotal() != 8 {
		t.Errorf("GET audit %d, want 8", f.auditTotal())
	}
	// 415 -> 413 -> 400 urutan, pesan legacy.
	h := jsonHeaders("admin-1")
	h["Content-Type"] = "text/plain"
	rec = f.do("PUT", "/api/thresholds", `{}`, h)
	if code, msg := errorCode(t, rec); rec.Code != 415 || code != "UNSUPPORTED_MEDIA_TYPE" ||
		msg != "Send an application/json body." {
		t.Errorf("415: %d %s %s", rec.Code, code, msg)
	}
	big := `{"queue":{"threshold":90,"forSeconds":30},"pad":"` +
		strings.Repeat("a", 17<<10) + `"}`
	rec = f.do("PUT", "/api/thresholds", big, jsonHeaders("admin-1"))
	if code, _ := errorCode(t, rec); rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("413: %d %s", rec.Code, code)
	}
	rec = f.do("PUT", "/api/thresholds", `{rusak`, jsonHeaders("admin-1"))
	if code, msg := errorCode(t, rec); rec.Code != 400 || code != "INVALID_JSON" ||
		msg != "Send valid JSON." {
		t.Errorf("400: %d %s %s", rec.Code, code, msg)
	}
	rec = f.do("PUT", "/api/thresholds", `{} {}`, jsonHeaders("admin-1"))
	if rec.Code != 400 {
		t.Errorf("trailing data %d, want 400", rec.Code)
	}
	if f.auditTotal() != 8 {
		t.Errorf("error body audit %d, want 8", f.auditTotal())
	}
	// Recorder WithAudit gagal: mutasi tetap 200.
	f.recorder.err = errors.New("audit gagal")
	rec = f.do("PUT", "/api/thresholds",
		`{"queue":{"threshold":91,"forSeconds":30}}`, jsonHeaders("admin-1"))
	if rec.Code != 200 {
		t.Errorf("audit gagal-aman %d %s", rec.Code, rec.Body.String())
	}
	// Method salah Go-direct 405 + Allow.
	rec = f.do("POST", "/api/thresholds", `{}`, jsonHeaders("admin-1"))
	if rec.Code != 405 || !strings.Contains(rec.Header().Get("Allow"), "PUT") {
		t.Errorf("405: %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestBatch3RouteRegistration(t *testing.T) {
	guard, _ := newTestGuard(t, batch2GuardStore())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Store tanpa guard: rute absen.
	h := NewHandler(Options{Logger: logger,
		Thresholds: newFakeThresholdsStore(), FeatureMarkers: newFakeFeatureMarkersStore()})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/thresholds", nil))
	if rec.Code != 404 {
		t.Errorf("tanpa guard thresholds %d, want 404", rec.Code)
	}
	// Satu domain kosong: domain lain tetap terdaftar (401 anon, bukan 404).
	h = NewHandler(Options{Logger: logger, Guard: guard,
		FeatureMarkers: newFakeFeatureMarkersStore()})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/feature-markers", nil))
	if rec.Code != 401 {
		t.Errorf("FM saja %d, want 401", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/thresholds", nil))
	if rec.Code != 404 {
		t.Errorf("thresholds kosong %d, want 404", rec.Code)
	}
}
