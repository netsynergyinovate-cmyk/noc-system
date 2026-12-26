package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/store"
)

type fakePanelsSource struct{ calls int }

func (f *fakePanelsSource) DashboardPanels(ctx context.Context, now time.Time) (store.DashboardPanelsData, error) {
	f.calls++
	var d store.DashboardPanelsData
	d.BotPelanggan.MasukHariIni = 3
	d.BotPelanggan.Buckets24Jam = []store.PanelBucket{}
	d.Aktivitas.Buckets12Jam = []store.PanelBucket{}
	d.Aktivitas.Terbaru = []store.AktivitasTerbaru{}
	return d, nil
}

type fakeConn struct{ net.Conn }

func (fakeConn) Close() error { return nil }

func TestDashboardPanelsCacheDanGangguanTurunan(t *testing.T) {
	src := &fakePanelsSource{}
	api := newDashboardPanelsAPI(src)
	now := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	api.now = func() time.Time { return now }
	api.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "x.com") {
			return nil, errors.New("refused")
		}
		return fakeConn{}, nil
	}
	mux := http.NewServeMux()
	api.register(mux)

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/panels", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d body %s", rec.Code, rec.Body)
		}
		if i == 0 {
			var body struct {
				Data dashboardPanelsResponse `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Data.PingPlatform) != 16 {
				t.Fatalf("ping platform %d, mau 16", len(body.Data.PingPlatform))
			}
			if body.Data.PingLabel != "TCP 443" || body.Data.TelegramTerhubung {
				t.Fatalf("label/telegram salah: %+v", body.Data)
			}
			for _, p := range body.Data.PingPlatform {
				if p.ID == "x" && (!p.Gangguan || p.LatencyMs != nil) {
					t.Fatalf("x gagal harus gangguan tanpa ms: %+v", p)
				}
				if p.ID == "google" && (p.Gangguan || p.LatencyMs == nil) {
					t.Fatalf("google online tidak gangguan: %+v", p)
				}
			}
			if strings.Contains(rec.Body.String(), "phone") {
				t.Fatal("respons memuat phone (PII)")
			}
		}
	}
	if src.calls != 1 {
		t.Fatalf("cache 20dtk: source dipanggil %d kali, mau 1", src.calls)
	}
	now = now.Add(21 * time.Second)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/panels", nil))
	if src.calls != 2 {
		t.Fatalf("sesudah cache lewat source dipanggil %d kali, mau 2", src.calls)
	}
	// Metode selain GET ditolak readOnly.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/dashboard/panels", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d, mau 405", rec.Code)
	}
}
