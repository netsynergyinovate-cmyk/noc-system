package store

import (
	"math"
	"testing"
)

// Minor Dewi Batch 6: jsToFixed2 harus persis Number(v.toFixed(2)) JS,
// bukan half-even FormatFloat Go. Nilai want diverifikasi Node:
// seri biner eksak x.xx5 naik (0.125 -> 0.13), desimal tak-eksak
// mengikuti nilai binernya (2.675 -> 2.67, 0.005 -> 0.01).
func TestJSToFixed2MatchesJSToFixed(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{0.125, 0.13}, {0.375, 0.38}, {0.625, 0.63}, {0.875, 0.88},
		{10.125, 10.13}, {123456789.125, 123456789.13},
		{2.675, 2.67}, {1.005, 1}, {0.005, 0.01}, {0.015, 0.01},
		{0.025, 0.03}, {0.045, 0.04}, {12.345, 12.35},
		{0.995, 0.99}, {1.115, 1.11}, {99.995, 100},
		{-0.125, -0.13}, {-0.625, -0.63}, {-2.675, -2.67},
		{0, 0}, {0.004, 0}, {0.006, 0.01}, {2.5, 2.5},
		{1e21, 1e21}, {-1e21, -1e21},
	}
	for _, c := range cases {
		if got := jsToFixed2(c.in); got != c.want {
			t.Errorf("jsToFixed2(%v) = %v, mau %v (JS toFixed)", c.in, got, c.want)
		}
	}
	// Tanda nol persis JS: (-0.001).toFixed(2) = "-0.00" -> -0,
	// (-0).toFixed(2) = "0.00" -> +0.
	if got := jsToFixed2(-0.001); got != 0 || !math.Signbit(got) {
		t.Errorf("jsToFixed2(-0.001) = %v signbit=%v, mau -0", got, math.Signbit(got))
	}
	if got := jsToFixed2(math.Copysign(0, -1)); got != 0 || math.Signbit(got) {
		t.Errorf("jsToFixed2(-0) = %v signbit=%v, mau +0", got, math.Signbit(got))
	}
	if got := jsToFixed2(math.NaN()); !math.IsNaN(got) {
		t.Errorf("jsToFixed2(NaN) = %v, mau NaN", got)
	}
	if got := jsToFixed2(math.Inf(1)); !math.IsInf(got, 1) {
		t.Errorf("jsToFixed2(+Inf) = %v, mau +Inf", got)
	}
	if got := jsToFixed2(math.Inf(-1)); !math.IsInf(got, -1) {
		t.Errorf("jsToFixed2(-Inf) = %v, mau -Inf", got)
	}
}
