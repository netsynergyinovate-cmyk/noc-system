package store

import (
	"context"
	"testing"
)

// Batch 32 store unit: konstanta mock steps/guides persis
// legacy (8 langkah 3 wajib, 2 pertama selesai) dan pool
// nil error (handler menelan/fallback per endpoint).

func TestBatch32StoreConstantsNilPool(t *testing.T) {
	steps := MockOnboardingSteps32()
	if len(steps) != 8 {
		t.Fatalf("steps = %d, want 8", len(steps))
	}
	wajib, selesai := 0, 0
	for _, step := range steps {
		if step.Type == "wajib" {
			wajib++
		}
		if step.Status == "selesai" {
			selesai++
		}
		if step.Prerequisites == nil || step.PrerequisiteTitles == nil {
			t.Errorf("step %s prerequisites nil (JSON harus [])", step.ID)
		}
	}
	if wajib != 3 || selesai != 2 || steps[0].ID != "step-router-mikrotik" {
		t.Errorf("wajib=%d selesai=%d first=%s", wajib, selesai, steps[0].ID)
	}
	if guides := MockOnboardingGuides32(); len(guides) != 3 {
		t.Errorf("guides = %d, want 3", len(guides))
	}
	s := NewBatch32Store(nil, nil)
	ctx := context.Background()
	if _, err := s.Connected32(ctx); err == nil {
		t.Error("Connected32 pool nil harus error")
	}
	if _, err := s.Routers32(ctx); err == nil {
		t.Error("Routers32 pool nil harus error")
	}
	if _, err := s.Steps32(ctx, "user-sintetis"); err == nil {
		t.Error("Steps32 pool nil harus error")
	}
	if _, err := s.GetTip(ctx, "/app"); err == nil {
		t.Error("GetTip pool nil harus error")
	}
}
