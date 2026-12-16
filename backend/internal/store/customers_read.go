package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/fase1"
)

// Batch 6 customers baca 15 GET Jalur A. Keputusan koordinator:
// tetap 15 endpoint termasuk GET sync-billing-names yang MENULIS
// (paritas persis legacy: tanpa audit, api-key read bisa memicu;
// Q blocker flag wajib ditegaskan pengguna) dan GET capture yang
// menulis audit fail-open persis. Izin: 11 sesi-saja, 3 cpe:manage,
// 1 system:manage (handler). Kontrak GET /api/customers gateway
// tidak berubah: field mentah (billingStatus kolom, bukan efektif),
// urutan name ASC (+tiebreak id tercatat), phones utama dulu.
// Error DB naik ke handler -> 500 generik se-bentuk endpoint, pesan
// DB tidak bocor (Q tercatat). Bug legacy ditiru: join ONU geocoded
// tanpa batas (baris dobel bila >1 ONU), onuDetails hanya bila
// serialNumber truthy, forceMock diabaikan, billing efektif vs
// mentah berbeda per endpoint. PII tidak pernah dicatat di log.

type CustomersReadStore struct {
	pool *pgxpool.Pool
}

func NewCustomersReadStore(pool *pgxpool.Pool) *CustomersReadStore {
	return &CustomersReadStore{pool: pool}
}

// custPhonesSQL sama persis customer-phones.ts (+tiebreak phone, PK).
const custPhonesSQL = `coalesce((select array_agg(bp.phone order by bp.role = 'member', bp.created_at, bp.phone)
	from bot_phones bp where bp.customer_id = c.id), '{}')`

// custEffectiveBillingSQL sama persis customer-isolir.ts.
const custEffectiveBillingSQL = `case when coalesce(c.isolir_router, c.billing_status = 'isolir')
	then 'isolir' else 'lunas' end`

// --- GET /api/customers (kontrak gateway) ---

type CustomerListItem struct {
	ID              string
	Name            string
	PPPoEUsername   string
	Phones          []string
	RouterID        string
	Address         *string
	BillingStatus   string // kolom mentah, BUKAN efektif (kontrak gateway)
	OpticalPowerDbm *float64
	IsOnline        bool
	Latitude        *float64
	Longitude       *float64
	ODPName         *string
}

func (s *CustomersReadStore) ListCustomers(ctx context.Context) ([]CustomerListItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username, `+custPhonesSQL+`,
			c.router_id::text, c.address, c.billing_status,
			c.optical_power::float8, c.is_online,
			c.latitude::float8, c.longitude::float8, c.odp_name
		FROM customers c
		ORDER BY c.name ASC, c.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []CustomerListItem{}
	for rows.Next() {
		var it CustomerListItem
		if err := rows.Scan(&it.ID, &it.Name, &it.PPPoEUsername, &it.Phones,
			&it.RouterID, &it.Address, &it.BillingStatus,
			&it.OpticalPowerDbm, &it.IsOnline, &it.Latitude, &it.Longitude,
			&it.ODPName); err != nil {
			return nil, err
		}
		if it.Phones == nil {
			it.Phones = []string{}
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// --- GET /api/customers/geocoded (+ cabang ?geocoded=true) ---

type GeocodedQuery struct {
	Status        string
	ODP           string
	Region        string
	Search        string
	Q             string
	RouterID      string
	BillingStatus string
	OpticalStatus string
	Limit         int
	Offset        int
}

func DefaultGeocodedQuery() GeocodedQuery {
	return GeocodedQuery{Status: "all", BillingStatus: "all",
		OpticalStatus: "all", Limit: 500, Offset: 0}
}

type GeocodedOnuDetails struct {
	SerialNumber *string
	PonIndex     *int
	OnuIndex     *int
	OpticalLevel *float64
}

type GeocodedItem struct {
	ID            string
	Name          string
	PPPoEUsername string
	RouterID      string
	RouterName    *string
	Address       *string
	Latitude      float64
	Longitude     float64
	ODPName       *string
	BillingStatus string // efektif
	OpticalPower  *float64
	IsOnline      bool
	LastUpdatedAt time.Time
	OnuDetails    *GeocodedOnuDetails
}

type GeocodedSummary struct {
	TotalGeocoded    int
	OnlineCount      int
	OfflineCount     int
	WeakOpticalCount int
	IsolirCount      int
	FilteredCount    int
	Limit            int
	Offset           int
}

type GeocodedResult struct {
	Items   []GeocodedItem
	Summary GeocodedSummary
}

func (s *CustomersReadStore) GeocodedCustomers(ctx context.Context, q GeocodedQuery) (*GeocodedResult, error) {
	// Left join olt_onus tanpa batas persis legacy: pelanggan >1 ONU
	// muncul dobel (bug ditiru, Q9). Tiebreak id tercatat.
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username, c.router_id::text,
			r.name, c.address, c.latitude::float8, c.longitude::float8,
			c.odp_name, `+custEffectiveBillingSQL+`, c.optical_power::float8,
			c.is_online, c.last_updated_at,
			o.serial_number, o.pon_index, o.onu_index, o.rx_power::float8
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		LEFT JOIN olt_onus o ON o.customer_id = c.id
		WHERE c.latitude IS NOT NULL AND c.longitude IS NOT NULL
		ORDER BY c.name ASC, c.id ASC, o.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []GeocodedItem{}
	for rows.Next() {
		var it GeocodedItem
		var serial *string
		var pon, onu *int
		var rx *float64
		if err := rows.Scan(&it.ID, &it.Name, &it.PPPoEUsername, &it.RouterID,
			&it.RouterName, &it.Address, &it.Latitude, &it.Longitude,
			&it.ODPName, &it.BillingStatus, &it.OpticalPower, &it.IsOnline,
			&it.LastUpdatedAt, &serial, &pon, &onu, &rx); err != nil {
			return nil, err
		}
		if it.BillingStatus == "" {
			it.BillingStatus = "lunas"
		}
		// Legacy: onuDetails hanya bila onuSerial truthy.
		if serial != nil && *serial != "" {
			it.OnuDetails = &GeocodedOnuDetails{serial, pon, onu, rx}
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	filtered, summary := applyGeocodedFilters(items, q)
	return &GeocodedResult{Items: filtered, Summary: summary}, nil
}

// applyGeocodedFilters = applyCustomerQueryFilters legacy (filter +
// paginasi di memori). Parameter viewport/bbox tidak pernah sampai
// service dari route, jadi bounds tidak ada di sini (Q8 paritas).
func applyGeocodedFilters(items []GeocodedItem, q GeocodedQuery) ([]GeocodedItem, GeocodedSummary) {
	summary := GeocodedSummary{TotalGeocoded: len(items)}
	for _, c := range items {
		if c.IsOnline {
			summary.OnlineCount++
		}
		if c.OpticalPower != nil && *c.OpticalPower <= -24.5 {
			summary.WeakOpticalCount++
		}
		if c.BillingStatus == "isolir" {
			summary.IsolirCount++
		}
	}
	summary.OfflineCount = summary.TotalGeocoded - summary.OnlineCount

	filtered := items
	keep := func(pred func(GeocodedItem) bool) {
		out := make([]GeocodedItem, 0, len(filtered))
		for _, c := range filtered {
			if pred(c) {
				out = append(out, c)
			}
		}
		filtered = out
	}
	if q.Status != "" && q.Status != "all" {
		switch q.Status {
		case "online":
			keep(func(c GeocodedItem) bool { return c.IsOnline })
		case "offline":
			keep(func(c GeocodedItem) bool { return !c.IsOnline })
		case "weak":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower <= -24.5
			})
		case "warning":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower > -24.5 && *c.OpticalPower <= -23.0
			})
		case "normal":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower > -23.0
			})
		case "isolir":
			keep(func(c GeocodedItem) bool { return c.BillingStatus == "isolir" })
		case "geocoded":
			keep(func(c GeocodedItem) bool { return true })
		}
	}
	if q.BillingStatus != "" && q.BillingStatus != "all" {
		keep(func(c GeocodedItem) bool { return c.BillingStatus == q.BillingStatus })
	}
	if q.OpticalStatus != "" && q.OpticalStatus != "all" {
		switch q.OpticalStatus {
		case "critical":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower <= -24.5
			})
		case "warning":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower > -24.5 && *c.OpticalPower <= -23.0
			})
		case "normal":
			keep(func(c GeocodedItem) bool {
				return c.OpticalPower != nil && *c.OpticalPower > -23.0
			})
		}
	}
	effectiveODP := strings.ToLower(fase1.JSTrim(firstNonEmpty(q.ODP, q.Region)))
	if effectiveODP != "" {
		keep(func(c GeocodedItem) bool {
			return c.ODPName != nil &&
				strings.Contains(strings.ToLower(*c.ODPName), effectiveODP)
		})
	}
	effectiveSearch := strings.ToLower(fase1.JSTrim(firstNonEmpty(q.Search, q.Q)))
	if effectiveSearch != "" {
		keep(func(c GeocodedItem) bool {
			return strings.Contains(strings.ToLower(c.Name), effectiveSearch) ||
				strings.Contains(strings.ToLower(c.PPPoEUsername), effectiveSearch) ||
				(c.Address != nil &&
					strings.Contains(strings.ToLower(*c.Address), effectiveSearch))
		})
	}
	if q.RouterID != "" {
		keep(func(c GeocodedItem) bool { return c.RouterID == q.RouterID })
	}
	summary.FilteredCount = len(filtered)
	summary.Limit = q.Limit
	summary.Offset = q.Offset
	if q.Offset >= len(filtered) {
		return []GeocodedItem{}, summary
	}
	end := q.Offset + q.Limit
	if end > len(filtered) {
		end = len(filtered)
	}
	return filtered[q.Offset:end], summary
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// --- GET /api/customers/{id} + /detail (kembar) ---

var looseUUIDRe = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type CustomerDetailOnu struct {
	ID           *string
	SerialNumber *string
	PonIndex     *int
	OnuIndex     *int
	OpticalLevel *float64
	TxPower      *float64
	Attenuation  *float64
	Status       *string
	Model        *string
	OltID        *string
	OltName      *string
}

type CustomerDetail struct {
	ID            string
	Name          string
	PPPoEUsername string
	Phones        []string
	RouterID      string
	RouterName    *string
	Address       *string
	Latitude      *float64
	Longitude     *float64
	ODPName       *string
	BillingStatus string // efektif
	OpticalPower  *float64
	IsOnline      bool
	LastUpdatedAt time.Time
	OnuDetails    *CustomerDetailOnu
}

// CustomerMapDetail: id UUID cocok id ATAU pppoe_username, selain itu
// pppoe saja. forceMock legacy diabaikan service (tidak diteruskan).
// nil,nil = tidak ketemu. Tiebreak customers.id, olt_onus.id tercatat
// (legacy limit 1 tanpa order).
func (s *CustomersReadStore) CustomerMapDetail(ctx context.Context, id string) (*CustomerDetail, error) {
	cond := `c.pppoe_username = $1`
	args := []any{id}
	if looseUUIDRe.MatchString(id) {
		cond = `(c.id = $1::uuid OR c.pppoe_username = $2)`
		args = []any{id, id}
	}
	var d CustomerDetail
	var onu CustomerDetailOnu
	err := s.pool.QueryRow(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username, `+custPhonesSQL+`,
			c.router_id::text, r.name, c.address,
			c.latitude::float8, c.longitude::float8, c.odp_name,
			`+custEffectiveBillingSQL+`, c.optical_power::float8, c.is_online,
			c.last_updated_at,
			o.id::text, o.serial_number, o.pon_index, o.onu_index,
			o.rx_power::float8, o.tx_power::float8, o.attenuation::float8,
			o.status, o.model, o.olt_id::text, ol.name
		FROM customers c
		LEFT JOIN routers r ON r.id = c.router_id
		LEFT JOIN olt_onus o ON o.customer_id = c.id
		LEFT JOIN olts ol ON ol.id = o.olt_id
		WHERE `+cond+`
		ORDER BY c.id ASC, o.id ASC
		LIMIT 1`, args...).Scan(
		&d.ID, &d.Name, &d.PPPoEUsername, &d.Phones, &d.RouterID,
		&d.RouterName, &d.Address, &d.Latitude, &d.Longitude, &d.ODPName,
		&d.BillingStatus, &d.OpticalPower, &d.IsOnline, &d.LastUpdatedAt,
		&onu.ID, &onu.SerialNumber, &onu.PonIndex, &onu.OnuIndex,
		&onu.OpticalLevel, &onu.TxPower, &onu.Attenuation, &onu.Status,
		&onu.Model, &onu.OltID, &onu.OltName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if d.Phones == nil {
		d.Phones = []string{}
	}
	if d.BillingStatus == "" {
		d.BillingStatus = "lunas"
	}
	if onu.SerialNumber != nil && *onu.SerialNumber != "" {
		d.OnuDetails = &onu
	}
	return &d, nil
}

// --- GET /api/customers/{id}/location ---

type CustomerCoordinates struct {
	ID            string
	Name          string
	PPPoEUsername string
	Latitude      *float64
	Longitude     *float64
	ODPName       *string
	Address       *string
}

// CustomerCoordinates: hanya customers.id persis. Id non-UUID
// menabrak cast uuid -> error DB (legacy 500 bocor; Go 500 generik
// se-bentuk, Q tercatat). nil,nil = tidak ketemu.
func (s *CustomersReadStore) CustomerCoordinates(ctx context.Context, id string) (*CustomerCoordinates, error) {
	var c CustomerCoordinates
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, pppoe_username, latitude::float8,
			longitude::float8, odp_name, address
		FROM customers WHERE id = $1::uuid LIMIT 1`, id).Scan(
		&c.ID, &c.Name, &c.PPPoEUsername, &c.Latitude, &c.Longitude,
		&c.ODPName, &c.Address)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// --- GET /api/customers/{id}/onu ---

type CustomerOnu struct {
	ID            string
	Model         *string
	OltID         string
	OltName       string
	PonIndex      int
	OnuIndex      int
	Description   *string
	SerialNumber  *string
	CustomerID    *string
	CustomerName  *string
	PPPoEUsername *string
	RxPower       *float64
	TxPower       *float64
	Attenuation   *float64
	Status        string
	CapturedAt    time.Time
	OfflineSince  *time.Time
	IsWeak        bool
}

// CustomerOnu: baris olt_onus pertama pelanggan (tiebreak id
// tercatat), inner join olts. nil,nil = data:null 200 legacy.
func (s *CustomersReadStore) CustomerOnu(ctx context.Context, customerID string) (*CustomerOnu, error) {
	var o CustomerOnu
	err := s.pool.QueryRow(ctx, `
		SELECT o.id::text, o.model, o.olt_id::text, ol.name, o.pon_index,
			o.onu_index, o.description, o.serial_number,
			o.customer_id::text, c.name, c.pppoe_username,
			o.rx_power::float8, o.tx_power::float8, o.attenuation::float8,
			o.status, o.captured_at, o.offline_since,
			coalesce(o.rx_power < -27, false)
		FROM olt_onus o
		LEFT JOIN customers c ON c.id = o.customer_id
		INNER JOIN olts ol ON ol.id = o.olt_id
		WHERE o.customer_id = $1::uuid
		ORDER BY o.id ASC
		LIMIT 1`, customerID).Scan(
		&o.ID, &o.Model, &o.OltID, &o.OltName, &o.PonIndex, &o.OnuIndex,
		&o.Description, &o.SerialNumber, &o.CustomerID, &o.CustomerName,
		&o.PPPoEUsername, &o.RxPower, &o.TxPower, &o.Attenuation, &o.Status,
		&o.CapturedAt, &o.OfflineSince, &o.IsWeak)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// --- GET /api/customers/{id}/bot-access (cpe:manage) ---

type BotPhone struct {
	Phone string
	Role  string
}

func (s *CustomersReadStore) ListBotPhones(ctx context.Context, customerID string) ([]BotPhone, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT phone, role FROM bot_phones
		WHERE customer_id = $1::uuid
		ORDER BY created_at ASC, phone ASC`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BotPhone{}
	for rows.Next() {
		var p BotPhone
		if err := rows.Scan(&p.Phone, &p.Role); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- GET /api/customers/{id}/cpe/hosts + /cpe/tasks (cpe:manage) ---

// CpeHosts: payload.hosts task list_hosts sukses terakhir, JSON
// mentah apa adanya (Q12 pass-through). Tanpa validasi id legacy:
// non-UUID menabrak cast -> error. hosts falsy/absen -> [].
func (s *CustomersReadStore) CpeHosts(ctx context.Context, customerID string) (json.RawMessage, error) {
	var payload []byte
	err := s.pool.QueryRow(ctx, `
		SELECT payload FROM cpe_tasks
		WHERE customer_id = $1::uuid AND action = 'list_hosts'
			AND status = 'success'
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, customerID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return json.RawMessage(`[]`), nil
	}
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(payload, &obj); err != nil {
		return json.RawMessage(`[]`), nil
	}
	hosts, ok := obj["hosts"]
	if !ok || isJSONFalsy(hosts) {
		return json.RawMessage(`[]`), nil
	}
	return hosts, nil
}

func isJSONFalsy(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "null", "false", "0", `""`:
		return true
	}
	return false
}

type CpeTask struct {
	ID        string
	Action    string
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (s *CustomersReadStore) CpeTasks(ctx context.Context, customerID string) ([]CpeTask, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, action, status, created_at, updated_at
		FROM cpe_tasks
		WHERE customer_id = $1::uuid
		ORDER BY created_at DESC, id DESC
		LIMIT 10`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CpeTask{}
	for rows.Next() {
		var t CpeTask
		if err := rows.Scan(&t.ID, &t.Action, &t.Status, &t.CreatedAt,
			&t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- GET /api/customers/{id}/capture (system:manage, menulis audit) ---

type CaptureItem struct {
	ID              string
	CustomerID      string
	CustomerIP      string
	DurationSeconds int
	StartedAt       time.Time
	EndedAt         time.Time
	TotalBytes      int64
	TotalPackets    int
	FlowCount       int
	TopApp          string
	RecordedBy      string
	Flows           json.RawMessage
}

// CaptureHistory: audit INSERT tepat 1 percobaan SEBELUM membaca,
// kegagalan ditelan (fail-open persis legacy, Q2), lalu histori 50.
// Id non-UUID: audit gagal ditelan, baca menabrak cast -> error.
func (s *CustomersReadStore) CaptureHistory(ctx context.Context, actorID, customerID string) ([]CaptureItem, error) {
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO browsing_access_audit (user_id, customer_id, reason)
		VALUES ($1, $2::uuid, $3)`,
		actorID, customerID,
		"Melihat riwayat tangkapan inspeksi trafik pelanggan")
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, customer_id::text, customer_ip, duration_seconds,
			started_at, ended_at, total_bytes, total_packets, flow_count,
			top_app, recorded_by, flows
		FROM customer_traffic_captures
		WHERE customer_id = $1::uuid
		ORDER BY started_at DESC, id DESC
		LIMIT 50`, customerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CaptureItem{}
	for rows.Next() {
		var it CaptureItem
		var topApp *string
		var flows []byte
		if err := rows.Scan(&it.ID, &it.CustomerID, &it.CustomerIP,
			&it.DurationSeconds, &it.StartedAt, &it.EndedAt, &it.TotalBytes,
			&it.TotalPackets, &it.FlowCount, &topApp, &it.RecordedBy,
			&flows); err != nil {
			return nil, err
		}
		it.TopApp = "Umum"
		if topApp != nil {
			it.TopApp = *topApp
		}
		if len(flows) == 0 {
			flows = []byte(`[]`)
		}
		it.Flows = json.RawMessage(flows)
		out = append(out, it)
	}
	return out, rows.Err()
}

// --- GET /api/customers/sync-billing-names (MENULIS, paritas) ---

type SyncUnmatched struct {
	ID            string
	PPPoEUsername string
	CurrentName   string
}

type SyncUpdated struct {
	ID            string
	PPPoEUsername string
	OldName       string
	NewName       string
	BillingStatus string // efektif (router dulu)
}

type SyncNamesResult struct {
	TotalCustomers   int
	MatchedCount     int
	UpdatedCount     int
	Unmatched        []SyncUnmatched
	UpdatedCustomers []SyncUpdated
}

// SyncBillingNames = syncCustomerNamesFromBilling({pullFresh:false})
// persis: baca seluruh customers + runsnet_customers, cocokkan
// pppoe sebelum '@' (trim) ke cust_id, UPDATE name+billing_status+
// last_updated_at per baris berurutan tanpa transaksi/audit. Error
// update menghentikan di tengah (tulisan sebelumnya tetap, legacy
// sama). Urutan legacy tanpa ORDER BY; tiebreak id tercatat.
func (s *CustomersReadStore) SyncBillingNames(ctx context.Context, now time.Time) (*SyncNamesResult, error) {
	type cust struct {
		id, name, pppoe, billing string
		isolirRouter             *bool
	}
	custRows, err := s.pool.Query(ctx, `
		SELECT id::text, name, pppoe_username, billing_status, isolir_router
		FROM customers ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	var custs []cust
	for custRows.Next() {
		var c cust
		if err := custRows.Scan(&c.id, &c.name, &c.pppoe, &c.billing,
			&c.isolirRouter); err != nil {
			custRows.Close()
			return nil, err
		}
		custs = append(custs, c)
	}
	custRows.Close()
	if err := custRows.Err(); err != nil {
		return nil, err
	}

	type runsnet struct{ name, status string }
	runsnetMap := map[string]runsnet{}
	rnRows, err := s.pool.Query(ctx,
		`SELECT cust_id, name, status FROM runsnet_customers ORDER BY cust_id ASC`)
	if err != nil {
		return nil, err
	}
	for rnRows.Next() {
		var custID string
		var rc runsnet
		if err := rnRows.Scan(&custID, &rc.name, &rc.status); err != nil {
			rnRows.Close()
			return nil, err
		}
		runsnetMap[custID] = rc
	}
	rnRows.Close()
	if err := rnRows.Err(); err != nil {
		return nil, err
	}

	res := &SyncNamesResult{
		TotalCustomers:   len(custs),
		Unmatched:        []SyncUnmatched{},
		UpdatedCustomers: []SyncUpdated{},
	}
	for _, c := range custs {
		extracted := c.pppoe
		if i := strings.Index(extracted, "@"); i >= 0 {
			extracted = extracted[:i]
		}
		extracted = fase1.JSTrim(extracted)
		matched, ok := runsnetMap[extracted]
		if !ok || matched.name == "" {
			res.Unmatched = append(res.Unmatched,
				SyncUnmatched{c.id, c.pppoe, c.name})
			continue
		}
		res.MatchedCount++
		newStatus := "lunas"
		if strings.ToLower(matched.status) == "isolir" {
			newStatus = "isolir"
		}
		shown := newStatus
		if c.isolirRouter != nil {
			if *c.isolirRouter {
				shown = "isolir"
			} else {
				shown = "lunas"
			}
		}
		if c.name != matched.name || c.billing != newStatus {
			if _, err := s.pool.Exec(ctx, `
				UPDATE customers
				SET name = $2, billing_status = $3, last_updated_at = $4
				WHERE id = $1::uuid`,
				c.id, matched.name, newStatus, now); err != nil {
				return nil, err
			}
			res.UpdatedCount++
			res.UpdatedCustomers = append(res.UpdatedCustomers,
				SyncUpdated{c.id, c.pppoe, c.name, matched.name, shown})
		} else {
			res.UpdatedCustomers = append(res.UpdatedCustomers,
				SyncUpdated{c.id, c.pppoe, c.name, c.name, shown})
		}
	}
	return res, nil
}

// --- customerExists (traffic/evidence/incident-series) ---

type CustomerRef struct {
	ID            string
	RouterID      string
	PPPoEUsername string
}

// CustomerExists nil,nil = tidak ada (404 legacy).
func (s *CustomersReadStore) CustomerExists(ctx context.Context, id string) (*CustomerRef, error) {
	var ref CustomerRef
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, router_id::text, pppoe_username
		FROM customers WHERE id = $1::uuid LIMIT 1`, id).Scan(
		&ref.ID, &ref.RouterID, &ref.PPPoEUsername)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}
