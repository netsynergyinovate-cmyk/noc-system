package store

import (
	"encoding/json"
	"strings"
	"testing"
)

// Regresi gerbang korpus Batch 35: checksum tipe
// eksotis, masked URL encoded, zod Infinity,
// normalisasi target.
func TestBatch35GerbangChecksumTipe(t *testing.T) {
	cases := []struct {
		oid  uint32
		text string
		want string
	}{
		{114, `{"z":1,"a":2}`, `{"z":1,"a":2}`},
		{3802, `{"a":2,"z":1}`, `{"a":2,"z":1}`},
		{701, "NaN", `null`},
		{701, "Infinity", `null`},
		{1184, "infinity", `null`},
		{1082, "-infinity", `null`},
		{1186, "1 year 2 mons 3 days 04:05:06.789",
			`{"years":1,"months":2,"days":3,"hours":4,"minutes":5,"seconds":6,"milliseconds":789}`},
		{1186, "-2 days", `{"days":-2}`},
		{1009, `{a,"b,c",NULL}`, `["a","b,c",null]`},
		{1007, `{1,-2,3}`, `[1,-2,3]`},
		{1009, `{}`, `[]`},
	}
	for _, c := range cases {
		raw, err := json.Marshal(nodePgValue35(c.oid, []byte(c.text), 0))
		if err != nil || string(raw) != c.want {
			t.Errorf("oid %d %q = %s err %v, mau %s",
				c.oid, c.text, raw, err, c.want)
		}
	}
}

func TestBatch35GerbangMaskedDanTarget(t *testing.T) {
	if got := maskDatabaseURL35(
		"postgres://user%40domain:rahasia@127.0.0.1:55495/db"); got !=
		"postgres://user%40domain:***@127.0.0.1:55495/db" {
		t.Errorf("masked encoded = %s", got)
	}
	got := normalizeTargetURL35(
		"POSTGRES://nobody@127.0.0.1:55495/db?sslmode=disable&x=1")
	if !strings.HasPrefix(got, "postgres://") ||
		strings.Contains(got, "x=1") {
		t.Errorf("normalize = %s", got)
	}
	_, issues := zodInt35(nil, "TRANSFER_BATCH_SIZE",
		jsNumber35("Infinity"), 10, 5000)
	if len(issues) != 1 || issues[0].Message !=
		"Invalid input: expected number, received Infinity" {
		t.Errorf("issues infinity = %+v", issues)
	}
}
