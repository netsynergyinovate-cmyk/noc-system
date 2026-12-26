package store

import "testing"

// Port murni buildOutages/buildIncidents: dedupe sejenis,
// prior down, outage terbuka, verdict tidak-terbukti/
// belum-terverifikasi/massal, kluster jeda 15 menit.

func TestBatch22BuildOutagesIncidents(t *testing.T) {
	prior := &connectionEvent22{at: 0, kind: "down", source: "alert"}
	outages := buildOutages22([]connectionEvent22{
		{at: 100, kind: "down", source: "live"}, // dedupe
		{at: 1000, kind: "up", source: "live"},
		{at: 2000, kind: "down", source: "live"},
	}, prior, 500, 5000, 5000)
	if len(outages) != 2 || outages[0].from != 500 ||
		outages[0].realStart != 0 || outages[0].source != "alert" ||
		outages[1].to != nil || outages[1].seconds != 3000 {
		t.Fatalf("outages = %+v", outages)
	}

	// Terbukti + massal: 3 pelanggan lain tumpang tindih,
	// router 10 pelanggan (30% >= 20%).
	now := int64(100200) // kelipatan 300
	base := now - 7200
	end := base + 3600
	realEnd := end
	out := []rawOutage22{{realStart: base, realEnd: &realEnd,
		from: base, to: &end, seconds: 3600, source: "live"}}
	buckets := []trafficBucket22{{bucketStart: base - 300, samples: 300},
		{bucketStart: end, samples: 300}}
	count := 10
	var others [][]intervalPtr22
	for i := 0; i < 3; i++ {
		others = append(others,
			[]intervalPtr22{{from: base, to: &end}})
	}
	_, summary := buildIncidents22(now, now-86400, now, out,
		buckets, incidentScope22{routerCustomers: &count,
			others: others})
	if summary.Real != 1 || summary.RealMassal != 1 ||
		summary.RealDownSeconds != 3600 {
		t.Errorf("massal = %+v", summary)
	}
	// Kontradiksi trafik bucket down penuh -> tidak-terbukti.
	contra := append(append([]trafficBucket22{}, buckets...),
		trafficBucket22{bucketStart: base, samples: 300})
	_, summary = buildIncidents22(now, now-86400, now, out,
		contra, incidentScope22{routerCustomers: &count})
	if summary.TidakTerbukti != 1 || summary.Real != 0 {
		t.Errorf("tidak-terbukti = %+v", summary)
	}
	// Tanpa bucket sebelum -> belum-terverifikasi.
	_, summary = buildIncidents22(now, now-86400, now, out,
		nil, incidentScope22{routerCustomers: &count})
	if summary.BelumTerverifikasi != 1 {
		t.Errorf("belum = %+v", summary)
	}
	// Masih down -> belum final.
	open := []rawOutage22{{realStart: now - 3600,
		from: now - 3600, seconds: 3600, source: "live"}}
	_, summary = buildIncidents22(now, now-86400, now, open,
		buckets, incidentScope22{routerCustomers: &count})
	if summary.BelumTerverifikasi != 1 || summary.Real != 0 {
		t.Errorf("open = %+v", summary)
	}
	// Kluster jeda <=900 gabung, >900 pisah; mulai sebelum
	// range tidak dihitung.
	mk := func(start, dur int64) rawOutage22 {
		e := start + dur
		return rawOutage22{realStart: start, realEnd: &e,
			from: start, to: &e, seconds: dur, source: "live"}
	}
	clustered := []rawOutage22{mk(base, 60), mk(base+960, 60),
		mk(base+3000, 60)}
	incidents, _ := buildIncidents22(now, now-86400, now,
		clustered, nil, incidentScope22{routerCustomers: &count})
	if len(incidents) != 2 {
		t.Errorf("kluster = %d, want 2", len(incidents))
	}
	incidents, _ = buildIncidents22(now, base+1, now,
		clustered, nil, incidentScope22{routerCustomers: &count})
	if len(incidents) != 1 {
		t.Errorf("mulai sebelum range = %d, want 1", len(incidents))
	}
}
