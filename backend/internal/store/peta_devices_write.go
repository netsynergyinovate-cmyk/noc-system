package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 11 peta devices mutasi 6 Jalur A, flag Next
// GO_PETA_DEVICES_WRITE literal "1" bawaan mati, guard
// map:manage, nol audit. Persis adapter legacy: lokal
// map_devices vs override perangkat pusat (data pusat tak pernah
// ditulis), getMapData gabungan Batch 8 yang sama (mapData),
// assertCentral dataset network-infrastructure (hidden lolos),
// selalu satu transaksi snapshot+mutasi+saveUndo+retensi 24 jam,
// undo camelCase multi-change. Cek port tidak atomik persis
// legacy. Snap OSRM self-host env OSRM_BASE_URL, gagal = manual.

type PetaDevicesWriteStore struct {
	pool     *pgxpool.Pool
	read     *PetaReadStore
	osrmBase string
	client   *http.Client
}

// NewPetaDevicesWriteStore berbagi PetaReadStore (pool+router)
// agar data gabungan persis Batch 8.
func NewPetaDevicesWriteStore(read *PetaReadStore) *PetaDevicesWriteStore {
	base := strings.TrimSpace(os.Getenv("OSRM_BASE_URL"))
	if base == "" {
		base = "http://127.0.0.1:5000"
	}
	return &PetaDevicesWriteStore{pool: read.pool, read: read,
		osrmBase: strings.TrimRight(base, "/"),
		client:   &http.Client{Timeout: 4 * time.Second}}
}

// SetOSRMBaseURL untuk tes (snap manual deterministik).
func (s *PetaDevicesWriteStore) SetOSRMBaseURL(base string) {
	s.osrmBase = strings.TrimRight(base, "/")
}

var errPetaRouteNotFound = &PetaError{404, "NOT_FOUND",
	"Jalur kabel tidak ditemukan di data lokal. Jalur lama dari data NOC hanya-baca; buat jalur baru di peta."}

func strArgOrNil(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func petaConflictStatus(status int, msg string) error {
	return &PetaError{status, "CONFLICT", msg}
}

// --- snapshot baris penuh camelCase persis undo.ts ---

const mapDeviceCols = `id::text, name, type, latitude, longitude,
	capacity, status, parent_device_id, notes, splitter_ratio,
	splitter_tap, odc_port, central_olt_id, created_at, updated_at`

func scanMapDeviceRow(scan func(...any) error) (*Obj, error) {
	var id, name, typ, status string
	var lat, lng float64
	var capacity int
	var parent, notes, centralOlt *string
	var ratio, tap, odcPort *int
	var created, updated time.Time
	err := scan(&id, &name, &typ, &lat, &lng, &capacity, &status,
		&parent, &notes, &ratio, &tap, &odcPort, &centralOlt,
		&created, &updated)
	if err != nil {
		return nil, err
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("type", typ)
	o.Set("latitude", lat)
	o.Set("longitude", lng)
	o.Set("capacity", capacity)
	o.Set("status", status)
	o.Set("parentDeviceId", strPtrOrNil(parent))
	o.Set("notes", strPtrOrNil(notes))
	o.Set("splitterRatio", intPtrOrNil(ratio))
	o.Set("splitterTap", intPtrOrNil(tap))
	o.Set("odcPort", intPtrOrNil(odcPort))
	o.Set("centralOltId", strPtrOrNil(centralOlt))
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

const cableRouteCols = `id::text, code, name, cable_type,
	fiber_capacity, from_device_id, to_device_id,
	sampling_interval_m, total_length_m, color, created_at,
	updated_at`

func scanCableRouteRow(scan func(...any) error) (*Obj, error) {
	var id, code, name, cableType, from string
	var to, color *string
	var fiber, sampling int
	var total float64
	var created, updated time.Time
	err := scan(&id, &code, &name, &cableType, &fiber, &from, &to,
		&sampling, &total, &color, &created, &updated)
	if err != nil {
		return nil, err
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("code", code)
	o.Set("name", name)
	o.Set("cableType", cableType)
	o.Set("fiberCapacity", fiber)
	o.Set("fromDeviceId", from)
	o.Set("toDeviceId", strPtrOrNil(to))
	o.Set("samplingIntervalM", sampling)
	o.Set("totalLengthM", total)
	o.Set("color", strPtrOrNil(color))
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

const cableSegmentCols = `id::text, route_id::text, from_device_id,
	to_device_id, customer_id, sequence, geometry, length_m,
	snapped, snap_provider, snap_tolerance_m, snapped_at,
	created_at, updated_at`

func scanCableSegmentRow(scan func(...any) error) (*Obj, error) {
	var id, routeID, from, snapProvider string
	var to, custID *string
	var seq, tolerance int
	var geomRaw []byte
	var length float64
	var snapped bool
	var snappedAt *time.Time
	var created, updated time.Time
	err := scan(&id, &routeID, &from, &to, &custID, &seq, &geomRaw,
		&length, &snapped, &snapProvider, &tolerance, &snappedAt,
		&created, &updated)
	if err != nil {
		return nil, err
	}
	var geometry any
	if geomRaw != nil {
		v, perr := ParseJSJSON(geomRaw)
		if perr != nil {
			return nil, perr
		}
		geometry = v
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("routeId", routeID)
	o.Set("fromDeviceId", from)
	o.Set("toDeviceId", strPtrOrNil(to))
	o.Set("customerId", strPtrOrNil(custID))
	o.Set("sequence", seq)
	o.Set("geometry", geometry)
	o.Set("lengthM", length)
	o.Set("snapped", snapped)
	o.Set("snapProvider", snapProvider)
	o.Set("snapToleranceM", tolerance)
	if snappedAt != nil {
		o.Set("snappedAt", fase1.FormatISOms(*snappedAt))
	} else {
		o.Set("snappedAt", nil)
	}
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

type undoChange struct {
	kind   string
	id     string
	before *Obj
}

// snapshotChanges = snapshot undo.ts: dedup urutan, baris absen
// before null, segmen ikut samples-nya.
func snapshotChanges(ctx context.Context, tx pgx.Tx, kind string,
	ids []string) ([]undoChange, error) {
	var out []undoChange
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var before *Obj
		var row *Obj
		var err error
		switch kind {
		case "device":
			row, err = scanMapDeviceRow(tx.QueryRow(ctx,
				`SELECT `+mapDeviceCols+` FROM map_devices
				 WHERE id = $1::uuid LIMIT 1`, id).Scan)
		case "customer":
			row, err = scanMapCustomerRow(tx.QueryRow(ctx,
				`SELECT `+mapCustomerCols+` FROM map_customers
				 WHERE id = $1::uuid LIMIT 1`, id).Scan)
		case "route":
			row, err = scanCableRouteRow(tx.QueryRow(ctx,
				`SELECT `+cableRouteCols+` FROM cable_routes
				 WHERE id = $1::uuid LIMIT 1`, id).Scan)
		case "segment":
			row, err = scanCableSegmentRow(tx.QueryRow(ctx,
				`SELECT `+cableSegmentCols+` FROM cable_segments
				 WHERE id = $1::uuid LIMIT 1`, id).Scan)
			if err == nil {
				samples, serr := segmentSamples(ctx, tx, id)
				if serr != nil {
					return nil, serr
				}
				row.Set("samples", samples)
			}
		case "layer":
			var lr petaLayerRow
			lr, err = scanPetaLayerRow(tx.QueryRow(ctx,
				`SELECT `+petaLayerCols+` FROM map_layers
				 WHERE id = $1::uuid LIMIT 1`, id).Scan)
			if err == nil {
				row = lr.obj
			}
		case "override":
			entityType, entityID, _ := strings.Cut(id, ":")
			row, err = scanMapOverrideRow(tx.QueryRow(ctx,
				`SELECT `+mapOverrideCols+` FROM map_overrides
				 WHERE entity_type = $1 AND entity_id = $2 LIMIT 1`,
				entityType, entityID).Scan)
		default:
			return nil, fmt.Errorf("kind undo tidak dikenal: %s", kind)
		}
		if err != nil && !isNoRows(err) {
			return nil, err
		}
		if err == nil {
			before = row
		}
		out = append(out, undoChange{kind, id, before})
	}
	return out, nil
}

func segmentSamples(ctx context.Context, tx pgx.Tx,
	segmentID string) ([]*Obj, error) {
	rows, err := tx.Query(ctx, `
		SELECT id::text, segment_id::text, sequence, latitude,
			longitude, cumulative_m
		FROM cable_segment_samples WHERE segment_id = $1::uuid`, segmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Obj{}
	for rows.Next() {
		var id, segID string
		var seq int
		var lat, lng, cum float64
		if err := rows.Scan(&id, &segID, &seq, &lat, &lng, &cum); err != nil {
			return nil, err
		}
		o := NewObj()
		o.Set("id", id)
		o.Set("segmentId", segID)
		o.Set("sequence", seq)
		o.Set("latitude", lat)
		o.Set("longitude", lng)
		o.Set("cumulativeM", cum)
		out = append(out, o)
	}
	return out, rows.Err()
}

// saveUndoChanges = saveUndo legacy multi-change: purge >24 jam,
// INSERT label slice160 + changes jsonb.
func saveUndoChanges(ctx context.Context, tx pgx.Tx, label string,
	changes []undoChange, now time.Time) (string, error) {
	if _, err := tx.Exec(ctx,
		`DELETE FROM map_undo_entries WHERE created_at < $1`,
		now.Add(-24*time.Hour)); err != nil {
		return "", err
	}
	list := make([]any, 0, len(changes))
	for _, c := range changes {
		o := NewObj()
		o.Set("kind", c.kind)
		o.Set("id", c.id)
		if c.before == nil {
			o.Set("before", nil)
		} else {
			o.Set("before", c.before)
		}
		list = append(list, o)
	}
	raw, _ := json.Marshal(list)
	var undoID string
	err := tx.QueryRow(ctx, `
		INSERT INTO map_undo_entries (label, changes)
		VALUES ($1, $2::jsonb) RETURNING id::text`,
		slice160(label), string(raw)).Scan(&undoID)
	return undoID, err
}

// updateLocalDevice = updateLocal legacy device.
func (s *PetaDevicesWriteStore) updateLocalDevice(ctx context.Context,
	id, label string, sets []string, args []any, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	changes, err := snapshotChanges(ctx, tx, "device", []string{id})
	if err != nil {
		return "", err
	}
	args = append(args, now, id)
	if _, err := tx.Exec(ctx,
		`UPDATE map_devices SET `+strings.Join(sets, ", ")+
			fmt.Sprintf(`, updated_at = $%d WHERE id = $%d::uuid`,
				len(args)-1, len(args)), args...); err != nil {
		return "", err
	}
	undoID, err := saveUndoChanges(ctx, tx, label, changes, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

// saveDeviceOverride = saveOverride legacy device.
func (s *PetaDevicesWriteStore) saveDeviceOverride(ctx context.Context,
	id, label string, cols []string, args []any, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	changes, err := snapshotChanges(ctx, tx, "override",
		[]string{"device:" + id})
	if err != nil {
		return "", err
	}
	insertCols := []string{"entity_type", "entity_id"}
	insertVals := []string{"'device'", "$1"}
	updateSets := []string{}
	allArgs := []any{id}
	for i, col := range cols {
		allArgs = append(allArgs, args[i])
		n := len(allArgs)
		insertCols = append(insertCols, col)
		insertVals = append(insertVals, fmt.Sprintf("$%d", n))
		updateSets = append(updateSets, fmt.Sprintf("%s = $%d", col, n))
	}
	allArgs = append(allArgs, now)
	n := len(allArgs)
	insertCols = append(insertCols, "updated_at")
	insertVals = append(insertVals, fmt.Sprintf("$%d", n))
	updateSets = append(updateSets, fmt.Sprintf("updated_at = $%d", n))
	if _, err := tx.Exec(ctx,
		`INSERT INTO map_overrides (`+strings.Join(insertCols, ", ")+
			`) VALUES (`+strings.Join(insertVals, ", ")+
			`) ON CONFLICT (entity_type, entity_id) DO UPDATE SET `+
			strings.Join(updateSets, ", "), allArgs...); err != nil {
		return "", err
	}
	undoID, err := saveUndoChanges(ctx, tx, label, changes, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

func (s *PetaDevicesWriteStore) isLocalDevice(ctx context.Context,
	id string) (bool, error) {
	if !petaUUIDRe.MatchString(id) {
		return false, nil
	}
	var found string
	err := s.pool.QueryRow(ctx,
		`SELECT id::text FROM map_devices WHERE id = $1::uuid LIMIT 1`,
		id).Scan(&found)
	if err != nil {
		if isNoRows(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// assertCentralDevice = assertCentral legacy: id wajib ada di
// dataset pusat network-infrastructure (hidden tetap lolos).
func (s *PetaDevicesWriteStore) assertCentralDevice(ctx context.Context,
	id string) error {
	rows, err := queryMapInfraRows(ctx, s.pool, false)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == id {
			return nil
		}
	}
	return errPetaDeviceNotFound
}

// writeDevice: lokal vs override sesudah cek pemanggil.
func (s *PetaDevicesWriteStore) writeDevice(ctx context.Context,
	id, label string, localSets []string, localArgs []any,
	overrideCols []string, overrideArgs []any, now time.Time) (string, error) {
	local, err := s.isLocalDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if local {
		return s.updateLocalDevice(ctx, id, label, localSets, localArgs, now)
	}
	return s.saveDeviceOverride(ctx, id, label, overrideCols, overrideArgs, now)
}

// mergedParent: parentDeviceId gabungan (string/*string/nil).
func mergedParent(o *Obj) *string {
	v, ok := o.Get("parentDeviceId")
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case string:
		return &t
	case *string:
		return t
	}
	return nil
}

func mergedFloat(o *Obj, key string) float64 {
	v, _ := o.Get(key)
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case *float64:
		if n != nil {
			return *n
		}
	}
	return 0
}

// createsCycle persis topology.ts.
func createsCycle(devices []*Obj, id string, parentID *string) bool {
	parentOf := map[string]*string{}
	for _, d := range devices {
		parentOf[objStr(d, "id")] = mergedParent(d)
	}
	seen := map[string]bool{}
	for cur := parentID; cur != nil && *cur != ""; {
		if *cur == id {
			return true
		}
		if seen[*cur] {
			return false
		}
		seen[*cur] = true
		cur = parentOf[*cur]
	}
	return false
}

// renameForType persis topology.ts (kasus dipertahankan kasar:
// semua huruf kecil -> kecil, selain itu kapital).
func renameForType(name, typ string) string {
	if len(name) < 3 || !strings.EqualFold(name[:2], "od") ||
		(name[2] != 'p' && name[2] != 'P' && name[2] != 'c' &&
			name[2] != 'C') {
		return name
	}
	if len(name) > 3 {
		next := name[3]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') {
			return name
		}
	}
	m := name[:3]
	repl := strings.ToUpper(typ)
	if m == strings.ToLower(m) {
		repl = typ
	}
	return repl + name[3:]
}

var splitterRatios = map[string][]int{"odc": {4, 8, 16}, "odp": {4, 8}}
var tapRatios = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 15, 18, 20,
	22, 25, 28, 30, 35, 40, 45, 50}

func intIn(v int, list []int) bool {
	for _, n := range list {
		if n == v {
			return true
		}
	}
	return false
}

// --- PATCH varian ---

func (s *PetaDevicesWriteStore) UpdatePetaDeviceNotes(ctx context.Context,
	id, notes string, now time.Time) (string, error) {
	label := "Ubah keterangan perangkat"
	local, err := s.isLocalDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if local {
		var arg any
		if notes != "" {
			arg = notes
		}
		return s.updateLocalDevice(ctx, id, label,
			[]string{"notes = $1"}, []any{arg}, now)
	}
	if err := s.assertCentralDevice(ctx, id); err != nil {
		return "", err
	}
	return s.saveDeviceOverride(ctx, id, label,
		[]string{"notes"}, []any{notes}, now)
}

func (s *PetaDevicesWriteStore) mergedDevice(ctx context.Context,
	id string) (*Obj, []*Obj, error) {
	data, err := s.read.mapData(ctx)
	if err != nil {
		return nil, nil, err
	}
	devices := mergedList(data, "devices")
	device := findMerged(devices, id)
	if device == nil {
		return nil, nil, errPetaDeviceNotFound
	}
	return device, devices, nil
}

func (s *PetaDevicesWriteStore) SetPetaDeviceType(ctx context.Context,
	id, typ string, now time.Time) (string, error) {
	device, devices, err := s.mergedDevice(ctx, id)
	if err != nil {
		return "", err
	}
	cur := objStr(device, "type")
	if cur != "odp" && cur != "odc" {
		return "", petaConflict("Hanya ODP dan ODC yang bisa diubah jenisnya.")
	}
	if cur == typ {
		return "", petaConflict(fmt.Sprintf("%s sudah berjenis %s.",
			objStr(device, "name"), strings.ToUpper(typ)))
	}
	if typ == "odp" {
		var seated []string
		for _, d := range devices {
			p := mergedParent(d)
			if p != nil && *p == id {
				if _, ok := mergedInt(d, "odcPort"); ok {
					seated = append(seated, objStr(d, "name"))
				}
			}
		}
		if len(seated) > 0 {
			return "", petaConflictStatus(409, fmt.Sprintf(
				"%s masih terpasang di port %s. Lepas dulu port-nya sebelum mengubahnya menjadi ODP.",
				strings.Join(seated, ", "), objStr(device, "name")))
		}
	}
	name := renameForType(objStr(device, "name"), typ)
	label := fmt.Sprintf("Ubah jenis %s: %s → %s",
		objStr(device, "name"), strings.ToUpper(cur), strings.ToUpper(typ))
	localSets := []string{"type = $1", "name = $2"}
	localArgs := []any{typ, name}
	overrideCols := []string{"device_type", "name"}
	overrideArgs := []any{typ, name}
	if typ == "odc" {
		localSets = append(localSets, "odc_port = NULL")
		overrideCols = append(overrideCols, "odc_port")
		overrideArgs = append(overrideArgs, nil)
	}
	if ratio, ok := mergedInt(device, "splitterRatio"); ok &&
		!intIn(ratio, splitterRatios[typ]) {
		localSets = append(localSets, "splitter_ratio = NULL")
		overrideCols = append(overrideCols, "splitter_ratio")
		overrideArgs = append(overrideArgs, nil)
	}
	return s.writeDevice(ctx, id, label, localSets, localArgs,
		overrideCols, overrideArgs, now)
}

func (s *PetaDevicesWriteStore) SetPetaSplitterTap(ctx context.Context,
	id string, tap *int, now time.Time) (string, error) {
	device, _, err := s.mergedDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if t := objStr(device, "type"); t != "odc" && t != "odp" {
		return "", petaConflict("Splitter rasio hanya untuk ODC dan ODP.")
	}
	if tap != nil && !intIn(*tap, tapRatios) {
		return "", petaConflict("Splitter rasio tidak dikenal.")
	}
	label := "Hapus splitter rasio " + objStr(device, "name")
	var arg any
	if tap != nil && *tap != 0 {
		label = fmt.Sprintf("Splitter rasio %s %d:%d",
			objStr(device, "name"), *tap, 100-*tap)
	}
	if tap != nil {
		arg = *tap
	}
	return s.writeDevice(ctx, id, label,
		[]string{"splitter_tap = $1"}, []any{arg},
		[]string{"splitter_tap"}, []any{arg}, now)
}

func (s *PetaDevicesWriteStore) SetPetaCentralOlt(ctx context.Context,
	id string, oltID *string, now time.Time) (string, error) {
	device, _, err := s.mergedDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if objStr(device, "type") != "server" {
		return "", petaConflict(
			"Hanya titik Server/OLT yang bisa ditautkan ke OLT.")
	}
	label := "Lepas tautan OLT " + objStr(device, "name")
	var arg any
	if oltID != nil && *oltID != "" {
		olts, err := s.read.centralOlts(ctx)
		if err != nil {
			return "", err
		}
		found := false
		for _, o := range olts {
			if o.id == *oltID {
				label = fmt.Sprintf("Tautkan %s ke %s",
					objStr(device, "name"), o.name)
				found = true
				break
			}
		}
		if !found {
			return "", &PetaError{404, "NOT_FOUND",
				"OLT operasional tidak ditemukan di NOC."}
		}
		arg = *oltID
	} else if oltID != nil {
		arg = *oltID
	}
	return s.writeDevice(ctx, id, label,
		[]string{"central_olt_id = $1"}, []any{arg},
		[]string{"central_olt_id"}, []any{arg}, now)
}

func (s *PetaDevicesWriteStore) SetPetaSplitterRatio(ctx context.Context,
	id string, ratio *int, now time.Time) (string, error) {
	device, _, err := s.mergedDevice(ctx, id)
	if err != nil {
		return "", err
	}
	typ := objStr(device, "type")
	if typ != "odc" && typ != "odp" {
		return "", petaConflict("Rasio splitter hanya untuk ODC dan ODP.")
	}
	allowed := splitterRatios[typ]
	if ratio != nil && !intIn(*ratio, allowed) {
		parts := make([]string, len(allowed))
		for i, r := range allowed {
			parts[i] = fmt.Sprintf("1:%d", r)
		}
		return "", petaConflict(fmt.Sprintf(
			"Rasio %s harus salah satu dari %s.",
			strings.ToUpper(typ), strings.Join(parts, ", ")))
	}
	label := "Kosongkan rasio splitter " + objStr(device, "name")
	var arg any
	if ratio != nil && *ratio != 0 {
		label = fmt.Sprintf("Rasio splitter %s 1:%d",
			objStr(device, "name"), *ratio)
	}
	if ratio != nil {
		arg = *ratio
	}
	return s.writeDevice(ctx, id, label,
		[]string{"splitter_ratio = $1"}, []any{arg},
		[]string{"splitter_ratio"}, []any{arg}, now)
}

// --- location / parent / port ---

func (s *PetaDevicesWriteStore) UpdatePetaDeviceLocation(ctx context.Context,
	id string, latitude, longitude float64, now time.Time) (string, error) {
	label := "Geser titik perangkat"
	local, err := s.isLocalDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if local {
		return s.updateLocalDevice(ctx, id, label,
			[]string{"latitude = $1", "longitude = $2"},
			[]any{latitude, longitude}, now)
	}
	if err := s.assertCentralDevice(ctx, id); err != nil {
		return "", err
	}
	return s.saveDeviceOverride(ctx, id, label,
		[]string{"latitude", "longitude"},
		[]any{latitude, longitude}, now)
}

func (s *PetaDevicesWriteStore) UpdatePetaDeviceParent(ctx context.Context,
	id string, parentID *string, now time.Time) (string, error) {
	data, err := s.read.mapData(ctx)
	if err != nil {
		return "", err
	}
	devices := mergedList(data, "devices")
	device := findMerged(devices, id)
	if device == nil {
		return "", errPetaDeviceNotFound
	}
	if parentID != nil && *parentID != "" &&
		findMerged(devices, *parentID) == nil {
		return "", errPetaDeviceNotFound
	}
	if createsCycle(devices, id, parentID) {
		return "", petaConflictStatus(409,
			"Induk tidak sah: perangkat tidak boleh menjadi induk dirinya sendiri atau keturunannya.")
	}
	cur := mergedParent(device)
	moved := (cur == nil) != (parentID == nil) ||
		(cur != nil && parentID != nil && *cur != *parentID)
	label := "Pindah induk perangkat"
	var arg any
	if parentID != nil {
		arg = *parentID
	}
	localSets := []string{"parent_device_id = $1"}
	localArgs := []any{arg}
	overrideCols := []string{"parent_device_id", "parent_cleared"}
	overrideArgs := []any{arg, parentID == nil}
	if moved {
		localSets = append(localSets, "odc_port = NULL")
		overrideCols = append(overrideCols, "odc_port")
		overrideArgs = append(overrideArgs, nil)
	}
	return s.writeDevice(ctx, id, label, localSets, localArgs,
		overrideCols, overrideArgs, now)
}

// SetPetaDevicePort = setParentPort("device",…).
func (s *PetaDevicesWriteStore) SetPetaDevicePort(ctx context.Context,
	id string, port *int, odcID *string, now time.Time) (string, error) {
	data, err := s.read.mapData(ctx)
	if err != nil {
		return "", err
	}
	devices := mergedList(data, "devices")
	var child *Obj
	for _, d := range devices {
		if objStr(d, "id") == id && objStr(d, "type") == "odp" {
			child = d
			break
		}
	}
	if child == nil {
		return "", errPetaDeviceNotFound
	}
	seatInOdc := port != nil && odcID != nil
	var parentID *string
	if seatInOdc {
		parentID = odcID
	} else {
		parentID = mergedParent(child)
	}
	var parent *Obj
	if parentID != nil {
		for _, d := range devices {
			if objStr(d, "id") == *parentID &&
				objStr(d, "type") == "odc" {
				parent = d
				break
			}
		}
	}
	if port != nil {
		if parent == nil {
			return "", petaConflict(
				"Jadikan ODC sebagai induk ODP ini dulu sebelum memilih port ODC.")
		}
		if seatInOdc && createsCycle(devices, id, parentID) {
			return "", petaConflictStatus(409, fmt.Sprintf(
				"%s tidak bisa dipasang di %s: ODC itu berada di bawah ODP ini.",
				objStr(child, "name"), objStr(parent, "name")))
		}
		ports := devicePortCount(parent)
		if *port > ports {
			return "", petaConflict(fmt.Sprintf(
				"Port %d melebihi jumlah port %s (%d port).",
				*port, objStr(parent, "name"), ports))
		}
		for _, sib := range devices {
			if objStr(sib, "id") == id {
				continue
			}
			p := mergedParent(sib)
			if p == nil || *p != objStr(parent, "id") {
				continue
			}
			if v, ok := mergedInt(sib, "odcPort"); ok && v == *port {
				return "", petaConflictStatus(409, fmt.Sprintf(
					"Port %d sudah dipakai %s. Lepas dulu port itu.",
					*port, objStr(sib, "name")))
			}
		}
	}
	label := "Lepas port " + objStr(child, "name")
	if port != nil {
		label = fmt.Sprintf("Pasang %s di port %d %s",
			objStr(child, "name"), *port, objStr(parent, "name"))
	}
	var arg any
	if port != nil {
		arg = *port
	}
	localSets := []string{"odc_port = $1"}
	localArgs := []any{arg}
	overrideCols := []string{"odc_port"}
	overrideArgs := []any{arg}
	if seatInOdc {
		localSets = append(localSets,
			fmt.Sprintf("parent_device_id = $%d", len(localArgs)+1))
		localArgs = append(localArgs, objStr(parent, "id"))
		overrideCols = append(overrideCols, "parent_device_id",
			"parent_cleared")
		overrideArgs = append(overrideArgs, objStr(parent, "id"), false)
	}
	return s.writeDevice(ctx, id, label, localSets, localArgs,
		overrideCols, overrideArgs, now)
}

// devicePortCount = portCount loss-budget: splitterRatio ??
// capacity ?? 0.
func devicePortCount(d *Obj) int {
	if n, ok := mergedInt(d, "splitterRatio"); ok {
		return n
	}
	n, _ := mergedInt(d, "capacity")
	return n
}

// --- DELETE ---

func (s *PetaDevicesWriteStore) DeletePetaDevice(ctx context.Context,
	id string, now time.Time) (string, error) {
	local, err := s.isLocalDevice(ctx, id)
	if err != nil {
		return "", err
	}
	if !local {
		if err := s.assertCentralDevice(ctx, id); err != nil {
			return "", err
		}
		return s.saveDeviceOverride(ctx, id, "Hapus perangkat",
			[]string{"hidden"}, []any{true}, now)
	}
	var found string
	err = s.pool.QueryRow(ctx, `
		SELECT id::text FROM cable_routes
		WHERE from_device_id = $1 OR to_device_id = $1 LIMIT 1`,
		id).Scan(&found)
	if err == nil {
		return "", petaConflictStatus(409,
			"Perangkat menjadi asal/tujuan identitas jalur kabel. Hapus atau ubah jalurnya dulu.")
	} else if !isNoRows(err) {
		return "", err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT id::text FROM cable_segments
		WHERE from_device_id = $1 LIMIT 1`, id).Scan(&found)
	if err == nil {
		return "", petaConflictStatus(409,
			"Perangkat masih menjadi asal segmen berikutnya (ODP/pelanggan di belakangnya). Hapus dari ujung rantai terakhir dulu.")
	} else if !isNoRows(err) {
		return "", err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var deviceName *string
	err = tx.QueryRow(ctx,
		`SELECT name FROM map_devices WHERE id = $1::uuid`, id).
		Scan(&deviceName)
	if err != nil && !isNoRows(err) {
		return "", err
	}
	type incomingSeg struct{ id, routeID string }
	var incoming []incomingSeg
	rows, err := tx.Query(ctx, `
		SELECT id::text, route_id::text FROM cable_segments
		WHERE to_device_id = $1`, id)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var seg incomingSeg
		if err := rows.Scan(&seg.id, &seg.routeID); err != nil {
			rows.Close()
			return "", err
		}
		incoming = append(incoming, seg)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	childIDs, err := queryIDs(ctx, tx,
		`SELECT id::text FROM map_devices WHERE parent_device_id = $1`, id)
	if err != nil {
		return "", err
	}
	servedIDs, err := queryIDs(ctx, tx,
		`SELECT id::text FROM map_customers WHERE odp_id = $1`, id)
	if err != nil {
		return "", err
	}
	routeIDs := make([]string, len(incoming))
	segIDs := make([]string, len(incoming))
	for i, seg := range incoming {
		routeIDs[i], segIDs[i] = seg.routeID, seg.id
	}
	var changes []undoChange
	for _, part := range []struct {
		kind string
		ids  []string
	}{
		{"route", routeIDs},
		{"segment", segIDs},
		{"device", append([]string{id}, childIDs...)},
		{"customer", servedIDs},
	} {
		snap, err := snapshotChanges(ctx, tx, part.kind, part.ids)
		if err != nil {
			return "", err
		}
		changes = append(changes, snap...)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM cable_segments WHERE to_device_id = $1`, id); err != nil {
		return "", err
	}
	seenRoute := map[string]bool{}
	for _, seg := range incoming {
		if seenRoute[seg.routeID] {
			continue
		}
		seenRoute[seg.routeID] = true
		if _, err := recomputeRouteTotal(ctx, tx, seg.routeID, now); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx,
		`UPDATE map_customers SET odp_id = NULL, updated_at = $2
		 WHERE odp_id = $1`,
		id, now); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE map_devices SET parent_device_id = NULL,
		 updated_at = $2 WHERE parent_device_id = $1`, id, now); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM map_devices WHERE id = $1::uuid`, id); err != nil {
		return "", err
	}
	name := "perangkat"
	if deviceName != nil {
		name = *deviceName
	}
	undoID, err := saveUndoChanges(ctx, tx, "Hapus "+name, changes, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

func queryIDs(ctx context.Context, tx pgx.Tx, query string,
	arg any) ([]string, error) {
	rows, err := tx.Query(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// recomputeRouteTotal persis adapter: jumlah length_m bulat 0,1.
func recomputeRouteTotal(ctx context.Context, tx pgx.Tx,
	routeID string, now time.Time) (float64, error) {
	rows, err := tx.Query(ctx,
		`SELECT length_m FROM cable_segments WHERE route_id = $1::uuid`,
		routeID)
	if err != nil {
		return 0, err
	}
	sum := 0.0
	for rows.Next() {
		var length float64
		if err := rows.Scan(&length); err != nil {
			rows.Close()
			return 0, err
		}
		sum += length
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	total := JSRound(sum*10) / 10
	if _, err := tx.Exec(ctx, `
		UPDATE cable_routes SET total_length_m = $1, updated_at = $2
		WHERE id = $3::uuid`, total, now, routeID); err != nil {
		return 0, err
	}
	return total, nil
}

// --- POST create ---

type CreatePetaDeviceInput struct {
	Name           string
	Type           string
	Latitude       float64
	Longitude      float64
	Capacity       float64
	ParentDeviceID *string
	CentralOltID   *string
	RouteID        *string
	FromDeviceID   *string
	Geometry       [][]float64 // nil = absen
}

type segmentPreview struct {
	geometry     [][]float64
	snapped      bool
	snapProvider string
	samples      []segSample
	lengthM      float64
}

// snapGeometry persis road-snap.service + adapter.snapGeometry:
// gagal apa pun = geometri asli manual, tidak pernah error.
func (s *PetaDevicesWriteStore) snapGeometry(ctx context.Context,
	points [][]float64) ([][]float64, bool, string) {
	coords := make([]string, len(points))
	radiuses := make([]string, len(points))
	for i, p := range points {
		coords[i] = strconv.FormatFloat(p[1], 'f', 6, 64) + "," +
			strconv.FormatFloat(p[0], 'f', 6, 64)
		radiuses[i] = "30"
	}
	url := s.osrmBase + "/route/v1/foot/" + strings.Join(coords, ";") +
		"?overview=full&geometries=geojson&radiuses=" +
		strings.Join(radiuses, ";")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return points, false, "manual"
	}
	res, err := s.client.Do(req)
	if err != nil {
		return points, false, "manual"
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil || res.StatusCode < 200 || res.StatusCode >= 300 {
		return points, false, "manual"
	}
	var parsed struct {
		Code   string `json:"code"`
		Routes []struct {
			Geometry struct {
				Coordinates [][]float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"routes"`
	}
	if json.Unmarshal(body, &parsed) != nil || parsed.Code != "Ok" ||
		len(parsed.Routes) == 0 ||
		len(parsed.Routes[0].Geometry.Coordinates) < 2 {
		return points, false, "manual"
	}
	line := parsed.Routes[0].Geometry.Coordinates
	geometry := make([][]float64, len(line))
	for i, c := range line {
		if len(c) < 2 {
			return points, false, "manual"
		}
		geometry[i] = []float64{c[1], c[0]}
	}
	return geometry, true, "osrm-foot"
}

func (s *PetaDevicesWriteStore) previewSegment(ctx context.Context,
	points [][]float64) segmentPreview {
	geometry, snapped, provider := s.snapGeometry(ctx, points)
	anyPoints := make([]any, len(geometry))
	for i, p := range geometry {
		anyPoints[i] = []any{p[0], p[1]}
	}
	samples, total := generateSegmentSamples(anyPoints, 50)
	return segmentPreview{geometry, snapped, provider, samples, total}
}

// CreatePetaDevice = adapter.createDevice. Balik Obj
// {device,segment,undoId} urutan kunci legacy.
func (s *PetaDevicesWriteStore) CreatePetaDevice(ctx context.Context,
	in CreatePetaDeviceInput, now time.Time) (*Obj, error) {
	if in.Latitude < -90 || in.Latitude > 90 ||
		in.Longitude < -180 || in.Longitude > 180 {
		return nil, errors.New("Koordinat perangkat tidak valid.")
	}
	if in.Type != "server" && (in.RouteID == nil || *in.RouteID == "") {
		return nil, petaConflict(
			"Pilih identitas jalur kabel lebih dulu. ODC/ODP/tiang harus tercatat pada rantai sebuah jalur.")
	}
	if in.CentralOltID != nil && *in.CentralOltID != "" {
		olts, err := s.read.centralOlts(ctx)
		if err != nil {
			return nil, err
		}
		found := false
		for _, o := range olts {
			if o.id == *in.CentralOltID {
				found = true
				break
			}
		}
		if !found {
			return nil, &PetaError{404, "NOT_FOUND",
				"OLT operasional tidak ditemukan di NOC."}
		}
	}

	var chainEnd *Obj
	if in.RouteID != nil && *in.RouteID != "" {
		if !petaUUIDRe.MatchString(*in.RouteID) {
			return nil, errPetaRouteNotFound
		}
		var routeFrom string
		err := s.pool.QueryRow(ctx, `
			SELECT from_device_id FROM cable_routes
			WHERE id = $1::uuid LIMIT 1`, *in.RouteID).Scan(&routeFrom)
		if err != nil {
			if isNoRows(err) {
				return nil, errPetaRouteNotFound
			}
			return nil, err
		}
		type segLink struct {
			seq int
			to  *string
		}
		var segs []segLink
		rows, err := s.pool.Query(ctx, `
			SELECT sequence, to_device_id FROM cable_segments
			WHERE route_id = $1::uuid`, *in.RouteID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var seg segLink
			if err := rows.Scan(&seg.seq, &seg.to); err != nil {
				rows.Close()
				return nil, err
			}
			segs = append(segs, seg)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		endID := routeFrom
		if in.FromDeviceID != nil && *in.FromDeviceID != "" {
			endID = *in.FromDeviceID
		} else {
			sort.SliceStable(segs, func(i, j int) bool {
				return segs[i].seq > segs[j].seq
			})
			for _, seg := range segs {
				if seg.to != nil && *seg.to != "" {
					endID = *seg.to
					break
				}
			}
		}
		data, err := s.read.mapData(ctx)
		if err != nil {
			return nil, err
		}
		chainEnd = findMerged(mergedList(data, "devices"), endID)
		if chainEnd == nil {
			return nil, errPetaDeviceNotFound
		}
	}

	var prepared *segmentPreview
	if in.RouteID != nil && *in.RouteID != "" && chainEnd != nil {
		// prepareSegment legacy: getMapData lagi, asal wajib ada.
		data, err := s.read.mapData(ctx)
		if err != nil {
			return nil, err
		}
		fromDev := findMerged(mergedList(data, "devices"),
			objStr(chainEnd, "id"))
		if fromDev == nil {
			return nil, errPetaDeviceNotFound
		}
		chainEnd = fromDev
		geometry := in.Geometry
		if geometry == nil {
			geometry = [][]float64{
				{mergedFloat(chainEnd, "latitude"),
					mergedFloat(chainEnd, "longitude")},
				{in.Latitude, in.Longitude},
			}
		}
		if len(geometry) < 2 {
			return nil, petaConflict(
				"Geometri jalur memerlukan minimal 2 titik koordinat.")
		}
		preview := s.previewSegment(ctx, geometry)
		prepared = &preview
	}

	// Capacity pecahan/di luar int4 gagal DB legacy -> 500 generik.
	if in.Capacity != math.Trunc(in.Capacity) ||
		in.Capacity > math.MaxInt32 || in.Capacity < math.MinInt32 {
		return nil, errors.New("capacity bukan integer")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var parentArg any
	if chainEnd != nil {
		parentArg = objStr(chainEnd, "id")
	} else if in.ParentDeviceID != nil && *in.ParentDeviceID != "" {
		parentArg = *in.ParentDeviceID
	}
	var centralArg any
	if in.CentralOltID != nil {
		centralArg = *in.CentralOltID
	}
	var createdID, createdName, createdType, createdStatus string
	var createdLat, createdLng float64
	var createdCapacity int
	var createdParent *string
	err = tx.QueryRow(ctx, `
		INSERT INTO map_devices
			(name, type, latitude, longitude, capacity,
			 parent_device_id, central_olt_id, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'normal')
		RETURNING id::text, name, type, latitude, longitude,
			capacity, status, parent_device_id`,
		in.Name, in.Type, in.Latitude, in.Longitude, int(in.Capacity),
		parentArg, centralArg).Scan(&createdID, &createdName,
		&createdType, &createdLat, &createdLng, &createdCapacity,
		&createdStatus, &createdParent)
	if err != nil {
		return nil, err
	}
	device := NewObj()
	device.Set("id", createdID)
	device.Set("name", createdName)
	device.Set("type", createdType)
	device.Set("latitude", createdLat)
	device.Set("longitude", createdLng)
	device.Set("capacity", createdCapacity)
	status := createdStatus
	if status == "" {
		status = "normal"
	}
	device.Set("status", status)
	device.Set("parentDeviceId", strPtrOrNil(createdParent))

	changes := []undoChange{{"device", createdID, nil}}
	var segment *Obj
	if prepared != nil && in.RouteID != nil && chainEnd != nil {
		seg, segChanges, _, err := s.insertSegment(ctx, tx,
			*in.RouteID, objStr(chainEnd, "id"), &createdID, nil,
			*prepared, objStr(chainEnd, "type"), now)
		if err != nil {
			return nil, err
		}
		segment = seg
		changes = append(changes, segChanges...)
	}
	undoID, err := saveUndoChanges(ctx, tx, "Tambah "+createdName,
		changes, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	out := NewObj()
	out.Set("device", device)
	if segment == nil {
		out.Set("segment", nil)
	} else {
		out.Set("segment", segment)
	}
	out.Set("undoId", undoID)
	return out, nil
}

// insertSegment persis adapter.insertSegment. Batch 12 memakai
// ulang untuk POST segments (to/customer opsional); jalur
// createDevice Batch 11 to selalu ada, customer nil.
func (s *PetaDevicesWriteStore) insertSegment(ctx context.Context,
	tx pgx.Tx, routeID, fromDeviceID string,
	toDeviceID, customerID *string,
	preview segmentPreview, fromType string,
	now time.Time) (*Obj, []undoChange, float64, error) {
	// toDeviceId/customerId || null persis adapter.
	if toDeviceID != nil && *toDeviceID == "" {
		toDeviceID = nil
	}
	if customerID != nil && *customerID == "" {
		customerID = nil
	}
	var routeFound string
	err := tx.QueryRow(ctx, `
		SELECT id::text FROM cable_routes
		WHERE id = $1::uuid FOR UPDATE LIMIT 1`, routeID).Scan(&routeFound)
	if err != nil {
		if isNoRows(err) {
			return nil, nil, 0, errPetaRouteNotFound
		}
		return nil, nil, 0, err
	}
	changes, err := snapshotChanges(ctx, tx, "route", []string{routeID})
	if err != nil {
		return nil, nil, 0, err
	}
	var maxSeq *int
	if err := tx.QueryRow(ctx, `
		SELECT max(sequence) FROM cable_segments
		WHERE route_id = $1::uuid`, routeID).Scan(&maxSeq); err != nil {
		return nil, nil, 0, err
	}
	seq := 1
	if maxSeq != nil {
		seq = *maxSeq + 1
	}
	if fromType == "server" && maxSeq != nil && *maxSeq > 0 {
		return nil, nil, 0, petaConflictStatus(409,
			"OLT/Server hanya sah sebagai asal segmen pertama. Tarik segmen baru dari ujung rantai terakhir (mis. ODP terakhir), atau buat jalur baru dengan kode berbeda.")
	}
	geomRaw, _ := json.Marshal(preview.geometry)
	var snappedAt any
	if preview.snapped {
		snappedAt = now
	}
	var segID string
	var segGeom []byte
	var segLength float64
	var segSnapped bool
	var segProvider string
	var segTolerance, segSeq int
	var segSnappedAt *time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO cable_segments
			(route_id, from_device_id, to_device_id, customer_id,
			 sequence, geometry, length_m, snapped, snap_provider,
			 snap_tolerance_m, snapped_at)
		VALUES ($1::uuid, $2, $3, $10, $4, $5::jsonb, $6, $7, $8,
			30, $9)
		RETURNING id::text, sequence, geometry, length_m, snapped,
			snap_provider, snap_tolerance_m, snapped_at`,
		routeID, fromDeviceID, strArgOrNil(toDeviceID), seq,
		string(geomRaw), preview.lengthM, preview.snapped,
		preview.snapProvider, snappedAt,
		strArgOrNil(customerID)).Scan(&segID, &segSeq, &segGeom, &segLength,
		&segSnapped, &segProvider, &segTolerance, &segSnappedAt)
	if err != nil {
		return nil, nil, 0, err
	}
	changes = append(changes, undoChange{"segment", segID, nil})

	sampleObjs := []*Obj{}
	for _, sm := range preview.samples {
		var sampleID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO cable_segment_samples
				(segment_id, sequence, latitude, longitude, cumulative_m)
			VALUES ($1::uuid, $2, $3, $4, $5) RETURNING id::text`,
			segID, sm.seq, sm.lat, sm.lng, sm.cum).Scan(&sampleID); err != nil {
			return nil, nil, 0, err
		}
		o := NewObj()
		o.Set("id", sampleID)
		o.Set("segmentId", segID)
		o.Set("sequence", sm.seq)
		o.Set("latitude", sm.lat)
		o.Set("longitude", sm.lng)
		o.Set("cumulativeM", sm.cum)
		sampleObjs = append(sampleObjs, o)
	}
	sort.SliceStable(sampleObjs, func(i, j int) bool {
		a, _ := mergedInt(sampleObjs[i], "sequence")
		b, _ := mergedInt(sampleObjs[j], "sequence")
		return a < b
	})
	total, err := recomputeRouteTotal(ctx, tx, routeID, now)
	if err != nil {
		return nil, nil, 0, err
	}
	var geometry any
	if segGeom != nil {
		v, perr := ParseJSJSON(segGeom)
		if perr != nil {
			return nil, nil, 0, perr
		}
		geometry = v
	}
	if !JSTruthy(geometry) {
		geometry = []any{}
	}
	segment := NewObj()
	segment.Set("id", segID)
	segment.Set("routeId", routeID)
	segment.Set("fromDeviceId", fromDeviceID)
	segment.Set("toDeviceId", strPtrOrNil(toDeviceID))
	segment.Set("customerId", strPtrOrNil(customerID))
	segment.Set("sequence", segSeq)
	segment.Set("geometry", geometry)
	segment.Set("lengthM", segLength)
	segment.Set("snapped", segSnapped)
	segment.Set("snapProvider", segProvider)
	segment.Set("snapToleranceM", segTolerance)
	if segSnapped && segSnappedAt != nil {
		segment.Set("snappedAt", fase1.FormatISOms(*segSnappedAt))
	} else {
		segment.Set("snappedAt", nil)
	}
	segment.Set("samples", sampleObjs)
	return segment, changes, total, nil
}
