package inventaris

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

type CpeKPI struct {
	Customers  int    `json:"customers"`
	Lunas      int    `json:"lunas"`
	Isolir     int    `json:"isolir"`
	Online     int    `json:"online"`
	OnuRows    int    `json:"onuRows"`
	OnuOnline  int    `json:"onuOnline"`
	OnuOffline int    `json:"onuOffline"`
	Mapped     int    `json:"mapped"`
	Unmapped   int    `json:"unmapped"`
	Genieacs   *int   `json:"genieacs"`
	CapturedAt *int64 `json:"capturedAt"`
}
type CpeRow struct {
	CustomerName string   `json:"customerName"`
	Pon          int      `json:"pon"`
	Onu          int      `json:"onu"`
	Rx           *float64 `json:"rx"`
	Model        string   `json:"model"`
	Serial       string   `json:"serial"`
	Status       string   `json:"status"`
	Mapped       bool     `json:"mapped"`
}
type PonCount struct {
	Pon    int `json:"pon"`
	Total  int `json:"total"`
	Mapped int `json:"mapped"`
	Online int `json:"online"`
}
type Pool struct {
	Name     string  `json:"name"`
	Ranges   string  `json:"ranges"`
	Total    int64   `json:"total"`
	Used     int     `json:"used"`
	Free     int64   `json:"free"`
	Percent  float64 `json:"percent"`
	Gateway  string  `json:"gateway"`
	Profiles string  `json:"profiles"`
	NextPool string  `json:"nextPool"`
	Kind     string  `json:"kind"` // normal | isolir | tr069 | lain
}
type UsedAddress struct {
	Pool         string `json:"pool"`
	Address      string `json:"address"`
	CustomerName string `json:"customerName"`
	Username     string `json:"username"`
	Pon          *int   `json:"pon"`
	Kind         string `json:"kind"`
	Uptime       string `json:"uptime"`
	Owner        string `json:"owner"`
}
type Finding struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
	Action string `json:"action"`
	Level  string `json:"level"` // ok | warn | bad
}
type Reservation struct {
	ID           string `json:"id"`
	Address      string `json:"address"`
	PoolName     string `json:"poolName"`
	CustomerName string `json:"customerName"`
	Username     string `json:"username"`
	Reason       string `json:"reason"`
	CreatedBy    string `json:"createdBy"`
	CreatedAt    int64  `json:"createdAt"`
}
type HistoryPoint struct {
	At    int64  `json:"at"`
	Pool  string `json:"pool"`
	Used  int    `json:"used"`
	Total int64  `json:"total"`
}
type StockItem struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Unit     string   `json:"unit"`
	MinStock float64  `json:"minStock"`
	Price    *float64 `json:"price"`
	Stock    float64  `json:"stock"`
	Low      bool     `json:"low"`
}
type StockMovement struct {
	ID           string  `json:"id"`
	ItemName     string  `json:"itemName"`
	Kind         string  `json:"kind"`
	Qty          float64 `json:"qty"`
	Unit         string  `json:"unit"`
	CustomerName string  `json:"customerName"`
	Technician   string  `json:"technician"`
	Note         string  `json:"note"`
	CreatedBy    string  `json:"createdBy"`
	CreatedAt    int64   `json:"createdAt"`
}
type RekonRow struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
	Action string `json:"action"`
	Level  string `json:"level"`
}

// Page adalah isi GET /api/v1/inventaris (semua tab sekaligus, data kecil).
type Page struct {
	GeneratedAt    int64           `json:"generatedAt"`
	SyncedAt       *int64          `json:"syncedAt"`
	Cpe            CpeKPI          `json:"cpe"`
	Worst          []CpeRow        `json:"worst"`
	Pons           []PonCount      `json:"pons"`
	Models         map[string]int  `json:"models"`
	Pools          []Pool          `json:"pools"`
	Used           []UsedAddress   `json:"used"`
	Findings       []Finding       `json:"findings"`
	SecretLocal    int             `json:"secretLocal"`
	Sessions       int             `json:"sessions"`
	Reservations   []Reservation   `json:"reservations"`
	History        []HistoryPoint  `json:"history"`
	StockItems     []StockItem     `json:"stockItems"`
	Movements      []StockMovement `json:"movements"`
	Rekon          []RekonRow      `json:"rekon"`
	CustomersNoOnu []string        `json:"customersNoOnu"`
}

func poolKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "tr069"):
		return "tr069"
	case strings.Contains(n, "isolir") || strings.Contains(n, "terminate") || strings.Contains(n, "cuti"):
		return "isolir"
	case strings.Contains(n, "bras") || strings.Contains(n, "runsnet"):
		return "normal"
	default:
		return "lain"
	}
}

func (s *Store) PageData(ctx context.Context) (*Page, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	p := &Page{GeneratedAt: now.Unix(), Worst: []CpeRow{}, Pons: []PonCount{},
		Models: map[string]int{}, Pools: []Pool{}, Used: []UsedAddress{},
		Findings: []Finding{}, Reservations: []Reservation{}, History: []HistoryPoint{},
		StockItems: []StockItem{}, Movements: []StockMovement{}, Rekon: []RekonRow{},
		CustomersNoOnu: []string{}}

	var captured *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM customers),
		       (SELECT count(*) FROM customers WHERE billing_status='lunas'),
		       (SELECT count(*) FROM customers WHERE billing_status='isolir'),
		       (SELECT count(*) FROM customers WHERE is_online),
		       (SELECT count(*) FROM olt_onus),
		       (SELECT count(*) FROM olt_onus WHERE status='online'),
		       (SELECT count(*) FROM olt_onus WHERE status<>'online'),
		       (SELECT count(customer_id) FROM olt_onus),
		       (SELECT max(captured_at) FROM olt_onus)`).Scan(
		&p.Cpe.Customers, &p.Cpe.Lunas, &p.Cpe.Isolir, &p.Cpe.Online,
		&p.Cpe.OnuRows, &p.Cpe.OnuOnline, &p.Cpe.OnuOffline, &p.Cpe.Mapped, &captured)
	if err != nil {
		return nil, fmt.Errorf("KPI CPE: %w", err)
	}
	p.Cpe.Unmapped = p.Cpe.OnuRows - p.Cpe.Mapped
	if captured != nil {
		v := captured.Unix()
		p.Cpe.CapturedAt = &v
	}
	if s.genie != nil {
		if n, err := s.genie(ctx); err == nil {
			p.Cpe.Genieacs = &n
		} else {
			s.logger.Warn("hitung GenieACS gagal", "error", err)
		}
	}

	rows, err := s.pool.Query(ctx, `
		SELECT COALESCE(NULLIF(c.name,''),''), o.pon_index, o.onu_index,
		       o.rx_power::float8, COALESCE(o.model,''), COALESCE(o.serial_number,''),
		       o.status, o.customer_id IS NOT NULL
		FROM olt_onus o LEFT JOIN customers c ON c.id=o.customer_id
		WHERE o.rx_power IS NOT NULL ORDER BY o.rx_power ASC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r CpeRow
		if err := rows.Scan(&r.CustomerName, &r.Pon, &r.Onu, &r.Rx, &r.Model,
			&r.Serial, &r.Status, &r.Mapped); err != nil {
			rows.Close()
			return nil, err
		}
		if r.CustomerName == "" {
			r.CustomerName = "Belum terpetakan"
		}
		p.Worst = append(p.Worst, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT pon_index, count(*), count(customer_id),
		       count(*) FILTER (WHERE status='online')
		FROM olt_onus GROUP BY pon_index ORDER BY pon_index`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pc PonCount
		if err := rows.Scan(&pc.Pon, &pc.Total, &pc.Mapped, &pc.Online); err != nil {
			rows.Close()
			return nil, err
		}
		p.Pons = append(p.Pons, pc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx,
		`SELECT COALESCE(NULLIF(model,''),'(kosong)'), count(*) FROM olt_onus GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m string
		var n int
		if err := rows.Scan(&m, &n); err != nil {
			rows.Close()
			return nil, err
		}
		p.Models[m] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// --- IPAM ---
	var synced *time.Time
	rows, err = s.pool.Query(ctx, `
		SELECT name, ranges, total, used, next_pool, gateway, profiles, updated_at
		FROM ipam_pools ORDER BY used DESC, name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pool Pool
		var upd time.Time
		if err := rows.Scan(&pool.Name, &pool.Ranges, &pool.Total, &pool.Used,
			&pool.NextPool, &pool.Gateway, &pool.Profiles, &upd); err != nil {
			rows.Close()
			return nil, err
		}
		pool.Free = pool.Total - int64(pool.Used)
		if pool.Free < 0 {
			pool.Free = 0
		}
		if pool.Total > 0 {
			pool.Percent = float64(pool.Used) * 100 / float64(pool.Total)
		}
		pool.Kind = poolKind(pool.Name)
		p.Pools = append(p.Pools, pool)
		if synced == nil || upd.After(*synced) {
			u := upd
			synced = &u
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if synced != nil {
		v := synced.Unix()
		p.SyncedAt = &v
	}

	// Alamat terpakai + nama pelanggan dari sesi PPPoE (username sama
	// dengan customers.pppoe_username) dan PON dari ONU terpetakan.
	rows, err = s.pool.Query(ctx, `
		SELECT u.pool, host(u.address), COALESCE(c.name,''), COALESCE(s.username,''),
		       o.pon_index, COALESCE(s.uptime,''), u.owner
		FROM ipam_used_addresses u
		LEFT JOIN ipam_sessions s ON host(s.address)=host(u.address)
		LEFT JOIN customers c ON c.pppoe_username=s.username
		LEFT JOIN olt_onus o ON o.customer_id=c.id
		ORDER BY u.pool, u.address LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u UsedAddress
		if err := rows.Scan(&u.Pool, &u.Address, &u.CustomerName, &u.Username,
			&u.Pon, &u.Uptime, &u.Owner); err != nil {
			rows.Close()
			return nil, err
		}
		u.Kind = poolKind(u.Pool)
		p.Used = append(p.Used, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ipam_sessions`).Scan(&p.Sessions); err != nil {
		return nil, err
	}
	if n, err := s.SecretCount(ctx); err == nil {
		p.SecretLocal = n
	}
	p.Findings = s.findings(ctx, p)

	rows, err = s.pool.Query(ctx, `
		SELECT id::text, host(address), pool_name, customer_name, pppoe_username,
		       reason, created_by, created_at
		FROM ipam_assignments WHERE released_at IS NULL ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r Reservation
		var at time.Time
		if err := rows.Scan(&r.ID, &r.Address, &r.PoolName, &r.CustomerName,
			&r.Username, &r.Reason, &r.CreatedBy, &at); err != nil {
			rows.Close()
			return nil, err
		}
		r.CreatedAt = at.Unix()
		p.Reservations = append(p.Reservations, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT captured_at, pool, used, total FROM ipam_pool_snapshots
		WHERE captured_at > $1::timestamptz - interval '7 days'
		ORDER BY captured_at LIMIT 5000`, now)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var h HistoryPoint
		var at time.Time
		if err := rows.Scan(&at, &h.Pool, &h.Used, &h.Total); err != nil {
			rows.Close()
			return nil, err
		}
		h.At = at.Unix()
		p.History = append(p.History, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// --- Stok ---
	rows, err = s.pool.Query(ctx, `
		SELECT i.id::text, i.name, i.unit, i.min_stock::float8, i.price::float8,
		       COALESCE(sum(CASE WHEN m.kind='keluar' THEN -m.qty ELSE m.qty END),0)::float8
		FROM inventory_items i LEFT JOIN stock_movements m ON m.item_id=i.id
		GROUP BY i.id ORDER BY i.name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var it StockItem
		if err := rows.Scan(&it.ID, &it.Name, &it.Unit, &it.MinStock, &it.Price, &it.Stock); err != nil {
			rows.Close()
			return nil, err
		}
		it.Low = it.Stock <= it.MinStock
		p.StockItems = append(p.StockItems, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `
		SELECT m.id::text, i.name, m.kind, m.qty::float8, i.unit,
		       m.customer_name, m.technician, m.note, m.created_by, m.created_at
		FROM stock_movements m JOIN inventory_items i ON i.id=m.item_id
		ORDER BY m.created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m StockMovement
		var at time.Time
		if err := rows.Scan(&m.ID, &m.ItemName, &m.Kind, &m.Qty, &m.Unit,
			&m.CustomerName, &m.Technician, &m.Note, &m.CreatedBy, &at); err != nil {
			rows.Close()
			return nil, err
		}
		m.CreatedAt = at.Unix()
		p.Movements = append(p.Movements, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// --- Rekonsiliasi ---
	var unmappedOnline, unmappedOffline, dupSerial int
	err = s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM olt_onus WHERE customer_id IS NULL AND status='online'),
		       (SELECT count(*) FROM olt_onus WHERE customer_id IS NULL AND status<>'online'),
		       (SELECT count(*) FROM (SELECT serial_number FROM olt_onus
		          WHERE serial_number IS NOT NULL AND serial_number<>''
		          GROUP BY serial_number HAVING count(*)>1) x)`).
		Scan(&unmappedOnline, &unmappedOffline, &dupSerial)
	if err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `
		SELECT name || CASE WHEN is_online THEN ' (online)' ELSE ' (offline)' END
		       || ' · ' || COALESCE(billing_status,'-')
		FROM customers WHERE id NOT IN
		  (SELECT customer_id FROM olt_onus WHERE customer_id IS NOT NULL)
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		p.CustomersNoOnu = append(p.CustomersNoOnu, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	genieMissing := 0
	if p.Cpe.Genieacs != nil && p.Cpe.Customers > *p.Cpe.Genieacs {
		genieMissing = p.Cpe.Customers - *p.Cpe.Genieacs
	}
	p.Rekon = []RekonRow{
		{Kind: "onu_online_tanpa_pelanggan", Label: "ONU online tanpa pelanggan",
			Count: unmappedOnline, Action: "Petakan ke pelanggan pemiliknya, verifikasi dulu jangan menebak",
			Level: level(unmappedOnline, true)},
		{Kind: "onu_offline_tanpa_pelanggan", Label: "ONU offline lama tanpa pelanggan",
			Count: unmappedOffline, Action: "Tandai cadangan/bekas atau bersihkan baris lama",
			Level: level(unmappedOffline, false)},
		{Kind: "pelanggan_tanpa_onu", Label: "Pelanggan tanpa ONU terpetakan",
			Count: len(p.CustomersNoOnu), Action: "Cari serial ONU-nya lalu petakan di halaman OLT",
			Level: level(len(p.CustomersNoOnu), true)},
		{Kind: "belum_genieacs", Label: "Pelanggan belum masuk GenieACS",
			Count: genieMissing, Action: "Checklist teknisi CWMP di lokasi",
			Level: level(genieMissing, false)},
		{Kind: "serial_dobel", Label: "Serial ONU dobel",
			Count: dupSerial, Action: "Periksa dua baris ONU dengan serial sama",
			Level: level(dupSerial, true)},
	}
	return p, nil
}

func level(n int, bad bool) string {
	if n == 0 {
		return "ok"
	}
	if bad {
		return "bad"
	}
	return "warn"
}

// findings menghitung temuan IPAM otomatis dari keadaan tersinkron.
func (s *Store) findings(ctx context.Context, p *Page) []Finding {
	var out []Finding
	// IP dobel: alamat sama dipakai >1 sesi.
	seen := map[string]int{}
	for _, u := range p.Used {
		seen[u.Address]++
	}
	dup := 0
	for _, n := range seen {
		if n > 1 {
			dup++
		}
	}
	out = append(out, Finding{Kind: "ip_dobel", Label: "IP dobel terpakai bersamaan",
		Count: dup, Action: "Dua sesi satu alamat: periksa pool yang tumpang tindih",
		Level: level(dup, true)})
	// Pool alias rentang sama.
	byRanges := map[string][]string{}
	for _, pool := range p.Pools {
		if pool.Ranges != "" {
			byRanges[pool.Ranges] = append(byRanges[pool.Ranges], pool.Name)
		}
	}
	alias := 0
	for _, names := range byRanges {
		if len(names) > 1 {
			alias += len(names)
		}
	}
	out = append(out, Finding{Kind: "pool_alias", Label: "Pool alias rentang sama persis",
		Count: alias, Action: "Aman selama satu yang aktif; berisiko bentrok bila dua pool dipakai bersamaan. Hapus alias hanya dengan ACC terpisah",
		Level: level(alias, false)})
	empty, full := 0, 0
	for _, pool := range p.Pools {
		if pool.Used == 0 {
			empty++
		}
		if pool.Percent >= 85 {
			full++
		}
	}
	out = append(out, Finding{Kind: "pool_kosong", Label: "Pool tanpa pemakai",
		Count: empty, Action: "Pool lama/alias, tidak mengganggu selama tidak dipakai profile aktif",
		Level: level(empty, false)})
	out = append(out, Finding{Kind: "pool_hampir_penuh", Label: "Pool hampir penuh ≥85%",
		Count: full, Action: "Perlebar rentang pool sebelum kehabisan alamat",
		Level: level(full, true)})
	// Sesi tanpa pelanggan + isolir billing vs sesi.
	var sesiTanpa, sesiIsolir int
	_ = s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM ipam_sessions s
		         WHERE NOT EXISTS (SELECT 1 FROM customers c WHERE c.pppoe_username=s.username)),
		       (SELECT count(*) FROM ipam_used_addresses WHERE pool ILIKE '%isolir%')`).
		Scan(&sesiTanpa, &sesiIsolir)
	out = append(out, Finding{Kind: "sesi_tanpa_pelanggan", Label: "Sesi PPPoE tanpa pelanggan NOC",
		Count: sesiTanpa, Action: "Akun PPPoE aktif yang belum ada di database pelanggan",
		Level: level(sesiTanpa, false)})
	isolirDiff := p.Cpe.Isolir - sesiIsolir
	if isolirDiff < 0 {
		isolirDiff = -isolirDiff
	}
	out = append(out, Finding{Kind: "isolir_beda", Label: "Isolir billing vs sesi isolir beda",
		Count:  isolirDiff,
		Action: fmt.Sprintf("Billing %d isolir, sesi di pool isolir %d: selisihnya pelanggan isolir yang sedang tidak tersambung", p.Cpe.Isolir, sesiIsolir),
		Level:  level(isolirDiff, false)})
	// Pool TR-069 per PON yang ada di OLT tetapi poolnya tidak ada.
	haveTr := map[int]bool{}
	for _, pool := range p.Pools {
		var pon int
		if _, err := fmt.Sscanf(strings.ToLower(pool.Name), "pool-tr069-pon%d", &pon); err == nil {
			haveTr[pon] = true
		}
	}
	missingTr := 0
	for _, pc := range p.Pons {
		if !haveTr[pc.Pon] {
			missingTr++
		}
	}
	out = append(out, Finding{Kind: "tr069_pon_tidak_ada", Label: "PON tanpa pool TR-069",
		Count: missingTr, Action: "Modem di PON itu tidak dapat alamat manajemen TR-069 per PON",
		Level: level(missingTr, false)})
	sort.SliceStable(out, func(i, j int) bool {
		rank := map[string]int{"bad": 0, "warn": 1, "ok": 2}
		return rank[out[i].Level] < rank[out[j].Level]
	})
	return out
}

// SubnetCheck menjalankan kalkulator subnet terhadap pool tersinkron.
func (s *Store) SubnetCheck(ctx context.Context, input string) (*SubnetResult, error) {
	if err := s.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	r, res, err := subnetCalc(input)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT name, ranges FROM ipam_pools`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, ranges string
		if err := rows.Scan(&name, &ranges); err != nil {
			return nil, err
		}
		_, prs, err := parseRanges(ranges)
		if err != nil {
			continue
		}
		for _, pr := range prs {
			if pr.overlaps(r) {
				res.Overlaps = append(res.Overlaps, name)
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	urows, err := s.pool.Query(ctx, `SELECT host(address) FROM ipam_used_addresses`)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var a string
		if err := urows.Scan(&a); err != nil {
			return nil, err
		}
		if addr, err := netip.ParseAddr(a); err == nil && addr.Is4() && r.contains(addr) {
			res.UsedInside++
		}
	}
	sort.Strings(res.Overlaps)
	return res, urows.Err()
}
