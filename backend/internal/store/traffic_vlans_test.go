package store

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Batch 14 unit: summary demo penuh + resolusi env + timeLabel +
// gerbang collector (flag mati tidak jalan, tick tumpang-tindih
// dilewati). PG sungguhan di traffic_vlans_pg_test.go.

func TestBatch14DemoSummary(t *testing.T) {
	t.Setenv("DASHBOARD_DATA", "demo")
	t.Setenv("DATA_MODE", "")
	s := &PetaReadStore{now: func() time.Time {
		return time.Unix(1800000000, 0).UTC()
	}, vlan: newVlanState()}
	out, err := s.TrafficVlans(context.Background(), "1h")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	body := string(raw)
	for _, want := range []string{
		`"polledAt":"2027-01-15T08:00:00.000Z"`, `"mode":"demo"`,
		`"range":"1h"`, `"totalActivePon":5`, `"totalOnuOnline":69`,
		`"totalDownloadMbps":118.3`, `"totalUploadMbps":11.5`,
		`"ponName":"PON 1"`, `"vlanName":"vlan1101"`, `"vlanId":1101`,
		`"oltName":"HSGQ CORE 8 PON"`, `"running":true`,
		`"onuCount":20`, `"rxPowerDbm":-20.37`,
		`"ponName":"PON 6"`, `"running":false`, `"rxPowerDbm":null`,
		`"timeLabel":`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("demo tidak memuat %s\n%s", want, body)
		}
	}
	// Urutan kunci summary + item persis legacy.
	if !strings.HasPrefix(body, `{"polledAt":`) ||
		strings.Index(body, `"mode"`) > strings.Index(body, `"range"`) ||
		strings.Index(body, `"items"`) < strings.Index(body, `"totalUploadMbps"`) {
		t.Errorf("urutan kunci summary salah: %.200s", body)
	}
	// Live demo 20 titik, non-live maks 60.
	live, _ := s.TrafficVlans(context.Background(), "live")
	liveRaw, _ := json.Marshal(live)
	if n := strings.Count(string(liveRaw), `"timestamp"`); n != 120 {
		t.Errorf("titik live = %d, want 120 (6x20)", n)
	}
}

func TestBatch14DemoModeResolution(t *testing.T) {
	cases := []struct {
		dash, mode string
		want       bool
	}{
		{"demo", "", true}, {"live", "", false},
		{"", "dummy", true}, {"", "nyata", false},
		{"live", "dummy", false}, {"demo", "nyata", true},
		{"", "", true}, // bawaan zod demo persis legacy
	}
	for _, tc := range cases {
		t.Setenv("DASHBOARD_DATA", tc.dash)
		t.Setenv("DATA_MODE", tc.mode)
		if got := vlanDemoMode(); got != tc.want {
			t.Errorf("dash=%q mode=%q = %v want %v", tc.dash, tc.mode, got, tc.want)
		}
	}
}

func TestBatch14TimeLabel(t *testing.T) {
	// 1800000000 = 2027-01-15T08:00:00Z = 15.00.00 WIB.
	if got := vlanTimeLabel(1800000000, "live"); got != "15.00.00" {
		t.Errorf("live = %s", got)
	}
	if got := vlanTimeLabel(1800000000, "1h"); got != "15.00" {
		t.Errorf("1h = %s", got)
	}
	if got := vlanTimeLabel(1800000000, "7d"); got != "15/01 15.00" {
		t.Errorf("7d = %s", got)
	}
}

func TestBatch14CollectorGateAndSkip(t *testing.T) {
	s := &PetaReadStore{vlan: newVlanState()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, flag := range []string{"", "0", "true", " 1"} {
		if StartTrafficVlansCollector(ctx, s, flag, nil) {
			t.Errorf("flag %q tidak boleh jalan", flag)
		}
	}
	if StartTrafficVlansCollector(ctx, nil, "1", nil) {
		t.Error("store kosong tidak boleh jalan")
	}
	// Tick lambat: tick berikut dilewati, bukan antre/tumpang.
	var calls, concurrent, maxConcurrent atomic.Int32
	release := make(chan struct{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runTrafficVlansCollector(ctx2, 5*time.Millisecond,
			func(context.Context) error {
				calls.Add(1)
				c := concurrent.Add(1)
				for {
					m := maxConcurrent.Load()
					if c <= m || maxConcurrent.CompareAndSwap(m, c) {
						break
					}
				}
				<-release
				concurrent.Add(-1)
				return nil
			}, nil)
	}()
	time.Sleep(60 * time.Millisecond)
	if calls.Load() != 1 || maxConcurrent.Load() != 1 {
		t.Errorf("calls=%d maxConcurrent=%d, want 1/1", calls.Load(), maxConcurrent.Load())
	}
	close(release)
	cancel2()
	<-done
}

// Gerbang korpus Batch 14: item null di /rest/interface membuat
// legacy menelan seluruh bacaan router (toInterface melempar);
// Go harus sama, bukan melewati item itu saja.
func TestBatch14ParseVlanIfacesNullItem(t *testing.T) {
	raw := []byte(`[{"name":"vlan1101","type":"vlan","running":"true","rx-byte":"10","tx-byte":"20"},null]`)
	if got := parseVlanIfaces(raw); len(got) != 0 {
		t.Errorf("null item: ifaces=%v, want kosong", got)
	}
	raw = []byte(`[{"name":"vlan1101","type":"vlan","running":"true","rx-byte":"10","tx-byte":"20"},"x",42]`)
	got := parseVlanIfaces(raw)
	if len(got) != 1 || !got["vlan1101"].running || got["vlan1101"].rx != 10 {
		t.Errorf("item non-objek lain: ifaces=%v, want vlan1101 saja", got)
	}
}
