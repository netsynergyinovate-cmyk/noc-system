package store

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 8 peta baca 6 GET Jalur A, flag GO_PETA_READ (proxy Next,
// bawaan mati literal "1"). Guard sesi-saja 6/6 paritas (Q1
// blocker flag: detail billing/invoice/alert + data massal ke
// user/api-key read). Dataset pusat dibaca tabel langsung order
// PK ASC persis fetchDataset in-process (JSON round-trip: Date ->
// ISO ms); kolom rahasia (passwordEnc, phone runsnet) tidak
// pernah dibaca. GET devices/{id}/olt MENULIS lewat VLAN traffic
// (peta_vlan.go, Q2). Error terklasifikasi NOT_FOUND/CONFLICT/
// UPSTREAM_ERROR bentuk bersarang; kegagalan per bagian detail/OLT
// masuk unavailable[] 200. Env tile dibaca per request; center/
// zoom ditangkap konstruksi (legacy modul-load, Q7).
// hasCentralApiKey:true hardcode persis legacy.

type RouterReader interface {
	Read(ctx context.Context, routerID, restPath string, query url.Values) ([]byte, error)
}

type PetaReadStore struct {
	pool       *pgxpool.Pool
	router     RouterReader
	httpClient *http.Client
	centerLat  float64
	centerLng  float64
	centerZoom float64
	now        func() time.Time
	vlan       *vlanState
}

func NewPetaReadStore(pool *pgxpool.Pool, router RouterReader) *PetaReadStore {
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
	return &PetaReadStore{pool: pool, router: router, centerLat: lat,
		centerLng: lng, centerZoom: zoom, now: time.Now,
		vlan: newVlanState()}
}

func (s *PetaReadStore) SetNow(now func() time.Time) { s.now = now }
func (s *PetaReadStore) SetHTTPClient(c *http.Client) {
	s.httpClient = c
}

// PetaError = ClassifiedCentralApiError -> ApiError bersarang.
type PetaError struct {
	Status  int
	Code    string
	Message string
}

func (e *PetaError) Error() string { return e.Message }

var (
	errPetaCustomerNotFound = &PetaError{404, "NOT_FOUND",
		"Pelanggan tidak ditemukan."}
	errPetaDeviceNotFound = &PetaError{404, "NOT_FOUND",
		"Perangkat tidak ditemukan."}
)

var petaUUIDRe = regexp.MustCompile(
	`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Config = GET /api/peta/config (tanpa bungkus).
func (s *PetaReadStore) Config() *Obj {
	type preset struct {
		satellite, streets, subdomains, attribution string
		maxNative                                   int
	}
	presets := map[string]preset{
		"google": {
			"https://mt{s}.google.com/vt/lyrs=s&x={x}&y={y}&z={z}",
			"https://mt{s}.google.com/vt/lyrs=m&x={x}&y={y}&z={z}",
			"0123",
			"Citra &copy; Google (endpoint tile tidak resmi, dapat diblokir sewaktu-waktu)",
			20},
		"esri": {
			"https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}",
			"https://server.arcgisonline.com/ArcGIS/rest/services/World_Street_Map/MapServer/tile/{z}/{y}/{x}",
			"",
			`&copy; <a href="https://www.esri.com/">Esri</a> &mdash; Sumber: Esri, Maxar, Earthstar Geographics, USGS`,
			19},
		"carto": {
			"https://{s}.basemaps.cartocdn.com/rastertiles/voyager/{z}/{x}/{y}{r}.png",
			"https://{s}.basemaps.cartocdn.com/rastertiles/voyager/{z}/{x}/{y}{r}.png",
			"abcd",
			`&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> &copy; <a href="https://carto.com/attributions">CARTO</a>`,
			20},
		"osm": {
			"https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png",
			"https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png",
			"abc",
			`&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors`,
			19},
	}
	provider := JSLower(fase1.JSTrim(
		envOr("NEXT_PUBLIC_TILE_PROVIDER", "google")))
	p, ok := presets[provider]
	if !ok {
		provider = "google"
		p = presets[provider]
	}
	out := NewObj()
	out.Set("tileProvider", provider)
	out.Set("tileUrl", envOr("NEXT_PUBLIC_TILE_URL", p.satellite))
	out.Set("streetsTileUrl",
		envOr("NEXT_PUBLIC_TILE_URL_STREETS", p.streets))
	out.Set("tileSubdomains", p.subdomains)
	out.Set("tileAttribution", p.attribution)
	out.Set("defaultCenter", []any{s.centerLat, s.centerLng})
	out.Set("defaultZoom", s.centerZoom)
	out.Set("maxNativeZoom", p.maxNative)
	out.Set("maxZoom", 22)
	out.Set("dataSource", "central-api")
	out.Set("hasCentralApiKey", true)
	out.Set("routeSampleIntervalM", 50)
	out.Set("snapToleranceM", 30)
	return out
}

// --- data lokal ---

type localParts struct {
	customers []*Obj
	devices   []*Obj
	routes    []*Obj
	segments  []*Obj
	// status pelanggan lokal untuk connectionStatus segmen
	custStatus map[string]string
}

func (s *PetaReadStore) localData(ctx context.Context) (*localParts, error) {
	parts := &localParts{custStatus: map[string]string{}}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, customer_number, address, region, status,
			billing_status, latitude, longitude, package_plan,
			monthly_fee, optical_power, onu_serial, cpe_ssid, cpe_ip,
			cpe_hosts, odp_id, odp_port
		FROM map_customers ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, name, address, region string
		var custNum, status, billing, pkg, onuSerial, cpeSsid, cpeIp,
			odpID *string
		var lat, lng, optical *float64
		var monthlyFee, cpeHosts, odpPort *int
		if err := rows.Scan(&id, &name, &custNum, &address, &region,
			&status, &billing, &lat, &lng, &pkg, &monthlyFee, &optical,
			&onuSerial, &cpeSsid, &cpeIp, &cpeHosts, &odpID,
			&odpPort); err != nil {
			rows.Close()
			return nil, err
		}
		st := "unknown"
		if status != nil && *status != "" {
			st = *status
		}
		parts.custStatus[id] = st
		bs := "unknown"
		if billing != nil && *billing != "" {
			bs = *billing
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("customerNumber", custNum)
		o.Set("address", address)
		o.Set("region", region)
		o.Set("status", st)
		o.Set("billingStatus", bs)
		o.Set("latitude", lat)
		o.Set("longitude", lng)
		o.Set("packagePlan", pkg)
		o.Set("monthlyFee", monthlyFee)
		if optical != nil {
			o.Set("opticalPower", *optical)
		}
		if onuSerial != nil {
			o.Set("onuSerial", *onuSerial)
		}
		if cpeSsid != nil {
			o.Set("cpeSsid", *cpeSsid)
		}
		if cpeIp != nil {
			o.Set("cpeIp", *cpeIp)
		}
		hosts := 0
		if cpeHosts != nil {
			hosts = *cpeHosts
		}
		o.Set("cpeHosts", hosts)
		o.Set("odpId", odpID)
		o.Set("odpPort", odpPort)
		parts.customers = append(parts.customers, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	devRows, err := s.pool.Query(ctx, `
		SELECT id::text, name, type, latitude, longitude, capacity,
			status, parent_device_id, notes, splitter_ratio,
			splitter_tap, central_olt_id, odc_port
		FROM map_devices ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	for devRows.Next() {
		var id, name, typ, status string
		var lat, lng float64
		var capacity int
		var parent, notes, centralOlt *string
		var ratio, tap, odcPort *int
		if err := devRows.Scan(&id, &name, &typ, &lat, &lng, &capacity,
			&status, &parent, &notes, &ratio, &tap, &centralOlt,
			&odcPort); err != nil {
			devRows.Close()
			return nil, err
		}
		if typ == "" {
			typ = "odp"
		}
		if status == "" {
			status = "normal"
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("type", typ)
		o.Set("latitude", lat)
		o.Set("longitude", lng)
		o.Set("capacity", capacity)
		o.Set("status", status)
		o.Set("parentDeviceId", parent)
		o.Set("notes", notes)
		o.Set("splitterRatio", ratio)
		o.Set("splitterTap", tap)
		if centralOlt != nil && *centralOlt != "" {
			co := NewObj()
			co.Set("id", *centralOlt)
			co.Set("name", "")
			o.Set("centralOlt", co)
		}
		o.Set("odcPort", odcPort)
		count := 0
		for _, c := range parts.customers {
			if v, ok := c.Get("odpId"); ok && v != nil &&
				JSString(v) == id {
				count++
			}
		}
		o.Set("connectedCustomersCount", count)
		parts.devices = append(parts.devices, o)
	}
	devRows.Close()
	if err := devRows.Err(); err != nil {
		return nil, err
	}

	routeRows, err := s.pool.Query(ctx, `
		SELECT id::text, code, name, cable_type, fiber_capacity,
			from_device_id, to_device_id, sampling_interval_m,
			total_length_m, created_at, color
		FROM cable_routes ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	for routeRows.Next() {
		var id, code, name, cableType, from string
		var to, color *string
		var fiber, sampling int
		var total float64
		var created time.Time
		if err := routeRows.Scan(&id, &code, &name, &cableType, &fiber,
			&from, &to, &sampling, &total, &created, &color); err != nil {
			routeRows.Close()
			return nil, err
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("code", code)
		o.Set("name", name)
		o.Set("cableType", cableType)
		o.Set("fiberCapacity", fiber)
		o.Set("fromDeviceId", from)
		o.Set("toDeviceId", to)
		o.Set("samplingIntervalM", sampling)
		o.Set("totalLengthM", total)
		o.Set("createdAt", fase1.FormatISOms(created))
		o.Set("color", color)
		parts.routes = append(parts.routes, o)
	}
	routeRows.Close()
	if err := routeRows.Err(); err != nil {
		return nil, err
	}

	segRows, err := s.pool.Query(ctx, `
		SELECT id::text, route_id::text, from_device_id, to_device_id,
			customer_id, sequence, geometry, length_m, snapped,
			snap_provider, snap_tolerance_m, snapped_at
		FROM cable_segments ORDER BY sequence ASC`)
	if err != nil {
		return nil, err
	}
	type segRaw struct {
		obj        *Obj
		id         string
		customerID *string
	}
	var segs []segRaw
	for segRows.Next() {
		var id, routeID, from string
		var to, custID, snapProvider *string
		var seq, tolerance int
		var geomRaw []byte
		var length float64
		var snapped bool
		var snappedAt *time.Time
		if err := segRows.Scan(&id, &routeID, &from, &to, &custID, &seq,
			&geomRaw, &length, &snapped, &snapProvider, &tolerance,
			&snappedAt); err != nil {
			segRows.Close()
			return nil, err
		}
		var geometry any
		if geomRaw != nil {
			v, err := ParseJSJSON(geomRaw)
			if err != nil {
				segRows.Close()
				return nil, err
			}
			geometry = v
		}
		if !JSTruthy(geometry) {
			geometry = []any{}
		}
		conn := "unknown"
		if custID != nil {
			switch parts.custStatus[*custID] {
			case "isolir", "loss", "terhubung", "lemah", "offline":
				conn = parts.custStatus[*custID]
			}
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("routeId", routeID)
		o.Set("fromDeviceId", from)
		o.Set("toDeviceId", to)
		o.Set("customerId", custID)
		o.Set("sequence", seq)
		o.Set("geometry", geometry)
		o.Set("lengthM", length)
		o.Set("snapped", snapped)
		o.Set("snapProvider", snapProvider)
		o.Set("snapToleranceM", tolerance)
		if snapped && snappedAt != nil {
			o.Set("snappedAt", fase1.FormatISOms(*snappedAt))
		} else {
			o.Set("snappedAt", nil)
		}
		o.Set("connectionStatus", conn)
		segs = append(segs, segRaw{o, id, custID})
	}
	segRows.Close()
	if err := segRows.Err(); err != nil {
		return nil, err
	}

	sampleRows, err := s.pool.Query(ctx, `
		SELECT id::text, segment_id::text, sequence, latitude,
			longitude, cumulative_m
		FROM cable_segment_samples ORDER BY sequence ASC`)
	if err != nil {
		return nil, err
	}
	bySegment := map[string][]*Obj{}
	for sampleRows.Next() {
		var id, segID string
		var seq int
		var lat, lng, cum float64
		if err := sampleRows.Scan(&id, &segID, &seq, &lat, &lng,
			&cum); err != nil {
			sampleRows.Close()
			return nil, err
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("segmentId", segID)
		o.Set("sequence", seq)
		o.Set("latitude", lat)
		o.Set("longitude", lng)
		o.Set("cumulativeM", cum)
		bySegment[segID] = append(bySegment[segID], o)
	}
	sampleRows.Close()
	if err := sampleRows.Err(); err != nil {
		return nil, err
	}
	for _, seg := range segs {
		samples := bySegment[seg.id]
		if samples == nil {
			samples = []*Obj{}
		}
		seg.obj.Set("samples", samples)
		parts.segments = append(parts.segments, seg.obj)
	}
	if parts.customers == nil {
		parts.customers = []*Obj{}
	}
	if parts.devices == nil {
		parts.devices = []*Obj{}
	}
	if parts.routes == nil {
		parts.routes = []*Obj{}
	}
	if parts.segments == nil {
		parts.segments = []*Obj{}
	}
	return parts, nil
}

// --- override ---

type petaOverride struct {
	entityType, entityID string
	lat, lng             *float64
	parentDeviceID       *string
	parentCleared        bool
	notes, name          *string
	odpPort              *int
	splitterRatio        *int
	splitterTap          *int
	odcPort              *int
	deviceType           *string
	centralOltID         *string
	hidden               bool
}

func (s *PetaReadStore) overrides(ctx context.Context) ([]petaOverride, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT entity_type, entity_id, latitude, longitude,
			parent_device_id, parent_cleared, notes, odp_port,
			splitter_ratio, splitter_tap, odc_port, device_type, name,
			central_olt_id, hidden FROM map_overrides`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []petaOverride
	for rows.Next() {
		var o petaOverride
		if err := rows.Scan(&o.entityType, &o.entityID, &o.lat, &o.lng,
			&o.parentDeviceID, &o.parentCleared, &o.notes, &o.odpPort,
			&o.splitterRatio, &o.splitterTap, &o.odcPort, &o.deviceType,
			&o.name, &o.centralOltID, &o.hidden); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// --- dataset pusat ---

type centralCustomer struct {
	id, name, pppoe, billing string
	address                  *string
	lat, lng, optical        *float64
	odpName                  *string
	isolirRouter             *bool
	online                   bool
	routerID                 *string
	updated                  time.Time
}

func (s *PetaReadStore) centralCustomers(ctx context.Context) ([]centralCustomer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, pppoe_username, address,
			latitude::float8, longitude::float8, odp_name,
			billing_status, isolir_router, optical_power::float8,
			is_online, router_id::text, last_updated_at
		FROM customers ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []centralCustomer
	for rows.Next() {
		var c centralCustomer
		if err := rows.Scan(&c.id, &c.name, &c.pppoe, &c.address,
			&c.lat, &c.lng, &c.odpName, &c.billing, &c.isolirRouter,
			&c.optical, &c.online, &c.routerID, &c.updated); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type centralOnu struct {
	id, oltID, status string
	pon, onu          int
	serial, customer  *string
	rx, tx, att       *float64
	model, desc       *string
	captured          time.Time
}

func (s *PetaReadStore) centralOnus(ctx context.Context) ([]centralOnu, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, olt_id::text, pon_index, onu_index,
			serial_number, customer_id::text, rx_power::float8,
			tx_power::float8, attenuation::float8, status, model,
			description, captured_at
		FROM olt_onus ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []centralOnu
	for rows.Next() {
		var o centralOnu
		if err := rows.Scan(&o.id, &o.oltID, &o.pon, &o.onu, &o.serial,
			&o.customer, &o.rx, &o.tx, &o.att, &o.status, &o.model,
			&o.desc, &o.captured); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

type centralOlt struct {
	id, name   string
	host       *string
	brand      string
	status     string
	lastSeenAt *time.Time
}

func (s *PetaReadStore) centralOlts(ctx context.Context) ([]centralOlt, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, host, brand, status, last_seen_at
		FROM olts ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []centralOlt
	for rows.Next() {
		var o centralOlt
		if err := rows.Scan(&o.id, &o.name, &o.host, &o.brand, &o.status,
			&o.lastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

type centralPonPort struct {
	oltID    string
	pon      int
	rx, tx   *float64
	onuCount int
	captured time.Time
}

func (s *PetaReadStore) centralPonPorts(ctx context.Context) ([]centralPonPort, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT olt_id::text, pon_index, rx_power::float8,
			tx_power::float8, onu_online_count, captured_at
		FROM olt_pon_ports ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []centralPonPort
	for rows.Next() {
		var p centralPonPort
		if err := rows.Scan(&p.oltID, &p.pon, &p.rx, &p.tx, &p.onuCount,
			&p.captured); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// mapData = getMapData (lokal -> timestamp -> override -> pusat ->
// merge). Error pusat -> UPSTREAM_ERROR 502; lokal/override naik.
func (s *PetaReadStore) mapData(ctx context.Context) (*Obj, error) {
	local, err := s.localData(ctx)
	if err != nil {
		return nil, err
	}
	lastUpdated := fase1.FormatISOms(s.now())
	overrides, err := s.overrides(ctx)
	if err != nil {
		return nil, err
	}
	oltLinks := map[string]string{}
	for _, o := range overrides {
		if o.entityType == "device" && o.centralOltID != nil &&
			*o.centralOltID != "" {
			oltLinks[o.entityID] = *o.centralOltID
		}
	}
	central, err := s.centralParts(ctx, oltLinks)
	if err != nil {
		return nil, &PetaError{502, "UPSTREAM_ERROR",
			"Gagal memuat data peta dari database NOC."}
	}
	merged := mergePetaData(central, local, overrides)
	merged.Set("source", "central-api")
	merged.Set("lastUpdated", lastUpdated)
	return merged, nil
}

// Data = GET /api/peta/data.
func (s *PetaReadStore) Data(ctx context.Context) (*Obj, error) {
	data, err := s.mapData(ctx)
	if err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("data", data)
	return out, nil
}

type petaParts struct {
	customers []*Obj
	devices   []*Obj
	routes    []*Obj
	segments  []*Obj
}

func (s *PetaReadStore) centralParts(ctx context.Context, oltLinks map[string]string) (*petaParts, error) {
	customers, err := s.centralCustomers(ctx)
	if err != nil {
		return nil, err
	}
	infra, err := queryMapInfraRows(ctx, s.pool, false)
	if err != nil {
		return nil, err
	}
	// Dataset infra order PK id ASC (bukan urutan PG bebas).
	sort.SliceStable(infra, func(i, j int) bool {
		return infra[i].ID < infra[j].ID
	})
	type cable struct {
		id, name, sourceID, targetType, cableType string
		targetID                                  *string
		core                                      int
		polyline                                  any
	}
	var cables []cable
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, source_id, target_id, target_type, cable_type,
			core_capacity, polyline FROM network_cables ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c cable
		var polyRaw []byte
		if err := rows.Scan(&c.id, &c.name, &c.sourceID, &c.targetID,
			&c.targetType, &c.cableType, &c.core, &polyRaw); err != nil {
			rows.Close()
			return nil, err
		}
		if polyRaw != nil {
			v, err := ParseJSJSON(polyRaw)
			if err != nil {
				rows.Close()
				return nil, err
			}
			c.polyline = v
		}
		cables = append(cables, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	onus, err := s.centralOnus(ctx)
	if err != nil {
		return nil, err
	}
	olts, err := s.centralOlts(ctx)
	if err != nil {
		return nil, err
	}
	ports, err := s.centralPonPorts(ctx)
	if err != nil {
		return nil, err
	}
	packageByCust := map[string]*string{}
	billingRows, err := s.pool.Query(ctx, `
		SELECT cust_id, service_profile FROM runsnet_customers
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	for billingRows.Next() {
		var custID string
		var profile *string
		if err := billingRows.Scan(&custID, &profile); err != nil {
			billingRows.Close()
			return nil, err
		}
		packageByCust[custID] = profile
	}
	billingRows.Close()
	if err := billingRows.Err(); err != nil {
		return nil, err
	}

	oltByHost := map[string]*centralOlt{}
	for i := range olts {
		if olts[i].host != nil && *olts[i].host != "" {
			oltByHost[fase1.JSTrim(*olts[i].host)] = &olts[i]
		}
	}
	deviceType := map[string]string{
		"router": "server", "olt": "server", "server": "server",
		"odc": "odc", "odp": "odp", "pole": "pole",
	}
	deviceStatus := map[string]string{
		"active": "normal", "maintenance": "warning",
		"inactive": "offline",
	}
	parts := &petaParts{}
	for _, d := range infra {
		typ, ok := deviceType[d.Type]
		if !ok {
			continue
		}
		status, ok := deviceStatus[d.Status]
		if !ok {
			status = "normal"
		}
		capacity := 0
		if d.Capacity != nil {
			capacity = *d.Capacity
		}
		o := NewObj()
		o.Set("id", d.ID)
		o.Set("name", d.Name)
		o.Set("type", typ)
		o.Set("latitude", d.Lat)
		o.Set("longitude", d.Lng)
		o.Set("capacity", capacity)
		o.Set("status", status)
		o.Set("parentDeviceId", d.ParentID)
		o.Set("notes", d.Description)
		var olt *centralOlt
		if d.Host != nil && *d.Host != "" {
			olt = oltByHost[fase1.JSTrim(*d.Host)]
		}
		if olt == nil {
			if linkID, ok := oltLinks[d.ID]; ok {
				for i := range olts {
					if olts[i].id == linkID {
						olt = &olts[i]
						break
					}
				}
			}
		}
		if olt != nil {
			var oltPorts []centralPonPort
			for _, p := range ports {
				if p.oltID == olt.id {
					oltPorts = append(oltPorts, p)
				}
			}
			sort.SliceStable(oltPorts, func(i, j int) bool {
				return oltPorts[i].pon < oltPorts[j].pon
			})
			ponObjs := make([]*Obj, len(oltPorts))
			for i, p := range oltPorts {
				po := NewObj()
				po.Set("ponIndex", p.pon)
				po.Set("onuOnline", p.onuCount)
				po.Set("rxPower", p.rx)
				ponObjs[i] = po
			}
			o.Set("ponPorts", ponObjs)
			co := NewObj()
			co.Set("id", olt.id)
			co.Set("name", olt.name)
			o.Set("centralOlt", co)
		}
		parts.devices = append(parts.devices, o)
	}

	odpIDByName := map[string]string{}
	for _, d := range infra {
		if d.Type == "odp" {
			odpIDByName[JSLower(fase1.JSTrim(d.Name))] = d.ID
		}
	}
	onuByCustomer := map[string]*centralOnu{}
	for i := range onus {
		if onus[i].customer != nil && *onus[i].customer != "" {
			onuByCustomer[*onus[i].customer] = &onus[i]
		}
	}
	oltName := map[string]string{}
	for _, o := range olts {
		oltName[o.id] = o.name
	}
	for _, c := range customers {
		onu := onuByCustomer[c.id]
		status := "offline"
		isolir := c.billing == "isolir"
		if c.isolirRouter != nil {
			isolir = *c.isolirRouter
		}
		// Status real 27 Des 2026: isolir (router/billing) >
		// loss (ONU LOS) > offline (PPPoE putus) > lemah
		// (online Rx <= -26) > terhubung normal.
		opticalEarly := c.optical
		if opticalEarly == nil && onu != nil {
			opticalEarly = onu.rx
		}
		switch {
		case isolir:
			status = "isolir"
		case onu != nil && onu.status == "los":
			status = "loss"
		case !c.online:
			status = "offline"
		case opticalEarly != nil && *opticalEarly <= -26:
			status = "lemah"
		default:
			status = "terhubung"
		}
		o := NewObj()
		o.Set("id", c.id)
		o.Set("name", c.name)
		o.Set("customerNumber", c.pppoe)
		addr := ""
		if c.address != nil {
			addr = *c.address
		}
		o.Set("address", addr)
		o.Set("region", "")
		o.Set("status", status)
		o.Set("billingStatus", c.billing)
		o.Set("latitude", c.lat)
		o.Set("longitude", c.lng)
		custID := strings.Split(c.pppoe, "@")[0]
		o.Set("packagePlan", packageByCust[custID])
		o.Set("monthlyFee", nil)
		optical := c.optical
		if optical == nil && onu != nil {
			optical = onu.rx
		}
		if optical != nil {
			o.Set("opticalPower", *optical)
		}
		var odpID *string
		if c.odpName != nil && *c.odpName != "" {
			if id, ok := odpIDByName[JSLower(
				fase1.JSTrim(*c.odpName))]; ok {
				odpID = &id
			}
		}
		o.Set("odpId", odpID)
		if onu != nil && onu.serial != nil {
			o.Set("onuSerial", *onu.serial)
		}
		if onu != nil {
			o.Set("onuStatus", onu.status)
			name := oltName[onu.oltID]
			if name == "" {
				name = "OLT"
			}
			o.Set("onuLocation", name+" • PON "+itoa(onu.pon)+
				" / ONU "+itoa(onu.onu))
		}
		parts.customers = append(parts.customers, o)
	}
	for _, d := range parts.devices {
		count := 0
		for _, c := range parts.customers {
			if v, ok := c.Get("odpId"); ok && v != nil &&
				JSString(v) == objStr(d, "id") {
				count++
			}
		}
		d.Set("connectedCustomersCount", count)
	}

	statusByCustomer := map[string]string{}
	for _, c := range parts.customers {
		statusByCustomer[objStr(c, "id")] = objStr(c, "status")
	}
	for _, cable := range cables {
		var geometry []any
		if arr, ok := cable.polyline.([]any); ok {
			for _, p := range arr {
				pt, ok := p.([]any)
				if !ok || len(pt) != 2 {
					continue
				}
				lat, latOK := pt[0].(float64)
				lng, lngOK := pt[1].(float64)
				if !latOK || !lngOK || math.IsNaN(lat) ||
					math.IsNaN(lng) || math.IsInf(lat, 0) ||
					math.IsInf(lng, 0) || math.Abs(lat) > 90 ||
					math.Abs(lng) > 180 {
					continue
				}
				geometry = append(geometry, p)
			}
		}
		if len(geometry) < 2 {
			continue
		}
		var toCustomer, toDevice *string
		if cable.targetType == "customer" {
			toCustomer = cable.targetID
		}
		if toCustomer == nil || *toCustomer == "" {
			toDevice = cable.targetID
			toCustomer = nil
		}
		samples, total := generateSegmentSamples(geometry, 50)
		route := NewObj()
		route.Set("id", cable.id)
		route.Set("code", cable.name)
		route.Set("name", cable.name)
		route.Set("cableType", cable.cableType)
		route.Set("fiberCapacity", cable.core)
		route.Set("fromDeviceId", cable.sourceID)
		route.Set("toDeviceId", toDevice)
		route.Set("samplingIntervalM", 50)
		route.Set("totalLengthM", total)
		route.Set("readOnly", true)
		parts.routes = append(parts.routes, route)

		seg := NewObj()
		seg.Set("id", cable.id)
		seg.Set("routeId", cable.id)
		seg.Set("fromDeviceId", cable.sourceID)
		seg.Set("toDeviceId", toDevice)
		seg.Set("customerId", toCustomer)
		seg.Set("sequence", 1)
		seg.Set("geometry", geometry)
		seg.Set("lengthM", total)
		seg.Set("snapped", false)
		seg.Set("snapProvider", "central-api")
		seg.Set("snapToleranceM", 0)
		seg.Set("snappedAt", nil)
		if toCustomer != nil {
			conn := "unknown"
			switch statusByCustomer[*toCustomer] {
			case "terhubung", "isolir", "loss", "lemah", "offline":
				conn = statusByCustomer[*toCustomer]
			}
			seg.Set("connectionStatus", conn)
		} else {
			seg.Set("connectionStatus", nil)
		}
		sampleObjs := make([]*Obj, len(samples))
		for i, sm := range samples {
			so := NewObj()
			so.Set("sequence", sm.seq)
			so.Set("latitude", sm.lat)
			so.Set("longitude", sm.lng)
			so.Set("cumulativeM", sm.cum)
			so.Set("id", cable.id+":"+itoa(sm.seq))
			so.Set("segmentId", cable.id)
			sampleObjs[i] = so
		}
		seg.Set("samples", sampleObjs)
		parts.segments = append(parts.segments, seg)
	}
	if parts.customers == nil {
		parts.customers = []*Obj{}
	}
	if parts.devices == nil {
		parts.devices = []*Obj{}
	}
	if parts.routes == nil {
		parts.routes = []*Obj{}
	}
	if parts.segments == nil {
		parts.segments = []*Obj{}
	}
	return parts, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type segSample struct {
	seq      int
	lat, lng float64
	cum      float64
}

// haversineM1 = haversineDistanceM geo.ts (R=6371000, bulat 0,1).
func haversineM1(lat1, lon1, lat2, lon2 float64) float64 {
	const R = 6371000.0
	phi1 := lat1 * math.Pi / 180
	phi2 := lat2 * math.Pi / 180
	dPhi := (lat2 - lat1) * math.Pi / 180
	dLambda := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dPhi/2)*math.Sin(dPhi/2) +
		math.Cos(phi1)*math.Cos(phi2)*
			math.Sin(dLambda/2)*math.Sin(dLambda/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return JSRound(R*c*10) / 10
}

// generateSegmentSamples persis geo.ts.
func generateSegmentSamples(points []any, interval float64) ([]segSample, float64) {
	if len(points) < 2 {
		return []segSample{}, 0
	}
	point := func(v any) (float64, float64) {
		arr := v.([]any)
		return arr[0].(float64), arr[1].(float64)
	}
	var samples []segSample
	seq := 1
	cumulative := 0.0
	nextAt := interval
	lat0, lng0 := point(points[0])
	samples = append(samples, segSample{seq, lat0, lng0, 0})
	seq++
	for i := 0; i < len(points)-1; i++ {
		lat1, lng1 := point(points[i])
		lat2, lng2 := point(points[i+1])
		segLen := haversineM1(lat1, lng1, lat2, lng2)
		if segLen <= 0 {
			continue
		}
		segEnd := cumulative + segLen
		for nextAt < segEnd {
			ratio := (nextAt - cumulative) / segLen
			lat := lat1 + (lat2-lat1)*ratio
			lng := lng1 + (lng2-lng1)*ratio
			samples = append(samples, segSample{seq,
				JSRound(lat*1e7) / 1e7, JSRound(lng*1e7) / 1e7,
				JSRound(nextAt*10) / 10})
			seq++
			nextAt += interval
		}
		cumulative = segEnd
	}
	lastLat, lastLng := point(points[len(points)-1])
	samples = append(samples, segSample{seq, lastLat, lastLng,
		JSRound(cumulative*10) / 10})
	return samples, JSRound(cumulative*10) / 10
}

// mergePetaData = mergeMapData persis urutan kunci spread.
func mergePetaData(central *petaParts, local *localParts, overrides []petaOverride) *Obj {
	byKey := map[string]*petaOverride{}
	for i := range overrides {
		byKey[overrides[i].entityType+":"+overrides[i].entityID] =
			&overrides[i]
	}
	coords := func(entity *Obj, o *petaOverride) *Obj {
		if o != nil && o.lat != nil && o.lng != nil {
			clone := entity.Clone()
			clone.Set("latitude", *o.lat)
			clone.Set("longitude", *o.lng)
			return clone
		}
		return entity
	}
	customers := []*Obj{}
	for _, c := range central.customers {
		o := byKey["customer:"+objStr(c, "id")]
		if o != nil && o.hidden {
			continue
		}
		merged := coords(c, o).Clone()
		if o != nil && o.parentDeviceID != nil {
			merged.Set("odpId", *o.parentDeviceID)
		}
		var odpPort *int
		if o != nil {
			odpPort = o.odpPort
		}
		merged.Set("odpPort", odpPort)
		customers = append(customers, merged)
	}
	customers = append(customers, local.customers...)

	servedBy := map[string]int{}
	for _, c := range customers {
		if v, ok := c.Get("odpId"); ok && v != nil && JSString(v) != "" {
			servedBy[JSString(v)]++
		}
	}
	devices := []*Obj{}
	for _, d := range central.devices {
		o := byKey["device:"+objStr(d, "id")]
		if o != nil && o.hidden {
			continue
		}
		if o == nil {
			devices = append(devices, d)
			continue
		}
		merged := coords(d, o).Clone()
		if o.parentCleared {
			merged.Set("parentDeviceId", nil)
		} else if o.parentDeviceID != nil {
			merged.Set("parentDeviceId", *o.parentDeviceID)
		}
		if o.notes != nil {
			merged.Set("notes", *o.notes)
		}
		if o.name != nil {
			merged.Set("name", *o.name)
		}
		merged.Set("splitterRatio", o.splitterRatio)
		merged.Set("splitterTap", o.splitterTap)
		merged.Set("odcPort", o.odcPort)
		if o.deviceType != nil &&
			(*o.deviceType == "odp" || *o.deviceType == "odc") {
			merged.Set("type", *o.deviceType)
		}
		devices = append(devices, merged)
	}
	devices = append(devices, local.devices...)
	for i, d := range devices {
		clone := d.Clone()
		clone.Set("connectedCustomersCount",
			servedBy[objStr(d, "id")])
		devices[i] = clone
	}

	statusOf := map[string]string{}
	for _, c := range customers {
		statusOf[objStr(c, "id")] = objStr(c, "status")
	}
	segments := []*Obj{}
	for _, seg := range append(append([]*Obj{},
		central.segments...), local.segments...) {
		if v, ok := seg.Get("customerId"); ok && v != nil &&
			JSString(v) != "" {
			clone := seg.Clone()
			conn := "unknown"
			switch statusOf[JSString(v)] {
			case "terhubung", "isolir", "loss", "lemah", "offline":
				conn = statusOf[JSString(v)]
			}
			clone.Set("connectionStatus", conn)
			segments = append(segments, clone)
		} else {
			segments = append(segments, seg)
		}
	}
	routes := append(append([]*Obj{}, central.routes...), local.routes...)
	out := NewObj()
	out.Set("customers", customers)
	out.Set("devices", devices)
	out.Set("routes", routes)
	out.Set("segments", segments)
	return out
}

// Layers = GET /api/peta/layers.
func (s *PetaReadStore) Layers(ctx context.Context) (*Obj, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, layer_order, opacity, visible, shapes,
			created_at, updated_at FROM map_layers
		ORDER BY layer_order ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := []*Obj{}
	for rows.Next() {
		var id, name string
		var order int
		var opacity float64
		var visible bool
		var shapesRaw []byte
		var created, updated time.Time
		if err := rows.Scan(&id, &name, &order, &opacity, &visible,
			&shapesRaw, &created, &updated); err != nil {
			return nil, err
		}
		var shapes any
		if shapesRaw != nil {
			v, err := ParseJSJSON(shapesRaw)
			if err != nil {
				return nil, err
			}
			shapes = v
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("layerOrder", order)
		o.Set("opacity", opacity)
		o.Set("visible", visible)
		o.Set("shapes", shapes)
		o.Set("createdAt", fase1.FormatISOms(created))
		o.Set("updatedAt", fase1.FormatISOms(updated))
		data = append(data, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("data", data)
	return out, nil
}

func (s *PetaReadStore) isLocalCustomer(ctx context.Context, id string) (bool, error) {
	if !petaUUIDRe.MatchString(id) {
		return false, nil
	}
	var found string
	err := s.pool.QueryRow(ctx,
		`SELECT id::text FROM map_customers WHERE id = $1::uuid LIMIT 1`,
		id).Scan(&found)
	if err != nil {
		if isNoRows(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func strOrNil(v *string) any {
	if v == nil || *v == "" {
		return nil
	}
	return *v
}

// CustomerDetail = getCustomerDetail; data null pelanggan lokal.
func (s *PetaReadStore) CustomerDetail(ctx context.Context, id string) (*Obj, error) {
	local, err := s.isLocalCustomer(ctx, id)
	if err != nil {
		return nil, err
	}
	out := NewObj()
	if local {
		out.Set("data", nil)
		return out, nil
	}
	customers, err := s.centralCustomers(ctx)
	if err != nil {
		return nil, err
	}
	var customer *centralCustomer
	for i := range customers {
		if customers[i].id == id {
			customer = &customers[i]
			break
		}
	}
	if customer == nil {
		return nil, errPetaCustomerNotFound
	}
	username := customer.pppoe
	custID := strings.Split(username, "@")[0]

	unavailable := []string{}
	cpe, cpeErr := s.listCpeForDetail(ctx, username)
	if cpeErr != nil {
		unavailable = append(unavailable, "cpe")
		cpe = nil
	}
	onus, onuErr := s.centralOnus(ctx)
	if onuErr != nil {
		unavailable = append(unavailable, "onu")
		onus = nil
	}
	type billingRow struct {
		custID, profile, typ, active, expired, conn, status *string
	}
	var billings []billingRow
	billingErr := func() error {
		rows, err := s.pool.Query(ctx, `
			SELECT cust_id, service_profile, type, active_date,
				expired_date, connectivity, status
			FROM runsnet_customers ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b billingRow
			var cid string
			if err := rows.Scan(&cid, &b.profile, &b.typ, &b.active,
				&b.expired, &b.conn, &b.status); err != nil {
				return err
			}
			b.custID = &cid
			billings = append(billings, b)
		}
		return rows.Err()
	}()
	if billingErr != nil {
		unavailable = append(unavailable, "billing")
		billings = nil
	}
	type invoiceRow struct {
		code, custID, status string
		periode, dueDate     *string
		amount, remaining    float64
	}
	var invoices []invoiceRow
	invoiceErr := func() error {
		rows, err := s.pool.Query(ctx, `
			SELECT invoice_code, cust_id, periode, due_date,
				amount::float8, remaining_amount::float8, status
			FROM runsnet_invoices ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var inv invoiceRow
			if err := rows.Scan(&inv.code, &inv.custID, &inv.periode,
				&inv.dueDate, &inv.amount, &inv.remaining,
				&inv.status); err != nil {
				return err
			}
			invoices = append(invoices, inv)
		}
		return rows.Err()
	}()
	if invoiceErr != nil {
		unavailable = append(unavailable, "invoices")
		invoices = nil
	}
	type paymentRow struct {
		code, custID string
		payDate      *string
		amount       float64
		method       *string
	}
	var payments []paymentRow
	paymentErr := func() error {
		rows, err := s.pool.Query(ctx, `
			SELECT payment_code, cust_id, pay_date, amount::float8,
				method FROM runsnet_payments ORDER BY id ASC`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p paymentRow
			if err := rows.Scan(&p.code, &p.custID, &p.payDate,
				&p.amount, &p.method); err != nil {
				return err
			}
			payments = append(payments, p)
		}
		return rows.Err()
	}()
	if paymentErr != nil {
		unavailable = append(unavailable, "payments")
		payments = nil
	}
	type alertRow struct {
		id, typ, severity, status string
		title, message            *string
		started                   time.Time
		ended                     *time.Time
	}
	var alerts []alertRow
	alertErr := func() error {
		rows, err := s.pool.Query(ctx, `
			SELECT id::text, type, severity, status, title, message,
				started_at, ended_at FROM alerts
			WHERE customer_id::text = $1 ORDER BY id ASC`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a alertRow
			if err := rows.Scan(&a.id, &a.typ, &a.severity, &a.status,
				&a.title, &a.message, &a.started, &a.ended); err != nil {
				return err
			}
			alerts = append(alerts, a)
		}
		return rows.Err()
	}()
	if alertErr != nil {
		unavailable = append(unavailable, "alerts")
		alerts = nil
	}

	data := NewObj()
	data.Set("lastUpdatedAt", fase1.FormatISOms(customer.updated))
	if cpe != nil {
		co := NewObj()
		co.Set("model", cpe.model)
		co.Set("manufacturer", cpe.manufacturer)
		co.Set("serialNumber", cpe.serial)
		co.Set("softwareVersion", cpe.software)
		co.Set("isOnline", cpe.online)
		co.Set("uptimeText", cpe.uptimeText)
		co.Set("wanIp", cpe.wanIP)
		co.Set("lanIp", cpe.lanIP)
		co.Set("macAddress", cpe.mac)
		co.Set("lastInformAt", cpe.lastInformAt)
		co.Set("rxDbm", cpe.rxDbm)
		co.Set("txDbm", cpe.txDbm)
		co.Set("temperatureC", cpe.tempC)
		co.Set("wifi", cpe.wifi)
		co.Set("hosts", cpe.hosts)
		data.Set("cpe", co)
	} else {
		data.Set("cpe", nil)
	}
	var onu *centralOnu
	for i := range onus {
		if onus[i].customer != nil && *onus[i].customer == id {
			onu = &onus[i]
			break
		}
	}
	if onu != nil {
		oo := NewObj()
		oo.Set("model", strOrNil(onu.model))
		oo.Set("serialNumber", onu.serial)
		oo.Set("description", strOrNil(onu.desc))
		oo.Set("rxPower", onu.rx)
		oo.Set("txPower", onu.tx)
		oo.Set("attenuation", onu.att)
		oo.Set("status", onu.status)
		oo.Set("capturedAt", fase1.FormatISOms(onu.captured))
		data.Set("onu", oo)
	} else {
		data.Set("onu", nil)
	}
	var billing *billingRow
	for i := range billings {
		if billings[i].custID != nil && *billings[i].custID == custID {
			billing = &billings[i]
			break
		}
	}
	if billing != nil {
		bo := NewObj()
		bo.Set("serviceProfile", strOrNil(billing.profile))
		bo.Set("type", strOrNil(billing.typ))
		bo.Set("activeDate", strOrNil(billing.active))
		bo.Set("expiredDate", strOrNil(billing.expired))
		bo.Set("connectivity", strOrNil(billing.conn))
		bo.Set("status", strOrNil(billing.status))
		data.Set("billing", bo)
	} else {
		data.Set("billing", nil)
	}
	var filteredInvoices []invoiceRow
	for _, inv := range invoices {
		if inv.custID == custID {
			filteredInvoices = append(filteredInvoices, inv)
		}
	}
	sort.SliceStable(filteredInvoices, func(i, j int) bool {
		return JSLocaleCompare(strVal(filteredInvoices[j].periode),
			strVal(filteredInvoices[i].periode)) < 0
	})
	if len(filteredInvoices) > 6 {
		filteredInvoices = filteredInvoices[:6]
	}
	invObjs := make([]*Obj, len(filteredInvoices))
	for i, inv := range filteredInvoices {
		o := NewObj()
		o.Set("invoiceCode", inv.code)
		o.Set("periode", strVal(inv.periode))
		o.Set("dueDate", strOrNil(inv.dueDate))
		o.Set("amount", inv.amount)
		o.Set("remainingAmount", inv.remaining)
		o.Set("status", inv.status)
		invObjs[i] = o
	}
	data.Set("invoices", invObjs)
	var filteredPayments []paymentRow
	for _, p := range payments {
		if p.custID == custID {
			filteredPayments = append(filteredPayments, p)
		}
	}
	sort.SliceStable(filteredPayments, func(i, j int) bool {
		return JSLocaleCompare(strVal(filteredPayments[j].payDate),
			strVal(filteredPayments[i].payDate)) < 0
	})
	if len(filteredPayments) > 6 {
		filteredPayments = filteredPayments[:6]
	}
	payObjs := make([]*Obj, len(filteredPayments))
	for i, p := range filteredPayments {
		o := NewObj()
		o.Set("paymentCode", p.code)
		o.Set("payDate", strVal(p.payDate))
		o.Set("amount", p.amount)
		o.Set("method", strOrNil(p.method))
		payObjs[i] = o
	}
	data.Set("payments", payObjs)
	sort.SliceStable(alerts, func(i, j int) bool {
		ai, aj := 0, 0
		if alerts[i].status != "resolved" {
			ai = 1
		}
		if alerts[j].status != "resolved" {
			aj = 1
		}
		if ai != aj {
			return aj < ai
		}
		return JSLocaleCompare(
			fase1.FormatISOms(alerts[j].started),
			fase1.FormatISOms(alerts[i].started)) < 0
	})
	if len(alerts) > 10 {
		alerts = alerts[:10]
	}
	alertObjs := make([]*Obj, len(alerts))
	for i, a := range alerts {
		o := NewObj()
		o.Set("id", a.id)
		o.Set("type", a.typ)
		o.Set("severity", a.severity)
		o.Set("status", a.status)
		o.Set("title", strVal(a.title))
		o.Set("message", strOrNil(a.message))
		o.Set("startedAt", fase1.FormatISOms(a.started))
		if a.ended != nil {
			o.Set("endedAt", fase1.FormatISOms(*a.ended))
		} else {
			o.Set("endedAt", nil)
		}
		alertObjs[i] = o
	}
	data.Set("alerts", alertObjs)
	data.Set("unavailable", unavailable)
	out.Set("data", data)
	return out, nil
}

func strVal(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

var bpsRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)([kKmMgG]?)$`)

func parseBps(v string) float64 {
	m := bpsRe.FindStringSubmatch(fase1.JSTrim(v))
	if m == nil {
		return 0
	}
	n := fase1.JSNumberString(m[1])
	mult := 1.0
	switch strings.ToLower(m[2]) {
	case "k":
		mult = 1e3
	case "m":
		mult = 1e6
	case "g":
		mult = 1e9
	}
	return JSRound(n * mult)
}

func parsePair(v string) (float64, float64) {
	parts := strings.Split(v, "/")
	up, down := "", ""
	if len(parts) > 0 {
		up = parts[0]
	}
	if len(parts) > 1 {
		down = parts[1]
	}
	return parseBps(up), parseBps(down)
}

// CustomerTraffic = getCustomerTraffic; data null lokal/tak aktif.
func (s *PetaReadStore) CustomerTraffic(ctx context.Context, id string) (*Obj, error) {
	local, err := s.isLocalCustomer(ctx, id)
	if err != nil {
		return nil, err
	}
	out := NewObj()
	if local {
		out.Set("data", nil)
		return out, nil
	}
	customers, err := s.centralCustomers(ctx)
	if err != nil {
		return nil, err
	}
	var customer *centralCustomer
	for i := range customers {
		if customers[i].id == id {
			customer = &customers[i]
			break
		}
	}
	if customer == nil {
		return nil, errPetaCustomerNotFound
	}
	if customer.routerID == nil || *customer.routerID == "" {
		out.Set("data", nil)
		return out, nil
	}
	routerID := *customer.routerID
	// getRouterQueues: demo/router- mock kosong (customers []),
	// non-UUID kosong, router tak ada kosong; selain itu live.
	if strings.HasPrefix(routerID, "router-") ||
		os.Getenv("DASHBOARD_DATA") == "demo" ||
		!petaUUIDRe.MatchString(routerID) {
		out.Set("data", nil)
		return out, nil
	}
	var exists string
	err = s.pool.QueryRow(ctx,
		`SELECT id::text FROM routers WHERE id = $1::uuid LIMIT 1`,
		routerID).Scan(&exists)
	if err != nil {
		if isNoRows(err) {
			out.Set("data", nil)
			return out, nil
		}
		return nil, err
	}
	if s.router == nil {
		return nil, errors.New("router reader tidak tersedia")
	}
	rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	raw, err := s.router.Read(rctx, routerID, "/rest/queue/simple", nil)
	cancel()
	if err != nil {
		return nil, err
	}
	parsed, err := ParseJSJSON(raw)
	if err != nil {
		return nil, err
	}
	type queue struct {
		name, target, comment string
		maxLimit, rate, bytes string
	}
	var queues []queue
	if arr, ok := parsed.([]any); ok {
		for _, item := range arr {
			o, ok := item.(*Obj)
			if !ok {
				continue
			}
			queues = append(queues, queue{
				name: objStr(o, "name"), target: objStr(o, "target"),
				comment:  objStr(o, "comment"),
				maxLimit: objStr(o, "max-limit"),
				rate:     objStr(o, "rate"),
				bytes:    objStr(o, "bytes"),
			})
		}
	}
	query := customer.pppoe
	if len([]rune(query)) > 100 {
		query = string([]rune(query)[:100])
	}
	words := strings.Fields(JSLower(query))
	var found *queue
	for i := range queues {
		haystack := JSLower(queues[i].name + " " + queues[i].target +
			" " + queues[i].comment)
		match := true
		for _, w := range words {
			if !strings.Contains(haystack, w) {
				match = false
				break
			}
		}
		if match && queues[i].name == "<pppoe-"+customer.pppoe+">" {
			found = &queues[i]
			break
		}
	}
	if found == nil {
		out.Set("data", nil)
		return out, nil
	}
	rateUp, rateDown := parsePair(found.rate)
	maxUp, maxDown := parsePair(found.maxLimit)
	bytesUp, bytesDown := parsePair(found.bytes)
	data := NewObj()
	data.Set("downloadBps", rateDown)
	data.Set("uploadBps", rateUp)
	data.Set("maxDownloadBps", maxDown)
	data.Set("maxUploadBps", maxUp)
	data.Set("downloadBytes", bytesDown)
	data.Set("uploadBytes", bytesUp)
	data.Set("sampledAt", s.now().UnixMilli())
	out.Set("data", data)
	return out, nil
}

// OltDetail = getOltDetail + oltDetail.
func (s *PetaReadStore) OltDetail(ctx context.Context, id, rangeID string) (*Obj, error) {
	data, err := s.mapData(ctx)
	if err != nil {
		return nil, err
	}
	var device *Obj
	if v, ok := data.Get("devices"); ok {
		if devices, ok := v.([]*Obj); ok {
			for _, d := range devices {
				if objStr(d, "id") == id {
					device = d
					break
				}
			}
		}
	}
	if device == nil {
		return nil, errPetaDeviceNotFound
	}
	if objStr(device, "type") != "server" {
		return nil, &PetaError{422, "CONFLICT",
			"Rincian OLT hanya untuk perangkat Server/OLT."}
	}
	var centralOltRef *Obj
	if v, ok := device.Get("centralOlt"); ok {
		centralOltRef, _ = v.(*Obj)
	}
	out := NewObj()
	if centralOltRef == nil {
		olts, err := s.centralOlts(ctx)
		if err != nil {
			return nil, err
		}
		choices := make([]*Obj, len(olts))
		for i, o := range olts {
			co := NewObj()
			co.Set("id", o.id)
			co.Set("name", o.name)
			choices[i] = co
		}
		out.Set("data", nil)
		out.Set("choices", choices)
		return out, nil
	}
	oltID := objStr(centralOltRef, "id")

	unavailable := []string{}
	olts, oltsErr := s.centralOlts(ctx)
	if oltsErr != nil {
		unavailable = append(unavailable, "olts")
		olts = nil
	}
	ports, portsErr := s.centralPonPorts(ctx)
	if portsErr != nil {
		unavailable = append(unavailable, "ports")
		ports = nil
	}
	onus, onusErr := s.centralOnus(ctx)
	if onusErr != nil {
		unavailable = append(unavailable, "onus")
		onus = nil
	}
	traffic, trafficErr := s.vlanPonTraffic(ctx, rangeID)
	if trafficErr != nil {
		unavailable = append(unavailable, "traffic")
		traffic = nil
	}
	var olt *centralOlt
	for i := range olts {
		if olts[i].id == oltID {
			olt = &olts[i]
			break
		}
	}
	oltName := "OLT"
	if olt != nil {
		oltName = olt.name
	}
	var oltPorts []centralPonPort
	for _, p := range ports {
		if p.oltID == oltID {
			oltPorts = append(oltPorts, p)
		}
	}
	var oltOnus []centralOnu
	for _, o := range onus {
		if o.oltID == oltID {
			oltOnus = append(oltOnus, o)
		}
	}
	var items []vlanItem
	var polledAt any
	if traffic != nil {
		polledAt = traffic.polledAt
		for _, item := range traffic.items {
			if item.oltName == oltName {
				items = append(items, item)
			}
		}
		if len(items) == 0 {
			unavailable = append(unavailable,
				"trafik (OLT di data trafik pusat berbeda)")
		}
	}
	ponSet := map[int]bool{}
	for _, p := range oltPorts {
		ponSet[p.pon] = true
	}
	for _, o := range oltOnus {
		ponSet[o.pon] = true
	}
	for _, item := range items {
		ponSet[item.ponIndex] = true
	}
	ponIndexes := make([]int, 0, len(ponSet))
	for pon := range ponSet {
		ponIndexes = append(ponIndexes, pon)
	}
	sort.Ints(ponIndexes)

	pons := make([]*Obj, len(ponIndexes))
	for i, pon := range ponIndexes {
		var port *centralPonPort
		for j := range oltPorts {
			if oltPorts[j].pon == pon {
				port = &oltPorts[j]
				break
			}
		}
		online, offline, weak := 0, 0, 0
		var rxSum float64
		rxCount := 0
		total := 0
		for _, o := range oltOnus {
			if o.pon != pon {
				continue
			}
			total++
			if o.status == "online" {
				online++
			} else {
				offline++
			}
			if o.rx != nil {
				rxSum += *o.rx
				rxCount++
				if *o.rx < -27 {
					weak++
				}
			}
		}
		if online == 0 && port != nil {
			online = port.onuCount
		}
		var item *vlanItem
		for j := range items {
			if items[j].ponIndex == pon {
				item = &items[j]
				break
			}
		}
		po := NewObj()
		po.Set("ponIndex", pon)
		if port != nil {
			po.Set("rxPower", port.rx)
			po.Set("txPower", port.tx)
		} else {
			po.Set("rxPower", nil)
			po.Set("txPower", nil)
		}
		po.Set("onuOnline", online)
		po.Set("onuTotal", total)
		po.Set("onuOffline", offline)
		po.Set("weakSignal", weak)
		if rxCount > 0 {
			po.Set("avgOnuRx",
				JSRound(rxSum/float64(rxCount)*100)/100)
		} else {
			po.Set("avgOnuRx", nil)
		}
		if port != nil {
			po.Set("capturedAt", fase1.FormatISOms(port.captured))
		} else {
			po.Set("capturedAt", nil)
		}
		if item != nil {
			to := NewObj()
			to.Set("currentDown", item.currentDl)
			to.Set("currentUp", item.currentUl)
			to.Set("peakDown", item.peakDl)
			to.Set("peakUp", item.peakUl)
			to.Set("avgDown", item.avgDl)
			to.Set("avgUp", item.avgUl)
			to.Set("downTotalBytes", item.txTotal)
			to.Set("upTotalBytes", item.rxTotal)
			series := make([]*Obj, len(item.series))
			for j, p := range item.series {
				so := NewObj()
				so.Set("t", p.ts*1000)
				so.Set("down", p.dl)
				so.Set("up", p.ul)
				series[j] = so
			}
			to.Set("series", series)
			po.Set("traffic", to)
		} else {
			po.Set("traffic", nil)
		}
		pons[i] = po
	}
	oltObj := NewObj()
	oltObj.Set("name", oltName)
	if olt != nil {
		oltObj.Set("brand", olt.brand)
		oltObj.Set("status", olt.status)
		if olt.lastSeenAt != nil {
			oltObj.Set("lastSeenAt", fase1.FormatISOms(*olt.lastSeenAt))
		} else {
			oltObj.Set("lastSeenAt", nil)
		}
	} else {
		oltObj.Set("brand", nil)
		oltObj.Set("status", nil)
		oltObj.Set("lastSeenAt", nil)
	}
	detail := NewObj()
	detail.Set("olt", oltObj)
	detail.Set("range", rangeID)
	detail.Set("polledAt", polledAt)
	detail.Set("unavailable", unavailable)
	detail.Set("pons", pons)
	out.Set("data", detail)
	out.Set("choices", []*Obj{})
	return out, nil
}
