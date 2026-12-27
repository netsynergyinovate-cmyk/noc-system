package netflow

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReaderDB adalah interface pembacaan database (pgxpool.Pool memenuhi ini).
type ReaderDB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type Reader struct {
	db ReaderDB

	sitesMu       sync.Mutex
	sitesCache    map[string]*sitesCacheEntry
	sitesInflight map[string]*sitesCall

	cacheMu  sync.Mutex
	cache    map[string]*readerCacheEntry
	inflight map[string]*readerCall

	// heavySem: hanya SATU query agregat NetFlow berat jalan pada satu
	// waktu. Dulu refresh 6j/12j/1h/3h/7h x 5 endpoint jalan paralel
	// memperebutkan HDD ORI: semua 49-60 detik, load 10-17, endpoint
	// lain ikut 500. Serial: satu query selesai jauh lebih cepat,
	// sisanya dilayani cache basi (stale-while-revalidate).
	heavySem  chan struct{}
	snapMu    sync.Mutex
	snapReady bool
}

func NewReader(db ReaderDB) *Reader {
	return &Reader{db: db, heavySem: make(chan struct{}, 1)}
}

// acquireHeavy mengambil giliran query berat; batal bila ctx habis.
func (r *Reader) acquireHeavy(ctx context.Context) error {
	if r.heavySem == nil {
		return nil
	}
	select {
	case r.heavySem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Reader) releaseHeavy() {
	if r.heavySem == nil {
		return
	}
	select {
	case <-r.heavySem:
	default:
	}
}


// cacheTTL: rentang panjang tidak perlu refresh 60 detik. Prewarm
// PR128 me-refresh 30 kunci tiap siklus >45 detik = scan mentah
// tanpa henti, load ORI 31, halaman pengguna ikut lama. TTL:
// 1j 60dtk, 6j 5mnt, 12j/1h 15mnt, 3h/7h 30mnt. Pengguna tetap
// dilayani cache seketika; angka rentang panjang memang agregat lama.
func cacheTTL(key string) time.Duration {
	switch {
	case strings.Contains(key, "|7d"), strings.Contains(key, "RangeStr:7d"), strings.Contains(key, "|3d"), strings.Contains(key, "RangeStr:3d"):
		return 30 * time.Minute
	case strings.Contains(key, "|24h"), strings.Contains(key, "RangeStr:24h"), strings.Contains(key, "|12h"), strings.Contains(key, "RangeStr:12h"):
		return 15 * time.Minute
	case strings.Contains(key, "|6h"), strings.Contains(key, "RangeStr:6h"):
		return 5 * time.Minute
	default:
		return 60 * time.Second
	}
}

func loadAvg1() float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(raw))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// SummaryData mewakili agregat trafik masuk/keluar.
type SummaryData struct {
	RxBytes            int64    `json:"rxBytes"`
	TxBytes            int64    `json:"txBytes"`
	TotalBytes         int64    `json:"totalBytes"`
	RxBps              float64  `json:"rxBps"`
	TxBps              float64  `json:"txBps"`
	TotalBps           float64  `json:"totalBps"`
	Packets            int64    `json:"packets"`
	Flows              int64    `json:"flows"`
	UplinkCapacityBps  *int64   `json:"uplinkCapacityBps"`  // nil bila tidak terdefinisi ("tidak dapat dibaca")
	UplinkUsagePercent *float64 `json:"uplinkUsagePercent"` // nil bila tidak terdefinisi ("tidak dapat dibaca")
	UplinkRemainingBps *int64   `json:"uplinkRemainingBps"` // nil bila tidak terdefinisi
	BusyInterfaceName  *string  `json:"busyInterfaceName"`  // nil bila tidak diketahui
	BusyRouterName     *string  `json:"busyRouterName"`     // nil bila tidak diketahui
	BusyThroughputBps  *float64 `json:"busyThroughputBps"`  // nil bila tidak diketahui
	// Upgrade Ringkasan: laju bucket 5 menit terakhir (paling dekat real-time
	// dari data tersimpan), total hari ini (WIB), puncak & rata-rata rentang.
	CurrentRxBps    float64 `json:"currentRxBps"`
	CurrentTxBps    float64 `json:"currentTxBps"`
	CurrentAt       int64   `json:"currentAt"` // epoch bucket terakhir, 0 bila kosong
	TodayRxBytes    int64   `json:"todayRxBytes"`
	TodayTxBytes    int64   `json:"todayTxBytes"`
	TodayTotalBytes int64   `json:"todayTotalBytes"`
	PeakBps         float64 `json:"peakBps"`
	PeakAt          int64   `json:"peakAt"`
	AvgBps          float64 `json:"avgBps"`
	MappedCustomers int64   `json:"mappedCustomers"`
	// Series: laju per bucket 5 menit pada rentang (grafik garis); bucket
	// berjalan memakai waktu berlalu, bukan 300 detik penuh.
	Series []SummaryPoint `json:"series"`
}

// SummaryPoint satu titik seri bucket.
type SummaryPoint struct {
	At    int64   `json:"at"`
	RxBps float64 `json:"rxBps"`
	TxBps float64 `json:"txBps"`
}

// TopTalkerRecord mewakili pelanggan/IP pemakai terbesar.
type TopTalkerRecord struct {
	IP            string  `json:"ip"`
	CustomerID    *string `json:"customerId"`
	CustomerName  *string `json:"customerName"`
	PppoeUsername *string `json:"pppoeUsername"`
	PlanMbps      *int    `json:"planMbps"`
	OdpName       *string `json:"odpName"`
	RxBytes       int64   `json:"rxBytes"`
	TxBytes       int64   `json:"txBytes"`
	TotalBytes    int64   `json:"totalBytes"`
	Packets       int64   `json:"packets"`
	Flows         int64   `json:"flows"`
	ThroughputBps float64 `json:"throughputBps"`
	TopProtocol   string  `json:"topProtocol"`
	IsMapped      bool    `json:"isMapped"`
}

// CustomerUsageRecord mewakili pemakaian per pelanggan sebagai bahan FUP.
type CustomerUsageRecord struct {
	CustomerID        string   `json:"customerId"`
	CustomerName      string   `json:"customerName"`
	PppoeUsername     string   `json:"pppoeUsername"`
	PlanMbps          int      `json:"planMbps"`
	OdpName           *string  `json:"odpName"`
	RxBytes           int64    `json:"rxBytes"`
	TxBytes           int64    `json:"txBytes"`
	TotalBytes        int64    `json:"totalBytes"`
	Packets           int64    `json:"packets"`
	Flows             int64    `json:"flows"`
	PeakThroughputBps *float64 `json:"peakThroughputBps"` // nil bila belum terukur
	PeakTime          *int64   `json:"peakTime"`          // nil bila belum terukur
	FupLimitBytes     *int64   `json:"fupLimitBytes"`     // nil bila tidak ditetapkan di paket
	FupUsagePercent   *float64 `json:"fupUsagePercent"`   // nil bila FUP tidak ada
	Status            string   `json:"status"`            // "normal", "warning", "exceeded", "untracked"
}

// SessionRecord mewakili detail satu sesi NetFlow.
type SessionRecord struct {
	ID            string  `json:"id"`
	RouterID      string  `json:"routerId"`
	RouterName    string  `json:"routerName"`
	CustomerID    *string `json:"customerId"`
	CustomerName  *string `json:"customerName"`
	PppoeUsername *string `json:"pppoeUsername"`
	App           string  `json:"app"`
	Domain        string  `json:"domain"`
	Direction     string  `json:"direction"`
	SrcIP         string  `json:"srcIp"`
	SrcPort       int     `json:"srcPort"`
	DstIP         string  `json:"dstIp"`
	DstPort       int     `json:"dstPort"`
	Protocol      string  `json:"protocol"`
	Bytes         int64   `json:"bytes"`
	Packets       int     `json:"packets"`
	Flows         int     `json:"flows"`
	CapturedAt    int64   `json:"capturedAt"`
	PonPort       *string `json:"ponPort"`
}

func parseRangeDuration(rangeStr string) time.Duration {
	switch rangeStr {
	case "1h":
		return time.Hour
	case "6h":
		return 6 * time.Hour
	case "12h":
		return 12 * time.Hour
	case "24h":
		return 24 * time.Hour
	case "3d":
		return 3 * 24 * time.Hour
	case "7d":
		return 7 * 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	default:
		return time.Hour
	}
}

type readerCacheEntry struct {
	at   time.Time
	data any
}
type readerCall struct {
	done chan struct{}
	data any
	err  error
}

// cached: cache 60 detik + stale-while-revalidate + singleflight untuk
// semua query NetFlow berat. Polling duplikat tidak menumpuk scan DB;
// data basi langsung tampil <2 detik, refresh jalan di latar.
func cached[T any](r *Reader, ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	r.cacheMu.Lock()
	if r.cache == nil {
		r.cache = map[string]*readerCacheEntry{}
		r.inflight = map[string]*readerCall{}
	}
	if e, ok := r.cache[key]; ok {
		if time.Since(e.at) >= cacheTTL(key) {
			if _, busy := r.inflight[key]; !busy {
				call := &readerCall{done: make(chan struct{})}
				r.inflight[key] = call
				go runCached(r, key, call, fn)
			}
		}
		r.cacheMu.Unlock()
		return e.data.(T), nil
	}
	if call, busy := r.inflight[key]; busy {
		r.cacheMu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return zero, call.err
			}
			return call.data.(T), nil
		case <-ctx.Done():
			return zero, ctx.Err()
		}
	}
	call := &readerCall{done: make(chan struct{})}
	r.inflight[key] = call
	r.cacheMu.Unlock()
	// Query cold-cache jalan di konteks latar terlepas dari permintaan:
	// timeout frontend 10 detik tidak membatalkan query, jadi cache
	// tetap terisi dan polling berikutnya langsung <2 detik. Dulu
	// query memakai ctx permintaan, tiap timeout membatalkannya dan
	// cache tidak pernah terisi (500/timeout beruntun).
	go runCached(r, key, call, fn)
	select {
	case <-call.done:
		if call.err != nil {
			return zero, call.err
		}
		return call.data.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

func runCached[T any](r *Reader, key string, call *readerCall, fn func(context.Context) (T, error)) {
	bg, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()
	start := time.Now()
	if err := r.acquireHeavy(bg); err != nil {
		call.err = err
		r.cacheMu.Lock()
		delete(r.inflight, key)
		r.cacheMu.Unlock()
		close(call.done)
		return
	}
	d, err := fn(bg)
	r.releaseHeavy()
	slog.Info("netflow refresh", "key", key, "duration", time.Since(start).String(), "err", err != nil)
	if err == nil {
		r.persistSnapshot(key, d)
	}
	call.data, call.err = d, err
	r.cacheMu.Lock()
	if err == nil {
		if r.cache == nil {
			r.cache = map[string]*readerCacheEntry{}
		}
		r.cache[key] = &readerCacheEntry{at: time.Now(), data: d}
	}
	delete(r.inflight, key)
	r.cacheMu.Unlock()
	close(call.done)
}

// cachedWait seperti cached tetapi MENUNGGU refresh selesai walau
// ada entri basi. Dipakai prewarm berkala supaya siklusnya benar
// serial (cached biasa kembali seketika saat basi dan memicu semua
// rentang refresh paralel = thrash disk).
func cachedWait[T any](r *Reader, ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	r.cacheMu.Lock()
	if r.cache == nil {
		r.cache = map[string]*readerCacheEntry{}
		r.inflight = map[string]*readerCall{}
	}
	if e, ok := r.cache[key]; ok && time.Since(e.at) < cacheTTL(key) {
		r.cacheMu.Unlock()
		return e.data.(T), nil
	}
	if call, busy := r.inflight[key]; busy {
		r.cacheMu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return zero, call.err
			}
			return call.data.(T), nil
		case <-ctx.Done():
			return zero, ctx.Err()
		}
	}
	call := &readerCall{done: make(chan struct{})}
	r.inflight[key] = call
	r.cacheMu.Unlock()
	go runCached(r, key, call, fn)
	select {
	case <-call.done:
		if call.err != nil {
			return zero, call.err
		}
		return call.data.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Snapshot cache persisten: hasil refresh terakhir disimpan JSONB di
// PostgreSQL, dimuat lagi saat backend start. Sesudah restart/deploy
// permintaan pertama pengguna langsung dilayani snapshot (<2 detik)
// sambil refresh latar memperbarui, bukan menunggu scan cold-cache.
func (r *Reader) ensureSnapshotTable(ctx context.Context) bool {
	r.snapMu.Lock()
	defer r.snapMu.Unlock()
	if r.snapReady {
		return true
	}
	ex, ok := r.db.(peerDomainExecer)
	if !ok {
		return false
	}
	if _, err := ex.Exec(ctx, `CREATE TABLE IF NOT EXISTS netflow_cache_snapshots (
		key text PRIMARY KEY,
		payload jsonb NOT NULL,
		updated_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return false
	}
	r.snapReady = true
	return true
}

func (r *Reader) persistSnapshot(key string, data any) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if !r.ensureSnapshotTable(ctx) {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	ex := r.db.(peerDomainExecer)
	_, _ = ex.Exec(ctx, `INSERT INTO netflow_cache_snapshots (key, payload, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE SET payload = EXCLUDED.payload, updated_at = now()`, key, string(raw))
}

func (r *Reader) loadSnapshot(ctx context.Context, key string, dst any) bool {
	if !r.ensureSnapshotTable(ctx) {
		return false
	}
	var raw []byte
	if err := r.db.QueryRow(ctx, `SELECT payload FROM netflow_cache_snapshots WHERE key = $1`, key).Scan(&raw); err != nil {
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

func (r *Reader) seedCache(key string, data any) {
	r.cacheMu.Lock()
	if r.cache == nil {
		r.cache = map[string]*readerCacheEntry{}
		r.inflight = map[string]*readerCall{}
	}
	if _, ok := r.cache[key]; !ok {
		// at jauh di masa lalu: langsung basi, refresh latar jalan,
		// tetapi pengguna dilayani seketika dari snapshot.
		r.cache[key] = &readerCacheEntry{at: time.Now().Add(-time.Hour), data: data}
	}
	r.cacheMu.Unlock()
}

// Warm: muat snapshot persisten, lalu prewarm BERKALA semua rentang
// filter UI (1j/6j/12j/1h/3h/7h) dengan parameter persis frontend
// (sessions limit 600, usage 100, top 10), serial satu-satu, siklus
// diulang terus. Cache tidak pernah dingin: pengguna selalu kena
// entri cache, refresh berat hanya di latar dan tidak paralel.
func (r *Reader) Warm(ctx context.Context) {
	ranges := []string{"1h", "6h", "12h", "24h", "3d", "7d"}
	seedCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	for _, rng := range ranges {
		var sum SummaryData
		if r.loadSnapshot(seedCtx, "summary|"+rng+"|", &sum) {
			r.seedCache("summary|"+rng+"|", &sum)
		}
		var top []TopTalkerRecord
		if r.loadSnapshot(seedCtx, "top|"+rng+"||10", &top) {
			r.seedCache("top|"+rng+"||10", top)
		}
		var usage []CustomerUsageRecord
		if r.loadSnapshot(seedCtx, "usage|"+rng+"|100", &usage) {
			r.seedCache("usage|"+rng+"|100", usage)
		}
		sessKey := fmt.Sprintf("sessions|%+v", SessionFilter{RangeStr: rng, Limit: 600})
		var sess []SessionRecord
		if r.loadSnapshot(seedCtx, sessKey, &sess) {
			r.seedCache(sessKey, sess)
		}
		var sites SitesData
		if r.loadSnapshot(seedCtx, "sites|"+rng+"|||", &sites) {
			r.seedSitesCache(rng+"|||", &sites)
		}
	}
	cancel()
	for {
		for _, rng := range ranges {
			if ctx.Err() != nil {
				return
			}
			// Load ORI tinggi: tunda prewarm, jangan tambah thrash.
			// Pengguna dilayani snapshot/cache; refresh menyusul
			// saat disk lega.
			for loadAvg1() > 6 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(20 * time.Second):
				}
			}
			wctx, wcancel := context.WithTimeout(ctx, 300*time.Second)
			_, _ = cachedWait(r, wctx, "summary|"+rng+"|", func(c context.Context) (*SummaryData, error) {
				return r.summaryUncached(c, rng, "")
			})
			_, _ = cachedWait(r, wctx, "usage|"+rng+"|100", func(c context.Context) ([]CustomerUsageRecord, error) {
				return r.customerUsageUncached(c, rng, 100)
			})
			sessFilter := SessionFilter{RangeStr: rng, Limit: 600}
			_, _ = cachedWait(r, wctx, fmt.Sprintf("sessions|%+v", sessFilter), func(c context.Context) ([]SessionRecord, error) {
				return r.sessionsUncached(c, sessFilter)
			})
			_, _ = r.SitesWait(wctx, rng, "", "", "")
			_, _ = cachedWait(r, wctx, "top|"+rng+"||10", func(c context.Context) ([]TopTalkerRecord, error) {
				return r.topTalkersUncached(c, rng, "", 10)
			})
			wcancel()
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(60 * time.Second):
		}
	}
}

// Summary dengan cache 15 detik: query aslinya 4x scan rentang penuh
// (24 jam = 1,4 jt baris) tiap polling browser, di HDD ORI membuat
// halaman NetFlow sangat lama. Bucket data sendiri 5 menit, snapshot
// 15 detik, jadi cache 15 detik tidak membuat angka lebih basi dari sumbernya.
func (r *Reader) Summary(ctx context.Context, rangeStr string, routerID string) (*SummaryData, error) {
	return cached(r, ctx, "summary|"+rangeStr+"|"+routerID, func(c context.Context) (*SummaryData, error) { return r.summaryUncached(c, rangeStr, routerID) })
}

// Summary menghitung total trafik masuk dan keluar langsung dari kolom direction di netflow_samples.
func (r *Reader) summaryUncached(ctx context.Context, rangeStr string, routerID string) (*SummaryData, error) {
	d := parseRangeDuration(rangeStr)
	from := time.Now().Add(-d)
	secs := d.Seconds()
	r.ensureRollupForRead(ctx, from)
	src := sourceSQL(from)

	// Total diturunkan dari seri bucket di bawah (satu scan, bukan
	// scan total terpisah + scan bucket + scan router tersibuk).
	res := &SummaryData{}
	// Bucket 5 menit: laju terakhir + puncak pada rentang terpilih.
	bucketQuery := fmt.Sprintf(`
		SELECT EXTRACT(EPOCH FROM captured_at)::bigint,
			COALESCE(SUM(CASE WHEN direction = 'down' THEN bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN direction = 'up' THEN bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(bytes), 0)::bigint, COALESCE(SUM(packets), 0)::bigint, COALESCE(SUM(flows), 0)::bigint
		FROM %s
		WHERE captured_at >= $1`, src)
	bucketArgs := []any{from}
	if routerID != "" {
		bucketQuery += " AND router_id = $2"
		bucketArgs = append(bucketArgs, routerID)
	}
	bucketQuery += " GROUP BY captured_at ORDER BY captured_at"
	if rows, err := r.db.Query(ctx, bucketQuery, bucketArgs...); err == nil {
		for rows.Next() {
			var at, rx, tx, tot, pkts, flws int64
			if err := rows.Scan(&at, &rx, &tx, &tot, &pkts, &flws); err != nil {
				break
			}
			// Bucket berjalan disimpan berkala (snapshot 15 detik):
			// lajunya dibagi waktu berlalu bucket ini supaya angka
			// sekarang bergerak tiap polling, bukan beku 5 menit.
			div := BucketSize.Seconds()
			if at < rawCutoffAt(time.Now()).Unix() {
				// Titik rollup per jam, bukan bucket 5 menit.
				div = time.Hour.Seconds()
			} else if elapsed := float64(time.Now().Unix() - at); elapsed >= 0 && elapsed < div {
				div = max(elapsed, 15)
			}
			res.CurrentRxBps = float64(rx*8) / div
			res.CurrentTxBps = float64(tx*8) / div
			res.CurrentAt = at
			res.RxBytes += rx
			res.TxBytes += tx
			res.TotalBytes += tot
			res.Packets += pkts
			res.Flows += flws
			res.Series = append(res.Series, SummaryPoint{At: at, RxBps: res.CurrentRxBps, TxBps: res.CurrentTxBps})
			// Puncak bucket berjalan tetap dibagi 300 detik penuh
			// (bukan waktu berlalu) supaya tidak melonjak di awal bucket.
			peakDiv := max(div, BucketSize.Seconds())
			if bps := float64((rx+tx)*8) / peakDiv; bps > res.PeakBps {
				res.PeakBps = bps
				res.PeakAt = at
			}
		}
		rows.Close()
	}
	res.RxBps = float64(res.RxBytes*8) / secs
	res.TxBps = float64(res.TxBytes*8) / secs
	res.TotalBps = float64(res.TotalBytes*8) / secs
	res.AvgBps = res.TotalBps
	// Total hari ini menurut WIB (zona operasi), terlepas rentang terpilih.
	wib := time.FixedZone("WIB", 7*60*60)
	nowWib := time.Now().In(wib)
	dayStart := time.Date(nowWib.Year(), nowWib.Month(), nowWib.Day(), 0, 0, 0, 0, wib)
	todayQuery := `
		SELECT
			COALESCE(SUM(CASE WHEN direction = 'down' THEN bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(CASE WHEN direction = 'up' THEN bytes ELSE 0 END), 0)::bigint,
			COALESCE(SUM(bytes), 0)::bigint,
			COUNT(DISTINCT customer_id)::bigint
		FROM netflow_samples
		WHERE captured_at >= $1`
	todayArgs := []any{dayStart}
	if routerID != "" {
		todayQuery += " AND router_id = $2"
		todayArgs = append(todayArgs, routerID)
	}
	_ = r.db.QueryRow(ctx, todayQuery, todayArgs...).Scan(
		&res.TodayRxBytes, &res.TodayTxBytes, &res.TodayTotalBytes, &res.MappedCustomers)

	// Cari antarmuka tersibuk dari router dengan sampel terbanyak
	busyQuery := fmt.Sprintf(`
		SELECT r.name, a.total FROM (
			SELECT router_id, SUM(bytes)::bigint AS total FROM %s
			WHERE captured_at >= $1 GROUP BY router_id ORDER BY total DESC LIMIT 1
		) a JOIN routers r ON r.id = a.router_id
	`, src)
	var rName string
	var rBytes int64
	if err := r.db.QueryRow(ctx, busyQuery, from).Scan(&rName, &rBytes); err == nil && rName != "" {
		res.BusyRouterName = &rName
		res.BusyInterfaceName = nil
		bps := float64(rBytes*8) / secs
		res.BusyThroughputBps = &bps
	}

	return res, nil
}

// TopTalkers mengelompokkan trafik per pelanggan/IP menggunakan join riil ke tabel customers.
func (r *Reader) TopTalkers(ctx context.Context, rangeStr string, routerID string, limit int) ([]TopTalkerRecord, error) {
	return cached(r, ctx, "top|"+rangeStr+"|"+routerID+"|"+fmt.Sprint(limit), func(c context.Context) ([]TopTalkerRecord, error) {
		return r.topTalkersUncached(c, rangeStr, routerID, limit)
	})
}
func (r *Reader) topTalkersUncached(ctx context.Context, rangeStr string, routerID string, limit int) ([]TopTalkerRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	d := parseRangeDuration(rangeStr)
	from := time.Now().Add(-d)
	secs := d.Seconds()
	r.ensureRollupForRead(ctx, from)

	// Agregat per IP/pelanggan/protokol tanpa join + tanpa MODE()
	// atas jutaan baris; join nama hanya hasil LIMIT.
	inner := fmt.Sprintf(`
		SELECT CASE WHEN direction = 'up' THEN src_ip ELSE dst_ip END AS client_ip,
			customer_id, protocol,
			SUM(CASE WHEN direction = 'down' THEN bytes ELSE 0 END)::bigint AS rx,
			SUM(CASE WHEN direction = 'up' THEN bytes ELSE 0 END)::bigint AS tx,
			SUM(bytes)::bigint AS total, SUM(packets)::bigint AS packets, SUM(flows)::bigint AS flows
		FROM %s WHERE captured_at >= $1
	`, sourceSQL(from))
	args := []any{from}
	if routerID != "" {
		inner += " AND router_id = $2"
		args = append(args, routerID)
	}
	inner += ` GROUP BY 1, 2, 3`
	query := fmt.Sprintf(`
		SELECT a.client_ip, a.customer_id::text, c.name, c.pppoe_username, c.odp_name,
			a.rx, a.tx, a.total, a.packets, a.flows, a.top_proto
		FROM (
			SELECT client_ip, customer_id, SUM(rx)::bigint AS rx, SUM(tx)::bigint AS tx,
				SUM(total)::bigint AS total, SUM(packets)::bigint AS packets, SUM(flows)::bigint AS flows,
				(ARRAY_AGG(protocol ORDER BY total DESC))[1] AS top_proto
			FROM (%s) g GROUP BY client_ip, customer_id
			ORDER BY total DESC LIMIT %d
		) a LEFT JOIN customers c ON c.id = a.customer_id
		ORDER BY a.total DESC
	`, inner, limit)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("toptalkers query: %w", err)
	}
	defer rows.Close()
	results := []TopTalkerRecord{}
	for rows.Next() {
		var (
			ip                                             string
			custID, custName, pppoeUser, odpName, topProto *string
			rx, tx, tot, pkts, flows                       int64
		)
		if err := rows.Scan(&ip, &custID, &custName, &pppoeUser, &odpName, &rx, &tx, &tot, &pkts, &flows, &topProto); err != nil {
			return nil, err
		}
		proto := "TCP"
		if topProto != nil && *topProto != "" {
			proto = *topProto
		}
		results = append(results, TopTalkerRecord{
			IP: ip, CustomerID: custID, CustomerName: custName, PppoeUsername: pppoeUser,
			OdpName: odpName, RxBytes: rx, TxBytes: tx, TotalBytes: tot, Packets: pkts,
			Flows: flows, ThroughputBps: float64(tot*8) / secs, TopProtocol: proto, IsMapped: custID != nil,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

// CustomerUsage menghitung pemakaian bulanan riil tiap pelanggan untuk FUP.
func (r *Reader) CustomerUsage(ctx context.Context, rangeStr string, limit int) ([]CustomerUsageRecord, error) {
	return cached(r, ctx, "usage|"+rangeStr+"|"+fmt.Sprint(limit), func(c context.Context) ([]CustomerUsageRecord, error) {
		return r.customerUsageUncached(c, rangeStr, limit)
	})
}
func (r *Reader) customerUsageUncached(ctx context.Context, rangeStr string, limit int) ([]CustomerUsageRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	d := parseRangeDuration(rangeStr)
	if rangeStr == "" {
		d = 30 * 24 * time.Hour
	}
	from := time.Now().Add(-d)
	r.ensureRollupForRead(ctx, from)
	src := sourceSQL(from)
	cutoff := rawCutoffAt(time.Now()).Format(time.RFC3339)

	// Satu scan: agregat per pelanggan x bucket dulu (baris kecil),
	// total + puncak diturunkan dari hasil itu. Dulu sumber discan
	// dua kali (CTE bucket + join utama) plus ARRAY_AGG sort per
	// pelanggan -> timeout 60 detik di ORI.
	query := fmt.Sprintf(`
		WITH buckets AS (
			SELECT customer_id, captured_at,
				SUM(CASE WHEN direction = 'down' THEN bytes ELSE 0 END)::bigint AS rx,
				SUM(CASE WHEN direction = 'up' THEN bytes ELSE 0 END)::bigint AS tx,
				SUM(bytes)::bigint AS total, SUM(packets)::bigint AS packets, SUM(flows)::bigint AS flows
			FROM %s
			WHERE captured_at >= $1 AND customer_id IS NOT NULL
			GROUP BY customer_id, captured_at
		), totals AS (
			SELECT customer_id, SUM(rx)::bigint AS rx, SUM(tx)::bigint AS tx,
				SUM(total)::bigint AS total, SUM(packets)::bigint AS packets, SUM(flows)::bigint AS flows
			FROM buckets GROUP BY customer_id
		), peaks AS (
			SELECT DISTINCT ON (customer_id) customer_id,
				total * 8.0 / CASE WHEN captured_at < '%s'::timestamptz THEN 3600.0 ELSE 300.0 END AS peak_bps,
				EXTRACT(EPOCH FROM captured_at)::bigint AS peak_epoch
			FROM buckets
			ORDER BY customer_id, total DESC
		)
		SELECT c.id::text, c.name, COALESCE(c.pppoe_username, ''), c.odp_name,
			t.rx, t.tx, t.total, t.packets, t.flows, pk.peak_bps, pk.peak_epoch
		FROM totals t
		JOIN customers c ON c.id = t.customer_id
		LEFT JOIN peaks pk ON pk.customer_id = t.customer_id
		ORDER BY t.total DESC
		LIMIT %d
	`, src, cutoff, limit)

	rows, err := r.db.Query(ctx, query, from)
	if err != nil {
		return nil, fmt.Errorf("customer usage query: %w", err)
	}
	defer rows.Close()
	records := []CustomerUsageRecord{}
	for rows.Next() {
		var (
			cid, name, pppoe         string
			odp                      *string
			rx, tx, tot, pkts, flows int64
			peakBps                  *float64
			peakAt                   *int64
		)
		if err := rows.Scan(&cid, &name, &pppoe, &odp, &rx, &tx, &tot, &pkts, &flows, &peakBps, &peakAt); err != nil {
			return nil, err
		}
		records = append(records, CustomerUsageRecord{
			CustomerID: cid, CustomerName: name, PppoeUsername: pppoe, OdpName: odp,
			RxBytes: rx, TxBytes: tx, TotalBytes: tot, Packets: pkts, Flows: flows,
			PeakThroughputBps: peakBps, PeakTime: peakAt, Status: "untracked",
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

// SessionFilter parameter pencarian sesi.
type SessionFilter struct {
	RangeStr   string
	RouterID   string
	CustomerID string
	PonPort    string
	Protocol   string
	Query      string
	Limit      int
	Offset     int
}

// Sessions membaca sesi percakapan riil dari tabel netflow_samples.
func (r *Reader) Sessions(ctx context.Context, filter SessionFilter) ([]SessionRecord, error) {
	return cached(r, ctx, fmt.Sprintf("sessions|%+v", filter), func(c context.Context) ([]SessionRecord, error) { return r.sessionsUncached(c, filter) })
}
func (r *Reader) sessionsUncached(ctx context.Context, filter SessionFilter) ([]SessionRecord, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 5000 {
		limit = 50
	}
	d := parseRangeDuration(filter.RangeStr)
	from := time.Now().Add(-d)
	r.ensureRollupForRead(ctx, from)

	// Agregat dulu tanpa join, join nama router/pelanggan/PON hanya
	// pada hasil LIMIT. Dulu join customers/routers/olt_onus menempel
	// pada jutaan baris mentah sebelum GROUP BY (olt_onus bisa >1
	// baris per pelanggan sehingga baris ikut berlipat) -> timeout.
	inner := fmt.Sprintf(`
		SELECT router_id, customer_id, direction, src_ip, src_port, dst_ip, dst_port, protocol,
			SUM(bytes)::bigint AS bytes, SUM(packets)::bigint AS packets,
			SUM(flows)::bigint AS flows, MAX(captured_at) AS captured_at
		FROM %s
		WHERE captured_at >= $1
	`, sourceSQL(from))
	args := []any{from}
	paramIdx := 2
	if filter.RouterID != "" {
		inner += fmt.Sprintf(" AND router_id = $%d", paramIdx)
		args = append(args, filter.RouterID)
		paramIdx++
	}
	if filter.CustomerID != "" {
		inner += fmt.Sprintf(" AND customer_id = $%d", paramIdx)
		args = append(args, filter.CustomerID)
		paramIdx++
	}
	if filter.PonPort != "" {
		inner += fmt.Sprintf(" AND customer_id IN (SELECT customer_id FROM olt_onus WHERE 'PON-' || pon_index::text = $%d OR pon_index::text = $%d)", paramIdx, paramIdx)
		args = append(args, filter.PonPort)
		paramIdx++
	}
	if filter.Protocol != "" && filter.Protocol != "ALL" {
		inner += fmt.Sprintf(" AND protocol = $%d", paramIdx)
		args = append(args, filter.Protocol)
		paramIdx++
	}
	if filter.Query != "" {
		clean := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(filter.Query), "%", "\\%"), "_", "\\_")
		inner += fmt.Sprintf(" AND (src_ip ILIKE $%d OR dst_ip ILIKE $%d)", paramIdx, paramIdx)
		args = append(args, "%"+clean+"%")
		paramIdx++
	}
	inner += fmt.Sprintf(` GROUP BY router_id, customer_id, direction, src_ip, src_port, dst_ip, dst_port, protocol
		ORDER BY bytes DESC LIMIT %d OFFSET %d`, limit, filter.Offset)

	query := `
		SELECT md5(COALESCE(a.router_id::text,'') || COALESCE(a.customer_id::text,'') ||
				COALESCE(a.direction,'') || a.src_ip || a.dst_ip ||
				a.src_port::text || a.dst_port::text || a.protocol),
			COALESCE(a.router_id::text, ''), COALESCE(r.name, 'Router tidak dikenal'),
			a.customer_id::text, c.name, c.pppoe_username, COALESCE(a.direction, ''),
			a.src_ip, a.src_port, a.dst_ip, a.dst_port, a.protocol,
			a.bytes, a.packets, a.flows, EXTRACT(EPOCH FROM a.captured_at)::bigint,
			pon.pon_port
		FROM (` + inner + `) a
		LEFT JOIN routers r ON r.id = a.router_id
		LEFT JOIN customers c ON c.id = a.customer_id
		LEFT JOIN LATERAL (SELECT 'PON-' || pon_index::text AS pon_port FROM olt_onus
			WHERE customer_id = a.customer_id AND pon_index IS NOT NULL LIMIT 1) pon ON true
		ORDER BY a.bytes DESC`

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sessions query: %w", err)
	}
	defer rows.Close()
	sessions := []SessionRecord{}
	for rows.Next() {
		var (
			s                            SessionRecord
			custID, custName, pppoe, pon *string
		)
		if err := rows.Scan(&s.ID, &s.RouterID, &s.RouterName, &custID, &custName, &pppoe, &s.Direction, &s.SrcIP, &s.SrcPort, &s.DstIP, &s.DstPort, &s.Protocol, &s.Bytes, &s.Packets, &s.Flows, &s.CapturedAt, &pon); err != nil {
			return nil, err
		}
		s.CustomerID, s.CustomerName, s.PppoeUsername, s.PonPort = custID, custName, pppoe, pon
		s.App = AppForFlow(s.Protocol, s.Direction, s.SrcPort, s.DstPort)
		sessions = append(sessions, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sessions, nil
}

// AppForFlow memberi nama aplikasi dari protokol+port flow existing.
// Bukan DPI: HTTPS di port 443 tidak membuktikan situs/domain tujuan.
func AppForFlow(protocol, direction string, srcPort, dstPort int) string {
	// Port layanan ada di sisi remote: down = src, up = dst.
	port := dstPort
	if direction == "down" {
		port = srcPort
	}
	if port == 0 {
		port = srcPort + dstPort
	}
	switch strings.ToUpper(protocol) {
	case "ICMP":
		return "ICMP"
	case "UDP":
		switch port {
		case 53:
			return "DNS"
		case 443:
			return "QUIC"
		case 123:
			return "NTP"
		case 27015:
			return "Steam"
		}
	default: // TCP dan lainnya
		switch port {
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
