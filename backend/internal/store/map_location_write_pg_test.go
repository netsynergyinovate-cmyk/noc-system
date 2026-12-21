package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 10 wajib PG efemeral nol SKIP. Fixture sintetis.
func TestMapLocationWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	userID := "uji10-user-" + suffix
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	s := NewMapLocationWriteStore(pool, false)
	demo := NewMapLocationWriteStore(pool, true)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	exec(`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
	      VALUES ($1, 'Uji Sepuluh', $2, false, 'user', now(), now())`,
		userID, userID+"@uji.local")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM audit_log WHERE target LIKE $1 OR user_id = $2`,
			"%"+suffix+"%", userID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`,
			"%"+short+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})
	var routerID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'admin', 'enc', 'aktif', -2.5, 101.2) RETURNING id::text`,
		"Router Uji10 "+suffix, "10.9."+short[:2]+"."+short[2:4]).
		Scan(&routerID); err != nil {
		t.Fatal(err)
	}
	pppoe := "sepuluh." + suffix + "@uji"
	var custID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO customers (name, pppoe_username, router_id,
			latitude, longitude, billing_status)
		VALUES ($1,$2,$3::uuid,-2.521,101.221,'lunas')
		RETURNING id::text`,
		"Sepuluh Sintetis "+suffix, pppoe, routerID).Scan(&custID); err != nil {
		t.Fatal(err)
	}

	// Location via PPPoE: numeric(9,6) membulatkan, audit tertulis.
	updated, err := s.UpdateCustomerLocation(ctx, pppoe,
		-2.123456789, 101.987654321, userID, now)
	if err != nil || updated == nil || updated.ID != custID ||
		updated.Latitude != -2.123457 || updated.Longitude != 101.987654 {
		t.Fatalf("location pppoe = %+v err=%v", updated, err)
	}
	var auditN int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_log
		WHERE action = 'update_customer_location' AND target = $1
		  AND user_id = $2`, "customer:"+pppoe, userID).Scan(&auditN); err != nil {
		t.Fatal(err)
	}
	if auditN != 1 {
		t.Errorf("audit location = %d, want 1", auditN)
	}
	// Via UUID + tak ketemu nil,nil.
	if updated, err = s.UpdateCustomerLocation(ctx, custID,
		-2.5, 101.2, userID, now); err != nil || updated == nil {
		t.Fatalf("location uuid = %+v err=%v", updated, err)
	}
	if updated, err = s.UpdateCustomerLocation(ctx,
		"tidak-ada-"+suffix, -2.5, 101.2, userID, now); err != nil ||
		updated != nil {
		t.Errorf("location absen = %+v err=%v, want nil,nil", updated, err)
	}

	// Hierarchy customer tier 4 -> odp_name; nodeType customer
	// tier 2 jalur sama.
	odpName := "ODP-UJI10-" + short
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: custID, NodeType: "customer", Tier: 4,
		NewParentID: "odp-x", NewParentName: odpName,
	}, now); err != nil {
		t.Fatal(err)
	}
	var gotOdp *string
	if err := pool.QueryRow(ctx,
		`SELECT odp_name FROM customers WHERE id = $1::uuid`,
		custID).Scan(&gotOdp); err != nil {
		t.Fatal(err)
	}
	if gotOdp == nil || *gotOdp != odpName {
		t.Errorf("odp_name = %v, want %s", gotOdp, odpName)
	}
	// Demo: tulis dilewati persis legacy.
	if err := demo.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: custID, NodeType: "customer", Tier: 4,
		NewParentID: "odp-y", NewParentName: "ODP-DEMO-" + short,
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT odp_name FROM customers WHERE id = $1::uuid`,
		custID).Scan(&gotOdp); err != nil {
		t.Fatal(err)
	}
	if gotOdp == nil || *gotOdp != odpName {
		t.Errorf("demo mengubah odp_name = %v", gotOdp)
	}
	// ODP/ODC -> network_infrastructure.parent_id.
	odpID := "odp-uji10-" + suffix
	odcID := "odc-uji10-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, capacity)
		VALUES ($1,$2,'odp','active',-2.5,101.2,8),
		       ($3,$4,'odc','active',-2.51,101.21,16)`,
		odpID, odpName, odcID, "ODC-UJI10-"+short)
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: odpID, NodeType: "odp", Tier: 3,
		NewParentID: odcID, NewParentName: "ODC-UJI10-" + short,
	}, now); err != nil {
		t.Fatal(err)
	}
	var parent *string
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		odpID).Scan(&parent); err != nil {
		t.Fatal(err)
	}
	if parent == nil || *parent != odcID {
		t.Errorf("parent_id = %v, want %s", parent, odcID)
	}
	// Tanpa cek keberadaan: 0 baris tetap sukses kedua jalur.
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID:   "550e8400-e29b-41d4-a716-446655440099",
		NodeType: "customer", Tier: 4,
		NewParentID: "x", NewParentName: "ODP-ABSEN",
	}, now); err != nil {
		t.Errorf("customer absen err = %v, want sukses", err)
	}
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: "absen-" + suffix, NodeType: "odp", Tier: 3,
		NewParentID: "x", NewParentName: "ODC-ABSEN",
	}, now); err != nil {
		t.Errorf("odp absen err = %v, want sukses", err)
	}
	// nodeId bukan UUID jalur customer + nama >100 = error DB.
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: "bukan-uuid", NodeType: "customer", Tier: 4,
		NewParentID: "x", NewParentName: "ODP-X",
	}, now); err == nil {
		t.Error("nodeId bukan UUID: want error")
	}
	if err := s.ReassignHierarchyParent(ctx, HierarchyReassignInput{
		NodeID: custID, NodeType: "customer", Tier: 4,
		NewParentID: "x", NewParentName: strings.Repeat("A", 101),
	}, now); err == nil {
		t.Error("odp_name >100: want error constraint")
	}
	// Nol audit hierarchy.
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM audit_log
		WHERE target LIKE $1 AND action <> 'update_customer_location'`,
		"%"+suffix+"%").Scan(&auditN); err != nil {
		t.Fatal(err)
	}
	if auditN != 0 {
		t.Errorf("audit hierarchy = %d, want 0", auditN)
	}
}
