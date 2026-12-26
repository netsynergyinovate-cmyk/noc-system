package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"noc-isp/backend/internal/store"
)

type fakeTutorialStore struct {
	tips    map[string]store.Tip
	getErr  error
	listErr error
	saveErr error
	saved   []store.Tip
}

func (f *fakeTutorialStore) GetTip(_ context.Context, pagePath string) (*store.Tip, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	tip, ok := f.tips[pagePath]
	if !ok {
		return nil, nil
	}
	return &tip, nil
}

func (f *fakeTutorialStore) ListTips(_ context.Context) ([]store.Tip, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := []store.Tip{}
	for _, tip := range f.tips {
		out = append(out, tip)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PagePath < out[j].PagePath })
	return out, nil
}

func (f *fakeTutorialStore) SaveTip(_ context.Context, tip store.Tip) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.tips[tip.PagePath] = tip
	f.saved = append(f.saved, tip)
	return nil
}

func TestTutorialGetSingle(t *testing.T) {
	f := newBatch2Fixture(t)
	// Registry fallback.
	rec := f.do("GET", "/api/tutorial/content?page=/app", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Fatalf("registry: %d %s", rec.Code, rec.Body.String())
	}
	data := decodeBody(t, rec)["data"].(map[string]any)
	if data["pagePath"] != "/app" || data["pageTitle"] == "" {
		t.Errorf("data registry: %v", data)
	}
	// DB menang atas registry.
	f.tutorial.tips["/app"] = store.Tip{PagePath: "/app", PageTitle: "Dari DB",
		Summary: "ringkas", Metrics: json.RawMessage(`[]`),
		Troubleshooting: json.RawMessage(`[]`)}
	rec = f.do("GET", "/api/tutorial/content?page=/app", "", batch2SessionHeaders("user-1"))
	if decodeBody(t, rec)["data"].(map[string]any)["pageTitle"] != "Dari DB" {
		t.Errorf("DB harus menang: %s", rec.Body.String())
	}
	// DB mati: registry fallback tetap 200.
	f.tutorial.getErr = errors.New("db mati")
	rec = f.do("GET", "/api/tutorial/content?page=/app/alert", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Errorf("DB mati fallback: %d", rec.Code)
	}
	f.tutorial.getErr = nil
	// Tidak ditemukan: 404 datar persis.
	rec = f.do("GET", "/api/tutorial/content?page=/tidak-ada", "", batch2SessionHeaders("user-1"))
	if rec.Code != 404 ||
		rec.Body.String() != `{"error":"Tips untuk halaman \"/tidak-ada\" tidak ditemukan"}` {
		t.Errorf("tidak-ada: %d %s", rec.Code, rec.Body.String())
	}
	// Prototype registry legacy (korpus gerbang Batch 32):
	// __proto__ data kosong, anggota fungsi {} kosong.
	rec = f.do("GET", "/api/tutorial/content?page=__proto__", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 || rec.Body.String() != `{"data":{}}` {
		t.Errorf("__proto__: %d %s", rec.Code, rec.Body.String())
	}
	for _, page := range []string{"constructor", "toString", "hasOwnProperty"} {
		rec = f.do("GET", "/api/tutorial/content?page="+page, "", batch2SessionHeaders("user-1"))
		if rec.Code != 200 || rec.Body.String() != `{}` {
			t.Errorf("page=%s: %d %s", page, rec.Code, rec.Body.String())
		}
	}
	// Duplikat page pertama menang; parameter asing diabaikan.
	rec = f.do("GET", "/api/tutorial/content?page=/app&page=/tidak-ada&asing=1",
		"", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Errorf("duplikat page: %d", rec.Code)
	}
	// Anonim 401 bersarang dari guard.
	rec = f.do("GET", "/api/tutorial/content?page=/app", "", nil)
	if rec.Code != 401 {
		t.Errorf("anonim: %d", rec.Code)
	}
}

func TestTutorialGetAll(t *testing.T) {
	f := newBatch2Fixture(t)
	f.tutorial.tips["/app"] = store.Tip{PagePath: "/app", PageTitle: "DB Menang",
		Summary: "s", Metrics: json.RawMessage(`[]`), Troubleshooting: json.RawMessage(`[]`)}
	f.tutorial.tips["/baru"] = store.Tip{PagePath: "/baru", PageTitle: "Baru",
		Summary: "s", Metrics: json.RawMessage(`[]`), Troubleshooting: json.RawMessage(`[]`)}
	for _, target := range []string{"/api/tutorial/content", "/api/tutorial/content?page="} {
		rec := f.do("GET", target, "", batch2SessionHeaders("user-1"))
		if rec.Code != 200 {
			t.Fatalf("%s: %d", target, rec.Code)
		}
		body := decodeBody(t, rec)
		if body["total"] != float64(17) {
			t.Errorf("%s total %v, want 17", target, body["total"])
		}
		data := body["data"].(map[string]any)
		if data["/app"].(map[string]any)["pageTitle"] != "DB Menang" {
			t.Errorf("DB menimpa registry: %v", data["/app"])
		}
		// Kunci registry pertama tetap /app; kunci baru di belakang.
		raw := rec.Body.String()
		if !strings.HasPrefix(raw, `{"data":{"/app":`) {
			t.Errorf("urutan kunci awal: %.60s", raw)
		}
		if idx := strings.Index(raw, `"/baru"`); idx < strings.Index(raw, `"/app/onboarding"`) {
			t.Error("kunci DB baru harus di belakang registry")
		}
	}
	// DB mati: registry saja, total 16.
	f.tutorial.listErr = errors.New("db mati")
	rec := f.do("GET", "/api/tutorial/content", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 || decodeBody(t, rec)["total"] != float64(16) {
		t.Errorf("DB mati semua: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTutorialPost(t *testing.T) {
	f := newBatch2Fixture(t)
	// Role user + tanpa Content-Type tetap jalan (paritas Q5).
	h := batch2SessionHeaders("user-1")
	rec := f.do("POST", "/api/tutorial/content",
		`{"pagePath":"/x","pageTitle":"Judul","summary":"Ringkas","asing":1}`, h)
	if rec.Code != 201 {
		t.Fatalf("POST user: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	data := body["data"].(map[string]any)
	if data["pagePath"] != "/x" || len(data["metrics"].([]any)) != 0 {
		t.Errorf("echo: %v", data)
	}
	if _, leaked := data["asing"]; leaked {
		t.Error("field asing harus dibuang")
	}
	if body["message"] != `Tips halaman "/x" berhasil disimpan ke database.` {
		t.Errorf("message %v", body["message"])
	}
	if rec.Header().Get("Location") != "" {
		t.Error("POST tutorial tanpa Location")
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	if entry.Action != "tutorial-updated" || entry.Target != "/api/tutorial/content" ||
		entry.Detail["pagePath"] != "/x" {
		t.Errorf("audit tutorial = %+v detail %v", entry, entry.Detail)
	}
	if _, hasSummary := entry.Detail["summary"]; hasSummary {
		t.Error("summary tidak boleh masuk audit")
	}
	// Metrics tipe apa pun apa adanya; null -> [].
	rec = f.do("POST", "/api/tutorial/content",
		`{"pagePath":"/y","pageTitle":"t","summary":"s","metrics":"teks","troubleshooting":null}`,
		jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Fatalf("metrics teks: %d", rec.Code)
	}
	data = decodeBody(t, rec)["data"].(map[string]any)
	if data["metrics"] != "teks" || len(data["troubleshooting"].([]any)) != 0 {
		t.Errorf("metrics apa adanya: %v", data)
	}
	// __proto__ tersimpan sebagai baris biasa.
	rec = f.do("POST", "/api/tutorial/content",
		`{"pagePath":"__proto__","pageTitle":"t","summary":"s"}`, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Errorf("__proto__: %d", rec.Code)
	}
	rec = f.do("GET", "/api/tutorial/content?page=__proto__", "", batch2SessionHeaders("user-1"))
	if rec.Code != 200 {
		t.Errorf("GET __proto__ tersimpan: %d", rec.Code)
	}
	// DB gagal tetap 201 echo.
	f.tutorial.saveErr = errors.New("db mati")
	rec = f.do("POST", "/api/tutorial/content",
		`{"pagePath":"/z","pageTitle":"t","summary":"s"}`, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Errorf("DB gagal tetap 201: %d", rec.Code)
	}
	f.tutorial.saveErr = nil
	// Api-key read-write lolos.
	rec = f.do("POST", "/api/tutorial/content",
		`{"pagePath":"/k","pageTitle":"t","summary":"s"}`, apiKeyHeaders("noc_writekey"))
	if rec.Code != 201 {
		t.Errorf("api-key write: %d", rec.Code)
	}
}

func TestTutorialPostValidation(t *testing.T) {
	f := newBatch2Fixture(t)
	// JSON rusak/kosong 400 datar.
	for _, body := range []string{`{`, ``} {
		rec := f.do("POST", "/api/tutorial/content", body, jsonHeaders("user-1"))
		if rec.Code != 400 || rec.Body.String() != `{"error":"Payload JSON tidak valid"}` {
			t.Errorf("body %q: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	// Field absen/kosong/non-string, body null/array: 422 datar sama.
	for _, body := range []string{
		`{}`, `{"pagePath":"/x"}`, `{"pagePath":"","pageTitle":"t","summary":"s"}`,
		`{"pagePath":5,"pageTitle":"t","summary":"s"}`,
		`{"pagePath":"/x","pageTitle":null,"summary":"s"}`,
		`null`, `[]`, `"teks"`, `5`,
	} {
		rec := f.do("POST", "/api/tutorial/content", body, jsonHeaders("user-1"))
		want := `{"error":"pagePath, pageTitle, dan summary wajib diisi"}`
		if rec.Code != 422 || rec.Body.String() != want {
			t.Errorf("body %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	// Cap 256 KiB: 413 datar.
	big := `{"pagePath":"/x","pageTitle":"t","summary":"` +
		strings.Repeat("a", 260*1024) + `"}`
	rec := f.do("POST", "/api/tutorial/content", big, jsonHeaders("user-1"))
	if rec.Code != 413 || rec.Body.String() != `{"error":"Payload terlalu besar"}` {
		t.Errorf("cap: %d %s", rec.Code, rec.Body.String())
	}
	// Gagal validasi tidak audit.
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit harus 0, dapat %d", len(f.recorder.entries))
	}
}

// pagePath panjang (pola berjeda, lolos pola secret) dipotong 256 rune
// di detail audit saja; data tersimpan tetap utuh.
func TestTutorialPostAuditPagePathCapped(t *testing.T) {
	f := newBatch2Fixture(t)
	longPath := strings.Repeat("abcd. ", 100) // 600 karakter
	body := `{"pagePath":"` + longPath + `","pageTitle":"t","summary":"s"}`
	rec := f.do("POST", "/api/tutorial/content", body, jsonHeaders("user-1"))
	if rec.Code != 201 {
		t.Fatalf("POST pagePath panjang: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.tutorial.saved[len(f.tutorial.saved)-1].PagePath; got != longPath {
		t.Errorf("pagePath tersimpan berubah: %d karakter", len(got))
	}
	entry := f.recorder.entries[len(f.recorder.entries)-1]
	detailPath, _ := entry.Detail["pagePath"].(string)
	if len([]rune(detailPath)) != auditPagePathMaxRunes ||
		detailPath != longPath[:auditPagePathMaxRunes] {
		t.Errorf("detail audit pagePath = %d rune, want potong %d",
			len([]rune(detailPath)), auditPagePathMaxRunes)
	}
}
