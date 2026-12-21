package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 12 map cables + routes mutasi 6 Jalur A, flag Next
// GO_MAP_CABLES_ROUTES_WRITE literal "1" bawaan mati, independen
// flag baca Batch 8 dan flag peta Batch 12. Guard sesi-saja 6/6
// persis legacy (Q1 blocker flag: role user/kosong + api-key
// read-write bisa mutasi kabel/route/hierarki), nol audit, nol
// undo, tanpa transaksi persis legacy. Koersi JS longgar create
// kabel ditiru handler; di sini sisa semantik service: haversine
// polyline mentah, no-op 0 baris sukses warna/hapus, waypoints
// fail-open, connect self=error polos (500) vs loop=422, FK
// tak-ada=error DB (500 generik handler, legacy bocor pesan).

type MapCablesRoutesWriteStore struct {
	pool *pgxpool.Pool
}

func NewMapCablesRoutesWriteStore(pool *pgxpool.Pool) *MapCablesRoutesWriteStore {
	return &MapCablesRoutesWriteStore{pool: pool}
}

func (s *MapCablesRoutesWriteStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// newAppUUID = crypto.randomUUID legacy (v4).
func newAppUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// mapPolylineTotalMeters = calculatePolylineTotalMeters atas nilai
// JS mentah: destrukturisasi titik (array/string iterable, lain
// TypeError), aritmetika koersi Number(), Math.round sekali.
// NaN/Inf hasil = error (legacy error kolom numeric 500).
func mapPolylineTotalMeters(points []any) (float64, error) {
	if len(points) < 2 {
		return 0, nil
	}
	pair := func(v any) (float64, float64, error) {
		var latRaw, lngRaw any
		latPresent, lngPresent := false, false
		switch t := v.(type) {
		case []any:
			if len(t) > 0 {
				latRaw, latPresent = t[0], true
			}
			if len(t) > 1 {
				lngRaw, lngPresent = t[1], true
			}
		case string:
			// Destrukturisasi string = iterasi code point.
			runes := []rune(t)
			if len(runes) > 0 {
				latRaw, latPresent = string(runes[0]), true
			}
			if len(runes) > 1 {
				lngRaw, lngPresent = string(runes[1]), true
			}
		default:
			return 0, 0, errors.New("titik polyline bukan iterable")
		}
		num := func(raw any, present bool) float64 {
			if !present {
				return math.NaN() // undefined dalam aritmetika
			}
			return JSNumberOf(raw)
		}
		return num(latRaw, latPresent), num(lngRaw, lngPresent), nil
	}
	const R = 6371e3
	total := 0.0
	for i := 0; i < len(points)-1; i++ {
		lat1, lon1, err := pair(points[i])
		if err != nil {
			return 0, err
		}
		lat2, lon2, err := pair(points[i+1])
		if err != nil {
			return 0, err
		}
		dLat := (lat2 - lat1) * math.Pi / 180
		dLon := (lon2 - lon1) * math.Pi / 180
		a := math.Sin(dLat/2)*math.Sin(dLat/2) +
			math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*
				math.Sin(dLon/2)*math.Sin(dLon/2)
		c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
		total += R * c
	}
	rounded := JSRound(total)
	if math.IsInf(rounded, 0) {
		return 0, errors.New("panjang polyline bukan angka")
	}
	// NaN (elemen string/kurang titik) diteruskan: driver pg
	// legacy menyimpan length_meters NULL, respons 200 —
	// gerbang korpus Batch 12.
	return rounded, nil
}

type CreateMapCableInput struct {
	Name         string
	SourceID     string
	TargetID     *string
	CableType    string
	CoreCapacity float64
	Color        string
	Polyline     []any
}

// CreateMapCable = cable-map.service createCable: satu INSERT
// RETURNING baris utuh, tanpa FK/cek eksistensi, duplikat bebas.
func (s *MapCablesRoutesWriteStore) CreateMapCable(
	ctx context.Context, in CreateMapCableInput) (*Obj, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	length, err := mapPolylineTotalMeters(in.Polyline)
	if err != nil {
		return nil, err
	}
	// numeric(8,2) + integer int4: lewat = error DB legacy 500.
	if !math.IsNaN(length) &&
		(length > 999999.99 || length < -999999.99) {
		return nil, errors.New("length_meters di luar numeric(8,2)")
	}
	if in.CoreCapacity != math.Trunc(in.CoreCapacity) ||
		in.CoreCapacity > math.MaxInt32 ||
		in.CoreCapacity < math.MinInt32 {
		return nil, errors.New("core_capacity bukan integer")
	}
	polyRaw, err := json.Marshal(in.Polyline)
	if err != nil {
		return nil, err
	}
	var targetArg any
	if in.TargetID != nil {
		targetArg = *in.TargetID
	}
	var lengthArg any = length
	if math.IsNaN(length) {
		lengthArg = nil
	}
	var id, name, sourceID, targetType, cableType, color, status string
	var targetID *string
	var coreCapacity int
	var lengthMeters *float64
	var polylineRaw, detailsRaw []byte
	var created, updated time.Time
	err = s.pool.QueryRow(ctx, `
		INSERT INTO network_cables
			(id, name, source_id, target_id, target_type,
			 cable_type, core_capacity, color, length_meters,
			 polyline, status)
		VALUES ($1, $2, $3, $4, 'infrastructure', $5, $6, $7,
			$8, $9::jsonb, 'active')
		RETURNING id, name, source_id, target_id, target_type,
			cable_type, core_capacity, color,
			length_meters::float8, polyline, status, details,
			created_at, updated_at`,
		newAppUUID(), in.Name, in.SourceID, targetArg,
		in.CableType, int(in.CoreCapacity), in.Color, lengthArg,
		string(polyRaw)).Scan(&id, &name, &sourceID, &targetID,
		&targetType, &cableType, &coreCapacity, &color,
		&lengthMeters, &polylineRaw, &status, &detailsRaw,
		&created, &updated)
	if err != nil {
		return nil, err
	}
	var polyline, details any
	if polylineRaw != nil {
		if polyline, err = ParseJSJSON(polylineRaw); err != nil {
			return nil, err
		}
	}
	if detailsRaw != nil {
		if details, err = ParseJSJSON(detailsRaw); err != nil {
			return nil, err
		}
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("sourceId", sourceID)
	o.Set("targetId", strPtrOrNil(targetID))
	o.Set("targetType", targetType)
	o.Set("cableType", cableType)
	o.Set("coreCapacity", coreCapacity)
	o.Set("color", color)
	o.Set("lengthMeters", floatPtrOrNil(lengthMeters))
	o.Set("polyline", polyline)
	o.Set("status", status)
	o.Set("details", details)
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

// UpdateMapCableColor = updateCableColor: 0 baris tetap sukses
// (id sintetis no-op persis legacy).
func (s *MapCablesRoutesWriteStore) UpdateMapCableColor(
	ctx context.Context, id, color string, now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if id == "" {
		return errors.New("ID kabel tidak valid.")
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE network_cables SET color = $1, updated_at = $2
		WHERE id = $3`, color, now, id)
	return err
}

// DeleteMapCable = deleteCable: 0 baris tetap sukses.
func (s *MapCablesRoutesWriteStore) DeleteMapCable(
	ctx context.Context, id string) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if id == "" {
		return errors.New("ID kabel tidak valid.")
	}
	_, err := s.pool.Exec(ctx,
		`DELETE FROM network_cables WHERE id = $1`, id)
	return err
}

// SaveMapCableWaypoints = saveCableWaypoints: total haversine
// waypoints saja; simpan hanya targetId truthy + bukan
// cable-drop-, menempel details infra target (spread persis
// JS), error DB ditelan (fail-open persis legacy) dan
// dikembalikan terpisah hanya untuk log kelas handler.
func (s *MapCablesRoutesWriteStore) SaveMapCableWaypoints(
	ctx context.Context, cableID string, targetID *string,
	waypoints [][]float64, now time.Time) (float64, error) {
	points := make([]any, len(waypoints))
	for i, p := range waypoints {
		points[i] = []any{p[0], p[1]}
	}
	total, err := mapPolylineTotalMeters(points)
	if err != nil {
		// Waypoints ter-zod tuple angka: tak terjangkau.
		return 0, err
	}
	if targetID == nil || *targetID == "" ||
		strings.HasPrefix(cableID, "cable-drop-") {
		return total, nil
	}
	if err := s.checkPool(); err != nil {
		return total, err
	}
	var detailsRaw []byte
	err = s.pool.QueryRow(ctx, `
		SELECT details FROM network_infrastructure
		WHERE id = $1 LIMIT 1`, *targetID).Scan(&detailsRaw)
	if err != nil {
		if isNoRows(err) {
			return total, nil
		}
		return total, err
	}
	merged := NewObj()
	if detailsRaw != nil {
		current, perr := ParseJSJSON(detailsRaw)
		if perr != nil {
			return total, perr
		}
		// {...currentDetails} JS: objek apa adanya, array/string
		// jadi kunci indeks, null/angka/bool jadi {}.
		switch t := current.(type) {
		case *Obj:
			merged = t.Clone()
		case []any:
			for i, v := range t {
				merged.Set(fmt.Sprint(i), v)
			}
		case string:
			i := 0
			for _, r := range t {
				merged.Set(fmt.Sprint(i), string(r))
				i++
			}
		}
	}
	wpAny := make([]any, len(waypoints))
	for i, p := range waypoints {
		wpAny[i] = []any{p[0], p[1]}
	}
	merged.Set("cableWaypoints", wpAny)
	raw, merr := json.Marshal(merged)
	if merr != nil {
		return total, merr
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE network_infrastructure
		SET details = $1::jsonb, updated_at = $2
		WHERE id = $3`, string(raw), now, *targetID); err != nil {
		return total, err
	}
	return total, nil
}

type CreateMapRouteInput struct {
	Name        string
	OltID       *string
	OdcID       *string
	PonPort     *string
	Description *string
}

// CreateMapRoute = route.service createRoute: satu INSERT
// RETURNING baris utuh, tanpa FK/cek eksistensi.
func (s *MapCablesRoutesWriteStore) CreateMapRoute(
	ctx context.Context, in CreateMapRouteInput) (*Obj, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	arg := func(v *string) any {
		if v == nil {
			return nil
		}
		return *v
	}
	var id, name, status string
	var oltID, odcID, ponPort, description *string
	var created, updated time.Time
	err := s.pool.QueryRow(ctx, `
		INSERT INTO network_routes
			(id, name, olt_id, odc_id, pon_port, description)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, olt_id, odc_id, pon_port, status,
			description, created_at, updated_at`,
		newAppUUID(), in.Name, arg(in.OltID), arg(in.OdcID),
		arg(in.PonPort), arg(in.Description)).Scan(&id, &name,
		&oltID, &odcID, &ponPort, &status, &description,
		&created, &updated)
	if err != nil {
		return nil, err
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("oltId", strPtrOrNil(oltID))
	o.Set("odcId", strPtrOrNil(odcID))
	o.Set("ponPort", strPtrOrNil(ponPort))
	o.Set("status", status)
	o.Set("description", strPtrOrNil(description))
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

// ErrMapConnectLoop = loop hierarki; handler memetakan 422
// persis pemetaan substring "loop" legacy. Self/FK error polos
// 500 generik (status persis, pesan bocor legacy tidak ditiru).
var ErrMapConnectLoop = errors.New(
	"Koneksi membentuk loop — tidak diizinkan.")

// ConnectMapOdp = route.service connectOdp berurutan tanpa
// transaksi: self -> CTE leluhur tanpa filter tipe/status ->
// insert relasi (duplikat menumpuk, parent lama utuh) -> update
// route_id child (tanpa FK). Insert commit walau update gagal.
func (s *MapCablesRoutesWriteStore) ConnectMapOdp(
	ctx context.Context, childID, parentID, routeID string,
	now time.Time) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	if childID == parentID {
		return errors.New(
			"Perangkat tidak dapat terhubung ke dirinya sendiri.")
	}
	var found int
	err := s.pool.QueryRow(ctx, `
		WITH RECURSIVE ancestors(node_id) AS (
			SELECT parent_id
			FROM network_device_relations
			WHERE child_id = $1 AND parent_id IS NOT NULL
			UNION ALL
			SELECT ndr.parent_id
			FROM network_device_relations ndr
			INNER JOIN ancestors a ON ndr.child_id = a.node_id
			WHERE ndr.parent_id IS NOT NULL
		)
		SELECT 1 FROM ancestors WHERE node_id = $2 LIMIT 1`,
		parentID, childID).Scan(&found)
	if err != nil && !isNoRows(err) {
		return err
	}
	if err == nil {
		return ErrMapConnectLoop
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO network_device_relations
			(id, parent_id, child_id, relation_type, status)
		VALUES ($1, $2, $3, 'hierarchy', 'active')`,
		newAppUUID(), parentID, childID); err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE network_infrastructure
		SET route_id = $1, updated_at = $2
		WHERE id = $3`, routeID, now, childID)
	return err
}
