package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 12 wajib PG efemeral nol SKIP. Fixture sintetis;
// snap OSRM port mati agar manual deterministik.
func TestPetaRoutesWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b12-peta-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	read := NewPetaReadStore(pool, nil)
	devices := NewPetaDevicesWriteStore(read)
	s := NewPetaRoutesWriteStore(read, devices)
	s.SetOSRMBaseURL("http://127.0.0.1:1")
	strp := func(v string) *string { return &v }
	floatp := func(v float64) *float64 { return &v }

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
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	petaErr := func(err error, status int, code string) {
		t.Helper()
		var pe *PetaError
		if !errors.As(err, &pe) || pe.Status != status ||
			pe.Code != code {
			t.Errorf("err = %v, want PetaError %d %s", err,
				status, code)
		}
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
		_, _ = pool.Exec(ctx,
			`DELETE FROM cable_routes WHERE code LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_overrides WHERE entity_id LIKE $1`,
			"%"+prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_customers WHERE customer_number LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_devices WHERE name LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_layers WHERE name LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM map_undo_entries WHERE label LIKE $1`,
			"%"+prefix+"%")
	})

	serverID := one(`INSERT INTO map_devices
		(name, type, latitude, longitude, capacity)
		VALUES ($1,'server',-2.5,101.2,4) RETURNING id::text`,
		prefix+"-server")
	odpID := one(`INSERT INTO map_devices
		(name, type, latitude, longitude)
		VALUES ($1,'odp',-2.501,101.201) RETURNING id::text`,
		"ODP 1 "+prefix+"-jalur PON 1")
	customerID := one(`INSERT INTO map_customers
		(name, customer_number, latitude, longitude)
		VALUES ($1,$2,-2.502,101.202) RETURNING id::text`,
		prefix+"-pelanggan", prefix+"-cust")

	// Create route: code/name trim, undo label, urutan kunci.
	out, err := s.CreatePetaRoute(ctx, CreatePetaRouteInput{
		Code: " " + prefix + "-PON1 ", Name: " " + prefix + "-jalur ",
		CableType: "drop", FiberCapacity: 12,
		FromDeviceID: serverID, ToDeviceID: strp(odpID),
		Color: strp("#3b82f6")}, now)
	if err != nil {
		t.Fatal(err)
	}
	routeID := objStr(out, "id")
	createUndoID := objStr(out, "undoId")
	if objStr(out, "code") != prefix+"-PON1" ||
		objStr(out, "name") != prefix+"-jalur" || routeID == "" ||
		createUndoID == "" {
		t.Errorf("route = %+v", out)
	}
	if got := strings.Join(out.Keys(), ","); got !=
		"undoId,id,code,name,cableType,fiberCapacity,"+
			"fromDeviceId,toDeviceId,samplingIntervalM,"+
			"totalLengthM,createdAt,color" {
		t.Errorf("urutan kunci route = %s", got)
	}
	// Device absen 404, code duplikat 409, code spasi error polos.
	_, err = s.CreatePetaRoute(ctx, CreatePetaRouteInput{
		Code: prefix + "-lain", Name: "x", CableType: "drop",
		FiberCapacity: 12, FromDeviceID: prefix + "-hilang"}, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.CreatePetaRoute(ctx, CreatePetaRouteInput{
		Code: prefix + "-PON1", Name: "x", CableType: "drop",
		FiberCapacity: 12, FromDeviceID: serverID}, now)
	petaErr(err, 409, "CONFLICT")
	if err != nil && !strings.Contains(err.Error(),
		"sudah digunakan") {
		t.Errorf("409 pesan = %v", err)
	}
	if _, err = s.CreatePetaRoute(ctx, CreatePetaRouteInput{
		Code: "   ", Name: "x", CableType: "drop",
		FiberCapacity: 12, FromDeviceID: serverID}, now); err == nil {
		t.Errorf("code spasi harus error")
	} else {
		var pe *PetaError
		if errors.As(err, &pe) {
			t.Errorf("code spasi harus error polos 500, dapat %v", pe)
		}
	}

	// Snap manual tanpa DB/undo.
	snap, err := s.PreviewPetaSegment(ctx,
		[][]float64{{-2.5, 101.2}, {-2.501, 101.201}})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := snap.Get("snapped"); v != false ||
		objStr(snap, "snapProvider") != "manual" ||
		!strings.Contains(objStr(snap, "reason"), "radius 30 m") {
		t.Errorf("snap = %+v", snap)
	}

	// Create segment manual: sequence, samples, total, undo.
	segOut, err := s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID: routeID, FromDeviceID: serverID,
		ToDeviceID: strp(odpID),
		Geometry:   [][]float64{{-2.5, 101.2}, {-2.501, 101.201}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	segRaw, _ := segOut.Get("segment")
	seg := segRaw.(*Obj)
	segmentID := objStr(seg, "id")
	segUndoID := objStr(segOut, "undoId")
	if segmentID == "" || objStr(seg, "snapProvider") != "manual" {
		t.Errorf("segment = %+v", seg)
	}
	if v, _ := seg.Get("sequence"); fmt.Sprint(v) != "1" {
		t.Errorf("sequence = %v", v)
	}
	if n := count(`SELECT count(*) FROM cable_segment_samples
		WHERE segment_id = $1::uuid`, segmentID); n < 2 {
		t.Errorf("samples n=%d", n)
	}
	var routeTotal float64
	if err := pool.QueryRow(ctx, `SELECT total_length_m
		FROM cable_routes WHERE id = $1::uuid`, routeID).
		Scan(&routeTotal); err != nil || routeTotal <= 0 {
		t.Errorf("total route=%v err=%v", routeTotal, err)
	}
	// Segmen kedua dari server = 409; device/customer absen 404;
	// route absen 404; route non-UUID error cast.
	_, err = s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID: routeID, FromDeviceID: serverID,
		Geometry: [][]float64{{-2.5, 101.2}, {-2.502, 101.202}},
	}, now)
	petaErr(err, 409, "CONFLICT")
	_, err = s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID: routeID, FromDeviceID: prefix + "-hilang",
		Geometry: [][]float64{{-2.5, 101.2}, {-2.501, 101.201}},
	}, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID: routeID, FromDeviceID: odpID,
		CustomerID: strp(prefix + "-cust-hilang"),
		Geometry:   [][]float64{{-2.501, 101.201}, {-2.502, 101.202}},
	}, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID:      "650e8400-e29b-41d4-a716-446655440099",
		FromDeviceID: serverID,
		Geometry:     [][]float64{{-2.5, 101.2}, {-2.501, 101.201}},
	}, now)
	petaErr(err, 404, "NOT_FOUND")
	if _, err = s.CreatePetaSegment(ctx, CreatePetaSegmentInput{
		RouteID: "bukan-uuid", FromDeviceID: serverID,
		Geometry: [][]float64{{-2.5, 101.2}, {-2.501, 101.201}},
	}, now); err == nil {
		t.Errorf("route non-UUID harus error cast")
	}
	// Segmen ke pelanggan tersimpan customer_id.
	custSegOut, err := s.CreatePetaSegment(ctx,
		CreatePetaSegmentInput{
			RouteID: routeID, FromDeviceID: odpID,
			CustomerID: strp(customerID),
			Geometry: [][]float64{{-2.501, 101.201},
				{-2.502, 101.202}},
		}, now)
	if err != nil {
		t.Fatal(err)
	}
	custSegRaw, _ := custSegOut.Get("segment")
	custSeg := custSegRaw.(*Obj)
	if objStr(custSeg, "customerId") != customerID {
		t.Errorf("customer segment = %+v", custSeg)
	}
	custSegUndoID := objStr(custSegOut, "undoId")

	// Patch {} tetap undo; route non-UUID/absen 404.
	noopUndoID, err := s.UpdatePetaRoute(ctx, routeID,
		UpdatePetaRouteInput{}, now.Add(time.Minute))
	if err != nil || noopUndoID == "" {
		t.Errorf("patch noop undo=%q err=%v", noopUndoID, err)
	}
	_, err = s.UpdatePetaRoute(ctx, "bukan-uuid",
		UpdatePetaRouteInput{}, now)
	petaErr(err, 404, "NOT_FOUND")
	_, err = s.UpdatePetaRoute(ctx,
		"650e8400-e29b-41d4-a716-446655440099",
		UpdatePetaRouteInput{}, now)
	petaErr(err, 404, "NOT_FOUND")
	// PON di luar port (capacity 4) 422; PON berubah rename
	// rantai ODP; kode ikut PON baru.
	_, err = s.UpdatePetaRoute(ctx, routeID,
		UpdatePetaRouteInput{Pon: floatp(9)}, now)
	petaErr(err, 422, "CONFLICT")
	patchUndoID, err := s.UpdatePetaRoute(ctx, routeID,
		UpdatePetaRouteInput{Pon: floatp(2)}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM cable_routes
		WHERE id = $1::uuid AND code = $2`, routeID,
		prefix+"-PON2"); n != 1 {
		t.Errorf("kode PON2 n=%d", n)
	}
	if n := count(`SELECT count(*) FROM map_devices
		WHERE id = $1::uuid AND name = $2`, odpID,
		"ODP 1 "+prefix+"-jalur PON 2"); n != 1 {
		t.Errorf("rename rantai n=%d", n)
	}
	// Route lain PON2 dari OLT sama: patch route pertama ke
	// PON sama-lama tanpa cek; route kedua PON2 bentrok bila
	// dipindah... buat route kedua PON3 lalu pindah ke PON2 409.
	out2, err := s.CreatePetaRoute(ctx, CreatePetaRouteInput{
		Code: prefix + "-PON3", Name: prefix + "-jalur3",
		CableType: "drop", FiberCapacity: 12,
		FromDeviceID: serverID}, now)
	if err != nil {
		t.Fatal(err)
	}
	route2ID := objStr(out2, "id")
	_, err = s.UpdatePetaRoute(ctx, route2ID,
		UpdatePetaRouteInput{Pon: floatp(2)}, now)
	petaErr(err, 409, "CONFLICT")

	// Update segment: geometri/samples/total berubah + undo.
	updOut, err := s.UpdatePetaSegment(ctx, routeID, segmentID,
		[][]float64{{-2.5, 101.2}, {-2.503, 101.203}}, now)
	if err != nil {
		t.Fatal(err)
	}
	updUndoID := objStr(updOut, "undoId")
	if updUndoID == "" {
		t.Errorf("update segment tanpa undoId")
	}
	// Segment salah route 404 rollback; id non-UUID error cast.
	_, err = s.UpdatePetaSegment(ctx, route2ID, segmentID,
		[][]float64{{-2.5, 101.2}, {-2.501, 101.201}}, now)
	petaErr(err, 404, "NOT_FOUND")
	if _, err = s.UpdatePetaSegment(ctx, routeID, "bukan-uuid",
		[][]float64{{-2.5, 101.2}, {-2.501, 101.201}},
		now); err == nil {
		t.Errorf("segment non-UUID harus error cast")
	}

	// Undo rapikan segmen: geometri awal pulih.
	label, err := s.ApplyPetaUndo(ctx, updUndoID)
	if err != nil || label != "Rapikan segmen kabel" {
		t.Errorf("undo update label=%q err=%v", label, err)
	}
	// Undo patch route: kode + nama device pulih.
	label, err = s.ApplyPetaUndo(ctx, patchUndoID)
	if err != nil || !strings.Contains(label, "Ubah jalur") {
		t.Errorf("undo patch label=%q err=%v", label, err)
	}
	if n := count(`SELECT count(*) FROM cable_routes
		WHERE id = $1::uuid AND code = $2`, routeID,
		prefix+"-PON1"); n != 1 {
		t.Errorf("undo kode PON1 n=%d", n)
	}
	if n := count(`SELECT count(*) FROM map_devices
		WHERE id = $1::uuid AND name = $2`, odpID,
		"ODP 1 "+prefix+"-jalur PON 1"); n != 1 {
		t.Errorf("undo rename n=%d", n)
	}
	// Undo segmen pelanggan + segmen pertama: segment hilang,
	// total route kembali 0.
	if _, err = s.ApplyPetaUndo(ctx, custSegUndoID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyPetaUndo(ctx, segUndoID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM cable_segments
		WHERE route_id = $1::uuid`, routeID); n != 0 {
		t.Errorf("undo segment sisa n=%d", n)
	}
	if err := pool.QueryRow(ctx, `SELECT total_length_m
		FROM cable_routes WHERE id = $1::uuid`, routeID).
		Scan(&routeTotal); err != nil || routeTotal != 0 {
		t.Errorf("undo total=%v err=%v", routeTotal, err)
	}
	// Undo create route menghapus route; entri absen 404.
	if _, err = s.ApplyPetaUndo(ctx, createUndoID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM cable_routes
		WHERE id = $1::uuid`, routeID); n != 0 {
		t.Errorf("undo create route sisa n=%d", n)
	}
	_, err = s.ApplyPetaUndo(ctx,
		"650e8400-e29b-41d4-a716-446655440098")
	petaErr(err, 404, "NOT_FOUND")
	_ = noopUndoID

	// Entri legacy kind lain: device/customer/layer/override
	// before null dihapus; before ada di-upsert.
	layerID := one(`INSERT INTO map_layers (name)
		VALUES ($1) RETURNING id::text`, prefix+"-layer")
	exec(`INSERT INTO map_overrides (entity_type, entity_id, notes)
		VALUES ('device',$1,'catatan')`, prefix+"-entity")
	legacyChanges := fmt.Sprintf(`[
	 {"kind":"layer","id":%q,"before":null},
	 {"kind":"override","id":%q,"before":null},
	 {"kind":"device","id":%q,"before":null}]`,
		layerID, "device:"+prefix+"-entity", odpID)
	legacyUndoID := one(`INSERT INTO map_undo_entries
		(label, changes) VALUES ($1,$2::jsonb) RETURNING id::text`,
		prefix+"-legacy", legacyChanges)
	if _, err = s.ApplyPetaUndo(ctx, legacyUndoID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM map_layers
		WHERE id = $1::uuid`, layerID); n != 0 {
		t.Errorf("undo layer sisa n=%d", n)
	}
	if n := count(`SELECT count(*) FROM map_overrides
		WHERE entity_id = $1`, prefix+"-entity"); n != 0 {
		t.Errorf("undo override sisa n=%d", n)
	}
	if n := count(`SELECT count(*) FROM map_devices
		WHERE id = $1::uuid`, odpID); n != 0 {
		t.Errorf("undo device sisa n=%d", n)
	}
	// Before ada: device dipulihkan dari snapshot camelCase.
	restoreChanges := fmt.Sprintf(`[{"kind":"device","id":%q,
	 "before":{"id":%q,"name":%q,"type":"odp","latitude":-2.501,
	 "longitude":101.201,"capacity":0,"status":"normal",
	 "parentDeviceId":null,"notes":null,"splitterRatio":null,
	 "splitterTap":null,"odcPort":null,"centralOltId":null,
	 "createdAt":"2026-12-20T03:00:00.000Z",
	 "updatedAt":"2026-12-20T03:00:00.000Z","kunciAsing":1}}]`,
		odpID, odpID, prefix+"-odp-pulih")
	restoreUndoID := one(`INSERT INTO map_undo_entries
		(label, changes) VALUES ($1,$2::jsonb) RETURNING id::text`,
		prefix+"-restore", restoreChanges)
	if _, err = s.ApplyPetaUndo(ctx, restoreUndoID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM map_devices
		WHERE id = $1::uuid AND name = $2`, odpID,
		prefix+"-odp-pulih"); n != 1 {
		t.Errorf("restore device n=%d", n)
	}
	// Entri >24 jam belum ter-purge tetap bisa di-undo.
	oldUndoID := one(`INSERT INTO map_undo_entries
		(label, changes, created_at)
		VALUES ($1,'[{"kind":"layer","id":"650e8400-e29b-41d4-a716-446655440097","before":null}]'::jsonb,$2)
		RETURNING id::text`, prefix+"-tua", now.Add(-72*time.Hour))
	if _, err = s.ApplyPetaUndo(ctx, oldUndoID); err != nil {
		t.Errorf("undo tua harus bisa: %v", err)
	}
	// Kind asing: error, rollback, entri tetap ada.
	badUndoID := one(`INSERT INTO map_undo_entries
		(label, changes)
		VALUES ($1,'[{"kind":"asing","id":"x","before":null}]'::jsonb)
		RETURNING id::text`, prefix+"-buruk")
	if _, err = s.ApplyPetaUndo(ctx, badUndoID); err == nil {
		t.Errorf("kind asing harus error")
	}
	if n := count(`SELECT count(*) FROM map_undo_entries
		WHERE id = $1::uuid`, badUndoID); n != 1 {
		t.Errorf("entri buruk harus tetap ada n=%d", n)
	}
}
