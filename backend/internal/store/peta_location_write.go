package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 10 peta customer location + port mutasi 2 Jalur A, flag
// Next GO_PETA_LOCATION_WRITE literal "1" bawaan mati, guard
// map:manage, nol audit. Persis adapter legacy: getMapData
// gabungan Batch 8 (mapData sama) untuk cek ODP/port, pelanggan
// lokal map_customers vs override pelanggan pusat, selalu satu
// transaksi snapshot+mutasi+saveUndo+retensi 24 jam, undo
// camelCase (Q6). Cek port tidak atomik persis legacy (Q7).

type PetaLocationWriteStore struct {
	pool *pgxpool.Pool
	read *PetaReadStore
}

// NewPetaLocationWriteStore berbagi PetaReadStore (pool+router)
// agar data gabungan persis Batch 8.
func NewPetaLocationWriteStore(read *PetaReadStore) *PetaLocationWriteStore {
	return &PetaLocationWriteStore{pool: read.pool, read: read}
}

func petaConflict(msg string) error {
	return &PetaError{422, "CONFLICT", msg}
}

// --- snapshot baris penuh camelCase persis undo.ts ---

const mapCustomerCols = `id::text, name, customer_number, address, region,
	status, billing_status, package_plan, monthly_fee, optical_power,
	onu_serial, cpe_ssid, cpe_ip, cpe_hosts, latitude, longitude,
	odp_id, odp_port, created_at, updated_at`

func scanMapCustomerRow(scan func(...any) error) (*Obj, error) {
	var id, name, number, address, region, status, billing string
	var pkg, onu, ssid, ip, odpID *string
	var fee, hosts, odpPort *int
	var optical, lat, lng *float64
	var created, updated time.Time
	err := scan(&id, &name, &number, &address, &region, &status,
		&billing, &pkg, &fee, &optical, &onu, &ssid, &ip, &hosts,
		&lat, &lng, &odpID, &odpPort, &created, &updated)
	if err != nil {
		return nil, err
	}
	o := NewObj()
	o.Set("id", id)
	o.Set("name", name)
	o.Set("customerNumber", number)
	o.Set("address", address)
	o.Set("region", region)
	o.Set("status", status)
	o.Set("billingStatus", billing)
	o.Set("packagePlan", strPtrOrNil(pkg))
	o.Set("monthlyFee", intPtrOrNil(fee))
	o.Set("opticalPower", floatPtrOrNil(optical))
	o.Set("onuSerial", strPtrOrNil(onu))
	o.Set("cpeSsid", strPtrOrNil(ssid))
	o.Set("cpeIp", strPtrOrNil(ip))
	o.Set("cpeHosts", intPtrOrNil(hosts))
	o.Set("latitude", floatPtrOrNil(lat))
	o.Set("longitude", floatPtrOrNil(lng))
	o.Set("odpId", strPtrOrNil(odpID))
	o.Set("odpPort", intPtrOrNil(odpPort))
	o.Set("createdAt", fase1.FormatISOms(created))
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

const mapOverrideCols = `entity_type, entity_id, latitude, longitude,
	parent_device_id, parent_cleared, notes, odp_port, splitter_ratio,
	splitter_tap, odc_port, device_type, name, central_olt_id, hidden,
	updated_at`

func scanMapOverrideRow(scan func(...any) error) (*Obj, error) {
	var entityType, entityID string
	var lat, lng *float64
	var parent, notes, deviceType, name, centralOlt *string
	var parentCleared, hidden bool
	var odpPort, ratio, tap, odcPort *int
	var updated time.Time
	err := scan(&entityType, &entityID, &lat, &lng, &parent,
		&parentCleared, &notes, &odpPort, &ratio, &tap, &odcPort,
		&deviceType, &name, &centralOlt, &hidden, &updated)
	if err != nil {
		return nil, err
	}
	o := NewObj()
	o.Set("entityType", entityType)
	o.Set("entityId", entityID)
	o.Set("latitude", floatPtrOrNil(lat))
	o.Set("longitude", floatPtrOrNil(lng))
	o.Set("parentDeviceId", strPtrOrNil(parent))
	o.Set("parentCleared", parentCleared)
	o.Set("notes", strPtrOrNil(notes))
	o.Set("odpPort", intPtrOrNil(odpPort))
	o.Set("splitterRatio", intPtrOrNil(ratio))
	o.Set("splitterTap", intPtrOrNil(tap))
	o.Set("odcPort", intPtrOrNil(odcPort))
	o.Set("deviceType", strPtrOrNil(deviceType))
	o.Set("name", strPtrOrNil(name))
	o.Set("centralOltId", strPtrOrNil(centralOlt))
	o.Set("hidden", hidden)
	o.Set("updatedAt", fase1.FormatISOms(updated))
	return o, nil
}

func strPtrOrNil(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func intPtrOrNil(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func floatPtrOrNil(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

// saveUndoChange = saveUndo legacy satu change: hapus entri >24
// jam semua kind, INSERT label slice160 + changes jsonb.
func saveUndoChange(ctx context.Context, tx pgx.Tx, label, kind, id string,
	before *Obj, now time.Time) (string, error) {
	if _, err := tx.Exec(ctx,
		`DELETE FROM map_undo_entries WHERE created_at < $1`,
		now.Add(-24*time.Hour)); err != nil {
		return "", err
	}
	change := NewObj()
	change.Set("kind", kind)
	change.Set("id", id)
	if before == nil {
		change.Set("before", nil)
	} else {
		change.Set("before", before)
	}
	changes, _ := json.Marshal([]any{change})
	var undoID string
	err := tx.QueryRow(ctx, `
		INSERT INTO map_undo_entries (label, changes)
		VALUES ($1, $2::jsonb) RETURNING id::text`,
		slice160(label), string(changes)).Scan(&undoID)
	return undoID, err
}

// updateLocalCustomer = updateLocal legacy: snapshot -> update
// field + updated_at -> saveUndo, satu transaksi. Baris hilang di
// tengah: update 0 baris tetap undo+sukses persis legacy.
func (s *PetaLocationWriteStore) updateLocalCustomer(ctx context.Context,
	id, label string, sets []string, args []any, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var before *Obj
	row := tx.QueryRow(ctx,
		`SELECT `+mapCustomerCols+` FROM map_customers
		 WHERE id = $1::uuid LIMIT 1`, id)
	b, err := scanMapCustomerRow(row.Scan)
	if err != nil && !isNoRows(err) {
		return "", err
	}
	if err == nil {
		before = b
	}
	args = append(args, now, id)
	if _, err := tx.Exec(ctx,
		`UPDATE map_customers SET `+strings.Join(sets, ", ")+
			fmt.Sprintf(`, updated_at = $%d WHERE id = $%d::uuid`,
				len(args)-1, len(args)), args...); err != nil {
		return "", err
	}
	undoID, err := saveUndoChange(ctx, tx, label, "customer", id, before, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

// saveCustomerOverride = saveOverride legacy: snapshot override ->
// upsert field (kolom lain utuh) + updated_at -> saveUndo.
func (s *PetaLocationWriteStore) saveCustomerOverride(ctx context.Context,
	id, label string, cols []string, args []any, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var before *Obj
	row := tx.QueryRow(ctx,
		`SELECT `+mapOverrideCols+` FROM map_overrides
		 WHERE entity_type = 'customer' AND entity_id = $1 LIMIT 1`, id)
	b, err := scanMapOverrideRow(row.Scan)
	if err != nil && !isNoRows(err) {
		return "", err
	}
	if err == nil {
		before = b
	}
	insertCols := []string{"entity_type", "entity_id"}
	insertVals := []string{"'customer'", "$1"}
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
	undoID, err := saveUndoChange(ctx, tx, label, "override",
		"customer:"+id, before, now)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return undoID, nil
}

// assertCentralCustomer = assertCentral legacy: id wajib ada di
// dataset pusat customers; error baca naik mentah (500 generik).
func (s *PetaLocationWriteStore) assertCentralCustomer(ctx context.Context, id string) error {
	customers, err := s.read.centralCustomers(ctx)
	if err != nil {
		return err
	}
	for _, c := range customers {
		if c.id == id {
			return nil
		}
	}
	return errPetaCustomerNotFound
}

func mergedList(data *Obj, key string) []*Obj {
	v, _ := data.Get(key)
	list, _ := v.([]*Obj)
	return list
}

func findMerged(list []*Obj, id string) *Obj {
	for _, o := range list {
		if objStr(o, "id") == id {
			return o
		}
	}
	return nil
}

// UpdatePetaCustomerLocation = adapter.updateCustomerLocation.
func (s *PetaLocationWriteStore) UpdatePetaCustomerLocation(ctx context.Context,
	id string, latitude, longitude float64, odpID *string, now time.Time) (string, error) {
	moved := false
	if odpID != nil {
		data, err := s.read.mapData(ctx)
		if err != nil {
			return "", err
		}
		target := findMerged(mergedList(data, "devices"), *odpID)
		if target == nil {
			return "", errPetaDeviceNotFound
		}
		if t := objStr(target, "type"); t != "odp" && t != "odc" {
			return "", petaConflict(
				"Pelanggan hanya bisa disambung ke ODP atau ODC.")
		}
		// Pindah ODP: port lama tidak berlaku; pelanggan absen di
		// gabungan pun dianggap pindah persis legacy.
		child := findMerged(mergedList(data, "customers"), id)
		var currentOdp any
		if child != nil {
			currentOdp, _ = child.Get("odpId")
		}
		moved = currentOdp == nil || JSString(currentOdp) != *odpID
	}
	label := "Geser titik pelanggan"
	if odpID != nil {
		label = "Hubungkan pelanggan ke ODP"
	}
	local, err := s.read.isLocalCustomer(ctx, id)
	if err != nil {
		return "", err
	}
	if local {
		sets := []string{"latitude = $1", "longitude = $2"}
		args := []any{latitude, longitude}
		if odpID != nil {
			args = append(args, *odpID)
			sets = append(sets, fmt.Sprintf("odp_id = $%d", len(args)))
			if moved {
				sets = append(sets, "odp_port = NULL")
			}
		}
		return s.updateLocalCustomer(ctx, id, label, sets, args, now)
	}
	if err := s.assertCentralCustomer(ctx, id); err != nil {
		return "", err
	}
	cols := []string{"latitude", "longitude"}
	args := []any{latitude, longitude}
	if odpID != nil {
		cols = append(cols, "parent_device_id")
		args = append(args, *odpID)
		if moved {
			cols = append(cols, "odp_port")
			args = append(args, nil)
		}
	}
	return s.saveCustomerOverride(ctx, id, label, cols, args, now)
}

// SetPetaCustomerPort = adapter.setParentPort("customer",…).
func (s *PetaLocationWriteStore) SetPetaCustomerPort(ctx context.Context,
	id string, port *int, now time.Time) (string, error) {
	data, err := s.read.mapData(ctx)
	if err != nil {
		return "", err
	}
	customers := mergedList(data, "customers")
	child := findMerged(customers, id)
	if child == nil {
		return "", errPetaCustomerNotFound
	}
	var parent *Obj
	if odpRaw, _ := child.Get("odpId"); odpRaw != nil {
		parentID := JSString(odpRaw)
		for _, d := range mergedList(data, "devices") {
			if objStr(d, "id") == parentID {
				if t := objStr(d, "type"); t == "odc" || t == "odp" {
					parent = d
				}
				break
			}
		}
	}
	if port != nil {
		if parent == nil {
			return "", petaConflict(
				"Hubungkan pelanggan ke ODP/ODC dulu sebelum memilih port.")
		}
		ports := customerPortCount(parent)
		if *port > ports {
			return "", petaConflict(fmt.Sprintf(
				"Port %d melebihi jumlah port %s (%d port).",
				*port, objStr(parent, "name"), ports))
		}
		for _, sib := range customers {
			if objStr(sib, "id") == id {
				continue
			}
			sibOdp, _ := sib.Get("odpId")
			if sibOdp == nil || JSString(sibOdp) != objStr(parent, "id") {
				continue
			}
			if p, ok := mergedInt(sib, "odpPort"); ok && p == *port {
				return "", &PetaError{409, "CONFLICT", fmt.Sprintf(
					"Port %d sudah dipakai %s. Lepas dulu port itu.",
					*port, objStr(sib, "name"))}
			}
		}
	}
	label := "Lepas port " + objStr(child, "name")
	if port != nil {
		label = fmt.Sprintf("Pasang %s di port %d %s",
			objStr(child, "name"), *port, objStr(parent, "name"))
	}
	local, err := s.read.isLocalCustomer(ctx, id)
	if err != nil {
		return "", err
	}
	var portArg any
	if port != nil {
		portArg = *port
	}
	if local {
		return s.updateLocalCustomer(ctx, id, label,
			[]string{"odp_port = $1"}, []any{portArg}, now)
	}
	return s.saveCustomerOverride(ctx, id, label,
		[]string{"odp_port"}, []any{portArg}, now)
}

// customerPortCount = loss-budget legacy: ODC capacity, ODP
// splitterRatio ?? capacity, absen = 0.
func customerPortCount(d *Obj) int {
	if objStr(d, "type") == "odc" {
		n, _ := mergedInt(d, "capacity")
		return n
	}
	if n, ok := mergedInt(d, "splitterRatio"); ok {
		return n
	}
	n, _ := mergedInt(d, "capacity")
	return n
}

// mergedInt membaca field angka gabungan (int, *int, float64).
func mergedInt(o *Obj, key string) (int, bool) {
	v, ok := o.Get(key)
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case int:
		return n, true
	case *int:
		if n == nil {
			return 0, false
		}
		return *n, true
	case float64:
		return int(n), true
	case int64:
		return int(n), true
	}
	return 0, false
}
