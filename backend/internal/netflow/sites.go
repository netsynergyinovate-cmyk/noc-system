package netflow

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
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
	Category  string `json:"category"`
	Basis     string `json:"basis"`
	Download  int64  `json:"download"`
	Upload    int64  `json:"upload"`
	Bytes     int64  `json:"bytes"`
	Sessions  int64  `json:"sessions"`
	Packets   int64  `json:"packets"`
	Customers int    `json:"customers"`
	Peers     int    `json:"peers"`
	LastSeen  int64  `json:"lastSeen"`
}

// CustomerSiteRecord satu baris pelanggan x kategori x IP lawan.
type CustomerSiteRecord struct {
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
	Packets      int64  `json:"packets"`
	LastSeen     int64  `json:"lastSeen"`
}

// SitesData hasil agregasi penuh satu rentang.
type SitesData struct {
	Range         string               `json:"range"`
	TotalBytes    int64                `json:"totalBytes"`
	Download      int64                `json:"download"`
	Upload        int64                `json:"upload"`
	TotalSessions int64                `json:"totalSessions"`
	Customers     int                  `json:"customers"`
	GroupedRows   int                  `json:"groupedRows"`
	Categories    []SiteCategoryRecord `json:"categories"`
	CustomerSites []CustomerSiteRecord `json:"customerSites"`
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

func lookupDomain(ctx context.Context, ip string) string {
	ptrMu.Lock()
	if e, ok := ptrCache[ip]; ok && time.Since(e.at) < 6*time.Hour {
		ptrMu.Unlock()
		return e.domain
	}
	ptrMu.Unlock()
	domain := ""
	lctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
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

// Sites mengagregat seluruh sampel rentang terpilih di SQL.
func (r *Reader) Sites(ctx context.Context, rangeStr string, routerID string) (*SitesData, error) {
	if rangeStr == "" {
		rangeStr = "1h"
	}
	d := parseRangeDuration(rangeStr)
	from := time.Now().Add(-d)

	query := `
		SELECT
			COALESCE(c.name, 'Belum terpetakan'),
			COALESCE(c.pppoe_username, ''),
			CASE WHEN ns.direction = 'down' THEN ns.dst_ip ELSE ns.src_ip END AS client_ip,
			CASE WHEN ns.direction = 'down' THEN ns.src_ip ELSE ns.dst_ip END AS peer_ip,
			CASE WHEN ns.direction = 'down' THEN ns.src_port ELSE ns.dst_port END AS peer_port,
			ns.protocol,
			COALESCE(SUM(CASE WHEN ns.direction = 'down' THEN ns.bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN ns.direction = 'up' THEN ns.bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(ns.flows), 0)::bigint,
			COALESCE(SUM(ns.packets), 0)::bigint,
			EXTRACT(EPOCH FROM MAX(ns.captured_at))::bigint
		FROM netflow_samples ns
		LEFT JOIN customers c ON c.id = ns.customer_id
		WHERE ns.captured_at >= $1`
	args := []any{from}
	if routerID != "" {
		query += " AND ns.router_id = $2"
		args = append(args, routerID)
	}
	query += ` GROUP BY 1, 2, 3, 4, 5, 6 ORDER BY SUM(ns.bytes) DESC`

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sites query: %w", err)
	}
	defer rows.Close()

	out := &SitesData{
		Range:         rangeStr,
		Categories:    []SiteCategoryRecord{},
		CustomerSites: []CustomerSiteRecord{},
		Lainnya:       []CustomerSiteRecord{},
	}
	type catAcc struct {
		rec       SiteCategoryRecord
		customers map[string]bool
		peers     map[string]bool
	}
	cats := map[string]*catAcc{}
	customerSet := map[string]bool{}

	for rows.Next() {
		var rec CustomerSiteRecord
		var protocol string
		if err := rows.Scan(&rec.CustomerName, &rec.Pppoe, &rec.ClientIP,
			&rec.PeerIP, &rec.PeerPort, &protocol, &rec.Download, &rec.Upload,
			&rec.Sessions, &rec.Packets, &rec.LastSeen); err != nil {
			return nil, err
		}
		rec.Bytes = rec.Download + rec.Upload
		rec.App = appForPeerPort(protocol, rec.PeerPort)
		rec.Category, rec.Basis = ClassifySitePeer(rec.PeerIP, rec.PeerPort, rec.App)
		out.CustomerSites = append(out.CustomerSites, rec)
		out.TotalBytes += rec.Bytes
		out.Download += rec.Download
		out.Upload += rec.Upload
		out.TotalSessions += rec.Sessions
		customerSet[rec.CustomerName+"|"+rec.ClientIP] = true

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
		acc.rec.Packets += rec.Packets
		if rec.LastSeen > acc.rec.LastSeen {
			acc.rec.LastSeen = rec.LastSeen
		}
		acc.customers[rec.CustomerName] = true
		acc.peers[rec.PeerIP] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out.Customers = len(customerSet)
	out.GroupedRows = len(out.CustomerSites)

	for _, acc := range cats {
		acc.rec.Customers = len(acc.customers)
		acc.rec.Peers = len(acc.peers)
		out.Categories = append(out.Categories, acc.rec)
	}
	sort.Slice(out.Categories, func(i, j int) bool {
		return out.Categories[i].Bytes > out.Categories[j].Bytes
	})

	// Lainnya dirinci per pelanggan + IP lawan, domain PTR asli.
	// Resolusi dibatasi 400 IP terbesar, paralel, cache 6 jam;
	// baris selebihnya tetap tampil dengan IP-nya.
	lainnyaIdx := []int{}
	peerSet := map[string]bool{}
	for i, rec := range out.CustomerSites {
		if rec.Category == "Lainnya" {
			lainnyaIdx = append(lainnyaIdx, i)
			peerSet[rec.PeerIP] = true
		}
	}
	peers := make([]string, 0, len(peerSet))
	for p := range peerSet {
		peers = append(peers, p)
	}
	// Urut IP lawan Lainnya menurut total byte terbesar dulu.
	peerBytes := map[string]int64{}
	for _, i := range lainnyaIdx {
		peerBytes[out.CustomerSites[i].PeerIP] += out.CustomerSites[i].Bytes
	}
	sort.Slice(peers, func(i, j int) bool { return peerBytes[peers[i]] > peerBytes[peers[j]] })
	if len(peers) > 400 {
		peers = peers[:400]
	}
	domains := make(map[string]string, len(peers))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for _, p := range peers {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d := lookupDomain(ctx, ip)
			mu.Lock()
			domains[ip] = d
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	for _, i := range lainnyaIdx {
		if d := domains[out.CustomerSites[i].PeerIP]; d != "" {
			out.CustomerSites[i].Domain = d
			out.CustomerSites[i].Basis = "domain PTR asli: " + d
		}
		out.Lainnya = append(out.Lainnya, out.CustomerSites[i])
	}
	return out, nil
}
