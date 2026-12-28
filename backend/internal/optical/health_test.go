package optical

import (
	"strings"
	"testing"
)

func TestHealthLevelDariRxExisting(t *testing.T) {
	for _, c := range []struct {
		rx    *float64
		fresh bool
		want  string
	}{
		{f(-35.23), true, "perlu-cek"},
		{f(-30), true, "perlu-cek"},
		{f(-28.54), true, "pantau"},
		{f(-26), true, "pantau"},
		{f(-21), true, "sehat"},
		{f(-35), false, "belum-terbaca"},
		{nil, true, "belum-terbaca"},
	} {
		if got := healthLevel(c.rx, c.fresh); got != c.want {
			t.Fatalf("healthLevel(%v,%v)=%s mau %s", c.rx, c.fresh, got, c.want)
		}
	}
}

func TestSortHealthWorstTerburukDiAtas(t *testing.T) {
	rows := []HealthRow{
		{CustomerName: "Sehat", Rx: f(-21), TempC: f(60), Level: "sehat"},
		{CustomerName: "BelumTerbaca", Level: "belum-terbaca"},
		{CustomerName: "KritisPanas", Rx: f(-33), TempC: f(58), Level: "perlu-cek"},
		{CustomerName: "KritisTerlemah", Rx: f(-35.23), TempC: f(50), Level: "perlu-cek"},
		{CustomerName: "Pantau", Rx: f(-28), Level: "pantau"},
	}
	sortHealthWorst(rows)
	want := []string{"KritisTerlemah", "KritisPanas", "Pantau", "Sehat", "BelumTerbaca"}
	for i, name := range want {
		if rows[i].CustomerName != name {
			t.Fatalf("urutan[%d]=%s mau %s", i, rows[i].CustomerName, name)
		}
	}
}

func TestEscapeLikeDanRentang(t *testing.T) {
	if got := escapeLike(`  dewi%_\  `); got != `%dewi\%\_\\%` {
		t.Fatalf("escapeLike=%q", got)
	}
	if escapeLike("   ") != "" {
		t.Fatal("cari kosong harus kosong")
	}
	for in, want := range map[int]int{1: 1, 7: 7, 30: 30, 90: 7, 0: 7, -1: 7} {
		if got := normalizeHealthDays(in); got != want {
			t.Fatalf("normalizeHealthDays(%d)=%d mau %d", in, got, want)
		}
	}
}

// Snapshot/rollup harus membawa kolom laser; status belum terbukti
// tidak boleh berubah jadi angka.
func TestHealthSQLDanBukti(t *testing.T) {
	for _, frag := range []string{"laser_temp_c", "laser_voltage_v", "laser_current_ma"} {
		if !strings.Contains(snapshotSQL, frag) {
			t.Fatalf("snapshotSQL kehilangan %s", frag)
		}
	}
	for _, frag := range []string{"temp_avg", "current_max", "voltage_avg"} {
		if !strings.Contains(rollupHourlySQL, frag) {
			t.Fatalf("rollupHourlySQL kehilangan %s", frag)
		}
	}
	if len(proofStatuses) != 3 {
		t.Fatalf("proofStatuses=%d mau 3", len(proofStatuses))
	}
	for _, p := range proofStatuses {
		if !strings.Contains(p.Status, "belum-terbukti") {
			t.Fatalf("status bukti %s=%s harus belum terbukti", p.Key, p.Status)
		}
	}
}
