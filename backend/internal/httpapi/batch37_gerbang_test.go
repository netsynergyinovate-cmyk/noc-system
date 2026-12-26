package httpapi

// Tes regresi gerbang korpus Batch 37: angka luap
// Infinity, lone surrogate, objek/array label,
// confirm rollback body bukan objek.

import (
	"math"
	"strings"
	"testing"
)

func TestBatch37GerbangParseInfinity(t *testing.T) {
	val, ok := parseJSON37([]byte(
		`{"host":"127.0.0.1","sshUser":"op","port":1e999}`), false)
	if !ok {
		t.Fatal("1e999 harus terparse sebagai Infinity JS")
	}
	obj := val.(*jObj)
	port, _ := obj.get("port")
	if f, isF := port.(float64); !isF || !math.IsInf(f, 1) {
		t.Fatalf("port=%v, mau +Inf", port)
	}
	v := newValidator37(val)
	v.intNum("port", false, f64p37(1), f64p37(65535))
	if len(v.issues) != 1 ||
		v.issues[0].Message !=
			"Invalid input: expected number, received Infinity" {
		t.Fatalf("issues=%+v", v.issues)
	}
	val, ok = parseJSON37([]byte(`{"port":-1e999}`), false)
	if !ok {
		t.Fatal("-1e999 harus terparse")
	}
	port, _ = val.(*jObj).get("port")
	if f, isF := port.(float64); !isF || !math.IsInf(f, -1) {
		t.Fatalf("port=%v, mau -Inf", port)
	}
}

func TestBatch37GerbangSurrogate(t *testing.T) {
	val, ok := parseJSON37([]byte(`{"label":"\ud800"}`), true)
	if !ok {
		t.Fatal("lone surrogate harus terparse")
	}
	label, _ := val.(*jObj).get("label")
	s, _ := label.(string)
	if s != "\xed\xa0\x80" {
		t.Fatalf("label byte=%q, mau WTF-8 U+D800", s)
	}
	// Pasangan sah tetap satu rune astral.
	val, ok = parseJSON37([]byte(`{"label":"\ud83d\ude00"}`), true)
	if !ok {
		t.Fatal("pasangan surrogate harus terparse")
	}
	label, _ = val.(*jObj).get("label")
	if label.(string) != "\U0001F600" {
		t.Fatalf("label=%q, mau emoji", label)
	}
	// Escape literal \\ud800 bukan lone surrogate.
	val, ok = parseJSON37([]byte(`{"label":"\\ud800"}`), true)
	if !ok {
		t.Fatal("escape literal harus terparse")
	}
	label, _ = val.(*jObj).get("label")
	if label.(string) != `\ud800` {
		t.Fatalf("label=%q, mau literal", label)
	}
}

func TestBatch37GerbangConvertDanJSString(t *testing.T) {
	val, _ := parseJSON37([]byte(
		`{"type":{"x":1},"label":["a",null,"b"]}`), true)
	obj := val.(*jObj)
	typ, _ := obj.get("type")
	converted := convertValue37(typ)
	raw, err := converted.(interface{ MarshalJSON() ([]byte, error) }).
		MarshalJSON()
	if err != nil || string(raw) != `{"x":1}` {
		t.Fatalf("converted=%s err=%v", raw, err)
	}
	label, _ := obj.get("label")
	if got := jsStringH37(label); got != "a,,b" {
		t.Fatalf("jsString array=%q, mau a,,b", got)
	}
	if got := jsStringH37([]any{"a"}); got != "a" {
		t.Fatalf("jsString [a]=%q", got)
	}
}

func TestBatch37GerbangRollbackBukanObjek(t *testing.T) {
	// Body null: hanya issue objek, tanpa confirm
	// (korpus valid-rollback-null).
	body := jsonOrEmpty37([]byte(`null`))
	v := newValidator37(body)
	if v.obj != nil {
		t.Fatal("body null bukan objek")
	}
	if len(v.issues) != 1 ||
		!strings.Contains(v.issues[0].Message, "received null") {
		t.Fatalf("issues=%+v", v.issues)
	}
}
