package store

// Regresi gerbang korpus Batch 34: semantik JS/Node
// pada katalog rusak (pecahan/hilang/BOM/UTF-8 rusak),
// batch idx negatif, lowercase Unicode, pending
// Number(null)=0. Katalog fixture temp kecil saja.

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestBatch34GerbangDecodeUTF8Node(t *testing.T) {
	cases := map[string]string{
		"abc":              "abc",
		"\xed\xa0\xbd":     "\uFFFD\uFFFD\uFFFD",
		"\xe2\x82":         "\uFFFD",
		"\xc0\xaf":         "\uFFFD\uFFFD",
		"a\xff b":          "a\uFFFD b",
		"\xf0\x9f\x98\x80": "\U0001F600",
		"\xe0\x80\x80":     "\uFFFD\uFFFD\uFFFD",
		"\xf4\x90\x80\x80": "\uFFFD\uFFFD\uFFFD\uFFFD",
	}
	for in, want := range cases {
		if got := decodeUTF8Node34([]byte(in)); got != want {
			t.Errorf("decode %q = %q, want %q", in, got, want)
		}
	}
}

func TestBatch34GerbangTrimLowerJS(t *testing.T) {
	if got := jsTrim34("\uFEFF CREATE TABLE x \u00A0"); got != "CREATE TABLE x" {
		t.Errorf("trim BOM = %q", got)
	}
	cases := map[string]string{
		"İSTANBUL": "i\u0307stanbul",
		"ΣΊΓΜΑ":    "σίγμα",
		"ΟΣ":       "ος",
		"ΟΣΑ":      "οσα",
		"Iı":       "iı",
	}
	for in, want := range cases {
		if got := jsLower34(in); got != want {
			t.Errorf("lower %q = %q, want %q", in, got, want)
		}
	}
}

func TestBatch34GerbangPlanPecahanHilang(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := `{"entries":[{"idx":1.5,"when":1700000000000.5,"tag":"0001_b"},` +
		`{"when":1700000060000,"tag":"0002_c"},{"idx":3,"tag":"0003_d"},` +
		`{"idx":4,"when":1700000180000},{"idx":-4,"when":-1000,"tag":"0000_a"}]}`
	if err := os.WriteFile(filepath.Join(dir, "meta", "_journal.json"), []byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"0001_b.sql", "0002_c.sql", "0003_d.sql", "undefined.sql", "0000_a.sql"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("SELECT 1;"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := &Batch34Store{folder: dir}
	plan, err := s.LoadPlan34()
	if err != nil || len(plan) != 5 {
		t.Fatalf("plan = %v %v", plan, err)
	}
	byTag := map[string]PlanEntry34{}
	for _, e := range plan {
		byTag[e.Tag] = e
	}
	if byTag["0001_b"].Idx != 1.5 || byTag["0001_b"].FolderMillis != 1700000000000.5 {
		t.Errorf("pecahan = %+v", byTag["0001_b"])
	}
	if !math.IsNaN(byTag["0002_c"].Idx) || !math.IsNaN(byTag["0003_d"].FolderMillis) {
		t.Errorf("hilang bukan NaN: %+v %+v", byTag["0002_c"], byTag["0003_d"])
	}
	if byTag["undefined"].TagPresent {
		t.Errorf("tag hilang harus TagPresent=false")
	}
	if got := math.Floor(byTag["0000_a"].Idx/3) + 1; got != -1 {
		t.Errorf("batch idx -4 = %v, want -1", got)
	}
	// Pending: created_at NULL = 0, folderMillis NaN tidak pending.
	pending := pending34(plan, []AppliedRow34{{CreatedMillis: 0}})
	for _, e := range pending {
		if e.Tag == "0000_a" || e.Tag == "0003_d" {
			t.Errorf("pending salah memuat %s", e.Tag)
		}
	}
}

func TestBatch34GerbangHashUTF8RusakBOM(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "meta", "_journal.json"),
		[]byte(`{"entries":[{"idx":0,"when":1000,"tag":"0000_a"}]}`), 0o644)
	raw := []byte("\xef\xbb\xbfCREATE TABLE x (note text DEFAULT '\xff');")
	_ = os.WriteFile(filepath.Join(dir, "0000_a.sql"), raw, 0o644)
	s := &Batch34Store{folder: dir}
	plan, err := s.LoadPlan34()
	if err != nil || len(plan) != 1 {
		t.Fatalf("plan = %v %v", plan, err)
	}
	decoded := "\uFEFFCREATE TABLE x (note text DEFAULT '\uFFFD');"
	sum := sha256.Sum256([]byte(decoded))
	if plan[0].Hash != hex.EncodeToString(sum[:]) {
		t.Errorf("hash hasil decode = %s", plan[0].Hash)
	}
	if len(plan[0].Statements) != 1 ||
		plan[0].Statements[0] != "CREATE TABLE x (note text DEFAULT '\uFFFD');" {
		t.Errorf("statement BOM tidak ter-trim: %q", plan[0].Statements)
	}
}
