package scanner

import "testing"

// Tambahan Kasir masuk potongan + bersih tetap; manual tetap menang.
func TestSummarizeKasirAdded(t *testing.T) {
	a := &Audit{Gross: 17600000, PPN: 1744160, BHPUSO: 277458, NetMitra: 6231351}
	items := []Expense{
		{Category: "pajak", Name: "PPN tambahan Kasir", Amount: 100000, Source: "kasir", Active: true},
		{Category: "bhp", Name: "BHP/USO tambahan Kasir", Amount: 15909, Source: "kasir", Active: true},
	}
	sum := SummarizeExpenses("2026-12", a, items)
	if sum.Pajak != 1844160 || sum.BHP != 293367 {
		t.Fatalf("potongan kasir belum ditambah: pajak=%d bhp=%d", sum.Pajak, sum.BHP)
	}
	if sum.ExtraDeduct != 115909 {
		t.Fatalf("extra=%d", sum.ExtraDeduct)
	}
	manual := append(items, Expense{Category: "pajak", Name: "Pajak manual", Amount: 2000000, Source: "manual", Active: true})
	sum2 := SummarizeExpenses("2026-12", a, manual)
	if sum2.Pajak != 2000000 {
		t.Fatalf("manual harus menang: %d", sum2.Pajak)
	}
}
