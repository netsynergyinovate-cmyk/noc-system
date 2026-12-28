package sla

import (
	"testing"
	"time"
)

func pon(v int) *int { return &v }

func TestComputeGangguanFlapMttrIsolir(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	from := now.AddDate(0, 0, -30)
	coverage := from.AddDate(0, 0, -10)
	customers := []Customer{
		{ID: "a", Name: "Sujarwo", Pon: pon(5), Online: true},
		{ID: "b", Name: "Sipung", Pon: pon(5), Online: true},
		{ID: "c", Name: "Isolir", Pon: pon(1), Isolir: true},
		{ID: "d", Name: "Tanpa ONU", Online: false},
	}
	ev := func(id, kind string, at time.Time) Event { return Event{id, kind, at} }
	events := []Event{
		// Sujarwo: gangguan 2 jam, lalu flap 5x kedipan 2 menit
		// berjeda 10 menit (satu insiden gabungan, putus 6 total).
		ev("a", "down", now.Add(-48*time.Hour)),
		ev("a", "up", now.Add(-46*time.Hour)),
	}
	base := now.Add(-24 * time.Hour)
	for i := 0; i < 5; i++ {
		d := base.Add(time.Duration(i*12) * time.Minute)
		events = append(events, ev("a", "down", d), ev("a", "up", d.Add(2*time.Minute)))
	}
	events = append(events,
		// Sipung: kedipan 1 menit saja, bukan gangguan asli.
		ev("b", "down", now.Add(-3*time.Hour)),
		ev("b", "up", now.Add(-3*time.Hour+time.Minute)),
		// Isolir: down lama tidak boleh masuk hitungan.
		ev("c", "down", now.Add(-100*time.Hour)),
		// Tanpa ONU: masih down sejak 1 jam lalu (ongoing).
		ev("d", "down", now.Add(-time.Hour)),
	)
	page := Compute(Input{
		Now: now, From: from, Days: 30, Customers: customers,
		Events: events, CoverageFrom: &coverage, AlertOffline: 4,
	})
	if page.KPI.Eligible != 3 || page.KPI.ExcludedIsolir != 1 {
		t.Fatalf("eligible/excluded = %d/%d, mau 3/1", page.KPI.Eligible, page.KPI.ExcludedIsolir)
	}
	// Gangguan asli: 2 jam + flap gabungan + ongoing 1 jam = 3.
	if page.KPI.GangguanAsli != 3 {
		t.Fatalf("gangguanAsli = %d, mau 3", page.KPI.GangguanAsli)
	}
	if page.KPI.Kedipan != 1 {
		t.Fatalf("kedipan = %d, mau 1", page.KPI.Kedipan)
	}
	if page.KPI.FlapCustomers != 1 {
		t.Fatalf("flap = %d, mau 1", page.KPI.FlapCustomers)
	}
	if page.KPI.Ongoing != 1 {
		t.Fatalf("ongoing = %d, mau 1", page.KPI.Ongoing)
	}
	// MTTR: (2j + span flap 50m) / 2 = 85 menit = 5100 detik.
	if page.KPI.MttrSeconds == nil || *page.KPI.MttrSeconds != 5100 {
		t.Fatalf("mttr = %v, mau 5100", page.KPI.MttrSeconds)
	}
	if page.KPI.UptimePct == nil || *page.KPI.UptimePct < 99.8 || *page.KPI.UptimePct > 100 {
		t.Fatalf("uptime = %v", page.KPI.UptimePct)
	}
	if len(page.TopCustomers) == 0 || page.TopCustomers[0].Name != "Sujarwo" || page.TopCustomers[0].Putus != 6 {
		t.Fatalf("top = %+v", page.TopCustomers)
	}
	// PON5 + belum terpetakan.
	if len(page.PerPon) != 2 || page.PerPon[0].Label != "Belum terpetakan" || page.PerPon[1].Label != "PON5" {
		t.Fatalf("perPon = %+v", page.PerPon)
	}
	if len(page.Incidents) != 3 || page.Incidents[0].EndedAt != nil {
		t.Fatalf("incidents = %+v", page.Incidents)
	}
}

func TestComputeCoverageMemotongJendela(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	from := now.AddDate(0, 0, -30)
	coverage := now.AddDate(0, 0, -2) // riwayat baru 2 hari
	page := Compute(Input{
		Now: now, From: from, Days: 30,
		Customers:    []Customer{{ID: "a", Name: "A", Pon: pon(1), Online: true}},
		CoverageFrom: &coverage,
	})
	if page.WindowSec != 2*24*3600 {
		t.Fatalf("windowSec = %d, mau %d", page.WindowSec, 2*24*3600)
	}
	if page.KPI.UptimePct == nil || *page.KPI.UptimePct != 100 {
		t.Fatalf("uptime = %v, mau 100", page.KPI.UptimePct)
	}
}

func TestComputeDownSebelumJendela(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	from := now.Add(-24 * time.Hour)
	coverage := from.AddDate(0, 0, -5)
	page := Compute(Input{
		Now: now, From: from, Days: 7,
		Customers: []Customer{{ID: "a", Name: "A", Pon: pon(2)}},
		Events: []Event{
			{CustomerID: "a", Kind: "down", At: from.Add(-10 * time.Hour)},
			{CustomerID: "a", Kind: "up", At: from.Add(2 * time.Hour)},
		},
		CoverageFrom: &coverage,
	})
	// Downtime terpotong jendela = 2 jam, uptime 1 - 2/24 = 91,67%.
	if page.KPI.DowntimeSec != 7200 {
		t.Fatalf("downtime = %d, mau 7200", page.KPI.DowntimeSec)
	}
	if page.KPI.UptimePct == nil || *page.KPI.UptimePct != 91.67 {
		t.Fatalf("uptime = %v, mau 91.67", page.KPI.UptimePct)
	}
	if page.KPI.GangguanAsli != 1 {
		t.Fatalf("gangguan = %d, mau 1", page.KPI.GangguanAsli)
	}
}

func TestRangeFromHariIniWib(t *testing.T) {
	// 28 Des 07.41 WIB = 00.41 UTC; hari ini mulai 27 Des 17.00 UTC.
	now := time.Date(2026, 12, 28, 0, 41, 0, 0, time.UTC)
	from, days := RangeFrom(now, 0)
	if days != 0 || !from.Equal(time.Date(2026, 12, 27, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("from = %v days = %d", from, days)
	}
	if _, days := RangeFrom(now, 99); days != 30 {
		t.Fatalf("days paksa = %d, mau 30", days)
	}
}

func TestComputeReliableFromMemotongKedipan(t *testing.T) {
	now := time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)
	reliable := time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC) // 13 Des 00.00 WIB
	page := Compute(Input{
		Now: now, From: now.AddDate(0, 0, -30), Days: 30,
		ReliableFrom: &reliable,
		Customers:    []Customer{{ID: "a", Name: "A"}},
		Events: []Event{
			{CustomerID: "a", Kind: "down", At: now.AddDate(0, 0, -20)},
			{CustomerID: "a", Kind: "up", At: now.AddDate(0, 0, -20).Add(time.Hour)},
		},
	})
	if page.EffectiveFrom != reliable.Unix() {
		t.Fatalf("effectiveFrom=%d mau %d", page.EffectiveFrom, reliable.Unix())
	}
	if page.KPI.GangguanAsli != 0 || page.KPI.DowntimeSec != 0 {
		t.Fatalf("event kedipan ikut terhitung: %+v", page.KPI)
	}
	if page.ReliableFrom == nil || *page.ReliableFrom != reliable.Unix() {
		t.Fatalf("reliableFrom tidak diteruskan: %v", page.ReliableFrom)
	}
}
