package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/store"
)

// Fake NotesStore in-memory dengan semantik kepemilikan/urutan yang sama
// dengan query PG (created_at DESC, id DESC).
type fakeNote struct {
	note    store.Note
	ownerID string
}

type fakeNotesStore struct {
	notes  []fakeNote
	owners map[string]store.AdminNote // ownerName/email per userID
	err    error
	nextID int
	now    time.Time
}

func (f *fakeNotesStore) sorted() []fakeNote {
	out := append([]fakeNote(nil), f.notes...)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].note.CreatedAt.Equal(out[j].note.CreatedAt) {
			return out[i].note.CreatedAt.After(out[j].note.CreatedAt)
		}
		return out[i].note.ID > out[j].note.ID
	})
	return out
}

func (f *fakeNotesStore) ListNotes(_ context.Context, userID string, limit, offset int) ([]store.Note, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := []store.Note{}
	skipped := 0
	for _, fn := range f.sorted() {
		if fn.ownerID != userID {
			continue
		}
		if skipped < offset {
			skipped++
			continue
		}
		if len(out) >= limit {
			break
		}
		out = append(out, fn.note)
	}
	return out, nil
}

func (f *fakeNotesStore) ListAnyNotes(_ context.Context, limit, offset int) ([]store.AdminNote, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := []store.AdminNote{}
	for i, fn := range f.sorted() {
		if i < offset {
			continue
		}
		if len(out) >= limit {
			break
		}
		owner := f.owners[fn.ownerID]
		out = append(out, store.AdminNote{Note: fn.note,
			OwnerName: owner.OwnerName, OwnerEmail: owner.OwnerEmail})
	}
	return out, nil
}

func (f *fakeNotesStore) GetNote(_ context.Context, userID, id string) (*store.Note, error) {
	if f.err != nil {
		return nil, f.err
	}
	for _, fn := range f.notes {
		if fn.note.ID == id && fn.ownerID == userID {
			n := fn.note
			return &n, nil
		}
	}
	return nil, nil
}

func (f *fakeNotesStore) CreateNote(_ context.Context, userID, title, content string) (*store.Note, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.nextID++
	n := store.Note{
		ID:        fakeUUID(f.nextID),
		Title:     title,
		Content:   content,
		CreatedAt: f.now,
		UpdatedAt: f.now,
	}
	f.notes = append(f.notes, fakeNote{n, userID})
	return &n, nil
}

func (f *fakeNotesStore) UpdateNote(_ context.Context, userID, id string, title, content *string, now time.Time) (*store.Note, error) {
	if f.err != nil {
		return nil, f.err
	}
	for i, fn := range f.notes {
		if fn.note.ID == id && fn.ownerID == userID {
			if title != nil {
				f.notes[i].note.Title = *title
			}
			if content != nil {
				f.notes[i].note.Content = *content
			}
			f.notes[i].note.UpdatedAt = now
			n := f.notes[i].note
			return &n, nil
		}
	}
	return nil, nil
}

func (f *fakeNotesStore) DeleteNote(_ context.Context, userID, id string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	for i, fn := range f.notes {
		if fn.note.ID == id && fn.ownerID == userID {
			f.notes = append(f.notes[:i], f.notes[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeNotesStore) DeleteAnyNote(_ context.Context, id string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	for i, fn := range f.notes {
		if fn.note.ID == id {
			f.notes = append(f.notes[:i], f.notes[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func fakeUUID(n int) string {
	return strings.Repeat("0", 8) + "-0000-4000-8000-" +
		strings.Repeat("0", 11) + string(rune('0'+n%10))
}

const (
	noteID1 = "11111111-1111-4111-8111-111111111111"
	noteID2 = "22222222-2222-4222-8222-222222222222"
	noteID3 = "33333333-3333-4333-8333-333333333333"
)

func batch2GuardStore() *fakeGuardStore {
	users := map[string]*store.GuardUser{}
	for id, role := range map[string]*string{
		"user-1": rolePtr("user"), "user-2": rolePtr("user"),
		"admin-1": rolePtr("admin"), "super-1": rolePtr("superadmin"),
		"dev-1": rolePtr("developer"), "space-1": rolePtr(" admin"),
		"cap-1": rolePtr("Admin"), "trail-1": rolePtr("admin "),
		"combo-1": rolePtr("user,admin"), "null-1": nil,
	} {
		users[id] = &store.GuardUser{ID: id, RawRole: role}
	}
	users["banned-1"] = &store.GuardUser{ID: "banned-1", RawRole: rolePtr("admin"), Banned: true}
	past := guardTestNow.Add(-time.Hour)
	users["unbanned-1"] = &store.GuardUser{ID: "unbanned-1", RawRole: rolePtr("user"),
		Banned: true, BanExpires: &past}
	exact := guardTestNow
	users["exact-1"] = &store.GuardUser{ID: "exact-1", RawRole: rolePtr("user"),
		Banned: true, BanExpires: &exact}
	keys := map[string]*store.APIKeyRecord{}
	addKey := func(token, id, access string, owner *store.GuardUser) {
		keys[auth.HashAPIKey(token)] = &store.APIKeyRecord{
			ID: id, UserID: owner.ID, Access: access, Owner: *owner}
	}
	addKey("noc_readkey", "key-read", "read", users["user-1"])
	addKey("noc_writekey", "key-write", "read-write", users["user-1"])
	addKey("noc_adminkey", "key-admin", "read-write", users["admin-1"])
	addKey("noc_nullkey", "key-null", "read-write", users["null-1"])
	addKey("noc_bannedkey", "key-banned", "read-write", users["banned-1"])
	addKey("noc_foreignkey", "key-foreign", "write", users["user-1"])
	return &fakeGuardStore{users: users, keys: keys}
}

type batch2Fixture struct {
	handler  http.Handler
	notes    *fakeNotesStore
	tutorial *fakeTutorialStore
	recorder *fakeRecorder
}

func newBatch2Fixture(t *testing.T) *batch2Fixture {
	t.Helper()
	guard, recorder := newTestGuard(t, batch2GuardStore())
	base := time.Date(2026, 12, 15, 10, 0, 0, 123_000_000, time.UTC)
	name, email := "Pemilik Satu", "satu@uji.local"
	notes := &fakeNotesStore{
		now: base.Add(time.Hour),
		owners: map[string]store.AdminNote{
			"user-1": {OwnerName: &name, OwnerEmail: &email},
			"user-2": {}, // ownerName/email NULL
		},
		notes: []fakeNote{
			{store.Note{ID: noteID1, Title: "Satu", Content: "isi 1", CreatedAt: base, UpdatedAt: base}, "user-1"},
			{store.Note{ID: noteID2, Title: "Dua", Content: "isi 2", CreatedAt: base, UpdatedAt: base}, "user-1"},
			{store.Note{ID: noteID3, Title: "Tiga", Content: "isi 3", CreatedAt: base.Add(time.Minute), UpdatedAt: base}, "user-2"},
		},
	}
	tutorial := &fakeTutorialStore{tips: map[string]store.Tip{}}
	handler := NewHandler(Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Guard:    guard,
		Notes:    notes,
		Tutorial: tutorial,
		Now:      func() time.Time { return base.Add(2 * time.Hour) },
	})
	return &batch2Fixture{handler, notes, tutorial, recorder}
}

func (f *batch2Fixture) do(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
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

func batch2SessionHeaders(userID string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + sessionJWT(userID),
		"Origin":        guardTestOrigin,
	}
}

func jsonHeaders(userID string) map[string]string {
	h := batch2SessionHeaders(userID)
	h["Content-Type"] = "application/json"
	return h
}

func apiKeyHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token,
		"Content-Type": "application/json"}
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body bukan JSON: %q (%v)", rec.Body.String(), err)
	}
	return body
}

func validationDetails(t *testing.T, rec *httptest.ResponseRecorder) []validationDetail {
	t.Helper()
	var body struct {
		Error struct {
			Code    string             `json:"code"`
			Details []validationDetail `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body bukan error validasi: %q", rec.Body.String())
	}
	if body.Error.Code != "VALIDATION_ERROR" {
		t.Fatalf("code = %q, want VALIDATION_ERROR; body %s", body.Error.Code, rec.Body.String())
	}
	return body.Error.Details
}

func TestNotesListPaginationAndOwnership(t *testing.T) {
	f := newBatch2Fixture(t)
	rec := f.do("GET", "/api/notes", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	assertGuardHeaders(t, rec)
	body := decodeBody(t, rec)
	data := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("data len %d, want 2 (milik sendiri saja)", len(data))
	}
	// Seri created_at sama: id DESC.
	if data[0].(map[string]any)["id"] != noteID2 || data[1].(map[string]any)["id"] != noteID1 {
		t.Errorf("urutan seri salah: %s", rec.Body.String())
	}
	first := data[0].(map[string]any)
	if _, leaked := first["userId"]; leaked {
		t.Error("userId bocor")
	}
	if first["createdAt"] != "2026-12-15T10:00:00.123Z" {
		t.Errorf("createdAt = %v", first["createdAt"])
	}
	meta := body["meta"].(map[string]any)
	if meta["limit"] != float64(20) || meta["offset"] != float64(0) || meta["hasMore"] != false {
		t.Errorf("meta = %v", meta)
	}
	if _, hasTotal := meta["total"]; hasTotal {
		t.Error("meta tidak boleh punya total")
	}

	// hasMore di batas limit / limit+1, offset melewati akhir.
	rec = f.do("GET", "/api/notes?limit=1", "", batch2SessionHeaders("user-1"))
	body = decodeBody(t, rec)
	if body["meta"].(map[string]any)["hasMore"] != true || len(body["data"].([]any)) != 1 {
		t.Errorf("limit=1: %s", rec.Body.String())
	}
	rec = f.do("GET", "/api/notes?limit=2&offset=2", "", batch2SessionHeaders("user-1"))
	body = decodeBody(t, rec)
	if len(body["data"].([]any)) != 0 || body["meta"].(map[string]any)["hasMore"] != false {
		t.Errorf("offset akhir: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("data kosong harus [] bukan null: %s", rec.Body.String())
	}
	// Koersi JS + duplikat terakhir menang.
	for _, q := range []string{"limit=0x2", "limit=2e0", "limit=%2B2", "limit=1&limit=2"} {
		rec = f.do("GET", "/api/notes?"+q, "", batch2SessionHeaders("user-1"))
		if rec.Code != 200 || decodeBody(t, rec)["meta"].(map[string]any)["limit"] != float64(2) {
			t.Errorf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
	}
}

func TestNotesListQueryValidation(t *testing.T) {
	f := newBatch2Fixture(t)
	cases := []struct {
		query string
		want  []validationDetail
	}{
		{"limit=abc", []validationDetail{{"limit", "limit harus angka."}}},
		{"limit=1.5", []validationDetail{{"limit", "limit harus bilangan bulat."}}},
		{"limit=0", []validationDetail{{"limit", "limit minimal 1."}}},
		{"limit=101", []validationDetail{{"limit", "limit maksimal 100."}}},
		{"limit=", []validationDetail{{"limit", "limit minimal 1."}}},
		{"limit=2&limit=", []validationDetail{{"limit", "limit minimal 1."}}},
		{"offset=-1", []validationDetail{{"offset", "offset minimal 0."}}},
		{"offset=1000001", []validationDetail{{"offset", "offset maksimal 1000000."}}},
		{"offset=abc", []validationDetail{{"offset", "offset harus angka."}}},
		{"foo=1", []validationDetail{{"", `Parameter tidak dikenal: "foo".`}}},
		{"limit=0&foo=1", []validationDetail{
			{"limit", "limit minimal 1."}, {"", `Parameter tidak dikenal: "foo".`}}},
	}
	for _, tc := range cases {
		rec := f.do("GET", "/api/notes?"+tc.query, "", batch2SessionHeaders("user-1"))
		if rec.Code != 422 {
			t.Errorf("%s: status %d", tc.query, rec.Code)
			continue
		}
		got := validationDetails(t, rec)
		if len(got) != len(tc.want) {
			t.Errorf("%s: details %v want %v", tc.query, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: detail[%d] %v want %v", tc.query, i, got[i], tc.want[i])
			}
		}
	}
}

func TestNotesCreateValidation(t *testing.T) {
	f := newBatch2Fixture(t)
	// zod 4 menghitung code point: emoji astral = 1, batas title
	// 160/161 dan content 10000/10001 emoji (bukan 80/81 ala UTF-16).
	emoji := "😀"
	cases := []struct {
		name string
		body string
		want []validationDetail // nil = sukses 201
	}{
		{"absen title", `{}`, []validationDetail{{"title", "title wajib diisi."}}},
		{"title null", `{"title":null}`, []validationDetail{{"title", "title harus teks."}}},
		{"title angka", `{"title":5}`, []validationDetail{{"title", "title harus teks."}}},
		{"title spasi", `{"title":"   "}`, []validationDetail{{"title", "title minimal 1 karakter."}}},
		{"title 161", `{"title":"` + strings.Repeat("a", 161) + `"}`,
			[]validationDetail{{"title", "title maksimal 160 karakter."}}},
		{"title 80 emoji", `{"title":"` + strings.Repeat(emoji, 80) + `"}`, nil},
		{"title 81 emoji", `{"title":"` + strings.Repeat(emoji, 81) + `"}`, nil},
		{"title 160 emoji", `{"title":"` + strings.Repeat(emoji, 160) + `"}`, nil},
		{"title 161 emoji", `{"title":"` + strings.Repeat(emoji, 161) + `"}`,
			[]validationDetail{{"title", "title maksimal 160 karakter."}}},
		{"title 159 ascii + 1 emoji", `{"title":"` + strings.Repeat("a", 159) + emoji + `"}`, nil},
		{"title 160 ascii + 1 emoji", `{"title":"` + strings.Repeat("a", 160) + emoji + `"}`,
			[]validationDetail{{"title", "title maksimal 160 karakter."}}},
		{"content bukan string", `{"title":"x","content":5}`,
			[]validationDetail{{"content", "content harus teks."}}},
		{"content null", `{"title":"x","content":null}`,
			[]validationDetail{{"content", "content harus teks."}}},
		{"content 10001", `{"title":"x","content":"` + strings.Repeat("a", 10001) + `"}`,
			[]validationDetail{{"content", "content maksimal 10000 karakter."}}},
		{"content 10000", `{"title":"x","content":"` + strings.Repeat("a", 10000) + `"}`, nil},
		{"content 6000 emoji", `{"title":"x","content":"` + strings.Repeat(emoji, 6000) + `"}`, nil},
		{"content 10000 emoji", `{"title":"x","content":"` + strings.Repeat(emoji, 10000) + `"}`, nil},
		{"content 10001 emoji", `{"title":"x","content":"` + strings.Repeat(emoji, 10001) + `"}`,
			[]validationDetail{{"content", "content maksimal 10000 karakter."}}},
		{"field asing", `{"title":"x","userId":"user-2"}`,
			[]validationDetail{{"", `Field tidak dikenal: "userId".`}}},
		{"asing banyak urutan", `{"title":"x","b":1,"a":2}`,
			[]validationDetail{{"", `Field tidak dikenal: "b", "a".`}}},
		{"title absen + asing", `{"userId":"user-2"}`,
			[]validationDetail{{"title", "title wajib diisi."},
				{"", `Field tidak dikenal: "userId".`}}},
		{"body array", `[]`, []validationDetail{{"", "Body harus berupa objek JSON."}}},
		{"body null", `null`, []validationDetail{{"", "Body harus berupa objek JSON."}}},
		{"body string", `"x"`, []validationDetail{{"", "Body harus berupa objek JSON."}}},
	}
	for _, tc := range cases {
		rec := f.do("POST", "/api/notes", tc.body, jsonHeaders("user-1"))
		if tc.want == nil {
			if rec.Code != 201 {
				t.Errorf("%s: status %d body %s", tc.name, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != 422 {
			t.Errorf("%s: status %d body %s", tc.name, rec.Code, rec.Body.String())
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
	}
}

// PATCH memakai skema title/content yang sama: batas astral code point.
func TestNotesPatchAstralLength(t *testing.T) {
	f := newBatch2Fixture(t)
	emoji := "😀"
	ok := `{"title":"` + strings.Repeat(emoji, 160) +
		`","content":"` + strings.Repeat(emoji, 10000) + `"}`
	if rec := f.do("PATCH", "/api/notes/"+noteID1, ok, jsonHeaders("user-1")); rec.Code != 200 {
		t.Errorf("patch 160/10000 emoji: %d %s", rec.Code, rec.Body.String())
	}
	over := `{"title":"` + strings.Repeat(emoji, 161) + `"}`
	rec := f.do("PATCH", "/api/notes/"+noteID1, over, jsonHeaders("user-1"))
	if rec.Code != 422 {
		t.Errorf("patch 161 emoji: %d %s", rec.Code, rec.Body.String())
	}
}

func TestNotesCreateSuccessTrimLocationAudit(t *testing.T) {
	f := newBatch2Fixture(t)
	rec := f.do("POST", "/api/notes", `{"title":"  Halo  "}`, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["title"] != "Halo" || data["content"] != "" {
		t.Errorf("data = %v (title ter-trim, content absen -> \"\")", data)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/notes/"+data["id"].(string) {
		t.Errorf("Location = %q", loc)
	}
	if len(f.recorder.entries) != 1 {
		t.Fatalf("audit entries %d, want 1", len(f.recorder.entries))
	}
	entry := f.recorder.entries[0]
	if entry.Action != "notes-created" || entry.Target != "/api/notes/"+data["id"].(string) ||
		entry.UserID != "user-1" {
		t.Errorf("audit = %+v", entry)
	}
	if strings.Contains(rec.Body.String(), "Halo  ") {
		t.Error("title tidak ter-trim di respons")
	}
}

func TestNotesBodyErrors(t *testing.T) {
	f := newBatch2Fixture(t)
	// Content-Type salah -> 415; charset boleh.
	h := jsonHeaders("user-1")
	h["Content-Type"] = "text/plain"
	rec := f.do("POST", "/api/notes", `{"title":"x"}`, h)
	if rec.Code != 415 {
		t.Errorf("text/plain: %d", rec.Code)
	}
	if code, _ := errorCode(t, rec); code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("code %q", code)
	}
	h["Content-Type"] = "application/json; charset=utf-8"
	if rec := f.do("POST", "/api/notes", `{"title":"x"}`, h); rec.Code != 201 {
		t.Errorf("charset: %d %s", rec.Code, rec.Body.String())
	}
	// JSON rusak + trailing data -> 400.
	for _, body := range []string{`{`, `{"title":"x"} {"a":1}`, ``} {
		rec := f.do("POST", "/api/notes", body, jsonHeaders("user-1"))
		if rec.Code != 400 {
			t.Errorf("body %q: %d", body, rec.Code)
		}
	}
	// Cap 128 KiB -> 413.
	big := `{"title":"x","content":"` + strings.Repeat("a", 130*1024) + `"}`
	rec = f.do("POST", "/api/notes", big, jsonHeaders("user-1"))
	if rec.Code != 413 {
		t.Errorf("cap: %d", rec.Code)
	}
	if code, _ := errorCode(t, rec); code != "PAYLOAD_TOO_LARGE" {
		t.Errorf("code %q", code)
	}
}

func TestNotesGetPatchDeleteOwnership(t *testing.T) {
	f := newBatch2Fixture(t)
	// Bukan milik == tidak ada, identik.
	for _, target := range []string{"/api/notes/" + noteID3,
		"/api/notes/99999999-9999-4999-8999-999999999999"} {
		rec := f.do("GET", target, "", batch2SessionHeaders("user-1"))
		if rec.Code != 404 {
			t.Errorf("GET %s: %d", target, rec.Code)
		}
		if code, msg := errorCode(t, rec); code != "NOT_FOUND" || msg != "Catatan tidak ditemukan." {
			t.Errorf("GET %s: %q %q", target, code, msg)
		}
	}
	// Id huruf besar sah, respons kanonik.
	rec := f.do("GET", "/api/notes/"+strings.ToUpper(noteID1), "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 || decodeBody(t, rec)["data"].(map[string]any)["id"] != noteID1 {
		t.Errorf("id uppercase: %d %s", rec.Code, rec.Body.String())
	}
	// Id buruk 422 sebelum body rusak.
	rec = f.do("PATCH", "/api/notes/bukan-uuid", `{rusak`, jsonHeaders("user-1"))
	if rec.Code != 422 {
		t.Errorf("PATCH id buruk + JSON rusak: %d, want 422", rec.Code)
	}
	if got := validationDetails(t, rec); len(got) != 1 || got[0].Message != "Format id harus UUID." {
		t.Errorf("details %v", got)
	}
	// PATCH parsial: content utuh, updatedAt maju, audit fields saja.
	rec = f.do("PATCH", "/api/notes/"+noteID1, `{"title":"Baru"}`, jsonHeaders("user-1"))
	if rec.Code != 200 {
		t.Fatalf("PATCH: %d %s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["title"] != "Baru" || data["content"] != "isi 1" {
		t.Errorf("PATCH parsial: %v", data)
	}
	if data["updatedAt"] != "2026-12-15T12:00:00.123Z" {
		t.Errorf("updatedAt = %v", data["updatedAt"])
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.Action != "notes-updated" || entry.Target != "/api/notes/"+noteID1 {
		t.Errorf("audit patch = %+v", entry)
	}
	// PATCH {} dan hanya asing.
	rec = f.do("PATCH", "/api/notes/"+noteID1, `{}`, jsonHeaders("user-1"))
	if got := validationDetails(t, rec); len(got) != 1 ||
		got[0].Message != "Isi title atau content untuk diperbarui." {
		t.Errorf("PATCH {{}}: %v", got)
	}
	rec = f.do("PATCH", "/api/notes/"+noteID1, `{"asing":1}`, jsonHeaders("user-1"))
	if got := validationDetails(t, rec); len(got) != 2 {
		t.Errorf("PATCH asing saja harus 2 detail: %v", got)
	}
	// PATCH bukan milik 404 tanpa perubahan.
	rec = f.do("PATCH", "/api/notes/"+noteID3, `{"title":"Bajak"}`, jsonHeaders("user-1"))
	if rec.Code != 404 {
		t.Errorf("PATCH bukan milik: %d", rec.Code)
	}
	// DELETE sukses 204 tanpa body/Content-Type, hapus ulang 404.
	auditBefore := len(f.recorder.entries)
	rec = f.do("DELETE", "/api/notes/"+noteID1, "", batch2SessionHeaders("user-1"))
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("DELETE: %d body %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "" {
		t.Errorf("204 Content-Type = %q, want kosong", ct)
	}
	assertGuardHeaders(t, rec)
	if len(f.recorder.entries) != auditBefore+1 {
		t.Error("DELETE sukses harus tepat 1 audit")
	}
	rec = f.do("DELETE", "/api/notes/"+noteID1, "", batch2SessionHeaders("user-1"))
	if rec.Code != 404 {
		t.Errorf("hapus ulang: %d", rec.Code)
	}
	if len(f.recorder.entries) != auditBefore+1 {
		t.Error("DELETE gagal tidak boleh audit")
	}
}

func TestAdminNotesPermissionMatrix(t *testing.T) {
	f := newBatch2Fixture(t)
	// Anonim 401 termasuk admin.
	rec := f.do("GET", "/api/admin/notes", "", nil)
	if rec.Code != 401 {
		t.Errorf("anonim admin: %d", rec.Code)
	}
	for _, user := range []string{"user-1", "space-1", "cap-1", "trail-1", "null-1"} {
		rec := f.do("GET", "/api/admin/notes", "", batch2SessionHeaders(user))
		if rec.Code != 403 {
			t.Errorf("%s GET admin: %d, want 403", user, rec.Code)
		}
		if code, _ := errorCode(t, rec); code != "FORBIDDEN" {
			t.Errorf("%s code %q", user, code)
		}
	}
	for _, user := range []string{"admin-1", "super-1", "dev-1", "combo-1"} {
		rec := f.do("GET", "/api/admin/notes", "", batch2SessionHeaders(user))
		if rec.Code != 200 {
			t.Errorf("%s GET admin: %d", user, rec.Code)
		}
	}
	// ownerName/ownerEmail hadir termasuk null.
	rec = f.do("GET", "/api/admin/notes?limit=100", "", batch2SessionHeaders("admin-1"))
	data := decodeBody(t, rec)["data"].([]any)
	if len(data) != 3 {
		t.Fatalf("admin data len %d", len(data))
	}
	byID := map[string]map[string]any{}
	for _, item := range data {
		m := item.(map[string]any)
		byID[m["id"].(string)] = m
	}
	if byID[noteID1]["ownerName"] != "Pemilik Satu" || byID[noteID1]["ownerEmail"] != "satu@uji.local" {
		t.Errorf("owner user-1: %v", byID[noteID1])
	}
	if byID[noteID3]["ownerName"] != nil || byID[noteID3]["ownerEmail"] != nil {
		t.Errorf("owner NULL harus JSON null: %v", byID[noteID3])
	}
	// Admin hapus milik siapa pun + audit.
	rec = f.do("DELETE", "/api/admin/notes/"+noteID3, "", batch2SessionHeaders("admin-1"))
	if rec.Code != 204 {
		t.Errorf("admin delete: %d", rec.Code)
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.Action != "admin-notes-deleted" || entry.Target != "/api/admin/notes/"+noteID3 {
		t.Errorf("audit admin delete = %+v", entry)
	}
	// User DELETE admin 403; origin salah menang atas permission.
	rec = f.do("DELETE", "/api/admin/notes/"+noteID1, "", batch2SessionHeaders("user-1"))
	if rec.Code != 403 {
		t.Errorf("user delete admin: %d", rec.Code)
	}
	badOrigin := batch2SessionHeaders("user-1")
	badOrigin["Origin"] = "https://jahat.example.test"
	rec = f.do("DELETE", "/api/admin/notes/"+noteID1, "", badOrigin)
	if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
		t.Errorf("origin vs permission: %d %q", rec.Code, code)
	}
}

func TestNotesAPIKeyAndSessionGuard(t *testing.T) {
	f := newBatch2Fixture(t)
	// Read key: GET lolos, mutasi 403 READ_ONLY_API_KEY.
	if rec := f.do("GET", "/api/notes", "", apiKeyHeaders("noc_readkey")); rec.Code != 200 {
		t.Errorf("read GET: %d", rec.Code)
	}
	for _, tc := range []struct{ method, target, body string }{
		{"POST", "/api/notes", `{"title":"x"}`},
		{"PATCH", "/api/notes/" + noteID1, `{"title":"x"}`},
		{"DELETE", "/api/notes/" + noteID1, ""},
		{"DELETE", "/api/admin/notes/" + noteID1, ""},
		{"POST", "/api/tutorial/content", `{"pagePath":"/x","pageTitle":"t","summary":"s"}`},
	} {
		rec := f.do(tc.method, tc.target, tc.body, apiKeyHeaders("noc_readkey"))
		if code, _ := errorCode(t, rec); rec.Code != 403 || code != "READ_ONLY_API_KEY" {
			t.Errorf("read %s %s: %d %q", tc.method, tc.target, rec.Code, code)
		}
	}
	// Read-write mutasi sebagai pemilik + audit apiKeyId/actorType.
	rec := f.do("POST", "/api/notes", `{"title":"via key"}`, apiKeyHeaders("noc_writekey"))
	if rec.Code != 201 {
		t.Fatalf("write key POST: %d %s", rec.Code, rec.Body.String())
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.UserID != "user-1" || entry.Detail["actorType"] != "api-key" ||
		entry.Detail["apiKeyId"] != "key-write" {
		t.Errorf("audit api-key = %+v detail %v", entry, entry.Detail)
	}
	// Key salah/banned/access asing -> 401 INVALID_API_KEY, tanpa
	// fallback cookie sah.
	for _, token := range []string{"noc_salah", "noc_bannedkey", "noc_foreignkey"} {
		h := apiKeyHeaders(token)
		h["Cookie"] = "noc_token=" + sessionJWT("admin-1")
		rec := f.do("GET", "/api/notes", "", h)
		if code, _ := errorCode(t, rec); rec.Code != 401 || code != "INVALID_API_KEY" {
			t.Errorf("%s: %d %q", token, rec.Code, code)
		}
	}
	// Origin asing dengan api-key tetap lolos.
	h := apiKeyHeaders("noc_writekey")
	h["Origin"] = "https://jahat.example.test"
	if rec := f.do("POST", "/api/notes", `{"title":"origin bebas"}`, h); rec.Code != 201 {
		t.Errorf("api-key origin asing: %d", rec.Code)
	}
	// Api-key pemilik role NULL: admin 403, notes sendiri lolos.
	if rec := f.do("GET", "/api/admin/notes", "", apiKeyHeaders("noc_nullkey")); rec.Code != 403 {
		t.Errorf("null key admin: %d", rec.Code)
	}
	if rec := f.do("GET", "/api/notes", "", apiKeyHeaders("noc_nullkey")); rec.Code != 200 {
		t.Errorf("null key notes: %d", rec.Code)
	}
	// Banned menyamar 401; banExpires lewat / == now lolos.
	if rec := f.do("GET", "/api/notes", "", batch2SessionHeaders("banned-1")); rec.Code != 401 {
		t.Errorf("banned: %d", rec.Code)
	}
	for _, user := range []string{"unbanned-1", "exact-1", "null-1"} {
		if rec := f.do("GET", "/api/notes", "", batch2SessionHeaders(user)); rec.Code != 200 {
			t.Errorf("%s notes sendiri: %d", user, rec.Code)
		}
	}
	// Cookie malformed -> 401 bukan 500; Bearer invalid tidak jatuh ke cookie.
	rec = f.do("GET", "/api/notes", "", map[string]string{"Cookie": "noc_token=%zz"})
	if rec.Code != 401 {
		t.Errorf("cookie malformed: %d", rec.Code)
	}
	rec = f.do("GET", "/api/notes", "", map[string]string{
		"Authorization": "Bearer bukan-jwt",
		"Cookie":        "noc_token=" + sessionJWT("user-1"),
	})
	if rec.Code != 401 {
		t.Errorf("bearer invalid + cookie sah: %d", rec.Code)
	}
	// Origin sesi mutasi salah/absen/cross-site -> 403 FORBIDDEN_ORIGIN.
	for _, h := range []map[string]string{
		{"Authorization": "Bearer " + sessionJWT("user-1"), "Content-Type": "application/json"},
		func() map[string]string {
			h := jsonHeaders("user-1")
			h["Sec-Fetch-Site"] = "cross-site"
			return h
		}(),
	} {
		rec := f.do("POST", "/api/notes", `{"title":"x"}`, h)
		if code, _ := errorCode(t, rec); rec.Code != 403 || code != "FORBIDDEN_ORIGIN" {
			t.Errorf("origin: %d %q", rec.Code, code)
		}
	}
}

func TestNotesStoreError500AndAuditFailSafe(t *testing.T) {
	f := newBatch2Fixture(t)
	f.notes.err = errors.New("db mati")
	rec := f.do("GET", "/api/notes", "", batch2SessionHeaders("user-1"))
	if rec.Code != 500 {
		t.Errorf("store error: %d", rec.Code)
	}
	if code, _ := errorCode(t, rec); code != "INTERNAL_ERROR" {
		t.Errorf("code %q", code)
	}
	f.notes.err = nil
	// Recorder gagal: mutasi tetap sukses (gagal-aman).
	f.recorder.err = errors.New("audit mati")
	rec = f.do("POST", "/api/notes", `{"title":"tetap jalan"}`, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Errorf("audit gagal-aman: %d", rec.Code)
	}
	// GET tidak audit.
	before := len(f.recorder.entries)
	f.recorder.err = nil
	_ = f.do("GET", "/api/notes", "", batch2SessionHeaders("user-1"))
	if len(f.recorder.entries) != before {
		t.Error("GET tidak boleh audit")
	}
}

func TestBatch2RouteRegistration(t *testing.T) {
	guard, _ := newTestGuard(t, batch2GuardStore())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Guard nil: 9 rute tidak terdaftar.
	h := NewHandler(Options{Logger: logger,
		Notes: &fakeNotesStore{}, Tutorial: &fakeTutorialStore{tips: map[string]store.Tip{}}})
	for _, target := range []string{"/api/notes", "/api/admin/notes", "/api/tutorial/content"} {
		req := httptest.NewRequest("GET", target, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Errorf("guard nil %s: %d, want 404", target, rec.Code)
		}
	}
	// Store satu domain nil: domain lain tetap terdaftar.
	h = NewHandler(Options{Logger: logger, Guard: guard, Notes: &fakeNotesStore{}})
	req := httptest.NewRequest("GET", "/api/tutorial/content", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("tutorial nil: %d", rec.Code)
	}
	req = httptest.NewRequest("GET", "/api/notes", nil)
	req.Header.Set("Authorization", "Bearer "+sessionJWT("user-1"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("notes tetap terdaftar: %d", rec.Code)
	}
	// Method salah langsung Go: 405 + Allow.
	f := newBatch2Fixture(t)
	rec = f.do("PUT", "/api/notes", "", batch2SessionHeaders("user-1"))
	if rec.Code != 405 || rec.Header().Get("Allow") == "" {
		t.Errorf("PUT /api/notes: %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

// Id "."/".." dari proxy tiba sebagai segmen %252E/%252E%252E (titik
// di-encode ganda agar parser URL tidak menormalisasi path); Go
// membacanya "%2E"/"%2E%2E" dan menjawab 422 UUID, bukan 404 induk.
func TestNotesDotSegmentID422(t *testing.T) {
	f := newBatch2Fixture(t)
	for _, target := range []string{
		"/api/notes/%252E", "/api/notes/%252E%252E",
	} {
		for _, method := range []string{"GET", "PATCH", "DELETE"} {
			rec := f.do(method, target, `{"title":"x"}`, jsonHeaders("user-1"))
			if rec.Code != 422 {
				t.Errorf("%s %s: %d %s, want 422", method, target, rec.Code, rec.Body.String())
			}
		}
	}
	rec := f.do("DELETE", "/api/admin/notes/%252E%252E", "", batch2SessionHeaders("admin-1"))
	if rec.Code != 422 {
		t.Errorf("DELETE admin dot-segment: %d %s, want 422", rec.Code, rec.Body.String())
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("id dot-segment tidak boleh audit, dapat %d", len(f.recorder.entries))
	}
}

// Content-Length terdeklarasi > cap ditolak dini: body tidak disentuh
// sama sekali. Deklarasi absen (chunked, -1) tetap dijaga cap streaming.
func TestReadCappedBodyContentLengthEarlyReject(t *testing.T) {
	reads := 0
	req := httptest.NewRequest("POST", "/api/notes", nil)
	req.ContentLength = notesBodyCap + 1
	req.Body = io.NopCloser(readerFunc(func([]byte) (int, error) {
		reads++
		return 0, errors.New("body tidak boleh dibaca")
	}))
	if _, tooLarge, err := readCappedBody(req, notesBodyCap); !tooLarge || err != nil {
		t.Errorf("CL > cap: tooLarge=%v err=%v, want true/nil", tooLarge, err)
	}
	if reads != 0 {
		t.Errorf("body dibaca %d kali, want 0 (tolak dini)", reads)
	}
	// Chunked tanpa deklarasi: isi melewati cap tetap tooLarge.
	req = httptest.NewRequest("POST", "/api/notes",
		strings.NewReader(strings.Repeat("a", notesBodyCap+1)))
	req.ContentLength = -1
	if _, tooLarge, err := readCappedBody(req, notesBodyCap); !tooLarge || err != nil {
		t.Errorf("chunked > cap: tooLarge=%v err=%v, want true/nil", tooLarge, err)
	}
	// Tepat cap lolos utuh.
	req = httptest.NewRequest("POST", "/api/notes",
		strings.NewReader(strings.Repeat("a", notesBodyCap)))
	body, tooLarge, err := readCappedBody(req, notesBodyCap)
	if tooLarge || err != nil || len(body) != notesBodyCap {
		t.Errorf("tepat cap: len=%d tooLarge=%v err=%v", len(body), tooLarge, err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
