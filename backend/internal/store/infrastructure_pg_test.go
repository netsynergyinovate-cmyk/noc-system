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
// Gerbang Batch 5 wajib menjalankannya dengan PG efemeral nol SKIP.
func TestInfrastructureStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	id := func(name string) string { return "uji5-" + name + "-" + suffix }
	userID := "uji5-user-" + suffix
	s := NewInfrastructureStore(pool, false)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture %q: %v", query, err)
		}
	}
	exec(`INSERT INTO "user" (id, name, email, email_verified, role, created_at, updated_at)
	      VALUES ($1, 'Uji Infra', $2, false, 'user', now(), now())`,
		userID, userID+"@uji.local")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE pppoe_username LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM network_cables WHERE id LIKE $1`, "uji5-%-"+suffix)
		_, _ = pool.Exec(ctx, `DELETE FROM network_infrastructure WHERE id LIKE $1 OR name LIKE $2`,
			"uji5-%-"+suffix, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM network_infrastructure WHERE id LIKE 'odp-%' AND name LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM network_infrastructure WHERE id LIKE 'router-%' AND name LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM network_routes WHERE id LIKE $1`, "uji5-%-"+suffix)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE host LIKE $1`, "%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	infra := func(rowID, name, typ, host, status string, lat, lng float64, parent any, capacity any, used int, details string) {
		t.Helper()
		var hostArg any
		if host != "" {
			hostArg = host
		}
		exec(`INSERT INTO network_infrastructure
		        (id, name, type, host, status, latitude, longitude, parent_id,
		         capacity, used_capacity, details)
		      VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			rowID, name, typ, hostArg, status, lat, lng, parent, capacity,
			used, []byte(details))
	}
	odpName := "ODP-UJI-" + suffix
	infra(id("root"), "ROOT-UJI-"+suffix, "router", "10.5."+suffix[len(suffix)-4:]+".1", "active", -2.5, 101.2, nil, nil, 0, `{"model":"CCR Uji"}`)
	infra(id("odc"), "ODC-UJI-"+suffix, "odc", "", "active", -2.51, 101.21, id("root"), 0, 0, `{}`)
	infra(id("odp"), odpName, "odp", "", "active", -2.52, 101.22, id("odc"), 0, 1, `{}`)
	infra(id("anak"), "ANAK-UJI-"+suffix, "pole", "", "maintenance", -2.53, 101.23, id("odp"), nil, 0, `{}`)
	infra(id("yatim"), "ODP%_UJI-"+suffix, "odp", "", "inactive", -2.54, 101.24, nil, 8, 0, `{}`)
	infra(id("server"), "SERVER-UJI-"+suffix, "server", "", "active", -2.55, 101.25, nil, nil, 0, `{}`)
	infra(id("dup1"), "DUP-UJI-"+suffix, "pole", "", "active", -2.56, 101.26, nil, nil, 0, `{}`)
	infra(id("dup2"), "dup-uji-"+suffix, "pole", "", "active", -2.57, 101.27, nil, nil, 0, `{}`)
	infra("aaa-rute-"+suffix, "ODP-RUTE-"+suffix, "odp", "", "active", -2.58, 101.28, nil, 16, 0, `{}`)
	exec(`INSERT INTO network_routes (id, name, olt_id, odc_id)
	      VALUES ($1, $2, NULL, $3)`, id("route"), "RUTE-UJI-"+suffix, id("odc"))
	exec(`UPDATE network_infrastructure SET route_id = $1 WHERE id = $2`,
		id("route"), "aaa-rute-"+suffix)
	exec(`INSERT INTO network_cables (id, name, source_id, target_id, length_meters, polyline)
	      VALUES ($1, 'Kabel Uji', $2, $3, 12.50, '[[-2.52,101.22],[-2.53,101.23]]')`,
		id("kabel"), id("odp"), id("anak"))

	var routerOpID, oltOpID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'admin', 'enc', 'aktif', -2.5, 101.2) RETURNING id::text`,
		"ROOT-UJI-"+suffix, "10.5."+suffix[len(suffix)-4:]+".1").Scan(&routerOpID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO olts (name, host, brand, driver, username, password_enc, status, latitude, longitude)
		VALUES ($1, $2, 'HSGQ', 'hsgq-telnet', 'admin', 'enc', 'aktif', -2.5, 101.2)
		RETURNING id::text`,
		"OLT-UJI-"+suffix, "10.6."+suffix[len(suffix)-4:]+".2").Scan(&oltOpID); err != nil {
		t.Fatal(err)
	}
	infra(id("olt"), "OLT-UJI-"+suffix, "olt", "10.6."+suffix[len(suffix)-4:]+".2", "active", -2.5, 101.2, nil, nil, 0, `{}`)

	// Pelanggan: isolir router menang billing; false menang isolir billing.
	exec(`INSERT INTO customers (name, pppoe_username, router_id, address,
	        latitude, longitude, odp_name, billing_status, isolir_router,
	        optical_power, is_online)
	      VALUES ('Cust Satu', $1, $2::uuid, 'Jl. Satu', -2.521, 101.221, $3,
	              'lunas', true, -20.5, true)`,
		"cust1-"+suffix+"@uji", routerOpID, strings.ToLower(odpName))
	exec(`INSERT INTO customers (name, pppoe_username, router_id,
	        odp_name, billing_status, isolir_router, is_online)
	      VALUES ('Cust Dua', $1, $2::uuid, $3, 'isolir', false, false)`,
		"cust2-"+suffix+"@uji", routerOpID, odpName)

	auditCount := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM audit_log WHERE user_id = $1 AND action = $2`,
			userID, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// List filter/search/summary + mock.
	list, err := s.ListInfrastructure(ctx, InfraListQuery{
		Type: "odp", Status: "all", Search: "odp-uji-" + suffix, Limit: 500})
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != id("odp") {
		t.Fatalf("list filter = %+v, %v", list, err)
	}
	mockList, err := s.ListInfrastructure(ctx, InfraListQuery{
		Type: "all", Status: "all", Limit: 500, ForceMock: true})
	if err != nil || len(mockList.Items) != 6 || mockList.Summary.TotalOdps != 4 ||
		!mockList.Mock {
		t.Fatalf("list mock = %+v, %v", mockList, err)
	}

	// Detail odp: parent/anak/kabel/pelanggan/kapasitas 0->16.
	detail, err := s.DetailInfrastructure(ctx, strings.ToLower(odpName), false)
	if err != nil || detail == nil {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	if detail.Parent == nil || detail.Parent.ID != id("odc") ||
		len(detail.Children) != 1 || len(detail.Cables) != 1 ||
		len(detail.Customers) != 2 || detail.CustomerStats.IsolatedBilling != 1 ||
		detail.CustomerStats.ActiveBilling != 1 {
		t.Errorf("detail isi = parent %+v anak %d kabel %d cust %+v stats %+v",
			detail.Parent, len(detail.Children), len(detail.Cables),
			detail.Customers, detail.CustomerStats)
	}
	if detail.Device.Capacity == nil || *detail.Device.Capacity != 16 ||
		detail.Device.UsedCapacity != 2 {
		t.Errorf("kapasitas = %+v used %d", detail.Device.Capacity,
			detail.Device.UsedCapacity)
	}
	// Q2 wildcard: "%" tidak menemukan apa pun; nama ber-%_ persis ketemu.
	if d, err := s.DetailInfrastructure(ctx, "%", false); err != nil || d != nil {
		t.Errorf("detail %% = %+v, %v; want nil", d, err)
	}
	if d, err := s.DetailInfrastructure(ctx, "ODP%_UJI-"+suffix, false); err != nil ||
		d == nil || d.Device.ID != id("yatim") {
		t.Errorf("detail nama wildcard persis = %+v, %v", d, err)
	}
	// Hardware router model dari details + olt brand.
	d, err := s.DetailInfrastructure(ctx, id("root"), false)
	if err != nil || d.Hardware == nil || string(d.Hardware.Model) != `"CCR Uji"` {
		t.Errorf("hardware router = %+v, %v", d, err)
	}
	d, err = s.DetailInfrastructure(ctx, id("olt"), false)
	if err != nil || d.Hardware == nil || d.Hardware.Brand == nil ||
		*d.Hardware.Brand != "HSGQ" {
		t.Errorf("hardware olt = %+v, %v", d, err)
	}
	// Mock detail capacity 16 + pelanggan mock; demo tanpa mock 404.
	d, err = s.DetailInfrastructure(ctx, "ODP-TTJ-02", true)
	if err != nil || d == nil || *d.Device.Capacity != 16 ||
		len(d.Customers) != 1 || d.Customers[0].ID != "mock-cust-03" || !d.Mock {
		t.Errorf("detail mock = %+v, %v", d, err)
	}
	demo := NewInfrastructureStore(pool, true)
	if d, err := demo.DetailInfrastructure(ctx, id("odp"), false); err != nil || d != nil {
		t.Errorf("detail demo = %+v, %v; want nil", d, err)
	}

	// Hierarchy asli + mock dobel root/virtual.
	hier, err := s.HierarchyInfrastructure(ctx, false)
	if err != nil || hier.Summary.TotalRoots < 2 || hier.Summary.TotalOdcs < 1 {
		t.Fatalf("hierarchy = %+v, %v", hier.Summary, err)
	}
	foundLink := false
	for _, l := range hier.Links {
		if l.SourceID == id("odc") && l.TargetID == id("odp") && l.Tier == 2 {
			foundLink = true
		}
	}
	if !foundLink {
		t.Errorf("link odc->odp tidak ada: %+v", hier.Links)
	}
	mockHier, err := s.HierarchyInfrastructure(ctx, true)
	if err != nil || len(mockHier.Roots) != 2 {
		t.Fatalf("hierarchy mock = %+v, %v", mockHier, err)
	}
	tier1 := 0
	for _, l := range mockHier.Links {
		if l.Tier == 1 {
			tier1++
		}
	}
	if tier1 != 2 || !mockHier.Roots[0].Odcs[0].ParentAbsent {
		t.Errorf("mock virtual/dobel tier1=%d parentAbsent=%v", tier1,
			mockHier.Roots[0].Odcs[0].ParentAbsent)
	}

	// Create odp + auto-connect ke tail rute, parent_id tak sinkron.
	host := "10.7.0.1"
	routeID := id("route")
	point, err := s.CreateInfrastructure(ctx, userID, CreateInfraInput{
		Name: "ODP-BARU-" + suffix, Type: "odp", Host: &host,
		Latitude: -2.59, Longitude: 101.29, RouteID: &routeID,
		Details: json.RawMessage(`{"warna":"biru"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(point.ID, "odp-") ||
		!strings.Contains(string(point.Details), `"createdAt"`) ||
		!strings.Contains(string(point.Details), "placementSource") {
		t.Errorf("create point = %+v details %s", point, point.Details)
	}
	var relParent string
	var parentID *string
	if err := pool.QueryRow(ctx, `
		SELECT parent_id FROM network_device_relations WHERE child_id = $1`,
		point.ID).Scan(&relParent); err != nil || relParent != "aaa-rute-"+suffix {
		t.Errorf("auto-connect parent = %q, %v", relParent, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		point.ID).Scan(&parentID); err != nil || parentID != nil {
		t.Errorf("parent_id harus tetap null: %v %v", parentID, err)
	}
	if auditCount("create_infrastructure_point") != 1 {
		t.Errorf("audit create != 1")
	}

	// Create router-: prefix tabrakan, move/delete tak menyentuh titik.
	rpoint, err := s.CreateInfrastructure(ctx, userID, CreateInfraInput{
		Name: "ROUTER-BARU-" + suffix, Type: "router",
		Latitude: -2.6, Longitude: 101.3})
	if err != nil {
		t.Fatal(err)
	}
	beforeMoveAudit := auditCount("move_infrastructure_point")
	// Sufiks buatan bukan uuid: legacy move error naik (500).
	if _, err := s.MoveInfrastructure(ctx, userID, rpoint.ID,
		MoveInfraInput{Latitude: -3, Longitude: 102}); err == nil {
		t.Fatal("move router- buatan harus error uuid")
	}
	// Delete id yang sama ditelan legacy: 200, titik utuh.
	if res, err := s.DeleteInfrastructure(ctx, userID, rpoint.ID); err != nil ||
		res.Name == nil {
		t.Fatalf("delete router- buatan = %+v, %v", res, err)
	}
	var lat float64
	if err := pool.QueryRow(ctx,
		`SELECT latitude::float8 FROM network_infrastructure WHERE id = $1`,
		rpoint.ID).Scan(&lat); err != nil || lat != -2.6 {
		t.Errorf("titik router- ikut pindah: lat=%v %v", lat, err)
	}
	if auditCount("move_infrastructure_point") != beforeMoveAudit {
		t.Errorf("move router- harus 0 audit")
	}

	// Move nama duplikat kena dua-duanya; move % nol baris (Q2).
	if _, err := s.MoveInfrastructure(ctx, userID, "DUP-UJI-"+suffix,
		MoveInfraInput{Latitude: -3.1, Longitude: 102.1}); err != nil {
		t.Fatal(err)
	}
	var moved int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM network_infrastructure
		WHERE id IN ($1, $2) AND latitude = -3.1`, id("dup1"), id("dup2")).Scan(&moved); err != nil || moved != 2 {
		t.Errorf("move duplikat moved=%d %v", moved, err)
	}
	if _, err := s.MoveInfrastructure(ctx, userID, "%",
		MoveInfraInput{Latitude: 0, Longitude: 0}); err != nil {
		t.Fatal(err)
	}
	var zeroed int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM network_infrastructure
		WHERE name LIKE $1 AND latitude = 0`, "%"+suffix+"%").Scan(&zeroed); err != nil || zeroed != 0 {
		t.Errorf("move %% mengubah %d baris", zeroed)
	}
	// Move router operasional + audit tetap.
	beforeMoveAudit = auditCount("move_infrastructure_point")
	if _, err := s.MoveInfrastructure(ctx, userID, "router-"+routerOpID,
		MoveInfraInput{Latitude: -3.2, Longitude: 102.2}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT latitude FROM routers WHERE id = $1::uuid`, routerOpID).Scan(&lat); err != nil || lat != -3.2 {
		t.Errorf("router op lat=%v %v", lat, err)
	}
	if auditCount("move_infrastructure_point") != beforeMoveAudit {
		t.Errorf("move router op harus 0 audit")
	}
	// Move tak-ada no-op sukses + audit 1.
	if _, err := s.MoveInfrastructure(ctx, userID, "hilang-"+suffix,
		MoveInfraInput{Latitude: 1, Longitude: 2}); err != nil {
		t.Fatal(err)
	}
	if auditCount("move_infrastructure_point") != beforeMoveAudit+1 {
		t.Errorf("move no-op audit harus +1")
	}

	// Delete % nol hapus; delete odp kabel+anak lepas; delete
	// router op kosongkan koordinat; delete tak-ada tetap sukses.
	if _, err := s.DeleteInfrastructure(ctx, userID, "%"); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM network_infrastructure WHERE id = $1`,
		id("odp")).Scan(&remaining); err != nil || remaining != 1 {
		t.Errorf("delete %% menghapus baris")
	}
	res, err := s.DeleteInfrastructure(ctx, userID, id("odp"))
	if err != nil || res.Name == nil || *res.Name != odpName {
		t.Fatalf("delete odp = %+v, %v", res, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM network_cables WHERE id = $1`,
		id("kabel")).Scan(&remaining); err != nil || remaining != 0 {
		t.Errorf("kabel tidak terhapus")
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
		id("anak")).Scan(&parentID); err != nil || parentID != nil {
		t.Errorf("anak parent_id tidak lepas: %v", err)
	}
	res, err = s.DeleteInfrastructure(ctx, userID, "olt-"+oltOpID)
	if err != nil || res.Type == nil || *res.Type != "olt" {
		t.Fatalf("delete olt op = %+v, %v", res, err)
	}
	var oltLat *float64
	if err := pool.QueryRow(ctx,
		`SELECT latitude FROM olts WHERE id = $1::uuid`, oltOpID).Scan(&oltLat); err != nil || oltLat != nil {
		t.Errorf("koordinat olt tidak kosong: %v", err)
	}
	res, err = s.DeleteInfrastructure(ctx, userID, "hilang-"+suffix)
	if err != nil || res.Name != nil || res.Type != nil {
		t.Errorf("delete tak-ada = %+v, %v", res, err)
	}
	if auditCount("delete_infrastructure_point") != 5 {
		t.Errorf("audit delete = %d, want 5", auditCount("delete_infrastructure_point"))
	}

	// Q3 pool nil: mock list/hierarchy jalan, DB jujur error.
	nilStore := NewInfrastructureStore(nil, false)
	if _, err := nilStore.ListInfrastructure(ctx, InfraListQuery{Limit: 500}); err == nil {
		t.Errorf("list pool nil harus error")
	}
	if _, err := nilStore.ListInfrastructure(ctx,
		InfraListQuery{Limit: 500, ForceMock: true}); err != nil {
		t.Errorf("list mock pool nil: %v", err)
	}
	if _, err := nilStore.CreateInfrastructure(ctx, userID, CreateInfraInput{
		Name: "X", Type: "odp"}); err == nil {
		t.Errorf("create pool nil harus error")
	}
}
