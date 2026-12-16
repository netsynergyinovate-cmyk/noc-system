package store

import (
	"context"
	"os"
	"strings"
	"time"

	"noc-isp/backend/internal/fase1"
)

// Batch 8 map geo: config/legend/registry/drawing/routes +
// infrastruktur/hierarchy/layers/markers/network. Komentar paritas
// di map_read.go.

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// tileProvidersObj = getTileProviders() urutan satellite/streets/topo.
func tileProvidersObj() *Obj {
	satURL := envOr("NEXT_PUBLIC_MAP_SATELLITE_URL",
		"https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}")
	var satSubs []string
	if strings.Contains(satURL, "{s}") {
		if v, ok := os.LookupEnv("NEXT_PUBLIC_MAP_SATELLITE_SUBDOMAINS"); ok {
			satSubs = strings.Split(v, ",")
		} else {
			satSubs = []string{"0", "1", "2", "3"}
		}
	} else {
		satSubs = []string{"0", "1", "2", "3"}
	}
	provider := func(id, name, url, attribution string,
		maxNative, maxZoom int, subs []string) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("url", url)
		o.Set("attribution", attribution)
		o.Set("maxNativeZoom", maxNative)
		o.Set("maxZoom", maxZoom)
		o.Set("subdomains", subs)
		return o
	}
	out := NewObj()
	out.Set("satellite", provider("satellite", "Satelit", satURL,
		envOr("NEXT_PUBLIC_MAP_SATELLITE_ATTRIBUTION",
			"&copy; Esri &mdash; Source: Esri, i-cubed, USDA, USGS, AEX, GeoEye, Getmapping, Aerogrid, IGN, IGP, UPR-EGP, and the GIS User Community"),
		20, 21, satSubs))
	out.Set("streets", provider("streets", "Peta Jalan (OSM)",
		envOr("NEXT_PUBLIC_MAP_STREETS_URL",
			"https://tile.openstreetmap.org/{z}/{x}/{y}.png"),
		envOr("NEXT_PUBLIC_MAP_STREETS_ATTRIBUTION",
			`&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>`),
		19, 20, []string{"a", "b", "c"}))
	out.Set("topo", provider("topo", "Topografi",
		envOr("NEXT_PUBLIC_MAP_TOPO_URL",
			"https://{s}.tile.opentopomap.org/{z}/{x}/{y}.png"),
		envOr("NEXT_PUBLIC_MAP_TOPO_ATTRIBUTION",
			`&copy; <a href="https://opentopomap.org">OpenTopoMap</a>`),
		17, 20, []string{"a", "b", "c"}))
	return out
}

// MapConfig = GET /api/map/config (legend opsional di akhir).
func (s *MapReadStore) MapConfig(includeLegend bool) *Obj {
	data := NewObj()
	data.Set("defaultCenter", []any{s.centerLat, s.centerLng})
	data.Set("defaultZoom", s.centerZoom)
	data.Set("providers", tileProvidersObj())
	data.Set("availableLayers", []string{"satellite", "streets", "topo"})
	area := NewObj()
	area.Set("name", envOr("MAP_AREA_NAME", "Mukomuko & Teras Terunjam"))
	area.Set("center", []any{s.centerLat, s.centerLng})
	area.Set("defaultZoom", s.centerZoom)
	data.Set("operationalArea", area)
	if includeLegend {
		data.Set("legend", s.legendObj())
	}
	out := NewObj()
	out.Set("success", true)
	out.Set("data", data)
	return out
}

func legendNode(id, name, category, color, badge, desc string,
	threshold *string) *Obj {
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("category", category)
	o.Set("color", color)
	o.Set("badgeClass", badge)
	o.Set("description", desc)
	if threshold != nil {
		o.Set("threshold", *threshold)
	}
	return o
}

// legendObj = getMapLegendMetadata persis.
func (s *MapReadStore) legendObj() *Obj {
	customers := []*Obj{
		legendNode("customer-online", "Pelanggan Online (Normal)",
			"customer", "#10b981", "bg-emerald-500",
			"Sesi PPPoE aktif di Router Mikrotik dengan redaman optik sehat (> -23.0 dBm).",
			strp("> -23.0 dBm")),
		legendNode("customer-warning", "Redaman Optik Kritis (Warning)",
			"customer", "#f59e0b", "bg-amber-500",
			"Daya terima RX <= -24.5 dBm. Potensi koneksi lambat atau drop akibat tekukan serat optik.",
			strp("<= -24.5 dBm")),
		legendNode("customer-isolir", "Status Terisolir",
			"customer", "#f43f5e", "bg-rose-500",
			"Tagihan bulanan belum diselesaikan; trafik dialihkan ke halaman isolir.",
			strp("Unpaid / Past-due")),
		legendNode("customer-offline", "Pelanggan Offline",
			"customer", "#64748b", "bg-slate-500",
			"Sesi PPPoE terputus atau ONU padam (Loss of Signal / Dying Gasp).",
			strp("No active session")),
	}
	infra := []*Obj{
		legendNode("infra-core-router", "Core Router Gateway",
			"infrastructure", "#6366f1", "bg-indigo-600",
			"Router BGP/Gateway sentral internet upstream ISP.", nil),
		legendNode("infra-olt", "OLT (Optical Line Terminal)",
			"infrastructure", "#a855f7", "bg-purple-600",
			"Perangkat pemancar optik sentral GPON menuju segmen distribusi lapangan.", nil),
		legendNode("infra-odc", "ODC (Optical Distribution Cabinet)",
			"infrastructure", "#0ea5e9", "bg-sky-500",
			"Kabinet distribusi optik primer (splitter 1:4 atau 1:8).", nil),
		legendNode("infra-odp", "ODP (Optical Distribution Point)",
			"infrastructure", "#f59e0b", "bg-amber-500",
			"Kotak pembagi pasif di tiang (splitter 1:8 atau 1:16) tempat sambungan roset rumah.", nil),
		legendNode("infra-pole", "Tiang Tumpu Fiber",
			"infrastructure", "#64748b", "bg-slate-500",
			"Titik penahan bentangan kabel udara antar-jalan (pole span).", nil),
	}
	cable := func(id, category, label, coreRange string, weight float64,
		color, halo string, dash *string, desc string, highlighted bool) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("category", category)
		o.Set("label", label)
		o.Set("coreRange", coreRange)
		o.Set("baseWeight", weight)
		o.Set("color", color)
		o.Set("haloColor", halo)
		if dash != nil {
			o.Set("dashArray", *dash)
		}
		o.Set("description", desc)
		if highlighted {
			o.Set("isHighlighted", true)
		}
		return o
	}
	cables := []*Obj{
		cable("cable-backbone", "backbone", "48 - 96 Core (Backbone Utama)",
			"48 - 144 Core", 5.0, "#8b5cf6", "#c084fc", strp("8, 6"),
			"Kabel backbone kapasitas tinggi penghubung Core Router ke OLT Sentral dan Kabinet ODC.", false),
		cable("cable-feeder-main", "feeder", "24 Core (Feeder Utama)",
			"24 - 47 Core", 4.0, "#6366f1", "#a5b4fc", strp("7, 5"),
			"Kabel feeder utama penghubung OLT menuju kabinet pasif primer ODC di tiap pusat wilayah.", false),
		cable("cable-feeder-dist", "feeder", "16 Core (Feeder Distribusi)",
			"12 - 23 Core", 3.2, "#06b6d4", "#67e8f9", nil,
			"Kabel feeder distribusi penghubung dari ODC menuju kotak-kotak pembagi ODP di tiang jalan.", false),
		cable("cable-branch", "distribution", "4 - 8 Core (Distribusi Cabang)",
			"4 - 11 Core", 2.5, "#f59e0b", "#fde68a", strp("6, 4"),
			"Kabel distribusi percabangan loop antar-tiang dan ODP sekunder di tingkat gang/lorong.", false),
		cable("cable-drop", "drop", "1 - 2 Core (Drop Optik Pelanggan)",
			"1 - 3 Core", 1.8, "#10b981", "#6ee7b7", nil,
			"Kabel drop udara berpelindung kawat baja dari port ODP menuju roset rumah pelanggan.", false),
		cable("cable-highlight", "highlight",
			"Jalur Disorot (Koneksi Aktif Terpilih)", "Koneksi Aktif", 3.5,
			"#22d3ee", "#a5f3fc", nil,
			"Menyala terang dengan pulsa biru kehijauan saat titik perangkat atau pelanggan diinspeksi.", true),
	}
	lod := func(level, zoomRange, desc string, visible []string) *Obj {
		o := NewObj()
		o.Set("level", level)
		o.Set("zoomRange", zoomRange)
		o.Set("description", desc)
		o.Set("visibleLayers", visible)
		return o
	}
	lods := []*Obj{
		lod("overview", "Zoom 1 - 11",
			"Tampilan makro wilayah kabupaten/kecamatan. Mengutamakan performa rendering kanvas.",
			[]string{"Backbone Utama (48-96C)", "Feeder Utama (24C)",
				"Kabel Status Gangguan"}),
		lod("regional", "Zoom 12 - 14",
			"Tampilan tingkat desa/kelurahan untuk pemantauan rute distribusi antar-kabinet ODC.",
			[]string{"Backbone", "Feeder Primer", "Distribusi Cabang (4-8C)",
				"Kabel Offline"}),
		lod("detail", "Zoom 15 - 22",
			"Tampilan mikro jalan raya dan gang. Menampilkan seluruh hierarki kabel hingga roset pelanggan.",
			[]string{"Semua Kabel", "Drop Core Pelanggan (1-2C)",
				"Titik Rumah Pelanggan", "Tiang Span"}),
	}
	gesture := func(id, action, trigger, desc string) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("action", action)
		o.Set("trigger", trigger)
		o.Set("description", desc)
		return o
	}
	gestures := []*Obj{
		gesture("gesture-pan", "Geser Peta (Pan)",
			"Klik kiri tahan & seret mouse / Sentuh & geser jari",
			"Menjelajahi area geografis jaringan."),
		gesture("gesture-zoom", "Perbesar / Perkecil (Zoom)",
			"Roda putar mouse / Cubit dua jari (pinch-to-zoom) / Tombol +/-",
			"Mengubah level detail topologi dari makro ke mikro."),
		gesture("gesture-inspect", "Inspeksi Titik / Kabel",
			"Klik pada ikon titik pelanggan, ODP, atau segmen kabel",
			"Membuka panel samping rincian redaman, OLT port, dan menyorot jalur transmisi."),
		gesture("gesture-cull-toggle", "Optimasi Viewport & LOD",
			"Saklar switch pada kontrol mengambang kanan atas",
			"Menyalakan atau mematikan penyembunyian titik dan kabel di luar layar."),
	}
	nodes := NewObj()
	nodes.Set("customers", customers)
	nodes.Set("infrastructure", infra)
	ds := NewObj()
	ds.Set("provider", "NOC Topologi Config Engine")
	ds.Set("isRealData", true)
	ds.Set("generatedAt", fase1.FormatISOms(s.now()))
	out := NewObj()
	out.Set("title", "Legenda & Simbol Resmi Peta Topologi Jaringan FTTH")
	out.Set("version", "1.0.0")
	out.Set("nodes", nodes)
	out.Set("cables", cables)
	out.Set("lod", lods)
	out.Set("gestures", gestures)
	out.Set("dataSource", ds)
	return out
}

// Legend = GET /api/map/legend.
func (s *MapReadStore) Legend() *Obj {
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", s.legendObj())
	return out
}

// --- registry sumber data ---

type registryItem struct {
	id, name, table, pk string
	coords              []string
	endpoint, desc      string
}

var mapRegistry = []registryItem{
	{"customers-geocoded", "Pelanggan PPPoE Terpetakan", "customers", "id",
		[]string{"latitude", "longitude"}, "/api/map/customers",
		"Data pelanggan aktif PPPoE dengan koordinat GPS rumah/lokasi terpasang."},
	{"network-infrastructure", "Infrastruktur Fisik Jaringan",
		"network_infrastructure", "id", []string{"latitude", "longitude"},
		"/api/map/infrastructure",
		"Peletakan fisik Core Router, OLT HSGQ, ODC, ODP, dan Tiang di lapangan."},
	{"network-cables", "Bentangan Jalur Kabel Serat Optik", "network_cables",
		"id", []string{"polyline"}, "/api/map/cables",
		"Polilin jalur kabel distribusi, feeder, dan drop optic menyusuri lekukan jalan nyata."},
	{"network-device-relations", "Relasi Bertingkat Induk-Anak",
		"network_device_relations", "id", []string{"parent_id", "child_id"},
		"/api/devices/relations",
		"Struktur silsilah kepemilikan Core ➔ ODC ➔ ODP ➔ Pelanggan."},
}

func registryObjs() []*Obj {
	out := make([]*Obj, len(mapRegistry))
	for i, r := range mapRegistry {
		o := NewObj()
		o.Set("id", r.id)
		o.Set("name", r.name)
		o.Set("tableName", r.table)
		o.Set("primaryKey", r.pk)
		o.Set("coordinateFields", r.coords)
		o.Set("sourceType", "postgresql")
		o.Set("endpointPath", r.endpoint)
		o.Set("description", r.desc)
		o.Set("isLiveOperational", true)
		out[i] = o
	}
	return out
}

// DataSource = GET /api/map/data-source (health per tabel ditelan).
func (s *MapReadStore) DataSource(ctx context.Context) *Obj {
	tables := make([]*Obj, 0, len(mapRegistry))
	healthy := true
	for _, reg := range mapRegistry {
		var count int64
		err := s.pool.QueryRow(ctx,
			`SELECT count(*) FROM `+reg.table).Scan(&count)
		status := "ok"
		if err != nil {
			count = 0
			status = "error"
			healthy = false
		} else if count == 0 {
			status = "empty"
		}
		t := NewObj()
		t.Set("tableName", reg.table)
		t.Set("description", reg.desc)
		t.Set("rowCount", count)
		t.Set("status", status)
		tables = append(tables, t)
	}
	health := NewObj()
	health.Set("healthy", healthy)
	health.Set("tables", tables)
	health.Set("checkedAt", fase1.FormatISOms(s.now()))
	tablesList := make([]string, len(mapRegistry))
	endpoints := make([]string, len(mapRegistry))
	for i, r := range mapRegistry {
		tablesList[i] = r.table
		endpoints[i] = r.endpoint
	}
	summary := NewObj()
	summary.Set("totalSources", len(mapRegistry))
	summary.Set("liveOperationalSources", len(mapRegistry))
	summary.Set("registeredTables", tablesList)
	summary.Set("registeredEndpoints", endpoints)
	dsr := NewObj()
	dsr.Set("map", registryObjs())
	out := NewObj()
	out.Set("success", true)
	out.Set("registry", registryObjs())
	out.Set("dataSourceRegistry", dsr)
	out.Set("summary", summary)
	out.Set("databaseHealth", health)
	return out
}

// --- drawing layers ---

type drawingRow struct {
	obj     *Obj
	visible bool
	shapes  any
}

func scanDrawingRow(scan func(...any) error) (drawingRow, error) {
	var id, name string
	var desc *string
	var opacity float64
	var zIndex int
	var visible bool
	var shapesRaw []byte
	var createdBy *string
	var createdAt, updatedAt time.Time
	err := scan(&id, &name, &desc, &opacity, &zIndex, &visible,
		&shapesRaw, &createdBy, &createdAt, &updatedAt)
	if err != nil {
		return drawingRow{}, err
	}
	var shapes any
	if shapesRaw != nil {
		v, err := ParseJSJSON(shapesRaw)
		if err != nil {
			return drawingRow{}, err
		}
		shapes = v
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("description", desc)
	o.Set("opacity", opacity)
	o.Set("zIndex", zIndex)
	o.Set("isVisible", visible)
	o.Set("shapes", shapes)
	o.Set("createdBy", createdBy)
	o.Set("createdAt", fase1.FormatISOms(createdAt))
	o.Set("updatedAt", fase1.FormatISOms(updatedAt))
	return drawingRow{obj: o, visible: visible, shapes: shapes}, nil
}

const drawingCols = `id, name, description, opacity::float8, z_index,
	is_visible, shapes, created_by, created_at, updated_at`

// DrawingLayers = GET /api/map/drawing-layers.
func (s *MapReadStore) DrawingLayers(ctx context.Context, visibleOnly bool, search string) (*Obj, error) {
	q := `SELECT ` + drawingCols + ` FROM map_drawing_layers`
	var args []any
	var conds []string
	if visibleOnly {
		conds = append(conds, `is_visible = true`)
	}
	if search != "" {
		args = append(args, "%"+search+"%")
		conds = append(conds, `name ILIKE $1`)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, ` AND `)
	}
	q += ` ORDER BY z_index ASC, created_at DESC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := []*Obj{}
	visibleCount, totalShapes := 0, 0
	for rows.Next() {
		r, err := scanDrawingRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		data = append(data, r.obj)
		if r.visible {
			visibleCount++
		}
		if arr, ok := r.shapes.([]any); ok {
			totalShapes += len(arr)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	summary := NewObj()
	summary.Set("totalLayers", len(data))
	summary.Set("visibleLayers", visibleCount)
	summary.Set("totalShapes", totalShapes)
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	out.Set("summary", summary)
	out.Set("dataSource", dataSourceObj("PostgreSQL Live", true, s.now()))
	return out, nil
}

// DrawingLayer = GET /api/map/drawing-layers/{id}; nil tak ketemu.
func (s *MapReadStore) DrawingLayer(ctx context.Context, id string) (*Obj, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+drawingCols+` FROM map_drawing_layers WHERE id = $1 LIMIT 1`, id)
	r, err := scanDrawingRow(row.Scan)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, err
	}
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", r.obj)
	return out, nil
}

// --- routes ---

// Routes = GET /api/map/routes.
func (s *MapReadStore) Routes(ctx context.Context) (*Obj, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, olt_id, odc_id, pon_port, status, description,
			created_at, updated_at FROM network_routes`)
	if err != nil {
		return nil, err
	}
	type routeRow struct {
		id, name, status string
		oltID, odcID     *string
		ponPort          *string
		desc             *string
		created, updated time.Time
	}
	var routes []routeRow
	for rows.Next() {
		var r routeRow
		if err := rows.Scan(&r.id, &r.name, &r.oltID, &r.odcID,
			&r.ponPort, &r.status, &r.desc, &r.created, &r.updated); err != nil {
			rows.Close()
			return nil, err
		}
		routes = append(routes, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	names := map[string]string{}
	seen := map[string]bool{}
	var ids []string
	for _, r := range routes {
		for _, p := range []*string{r.oltID, r.odcID} {
			if p != nil && !seen[*p] {
				seen[*p] = true
				ids = append(ids, *p)
			}
		}
	}
	if len(ids) > 0 {
		nameRows, err := s.pool.Query(ctx, `
			SELECT id, name FROM network_infrastructure
			WHERE id = ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		for nameRows.Next() {
			var id, name string
			if err := nameRows.Scan(&id, &name); err != nil {
				nameRows.Close()
				return nil, err
			}
			names[id] = name
		}
		nameRows.Close()
		if err := nameRows.Err(); err != nil {
			return nil, err
		}
	}
	data := make([]*Obj, len(routes))
	for i, r := range routes {
		o := NewObj()
		o.Set("id", r.id)
		o.Set("name", r.name)
		o.Set("oltId", r.oltID)
		o.Set("odcId", r.odcID)
		o.Set("ponPort", r.ponPort)
		o.Set("status", r.status)
		o.Set("description", r.desc)
		o.Set("createdAt", fase1.FormatISOms(r.created))
		o.Set("updatedAt", fase1.FormatISOms(r.updated))
		var oltName, odcName *string
		if r.oltID != nil {
			if n, ok := names[*r.oltID]; ok {
				oltName = &n
			}
		}
		if r.odcID != nil {
			if n, ok := names[*r.odcID]; ok {
				odcName = &n
			}
		}
		o.Set("oltName", oltName)
		o.Set("odcName", odcName)
		data[i] = o
	}
	out := NewObj()
	out.Set("ok", true)
	out.Set("data", data)
	return out, nil
}

// RouteTail = GET /api/map/routes/{id}/tail (data null bila kosong).
func (s *MapReadStore) RouteTail(ctx context.Context, id string) (*Obj, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+infraCols+` FROM network_infrastructure
		WHERE route_id = $1 AND type = 'odp'`, id)
	if err != nil {
		return nil, err
	}
	var odps []mapInfraRow
	for rows.Next() {
		r, err := scanMapInfraRow(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		odps = append(odps, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("ok", true)
	if len(odps) == 0 {
		out.Set("data", nil)
		return out, nil
	}
	chosen := odps[0]
	if len(odps) > 1 {
		ids := make([]string, len(odps))
		for i, o := range odps {
			ids[i] = o.ID
		}
		relRows, err := s.pool.Query(ctx, `
			SELECT parent_id FROM network_device_relations
			WHERE parent_id = ANY($1) AND child_id = ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		hasChildren := map[string]bool{}
		for relRows.Next() {
			var parent string
			if err := relRows.Scan(&parent); err != nil {
				relRows.Close()
				return nil, err
			}
			hasChildren[parent] = true
		}
		relRows.Close()
		if err := relRows.Err(); err != nil {
			return nil, err
		}
		for _, o := range odps {
			if !hasChildren[o.ID] {
				chosen = o
				break
			}
		}
	}
	out.Set("data", mapInfraRowObj(chosen))
	return out, nil
}

// --- infrastruktur list/detail ---

type MapInfraListQuery struct {
	Type, Status  string
	Search, Q     *string
	Limit, Offset float64
	Valid         bool // false: query invalid -> default legacy
}

// InfrastructureList = getInfrastructureList (route tak meneruskan
// forceMock; error DB ditelan jadi kosong).
func (s *MapReadStore) InfrastructureList(ctx context.Context, q MapInfraListQuery) *Obj {
	if !q.Valid {
		q = MapInfraListQuery{Limit: 500}
	}
	type item struct {
		obj    *Obj
		typ    string
		status string
		name   string
		host   *string
		det    any
	}
	var items []item
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, type, host, status, latitude::float8,
			longitude::float8, details FROM network_infrastructure`)
	if err == nil {
		for rows.Next() {
			var id, name, typ, status string
			var host *string
			var lat, lng float64
			var detRaw []byte
			if err := rows.Scan(&id, &name, &typ, &host, &status,
				&lat, &lng, &detRaw); err != nil {
				items = nil
				break
			}
			var det any
			if detRaw != nil {
				v, err := ParseJSJSON(detRaw)
				if err != nil {
					items = nil
					break
				}
				det = v
			}
			o := NewObj()
			o.Set("id", id)
			o.Set("name", name)
			o.Set("type", typ)
			if host != nil {
				o.Set("host", *host)
			}
			o.Set("status", status)
			o.Set("latitude", lat)
			o.Set("longitude", lng)
			if det != nil {
				o.Set("details", det)
			}
			items = append(items, item{o, typ, status, name, host, det})
		}
		rows.Close()
		if rows.Err() != nil {
			items = nil
		}
	}
	if items == nil {
		items = []item{}
	}
	counts := map[string]int{}
	active := 0
	for _, i := range items {
		counts[i.typ]++
		if i.status == "active" {
			active++
		}
	}
	filtered := items
	if q.Type != "" && q.Type != "all" {
		var next []item
		for _, i := range filtered {
			if i.typ == q.Type {
				next = append(next, i)
			}
		}
		filtered = next
	}
	if q.Status != "" && q.Status != "all" {
		var next []item
		for _, i := range filtered {
			if i.status == q.Status {
				next = append(next, i)
			}
		}
		filtered = next
	}
	keyword := ""
	if q.Search != nil && *q.Search != "" {
		keyword = *q.Search
	} else if q.Q != nil {
		keyword = *q.Q
	}
	keyword = JSLower(fase1.JSTrim(keyword))
	if keyword != "" {
		var next []item
		for _, i := range filtered {
			keep := strings.Contains(JSLower(i.name), keyword)
			if !keep && i.host != nil && *i.host != "" {
				keep = strings.Contains(JSLower(*i.host), keyword)
			}
			if !keep {
				if _, isObj := i.det.(*Obj); isObj {
					keep = strings.Contains(
						JSLower(string(mustJSON(i.det))), keyword)
				} else if _, isArr := i.det.([]any); isArr {
					keep = strings.Contains(
						JSLower(string(mustJSON(i.det))), keyword)
				}
			}
			if keep {
				next = append(next, i)
			}
		}
		filtered = next
	}
	filteredCount := len(filtered)
	limit := int(q.Limit)
	offset := int(q.Offset)
	paged := filtered
	if offset > len(paged) {
		paged = []item{}
	} else {
		paged = paged[offset:]
	}
	if limit < len(paged) {
		paged = paged[:limit]
	}
	data := make([]*Obj, len(paged))
	for i, it := range paged {
		data[i] = it.obj
	}
	summary := NewObj()
	summary.Set("total", len(items))
	summary.Set("totalRouters", counts["router"])
	summary.Set("totalOlts", counts["olt"])
	summary.Set("totalOdps", counts["odp"])
	summary.Set("totalOdcs", counts["odc"])
	summary.Set("totalPoles", counts["pole"])
	summary.Set("activeCount", active)
	summary.Set("inactiveCount", len(items)-active)
	summary.Set("filteredCount", filteredCount)
	summary.Set("limit", q.Limit)
	summary.Set("offset", q.Offset)
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	out.Set("summary", summary)
	out.Set("dataSource", dataSourceObj("PostgreSQL Live", true, s.now()))
	return out
}

func mustJSON(v any) []byte {
	o := NewObj()
	o.Set("v", v)
	b, _ := o.MarshalJSON()
	// {"v":...} -> ambil isi
	return b[5 : len(b)-1]
}

type infraDevice struct {
	id, name, typ, status string
	host                  *string
	lat, lng              float64
	parentID              *string
	capacity, usedCap     *int
	desc, address         *string
	details               any
	createdAt, updatedAt  *string
}

// InfrastructureDetail = getInfrastructureDetail; nil tak ketemu.
// forceMock dari route (forceMock=true persis / mode=mock persis);
// DASHBOARD_DATA=demo persis melewati DB utama.
func (s *MapReadStore) InfrastructureDetail(ctx context.Context, idOrName string, forceMock bool) *Obj {
	target := fase1.JSTrim(idOrName)
	if target == "" {
		return nil
	}
	isDemo := forceMock || os.Getenv("DASHBOARD_DATA") == "demo"
	var dev *infraDevice
	isReal := false
	if !isDemo {
		row := s.pool.QueryRow(ctx, `
			SELECT `+infraCols+` FROM network_infrastructure
			WHERE id = $1 OR name ILIKE $1 LIMIT 1`, target)
		if r, err := scanMapInfraRow(row.Scan); err == nil {
			dev = &infraDevice{
				id: r.ID, name: r.Name, typ: r.Type, status: r.Status,
				host: r.Host, lat: r.Lat, lng: r.Lng,
				parentID: r.ParentID, capacity: r.Capacity,
				usedCap: r.UsedCapacity, desc: r.Description,
				address: r.Address, details: r.Details,
				createdAt: strp(fase1.FormatISOms(r.CreatedAt)),
				updatedAt: strp(fase1.FormatISOms(r.UpdatedAt)),
			}
			isReal = true
		}
	}
	if dev == nil && forceMock {
		mock := nmFromMock(localMockMapData(s.now()))
		for i := range mock.Infra {
			m := &mock.Infra[i]
			if m.ID == target || JSLower(m.Name) == JSLower(target) {
				capacity := 8
				if v, ok := m.detailStr("capacity"); ok &&
					strings.Contains(v, "16") {
					capacity = 16
				}
				used := 0
				if d, ok := m.Details.(*Obj); ok {
					if v, ok := d.Get("connectedCustomers"); ok {
						if n, ok := v.(float64); ok {
							used = int(n)
						} else if n, ok := v.(int); ok {
							used = n
						}
					}
				}
				dev = &infraDevice{
					id: m.ID, name: m.Name, typ: m.Type, status: m.Status,
					host: m.Host, lat: m.Lat, lng: m.Lng,
					capacity: &capacity, usedCap: &used,
					details: m.Details,
				}
				break
			}
		}
	}
	if dev == nil {
		return nil
	}

	hierNode := func(id, name, typ, status string, lat, lng float64) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("type", typ)
		o.Set("status", status)
		o.Set("latitude", lat)
		o.Set("longitude", lng)
		return o
	}
	var parent *Obj
	if dev.parentID != nil && *dev.parentID != "" {
		var id, name, typ, status string
		var lat, lng float64
		err := s.pool.QueryRow(ctx, `
			SELECT id, name, type, status, latitude::float8,
				longitude::float8 FROM network_infrastructure
			WHERE id = $1 LIMIT 1`, *dev.parentID).
			Scan(&id, &name, &typ, &status, &lat, &lng)
		if err == nil {
			parent = hierNode(id, name, typ, status, lat, lng)
		}
	}
	children := []*Obj{}
	if rows, err := s.pool.Query(ctx, `
		SELECT id, name, type, status, latitude::float8,
			longitude::float8 FROM network_infrastructure
		WHERE parent_id = $1`, dev.id); err == nil {
		for rows.Next() {
			var id, name, typ, status string
			var lat, lng float64
			if err := rows.Scan(&id, &name, &typ, &status,
				&lat, &lng); err != nil {
				break
			}
			children = append(children,
				hierNode(id, name, typ, status, lat, lng))
		}
		rows.Close()
	}
	cables := []*Obj{}
	if rows, err := s.pool.Query(ctx, `
		SELECT id, name, source_id, target_id, cable_type,
			core_capacity, color, length_meters::float8, polyline,
			status FROM network_cables
		WHERE source_id = $1 OR target_id = $1`, dev.id); err == nil {
		for rows.Next() {
			var id, name, sourceID, cableType, color, status string
			var targetID *string
			var core int
			var length *float64
			var polyRaw []byte
			if err := rows.Scan(&id, &name, &sourceID, &targetID,
				&cableType, &core, &color, &length, &polyRaw,
				&status); err != nil {
				break
			}
			var polyline any
			if polyRaw != nil {
				if v, err := ParseJSJSON(polyRaw); err == nil {
					polyline = v
				}
			}
			if !JSTruthy(polyline) {
				polyline = []any{}
			}
			outgoing := sourceID == dev.id
			o := NewObj()
			o.Set("id", id)
			o.Set("name", name)
			o.Set("cableType", cableType)
			o.Set("coreCapacity", core)
			o.Set("color", color)
			if length != nil && *length != 0 {
				o.Set("lengthMeters", *length)
			} else {
				o.Set("lengthMeters", nil)
			}
			o.Set("polyline", polyline)
			o.Set("status", status)
			if outgoing {
				o.Set("direction", "outgoing")
				tid := ""
				if targetID != nil {
					tid = *targetID
				}
				o.Set("connectedNodeId", tid)
			} else {
				o.Set("direction", "incoming")
				o.Set("connectedNodeId", sourceID)
			}
			cables = append(cables, o)
		}
		rows.Close()
	}

	type custSummary struct {
		obj     *Obj
		online  bool
		billing string
	}
	var custs []custSummary
	if dev.typ == "odp" || dev.typ == "odc" {
		if rows, err := s.pool.Query(ctx, `
			SELECT c.id::text, c.name, c.pppoe_username, c.is_online,
				c.optical_power::float8, `+effBillingSQL+`,
				c.address, c.latitude::float8, c.longitude::float8
			FROM customers c
			WHERE c.odp_name ILIKE $1 OR c.odp_name = $1`,
			dev.name); err == nil {
			for rows.Next() {
				var id, name, pppoe, billing string
				var online bool
				var optical, lat, lng *float64
				var address *string
				if err := rows.Scan(&id, &name, &pppoe, &online,
					&optical, &billing, &address, &lat, &lng); err != nil {
					break
				}
				o := NewObj()
				o.Set("id", id)
				o.Set("name", name)
				o.Set("pppoeUsername", pppoe)
				o.Set("isOnline", online)
				if optical != nil && *optical != 0 {
					o.Set("opticalPower", *optical)
				} else {
					o.Set("opticalPower", nil)
				}
				o.Set("billingStatus", billing)
				o.Set("address", address)
				coords := NewObj()
				if lat != nil && *lat != 0 {
					coords.Set("latitude", *lat)
				} else {
					coords.Set("latitude", nil)
				}
				if lng != nil && *lng != 0 {
					coords.Set("longitude", *lng)
				} else {
					coords.Set("longitude", nil)
				}
				o.Set("coordinates", coords)
				custs = append(custs, custSummary{o, online, billing})
			}
			rows.Close()
		}
		if len(custs) == 0 && forceMock {
			mock := nmFromMock(localMockMapData(s.now()))
			for i := range mock.Customers {
				c := &mock.Customers[i]
				if c.OdpName == nil ||
					JSLower(*c.OdpName) != JSLower(dev.name) {
					continue
				}
				o := NewObj()
				o.Set("id", c.ID)
				o.Set("name", c.Name)
				o.Set("pppoeUsername", c.PPPoE)
				o.Set("isOnline", c.Online)
				o.Set("opticalPower", c.Optical)
				o.Set("billingStatus", c.Billing)
				o.Set("address", c.Address)
				coords := NewObj()
				coords.Set("latitude", c.Lat)
				coords.Set("longitude", c.Lng)
				o.Set("coordinates", coords)
				custs = append(custs,
					custSummary{o, c.Online, c.Billing})
			}
		}
	}
	onlineCount, activeBilling, isolatedBilling := 0, 0, 0
	custObjs := make([]*Obj, len(custs))
	for i, c := range custs {
		custObjs[i] = c.obj
		if c.online {
			onlineCount++
		}
		if c.billing == "lunas" {
			activeBilling++
		}
		if c.billing == "isolir" {
			isolatedBilling++
		}
	}
	stats := NewObj()
	stats.Set("total", len(custs))
	stats.Set("online", onlineCount)
	stats.Set("offline", len(custs)-onlineCount)
	stats.Set("activeBilling", activeBilling)
	stats.Set("isolatedBilling", isolatedBilling)

	capacity := dev.capacity
	if (capacity == nil || *capacity == 0) && dev.typ == "odp" {
		c := 16
		capacity = &c
	}
	used := len(custs)
	if dev.usedCap != nil && *dev.usedCap > used {
		used = *dev.usedCap
	}
	var available, utilization any
	if capacity != nil && *capacity != 0 {
		av := *capacity - used
		if av < 0 {
			av = 0
		}
		available = av
		util := JSRound(float64(used) / float64(*capacity) * 100)
		if util > 100 {
			util = 100
		}
		utilization = util
	}

	var hardware *Obj
	if dev.typ == "router" || dev.typ == "olt" {
		table := "routers"
		extra := ""
		if dev.typ == "olt" {
			table = "olts"
			extra = ", brand"
		}
		cond := `name ILIKE $1`
		args := []any{dev.name}
		if dev.host != nil && *dev.host != "" {
			cond = `(host = $2 OR name ILIKE $1)`
			args = append(args, *dev.host)
		}
		var id, name, host, status string
		var brand *string
		var lastSeen *time.Time
		scanArgs := []any{&id, &name, &host, &status, &lastSeen}
		if dev.typ == "olt" {
			scanArgs = append(scanArgs, &brand)
		}
		err := s.pool.QueryRow(ctx, `
			SELECT id::text, name, host, status, last_seen_at`+extra+`
			FROM `+table+` WHERE `+cond+` LIMIT 1`, args...).
			Scan(scanArgs...)
		if err == nil {
			hardware = NewObj()
			hardware.Set("linkedDeviceId", id)
			if dev.typ == "router" {
				hardware.Set("status", status)
				model := "MikroTik CCR Series"
				if d, ok := dev.details.(*Obj); ok {
					if v, ok := d.Get("model"); ok && JSTruthy(v) {
						model = JSString(v)
					}
				}
				hardware.Set("model", model)
			} else {
				hardware.Set("brand", brand)
				hardware.Set("status", status)
			}
			if lastSeen != nil {
				hardware.Set("lastSeenAt", fase1.FormatISOms(*lastSeen))
			}
		}
	}

	device := NewObj()
	device.Set("id", dev.id)
	device.Set("name", dev.name)
	device.Set("type", dev.typ)
	if dev.host != nil && *dev.host != "" {
		device.Set("host", *dev.host)
	}
	device.Set("status", dev.status)
	device.Set("latitude", dev.lat)
	device.Set("longitude", dev.lng)
	device.Set("parentId", dev.parentID)
	device.Set("capacity", capacity)
	device.Set("usedCapacity", used)
	device.Set("availableCapacity", available)
	device.Set("utilizationPercent", utilization)
	device.Set("description", dev.desc)
	device.Set("address", dev.address)
	if JSTruthy(dev.details) {
		device.Set("details", dev.details)
	}
	if dev.createdAt != nil {
		device.Set("createdAt", *dev.createdAt)
	}
	if dev.updatedAt != nil {
		device.Set("updatedAt", *dev.updatedAt)
	}
	provider := "Mock Simulation Demo"
	if isReal {
		provider = "PostgreSQL Live"
	}
	out := NewObj()
	out.Set("device", device)
	out.Set("parent", parent)
	out.Set("children", children)
	out.Set("cables", cables)
	out.Set("customers", custObjs)
	out.Set("customerStats", stats)
	out.Set("hardwareStats", hardware)
	out.Set("dataSource", dataSourceObj(provider, isReal, s.now()))
	return out
}

// --- hierarchy ---

// Hierarchy = getNetworkHierarchyData (query diabaikan, mock tak
// terjangkau; error DB ditelan, pohon sintetis provider live).
func (s *MapReadStore) Hierarchy(ctx context.Context) *Obj {
	type rawInfra struct {
		id, name, typ, status string
		host                  *string
		lat, lng              float64
		parentID              *string
		hasParent             bool
		capacity, usedCap     *int
	}
	type rawCust struct {
		id, name, pppoe, billing string
		online                   bool
		optical, lat, lng        *float64
		odpName                  *string
	}
	var infra []rawInfra
	var custs []rawCust
	mapInfraRows, err := s.mapInfraRows(ctx, true)
	if err == nil {
		var custRows []rawCust
		rows, qerr := s.pool.Query(ctx, `
			SELECT c.id::text, c.name, c.pppoe_username, c.is_online,
				c.optical_power::float8, `+effBillingSQL+`,
				c.latitude::float8, c.longitude::float8, c.odp_name
			FROM customers c ORDER BY c.name ASC`)
		if qerr == nil {
			for rows.Next() {
				var c rawCust
				if err := rows.Scan(&c.id, &c.name, &c.pppoe, &c.online,
					&c.optical, &c.billing, &c.lat, &c.lng,
					&c.odpName); err != nil {
					qerr = err
					break
				}
				if c.optical != nil && *c.optical == 0 {
					c.optical = nil
				}
				if c.lat != nil && *c.lat == 0 {
					c.lat = nil
				}
				if c.lng != nil && *c.lng == 0 {
					c.lng = nil
				}
				custRows = append(custRows, c)
			}
			rows.Close()
			if rows.Err() != nil {
				qerr = rows.Err()
			}
		}
		if qerr == nil && (len(mapInfraRows) > 0 || len(custRows) > 0) {
			for _, r := range mapInfraRows {
				infra = append(infra, rawInfra{
					id: r.ID, name: r.Name, typ: r.Type, status: r.Status,
					host: r.Host, lat: r.Lat, lng: r.Lng,
					parentID: r.ParentID, hasParent: true,
					capacity: r.Capacity, usedCap: r.UsedCapacity,
				})
			}
			custs = custRows
		}
	}

	byOdp := map[string][]rawCust{}
	for _, c := range custs {
		if c.odpName == nil || *c.odpName == "" {
			continue
		}
		key := JSLower(fase1.JSTrim(*c.odpName))
		byOdp[key] = append(byOdp[key], c)
	}
	leafObj := func(c rawCust) *Obj {
		o := NewObj()
		o.Set("id", c.id)
		o.Set("name", c.name)
		o.Set("pppoeUsername", c.pppoe)
		o.Set("isOnline", c.online)
		o.Set("opticalPower", c.optical)
		o.Set("billingStatus", c.billing)
		o.Set("latitude", c.lat)
		o.Set("longitude", c.lng)
		o.Set("odpName", c.odpName)
		return o
	}
	type odpNode struct {
		raw       rawInfra
		capacity  int
		used      int
		customers []rawCust
		obj       *Obj
	}
	var odpNodes []*odpNode
	for _, i := range infra {
		if i.typ != "odp" {
			continue
		}
		connected := byOdp[JSLower(fase1.JSTrim(i.name))]
		capacity := 16
		if i.capacity != nil && *i.capacity != 0 {
			capacity = *i.capacity
		}
		used := len(connected)
		if i.usedCap != nil && *i.usedCap > used {
			used = *i.usedCap
		}
		n := &odpNode{raw: i, capacity: capacity, used: used,
			customers: connected}
		leaves := make([]*Obj, len(connected))
		for j, c := range connected {
			leaves[j] = leafObj(c)
		}
		o := NewObj()
		o.Set("id", i.id)
		o.Set("name", i.name)
		o.Set("type", "odp")
		o.Set("status", i.status)
		o.Set("latitude", i.lat)
		o.Set("longitude", i.lng)
		o.Set("capacity", capacity)
		o.Set("usedCapacity", used)
		o.Set("parentId", i.parentID)
		o.Set("customers", leaves)
		n.obj = o
		odpNodes = append(odpNodes, n)
	}
	var odcItems []rawInfra
	for _, i := range infra {
		if i.typ == "odc" {
			odcItems = append(odcItems, i)
		}
	}
	if len(odcItems) == 0 && len(odpNodes) > 0 {
		var sumLat, sumLng float64
		for _, n := range odpNodes {
			sumLat += n.raw.lat
			sumLng += n.raw.lng
		}
		cap72 := 72
		used := len(odpNodes) * 8
		odcItems = []rawInfra{{
			id: "odc-hub-ttj-01", name: "ODC-TTJ-CAB-01", typ: "odc",
			status:   "active",
			lat:      sumLat/float64(len(odpNodes)) + 0.0008,
			lng:      sumLng/float64(len(odpNodes)) + 0.0008,
			capacity: &cap72, usedCap: &used,
		}}
	}
	type odcNode struct {
		raw  rawInfra
		odps []*odpNode
		obj  *Obj
	}
	var odcNodes []*odcNode
	for _, odc := range odcItems {
		var childOdps []*odpNode
		seg := ""
		if parts := strings.Split(odc.name, "-"); len(parts) > 1 {
			seg = JSLower(parts[1])
		}
		for _, odp := range odpNodes {
			noParent := odp.raw.parentID == nil || *odp.raw.parentID == ""
			if (odp.raw.parentID != nil && *odp.raw.parentID == odc.id) ||
				(noParent && len(odcItems) == 1) ||
				(noParent && strings.Contains(JSLower(odp.raw.name), seg)) {
				childOdps = append(childOdps, odp)
			}
		}
		capacity := 72
		if odc.capacity != nil && *odc.capacity != 0 {
			capacity = *odc.capacity
		}
		used := len(childOdps) * 4
		if odc.usedCap != nil && *odc.usedCap != 0 {
			used = *odc.usedCap
		}
		odpObjs := make([]*Obj, len(childOdps))
		for j, n := range childOdps {
			odpObjs[j] = n.obj
		}
		o := NewObj()
		o.Set("id", odc.id)
		o.Set("name", odc.name)
		o.Set("type", "odc")
		o.Set("status", odc.status)
		o.Set("latitude", odc.lat)
		o.Set("longitude", odc.lng)
		o.Set("capacity", capacity)
		o.Set("usedCapacity", used)
		if odc.hasParent {
			o.Set("parentId", odc.parentID)
		}
		o.Set("odps", odpObjs)
		odcNodes = append(odcNodes, &odcNode{odc, childOdps, o})
	}
	var rootItems []rawInfra
	for _, i := range infra {
		if i.typ == "server" || i.typ == "router" || i.typ == "olt" {
			rootItems = append(rootItems, i)
		}
	}
	if len(rootItems) == 0 {
		rootItems = []rawInfra{{
			id: "core-server-01", name: "Core Gateway & BGP Server",
			typ: "server", host: strp("10.10.0.1"), status: "active",
			lat: -2.5786, lng: 101.2185,
		}}
	}
	type rootNode struct {
		raw        rawInfra
		odcs       []*odcNode
		directOdps []*odpNode
		obj        *Obj
	}
	var roots []*rootNode
	for _, root := range rootItems {
		var childOdcs []*odcNode
		for _, odc := range odcNodes {
			if (odc.raw.parentID != nil && *odc.raw.parentID == root.id) ||
				odc.raw.parentID == nil || *odc.raw.parentID == "" {
				childOdcs = append(childOdcs, odc)
			}
		}
		var directOdps []*odpNode
		for _, odp := range odpNodes {
			if odp.raw.parentID == nil || *odp.raw.parentID != root.id {
				continue
			}
			inChild := false
			for _, odc := range childOdcs {
				for _, o := range odc.odps {
					if o.raw.id == odp.raw.id {
						inChild = true
					}
				}
			}
			if !inChild {
				directOdps = append(directOdps, odp)
			}
		}
		odcObjs := make([]*Obj, len(childOdcs))
		for j, n := range childOdcs {
			odcObjs[j] = n.obj
		}
		odpObjs := make([]*Obj, len(directOdps))
		for j, n := range directOdps {
			odpObjs[j] = n.obj
		}
		o := NewObj()
		o.Set("id", root.id)
		o.Set("name", root.name)
		o.Set("type", root.typ)
		if root.host != nil && *root.host != "" {
			o.Set("host", *root.host)
		}
		o.Set("status", root.status)
		o.Set("latitude", root.lat)
		o.Set("longitude", root.lng)
		o.Set("odcs", odcObjs)
		o.Set("directOdps", odpObjs)
		roots = append(roots, &rootNode{root, childOdcs, directOdps, o})
	}
	links := []*Obj{}
	link := func(srcID, srcName, srcType, tgtID, tgtName, tgtType string,
		srcLat, srcLng, tgtLat, tgtLng float64, tier int, color,
		status string) {
		o := NewObj()
		o.Set("id", "link-"+srcID+"-"+tgtID)
		o.Set("sourceId", srcID)
		o.Set("sourceName", srcName)
		o.Set("sourceType", srcType)
		o.Set("targetId", tgtID)
		o.Set("targetName", tgtName)
		o.Set("targetType", tgtType)
		o.Set("sourceCoords", []any{srcLat, srcLng})
		o.Set("targetCoords", []any{tgtLat, tgtLng})
		o.Set("tier", tier)
		o.Set("color", color)
		o.Set("status", status)
		links = append(links, o)
	}
	activeInactive := func(status string) string {
		if status == "active" {
			return "active"
		}
		return "inactive"
	}
	custLinks := func(odp *odpNode) {
		for _, c := range odp.customers {
			if c.lat == nil || c.lng == nil {
				continue
			}
			color, status := "#ef4444", "offline"
			if c.online {
				color, status = "#10b981", "online"
			}
			link(odp.raw.id, odp.raw.name, "odp", c.id, c.name,
				"customer", odp.raw.lat, odp.raw.lng, *c.lat, *c.lng,
				3, color, status)
		}
	}
	for _, root := range roots {
		for _, odc := range root.odcs {
			link(root.raw.id, root.raw.name, root.raw.typ,
				odc.raw.id, odc.raw.name, "odc",
				root.raw.lat, root.raw.lng, odc.raw.lat, odc.raw.lng,
				1, "#8b5cf6", activeInactive(odc.raw.status))
			for _, odp := range odc.odps {
				link(odc.raw.id, odc.raw.name, "odc",
					odp.raw.id, odp.raw.name, "odp",
					odc.raw.lat, odc.raw.lng, odp.raw.lat, odp.raw.lng,
					2, "#06b6d4", activeInactive(odp.raw.status))
				custLinks(odp)
			}
		}
		for _, odp := range root.directOdps {
			link(root.raw.id, root.raw.name, root.raw.typ,
				odp.raw.id, odp.raw.name, "odp",
				root.raw.lat, root.raw.lng, odp.raw.lat, odp.raw.lng,
				2, "#3b82f6", activeInactive(odp.raw.status))
			custLinks(odp)
		}
	}
	online := 0
	for _, c := range custs {
		if c.online {
			online++
		}
	}
	rootObjs := make([]*Obj, len(roots))
	for i, r := range roots {
		rootObjs[i] = r.obj
	}
	summary := NewObj()
	summary.Set("totalRoots", len(roots))
	summary.Set("totalOdcs", len(odcNodes))
	summary.Set("totalOdps", len(odpNodes))
	summary.Set("totalCustomers", len(custs))
	summary.Set("onlineCustomers", online)
	summary.Set("offlineCustomers", len(custs)-online)
	data := NewObj()
	data.Set("roots", rootObjs)
	data.Set("allNodesCount",
		len(roots)+len(odcNodes)+len(odpNodes)+len(custs))
	data.Set("links", links)
	data.Set("summary", summary)
	data.Set("dataSource", dataSourceObj("PostgreSQL Live", true, s.now()))
	out := NewObj()
	out.Set("ok", true)
	out.Set("success", true)
	out.Set("data", data)
	return out
}

// --- layers ---

// Layers = getMapLayersData; layer asing -> penuh. Layer warisan
// Object.prototype lolos operator `in` legacy: __proto__ bernilai
// objek -> data {}, sisanya (constructor/toString/dll) fungsi ->
// hilang saat serialisasi JSON, jadi respons hanya {success:true}
// tanpa kunci data (gerbang korpus B4).
func (s *MapReadStore) Layers(ctx context.Context, layer *string) (*Obj, error) {
	base, err := s.networkMapData(ctx, false)
	if err != nil {
		return nil, err
	}
	if layer != nil {
		switch *layer {
		case "__proto__":
			out := NewObj()
			out.Set("success", true)
			out.Set("data", NewObj())
			return out, nil
		case "constructor", "toString", "toLocaleString", "valueOf",
			"hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable",
			"__defineGetter__", "__defineSetter__",
			"__lookupGetter__", "__lookupSetter__":
			out := NewObj()
			out.Set("success", true)
			return out, nil
		}
	}
	cables := []*Obj{}
	if rows, err := s.pool.Query(ctx, `
		SELECT id, name, cable_type, polyline, color, core_capacity
		FROM network_cables`); err == nil {
		var loaded []*Obj
		ok := true
		for rows.Next() {
			var id, name, color string
			var cableType *string
			var polyRaw []byte
			var core int
			if err := rows.Scan(&id, &name, &cableType, &polyRaw,
				&color, &core); err != nil {
				ok = false
				break
			}
			var path any
			if polyRaw != nil {
				v, err := ParseJSJSON(polyRaw)
				if err != nil {
					ok = false
					break
				}
				path = v
			}
			typ := "drop"
			if cableType != nil && *cableType != "" {
				typ = *cableType
			}
			o := NewObj()
			o.Set("id", id)
			o.Set("name", name)
			o.Set("type", typ)
			o.Set("path", path)
			o.Set("color", color)
			o.Set("fiberCapacity", core)
			loaded = append(loaded, o)
		}
		rows.Close()
		if ok && rows.Err() == nil && len(loaded) > 0 {
			cables = loaded
		}
	}
	coverage := []*Obj{}
	geocoded := 0
	for i := range base.Customers {
		if base.Customers[i].Lat != nil && base.Customers[i].Lng != nil {
			geocoded++
		}
	}
	for i := range base.Infra {
		odp := &base.Infra[i]
		if odp.Type != "odp" {
			continue
		}
		var connected any
		if d, ok := odp.Details.(*Obj); ok {
			if v, ok := d.Get("connectedCustomers"); ok {
				if _, isNum := v.(float64); isNum {
					connected = v
				} else if _, isInt := v.(int); isInt {
					connected = v
				}
			}
		}
		if connected == nil {
			count := 0
			for j := range base.Customers {
				if base.Customers[j].OdpName != nil &&
					*base.Customers[j].OdpName == odp.Name {
					count++
				}
			}
			connected = count
		}
		o := NewObj()
		o.Set("id", "coverage-"+odp.ID)
		o.Set("odpName", odp.Name)
		o.Set("center", []any{odp.Lat, odp.Lng})
		o.Set("radiusMeters", 150)
		o.Set("connectedCustomers", connected)
		o.Set("color", "#3b82f6")
		coverage = append(coverage, o)
	}
	custObjs := make([]*Obj, len(base.Customers))
	for i := range base.Customers {
		custObjs[i] = base.Customers[i].toObj()
	}
	infraObjs := make([]*Obj, len(base.Infra))
	for i := range base.Infra {
		infraObjs[i] = base.Infra[i].toObj()
	}
	layerObj := func(id, name, typ string, visible bool, count int,
		data any) *Obj {
		o := NewObj()
		o.Set("id", id)
		o.Set("name", name)
		o.Set("type", typ)
		o.Set("visibleDefault", visible)
		o.Set("itemCount", count)
		o.Set("data", data)
		return o
	}
	layers := NewObj()
	layers.Set("tiles", layerObj("tiles", "Lapis Peta Dasar (Tiles)",
		"tiles", true, 3, tileProvidersObj()))
	layers.Set("customers", layerObj("customers", "Lapis Titik Pelanggan",
		"points", true, len(custObjs), custObjs))
	layers.Set("infrastructure", layerObj("infrastructure",
		"Lapis Titik Infrastruktur (Router/OLT/ODP)", "points", true,
		len(infraObjs), infraObjs))
	layers.Set("cables", layerObj("cables",
		"Lapis Jalur Kabel Serat Optik", "polylines", true,
		len(cables), cables))
	layers.Set("coverage", layerObj("coverage",
		"Lapis Zona Cakupan ODP", "circles", false,
		len(coverage), coverage))
	if layer != nil && *layer != "" {
		if v, ok := layers.Get(*layer); ok {
			out := NewObj()
			out.Set("success", true)
			out.Set("data", v)
			return out, nil
		}
	}
	summary := NewObj()
	summary.Set("totalCustomers", len(base.Customers))
	summary.Set("geocodedCustomers", geocoded)
	summary.Set("totalInfrastructure", len(base.Infra))
	summary.Set("totalCableRoutes", len(cables))
	summary.Set("totalCoverageZones", len(coverage))
	data := NewObj()
	data.Set("layers", layers)
	data.Set("summary", summary)
	data.Set("dataSource", base.DataSrc)
	out := NewObj()
	out.Set("success", true)
	out.Set("data", data)
	return out, nil
}

// --- markers ---

// Markers = getMapMarkersData.
func (s *MapReadStore) Markers(ctx context.Context, typ, status, search string) (*Obj, error) {
	base, err := s.networkMapData(ctx, false)
	if err != nil {
		return nil, err
	}
	type marker struct {
		obj       *Obj
		typ       string
		online    bool
		status    string
		optical   string
		name, id  string
		odp, host *string
		address   *string
		pppoe     string
		serial    *string
	}
	unmapped := 0
	var custMarkers, devMarkers []marker
	for i := range base.Customers {
		c := &base.Customers[i]
		if c.Lat == nil || c.Lng == nil {
			unmapped++
			continue
		}
		category := "unknown"
		if c.Optical != nil {
			switch {
			case *c.Optical <= -25:
				category = "critical"
			case *c.Optical <= -23:
				category = "warning"
			default:
				category = "normal"
			}
		}
		st := "offline"
		if c.Online {
			st = "online"
		}
		details := NewObj()
		details.Set("pppoeUsername", c.PPPoE)
		details.Set("routerId", c.RouterID)
		if c.RouterName != nil {
			details.Set("routerName", *c.RouterName)
		}
		details.Set("onuDetails", c.Onu)
		o := NewObj()
		o.Set("id", c.ID)
		o.Set("name", c.Name)
		o.Set("type", "customer")
		o.Set("latitude", *c.Lat)
		o.Set("longitude", *c.Lng)
		o.Set("isOnline", c.Online)
		o.Set("status", st)
		o.Set("odpName", c.OdpName)
		o.Set("opticalPower", c.Optical)
		o.Set("opticalCategory", category)
		o.Set("billingStatus", c.Billing)
		o.Set("address", c.Address)
		o.Set("details", details)
		m := marker{obj: o, typ: "customer", online: c.Online,
			status: st, optical: category, name: c.Name, id: c.ID,
			odp: c.OdpName, address: c.Address, pppoe: c.PPPoE}
		if c.Onu != nil {
			m.serial = objStrPtr(c.Onu, "serialNumber")
		}
		custMarkers = append(custMarkers, m)
	}
	for i := range base.Infra {
		inf := &base.Infra[i]
		online := inf.Status == "aktif" || inf.Status == "active"
		o := NewObj()
		o.Set("id", inf.ID)
		o.Set("name", inf.Name)
		o.Set("type", inf.Type)
		o.Set("latitude", inf.Lat)
		o.Set("longitude", inf.Lng)
		o.Set("isOnline", online)
		o.Set("status", inf.Status)
		if inf.Host != nil {
			o.Set("host", *inf.Host)
		}
		if inf.HasDetails {
			o.Set("details", inf.Details)
		}
		devMarkers = append(devMarkers, marker{
			obj: o, typ: inf.Type, online: online, status: inf.Status,
			name: inf.Name, id: inf.ID, host: inf.Host})
	}
	all := append(append([]marker{}, custMarkers...), devMarkers...)
	if typ != "" && typ != "all" {
		if typ == "customers" {
			all = custMarkers
		} else if typ == "devices" {
			all = devMarkers
		} else {
			var next []marker
			for _, m := range all {
				if m.typ == typ {
					next = append(next, m)
				}
			}
			all = next
		}
	}
	if status != "" && status != "all" {
		var next []marker
		for _, m := range all {
			keep := true
			switch status {
			case "online":
				keep = m.online
			case "offline":
				keep = !m.online
			case "critical":
				keep = m.optical == "critical" ||
					m.status == "critical" || m.status == "isolir"
			}
			if keep {
				next = append(next, m)
			}
		}
		all = next
	}
	if fase1.JSTrim(search) != "" {
		needle := JSLower(fase1.JSTrim(search))
		contains := func(p *string) bool {
			return p != nil && strings.Contains(JSLower(*p), needle)
		}
		var next []marker
		for _, m := range all {
			if strings.Contains(JSLower(m.name), needle) ||
				strings.Contains(JSLower(m.id), needle) ||
				contains(m.odp) || contains(m.host) ||
				contains(m.address) ||
				(m.pppoe != "" &&
					strings.Contains(JSLower(m.pppoe), needle)) ||
				contains(m.serial) {
				next = append(next, m)
			}
		}
		all = next
	}
	if all == nil {
		all = []marker{}
	}
	markerObjs := make([]*Obj, len(all))
	custObjs := []*Obj{}
	devObjs := []*Obj{}
	onlineCount, criticalCount := 0, 0
	for i, m := range all {
		markerObjs[i] = m.obj
		if m.typ == "customer" {
			custObjs = append(custObjs, m.obj)
		} else {
			devObjs = append(devObjs, m.obj)
		}
		if m.online {
			onlineCount++
		}
		if m.optical == "critical" {
			criticalCount++
		}
	}
	summary := NewObj()
	summary.Set("total", len(all))
	summary.Set("totalCustomers", len(custObjs))
	summary.Set("totalDevices", len(devObjs))
	summary.Set("unmappedCustomersCount", unmapped)
	summary.Set("onlineCount", onlineCount)
	summary.Set("offlineCount", len(all)-onlineCount)
	summary.Set("criticalOpticsCount", criticalCount)
	data := NewObj()
	data.Set("markers", markerObjs)
	data.Set("customers", custObjs)
	data.Set("devices", devObjs)
	data.Set("summary", summary)
	data.Set("dataSource", base.DataSrc)
	out := NewObj()
	out.Set("success", true)
	out.Set("data", data)
	return out, nil
}

// --- network / unified ---

type NetworkQuery struct {
	IncludeCables    bool
	IncludeHierarchy bool
	Search           string
	Status           string
}

// Network = getCompleteRealMapData (network + unified identik).
func (s *MapReadStore) Network(ctx context.Context, q NetworkQuery) (*Obj, error) {
	search := JSLower(fase1.JSTrim(q.Search))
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
	type rawCust struct {
		id, name, pppoe, routerID, billing string
		routerName, address, odpName       *string
		lat, lng, optical, onuRx           *float64
		online                             bool
		updated                            time.Time
		onuSerial                          *string
		pon, onuIdx                        *int
	}
	var rawCusts []rawCust
	for rows.Next() {
		var c rawCust
		if err := rows.Scan(&c.id, &c.name, &c.pppoe, &c.routerID,
			&c.routerName, &c.address, &c.lat, &c.lng, &c.odpName,
			&c.billing, &c.optical, &c.online, &c.updated,
			&c.onuSerial, &c.pon, &c.onuIdx, &c.onuRx); err != nil {
			rows.Close()
			return nil, err
		}
		rawCusts = append(rawCusts, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rawInfra, err := s.mapInfraRows(ctx, true)
	if err != nil {
		return nil, err
	}

	filteredCusts := rawCusts
	if search != "" {
		var next []rawCust
		for _, c := range filteredCusts {
			if strings.Contains(JSLower(c.name), search) ||
				strings.Contains(JSLower(c.pppoe), search) ||
				(c.odpName != nil && *c.odpName != "" &&
					strings.Contains(JSLower(*c.odpName), search)) {
				next = append(next, c)
			}
		}
		filteredCusts = next
	}
	if q.Status == "online" || q.Status == "offline" {
		var next []rawCust
		for _, c := range filteredCusts {
			if c.online == (q.Status == "online") {
				next = append(next, c)
			}
		}
		filteredCusts = next
	}
	filteredInfra := rawInfra
	if search != "" {
		var next []mapInfraRow
		for _, i := range filteredInfra {
			if strings.Contains(JSLower(i.Name), search) ||
				strings.Contains(JSLower(i.Type), search) ||
				(i.Host != nil && *i.Host != "" &&
					strings.Contains(JSLower(*i.Host), search)) {
				next = append(next, i)
			}
		}
		filteredInfra = next
	}
	if q.Status == "active" || q.Status == "inactive" {
		var next []mapInfraRow
		for _, i := range filteredInfra {
			if (i.Status == "active") == (q.Status == "active") {
				next = append(next, i)
			}
		}
		filteredInfra = next
	}

	online, offline, critical, geocoded := 0, 0, 0, 0
	custObjs := make([]*Obj, 0, len(filteredCusts))
	for _, c := range filteredCusts {
		if c.online {
			online++
		} else {
			offline++
		}
		var optical *float64
		if c.onuRx != nil && *c.onuRx != 0 {
			optical = c.onuRx
		} else if c.optical != nil && *c.optical != 0 {
			optical = c.optical
		}
		if optical != nil && *optical <= -24.5 {
			critical++
		}
		if c.lat != nil && c.lng != nil {
			geocoded++
		}
		o := NewObj()
		o.Set("id", c.id)
		o.Set("name", c.name)
		o.Set("pppoeUsername", c.pppoe)
		o.Set("routerId", c.routerID)
		if c.routerName != nil {
			o.Set("routerName", *c.routerName)
		}
		o.Set("address", c.address)
		if c.lat != nil && *c.lat != 0 {
			o.Set("latitude", *c.lat)
		} else {
			o.Set("latitude", nil)
		}
		if c.lng != nil && *c.lng != 0 {
			o.Set("longitude", *c.lng)
		} else {
			o.Set("longitude", nil)
		}
		o.Set("odpName", c.odpName)
		o.Set("billingStatus", c.billing)
		o.Set("opticalPower", optical)
		o.Set("isOnline", c.online)
		o.Set("lastUpdatedAt", fase1.FormatISOms(c.updated))
		if c.onuSerial != nil && *c.onuSerial != "" {
			onu := NewObj()
			onu.Set("serialNumber", c.onuSerial)
			onu.Set("ponIndex", c.pon)
			onu.Set("onuIndex", c.onuIdx)
			if c.onuRx != nil && *c.onuRx != 0 {
				onu.Set("opticalLevel", *c.onuRx)
			} else {
				onu.Set("opticalLevel", nil)
			}
			o.Set("onuDetails", onu)
		} else {
			o.Set("onuDetails", nil)
		}
		custObjs = append(custObjs, o)
	}
	infraObjs := make([]*Obj, 0, len(filteredInfra))
	for _, i := range filteredInfra {
		o := NewObj()
		o.Set("id", i.ID)
		o.Set("name", i.Name)
		o.Set("type", i.Type)
		if i.Host != nil && *i.Host != "" {
			o.Set("host", *i.Host)
		}
		o.Set("status", i.Status)
		o.Set("latitude", i.Lat)
		o.Set("longitude", i.Lng)
		o.Set("parentId", i.ParentID)
		det := i.Details
		if !JSTruthy(det) {
			det = NewObj()
		}
		o.Set("details", det)
		infraObjs = append(infraObjs, o)
	}
	counts := map[string]int{}
	for _, i := range rawInfra {
		counts[i.Type]++
	}

	type rawCable struct {
		id, name, sourceID, targetType, cableType, color, status string
		targetID                                                 *string
		core                                                     int
		length                                                   *float64
		polyline                                                 any
	}
	var rawCables []rawCable
	if q.IncludeCables {
		if rows, err := s.pool.Query(ctx, `
			SELECT id, name, source_id, target_id, target_type,
				cable_type, core_capacity, color,
				length_meters::float8, polyline, status
			FROM network_cables`); err == nil {
			ok := true
			for rows.Next() {
				var c rawCable
				var polyRaw []byte
				if err := rows.Scan(&c.id, &c.name, &c.sourceID,
					&c.targetID, &c.targetType, &c.cableType, &c.core,
					&c.color, &c.length, &polyRaw, &c.status); err != nil {
					ok = false
					break
				}
				if polyRaw != nil {
					v, err := ParseJSJSON(polyRaw)
					if err != nil {
						ok = false
						break
					}
					c.polyline = v
				}
				rawCables = append(rawCables, c)
			}
			rows.Close()
			if !ok || rows.Err() != nil {
				rawCables = nil
			}
		}
	}
	infraByID := map[string]*mapInfraRow{}
	for i := range rawInfra {
		infraByID[rawInfra[i].ID] = &rawInfra[i]
	}
	custNameByID := map[string]string{}
	for _, c := range rawCusts {
		custNameByID[c.id] = c.name
	}
	var totalLength float64
	cableObjs := make([]*Obj, 0, len(rawCables))
	for _, c := range rawCables {
		length := 0.0
		if c.length != nil && *c.length != 0 {
			length = *c.length
		}
		totalLength += length
		sourceName, sourceType := c.sourceID, "infrastructure"
		if src := infraByID[c.sourceID]; src != nil {
			sourceName, sourceType = src.Name, src.Type
		}
		targetName := "Unassigned Target"
		targetID := ""
		if c.targetID != nil {
			targetID = *c.targetID
			targetName = *c.targetID
			if *c.targetID == "" {
				targetName = "Unassigned Target"
			}
			if tgt := infraByID[*c.targetID]; tgt != nil {
				targetName = tgt.Name
			} else if name, ok := custNameByID[*c.targetID]; ok {
				targetName = name
			}
		}
		status := "offline"
		if c.status == "active" {
			status = "active"
		} else if c.status == "maintenance" {
			status = "warning"
		}
		o := NewObj()
		o.Set("id", c.id)
		o.Set("name", c.name)
		o.Set("sourceId", c.sourceID)
		o.Set("sourceName", sourceName)
		o.Set("sourceType", sourceType)
		o.Set("targetId", targetID)
		o.Set("targetName", targetName)
		o.Set("targetType", c.targetType)
		o.Set("type", c.cableType)
		o.Set("coreCapacity", c.core)
		o.Set("color", c.color)
		o.Set("lengthMeters", length)
		o.Set("estimatedLengthMeters", length)
		o.Set("coordinates", c.polyline)
		o.Set("status", status)
		cableObjs = append(cableObjs, o)
	}

	var hierarchyObjs []*Obj
	var totalRelations *int
	if q.IncludeHierarchy {
		tree, relCount, err := s.deviceHierarchyTree(ctx)
		if err != nil {
			hierarchyObjs = []*Obj{}
			zero := 0
			totalRelations = &zero
		} else {
			hierarchyObjs = tree
			totalRelations = &relCount
		}
	}

	data := NewObj()
	data.Set("customers", custObjs)
	data.Set("infrastructure", infraObjs)
	if q.IncludeCables {
		data.Set("cables", cableObjs)
	}
	if q.IncludeHierarchy {
		data.Set("hierarchy", hierarchyObjs)
	}
	summary := NewObj()
	summary.Set("totalCustomers", len(rawCusts))
	summary.Set("geocodedCustomers", geocoded)
	summary.Set("unmappedCustomers", len(rawCusts)-geocoded)
	summary.Set("onlineCustomers", online)
	summary.Set("offlineCustomers", offline)
	summary.Set("criticalOpticsCount", critical)
	summary.Set("totalDevices", len(rawInfra))
	summary.Set("totalRouters", counts["router"]+counts["server"])
	summary.Set("totalOlts", counts["olt"])
	summary.Set("totalOdps", counts["odp"])
	summary.Set("totalOdcs", counts["odc"])
	summary.Set("totalPoles", counts["pole"])
	summary.Set("totalCables", len(rawCables))
	summary.Set("totalCableLengthMeters", JSRound(totalLength))
	if totalRelations != nil {
		summary.Set("totalRelations", *totalRelations)
	}
	data.Set("summary", summary)
	ds := NewObj()
	ds.Set("provider", "PostgreSQL Database (NOC Operational)")
	ds.Set("isRealData", true)
	ds.Set("registry", registryObjs())
	ds.Set("lastSynchronizedAt", fase1.FormatISOms(s.now()))
	data.Set("dataSource", ds)
	out := NewObj()
	out.Set("success", true)
	out.Set("data", data)
	return out, nil
}

// deviceHierarchyTree = getDeviceHierarchyTree + count relasi.
// Siklus parent_id: legacy JSON.stringify melempar (wrapper 500);
// Go mengembalikan error -> ditelan pemanggil jadi []/0 persis
// catch legacy di real-map-data (selisih tercatat: legacy catch
// hanya untuk query; siklus lolos ke stringify route -> 500.
// Go memilih []/0 agar tak rekursi tak berujung; Q8).
func (s *MapReadStore) deviceHierarchyTree(ctx context.Context) ([]*Obj, int, error) {
	devices, err := s.mapInfraRows(ctx, false)
	if err != nil {
		return nil, 0, err
	}
	type rel struct{ parentPort, childPort, relationType *string }
	relByChild := map[string]rel{}
	rows, err := s.pool.Query(ctx, `
		SELECT child_id, parent_port, child_port, relation_type
		FROM network_device_relations WHERE relation_type = 'hierarchy'`)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var child string
		var r rel
		if err := rows.Scan(&child, &r.parentPort, &r.childPort,
			&r.relationType); err != nil {
			rows.Close()
			return nil, 0, err
		}
		relByChild[child] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var relCount int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM network_device_relations`).
		Scan(&relCount); err != nil {
		return nil, 0, err
	}
	type node struct {
		row      mapInfraRow
		children []*node
	}
	nodes := map[string]*node{}
	var order []*node
	for _, d := range devices {
		n := &node{row: d}
		nodes[d.ID] = n
		order = append(order, n)
	}
	// Deteksi siklus rantai parent.
	for _, n := range order {
		seen := map[string]bool{}
		cur := n
		for cur.row.ParentID != nil && *cur.row.ParentID != "" {
			pid := *cur.row.ParentID
			if seen[pid] {
				return nil, 0, errHierarchyCycle
			}
			seen[pid] = true
			parent, ok := nodes[pid]
			if !ok {
				break
			}
			cur = parent
		}
	}
	var roots []*node
	for _, n := range order {
		if n.row.ParentID != nil && *n.row.ParentID != "" {
			if parent, ok := nodes[*n.row.ParentID]; ok {
				parent.children = append(parent.children, n)
				continue
			}
		}
		roots = append(roots, n)
	}
	var build func(n *node) *Obj
	build = func(n *node) *Obj {
		r := relByChild[n.row.ID]
		o := NewObj()
		o.Set("id", n.row.ID)
		o.Set("name", n.row.Name)
		o.Set("type", n.row.Type)
		o.Set("status", n.row.Status)
		o.Set("latitude", n.row.Lat)
		o.Set("longitude", n.row.Lng)
		o.Set("capacity", n.row.Capacity)
		o.Set("usedCapacity", n.row.UsedCapacity)
		o.Set("parentId", n.row.ParentID)
		o.Set("parentPort", r.parentPort)
		o.Set("childPort", r.childPort)
		if r.relationType != nil {
			o.Set("relationType", *r.relationType)
		} else {
			o.Set("relationType", "hierarchy")
		}
		children := make([]*Obj, len(n.children))
		for i, c := range n.children {
			children[i] = build(c)
		}
		o.Set("children", children)
		return o
	}
	out := make([]*Obj, len(roots))
	for i, r := range roots {
		out[i] = build(r)
	}
	return out, relCount, nil
}

var errHierarchyCycle = &jsJSONError{"siklus hierarki perangkat"}
