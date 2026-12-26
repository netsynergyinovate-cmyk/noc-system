package store

import (
	"context"
	"testing"
)

func TestIngestDashboardValidation(t *testing.T) {
	s := &DashboardPanelsStore{}
	for _, events := range [][]IngestEvent{
		{},
		{{Kind: "asing", ID: "1"}},
		{{Kind: "telegram"}},
		{{Kind: "operator_command"}},
		{{Kind: "wa_read"}},
	} {
		if _, err := s.IngestDashboard(context.Background(), events); err == nil {
			t.Errorf("events %v harus ditolak", events)
		}
	}
}
