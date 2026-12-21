package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/collector"
)

// Batch 16 jaringan baca 24 GET Jalur A: query DB + transport
// hidup HSGQ HTTP legacy. Kolom publik saja untuk respons;
// password_enc hanya dibaca jalur kredensial perangkat
// server-side (dekripsi collector existing) dan tidak pernah
// masuk DTO respons/log. Mesin existing dipakai ulang:
// DevicesStore (list/status), routerproxy (MikroTik, di
// handler), klien CPE GenieACS (di handler), poller OLT
// pengisi tabel. Urutan legacy tanpa ORDER BY dipertahankan
// apa adanya (resources, router aktif onu-changes, stale,
// critical-optics rx saja, tasks created_at saja) — Q6.

type NetworkReadStore struct {
	pool    *pgxpool.Pool
	secret  string
	devices *DevicesStore
	// HSGQHTTP klien HTTP OLT legacy; tes mengisinya.
	HSGQHTTP *http.Client
}

func NewNetworkReadStore(pool *pgxpool.Pool, deviceSecret string) *NetworkReadStore {
	return &NetworkReadStore{pool: pool, secret: deviceSecret,
		devices: NewDevicesStore(pool)}
}

func (s *NetworkReadStore) checkPool() error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	return nil
}

// ListDevices/DevicesStatus: mesin Batch 4 persis (tiebreak
// name,id + latest-test id DESC tercatat Batch 4).
func (s *NetworkReadStore) ListDevices(ctx context.Context) ([]RouterDevice, []OltDevice, error) {
	return s.devices.ListDevices(ctx)
}

func (s *NetworkReadStore) DevicesStatus(ctx context.Context, now time.Time) (*DevicesStatus, error) {
	return s.devices.DevicesStatus(ctx, now)
}

type RouterPublic struct {
	ID         string
	Name       string
	Host       string
	Username   string
	Protocol   string
	Status     string
	LastSeenAt *time.Time
	CreatedAt  time.Time
}

func (s *NetworkReadStore) RouterByID(ctx context.Context, id string) (*RouterPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var r RouterPublic
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, host, username, protocol, status,
		       last_seen_at, created_at
		FROM routers WHERE id = $1::uuid`, id).Scan(
		&r.ID, &r.Name, &r.Host, &r.Username, &r.Protocol, &r.Status,
		&r.LastSeenAt, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

type OltPublic struct {
	ID         string
	Name       string
	Host       string
	Brand      string
	Driver     string
	Username   string
	Status     string
	LastSeenAt *time.Time
	CreatedAt  time.Time
}

func (s *NetworkReadStore) OltByID(ctx context.Context, id string) (*OltPublic, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var o OltPublic
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, host, brand, driver, username, status,
		       last_seen_at, created_at
		FROM olts WHERE id = $1::uuid`, id).Scan(
		&o.ID, &o.Name, &o.Host, &o.Brand, &o.Driver, &o.Username,
		&o.Status, &o.LastSeenAt, &o.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// RouterCredsState: ada + status + kredensial bisa didekripsi
// dan host lolos sanitasi dasar. Legacy: konstruksi klien /
// dekripsi gagal = error naik 500 sebelum baca perangkat
// (pppoe/queues/service), sedangkan gagal baca perangkat
// pppoe ditelan []. Nilai sandi tidak dikembalikan.
type RouterCredsState struct {
	Exists  bool
	Status  string
	CredsOK bool
}

func (s *NetworkReadStore) RouterCredsState(ctx context.Context, id string) (RouterCredsState, error) {
	if err := s.checkPool(); err != nil {
		return RouterCredsState{}, err
	}
	var host, passwordEnc, status string
	err := s.pool.QueryRow(ctx, `
		SELECT host, password_enc, status FROM routers WHERE id = $1::uuid`,
		id).Scan(&host, &passwordEnc, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return RouterCredsState{}, nil
	}
	if err != nil {
		return RouterCredsState{}, err
	}
	st := RouterCredsState{Exists: true, Status: status}
	if _, err := collector.BaseURLFromHost(host); err != nil {
		return st, nil
	}
	if _, err := collector.DecryptCredential(passwordEnc, s.secret); err != nil {
		return st, nil
	}
	st.CredsOK = true
	return st, nil
}

type PppoeCustomer struct {
	Name     string
	Username string
	Address  *string
}

func (s *NetworkReadStore) PppoeCustomers(ctx context.Context) ([]PppoeCustomer, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT name, pppoe_username, address FROM customers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PppoeCustomer{}
	for rows.Next() {
		var c PppoeCustomer
		if err := rows.Scan(&c.Name, &c.Username, &c.Address); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type ResourceRouter struct {
	ID       string
	Name     string
	Host     string
	Protocol string
	Status   string
}

// ResourceRouters: legacy tanpa ORDER BY.
func (s *NetworkReadStore) ResourceRouters(ctx context.Context) ([]ResourceRouter, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, name, host, protocol, status FROM routers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResourceRouter{}
	for rows.Next() {
		var r ResourceRouter
		if err := rows.Scan(&r.ID, &r.Name, &r.Host, &r.Protocol, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestTrafficMbps: sampel traffic_samples terbaru router;
// ok=false bila tidak ada baris.
func (s *NetworkReadStore) LatestTrafficMbps(ctx context.Context, routerID string) (rx, tx float64, ok bool, err error) {
	if err := s.checkPool(); err != nil {
		return 0, 0, false, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT rx_mbps, tx_mbps FROM traffic_samples
		WHERE router_id = $1::uuid ORDER BY sampled_at DESC LIMIT 1`,
		routerID).Scan(&rx, &tx)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	return rx, tx, true, nil
}

// ActiveRouterIDs: legacy tanpa ORDER BY (berurutan dibaca).
func (s *NetworkReadStore) ActiveRouterIDs(ctx context.Context) ([]string, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text FROM routers WHERE status = 'aktif'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// --- ONU DB ---

type OnuRow struct {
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
	PppoeUsername *string
	RxPower       *float64
	TxPower       *float64
	Attenuation   *float64
	Status        string
	CapturedAt    time.Time
	OfflineSince  *time.Time
	IsWeak        bool
}

const onuColumnsSQL = `
	o.id::text, o.model, o.olt_id::text, olts.name, o.pon_index,
	o.onu_index, o.description, o.serial_number,
	o.customer_id::text, c.name, c.pppoe_username,
	o.rx_power::float8, o.tx_power::float8, o.attenuation::float8,
	o.status, o.captured_at, o.offline_since,
	coalesce(o.rx_power < -27, false)`

func scanOnu(rows pgx.Rows) (OnuRow, error) {
	var o OnuRow
	err := rows.Scan(&o.ID, &o.Model, &o.OltID, &o.OltName, &o.PonIndex,
		&o.OnuIndex, &o.Description, &o.SerialNumber, &o.CustomerID,
		&o.CustomerName, &o.PppoeUsername, &o.RxPower, &o.TxPower,
		&o.Attenuation, &o.Status, &o.CapturedAt, &o.OfflineSince, &o.IsWeak)
	return o, err
}

func (s *NetworkReadStore) OnuByID(ctx context.Context, id string) (*OnuRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+onuColumnsSQL+`
		FROM olt_onus o
		LEFT JOIN customers c ON c.id = o.customer_id
		JOIN olts ON olts.id = o.olt_id
		WHERE o.id = $1::uuid LIMIT 1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	o, err := scanOnu(rows)
	if err != nil {
		return nil, err
	}
	return &o, rows.Err()
}

type ListOnusParams struct {
	OltID      string
	CustomerID string
	Status     string
	IsWeak     *bool
	IsTroubled *bool
	IsMapped   *bool
	Q          string
	Limit      int
	Offset     int
}

func (s *NetworkReadStore) ListOnus(ctx context.Context, p ListOnusParams) ([]OnuRow, int64, error) {
	if err := s.checkPool(); err != nil {
		return nil, 0, err
	}
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if p.OltID != "" {
		add("o.olt_id = $%d::uuid", p.OltID)
	}
	if p.CustomerID != "" {
		add("o.customer_id = $%d::uuid", p.CustomerID)
	}
	if p.IsMapped != nil {
		if *p.IsMapped {
			conds = append(conds, "o.customer_id IS NOT NULL")
		} else {
			conds = append(conds, "o.customer_id IS NULL")
		}
	}
	if p.Status != "" {
		add("o.status = $%d", p.Status)
	}
	if p.IsWeak != nil {
		if *p.IsWeak {
			conds = append(conds, "coalesce(o.rx_power < -27, false)")
		} else {
			conds = append(conds, "NOT coalesce(o.rx_power < -27, false)")
		}
	}
	if p.IsTroubled != nil {
		troubled := "(o.status = 'los' OR o.status = 'offline' OR coalesce(o.rx_power < -25, false))"
		if *p.IsTroubled {
			conds = append(conds, troubled)
		} else {
			conds = append(conds, "NOT "+troubled)
		}
	}
	if q := strings.TrimSpace(p.Q); q != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
		add("(c.name ILIKE $%d OR c.pppoe_username ILIKE $%d OR o.serial_number ILIKE $%d)",
			"%"+esc+"%")
		// Placeholder yang sama dipakai tiga kali: sesuaikan
		// nomor argumen terakhir untuk ketiganya.
		n := len(args)
		conds[len(conds)-1] = fmt.Sprintf(
			"(c.name ILIKE $%d OR c.pppoe_username ILIKE $%d OR o.serial_number ILIKE $%d)",
			n, n, n)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	limit := p.Limit
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	offset := p.Offset
	if offset < 0 {
		offset = 0
	}
	itemsArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.pool.Query(ctx, `SELECT `+onuColumnsSQL+`
		FROM olt_onus o
		LEFT JOIN customers c ON c.id = o.customer_id
		JOIN olts ON olts.id = o.olt_id `+where+`
		ORDER BY olts.name ASC, o.pon_index ASC, o.onu_index ASC
		LIMIT $`+strconv.Itoa(len(args)+1)+` OFFSET $`+strconv.Itoa(len(args)+2),
		itemsArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []OnuRow{}
	for rows.Next() {
		o, err := scanOnu(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, o)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	// Total legacy: join customers saja (tanpa olts).
	var total int64
	err = s.pool.QueryRow(ctx, `
		SELECT count(*) FROM olt_onus o
		LEFT JOIN customers c ON c.id = o.customer_id `+where, args...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type StaleOnuInput struct {
	ID            string
	OltID         string
	PonIndex      int
	OnuIndex      int
	Description   *string
	SerialNumber  *string
	Status        string
	OfflineSince  *time.Time
	CustomerPppoe *string
}

func (s *NetworkReadStore) StaleOnuInputs(ctx context.Context) ([]StaleOnuInput, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id::text, o.olt_id::text, o.pon_index, o.onu_index,
		       o.description, o.serial_number, o.status, o.offline_since,
		       c.pppoe_username
		FROM olt_onus o LEFT JOIN customers c ON c.id = o.customer_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StaleOnuInput{}
	for rows.Next() {
		var o StaleOnuInput
		if err := rows.Scan(&o.ID, &o.OltID, &o.PonIndex, &o.OnuIndex,
			&o.Description, &o.SerialNumber, &o.Status, &o.OfflineSince,
			&o.CustomerPppoe); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

type CriticalOpticsRow struct {
	ID            string
	PonIndex      int
	OnuIndex      int
	RxPower       float64
	SerialNumber  *string
	CustomerName  *string
	PppoeUsername *string
	Address       *string
	OdpName       *string
}

// CriticalOptics: bukti korpus gerbang Batch 16 membalik
// klaim Q6 developer: limit=abc (NaN) legacy = 200 semua
// baris (Drizzle .limit(NaN) tanpa LIMIT efektif), sedangkan
// limit float non-integer (1.5) = 500 di PG (handler).
// limitNaN=true di sini = tanpa LIMIT, persis legacy.
var ErrCriticalLimitNaN = errors.New("limit NaN legacy")

func (s *NetworkReadStore) CriticalOptics(ctx context.Context, limit int, limitNaN bool) ([]CriticalOpticsRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	query := `
		SELECT o.id::text, o.pon_index, o.onu_index, o.rx_power::float8,
		       o.serial_number, c.name, c.pppoe_username, c.address, c.odp_name
		FROM olt_onus o LEFT JOIN customers c ON c.id = o.customer_id
		WHERE o.rx_power < -24.5 AND o.status = 'online'
		ORDER BY o.rx_power ASC`
	var rows pgx.Rows
	var err error
	if limitNaN {
		rows, err = s.pool.Query(ctx, query)
	} else {
		rows, err = s.pool.Query(ctx, query+` LIMIT $1`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CriticalOpticsRow{}
	for rows.Next() {
		var r CriticalOpticsRow
		if err := rows.Scan(&r.ID, &r.PonIndex, &r.OnuIndex, &r.RxPower,
			&r.SerialNumber, &r.CustomerName, &r.PppoeUsername,
			&r.Address, &r.OdpName); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- PON DB ---

type PonPortRow struct {
	PonIndex       int
	RxPower        *float64
	TxPower        *float64
	Attenuation    *float64
	OnuOnlineCount int
	CapturedAt     time.Time
}

func (s *NetworkReadStore) PonPortsDB(ctx context.Context, oltID string) ([]PonPortRow, map[int]int64, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT pon_index, rx_power::float8, tx_power::float8,
		       attenuation::float8, onu_online_count, captured_at
		FROM olt_pon_ports WHERE olt_id = $1::uuid
		ORDER BY pon_index ASC`, oltID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	ports := []PonPortRow{}
	for rows.Next() {
		var p PonPortRow
		if err := rows.Scan(&p.PonIndex, &p.RxPower, &p.TxPower,
			&p.Attenuation, &p.OnuOnlineCount, &p.CapturedAt); err != nil {
			return nil, nil, err
		}
		ports = append(ports, p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	totals := map[int]int64{}
	rows2, err := s.pool.Query(ctx, `
		SELECT pon_index, count(*) FROM olt_onus
		WHERE olt_id = $1::uuid GROUP BY pon_index`, oltID)
	if err != nil {
		return nil, nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var pon int
		var n int64
		if err := rows2.Scan(&pon, &n); err != nil {
			return nil, nil, err
		}
		totals[pon] = n
	}
	return ports, totals, rows2.Err()
}

type PonDetailOnu struct {
	OnuIndex      int
	Status        string
	SerialNumber  *string
	Rx            *float64
	Tx            *float64
	CapturedAt    time.Time
	CustomerName  *string
	PppoeUsername *string
	Address       *string
}

func (s *NetworkReadStore) PonPortDetailDB(ctx context.Context, oltID string, ponIndex int) (*PonPortRow, []PonDetailOnu, error) {
	if err := s.checkPool(); err != nil {
		return nil, nil, err
	}
	var port *PonPortRow
	var p PonPortRow
	err := s.pool.QueryRow(ctx, `
		SELECT pon_index, rx_power::float8, tx_power::float8,
		       attenuation::float8, onu_online_count, captured_at
		FROM olt_pon_ports WHERE olt_id = $1::uuid AND pon_index = $2
		LIMIT 1`, oltID, ponIndex).Scan(&p.PonIndex, &p.RxPower, &p.TxPower,
		&p.Attenuation, &p.OnuOnlineCount, &p.CapturedAt)
	if err == nil {
		port = &p
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT o.onu_index, o.status, o.serial_number,
		       o.rx_power::float8, o.tx_power::float8, o.captured_at,
		       c.name, c.pppoe_username, c.address
		FROM olt_onus o LEFT JOIN customers c ON c.id = o.customer_id
		WHERE o.olt_id = $1::uuid AND o.pon_index = $2
		ORDER BY o.onu_index ASC`, oltID, ponIndex)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	onus := []PonDetailOnu{}
	for rows.Next() {
		var o PonDetailOnu
		if err := rows.Scan(&o.OnuIndex, &o.Status, &o.SerialNumber,
			&o.Rx, &o.Tx, &o.CapturedAt, &o.CustomerName,
			&o.PppoeUsername, &o.Address); err != nil {
			return nil, nil, err
		}
		onus = append(onus, o)
	}
	return port, onus, rows.Err()
}

// --- HSGQ HTTP legacy ---

type HsgqOnu struct {
	PonIndex       float64
	OnuIndex       float64
	SerialNumber   string
	MacAddress     string
	Status         string
	RxPowerDbm     *float64
	TxPowerDbm     *float64
	DistanceMeters *float64
}

type HsgqPonPort struct {
	PonIndex       float64
	Name           string
	Capacity       float64
	Status         string
	RxPowerDbm     *float64
	TxPowerDbm     *float64
	AttenuationDb  *float64
	OnuOnlineCount float64
}

// OltCreds: kredensial terdekripsi server-side saja.
type OltCreds struct {
	Host     string
	Username string
	Password string
}

func (s *NetworkReadStore) OltCreds(ctx context.Context, id string) (*OltCreds, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	var host, username, passwordEnc string
	err := s.pool.QueryRow(ctx, `
		SELECT host, username, password_enc FROM olts WHERE id = $1::uuid`,
		id).Scan(&host, &username, &passwordEnc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	password, err := collector.DecryptCredential(passwordEnc, s.secret)
	if err != nil {
		return nil, err
	}
	return &OltCreds{Host: host, Username: username, Password: password}, nil
}

// sanitizeHsgqHost meniru sanitizeHost legacy untuk host OLT
// (port bawaan 80): skema http/https saja, tanpa kredensial/
// path/query/fragment/spasi, port 1-65535. Redirect manual.
func sanitizeHsgqHost(raw string) (*url.URL, error) {
	input := strings.TrimSpace(raw)
	if input == "" || strings.ContainsAny(input, " \t\r\n") {
		return nil, errors.New("host OLT tidak valid")
	}
	lower := strings.ToLower(input)
	if i := strings.Index(lower, "://"); i >= 0 {
		scheme := lower[:i]
		if scheme != "http" && scheme != "https" {
			return nil, errors.New("host OLT tidak valid")
		}
	} else {
		input = "http://" + input
	}
	u, err := url.Parse(input)
	if err != nil || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("host OLT tidak valid")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, errors.New("host OLT tidak valid")
		}
	} else {
		u.Host = u.Host + ":80"
		if u.Scheme == "https" {
			// Legacy sanitizeHost port 80 eksplisit walau https.
			u.Host = strings.TrimSuffix(u.Host, ":80") + ":80"
		}
	}
	return u, nil
}

func (s *NetworkReadStore) hsgqGet(ctx context.Context, creds OltCreds, path string) (any, error) {
	base, err := sanitizeHsgqHost(creds.Host)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		base.Scheme+"://"+base.Host+path, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(creds.Username, creds.Password)
	req.Header.Set("Accept", "application/json")
	client := s.HSGQHTTP
	if client == nil {
		client = &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return nil, fmt.Errorf("OLT membalas HTTP %d", res.StatusCode)
	}
	var body any
	dec := json.NewDecoder(io.LimitReader(res.Body, 16<<20))
	if err := dec.Decode(&body); err != nil {
		return nil, err
	}
	return body, nil
}

func hsgqStr(v any, d string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return d
}

func hsgqNumOrNull(v any) *float64 {
	if v == nil {
		return nil
	}
	if s, ok := v.(string); ok && s == "" {
		return nil
	}
	n := jsNumber(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func hsgqNumOr(v any, d float64) float64 {
	if n := hsgqNumOrNull(v); n != nil {
		return *n
	}
	return d
}

// jsNumber meniru Number(v) untuk nilai JSON.
func jsNumber(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0
		}
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			// Number("0x10")=16 dsb: cukup hex sederhana.
			if strings.HasPrefix(strings.ToLower(s), "0x") {
				if iv, err2 := strconv.ParseInt(s[2:], 16, 64); err2 == nil {
					return float64(iv)
				}
			}
			return math.NaN()
		}
		return n
	case bool:
		if t {
			return 1
		}
		return 0
	case nil:
		return 0
	}
	return math.NaN()
}

func (s *NetworkReadStore) HsgqOnus(ctx context.Context, creds OltCreds, ponIndex *int) ([]HsgqOnu, error) {
	path := "/api/v1/onu"
	if ponIndex != nil {
		path += "?pon=" + url.QueryEscape(strconv.Itoa(*ponIndex))
	}
	data, err := s.hsgqGet(ctx, creds, path)
	if err != nil {
		return nil, err
	}
	arr, ok := data.([]any)
	if !ok {
		return []HsgqOnu{}, nil
	}
	out := []HsgqOnu{}
	for _, item := range arr {
		d, _ := item.(map[string]any)
		status := "offline"
		if st, _ := d["status"].(string); st == "online" || st == "los" {
			status = st
		}
		o := HsgqOnu{
			PonIndex:       hsgqNumOr(d["ponIndex"], 0),
			OnuIndex:       hsgqNumOr(d["onuIndex"], 0),
			SerialNumber:   hsgqStr(d["serialNumber"], ""),
			MacAddress:     hsgqStr(d["macAddress"], ""),
			Status:         status,
			RxPowerDbm:     hsgqNumOrNull(d["rxPowerDbm"]),
			TxPowerDbm:     hsgqNumOrNull(d["txPowerDbm"]),
			DistanceMeters: hsgqNumOrNull(d["distanceMeters"]),
		}
		if ponIndex != nil && o.PonIndex != float64(*ponIndex) {
			continue
		}
		out = append(out, o)
	}
	return out, nil
}

func (s *NetworkReadStore) HsgqPonPorts(ctx context.Context, creds OltCreds) ([]HsgqPonPort, error) {
	data, err := s.hsgqGet(ctx, creds, "/api/v1/pon")
	if err != nil {
		return nil, err
	}
	arr, ok := data.([]any)
	if !ok {
		return []HsgqPonPort{}, nil
	}
	out := []HsgqPonPort{}
	for i, item := range arr {
		d, _ := item.(map[string]any)
		pon := hsgqNumOr(d["ponIndex"], float64(i+1))
		status := "down"
		if d["status"] == "up" {
			status = "up"
		}
		out = append(out, HsgqPonPort{
			PonIndex:       pon,
			Name:           hsgqStr(d["name"], fmt.Sprintf("PON %s", jsNumStr(pon))),
			Capacity:       hsgqNumOr(d["capacity"], 128),
			Status:         status,
			RxPowerDbm:     hsgqNumOrNull(d["rxPowerDbm"]),
			TxPowerDbm:     hsgqNumOrNull(d["txPowerDbm"]),
			AttenuationDb:  hsgqNumOrNull(d["attenuationDb"]),
			OnuOnlineCount: hsgqNumOr(d["onuOnlineCount"], 0),
		})
	}
	return out, nil
}

// --- onu-changes DB ---

type UnmappedOnu struct {
	ID          string
	Pon         int
	Onu         int
	Description *string
	Model       *string
	Mac         *string
}

type ChangeCustomer struct {
	ID            string
	Name          string
	PppoeUsername string
	OnuID         *string
	OnuPon        *int
	OnuIdx        *int
	OnuStatus     *string
}

type BillingRow struct {
	CustID       string
	Name         string
	Status       string
	Connectivity *string
	SyncedAt     *time.Time
}

func (s *NetworkReadStore) UnmappedOnus(ctx context.Context, oltID string) ([]UnmappedOnu, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, pon_index, onu_index, description, model, serial_number
		FROM olt_onus
		WHERE olt_id = $1::uuid AND customer_id IS NULL AND status = 'online'`,
		oltID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UnmappedOnu{}
	for rows.Next() {
		var o UnmappedOnu
		if err := rows.Scan(&o.ID, &o.Pon, &o.Onu, &o.Description,
			&o.Model, &o.Mac); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *NetworkReadStore) ChangeCustomers(ctx context.Context) ([]ChangeCustomer, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.name, c.pppoe_username,
		       o.id::text, o.pon_index, o.onu_index, o.status
		FROM customers c LEFT JOIN olt_onus o ON o.customer_id = c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChangeCustomer{}
	for rows.Next() {
		var c ChangeCustomer
		if err := rows.Scan(&c.ID, &c.Name, &c.PppoeUsername, &c.OnuID,
			&c.OnuPon, &c.OnuIdx, &c.OnuStatus); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *NetworkReadStore) BillingRows(ctx context.Context) ([]BillingRow, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT cust_id, name, status, connectivity, synced_at
		FROM runsnet_customers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BillingRow{}
	for rows.Next() {
		var b BillingRow
		if err := rows.Scan(&b.CustID, &b.Name, &b.Status,
			&b.Connectivity, &b.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

type RecentChangeLog struct {
	At     time.Time
	Action string
	Detail json.RawMessage
}

func (s *NetworkReadStore) RecentChangeLogs(ctx context.Context, oltID string) ([]RecentChangeLog, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT created_at, action, detail FROM audit_log
		WHERE target = $1
		  AND action IN ('onu-auto-matched', 'onu-change-applied')
		  AND created_at > now() - interval '7 days'
		ORDER BY created_at DESC LIMIT 100`, "/api/olts/"+oltID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecentChangeLog{}
	for rows.Next() {
		var l RecentChangeLog
		var detail []byte
		if err := rows.Scan(&l.At, &l.Action, &detail); err != nil {
			return nil, err
		}
		l.Detail = detail
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *NetworkReadStore) OnuRefs(ctx context.Context, oltID string) (map[string]string, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, pon_index, onu_index FROM olt_onus
		WHERE olt_id = $1::uuid`, oltID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id string
		var pon, onu int
		if err := rows.Scan(&id, &pon, &onu); err != nil {
			return nil, err
		}
		out[id] = fmt.Sprintf("%d/%d", pon, onu)
	}
	return out, rows.Err()
}

type NetworkCustomerRef struct {
	ID            string
	Name          string
	PppoeUsername string
}

func (s *NetworkReadStore) CustomerRefs(ctx context.Context) (map[string]NetworkCustomerRef, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, name, pppoe_username FROM customers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]NetworkCustomerRef{}
	for rows.Next() {
		var c NetworkCustomerRef
		if err := rows.Scan(&c.ID, &c.Name, &c.PppoeUsername); err != nil {
			return nil, err
		}
		out[c.ID] = c
	}
	return out, rows.Err()
}

// --- CPE tasks + ont-web settings ---

type CpeTaskRow struct {
	ID           string
	CustomerID   string
	CustomerName *string
	Action       string
	Status       string
	Payload      json.RawMessage
	CreatedBy    *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type ListCpeTasksParams struct {
	CustomerID string
	Action     string
	Status     string
	Limit      int
	Offset     int
}

func (s *NetworkReadStore) ListCpeTasks(ctx context.Context, p ListCpeTasksParams) ([]CpeTaskRow, int64, error) {
	if err := s.checkPool(); err != nil {
		return nil, 0, err
	}
	var conds []string
	var args []any
	if p.CustomerID != "" {
		args = append(args, p.CustomerID)
		conds = append(conds, fmt.Sprintf("t.customer_id = $%d::uuid", len(args)))
	}
	if p.Action != "" {
		args = append(args, p.Action)
		conds = append(conds, fmt.Sprintf("t.action = $%d", len(args)))
	}
	if p.Status != "" {
		args = append(args, p.Status)
		conds = append(conds, fmt.Sprintf("t.status = $%d", len(args)))
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	itemsArgs := append(append([]any{}, args...), p.Limit, p.Offset)
	rows, err := s.pool.Query(ctx, `
		SELECT t.id::text, t.customer_id::text, c.name, t.action,
		       t.status, t.payload, t.created_by, t.created_at, t.updated_at
		FROM cpe_tasks t LEFT JOIN customers c ON c.id = t.customer_id `+where+`
		ORDER BY t.created_at DESC
		LIMIT $`+strconv.Itoa(len(args)+1)+` OFFSET $`+strconv.Itoa(len(args)+2),
		itemsArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []CpeTaskRow{}
	for rows.Next() {
		var t CpeTaskRow
		var payload []byte
		if err := rows.Scan(&t.ID, &t.CustomerID, &t.CustomerName,
			&t.Action, &t.Status, &payload, &t.CreatedBy,
			&t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, 0, err
		}
		t.Payload = payload
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM cpe_tasks t `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type OntWebSettingsView struct {
	Configured         bool
	AcsURL             string
	AcsUsername        string
	HasAcsPassword     bool
	InformInterval     int
	WebUsername        string
	HasWebPassword     bool
	ZimlinkUsername    string
	HasZimlinkPassword bool
	GgclinkUsername    string
	HasGgclinkPassword bool
	F609Username       string
	HasF609Password    bool
}

// OntWebSettings: view has* saja; kolom sandi terenkripsi
// tidak pernah dipilih nilainya (hanya keberadaan non-kosong).
func (s *NetworkReadStore) OntWebSettings(ctx context.Context) (OntWebSettingsView, error) {
	if err := s.checkPool(); err != nil {
		return OntWebSettingsView{}, err
	}
	v := OntWebSettingsView{InformInterval: 300}
	var acsUsername, webUsername, zimlinkUsername, ggclinkUsername, f609Username *string
	err := s.pool.QueryRow(ctx, `
		SELECT acs_url, acs_username,
		       coalesce(acs_password_enc, '') <> '',
		       inform_interval, web_username,
		       coalesce(web_password_enc, '') <> '',
		       zimlink_username, coalesce(zimlink_password_enc, '') <> '',
		       ggclink_username, coalesce(ggclink_password_enc, '') <> '',
		       f609_username, coalesce(f609_password_enc, '') <> ''
		FROM ont_web_settings WHERE id = 'default' LIMIT 1`).Scan(
		&v.AcsURL, &acsUsername, &v.HasAcsPassword, &v.InformInterval,
		&webUsername, &v.HasWebPassword, &zimlinkUsername,
		&v.HasZimlinkPassword, &ggclinkUsername, &v.HasGgclinkPassword,
		&f609Username, &v.HasF609Password)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return OntWebSettingsView{}, err
	}
	v.Configured = true
	v.AcsUsername = strOrEmpty(acsUsername)
	v.WebUsername = strOrEmpty(webUsername)
	v.ZimlinkUsername = strOrEmpty(zimlinkUsername)
	v.GgclinkUsername = strOrEmpty(ggclinkUsername)
	v.F609Username = strOrEmpty(f609Username)
	return v, nil
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
