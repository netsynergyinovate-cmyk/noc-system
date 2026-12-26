package store

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
	"time"
)

// Batch 28 unit store: caption persis noticeCaption
// (nama depan kapital, periode siklus/bulan, rupiah,
// cara bayar ada/tidak, paid payMethod), noticeKind
// tepi, reportRange WIB, csvCell formula, PNG belum
// lunas tabel cara bayar tinggi dinamis + lunas +
// tanpa metode, settings parsing rusak lewat
// JSNumberString (di PG), pool nil.

func strPtr28(s string) *string { return &s }

func TestBatch28CaptionKindRangeCsv(t *testing.T) {
	inv := invoice28{
		invoiceCode: "INV-B28-1", custID: "cust-b28",
		custName: "budi sintetis", periode: strPtr28("2026-12-12"),
		periodEnd: strPtr28("2027-01-11"), dueDate: strPtr28("2027-01-12"),
		amountCents: 25000000, remainingCents: 25000000,
		status: "unpaid", customerStatus: strPtr28("Active"),
	}
	got := noticeCaption28(inv, "reminder", true)
	want := "🧾 *Pengingat Tagihan*\nHalo Kak Budi, tagihan internet periode *12 Des 2026 – 11 Jan 2027* sebesar *Rp250.000* jatuh tempo *12 Januari 2027*.\nRincian dan cara bayar ada di gambar ya. \n\nSudah bayar? Balas *SUDAH BAYAR* ya, Kak. Terima kasih 🙏"
	if got != want {
		t.Errorf("caption reminder =\n%s\nwant\n%s", got, want)
	}
	if got := noticeCaption28(inv, "reminder", false); !strings.Contains(got, "ketik *ADMIN*") {
		t.Errorf("caption tanpa cara bayar = %s", got)
	}
	inv.status = "paid"
	inv.payDate = strPtr28("2026-12-20")
	inv.payMethod = strPtr28("Transfer Sintetis")
	got = noticeCaption28(inv, "paid", true)
	if !strings.Contains(got, "✅ *Pembayaran Diterima*") ||
		!strings.Contains(got, "(dibayar 20 Desember 2026 via *Transfer Sintetis*)") {
		t.Errorf("caption paid = %s", got)
	}
	// Nama kosong + periode bulan.
	inv.custName = "  "
	inv.periodEnd = nil
	inv.payMethod = nil
	if got := noticeCaption28(inv, "paid", true); !strings.HasPrefix(got,
		"✅ *Pembayaran Diterima*\nHalo Kak, terima kasih!") ||
		!strings.Contains(got, "periode *Desember 2026*") {
		t.Errorf("caption nama kosong = %s", got)
	}
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC) // 10.00 WIB
	reminder := invoice28{status: "unpaid", remainingCents: 100,
		customerStatus: strPtr28("isolir"), dueDate: strPtr28("2026-12-23")}
	if noticeKind28(reminder, now) != "reminder" {
		t.Error("H-3 tepat harus reminder")
	}
	reminder.dueDate = strPtr28("2026-12-24")
	if noticeKind28(reminder, now) != "" {
		t.Error("H-4 bukan reminder")
	}
	reminder.dueDate = strPtr28("2026-12-20")
	reminder.customerStatus = strPtr28("Cuti")
	if noticeKind28(reminder, now) != "" {
		t.Error("Cuti tidak ditagih")
	}
	paid := invoice28{status: "paid", payDate: strPtr28("2026-12-18")}
	if noticeKind28(paid, now) != "paid" {
		t.Error("paid lookback 2 hari")
	}
	paid.payDate = strPtr28("2026-12-17")
	if noticeKind28(paid, now) != "" {
		t.Error("paid lookback lewat")
	}
	from, to, fromDay, lastDay := reportRange28("day", now)
	if fromDay != "2026-12-19" || lastDay != "2026-12-19" ||
		!to.Equal(time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)) ||
		!from.Equal(to.AddDate(0, 0, -1)) {
		t.Errorf("report day = %s %s %v %v", fromDay, lastDay, from, to)
	}
	_, _, fromDay, lastDay = reportRange28("week", now)
	if fromDay != "2026-12-13" || lastDay != "2026-12-19" {
		t.Errorf("report week = %s %s", fromDay, lastDay)
	}
	for in, want := range map[string]string{
		"biasa": "biasa", "=formula": `"=formula"`,
		"+formula": `"+formula"`, "-formula": `"-formula"`,
		"@formula": `"@formula"`, "a,b": `"a,b"`,
		`a"b`: `"a""b"`, "a\nb": "\"a\nb\"",
	} {
		if got := csvCell28(&in); got != want {
			t.Errorf("csvCell %q = %q, want %q", in, got, want)
		}
	}
	if csvCell28(nil) != "" {
		t.Error("csvCell nil")
	}
}

func TestBatch28RenderInvoicePNG(t *testing.T) {
	acct, acctName := "1234567890", "Sintetis Penerima"
	methods := []PaymentMethod26{
		{ID: "1", Kind: "bank", Name: "Bank Sintetis",
			AccountNumber: &acct, AccountName: &acctName},
		{ID: "2", Kind: "tunai", Name: "Kantor Sintetis"},
		{ID: "3", Kind: "bank", Name: "Bank B"},
		{ID: "4", Kind: "bank", Name: "Bank C"},
		{ID: "5", Kind: "bank", Name: "Bank D"},
		{ID: "6", Kind: "bank", Name: "Bank E"},
	}
	inv := invoice28{
		invoiceCode: "INV-B28-1", custID: "cust-b28",
		custName: "Budi Sintetis", periode: strPtr28("2026-12-12"),
		periodEnd: strPtr28("2027-01-11"), dueDate: strPtr28("2027-01-12"),
		activeDate:  strPtr28("2026-01-12"),
		amountCents: 25000000, remainingCents: 15000000,
		status: "partial", serviceProfile: strPtr28("Paket Sintetis 50 Mbps"),
	}
	verify := "https://example.test/verifikasi/INV-B28-1.abcdefghijklmnop"
	// Belum lunas 5 metode (maks): tinggi 1010+5*56=1290.
	pngBytes, err := renderInvoicePNG28(inv, "NET.SI Sintetis", methods, verify)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil || cfg.Width != 900 || cfg.Height != 1290 {
		t.Errorf("unpaid 5 metode = %+v err=%v", cfg, err)
	}
	// Belum lunas 1 metode: max(1120,1066)=1120.
	pngBytes, err = renderInvoicePNG28(inv, "", methods[:1], verify)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = png.DecodeConfig(bytes.NewReader(pngBytes))
	if cfg.Height != 1120 {
		t.Errorf("unpaid 1 metode tinggi = %d", cfg.Height)
	}
	// Tanpa metode + lunas: 1120.
	pngBytes, err = renderInvoicePNG28(inv, "", nil, verify)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = png.DecodeConfig(bytes.NewReader(pngBytes))
	if cfg.Height != 1120 {
		t.Errorf("unpaid tanpa metode tinggi = %d", cfg.Height)
	}
	inv.status = "paid"
	inv.remainingCents = 0
	inv.payDate = strPtr28("2026-12-20")
	inv.payMethod = strPtr28("Transfer Sintetis")
	pngBytes, err = renderInvoicePNG28(inv, "NET.SI Sintetis", methods, verify)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ = png.DecodeConfig(bytes.NewReader(pngBytes))
	if cfg.Width != 900 || cfg.Height != 1120 {
		t.Errorf("paid = %+v", cfg)
	}
	// QR terlalu panjang = error (500 handler persis
	// render legacy gagal).
	if _, err := renderInvoicePNG28(inv, "",
		nil, "https://example.test/"+strings.Repeat("x", 400)); err == nil {
		t.Error("QR panjang harus error")
	}
	// Pool nil.
	st := NewBatch28Store(nil)
	if _, err := st.Chats28(t.Context()); err == nil {
		t.Error("pool nil harus error")
	}
}
