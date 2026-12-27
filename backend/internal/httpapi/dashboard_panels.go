package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"noc-isp/backend/internal/store"
)

// GET /api/v1/dashboard/panels: agregat panel dashboard (BOT Pelanggan,
// BOT Operator, WhatsApp, Aktivitas Notifikasi, Ping Platform,
// Downdetector turunan). Dilindungi tiket realtime yang sama dengan
// /api/v1/dashboard/telemetry (requireTicket di handler.go).
// Cache 5 detik: frontend polling 5 detik (rasa hidup sama demo),
// ping platform cache 15 detik.
// Tanpa PII: tidak ada nomor, isi pesan, atau nama pelanggan.

type DashboardPanelsSource interface {
	DashboardPanels(ctx context.Context, now time.Time) (store.DashboardPanelsData, error)
}

// DashboardIngestSource: tulis log VPS (perintah operator, Telegram,
// dibaca WA, heartbeat gateway) ke ORI. Opsional.
type DashboardIngestSource interface {
	IngestDashboard(ctx context.Context, events []store.IngestEvent) (int, error)
}

type PlatformPing struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LatencyMs *int   `json:"latencyMs"` // null = TCP 443 gagal/timeout
	Status    string `json:"status"`    // online|timeout|error
	// Gangguan turunan ping ini sendiri (gagal atau >300 ms), BUKAN
	// laporan pengguna Downdetector: sumber laporan itu tidak ada.
	Gangguan bool `json:"gangguan"`
}

type dashboardPanelsResponse struct {
	GeneratedAt  int64                   `json:"generatedAt"`
	Timezone     string                  `json:"timezone"`
	BotPelanggan store.BotPelangganPanel `json:"botPelanggan"`
	BotOperator  store.BotOperatorPanel  `json:"botOperator"`
	Whatsapp     store.WhatsappPanel     `json:"whatsapp"`
	Aktivitas    store.AktivitasPanel    `json:"aktivitas"`
	PingPlatform []PlatformPing          `json:"pingPlatform"`
	PingLabel    string                  `json:"pingLabel"`
	// Telegram operator dari telegram_logs (ingest VPS); null =
	// belum ada log masuk, frontend — + alasan, bukan 0/100%.
	Telegram          *store.TelegramPanel `json:"telegram"`
	TelegramTerhubung bool                 `json:"telegramTerhubung"`
	SectionErrors     map[string]string    `json:"sectionErrors,omitempty"`
}

var platformTargets = []struct{ id, name, host string }{
	{"google", "Google", "www.google.com"},
	{"youtube", "YouTube", "www.youtube.com"},
	{"facebook", "Facebook", "www.facebook.com"},
	{"instagram", "Instagram", "www.instagram.com"},
	{"tiktok", "TikTok", "www.tiktok.com"},
	{"whatsapp", "WhatsApp", "web.whatsapp.com"},
	{"telegram", "Telegram", "telegram.org"},
	{"x", "X", "x.com"},
	{"netflix", "Netflix", "www.netflix.com"},
	{"spotify", "Spotify", "open.spotify.com"},
	{"discord", "Discord", "discord.com"},
	{"twitch", "Twitch", "www.twitch.tv"},
	{"threads", "Threads", "www.threads.net"},
	{"messenger", "Messenger", "www.messenger.com"},
	{"zoom", "Zoom", "zoom.us"},
	{"shopee", "Shopee", "shopee.co.id"},
}

const (
	panelsCacheTTL   = 5 * time.Second
	platformCacheTTL = 15 * time.Second
	platformTimeout  = 2 * time.Second
	gangguanMs       = 300
)

type dashboardPanelsAPI struct {
	source DashboardPanelsSource
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	now    func() time.Time

	mu         sync.Mutex
	cached     *dashboardPanelsResponse
	cachedAt   time.Time
	platform   []PlatformPing
	platformAt time.Time
}

func newDashboardPanelsAPI(source DashboardPanelsSource) *dashboardPanelsAPI {
	return &dashboardPanelsAPI{
		source: source,
		dial:   (&net.Dialer{}).DialContext,
		now:    time.Now,
	}
}

func (a *dashboardPanelsAPI) register(mux *http.ServeMux) {
	mux.Handle("/api/v1/dashboard/panels", readOnly(a.panels))
}

func (a *dashboardPanelsAPI) panels(w http.ResponseWriter, r *http.Request) {
	if _, err := parseQuery(r); err != nil {
		badRequest(w, err)
		return
	}
	// Kunci selama mengisi cache: permintaan bersamaan menunggu satu
	// pengisian, bukan menembak database + 16 dial sekaligus.
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.cached != nil && now.Sub(a.cachedAt) < panelsCacheTTL {
		writeJSON(w, http.StatusOK, dataResponse[*dashboardPanelsResponse]{Data: a.cached})
		return
	}
	data, err := a.source.DashboardPanels(r.Context(), now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal_error"})
		return
	}
	if a.platform == nil || now.Sub(a.platformAt) >= platformCacheTTL {
		a.platform = a.probePlatforms(r.Context())
		a.platformAt = now
	}
	resp := &dashboardPanelsResponse{
		GeneratedAt:       now.Unix(),
		Timezone:          "Asia/Jakarta",
		BotPelanggan:      data.BotPelanggan,
		BotOperator:       data.BotOperator,
		Whatsapp:          data.Whatsapp,
		Aktivitas:         data.Aktivitas,
		PingPlatform:      a.platform,
		PingLabel:         "TCP 443",
		Telegram:          data.Telegram,
		TelegramTerhubung: data.Telegram != nil && data.Telegram.Terhubung,
		SectionErrors:     data.SectionErrors,
	}
	a.cached, a.cachedAt = resp, now
	writeJSON(w, http.StatusOK, dataResponse[*dashboardPanelsResponse]{Data: resp})
}

// probePlatforms: TCP connect 443 ke 16 platform bersamaan. Ini latensi
// TCP dari server NOC, bukan ICMP ping dan bukan laporan pengguna.
func (a *dashboardPanelsAPI) probePlatforms(ctx context.Context) []PlatformPing {
	out := make([]PlatformPing, len(platformTargets))
	var wg sync.WaitGroup
	for i, t := range platformTargets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			item := PlatformPing{ID: t.id, Name: t.name, Status: "error", Gangguan: true}
			dctx, cancel := context.WithTimeout(ctx, platformTimeout)
			defer cancel()
			start := time.Now()
			conn, err := a.dial(dctx, "tcp", net.JoinHostPort(t.host, "443"))
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					item.Status = "timeout"
				}
				out[i] = item
				return
			}
			_ = conn.Close()
			ms := int(time.Since(start).Milliseconds())
			item.LatencyMs, item.Status = &ms, "online"
			item.Gangguan = ms > gangguanMs
			out[i] = item
		}()
	}
	wg.Wait()
	return out
}

// RegisterDashboardIngest: POST /api/v1/dashboard/ingest untuk VPS
// (Hermes/gateway) lewat WireGuard -> app proxy. Wajib header
// X-Ingest-Token = DASHBOARD_INGEST_TOKEN (konstan-waktu); env
// kosong = rute tidak terdaftar. Backend hanya loopback, jadi
// jalur masuknya proxy Next /api/dashboard/ingest.
func RegisterDashboardIngest(mux *http.ServeMux, source DashboardPanelsSource) {
	ingest, ok := source.(DashboardIngestSource)
	token := os.Getenv("DASHBOARD_INGEST_TOKEN")
	if !ok || token == "" {
		return
	}
	mux.HandleFunc("POST /api/v1/dashboard/ingest", func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Ingest-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthorized"})
			return
		}
		var body struct {
			Events []store.IngestEvent `json:"events"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			badRequest(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		n, err := ingest.IngestDashboard(ctx, body.Events)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "ingest_failed", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, dataResponse[map[string]int]{Data: map[string]int{"accepted": n}})
	})
}
