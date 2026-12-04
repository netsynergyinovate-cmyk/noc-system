package engine

import (
	"testing"
	"time"

	"noc-isp/backend/internal/state"
)

func offlineEngine(t *testing.T, mgr *state.Manager, after time.Duration) *Engine {
	t.Helper()
	engine, err := New(Options{
		Logger: quietLogger(),
		Source: mgr,
		Rules:  []Rule{OfflineRule{After: after, Clear: time.Second}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestOfflineRuleProducesConditionsOnlyForOfflineCustomers(t *testing.T) {
	obs := Observation{Customers: []state.Customer{
		{ID: "c1", Name: "Budi", PPPoEUsername: "budi", RouterID: "r1", IsOnline: true},
		{ID: "c2", Name: "Siti", PPPoEUsername: "siti", RouterID: "r2", IsOnline: false, StatusSince: at(-10)},
	}}
	conds := OfflineRule{}.Evaluate(obs, at(0))
	if len(conds) != 1 {
		t.Fatalf("kondisi = %+v, want satu untuk pelanggan offline", conds)
	}
	c := conds[0]
	if c.Key != "offline:c2" || c.Kind != "offline" || c.RouterID != "r2" || c.CustomerID != "c2" {
		t.Errorf("kondisi = %+v", c)
	}
	if c.For != DefaultOfflineAfter {
		t.Errorf("For = %s, want default %s", c.For, DefaultOfflineAfter)
	}
	if !c.Since.Equal(at(-10)) {
		t.Errorf("Since = %v, want StatusSince pelanggan", c.Since)
	}
	if c.Detail["pppoeUsername"] != "siti" || c.Detail["name"] != "Siti" {
		t.Errorf("Detail = %v", c.Detail)
	}
	if custom := (OfflineRule{After: time.Minute}).Evaluate(obs, at(0)); custom[0].For != time.Minute {
		t.Errorf("For = %s, want 1m", custom[0].For)
	}
}

// Dari state sungguhan: pelanggan putus, lewat 30 detik menjadi event, tersambung
// lagi menjadi event selesai; putus sebentar tidak menjadi apa-apa.
func TestOfflineAlertLifecycleAgainstTheStateManager(t *testing.T) {
	clock := t0
	mgr := state.NewManager(state.WithClock(func() time.Time { return clock }))
	_ = mgr.UpsertRouter(state.Router{ID: "r1", Active: true})
	for _, c := range []state.Customer{
		{ID: "c1", Name: "Budi", PPPoEUsername: "budi", RouterID: "r1", IsOnline: true},
		{ID: "c2", Name: "Siti", PPPoEUsername: "siti", RouterID: "r1", IsOnline: true},
	} {
		if err := mgr.UpsertCustomer(c); err != nil {
			t.Fatal(err)
		}
	}
	engine := offlineEngine(t, mgr, 30*time.Second)

	if events := engine.Evaluate(clock); len(events) != 0 {
		t.Fatalf("semua online: events = %+v, want kosong", events)
	}

	// Budi putus di detik 10 dan tidak kembali; Siti putus di detik 12 dan kembali di 25.
	clock = at(10)
	_, _ = mgr.SetOnline("budi", false)
	clock = at(12)
	_, _ = mgr.SetOnline("siti", false)
	engine.Evaluate(at(12))
	clock = at(25)
	_, _ = mgr.SetOnline("siti", true)

	if events := engine.Evaluate(at(39)); len(events) != 0 {
		t.Fatalf("detik 39 (budi putus 29 detik): events = %+v, want kosong", events)
	}
	events := engine.Evaluate(at(40))
	if len(events) != 1 || events[0].Key != "offline:c1" || !events[0].Active {
		t.Fatalf("detik 40 = %+v, want satu event mulai untuk budi", events)
	}
	if events[0].StartedAt != at(10) {
		t.Errorf("StartedAt = %v, want detik 10 (saat budi benar-benar putus)", events[0].StartedAt)
	}
	if events[0].Detail["pppoeUsername"] != "budi" {
		t.Errorf("Detail = %v", events[0].Detail)
	}

	clock = at(100)
	_, _ = mgr.SetOnline("budi", true)
	engine.Evaluate(at(100)) // masa tunggu Clear (1 dtk) dimulai
	ended := engine.Evaluate(at(101))
	if len(ended) != 1 || ended[0].Active || ended[0].ID != events[0].ID || ended[0].Duration() != 90*time.Second {
		t.Fatalf("selesai = %+v, want event selesai dengan ID sama dan lama 90 detik", ended)
	}
	if siti := engine.Active(); len(siti) != 0 {
		t.Errorf("Active() = %+v, want kosong", siti)
	}
}

// Listrik mati-hidup: putus, pulih sebentar, putus lagi harus tetap SATU kejadian
// (satu event mulai, satu event selesai) dan dihitung kedipannya.
func TestPowerFlappingIsOneIncident(t *testing.T) {
	clock := t0
	mgr := state.NewManager(state.WithClock(func() time.Time { return clock }))
	_ = mgr.UpsertRouter(state.Router{ID: "r1", Active: true})
	_ = mgr.UpsertCustomer(state.Customer{ID: "c1", PPPoEUsername: "budi", RouterID: "r1", IsOnline: true})
	engine, err := New(Options{
		Logger: quietLogger(), Source: mgr,
		Rules: []Rule{OfflineRule{After: 30 * time.Second}}, // Clear bawaan 3 menit
	})
	if err != nil {
		t.Fatal(err)
	}
	set := func(sec int, online bool) []Event {
		clock = at(sec)
		_, _ = mgr.SetOnline("budi", online)
		return engine.Evaluate(at(sec))
	}

	set(0, false)
	started := set(40, false)
	if len(started) != 1 || !started[0].Active {
		t.Fatalf("mulai = %+v, want satu event mulai", started)
	}
	// Dua kali pulih sebentar (< 3 menit) lalu putus lagi: tidak ada event baru.
	for _, step := range []struct {
		sec    int
		online bool
	}{{60, true}, {120, false}, {150, true}, {200, false}, {300, false}} {
		if ev := set(step.sec, step.online); len(ev) != 0 {
			t.Fatalf("detik %d: %+v, want tanpa event selama kedipan", step.sec, ev)
		}
	}
	if len(engine.Active()) != 1 {
		t.Fatalf("Active() = %d, want 1 kejadian", len(engine.Active()))
	}

	// Pulih dan bertahan online penuh 3 menit: selesai sekali, dihitung dari saat pulih.
	set(310, true)
	if ev := set(309+179, true); len(ev) != 0 {
		t.Fatalf("masa tunggu belum habis: %+v", ev)
	}
	ended := set(310+180, true)
	if len(ended) != 1 || ended[0].Active || ended[0].ID != started[0].ID {
		t.Fatalf("selesai = %+v, want satu event selesai ber-ID sama", ended)
	}
	if ended[0].Time != at(310) || ended[0].Flaps != 2 {
		t.Errorf("Time = %v Flaps = %d, want detik 310 dan 2 kedipan", ended[0].Time, ended[0].Flaps)
	}
}

// Setelah backend dinyalakan ulang, pelanggan yang sudah lama offline langsung
// dikenali; tidak menunggu 30 detik lagi.
func TestAlreadyOfflineCustomersFireImmediatelyWhenStatusSinceIsOld(t *testing.T) {
	mgr := state.NewManager()
	_ = mgr.UpsertRouter(state.Router{ID: "r1", Active: true})
	_ = mgr.UpsertCustomer(state.Customer{
		ID: "c1", PPPoEUsername: "budi", RouterID: "r1", IsOnline: false,
		StatusSince: t0.Add(-10 * time.Minute),
	})
	events := offlineEngine(t, mgr, 30*time.Second).Evaluate(t0)
	if len(events) != 1 || events[0].Duration() != 10*time.Minute {
		t.Errorf("events = %+v, want satu event dengan lama 10 menit", events)
	}
}

func TestQueueRuleProducesConditionsForCongestedQueues(t *testing.T) {
	obs := Observation{Customers: []state.Customer{
		{ID: "c1", Name: "Budi", PPPoEUsername: "budi", RouterID: "r1", IsOnline: true, HasQueue: false},
		{ID: "c2", Name: "Siti", PPPoEUsername: "siti", RouterID: "r1", IsOnline: false, HasQueue: true, QueueUpRatio: 1.0},
		{ID: "c3", Name: "Agus", PPPoEUsername: "agus", RouterID: "r1", IsOnline: true, HasQueue: true, QueueDownRatio: 0.94, QueueUpRatio: 0.5},
		{ID: "c4", Name: "Eka", PPPoEUsername: "eka", RouterID: "r1", IsOnline: true, HasQueue: true, QueueUpRatio: 0.96, QueueDownRatio: 0.5},
		{ID: "c5", Name: "Rio", PPPoEUsername: "rio", RouterID: "r1", IsOnline: true, HasQueue: true, QueueUpRatio: 0.2, QueueDownRatio: 0.99},
		{ID: "c6", Name: "Dwi", PPPoEUsername: "dwi", RouterID: "r1", IsOnline: true, HasQueue: true, QueueUpRatio: 0.98, QueueDownRatio: 0.98},
	}}
	conds := QueueRule{}.Evaluate(obs, at(0))
	if len(conds) != 3 {
		t.Fatalf("kondisi = %d, want 3", len(conds))
	}

	cEka := conds[0]
	if cEka.Key != "queue:c4" || cEka.Detail["cause"] != "Upload" {
		t.Errorf("Eka = %+v", cEka)
	}
	cRio := conds[1]
	if cRio.Key != "queue:c5" || cRio.Detail["cause"] != "Download" {
		t.Errorf("Rio = %+v", cRio)
	}
	cDwi := conds[2]
	if cDwi.Key != "queue:c6" || cDwi.Detail["cause"] != "Upload dan download" {
		t.Errorf("Dwi = %+v", cDwi)
	}

	if cEka.For != DefaultQueueAfter {
		t.Errorf("For = %s, want default %s", cEka.For, DefaultQueueAfter)
	}
}

func TestQueueRuleIgnoresStaleRatio(t *testing.T) {
	obs := func(taken time.Time) Observation {
		return Observation{Customers: []state.Customer{{
			ID: "c1", IsOnline: true, HasQueue: true,
			QueueDownRatio: 0.99, QueueAt: taken,
		}}}
	}
	if conds := (QueueRule{}).Evaluate(obs(t0), t0.Add(10*time.Second)); len(conds) != 1 {
		t.Fatalf("rasio 10 detik lalu masih segar: %+v", conds)
	}
	if conds := (QueueRule{}).Evaluate(obs(t0), t0.Add(time.Minute)); len(conds) != 0 {
		t.Fatalf("rasio 1 menit lalu tidak boleh membuat alert: %+v", conds)
	}
}

func TestCpuRuleIgnoresStaleResource(t *testing.T) {
	obs := func(taken time.Time) Observation {
		return Observation{Routers: []state.Router{{
			ID: "r1", Active: true, HasResource: true,
			Resource: state.Resource{CPULoad: 99, At: taken},
		}}}
	}
	if conds := (CpuRule{}).Evaluate(obs(t0), t0.Add(30*time.Second)); len(conds) != 1 {
		t.Fatalf("pembacaan 30 detik lalu masih segar: %+v", conds)
	}
	if conds := (CpuRule{}).Evaluate(obs(t0), t0.Add(2*time.Minute)); len(conds) != 0 {
		t.Fatalf("CPU 99%% dari data 2 menit lalu tidak boleh membuat alert: %+v", conds)
	}
}

func TestDefaultThresholdConfigAndMakeRules(t *testing.T) {
	cfg := DefaultThresholdConfig()
	if cfg.QueueRatio != 0.95 || cfg.CpuPercent != 85 || cfg.OpticalDbm != -25 ||
		cfg.PortErrors != 20 || cfg.PortAfter != time.Minute ||
		cfg.OfflineAfter != DefaultOfflineAfter || cfg.QueueAfter != DefaultQueueAfter || cfg.CpuAfter != DefaultCpuAfter {
		t.Fatalf("default = %+v", cfg)
	}
	rules := MakeRules(cfg)
	want := []string{"offline", "router_unreachable", "queue", "cpu", "optical", "port", "billing_mismatch"}
	if len(rules) != len(want) {
		t.Fatalf("rules = %d, want %d", len(rules), len(want))
	}
	for i, r := range rules {
		if r.Name() != want[i] {
			t.Errorf("rule %d = %s, want %s", i, r.Name(), want[i])
		}
	}
}

func TestRulesUseDynamicThresholds(t *testing.T) {
	cfg := DefaultThresholdConfig()
	cfg.QueueRatio, cfg.QueueAfter = 0.80, 10*time.Second
	cfg.CpuPercent, cfg.CpuAfter = 70, time.Minute
	cfg.OpticalDbm, cfg.OpticalAfter = -28, 5*time.Second
	cfg.OfflineAfter = 2 * time.Minute
	obs := Observation{
		Routers: []state.Router{{ID: "r1", Active: true, HasResource: true, Resource: state.Resource{CPULoad: 75}}},
		Customers: []state.Customer{
			{ID: "c1", RouterID: "r1", IsOnline: true, HasQueue: true, QueueDownRatio: 0.85},
			{ID: "c2", RouterID: "r1", IsOnline: true, HasOptical: true, OpticalPowerDbm: -26},
			{ID: "c3", RouterID: "r1", IsOnline: true, HasOptical: true, OpticalPowerDbm: -29},
			{ID: "c4", RouterID: "r1", IsOnline: false},
		},
	}
	got := map[string]Condition{}
	for _, r := range MakeRules(cfg) {
		for _, c := range r.Evaluate(obs, at(0)) {
			got[c.Key] = c
		}
	}
	if c, ok := got["queue:c1"]; !ok || c.For != 10*time.Second {
		t.Errorf("queue:c1 = %+v", c)
	}
	if c, ok := got["cpu:r1"]; !ok || c.For != time.Minute {
		t.Errorf("cpu:r1 = %+v", c)
	}
	if _, ok := got["optical:c2"]; ok {
		t.Error("-26 dBm tidak boleh alert pada ambang -28")
	}
	if c, ok := got["optical:c3"]; !ok || c.For != 5*time.Second {
		t.Errorf("optical:c3 = %+v", c)
	}
	if c, ok := got["offline:c4"]; !ok || c.For != 2*time.Minute {
		t.Errorf("offline:c4 = %+v", c)
	}
	// Bawaan: 0.85 dan 75% tidak melewati 0.95 / 85.
	for _, r := range MakeRules(DefaultThresholdConfig()) {
		for _, c := range r.Evaluate(obs, at(0)) {
			if c.Kind == "queue" || c.Kind == "cpu" {
				t.Errorf("bawaan tidak boleh alert: %+v", c)
			}
		}
	}
}

func TestOpticalRuleWholeIntegerStepping(t *testing.T) {
	rule := OpticalRule{ThresholdDbm: -25.0}
	cases := []struct {
		dbm      float64
		wantCond bool
		wantSev  string
	}{
		{-20.0, false, ""},
		{-25.0, false, ""},
		{-25.01, false, ""},
		{-25.38, false, ""},
		{-25.99, false, ""},
		{-26.0, true, "warning"},
		{-28.5, true, "warning"},
		{-29.99, true, "warning"},
		{-30.0, true, "critical"},
		{-32.0, true, "critical"},
	}

	for _, tc := range cases {
		obs := Observation{
			Customers: []state.Customer{
				{ID: "c1", IsOnline: true, HasOptical: true, OpticalPowerDbm: tc.dbm},
			},
		}
		conds := rule.Evaluate(obs, time.Now())
		if !tc.wantCond {
			if len(conds) != 0 {
				t.Errorf("dbm %.2f tidak boleh alert, got %+v", tc.dbm, conds)
			}
		} else {
			if len(conds) == 0 {
				t.Errorf("dbm %.2f harus alert, got kosong", tc.dbm)
			} else if conds[0].Severity != tc.wantSev {
				t.Errorf("dbm %.2f severity = %s, want %s", tc.dbm, conds[0].Severity, tc.wantSev)
			}
		}
	}
}
