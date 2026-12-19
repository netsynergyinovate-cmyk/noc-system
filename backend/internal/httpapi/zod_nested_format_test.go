package httpapi

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"noc-isp/backend/internal/store"
)

// Contoh details persis keluaran zod 4.5.4 error.format()
// (diverifikasi empiris node + zod pohon, Q5): urutan _errors,
// kunci indeks naik dulu, union gabungan dua cabang.

func parseBody(t *testing.T, raw string) any {
	t.Helper()
	v, err := store.ParseJSJSON([]byte(raw))
	if err != nil {
		t.Fatalf("ParseJSJSON %q: %v", raw, err)
	}
	return v
}

func formatJSON(t *testing.T, issues []zodIssue) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(buildZodNestedFormat(issues)); err != nil {
		t.Fatalf("marshal format: %v", err)
	}
	return strings.TrimRight(buf.String(), "\n")
}

func TestZodNestedFormatShapeDeep(t *testing.T) {
	body := parseBody(t, `{"name":"a","shapes":[{"id":"","type":"oval",
		"coordinates":[1,2,3],
		"properties":{"width":"x","geoCoordinates":"y"}}]}`)
	_, issues := validateDrawingCreate(body)
	want := `{"_errors":[],"shapes":{"0":{"_errors":[],"id":{"_errors":["Too small: expected string to have >=1 characters"]},"type":{"_errors":["Invalid option: expected one of \"rectangle\"|\"circle\"|\"arrow\"|\"line\"|\"text\"|\"polygon\""]},"coordinates":{"0":{"_errors":["Invalid input: expected tuple, received number"]},"1":{"_errors":["Invalid input: expected tuple, received number"]},"2":{"_errors":["Invalid input: expected tuple, received number"]},"_errors":["Too big: expected array to have <=2 items"]},"properties":{"_errors":[],"width":{"_errors":["Invalid input: expected number, received string"]},"geoCoordinates":{"_errors":["Invalid input: expected tuple, received string","Invalid input: expected array, received string"]}}},"_errors":[]}}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format shape dalam:\n got %s\nwant %s", got, want)
	}
}

func TestZodNestedFormatCoordMixed(t *testing.T) {
	body := parseBody(t, `{"name":"a","shapes":[{"id":"s","type":"line",
		"coordinates":[[1,"a"],[3]],"properties":{}}]}`)
	_, issues := validateDrawingCreate(body)
	want := `{"_errors":[],"shapes":{"0":{"_errors":[],"coordinates":{"0":{"1":{"_errors":["Invalid input: expected number, received string"]},"_errors":["Invalid input: expected number, received array"]},"1":{"_errors":["Invalid input: expected number, received array","Too small: expected array to have >=2 items"]},"_errors":[]}},"_errors":[]}}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format coord mixed:\n got %s\nwant %s", got, want)
	}
}

func TestZodNestedFormatGeoDeep(t *testing.T) {
	body := parseBody(t, `{"name":"a","shapes":[{"id":"s","type":"line",
		"coordinates":[1,2],
		"properties":{"geoCoordinates":[[1,2],[3,"x"]]}}]}`)
	_, issues := validateDrawingCreate(body)
	want := `{"_errors":[],"shapes":{"0":{"_errors":[],"properties":{"_errors":[],"geoCoordinates":{"0":{"_errors":["Invalid input: expected number, received array"]},"1":{"1":{"_errors":["Invalid input: expected number, received string"]},"_errors":["Invalid input: expected number, received array"]},"_errors":[]}}},"_errors":[]}}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format geo dalam:\n got %s\nwant %s", got, want)
	}
}

func TestZodNestedFormatBatchReorderRoot(t *testing.T) {
	_, issues := validateDrawingBatch(parseBody(t,
		`{"layers":[{"description":null},{"id":5}]}`))
	want := `{"_errors":[],"layers":{"0":{"_errors":[],"id":{"_errors":["Invalid input: expected string, received undefined"]}},"1":{"_errors":[],"id":{"_errors":["Invalid input: expected string, received number"]}},"_errors":[]}}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format batch:\n got %s\nwant %s", got, want)
	}

	_, issues = validateDrawingReorder(parseBody(t, `{"layers":[{"id":""}]}`))
	want = `{"_errors":[],"layers":{"0":{"_errors":[],"id":{"_errors":["ID lapisan wajib diisi"]},"zIndex":{"_errors":["Invalid input: expected number, received undefined"]}},"_errors":[]}}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format reorder:\n got %s\nwant %s", got, want)
	}

	_, issues = validateDrawingCreate(nil)
	want = `{"_errors":["Invalid input: expected object, received null"]}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format root null:\n got %s\nwant %s", got, want)
	}

	_, issues = validateDrawingCreate(parseBody(t, `[1]`))
	want = `{"_errors":["Invalid input: expected object, received array"]}`
	if got := formatJSON(t, issues); got != want {
		t.Errorf("format root array:\n got %s\nwant %s", got, want)
	}
}

func TestDrawingValidationSemantics(t *testing.T) {
	// name spasi lolos zod (trim service -> ""), 51 emoji lolos.
	in, issues := validateDrawingCreate(parseBody(t,
		`{"name":"   ","shapes":[]}`))
	if len(issues) != 0 || in.Name == nil || *in.Name != "   " {
		t.Errorf("name spasi: issues=%v in=%+v", issues, in)
	}
	emoji := strings.Repeat("😀", 51)
	if _, issues := validateDrawingCreate(parseBody(t,
		`{"name":"`+emoji+`"}`)); len(issues) != 0 {
		t.Errorf("51 emoji harus lolos: %v", issues)
	}
	// description null: batch sah, PATCH ditolak.
	if _, issues := validateDrawingBatch(parseBody(t,
		`{"layers":[{"id":"a","description":null}]}`)); len(issues) != 0 {
		t.Errorf("batch description null harus sah: %v", issues)
	}
	if _, issues := validateDrawingUpdate(parseBody(t,
		`{"description":null}`)); len(issues) != 1 {
		t.Errorf("PATCH description null harus 1 issue: %v", issues)
	}
	// batch kosong sah, reorder kosong 400 (issue min).
	if items, issues := validateDrawingBatch(parseBody(t,
		`{"layers":[]}`)); len(issues) != 0 || len(items) != 0 {
		t.Errorf("batch kosong: items=%v issues=%v", items, issues)
	}
	if _, issues := validateDrawingReorder(parseBody(t,
		`{"layers":[]}`)); len(issues) != 1 ||
		issues[0].msg != "Minimal satu lapisan untuk diurutkan" {
		t.Errorf("reorder kosong: %v", issues)
	}
	// PATCH {} sah.
	if _, issues := validateDrawingUpdate(parseBody(t, `{}`)); len(issues) != 0 {
		t.Errorf("PATCH {} harus sah: %v", issues)
	}
	// 1e999 Infinity ditolak, -0 lolos, opacity string ditolak.
	if _, issues := validateDrawingOpacity(parseBody(t,
		`{"opacity":1e999}`)); len(issues) != 1 ||
		!strings.Contains(issues[0].msg, "received Infinity") {
		t.Errorf("opacity 1e999: %v", issues)
	}
	if _, issues := validateDrawingOpacity(parseBody(t,
		`{"opacity":-0}`)); len(issues) != 0 {
		t.Errorf("opacity -0 harus lolos: %v", issues)
	}
	if _, issues := validateDrawingOpacity(parseBody(t,
		`{"opacity":"0.5"}`)); len(issues) != 1 {
		t.Errorf("opacity string harus ditolak: %v", issues)
	}
	// coordinates [] sah; field asing ter-strip semua level.
	in, issues = validateDrawingCreate(parseBody(t, `{
		"name":"a","asing":1,"shapes":[{"id":"s","type":"line",
		"coordinates":[],"asing":2,
		"properties":{"width":3,"asing":4}}]}`))
	if len(issues) != 0 {
		t.Fatalf("strip shapes issues: %v", issues)
	}
	b, _ := json.Marshal(in.Shapes)
	want := `[{"id":"s","type":"line","coordinates":[],"properties":{"width":3}}]`
	if string(b) != want {
		t.Errorf("shapes ter-strip = %s, want %s", b, want)
	}
	// zIndex int4-overflow sah zod (500 DB nanti), >2^53-1 ditolak.
	if _, issues := validateDrawingCreate(parseBody(t,
		`{"name":"a","zIndex":2147483648}`)); len(issues) != 0 {
		t.Errorf("zIndex int4-overflow harus sah zod: %v", issues)
	}
	if _, issues := validateDrawingCreate(parseBody(t,
		`{"name":"a","zIndex":9007199254740992}`)); len(issues) != 1 {
		t.Errorf("zIndex >safe harus ditolak: %v", issues)
	}
}
