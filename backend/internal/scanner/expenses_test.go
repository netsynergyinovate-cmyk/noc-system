package scanner

import "testing"

func TestSummarizeExpensesNoDouble(t *testing.T) {
	a := &Audit{Gross: 17800000, PPN: 1765000, BHPUSO: 280000, NetMitra: 6302162}
	items := []Expense{
		{Category: "alat", Name: "ONT", Amount: 500000, Source: "manual"},
		{Category: "lainnya", Name: "Operasional", Amount: 200000, Source: "manual"},
	}
	s := SummarizeExpenses("2026-12", a, items)
	if s.Pajak != 1765000 || s.BHP != 280000 || s.NetFixed != 6302162-700000 {
		t.Fatalf("auto: %+v", s)
	}
	// Manual pajak mengganti otomatis, tidak dobel; kelebihan saja yang memotong lagi.
	items = append(items, Expense{Category: "pajak", Name: "Pajak manual", Amount: 2000000, Source: "manual"})
	s = SummarizeExpenses("2026-12", a, items)
	if s.Pajak != 2000000 || s.NetFixed != 6302162-700000-235000 {
		t.Fatalf("manual pajak: %+v", s)
	}
	// Manual BHP+USO mengganti gabungan otomatis.
	items = append(items, Expense{Category: "bhp", Name: "BHP", Amount: 150000}, Expense{Category: "uso", Name: "USO", Amount: 100000})
	s = SummarizeExpenses("2026-12", a, items)
	if s.BHP != 150000 || s.USO != 100000 {
		t.Fatalf("manual bhp/uso: %+v", s)
	}
}
