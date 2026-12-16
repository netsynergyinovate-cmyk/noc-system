package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 5 infrastructure 14 endpoint Jalur A. Keputusan rencana:
// Q1 izin longgar sesi-saja apa adanya (handler), Q2 wildcard ilike
// di-escape (cocok persis case-insensitive, bukan pola massal),
// Q3 error DB jujur (error naik ke handler -> 500 generik) tetapi
// no-op 0 baris tetap sukses gema + audit legacy persis (create/
// move/delete 1 percobaan, move router-/olt- 0, gagal audit
// ditelan, auto-connect best-effort ditelan). Bug lain ditiru:
// prefix router-/olt- dua makna, virtual root/ODC + tempel dobel
// hierarchy, pole diabaikan, model karangan, kapasitas default.

type InfraPoint struct {
	ID        string
	Name      string
	Type      string
	Host      *string // nil = kunci absen
	Status    string
	Latitude  float64
	Longitude float64
	Details   json.RawMessage // nil = kunci absen
}

type InfraListQuery struct {
	Type      string
	Status    string
	Search    string
	Q         string
	Limit     int
	Offset    int
	ForceMock bool
}

type InfraSummary struct {
	Total         int
	TotalRouters  int
	TotalOlts     int
	TotalOdps     int
	TotalOdcs     int
	TotalPoles    int
	ActiveCount   int
	InactiveCount int
	FilteredCount int
	Limit         int
	Offset        int
}

type InfraListResult struct {
	Items   []InfraPoint
	Summary InfraSummary
	Mock    bool
}

type CreateInfraInput struct {
	Name      string
	Type      string
	Host      *string // hadir (sudah trim, boleh kosong)
	Latitude  float64
	Longitude float64
	RouteID   *string
	Details   json.RawMessage // nil = tidak dikirim
}

type MoveInfraInput struct {
	Latitude  float64
	Longitude float64
	Address   *string
}

type MoveInfraResult struct {
	ID        string
	Latitude  float64
	Longitude float64
	UpdatedAt time.Time
}

type DeleteInfraResult struct {
	ID        string
	Name      *string
	Type      *string
	DeletedAt time.Time
}

type InfraNode struct {
	ID        string
	Name      string
	Type      string
	Status    string
	Latitude  float64
	Longitude float64
}

type InfraCable struct {
	ID              string
	Name            string
	CableType       string
	CoreCapacity    int
	Color           string
	LengthMeters    *float64
	Polyline        json.RawMessage
	Status          string
	Direction       string
	ConnectedNodeID string
}

type InfraCustomer struct {
	ID            string
	Name          string
	PPPoEUsername string
	IsOnline      bool
	OpticalPower  *float64
	BillingStatus string
	Address       *string
	Latitude      *float64
	Longitude     *float64
}

type InfraHardware struct {
	LinkedDeviceID string
	Brand          *string // olt saja
	Status         string
	Model          json.RawMessage // router saja
	LastSeenAt     *time.Time
}

type InfraDetail struct {
	Device struct {
		ID                 string
		Name               string
		Type               string
		Host               *string
		Status             string
		Latitude           float64
		Longitude          float64
		ParentID           *string
		Capacity           *int
		UsedCapacity       int
		AvailableCapacity  *int
		UtilizationPercent *int
		Description        *string
		Address            *string
		Details            json.RawMessage
		CreatedAt          *time.Time
		UpdatedAt          *time.Time
	}
	Parent        *InfraNode
	Children      []InfraNode
	Cables        []InfraCable
	Customers     []InfraCustomer
	CustomerStats struct {
		Total           int
		Online          int
		Offline         int
		ActiveBilling   int
		IsolatedBilling int
	}
	Hardware *InfraHardware
	Mock     bool
}

type HierarchyCustomer struct {
	ID            string
	Name          string
	PPPoEUsername string
	IsOnline      bool
	OpticalPower  *float64
	BillingStatus string
	Latitude      *float64
	Longitude     *float64
	OdpName       string
}

type HierarchyOdp struct {
	ID           string
	Name         string
	Status       string
	Latitude     float64
	Longitude    float64
	Capacity     int
	UsedCapacity int
	ParentID     *string
	Customers    []HierarchyCustomer
}

type HierarchyOdc struct {
	ID           string
	Name         string
	Status       string
	Latitude     float64
	Longitude    float64
	Capacity     int
	UsedCapacity int
	ParentID     *string
	ParentAbsent bool // ODC virtual: kunci parentId absen
	Odps         []HierarchyOdp
}

type HierarchyRoot struct {
	ID         string
	Name       string
	Type       string
	Host       *string
	Status     string
	Latitude   float64
	Longitude  float64
	Odcs       []HierarchyOdc
	DirectOdps []HierarchyOdp
}

type HierarchyLink struct {
	ID           string
	SourceID     string
	SourceName   string
	SourceType   string
	TargetID     string
	TargetName   string
	TargetType   string
	SourceCoords [2]float64
	TargetCoords [2]float64
	Tier         int
	Color        string
	Status       string
}

type HierarchyData struct {
	Roots         []HierarchyRoot
	AllNodesCount int
	Links         []HierarchyLink
	Summary       struct {
		TotalRoots       int
		TotalOdcs        int
		TotalOdps        int
		TotalCustomers   int
		OnlineCustomers  int
		OfflineCustomers int
	}
	Mock bool
}

type InfrastructureStore struct {
	pool *pgxpool.Pool
	demo bool
	now  func() time.Time
}

// NewInfrastructureStore: demo = DashboardMode config Go == "demo"
// (Q6 rencana; compose produksi menyetel live di kedua sisi).
func NewInfrastructureStore(pool *pgxpool.Pool, demo bool) *InfrastructureStore {
	return &InfrastructureStore{pool: pool, demo: demo, now: time.Now}
}

func (s *InfrastructureStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// escapeLike Q2: pola nama cocok persis, %/_/\ bukan wildcard.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string { return likeEscaper.Replace(s) }

const infraNameMatch = `(id = $1 OR name ILIKE $2 ESCAPE '\')`

// auditLegacy: 1 percobaan insert, gagal ditelan persis legacy.
// Tanpa sanitasi tambahan: detail legacy apa adanya.
func (s *InfrastructureStore) auditLegacy(ctx context.Context, actorID, action, target string, detail map[string]any) {
	if actorID == "" || s.pool == nil {
		return
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return
	}
	_, _ = s.pool.Exec(ctx,
		`INSERT INTO audit_log (user_id, action, target, detail)
		 VALUES ($1, $2, $3, $4)`, actorID, action, target, raw)
}

// --- List ---

func (s *InfrastructureStore) ListInfrastructure(ctx context.Context, q InfraListQuery) (*InfraListResult, error) {
	var all []InfraPoint
	if q.ForceMock {
		all = infraMockPoints()
	} else {
		if err := s.checkPool(); err != nil {
			return nil, err
		}
		rows, err := s.pool.Query(ctx, `
			SELECT id, name, type, host, status,
			       latitude::float8, longitude::float8, details
			FROM network_infrastructure
			ORDER BY name ASC, id ASC`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		all = []InfraPoint{}
		for rows.Next() {
			var p InfraPoint
			var details []byte
			if err := rows.Scan(&p.ID, &p.Name, &p.Type, &p.Host, &p.Status,
				&p.Latitude, &p.Longitude, &details); err != nil {
				return nil, err
			}
			if details != nil {
				p.Details = json.RawMessage(details)
			}
			all = append(all, p)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	summary := InfraSummary{Total: len(all), Limit: q.Limit, Offset: q.Offset}
	for _, item := range all {
		switch item.Type {
		case "router":
			summary.TotalRouters++
		case "olt":
			summary.TotalOlts++
		case "odp":
			summary.TotalOdps++
		case "odc":
			summary.TotalOdcs++
		case "pole":
			summary.TotalPoles++
		}
		if item.Status == "active" {
			summary.ActiveCount++
		}
	}
	summary.InactiveCount = summary.Total - summary.ActiveCount

	filtered := all
	if q.Type != "" && q.Type != "all" {
		filtered = filterPoints(filtered, func(p InfraPoint) bool { return p.Type == q.Type })
	}
	if q.Status != "" && q.Status != "all" {
		filtered = filterPoints(filtered, func(p InfraPoint) bool { return p.Status == q.Status })
	}
	keyword := q.Search
	if keyword == "" {
		keyword = q.Q
	}
	keyword = strings.ToLower(fase1.JSTrim(keyword))
	if keyword != "" {
		filtered = filterPoints(filtered, func(p InfraPoint) bool {
			if strings.Contains(strings.ToLower(p.Name), keyword) {
				return true
			}
			if p.Host != nil && *p.Host != "" &&
				strings.Contains(strings.ToLower(*p.Host), keyword) {
				return true
			}
			if p.Details != nil {
				var buf bytes.Buffer
				if json.Compact(&buf, p.Details) == nil &&
					strings.Contains(strings.ToLower(buf.String()), keyword) {
					return true
				}
			}
			return false
		})
	}
	summary.FilteredCount = len(filtered)
	start := q.Offset
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + q.Limit
	if end > len(filtered) {
		end = len(filtered)
	}
	items := filtered[start:end]
	if items == nil {
		items = []InfraPoint{}
	}
	return &InfraListResult{Items: items, Summary: summary, Mock: q.ForceMock}, nil
}

func filterPoints(in []InfraPoint, keep func(InfraPoint) bool) []InfraPoint {
	out := []InfraPoint{}
	for _, p := range in {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

// --- Create ---

func infraGeneratedID(typ string, now time.Time) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	suffix := make([]byte, 4)
	for i, v := range b {
		suffix[i] = alphabet[int(v)%len(alphabet)]
	}
	return typ + "-" + strconv.FormatInt(now.UnixMilli(), 36) + "-" + string(suffix)
}

// mergeDetails meniru {...input.details, kunci: nilai}: urutan
// kunci input dipertahankan, kunci lama ditimpa di posisi lama.
func mergeDetails(details json.RawMessage, extra [][2]string) json.RawMessage {
	type kv struct {
		key string
		raw json.RawMessage
	}
	var pairs []kv
	seen := map[string]int{}
	if len(details) > 0 {
		dec := json.NewDecoder(bytes.NewReader(details))
		if _, err := dec.Token(); err == nil {
			for dec.More() {
				tok, err := dec.Token()
				if err != nil {
					break
				}
				key, _ := tok.(string)
				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					break
				}
				if idx, ok := seen[key]; ok {
					pairs[idx].raw = raw
				} else {
					seen[key] = len(pairs)
					pairs = append(pairs, kv{key, raw})
				}
			}
		}
	}
	for _, e := range extra {
		raw, _ := json.Marshal(e[1])
		if idx, ok := seen[e[0]]; ok {
			pairs[idx].raw = raw
		} else {
			seen[e[0]] = len(pairs)
			pairs = append(pairs, kv{e[0], raw})
		}
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, p := range pairs {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(p.key)
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(p.raw)
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

func (s *InfrastructureStore) CreateInfrastructure(ctx context.Context, actorID string, in CreateInfraInput) (*InfraPoint, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	now := s.now()
	id := infraGeneratedID(in.Type, now)
	detailsDB := mergeDetails(in.Details, [][2]string{
		{"placementSource", "NOC Infrastructure Map Tool"},
	})
	var host any
	if in.Host != nil && *in.Host != "" {
		host = *in.Host
	}
	var routeID any
	if in.RouteID != nil {
		routeID = *in.RouteID
	}
	// Q3: insert gagal = error jujur, bukan 200 palsu legacy.
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO network_infrastructure
		  (id, name, type, host, status, latitude, longitude, route_id, details)
		VALUES ($1, $2, $3, $4, 'active', $5, $6, $7, $8)`,
		id, in.Name, in.Type, host, in.Latitude, in.Longitude, routeID,
		[]byte(detailsDB)); err != nil {
		return nil, err
	}

	// Auto-connect ODP best-effort ditelan persis legacy (termasuk
	// kegagalan self-connect; parent_id tidak disinkronkan).
	if in.RouteID != nil && in.Type == "odp" {
		s.autoConnectOdp(ctx, id, *in.RouteID)
	}

	detail := map[string]any{
		"name":        in.Name,
		"type":        in.Type,
		"coordinates": []float64{in.Latitude, in.Longitude},
	}
	if in.Host != nil {
		detail["host"] = *in.Host
	}
	s.auditLegacy(ctx, actorID, "create_infrastructure_point",
		"infrastructure:"+in.Type+":"+id, detail)

	point := &InfraPoint{
		ID: id, Name: in.Name, Type: in.Type, Status: "active",
		Latitude: in.Latitude, Longitude: in.Longitude,
		Details: mergeDetails(in.Details, [][2]string{
			{"placementSource", "NOC Infrastructure Map Tool"},
			{"createdAt", fase1.FormatISOms(now)},
		}),
	}
	if in.Host != nil && *in.Host != "" {
		point.Host = in.Host
	}
	return point, nil
}

func (s *InfrastructureStore) autoConnectOdp(ctx context.Context, childID, routeID string) {
	var oltID, odcID *string
	err := s.pool.QueryRow(ctx,
		`SELECT olt_id, odc_id FROM network_routes WHERE id = $1`,
		routeID).Scan(&oltID, &odcID)
	if err != nil {
		return
	}
	parentID := s.lastOdpInRoute(ctx, routeID)
	if parentID == "" && odcID != nil {
		parentID = *odcID
	}
	if parentID == "" && oltID != nil {
		parentID = *oltID
	}
	if parentID == "" || parentID == childID {
		return // self-connect legacy melempar lalu ditelan
	}
	// Cek siklus persis route.service checkNoCycle.
	var found int
	err = s.pool.QueryRow(ctx, `
		WITH RECURSIVE ancestors(node_id) AS (
		  SELECT parent_id FROM network_device_relations
		  WHERE child_id = $1 AND parent_id IS NOT NULL
		  UNION ALL
		  SELECT ndr.parent_id FROM network_device_relations ndr
		  INNER JOIN ancestors a ON ndr.child_id = a.node_id
		  WHERE ndr.parent_id IS NOT NULL
		)
		SELECT 1 FROM ancestors WHERE node_id = $2 LIMIT 1`,
		parentID, childID).Scan(&found)
	if err == nil {
		return // siklus
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO network_device_relations
		  (id, parent_id, child_id, relation_type, status)
		VALUES ($1, $2, $3, 'hierarchy', 'active')`,
		newRelationID(), parentID, childID); err != nil {
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE network_infrastructure
		SET route_id = $1, updated_at = now() WHERE id = $2`,
		routeID, childID)
}

func (s *InfrastructureStore) lastOdpInRoute(ctx context.Context, routeID string) string {
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM network_infrastructure
		WHERE route_id = $1 AND type = 'odp' ORDER BY id ASC`, routeID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	if len(ids) == 1 {
		return ids[0]
	}
	relRows, err := s.pool.Query(ctx, `
		SELECT parent_id FROM network_device_relations
		WHERE parent_id = ANY($1) AND child_id = ANY($1)`, ids)
	if err != nil {
		return ids[0]
	}
	defer relRows.Close()
	hasChildren := map[string]bool{}
	for relRows.Next() {
		var pid string
		if relRows.Scan(&pid) == nil {
			hasChildren[pid] = true
		}
	}
	for _, id := range ids {
		if !hasChildren[id] {
			return id
		}
	}
	return ids[0]
}

// --- Move ---

func (s *InfrastructureStore) MoveInfrastructure(ctx context.Context, actorID, id string, in MoveInfraInput) (*MoveInfraResult, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	updatedAt := s.now()
	result := &MoveInfraResult{ID: id, Latitude: in.Latitude,
		Longitude: in.Longitude, UpdatedAt: updatedAt}

	// Prefix router-/olt-: tabel operasional, 0 audit persis legacy.
	if strings.HasPrefix(id, "router-") {
		_, err := s.pool.Exec(ctx,
			`UPDATE routers SET latitude = $1, longitude = $2 WHERE id = $3`,
			in.Latitude, in.Longitude, strings.TrimPrefix(id, "router-"))
		if err != nil {
			return nil, err
		}
		return result, nil
	}
	if strings.HasPrefix(id, "olt-") {
		_, err := s.pool.Exec(ctx,
			`UPDATE olts SET latitude = $1, longitude = $2 WHERE id = $3`,
			in.Latitude, in.Longitude, strings.TrimPrefix(id, "olt-"))
		if err != nil {
			return nil, err
		}
		return result, nil
	}

	// Address hanya ditulis bila truthy (tak bisa mengosongkan).
	var err error
	if in.Address != nil && *in.Address != "" {
		_, err = s.pool.Exec(ctx, `
			UPDATE network_infrastructure
			SET latitude = $3, longitude = $4, address = $5, updated_at = now()
			WHERE `+infraNameMatch,
			id, escapeLike(id), in.Latitude, in.Longitude, *in.Address)
	} else {
		_, err = s.pool.Exec(ctx, `
			UPDATE network_infrastructure
			SET latitude = $3, longitude = $4, updated_at = now()
			WHERE `+infraNameMatch,
			id, escapeLike(id), in.Latitude, in.Longitude)
	}
	if err != nil {
		return nil, err
	}
	s.auditLegacy(ctx, actorID, "move_infrastructure_point",
		"infrastructure:"+id, map[string]any{
			"id":             id,
			"newCoordinates": []float64{in.Latitude, in.Longitude},
			"movedAt":        fase1.FormatISOms(updatedAt),
		})
	return result, nil
}

// --- Delete ---

func (s *InfrastructureStore) DeleteInfrastructure(ctx context.Context, actorID, id string) (*DeleteInfraResult, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	deletedAt := s.now()
	result := &DeleteInfraResult{ID: id, DeletedAt: deletedAt}

	// 1. Nama/tipe untuk respons+audit (tiebreak id).
	var name, typ string
	err := s.pool.QueryRow(ctx, `
		SELECT name, type FROM network_infrastructure
		WHERE `+infraNameMatch+` ORDER BY id ASC LIMIT 1`,
		id, escapeLike(id)).Scan(&name, &typ)
	if err == nil {
		result.Name, result.Type = &name, &typ
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	// 2. Kabel persis id.
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM network_cables WHERE source_id = $1 OR target_id = $1`,
		id); err != nil {
		return nil, err
	}
	// 3. Lepas parent_id anak persis id.
	if _, err := s.pool.Exec(ctx,
		`UPDATE network_infrastructure SET parent_id = NULL WHERE parent_id = $1`,
		id); err != nil {
		return nil, err
	}
	// 4. Prefix operasional: kosongkan koordinat; selain itu hapus baris.
	if strings.HasPrefix(id, "router-") || strings.HasPrefix(id, "olt-") {
		table, prefix, forced := "routers", "router-", "router"
		if strings.HasPrefix(id, "olt-") {
			table, prefix, forced = "olts", "olt-", "olt"
		}
		var rowName string
		err := s.pool.QueryRow(ctx,
			`UPDATE `+table+` SET latitude = NULL, longitude = NULL
			 WHERE id = $1 RETURNING name`,
			strings.TrimPrefix(id, prefix)).Scan(&rowName)
		if err == nil {
			result.Name = &rowName
			result.Type = &forced
		} else if errors.Is(err, pgx.ErrNoRows) {
			result.Type = &forced
		} else {
			// Id buatan sendiri router-<ts36>-<rand> bukan uuid:
			// legacy menelan error ini (200, titik peta utuh, type
			// dari lookup awal). Error DB lain tetap jujur Q3.
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "22P02" {
				return nil, err
			}
		}
	} else {
		if _, err := s.pool.Exec(ctx,
			`DELETE FROM network_infrastructure WHERE `+infraNameMatch,
			id, escapeLike(id)); err != nil {
			return nil, err
		}
	}
	detail := map[string]any{
		"id":        id,
		"deletedAt": fase1.FormatISOms(deletedAt),
	}
	if result.Name != nil {
		detail["name"] = *result.Name
	}
	if result.Type != nil {
		detail["type"] = *result.Type
	}
	s.auditLegacy(ctx, actorID, "delete_infrastructure_point",
		"infrastructure:"+id, detail)
	return result, nil
}

// --- Detail ---

type infraRow struct {
	id, name, typ, status string
	host                  *string
	lat, lng              float64
	parentID              *string
	capacity              *int
	usedCapacity          *int
	description           *string
	address               *string
	details               json.RawMessage
	createdAt             *time.Time
	updatedAt             *time.Time
}

func (s *InfrastructureStore) DetailInfrastructure(ctx context.Context, idOrName string, forceMock bool) (*InfraDetail, error) {
	target := fase1.JSTrim(idOrName)
	if target == "" {
		return nil, nil
	}
	isDemo := forceMock || s.demo
	var found *infraRow
	isReal := false

	if !isDemo {
		if err := s.checkPool(); err != nil {
			return nil, err
		}
		row, err := s.scanInfraRow(ctx, target)
		if err != nil {
			return nil, err
		}
		if row != nil {
			found, isReal = row, true
		}
	}
	if found == nil && forceMock {
		for _, item := range infraMockPoints() {
			if item.ID == target ||
				strings.ToLower(item.Name) == strings.ToLower(target) {
				capacity, used := mockCapacityUsed(item.Details)
				found = &infraRow{
					id: item.ID, name: item.Name, typ: item.Type,
					host: item.Host, status: item.Status,
					lat: item.Latitude, lng: item.Longitude,
					capacity: &capacity, usedCapacity: &used,
					details: item.Details,
				}
				isReal = false
				break
			}
		}
	}
	if found == nil {
		return nil, nil
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	detail := &InfraDetail{Mock: !isReal, Children: []InfraNode{},
		Cables: []InfraCable{}, Customers: []InfraCustomer{}}
	d := &detail.Device
	d.ID, d.Name, d.Type, d.Status = found.id, found.name, found.typ, found.status
	if found.host != nil && *found.host != "" {
		d.Host = found.host
	}
	d.Latitude, d.Longitude = found.lat, found.lng
	d.ParentID = found.parentID
	d.Description, d.Address = found.description, found.address
	if found.details != nil {
		d.Details = found.details
	}
	d.CreatedAt, d.UpdatedAt = found.createdAt, found.updatedAt

	// Parent.
	if found.parentID != nil && *found.parentID != "" {
		node, err := s.scanInfraNode(ctx,
			`SELECT id, name, type, status, latitude::float8, longitude::float8
			 FROM network_infrastructure WHERE id = $1 LIMIT 1`, *found.parentID)
		if err != nil {
			return nil, err
		}
		detail.Parent = node
	}
	// Children (tiebreak id).
	children, err := s.scanInfraNodes(ctx, `
		SELECT id, name, type, status, latitude::float8, longitude::float8
		FROM network_infrastructure WHERE parent_id = $1 ORDER BY id ASC`,
		found.id)
	if err != nil {
		return nil, err
	}
	detail.Children = children
	// Cables (tiebreak id).
	cables, err := s.scanCables(ctx, found.id)
	if err != nil {
		return nil, err
	}
	detail.Cables = cables
	// Customers odp/odc.
	if found.typ == "odp" || found.typ == "odc" {
		customers, err := s.scanDetailCustomers(ctx, found.name)
		if err != nil {
			return nil, err
		}
		detail.Customers = customers
		if len(detail.Customers) == 0 && forceMock {
			for _, c := range infraMockCustomers() {
				if strings.ToLower(c.OdpName) == strings.ToLower(found.name) {
					addr := c.Address
					lat, lng := c.Latitude, c.Longitude
					detail.Customers = append(detail.Customers, InfraCustomer{
						ID: c.ID, Name: c.Name, PPPoEUsername: c.PPPoEUsername,
						IsOnline: c.IsOnline, OpticalPower: c.OpticalPower,
						BillingStatus: c.BillingStatus, Address: &addr,
						Latitude: &lat, Longitude: &lng,
					})
				}
			}
		}
	}
	for _, c := range detail.Customers {
		detail.CustomerStats.Total++
		if c.IsOnline {
			detail.CustomerStats.Online++
		}
		if c.BillingStatus == "lunas" {
			detail.CustomerStats.ActiveBilling++
		}
		if c.BillingStatus == "isolir" {
			detail.CustomerStats.IsolatedBilling++
		}
	}
	detail.CustomerStats.Offline =
		detail.CustomerStats.Total - detail.CustomerStats.Online

	// Kapasitas: falsy + odp -> 16 (0 ikut).
	capacity := found.capacity
	if (capacity == nil || *capacity == 0) && found.typ == "odp" {
		c := 16
		capacity = &c
	}
	d.Capacity = capacity
	used := 0
	if found.usedCapacity != nil {
		used = *found.usedCapacity
	}
	if len(detail.Customers) > used {
		used = len(detail.Customers)
	}
	d.UsedCapacity = used
	if capacity != nil && *capacity != 0 {
		avail := *capacity - used
		if avail < 0 {
			avail = 0
		}
		d.AvailableCapacity = &avail
		util := int(math.Round(float64(used) / float64(*capacity) * 100))
		if util > 100 {
			util = 100
		}
		d.UtilizationPercent = &util
	}

	// Hardware router/olt.
	hw, err := s.scanHardware(ctx, found)
	if err != nil {
		return nil, err
	}
	detail.Hardware = hw
	return detail, nil
}

func (s *InfrastructureStore) scanInfraRow(ctx context.Context, target string) (*infraRow, error) {
	var r infraRow
	var details []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, type, host, status, latitude::float8, longitude::float8,
		       parent_id, capacity, used_capacity, description, address,
		       details, created_at, updated_at
		FROM network_infrastructure
		WHERE `+infraNameMatch+` ORDER BY id ASC LIMIT 1`,
		target, escapeLike(target)).Scan(
		&r.id, &r.name, &r.typ, &r.host, &r.status, &r.lat, &r.lng,
		&r.parentID, &r.capacity, &r.usedCapacity, &r.description,
		&r.address, &details, &r.createdAt, &r.updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if details != nil {
		r.details = json.RawMessage(details)
	}
	return &r, nil
}

func (s *InfrastructureStore) scanInfraNode(ctx context.Context, query string, arg any) (*InfraNode, error) {
	var n InfraNode
	err := s.pool.QueryRow(ctx, query, arg).Scan(
		&n.ID, &n.Name, &n.Type, &n.Status, &n.Latitude, &n.Longitude)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *InfrastructureStore) scanInfraNodes(ctx context.Context, query string, arg any) ([]InfraNode, error) {
	rows, err := s.pool.Query(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InfraNode{}
	for rows.Next() {
		var n InfraNode
		if err := rows.Scan(&n.ID, &n.Name, &n.Type, &n.Status,
			&n.Latitude, &n.Longitude); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *InfrastructureStore) scanCables(ctx context.Context, deviceID string) ([]InfraCable, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, cable_type, core_capacity, color,
		       length_meters::float8, polyline, status, source_id, target_id
		FROM network_cables
		WHERE source_id = $1 OR target_id = $1
		ORDER BY id ASC`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InfraCable{}
	for rows.Next() {
		var c InfraCable
		var length *float64
		var polyline []byte
		var sourceID string
		var targetID *string
		if err := rows.Scan(&c.ID, &c.Name, &c.CableType, &c.CoreCapacity,
			&c.Color, &length, &polyline, &c.Status, &sourceID, &targetID); err != nil {
			return nil, err
		}
		if length != nil && *length != 0 {
			c.LengthMeters = length
		}
		if polyline != nil {
			c.Polyline = json.RawMessage(polyline)
		} else {
			c.Polyline = json.RawMessage(`[]`)
		}
		if sourceID == deviceID {
			c.Direction = "outgoing"
			if targetID != nil {
				c.ConnectedNodeID = *targetID
			}
		} else {
			c.Direction = "incoming"
			c.ConnectedNodeID = sourceID
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const effectiveBillingSQL = `CASE WHEN coalesce(isolir_router, billing_status = 'isolir')
	THEN 'isolir' ELSE 'lunas' END`

func nullIfZero(v *float64) *float64 {
	if v == nil || *v == 0 {
		return nil
	}
	return v
}

func (s *InfrastructureStore) scanDetailCustomers(ctx context.Context, odpName string) ([]InfraCustomer, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, pppoe_username, is_online,
		       optical_power::float8, `+effectiveBillingSQL+`,
		       address, latitude::float8, longitude::float8
		FROM customers
		WHERE odp_name ILIKE $1 ESCAPE '\' OR odp_name = $2
		ORDER BY id ASC`, escapeLike(odpName), odpName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InfraCustomer{}
	for rows.Next() {
		var c InfraCustomer
		var optical, lat, lng *float64
		if err := rows.Scan(&c.ID, &c.Name, &c.PPPoEUsername, &c.IsOnline,
			&optical, &c.BillingStatus, &c.Address, &lat, &lng); err != nil {
			return nil, err
		}
		c.OpticalPower = nullIfZero(optical)
		c.Latitude = nullIfZero(lat)
		c.Longitude = nullIfZero(lng)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *InfrastructureStore) scanHardware(ctx context.Context, found *infraRow) (*InfraHardware, error) {
	if found.typ != "router" && found.typ != "olt" {
		return nil, nil
	}
	table := "routers"
	if found.typ == "olt" {
		table = "olts"
	}
	brandCol := "''"
	if found.typ == "olt" {
		brandCol = "brand"
	}
	// Host kosong: legacy or(undefined, ilike) = hanya nama.
	var hw InfraHardware
	var brand string
	var err error
	if found.host != nil && *found.host != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text, `+brandCol+`, status, last_seen_at FROM `+table+`
			WHERE host = $1 OR name ILIKE $2 ESCAPE '\'
			ORDER BY id ASC LIMIT 1`,
			*found.host, escapeLike(found.name)).Scan(
			&hw.LinkedDeviceID, &brand, &hw.Status, &hw.LastSeenAt)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT id::text, `+brandCol+`, status, last_seen_at FROM `+table+`
			WHERE name ILIKE $1 ESCAPE '\'
			ORDER BY id ASC LIMIT 1`,
			escapeLike(found.name)).Scan(
			&hw.LinkedDeviceID, &brand, &hw.Status, &hw.LastSeenAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if found.typ == "olt" {
		hw.Brand = &brand
	} else {
		hw.Model = json.RawMessage(`"MikroTik CCR Series"`)
		var parsed map[string]json.RawMessage
		if json.Unmarshal(found.details, &parsed) == nil {
			if raw, ok := parsed["model"]; ok && jsTruthy(raw) {
				hw.Model = raw
			}
		}
	}
	return &hw, nil
}

func jsTruthy(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "false" && s != "0" && s != `""`
}

// --- Hierarchy ---

type hierarchyRawInfra struct {
	id, name, typ, status string
	host                  *string
	lat, lng              float64
	parentID              *string
	parentAbsent          bool
	capacity              *int
	usedCapacity          *int
}

type hierarchyRawCustomer struct {
	HierarchyCustomer
	odpName *string
}

func (s *InfrastructureStore) HierarchyInfrastructure(ctx context.Context, forceMock bool) (*HierarchyData, error) {
	var rawInfra []hierarchyRawInfra
	var rawCustomers []hierarchyRawCustomer

	if forceMock {
		for _, item := range infraMockPoints() {
			capacity, used := mockCapacityUsed(item.Details)
			rawInfra = append(rawInfra, hierarchyRawInfra{
				id: item.ID, name: item.Name, typ: item.Type, host: item.Host,
				status: item.Status, lat: item.Latitude, lng: item.Longitude,
				capacity: &capacity, usedCapacity: &used,
			})
		}
		for _, c := range infraMockCustomers() {
			lat, lng := c.Latitude, c.Longitude
			odp := c.OdpName
			rawCustomers = append(rawCustomers, hierarchyRawCustomer{
				HierarchyCustomer: HierarchyCustomer{
					ID: c.ID, Name: c.Name, PPPoEUsername: c.PPPoEUsername,
					IsOnline: c.IsOnline, OpticalPower: c.OpticalPower,
					BillingStatus: c.BillingStatus,
					Latitude:      &lat, Longitude: &lng, OdpName: c.OdpName,
				},
				odpName: &odp,
			})
		}
	} else {
		if err := s.checkPool(); err != nil {
			return nil, err
		}
		rows, err := s.pool.Query(ctx, `
			SELECT id, name, type, host, status, latitude::float8,
			       longitude::float8, parent_id, capacity, used_capacity
			FROM network_infrastructure ORDER BY name ASC, id ASC`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var r hierarchyRawInfra
			if err := rows.Scan(&r.id, &r.name, &r.typ, &r.host, &r.status,
				&r.lat, &r.lng, &r.parentID, &r.capacity, &r.usedCapacity); err != nil {
				rows.Close()
				return nil, err
			}
			rawInfra = append(rawInfra, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		custRows, err := s.pool.Query(ctx, `
			SELECT id::text, name, pppoe_username, is_online,
			       optical_power::float8, `+effectiveBillingSQL+`,
			       latitude::float8, longitude::float8, odp_name
			FROM customers ORDER BY name ASC, id ASC`)
		if err != nil {
			return nil, err
		}
		for custRows.Next() {
			var c hierarchyRawCustomer
			var optical, lat, lng *float64
			if err := custRows.Scan(&c.ID, &c.Name, &c.PPPoEUsername,
				&c.IsOnline, &optical, &c.BillingStatus, &lat, &lng,
				&c.odpName); err != nil {
				custRows.Close()
				return nil, err
			}
			c.OpticalPower = nullIfZero(optical)
			c.Latitude = nullIfZero(lat)
			c.Longitude = nullIfZero(lng)
			if c.odpName != nil {
				c.OdpName = *c.odpName
			}
			rawCustomers = append(rawCustomers, c)
		}
		custRows.Close()
		if err := custRows.Err(); err != nil {
			return nil, err
		}
	}

	// Pelanggan per ODP (trim-lower).
	byOdp := map[string][]HierarchyCustomer{}
	for _, c := range rawCustomers {
		if c.odpName == nil || *c.odpName == "" {
			continue
		}
		key := strings.ToLower(fase1.JSTrim(*c.odpName))
		byOdp[key] = append(byOdp[key], c.HierarchyCustomer)
	}

	var odpNodes []HierarchyOdp
	for _, item := range rawInfra {
		if item.typ != "odp" {
			continue
		}
		customers := byOdp[strings.ToLower(fase1.JSTrim(item.name))]
		if customers == nil {
			customers = []HierarchyCustomer{}
		}
		capacity := 16
		if item.capacity != nil && *item.capacity != 0 {
			capacity = *item.capacity
		}
		used := 0
		if item.usedCapacity != nil {
			used = *item.usedCapacity
		}
		if len(customers) > used {
			used = len(customers)
		}
		odpNodes = append(odpNodes, HierarchyOdp{
			ID: item.id, Name: item.name, Status: item.status,
			Latitude: item.lat, Longitude: item.lng,
			Capacity: capacity, UsedCapacity: used,
			ParentID: item.parentID, Customers: customers,
		})
	}
	if odpNodes == nil {
		odpNodes = []HierarchyOdp{}
	}

	var odcItems []hierarchyRawInfra
	for _, item := range rawInfra {
		if item.typ == "odc" {
			odcItems = append(odcItems, item)
		}
	}
	if len(odcItems) == 0 && len(odpNodes) > 0 {
		var sumLat, sumLng float64
		for _, o := range odpNodes {
			sumLat += o.Latitude
			sumLng += o.Longitude
		}
		capacity := 72
		used := len(odpNodes) * 8
		odcItems = []hierarchyRawInfra{{
			id: "odc-hub-ttj-01", name: "ODC-TTJ-CAB-01", typ: "odc",
			status:       "active",
			lat:          sumLat/float64(len(odpNodes)) + 0.0008,
			lng:          sumLng/float64(len(odpNodes)) + 0.0008,
			parentAbsent: true, capacity: &capacity, usedCapacity: &used,
		}}
	}

	var odcNodes []HierarchyOdc
	for _, odc := range odcItems {
		var childOdps []HierarchyOdp
		segment := ""
		if parts := strings.Split(odc.name, "-"); len(parts) > 1 {
			segment = strings.ToLower(parts[1])
		}
		for _, odp := range odpNodes {
			orphan := odp.ParentID == nil || *odp.ParentID == ""
			if (odp.ParentID != nil && *odp.ParentID == odc.id) ||
				(orphan && len(odcItems) == 1) ||
				(orphan && strings.Contains(strings.ToLower(odp.Name), segment)) {
				childOdps = append(childOdps, odp)
			}
		}
		if childOdps == nil {
			childOdps = []HierarchyOdp{}
		}
		capacity := 72
		if odc.capacity != nil && *odc.capacity != 0 {
			capacity = *odc.capacity
		}
		used := len(childOdps) * 4
		if odc.usedCapacity != nil && *odc.usedCapacity != 0 {
			used = *odc.usedCapacity
		}
		odcNodes = append(odcNodes, HierarchyOdc{
			ID: odc.id, Name: odc.name, Status: odc.status,
			Latitude: odc.lat, Longitude: odc.lng,
			Capacity: capacity, UsedCapacity: used,
			ParentID: odc.parentID, ParentAbsent: odc.parentAbsent,
			Odps: childOdps,
		})
	}
	if odcNodes == nil {
		odcNodes = []HierarchyOdc{}
	}

	var rootItems []hierarchyRawInfra
	for _, item := range rawInfra {
		if item.typ == "server" || item.typ == "router" || item.typ == "olt" {
			rootItems = append(rootItems, item)
		}
	}
	if len(rootItems) == 0 {
		capacity := 1000
		used := len(rawCustomers)
		rootItems = []hierarchyRawInfra{{
			id: "core-server-01", name: "Core Gateway & BGP Server",
			typ: "server", host: strp("10.10.0.1"), status: "active",
			lat: -2.5786, lng: 101.2185,
			capacity: &capacity, usedCapacity: &used,
		}}
	}

	data := &HierarchyData{Mock: forceMock, Links: []HierarchyLink{}}
	for _, root := range rootItems {
		var childOdcs []HierarchyOdc
		for _, odc := range odcNodes {
			if (odc.ParentID != nil && *odc.ParentID == root.id) ||
				odc.ParentID == nil || *odc.ParentID == "" {
				childOdcs = append(childOdcs, odc)
			}
		}
		if childOdcs == nil {
			childOdcs = []HierarchyOdc{}
		}
		var directOdps []HierarchyOdp
		for _, odp := range odpNodes {
			if odp.ParentID == nil || *odp.ParentID != root.id {
				continue
			}
			inOdc := false
			for _, odc := range childOdcs {
				for _, o := range odc.Odps {
					if o.ID == odp.ID {
						inOdc = true
					}
				}
			}
			if !inOdc {
				directOdps = append(directOdps, odp)
			}
		}
		if directOdps == nil {
			directOdps = []HierarchyOdp{}
		}
		var host *string
		if root.host != nil && *root.host != "" {
			host = root.host
		}
		data.Roots = append(data.Roots, HierarchyRoot{
			ID: root.id, Name: root.name, Type: root.typ, Host: host,
			Status: root.status, Latitude: root.lat, Longitude: root.lng,
			Odcs: childOdcs, DirectOdps: directOdps,
		})
	}

	addCustomerLinks := func(odp HierarchyOdp) {
		for _, cust := range odp.Customers {
			if cust.Latitude == nil || cust.Longitude == nil {
				continue
			}
			color, status := "#ef4444", "offline"
			if cust.IsOnline {
				color, status = "#10b981", "online"
			}
			data.Links = append(data.Links, HierarchyLink{
				ID:       "link-" + odp.ID + "-" + cust.ID,
				SourceID: odp.ID, SourceName: odp.Name, SourceType: "odp",
				TargetID: cust.ID, TargetName: cust.Name, TargetType: "customer",
				SourceCoords: [2]float64{odp.Latitude, odp.Longitude},
				TargetCoords: [2]float64{*cust.Latitude, *cust.Longitude},
				Tier:         3, Color: color, Status: status,
			})
		}
	}
	for _, root := range data.Roots {
		for _, odc := range root.Odcs {
			status := "inactive"
			if odc.Status == "active" {
				status = "active"
			}
			data.Links = append(data.Links, HierarchyLink{
				ID:       "link-" + root.ID + "-" + odc.ID,
				SourceID: root.ID, SourceName: root.Name, SourceType: root.Type,
				TargetID: odc.ID, TargetName: odc.Name, TargetType: "odc",
				SourceCoords: [2]float64{root.Latitude, root.Longitude},
				TargetCoords: [2]float64{odc.Latitude, odc.Longitude},
				Tier:         1, Color: "#8b5cf6", Status: status,
			})
			for _, odp := range odc.Odps {
				st := "inactive"
				if odp.Status == "active" {
					st = "active"
				}
				data.Links = append(data.Links, HierarchyLink{
					ID:       "link-" + odc.ID + "-" + odp.ID,
					SourceID: odc.ID, SourceName: odc.Name, SourceType: "odc",
					TargetID: odp.ID, TargetName: odp.Name, TargetType: "odp",
					SourceCoords: [2]float64{odc.Latitude, odc.Longitude},
					TargetCoords: [2]float64{odp.Latitude, odp.Longitude},
					Tier:         2, Color: "#06b6d4", Status: st,
				})
				addCustomerLinks(odp)
			}
		}
		for _, odp := range root.DirectOdps {
			st := "inactive"
			if odp.Status == "active" {
				st = "active"
			}
			data.Links = append(data.Links, HierarchyLink{
				ID:       "link-" + root.ID + "-" + odp.ID,
				SourceID: root.ID, SourceName: root.Name, SourceType: root.Type,
				TargetID: odp.ID, TargetName: odp.Name, TargetType: "odp",
				SourceCoords: [2]float64{root.Latitude, root.Longitude},
				TargetCoords: [2]float64{odp.Latitude, odp.Longitude},
				Tier:         2, Color: "#3b82f6", Status: st,
			})
			addCustomerLinks(odp)
		}
	}

	online := 0
	for _, c := range rawCustomers {
		if c.IsOnline {
			online++
		}
	}
	data.Summary.TotalRoots = len(data.Roots)
	data.Summary.TotalOdcs = len(odcNodes)
	data.Summary.TotalOdps = len(odpNodes)
	data.Summary.TotalCustomers = len(rawCustomers)
	data.Summary.OnlineCustomers = online
	data.Summary.OfflineCustomers = len(rawCustomers) - online
	data.AllNodesCount = data.Summary.TotalRoots + data.Summary.TotalOdcs +
		data.Summary.TotalOdps + data.Summary.TotalCustomers
	return data, nil
}
