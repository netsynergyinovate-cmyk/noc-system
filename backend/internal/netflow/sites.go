package netflow

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Agregasi Situs/Aplikasi dari SQL penuh rentang terpilih.
//
// Sebelumnya tab Situs dihitung frontend dari baris sesi terpotong
// (limit 2.000/5.000 terbesar), sehingga kategori/pelanggan kecil hilang
// dan total tidak klop. Endpoint ini mengagregat SELURUH netflow_samples
// pada rentang di SQL (group per pelanggan + IP lawan + port lawan +
// protokol), lalu klasifikasi kategori di Go dengan prefix yang sama
// dengan frontend. "Lainnya" dirinci per IP lawan + domain PTR asli
// (reverse DNS), bukan label saja.

// SiteCategoryRecord total satu kategori situs/aplikasi.
type SiteCategoryRecord struct {
	Category string `json:"category"`
	Basis    string `json:"basis"`
	Download int64  `json:"download"`
	Upload   int64  `json:"upload"`
	Bytes    int64  `json:"bytes"`
	// Sessions = jumlah flow (SUM flows sampel), bukan baris agregat;
	// Flows alias eksplisitnya supaya label UI tidak menebak.
	Sessions  int64 `json:"sessions"`
	Flows     int64 `json:"flows"`
	Packets   int64 `json:"packets"`
	Customers int   `json:"customers"`
	Peers     int   `json:"peers"`
	LastSeen  int64 `json:"lastSeen"`
}

// CustomerSiteRecord satu baris pelanggan x kategori x IP lawan.
type CustomerSiteRecord struct {
	CustomerID   string `json:"customerId"`
	CustomerName string `json:"customerName"`
	Pppoe        string `json:"pppoe"`
	ClientIP     string `json:"clientIp"`
	Category     string `json:"category"`
	Domain       string `json:"domain"`
	PeerIP       string `json:"peerIp"`
	PeerPort     int    `json:"peerPort"`
	App          string `json:"app"`
	Basis        string `json:"basis"`
	Download     int64  `json:"download"`
	Upload       int64  `json:"upload"`
	Bytes        int64  `json:"bytes"`
	Sessions     int64  `json:"sessions"`
	Flows        int64  `json:"flows"`
	Packets      int64  `json:"packets"`
	LastSeen     int64  `json:"lastSeen"`
	Customers    int    `json:"customers"`
}

// SitesData hasil agregasi penuh satu rentang.
type SitesData struct {
	Range         string `json:"range"`
	TotalBytes    int64  `json:"totalBytes"`
	Download      int64  `json:"download"`
	Upload        int64  `json:"upload"`
	TotalSessions int64  `json:"totalSessions"`
	TotalFlows    int64  `json:"totalFlows"`
	From          int64  `json:"from"`        // epoch awal rentang SQL
	GeneratedAt   int64  `json:"generatedAt"` // epoch query dijalankan
	Customers     int    `json:"customers"`
	GroupedRows   int    `json:"groupedRows"`
	// Mode per pelanggan (customer_id/customer_name terisi):
	// CustomerSites = SEMUA baris peer pelanggan itu pada rentang
	// (riwayat), LiveSites = semua baris peer pada bucket 5 menit
	// terakhir pelanggan itu (sedang dibuka saat scan terakhir).
	// Keduanya dari netflow_samples PostgreSQL persisten, bukan memori.
	CustomerID    string               `json:"customerId,omitempty"`
	LiveBucketAt  int64                `json:"liveBucketAt,omitempty"`
	Categories    []SiteCategoryRecord `json:"categories"`
	CustomerSites []CustomerSiteRecord `json:"customerSites"`
	LiveSites     []CustomerSiteRecord `json:"liveSites"`
	Lainnya       []CustomerSiteRecord `json:"lainnya"`
}

var sitePrefixes = []struct {
	category string
	prefixes []string
}{
	{"YouTube", []string{"142.250.", "142.251.", "172.217.", "216.58.", "74.125.", "108.177.", "209.85.", "64.233.", "66.102.", "72.14.", "173.194.", "216.239.", "64.18.", "35.191.", "130.211.", "172.253."}},
	{"TikTok", []string{"71.18.", "161.117.", "110.242.", "111.225.", "183.232.", "103.136."}},
	{"WhatsApp", []string{"57.144.", "57.145.", "57.146.", "57.147."}},
	{"CDN Cache", []string{"120.89.91.", "203.29.27.", "203.161.21.", "103.137.169.", "148.222.160.", "156.251.75.", "64.205.204.", "23.49.", "23.54.", "23.55.", "23.58.", "2.17."}},
	{"Google Cloud", []string{"34.101.", "34.160.", "35.190.", "35.191."}},
	{"Gaming", []string{"43.159.", "43.146.", "128.116."}},
	{"Telegram", []string{"149.154.16", "149.154.17", "91.108.4.", "91.108.5.", "91.108.56.", "95.161.64."}},
	{"X", []string{"104.244.42.", "192.133.76.", "199.16.156.", "199.59.148."}},
	{"Discord", []string{"162.159.128.", "162.159.129.", "162.159.130.", "162.159.131.", "162.159.132.", "162.159.133.", "162.159.134.", "162.159.135.", "162.159.136.", "162.159.137.", "66.22."}},
	{"Streaming", []string{"45.57.", "198.38.", "198.45.", "185.2.220.", "23.246.", "52.89.", "54.239."}},
	{"Facebook", []string{"31.13.", "157.240.", "179.60.", "185.60.", "69.63.", "69.171.", "173.252.", "204.15.20.", "129.134.", "102.132.", "45.64.40.", "163.70."}},
}

// Cache upstream yang pemilik/isinya terbukti dari data live +
// pemeriksaan 21 Des 2026: 120.89.91.82 menjawab Server
// proxygen-bolt (Meta) dan 203.29.27.108 Server gvs (Google Video
// Server), keduanya di jaringan PT Java Digital Nusantara
// AS135477 (RDAP APNIC). Sisanya CDN bersama: pemiliknya jelas,
// isi situsnya tidak terbaca dari NetFlow (tanpa SNI) dan tidak
// dikarang.
var knownCachePrefixes = []struct {
	prefix   string
	category string
	label    string
	basis    string
}{
	{"120.89.91.", "Facebook", "cache Meta/Facebook upstream PT Java Digital Nusantara",
		"cache Meta/Facebook (proxygen) di upstream PT Java Digital Nusantara AS135477"},
	{"203.29.27.", "YouTube", "cache Google/YouTube upstream PT Java Digital Nusantara",
		"cache Google Video/YouTube (gvs) di upstream PT Java Digital Nusantara AS135477"},
	{"203.161.21.", "CDN Cache", "cache upstream PT Jala Lintas Media",
		"cache upstream PT Jala Lintas Media AS133840; isi situs tidak terbaca dari NetFlow"},
	{"103.137.169.", "CDN Cache", "CDN EdgeNext", "CDN EdgeNext AS139057; isi situs tidak terbaca dari NetFlow"},
	{"148.222.160.", "CDN Cache", "CDN EdgeNext", "CDN EdgeNext AS139057; isi situs tidak terbaca dari NetFlow"},
	{"156.251.75.", "CDN Cache", "CDN EdgeNext", "CDN EdgeNext AS139057; isi situs tidak terbaca dari NetFlow"},
	{"64.205.204.", "CDN Cache", "CDN Zenlayer", "CDN Zenlayer; isi situs tidak terbaca dari NetFlow"},
	{"23.49.", "CDN Cache", "CDN Akamai", "CDN Akamai AS16625; isi situs tidak terbaca dari NetFlow"},
	{"23.54.", "CDN Cache", "CDN Akamai", "CDN Akamai AS16625; isi situs tidak terbaca dari NetFlow"},
	{"23.55.", "CDN Cache", "CDN Akamai", "CDN Akamai AS16625; isi situs tidak terbaca dari NetFlow"},
	{"23.58.", "CDN Cache", "CDN Akamai", "CDN Akamai AS16625; isi situs tidak terbaca dari NetFlow"},
	{"2.17.", "CDN Cache", "CDN Akamai", "CDN Akamai AS16625; isi situs tidak terbaca dari NetFlow"},
}

func knownCachePeer(peerIP string) (category, label, basis string, ok bool) {
	for _, e := range knownCachePrefixes {
		if strings.HasPrefix(peerIP, e.prefix) {
			return e.category, e.label, e.basis, true
		}
	}
	return "", "", "", false
}

var gamingPorts = map[int]bool{
	3074: true, 3724: true, 5055: true, 5056: true, 5057: true, 5058: true,
	6112: true, 7777: true, 25565: true, 27015: true, 27016: true,
	27017: true, 27018: true, 27019: true, 27020: true,
}

// ClassifySitePeer klasifikasi kategori dari IP/port lawan + nama aplikasi.
// Cermin classifySite di frontend; bukan DPI.
func ClassifySitePeer(peerIP string, peerPort int, app string) (string, string) {
	if peerIP == "0.0.0.0" || peerIP == "" {
		return "Lainnya", "sisa lawan di luar Top 10 per pelanggan (IP tidak dirinci)"
	}
	lower := strings.ToLower(app)
	byApp := []struct {
		keys     []string
		category string
	}{
		{[]string{"youtube", "googlevideo"}, "YouTube"},
		{[]string{"tiktok", "musical.ly", "bytedance"}, "TikTok"},
		{[]string{"instagram"}, "Instagram"},
		{[]string{"whatsapp"}, "WhatsApp"},
		{[]string{"telegram"}, "Telegram"},
		{[]string{"threads"}, "Threads"},
		{[]string{"snapchat"}, "Snapchat"},
		{[]string{"discord"}, "Discord"},
		{[]string{"facebook", "fbcdn", "meta"}, "Facebook"},
		{[]string{"twitter"}, "X"},
		{[]string{"porn", "adult", "xvideos", "pornhub", "xnxx", "xxx"}, "Situs 18+"},
		{[]string{"netflix", "twitch", "spotify", "disney", "hbo", "viu", "iflix", "stream"}, "Streaming"},
		{[]string{"steam", "game", "gaming", "roblox", "minecraft", "valorant", "mobile legends", "free fire", "pubg"}, "Gaming"},
	}
	for _, e := range byApp {
		for _, k := range e.keys {
			if strings.Contains(lower, k) {
				return e.category, "nama aplikasi flow: " + app
			}
		}
	}
	if cat, _, basis, ok := knownCachePeer(peerIP); ok {
		return cat, basis + ": " + peerIP
	}
	for _, e := range sitePrefixes {
		for _, p := range e.prefixes {
			if strings.HasPrefix(peerIP, p) {
				return e.category, "prefix IP tujuan dikenal: " + peerIP
			}
		}
	}
	if gamingPorts[peerPort] || (peerPort >= 27015 && peerPort <= 27050) {
		return "Gaming", fmt.Sprintf("port gaming: %d", peerPort)
	}
	if peerPort == 5222 {
		return "WhatsApp", "port XMPP/WhatsApp 5222"
	}
	if peerPort == 3478 {
		return "WhatsApp", "port STUN 3478 (panggilan WhatsApp/WebRTC, perkiraan)"
	}
	return "Lainnya", fmt.Sprintf("IP tujuan %s:%d belum dikenal", peerIP, peerPort)
}

// ClassifySiteDomain memetakan domain PTR asli ke kategori aplikasi
// sebenarnya bila domainnya membuktikan (googlevideo=YouTube,
// tiktokcdn=TikTok, fbcdn=Facebook, dst). Domain CDN generik
// (akamai/cloudfront/fastly/1e100.net) tidak dikarang jadi aplikasi:
// kategori prefix dipertahankan, labelnya domain asli itu.
func ClassifySiteDomain(domain string) (string, bool) {
	d := strings.ToLower(domain)
	for _, e := range []struct {
		keys     []string
		category string
	}{
		{[]string{"googlevideo", "youtube", "ytimg"}, "YouTube"},
		{[]string{"tiktok", "bytedance", "musical.ly", "ibytedtos", "byteoversea"}, "TikTok"},
		{[]string{"whatsapp"}, "WhatsApp"},
		{[]string{"instagram"}, "Instagram"},
		{[]string{"facebook", "fbcdn", "fbsbx"}, "Facebook"},
		{[]string{"telegram", "t.me"}, "Telegram"},
		{[]string{"twitter", "twimg"}, "X"},
		{[]string{"discord"}, "Discord"},
		{[]string{"snapchat"}, "Snapchat"},
		{[]string{"threads"}, "Threads"},
		{[]string{"netflix", "nflx"}, "Streaming"},
		{[]string{"spotify"}, "Streaming"},
		{[]string{"steam", "valve"}, "Gaming"},
		{[]string{"roblox"}, "Gaming"},
	} {
		for _, k := range e.keys {
			if strings.Contains(d, k) {
				return e.category, true
			}
		}
	}
	return "", false
}

// Domain PTR hasil resolusi disimpan persisten di PostgreSQL
// (netflow_peer_domains) supaya tidak hilang restart/deploy dan
// ikut sinkron ori/backup bersama database. Tabel dibuat bila
// belum ada; kegagalan DDL tidak menggagalkan endpoint (jatuh ke
// cache memori), data sampel tidak disentuh.
var (
	peerDomainMu    sync.Mutex
	peerDomainReady bool
)

type peerDomainExecer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (r *Reader) ensurePeerDomainTable(ctx context.Context) bool {
	peerDomainMu.Lock()
	defer peerDomainMu.Unlock()
	if peerDomainReady {
		return true
	}
	ex, ok := r.db.(peerDomainExecer)
	if !ok {
		return false
	}
	if _, err := ex.Exec(ctx, `CREATE TABLE IF NOT EXISTS netflow_peer_domains (
		peer_ip text PRIMARY KEY,
		domain text NOT NULL DEFAULT '',
		resolved_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return false
	}
	peerDomainReady = true
	return true
}

// resolvePeerDomains: cache database dulu (segar <6 jam), sisanya
// PTR paralel lalu disimpan ke database (termasuk hasil kosong,
// supaya tidak di-lookup berulang; segar ulang sesudah 6 jam).
func (r *Reader) resolvePeerDomains(ctx context.Context, peers []string) map[string]string {
	domains := make(map[string]string, len(peers))
	if len(peers) == 0 {
		return domains
	}
	dbOK := r.ensurePeerDomainTable(ctx)
	if dbOK {
		if rows, err := r.db.Query(ctx,
			`SELECT peer_ip, domain FROM netflow_peer_domains
			 WHERE peer_ip = ANY($1) AND resolved_at > now() - interval '6 hours'`,
			peers); err == nil {
			for rows.Next() {
				var ip, d string
				if err := rows.Scan(&ip, &d); err == nil {
					domains[ip] = d
				}
			}
			rows.Close()
		}
	}
	missing := []string{}
	for _, p := range peers {
		if _, ok := domains[p]; !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return domains
	}
	// PTR tidak memblokir endpoint: dulu 2.000 peer x timeout 400ms
	// /64 paralel membuat Situs ±12 detik dan frontend jatuh ke
	// cadangan sesi terpotong. Yang belum ada di cache database
	// diselesaikan di latar belakang lalu disimpan; permintaan ini
	// memakai label pemilik cache/prefix yang sudah jelas, hasil
	// PTR tampil pada refresh cache agregat berikutnya.
	r.resolvePeerDomainsAsync(missing, dbOK, lookupDomainFn)
	return domains
}

var peerResolveInflight sync.Map // ip -> struct{}{}

func (r *Reader) resolvePeerDomainsAsync(missing []string, dbOK bool, lookup func(context.Context, string) string) {
	todo := []string{}
	for _, p := range missing {
		if _, loaded := peerResolveInflight.LoadOrStore(p, struct{}{}); !loaded {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		domains := make(map[string]string, len(todo))
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 64)
		for _, p := range todo {
			wg.Add(1)
			go func(ip string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				d := lookup(ctx, ip)
				mu.Lock()
				domains[ip] = d
				mu.Unlock()
			}(p)
		}
		wg.Wait()
		for _, p := range todo {
			peerResolveInflight.Delete(p)
		}
		if dbOK {
			if ex, ok := r.db.(peerDomainExecer); ok {
				ips := make([]string, 0, len(todo))
				doms := make([]string, 0, len(todo))
				for _, p := range todo {
					ips = append(ips, p)
					doms = append(doms, domains[p])
				}
				_, _ = ex.Exec(ctx, `INSERT INTO netflow_peer_domains (peer_ip, domain, resolved_at)
				SELECT u.peer_ip, u.domain, now() FROM unnest($1::text[], $2::text[]) AS u(peer_ip, domain)
				ON CONFLICT (peer_ip) DO UPDATE
				SET domain = EXCLUDED.domain, resolved_at = now()`, ips, doms)
			}
		}
	}()
}

func appForPeerPort(protocol string, peerPort int) string {
	switch strings.ToUpper(protocol) {
	case "ICMP":
		return "ICMP"
	case "UDP":
		switch peerPort {
		case 53:
			return "DNS"
		case 443:
			return "QUIC"
		case 123:
			return "NTP"
		case 27015:
			return "Steam"
		}
	default:
		switch peerPort {
		case 443:
			return "HTTPS"
		case 80:
			return "HTTP"
		case 5222:
			return "WhatsApp"
		case 22:
			return "SSH"
		case 53:
			return "DNS"
		}
	}
	return "Lainnya"
}

// Cache PTR domain asli per IP lawan (reverse DNS), TTL 6 jam.
var (
	ptrMu    sync.Mutex
	ptrCache = map[string]struct {
		domain string
		at     time.Time
	}{}
)

// lookupDomainFn dapat diganti tes supaya deterministik tanpa DNS live.
var lookupDomainFn = lookupDomain

func lookupDomain(ctx context.Context, ip string) string {
	ptrMu.Lock()
	if e, ok := ptrCache[ip]; ok && time.Since(e.at) < 6*time.Hour {
		ptrMu.Unlock()
		return e.domain
	}
	ptrMu.Unlock()
	domain := ""
	lctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	names, err := net.DefaultResolver.LookupAddr(lctx, ip)
	cancel()
	if err == nil && len(names) > 0 {
		domain = strings.TrimSuffix(names[0], ".")
	}
	ptrMu.Lock()
	ptrCache[ip] = struct {
		domain string
		at     time.Time
	}{domain, time.Now()}
	ptrMu.Unlock()
	return domain
}

// sitesRows menjalankan agregasi SQL penuh satu rentang. liveOnly
// membatasi ke bucket captured_at terakhir (5 menit) dalam rentang
// untuk filter yang sama: "sedang dibuka saat scan terakhir".
// Tanpa LIMIT: semua baris peer hasil GROUP BY dikembalikan.
func (r *Reader) sitesRows(ctx context.Context, from time.Time, routerID, customerID, customerName string, liveOnly bool) ([]CustomerSiteRecord, error) {
	// Riwayat >48 jam dari rollup per jam + mentah; liveOnly tetap
	// mentah saja (bucket 5 menit terakhir).
	src := "netflow_samples"
	if !liveOnly {
		r.ensureRollupForRead(ctx, from)
		src = sourceSQL(from)
	}
	query := fmt.Sprintf(`
		SELECT
			COALESCE(ns.customer_id::text, ''),
			COALESCE(c.name, 'Belum terpetakan'),
			COALESCE(c.pppoe_username, ''),
			MAX(CASE WHEN ns.direction = 'down' THEN ns.dst_ip ELSE ns.src_ip END) AS client_ip,
			CASE WHEN ns.direction = 'down' THEN ns.src_ip ELSE ns.dst_ip END AS peer_ip,
			CASE WHEN ns.direction = 'down' THEN ns.src_port ELSE ns.dst_port END AS peer_port,
			ns.protocol,
			COALESCE(SUM(CASE WHEN ns.direction = 'down' THEN ns.bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN ns.direction = 'up' THEN ns.bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(ns.flows), 0)::bigint,
			COALESCE(SUM(ns.packets), 0)::bigint,
			EXTRACT(EPOCH FROM MAX(ns.captured_at))::bigint
		FROM %s ns
		LEFT JOIN customers c ON c.id = ns.customer_id
		WHERE ns.captured_at >= $1`, src)
	args := []any{from}
	add := func(cond string, val any) {
		args = append(args, val)
		query += fmt.Sprintf(cond, len(args))
	}
	if routerID != "" {
		add(" AND ns.router_id = $%d", routerID)
	}
	if customerID != "" {
		add(" AND ns.customer_id::text = $%d", customerID)
	} else if customerName != "" {
		add(" AND COALESCE(c.name, 'Belum terpetakan') = $%d", customerName)
	}
	if liveOnly {
		// Bucket terakhir pelanggan ini: subquery memakai filter yang
		// sama persis (argumen $1..$n yang sudah terkumpul).
		sub := " AND ns.captured_at = (SELECT MAX(ns2.captured_at) FROM netflow_samples ns2 LEFT JOIN customers c2 ON c2.id = ns2.customer_id WHERE ns2.captured_at >= $1"
		n := 1
		if routerID != "" {
			n++
			sub += fmt.Sprintf(" AND ns2.router_id = $%d", n)
		}
		if customerID != "" {
			n++
			sub += fmt.Sprintf(" AND ns2.customer_id::text = $%d", n)
		} else if customerName != "" {
			n++
			sub += fmt.Sprintf(" AND COALESCE(c2.name, 'Belum terpetakan') = $%d", n)
		}
		query += sub + ")"
	}
	// Tanpa ORDER BY: planner memakai HashAggregate (sort grup
	// 80 ribu baris di disk dulu ±1 detik); urutan terbesar
	// dikerjakan Go sesudah scan.
	query += ` GROUP BY 1, 2, 3, 5, 6, 7`

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sites query: %w", err)
	}
	defer rows.Close()
	out := []CustomerSiteRecord{}
	for rows.Next() {
		var rec CustomerSiteRecord
		var protocol string
		if err := rows.Scan(&rec.CustomerID, &rec.CustomerName, &rec.Pppoe, &rec.ClientIP,
			&rec.PeerIP, &rec.PeerPort, &protocol, &rec.Download, &rec.Upload,
			&rec.Sessions, &rec.Packets, &rec.LastSeen); err != nil {
			return nil, err
		}
		rec.Bytes = rec.Download + rec.Upload
		rec.Flows = rec.Sessions
		rec.App = appForPeerPort(protocol, rec.PeerPort)
		rec.Category, rec.Basis = ClassifySitePeer(rec.PeerIP, rec.PeerPort, rec.App)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out, nil
}

var sitesIndexOnce sync.Once

// ensureSitesIndexAsync membuat index penutup query Situs sekali
// di latar belakang (tidak memblokir permintaan pertama).
func (r *Reader) ensureSitesIndexAsync() {
	sitesIndexOnce.Do(func() {
		ex, ok := r.db.(peerDomainExecer)
		if !ok {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			_, _ = ex.Exec(ctx, `CREATE INDEX IF NOT EXISTS netflow_sites_cover_idx
				ON netflow_samples (captured_at, customer_id, direction, src_ip, dst_ip, src_port, dst_port, protocol)
				INCLUDE (bytes, flows, packets, router_id)`)
		}()
	})
}

func siteCustKey(rec CustomerSiteRecord) string {
	if rec.CustomerID != "" {
		return rec.CustomerID
	}
	return rec.CustomerName + "|" + rec.ClientIP
}

// Sites mengagregat seluruh sampel rentang terpilih di SQL
// (PostgreSQL persisten; mentah 48 jam + rollup per jam 8 hari,
// jadi riwayat 7 hari tidak hilang saat restart/deploy).
// Tanpa filter pelanggan payload diringkas per pelanggan x kategori
// + Lainnya per IP lawan. Dengan customerID/customerName payload
// lengkap per pelanggan itu: semua situs/kategori/domain riwayat
// rentang + bagian live bucket terakhir, tanpa potongan top-N.
type sitesCacheEntry struct {
	data *SitesData
	at   time.Time
}

type sitesCall struct {
	done chan struct{}
	data *SitesData
	err  error
}

// Cache agregat Situs 90 detik + stale-while-revalidate +
// singleflight: scan SQL penuh semua data tetap jalan di latar
// belakang, permintaan frontend tidak menunggu ±12 detik dan
// tidak jatuh ke cadangan sesi terpotong. Bucket sampel 5 menit,
// jadi cache 90 detik tidak menyembunyikan bucket baru lama.
const sitesCacheTTL = 90 * time.Second

func (r *Reader) Sites(ctx context.Context, rangeStr string, routerID string, customerID string, customerName string) (*SitesData, error) {
	switch rangeStr {
	case "1h", "6h", "12h", "24h", "3d", "7d", "30d":
	default:
		rangeStr = "1h"
	}
	r.ensureSitesIndexAsync()
	key := rangeStr + "|" + routerID + "|" + customerID + "|" + customerName
	r.sitesMu.Lock()
	if r.sitesCache == nil {
		r.sitesCache = map[string]*sitesCacheEntry{}
		r.sitesInflight = map[string]*sitesCall{}
	}
	if e, ok := r.sitesCache[key]; ok {
		if time.Since(e.at) < sitesCacheTTL {
			r.sitesMu.Unlock()
			return e.data, nil
		}
		if _, busy := r.sitesInflight[key]; !busy {
			call := &sitesCall{done: make(chan struct{})}
			r.sitesInflight[key] = call
			go r.refreshSitesCache(key, call, rangeStr, routerID, customerID, customerName)
		}
		r.sitesMu.Unlock()
		return e.data, nil
	}
	if call, busy := r.sitesInflight[key]; busy {
		r.sitesMu.Unlock()
		select {
		case <-call.done:
			return call.data, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &sitesCall{done: make(chan struct{})}
	r.sitesInflight[key] = call
	r.sitesMu.Unlock()
	r.refreshSitesCache(key, call, rangeStr, routerID, customerID, customerName)
	return call.data, call.err
}

func (r *Reader) seedSitesCache(key string, data *SitesData) {
	r.sitesMu.Lock()
	if r.sitesCache == nil {
		r.sitesCache = map[string]*sitesCacheEntry{}
		r.sitesInflight = map[string]*sitesCall{}
	}
	if _, ok := r.sitesCache[key]; !ok {
		r.sitesCache[key] = &sitesCacheEntry{data: data, at: time.Now().Add(-time.Hour)}
	}
	r.sitesMu.Unlock()
}

// SitesWait seperti Sites tetapi menunggu refresh selesai (prewarm
// berkala serial); entri segar <45 detik langsung kembali.
func (r *Reader) SitesWait(ctx context.Context, rangeStr string, routerID string, customerID string, customerName string) (*SitesData, error) {
	key := rangeStr + "|" + routerID + "|" + customerID + "|" + customerName
	r.sitesMu.Lock()
	if r.sitesCache == nil {
		r.sitesCache = map[string]*sitesCacheEntry{}
		r.sitesInflight = map[string]*sitesCall{}
	}
	if e, ok := r.sitesCache[key]; ok && time.Since(e.at) < 45*time.Second {
		r.sitesMu.Unlock()
		return e.data, nil
	}
	if call, busy := r.sitesInflight[key]; busy {
		r.sitesMu.Unlock()
		select {
		case <-call.done:
			return call.data, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &sitesCall{done: make(chan struct{})}
	r.sitesInflight[key] = call
	r.sitesMu.Unlock()
	go r.refreshSitesCache(key, call, rangeStr, routerID, customerID, customerName)
	select {
	case <-call.done:
		return call.data, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Reader) refreshSitesCache(key string, call *sitesCall, rangeStr, routerID, customerID, customerName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	start := time.Now()
	if err := r.acquireHeavy(ctx); err != nil {
		call.err = err
	} else {
		call.data, call.err = r.sitesCompute(ctx, rangeStr, routerID, customerID, customerName)
		r.releaseHeavy()
	}
	slog.Info("netflow refresh", "key", "sites|"+key, "duration", time.Since(start).String(), "err", call.err != nil)
	if call.err == nil && call.data != nil {
		r.persistSnapshot("sites|"+key, call.data)
	}
	r.sitesMu.Lock()
	if call.err == nil && call.data != nil {
		if r.sitesCache == nil {
			r.sitesCache = map[string]*sitesCacheEntry{}
		}
		r.sitesCache[key] = &sitesCacheEntry{data: call.data, at: time.Now()}
	}
	delete(r.sitesInflight, key)
	r.sitesMu.Unlock()
	close(call.done)
}

func (r *Reader) sitesCompute(ctx context.Context, rangeStr string, routerID string, customerID string, customerName string) (*SitesData, error) {
	d := parseRangeDuration(rangeStr)
	now := time.Now()
	from := now.Add(-d)
	perCustomer := customerID != "" || customerName != ""

	history, err := r.sitesRows(ctx, from, routerID, customerID, customerName, false)
	if err != nil {
		return nil, err
	}
	live := []CustomerSiteRecord{}
	if perCustomer {
		live, err = r.sitesRows(ctx, from, routerID, customerID, customerName, true)
		if err != nil {
			return nil, err
		}
	}

	// Domain asli semua peer (bukan hanya Lainnya): CDN Cache dan
	// Belum terpetakan wajib bernama situs/domain hasil PTR, dan
	// kategori diperbaiki bila domain membuktikan aplikasi
	// sebenarnya. NetFlow tidak membawa SNI, jadi buktinya PTR +
	// prefix + port; yang tidak terbaca tetap IP + label belum
	// terbaca, tidak dikarang. Global dibatasi 2.000 peer terbesar
	// per permintaan (hasil tersimpan DB, cakupan tumbuh tiap
	// polling); per pelanggan semua peer-nya (maks 5.000).
	peerBytes := map[string]int64{}
	for _, rec := range append(append([]CustomerSiteRecord{}, history...), live...) {
		if rec.PeerIP != "0.0.0.0" && rec.PeerIP != "" {
			peerBytes[rec.PeerIP] += rec.Bytes
		}
	}
	peers := make([]string, 0, len(peerBytes))
	for p := range peerBytes {
		peers = append(peers, p)
	}
	sort.Slice(peers, func(i, j int) bool { return peerBytes[peers[i]] > peerBytes[peers[j]] })
	peerLimit := 2000
	if perCustomer {
		peerLimit = 5000
	}
	if len(peers) > peerLimit {
		peers = peers[:peerLimit]
	}
	domains := r.resolvePeerDomains(ctx, peers)
	applyDomain := func(recs []CustomerSiteRecord) {
		for i := range recs {
			d := domains[recs[i].PeerIP]
			if d == "" {
				if _, label, basis, ok := knownCachePeer(recs[i].PeerIP); ok {
					recs[i].Domain = label
					recs[i].Basis = basis + ": " + recs[i].PeerIP
				}
				continue
			}
			recs[i].Domain = d
			recs[i].Basis = "domain PTR asli: " + d
			if cat, ok := ClassifySiteDomain(d); ok {
				recs[i].Category = cat
			}
		}
	}
	applyDomain(history)
	applyDomain(live)

	out := &SitesData{
		Range:         rangeStr,
		From:          from.Unix(),
		GeneratedAt:   now.Unix(),
		CustomerID:    customerID,
		GroupedRows:   len(history),
		Categories:    []SiteCategoryRecord{},
		CustomerSites: []CustomerSiteRecord{},
		LiveSites:     []CustomerSiteRecord{},
		Lainnya:       []CustomerSiteRecord{},
	}
	type catAcc struct {
		rec       SiteCategoryRecord
		customers map[string]bool
		peers     map[string]bool
	}
	cats := map[string]*catAcc{}
	customerSet := map[string]bool{}
	for _, rec := range history {
		out.TotalBytes += rec.Bytes
		out.Download += rec.Download
		out.Upload += rec.Upload
		out.TotalSessions += rec.Sessions
		out.TotalFlows += rec.Flows
		custKey := siteCustKey(rec)
		customerSet[custKey] = true
		acc, ok := cats[rec.Category]
		if !ok {
			acc = &catAcc{
				rec:       SiteCategoryRecord{Category: rec.Category, Basis: rec.Basis},
				customers: map[string]bool{},
				peers:     map[string]bool{},
			}
			cats[rec.Category] = acc
		}
		acc.rec.Download += rec.Download
		acc.rec.Upload += rec.Upload
		acc.rec.Bytes += rec.Bytes
		acc.rec.Sessions += rec.Sessions
		acc.rec.Flows += rec.Flows
		acc.rec.Packets += rec.Packets
		if rec.LastSeen > acc.rec.LastSeen {
			acc.rec.LastSeen = rec.LastSeen
		}
		acc.customers[custKey] = true
		acc.peers[rec.PeerIP] = true
	}
	out.Customers = len(customerSet)
	for _, acc := range cats {
		acc.rec.Customers = len(acc.customers)
		acc.rec.Peers = len(acc.peers)
		out.Categories = append(out.Categories, acc.rec)
	}
	sort.Slice(out.Categories, func(i, j int) bool {
		return out.Categories[i].Bytes > out.Categories[j].Bytes
	})

	if perCustomer {
		// Lengkap: semua baris peer riwayat + live, tanpa agregasi
		// per kategori dan tanpa potongan top-N.
		out.CustomerSites = history
		out.LiveSites = live
		for _, rec := range live {
			if rec.LastSeen > out.LiveBucketAt {
				out.LiveBucketAt = rec.LastSeen
			}
		}
		for _, rec := range history {
			if rec.Category == "Lainnya" {
				out.Lainnya = append(out.Lainnya, rec)
			}
		}
		return out, nil
	}

	// Payload global diringkas tanpa memotong scan: per pelanggan x
	// kategori (contoh IP/domain terbesar dipertahankan) dan Lainnya
	// per IP lawan + domain asli. Total kategori di atas tetap dari
	// seluruh baris SQL; groupedRows = baris grup penuh sebelum ringkas.
	type aggKey struct{ a, b string }
	custAgg := map[aggKey]*CustomerSiteRecord{}
	custOrder := []aggKey{}
	lainAgg := map[string]*CustomerSiteRecord{}
	lainCustomers := map[string]map[string]bool{}
	for _, rec := range history {
		k := aggKey{siteCustKey(rec), rec.Category}
		cur, ok := custAgg[k]
		if !ok {
			cp := rec
			cur = &cp
			custAgg[k] = cur
			custOrder = append(custOrder, k)
		} else {
			if rec.Bytes > cur.Bytes {
				keep := *cur
				*cur = rec
				cur.Download, cur.Upload, cur.Bytes = keep.Download, keep.Upload, keep.Bytes
				cur.Sessions, cur.Flows, cur.Packets = keep.Sessions, keep.Flows, keep.Packets
				if keep.LastSeen > cur.LastSeen {
					cur.LastSeen = keep.LastSeen
				}
			}
			cur.Download += rec.Download
			cur.Upload += rec.Upload
			cur.Bytes += rec.Bytes
			cur.Sessions += rec.Sessions
			cur.Flows += rec.Flows
			cur.Packets += rec.Packets
			if rec.LastSeen > cur.LastSeen {
				cur.LastSeen = rec.LastSeen
			}
		}
		if rec.Category == "Lainnya" {
			la, ok := lainAgg[rec.PeerIP]
			if !ok {
				cp := rec
				la = &cp
				lainAgg[rec.PeerIP] = la
				lainCustomers[rec.PeerIP] = map[string]bool{}
			} else {
				if rec.Bytes > la.Bytes {
					la.CustomerID = rec.CustomerID
					la.CustomerName = rec.CustomerName
				}
				la.Download += rec.Download
				la.Upload += rec.Upload
				la.Bytes += rec.Bytes
				la.Sessions += rec.Sessions
				la.Flows += rec.Flows
				la.Packets += rec.Packets
				if rec.LastSeen > la.LastSeen {
					la.LastSeen = rec.LastSeen
				}
				if la.Domain == "" {
					la.Domain = rec.Domain
					la.Basis = rec.Basis
				}
			}
			lainCustomers[rec.PeerIP][siteCustKey(rec)] = true
		}
	}
	for _, k := range custOrder {
		out.CustomerSites = append(out.CustomerSites, *custAgg[k])
	}
	sort.Slice(out.CustomerSites, func(i, j int) bool {
		return out.CustomerSites[i].Bytes > out.CustomerSites[j].Bytes
	})
	for ip, la := range lainAgg {
		la.Customers = len(lainCustomers[ip])
		out.Lainnya = append(out.Lainnya, *la)
	}
	sort.Slice(out.Lainnya, func(i, j int) bool {
		return out.Lainnya[i].Bytes > out.Lainnya[j].Bytes
	})
	return out, nil
}
