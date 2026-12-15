package httpapi

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

// Fake FeatureMarkersStore in-memory: urutan created_at DESC, id DESC,
// filter eq + search ILIKE wildcard sederhana (%/_), stats global.
type fakeFeatureMarkersStore struct {
	markers []store.FeatureMarker
	err     error
	nextID  int
	now     time.Time
	emails  map[string]string
}

const (
	markerID1 = "11111111-1111-4111-8111-111111111111"
	markerID2 = "22222222-2222-4222-8222-222222222222"
	markerID3 = "33333333-3333-4333-8333-333333333333"
)

func newFakeFeatureMarkersStore() *fakeFeatureMarkersStore {
	base := time.Date(2026, 12, 15, 10, 0, 0, 123_000_000, time.UTC)
	return &fakeFeatureMarkersStore{
		now: base.Add(time.Hour),
		emails: map[string]string{
			"user-1": "satu@uji.local", "admin-1": "admin@uji.local",
			"dev-1": "dev@uji.local", "super-1": "super@uji.local",
		},
		markers: []store.FeatureMarker{
			{ID: markerID1, UserID: "user-1", UserEmail: "satu@uji.local",
				UserRole: "user", PagePath: "/app/a", FeatureName: "Tombol A",
				Category: "used_frequently", Frequency: "daily", Status: "baru",
				CreatedAt: base, UpdatedAt: base},
			{ID: markerID2, UserID: "user-2", UserEmail: "dua@uji.local",
				UserRole: "user", PagePath: "/app/b", FeatureName: "Menu B",
				Category: "bug_issue", Frequency: "weekly", Notes: "rusak_100%",
				Status: "ditinjau", CreatedAt: base, UpdatedAt: base},
			{ID: markerID3, UserID: "admin-1", UserEmail: "admin@uji.local",
				UserRole: "admin", PagePath: "/app/a", FeatureName: "Panel C",
				Category: "asing", Frequency: "daily", Status: "asing",
				CreatedAt: base.Add(time.Minute), UpdatedAt: base},
		},
	}
}

func ilikeMatch(value, pattern string) bool {
	// Pola %x% dari handler store; di fake: % = wildcard, _ = satu char.
	pat := strings.ToLower(pattern)
	val := strings.ToLower(value)
	// DP sederhana untuk % dan _.
	px, vx, starP, starV := 0, 0, -1, 0
	for vx < len(val) {
		if px < len(pat) && (pat[px] == '_' || pat[px] == val[vx]) {
			px++
			vx++
		} else if px < len(pat) && pat[px] == '%' {
			starP, starV = px, vx
			px++
		} else if starP >= 0 {
			px = starP + 1
			starV++
			vx = starV
		} else {
			return false
		}
	}
	for px < len(pat) && pat[px] == '%' {
		px++
	}
	return px == len(pat)
}

func (f *fakeFeatureMarkersStore) sorted() []store.FeatureMarker {
	out := append([]store.FeatureMarker(nil), f.markers...)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

func (f *fakeFeatureMarkersStore) ListFeatureMarkers(_ context.Context, filter store.FeatureMarkerFilter, limit, offset int) ([]store.FeatureMarker, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := []store.FeatureMarker{}
	skipped := 0
	for _, m := range f.sorted() {
		if filter.PagePath != "" && m.PagePath != filter.PagePath {
			continue
		}
		if filter.Category != "" && m.Category != filter.Category {
			continue
		}
		if filter.UserRole != "" && m.UserRole != filter.UserRole {
			continue
		}
		if filter.Status != "" && m.Status != filter.Status {
			continue
		}
		if filter.Search != "" {
			pat := "%" + filter.Search + "%"
			if !ilikeMatch(m.FeatureName, pat) && !ilikeMatch(m.Notes, pat) &&
				!ilikeMatch(m.ElementText, pat) && !ilikeMatch(m.UserEmail, pat) {
				continue
			}
		}
		if skipped < offset {
			skipped++
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeFeatureMarkersStore) FeatureMarkerStats(context.Context) (store.FeatureMarkerStats, error) {
	var st store.FeatureMarkerStats
	for _, m := range f.markers {
		st.Total++
		switch m.Category {
		case "used_frequently":
			st.FrequentlyUsed++
		case "rarely_used":
			st.RarelyUsed++
		case "bug_issue":
			st.BugIssues++
		case "improvement":
			st.Improvements++
		}
		if m.Status == "baru" {
			st.Unreviewed++
		}
	}
	return st, f.err
}

func (f *fakeFeatureMarkersStore) CreateFeatureMarker(_ context.Context, actorID, role string, in store.CreateFeatureMarkerInput) (*store.FeatureMarker, error) {
	if f.err != nil {
		return nil, f.err
	}
	email, ok := f.emails[actorID]
	if !ok {
		email = actorID + "@uji.local"
	}
	f.nextID++
	m := store.FeatureMarker{
		ID: fakeUUID(9 - f.nextID%9), UserID: actorID, UserEmail: email,
		UserRole: role, PagePath: in.PagePath, PageTitle: in.PageTitle,
		ElementSelector: in.ElementSelector, ElementText: in.ElementText,
		FeatureName: in.FeatureName, Category: in.Category,
		Frequency: in.Frequency, Notes: in.Notes, Status: "baru",
		CreatedAt: f.now, UpdatedAt: f.now,
	}
	f.markers = append(f.markers, m)
	return &m, nil
}

func (f *fakeFeatureMarkersStore) GetFeatureMarker(_ context.Context, id string) (*store.FeatureMarker, error) {
	if f.err != nil {
		return nil, f.err
	}
	for _, m := range f.markers {
		if m.ID == id {
			found := m
			return &found, nil
		}
	}
	return nil, nil
}

func (f *fakeFeatureMarkersStore) UpdateFeatureMarker(_ context.Context, id string, status, developerNotes *string, now time.Time) (*store.FeatureMarker, error) {
	if f.err != nil {
		return nil, f.err
	}
	for i, m := range f.markers {
		if m.ID == id {
			if status != nil {
				f.markers[i].Status = *status
			}
			if developerNotes != nil {
				f.markers[i].DeveloperNotes = *developerNotes
			}
			f.markers[i].UpdatedAt = now
			updated := f.markers[i]
			return &updated, nil
		}
	}
	return nil, nil
}

func (f *fakeFeatureMarkersStore) DeleteFeatureMarker(_ context.Context, id string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	for i, m := range f.markers {
		if m.ID == id {
			f.markers = append(f.markers[:i], f.markers[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func TestFeatureMarkersListAndStats(t *testing.T) {
	f := newBatch3Fixture(t)
	rec := f.do("GET", "/api/feature-markers", "", nil)
	if rec.Code != 401 {
		t.Errorf("anon list %d", rec.Code)
	}
	rec = f.do("GET", "/api/feature-markers", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	data := body["data"].([]any)
	// Terbaru dulu; seri created_at sama id DESC (2 sebelum 1).
	if len(data) != 3 || data[0].(map[string]any)["id"] != markerID3 ||
		data[1].(map[string]any)["id"] != markerID2 ||
		data[2].(map[string]any)["id"] != markerID1 {
		t.Errorf("urutan list: %s", rec.Body.String())
	}
	// Status/kategori asing apa adanya; stats global hanya dikenal.
	if data[0].(map[string]any)["status"] != "asing" {
		t.Errorf("status asing berubah: %s", rec.Body.String())
	}
	stats := body["stats"].(map[string]any)
	if stats["total"] != float64(3) || stats["frequentlyUsed"] != float64(1) ||
		stats["bugIssues"] != float64(1) || stats["unreviewed"] != float64(1) {
		t.Errorf("stats %v", stats)
	}
	meta := body["meta"].(map[string]any)
	if meta["limit"] != float64(50) || meta["hasMore"] != false {
		t.Errorf("meta %v", meta)
	}
	// Filter + stats tak terpengaruh filter; koersi + duplikat terakhir.
	rec = f.do("GET", "/api/feature-markers?pagePath=%20/app/a%20&limit=0x1",
		"", batch2SessionHeaders("user-1"))
	body = decodeBody(t, rec)
	if len(body["data"].([]any)) != 1 ||
		body["meta"].(map[string]any)["hasMore"] != true ||
		body["stats"].(map[string]any)["total"] != float64(3) {
		t.Errorf("filter+limit hex: %s", rec.Body.String())
	}
	rec = f.do("GET", "/api/feature-markers?limit=1&limit=2&offset=5",
		"", batch2SessionHeaders("user-1"))
	body = decodeBody(t, rec)
	if body["meta"].(map[string]any)["limit"] != float64(2) ||
		!strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("duplikat/offset akhir: %s", rec.Body.String())
	}
	// Search wildcard % = semua; _ satu karakter.
	rec = f.do("GET", "/api/feature-markers?search=%25", "", batch2SessionHeaders("user-1"))
	if len(decodeBody(t, rec)["data"].([]any)) != 3 {
		t.Errorf("search %%: %s", rec.Body.String())
	}
	rec = f.do("GET", "/api/feature-markers?search=rusak_100", "", batch2SessionHeaders("user-1"))
	if len(decodeBody(t, rec)["data"].([]any)) != 1 {
		t.Errorf("search _: %s", rec.Body.String())
	}
	// Filter kosong dilewati.
	rec = f.do("GET", "/api/feature-markers?pagePath=%20&search=", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 || len(decodeBody(t, rec)["data"].([]any)) != 3 {
		t.Errorf("filter kosong: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFeatureMarkersListQueryValidation(t *testing.T) {
	f := newBatch3Fixture(t)
	cases := []struct {
		query string
		want  []validationDetail
	}{
		{"foo=1", []validationDetail{{"", `Unrecognized key: "foo"`}}},
		{"category=", []validationDetail{{"category",
			`Invalid option: expected one of "used_frequently"|"rarely_used"|"bug_issue"|"improvement"`}}},
		{"status=x", []validationDetail{{"status",
			`Invalid option: expected one of "baru"|"ditinjau"|"dikerjakan"|"selesai"`}}},
		{"limit=abc", []validationDetail{{"limit", "Invalid input: expected number, received NaN"}}},
		{"limit=1.5", []validationDetail{{"limit", "Invalid input: expected int, received number"}}},
		{"limit=0", []validationDetail{{"limit", "Too small: expected number to be >=1"}}},
		{"limit=", []validationDetail{{"limit", "Too small: expected number to be >=1"}}},
		{"limit=201", []validationDetail{{"limit", "Too big: expected number to be <=200"}}},
		{"limit=Infinity", []validationDetail{{"limit", "Invalid input: expected number, received Infinity"}}},
		{"limit=99999999999999999999", []validationDetail{
			{"limit", "Too big: expected int to be <=9007199254740991"},
			{"limit", "Too big: expected number to be <=200"}}},
		{"offset=-1", []validationDetail{{"offset", "Too small: expected number to be >=0"}}},
		{"offset=1000001", []validationDetail{{"offset", "Too big: expected number to be <=1000000"}}},
		{"limit=abc&category=x&foo=1&offset=-1", []validationDetail{
			{"category", `Invalid option: expected one of "used_frequently"|"rarely_used"|"bug_issue"|"improvement"`},
			{"limit", "Invalid input: expected number, received NaN"},
			{"offset", "Too small: expected number to be >=0"},
			{"", `Unrecognized key: "foo"`}}},
	}
	for _, tc := range cases {
		rec := f.do("GET", "/api/feature-markers?"+tc.query, "", batch2SessionHeaders("user-1"))
		if rec.Code != 422 {
			t.Errorf("%s: %d %s", tc.query, rec.Code, rec.Body.String())
			continue
		}
		got := validationDetails(t, rec)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v want %v", tc.query, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s detail[%d] %v want %v", tc.query, i, got[i], tc.want[i])
			}
		}
	}
	// Koersi sah: 1e2, +5, spasi.
	for q, want := range map[string]float64{"limit=1e2": 100, "limit=%2B5": 5, "limit=%205%20": 5} {
		rec := f.do("GET", "/api/feature-markers?"+q, "", batch2SessionHeaders("user-1"))
		if rec.Code != 200 || decodeBody(t, rec)["meta"].(map[string]any)["limit"] != want {
			t.Errorf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
	}
}

func TestFeatureMarkersCreateValidationAndAudit(t *testing.T) {
	f := newBatch3Fixture(t)
	emoji := "😀"
	cases := []struct {
		name string
		body string
		want []validationDetail
	}{
		{"absen wajib", `{}`, []validationDetail{
			{"pagePath", "Invalid input: expected string, received undefined"},
			{"featureName", "Invalid input: expected string, received undefined"}}},
		{"trim kosong", `{"pagePath":"  ","featureName":""}`,
			[]validationDetail{{"pagePath", "Lokasi halaman wajib diisi"},
				{"featureName", "Nama fitur wajib diisi"}}},
		{"null ditolak", `{"pagePath":null,"featureName":"F","notes":null}`,
			[]validationDetail{
				{"pagePath", "Invalid input: expected string, received null"},
				{"notes", "Invalid input: expected string, received null"}}},
		{"asing status", `{"pagePath":"/a","featureName":"F","status":"baru","userId":"u"}`,
			[]validationDetail{{"", `Unrecognized keys: "status", "userId"`}}},
		{"enum", `{"pagePath":"/a","featureName":"F","category":"x","frequency":"y"}`,
			[]validationDetail{
				{"category", `Invalid option: expected one of "used_frequently"|"rarely_used"|"bug_issue"|"improvement"`},
				{"frequency", `Invalid option: expected one of "daily"|"weekly"|"monthly"|"occasional"`}}},
		{"255 emoji sah", `{"pagePath":"` + strings.Repeat(emoji, 255) + `","featureName":"F"}`, nil},
		{"256 emoji tolak", `{"pagePath":"` + strings.Repeat(emoji, 256) + `","featureName":"F"}`,
			[]validationDetail{{"pagePath", "Too big: expected string to have <=255 characters"}}},
		{"notes 10001 astral", `{"pagePath":"/a","featureName":"F","notes":"` +
			strings.Repeat(emoji, 10001) + `"}`,
			[]validationDetail{{"notes", "Too big: expected string to have <=10000 characters"}}},
		{"body null", `null`, []validationDetail{{"", "Invalid input: expected object, received null"}}},
	}
	for _, tc := range cases {
		before := len(f.recorder.entries)
		rec := f.do("POST", "/api/feature-markers", tc.body, jsonHeaders("user-1"))
		if tc.want == nil {
			if rec.Code != 201 {
				t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != 422 {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body.String())
			continue
		}
		got := validationDetails(t, rec)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v want %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s detail[%d] %v want %v", tc.name, i, got[i], tc.want[i])
			}
		}
		if len(f.recorder.entries) != before {
			t.Errorf("%s: audit bertambah pada 422", tc.name)
		}
	}
	// Sukses: trim tersimpan, default, snapshot email/role, Location, audit 1.
	before := len(f.recorder.entries)
	rec := f.do("POST", "/api/feature-markers",
		`{"pagePath":"  /app/x  ","featureName":"  Fitur X  "}`, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Fatalf("POST %d %s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["pagePath"] != "/app/x" || data["featureName"] != "Fitur X" ||
		data["category"] != "used_frequently" || data["frequency"] != "daily" ||
		data["status"] != "baru" || data["userEmail"] != "satu@uji.local" ||
		data["userRole"] != "user" || data["developerNotes"] != "" {
		t.Errorf("POST data %v", data)
	}
	if rec.Header().Get("Location") != "/api/feature-markers/"+data["id"].(string) {
		t.Errorf("Location %q", rec.Header().Get("Location"))
	}
	if len(f.recorder.entries) != before+1 {
		t.Fatalf("audit POST %d, want +1", len(f.recorder.entries)-before)
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.Action != "feature-markers.create" ||
		entry.Target != "/api/feature-markers/"+data["id"].(string) ||
		entry.Detail["category"] != "used_frequently" {
		t.Errorf("audit POST %+v", entry)
	}
	// Role koma mentah + null -> user.
	rec = f.do("POST", "/api/feature-markers",
		`{"pagePath":"/a","featureName":"F"}`, jsonHeaders("devcombo-1"))
	if decodeBody(t, rec)["data"].(map[string]any)["userRole"] != "user,developer" {
		t.Errorf("role koma snapshot: %s", rec.Body.String())
	}
	rec = f.do("POST", "/api/feature-markers",
		`{"pagePath":"/a","featureName":"F"}`, jsonHeaders("null-1"))
	if decodeBody(t, rec)["data"].(map[string]any)["userRole"] != "user" {
		t.Errorf("role null snapshot: %s", rec.Body.String())
	}
	// Api-key read POST 403; read-write POST sebagai pemilik.
	rec = f.do("POST", "/api/feature-markers",
		`{"pagePath":"/a","featureName":"F"}`, apiKeyHeaders("noc_readkey"))
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "READ_ONLY_API_KEY" {
		t.Errorf("read key POST %d %s", rec.Code, code)
	}
	rec = f.do("POST", "/api/feature-markers",
		`{"pagePath":"/a","featureName":"F"}`, apiKeyHeaders("noc_writekey"))
	if rec.Code != 201 || decodeBody(t, rec)["data"].(map[string]any)["userId"] != "user-1" {
		t.Errorf("write key POST %d %s", rec.Code, rec.Body.String())
	}
	// Cap 512 KiB: 413 bersarang.
	big := `{"pagePath":"/a","featureName":"F","notes":"` +
		strings.Repeat("a", 513<<10) + `"}`
	rec = f.do("POST", "/api/feature-markers", big, jsonHeaders("user-1"))
	if code, _ := errorCode(t, rec); rec.Code != 413 || code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("413 FM %d %s", rec.Code, code)
	}
}

func TestFeatureMarkersGetPatchDeleteRole(t *testing.T) {
	f := newBatch3Fixture(t)
	// GET id semua sesi, huruf besar kanonik, nil UUID 404, rusak 422.
	rec := f.do("GET", "/api/feature-markers/"+strings.ToUpper(markerID1),
		"", batch2SessionHeaders("user-2"))
	if rec.Code != 200 || decodeBody(t, rec)["data"].(map[string]any)["id"] != markerID1 {
		t.Errorf("GET id besar %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do("GET", "/api/feature-markers/00000000-0000-0000-0000-000000000000",
		"", batch2SessionHeaders("user-1"))
	if code, msg := errorCode(t, rec); rec.Code != 404 || code != "NOT_FOUND" ||
		msg != "Tanda fitur tidak ditemukan." {
		t.Errorf("GET nil %d %s %s", rec.Code, code, msg)
	}
	rec = f.do("GET", "/api/feature-markers/rusak", "", batch2SessionHeaders("user-1"))
	if rec.Code != 422 || validationDetails(t, rec)[0] !=
		(validationDetail{"", "ID tanda fitur tidak valid"}) {
		t.Errorf("GET rusak %d %s", rec.Code, rec.Body.String())
	}
	// Admin PATCH/DELETE 403 pesan persis, sebelum id/body.
	rec = f.do("PATCH", "/api/feature-markers/rusak", `{rusak`, jsonHeaders("admin-1"))
	if code, msg := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN" ||
		msg != "Hanya developer atau superadmin yang dapat memperbarui tanda fitur." {
		t.Errorf("admin PATCH %d %s %s", rec.Code, code, msg)
	}
	rec = f.do("DELETE", "/api/feature-markers/"+markerID1, "", batch2SessionHeaders("admin-1"))
	if code, msg := errorCode(t, rec); rec.Code != 403 ||
		msg != "Hanya developer atau superadmin yang dapat menghapus tanda fitur." {
		t.Errorf("admin DELETE %d %s %s", rec.Code, code, msg)
	}
	// Origin salah + admin = FORBIDDEN_ORIGIN dulu.
	h := jsonHeaders("admin-1")
	h["Origin"] = "https://jahat.example.test"
	rec = f.do("PATCH", "/api/feature-markers/"+markerID1, `{"status":"baru"}`, h)
	if code, _ := errorCode(t, rec); code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin admin PATCH %s", code)
	}
	// Role ditolak: user/spasi/kapital/null/kosong.
	for _, id := range []string{"user-1", "spacedev-1", "capdev-1", "null-1", "empty-1"} {
		rec = f.do("PATCH", "/api/feature-markers/"+markerID1,
			`{"status":"baru"}`, jsonHeaders(id))
		if rec.Code != 403 {
			t.Errorf("%s PATCH %d, want 403", id, rec.Code)
		}
	}
	// PATCH validasi: {} refine, status null, asing+refine, tak ada+rusak 422 dulu.
	cases := []struct {
		body string
		want []validationDetail
	}{
		{`{}`, []validationDetail{{"", "Sertakan status atau catatan developer untuk memperbarui tanda."}}},
		{`{"status":null}`, []validationDetail{{"status",
			`Invalid option: expected one of "baru"|"ditinjau"|"dikerjakan"|"selesai"`}}},
		{`{"foo":1}`, []validationDetail{
			{"", `Unrecognized key: "foo"`},
			{"", "Sertakan status atau catatan developer untuk memperbarui tanda."}}},
		{`{"developerNotes":""}`, nil},
	}
	for _, tc := range cases {
		rec = f.do("PATCH", "/api/feature-markers/"+markerID1, tc.body, jsonHeaders("dev-1"))
		if tc.want == nil {
			if rec.Code != 200 {
				t.Errorf("PATCH %s: %d %s", tc.body, rec.Code, rec.Body.String())
			}
			continue
		}
		got := validationDetails(t, rec)
		if rec.Code != 422 || len(got) != len(tc.want) {
			t.Errorf("PATCH %s: %d %v", tc.body, rec.Code, got)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("PATCH %s detail[%d] %v want %v", tc.body, i, got[i], tc.want[i])
			}
		}
	}
	rec = f.do("PATCH", "/api/feature-markers/00000000-0000-0000-0000-000000000000",
		`{"status":"x"}`, jsonHeaders("dev-1"))
	if rec.Code != 422 {
		t.Errorf("PATCH tak ada + body rusak %d, want 422 dulu", rec.Code)
	}
	rec = f.do("PATCH", "/api/feature-markers/00000000-0000-0000-0000-000000000000",
		`{"status":"baru"}`, jsonHeaders("dev-1"))
	if rec.Code != 404 {
		t.Errorf("PATCH tak ada %d, want 404", rec.Code)
	}
	// PATCH sukses developer + combo + adminsuper; audit tepat 1, fields saja.
	before := len(f.recorder.entries)
	rec = f.do("PATCH", "/api/feature-markers/"+strings.ToUpper(markerID1),
		`{"status":"dikerjakan","developerNotes":"catatan rahasia"}`,
		jsonHeaders("devcombo-1"))
	if rec.Code != 200 {
		t.Fatalf("PATCH combo %d %s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["status"] != "dikerjakan" || data["updatedAt"] != "2026-12-15T12:00:00.123Z" {
		t.Errorf("PATCH data %v", data)
	}
	if len(f.recorder.entries) != before+1 {
		t.Fatalf("audit PATCH +%d", len(f.recorder.entries)-before)
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.Action != "feature-markers.update" ||
		entry.Target != "/api/feature-markers/"+markerID1 {
		t.Errorf("audit PATCH %+v", entry)
	}
	if s := entry.Detail["fields"]; s == nil {
		t.Errorf("audit fields kosong: %+v", entry.Detail)
	}
	// Api-key developer PATCH lolos, admin ditolak.
	rec = f.do("PATCH", "/api/feature-markers/"+markerID1,
		`{"status":"selesai"}`, apiKeyHeaders("noc_devkey"))
	if rec.Code != 200 {
		t.Errorf("dev key PATCH %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do("PATCH", "/api/feature-markers/"+markerID1,
		`{"status":"selesai"}`, apiKeyHeaders("noc_adminkey"))
	if rec.Code != 403 {
		t.Errorf("admin key PATCH %d, want 403", rec.Code)
	}
	// DELETE sukses bentuk persis + audit 1; ulang 404.
	before = len(f.recorder.entries)
	rec = f.do("DELETE", "/api/feature-markers/"+markerID2, "", batch2SessionHeaders("super-1"))
	if rec.Code != 200 ||
		rec.Body.String() != `{"success":true,"message":"Tanda fitur berhasil dihapus."}` {
		t.Errorf("DELETE %d %s", rec.Code, rec.Body.String())
	}
	if len(f.recorder.entries) != before+1 ||
		f.recorder.entries[len(f.recorder.entries)-1].Action != "feature-markers.delete" {
		t.Errorf("audit DELETE salah")
	}
	rec = f.do("DELETE", "/api/feature-markers/"+markerID2, "", batch2SessionHeaders("super-1"))
	if rec.Code != 404 {
		t.Errorf("DELETE ulang %d, want 404", rec.Code)
	}
	// Method salah 405.
	rec = f.do("PUT", "/api/feature-markers", `{}`, jsonHeaders("dev-1"))
	if rec.Code != 405 {
		t.Errorf("PUT FM %d, want 405", rec.Code)
	}
}

func TestFeatureMarkersLoneSurrogateAndDotSegment(t *testing.T) {
	f := newBatch3Fixture(t)
	// Lone surrogate JSON: decoder Go -> U+FFFD (perbedaan tercatat §0;
	// legacy bisa 500 saat insert PG).
	rec := f.do("POST", "/api/feature-markers",
		`{"pagePath":"/a","featureName":"F","notes":"\ud800"}`,
		jsonHeaders("user-1"))
	if rec.Code != 201 ||
		decodeBody(t, rec)["data"].(map[string]any)["notes"] != "�" {
		t.Errorf("lone surrogate %d %s", rec.Code, rec.Body.String())
	}
	// Dot-segment ter-encode ganda dari proxy sampai Go -> 422 UUID.
	for _, id := range []string{"%252E", "%252E%252E"} {
		rec = f.do("GET", "/api/feature-markers/"+id, "", batch2SessionHeaders("user-1"))
		if rec.Code != 422 {
			t.Errorf("dot-segment %s: %d %s", id, rec.Code, rec.Body.String())
		}
	}
}
