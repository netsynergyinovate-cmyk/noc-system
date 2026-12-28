package lite

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeQuerier struct {
	raw       *Raw
	customers []CustomerDetail
	fetches   *int
}

func (f fakeQuerier) Fetch(context.Context) *Raw {
	if f.fetches != nil {
		*f.fetches++
	}
	return f.raw
}

func (f fakeQuerier) Customers(context.Context) ([]CustomerDetail, error) {
	return f.customers, nil
}

func (f fakeQuerier) TombstoneNameList(context.Context) ([]string, error) {
	return []string{"ATIK MARTINI", "MUHAMMAD ABDULLAH MUSNI", "SUCI"}, nil
}

func testHandler(t *testing.T, cfg Config, raw *Raw, oriHealthy *bool) http.Handler {
	t.Helper()
	now := time.Date(2026, 12, 28, 15, 30, 0, 0, time.UTC)
	return NewHandler(Options{
		Config:  cfg,
		Querier: fakeQuerier{raw: raw},
		Probe: func(context.Context) ProbeResult {
			return ProbeResult{Healthy: oriHealthy, CheckedAt: &now}
		},
		Disk: func(path string) (*Disk, error) {
			return &Disk{Path: path, TotalBytes: 100, UsedBytes: 89, FreeBytes: 11, UsedPercent: 89}, nil
		},
		Now: func() time.Time { return now },
	})
}

func get(t *testing.T, h http.Handler, path, key string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func boolPtr(b bool) *bool { return &b }

func TestAuthFailClosedTanpaKey(t *testing.T) {
	cfg := Config{Addr: DefaultAddr, DiskPath: "/", Modules: Modules("")}
	h := testHandler(t, cfg, &Raw{}, boolPtr(true))

	for _, path := range []string{"/api/lite/summary", "/api/lite/modules", "/api/lite/customer?q=dewi"} {
		if rec := get(t, h, path, "apa-saja"); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s tanpa LITE_API_KEY = %d, mau 503 fail-closed", path, rec.Code)
		}
	}
	if rec := get(t, h, "/api/health", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"mode":"lite"`) {
		t.Errorf("health = %d %s, mau 200 mode lite", rec.Code, rec.Body.String())
	}
	if rec := get(t, h, "/lite", ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "BACKUP STANDBY") {
		t.Errorf("halaman /lite = %d, mau 200 berisi badge standby", rec.Code)
	}
}

func TestAuthKeySalahDanBenar(t *testing.T) {
	cfg := Config{Addr: DefaultAddr, APIKey: "uji", DiskPath: "/", Modules: Modules("")}
	h := testHandler(t, cfg, &Raw{}, boolPtr(true))

	if rec := get(t, h, "/api/lite/summary", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("tanpa header = %d, mau 401", rec.Code)
	}
	if rec := get(t, h, "/api/lite/summary", "salah"); rec.Code != http.StatusUnauthorized {
		t.Errorf("key salah = %d, mau 401", rec.Code)
	}
	if rec := get(t, h, "/api/lite/summary", "uji"); rec.Code != http.StatusOK {
		t.Errorf("key benar = %d, mau 200", rec.Code)
	}
}

func TestModulesBawaanDanOverride(t *testing.T) {
	aktif := []string{}
	belum := []string{}
	for _, m := range Modules("") {
		if m.Active {
			aktif = append(aktif, m.ID)
		} else {
			belum = append(belum, m.ID)
		}
	}
	if got := strings.Join(aktif, ","); got != "redaman,pppoe,trafik,tagihan,payment,notifikasi" {
		t.Errorf("modul aktif bawaan = %s", got)
	}
	if got := strings.Join(belum, ","); got != "genieacs,netflow,peta,scanner,sla,cuaca,anomali" {
		t.Errorf("modul belum bawaan = %s", got)
	}

	for _, m := range Modules("redaman, modul-ngawur") {
		want := m.ID == "redaman"
		if m.Active != want {
			t.Errorf("override: %s active=%v, mau %v", m.ID, m.Active, want)
		}
	}
}

func TestSummarySaringTombstoneDanLabelORI(t *testing.T) {
	now := time.Date(2026, 12, 28, 15, 30, 0, 0, time.UTC)
	raw := &Raw{
		Customers: &Customers{Total: 74, Online: 69, Offline: 5, UpdatedAt: &now},
		Weakest: []WeakONU{
			{Name: "ATIK MARTINI", Pon: 1, Onu: 1, RxDbm: -31, Status: "online", CapturedAt: now, RunsnetStatus: "Terminate"},
			{Name: "DEWI", Pon: 5, Onu: 14, RxDbm: -27.96, Status: "online", CapturedAt: now, RunsnetStatus: "Active"},
			{Name: "MUHABI", Pon: 2, Onu: 17, RxDbm: -26.78, Status: "online", CapturedAt: now},
		},
		GenieACS: &GenieACS{Source: "Mongo standby"},
		Notes:    []string{"GenieACS BACKUP standby di Mongo"},
	}
	cfg := Config{Addr: DefaultAddr, APIKey: "k", DiskPath: "/", Modules: Modules("")}
	h := testHandler(t, cfg, raw, boolPtr(true))

	rec := get(t, h, "/api/lite/summary", "k")
	if rec.Code != http.StatusOK {
		t.Fatalf("summary = %d", rec.Code)
	}
	var sum Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if len(sum.Weakest) != 2 || sum.Weakest[0].Name != "DEWI" {
		t.Errorf("weakest = %+v, tombstone Terminate harus tersaring", sum.Weakest)
	}
	if sum.Source.Label != "ORI-utama/BACKUP-standby" {
		t.Errorf("label = %q, mau ORI-utama/BACKUP-standby", sum.Source.Label)
	}
	if sum.Source.DataSource != "Postgres BACKUP (sinkron)" {
		t.Errorf("dataSource = %q, tidak boleh klaim data ORI live", sum.Source.DataSource)
	}
	if sum.GenieACS == nil || sum.GenieACS.DeviceCount != nil {
		t.Errorf("genieacs = %+v, deviceCount harus null (Mongo standby)", sum.GenieACS)
	}
	if sum.Traffic != nil || sum.Billing != nil {
		t.Errorf("bagian tak terbaca harus null, dapat traffic=%v billing=%v", sum.Traffic, sum.Billing)
	}
	if sum.Disk == nil || sum.Disk.UsedPercent != 89 {
		t.Errorf("disk = %+v", sum.Disk)
	}
	if len(sum.Modules) != 13 {
		t.Errorf("modules = %d, mau 13", len(sum.Modules))
	}
}

func TestSummaryLabelORITidakSehatDanProbeMati(t *testing.T) {
	cfg := Config{Addr: DefaultAddr, APIKey: "k", DiskPath: "/", Modules: Modules("")}
	for _, tc := range []struct {
		healthy *bool
		label   string
	}{
		{boolPtr(false), "BACKUP-standby/ORI-tidak-sehat"},
		{nil, "BACKUP-standby/probe-ORI-mati"},
	} {
		h := testHandler(t, cfg, &Raw{}, tc.healthy)
		rec := get(t, h, "/api/lite/summary", "k")
		var sum Summary
		if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
			t.Fatal(err)
		}
		if sum.Source.Label != tc.label {
			t.Errorf("label = %q, mau %q", sum.Source.Label, tc.label)
		}
	}
}

func TestSummaryDiskGagalJadiCatatan(t *testing.T) {
	now := time.Now()
	sum := BuildSummary(&Raw{}, Config{Modules: Modules("")},
		ProbeResult{Healthy: boolPtr(true)}, nil, errors.New("statfs / gagal"), now)
	if sum.Disk != nil || len(sum.Notes) != 1 {
		t.Errorf("disk gagal harus null + 1 catatan, dapat disk=%v notes=%v", sum.Disk, sum.Notes)
	}
	if sum.Weakest == nil || sum.Notes == nil {
		t.Error("weakest/notes harus array kosong, bukan null")
	}
}

func TestConfigBawaanDanValidasi(t *testing.T) {
	env := map[string]string{}
	cfg, err := ConfigFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "127.0.0.1:3312" {
		t.Errorf("addr bawaan = %q, mau 127.0.0.1:3312 (3311 dipakai backup-status)", cfg.Addr)
	}
	if cfg.OriHealthURL != DefaultOriHealthURL || cfg.DiskPath != "/" {
		t.Errorf("bawaan ori/disk = %q %q", cfg.OriHealthURL, cfg.DiskPath)
	}

	env["LITE_ORI_HEALTH_URL"] = ""
	cfg, err = ConfigFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil || cfg.OriHealthURL != "" {
		t.Errorf("probe ORI diset kosong harus mati, dapat %q err %v", cfg.OriHealthURL, err)
	}

	for _, bad := range []string{":3312", "127.0.0.1", "127.0.0.1:abc", "127.0.0.1:99999"} {
		env = map[string]string{"LITE_ADDR": bad}
		if _, err := ConfigFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err == nil {
			t.Errorf("LITE_ADDR %q harus ditolak", bad)
		}
	}
}

func TestHalamanTanpaAngkaSnapshot(t *testing.T) {
	// Halaman render dari API; angka snapshot contoh tidak boleh hardcode.
	for _, bocor := range []string{"Dewi Kurnia", "105,37", "Rp3.600.000", "14.32"} {
		if strings.Contains(string(pageHTML), bocor) {
			t.Errorf("page.html mengandung angka snapshot hardcode %q", bocor)
		}
	}
	if !strings.Contains(string(pageHTML), "sessionStorage") ||
		!strings.Contains(string(pageHTML), "/api/lite/summary") {
		t.Error("page.html harus fetch /api/lite/summary dengan key sessionStorage")
	}
}
