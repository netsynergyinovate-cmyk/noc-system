package fase1

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestAppForPort(t *testing.T) {
	cases := map[string]string{
		"TCP/443": "HTTPS", "UDP/443": "QUIC", "ICMP/0": "ICMP", "TCP/80": "HTTP",
		"UDP/53": "DNS", "TCP/53": "Lainnya", "ICMP/8": "ICMP", "SCTP/443": "Lainnya",
		"UDP/27015": "Steam", "TCP/5222": "WhatsApp",
	}
	for in, want := range cases {
		var proto string
		var port int
		for i, c := range in {
			if c == '/' {
				proto = in[:i]
				for _, d := range in[i+1:] {
					port = port*10 + int(d-'0')
				}
			}
		}
		if got := AppForPort(proto, port); got != want {
			t.Errorf("AppForPort(%s) = %s, mau %s", in, got, want)
		}
	}
}

func TestMockNetflowGolden(t *testing.T) {
	got := SelectTopFlows(MockNetflowFlows(testNowSec, "1h"), NetflowQuery{Range: "1h", Limit: 3}, testNowSec)
	if len(got.Flows) != 3 {
		t.Fatalf("flows %d", len(got.Flows))
	}
	f := got.Flows[0]
	if f.ID != "flow-5999991-0" || f.SrcIP != "10.11.112.69" || f.SrcPort != 44381 || f.DstIP != "172.45.79.180" ||
		f.Protocol != "ICMP" || f.App != "ICMP" || f.Bytes != 833512582 || f.Packets != 623992 ||
		f.StartedAt != 1799997397 || f.DurationSec != 17 || f.EndedAt != 1799997414 {
		t.Fatalf("golden flow 0 salah: %+v", f)
	}
	f = got.Flows[2]
	if f.ID != "flow-5999989-0" || f.App != "QUIC" || f.Bytes != 47972302 {
		t.Fatalf("golden flow 2 salah: %+v", f)
	}
	if got.TotalBytes != 1218877606 || got.TotalPackets != 914534 {
		t.Fatalf("golden total salah: %+v", got)
	}
	// Deterministik.
	again := SelectTopFlows(MockNetflowFlows(testNowSec, "1h"), NetflowQuery{Range: "1h", Limit: 3}, testNowSec)
	if again.Flows[0] != got.Flows[0] {
		t.Fatal("mock harus deterministik")
	}
}

func TestBuildAuditCSV(t *testing.T) {
	rows := []AuditRow{
		{
			Action: "=cmd", Target: `a"b`, ActorName: strptr("Budi"), ActorEmail: nil,
			Detail:    json.RawMessage(`{ "summary" : "x" }`),
			CreatedAt: time.Unix(testNowSec, 123_000_000).UTC(),
		},
		{
			Action: "login", Target: "sesi", ActorName: nil, ActorEmail: strptr("sari@example.id"),
			Detail:    json.RawMessage(`null`),
			CreatedAt: time.Unix(testNowSec, 0).UTC(),
		},
		{
			Action: "+plus", Target: "t", ActorName: nil, ActorEmail: nil,
			Detail:    nil,
			CreatedAt: time.Unix(testNowSec, 0).UTC(),
		},
		{
			Action: "-minus", Target: "@target", ActorName: strptr(""), ActorEmail: strptr(""),
			Detail:    json.RawMessage(`{"a":1}`),
			CreatedAt: time.Unix(testNowSec, 0).UTC(),
		},
	}
	got := BuildAuditCSV(rows)
	want := "Waktu,Aksi,Target,Aktor,Detail\r\n" +
		"2027-01-15T08:00:00.123Z,'=cmd,\"a\"\"b\",Budi <null>,\"{\"\"summary\"\":\"\"x\"\"}\"\r\n" +
		"2027-01-15T08:00:00.000Z,login,sesi,sari@example.id,{}\r\n" +
		"2027-01-15T08:00:00.000Z,'+plus,t,Sistem,{}\r\n" +
		"2027-01-15T08:00:00.000Z,'-minus,'@target,,\"{\"\"a\"\":1}\"\r\n"
	if got != want {
		t.Fatalf("CSV salah:\n got %q\nwant %q", got, want)
	}
	// Kosong: hanya header + CRLF penutup.
	if got := BuildAuditCSV(nil); got != "Waktu,Aksi,Target,Aktor,Detail\r\n" {
		t.Fatalf("CSV kosong salah %q", got)
	}
}

func TestJSNumberString(t *testing.T) {
	cases := map[string]float64{
		"1e2": 100, "0x10": 16, "0X10": 16, "+5": 5, " 10 ": 10, "10.0": 10,
		"010": 10, "0b101": 5, "0o17": 15, "5.": 5, ".5": 0.5, "": 0, "  ": 0,
		"5.e3": 5000, "-0": 0, "08": 8,
	}
	for in, want := range cases {
		if got := JSNumberString(in); got != want {
			t.Errorf("Number(%q) = %v, mau %v", in, got, want)
		}
	}
	for _, in := range []string{"10abc", "0x", "1_000", "+0x10", "-0x10", "0b2", "5e", ".e5", "0o8", "abc"} {
		if got := JSNumberString(in); !math.IsNaN(got) {
			t.Errorf("Number(%q) = %v, mau NaN", in, got)
		}
	}
	if got := JSNumberString("Infinity"); !math.IsInf(got, 1) {
		t.Errorf("Infinity salah %v", got)
	}
	if got := JSNumberString("-Infinity"); !math.IsInf(got, -1) {
		t.Errorf("-Infinity salah %v", got)
	}
}

func TestParseIntJS(t *testing.T) {
	cases := map[string]float64{
		"10abc": 10, "10.9": 10, "0x10": 0, "  -42xyz": -42, "+5": 5, "007": 7, "5e2": 5,
	}
	for in, want := range cases {
		got, ok := ParseIntJS(in)
		if !ok || got != want {
			t.Errorf("parseInt(%q) = %v,%v mau %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"abc", "", ".5", "-", "  "} {
		if _, ok := ParseIntJS(in); ok {
			t.Errorf("parseInt(%q) harus NaN", in)
		}
	}
}

func TestValidZodUUID(t *testing.T) {
	valid := []string{
		"00000000-0000-0000-0000-000000000000",
		"ffffffff-ffff-ffff-ffff-ffffffffffff",
		"550e8400-e29b-41d4-a716-446655440000",
		"550E8400-E29B-41D4-A716-446655440000",
		"550e8400-e29b-11d4-8716-446655440000",
		"550e8400-e29b-81d4-b716-446655440000",
	}
	invalid := []string{
		"550e8400e29b41d4a716446655440000",
		"550e8400-e29b-91d4-a716-446655440000", // versi 9
		"550e8400-e29b-01d4-a716-446655440000", // versi 0 bukan nil
		"550e8400-e29b-41d4-c716-446655440000", // varian c
		"00000000-0000-0000-0000-000000000001",
		"ffffffff-ffff-ffff-ffff-fffffffffffe",
		"{550e8400-e29b-41d4-a716-446655440000}",
		" 550e8400-e29b-41d4-a716-446655440000",
		"router-1",
	}
	for _, s := range valid {
		if !ValidZodUUID(s) {
			t.Errorf("UUID sah ditolak: %s", s)
		}
	}
	for _, s := range invalid {
		if ValidZodUUID(s) {
			t.Errorf("UUID tidak sah diterima: %s", s)
		}
	}
}

func TestJSTrimAndLength(t *testing.T) {
	if got := JSTrim("\u00a0x\u00a0"); got != "x" {
		t.Errorf("trim NBSP salah %q", got)
	}
	if got := JSTrim("\ufeffx\ufeff"); got != "x" {
		t.Errorf("trim BOM salah %q", got)
	}
	if got := JSTrim("\u200bx\u200b"); got != "\u200bx\u200b" {
		t.Errorf("ZWSP tidak boleh dipangkas %q", got)
	}
	// Panjang zod = jumlah code point.
	if JSStringLength("😀😀") != 2 || JSStringLength("e\u0301") != 2 {
		t.Fatal("panjang string JS salah")
	}
	if got := EscapeLike(`50%_a\b`); got != `50\%\_a\\b` {
		t.Fatalf("escapeLike salah %q", got)
	}
}

func TestFormatISOms(t *testing.T) {
	if got := FormatISOms(time.Unix(testNowSec, 123_456_789).UTC()); got != "2027-01-15T08:00:00.123Z" {
		t.Fatalf("ISO salah %s", got)
	}
}
