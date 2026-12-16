package store

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 8 map baca 21 GET Jalur A, flag GO_MAP_READ (proxy Next,
// bawaan mati literal "1"). Paritas persis legacy termasuk:
// guard sesi-saja 21/21 (PII massal ke user/api-key read, Q1
// blocker flag), sintesis kabel/ODC/root karangan + fallback error
// ditelan 200-sehat (Q4), mock terjangkau kabel zoom forceMock
// (termasuk =false) + detail infrastruktur (Q3), geometri float64
// rumus persis nol pembulatan baru (Q3 rencana), join ONU dobel,
// ilike wildcard hidup, urutan tanpa ORDER BY dipertahankan apa
// adanya dari PG (tiebreak hanya yang tercatat di laporan).
// Error DB naik ke handler -> 500 generik se-bentuk keluarga
// endpoint, pesan DB tidak bocor (Q5). Nol tulis domain.
// Env tile/area dibaca per request; center/zoom ditangkap saat
// konstruksi store (legacy: saat modul Next dimuat) — Q7 tercatat.

type MapReadStore struct {
	pool       *pgxpool.Pool
	centerLat  float64
	centerLng  float64
	centerZoom float64
	now        func() time.Time
}

func NewMapReadStore(pool *pgxpool.Pool) *MapReadStore {
	// DEFAULT_MAP_CENTER/ZOOM config/map.ts: Number(env) || bawaan.
	lat := fase1.JSNumberString(os.Getenv("NEXT_PUBLIC_MAP_DEFAULT_LAT"))
	if lat == 0 || math.IsNaN(lat) {
		lat = -2.5786
	}
	lng := fase1.JSNumberString(os.Getenv("NEXT_PUBLIC_MAP_DEFAULT_LNG"))
	if lng == 0 || math.IsNaN(lng) {
		lng = 101.2185
	}
	zoom := fase1.JSNumberString(os.Getenv("NEXT_PUBLIC_MAP_DEFAULT_ZOOM"))
	if zoom == 0 || math.IsNaN(zoom) {
		zoom = 14
	}
	return &MapReadStore{pool: pool, centerLat: lat, centerLng: lng,
		centerZoom: zoom, now: time.Now}
}

func (s *MapReadStore) SetNow(now func() time.Time) { s.now = now }

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func dataSourceObj(provider string, real bool, now time.Time) *Obj {
	o := NewObj()
	o.Set("provider", provider)
	o.Set("isRealData", real)
	o.Set("lastSynchronizedAt", fase1.FormatISOms(now))
	return o
}

const effBillingSQL = `case when coalesce(c.isolir_router, c.billing_status = 'isolir') then 'isolir' else 'lunas' end`

// --- tipe internal NetworkMapData ---

type nmCustomer struct {
	ID, Name, PPPoE, RouterID string
	RouterName                *string
	Address                   *string
	Lat, Lng                  *float64
	OdpName                   *string
	Billing                   string
	Optical                   *float64
	Online                    bool
	LastUpdatedAt             string
	Onu                       *Obj
}

func (c *nmCustomer) toObj() *Obj {
	o := NewObj()
	o.Set("id", c.ID)
	o.Set("name", c.Name)
	o.Set("pppoeUsername", c.PPPoE)
	o.Set("routerId", c.RouterID)
	if c.RouterName != nil {
		o.Set("routerName", *c.RouterName)
	}
	o.Set("address", c.Address)
	o.Set("latitude", c.Lat)
	o.Set("longitude", c.Lng)
	o.Set("odpName", c.OdpName)
	o.Set("billingStatus", c.Billing)
	o.Set("opticalPower", c.Optical)
	o.Set("isOnline", c.Online)
	o.Set("lastUpdatedAt", c.LastUpdatedAt)
	o.Set("onuDetails", c.Onu)
	return o
}

type nmInfra struct {
	ID, Name, Type string
	Host           *string
	Status         string
	Lat, Lng       float64
	ParentID       *string
	HasParent      bool
	Details        any
	HasDetails     bool
}

func (i *nmInfra) toObj() *Obj {
	o := NewObj()
	o.Set("id", i.ID)
	o.Set("name", i.Name)
	o.Set("type", i.Type)
	if i.Host != nil {
		o.Set("host", *i.Host)
	}
	o.Set("status", i.Status)
	o.Set("latitude", i.Lat)
	o.Set("longitude", i.Lng)
	if i.HasParent {
		o.Set("parentId", i.ParentID)
	}
	if i.HasDetails {
		o.Set("details", i.Details)
	}
	return o
}

func (i *nmInfra) detailStr(key string) (string, bool) {
	d, ok := i.Details.(*Obj)
	if !ok {
		return "", false
	}
	v, ok := d.Get(key)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok && s != ""
}

type networkMapData struct {
	Customers []nmCustomer
	Infra     []nmInfra
	Summary   *Obj
	DataSrc   *Obj
}

func (d *networkMapData) toObj() *Obj {
	custs := make([]*Obj, len(d.Customers))
	for i := range d.Customers {
		custs[i] = d.Customers[i].toObj()
	}
	infra := make([]*Obj, len(d.Infra))
	for i := range d.Infra {
		infra[i] = d.Infra[i].toObj()
	}
	o := NewObj()
	o.Set("customers", custs)
	o.Set("infrastructure", infra)
	o.Set("summary", d.Summary)
	o.Set("dataSource", d.DataSrc)
	return o
}

// networkMapData = getNetworkMapData (forceMock -> mock lokal).
func (s *MapReadStore) networkMapData(ctx context.Context, forceMock bool) (*networkMapData, error) {
	if forceMock {
		return nmFromMock(localMockMapData(s.now())), nil
	}
	type rawCust struct {
		nmCustomer
		onuSerial *string
		pon, onu  *int
		rx        *float64
		optical   *float64
		updated   time.Time
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username, c.router_id::text,
			r.name, c.address, c.latitude::float8, c.longitude::float8,
			c.odp_name, `+effBillingSQL+`, c.optical_power::float8,
			c.is_online, c.last_updated_at,
			o.serial_number, o.pon_index, o.onu_index, o.rx_power::float8
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		LEFT JOIN olt_onus o ON o.customer_id = c.id
		ORDER BY c.name ASC`)
	if err != nil {
		return nil, err
	}
	var raw []rawCust
	for rows.Next() {
		var rc rawCust
		if err := rows.Scan(&rc.ID, &rc.Name, &rc.PPPoE, &rc.RouterID,
			&rc.RouterName, &rc.Address, &rc.Lat, &rc.Lng, &rc.OdpName,
			&rc.Billing, &rc.optical, &rc.Online, &rc.updated,
			&rc.onuSerial, &rc.pon, &rc.onu, &rc.rx); err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, rc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	oltRows, err := s.pool.Query(ctx, `
		SELECT id::text, name, host, status, brand, latitude, longitude
		FROM olts`)
	if err != nil {
		return nil, err
	}
	type rawOlt struct {
		id, name, host, status, brand string
		lat, lng                      *float64
	}
	var rawOlts []rawOlt
	for oltRows.Next() {
		var o rawOlt
		if err := oltRows.Scan(&o.id, &o.name, &o.host, &o.status,
			&o.brand, &o.lat, &o.lng); err != nil {
			oltRows.Close()
			return nil, err
		}
		rawOlts = append(rawOlts, o)
	}
	oltRows.Close()
	if err := oltRows.Err(); err != nil {
		return nil, err
	}

	routerRows, err := s.pool.Query(ctx, `
		SELECT id::text, name, host, status, latitude, longitude
		FROM routers`)
	if err != nil {
		return nil, err
	}
	type rawRouter struct {
		id, name, host, status string
		lat, lng               *float64
	}
	var rawRouters []rawRouter
	for routerRows.Next() {
		var r rawRouter
		if err := routerRows.Scan(&r.id, &r.name, &r.host, &r.status,
			&r.lat, &r.lng); err != nil {
			routerRows.Close()
			return nil, err
		}
		rawRouters = append(rawRouters, r)
	}
	routerRows.Close()
	if err := routerRows.Err(); err != nil {
		return nil, err
	}

	var infra []nmInfra
	for _, r := range rawRouters {
		if r.lat == nil || r.lng == nil {
			continue
		}
		infra = append(infra, nmInfra{
			ID: "router-" + r.id, Name: r.name, Type: "router",
			Host: strp(r.host), Status: r.status,
			Lat: *r.lat, Lng: *r.lng,
			Details:    detailsObj("role", "Core Gateway BGP/PPPoE"),
			HasDetails: true,
		})
	}
	for _, o := range rawOlts {
		if o.lat == nil || o.lng == nil {
			continue
		}
		infra = append(infra, nmInfra{
			ID: "olt-" + o.id, Name: o.name, Type: "olt",
			Host: strp(o.host), Status: o.status,
			Lat: *o.lat, Lng: *o.lng,
			Details:    detailsObj("brand", o.brand),
			HasDetails: true,
		})
	}

	odpSet := map[string]bool{}
	for _, c := range raw {
		if c.OdpName != nil && *c.OdpName != "" {
			odpSet[*c.OdpName] = true
		}
	}

	// Infra riil menimpa by id/nama-ci; error ditelan persis legacy.
	if realInfra, err := s.mapInfraRows(ctx, true); err == nil {
		for _, row := range realInfra {
			idx := -1
			for i := range infra {
				if infra[i].ID == row.ID ||
					JSLower(infra[i].Name) == JSLower(row.Name) {
					idx = i
					break
				}
			}
			point := nmInfra{
				ID: row.ID, Name: row.Name, Type: row.Type,
				Status: row.Status, Lat: row.Lat, Lng: row.Lng,
				ParentID: row.ParentID, HasParent: true,
				Details: row.Details, HasDetails: true,
			}
			if row.Host != nil && *row.Host != "" {
				point.Host = row.Host
			}
			if !JSTruthy(point.Details) {
				point.Details = NewObj()
			}
			if idx >= 0 {
				infra[idx] = point
			} else {
				infra = append(infra, point)
			}
		}
	}

	online, offline, critical, geocoded := 0, 0, 0, 0
	customers := make([]nmCustomer, 0, len(raw))
	for _, rc := range raw {
		if rc.Online {
			online++
		} else {
			offline++
		}
		optical := rc.rx
		if optical == nil {
			optical = rc.optical
		}
		if optical != nil && *optical <= -24.5 {
			critical++
		}
		if rc.Lat != nil && rc.Lng != nil {
			geocoded++
		}
		c := rc.nmCustomer
		c.Optical = optical
		c.LastUpdatedAt = fase1.FormatISOms(rc.updated)
		if rc.onuSerial != nil && *rc.onuSerial != "" {
			onu := NewObj()
			onu.Set("serialNumber", rc.onuSerial)
			onu.Set("ponIndex", rc.pon)
			onu.Set("onuIndex", rc.onu)
			onu.Set("opticalLevel", rc.rx)
			c.Onu = onu
		}
		customers = append(customers, c)
	}
	if infra == nil {
		infra = []nmInfra{}
	}
	summary := NewObj()
	summary.Set("totalCustomers", len(raw))
	summary.Set("geocodedCustomers", geocoded)
	summary.Set("onlineCustomers", online)
	summary.Set("offlineCustomers", offline)
	summary.Set("criticalOpticsCount", critical)
	summary.Set("totalOlts", len(rawOlts))
	summary.Set("totalRouters", len(rawRouters))
	summary.Set("totalOdps", len(odpSet))
	return &networkMapData{
		Customers: customers, Infra: infra, Summary: summary,
		DataSrc: dataSourceObj("PostgreSQL Database (NOC Operational)",
			true, s.now()),
	}, nil
}

func nmFromMock(mock *Obj) *networkMapData {
	d := &networkMapData{}
	if v, ok := mock.Get("customers"); ok {
		for _, co := range v.([]*Obj) {
			c := nmCustomer{
				ID: objStr(co, "id"), Name: objStr(co, "name"),
				PPPoE:         objStr(co, "pppoeUsername"),
				RouterID:      objStr(co, "routerId"),
				Billing:       objStr(co, "billingStatus"),
				LastUpdatedAt: objStr(co, "lastUpdatedAt"),
			}
			c.RouterName = objStrPtr(co, "routerName")
			c.Address = objStrPtr(co, "address")
			c.Lat = objNumPtr(co, "latitude")
			c.Lng = objNumPtr(co, "longitude")
			c.OdpName = objStrPtr(co, "odpName")
			c.Optical = objNumPtr(co, "opticalPower")
			if b, ok := co.Get("isOnline"); ok {
				c.Online, _ = b.(bool)
			}
			if onu, ok := co.Get("onuDetails"); ok {
				c.Onu, _ = onu.(*Obj)
			}
			d.Customers = append(d.Customers, c)
		}
	}
	if v, ok := mock.Get("infrastructure"); ok {
		for _, io := range v.([]*Obj) {
			i := nmInfra{
				ID: objStr(io, "id"), Name: objStr(io, "name"),
				Type: objStr(io, "type"), Status: objStr(io, "status"),
			}
			i.Host = objStrPtr(io, "host")
			if p := objNumPtr(io, "latitude"); p != nil {
				i.Lat = *p
			}
			if p := objNumPtr(io, "longitude"); p != nil {
				i.Lng = *p
			}
			if det, ok := io.Get("details"); ok {
				i.Details, i.HasDetails = det, true
			}
			d.Infra = append(d.Infra, i)
		}
	}
	if v, ok := mock.Get("summary"); ok {
		d.Summary, _ = v.(*Obj)
	}
	if v, ok := mock.Get("dataSource"); ok {
		d.DataSrc, _ = v.(*Obj)
	}
	return d
}

func objStr(o *Obj, key string) string {
	v, ok := o.Get(key)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

func objStrPtr(o *Obj, key string) *string {
	v, ok := o.Get(key)
	if !ok || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func objNumPtr(o *Obj, key string) *float64 {
	v, ok := o.Get(key)
	if !ok || v == nil {
		return nil
	}
	switch n := v.(type) {
	case float64:
		return &n
	case int:
		f := float64(n)
		return &f
	case *float64:
		return n
	}
	return nil
}

// --- baris network_infrastructure penuh ---

type mapInfraRow struct {
	ID, Name, Type, Status string
	Host                   *string
	Lat, Lng               float64
	ParentID, RouteID      *string
	Capacity, UsedCapacity *int
	Description, Address   *string
	Details                any
	CreatedAt, UpdatedAt   time.Time
}

const infraCols = `id, name, type, host, status, latitude::float8,
	longitude::float8, parent_id, route_id, capacity, used_capacity,
	description, address, details, created_at, updated_at`

func scanMapInfraRow(scan func(...any) error) (mapInfraRow, error) {
	var r mapInfraRow
	var detailsRaw []byte
	err := scan(&r.ID, &r.Name, &r.Type, &r.Host, &r.Status, &r.Lat,
		&r.Lng, &r.ParentID, &r.RouteID, &r.Capacity, &r.UsedCapacity,
		&r.Description, &r.Address, &detailsRaw, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return r, err
	}
	if detailsRaw != nil {
		v, err := ParseJSJSON(detailsRaw)
		if err != nil {
			return r, err
		}
		r.Details = v
	}
	return r, nil
}

// mapInfraRows: orderName=true -> ORDER BY name ASC persis legacy;
// false -> tanpa order (urutan PG apa adanya).
func (s *MapReadStore) mapInfraRows(ctx context.Context, orderName bool) ([]mapInfraRow, error) {
	return queryMapInfraRows(ctx, s.pool, orderName)
}

func queryMapInfraRows(ctx context.Context, pool *pgxpool.Pool, orderName bool) ([]mapInfraRow, error) {
	q := `SELECT ` + infraCols + ` FROM network_infrastructure`
	if orderName {
		q += ` ORDER BY name ASC`
	}
	rows, err := pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []mapInfraRow{}
	for rows.Next() {
		r, err := scanMapInfraRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// mapInfraRowObj = baris penuh select* urutan kolom skema.
func mapInfraRowObj(r mapInfraRow) *Obj {
	o := NewObj()
	o.Set("id", r.ID)
	o.Set("name", r.Name)
	o.Set("type", r.Type)
	o.Set("host", r.Host)
	o.Set("status", r.Status)
	o.Set("latitude", r.Lat)
	o.Set("longitude", r.Lng)
	o.Set("parentId", r.ParentID)
	o.Set("routeId", r.RouteID)
	o.Set("capacity", r.Capacity)
	o.Set("usedCapacity", r.UsedCapacity)
	o.Set("description", r.Description)
	o.Set("address", r.Address)
	o.Set("details", r.Details)
	o.Set("createdAt", fase1.FormatISOms(r.CreatedAt))
	o.Set("updatedAt", fase1.FormatISOms(r.UpdatedAt))
	return o
}

// --- geometri kabel ---

// haversineRoundM = calculateHaversineDistanceMeters (R=6371e3,
// Math.round). NaN masuk -> NaN keluar (JSON null).
func haversineRoundM(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371e3
	dLat := (lat2 - lat1) * math.Pi / 180
	dLon := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
			math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return JSRound(R * c)
}

type coord [2]float64

// roadBendedPolyline = generateRoadBendedPolyline persis.
// custom: waypoint kustom apa adanya (nilai JS), diapit ujung.
func roadBendedPolyline(start, end coord, custom []any) []any {
	if len(custom) > 0 {
		out := []any{[]any{start[0], start[1]}}
		out = append(out, custom...)
		out = append(out, []any{end[0], end[1]})
		return out
	}
	lat1, lng1 := start[0], start[1]
	lat2, lng2 := end[0], end[1]
	dist := math.Sqrt(math.Pow(lat1-lat2, 2) + math.Pow(lng1-lng2, 2))
	if dist < 0.00005 {
		return []any{[]any{lat1, lng1}, []any{lat2, lng2}}
	}
	deltaLat := lat2 - lat1
	deltaLng := lng2 - lng1
	var corner1, corner2 []any
	if math.Abs(deltaLat) > math.Abs(deltaLng) {
		turnLat := lat1 + deltaLat*0.72
		offset := 0.000025
		if deltaLng < 0 {
			offset = -0.000025
		}
		corner1 = []any{turnLat, lng1 + offset}
		corner2 = []any{turnLat + deltaLat*0.1, lng2}
	} else {
		turnLng := lng1 + deltaLng*0.68
		offset := 0.000025
		if deltaLat < 0 {
			offset = -0.000025
		}
		corner1 = []any{lat1 + offset, turnLng}
		corner2 = []any{lat2, turnLng + deltaLng*0.12}
	}
	return []any{[]any{lat1, lng1}, corner1, corner2, []any{lat2, lng2}}
}

// polylineTotalMeters = calculatePolylineTotalMeters (jumlah float,
// Math.round total). Titik rusak -> NaN persis JS.
func polylineTotalMeters(points []any) float64 {
	if len(points) < 2 {
		return 0
	}
	const R = 6371e3
	total := 0.0
	point := func(v any) (float64, float64) {
		arr, ok := v.([]any)
		if !ok || len(arr) < 2 {
			// Destrukturisasi JS atas non-iterable melempar; atas
			// array pendek memberi undefined -> NaN.
			if ok {
				var lat, lng float64 = math.NaN(), math.NaN()
				if len(arr) > 0 {
					lat = JSNumberOf(arr[0])
				}
				return lat, lng
			}
			return math.NaN(), math.NaN()
		}
		return JSNumberOf(arr[0]), JSNumberOf(arr[1])
	}
	for i := 0; i < len(points)-1; i++ {
		lat1, lon1 := point(points[i])
		lat2, lon2 := point(points[i+1])
		dLat := (lat2 - lat1) * math.Pi / 180
		dLon := (lon2 - lon1) * math.Pi / 180
		a := math.Sin(dLat/2)*math.Sin(dLat/2) +
			math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
				math.Sin(dLon/2)*math.Sin(dLon/2)
		c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
		total += R * c
	}
	return JSRound(total)
}

// cableStyle = resolveCableCapacityStyle (color, baseWeight saja
// yang dipakai kabel sintesis).
func cableStyle(coreCapacity int, typ, status string) (string, float64) {
	type tier struct {
		min, max int
		category string
		color    string
		weight   float64
	}
	tiers := []tier{
		{48, 144, "backbone", "#8b5cf6", 5.0},
		{24, 47, "feeder", "#6366f1", 4.0},
		{12, 23, "feeder", "#06b6d4", 3.2},
		{4, 11, "distribution", "#f59e0b", 2.5},
		{1, 3, "drop", "#10b981", 1.8},
	}
	var t *tier
	for i := range tiers {
		if coreCapacity >= tiers[i].min && coreCapacity <= tiers[i].max {
			t = &tiers[i]
			break
		}
	}
	if t == nil {
		switch typ {
		case "backbone":
			t = &tiers[0]
		case "feeder":
			t = &tiers[2]
		case "distribution":
			t = &tiers[3]
		default:
			t = &tiers[4]
		}
	}
	color := t.color
	if t.category == "drop" || typ == "drop" {
		switch status {
		case "offline":
			color = "#ef4444"
		case "warning":
			color = "#f59e0b"
		default:
			color = "#10b981"
		}
	}
	return color, t.weight
}

type cableSegment struct {
	obj          *Obj
	typ, status  string
	coreCapacity int
	coords       []any
}

func cableObj(id, name, typ, sourceID, sourceName, sourceType,
	targetID, targetName, targetType string, coreCapacity int,
	status string, length float64, coords []any,
	color *string, weight *float64) *Obj {
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("type", typ)
	o.Set("sourceId", sourceID)
	o.Set("sourceName", sourceName)
	o.Set("sourceType", sourceType)
	o.Set("targetId", targetID)
	o.Set("targetName", targetName)
	o.Set("targetType", targetType)
	o.Set("coreCapacity", coreCapacity)
	o.Set("status", status)
	o.Set("estimatedLengthMeters", length)
	o.Set("coordinates", coords)
	if color != nil {
		o.Set("color", *color)
	}
	if weight != nil {
		o.Set("baseWeight", *weight)
	}
	return o
}

// cableMapData = getCableMapData (sintesis + fallback topologi).
func (s *MapReadStore) cableMapData(ctx context.Context, forceMock bool) ([]cableSegment, *networkMapData, error) {
	base, err := s.networkMapData(ctx, forceMock)
	if err != nil {
		return nil, nil, err
	}
	relRows, err := s.pool.Query(ctx, `
		SELECT parent_id, child_id FROM network_device_relations
		WHERE relation_type = 'hierarchy'`)
	if err != nil {
		return nil, nil, err
	}
	childToParent := map[string]string{}
	for relRows.Next() {
		var parent, child string
		if err := relRows.Scan(&parent, &child); err != nil {
			relRows.Close()
			return nil, nil, err
		}
		childToParent[child] = parent
	}
	relRows.Close()
	if err := relRows.Err(); err != nil {
		return nil, nil, err
	}

	var cables []cableSegment
	connected := map[string]bool{}
	findInfra := func(idOrName string) *nmInfra {
		for i := range base.Infra {
			if base.Infra[i].ID == idOrName ||
				JSLower(base.Infra[i].Name) == JSLower(idOrName) {
				return &base.Infra[i]
			}
		}
		return nil
	}

	for i := range base.Infra {
		infra := &base.Infra[i]
		parentID := childToParent[infra.ID]
		if parentID == "" && infra.ParentID != nil {
			parentID = *infra.ParentID
		}
		if parentID == "" {
			if v, ok := infra.detailStr("parentId"); ok {
				parentID = v
			} else if v, ok := infra.detailStr("parentOdc"); ok {
				parentID = v
			} else if v, ok := infra.detailStr("parentRoot"); ok {
				parentID = v
			}
		}
		if parentID == "" {
			continue
		}
		parent := findInfra(parentID)
		if parent == nil || parent.ID == infra.ID {
			continue
		}
		typ, core := "distribution", 8
		if (parent.Type == "router" || parent.Type == "olt") &&
			(infra.Type == "odc" || infra.Type == "olt") {
			typ, core = "backbone", 48
		} else if (parent.Type == "odc" || parent.Type == "olt") &&
			infra.Type == "odp" {
			typ, core = "feeder", 16
		} else if infra.Type == "pole" {
			typ, core = "distribution", 4
		}
		var custom []any
		if d, ok := infra.Details.(*Obj); ok {
			if v, ok := d.Get("cableWaypoints"); ok {
				custom, _ = v.([]any)
			}
		}
		path := roadBendedPolyline(coord{parent.Lat, parent.Lng},
			coord{infra.Lat, infra.Lng}, custom)
		status := "offline"
		if infra.Status == "active" {
			status = "active"
		}
		color, weight := cableStyle(core, typ, status)
		cables = append(cables, cableSegment{
			obj: cableObj("cable-infra-"+parent.ID+"-"+infra.ID,
				strings.ToUpper(typ)+": "+parent.Name+" ➔ "+infra.Name,
				typ, parent.ID, parent.Name, parent.Type,
				infra.ID, infra.Name, infra.Type, core, status,
				polylineTotalMeters(path), path, &color, &weight),
			typ: typ, status: status, coreCapacity: core, coords: path,
		})
		connected[infra.ID] = true
	}

	var routerNode, oltNode *nmInfra
	var odcNodes, odpNodes []*nmInfra
	for i := range base.Infra {
		switch base.Infra[i].Type {
		case "router":
			if routerNode == nil {
				routerNode = &base.Infra[i]
			}
		case "olt":
			if oltNode == nil {
				oltNode = &base.Infra[i]
			}
		case "odc":
			odcNodes = append(odcNodes, &base.Infra[i])
		case "odp":
			odpNodes = append(odpNodes, &base.Infra[i])
		}
	}
	straight := func(from, to *nmInfra) []any {
		return []any{[]any{from.Lat, from.Lng}, []any{to.Lat, to.Lng}}
	}
	if routerNode != nil && oltNode != nil && !connected[oltNode.ID] {
		coords := straight(routerNode, oltNode)
		cables = append(cables, cableSegment{
			obj: cableObj("cable-backbone-core-olt",
				"BACKBONE: "+routerNode.Name+" ➔ "+oltNode.Name,
				"backbone", routerNode.ID, routerNode.Name, routerNode.Type,
				oltNode.ID, oltNode.Name, oltNode.Type, 48, "active",
				haversineRoundM(routerNode.Lat, routerNode.Lng,
					oltNode.Lat, oltNode.Lng), coords, nil, nil),
			typ: "backbone", status: "active", coreCapacity: 48,
			coords: coords,
		})
		connected[oltNode.ID] = true
	}
	for _, odc := range odcNodes {
		if connected[odc.ID] {
			continue
		}
		root := oltNode
		if root == nil {
			root = routerNode
		}
		if root == nil {
			continue
		}
		status := "offline"
		if odc.Status == "active" {
			status = "active"
		}
		coords := straight(root, odc)
		cables = append(cables, cableSegment{
			obj: cableObj("cable-backbone-odc-"+odc.ID,
				"FEEDER UTAMA: "+root.Name+" ➔ "+odc.Name,
				"backbone", root.ID, root.Name, root.Type,
				odc.ID, odc.Name, odc.Type, 24, status,
				haversineRoundM(root.Lat, root.Lng, odc.Lat, odc.Lng),
				coords, nil, nil),
			typ: "backbone", status: status, coreCapacity: 24,
			coords: coords,
		})
		connected[odc.ID] = true
	}
	for _, odp := range odpNodes {
		if connected[odp.ID] {
			continue
		}
		var candidate *nmInfra
		if len(odcNodes) > 0 {
			candidate = odcNodes[0]
		} else if oltNode != nil {
			candidate = oltNode
		} else {
			candidate = routerNode
		}
		if len(odcNodes) > 1 {
			minDist := math.Inf(1)
			for _, odc := range odcNodes {
				d := math.Pow(odc.Lat-odp.Lat, 2) +
					math.Pow(odc.Lng-odp.Lng, 2)
				if d < minDist {
					minDist = d
					candidate = odc
				}
			}
		}
		if candidate == nil {
			continue
		}
		status := "offline"
		if odp.Status == "active" {
			status = "active"
		}
		coords := straight(candidate, odp)
		cables = append(cables, cableSegment{
			obj: cableObj("cable-feeder-odp-"+odp.ID,
				"DISTRIBUSI: "+candidate.Name+" ➔ "+odp.Name,
				"feeder", candidate.ID, candidate.Name, candidate.Type,
				odp.ID, odp.Name, odp.Type, 16, status,
				haversineRoundM(candidate.Lat, candidate.Lng,
					odp.Lat, odp.Lng), coords, nil, nil),
			typ: "feeder", status: status, coreCapacity: 16,
			coords: coords,
		})
		connected[odp.ID] = true
	}

	for i := range base.Customers {
		cust := &base.Customers[i]
		if cust.OdpName == nil || *cust.OdpName == "" ||
			cust.Lat == nil || cust.Lng == nil {
			continue
		}
		var odp *nmInfra
		for j := range base.Infra {
			if JSLower(base.Infra[j].Name) == JSLower(*cust.OdpName) ||
				base.Infra[j].ID == *cust.OdpName {
				odp = &base.Infra[j]
				break
			}
		}
		if odp == nil {
			continue
		}
		path := roadBendedPolyline(coord{odp.Lat, odp.Lng},
			coord{*cust.Lat, *cust.Lng}, nil)
		status := "active"
		if !cust.Online {
			status = "offline"
		} else if cust.Optical != nil && *cust.Optical <= -25 {
			status = "warning"
		}
		color, weight := cableStyle(2, "drop", status)
		cables = append(cables, cableSegment{
			obj: cableObj("cable-drop-"+cust.ID,
				"DROP FIBER: "+odp.Name+" ➔ "+cust.Name,
				"drop", odp.ID, odp.Name, "odp",
				cust.ID, cust.Name, "customer", 2, status,
				polylineTotalMeters(path), path, &color, &weight),
			typ: "drop", status: status, coreCapacity: 2, coords: path,
		})
	}
	if cables == nil {
		cables = []cableSegment{}
	}
	return cables, base, nil
}

// Cables = GET /api/map/cables tanpa zoom sah.
func (s *MapReadStore) Cables(ctx context.Context) (*Obj, error) {
	cables, base, err := s.cableMapData(ctx, false)
	if err != nil {
		return nil, err
	}
	var totalLength, totalCores float64
	counts := map[string]int{}
	for _, c := range cables {
		if v, ok := c.obj.Get("estimatedLengthMeters"); ok {
			totalLength += JSNumberOf(v)
		}
		totalCores += float64(c.coreCapacity)
		counts[c.typ]++
		counts["status:"+c.status]++
	}
	objs := make([]*Obj, len(cables))
	for i, c := range cables {
		objs[i] = c.obj
	}
	summary := NewObj()
	summary.Set("totalSegments", len(cables))
	summary.Set("totalEstimatedLengthMeters", totalLength)
	summary.Set("totalBackboneSegments", counts["backbone"])
	summary.Set("totalFeederSegments", counts["feeder"])
	summary.Set("totalDistributionSegments", counts["distribution"])
	summary.Set("totalDropSegments", counts["drop"])
	summary.Set("totalCoreCapacity", totalCores)
	summary.Set("activeSegments", counts["status:active"])
	summary.Set("warningSegments", counts["status:warning"])
	// Legacy: status selain active/warning dihitung offline.
	summary.Set("offlineSegments",
		len(cables)-counts["status:active"]-counts["status:warning"])
	out := NewObj()
	out.Set("cables", objs)
	out.Set("summary", summary)
	out.Set("networkMapData", base.toObj())
	out.Set("dataSource", base.DataSrc)
	return out, nil
}

// BoundsQuery = parameter bounds zod bersama kabel/customers.
type BoundsQuery struct {
	MinLat, MaxLat, MinLng, MaxLng *float64
	South, North, West, East       *float64
	BBox                           *string
	Buffer                         float64
}

type resolvedBounds struct {
	minLat, maxLat, minLng, maxLng float64
	bufMinLat, bufMaxLat           float64
	bufMinLng, bufMaxLng           float64
	buffer                         float64
}

func (b *resolvedBounds) toObj() *Obj {
	o := NewObj()
	o.Set("minLat", b.minLat)
	o.Set("maxLat", b.maxLat)
	o.Set("minLng", b.minLng)
	o.Set("maxLng", b.maxLng)
	o.Set("bufferedMinLat", b.bufMinLat)
	o.Set("bufferedMaxLat", b.bufMaxLat)
	o.Set("bufferedMinLng", b.bufMinLng)
	o.Set("bufferedMaxLng", b.bufMaxLng)
	o.Set("buffer", b.buffer)
	return o
}

// resolveBounds = resolveViewportBounds persis.
func resolveBounds(q BoundsQuery) *resolvedBounds {
	minLat := firstPtr(q.MinLat, q.South)
	maxLat := firstPtr(q.MaxLat, q.North)
	minLng := firstPtr(q.MinLng, q.West)
	maxLng := firstPtr(q.MaxLng, q.East)
	if q.BBox != nil && *q.BBox != "" {
		parts := strings.Split(*q.BBox, ",")
		nums := make([]float64, len(parts))
		ok := len(parts) == 4
		for i, p := range parts {
			nums[i] = fase1.JSNumberString(fase1.JSTrim(p))
			if math.IsNaN(nums[i]) || math.IsInf(nums[i], 0) {
				ok = false
			}
		}
		if ok {
			minLng, minLat, maxLng, maxLat = &nums[0], &nums[1], &nums[2], &nums[3]
		}
	}
	if minLat == nil || maxLat == nil || minLng == nil || maxLng == nil {
		return nil
	}
	for _, v := range []*float64{minLat, maxLat, minLng, maxLng} {
		if math.IsNaN(*v) || math.IsInf(*v, 0) {
			return nil
		}
	}
	realMinLat := math.Min(*minLat, *maxLat)
	realMaxLat := math.Max(*minLat, *maxLat)
	realMinLng := math.Min(*minLng, *maxLng)
	realMaxLng := math.Max(*minLng, *maxLng)
	latSpan := math.Max(realMaxLat-realMinLat, 0.0001)
	lngSpan := math.Max(realMaxLng-realMinLng, 0.0001)
	return &resolvedBounds{
		minLat: realMinLat, maxLat: realMaxLat,
		minLng: realMinLng, maxLng: realMaxLng,
		bufMinLat: realMinLat - latSpan*q.Buffer,
		bufMaxLat: realMaxLat + latSpan*q.Buffer,
		bufMinLng: realMinLng - lngSpan*q.Buffer,
		bufMaxLng: realMaxLng + lngSpan*q.Buffer,
		buffer:    q.Buffer,
	}
}

func firstPtr(a, b *float64) *float64 {
	if a != nil {
		return a
	}
	return b
}

// CableZoomQuery = cableZoomQuerySchema hasil parse.
type CableZoomQuery struct {
	Zoom        float64
	Bounds      BoundsQuery
	Type        string
	Status      string
	IncludeDrop *bool
	ForceMock   bool
}

// CablesByZoom = getCablesByZoom + filterCablesByZoomAndLod.
func (s *MapReadStore) CablesByZoom(ctx context.Context, q CableZoomQuery) (*Obj, error) {
	cables, base, err := s.cableMapData(ctx, q.ForceMock)
	if err != nil {
		return nil, err
	}
	bounds := resolveBounds(q.Bounds)
	lod := "detail"
	if q.Zoom <= 11 {
		lod = "overview"
	} else if q.Zoom <= 14 {
		lod = "regional"
	}
	filtered := cables
	if q.Type != "" && q.Type != "all" {
		var next []cableSegment
		for _, c := range filtered {
			if c.typ == q.Type {
				next = append(next, c)
			}
		}
		filtered = next
	}
	if q.Status != "" && q.Status != "all" {
		var next []cableSegment
		for _, c := range filtered {
			if c.status == q.Status {
				next = append(next, c)
			}
		}
		filtered = next
	}
	{
		var next []cableSegment
		for _, c := range filtered {
			keep := false
			switch lod {
			case "overview":
				keep = c.typ == "backbone" ||
					(c.typ == "feeder" && c.coreCapacity >= 24) ||
					c.status == "offline" || c.status == "warning"
			case "regional":
				if c.typ == "drop" &&
					(q.IncludeDrop == nil || !*q.IncludeDrop) {
					keep = c.status == "offline" || c.status == "warning"
				} else {
					keep = true
				}
			default:
				keep = true
			}
			if keep {
				next = append(next, c)
			}
		}
		filtered = next
	}
	if bounds != nil {
		var next []cableSegment
		for _, c := range filtered {
			for _, p := range c.coords {
				arr, ok := p.([]any)
				if !ok || len(arr) < 2 {
					continue
				}
				lat, lng := JSNumberOf(arr[0]), JSNumberOf(arr[1])
				if lat >= bounds.bufMinLat && lat <= bounds.bufMaxLat &&
					lng >= bounds.bufMinLng && lng <= bounds.bufMaxLng {
					next = append(next, c)
					break
				}
			}
		}
		filtered = next
	}
	if filtered == nil {
		filtered = []cableSegment{}
	}
	counts := map[string]int{}
	objs := make([]*Obj, len(filtered))
	for i, c := range filtered {
		objs[i] = c.obj
		counts[c.typ]++
	}
	summary := NewObj()
	summary.Set("totalCables", len(cables))
	summary.Set("renderedCables", len(filtered))
	summary.Set("filteredByZoom", len(cables)-len(filtered))
	summary.Set("backboneCount", counts["backbone"])
	summary.Set("feederCount", counts["feeder"])
	summary.Set("distributionCount", counts["distribution"])
	summary.Set("dropCount", counts["drop"])
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("zoom", q.Zoom)
	out.Set("lodLevel", lod)
	out.Set("cables", objs)
	out.Set("summary", summary)
	out.Set("dataSource", base.DataSrc)
	return out, nil
}

// --- customers peta ---

type CustomerMapQuery struct {
	Status        string
	Odp, Region   *string
	Search, Q     *string
	RouterID      *string
	BillingStatus string
	OpticalStatus string
	Bounds        BoundsQuery
	Limit, Offset float64
}

type custMapRow struct {
	ID, Name, PPPoE, RouterID string
	RouterName                *string
	Address                   *string
	Lat, Lng                  *float64
	OdpName                   *string
	Billing                   string
	Optical                   *float64
	Online                    bool
	Updated                   time.Time
	OnuID                     *string
	OnuSerial                 *string
	OnuPon, OnuIdx            *int
	OnuRx                     *float64
}

func (s *MapReadStore) customerMapRows(ctx context.Context, geocodedOnly bool) ([]custMapRow, error) {
	q := `
		SELECT c.id::text, c.name, c.pppoe_username, c.router_id::text,
			r.name, c.address, c.latitude::float8, c.longitude::float8,
			c.odp_name, ` + effBillingSQL + `, c.optical_power::float8,
			c.is_online, c.last_updated_at,
			o.id::text, o.serial_number, o.pon_index, o.onu_index,
			o.rx_power::float8
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		LEFT JOIN olt_onus o ON o.customer_id = c.id`
	if geocodedOnly {
		q += ` WHERE c.latitude IS NOT NULL AND c.longitude IS NOT NULL`
	}
	q += ` ORDER BY c.name ASC`
	rows, err := s.pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []custMapRow{}
	for rows.Next() {
		var r custMapRow
		if err := rows.Scan(&r.ID, &r.Name, &r.PPPoE, &r.RouterID,
			&r.RouterName, &r.Address, &r.Lat, &r.Lng, &r.OdpName,
			&r.Billing, &r.Optical, &r.Online, &r.Updated,
			&r.OnuID, &r.OnuSerial, &r.OnuPon, &r.OnuIdx, &r.OnuRx); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (r *custMapRow) billingOrLunas() string {
	if r.Billing == "" {
		return "lunas"
	}
	return r.Billing
}

func (s *MapReadStore) custMapItem(r *custMapRow) *Obj {
	o := NewObj()
	o.Set("id", r.ID)
	o.Set("name", r.Name)
	o.Set("pppoeUsername", r.PPPoE)
	o.Set("routerId", r.RouterID)
	o.Set("routerName", r.RouterName)
	o.Set("address", r.Address)
	o.Set("latitude", r.Lat)
	o.Set("longitude", r.Lng)
	o.Set("odpName", r.OdpName)
	o.Set("billingStatus", r.billingOrLunas())
	o.Set("opticalPower", r.Optical)
	o.Set("isOnline", r.Online)
	// lastUpdatedAt notNull di skema; legacy ?? now tak terjangkau.
	o.Set("lastUpdatedAt", fase1.FormatISOms(r.Updated))
	if r.OnuSerial != nil && *r.OnuSerial != "" {
		// Mapper daftar/viewport legacy (getGeocodedCustomers):
		// onuDetails TANPA id. id hanya di mapper detail
		// (CustomerMapDetail di bawah) — jangan disamakan.
		onu := NewObj()
		onu.Set("serialNumber", r.OnuSerial)
		onu.Set("ponIndex", r.OnuPon)
		onu.Set("onuIndex", r.OnuIdx)
		onu.Set("opticalLevel", r.OnuRx)
		o.Set("onuDetails", onu)
	} else {
		o.Set("onuDetails", nil)
	}
	return o
}

func filterCustomerMapRows(rows []custMapRow, q CustomerMapQuery) []custMapRow {
	out := rows
	if q.Status != "" && q.Status != "all" {
		var next []custMapRow
		for _, r := range out {
			keep := false
			switch q.Status {
			case "online":
				keep = r.Online
			case "offline":
				keep = !r.Online
			case "weak":
				keep = r.Optical != nil && *r.Optical <= -24.5
			case "warning":
				keep = r.Optical != nil && *r.Optical > -24.5 && *r.Optical <= -23
			case "normal":
				keep = r.Optical != nil && *r.Optical > -23
			case "isolir":
				keep = r.billingOrLunas() == "isolir"
			case "geocoded":
				keep = r.Lat != nil && r.Lng != nil
			}
			if keep {
				next = append(next, r)
			}
		}
		out = next
	}
	if q.BillingStatus != "" && q.BillingStatus != "all" {
		var next []custMapRow
		for _, r := range out {
			if r.billingOrLunas() == q.BillingStatus {
				next = append(next, r)
			}
		}
		out = next
	}
	if q.OpticalStatus != "" && q.OpticalStatus != "all" {
		var next []custMapRow
		for _, r := range out {
			if r.Optical == nil {
				continue
			}
			keep := false
			switch q.OpticalStatus {
			case "critical":
				keep = *r.Optical <= -24.5
			case "warning":
				keep = *r.Optical > -24.5 && *r.Optical <= -23
			case "normal":
				keep = *r.Optical > -23
			}
			if keep {
				next = append(next, r)
			}
		}
		out = next
	}
	odpFilter := q.Odp
	if odpFilter == nil {
		odpFilter = q.Region
	}
	if odpFilter != nil && *odpFilter != "" {
		needle := JSLower(*odpFilter)
		var next []custMapRow
		for _, r := range out {
			if r.OdpName != nil && strings.Contains(JSLower(*r.OdpName), needle) {
				next = append(next, r)
			}
		}
		out = next
	}
	search := q.Search
	if search == nil {
		search = q.Q
	}
	if search != nil && *search != "" {
		needle := JSLower(*search)
		var next []custMapRow
		for _, r := range out {
			addr := ""
			if r.Address != nil {
				addr = *r.Address
			}
			if strings.Contains(JSLower(r.Name), needle) ||
				strings.Contains(JSLower(r.PPPoE), needle) ||
				strings.Contains(JSLower(addr), needle) {
				next = append(next, r)
			}
		}
		out = next
	}
	if q.RouterID != nil && *q.RouterID != "" {
		var next []custMapRow
		for _, r := range out {
			if r.RouterID == *q.RouterID {
				next = append(next, r)
			}
		}
		out = next
	}
	if bounds := resolveBounds(q.Bounds); bounds != nil {
		var next []custMapRow
		for _, r := range out {
			if r.Lat == nil || r.Lng == nil {
				continue
			}
			if *r.Lat >= bounds.bufMinLat && *r.Lat <= bounds.bufMaxLat &&
				*r.Lng >= bounds.bufMinLng && *r.Lng <= bounds.bufMaxLng {
				next = append(next, r)
			}
		}
		out = next
	}
	if out == nil {
		out = []custMapRow{}
	}
	return out
}

func customerMapSummary(rows []custMapRow) (total, online, offline, weak, isolir int) {
	total = len(rows)
	for _, r := range rows {
		if r.Online {
			online++
		} else {
			offline++
		}
		if r.Optical != nil && *r.Optical <= -24.5 {
			weak++
		}
		if r.billingOrLunas() == "isolir" {
			isolir++
		}
	}
	return
}

// CustomersMap = getCustomersForMap; viewport=true bentuk viewport.
func (s *MapReadStore) CustomersMap(ctx context.Context, q CustomerMapQuery, viewport bool) (*Obj, error) {
	rows, err := s.customerMapRows(ctx, true)
	if err != nil {
		return nil, err
	}
	filtered := filterCustomerMapRows(rows, q)
	total, online, offline, weak, isolir := customerMapSummary(rows)
	limit := int(q.Limit)
	offset := int(q.Offset)
	sliced := filtered
	if offset > len(sliced) {
		sliced = []custMapRow{}
	} else {
		sliced = sliced[offset:]
	}
	if limit < len(sliced) {
		sliced = sliced[:limit]
	}
	data := make([]*Obj, len(sliced))
	for i := range sliced {
		data[i] = s.custMapItem(&sliced[i])
	}
	summary := NewObj()
	if viewport {
		summary.Set("totalInViewport", len(data))
		summary.Set("totalGeocoded", total)
		summary.Set("onlineCount", online)
		summary.Set("offlineCount", offline)
		summary.Set("weakOpticalCount", weak)
		summary.Set("isolirCount", isolir)
		if bounds := resolveBounds(q.Bounds); bounds != nil {
			summary.Set("bounds", bounds.toObj())
		} else {
			summary.Set("bounds", nil)
		}
	} else {
		summary.Set("totalGeocoded", total)
		summary.Set("onlineCount", online)
		summary.Set("offlineCount", offline)
		summary.Set("weakOpticalCount", weak)
		summary.Set("isolirCount", isolir)
		summary.Set("filteredCount", len(filtered))
		summary.Set("limit", q.Limit)
		summary.Set("offset", q.Offset)
	}
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	out.Set("summary", summary)
	out.Set("dataSource", dataSourceObj("PostgreSQL Live", true, s.now()))
	return out, nil
}

// CustomerMapDetail = getCustomerMapDetail; nil bila tidak ketemu.
func (s *MapReadStore) CustomerMapDetail(ctx context.Context, id string) (*Obj, error) {
	// Dua parameter bernilai sama untuk varian UUID: satu
	// parameter tidak bisa sekaligus uuid dan text di prepared
	// statement pgx/PG (PrepareError -> 500; gerbang korpus B1).
	cond := `c.pppoe_username = $1`
	args := []any{id}
	if looseUUIDRe.MatchString(id) {
		cond = `(c.id = $1::uuid OR c.pppoe_username = $2)`
		args = []any{id, id}
	}
	row := s.pool.QueryRow(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username, c.router_id::text,
			r.name, c.address, c.latitude::float8, c.longitude::float8,
			c.odp_name, `+effBillingSQL+`, c.optical_power::float8,
			c.is_online, c.last_updated_at,
			o.id::text, o.serial_number, o.pon_index, o.onu_index,
			o.rx_power::float8, o.tx_power::float8,
			o.attenuation::float8, o.status, o.model,
			olt.id::text, olt.name,
			COALESCE((SELECT array_agg(bp.phone ORDER BY
					(bp.role = 'member'), bp.created_at, bp.phone)
				FROM bot_phones bp WHERE bp.customer_id = c.id),
				ARRAY[]::text[])
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		LEFT JOIN olt_onus o ON o.customer_id = c.id
		LEFT JOIN olts olt ON olt.id = o.olt_id
		WHERE `+cond+`
		LIMIT 1`, args...)
	var r custMapRow
	var tx, att *float64
	var onuStatus, onuModel, oltID, oltName *string
	var phones []string
	err := row.Scan(&r.ID, &r.Name, &r.PPPoE, &r.RouterID, &r.RouterName,
		&r.Address, &r.Lat, &r.Lng, &r.OdpName, &r.Billing, &r.Optical,
		&r.Online, &r.Updated, &r.OnuID, &r.OnuSerial, &r.OnuPon,
		&r.OnuIdx, &r.OnuRx, &tx, &att, &onuStatus, &onuModel,
		&oltID, &oltName, &phones)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	data := NewObj()
	data.Set("id", r.ID)
	data.Set("name", r.Name)
	data.Set("pppoeUsername", r.PPPoE)
	if phones == nil {
		phones = []string{}
	}
	data.Set("phones", phones)
	data.Set("routerId", r.RouterID)
	data.Set("routerName", r.RouterName)
	data.Set("address", r.Address)
	data.Set("latitude", r.Lat)
	data.Set("longitude", r.Lng)
	data.Set("odpName", r.OdpName)
	data.Set("billingStatus", r.billingOrLunas())
	data.Set("opticalPower", r.Optical)
	data.Set("isOnline", r.Online)
	data.Set("lastUpdatedAt", fase1.FormatISOms(r.Updated))
	if r.OnuSerial != nil && *r.OnuSerial != "" {
		// Mapper detail legacy memang memuat onuDetails.id
		// (beda dari daftar/viewport di custMapItem).
		onu := NewObj()
		onu.Set("id", r.OnuID)
		onu.Set("serialNumber", r.OnuSerial)
		onu.Set("ponIndex", r.OnuPon)
		onu.Set("onuIndex", r.OnuIdx)
		onu.Set("opticalLevel", r.OnuRx)
		onu.Set("txPower", tx)
		onu.Set("attenuation", att)
		onu.Set("status", onuStatus)
		onu.Set("model", onuModel)
		onu.Set("oltId", oltID)
		onu.Set("oltName", oltName)
		data.Set("onuDetails", onu)
	} else {
		data.Set("onuDetails", nil)
	}
	ds := dataSourceObj("PostgreSQL Live", true, s.now())
	data.Set("dataSource", ds)
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	out.Set("dataSource", ds)
	return out, nil
}

// CustomerLocation = GET customers/[id]/location (id tanpa trim).
func (s *MapReadStore) CustomerLocation(ctx context.Context, id string) (*Obj, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id::text, name, pppoe_username, latitude::float8,
			longitude::float8, odp_name, address
		FROM customers WHERE id = $1::uuid LIMIT 1`, id)
	var cid, name, pppoe string
	var lat, lng *float64
	var odp, addr *string
	err := row.Scan(&cid, &name, &pppoe, &lat, &lng, &odp, &addr)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	data := NewObj()
	data.Set("id", cid)
	data.Set("name", name)
	data.Set("pppoeUsername", pppoe)
	data.Set("latitude", lat)
	data.Set("longitude", lng)
	data.Set("odpName", odp)
	data.Set("address", addr)
	out := NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	return out, nil
}
