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
// Gerbang Batch 12 wajib PG efemeral nol SKIP. Fixture sintetis.
func TestMapCablesRoutesWriteStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	prefix := "uji-b12-map-" + short
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	s := NewMapCablesRoutesWriteStore(pool)
	strp := func(v string) *string { return &v }

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_device_relations
			 WHERE parent_id LIKE $1 OR child_id LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_cables WHERE name LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`UPDATE network_infrastructure SET route_id = NULL
			 WHERE id LIKE $1`, prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_routes WHERE name LIKE $1`,
			prefix+"%")
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE id LIKE $1`,
			prefix+"%")
	})

	parentID := prefix + "-odc"
	childID := prefix + "-odp"
	child2ID := prefix + "-odp2"
	for _, infra := range []struct{ id, name, typ string }{
		{parentID, prefix + "-odc", "odc"},
		{childID, prefix + "-odp", "odp"},
		{child2ID, prefix + "-odp2", "odp"},
	} {
		exec(`INSERT INTO network_infrastructure
			(id, name, type, latitude, longitude, details)
			VALUES ($1,$2,$3,-2.5,101.2,
			 '{"catatan":"tetap"}'::jsonb)`,
			infra.id, infra.name, infra.typ)
	}

	// Create kabel: source sintetis, target null, polyline
	// string numerik terkoersi, length haversine bulat.
	out, err := s.CreateMapCable(ctx, CreateMapCableInput{
		Name: prefix + "-kabel", SourceID: prefix + "-sintetis",
		TargetID: nil, CableType: "distribution",
		CoreCapacity: 24, Color: "#3b82f6",
		Polyline: []any{[]any{"0", "0"}, []any{0.0, 0.001}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cableID := objStr(out, "id")
	if cableID == "" || objStr(out, "targetType") != "infrastructure" ||
		objStr(out, "status") != "active" {
		t.Errorf("cable = %+v", out)
	}
	if v, _ := out.Get("targetId"); v != nil {
		t.Errorf("targetId = %v, want nil", v)
	}
	if v, _ := out.Get("lengthMeters"); v != 111.0 {
		t.Errorf("lengthMeters = %v, want 111", v)
	}
	if got := strings.Join(out.Keys(), ","); got !=
		"id,name,sourceId,targetId,targetType,cableType,"+
			"coreCapacity,color,lengthMeters,polyline,status,"+
			"details,createdAt,updatedAt" {
		t.Errorf("urutan kunci cable = %s", got)
	}
	// Polyline sampah / coreCapacity float = error (500 handler).
	// Patch gerbang korpus: haversine NaN -> length_meters NULL,
	// sukses persis legacy, bukan error.
	sampahOut, err := s.CreateMapCable(ctx, CreateMapCableInput{
		Name: prefix + "-sampah", SourceID: "x",
		CableType: "distribution", CoreCapacity: 12,
		Color:    "#3b82f6",
		Polyline: []any{[]any{"abc", 0.0}, []any{0.0, 1.0}},
	})
	if err != nil {
		t.Errorf("polyline sampah NaN harus sukses NULL: %v", err)
	} else if v, _ := sampahOut.Get("lengthMeters"); v != nil {
		t.Errorf("lengthMeters sampah = %v, want nil", v)
	}
	if _, err := s.CreateMapCable(ctx, CreateMapCableInput{
		Name: prefix + "-float", SourceID: "x",
		CableType: "distribution", CoreCapacity: 12.5,
		Color:    "#3b82f6",
		Polyline: []any{[]any{0.0, 0.0}, []any{0.0, 0.001}},
	}); err == nil {
		t.Errorf("coreCapacity float harus error")
	}

	// Warna: ada berubah, tidak ada no-op sukses.
	if err := s.UpdateMapCableColor(ctx, cableID, "#f59e0b",
		now); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM network_cables
		WHERE id = $1 AND color = '#f59e0b'`, cableID); n != 1 {
		t.Errorf("warna tersimpan n=%d", n)
	}
	if err := s.UpdateMapCableColor(ctx, prefix+"-hilang",
		"#f59e0b", now); err != nil {
		t.Errorf("warna 0 baris harus sukses: %v", err)
	}

	// Waypoints target ada: details lain utuh + cableWaypoints.
	total, err := s.SaveMapCableWaypoints(ctx, cableID,
		strp(childID), [][]float64{{0, 0}, {0, 0.001}}, now)
	if err != nil || total != 111 {
		t.Errorf("waypoints total=%v err=%v", total, err)
	}
	var catatan string
	var wpN int
	if err := pool.QueryRow(ctx, `SELECT details->>'catatan',
		jsonb_array_length(details->'cableWaypoints')
		FROM network_infrastructure WHERE id = $1`, childID).
		Scan(&catatan, &wpN); err != nil || catatan != "tetap" ||
		wpN != 2 {
		t.Errorf("details catatan=%q wp=%d err=%v", catatan, wpN, err)
	}
	// Waypoints kosong tersimpan [].
	if _, err := s.SaveMapCableWaypoints(ctx, cableID,
		strp(childID), [][]float64{}, now); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM network_infrastructure
		WHERE id = $1 AND details->'cableWaypoints' = '[]'::jsonb`,
		childID); n != 1 {
		t.Errorf("waypoints kosong n=%d", n)
	}
	// Tanpa target / cable-drop- / target absen: sukses no-op.
	for _, tc := range []struct {
		cable  string
		target *string
	}{
		{cableID, nil},
		{"cable-drop-" + childID, strp(child2ID)},
		{cableID, strp(prefix + "-hilang")},
	} {
		if _, err := s.SaveMapCableWaypoints(ctx, tc.cable,
			tc.target, [][]float64{{0, 0}, {0, 0.001}},
			now); err != nil {
			t.Errorf("waypoints no-op %s: %v", tc.cable, err)
		}
	}
	if n := count(`SELECT count(*) FROM network_infrastructure
		WHERE id = $1 AND details ? 'cableWaypoints'`,
		child2ID); n != 0 {
		t.Errorf("cable-drop- tidak boleh persisten n=%d", n)
	}

	// Create route map: ponPort/description "" vs null.
	empty := ""
	out, err = s.CreateMapRoute(ctx, CreateMapRouteInput{
		Name: prefix + "-jalur", OltID: strp(prefix + "-olt"),
		PonPort: &empty, Description: &empty})
	if err != nil {
		t.Fatal(err)
	}
	routeID := objStr(out, "id")
	if v, _ := out.Get("ponPort"); v != "" {
		t.Errorf("ponPort = %v, want string kosong", v)
	}
	if v, _ := out.Get("odcId"); v != nil {
		t.Errorf("odcId = %v, want nil", v)
	}
	if got := strings.Join(out.Keys(), ","); got !=
		"id,name,oltId,odcId,ponPort,status,description,"+
			"createdAt,updatedAt" {
		t.Errorf("urutan kunci route = %s", got)
	}

	// Connect sukses + duplikat menumpuk + route_id terisi.
	for i := 0; i < 2; i++ {
		if err := s.ConnectMapOdp(ctx, childID, parentID,
			routeID, now); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(`SELECT count(*) FROM network_device_relations
		WHERE parent_id = $1 AND child_id = $2
		 AND relation_type = 'hierarchy' AND status = 'active'`,
		parentID, childID); n != 2 {
		t.Errorf("relasi duplikat n=%d, want 2", n)
	}
	if n := count(`SELECT count(*) FROM network_infrastructure
		WHERE id = $1 AND route_id = $2`, childID, routeID); n != 1 {
		t.Errorf("route_id child n=%d", n)
	}
	// Self error polos, loop sentinel, FK absen error.
	if err := s.ConnectMapOdp(ctx, childID, childID, routeID,
		now); err == nil || errors.Is(err, ErrMapConnectLoop) {
		t.Errorf("self err = %v", err)
	}
	if err := s.ConnectMapOdp(ctx, parentID, childID, routeID,
		now); !errors.Is(err, ErrMapConnectLoop) {
		t.Errorf("loop err = %v", err)
	}
	if err := s.ConnectMapOdp(ctx, prefix+"-hilang", parentID,
		routeID, now); err == nil {
		t.Errorf("FK child absen harus error")
	}
	// RouteId absen: insert relasi commit, update FK gagal
	// (tanpa transaksi persis legacy).
	if err := s.ConnectMapOdp(ctx, child2ID, parentID,
		prefix+"-route-hilang", now); err == nil {
		t.Errorf("route_id FK absen harus error")
	}
	if n := count(`SELECT count(*) FROM network_device_relations
		WHERE parent_id = $1 AND child_id = $2`,
		parentID, child2ID); n != 1 {
		t.Errorf("relasi parsial commit n=%d, want 1", n)
	}

	// Delete: ada hilang, tidak ada no-op sukses.
	if err := s.DeleteMapCable(ctx, cableID); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM network_cables
		WHERE id = $1`, cableID); n != 0 {
		t.Errorf("kabel belum terhapus n=%d", n)
	}
	if err := s.DeleteMapCable(ctx, prefix+"-hilang"); err != nil {
		t.Errorf("delete 0 baris harus sukses: %v", err)
	}
}
