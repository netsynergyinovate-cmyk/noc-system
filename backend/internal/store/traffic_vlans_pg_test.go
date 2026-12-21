package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Batch 14 PostgreSQL sungguhan: seed/persist sampel, summary
// live+histori, konflik PK, collector flag. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral port 55450: nol SKIP).
func TestTrafficVlansPG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	t.Setenv("DASHBOARD_DATA", "live")
	t.Setenv("DATA_MODE", "nyata")
	suffix := fmt.Sprint(time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Second)

	// Satu OLT/router aktif milik tes ini; status lama dipulihkan.
	var oldOlt, oldRouter []string
	rows, _ := pool.Query(ctx, `SELECT id::text FROM olts WHERE status='aktif'`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		oldOlt = append(oldOlt, id)
	}
	rows.Close()
	rows, _ = pool.Query(ctx, `SELECT id::text FROM routers WHERE status='aktif'`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		oldRouter = append(oldRouter, id)
	}
	rows.Close()
	if _, err := pool.Exec(ctx, `UPDATE olts SET status='nonaktif' WHERE status='aktif'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE routers SET status='nonaktif' WHERE status='aktif'`); err != nil {
		t.Fatal(err)
	}
	var oltID, routerID string
	err := pool.QueryRow(ctx, `INSERT INTO olts
		(name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,'HSGQ','hsgq','admin-uji','canary-olt-enc','aktif')
		RETURNING id::text`,
		"OLT Uji B14 "+suffix, "192.0.2.14-"+suffix).Scan(&oltID)
	if err != nil {
		t.Fatalf("insert olt: %v", err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status)
		VALUES ($1,$2,'admin-uji','canary-router-enc','aktif')
		RETURNING id::text`,
		"Router Uji B14 "+suffix, "192.0.2.15-"+suffix).Scan(&routerID)
	if err != nil {
		t.Fatalf("insert router: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM olt_pon_ports WHERE olt_id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		for _, id := range oldOlt {
			_, _ = pool.Exec(ctx, `UPDATE olts SET status='aktif' WHERE id=$1::uuid`, id)
		}
		for _, id := range oldRouter {
			_, _ = pool.Exec(ctx, `UPDATE routers SET status='aktif' WHERE id=$1::uuid`, id)
		}
	})
	for pon := 1; pon <= 6; pon++ {
		onu := []int{0, 20, 15, 5, 13, 16, 0}[pon]
		if _, err := pool.Exec(ctx, `INSERT INTO olt_pon_ports
			(olt_id, pon_index, rx_power, onu_online_count)
			VALUES ($1::uuid,$2,$3,$4)`,
			oltID, pon, -20.5, onu); err != nil {
			t.Fatalf("insert pon %d: %v", pon, err)
		}
	}

	countSamples := func() int64 {
		var n int64
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM vlan_traffic_samples`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := countSamples()

	fake := &fakeRouterReader{ifaces: []byte(`[
		{"name":"vlan1101","type":"vlan","running":"true","disabled":"false","rx-byte":"1000000","tx-byte":"2000000"},
		{"name":"vlan1102","type":"vlan","running":"true","disabled":"false","rx-byte":"500000","tx-byte":"900000"}]`)}
	ps := NewPetaReadStore(pool, fake)
	ps.SetNow(func() time.Time { return now })

	out, err := ps.TrafficVlans(ctx, "live")
	if err != nil {
		t.Fatalf("TrafficVlans live: %v", err)
	}
	body := objJSON(t, out)
	for _, want := range []string{
		`"mode":"live"`, `"range":"live"`, `"totalActivePon":2`,
		`"totalOnuOnline":69`, `"oltName":"OLT Uji B14 ` + suffix + `"`,
		`"onuCount":20`, `"rxPowerDbm":-20.5`,
		// Estimasi bacaan pertama running+onu: 20*2.3 / 20*0.35.
		`"currentDownloadMbps":46`, `"currentUploadMbps":7`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("live tidak memuat %s\n%.600s", want, body)
		}
	}
	if strings.Contains(body, "canary-") {
		t.Error("canary secret bocor di summary")
	}
	after := countSamples()
	wantDelta := int64(6) // persist 6 baris
	if before == 0 {
		wantDelta += 1728 // seed 24 jam tabel kosong
	}
	if after-before != wantDelta {
		t.Errorf("sampel delta = %d, want %d (before=%d)", after-before, wantDelta, before)
	}

	// Panggil kedua jam sama: konflik PK (vlan,sampled_at) ditelan,
	// nol baris ganda.
	if _, err := ps.TrafficVlans(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if got := countSamples(); got != after {
		t.Errorf("konflik PK menggandakan: %d -> %d", after, got)
	}

	// Histori 1h dari bucket DB (>=2 titik) + persist tetap jalan.
	ps.SetNow(func() time.Time { return now.Add(2 * time.Second) })
	hist, err := ps.TrafficVlans(ctx, "1h")
	if err != nil {
		t.Fatal(err)
	}
	hbody := objJSON(t, hist)
	if !strings.Contains(hbody, `"range":"1h"`) ||
		!strings.Contains(hbody, `"timeLabel":"`) {
		t.Errorf("histori 1h salah: %.400s", hbody)
	}
	if got := countSamples(); got != after+6 {
		t.Errorf("persist histori delta = %d, want +6", got-after)
	}

	// Collector: flag mati nol tulis; menyala menulis tick live.
	cctx, cancel := context.WithCancel(ctx)
	if StartTrafficVlansCollector(cctx, ps, "", nil) {
		t.Error("collector flag mati jalan")
	}
	ps.SetNow(func() time.Time { return time.Now().UTC() })
	if !StartTrafficVlansCollector(cctx, ps, "1", nil) {
		t.Fatal("collector flag menyala tidak jalan")
	}
	deadline := time.Now().Add(6 * time.Second)
	for countSamples() <= after+6 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	if got := countSamples(); got <= after+6 {
		t.Errorf("collector tidak menulis: %d", got)
	}
}
