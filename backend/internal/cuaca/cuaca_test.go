package cuaca

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const bmkgSample = `{
 "lokasi":{"adm4":"17.06.03.2014","provinsi":"Bengkulu","kotkab":"Muko Muko","kecamatan":"Teras Terunjam","desa":"Tunggal Jaya","lon":101.2526952486,"lat":-2.512642349,"timezone":"Asia/Jakarta"},
 "data":[{"cuaca":[[{"t":28,"tcc":81,"weather":61,"weather_desc":"Hujan Ringan","weather_desc_en":"Light Rain","wd_deg":236,"wd":"SW","wd_to":"NE","ws":5.2,"hu":86,"vs":null,"vs_text":null,"analysis_date":"2026-12-28T00:00:00","local_datetime":"2026-12-28 13:00:00"}],
 [{"t":27,"tcc":99,"weather":61,"weather_desc":"Hujan Ringan","weather_desc_en":"Light Rain","wd_deg":225,"wd":"SW","wd_to":"NE","ws":3.7,"hu":91,"vs":null,"vs_text":null,"analysis_date":"2026-12-28T00:00:00","local_datetime":"2026-12-28 16:00:00"}]]}]
}`

const radarSample = `{"generated":1798433724,"host":"https://tilecache.rainviewer.com","radar":{"past":[{"time":1798431000,"path":"/v2/radar/aaa"},{"time":1798431600,"path":"/v2/radar/bbb"}]}}`

func testService(t *testing.T, bmkgBody *string, radarBody string) *Service {
	t.Helper()
	bmkg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, *bmkgBody)
	}))
	t.Cleanup(bmkg.Close)
	radar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, radarBody)
	}))
	t.Cleanup(radar.Close)
	s := NewService(nil)
	s.bmkg = bmkg.URL
	s.radar = radar.URL
	s.now = func() time.Time { return time.Date(2026, 12, 28, 12, 18, 0, 0, wib) }
	return s
}

func TestPageDataRealParse(t *testing.T) {
	body := bmkgSample
	s := testService(t, &body, radarSample)
	resp, err := s.PageData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resp.Location.Desa != "Tunggal Jaya" || resp.Location.Adm4 != Adm4 {
		t.Fatalf("lokasi salah: %+v", resp.Location)
	}
	if len(resp.Points) != 2 || resp.NearestIndex != 0 {
		t.Fatalf("titik salah: %d nearest %d", len(resp.Points), resp.NearestIndex)
	}
	p := resp.Points[0]
	if p.WeatherDesc != "Hujan Ringan" || p.TempC != 28 || p.VisibilityM != nil {
		t.Fatalf("titik terdekat salah: %+v", p)
	}
	if len(resp.Radar.Frames) != 2 || resp.Radar.Frames[1].Path != "/v2/radar/bbb" {
		t.Fatalf("frame radar salah: %+v", resp.Radar)
	}
	if resp.Stale {
		t.Fatal("data segar ditandai basi")
	}
}

func TestPageDataRejectWrongLocation(t *testing.T) {
	body := strings.Replace(bmkgSample, "Tunggal Jaya", "Desa Lain", 1)
	s := testService(t, &body, radarSample)
	if _, err := s.PageData(context.Background()); err == nil {
		t.Fatal("lokasi salah harus ditolak")
	}
}

func TestPageDataStaleFallback(t *testing.T) {
	body := bmkgSample
	s := testService(t, &body, radarSample)
	if _, err := s.PageData(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Lewati TTL lalu BMKG rusak: cache terakhir berlabel basi.
	s.now = func() time.Time { return time.Date(2026, 12, 28, 13, 0, 0, 0, wib) }
	body = "bukan json"
	resp, err := s.PageData(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Stale || len(resp.Points) != 2 {
		t.Fatalf("fallback basi salah: stale=%v titik=%d", resp.Stale, len(resp.Points))
	}
}

func TestNearestIndexRolling(t *testing.T) {
	points := []Point{{Unix: 1000}, {Unix: 1000 + 3*3600}, {Unix: 1000 + 6*3600}}
	now := time.Unix(1000+2*3600, 0)
	if got := nearestIndex(points, now); got != 1 {
		t.Fatalf("nearest=%d, mau 1", got)
	}
}
