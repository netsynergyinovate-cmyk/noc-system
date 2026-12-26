package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/botengine"
)

// Batch 31 unit store: paymentMethodsText persis
// invoice.ts (bank/tunai/kind asing undefined,
// account kosong dilewati), shaping hasil minus
// session field opsional absen, ctx finalisasi
// dedupe terlepas dari batal handler (M1/P1-5;
// bukti klaim asli terlepas/tertandai di tes PG).

func TestBatch31PaymentMethodsText(t *testing.T) {
	acc, name := "1234567890", "SINTETIS"
	empty := ""
	got := paymentMethodsText31([]PaymentMethod26{
		{Kind: "bank", Name: "Bank Sintetis",
			AccountNumber: &acc, AccountName: &name},
		{Kind: "tunai", Name: "Kantor Sintetis"},
		{Kind: "asing", Name: "Aneh Sintetis",
			AccountNumber: &empty, AccountName: &empty},
	})
	want := "• Bank Sintetis (Transfer Rekening) " +
		"1234567890 a.n. SINTETIS\n" +
		"• Kantor Sintetis (Tunai)\n" +
		"• Aneh Sintetis (undefined)"
	if got != want {
		t.Errorf("paymentInfo = %q, want %q", got, want)
	}
	if paymentMethodsText31(nil) != "" {
		t.Errorf("paymentInfo kosong harus \"\"")
	}
}

func TestBatch31ResultShaping(t *testing.T) {
	raw, _ := json.Marshal(InboundResult31{Action: "mute"})
	if string(raw) != `{"action":"mute"}` {
		t.Errorf("mute = %s", raw)
	}
	text := "halo"
	raw, _ = json.Marshal(InboundResult31{
		Action: "reply", Text: &text})
	if !strings.Contains(string(raw), `"text":"halo"`) ||
		strings.Contains(string(raw), "fallback") ||
		strings.Contains(string(raw), "session") {
		t.Errorf("reply = %s", raw)
	}
}

// TestBatch31DedupeFinalizeCtxCanceled M1/P1-5:
// ctx handler sudah batal, ctx finalisasi dedupe
// tetap hidup berbatas 5 dtk (bukan tanpa batas).
func TestBatch31DedupeFinalizeCtxCanceled(t *testing.T) {
	parent, cancelParent := context.WithCancel(
		context.Background())
	cancelParent()
	fctx, cancel := dedupeFinalizeCtx31(parent)
	defer cancel()
	if err := fctx.Err(); err != nil {
		t.Fatalf("ctx finalisasi ikut batal: %v", err)
	}
	deadline, ok := fctx.Deadline()
	if !ok {
		t.Fatalf("ctx finalisasi tanpa deadline")
	}
	if d := time.Until(deadline); d <= 0 ||
		d > dedupeFinalizeTimeout31 {
		t.Errorf("deadline finalisasi = %v, want <=%v",
			d, dedupeFinalizeTimeout31)
	}
}

// Gerbang korpus: U+FFFD baru di history/data sesi
// (hasil decode lone surrogate) terdeteksi; FFFD lama
// yang tidak berubah tidak.
func TestBatch31SessionNewFFFD(t *testing.T) {
	before := botengine.Session{State: "idle", Data: map[string]string{}}
	after := botengine.Session{State: "idle", Data: map[string]string{}}
	if sessionNewFFFD31(before, after) {
		t.Error("tanpa FFFD baru harus false")
	}
	after.History = append(after.History,
		botengine.Turn{R: "u", T: "halo \uFFFD"})
	if !sessionNewFFFD31(before, after) {
		t.Error("history baru FFFD harus true")
	}
	after = botengine.Session{State: "idle", Data: map[string]string{}}
	after.Data["ssid"] = "Rumah\uFFFD"
	if !sessionNewFFFD31(before, after) {
		t.Error("data berubah FFFD harus true")
	}
}
