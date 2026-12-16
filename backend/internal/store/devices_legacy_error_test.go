package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDrizzleInsertLoneSurrogateExactKorpus(t *testing.T) {
	in := CreateRelationInput{
		ParentID: "srv1", ChildID: "free3", RelationType: "distribution",
		Status:  "active",
		Details: json.RawMessage(`{"x":"\ud800"}`),
	}
	err := legacyDetailsError(in.Details, func(param string) string {
		return drizzleInsertRelationError("11111111-2222-4333-8444-555555555555", in, param)
	})
	if err == nil {
		t.Fatal("lone surrogate tidak terdeteksi")
	}
	want := `Failed query: insert into "network_device_relations" ("id", "parent_id", "child_id", "relation_type", "parent_port", "child_port", "status", "details", "created_at", "updated_at") values ($1, $2, $3, $4, default, default, $5, $6, default, default) returning "id", "parent_id", "child_id", "relation_type", "parent_port", "child_port", "status", "details", "created_at", "updated_at"` +
		"\nparams: 11111111-2222-4333-8444-555555555555,srv1,free3,distribution,active," +
		`{"x":"\ud800"}`
	if err.Error() != want {
		t.Errorf("pesan insert:\n got %q\nwant %q", err.Error(), want)
	}
}

func TestDrizzleInsertPortsPresent(t *testing.T) {
	parentPort := "P1"
	in := CreateRelationInput{
		ParentID: "srv1", ChildID: "free3", RelationType: "distribution",
		ParentPort: &parentPort, Status: "standby",
		Details: json.RawMessage(`{"x":"\udc00"}`),
	}
	err := legacyDetailsError(in.Details, func(param string) string {
		return drizzleInsertRelationError("id-baru", in, param)
	})
	if err == nil {
		t.Fatal("lone surrogate rendah tidak terdeteksi")
	}
	// parent_port param $5, child_port default, geser placeholder.
	if !strings.Contains(err.Error(), "values ($1, $2, $3, $4, $5, default, $6, $7, default, default)") ||
		!strings.HasSuffix(err.Error(), `params: id-baru,srv1,free3,distribution,P1,standby,{"x":"\udc00"}`) {
		t.Errorf("pesan insert port = %q", err.Error())
	}
}

func TestDrizzleUpdateMessages(t *testing.T) {
	childPort := "C2"
	upsert := drizzleUpsertRelationError("rel-1", nil, &childPort, "active", `{"x":"\ud800"}`)
	if !strings.HasPrefix(upsert, `Failed query: update "network_device_relations" set "parent_port" = $1, "child_port" = $2, "status" = $3, "details" = $4, "updated_at" = $5 where "network_device_relations"."id" = $6 returning `) ||
		!strings.Contains(upsert, "\nparams: ,C2,active,{\"x\":\"\\ud800\"},20") ||
		!strings.HasSuffix(upsert, "Z,rel-1") {
		t.Errorf("pesan upsert = %q", upsert)
	}
	patch := drizzlePatchRelationError("rel-1", "feeder", nil, &childPort, "standby", `{"x":"\ud800"}`)
	if !strings.HasPrefix(patch, `Failed query: update "network_device_relations" set "relation_type" = $1, "parent_port" = $2, "child_port" = $3, "status" = $4, "details" = $5, "updated_at" = $6 where "network_device_relations"."id" = $7 returning `) ||
		!strings.Contains(patch, "\nparams: feeder,,C2,standby,{\"x\":\"\\ud800\"},20") ||
		!strings.HasSuffix(patch, "Z,rel-1") {
		t.Errorf("pesan patch = %q", patch)
	}
}

func TestLegacyDetailsTrigger(t *testing.T) {
	bad := []string{
		`{"x":"\ud800"}`, `{"x":"\udc00"}`, `{"\ud800":1}`,
		`{"x":["aman",{"y":"\ud83d"}]}`, `{"x":"\u0000"}`,
		`{"x":"\ud800\ud800"}`, `{"x":"\udc00\ud800"}`,
	}
	for _, raw := range bad {
		if err := legacyDetailsError(json.RawMessage(raw),
			func(string) string { return "gagal" }); err == nil {
			t.Errorf("details %s harus memicu", raw)
		}
	}
	good := []string{
		`{}`, `{"x":"\ud83d\ude00"}`, `{"x":"😀"}`,
		`{"x":"\\ud800"}`, `{"x":1e100}`, `{"x":"aman"}`,
	}
	for _, raw := range good {
		if err := legacyDetailsError(json.RawMessage(raw),
			func(string) string { return "gagal" }); err != nil {
			t.Errorf("details %s tidak boleh memicu: %v", raw, err)
		}
	}
	if err := legacyDetailsError(nil, func(string) string { return "gagal" }); err != nil {
		t.Errorf("details nil memicu: %v", err)
	}
}

func TestJSStringifyDetails(t *testing.T) {
	cases := []struct{ raw, want string }{
		{`{ "x" : "\uD800" , "n" : 1.50 }`, `{"x":"\ud800","n":1.5}`},
		{`{"b":1,"2":"dua","a":2,"10":"sepuluh","1":"satu","b":3}`,
			`{"1":"satu","2":"dua","10":"sepuluh","b":3,"a":2}`},
		{`{"x":1e999,"y":-0,"z":12345678901234567890}`,
			`{"x":null,"y":0,"z":12345678901234567000}`},
		{`{"x":"a\nb\"c\\d\u0001e"}`, `{"x":"a\nb\"c\\d\u0001e"}`},
		{`{"x":[true,false,null,0.000001,0.0000001,1e21,1e20]}`,
			`{"x":[true,false,null,0.000001,1e-7,1e+21,100000000000000000000]}`},
	}
	for _, c := range cases {
		got, _, ok := jsStringifyDetails(json.RawMessage(c.raw))
		if !ok || got != c.want {
			t.Errorf("stringify %s:\n got %q ok=%v\nwant %q", c.raw, got, ok, c.want)
		}
	}
}

func TestJSNumberString(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"}, {1, "1"}, {-1.5, "-1.5"}, {100, "100"},
		{0.1, "0.1"}, {1e20, "100000000000000000000"},
		{1e21, "1e+21"}, {1.5e21, "1.5e+21"},
		{0.000001, "0.000001"}, {0.0000001, "1e-7"},
		{123456789, "123456789"}, {1e100, "1e+100"},
	}
	for _, c := range cases {
		if got := jsNumberString(c.in); got != c.want {
			t.Errorf("jsNumberString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Cap kedalaman jsParser/writeJSValue (blocker Galang): details
// bersarang sangat dalam tidak meledakkan stack; di bawah cap
// paritas pemicu lone surrogate tetap.
func TestJSStringifyDetailsDepthCap(t *testing.T) {
	deep := strings.Repeat("[", 256<<10)
	if _, _, ok := jsStringifyDetails(json.RawMessage(deep)); ok {
		t.Error("details '[' 256KiB harus gagal parse di cap, bukan ok")
	}
	if err := legacyDetailsError(json.RawMessage(deep),
		func(string) string { return "gagal" }); err != nil {
		t.Errorf("details di atas cap memicu: %v", err)
	}
	// 9.999 tingkat + lone surrogate di dasar: tetap terdeteksi.
	raw := strings.Repeat("[", jsMaxDepth-1) + `"\ud800"` +
		strings.Repeat("]", jsMaxDepth-1)
	got, bad, ok := jsStringifyDetails(json.RawMessage(raw))
	if !ok || !bad || got != raw {
		t.Errorf("details dalam sah ok=%v bad=%v sama=%v",
			ok, bad, got == raw)
	}
}
