package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 6 wajib menjalankannya PG efemeral nol SKIP.
// Semua nilai fixture sintetis (bukan PII asli).
func TestCustomersReadStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	userID := "uji6-user-" + suffix
	s := NewCustomersReadStore(pool)
	nowSec := int64(1800000000) // selaras bucket 300

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture %q: %v", query, err)
		}
	}
	exec(`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
	      VALUES ($1, 'Uji Customers', $2, false, 'admin', now(), now())`,
		userID, userID+"@uji.local")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_customers WHERE cust_id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`,
			"%"+short+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE host LIKE $1`,
			"%"+short+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	var routerID, oltID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'admin', 'enc', 'aktif', -2.5, 101.2) RETURNING id::text`,
		"Router Uji6 "+suffix, "10.6."+short[:2]+"."+short[2:4]).
		Scan(&routerID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO olts (name, host, brand, driver, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'HSGQ', 'hsgq-telnet', 'admin', 'enc', 'aktif', -2.5, 101.2)
		RETURNING id::text`,
		"OLT Uji6 "+suffix, "10.7."+short[:2]+"."+short[2:4]).
		Scan(&oltID); err != nil {
		t.Fatal(err)
	}

	// Pelanggan A: nama duplikat, PPPoE ber-titik, billing mentah
	// lunas tetapi isolir router true (efektif isolir), redaman lemah.
	pppoeA := "titik.satu." + suffix + "@uji"
	pppoeB := "pelangganb." + suffix + "@uji"
	pppoeC := "pelangganc." + suffix + "@uji"
	var custA, custB, custC string
	insertCust := func(dst *string, name, pppoe string, lat, lng any,
		odp any, billing string, isolirRouter any, optical any, online bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `
			INSERT INTO customers (name, pppoe_username, router_id, address,
				latitude, longitude, odp_name, billing_status, isolir_router,
				optical_power, is_online)
			VALUES ($1,$2,$3::uuid,'Jl. Sintetis',$4,$5,$6,$7,$8,$9,$10)
			RETURNING id::text`,
			name, pppoe, routerID, lat, lng, odp, billing, isolirRouter,
			optical, online).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	insertCust(&custA, "Sama Sintetis "+suffix, pppoeA, -2.521, 101.221,
		"ODP-UJI6-"+suffix, "lunas", true, -25.50, true)
	insertCust(&custB, "Sama Sintetis "+suffix, pppoeB, -2.522, 101.222,
		"ODP-UJI6-"+suffix, "isolir", false, -20.00, false)
	insertCust(&custC, "Tanpa Koordinat "+suffix, pppoeC, nil, nil,
		nil, "lunas", nil, nil, false)

	// Phones: member lebih dulu dibuat, primary tetap di depan.
	exec(`INSERT INTO bot_phones (phone, customer_id, role, created_at)
	      VALUES ($1, $2::uuid, 'member', now() - interval '2 hours'),
	             ($3, $2::uuid, 'primary', now() - interval '1 hour')`,
		"62811"+short+"1", custA, "62811"+short+"2")

	// ONU A ber-serial, ONU B serial null (onuDetails null legacy).
	exec(`INSERT INTO olt_onus (olt_id, pon_index, onu_index, description,
	        model, serial_number, customer_id, rx_power, tx_power,
	        attenuation, status)
	      VALUES ($1::uuid, 1, 2, 'desc sintetis', 'Model Sintetis',
	        $2, $3::uuid, -25.50, 2.10, 27.60, 'online'),
	             ($1::uuid, 1, 3, NULL, NULL, NULL, $4::uuid,
	        -20.00, NULL, NULL, 'offline')`,
		oltID, "SN-SINTETIS-"+suffix, custA, custB)

	// List gateway: urutan name,id + phones utama dulu + billing mentah.
	list, err := s.ListCustomers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var foundA *CustomerListItem
	for i := range list {
		if list[i].ID == custA {
			foundA = &list[i]
		}
	}
	if foundA == nil || foundA.BillingStatus != "lunas" ||
		len(foundA.Phones) != 2 ||
		foundA.Phones[0] != "62811"+short+"2" ||
		foundA.OpticalPowerDbm == nil || *foundA.OpticalPowerDbm != -25.5 {
		t.Fatalf("list A = %+v", foundA)
	}

	// Geocoded: filter weak + search + billing efektif + summary.
	geo, err := s.GeocodedCustomers(ctx, GeocodedQuery{
		Status: "weak", Search: "sama sintetis " + suffix,
		BillingStatus: "all", OpticalStatus: "all", Limit: 500})
	if err != nil || len(geo.Items) != 1 || geo.Items[0].ID != custA ||
		geo.Items[0].BillingStatus != "isolir" ||
		geo.Items[0].OnuDetails == nil ||
		geo.Summary.FilteredCount != 1 {
		t.Fatalf("geocoded weak = %+v, %v", geo, err)
	}
	geo, err = s.GeocodedCustomers(ctx, GeocodedQuery{
		Status: "all", ODP: "odp-uji6-" + suffix,
		BillingStatus: "isolir", OpticalStatus: "all", Limit: 1, Offset: 1})
	if err != nil || geo.Summary.FilteredCount != 1 ||
		len(geo.Items) != 0 {
		// A efektif isolir; B billing isolir tetapi router false ->
		// efektif lunas. Filtered=1, offset 1 -> kosong.
		t.Fatalf("geocoded isolir efektif = %+v, %v", geo, err)
	}
	geo, err = s.GeocodedCustomers(ctx, GeocodedQuery{
		Status: "all", Search: "sama sintetis " + suffix,
		BillingStatus: "all", OpticalStatus: "all", Limit: 500})
	if err != nil || len(geo.Items) != 2 {
		t.Fatalf("geocoded duplikat nama = %+v, %v", geo, err)
	}
	for _, item := range geo.Items {
		if item.ID == custB && item.OnuDetails != nil {
			t.Fatalf("ONU serial null harus onuDetails null: %+v", item)
		}
	}

	// Detail via PPPoE + UUID, billing efektif, phones.
	detail, err := s.CustomerMapDetail(ctx, pppoeA)
	if err != nil || detail == nil || detail.ID != custA ||
		detail.BillingStatus != "isolir" || detail.OnuDetails == nil ||
		len(detail.Phones) != 2 {
		t.Fatalf("detail pppoe = %+v, %v", detail, err)
	}
	detail, err = s.CustomerMapDetail(ctx, custB)
	if err != nil || detail == nil || detail.BillingStatus != "lunas" ||
		detail.OnuDetails != nil {
		t.Fatalf("detail uuid B = %+v, %v", detail, err)
	}
	if detail, err = s.CustomerMapDetail(ctx, "hilang."+suffix+"@uji"); err != nil || detail != nil {
		t.Fatalf("detail hilang = %+v, %v", detail, err)
	}

	// Location + non-UUID error DB (handler generik).
	loc, err := s.CustomerCoordinates(ctx, custA)
	if err != nil || loc == nil || loc.Latitude == nil ||
		*loc.Latitude != -2.521 {
		t.Fatalf("location = %+v, %v", loc, err)
	}
	if _, err = s.CustomerCoordinates(ctx, "bukan-uuid"); err == nil {
		t.Fatal("location non-uuid harus error DB")
	}
	if loc, err = s.CustomerCoordinates(ctx,
		"99999999-9999-4999-8999-999999999999"); err != nil || loc != nil {
		t.Fatalf("location hilang = %+v, %v", loc, err)
	}

	// ONU + null.
	onu, err := s.CustomerOnu(ctx, custA)
	if err != nil || onu == nil || onu.PonIndex != 1 ||
		onu.CustomerName == nil || onu.IsWeak {
		t.Fatalf("onu A = %+v, %v", onu, err)
	}
	if onu, err = s.CustomerOnu(ctx, custC); err != nil || onu != nil {
		t.Fatalf("onu C null = %+v, %v", onu, err)
	}

	// Bot-access urutan created_at.
	phones, err := s.ListBotPhones(ctx, custA)
	if err != nil || len(phones) != 2 || phones[0].Role != "member" {
		t.Fatalf("bot phones = %+v, %v", phones, err)
	}

	// CPE hosts/tasks.
	exec(`INSERT INTO cpe_tasks (customer_id, action, payload, status, created_at, updated_at)
	      VALUES ($1::uuid, 'list_hosts', $2, 'success', now() - interval '2 hours', now()),
	             ($1::uuid, 'list_hosts', '{"hosts":[{"hostname":"lama"}]}', 'failed', now() - interval '1 hour', now()),
	             ($1::uuid, 'ping_test', '{}', 'success', now(), now())`,
		custA, []byte(`{"hosts":[{"hostname":"sintetis","extra":1}]}`))
	hosts, err := s.CpeHosts(ctx, custA)
	if err != nil || !strings.Contains(string(hosts), `"extra": 1`) {
		t.Fatalf("hosts pass-through = %s, %v", hosts, err)
	}
	if hosts, err = s.CpeHosts(ctx, custB); err != nil ||
		string(hosts) != "[]" {
		t.Fatalf("hosts kosong = %s, %v", hosts, err)
	}
	if _, err = s.CpeHosts(ctx, "bukan-uuid"); err == nil {
		t.Fatal("hosts non-uuid harus error DB")
	}
	tasks, err := s.CpeTasks(ctx, custA)
	if err != nil || len(tasks) != 3 || tasks[0].Action != "ping_test" {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}

	// Capture + audit fail-open tepat 1.
	exec(`INSERT INTO customer_traffic_captures
	        (customer_id, customer_ip, duration_seconds, started_at,
	         ended_at, total_bytes, total_packets, flow_count, top_app,
	         recorded_by, flows)
	      VALUES ($1::uuid, '10.0.0.2', 15, to_timestamp($2),
	        to_timestamp($2 + 15), 12345, 67, 1, NULL, 'Operator Sintetis',
	        '[{"platform":"Sintetis","peerIp":"10.0.0.9","port":443,"protocol":"tcp","bytes":1,"packets":1,"throughputBps":1}]')`,
		custA, nowSec-3600)
	auditCount := func() int {
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT count(*) FROM browsing_access_audit
			WHERE user_id = $1 AND customer_id = $2::uuid`,
			userID, custA).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	history, err := s.CaptureHistory(ctx, userID, custA)
	if err != nil || len(history) != 1 || history[0].TopApp != "Umum" ||
		auditCount() != 1 {
		t.Fatalf("capture = %+v audit=%d, %v", history, auditCount(), err)
	}
	// Pelanggan tidak ada: audit gagal FK ditelan, histori kosong.
	history, err = s.CaptureHistory(ctx, userID,
		"99999999-9999-4999-8999-999999999999")
	if err != nil || len(history) != 0 {
		t.Fatalf("capture hilang = %+v, %v", history, err)
	}
	// Id non-UUID: audit ditelan, baca error.
	if _, err = s.CaptureHistory(ctx, userID, "bukan-uuid"); err == nil {
		t.Fatal("capture non-uuid harus error baca")
	}

	// Traffic samples + histori + incident-series.
	downAt := nowSec - 7200
	upAt := downAt + 600
	sample := func(cust string, bucket int64, samples int, downAvg float64) {
		exec(`INSERT INTO customer_traffic_samples
		        (customer_id, bucket_start, samples, download_mbps_avg,
		         upload_mbps_avg, download_mbps_max, upload_mbps_max,
		         download_bytes, upload_bytes)
		      VALUES ($1::uuid, to_timestamp($2), $3, $4, 1.5, $4, 2.5,
		        1000, 500)
		      ON CONFLICT (customer_id, bucket_start) DO UPDATE
		        SET samples = EXCLUDED.samples`,
			cust, bucket, samples, downAvg)
	}
	sample(custA, downAt-300, 300, 10)
	sample(custA, downAt, 10, 0.1)
	sample(custA, downAt+300, 10, 0.1)
	sample(custA, upAt, 300, 12)
	sample(custA, nowSec-300, 300, 8)
	hist, err := s.TrafficHistory(ctx, custA, "24h", nowSec)
	if err != nil || len(hist.Series.Times) == 0 || hist.Since == nil ||
		*hist.Since != downAt-300 || hist.From != nowSec-86400 {
		t.Fatalf("traffic histori = %+v, %v", hist, err)
	}
	series, err := s.IncidentSeries(ctx, custA, downAt, upAt)
	if err != nil || len(series) != 5 || series[0].T != downAt-3600+3300 {
		// Jendela ±1 jam: bucket downAt-300..nowSec-300 yang ada = 4
		// di dalam [downAt-3600, upAt+3600] kecuali nowSec-300.
		if err != nil || len(series) != 4 {
			t.Fatalf("incident series = %+v, %v", series, err)
		}
	}
	// >600 titik digabung.
	exec(`INSERT INTO customer_traffic_samples
	        (customer_id, bucket_start, samples, download_mbps_avg,
	         upload_mbps_avg, download_mbps_max, upload_mbps_max,
	         download_bytes, upload_bytes)
	      SELECT $1::uuid, to_timestamp($2 + g * 300), 300, 5, 1, 6, 2,
	        100, 50 FROM generate_series(0, 650) g
	      ON CONFLICT (customer_id, bucket_start) DO NOTHING`,
		custC, nowSec-200000)
	series, err = s.IncidentSeries(ctx, custC, nowSec-200000, nowSec)
	if err != nil || len(series) > 600 || len(series) == 0 {
		t.Fatalf("incident series gabung = %d titik, %v", len(series), err)
	}

	// Evidence: down 600 dtk terbukti + scope sendiri (1 lain down).
	exec(`INSERT INTO customer_connection_events
	        (customer_id, kind, occurred_at, source)
	      VALUES ($1::uuid, 'down', to_timestamp($2), 'live'),
	             ($1::uuid, 'up', to_timestamp($3), 'live'),
	             ($4::uuid, 'down', to_timestamp($2), 'live'),
	             ($4::uuid, 'up', to_timestamp($3), 'live')`,
		custA, downAt, upAt, custB)
	ev, err := s.Evidence(ctx, custA, "24h", nowSec)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Range != "24h" || ev.From != nowSec-86400 || ev.To != nowSec ||
		len(ev.Windows) != 5 || len(ev.Hourly) != 24 ||
		ev.Connection.Summary.OutageCount != 1 ||
		ev.Connection.Summary.DownSeconds != 600 ||
		len(ev.Incidents) != 1 ||
		ev.Incidents[0].Verdict != "terbukti" ||
		ev.Incidents[0].Scope.Kind != "sendiri" ||
		ev.Incidents[0].Scope.OtherDown != 1 ||
		ev.IncidentSummary.Real != 1 ||
		len(ev.Findings) == 0 || len(ev.Coverage.Notes) == 0 {
		raw, _ := json.Marshal(ev)
		t.Fatalf("evidence = %s", raw)
	}
	// Evidence kosong pelanggan C (tanpa event di rentang; bucket ada
	// dari series gabung di luar? bucket C mulai nowSec-200000,
	// sebagian masuk 24h) — cukup bentuk + state unknown/up.
	evC, err := s.Evidence(ctx, custC, "24h", nowSec)
	if err != nil || evC.Connection.State != "unknown" {
		t.Fatalf("evidence C = %+v, %v", evC, err)
	}

	// Sync billing names (MENULIS): A beda nama+status, B sama,
	// C unmatched. CustId = pppoe sebelum '@'.
	exec(`INSERT INTO runsnet_customers (cust_id, name, status)
	      VALUES ($1, $2, 'Isolir'), ($3, $4, 'Isolir')`,
		"titik.satu."+suffix, "Nama Baru Sintetis "+suffix,
		"pelangganb."+suffix, "Sama Sintetis "+suffix)
	// B: nama sama, billing mentah isolir, status runsnet isolir ->
	// tidak berubah. A: nama beda, billing lunas->isolir.
	result, err := s.SyncBillingNames(ctx, time.Unix(nowSec, 0))
	if err != nil {
		t.Fatal(err)
	}
	// Pelanggan lain di DB efemeral bisa ikut; saring fixture ini.
	var updA, updB *SyncUpdated
	unmatchedC := false
	for i := range result.UpdatedCustomers {
		u := &result.UpdatedCustomers[i]
		if u.ID == custA {
			updA = u
		}
		if u.ID == custB {
			updB = u
		}
	}
	for _, u := range result.Unmatched {
		if u.ID == custC {
			unmatchedC = true
		}
	}
	if updA == nil || updA.NewName != "Nama Baru Sintetis "+suffix ||
		updA.BillingStatus != "isolir" || updB == nil || !unmatchedC {
		t.Fatalf("sync = %+v", result)
	}
	var nameA, billingA string
	if err := pool.QueryRow(ctx,
		`SELECT name, billing_status FROM customers WHERE id = $1::uuid`,
		custA).Scan(&nameA, &billingA); err != nil {
		t.Fatal(err)
	}
	if nameA != "Nama Baru Sintetis "+suffix || billingA != "isolir" {
		t.Fatalf("sync tertulis A = %q %q", nameA, billingA)
	}
	// Jalan kedua idempoten untuk fixture ini.
	result2, err := s.SyncBillingNames(ctx, time.Unix(nowSec, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range result2.UpdatedCustomers {
		if u.ID == custA && u.OldName != u.NewName {
			t.Fatalf("sync kedua A berubah lagi: %+v", u)
		}
	}
}
