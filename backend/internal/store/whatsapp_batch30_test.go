package store

import (
	"strings"
	"testing"
	"time"
)

// Batch 30 unit murni: normalisasi nomor/grup persis
// dashboard/whatsapp.ts + caption receipt company
// Kasir (nama/alamat/telepon) kedua kind.

func TestBatch30Normalize(t *testing.T) {
	cases := []struct{ in, typ, want string }{
		{"081200000001", "individual", "6281200000001"},
		{"+62 812-0000-0001", "individual",
			"6281200000001"},
		{"(0812) 000.000.01", "individual",
			"6281200000001"},
		{"628120000001", "individual", "628120000001"},
		{"08120000001", "individual", "628120000001"},
		{"0215551234", "individual", ""},
		{"0812abc", "individual", ""},
		{"", "individual", ""},
		{"120363012345678901@g.us", "group",
			"120363012345678901@g.us"},
		{"120363012345678901", "group",
			"120363012345678901"},
		{"628120000001-12345", "group",
			"628120000001-12345"},
		{"081200000001", "group", "081200000001"},
		{"12345", "group", ""},
		{" 120363012345678901@g.us ", "group",
			"120363012345678901@g.us"},
	}
	for _, tc := range cases {
		if got := NormalizeTarget30(tc.in, tc.typ); got != tc.want {
			t.Errorf("NormalizeTarget30(%q,%q) = %q, "+
				"want %q", tc.in, tc.typ, got, tc.want)
		}
	}
	if got := NormalizePhone30("081200000001"); got !=
		"6281200000001" {
		t.Errorf("phone = %q", got)
	}
}

func TestBatch30ReceiptCaptionCompany(t *testing.T) {
	paidAt := time.Date(2026, 12, 20, 3, 0, 0, 0,
		time.UTC)
	r := ReceiptInput30{Kind: "cashier",
		Code: "INV/B30-1", CustName: "Sintetis",
		CustID: "cust-b30", Amount: 150000,
		PaidAt: paidAt,
		Company: &ReceiptCompany30{
			Name: "PT Sintetis", Address: "Jl. Sintetis 1",
			Phone: "081200000099"}}
	caption := receiptCaption30(r, nil, "Brand Env")
	for _, needle := range []string{
		"*PT SINTETIS*", "_Jl. Sintetis 1_",
		"📞 *Layanan Bantuan & CS:* 081200000099",
		"*PT Sintetis*", "Rp 150.000",
		"20 Desember 2026 pukul 10.00 WIB",
	} {
		if !strings.Contains(caption, needle) {
			t.Errorf("caption cashier absen %q:\n%s",
				needle, caption)
		}
	}
	if strings.Contains(caption, "Brand Env") {
		t.Errorf("company harus menang brand:\n%s", caption)
	}
	r.Kind = "transfer"
	caption = receiptCaption30(r, nil, "Brand Env")
	if !strings.Contains(caption, "*PT SINTETIS*") ||
		strings.Contains(caption, "Brand Env") {
		t.Errorf("caption transfer company:\n%s", caption)
	}
	// Tanpa company: brand DB/env, tanpa alamat/telepon.
	r.Kind = "cashier"
	r.Company = nil
	caption = receiptCaption30(r, nil, "Brand Env")
	if !strings.Contains(caption, "*BRAND ENV*") ||
		strings.Contains(caption, "Layanan Bantuan") {
		t.Errorf("caption brand:\n%s", caption)
	}
	// Exact: baris kosong sebelum Salam tanpa phone.
	if !strings.Contains(caption,
		"resmi yang sah.\n\nSalam hangat,") {
		t.Errorf("caption baris kosong:\n%q", caption)
	}
}
