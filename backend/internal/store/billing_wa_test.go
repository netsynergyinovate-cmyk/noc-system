package store

import (
	"testing"
	"time"
)

func sp(s string) *string { return &s }

func TestPlanBillingNoticesReminderPaidAndHours(t *testing.T) {
	// 19 Des 2026 13.00 WIB = 06.00 UTC.
	now := time.Date(2026, 12, 19, 6, 0, 0, 0, time.UTC)
	invoices := []billingNoticeInvoice{
		{InvoiceCode: "INV1", CustID: "17060001100", CustName: "SOLEHAN",
			DueDate: sp("2026-12-22"), Amount: 250000, RemainingAmount: 250000,
			Status: "unpaid", CustomerStatus: sp("Active"),
			Phones: []string{"0852-0000-0425", "+6285200000425", "bukan-nomor"}},
		{InvoiceCode: "INV2", CustID: "2", CustName: "ANJAS",
			Amount: 250000, Status: "paid", PayDate: sp("2026-12-19"),
			Phones: []string{"6282200000255"}},
		{InvoiceCode: "INV3", CustID: "3", CustName: "CUTI",
			DueDate: sp("2026-12-20"), RemainingAmount: 100000,
			Status: "unpaid", CustomerStatus: sp("Cuti"),
			Phones: []string{"6281200000001"}},
		{InvoiceCode: "INV4", CustID: "4", CustName: "LAMA",
			Amount: 100000, Status: "paid", PayDate: sp("2026-12-10"),
			Phones: []string{"6281200000002"}},
		{InvoiceCode: "INV5", CustID: "5", CustName: "JAUH",
			DueDate: sp("2026-12-25"), RemainingAmount: 100000,
			Status: "unpaid", CustomerStatus: sp("Isolir"),
			Phones: []string{"6281200000003"}},
	}
	sent := map[string]bool{"INV2|paid|6282200000255": true}
	got := planBillingNotices(invoices, sent, now, [2]int{8, 20})
	if len(got) != 1 || got[0].Invoice.InvoiceCode != "INV1" ||
		got[0].Kind != "reminder" || got[0].Phone != "6285200000425" {
		t.Fatalf("plan = %+v, mau 1 reminder INV1 ternormalisasi tanpa dobel", got)
	}
	// Di luar jam kirim (21.00 WIB) tidak ada rencana.
	night := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	if got := planBillingNotices(invoices, nil, night, [2]int{8, 20}); len(got) != 0 {
		t.Fatalf("plan malam = %+v, mau kosong", got)
	}
	// Jam kirim khusus dari bot_settings dihormati.
	if got := planBillingNotices(invoices, nil, night, [2]int{8, 22}); len(got) == 0 {
		t.Fatal("plan jam khusus 08-22 kosong, mau ada")
	}
}

func TestBillingCycleAndNormalizePhone(t *testing.T) {
	due, start, ok := billingCycle(sp("2026-01-31"), sp("2026-02-01"))
	if !ok || due != "2026-02-28" || start != "2026-01-31" {
		t.Fatalf("cycle = %s %s %v, mau 2026-02-28/2026-01-31", due, start, ok)
	}
	if _, _, ok := billingCycle(nil, sp("2026-02-01")); ok {
		t.Fatal("cycle tanpa tanggal aktif harus tidak ok")
	}
	for in, want := range map[string]string{
		"081234567890":      "6281234567890",
		"+62 812-3456-7890": "6281234567890",
		"6281234567890":     "6281234567890",
		"021123456":         "",
		"08123":             "",
		"":                  "",
	} {
		if got := normalizePhoneID(in); got != want {
			t.Errorf("normalizePhoneID(%q) = %q, mau %q", in, got, want)
		}
	}
}

func TestDedupBillingSentAntiDobel(t *testing.T) {
	t1 := time.Date(2026, 12, 19, 13, 3, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 19, 13, 5, 0, 0, time.UTC)
	name := "ANJAS"
	amount := 250000.0
	rows := []BillingWAActivity{
		{ID: "notice:a", InvoiceCode: "INV1", Kind: "paid", Phone: "62822",
			SentAt: &t1, CustName: &name, Amount: &amount, Status: "Terkirim"},
		{ID: "outbox:b", InvoiceCode: "INV1", Kind: "paid", Phone: "62822",
			SentAt: &t2, Status: "Terkirim"},
		{ID: "notice:c", InvoiceCode: "INV1", Kind: "reminder", Phone: "62822",
			SentAt: &t1, CustName: &name, Status: "Terkirim"},
		{ID: "outbox:d", InvoiceCode: "INV1", Kind: "paid", Phone: "62899",
			SentAt: &t1, Status: "Terkirim"},
	}
	got := dedupBillingSent(rows)
	if len(got) != 3 {
		t.Fatalf("dedup = %d baris, mau 3: %+v", len(got), got)
	}
	if got[0].ID != "outbox:b" || got[0].CustName == nil || *got[0].CustName != "ANJAS" ||
		got[0].Amount == nil || *got[0].Amount != 250000 {
		t.Fatalf("baris terbaru kehilangan nama/nominal: %+v", got[0])
	}
}

func TestDedupBillingPendingOutboxMenangAtasRencana(t *testing.T) {
	now := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
	sent := []BillingWAActivity{
		{ID: "notice:x", InvoiceCode: "INV9", Kind: "paid", Phone: "62811"},
	}
	rows := []BillingWAActivity{
		{ID: "outbox:1", InvoiceCode: "INV1", Kind: "reminder", Phone: "62822",
			CreatedAt: &now, Status: "Menunggu kirim"},
		{ID: "notice:INV1|reminder|62822", InvoiceCode: "INV1", Kind: "reminder",
			Phone: "62822", Status: "Siap kirim"},
		{ID: "notice:INV9|paid|62811", InvoiceCode: "INV9", Kind: "paid",
			Phone: "62811", Status: "Siap kirim"},
		{ID: "notice:INV2|paid|62833", InvoiceCode: "INV2", Kind: "paid",
			Phone: "62833", Status: "Siap kirim"},
	}
	got := dedupBillingPending(rows, sent)
	if len(got) != 2 || got[0].ID != "outbox:1" || got[1].InvoiceCode != "INV2" {
		t.Fatalf("pending dedup = %+v, mau outbox INV1 + rencana INV2", got)
	}
}

func TestBillingActivityKindCode(t *testing.T) {
	cases := []struct{ text, ref, kind, code string }{
		{"🧾 Pengingat Tagihan INVRT202612000865", "", "reminder", "INVRT202612000865"},
		{"✅ Pembayaran Diterima, sudah LUNAS", "proof:INVRT202612001398", "proof", "INVRT202612001398"},
		{"Bukti pembayaran resmi dari Kasir", "INVRT202612001398", "receipt", "INVRT202612001398"},
		{"halo apa kabar", "", "message", "WhatsApp billing"},
		{"Pengingat tagihan isolir", "isolir:INVRT202612000001", "reminder", "INVRT202612000001"},
	}
	for _, c := range cases {
		if got := billingActivityKind(&c.text, &c.ref); got != c.kind {
			t.Errorf("kind(%q,%q) = %q, mau %q", c.text, c.ref, got, c.kind)
		}
		if got := billingActivityCode(&c.text, &c.ref, "WhatsApp billing"); got != c.code {
			t.Errorf("code(%q,%q) = %q, mau %q", c.text, c.ref, got, c.code)
		}
	}
}

func TestDedupBillingSentPaidProofSatuBaris(t *testing.T) {
	t1 := time.Date(2026, 12, 19, 13, 30, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 19, 13, 31, 0, 0, time.UTC)
	rows := []BillingWAActivity{
		{ID: "notice:a", InvoiceCode: "INV1", Kind: "paid", Phone: "62822", SentAt: &t1},
		{ID: "outbox:b", InvoiceCode: "INV1", Kind: "proof", Phone: "62822", SentAt: &t2},
		{ID: "receipt:c", InvoiceCode: "INV1", Kind: "receipt", Phone: "62822", SentAt: &t1},
	}
	if got := dedupBillingSent(rows); len(got) != 1 || got[0].ID != "outbox:b" {
		t.Fatalf("paid+proof+receipt = %+v, mau 1 baris terbaru", got)
	}
}
