package inventaris

import "testing"

func TestParseRangesPoolAsli(t *testing.T) {
	total, ranges, err := parseRanges("172.16.0.2-172.16.15.254")
	if err != nil || total != 4093 || len(ranges) != 1 {
		t.Fatalf("pool utama: total=%d err=%v", total, err)
	}
	total, _, err = parseRanges("10.30.1.100-10.30.1.254")
	if err != nil || total != 155 {
		t.Fatalf("pool tr069: total=%d err=%v", total, err)
	}
	if _, _, err := parseRanges("bukan-ip"); err == nil {
		t.Fatal("rentang rusak harus error")
	}
}

func TestSubnetCalcDanTumpangTindih(t *testing.T) {
	r, res, err := subnetCalc("172.16.0.0/20")
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 4096 || res.Usable != 4094 ||
		res.Network != "172.16.0.0" || res.Broadcast != "172.16.15.255" {
		t.Fatalf("hasil subnet salah: %+v", res)
	}
	_, poolRanges, _ := parseRanges("172.16.0.2-172.16.15.254")
	if !poolRanges[0].overlaps(r) {
		t.Fatal("pool utama harus tumpang tindih /20")
	}
	_, lain, _ := parseRanges("10.30.1.100-10.30.1.254")
	if lain[0].overlaps(r) {
		t.Fatal("pool TR-069 tidak boleh tumpang tindih")
	}
	if _, _, err := subnetCalc(""); err == nil {
		t.Fatal("input kosong harus error")
	}
}

func TestPoolKind(t *testing.T) {
	cases := map[string]string{
		"POOL-BRAS-RUNSNET": "normal", "ISOLIR": "isolir",
		"pool-tr069-pon5": "tr069", "TERMINATE": "isolir", "lainnya": "lain",
	}
	for name, want := range cases {
		if got := poolKind(name); got != want {
			t.Errorf("%s: %s != %s", name, got, want)
		}
	}
}
