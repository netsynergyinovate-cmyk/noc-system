package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
// Gerbang Batch 8 wajib menjalankannya PG efemeral nol SKIP.
// Semua nilai fixture sintetis (bukan PII asli); canary cek bocor
// secret/PII ke respons yang tidak semestinya.

type fakeRouterReader struct {
	queues []byte
	ifaces []byte
	err    error
}

func (f *fakeRouterReader) Read(_ context.Context, _, restPath string, _ url.Values) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	if strings.Contains(restPath, "interface") {
		return f.ifaces, nil
	}
	return f.queues, nil
}

func objJSON(t *testing.T, o *Obj) string {
	t.Helper()
	if o == nil {
		return "null"
	}
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatalf("marshal Obj: %v", err)
	}
	return string(b)
}

func TestMapPetaReadStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture %q: %v", query, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("fixture one %q: %v", query, err)
		}
		return id
	}
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM vlan_traffic_samples WHERE vlan_name LIKE 'vlan110%'`,
			`DELETE FROM alerts WHERE title LIKE $1`,
			`DELETE FROM runsnet_payments WHERE payment_code LIKE $1`,
			`DELETE FROM runsnet_invoices WHERE invoice_code LIKE $1`,
			`DELETE FROM runsnet_customers WHERE cust_id LIKE $1`,
			`DELETE FROM map_overrides WHERE entity_id LIKE $1`,
			`DELETE FROM cable_segment_samples WHERE segment_id IN
			   (SELECT id FROM cable_segments WHERE route_id IN
			     (SELECT id FROM cable_routes WHERE code LIKE $1))`,
			`DELETE FROM cable_segments WHERE route_id IN
			   (SELECT id FROM cable_routes WHERE code LIKE $1)`,
			`DELETE FROM cable_routes WHERE code LIKE $1`,
			`DELETE FROM map_layers WHERE name LIKE $1`,
			`DELETE FROM map_customers WHERE customer_number LIKE $1`,
			`DELETE FROM map_devices WHERE name LIKE $1`,
			`DELETE FROM map_drawing_layers WHERE name LIKE $1`,
			`DELETE FROM network_cables WHERE name LIKE $1`,
			`DELETE FROM network_device_relations WHERE parent_id IN
			   (SELECT id FROM network_infrastructure WHERE name LIKE $1)
			   OR child_id IN
			   (SELECT id FROM network_infrastructure WHERE name LIKE $1)`,
			`DELETE FROM network_routes WHERE name LIKE $1`,
			`DELETE FROM network_infrastructure WHERE name LIKE $1`,
			`DELETE FROM olt_onus WHERE serial_number LIKE $1`,
			`DELETE FROM olt_pon_ports WHERE olt_id IN
			   (SELECT id FROM olts WHERE host LIKE $1)`,
			`DELETE FROM olts WHERE host LIKE $1`,
			`DELETE FROM bot_phones WHERE phone LIKE $1`,
			`DELETE FROM customers WHERE pppoe_username LIKE $1`,
			`DELETE FROM routers WHERE host LIKE $1`,
		} {
			_, _ = pool.Exec(ctx, q, "%"+suffix+"%")
		}
		_, _ = pool.Exec(ctx,
			`DELETE FROM routers WHERE host LIKE $1`, "%"+short+"%")
	})

	routerID := one(`INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'admin','enc','aktif',-2.5786,101.2185) RETURNING id::text`,
		"Router Uji8 "+suffix, "10.8."+short[:2]+"."+short[2:4])
	oltID := one(`INSERT INTO olts (name, host, brand, driver, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'HSGQ','hsgq','admin','enc','aktif',-2.579,101.219) RETURNING id::text`,
		"OLT Uji8 "+suffix, "olt8-"+suffix+".uji")
	exec(`INSERT INTO olt_pon_ports (olt_id, pon_index, rx_power, tx_power, onu_online_count)
		VALUES ($1::uuid,1,-24.5,2.5,3)`, oltID)

	pppoeA := "titik.delapan." + suffix + "@uji"
	custA := one(`INSERT INTO customers (name, pppoe_username, router_id, address,
		latitude, longitude, odp_name, billing_status, optical_power, is_online)
		VALUES ($1,$2,$3::uuid,'Jl. Sintetis 8',-2.580,101.220,$4,'lunas',-26.5,true)
		RETURNING id::text`,
		"Delapan Sintetis "+suffix, pppoeA, routerID, "ODP-UJI8-"+suffix)
	custB := one(`INSERT INTO customers (name, pppoe_username, router_id,
		billing_status, is_online)
		VALUES ($1,$2,$3::uuid,'isolir',false) RETURNING id::text`,
		"Delapan Sintetis "+suffix, "tanpakoord."+suffix+"@uji", routerID)
	_ = custB
	exec(`INSERT INTO olt_onus (olt_id, pon_index, onu_index, serial_number,
		customer_id, rx_power, tx_power, status)
		VALUES ($1::uuid,1,1,$2,$3::uuid,-25.5,1.5,'online')`,
		oltID, "ONU8-"+suffix, custA)
	exec(`INSERT INTO bot_phones (customer_id, phone, role)
		VALUES ($1::uuid,$2,'primary')`, custA, "628"+suffix)

	odcID := one(`INSERT INTO network_infrastructure (id, name, type, status, latitude, longitude, capacity, details)
		VALUES ($1,$2,'odc','active',-2.5788,101.2188,72,'{}'::jsonb) RETURNING id`,
		"odc8-"+suffix, "ODC-UJI8-"+suffix)
	odpID := one(`INSERT INTO network_infrastructure (id, name, type, status, latitude, longitude, parent_id, capacity, used_capacity, details)
		VALUES ($1,$2,'odp','active',-2.5795,101.2195,$3,16,1,$4::jsonb) RETURNING id`,
		"odp8-"+suffix, "ODP-UJI8-"+suffix, odcID,
		`{"capacity":"16","parentOdc":"`+"ODC-UJI8-"+suffix+`"}`)
	_ = odpID
	exec(`INSERT INTO network_device_relations (parent_id, child_id, relation_type)
		VALUES ($1,$2,'hierarchy')`, odcID, odpID)
	exec(`INSERT INTO network_cables (name, source_id, target_id, cable_type,
		core_capacity, color, length_meters, polyline, status)
		VALUES ($1,$2,$3,'feeder',16,'#06b6d4',120.5,$4::jsonb,'active')`,
		"Kabel Uji8 "+suffix, odcID, odpID,
		`[[-2.5788,101.2188],[-2.5795,101.2195]]`)
	routeID := one(`INSERT INTO network_routes (id, name, olt_id, odc_id, pon_port, status)
		VALUES ($1,$2,$3,$4,'1','active') RETURNING id`,
		"route8-"+suffix, "Route Uji8 "+suffix, oltID, odcID)
	exec(`UPDATE network_infrastructure SET route_id=$1 WHERE id=$2`,
		routeID, odpID)
	exec(`INSERT INTO map_drawing_layers (name, description, opacity, z_index, is_visible, shapes)
		VALUES ($1,'uji',0.80,1,true,$2::jsonb)`,
		"Drawing Uji8 "+suffix, `[{"type":"line","points":[[1,2]]}]`)

	// Peta lokal + pusat.
	localCust := one(`INSERT INTO map_customers (name, customer_number, latitude, longitude)
		VALUES ($1,$2,-2.581,101.221) RETURNING id::text`,
		"Lokal Uji8 "+suffix, "lokal8-"+suffix)
	localDev := one(`INSERT INTO map_devices (name, type, latitude, longitude, central_olt_id)
		VALUES ($1,'server',-2.579,101.219,$2) RETURNING id::text`,
		"Server Uji8 "+suffix, oltID)
	exec(`INSERT INTO map_layers (name, layer_order, opacity, visible, shapes)
		VALUES ($1,1,0.9,true,'[]'::jsonb)`, "Layer Uji8 "+suffix)
	custID8 := "cust8" + suffix
	exec(`INSERT INTO runsnet_customers (cust_id, name, service_profile, status, phone)
		VALUES ($1,'Runsnet Sintetis','Paket Sintetis','aktif','CANARY-PHONE-BATCH8')`, custID8)
	exec(`INSERT INTO runsnet_invoices (invoice_code, cust_id, cust_name, periode, amount, remaining_amount, status)
		VALUES ($1,$2,'Runsnet Sintetis','2026-12',150000,150000,'unpaid')`,
		"INV8-"+suffix, custID8)
	exec(`INSERT INTO runsnet_payments (payment_code, cust_id, cust_name, pay_date, amount, method)
		VALUES ($1,$2,'Runsnet Sintetis','2026-12-01',150000,'transfer')`,
		"PAY8-"+suffix, custID8)
	exec(`INSERT INTO alerts (customer_id, type, severity, status, title, message, started_at)
		VALUES ($1::uuid,'optical','warning','active',$2,'redaman',now())`,
		custA, "Alert Uji8 "+suffix)

	// --- Map store ---
	ms := NewMapReadStore(pool)
	ms.SetNow(func() time.Time { return now })

	cables, err := ms.Cables(ctx)
	if err != nil {
		t.Fatalf("Cables: %v", err)
	}
	if s := objJSON(t, cables); !strings.Contains(s, "ODP-UJI8-"+suffix) ||
		!strings.Contains(s, `"networkMapData"`) {
		t.Errorf("Cables tidak memuat fixture: %.400s", s)
	}
	zoom, err := ms.CablesByZoom(ctx, CableZoomQuery{
		Zoom: 15, Type: "all", Status: "all", ForceMock: true,
		Bounds: BoundsQuery{Buffer: 0.15},
	})
	if err != nil {
		t.Fatalf("CablesByZoom mock: %v", err)
	}
	if s := objJSON(t, zoom); !strings.Contains(s, "Data Mock Lokal") {
		t.Errorf("zoom forceMock bukan mock: %.300s", s)
	}
	custs, err := ms.CustomersMap(ctx, CustomerMapQuery{
		Status: "all", BillingStatus: "all", OpticalStatus: "all",
		Limit: 500, Bounds: BoundsQuery{Buffer: 0.15},
	}, false)
	if err != nil {
		t.Fatalf("CustomersMap: %v", err)
	}
	if s := objJSON(t, custs); !strings.Contains(s, pppoeA) {
		t.Errorf("CustomersMap tanpa fixture: %.300s", s)
	}
	detail, err := ms.CustomerMapDetail(ctx, pppoeA)
	if err != nil || detail == nil {
		t.Fatalf("CustomerMapDetail: %v nil=%v", err, detail == nil)
	}
	if s := objJSON(t, detail); !strings.Contains(s, `"phones":["628`+suffix+`"]`) ||
		strings.Index(s, `"phones"`) > strings.Index(s, `"routerId"`) {
		t.Errorf("detail phones/urutan salah: %.400s", s)
	}
	loc, err := ms.CustomerLocation(ctx, custA)
	if err != nil || loc == nil {
		t.Fatalf("CustomerLocation: %v", err)
	}
	if _, err := ms.CustomerLocation(ctx, "bukan-uuid"); err == nil {
		t.Errorf("CustomerLocation non-UUID harus error (paritas DB)")
	}
	if s := objJSON(t, ms.MapConfig(true)); !strings.Contains(s, `"legend"`) ||
		!strings.Contains(s, `"providers"`) {
		t.Errorf("MapConfig legend: %.300s", s)
	}
	if s := objJSON(t, ms.Legend()); !strings.Contains(s, `"nodes"`) {
		t.Errorf("Legend: %.200s", s)
	}
	if s := objJSON(t, ms.DataSource(ctx)); !strings.Contains(s, `"databaseHealth"`) {
		t.Errorf("DataSource: %.200s", s)
	}
	drawing, err := ms.DrawingLayers(ctx, true, "Uji8 "+suffix)
	if err != nil || !strings.Contains(objJSON(t, drawing), "Drawing Uji8") {
		t.Errorf("DrawingLayers: %v %.300s", err, objJSON(t, drawing))
	}
	routes, err := ms.Routes(ctx)
	if err != nil || !strings.Contains(objJSON(t, routes), "Route Uji8") {
		t.Errorf("Routes: %v", err)
	}
	tail, err := ms.RouteTail(ctx, routeID)
	if err != nil || !strings.Contains(objJSON(t, tail), "ODP-UJI8") {
		t.Errorf("RouteTail: %v %.300s", err, objJSON(t, tail))
	}
	infra := ms.InfrastructureList(ctx, MapInfraListQuery{
		Type: "odp", Status: "all", Limit: 500, Valid: true})
	if s := objJSON(t, infra); !strings.Contains(s, "ODP-UJI8-"+suffix) {
		t.Errorf("InfrastructureList: %.300s", s)
	}
	infraDetail := ms.InfrastructureDetail(ctx, "ODP-UJI8-"+suffix, false)
	if infraDetail == nil ||
		!strings.Contains(objJSON(t, infraDetail), `"customerStats"`) {
		t.Errorf("InfrastructureDetail nil/tanpa stats")
	}
	if s := objJSON(t, ms.Hierarchy(ctx)); !strings.Contains(s, `"roots"`) {
		t.Errorf("Hierarchy: %.200s", s)
	}
	layers, err := ms.Layers(ctx, nil)
	if err != nil || !strings.Contains(objJSON(t, layers), `"success":true`) {
		t.Errorf("Layers: %v", err)
	}
	proto := "__proto__"
	protoOut, err := ms.Layers(ctx, &proto)
	if err != nil || objJSON(t, protoOut) != `{"success":true,"data":{}}` {
		t.Errorf("Layers __proto__ = %s err=%v", objJSON(t, protoOut), err)
	}
	markers, err := ms.Markers(ctx, "all", "all", suffix)
	if err != nil || !strings.Contains(objJSON(t, markers), `"markers"`) {
		t.Errorf("Markers: %v", err)
	}
	network, err := ms.Network(ctx, NetworkQuery{IncludeCables: true,
		IncludeHierarchy: true, Search: suffix})
	if err != nil || !strings.Contains(objJSON(t, network), `"success":true`) {
		t.Errorf("Network: %v", err)
	}

	// --- Peta store: GenieACS palsu lokal ---
	genie := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"_id":"dev8-` + suffix + `",
				"_lastInform":"2026-12-16T11:55:00.000Z",
				"VirtualParameters":{"pppoeUsername":{"_value":"` + pppoeA + `"},
				"rxPower":{"_value":-25.5}}}]`))
		}))
	defer genie.Close()
	t.Setenv("DASHBOARD_DATA", "live")
	t.Setenv("GENIEACS_NBI_URL", genie.URL)

	fakeRouter := &fakeRouterReader{
		queues: []byte(`[{"name":"<pppoe-` + pppoeA + `>",
			"target":"10.0.0.2/32","comment":"","rate":"1M/2M",
			"max-limit":"10M/20M","bytes":"1000/2000"}]`),
		ifaces: []byte(`[{"name":"vlan1101","running":"true",
			"rx-byte":"1000000","tx-byte":"2000000"}]`),
	}
	ps := NewPetaReadStore(pool, fakeRouter)
	ps.SetNow(func() time.Time { return now })

	if s := objJSON(t, ps.Config()); !strings.Contains(s, `"hasCentralApiKey":true`) {
		t.Errorf("Peta Config: %.300s", s)
	}
	data, err := ps.Data(ctx)
	if err != nil {
		t.Fatalf("Peta Data: %v", err)
	}
	if s := objJSON(t, data); !strings.Contains(s, "Server Uji8") ||
		strings.Contains(s, "CANARY-PHONE-BATCH8") {
		t.Errorf("Peta Data fixture/canary: %.400s", s)
	}
	petaLayers, err := ps.Layers(ctx)
	if err != nil || !strings.Contains(objJSON(t, petaLayers), "Layer Uji8") {
		t.Errorf("Peta Layers: %v", err)
	}
	// Pelanggan lokal -> data null.
	localDetail, err := ps.CustomerDetail(ctx, localCust)
	if err != nil || objJSON(t, localDetail) != `{"data":null}` {
		t.Errorf("detail lokal = %s err=%v", objJSON(t, localDetail), err)
	}
	// Pelanggan pusat: billing/invoice/payment/alert + CPE palsu.
	// custId dari username sebelum @; fixture runsnet memakai
	// custID8 berbeda, jadi billing boleh null — yang wajib:
	// tidak error, unavailable terstruktur, canary phone absen.
	centralDetail, err := ps.CustomerDetail(ctx, custA)
	if err != nil {
		t.Fatalf("detail pusat: %v", err)
	}
	if s := objJSON(t, centralDetail); !strings.Contains(s, `"unavailable"`) ||
		strings.Contains(s, "CANARY-PHONE-BATCH8") {
		t.Errorf("detail pusat: %.500s", s)
	}
	traffic, err := ps.CustomerTraffic(ctx, custA)
	if err != nil {
		t.Fatalf("traffic: %v", err)
	}
	if s := objJSON(t, traffic); !strings.Contains(s, `"downloadBps"`) &&
		!strings.Contains(s, `"data":null`) {
		t.Errorf("traffic bentuk asing: %.300s", s)
	}
	// OLT detail: GET-menulis seed+persist vlan (dibersihkan cleanup).
	oltDetail, err := ps.OltDetail(ctx, localDev, "live")
	if err != nil {
		t.Fatalf("OltDetail: %v", err)
	}
	if s := objJSON(t, oltDetail); !strings.Contains(s, `"pons"`) ||
		!strings.Contains(s, `"choices":[]`) {
		t.Errorf("OltDetail: %.500s", s)
	}
	var vlanCount int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM vlan_traffic_samples`).Scan(&vlanCount); err != nil {
		t.Fatal(err)
	}
	if vlanCount == 0 {
		t.Errorf("GET-menulis VLAN tidak menulis sampel")
	}
	// Panggil kedua: persist konflik aman, tetap sukses.
	if _, err := ps.OltDetail(ctx, localDev, "1h"); err != nil {
		t.Fatalf("OltDetail kedua: %v", err)
	}
	// Tidak ketemu -> PetaError 404.
	_, err = ps.CustomerDetail(ctx, "00000000-0000-4000-8000-000000000099")
	var pe *PetaError
	if err == nil || !strings.Contains(err.Error(), "tidak ditemukan") {
		t.Errorf("detail hilang err = %v (%T)", err, pe)
	}
}

// --- Regresi gerbang korpus Batch 8 (B1-B4) ---

// B3 akar: JSString harus menderef *string (odpId/customerId di Obj),
// *string nil berperilaku falsy ("") persis cek legacy.
func TestJSStringPtrString(t *testing.T) {
	s := "odp-uji"
	if got := JSString(&s); got != "odp-uji" {
		t.Errorf("JSString(*string) = %q", got)
	}
	var nilPtr *string
	if got := JSString(nilPtr); got != "" {
		t.Errorf("JSString((*string)(nil)) = %q, mau kosong", got)
	}
	empty := ""
	if got := JSString(&empty); got != "" {
		t.Errorf("JSString(*string kosong) = %q", got)
	}
	if got := JSString("biasa"); got != "biasa" {
		t.Errorf("JSString(string) = %q", got)
	}
	if got := JSString(nil); got != "null" {
		t.Errorf("JSString(nil) = %q", got)
	}
}

// B3 merge: servedBy dari odpId *string pusat+lokal, odpId nil tidak
// ikut, connectionStatus segmen customerId *string/nil persis legacy.
func TestMergePetaDataConnectedCountPtrString(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	cust := func(id, status string, odpID *string) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("status", status)
		o.Set("odpId", odpID)
		return o
	}
	dev := func(id string) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("connectedCustomersCount", 0)
		return o
	}
	seg := func(id string, custID *string, conn any) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("customerId", custID)
		o.Set("connectionStatus", conn)
		return o
	}
	var nilPtr *string
	central := &petaParts{
		customers: []*Obj{cust("cust-pusat", "terhubung", strPtr("dev-1"))},
		devices:   []*Obj{dev("dev-1"), dev("dev-2")},
		segments: []*Obj{
			seg("seg-ada", strPtr("cust-pusat"), "unknown"),
			seg("seg-tanpa", nilPtr, nil),
			seg("seg-hilang", strPtr("cust-hilang"), "terhubung"),
		},
	}
	local := &localParts{
		customers: []*Obj{
			cust("cust-lokal", "isolir", strPtr("dev-1")),
			cust("cust-tanpa-odp", "terhubung", nilPtr),
		},
	}
	merged := mergePetaData(central, local, nil)
	devices, _ := merged.Get("devices")
	for _, d := range devices.([]*Obj) {
		count, _ := d.Get("connectedCustomersCount")
		want := 0
		if objStr(d, "id") == "dev-1" {
			want = 2
		}
		if count != want {
			t.Errorf("device %s count = %v, mau %d",
				objStr(d, "id"), count, want)
		}
	}
	segments, _ := merged.Get("segments")
	wantConn := map[string]any{
		"seg-ada": "terhubung", "seg-tanpa": nil, "seg-hilang": "unknown",
	}
	for _, sg := range segments.([]*Obj) {
		conn, ok := sg.Get("connectionStatus")
		if !ok || conn != wantConn[objStr(sg, "id")] {
			t.Errorf("segmen %s connectionStatus = %v (ada=%v), mau %v",
				objStr(sg, "id"), conn, ok, wantConn[objStr(sg, "id")])
		}
	}
}

// PG asli: B1 detail UUID/PPPoE/ambigu/hilang, B2 onuDetails.id
// daftar/viewport vs detail, B3 connectedCustomersCount pusat+lokal,
// B4 layers warisan Object.prototype.
func TestMapPetaGerbangKorpusPG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	short := suffix[len(suffix)-6:]

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("fixture %q: %v", query, err)
		}
	}
	one := func(query string, args ...any) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, query, args...).Scan(&id); err != nil {
			t.Fatalf("fixture one %q: %v", query, err)
		}
		return id
	}
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM olt_onus WHERE serial_number LIKE $1`,
			`DELETE FROM customers WHERE name LIKE $1`,
			`DELETE FROM map_customers WHERE customer_number LIKE $1`,
			`DELETE FROM map_devices WHERE name LIKE $1`,
			`DELETE FROM network_infrastructure WHERE name LIKE $1`,
			`DELETE FROM olts WHERE host LIKE $1`,
			`DELETE FROM routers WHERE host LIKE $1`,
		} {
			_, _ = pool.Exec(ctx, q, "%"+suffix+"%")
		}
		_, _ = pool.Exec(ctx,
			`DELETE FROM routers WHERE host LIKE $1`, "%"+short+"%")
	})

	routerID := one(`INSERT INTO routers (name, host, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'admin','enc','aktif',-2.5786,101.2185) RETURNING id::text`,
		"Router Gerbang8 "+suffix, "10.9."+short[:2]+"."+short[2:4])
	oltID := one(`INSERT INTO olts (name, host, brand, driver, username, password_enc, status, latitude, longitude)
		VALUES ($1,$2,'HSGQ','hsgq','admin','enc','aktif',-2.579,101.219) RETURNING id::text`,
		"OLT Gerbang8 "+suffix, "oltg8-"+suffix+".uji")

	odpName := "ODP-GERBANG8-" + suffix
	odpID := "odpg8-" + suffix
	exec(`INSERT INTO network_infrastructure (id, name, type, status, latitude, longitude, capacity, details)
		VALUES ($1,$2,'odp','active',-2.5795,101.2195,16,'{}'::jsonb)`,
		odpID, odpName)
	odp2ID := "odpg8b-" + suffix
	exec(`INSERT INTO network_infrastructure (id, name, type, status, latitude, longitude, capacity, details)
		VALUES ($1,$2,'odp','active',-2.5796,101.2196,16,'{}'::jsonb)`,
		odp2ID, "ODP-GERBANG8B-"+suffix)

	insertCust := func(name, pppoe string, odpNameArg any) string {
		return one(`INSERT INTO customers (name, pppoe_username, router_id, address,
			latitude, longitude, odp_name, billing_status, optical_power, is_online)
			VALUES ($1,$2,$3::uuid,'Jl. Sintetis Gerbang',-2.580,101.220,$4,'lunas',-20.5,true)
			RETURNING id::text`,
			name+" "+suffix, pppoe, routerID, odpNameArg)
	}
	pppoeA := "gerbang.delapan." + suffix + "@uji"
	custA := insertCust("Gerbang A", pppoeA, odpName)
	// Ambigu: pppoe_username pelanggan B = UUID pelanggan A.
	custB := insertCust("Gerbang B ambigu", custA,
		strings.ToLower(odpName))
	// PPPoE berbentuk UUID yang bukan id pelanggan mana pun.
	uuidPPPoE := "11111111-2222-4333-8444-" + short + "555555"
	custC := insertCust("Gerbang C uuid-pppoe", uuidPPPoE,
		"  "+odpName+"  ")
	custD := insertCust("Gerbang D", "gerbang.d."+suffix+"@uji", nil)
	onuID := one(`INSERT INTO olt_onus (olt_id, pon_index, onu_index, serial_number,
		customer_id, rx_power, tx_power, status)
		VALUES ($1::uuid,1,2,$2,$3::uuid,-20.5,1.5,'online') RETURNING id::text`,
		oltID, "ONUG8-"+suffix, custA)

	// Lokal peta: 2 pelanggan ke device lokal, 1 tanpa odp.
	localDev := one(`INSERT INTO map_devices (name, type, latitude, longitude)
		VALUES ($1,'odp',-2.581,101.221) RETURNING id::text`,
		"Lokal Gerbang8 "+suffix)
	for i, odpArg := range []any{localDev, localDev, nil} {
		exec(`INSERT INTO map_customers (name, customer_number, latitude, longitude, odp_id)
			VALUES ($1,$2,-2.581,101.221,$3)`,
			fmt.Sprintf("Lokal Gerbang8 %d %s", i, suffix),
			fmt.Sprintf("lokalg8-%d-%s", i, suffix), odpArg)
	}

	ms := NewMapReadStore(pool)
	detailData := func(id string) *Obj {
		t.Helper()
		out, err := ms.CustomerMapDetail(ctx, id)
		if err != nil {
			t.Fatalf("CustomerMapDetail(%q): %v", id, err)
		}
		if out == nil {
			return nil
		}
		data, _ := out.Get("data")
		obj, _ := data.(*Obj)
		return obj
	}

	// B1: varian UUID ada (D), huruf besar, PPPoE, PPPoE-berbentuk
	// UUID (C), ambigu A/B, hilang UUID + non-UUID -> nil tanpa error.
	if d := detailData(custD); d == nil || objStr(d, "id") != custD {
		t.Errorf("detail UUID ada = %v", d)
	}
	if d := detailData(strings.ToUpper(custD)); d == nil ||
		objStr(d, "id") != custD {
		t.Errorf("detail UUID huruf besar = %v", d)
	}
	if d := detailData(pppoeA); d == nil || objStr(d, "id") != custA {
		t.Errorf("detail PPPoE = %v", d)
	}
	if d := detailData(uuidPPPoE); d == nil || objStr(d, "id") != custC {
		t.Errorf("detail PPPoE berbentuk UUID = %v", d)
	}
	if d := detailData(custA); d == nil ||
		(objStr(d, "id") != custA && objStr(d, "id") != custB) {
		t.Errorf("detail ambigu = %v", d)
	}
	if d := detailData("00000000-0000-4000-8000-000000000099"); d != nil {
		t.Errorf("detail UUID hilang = %v, mau nil", d)
	}
	if d := detailData("hilang-gerbang-" + suffix + "@uji"); d != nil {
		t.Errorf("detail PPPoE hilang = %v, mau nil", d)
	}

	// B2: detail memuat onuDetails.id persis id ONU; daftar +
	// viewport tanpa id, urutan kunci persis legacy.
	if d := detailData(pppoeA); d != nil {
		onuRaw, _ := d.Get("onuDetails")
		onu, _ := onuRaw.(*Obj)
		if onu == nil || strings.Join(onu.Keys(), ",") !=
			"id,serialNumber,ponIndex,onuIndex,opticalLevel,txPower,attenuation,status,model,oltId,oltName" {
			t.Fatalf("detail onuDetails kunci = %v", onu)
		}
		if idRaw, _ := onu.Get("id"); JSString(idRaw) != onuID {
			t.Errorf("detail onuDetails.id = %v, mau %s", idRaw, onuID)
		}
	}
	for _, viewport := range []bool{false, true} {
		search := pppoeA
		out, err := ms.CustomersMap(ctx, CustomerMapQuery{
			Status: "all", BillingStatus: "all", OpticalStatus: "all",
			Search: &search, Limit: 500,
			Bounds: BoundsQuery{Buffer: 0.15},
		}, viewport)
		if err != nil {
			t.Fatalf("CustomersMap viewport=%v: %v", viewport, err)
		}
		dataRaw, _ := out.Get("data")
		items, _ := dataRaw.([]*Obj)
		if len(items) != 1 || objStr(items[0], "id") != custA {
			t.Fatalf("CustomersMap viewport=%v items=%d", viewport, len(items))
		}
		onuRaw, _ := items[0].Get("onuDetails")
		onu, _ := onuRaw.(*Obj)
		if onu == nil || strings.Join(onu.Keys(), ",") !=
			"serialNumber,ponIndex,onuIndex,opticalLevel" {
			t.Errorf("daftar/viewport=%v onuDetails kunci = %v",
				viewport, onu)
		}
		if s := objJSON(t, out); strings.Contains(s, onuID) {
			t.Errorf("daftar/viewport=%v membocorkan onu id: %.300s",
				viewport, s)
		}
	}

	// B4: layers warisan Object.prototype.
	for layer, want := range map[string]string{
		"constructor":    `{"success":true}`,
		"toString":       `{"success":true}`,
		"hasOwnProperty": `{"success":true}`,
		"valueOf":        `{"success":true}`,
		"__proto__":      `{"success":true,"data":{}}`,
	} {
		l := layer
		out, err := ms.Layers(ctx, &l)
		if err != nil || objJSON(t, out) != want {
			t.Errorf("Layers %q = %s err=%v, mau %s",
				layer, objJSON(t, out), err, want)
		}
	}
	tiles := "tiles"
	if out, err := ms.Layers(ctx, &tiles); err != nil ||
		!strings.Contains(objJSON(t, out), `"data":{"id":"tiles"`) {
		t.Errorf("Layers tiles: %v %.200s", err, objJSON(t, out))
	}
	asing := "asing-" + suffix
	if out, err := ms.Layers(ctx, &asing); err != nil ||
		!strings.Contains(objJSON(t, out), `"layers"`) {
		t.Errorf("Layers asing harus penuh: %v %.200s", err, objJSON(t, out))
	}

	// B3: peta data connectedCustomersCount pusat (A+B+C=3 lewat
	// odp_name exact/lower/spasi), device tanpa pelanggan 0, lokal 2.
	ps := NewPetaReadStore(pool, &fakeRouterReader{})
	dataOut, err := ps.Data(ctx)
	if err != nil {
		t.Fatalf("Peta Data: %v", err)
	}
	dataRaw, _ := dataOut.Get("data")
	data, _ := dataRaw.(*Obj)
	devicesRaw, _ := data.Get("devices")
	counts := map[string]any{}
	for _, d := range devicesRaw.([]*Obj) {
		counts[objStr(d, "id")], _ = d.Get("connectedCustomersCount")
	}
	if counts[odpID] != 3 {
		t.Errorf("connectedCustomersCount pusat %s = %v, mau 3",
			odpID, counts[odpID])
	}
	if counts[odp2ID] != 0 {
		t.Errorf("connectedCustomersCount %s = %v, mau 0",
			odp2ID, counts[odp2ID])
	}
	if counts[localDev] != 2 {
		t.Errorf("connectedCustomersCount lokal %s = %v, mau 2",
			localDev, counts[localDev])
	}
	// odpId pelanggan pusat terbaca string device yang benar.
	customersRaw, _ := data.Get("customers")
	foundOdp := false
	for _, c := range customersRaw.([]*Obj) {
		if objStr(c, "id") == custA {
			v, _ := c.Get("odpId")
			foundOdp = JSString(v) == odpID
		}
	}
	if !foundOdp {
		t.Errorf("odpId pelanggan A bukan %s", odpID)
	}
}
