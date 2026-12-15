package httpapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

func TestAlignmentBodyWeirdness(t *testing.T) {
	f := newBatch4Fixture(t)
	cases := []struct {
		body   string
		status int
		steps  string // representasi steps diteruskan; "" = bawaan nil
	}{
		{``, 200, ""},
		{`{rusak`, 200, ""},
		{`null`, 500, "-"},
		{`[]`, 200, ""},
		{`"teks"`, 200, ""},
		{`{}`, 200, ""},
		{`{"steps":null}`, 200, ""},
		{`{"steps":[]}`, 200, "[]"},
		{`{"steps":["routers","routers","customers","asing",5,null]}`, 200,
			`[routers routers customers asing 5 <nil>]`},
		{`{"steps":"routers"}`, 200, `[r o u t e r s]`},
		{`{"steps":5}`, 500, "-"},
		{`{"steps":{}}`, 500, "-"},
		{`{"steps":true}`, 500, "-"},
	}
	for _, c := range cases {
		before := f.alignment.calls
		rec := f.do("POST", "/api/alignment", c.body, "user-1")
		if rec.Code != c.status {
			t.Errorf("body %q = %d %s, want %d", c.body, rec.Code, rec.Body, c.status)
			continue
		}
		if c.steps == "-" {
			if f.alignment.calls != before {
				t.Errorf("body %q tetap menjalankan alignment", c.body)
			}
			continue
		}
		got := ""
		if f.alignment.steps != nil {
			got = strings.TrimSpace(strings.ReplaceAll(
				strings.Trim(fmtSprint(f.alignment.steps), "[]"), "  ", " "))
			got = "[" + got + "]"
			if len(f.alignment.steps) == 0 {
				got = "[]"
			}
		}
		if got != c.steps {
			t.Errorf("body %q steps = %q, want %q", c.body, got, c.steps)
		}
	}
	// GET mock + recentRuns snake_case; DB gagal -> [] tetap 200.
	f.alignment.runs = []store.AlignmentRunRow{{ID: "run-1", Module: "data_alignment",
		SyncType: "alignment", Direction: "bidirectional", Status: "completed",
		StartedAt: time.Unix(1_800_000_000, 0)}}
	rec := f.do("GET", "/api/alignment/status", "", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sync_type":"alignment"`) ||
		!strings.Contains(rec.Body.String(), `"lastGlobalTickAt":"2026-10-13T08:50:05.000Z"`) {
		t.Errorf("alignment status = %d %s", rec.Code, rec.Body)
	}
	f.alignment.runErr = errors.New("db mati")
	f.alignment.runs = nil
	rec = f.do("GET", "/api/alignment", "", "user-1")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"recentRuns":[]`) {
		t.Errorf("alignment db gagal = %d %s", rec.Code, rec.Body)
	}
	// Report gagal -> 500 bentuk {data:report}.
	msg := "koneksi gagal"
	f.alignment.report = store.AlignmentReport{Success: false, ErrorMessage: &msg}
	rec = f.do("POST", "/api/alignment", `{}`, "user-1")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), `"success":false`) {
		t.Errorf("alignment report gagal = %d %s", rec.Code, rec.Body)
	}
	// Cap 16 KiB.
	big := `{"steps":["` + strings.Repeat("a", 20_000) + `"]}`
	if rec := f.do("POST", "/api/alignment", big, "user-1"); rec.Code != 413 {
		t.Errorf("cap alignment = %d", rec.Code)
	}
}

func fmtSprint(v any) string {
	b, _ := json.Marshal(v)
	// Ubah JSON array jadi mirip fmt %v untuk perbandingan steps.
	s := strings.Trim(string(b), "[]")
	s = strings.ReplaceAll(s, `"`, "")
	s = strings.ReplaceAll(s, ",", " ")
	s = strings.ReplaceAll(s, "null", "<nil>")
	return "[" + s + "]"
}
