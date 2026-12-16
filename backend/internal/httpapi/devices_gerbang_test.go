package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"noc-isp/backend/internal/store"
)

// Gerbang Batch 4: 4 blocker pesan 500 datar disamakan legacy.

func TestV8JSONErrorMessages(t *testing.T) {
	cases := []struct{ body, want string }{
		{"", "Unexpected end of JSON input"},
		{" ", "Unexpected end of JSON input"},
		{"{rusak", "Expected property name or '}' in JSON at position 1 (line 1 column 2)"},
		{"{", "Expected property name or '}' in JSON at position 1 (line 1 column 2)"},
		{`{"a"`, "Expected ':' after property name in JSON at position 4 (line 1 column 5)"},
		{`{"a":`, "Unexpected end of JSON input"},
		{`{"a":1`, "Expected ',' or '}' after property value in JSON at position 6 (line 1 column 7)"},
		{`{"a":1,`, "Expected double-quoted property name in JSON at position 7 (line 1 column 8)"},
		{`{"a":1,}`, "Expected double-quoted property name in JSON at position 7 (line 1 column 8)"},
		{`{"a" 1}`, "Expected ':' after property name in JSON at position 5 (line 1 column 6)"},
		{`{"a":}`, `Unexpected token '}', "{"a":}" is not valid JSON`},
		{"{,}", "Expected property name or '}' in JSON at position 1 (line 1 column 2)"},
		{"[1,", "Unexpected end of JSON input"},
		{"[1,]", `Unexpected token ']', "[1,]" is not valid JSON`},
		{"[1 2]", "Expected ',' or ']' after array element in JSON at position 3 (line 1 column 4)"},
		{"[,1]", `Unexpected token ',', "[,1]" is not valid JSON`},
		{"tru", "Unexpected end of JSON input"},
		{"truex", "Unexpected non-whitespace character after JSON at position 4 (line 1 column 5)"},
		{"[falsx]", `Unexpected token 'x', "[falsx]" is not valid JSON`},
		{"01", "Unexpected number in JSON at position 1 (line 1 column 2)"},
		{"1e", "Exponent part is missing a number in JSON at position 2 (line 1 column 3)"},
		{"1e+", "Exponent part is missing a number in JSON at position 3 (line 1 column 4)"},
		{"-", "No number after minus sign in JSON at position 1 (line 1 column 2)"},
		{"-.5", "No number after minus sign in JSON at position 1 (line 1 column 2)"},
		{"+1", `Unexpected token '+', "+1" is not valid JSON`},
		{".5", `Unexpected token '.', ".5" is not valid JSON`},
		{`"abc`, "Unterminated string in JSON at position 4 (line 1 column 5)"},
		{`"a\x"`, "Bad escaped character in JSON at position 3 (line 1 column 4)"},
		{"\"a\nb\"", "Bad control character in string literal in JSON at position 2 (line 1 column 3)"},
		{`"\u12"`, "Bad Unicode escape in JSON at position 5 (line 1 column 6)"},
		{`"\u12zz"`, "Bad Unicode escape in JSON at position 5 (line 1 column 6)"},
		{`"\"`, "Unterminated string in JSON at position 3 (line 1 column 4)"},
		{"{}x", "Unexpected non-whitespace character after JSON at position 2 (line 1 column 3)"},
		{"x", `Unexpected token 'x', "x" is not valid JSON`},
		{"NaN", `"NaN" is not valid JSON`},
		{"Infinity", `"Infinity" is not valid JSON`},
		{"undefined", `"undefined" is not valid JSON`},
		{" NaN ", `Unexpected token 'N', " NaN " is not valid JSON`},
		{"'single'", `Unexpected token ''', "'single'" is not valid JSON`},
		{"1.", "Unterminated fractional number in JSON at position 2 (line 1 column 3)"},
		{"\t\r\n{rusak", "Expected property name or '}' in JSON at position 4 (line 2 column 2)"},
		{"{\r\nrusak", "Expected property name or '}' in JSON at position 3 (line 2 column 1)"},
		{`{"a":"😀😀" @}`, "Expected ',' or '}' after property value in JSON at position 12 (line 1 column 13)"},
		{strings.Repeat("x", 100), `Unexpected token 'x', "xxxxxxxxxx"... is not valid JSON`},
		{strings.Repeat(" ", 50) + "@" + strings.Repeat("y", 100),
			`Unexpected token '@', ..."          @yyyyyyyyy"... is not valid JSON`},
		{"t0", "Unexpected number in JSON at position 1 (line 1 column 2)"},
		{`t"`, "Unexpected string in JSON at position 1 (line 1 column 2)"},
		{strings.Repeat(" ", 10) + "@" + strings.Repeat("y", 30),
			`Unexpected token '@', ..."          @yyyyyyyyy"... is not valid JSON`},
		{"\ufeff{rusak", "Expected property name or '}' in JSON at position 1 (line 1 column 2)"},
	}
	for _, c := range cases {
		raw := jsJSONErrorMessage([]byte(c.body))
		var got string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Errorf("body %q: raw %s tidak ter-decode: %v", c.body, raw, err)
			continue
		}
		if got != c.want {
			t.Errorf("body %q:\n got %q\nwant %q", c.body, got, c.want)
		}
	}
	// Token separuh emoji: literal respons harus \ud83d persis
	// JSON.stringify legacy, bukan U+FFFD.
	if raw := string(jsJSONErrorMessage([]byte("😀"))); raw !=
		`"Unexpected token '\ud83d', \"😀\" is not valid JSON"` {
		t.Errorf("token emoji raw = %s", raw)
	}
	if raw := string(jsJSONErrorMessage([]byte(`"\😀"`))); raw !=
		`"Unexpected token '\ud83d', \"\"\\😀\"\" is not valid JSON"` {
		t.Errorf("escape astral raw = %s", raw)
	}
	// Byte UTF-8 rusak = U+FFFD ala TextDecoder request.json.
	if raw := string(jsJSONErrorMessage([]byte{0xff})); raw !=
		`"Unexpected token '�', \"�\" is not valid JSON"` {
		t.Errorf("byte rusak raw = %s", raw)
	}
	// Urutan terpotong E2 82 = satu U+FFFD (maximal subpart).
	if raw := string(jsJSONErrorMessage([]byte{0xe2, 0x82})); raw !=
		`"Unexpected token '�', \"�\" is not valid JSON"` {
		t.Errorf("utf8 terpotong raw = %s", raw)
	}
}

func TestRelationsBrokenJSONExactLegacy(t *testing.T) {
	f := newBatch4Fixture(t)
	rec := f.do("POST", "/api/devices/relations", "{rusak", "user-1")
	want := `{"error":"Gagal menyimpan relasi perangkat.","message":"Expected property name or '}' in JSON at position 1 (line 1 column 2)"}`
	if rec.Code != 500 || rec.Body.String() != want {
		t.Errorf("POST rusak = %d %s\nwant %s", rec.Code, rec.Body, want)
	}
	rec = f.do("PATCH", "/api/devices/relations/rel-f1", "{rusak", "user-1")
	want = `{"error":"Gagal memperbarui relasi perangkat.","message":"Expected property name or '}' in JSON at position 1 (line 1 column 2)"}`
	if rec.Code != 500 || rec.Body.String() != want {
		t.Errorf("PATCH rusak = %d %s\nwant %s", rec.Code, rec.Body, want)
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit JSON rusak = %d, want 0", len(f.recorder.entries))
	}
}

func TestTreeCycleMessagesExactLegacy(t *testing.T) {
	f := newBatch4Fixture(t)
	cases := []struct {
		err  error
		want string
	}{
		// self1 korpus: siklus 1 simpul.
		{&store.HierarchyCycleError{Length: 1, FirstIndex: 0, LastIndex: 0},
			"Converting circular structure to JSON\n    --> starting at object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    --- index 0 closes the circle"},
		// cycleA korpus: siklus 2 simpul jalur penuh.
		{&store.HierarchyCycleError{Length: 2, FirstIndex: 0, LastIndex: 0},
			"Converting circular structure to JSON\n    --> starting at object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    |     index 0 -> object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    --- index 0 closes the circle"},
		// Indeks bukan nol dua sisi.
		{&store.HierarchyCycleError{Length: 2, FirstIndex: 1, LastIndex: 2},
			"Converting circular structure to JSON\n    --> starting at object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    |     index 1 -> object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    --- index 2 closes the circle"},
		// Siklus >=3: elipsis V8.
		{&store.HierarchyCycleError{Length: 3, FirstIndex: 1, LastIndex: 2},
			"Converting circular structure to JSON\n    --> starting at object with constructor 'Object'\n    |     property 'children' -> object with constructor 'Array'\n    |     index 1 -> object with constructor 'Object'\n    |     ...\n    |     property 'children' -> object with constructor 'Array'\n    --- index 2 closes the circle"},
	}
	for _, c := range cases {
		f.devices.treeErr = c.err
		rec := f.do("GET", "/api/devices/hierarchy/tree?rootId=cycleA", "", "user-1")
		var body struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
		if rec.Code != 500 || body.Error != "Gagal memuat pohon hierarki perangkat." ||
			body.Message != c.want {
			t.Errorf("tree siklus = %d %+v\nwant message %q", rec.Code, body, c.want)
		}
	}
}

// Cap kedalaman v8Parser (blocker Galang): body '[' 256 KiB persis
// cap body tidak boleh rekursi tanpa batas / meledakkan stack.
func TestV8JSONErrorDepthCap(t *testing.T) {
	// Tepat 10.000 tingkat masih di-parse sampai ujung: galat V8
	// asli (array terdalam kosong, sisanya tak tertutup), bukan
	// pesan cadangan cap.
	body := strings.Repeat("[", v8MaxDepth) + "]"
	want := "Expected ',' or ']' after array element in JSON at position 10001 (line 1 column 10002)"
	if raw := string(jsJSONErrorMessage([]byte(body))); raw !=
		`"`+strings.ReplaceAll(want, `"`, `\"`)+`"` {
		t.Errorf("kedalaman tepat cap raw = %s, want pesan %q", raw, want)
	}
	// Di atas cap (array maupun objek): pesan cadangan yang sama
	// seperti nesting sah >10.000 yang ditolak decoder Go.
	for _, body := range []string{
		strings.Repeat("[", v8MaxDepth+1),
		strings.Repeat("[", 256<<10),
		strings.Repeat(`{"a":`, v8MaxDepth+1),
	} {
		if raw := string(jsJSONErrorMessage([]byte(body))); raw !=
			`"Unexpected end of JSON input"` {
			t.Errorf("body %d byte raw = %s, want pesan cadangan cap",
				len(body), raw)
		}
	}
	// Ujung-ke-ujung handler: '[' x 256 KiB = persis cap body,
	// 500 datar pesan cadangan, nol audit, proses tetap hidup.
	f := newBatch4Fixture(t)
	rec := f.do("POST", "/api/devices/relations",
		strings.Repeat("[", 256<<10), "user-1")
	wantBody := `{"error":"Gagal menyimpan relasi perangkat.","message":"Unexpected end of JSON input"}`
	if rec.Code != 500 || rec.Body.String() != wantBody {
		t.Errorf("POST '[' 256KiB = %d %s\nwant %s",
			rec.Code, rec.Body, wantBody)
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit '[' 256KiB = %d, want 0", len(f.recorder.entries))
	}
}

// BOM ganda (minor Dewi): TextDecoder legacy menelan satu BOM,
// BOM kedua sampai ke JSON.parse = Unexpected token. Handler tidak
// boleh menelan dua kali (trim + decode trim lagi).
func TestRelationsDoubleBOMExactLegacy(t *testing.T) {
	f := newBatch4Fixture(t)
	rec := f.do("POST", "/api/devices/relations", "\ufeff\ufeff{}", "user-1")
	want := "{\"error\":\"Gagal menyimpan relasi perangkat.\",\"message\":\"Unexpected token '\ufeff', \\\"\ufeff{}\\\" is not valid JSON\"}"
	if rec.Code != 500 || rec.Body.String() != want {
		t.Errorf("POST BOM ganda = %d %q\nwant %q", rec.Code, rec.Body, want)
	}
	rec = f.do("PATCH", "/api/devices/relations/rel-f1", "\ufeff\ufeff{}", "user-1")
	want = "{\"error\":\"Gagal memperbarui relasi perangkat.\",\"message\":\"Unexpected token '\ufeff', \\\"\ufeff{}\\\" is not valid JSON\"}"
	if rec.Code != 500 || rec.Body.String() != want {
		t.Errorf("PATCH BOM ganda = %d %q\nwant %q", rec.Code, rec.Body, want)
	}
	// BOM tunggal tetap ditelan: {} sah, lanjut validasi (bukan 500).
	rec = f.do("POST", "/api/devices/relations", "\ufeff{}", "user-1")
	if rec.Code == 500 {
		t.Errorf("POST BOM tunggal = 500 %s, want bukan 500", rec.Body)
	}
	if len(f.recorder.entries) != 0 {
		t.Errorf("audit BOM = %d, want 0", len(f.recorder.entries))
	}
}
