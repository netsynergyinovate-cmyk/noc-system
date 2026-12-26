package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 22 PostgreSQL sungguhan: create/list/detail/update
// alerts + nama join, FK rusak error DB, operator name,
// customer-incidents terbukti/kedipan/offline/online-absen
// + billing join. Dilewati tanpa TEST_DATABASE_URL
// (gerbang PG efemeral nol SKIP).

func TestBatch22AnomaliesPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	t.Cleanup(pool.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	st := NewBatch22Store(pool)

	var routerID string
	host := "192.0.2.22"
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ($1,$2,'admin-b22','enc-sintetis')
		RETURNING id::text`,
		"Router B22 "+suffix, host).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	mkCustomer := func(name string, online bool) (string, string) {
		pppoe := fmt.Sprintf("b22%s%s@runsnet.id", name,
			suffix[len(suffix)-6:])
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO customers
			(name, pppoe_username, router_id, is_online)
			VALUES ($1,$2,$3::uuid,$4) RETURNING id::text`,
			"Pelanggan B22 "+name, pppoe, routerID,
			online).Scan(&id); err != nil {
			t.Fatalf("insert customer %s: %v", name, err)
		}
		return id, pppoe
	}
	custA, pppoeA := mkCustomer("a", true)
	custB, _ := mkCustomer("b", false) // offline tanpa insiden
	custC, _ := mkCustomer("c", true)  // online tanpa insiden
	custD, _ := mkCustomer("d", true)  // kedipan
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM alerts WHERE router_id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE router_id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM runsnet_customers WHERE cust_id=$1`,
			pppoeA[:len(pppoeA)-len("@runsnet.id")])
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`,
			"b22-user-"+suffix)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO runsnet_customers
		(cust_id, name, status) VALUES ($1,'Sintetis','Active')`,
		pppoeA[:len(pppoeA)-len("@runsnet.id")]); err != nil {
		t.Fatalf("insert runsnet: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO "user"
		(id, name, email) VALUES ($1,'Operator B22',$2)`,
		"b22-user-"+suffix,
		"b22-"+suffix+"@example.test"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if name, err := st.OperatorName22(ctx,
		"b22-user-"+suffix, false); err != nil || name != "Operator B22" {
		t.Errorf("OperatorName22 = %q err=%v", name, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	created, err := st.CreateAnomaly22(ctx, CreateAnomaly22{
		RouterID: routerID, CustomerID: &custA, Type: "offline",
		Severity: "warning", Status: "active",
		StartedAt: now.Add(-time.Hour),
		Detail: map[string]any{"interfaceName": "ether1",
			"measured": float64(3)},
	})
	if err != nil || created == nil || created.RouterName != nil {
		t.Fatalf("CreateAnomaly22 = %+v err=%v", created, err)
	}
	// FK router rusak = error DB (handler 500).
	if _, err := st.CreateAnomaly22(ctx, CreateAnomaly22{
		RouterID: "550e8400-e29b-41d4-a716-446655440999",
		Type:     "cpu", Severity: "warning", Status: "active",
		StartedAt: now, Detail: map[string]any{},
	}); err == nil {
		t.Errorf("FK rusak wajib error")
	}
	list, err := st.ListAnomalies22(ctx, AnomalyListQuery22{
		Status: "active", RouterID: routerID, Limit: 50})
	if err != nil || list.Total != 1 || list.Active != 1 ||
		list.Resolved != 0 || len(list.Rows) != 1 ||
		list.Rows[0].CustomerName == nil {
		t.Fatalf("list active = %+v err=%v", list, err)
	}
	detail, err := st.GetAnomaly22(ctx, created.ID)
	if err != nil || detail == nil || detail.RouterName == nil ||
		detail.DetailMap22()["interfaceName"] != "ether1" {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}
	// Update resolved + severity + detail gabungan.
	end := now
	resolved := "resolved"
	critical := "critical"
	if err := st.UpdateAnomaly22(ctx, created.ID, UpdateAnomaly22{
		Detail: map[string]any{"interfaceName": "ether1",
			"reviewed": true, "note": "sintetis"},
		UpdatedAt: now, EndedAtSet: true, EndedAt: &end,
		Status: &resolved, Severity: &critical,
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	list, err = st.ListAnomalies22(ctx, AnomalyListQuery22{
		Status: "resolved", RouterID: routerID, Limit: 50})
	if err != nil || list.Total != 1 || list.Active != 0 ||
		list.Resolved != 1 {
		t.Fatalf("list resolved = %+v err=%v", list, err)
	}
	if missing, err := st.GetAnomaly22(ctx,
		"550e8400-e29b-41d4-a716-446655440998"); err != nil ||
		missing != nil {
		t.Errorf("detail absen = %+v err=%v", missing, err)
	}

	// Customer-incidents: A terbukti 3600 dtk, D kedipan,
	// B offline baris ringkasan nol, C absen.
	nowSec := (now.Unix() / 300) * 300
	base := nowSec - 7200
	events := []struct {
		cust, kind string
		at         int64
	}{
		{custA, "down", base}, {custA, "up", base + 3600},
		{custD, "down", base}, {custD, "up", base + 60},
	}
	for _, ev := range events {
		if _, err := pool.Exec(ctx, `INSERT INTO
			customer_connection_events
			(customer_id, kind, occurred_at, source)
			VALUES ($1::uuid,$2,$3,'live')`, ev.cust, ev.kind,
			time.Unix(ev.at, 0).UTC()); err != nil {
			t.Fatalf("insert event: %v", err)
		}
	}
	bucket := func(cust string, start int64, samples int) {
		if _, err := pool.Exec(ctx, `INSERT INTO
			customer_traffic_samples (customer_id, bucket_start,
			samples, download_mbps_avg, upload_mbps_avg,
			download_mbps_max, upload_mbps_max, download_bytes,
			upload_bytes) VALUES ($1::uuid,$2,$3,1,1,1,1,0,0)`,
			cust, time.Unix(start, 0).UTC(), samples); err != nil {
			t.Fatalf("insert bucket: %v", err)
		}
	}
	bucket(custA, base-300, 300)
	for start := base; start < base+3600; start += 300 {
		bucket(custA, start, 1)
	}
	bucket(custA, base+3600, 300)
	bucket(custD, base-300, 300)
	bucket(custD, base+300, 300)

	rows, err := st.ListCustomerIncidents22(ctx, 86400, nowSec)
	if err != nil {
		t.Fatalf("customer-incidents: %v", err)
	}
	byID := map[string]CustomerIncidentRow22{}
	for _, row := range rows {
		byID[row.CustomerID] = row
	}
	rowA, okA := byID[custA]
	if !okA || rowA.Summary.Real != 1 ||
		rowA.Summary.RealDownSeconds != 3600 ||
		rowA.BillingStatus == nil || *rowA.BillingStatus != "Active" {
		t.Errorf("row A = %+v ok=%v", rowA, okA)
	}
	if rowB, ok := byID[custB]; !ok || rowB.IsOnline ||
		rowB.Summary.Real != 0 {
		t.Errorf("row B offline = %+v ok=%v", rowB, ok)
	}
	if _, ok := byID[custC]; ok {
		t.Errorf("row C online tanpa insiden wajib absen")
	}
	if rowD, ok := byID[custD]; !ok ||
		rowD.Summary.Kedipan != 1 {
		t.Errorf("row D kedipan = %+v ok=%v", rowD, ok)
	}
}
