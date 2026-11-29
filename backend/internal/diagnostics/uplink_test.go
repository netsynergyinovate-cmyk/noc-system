package diagnostics

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

type uplinkReader struct{ monitored string }

func (r *uplinkReader) Read(_ context.Context, _, path string, _ url.Values) ([]byte, error) {
	if path == "/rest/interface/vlan" {
		return []byte(`[{"name":"vlan511-RUNSNET","interface":"ether4-lan1"}]`), nil
	}
	return []byte(`[{"rx-byte":"0","tx-byte":"0"}]`), nil
}

func (r *uplinkReader) Measure(_ context.Context, _, _ string, body map[string]any) ([]byte, error) {
	r.monitored, _ = body["numbers"].(string)
	return []byte(`[{"rate":"1Gbps"}]`), nil
}

func TestHuluUplinkVlanUsesParentPortCapacity(t *testing.T) {
	rd := &uplinkReader{}
	s := &runState{ctx: context.Background(), runner: &Runner{reader: rd}, now: time.Now(),
		target: Target{RouterID: "r1", RouterStatus: "aktif"}}
	out := s.huluUplink("vlan511-RUNSNET")
	if rd.monitored != "ether4-lan1" {
		t.Fatalf("ethernet monitor dipanggil untuk %q, mau port induk ether4-lan1", rd.monitored)
	}
	if len(out) != 1 || out[0].Status == StatusUnchecked || out[0].Value == nil || !strings.Contains(*out[0].Value, "/1000 Mbps") {
		t.Fatalf("temuan tidak memakai kapasitas port induk: %+v", out)
	}
}
