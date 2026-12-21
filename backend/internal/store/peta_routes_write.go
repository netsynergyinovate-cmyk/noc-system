package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 12 peta routes/segments/snap/undo mutasi 6 Jalur A,
// flag Next GO_PETA_ROUTES_WRITE literal "1" bawaan mati,
// independen flag baca/devices. Guard map:manage, nol audit.
// Route/segment selalu lokal cable_routes/cable_segments/
// cable_segment_samples; perangkat/pelanggan rujukan dicek data
// gabungan mapData Batch 8 yang sama (hidden = absen). Snap
// OSRM + sampel + snapshot/saveUndo dipakai ulang store Batch
// 11 (snapGeometry/previewSegment/snapshotChanges/
// saveUndoChanges/insertSegment), bukan salinan. Undo global:
// applyUndo memulihkan semua kind camelCase legacy + Batch
// 9-12 dalam satu transaksi, tanpa cek umur/kepemilikan/versi
// persis legacy.

type PetaRoutesWriteStore struct {
	pool    *pgxpool.Pool
	read    *PetaReadStore
	devices *PetaDevicesWriteStore
}

// NewPetaRoutesWriteStore berbagi PetaReadStore +
// PetaDevicesWriteStore (pool, data gabungan, snap OSRM sama).
func NewPetaRoutesWriteStore(read *PetaReadStore,
	devices *PetaDevicesWriteStore) *PetaRoutesWriteStore {
	return &PetaRoutesWriteStore{pool: read.pool, read: read,
		devices: devices}
}

// SetOSRMBaseURL untuk tes (snap manual deterministik).
func (s *PetaRoutesWriteStore) SetOSRMBaseURL(base string) {
	s.devices.SetOSRMBaseURL(base)
}

type CreatePetaRouteInput struct {
	Code          string
	Name          string
	CableType     string
	FiberCapacity float64
	FromDeviceID  string
	ToDeviceID    *string
	Color         *string
}

// CreatePetaRoute = adapter.createCableRoute. Balik Obj data
// {undoId,id,code,...,createdAt,color} urutan kunci legacy.
func (s *PetaRoutesWriteStore) CreatePetaRoute(ctx context.Context,
	in CreatePetaRouteInput, now time.Time) (*Obj, error) {
	if fase1.JSTrim(in.Code) == "" {
		// Error polos legacy -> 500 generik handler.
		return nil, errors.New("Kode jalur kabel wajib diisi.")
	}
	data, err := s.read.mapData(ctx)
	if err != nil {
		return nil, err
	}
	devices := mergedList(data, "devices")
	if findMerged(devices, in.FromDeviceID) == nil ||
		(in.ToDeviceID != nil && *in.ToDeviceID != "" &&
			findMerged(devices, *in.ToDeviceID) == nil) {
		return nil, errPetaDeviceNotFound
	}
	var existing string
	err = s.pool.QueryRow(ctx, `
		SELECT id::text FROM cable_routes WHERE code = $1 LIMIT 1`,
		fase1.JSTrim(in.Code)).Scan(&existing)
	if err != nil && !isNoRows(err) {
		return nil, err
	}
	if err == nil {
		return nil, petaConflictStatus(409, fmt.Sprintf(
			"Kode jalur \"%s\" sudah digunakan. Gunakan kode unik lain.",
			in.Code))
	}
	// fiberCapacity/varchar lewat batas = error DB legacy 500;
	// dicek di titik insert agar urutan 404/409 di atas utuh.
	if in.FiberCapacity != math.Trunc(in.FiberCapacity) ||
		in.FiberCapacity > math.MaxInt32 ||
		in.FiberCapacity < math.MinInt32 {
		return nil, errors.New("fiber_capacity bukan integer")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var toArg any
	if in.ToDeviceID != nil && *in.ToDeviceID != "" {
		toArg = *in.ToDeviceID
	}
	row, err := scanCableRouteRow(tx.QueryRow(ctx, `
		INSERT INTO cable_routes
			(code, name, cable_type, fiber_capacity,
			 from_device_id, to_device_id, color,
			 sampling_interval_m, total_length_m)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 50, 0)
		RETURNING `+cableRouteCols,
		fase1.JSTrim(in.Code), fase1.JSTrim(in.Name), in.CableType,
		int(in.FiberCapacity), in.FromDeviceID, toArg,
		strArgOrNil(in.Color)).Scan)
	if err != nil {
		return nil, err
	}
	undoID, err := saveUndoChanges(ctx, tx,
		"Buat jalur "+objStr(row, "code"),
		[]undoChange{{"route", objStr(row, "id"), nil}}, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("undoId", undoID)
	for _, key := range []string{
		"id", "code", "name", "cableType", "fiberCapacity",
		"fromDeviceId", "toDeviceId", "samplingIntervalM",
		"totalLengthM", "createdAt", "color",
	} {
		v, _ := row.Get(key)
		out.Set(key, v)
	}
	return out, nil
}

type UpdatePetaRouteInput struct {
	Name          *string // sudah trim zod
	Color         *string
	CableType     *string // sudah trim zod
	FiberCapacity *float64
	Pon           *float64
}

var (
	routePonRe    = regexp.MustCompile(`(?i)-PON(\d+)(?:-\d+)?$`)
	routePonSubRe = regexp.MustCompile(`(?i)-PON\d+(?:-\d+)?$`)
	oltPonNameRe  = regexp.MustCompile(`(?i)(\d+)\s*PON`)
	chainNameRe   = regexp.MustCompile(`^(ODP|ODC|TIANG) \d+ `)
)

// routePon = topology.routePon.
func routePon(code string) *float64 {
	m := routePonRe.FindStringSubmatch(code)
	if m == nil {
		return nil
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	return &n
}

// oltPonCount = topology.oltPonCount atas device gabungan.
func oltPonCount(olt *Obj) float64 {
	if v, ok := olt.Get("ponPorts"); ok {
		if list, isList := v.([]*Obj); isList && len(list) > 0 {
			return float64(len(list))
		}
	}
	if m := oltPonNameRe.FindStringSubmatch(
		objStr(olt, "name")); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		return n
	}
	if capacity := mergedFloat(olt, "capacity"); capacity > 0 {
		return capacity
	}
	return 16
}

func jsNumStr(n float64) string { return JSNumberToString(n) }

// UpdatePetaRoute = adapter.updateRoute: PON di kode, rename
// rantai nama otomatis, snapshot route+device, no-op tetap
// undo + updatedAt naik. Balik undoId.
func (s *PetaRoutesWriteStore) UpdatePetaRoute(ctx context.Context,
	id string, in UpdatePetaRouteInput, now time.Time) (string, error) {
	if !petaUUIDRe.MatchString(id) {
		return "", errPetaRouteNotFound
	}
	route, err := scanCableRouteRow(s.pool.QueryRow(ctx,
		`SELECT `+cableRouteCols+` FROM cable_routes
		 WHERE id = $1::uuid LIMIT 1`, id).Scan)
	if err != nil {
		if isNoRows(err) {
			return "", errPetaRouteNotFound
		}
		return "", err
	}
	merged, err := s.read.mapData(ctx)
	if err != nil {
		return "", err
	}
	routeCode := objStr(route, "code")
	routeName := objStr(route, "name")
	oldPon := routePon(routeCode)
	code := routeCode
	if in.Pon != nil && (oldPon == nil || *in.Pon != *oldPon) {
		olt := findMerged(mergedList(merged, "devices"),
			objStr(route, "fromDeviceId"))
		if olt == nil {
			return "", errPetaDeviceNotFound
		}
		count := oltPonCount(olt)
		if *in.Pon < 1 || *in.Pon > count {
			return "", petaConflictStatus(422, fmt.Sprintf(
				"PON %s tidak ada di %s (%s port).",
				jsNumStr(*in.Pon), objStr(olt, "name"),
				jsNumStr(count)))
		}
		for _, r := range mergedList(merged, "routes") {
			if objStr(r, "id") == id ||
				objStr(r, "fromDeviceId") != objStr(olt, "id") {
				continue
			}
			if p := routePon(objStr(r, "code")); p != nil &&
				*p == *in.Pon {
				return "", petaConflictStatus(409, fmt.Sprintf(
					"PON %s sudah dipakai jalur %s.",
					jsNumStr(*in.Pon), objStr(r, "name")))
			}
		}
		if oldPon != nil {
			// Ganti -PON<lama>, sufiks -<urut> dipertahankan.
			loc := routePonSubRe.FindStringIndex(routeCode)
			suffix := ""
			if dash := strings.LastIndex(routeCode, "-"); dash >= 0 &&
				loc != nil && dash > loc[0] {
				// Sufiks urut hanya bila sesudah angka PON.
				rest := routeCode[loc[0]:]
				if m := regexp.MustCompile(
					`(?i)^-PON\d+(-\d+)$`).FindStringSubmatch(rest); m != nil {
					suffix = m[1]
				}
			}
			code = routeCode[:loc[0]] + "-PON" +
				jsNumStr(*in.Pon) + suffix
		} else {
			code = routeCode + "-PON" + jsNumStr(*in.Pon)
		}
	}
	name := routeName
	if in.Name != nil && fase1.JSTrim(*in.Name) != "" {
		name = fase1.JSTrim(*in.Name)
	}
	newPon := oldPon
	if in.Pon != nil {
		newPon = in.Pon
	}
	suffixOf := func(n string, p *float64) string {
		if p != nil && *p != 0 {
			return " " + n + " PON " + jsNumStr(*p)
		}
		return " " + n
	}
	oldSuffix := suffixOf(routeName, oldPon)
	newSuffix := suffixOf(name, newPon)
	chainIDs := map[string]bool{}
	for _, seg := range mergedList(merged, "segments") {
		if objStr(seg, "routeId") != id {
			continue
		}
		if v, ok := seg.Get("toDeviceId"); ok && v != nil {
			chainIDs[JSString(v)] = true
		}
	}
	type rename struct{ id, name string }
	var renamed []rename
	if oldSuffix != newSuffix {
		for _, d := range mergedList(merged, "devices") {
			devID := objStr(d, "id")
			devName := objStr(d, "name")
			if chainIDs[devID] && petaUUIDRe.MatchString(devID) &&
				chainNameRe.MatchString(devName) &&
				strings.HasSuffix(devName, oldSuffix) {
				renamed = append(renamed, rename{devID,
					devName[:len(devName)-len(oldSuffix)] +
						newSuffix})
			}
		}
	}
	// fiberCapacity lewat int4 = error DB legacy di update;
	// urutan sesudah cek PON persis legacy (insert/update tx).
	if in.FiberCapacity != nil &&
		(*in.FiberCapacity != math.Trunc(*in.FiberCapacity) ||
			*in.FiberCapacity > math.MaxInt32 ||
			*in.FiberCapacity < math.MinInt32) {
		return "", errors.New("fiber_capacity bukan integer")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	changes, err := snapshotChanges(ctx, tx, "route", []string{id})
	if err != nil {
		return "", err
	}
	renamedIDs := make([]string, len(renamed))
	for i, r := range renamed {
		renamedIDs[i] = r.id
	}
	deviceChanges, err := snapshotChanges(ctx, tx, "device",
		renamedIDs)
	if err != nil {
		return "", err
	}
	changes = append(changes, deviceChanges...)
	sets := []string{"code = $1", "name = $2"}
	args := []any{code, name}
	add := func(expr string, arg any) {
		args = append(args, arg)
		sets = append(sets, fmt.Sprintf(expr, len(args)))
	}
	if in.Color != nil {
		add("color = $%d", *in.Color)
	}
	if in.CableType != nil && *in.CableType != "" {
		add("cable_type = $%d", *in.CableType)
	}
	if in.FiberCapacity != nil && *in.FiberCapacity != 0 {
		add("fiber_capacity = $%d", int(*in.FiberCapacity))
	}
	args = append(args, now, id)
	if _, err := tx.Exec(ctx,
		`UPDATE cable_routes SET `+strings.Join(sets, ", ")+
			fmt.Sprintf(`, updated_at = $%d WHERE id = $%d::uuid`,
				len(args)-1, len(args)), args...); err != nil {
		return "", err
	}
	for _, r := range renamed {
		if _, err := tx.Exec(ctx, `
			UPDATE map_devices SET name = $1, updated_at = $2
			WHERE id = $3::uuid`, r.name, now, r.id); err != nil {
			return "", err
		}
	}
	undoID, err := saveUndoChanges(ctx, tx, "Ubah jalur "+name,
		changes, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

type CreatePetaSegmentInput struct {
	RouteID      string
	FromDeviceID string
	ToDeviceID   *string
	CustomerID   *string
	Geometry     [][]float64
}

// prepareSegment = adapter.prepareSegment: getMapData cek
// device lalu customer, baru preview snap; route belum dicek.
func (s *PetaRoutesWriteStore) prepareSegment(ctx context.Context,
	fromDeviceID string, toDeviceID, customerID *string,
	geometry [][]float64) (*Obj, segmentPreview, error) {
	merged, err := s.read.mapData(ctx)
	if err != nil {
		return nil, segmentPreview{}, err
	}
	fromDev := findMerged(mergedList(merged, "devices"),
		fromDeviceID)
	if fromDev == nil ||
		(toDeviceID != nil && *toDeviceID != "" &&
			findMerged(mergedList(merged, "devices"),
				*toDeviceID) == nil) {
		return nil, segmentPreview{}, errPetaDeviceNotFound
	}
	if customerID != nil && *customerID != "" &&
		findMerged(mergedList(merged, "customers"),
			*customerID) == nil {
		return nil, segmentPreview{}, errPetaCustomerNotFound
	}
	return fromDev, s.devices.previewSegment(ctx, geometry), nil
}

// CreatePetaSegment = adapter.saveCableSegment. Balik Obj data
// {segment,totalLengthM,undoId}. Id route non-UUID = error
// cast DB 500 persis legacy (insertSegment $1::uuid).
func (s *PetaRoutesWriteStore) CreatePetaSegment(
	ctx context.Context, in CreatePetaSegmentInput,
	now time.Time) (*Obj, error) {
	fromDev, preview, err := s.prepareSegment(ctx,
		in.FromDeviceID, in.ToDeviceID, in.CustomerID, in.Geometry)
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	segment, changes, total, err := s.devices.insertSegment(ctx,
		tx, in.RouteID, in.FromDeviceID, in.ToDeviceID,
		in.CustomerID, preview, objStr(fromDev, "type"), now)
	if err != nil {
		return nil, err
	}
	undoID, err := saveUndoChanges(ctx, tx, "Tambah segmen kabel",
		changes, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("segment", segment)
	out.Set("totalLengthM", total)
	out.Set("undoId", undoID)
	return out, nil
}

// UpdatePetaSegment = adapter.updateCableSegment: preview snap
// dulu, snapshot route+segment, update pasangan id+route,
// sampel diganti, total dihitung ulang. Balik Obj data
// {totalLengthM,undoId}.
func (s *PetaRoutesWriteStore) UpdatePetaSegment(
	ctx context.Context, routeID, segmentID string,
	geometry [][]float64, now time.Time) (*Obj, error) {
	preview := s.devices.previewSegment(ctx, geometry)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	changes, err := snapshotChanges(ctx, tx, "route",
		[]string{routeID})
	if err != nil {
		return nil, err
	}
	segmentChanges, err := snapshotChanges(ctx, tx, "segment",
		[]string{segmentID})
	if err != nil {
		return nil, err
	}
	changes = append(changes, segmentChanges...)
	geomRaw, _ := json.Marshal(preview.geometry)
	var snappedAt any
	if preview.snapped {
		snappedAt = now
	}
	tag, err := tx.Exec(ctx, `
		UPDATE cable_segments
		SET geometry = $1::jsonb, length_m = $2, snapped = $3,
			snap_provider = $4, snap_tolerance_m = 30,
			snapped_at = $5, updated_at = $6
		WHERE id = $7::uuid AND route_id = $8::uuid`,
		string(geomRaw), preview.lengthM, preview.snapped,
		preview.snapProvider, snappedAt, now, segmentID, routeID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, &PetaError{404, "NOT_FOUND",
			"Segmen jalur tidak ditemukan."}
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM cable_segment_samples
		WHERE segment_id = $1::uuid`, segmentID); err != nil {
		return nil, err
	}
	for _, sm := range preview.samples {
		if _, err := tx.Exec(ctx, `
			INSERT INTO cable_segment_samples
				(segment_id, sequence, latitude, longitude,
				 cumulative_m)
			VALUES ($1::uuid, $2, $3, $4, $5)`,
			segmentID, sm.seq, sm.lat, sm.lng, sm.cum); err != nil {
			return nil, err
		}
	}
	total, err := recomputeRouteTotal(ctx, tx, routeID, now)
	if err != nil {
		return nil, err
	}
	undoID, err := saveUndoChanges(ctx, tx, "Rapikan segmen kabel",
		changes, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("totalLengthM", total)
	out.Set("undoId", undoID)
	return out, nil
}

// PreviewPetaSegment = adapter.previewSegment untuk snap:
// tanpa DB/undo, OSRM gagal = manual 200. Balik Obj data
// {geometry,snapped,snapProvider,reason,lengthM}.
func (s *PetaRoutesWriteStore) PreviewPetaSegment(
	ctx context.Context, geometry [][]float64) (*Obj, error) {
	if len(geometry) < 2 {
		return nil, petaConflict(
			"Geometri jalur memerlukan minimal 2 titik koordinat.")
	}
	preview := s.devices.previewSegment(ctx, geometry)
	geomAny := make([]any, len(preview.geometry))
	for i, p := range preview.geometry {
		geomAny[i] = []any{p[0], p[1]}
	}
	out := NewObj()
	out.Set("geometry", geomAny)
	out.Set("snapped", preview.snapped)
	out.Set("snapProvider", preview.snapProvider)
	if preview.snapped {
		out.Set("reason", nil)
	} else {
		out.Set("reason",
			"Tidak ada jalan dalam radius 30 m dari titik jalur.")
	}
	out.Set("lengthM", preview.lengthM)
	return out, nil
}

// --- applyUndo global (undo.ts) ---

// undoTableSpec: kolom camelCase snapshot -> kolom DB, urutan
// persis skema Drizzle tiap tabel.
type undoTableSpec struct {
	table string
	cols  [][2]string // camel, snake
}

var undoTables = map[string]undoTableSpec{
	"device": {"map_devices", [][2]string{
		{"id", "id"}, {"name", "name"}, {"type", "type"},
		{"latitude", "latitude"}, {"longitude", "longitude"},
		{"capacity", "capacity"}, {"status", "status"},
		{"parentDeviceId", "parent_device_id"},
		{"notes", "notes"}, {"splitterRatio", "splitter_ratio"},
		{"splitterTap", "splitter_tap"}, {"odcPort", "odc_port"},
		{"centralOltId", "central_olt_id"},
		{"createdAt", "created_at"}, {"updatedAt", "updated_at"},
	}},
	"customer": {"map_customers", [][2]string{
		{"id", "id"}, {"name", "name"},
		{"customerNumber", "customer_number"},
		{"address", "address"}, {"region", "region"},
		{"status", "status"}, {"billingStatus", "billing_status"},
		{"packagePlan", "package_plan"},
		{"monthlyFee", "monthly_fee"},
		{"opticalPower", "optical_power"},
		{"onuSerial", "onu_serial"}, {"cpeSsid", "cpe_ssid"},
		{"cpeIp", "cpe_ip"}, {"cpeHosts", "cpe_hosts"},
		{"latitude", "latitude"}, {"longitude", "longitude"},
		{"odpId", "odp_id"}, {"odpPort", "odp_port"},
		{"createdAt", "created_at"}, {"updatedAt", "updated_at"},
	}},
	"route": {"cable_routes", [][2]string{
		{"id", "id"}, {"code", "code"}, {"name", "name"},
		{"cableType", "cable_type"},
		{"fiberCapacity", "fiber_capacity"},
		{"fromDeviceId", "from_device_id"},
		{"toDeviceId", "to_device_id"},
		{"samplingIntervalM", "sampling_interval_m"},
		{"totalLengthM", "total_length_m"}, {"color", "color"},
		{"createdAt", "created_at"}, {"updatedAt", "updated_at"},
	}},
	"segment": {"cable_segments", [][2]string{
		{"id", "id"}, {"routeId", "route_id"},
		{"fromDeviceId", "from_device_id"},
		{"toDeviceId", "to_device_id"},
		{"customerId", "customer_id"}, {"sequence", "sequence"},
		{"geometry", "geometry"}, {"lengthM", "length_m"},
		{"snapped", "snapped"}, {"snapProvider", "snap_provider"},
		{"snapToleranceM", "snap_tolerance_m"},
		{"snappedAt", "snapped_at"},
		{"createdAt", "created_at"}, {"updatedAt", "updated_at"},
	}},
	"layer": {"map_layers", [][2]string{
		{"id", "id"}, {"name", "name"},
		{"layerOrder", "layer_order"}, {"opacity", "opacity"},
		{"visible", "visible"}, {"shapes", "shapes"},
		{"createdAt", "created_at"}, {"updatedAt", "updated_at"},
	}},
}

var undoOverrideCols = [][2]string{
	{"entityType", "entity_type"}, {"entityId", "entity_id"},
	{"latitude", "latitude"}, {"longitude", "longitude"},
	{"parentDeviceId", "parent_device_id"},
	{"parentCleared", "parent_cleared"}, {"notes", "notes"},
	{"odpPort", "odp_port"}, {"splitterRatio", "splitter_ratio"},
	{"splitterTap", "splitter_tap"}, {"odcPort", "odc_port"},
	{"deviceType", "device_type"}, {"name", "name"},
	{"centralOltId", "central_olt_id"}, {"hidden", "hidden"},
	{"updatedAt", "updated_at"},
}

var undoSampleCols = [][2]string{
	{"id", "id"}, {"segmentId", "segment_id"},
	{"sequence", "sequence"}, {"latitude", "latitude"},
	{"longitude", "longitude"}, {"cumulativeM", "cumulative_m"},
}

// undoArg mengubah nilai JSONB snapshot jadi argumen PG:
// tanggal ISO reviveDates, objek/array jsonb, angka int utuh
// tetap float (pgx cast kolom), lain apa adanya. Kunci asing
// diabaikan pemanggil (hanya kolom spec yang diambil) —
// legacy Drizzle membuang kunci tak dikenal di values().
func undoArg(camel string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch camel {
	case "createdAt", "updatedAt", "snappedAt":
		if s, ok := v.(string); ok {
			t, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return nil, err
			}
			return t, nil
		}
	}
	switch v.(type) {
	case *Obj, []any:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return string(raw), nil
	}
	return v, nil
}

// undoInsertSQL membangun INSERT kolom spec yang hadir di
// before; jsonbExpr untuk geometry/shapes.
func undoRowArgs(before *Obj, cols [][2]string) (
	[]string, []string, []any, error) {
	var names, vals []string
	var args []any
	for _, col := range cols {
		v, present := before.Get(col[0])
		if !present {
			continue
		}
		arg, err := undoArg(col[0], v)
		if err != nil {
			return nil, nil, nil, err
		}
		args = append(args, arg)
		names = append(names, col[1])
		expr := fmt.Sprintf("$%d", len(args))
		if col[0] == "geometry" || col[0] == "shapes" {
			expr += "::jsonb"
		}
		if col[0] == "id" || col[0] == "routeId" ||
			col[0] == "segmentId" {
			expr += "::uuid"
		}
		vals = append(vals, expr)
	}
	return names, vals, args, nil
}

func restoreUndoChange(ctx context.Context, tx pgx.Tx,
	kind, id string, before *Obj) error {
	if kind == "override" {
		entityType, entityID, _ := strings.Cut(id, ":")
		if _, err := tx.Exec(ctx, `
			DELETE FROM map_overrides
			WHERE entity_type = $1 AND entity_id = $2`,
			entityType, entityID); err != nil {
			return err
		}
		if before == nil {
			return nil
		}
		names, vals, args, err := undoRowArgs(before,
			undoOverrideCols)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO map_overrides (`+
				strings.Join(names, ", ")+`) VALUES (`+
				strings.Join(vals, ", ")+`)`, args...)
		return err
	}
	spec, ok := undoTables[kind]
	if !ok {
		return fmt.Errorf("kind undo tidak dikenal: %s", kind)
	}
	if before == nil {
		_, err := tx.Exec(ctx,
			`DELETE FROM `+spec.table+` WHERE id = $1::uuid`, id)
		return err
	}
	names, vals, args, err := undoRowArgs(before, spec.cols)
	if err != nil {
		return err
	}
	sets := make([]string, 0, len(names))
	for i, name := range names {
		if name == "id" {
			continue
		}
		sets = append(sets, name+" = "+vals[i])
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO `+spec.table+` (`+strings.Join(names, ", ")+
			`) VALUES (`+strings.Join(vals, ", ")+
			`) ON CONFLICT (id) DO UPDATE SET `+
			strings.Join(sets, ", "), args...); err != nil {
		return err
	}
	if kind != "segment" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM cable_segment_samples
		WHERE segment_id = $1::uuid`, id); err != nil {
		return err
	}
	samplesRaw, present := before.Get("samples")
	if !present || samplesRaw == nil {
		return nil
	}
	samples, isList := samplesRaw.([]any)
	if !isList {
		return errors.New("samples undo bukan array")
	}
	for _, sampleRaw := range samples {
		sample, isObj := sampleRaw.(*Obj)
		if !isObj {
			return errors.New("sampel undo bukan objek")
		}
		names, vals, args, err := undoRowArgs(sample,
			undoSampleCols)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO cable_segment_samples (`+
				strings.Join(names, ", ")+`) VALUES (`+
				strings.Join(vals, ", ")+`)`, args...); err != nil {
			return err
		}
	}
	return nil
}

// ApplyPetaUndo = undo.applyUndo: kunci entri FOR UPDATE,
// pulihkan terbalik semua kind, hapus entri, balik label.
// Absen = 404 kedaluwarsa; entri >24 jam belum ter-purge
// tetap berhasil; malformed/kind asing = error + rollback.
func (s *PetaRoutesWriteStore) ApplyPetaUndo(ctx context.Context,
	id string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var label string
	var changesRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT label, changes FROM map_undo_entries
		WHERE id = $1::uuid FOR UPDATE LIMIT 1`, id).
		Scan(&label, &changesRaw)
	if err != nil {
		if isNoRows(err) {
			return "", &PetaError{404, "NOT_FOUND",
				"Aksi ini sudah dibatalkan atau riwayatnya kedaluwarsa (lebih dari 24 jam)."}
		}
		return "", err
	}
	parsed, err := ParseJSJSON(changesRaw)
	if err != nil {
		return "", err
	}
	changes, isList := parsed.([]any)
	if !isList {
		return "", errors.New("changes undo bukan array")
	}
	for i := len(changes) - 1; i >= 0; i-- {
		change, isObj := changes[i].(*Obj)
		if !isObj {
			return "", errors.New("change undo bukan objek")
		}
		kind := objStr(change, "kind")
		changeID := objStr(change, "id")
		var before *Obj
		if raw, present := change.Get("before"); present &&
			raw != nil {
			obj, isObj := raw.(*Obj)
			if !isObj {
				return "", errors.New("before undo bukan objek")
			}
			before = obj
		}
		if err := restoreUndoChange(ctx, tx, kind, changeID,
			before); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM map_undo_entries WHERE id = $1::uuid`,
		id); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return label, nil
}
