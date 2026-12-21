package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 10 wajib PG efemeral nol SKIP. Fixture sintetis;
// undo jsonb camelCase customer/override persis Q6.
func TestPetaLocationWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b10-peta-" + short
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	read := NewPetaReadStore(pool, nil)
	s := NewPetaLocationWriteStore(read)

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
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_overrides WHERE entity_id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_customers WHERE customer_number LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_devices WHERE name LIKE $1`, prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_undo_entries WHERE label LIKE $1`,
			"%"+prefix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host LIKE $1`,
			"%"+short+"%")
	})
	undoRow := func(undoID string) (string, []map[string]any) {
		t.Helper()
		var label string
		var changes []byte
		if err := pool.QueryRow(ctx,
			`SELECT label, changes FROM map_undo_entries WHERE id = $1::uuid`,
			undoID).Scan(&label, &changes); err != nil {
			t.Fatalf("baca undo: %v", err)
		}
		var parsed []map[string]any
		if err := json.Unmarshal(changes, &parsed); err != nil {
			t.Fatalf("parse changes: %v", err)
		}
		return label, parsed
	}
	petaErr := func(err error, status int, code string) {
		t.Helper()
		var pe *PetaError
		if !errors.As(err, &pe) || pe.Status != status || pe.Code != code {
			t.Errorf("err = %v, want PetaError %d %s", err, status, code)
		}
	}

	// Retensi: entri lama >24 jam terhapus mutasi pertama.
	staleID := one(`INSERT INTO map_undo_entries (label, changes, created_at)
		VALUES ($1, '[{"kind":"device","id":"x","before":null}]'::jsonb, $2)
		RETURNING id::text`, prefix+"-stale", now.Add(-25*time.Hour))

	// Perangkat lokal ODP splitter 8 + pelanggan lokal port 2.
	localOdp := one(`INSERT INTO map_devices
		(name, type, latitude, longitude, capacity, splitter_ratio)
		VALUES ($1,'odp',-2.5,101.2,0,8) RETURNING id::text`,
		prefix+"-odp-lokal")
	localOdp2 := one(`INSERT INTO map_devices
		(name, type, latitude, longitude, capacity, splitter_ratio)
		VALUES ($1,'odp',-2.51,101.21,0,8) RETURNING id::text`,
		prefix+"-odp-lokal2")
	localCust := one(`INSERT INTO map_customers
		(name, customer_number, latitude, longitude, odp_id, odp_port)
		VALUES ($1,$2,-2.52,101.22,$3,2) RETURNING id::text`,
		prefix+"-lokal", "B10-"+suffix, localOdp)

	// Geser lokal tanpa odpId: undo customer before lat lama.
	undoID, err := s.UpdatePetaCustomerLocation(ctx, localCust,
		-2.6, 101.3, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	label, changes := undoRow(undoID)
	if label != "Geser titik pelanggan" || len(changes) != 1 ||
		changes[0]["kind"] != "customer" || changes[0]["id"] != localCust {
		t.Errorf("undo geser = %q %+v", label, changes)
	}
	if before, _ := changes[0]["before"].(map[string]any); before == nil ||
		before["latitude"] != -2.52 || before["customerNumber"] != "B10-"+suffix ||
		before["odpPort"] != float64(2) {
		t.Errorf("before customer = %+v", changes[0]["before"])
	}
	var staleN int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM map_undo_entries WHERE id = $1::uuid`,
		staleID).Scan(&staleN); err != nil {
		t.Fatal(err)
	}
	if staleN != 0 {
		t.Errorf("retensi stale masih ada")
	}
	// Pindah ODP lokal: port reset null, label hubungkan.
	undoID, err = s.UpdatePetaCustomerLocation(ctx, localCust,
		-2.6, 101.3, &localOdp2, now)
	if err != nil {
		t.Fatal(err)
	}
	label, _ = undoRow(undoID)
	var odpID *string
	var odpPort *int
	if err := pool.QueryRow(ctx,
		`SELECT odp_id, odp_port FROM map_customers WHERE id = $1::uuid`,
		localCust).Scan(&odpID, &odpPort); err != nil {
		t.Fatal(err)
	}
	if label != "Hubungkan pelanggan ke ODP" || odpID == nil ||
		*odpID != localOdp2 || odpPort != nil {
		t.Errorf("pindah lokal label=%q odp=%v port=%v", label, odpID, odpPort)
	}
	// odpId absen 404 device; tipe pole 422 conflict.
	absent := "absen-" + suffix
	_, err = s.UpdatePetaCustomerLocation(ctx, localCust, -2.6, 101.3,
		&absent, now)
	petaErr(err, 404, "NOT_FOUND")
	pole := one(`INSERT INTO map_devices
		(name, type, latitude, longitude, capacity)
		VALUES ($1,'pole',-2.5,101.2,0) RETURNING id::text`,
		prefix+"-tiang")
	_, err = s.UpdatePetaCustomerLocation(ctx, localCust, -2.6, 101.3,
		&pole, now)
	petaErr(err, 422, "CONFLICT")

	// Port lokal: splitter 8, port 8 lolos label pasang, 9 lewat.
	port8 := 8
	undoID, err = s.SetPetaCustomerPort(ctx, localCust, &port8, now)
	if err != nil {
		t.Fatal(err)
	}
	label, _ = undoRow(undoID)
	if label != "Pasang "+prefix+"-lokal di port 8 "+prefix+"-odp-lokal2" {
		t.Errorf("label port lokal = %q", label)
	}
	port9 := 9
	_, err = s.SetPetaCustomerPort(ctx, localCust, &port9, now)
	petaErr(err, 422, "CONFLICT")
	// Lepas port null.
	undoID, err = s.SetPetaCustomerPort(ctx, localCust, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	label, _ = undoRow(undoID)
	if label != "Lepas port "+prefix+"-lokal" {
		t.Errorf("label lepas = %q", label)
	}

	// Pusat: router + pelanggan odp_name cocok infra ODP cap 4,
	// ODC cap 16, pelanggan kedua se-ODP, pelanggan tanpa ODP.
	routerID := one(`INSERT INTO routers
		(name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'admin','enc','aktif',-2.5,101.2)
		RETURNING id::text`,
		"Router B10 "+suffix, "10.7."+short[:2]+"."+short[2:4])
	centralOdpName := "ODP-B10-" + short
	centralOdp := "odp-b10-" + suffix
	centralOdc := "odc-b10-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, capacity)
		VALUES ($1,$2,'odp','active',-2.5,101.2,4),
		       ($3,$4,'odc','active',-2.51,101.21,16)`,
		centralOdp, centralOdpName, centralOdc, "ODC-B10-"+short)
	centralCust := one(`INSERT INTO customers
		(name, pppoe_username, router_id, latitude, longitude,
		 odp_name, billing_status)
		VALUES ($1,$2,$3::uuid,-2.52,101.22,$4,'lunas')
		RETURNING id::text`,
		prefix+"-pusat", "b10pusat."+suffix+"@uji", routerID, centralOdpName)
	centralCust2 := one(`INSERT INTO customers
		(name, pppoe_username, router_id, latitude, longitude,
		 odp_name, billing_status)
		VALUES ($1,$2,$3::uuid,-2.53,101.23,$4,'lunas')
		RETURNING id::text`,
		prefix+"-pusat2", "b10pusat2."+suffix+"@uji", routerID, centralOdpName)
	noOdpCust := one(`INSERT INTO customers
		(name, pppoe_username, router_id, latitude, longitude, billing_status)
		VALUES ($1,$2,$3::uuid,-2.54,101.24,'lunas')
		RETURNING id::text`,
		prefix+"-tanpaodp", "b10tanpa."+suffix+"@uji", routerID)

	// Geser pusat tanpa odpId: override baru before null.
	undoID, err = s.UpdatePetaCustomerLocation(ctx, centralCust,
		-2.61, 101.31, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	_, changes = undoRow(undoID)
	if len(changes) != 1 || changes[0]["kind"] != "override" ||
		changes[0]["id"] != "customer:"+centralCust ||
		changes[0]["before"] != nil {
		t.Errorf("undo override baru = %+v", changes)
	}
	// Port pusat cap ODP 4: port 4 lolos, saudara bentrok 409,
	// port 5 lewat 422, tanpa ODP 422.
	port4 := 4
	if _, err = s.SetPetaCustomerPort(ctx, centralCust, &port4, now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetPetaCustomerPort(ctx, centralCust2, &port4, now)
	petaErr(err, 409, "CONFLICT")
	port5 := 5
	_, err = s.SetPetaCustomerPort(ctx, centralCust2, &port5, now)
	petaErr(err, 422, "CONFLICT")
	port1 := 1
	_, err = s.SetPetaCustomerPort(ctx, noOdpCust, &port1, now)
	petaErr(err, 422, "CONFLICT")
	// Hubungkan ke ODP yang sama: port 4 utuh (tidak pindah).
	// Gabungan odpId pusat dari odp_name; override parent belum ada.
	undoID, err = s.UpdatePetaCustomerLocation(ctx, centralCust,
		-2.62, 101.32, &centralOdp, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_device_id, odp_port FROM map_overrides
		 WHERE entity_type='customer' AND entity_id=$1`,
		centralCust).Scan(&odpID, &odpPort); err != nil {
		t.Fatal(err)
	}
	if odpID == nil || *odpID != centralOdp || odpPort == nil ||
		*odpPort != 4 {
		t.Errorf("sama ODP parent=%v port=%v, want port 4 utuh", odpID, odpPort)
	}
	// Pindah ke ODC: port reset, before override camelCase.
	undoID, err = s.UpdatePetaCustomerLocation(ctx, centralCust,
		-2.63, 101.33, &centralOdc, now)
	if err != nil {
		t.Fatal(err)
	}
	_, changes = undoRow(undoID)
	if before, _ := changes[0]["before"].(map[string]any); before == nil ||
		before["entityType"] != "customer" ||
		before["parentDeviceId"] != centralOdp ||
		before["odpPort"] != float64(4) {
		t.Errorf("before override = %+v", changes[0]["before"])
	}
	if err := pool.QueryRow(ctx,
		`SELECT parent_device_id, odp_port FROM map_overrides
		 WHERE entity_type='customer' AND entity_id=$1`,
		centralCust).Scan(&odpID, &odpPort); err != nil {
		t.Fatal(err)
	}
	if odpID == nil || *odpID != centralOdc || odpPort != nil {
		t.Errorf("pindah ODC parent=%v port=%v, want port null", odpID, odpPort)
	}
	// Pusat absen location 404 customer; port absen 404.
	_, err = s.UpdatePetaCustomerLocation(ctx, "absen-"+suffix,
		-2.6, 101.3, nil, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.SetPetaCustomerPort(ctx, "absen-"+suffix, &port1, now)
	petaErr(err, 404, "NOT_FOUND")
	// Tersembunyi override: port 404 gabungan, location tanpa
	// odpId tetap lolos assertCentral + hidden utuh.
	exec(`UPDATE map_overrides SET hidden = true
		WHERE entity_type='customer' AND entity_id=$1`, centralCust)
	_, err = s.SetPetaCustomerPort(ctx, centralCust, &port1, now)
	petaErr(err, 404, "NOT_FOUND")
	if _, err = s.UpdatePetaCustomerLocation(ctx, centralCust,
		-2.64, 101.34, nil, now); err != nil {
		t.Errorf("location tersembunyi err = %v, want lolos", err)
	}
	var hidden bool
	if err := pool.QueryRow(ctx,
		`SELECT hidden FROM map_overrides
		 WHERE entity_type='customer' AND entity_id=$1`,
		centralCust).Scan(&hidden); err != nil {
		t.Fatal(err)
	}
	if !hidden {
		t.Error("hidden override berubah")
	}
}
