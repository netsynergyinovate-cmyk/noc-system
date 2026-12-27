package optical

import (
	"strings"
	"testing"
)

func f(v float64) *float64 { return &v }

func TestSortWorstDeltaDuluLaluRxTerlemah(t *testing.T) {
	rows := []Row{
		{CustomerName: "TanpaDeltaKuat", Rx: -20},
		{CustomerName: "MemburukSedikit", Rx: -24, Delta7d: f(-1.6)},
		{CustomerName: "TanpaDeltaLemah", Rx: -35},
		{CustomerName: "MemburukBanyak", Rx: -33, Delta7d: f(-7.1)},
	}
	sortWorst(rows)
	want := []string{"MemburukBanyak", "MemburukSedikit", "TanpaDeltaLemah", "TanpaDeltaKuat"}
	for i, name := range want {
		if rows[i].CustomerName != name {
			t.Fatalf("urutan[%d]=%s, mau %s", i, rows[i].CustomerName, name)
		}
	}
}

func TestNormalizeDays(t *testing.T) {
	for in, want := range map[int]int{0: 7, 1: 1, 7: 7, 30: 30, 90: 90, 14: 7, -3: 7} {
		if got := normalizeDays(in); got != want {
			t.Fatalf("normalizeDays(%d)=%d, mau %d", in, got, want)
		}
	}
}

func TestRound2(t *testing.T) {
	for in, want := range map[float64]float64{-24.846: -24.85, -24.844: -24.84, 0.3: 0.3, -7.1: -7.1} {
		if got := round2(in); got != want {
			t.Fatalf("round2(%v)=%v, mau %v", in, got, want)
		}
	}
}

// SQL collector harus tetap ringan dan idempoten: snapshot dari
// olt_onus segar saja, bucket 5 menit, anti-dobel PK, retensi
// 7/90/365 hari, satu penulis advisory lock.
func TestSQLCollectorIdempotenDanRetensi(t *testing.T) {
	for _, frag := range []string{
		"date_bin('5 minutes'", "ON CONFLICT (onu_id, captured_at) DO NOTHING",
		"rx_power IS NOT NULL",
	} {
		if !strings.Contains(snapshotSQL, frag) {
			t.Fatalf("snapshotSQL kehilangan %q", frag)
		}
	}
	joined := strings.Join(retentionSQL, "\n")
	for _, frag := range []string{"interval '7 days'", "interval '90 days'", "- 365"} {
		if !strings.Contains(joined, frag) {
			t.Fatalf("retensi kehilangan %q", frag)
		}
	}
	if !strings.Contains(rollupHourlySQL, "onu_optical_hourly") ||
		!strings.Contains(rollupDailySQL, "onu_optical_daily") {
		t.Fatal("rollup jam/hari harus menulis tabel rollup masing-masing")
	}
}
