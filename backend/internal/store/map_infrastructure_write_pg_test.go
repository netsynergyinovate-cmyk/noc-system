package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 11 wajib PG efemeral nol SKIP. Fixture sintetis.
func TestMapInfrastructureWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b11-map-" + short
	userID := prefix + "-user"
	s := NewInfrastructureStore(pool, false)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("fixture one: %v", err)
		}
		return id
	}
	exec(`INSERT INTO "user" (id, name, email, email_verified, role,
		created_at, updated_at)
		VALUES ($1, 'Uji B11', $2, false, 'user', now(), now())`,
		userID, userID+"@uji.local")
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_device_relations WHERE child_id LIKE $1 OR parent_id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_cables WHERE id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1 OR name LIKE $2`,
			"%"+suffix+"%", "%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_routes WHERE id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`,
			"%"+short+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})
	auditCount := func(action string) int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
			WHERE user_id = $1 AND action = $2`, userID, action).
			Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Create: details placementSource tak bisa ditimpa, host kosong
	// hilang respons + null DB, audit create.
	host := ""
	point, err := s.CreateInfrastructure(ctx, userID, CreateInfraInput{
		Name: "ODP-B11-" + suffix, Type: "odp", Latitude: -2.5,
		Longitude: 101.2, Host: &host,
		Details: []byte(`{"placementSource":"palsu","warna":"biru"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if point.Host != nil ||
		!strings.Contains(string(point.Details),
			`"placementSource":"NOC Infrastructure Map Tool"`) ||
		!strings.Contains(string(point.Details), `"createdAt"`) {
		t.Errorf("create point = %+v details=%s", point, point.Details)
	}
	var dbHost *string
	var dbDetails string
	if err := pool.QueryRow(ctx, `SELECT host, details::text
		FROM network_infrastructure WHERE id = $1`, point.ID).
		Scan(&dbHost, &dbDetails); err != nil {
		t.Fatal(err)
	}
	if dbHost != nil || strings.Contains(dbDetails, "createdAt") {
		t.Errorf("db host=%v details=%s", dbHost, dbDetails)
	}
	if auditCount("create_infrastructure_point") != 1 {
		t.Errorf("audit create != 1")
	}

	// Auto-connect ODP ber-route: relasi ke tail/odc rute.
	odcID := prefix + "-odc-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude)
		VALUES ($1,$2,'odc','active',-2.51,101.21)`,
		odcID, "ODC-B11-"+suffix)
	routeID := prefix + "-route-" + suffix
	exec(`INSERT INTO network_routes (id, name, odc_id)
		VALUES ($1,$2,$3)`, routeID, "RUTE-B11-"+suffix, odcID)
	// Tail ODP existing di rute (tanpa ini tail = dirinya sendiri,
	// self-connect ditelan persis legacy).
	tailID := "aaa-tail-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, route_id)
		VALUES ($1,$2,'odp','active',-2.515,101.215,$3)`,
		tailID, "ODP-TAIL-B11-"+suffix, routeID)
	odpRoute, err := s.CreateInfrastructure(ctx, userID,
		CreateInfraInput{Name: "ODP-RUTE-B11-" + suffix, Type: "odp",
			Latitude: -2.52, Longitude: 101.22, RouteID: &routeID})
	if err != nil {
		t.Fatal(err)
	}
	var relParent string
	if err := pool.QueryRow(ctx, `SELECT parent_id
		FROM network_device_relations WHERE child_id = $1`,
		odpRoute.ID).Scan(&relParent); err != nil || relParent != tailID {
		t.Errorf("auto-connect parent=%q err=%v", relParent, err)
	}

	// Move infra via nama (ILIKE) + address truthy; audit move.
	addr := "Jl. Sintetis"
	if _, err := s.MoveInfrastructure(ctx, userID,
		strings.ToLower("ODP-B11-"+suffix), MoveInfraInput{
			Latitude: -2.6, Longitude: 101.3, Address: &addr}); err != nil {
		t.Fatal(err)
	}
	var lat float64
	var dbAddr *string
	if err := pool.QueryRow(ctx, `SELECT latitude::float8, address
		FROM network_infrastructure WHERE id = $1`, point.ID).
		Scan(&lat, &dbAddr); err != nil || lat != -2.6 ||
		dbAddr == nil || *dbAddr != addr {
		t.Errorf("move lat=%v addr=%v err=%v", lat, dbAddr, err)
	}
	if auditCount("move_infrastructure_point") != 1 {
		t.Errorf("audit move != 1")
	}
	// Move 0 baris tetap sukses + audit.
	if _, err := s.MoveInfrastructure(ctx, userID, prefix+"-hilang",
		MoveInfraInput{Latitude: 0, Longitude: 0}); err != nil {
		t.Errorf("move 0 baris err=%v", err)
	}
	if auditCount("move_infrastructure_point") != 2 {
		t.Errorf("audit move 0 baris != 2")
	}

	// Move router-<uuid>: tabel routers, nol audit tambahan.
	routerID := one(`INSERT INTO routers
		(name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'admin','enc','aktif',-2.5,101.2)
		RETURNING id::text`, "RTR-B11-"+suffix, "10.11."+short+".1")
	if _, err := s.MoveInfrastructure(ctx, userID, "router-"+routerID,
		MoveInfraInput{Latitude: -2.7, Longitude: 101.4}); err != nil {
		t.Fatal(err)
	}
	if auditCount("move_infrastructure_point") != 2 {
		t.Errorf("move router menambah audit")
	}

	// Parent: set, self-parent lolos, 0 baris sukses, lepas null,
	// nol audit.
	if err := s.UpdateInfrastructureParent(ctx, point.ID, &odcID); err != nil {
		t.Fatal(err)
	}
	var parent *string
	if err := pool.QueryRow(ctx, `SELECT parent_id
		FROM network_infrastructure WHERE id = $1`, point.ID).
		Scan(&parent); err != nil || parent == nil || *parent != odcID {
		t.Errorf("parent=%v err=%v", parent, err)
	}
	if err := s.UpdateInfrastructureParent(ctx, point.ID,
		&point.ID); err != nil {
		t.Errorf("self-parent err=%v", err)
	}
	if err := s.UpdateInfrastructureParent(ctx, prefix+"-hilang",
		&odcID); err != nil {
		t.Errorf("parent 0 baris err=%v", err)
	}
	if err := s.UpdateInfrastructureParent(ctx, point.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT parent_id
		FROM network_infrastructure WHERE id = $1`, point.ID).
		Scan(&parent); err != nil || parent != nil {
		t.Errorf("parent lepas=%v err=%v", parent, err)
	}
	if err := s.UpdateInfrastructureParent(ctx, "", nil); err == nil {
		t.Errorf("parent id kosong harus error")
	}

	// Delete: kabel terhapus, anak parent null, baris hilang, audit.
	childID := prefix + "-anak-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, parent_id)
		VALUES ($1,$2,'pole','active',-2.53,101.23,$3)`,
		childID, "TIANG-B11-"+suffix, point.ID)
	exec(`INSERT INTO network_cables
		(id, name, source_id, target_id, length_meters, polyline)
		VALUES ($1,'Kabel B11',$2,$3,10,'[[-2.5,101.2],[-2.53,101.23]]')`,
		prefix+"-kabel-"+suffix, point.ID, childID)
	res, err := s.DeleteInfrastructure(ctx, userID, point.ID)
	if err != nil || res.Name == nil || res.Type == nil {
		t.Fatalf("delete = %+v %v", res, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*)
		FROM network_infrastructure WHERE id = $1`, point.ID).
		Scan(&n); err != nil || n != 0 {
		t.Errorf("baris sesudah delete=%d err=%v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT parent_id
		FROM network_infrastructure WHERE id = $1`, childID).
		Scan(&parent); err != nil || parent != nil {
		t.Errorf("anak parent=%v err=%v", parent, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM network_cables
		WHERE source_id = $1 OR target_id = $1`, point.ID).
		Scan(&n); err != nil || n != 0 {
		t.Errorf("kabel sesudah delete=%d err=%v", n, err)
	}
	if auditCount("delete_infrastructure_point") != 1 {
		t.Errorf("audit delete != 1")
	}
	// Delete router-<uuid>: koordinat null, device tetap ada.
	res, err = s.DeleteInfrastructure(ctx, userID, "router-"+routerID)
	if err != nil || res.Type == nil || *res.Type != "router" {
		t.Fatalf("delete router = %+v %v", res, err)
	}
	var rLat *float64
	if err := pool.QueryRow(ctx, `SELECT latitude FROM routers
		WHERE id = $1::uuid`, routerID).Scan(&rLat); err != nil ||
		rLat != nil {
		t.Errorf("router lat=%v err=%v", rLat, err)
	}
	// Delete tak ketemu tetap sukses.
	if _, err := s.DeleteInfrastructure(ctx, userID,
		prefix+"-hilang"); err != nil {
		t.Errorf("delete hilang err=%v", err)
	}
}
