package store

import (
	"context"
	"testing"
	"time"

	"noc-isp/backend/internal/botengine"
)

// M3: filter unpaidOf legacy — remaining>0, invoice verified dibuang.
func TestBatch27FilterUnpaid(t *testing.T) {
	rows := []unpaidRow27{
		{code: "INV-A", remaining: 150000},
		{code: "INV-B", remaining: 0},
		{code: "INV-C", remaining: 200000},
	}
	got := filterUnpaid27(rows, map[string]bool{"INV-A": true})
	if len(got) != 1 || got[0].code != "INV-C" {
		t.Fatalf("filterUnpaid27 = %+v, want hanya INV-C", got)
	}
}

// M2: preReads otoritatif — shadow tidak membaca DB sesudah efek legacy.
// Store tanpa pool: baca hidup akan error, snapshot pra harus menjawab.
func TestBatch27PreReadsAuthoritative(t *testing.T) {
	st := &Batch27ShadowStore{}
	custID := "11111111-1111-4111-8111-111111111111"
	pre := &PreReads27{}
	pre.Phones = append(pre.Phones, struct {
		CustomerID string                 `json:"customerId"`
		Phones     []botengine.PhoneEntry `json:"phones"`
	}{CustomerID: custID, Phones: []botengine.PhoneEntry{}})
	pre.Pending = append(pre.Pending, struct {
		Phone      string  `json:"phone"`
		CustomerID *string `json:"customerId"`
	}{Phone: "6282222222222", CustomerID: &custID})
	deps := st.shadowDeps27(context.Background(), botengine.Config{}, time.Now(), pre)

	phones, err := deps.ListPhones(custID)
	if err != nil || len(phones) != 0 {
		t.Fatalf("listPhones pra bind-pertama = %v err=%v, want kosong", phones, err)
	}
	pending, err := deps.PendingRequest("6282222222222")
	if err != nil || pending == nil || *pending != custID {
		t.Fatalf("pendingRequest pra IZINKAN = %v err=%v", pending, err)
	}
	// Kunci absen dalam snapshot otoritatif = kosong/null, bukan baca hidup.
	if phones, err = deps.ListPhones("22222222-2222-4222-8222-222222222222"); err != nil || phones != nil {
		t.Fatalf("listPhones absen = %v err=%v, want nil", phones, err)
	}
	if pending, err = deps.PendingRequest("6283333333333"); err != nil || pending != nil {
		t.Fatalf("pending absen = %v err=%v, want nil", pending, err)
	}
}

// m7: complete/release/claim tanpa pool error rapi, bukan panic.
func TestBatch27DedupeNilPool(t *testing.T) {
	st := &Batch27ShadowStore{}
	ctx := context.Background()
	if _, _, err := st.ClaimDedupe27(ctx, DedupeHash27("6282222222222", "mid"), time.Now()); err == nil {
		t.Error("claim pool nil harus error")
	}
	if _, err := st.CompleteDedupe27(ctx, "h", "t", "reply"); err == nil {
		t.Error("complete pool nil harus error")
	}
	if _, err := st.ReleaseDedupe27(ctx, "h", "t"); err == nil {
		t.Error("release pool nil harus error")
	}
}
