package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"crypto/rand"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 4 devices: tabel/service Next yang sama. Urutan deterministik
// tiebreak id/created_at (perbedaan tercatat rencana §3). Relations
// POST/PATCH/DELETE satu transaksi + advisory xact lock domain
// relations (Q4: nol unique triple di skema, balapan legacy bisa
// duplikat/siklus/parent_id tak sinkron).

type RouterDevice struct {
	ID         string
	Name       string
	Host       string
	Username   string
	Status     string
	LastSeenAt *time.Time
	CreatedAt  time.Time
}

type OltDevice struct {
	ID           string
	Name         string
	Host         string
	Brand        string
	Driver       string
	Username     string
	Status       string
	LastSeenAt   *time.Time
	CreatedAt    time.Time
	PonPortCount int64
	OnuTotal     int64
	OnuOnline    int64
}

type DeviceStatusItem struct {
	ID             string
	Name           string
	Host           string
	Status         string
	LastSeenAt     *time.Time
	LastCheckedAt  *time.Time
	LastTestStatus *string
	Reachability   string
	LatencyMs      *int
}

type DevicesStatus struct {
	Routers []DeviceStatusItem
	Olts    []DeviceStatusItem
	Summary DevicesStatusSummary
}

type DevicesStatusSummary struct {
	TotalRouters   int
	OnlineRouters  int
	OfflineRouters int
	TotalOlts      int
	OnlineOlts     int
	OfflineOlts    int
	TotalDevices   int
	TotalReachable int
	CheckedAt      time.Time
}

type DeviceRelation struct {
	ID           string
	ParentID     string
	ChildID      string
	RelationType string
	ParentPort   *string
	ChildPort    *string
	Status       string
	Details      json.RawMessage // null bila kolom NULL
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type DeviceRelationDetail struct {
	DeviceRelation
	ParentName string
	ParentType string
	ChildName  string
	ChildType  string
}

type RelationFilter struct {
	DeviceID     string
	ParentID     string
	ChildID      string
	RelationType string
	Status       string
}

type CreateRelationInput struct {
	ParentID     string
	ChildID      string
	RelationType string
	ParentPort   *string
	ChildPort    *string
	Status       string
	Details      json.RawMessage // nil = tidak dikirim
}

// RelationResult: Message persis legacy; Rejected = 422 (create) /
// 404 (update/delete) dengan Message sebagai error datar.
type RelationResult struct {
	Relation *DeviceRelation
	Message  string
	Rejected bool
}

type UpdateRelationInput struct {
	RelationType *string
	ParentPort   **string // nil = tidak dikirim; menunjuk nil = hapus
	ChildPort    **string
	Status       *string
	Details      json.RawMessage
}

type HierarchyNode struct {
	ID           string
	Name         string
	Type         string
	Status       string
	Latitude     float64
	Longitude    float64
	Capacity     *int
	UsedCapacity *int
	ParentID     *string
	ParentPort   *string
	ChildPort    *string
	RelationType string
	Children     []*HierarchyNode
}

// ErrHierarchyCycle: rootId di dalam siklus parent_id; legacy JSON
// sirkular -> 500. Handler memetakannya ke pesan TypeError persis.
var ErrHierarchyCycle = errors.New("siklus parent_id pada rootId")

// HierarchyCycleError membawa jalur siklus yang pertama ditemui
// urutan DFS children (persis JSON.stringify legacy): Length jumlah
// simpul siklus, FirstIndex indeks anak berikutnya di children simpul
// yang berulang, LastIndex indeks simpul berulang di children
// pendahulunya (penutup lingkaran). Handler menyusun pesan V8 dari
// ketiganya; siklus 1 simpul FirstIndex tidak dipakai.
type HierarchyCycleError struct {
	Length     int
	FirstIndex int
	LastIndex  int
}

func (e *HierarchyCycleError) Error() string {
	return fmt.Sprintf("%s (panjang %d, indeks %d->%d)",
		ErrHierarchyCycle, e.Length, e.FirstIndex, e.LastIndex)
}

func (e *HierarchyCycleError) Is(target error) bool {
	return target == ErrHierarchyCycle
}

type TestResultRow struct {
	DeviceType     string
	Host           string
	Port           int
	Username       *string
	EndpointTested string
	Mode           string
	Status         string
	Code           string
	StatusCode     *int
	Message        string
	LatencyMs      *int
	OK             bool
	Details        json.RawMessage
	TestedAt       time.Time
}

type DevicesStore struct {
	pool *pgxpool.Pool
}

func NewDevicesStore(pool *pgxpool.Pool) *DevicesStore {
	return &DevicesStore{pool: pool}
}

func (s *DevicesStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

func (s *DevicesStore) ListDevices(ctx context.Context) ([]RouterDevice, []OltDevice, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	routers := []RouterDevice{}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, host, username, status, last_seen_at, created_at
		FROM routers ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var r RouterDevice
		if err := rows.Scan(&r.ID, &r.Name, &r.Host, &r.Username, &r.Status,
			&r.LastSeenAt, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, nil, err
		}
		routers = append(routers, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	olts := []OltDevice{}
	rows, err = s.pool.Query(ctx, `
		SELECT o.id::text, o.name, o.host, o.brand, o.driver, o.username,
		       o.status, o.last_seen_at, o.created_at,
		       COALESCE(p.n, 0), COALESCE(u.total, 0), COALESCE(u.online, 0)
		FROM olts o
		LEFT JOIN (SELECT olt_id, count(*) AS n FROM olt_pon_ports GROUP BY olt_id) p
		  ON p.olt_id = o.id
		LEFT JOIN (SELECT olt_id, count(*) AS total,
		                  count(*) FILTER (WHERE status = 'online') AS online
		           FROM olt_onus GROUP BY olt_id) u
		  ON u.olt_id = o.id
		ORDER BY o.name ASC, o.id ASC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o OltDevice
		if err := rows.Scan(&o.ID, &o.Name, &o.Host, &o.Brand, &o.Driver,
			&o.Username, &o.Status, &o.LastSeenAt, &o.CreatedAt,
			&o.PonPortCount, &o.OnuTotal, &o.OnuOnline); err != nil {
			return nil, nil, err
		}
		olts = append(olts, o)
	}
	return routers, olts, rows.Err()
}

type latestTest struct {
	status    string
	latencyMs *int
	testedAt  time.Time
}

func (s *DevicesStore) latestTests(ctx context.Context, deviceType string) (map[string]latestTest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (host) host, status, latency_ms, tested_at
		FROM device_test_results
		WHERE device_type = $1
		ORDER BY host ASC, tested_at DESC, id DESC`, deviceType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]latestTest{}
	for rows.Next() {
		var host string
		var t latestTest
		if err := rows.Scan(&host, &t.status, &t.latencyMs, &t.testedAt); err != nil {
			return nil, err
		}
		out[host] = t
	}
	return out, rows.Err()
}

func reachability(status string, lastSeenAt *time.Time, test *latestTest, now time.Time) string {
	if status == "nonaktif" {
		return "unreachable"
	}
	seenRecently := lastSeenAt != nil && now.Sub(*lastSeenAt) <= 5*time.Minute
	if (test != nil && test.status == "connected") || seenRecently {
		return "reachable"
	}
	if test != nil && test.status != "untested" {
		return "unreachable"
	}
	return "unknown"
}

func (s *DevicesStore) DevicesStatus(ctx context.Context, now time.Time) (*DevicesStatus, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	type devRow struct {
		id, name, host, status string
		lastSeenAt             *time.Time
	}
	load := func(table string) ([]devRow, error) {
		rows, err := s.pool.Query(ctx, fmt.Sprintf(`
			SELECT id::text, name, host, status, last_seen_at
			FROM %s ORDER BY name ASC, id ASC`, table))
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []devRow{}
		for rows.Next() {
			var d devRow
			if err := rows.Scan(&d.id, &d.name, &d.host, &d.status, &d.lastSeenAt); err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		return out, rows.Err()
	}
	routerRows, err := load("routers")
	if err != nil {
		return nil, err
	}
	oltRows, err := load("olts")
	if err != nil {
		return nil, err
	}
	routerTests, err := s.latestTests(ctx, "mikrotik")
	if err != nil {
		return nil, err
	}
	oltTests, err := s.latestTests(ctx, "olt")
	if err != nil {
		return nil, err
	}
	build := func(devs []devRow, tests map[string]latestTest) []DeviceStatusItem {
		items := make([]DeviceStatusItem, 0, len(devs))
		for _, d := range devs {
			item := DeviceStatusItem{ID: d.id, Name: d.name, Host: d.host,
				Status: d.status, LastSeenAt: d.lastSeenAt}
			var test *latestTest
			if t, ok := tests[d.host]; ok {
				test = &t
				item.LastCheckedAt = &t.testedAt
				item.LastTestStatus = &t.status
				item.LatencyMs = t.latencyMs
			}
			item.Reachability = reachability(d.status, d.lastSeenAt, test, now)
			items = append(items, item)
		}
		return items
	}
	routers := build(routerRows, routerTests)
	olts := build(oltRows, oltTests)
	count := func(items []DeviceStatusItem, r string) int {
		n := 0
		for _, i := range items {
			if i.Reachability == r {
				n++
			}
		}
		return n
	}
	return &DevicesStatus{
		Routers: routers,
		Olts:    olts,
		Summary: DevicesStatusSummary{
			TotalRouters:   len(routers),
			OnlineRouters:  count(routers, "reachable"),
			OfflineRouters: count(routers, "unreachable"),
			TotalOlts:      len(olts),
			OnlineOlts:     count(olts, "reachable"),
			OfflineOlts:    count(olts, "unreachable"),
			TotalDevices:   len(routers) + len(olts),
			TotalReachable: count(routers, "reachable") + count(olts, "reachable"),
			CheckedAt:      now,
		},
	}, nil
}

const relationColumns = `id, parent_id, child_id, relation_type, parent_port,
	child_port, status, details, created_at, updated_at`

func scanRelation(row pgx.Row) (*DeviceRelation, error) {
	var r DeviceRelation
	var details []byte
	if err := row.Scan(&r.ID, &r.ParentID, &r.ChildID, &r.RelationType,
		&r.ParentPort, &r.ChildPort, &r.Status, &details,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	if details != nil {
		r.Details = json.RawMessage(details)
	}
	return &r, nil
}

func (s *DevicesStore) ListRelations(ctx context.Context, filter RelationFilter) ([]DeviceRelationDetail, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	type infra struct{ name, typ string }
	infraMap := map[string]infra{}
	rows, err := s.pool.Query(ctx, `SELECT id, name, type FROM network_infrastructure`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var v infra
		if err := rows.Scan(&id, &v.name, &v.typ); err != nil {
			rows.Close()
			return nil, err
		}
		infraMap[id] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT `+relationColumns+` FROM network_device_relations
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceRelationDetail{}
	for rows.Next() {
		rel, err := scanRelation(rows)
		if err != nil {
			return nil, err
		}
		if filter.DeviceID != "" && rel.ParentID != filter.DeviceID && rel.ChildID != filter.DeviceID {
			continue
		}
		if filter.ParentID != "" && rel.ParentID != filter.ParentID {
			continue
		}
		if filter.ChildID != "" && rel.ChildID != filter.ChildID {
			continue
		}
		if filter.RelationType != "" && rel.RelationType != filter.RelationType {
			continue
		}
		if filter.Status != "" && rel.Status != filter.Status {
			continue
		}
		parent, parentOK := infraMap[rel.ParentID]
		child, childOK := infraMap[rel.ChildID]
		detail := DeviceRelationDetail{DeviceRelation: *rel,
			ParentName: "Perangkat Induk Tidak Diketahui", ParentType: "router",
			ChildName: "Perangkat Anak Tidak Diketahui", ChildType: "odp"}
		if parentOK {
			if parent.name != "" {
				detail.ParentName = parent.name
			}
			if parent.typ != "" {
				detail.ParentType = parent.typ
			}
		}
		if childOK {
			if child.name != "" {
				detail.ChildName = child.name
			}
			if child.typ != "" {
				detail.ChildType = child.typ
			}
		}
		out = append(out, detail)
	}
	return out, rows.Err()
}

// relationsLockKey kunci tetap domain relations (Q4).
const relationsLockKey = 727274004

func (s *DevicesStore) withRelationsTx(ctx context.Context, fn func(tx pgx.Tx) (*RelationResult, error)) (*RelationResult, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, relationsLockKey); err != nil {
		return nil, err
	}
	result, err := fn(tx)
	if err != nil {
		return nil, err
	}
	if result.Rejected {
		// Penolakan bisnis: nol tulis, rollback sama saja.
		return result, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

var rootTypes = map[string]bool{"server": true, "router": true, "olt": true}

// validateHierarchyTypes persis hierarchy-rules.ts.
func validateHierarchyTypes(parentType, childType, relationType string) (bool, string) {
	if relationType != "hierarchy" {
		return true, ""
	}
	if rootTypes[childType] {
		return false, fmt.Sprintf("Perangkat tingkat inti/root ('%s') tidak boleh menjadi anak dari perangkat lain.", childType)
	}
	switch childType {
	case "odc":
		if !rootTypes[parentType] {
			return false, fmt.Sprintf("ODC hanya dapat menginduk ke perangkat inti (server, router, atau olt). Tipe '%s' tidak valid.", parentType)
		}
	case "odp":
		if parentType != "odc" && !rootTypes[parentType] {
			return false, fmt.Sprintf("ODP hanya dapat menginduk ke ODC atau perangkat inti. Tipe '%s' tidak valid.", parentType)
		}
	case "pole":
		if parentType != "odp" && parentType != "odc" && parentType != "pole" {
			return false, fmt.Sprintf("Tiang (pole) hanya dapat menginduk ke ODP, ODC, atau tiang lain. Tipe '%s' tidak valid.", parentType)
		}
	}
	return true, ""
}

// detectCycle meniru detectHierarchyCycle: telusuri parent_id kolom
// dari parent ke atas; siklus lama tanpa child = lolos.
func detectCycle(ctx context.Context, tx pgx.Tx, childID, targetParentID string) (bool, []string, error) {
	if childID == targetParentID {
		return true, []string{childID, targetParentID}, nil
	}
	visited := map[string]bool{}
	path := []string{childID}
	current := &targetParentID
	for current != nil {
		path = append(path, *current)
		if *current == childID {
			return true, path, nil
		}
		if visited[*current] {
			break
		}
		visited[*current] = true
		var parentID *string
		err := tx.QueryRow(ctx,
			`SELECT parent_id FROM network_infrastructure WHERE id = $1`,
			*current).Scan(&parentID)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return false, nil, err
		}
		if parentID == nil {
			break
		}
		current = parentID
	}
	return false, nil, nil
}

func (s *DevicesStore) CreateRelation(ctx context.Context, in CreateRelationInput) (*RelationResult, error) {
	return s.withRelationsTx(ctx, func(tx pgx.Tx) (*RelationResult, error) {
		var parentName, parentType, childName, childType string
		err := tx.QueryRow(ctx,
			`SELECT name, type FROM network_infrastructure WHERE id = $1`,
			in.ParentID).Scan(&parentName, &parentType)
		if errors.Is(err, pgx.ErrNoRows) {
			return &RelationResult{Rejected: true,
				Message: fmt.Sprintf("Perangkat induk dengan ID '%s' tidak ditemukan.", in.ParentID)}, nil
		}
		if err != nil {
			return nil, err
		}
		err = tx.QueryRow(ctx,
			`SELECT name, type FROM network_infrastructure WHERE id = $1`,
			in.ChildID).Scan(&childName, &childType)
		if errors.Is(err, pgx.ErrNoRows) {
			return &RelationResult{Rejected: true,
				Message: fmt.Sprintf("Perangkat anak dengan ID '%s' tidak ditemukan.", in.ChildID)}, nil
		}
		if err != nil {
			return nil, err
		}
		if valid, message := validateHierarchyTypes(parentType, childType, in.RelationType); !valid {
			if message == "" {
				message = "Relasi hierarki tipe perangkat tidak valid."
			}
			return &RelationResult{Rejected: true, Message: message}, nil
		}
		if in.RelationType == "hierarchy" {
			hasCycle, path, err := detectCycle(ctx, tx, in.ChildID, in.ParentID)
			if err != nil {
				return nil, err
			}
			if hasCycle {
				return &RelationResult{Rejected: true, Message: fmt.Sprintf(
					"Terdeteksi siklus relasi bertingkat (circular dependency): %s. Relasi ditolak.",
					strings.Join(path, " -> "))}, nil
			}
		}
		existing, err := scanRelation(tx.QueryRow(ctx, `
			SELECT `+relationColumns+` FROM network_device_relations
			WHERE parent_id = $1 AND child_id = $2 AND relation_type = $3
			ORDER BY created_at ASC, id ASC LIMIT 1`,
			in.ParentID, in.ChildID, in.RelationType))
		var relation *DeviceRelation
		switch {
		case err == nil:
			parentPort := in.ParentPort
			if parentPort == nil {
				parentPort = existing.ParentPort
			}
			childPort := in.ChildPort
			if childPort == nil {
				childPort = existing.ChildPort
			}
			details := in.Details
			if details == nil {
				details = existing.Details
			}
			if err := legacyDetailsError(in.Details, func(param string) string {
				return drizzleUpsertRelationError(existing.ID, parentPort, childPort, in.Status, param)
			}); err != nil {
				return nil, err
			}
			relation, err = scanRelation(tx.QueryRow(ctx, `
				UPDATE network_device_relations
				SET parent_port = $2, child_port = $3, status = $4,
				    details = $5, updated_at = now()
				WHERE id = $1
				RETURNING `+relationColumns,
				existing.ID, parentPort, childPort, in.Status, details))
			if err != nil {
				return nil, err
			}
		case errors.Is(err, pgx.ErrNoRows):
			details := in.Details
			if details == nil {
				details = json.RawMessage(`{}`)
			}
			newID := newRelationID()
			if err := legacyDetailsError(in.Details, func(param string) string {
				return drizzleInsertRelationError(newID, in, param)
			}); err != nil {
				return nil, err
			}
			relation, err = scanRelation(tx.QueryRow(ctx, `
				INSERT INTO network_device_relations
				  (id, parent_id, child_id, relation_type, parent_port,
				   child_port, status, details)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				RETURNING `+relationColumns,
				newID, in.ParentID, in.ChildID, in.RelationType,
				in.ParentPort, in.ChildPort, in.Status, details))
			if err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
		if in.RelationType == "hierarchy" {
			if _, err := tx.Exec(ctx, `
				UPDATE network_infrastructure
				SET parent_id = $2, updated_at = now() WHERE id = $1`,
				in.ChildID, in.ParentID); err != nil {
				return nil, err
			}
		}
		return &RelationResult{Relation: relation, Message: fmt.Sprintf(
			"Relasi %s antara '%s' dan '%s' berhasil disimpan.",
			in.RelationType, parentName, childName)}, nil
	})
}

// UpdateRelation tanpa validasi tier/siklus/sinkron parent_id
// (asimetri legacy ditiru, Q4).
func (s *DevicesStore) UpdateRelation(ctx context.Context, id string, in UpdateRelationInput) (*RelationResult, error) {
	return s.withRelationsTx(ctx, func(tx pgx.Tx) (*RelationResult, error) {
		existing, err := scanRelation(tx.QueryRow(ctx,
			`SELECT `+relationColumns+` FROM network_device_relations WHERE id = $1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return &RelationResult{Rejected: true,
				Message: fmt.Sprintf("Relasi dengan ID '%s' tidak ditemukan.", id)}, nil
		}
		if err != nil {
			return nil, err
		}
		relationType := existing.RelationType
		if in.RelationType != nil {
			relationType = *in.RelationType
		}
		parentPort := existing.ParentPort
		if in.ParentPort != nil {
			parentPort = *in.ParentPort
		}
		childPort := existing.ChildPort
		if in.ChildPort != nil {
			childPort = *in.ChildPort
		}
		status := existing.Status
		if in.Status != nil {
			status = *in.Status
		}
		details := existing.Details
		if in.Details != nil {
			details = in.Details
		}
		if err := legacyDetailsError(in.Details, func(param string) string {
			return drizzlePatchRelationError(id, relationType, parentPort, childPort, status, param)
		}); err != nil {
			return nil, err
		}
		updated, err := scanRelation(tx.QueryRow(ctx, `
			UPDATE network_device_relations
			SET relation_type = $2, parent_port = $3, child_port = $4,
			    status = $5, details = $6, updated_at = now()
			WHERE id = $1
			RETURNING `+relationColumns,
			id, relationType, parentPort, childPort, status, details))
		if err != nil {
			return nil, err
		}
		return &RelationResult{Relation: updated,
			Message: fmt.Sprintf("Relasi '%s' berhasil diperbarui.", id)}, nil
	})
}

func (s *DevicesStore) DeleteRelation(ctx context.Context, id string) (*RelationResult, error) {
	return s.withRelationsTx(ctx, func(tx pgx.Tx) (*RelationResult, error) {
		existing, err := scanRelation(tx.QueryRow(ctx,
			`SELECT `+relationColumns+` FROM network_device_relations WHERE id = $1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return &RelationResult{Rejected: true,
				Message: fmt.Sprintf("Relasi dengan ID '%s' tidak ditemukan.", id)}, nil
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM network_device_relations WHERE id = $1`, id); err != nil {
			return nil, err
		}
		if existing.RelationType == "hierarchy" {
			if _, err := tx.Exec(ctx, `
				UPDATE network_infrastructure
				SET parent_id = NULL, updated_at = now()
				WHERE id = $1 AND parent_id = $2`,
				existing.ChildID, existing.ParentID); err != nil {
				return nil, err
			}
		}
		return &RelationResult{Relation: existing,
			Message: fmt.Sprintf("Relasi '%s' berhasil dihapus.", id)}, nil
	})
}

// HierarchyTree dibangun dari parent_id; relasi hierarchy hanya
// sumber port (baris terakhir urutan created_at,id menang).
func (s *DevicesStore) HierarchyTree(ctx context.Context, rootID string) ([]*HierarchyNode, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	type portPair struct{ parent, child *string }
	byChild := map[string]portPair{}
	rows, err := s.pool.Query(ctx, `
		SELECT child_id, parent_port, child_port
		FROM network_device_relations WHERE relation_type = 'hierarchy'
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var childID string
		var pp portPair
		if err := rows.Scan(&childID, &pp.parent, &pp.child); err != nil {
			rows.Close()
			return nil, err
		}
		byChild[childID] = pp
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT id, name, type, status, latitude::float8, longitude::float8,
		       capacity, used_capacity, parent_id
		FROM network_infrastructure
		ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := map[string]*HierarchyNode{}
	var order []*HierarchyNode
	for rows.Next() {
		node := &HierarchyNode{RelationType: "hierarchy", Children: []*HierarchyNode{}}
		if err := rows.Scan(&node.ID, &node.Name, &node.Type, &node.Status,
			&node.Latitude, &node.Longitude, &node.Capacity,
			&node.UsedCapacity, &node.ParentID); err != nil {
			return nil, err
		}
		if pp, ok := byChild[node.ID]; ok {
			node.ParentPort = pp.parent
			node.ChildPort = pp.child
		}
		nodes[node.ID] = node
		order = append(order, node)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	roots := []*HierarchyNode{}
	for _, node := range order {
		if node.ParentID != nil {
			if parent, ok := nodes[*node.ParentID]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}
	if rootID != "" {
		node, ok := nodes[rootID]
		if !ok {
			return []*HierarchyNode{}, nil
		}
		// Siklus terjangkau dari root = JSON sirkular legacy.
		// Telusuri DFS urutan children seperti JSON.stringify dan
		// catat jalur siklus pertama: simpul leluhur yang ditemui
		// lagi sebagai anak menutup lingkaran.
		type frame struct {
			node  *HierarchyNode
			index int // indeks di children induknya
		}
		var stack []frame
		inStack := map[string]int{}
		done := map[string]bool{}
		var walk func(n *HierarchyNode, index int) *HierarchyCycleError
		walk = func(n *HierarchyNode, index int) *HierarchyCycleError {
			inStack[n.ID] = len(stack)
			stack = append(stack, frame{n, index})
			defer func() {
				stack = stack[:len(stack)-1]
				delete(inStack, n.ID)
				done[n.ID] = true
			}()
			for i, child := range n.Children {
				if at, ok := inStack[child.ID]; ok {
					length := len(stack) - at
					first := i
					if length > 1 {
						first = stack[at+1].index
					}
					return &HierarchyCycleError{
						Length: length, FirstIndex: first, LastIndex: i}
				}
				if done[child.ID] {
					continue
				}
				if cycle := walk(child, i); cycle != nil {
					return cycle
				}
			}
			return nil
		}
		if cycle := walk(node, 0); cycle != nil {
			return nil, cycle
		}
		return []*HierarchyNode{node}, nil
	}
	return roots, nil
}

// SaveTestResult menyimpan riwayat; pemanggil menelan galatnya.
func (s *DevicesStore) SaveTestResult(ctx context.Context, row TestResultRow) error {
	if err := s.checkPool(); err != nil {
		return err
	}
	details := row.Details
	if details == nil {
		details = json.RawMessage(`{}`)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO device_test_results
		  (device_type, device_id, host, port, username, endpoint_tested,
		   mode, status, code, status_code, message, latency_ms, ok,
		   details, tested_by, tested_at)
		VALUES ($1, NULL, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
		        $13, NULL, $14)`,
		row.DeviceType, row.Host, row.Port, row.Username, row.EndpointTested,
		row.Mode, row.Status, row.Code, row.StatusCode, row.Message,
		row.LatencyMs, row.OK, details, row.TestedAt)
	return err
}

func newRelationID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
