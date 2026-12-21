package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 11 wajib PG efemeral nol SKIP. Fixture sintetis;
// snap OSRM diarahkan ke port mati agar manual deterministik.
func TestPetaDevicesWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b11-peta-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	read := NewPetaReadStore(pool, nil)
	s := NewPetaDevicesWriteStore(read)
	s.SetOSRMBaseURL("http://127.0.0.1:1")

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
			`DELETE FROM cable_segment_samples WHERE segment_id IN
			 (SELECT id FROM cable_segments WHERE route_id IN
			  (SELECT id FROM cable_routes WHERE code LIKE $1))`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM cable_segments WHERE route_id IN
			 (SELECT id FROM cable_routes WHERE code LIKE $1)`,
			prefix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM cable_routes WHERE code LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_overrides WHERE entity_id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_customers WHERE customer_number LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM map_devices WHERE name LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1`,
			"%"+suffix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_undo_entries WHERE label LIKE $1`,
			"%"+prefix+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE host LIKE $1`,
			"%"+short+"%")
	})
	undoRow := func(undoID string) (string, []map[string]any) {
		t.Helper()
		var label string
		var changes []byte
		if err := pool.QueryRow(ctx,
			`SELECT label, changes FROM map_undo_entries
			 WHERE id = $1::uuid`, undoID).Scan(&label, &changes); err != nil {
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
	strp := func(v string) *string { return &v }
	intp := func(v int) *int { return &v }

	// Retensi undo >24 jam terhapus mutasi pertama.
	staleID := one(`INSERT INTO map_undo_entries (label, changes, created_at)
		VALUES ($1, '[{"kind":"device","id":"x","before":null}]'::jsonb, $2)
		RETURNING id::text`, prefix+"-stale", now.Add(-25*time.Hour))

	// OLT pusat + server lokal tertaut; centralOlt tak ada 404.
	oltID := one(`INSERT INTO olts
		(name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,'HSGQ','hsgq-telnet','admin','enc','aktif')
		RETURNING id::text`, prefix+"-olt", "10.12."+short+".1")
	out, err := s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-server", Type: "server", Latitude: -2.5,
		Longitude: 101.2, CentralOltID: &oltID}, now)
	if err != nil {
		t.Fatal(err)
	}
	device, _ := out.Get("device")
	serverID := objStr(device.(*Obj), "id")
	if seg, _ := out.Get("segment"); seg != nil {
		t.Errorf("server segment = %v, want nil", seg)
	}
	var staleN int
	if err := pool.QueryRow(ctx, `SELECT count(*)
		FROM map_undo_entries WHERE id = $1::uuid`, staleID).
		Scan(&staleN); err != nil || staleN != 0 {
		t.Errorf("stale undo=%d err=%v", staleN, err)
	}
	_, err = s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-server2", Type: "server", Latitude: -2.5,
		Longitude: 101.2, CentralOltID: strp(prefix + "-olt-hilang")}, now)
	petaErr(err, 404, "NOT_FOUND")

	// Jalur + ODP ber-route: segmen manual, sampel, total, undo 3.
	routeID := one(`INSERT INTO cable_routes
		(code, name, cable_type, fiber_capacity, from_device_id)
		VALUES ($1,$2,'FO',12,$3) RETURNING id::text`,
		prefix+"-PON1", prefix+"-jalur", serverID)
	out, err = s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-odp1", Type: "odp", Latitude: -2.51,
		Longitude: 101.21, RouteID: &routeID}, now)
	if err != nil {
		t.Fatal(err)
	}
	device, _ = out.Get("device")
	odp1 := objStr(device.(*Obj), "id")
	segRaw, _ := out.Get("segment")
	seg := segRaw.(*Obj)
	if objStr(seg, "snapProvider") != "manual" ||
		objStr(seg, "fromDeviceId") != serverID {
		t.Errorf("segment = %+v", seg)
	}
	if samples, _ := seg.Get("samples"); samples == nil {
		t.Errorf("segment samples nil")
	}
	undoID, _ := out.Get("undoId")
	label, changes := undoRow(undoID.(string))
	if label != "Tambah "+prefix+"-odp1" || len(changes) != 3 ||
		changes[0]["kind"] != "device" || changes[1]["kind"] != "route" ||
		changes[2]["kind"] != "segment" {
		t.Errorf("undo create = %q %+v", label, changes)
	}
	var total float64
	if err := pool.QueryRow(ctx, `SELECT total_length_m
		FROM cable_routes WHERE id = $1::uuid`, routeID).
		Scan(&total); err != nil || total <= 0 {
		t.Errorf("route total=%v err=%v", total, err)
	}
	// Route tak ada / fromDevice tak ada 404.
	_, err = s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-odp-x", Type: "odp", Latitude: -2.5,
		Longitude: 101.2,
		RouteID:   strp("650e8400-e29b-41d4-a716-446655440099")}, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-odp-y", Type: "odp", Latitude: -2.5,
		Longitude: 101.2, RouteID: &routeID,
		FromDeviceID: strp(prefix + "-hilang")}, now)
	petaErr(err, 404, "NOT_FOUND")
	// Capacity pecahan 500 generik (bukan PetaError).
	_, err = s.CreatePetaDevice(ctx, CreatePetaDeviceInput{
		Name: prefix + "-server3", Type: "server", Latitude: -2.5,
		Longitude: 101.2, Capacity: 1.5}, now)
	if err == nil {
		t.Errorf("capacity pecahan harus error")
	}
	var pe *PetaError
	if errors.As(err, &pe) {
		t.Errorf("capacity pecahan PetaError %v", pe)
	}

	// Perangkat pusat: ODC capacity 4 + ODP anak.
	centralOdc := prefix + "-odc-pusat-" + suffix
	centralOdp := prefix + "-odp-pusat-" + suffix
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, capacity)
		VALUES ($1,$2,'odc','active',-2.52,101.22,4)`,
		centralOdc, "ODC-PUSAT-"+suffix)
	exec(`INSERT INTO network_infrastructure
		(id, name, type, status, latitude, longitude, parent_id, capacity)
		VALUES ($1,$2,'odp','active',-2.53,101.23,$3,8)`,
		centralOdp, "ODP-PUSAT-"+suffix, centralOdc)

	// Notes lokal kosong -> null; pusat kosong -> string kosong.
	if _, err := s.UpdatePetaDeviceNotes(ctx, odp1, "", now); err != nil {
		t.Fatal(err)
	}
	var notes *string
	if err := pool.QueryRow(ctx, `SELECT notes FROM map_devices
		WHERE id = $1::uuid`, odp1).Scan(&notes); err != nil ||
		notes != nil {
		t.Errorf("notes lokal=%v err=%v", notes, err)
	}
	if _, err := s.UpdatePetaDeviceNotes(ctx, centralOdp, "", now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT notes FROM map_overrides
		WHERE entity_type='device' AND entity_id=$1`, centralOdp).
		Scan(&notes); err != nil || notes == nil || *notes != "" {
		t.Errorf("notes pusat=%v err=%v", notes, err)
	}

	// Type: ODP lokal rasio 16 -> ODC (nama awalan ditukar, rasio
	// sah ODC tetap), lalu ODC -> ODP rasio 16 dikosongkan.
	exec(`UPDATE map_devices SET name=$1, splitter_ratio=16
		WHERE id=$2::uuid`, "ODP "+prefix+"-odp1", odp1)
	if _, err := s.SetPetaDeviceType(ctx, odp1, "odc", now); err != nil {
		t.Fatal(err)
	}
	var devName, devType string
	var ratio *int
	if err := pool.QueryRow(ctx, `SELECT name, type, splitter_ratio
		FROM map_devices WHERE id=$1::uuid`, odp1).
		Scan(&devName, &devType, &ratio); err != nil ||
		!strings.HasPrefix(devName, "ODC ") || devType != "odc" ||
		ratio == nil || *ratio != 16 {
		t.Errorf("type odc name=%q type=%q ratio=%v err=%v",
			devName, devType, ratio, err)
	}
	if _, err := s.SetPetaDeviceType(ctx, odp1, "odp", now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT name, type, splitter_ratio
		FROM map_devices WHERE id=$1::uuid`, odp1).
		Scan(&devName, &devType, &ratio); err != nil ||
		!strings.HasPrefix(devName, "ODP ") || ratio != nil {
		t.Errorf("type odp name=%q ratio=%v err=%v", devName, ratio, err)
	}
	_, err = s.SetPetaDeviceType(ctx, odp1, "odp", now)
	petaErr(err, 422, "CONFLICT")
	_, err = s.SetPetaDeviceType(ctx, serverID, "odp", now)
	petaErr(err, 422, "CONFLICT")

	// Tap/ratio/centralOlt validasi + tulis.
	if _, err := s.SetPetaSplitterTap(ctx, odp1, intp(10), now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetPetaSplitterTap(ctx, odp1, intp(11), now)
	petaErr(err, 422, "CONFLICT")
	if _, err := s.SetPetaSplitterRatio(ctx, odp1, intp(8), now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetPetaSplitterRatio(ctx, odp1, intp(16), now)
	petaErr(err, 422, "CONFLICT")
	if _, err := s.SetPetaCentralOlt(ctx, serverID, nil, now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetPetaCentralOlt(ctx, odp1, &oltID, now)
	petaErr(err, 422, "CONFLICT")
	_, err = s.SetPetaCentralOlt(ctx, serverID,
		strp(prefix+"-olt-hilang"), now)
	petaErr(err, 404, "NOT_FOUND")

	// Port: pasang ODP lokal di ODC pusat via odcId, bentrok,
	// melebihi, lepas.
	if _, err := s.SetPetaDevicePort(ctx, odp1, intp(2),
		&centralOdc, now); err != nil {
		t.Fatal(err)
	}
	var parent *string
	var odcPort *int
	if err := pool.QueryRow(ctx, `SELECT parent_device_id, odc_port
		FROM map_devices WHERE id=$1::uuid`, odp1).
		Scan(&parent, &odcPort); err != nil || parent == nil ||
		*parent != centralOdc || odcPort == nil || *odcPort != 2 {
		t.Errorf("port parent=%v port=%v err=%v", parent, odcPort, err)
	}
	// ODP pusat port 2 bentrok (induk sama).
	_, err = s.SetPetaDevicePort(ctx, centralOdp, intp(2), nil, now)
	petaErr(err, 409, "CONFLICT")
	_, err = s.SetPetaDevicePort(ctx, odp1, intp(99), nil, now)
	petaErr(err, 422, "CONFLICT")
	if _, err := s.SetPetaDevicePort(ctx, odp1, nil, nil, now); err != nil {
		t.Fatal(err)
	}
	// Type ODC pusat -> ODP ditolak selama ada anak berport:
	// pasang lagi lalu coba.
	if _, err := s.SetPetaDevicePort(ctx, odp1, intp(1), nil, now); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetPetaDeviceType(ctx, centralOdc, "odp", now)
	petaErr(err, 409, "CONFLICT")

	// Parent: siklus ditolak, pindah induk reset port.
	_, err = s.UpdatePetaDeviceParent(ctx, centralOdc, &odp1, now)
	petaErr(err, 409, "CONFLICT")
	if _, err := s.UpdatePetaDeviceParent(ctx, odp1, &serverID,
		now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT parent_device_id, odc_port
		FROM map_devices WHERE id=$1::uuid`, odp1).
		Scan(&parent, &odcPort); err != nil || parent == nil ||
		*parent != serverID || odcPort != nil {
		t.Errorf("parent pindah=%v port=%v err=%v", parent, odcPort, err)
	}
	_, err = s.UpdatePetaDeviceParent(ctx, odp1,
		strp(prefix+"-hilang"), now)
	petaErr(err, 404, "NOT_FOUND")

	// Location pusat + hidden: location lolos, parent 404.
	if _, err := s.UpdatePetaDeviceLocation(ctx, centralOdp,
		-2.6, 101.3, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeletePetaDevice(ctx, centralOdp, now); err != nil {
		t.Fatal(err)
	}
	var hidden bool
	if err := pool.QueryRow(ctx, `SELECT hidden FROM map_overrides
		WHERE entity_type='device' AND entity_id=$1`, centralOdp).
		Scan(&hidden); err != nil || !hidden {
		t.Errorf("hidden=%v err=%v", hidden, err)
	}
	if _, err := s.UpdatePetaDeviceLocation(ctx, centralOdp,
		-2.61, 101.31, now); err != nil {
		t.Errorf("location hidden harus lolos: %v", err)
	}
	_, err = s.UpdatePetaDeviceParent(ctx, centralOdp, &centralOdc, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.DeletePetaDevice(ctx, prefix+"-hilang", now)
	petaErr(err, 404, "NOT_FOUND")

	// Delete lokal penjaga: server asal jalur 409; odp1 asal
	// segmen? odp1 tujuan segmen, bukan asal -> boleh, segmen
	// masuk + anak + pelanggan dibersihkan.
	_, err = s.DeletePetaDevice(ctx, serverID, now)
	petaErr(err, 409, "CONFLICT")
	childID := one(`INSERT INTO map_devices
		(name, type, latitude, longitude, parent_device_id, odc_port)
		VALUES ($1,'odp',-2.54,101.24,$2,3) RETURNING id::text`,
		prefix+"-anak", odp1)
	custID := one(`INSERT INTO map_customers
		(name, customer_number, odp_id, odp_port)
		VALUES ($1,$2,$3,2) RETURNING id::text`,
		prefix+"-cust", "B11-"+suffix, odp1)
	undoID2, err := s.DeletePetaDevice(ctx, odp1, now)
	if err != nil {
		t.Fatal(err)
	}
	label, changes = undoRow(undoID2)
	kinds := []string{}
	for _, c := range changes {
		kinds = append(kinds, c["kind"].(string))
	}
	if !strings.HasPrefix(label, "Hapus ") ||
		strings.Join(kinds, ",") != "route,segment,device,device,customer" {
		t.Errorf("undo delete label=%q kinds=%v", label, kinds)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM map_devices
		WHERE id=$1::uuid`, odp1).Scan(&n); err != nil || n != 0 {
		t.Errorf("odp1 sesudah delete=%d err=%v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT parent_device_id, odc_port
		FROM map_devices WHERE id=$1::uuid`, childID).
		Scan(&parent, &odcPort); err != nil || parent != nil ||
		odcPort == nil || *odcPort != 3 {
		t.Errorf("anak parent=%v port=%v err=%v", parent, odcPort, err)
	}
	var custOdp *string
	var custPort *int
	if err := pool.QueryRow(ctx, `SELECT odp_id, odp_port
		FROM map_customers WHERE id=$1::uuid`, custID).
		Scan(&custOdp, &custPort); err != nil || custOdp != nil ||
		custPort == nil || *custPort != 2 {
		t.Errorf("cust odp=%v port=%v err=%v", custOdp, custPort, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cable_segments
		WHERE route_id=$1::uuid`, routeID).Scan(&n); err != nil || n != 0 {
		t.Errorf("segmen sesudah delete=%d err=%v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT total_length_m
		FROM cable_routes WHERE id=$1::uuid`, routeID).
		Scan(&total); err != nil || total != 0 {
		t.Errorf("total sesudah delete=%v err=%v", total, err)
	}
}
