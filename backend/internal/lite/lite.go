// Package lite adalah BACKUP Lite tahap 1: satu halaman statis + API baca
// saja di atas Postgres BACKUP yang sudah ada.
//
// Mode ini dijalankan dari binary backend yang sama lewat LITE_MODE=1 dan
// bercabang di awal main.run(), SEBELUM collector/scheduler/syslog/netflow/
// billing watcher apa pun dibuat. Proses Lite hanya melayani HTTP baca:
// nol collector dobel, nol tulis database (pool dipasang read-only).
// Tanpa LITE_MODE perilaku backend existing tidak berubah sama sekali.
package lite

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultAddr: loopback saja. 3311 sudah dipakai backup-status di VPS,
// jadi Lite memakai 3312; alamat tailnet uji (8450) nanti di-serve ke sini.
const DefaultAddr = "127.0.0.1:3312"

// DefaultOriHealthURL adalah health ORI lewat WireGuard (jalur internal,
// bukan Tailscale). Boleh diganti LITE_ORI_HEALTH_URL; kosong = probe mati.
const DefaultOriHealthURL = "http://192.168.0.25:3000/api/health"

// Module adalah satu entri registry modul Lite. Modul belum dipasang tetap
// terdaftar supaya halaman bisa menampilkannya sebagai "belum dipasang"
// tanpa menjalankan apa pun untuk modul itu.
type Module struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// registry adalah daftar modul yang dikenal Lite. Aktif bawaan hanya yang
// sering dicek bot operator/pelanggan/payment; sisanya belum dipasang.
var registry = []Module{
	{ID: "redaman", Name: "📶 Redaman", Active: true},
	{ID: "genieacs", Name: "📡 GenieACS/perangkat", Active: false}, // aktif hanya bila LITE_GENIEACS_MONGO_ADDR terisi (data benar terbaca)
	{ID: "pppoe", Name: "🔌 PPPoE", Active: true},
	{ID: "trafik", Name: "📈 Trafik", Active: true},
	{ID: "tagihan", Name: "🧾 Tagihan/isolir", Active: true},
	{ID: "payment", Name: "💳 Payment", Active: true},
	{ID: "notifikasi", Name: "🔔 Notifikasi", Active: true},
	{ID: "netflow", Name: "🌐 NetFlow ringkas", Active: false},
	{ID: "peta", Name: "🗺️ Peta", Active: false},
	{ID: "scanner", Name: "🔍 Scanner", Active: false},
	{ID: "sla", Name: "⏱️ SLA", Active: false},
	{ID: "cuaca", Name: "🌦️ Cuaca", Active: false},
	{ID: "anomali", Name: "🚨 Anomali", Active: false},
}

// Modules mengembalikan registry dengan daftar aktif dioverride override
// (isi LITE_MODULES, dipisah koma) bila tidak kosong. ID tak dikenal
// diabaikan supaya salah ketik tidak mengarang modul baru.
func Modules(override string) []Module {
	out := make([]Module, len(registry))
	copy(out, registry)
	if strings.TrimSpace(override) == "" {
		return out
	}
	active := map[string]bool{}
	for _, id := range strings.Split(override, ",") {
		if id = strings.TrimSpace(strings.ToLower(id)); id != "" {
			active[id] = true
		}
	}
	for i := range out {
		out[i].Active = active[out[i].ID]
	}
	return out
}

// Config adalah pengaturan Lite dari environment.
type Config struct {
	Addr   string // LITE_ADDR, bawaan DefaultAddr
	APIKey string // LITE_API_KEY; kosong = API mati (fail-closed)
	// TrustTailscale (LITE_TRUST_TAILSCALE=1): identitas Tailscale Serve
	// (header Tailscale-User-Login) diterima sebagai login baca. Hanya
	// aman bila bind loopback dan satu-satunya jalan masuk adalah
	// tailscale serve di host yang sama; header itu diset serve, bukan
	// klien. Di luar pola itu jangan nyalakan.
	TrustTailscale bool
	DatabaseURL    string // DATABASE_URL existing (Postgres BACKUP)
	OriHealthURL   string // LITE_ORI_HEALTH_URL; kosong = probe ORI mati
	DiskPath       string // LITE_DISK_PATH, bawaan "/"
	Modules        []Module
	// TombstoneNames (LITE_TOMBSTONE_NAMES, pisah koma): nama pelanggan
	// keluar yang barisnya masih tertinggal dan status RunsNet-nya belum
	// Terminate. Disaring dari agregat, lookup, dan daftar teratas.
	TombstoneNames []string
	// GenieACSMongoAddr (LITE_GENIEACS_MONGO_ADDR, host:port Mongo
	// standby): kosong = modul GenieACS belum dipasang (active=false).
	GenieACSMongoAddr string
	// DeviceSecret (DEVICE_SECRET existing BACKUP): membuka password_enc
	// OLT di Postgres BACKUP untuk baca redaman real-time read-only.
	// Kosong = redaman real-time mati, fallback snapshot berlabel.
	DeviceSecret string
	// OperatorKey (LITE_OPERATOR_KEY): scope operator untuk sandi WiFi.
	// Kosong = sandi tidak pernah keluar (fail-closed), walau API key
	// baca/identitas tailnet benar.
	OperatorKey string
}

// ConfigFromEnv membaca konfigurasi Lite. lookup membedakan env tidak
// diset vs diset kosong (penting untuk mematikan probe ORI secara sadar).
func ConfigFromEnv(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		Addr:         DefaultAddr,
		OriHealthURL: DefaultOriHealthURL,
		DiskPath:     "/",
	}
	if v, ok := lookup("LITE_ADDR"); ok && strings.TrimSpace(v) != "" {
		cfg.Addr = strings.TrimSpace(v)
	}
	if err := validateAddr(cfg.Addr); err != nil {
		return Config{}, err
	}
	if v, ok := lookup("LITE_API_KEY"); ok {
		cfg.APIKey = v
	}
	if v, ok := lookup("LITE_TRUST_TAILSCALE"); ok && strings.TrimSpace(v) == "1" {
		cfg.TrustTailscale = true
	}
	if v, ok := lookup("DATABASE_URL"); ok {
		cfg.DatabaseURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("LITE_ORI_HEALTH_URL"); ok {
		cfg.OriHealthURL = strings.TrimSpace(v)
	}
	if v, ok := lookup("LITE_DISK_PATH"); ok && strings.TrimSpace(v) != "" {
		cfg.DiskPath = strings.TrimSpace(v)
	}
	if v, ok := lookup("LITE_TOMBSTONE_NAMES"); ok {
		for _, name := range strings.Split(v, ",") {
			if name = NormalizeName(name); name != "" {
				cfg.TombstoneNames = append(cfg.TombstoneNames, name)
			}
		}
	}
	if v, ok := lookup("LITE_GENIEACS_MONGO_ADDR"); ok {
		cfg.GenieACSMongoAddr = strings.TrimSpace(v)
	}
	if v, ok := lookup("DEVICE_SECRET"); ok {
		cfg.DeviceSecret = v
	}
	if v, ok := lookup("LITE_OPERATOR_KEY"); ok {
		cfg.OperatorKey = v
	}
	override, _ := lookup("LITE_MODULES")
	cfg.Modules = Modules(override)
	if strings.TrimSpace(override) == "" && cfg.GenieACSMongoAddr != "" {
		for i := range cfg.Modules {
			if cfg.Modules[i].ID == "genieacs" {
				cfg.Modules[i].Active = true
			}
		}
	}
	return cfg, nil
}

func validateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("LITE_ADDR tidak valid (contoh %s)", DefaultAddr)
	}
	if host == "" {
		return fmt.Errorf("LITE_ADDR wajib menyebut host eksplisit (contoh %s), jangan bind semua antarmuka", DefaultAddr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("LITE_ADDR port tidak valid (contoh %s)", DefaultAddr)
	}
	return nil
}

// --- Bentuk data summary -------------------------------------------------

// Customers adalah hitungan pelanggan dari tabel customers, pelanggan
// Terminate di RunsNet sudah disaring.
type Customers struct {
	Total              int        `json:"total"`
	Online             int        `json:"online"`
	Offline            int        `json:"offline"`
	Lunas              int        `json:"lunas"`
	Isolir             int        `json:"isolir"`
	IsolirRouter       int        `json:"isolirRouter"`
	OnlineIsolirRouter int        `json:"onlineIsolirRouter"`
	PPPoEFilled        int        `json:"pppoeFilled"`
	UpdatedAt          *time.Time `json:"updatedAt"`
}

// WeakONU adalah satu baris redaman terlemah. RunsnetStatus hanya bahan
// saring tombstone di Go, tidak dikirim ke halaman.
type WeakONU struct {
	Name          string    `json:"name"`
	Pon           int       `json:"pon"`
	Onu           int       `json:"onu"`
	RxDbm         float64   `json:"rxDbm"`
	Status        string    `json:"status"`
	CapturedAt    time.Time `json:"capturedAt"`
	RunsnetStatus string    `json:"-"`
}

// ONUCounts adalah hitungan olt_onus sesudah tombstone Terminate disaring.
type ONUCounts struct {
	Total      int        `json:"total"`
	Online     int        `json:"online"`
	Offline    int        `json:"offline"`
	Los        int        `json:"los"`
	CapturedAt *time.Time `json:"capturedAt"`
}

// GenieACS hanya terisi bila tabel device-nya benar ada di Postgres.
// Di BACKUP sekarang GenieACS hidup di Mongo standby, jadi DeviceCount
// null dan alasannya ditulis di Notes summary — tidak dikarang.
type GenieACS struct {
	DeviceCount  *int       `json:"deviceCount"`
	LastInformAt *time.Time `json:"lastInformAt"`
	Source       string     `json:"source"`
}

// RouterTraffic adalah sampel traffic_samples terakhir (jumlah router).
type RouterTraffic struct {
	RxMbps    float64   `json:"rxMbps"`
	TxMbps    float64   `json:"txMbps"`
	SampledAt time.Time `json:"sampledAt"`
}

// PonTraffic adalah sampel vlan_traffic_samples terakhir per PON.
type PonTraffic struct {
	Pon          int       `json:"pon"`
	DownloadMbps float64   `json:"downloadMbps"`
	UploadMbps   float64   `json:"uploadMbps"`
	SampledAt    time.Time `json:"sampledAt"`
}

// Traffic menggabungkan trafik router + per PON.
type Traffic struct {
	Router *RouterTraffic `json:"router"`
	PerPon []PonTraffic   `json:"perPon"`
}

// UnpaidInvoice adalah satu tagihan belum lunas teratas.
type UnpaidInvoice struct {
	Name    string  `json:"name"`
	Amount  float64 `json:"amount"`
	DueDate string  `json:"dueDate,omitempty"`
	Periode string  `json:"periode,omitempty"`
	Status  string  `json:"status"`
}

// Billing adalah ringkasan runsnet_invoices belum lunas (remaining > 0,
// pola hitung existing di store/billing_batch24.go).
type Billing struct {
	UnpaidCount int             `json:"unpaidCount"`
	UnpaidTotal float64         `json:"unpaidTotal"`
	Top         []UnpaidInvoice `json:"top"`
	SyncedAt    *time.Time      `json:"syncedAt"`
}

// Receipt adalah bukti lunas terakhir dari wa_receipts.
type Receipt struct {
	Name   string    `json:"name"`
	Amount int64     `json:"amount"`
	PaidAt time.Time `json:"paidAt"`
}

// Payment adalah status antrean WA + bukti terakhir. Lite hanya membaca;
// trigger payment tetap gateway VPS selalu on, bukan antrean Lite.
type Payment struct {
	OutboxPending *int     `json:"outboxPending"`
	OutboxSent    *int     `json:"outboxSent"`
	LastReceipt   *Receipt `json:"lastReceipt"`
}

// Disk adalah pemakaian filesystem LITE_DISK_PATH dari statfs.
type Disk struct {
	Path        string  `json:"path"`
	TotalBytes  uint64  `json:"totalBytes"`
	UsedBytes   uint64  `json:"usedBytes"`
	FreeBytes   uint64  `json:"freeBytes"`
	UsedPercent float64 `json:"usedPercent"`
}

// Source menjelaskan dari mana angka dibaca, apa adanya: angka selalu dari
// Postgres BACKUP sinkron; probe ORI hanya menentukan label siapa utama.
type Source struct {
	Label         string     `json:"label"`
	OperatorLabel string     `json:"operatorLabel"`
	DataSource    string     `json:"dataSource"`
	OriHealthy    *bool      `json:"oriHealthy"`
	OriStatus     *int       `json:"oriStatusCode"`
	OriCheckedAt  *time.Time `json:"oriCheckedAt"`
	DataAt        *time.Time `json:"dataAt"`
}

// Raw adalah hasil baca mentah Querier. Bagian yang gagal dibaca = nil
// plus catatan di Notes; tidak ada angka karangan pengganti.
type Raw struct {
	Customers *Customers
	Weakest   []WeakONU
	ONU       *ONUCounts
	GenieACS  *GenieACS
	Traffic   *Traffic
	Billing   *Billing
	Payment   *Payment
	Notes     []string
}

// Summary adalah respons GET /api/lite/summary.
type Summary struct {
	Mode        string    `json:"mode"`
	GeneratedAt time.Time `json:"generatedAt"`
	// Cached true bila respons dari cache <=8 detik; GeneratedAt dan jam
	// data tetap jam aslinya, tidak disegarkan pura-pura.
	Cached    bool       `json:"cached"`
	Source    Source     `json:"source"`
	Customers *Customers `json:"customers"`
	Weakest   []WeakONU  `json:"weakest"`
	ONU       *ONUCounts `json:"onu"`
	GenieACS  *GenieACS  `json:"genieacs"`
	Traffic   *Traffic   `json:"traffic"`
	Billing   *Billing   `json:"billing"`
	Payment   *Payment   `json:"payment"`
	Disk      *Disk      `json:"disk"`
	Modules   []Module   `json:"modules"`
	Notes     []string   `json:"notes"`
}

// Querier membaca data mentah summary. Implementasi produksi PGQuerier;
// tes memakai fake supaya handler teruji tanpa database.
type Querier interface {
	Fetch(ctx context.Context) *Raw
}

// ProbeResult adalah hasil probe health ORI.
type ProbeResult struct {
	Healthy   *bool // nil = probe mati
	Status    *int
	CheckedAt *time.Time
}

// Options menyuntikkan dependensi handler (tes mengganti probe/disk/jam).
type Options struct {
	Config  Config
	Querier Querier // nil = DATABASE_URL kosong, semua bagian null
	Probe   func(ctx context.Context) ProbeResult
	Disk    func(path string) (*Disk, error)
	Now     func() time.Time
	Logger  *slog.Logger
}

// IsTombstone: pelanggan Terminate di RunsNet adalah tombstone — barisnya
// bisa masih tertinggal di customers/olt_onus, tapi tidak boleh tampil.
func IsTombstone(runsnetStatus string) bool {
	return strings.EqualFold(strings.TrimSpace(runsnetStatus), "terminate")
}

// isTombstoneName mencocokkan nama ke daftar tombstone env (sudah
// ternormalisasi saat config dibaca).
func isTombstoneName(tombstones []string, name string) bool {
	n := NormalizeName(name)
	for _, t := range tombstones {
		if t == n {
			return true
		}
	}
	return false
}

// FilterWeakest membuang tombstone lalu mengambil n terlemah pertama.
// Query sudah mengurutkan Rx naik dan mengambil lebih dari n supaya
// penyaringan di sini tidak mengosongkan daftar.
func FilterWeakest(rows []WeakONU, n int) []WeakONU {
	out := make([]WeakONU, 0, n)
	for _, r := range rows {
		if IsTombstone(r.RunsnetStatus) {
			continue
		}
		out = append(out, r)
		if len(out) == n {
			break
		}
	}
	return out
}

// BuildSummary merakit Raw + probe + disk menjadi Summary jujur berlabel.
func BuildSummary(raw *Raw, cfg Config, probe ProbeResult, disk *Disk, diskErr error, now time.Time) Summary {
	if raw == nil {
		raw = &Raw{}
	}
	notes := append([]string{}, raw.Notes...)
	if diskErr != nil {
		notes = append(notes, "disk tidak terbaca: "+diskErr.Error())
	}
	label := "BACKUP-standby/ORI-tidak-sehat"
	switch {
	case probe.Healthy == nil:
		label = "BACKUP-standby/probe-ORI-mati"
	case *probe.Healthy:
		label = "ORI-utama/BACKUP-standby"
	}
	weakRows := raw.Weakest
	if len(cfg.TombstoneNames) > 0 {
		kept := make([]WeakONU, 0, len(weakRows))
		for _, w := range weakRows {
			if !isTombstoneName(cfg.TombstoneNames, w.Name) {
				kept = append(kept, w)
			}
		}
		weakRows = kept
	}
	weakest := FilterWeakest(weakRows, 8)
	if weakest == nil {
		weakest = []WeakONU{}
	}
	if notes == nil {
		notes = []string{}
	}
	return Summary{
		Mode:        "lite",
		GeneratedAt: now,
		Source: Source{
			Label:         label,
			OperatorLabel: OperatorLabelBackup,
			DataSource:    "Postgres BACKUP (sinkron)",
			OriHealthy:    probe.Healthy,
			OriStatus:     probe.Status,
			OriCheckedAt:  probe.CheckedAt,
			DataAt:        dataAt(raw),
		},
		Customers: raw.Customers,
		Weakest:   weakest,
		ONU:       raw.ONU,
		GenieACS:  raw.GenieACS,
		Traffic:   raw.Traffic,
		Billing:   raw.Billing,
		Payment:   raw.Payment,
		Disk:      disk,
		Modules:   cfg.Modules,
		Notes:     notes,
	}
}

// dataAt adalah jam data terbaru dari bagian yang terbaca (max
// updated/captured/sampled/synced), bukan jam permintaan.
func dataAt(raw *Raw) *time.Time {
	var latest *time.Time
	consider := func(t *time.Time) {
		if t != nil && (latest == nil || t.After(*latest)) {
			cp := *t
			latest = &cp
		}
	}
	if raw.Customers != nil {
		consider(raw.Customers.UpdatedAt)
	}
	if raw.ONU != nil {
		consider(raw.ONU.CapturedAt)
	}
	if raw.Billing != nil {
		consider(raw.Billing.SyncedAt)
	}
	if raw.Traffic != nil && raw.Traffic.Router != nil {
		consider(&raw.Traffic.Router.SampledAt)
	}
	for i := range raw.Weakest {
		consider(&raw.Weakest[i].CapturedAt)
	}
	return latest
}

// ProbeORI memprobe health ORI timeout 2 detik, tanpa mengikuti redirect.
func ProbeORI(url string, now func() time.Time) func(context.Context) ProbeResult {
	if strings.TrimSpace(url) == "" {
		return func(context.Context) ProbeResult { return ProbeResult{} }
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return func(ctx context.Context) ProbeResult {
		checked := now()
		res := ProbeResult{CheckedAt: &checked}
		healthy := false
		res.Healthy = &healthy
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return res
		}
		resp, err := client.Do(req)
		if err != nil {
			return res
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		code := resp.StatusCode
		res.Status = &code
		healthy = code >= 200 && code < 300
		res.Healthy = &healthy
		return res
	}
}

// summaryCacheTTL: summary boleh basi maks 8 detik dari cache; jam data
// di dalam respons tetap jam aslinya (GeneratedAt/DataAt tidak digeser).
const summaryCacheTTL = 8 * time.Second

// handler menyimpan cache summary + hasil probe ORI terakhir. Probe
// disegarkan asinkron di latar; permintaan tidak pernah menunggu probe.
type handler struct {
	opts Options

	mu        sync.Mutex
	cached    *Summary
	cachedAt  time.Time
	probe     ProbeResult
	probeAt   time.Time
	probeBusy bool
	probeDone chan struct{} // ditutup sesudah probe pertama selesai
}

// NewHandler memasang rute Lite: halaman statis, health, dan API ber-key.
func NewHandler(opts Options) http.Handler {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Probe == nil {
		opts.Probe = ProbeORI(opts.Config.OriHealthURL, opts.Now)
	}
	if opts.Disk == nil {
		opts.Disk = StatDisk
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	h := &handler{opts: opts, probeDone: make(chan struct{})}
	h.refreshProbeAsync() // panaskan probe; tidak menahan startup/respons
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "mode": "lite"})
	})
	mux.HandleFunc("GET /lite", func(w http.ResponseWriter, r *http.Request) {
		servePage(w)
	})
	mux.HandleFunc("GET /api/lite/modules", h.requireKey(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"mode": "lite", "modules": h.opts.Config.Modules})
	}))
	mux.HandleFunc("GET /api/lite/summary", h.requireKey(h.summary))
	mux.HandleFunc("GET /api/lite/customer", h.requireKey(h.customer))
	mux.HandleFunc("GET /api/lite/redaman", h.requireKey(h.redaman))
	mux.HandleFunc("GET /api/lite/customer/genieacs", h.requireKey(h.customerGenieACS))
	mux.HandleFunc("GET /api/lite/lists", h.requireKey(h.lists))
	// Kontrak bot mode uji/shadow read-only (bentuk sama existing
	// /api/bot/* batch28): GET membaca antrean/status, POST hanya
	// validasi anti-dobel kering — nol kiriman, nol tulis.
	mux.HandleFunc("GET /api/bot/outbox", h.requireKey(h.botOutbox))
	mux.HandleFunc("GET /api/bot/outbox/stats", h.requireKey(h.botOutboxStats))
	mux.HandleFunc("GET /api/bot/receipts", h.requireKey(h.botReceipts))
	mux.HandleFunc("GET /api/bot/invoices/notices", h.requireKey(h.botNotices))
	mux.HandleFunc("GET /api/bot/phones", h.requireKey(h.botPhones))
	mux.HandleFunc("GET /api/bot/search", h.requireKey(h.botSearch))
	mux.HandleFunc("POST /api/bot/outbox", h.requireKey(h.botOutboxShadow))
	return securityHeaders(mux)
}

// refreshProbeAsync menyegarkan probe ORI di latar bila basi >TTL dan
// belum ada penyegaran berjalan. Hasil lama tetap dipakai apa adanya
// (oriCheckedAt menunjukkan umurnya).
func (h *handler) refreshProbeAsync() {
	h.mu.Lock()
	if h.probeBusy || (!h.probeAt.IsZero() && h.opts.Now().Sub(h.probeAt) < summaryCacheTTL) {
		h.mu.Unlock()
		return
	}
	h.probeBusy = true
	h.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		res := h.opts.Probe(ctx)
		h.mu.Lock()
		first := h.probeAt.IsZero()
		h.probe = res
		h.probeAt = h.opts.Now()
		h.probeBusy = false
		h.mu.Unlock()
		if first {
			close(h.probeDone)
		}
	}()
}

func (h *handler) summary(w http.ResponseWriter, r *http.Request) {
	now := h.opts.Now()
	h.mu.Lock()
	if h.cached != nil && now.Sub(h.cachedAt) < summaryCacheTTL {
		sum := *h.cached
		h.mu.Unlock()
		sum.Cached = true
		writeJSON(w, http.StatusOK, sum)
		return
	}
	h.mu.Unlock()

	h.refreshProbeAsync()
	// Khusus sebelum probe pertama selesai: tunggu sebentar supaya label
	// sumber tidak salah "probe mati"; sesudah itu tidak pernah menunggu.
	h.mu.Lock()
	probePernah := !h.probeAt.IsZero()
	h.mu.Unlock()
	if !probePernah {
		select {
		case <-h.probeDone:
		case <-time.After(250 * time.Millisecond):
		case <-r.Context().Done():
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var raw *Raw
	if h.opts.Querier == nil {
		raw = &Raw{Notes: []string{"DATABASE_URL kosong: data operasional tidak dibaca"}}
	} else {
		raw = h.opts.Querier.Fetch(ctx)
	}
	disk, diskErr := h.opts.Disk(h.opts.Config.DiskPath)
	h.mu.Lock()
	probe := h.probe
	h.mu.Unlock()
	sum := BuildSummary(raw, h.opts.Config, probe, disk, diskErr, h.opts.Now())
	h.mu.Lock()
	stored := sum
	h.cached = &stored
	h.cachedAt = h.opts.Now()
	h.mu.Unlock()
	writeJSON(w, http.StatusOK, sum)
}

// requireKey menjaga /api/lite/*: key kosong = API mati 503 fail-closed,
// key salah = 401. Perbandingan constant-time atas hash supaya panjang
// key tidak bocor lewat waktu. Key tidak pernah dicatat ke log.
func (h *handler) requireKey(next http.HandlerFunc) http.HandlerFunc {
	opts := h.opts
	return func(w http.ResponseWriter, r *http.Request) {
		if opts.Config.TrustTailscale && strings.TrimSpace(r.Header.Get("Tailscale-User-Login")) != "" {
			next(w, r)
			return
		}
		if opts.Config.APIKey == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "lite_api_disabled"})
			return
		}
		want := sha256.Sum256([]byte(opts.Config.APIKey))
		got := sha256.Sum256([]byte(r.Header.Get("X-API-Key")))
		if subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// Run menjalankan proses Lite sampai sinyal berhenti. Hanya HTTP baca:
// tidak ada collector, scheduler, syslog, netflow, atau watcher apa pun
// yang dibuat di jalur ini.
func Run() error {
	cfg, err := ConfigFromEnv(os.LookupEnv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var querier Querier
	if cfg.DatabaseURL == "" {
		logger.Warn("Lite: DATABASE_URL kosong, summary tanpa data operasional")
	} else {
		pool, err := openReadOnlyPool(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer pool.Close()
		querier = &PGQuerier{Pool: pool, Logger: logger, TombstoneNames: cfg.TombstoneNames, GenieACSMongoAddr: cfg.GenieACSMongoAddr, DeviceSecret: cfg.DeviceSecret}
	}
	if cfg.APIKey == "" {
		logger.Warn("Lite: LITE_API_KEY kosong, /api/lite/* mati 503 (fail-closed); halaman /lite tetap terbuka tanpa data")
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           NewHandler(Options{Config: cfg, Querier: querier, Logger: logger}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("BACKUP Lite jalan (HTTP baca saja, nol collector/scheduler)", "addr", cfg.Addr)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// openReadOnlyPool membuka pool kecil yang sesinya read-only di level
// Postgres (default_transaction_read_only) + statement timeout, supaya
// Lite secara fisik tidak bisa menulis walau query-nya salah.
func openReadOnlyPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// Jangan sertakan URL: isinya kredensial.
		return nil, errors.New("DATABASE_URL tidak bisa dibaca sebagai alamat PostgreSQL")
	}
	poolCfg.MaxConns = 4
	if poolCfg.ConnConfig.RuntimeParams == nil {
		poolCfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	poolCfg.ConnConfig.RuntimeParams["application_name"] = "noc-backup-lite"
	poolCfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	poolCfg.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("siapkan koneksi Lite: %w", err)
	}
	return pool, nil
}
