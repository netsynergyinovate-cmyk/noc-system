package store

import (
	"strings"
	"testing"
	"time"
)

// Batch 29 unit store: appendHistory TTL/whitespace/
// slice 500 UTF-16/maks 12 + caption struk cashier
// tanpa company vs transfer + pool nil.

func TestBatch29AppendHistory(t *testing.T) {
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	mk := func(at string) *Obj {
		o := NewObj()
		o.Set("r", "u")
		o.Set("t", "lama sintetis")
		o.Set("at", at)
		o.Set("extra", "utuh")
		return o
	}
	// Basis segar dipertahankan + field asing utuh.
	out := appendHistory29([]any{mk("2026-12-20T02:50:00.000Z")},
		"baru sintetis", now)
	if len(out) != 2 {
		t.Fatalf("segar len=%d", len(out))
	}
	if v, _ := out[0].(*Obj).Get("extra"); v != "utuh" {
		t.Errorf("field asing hilang: %v", v)
	}
	turn := out[1].(*Obj)
	if v, _ := turn.Get("at"); v != "2026-12-20T03:00:00.000Z" {
		t.Errorf("at=%v", v)
	}
	// Lewat 15 menit basis dibuang.
	out = appendHistory29([]any{mk("2026-12-20T02:44:59.000Z")},
		"baru", now)
	if len(out) != 1 {
		t.Errorf("TTL len=%d", len(out))
	}
	// Whitespace dibuang, basis segar tetap.
	out = appendHistory29([]any{mk("2026-12-20T02:50:00.000Z")},
		"   ", now)
	if len(out) != 1 {
		t.Errorf("whitespace len=%d", len(out))
	}
	// Slice 500 code unit: 600 huruf -> 500.
	out = appendHistory29(nil, strings.Repeat("a", 600), now)
	if v, _ := out[0].(*Obj).Get("t"); len(v.(string)) != 500 {
		t.Errorf("slice len=%d", len(v.(string)))
	}
	// Maks 12 turn.
	var many []any
	for i := 0; i < 12; i++ {
		many = append(many, mk("2026-12-20T02:59:00.000Z"))
	}
	out = appendHistory29(many, "baru", now)
	if len(out) != 12 {
		t.Errorf("maks12 len=%d", len(out))
	}
}

func TestBatch29ReceiptCaption(t *testing.T) {
	paid := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	pkg := "Paket Sintetis"
	cashier := receiptCaption29(receiptInput26{
		kind: "cashier", code: "INV-B29-1",
		custName: "Budi Sintetis", custID: "cust-b29",
		amount: 250000, paidAt: paid,
		method:  "Tunai Sintetis",
		cashier: "Kasir Sintetis"}, &pkg, "Brand Sintetis")
	for _, needle := range []string{
		"BUKTI PEMBAYARAN RESMI", "*BRAND SINTETIS*",
		"`INV-B29-1`", "`cust-b29`", "Rp 250.000",
		"Tunai Sintetis", "Kasir Sintetis",
		"resmi yang sah.\n\nSalam hangat,\n*Brand Sintetis*",
	} {
		if !strings.Contains(cashier, needle) {
			t.Errorf("caption cashier tanpa %q:\n%s",
				needle, cashier)
		}
	}
	if strings.Contains(cashier, "Layanan Bantuan") {
		t.Errorf("caption cashier memuat telepon company")
	}
	transfer := receiptCaption29(receiptInput26{
		kind: "transfer", code: "INV-B29-2",
		custName: "Budi Sintetis", amount: 100000,
		paidAt: paid}, nil, "")
	if !strings.Contains(transfer,
		"PEMBAYARAN OTOMATIS DIVERIFIKASI") ||
		!strings.Contains(transfer, "PT Net Synergy Inovate") {
		t.Errorf("caption transfer:\n%s", transfer)
	}
	// Pool nil error, bukan panic.
	var st *Batch29Store
	if err := st.checkPool29(); err == nil {
		t.Errorf("pool nil harus error")
	}
}
