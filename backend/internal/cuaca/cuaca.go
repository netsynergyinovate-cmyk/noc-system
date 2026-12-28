// Package cuaca mengambil prakiraan resmi BMKG desa Tunggal Jaya
// (adm4 17.06.03.2014) dan daftar frame radar hujan RainViewer,
// semuanya data real saat runtime: tidak ada nilai contoh/mock.
// Titik prakiraan BMKG bergulir mengikuti waktu ambil (terbukti
// 28 Des 2026: 11.28 titik 12.00/15.00/18.00, 12.18 titik
// 13.00/16.00/19.00), jadi label jam selalu dari local_datetime
// apa adanya. Cache pendek + fallback data terakhir berlabel basi;
// gagal tanpa cache adalah error, bukan kondisi karangan.
package cuaca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

const (
	Adm4      = "17.06.03.2014"
	Desa      = "Tunggal Jaya"
	bmkgURL   = "https://www.bmkg.go.id/publik/cuaca/" + Adm4
	radarURL  = "https://api.rainviewer.com/public/weather-maps.json"
	tileHost  = "https://tilecache.rainviewer.com"
	maxBody   = 2 << 20
	bmkgTTL   = 10 * time.Minute
	radarTTL  = 5 * time.Minute
	userAgent = "noc-system-cuaca/1.0 (+dashboard NOC NET.SI)"
)

var wib = time.FixedZone("WIB", 7*60*60)

type Location struct {
	Adm4      string  `json:"adm4"`
	Desa      string  `json:"desa"`
	Kecamatan string  `json:"kecamatan"`
	Kotkab    string  `json:"kotkab"`
	Provinsi  string  `json:"provinsi"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Timezone  string  `json:"timezone"`
}

type Point struct {
	LocalDatetime string   `json:"localDatetime"`
	Unix          int64    `json:"unix"`
	TempC         float64  `json:"tempC"`
	CloudCoverPct *float64 `json:"cloudCoverPct"`
	WeatherCode   int      `json:"weatherCode"`
	WeatherDesc   string   `json:"weatherDesc"`
	WeatherDescEn string   `json:"weatherDescEn"`
	WindDirDeg    *float64 `json:"windDirDeg"`
	WindFrom      string   `json:"windFrom"`
	WindTo        string   `json:"windTo"`
	WindKmh       *float64 `json:"windKmh"`
	HumidityPct   *float64 `json:"humidityPct"`
	VisibilityM   *float64 `json:"visibilityM"`
	VisibilityTxt *string  `json:"visibilityText"`
}

type RadarFrame struct {
	Unix int64  `json:"unix"`
	Path string `json:"path"`
}

type Radar struct {
	GeneratedAt int64        `json:"generatedAt"`
	Host        string       `json:"host"`
	Frames      []RadarFrame `json:"frames"`
	Stale       bool         `json:"stale"`
	Error       string       `json:"error,omitempty"`
}

type Response struct {
	GeneratedAt  int64    `json:"generatedAt"`
	FetchedAt    int64    `json:"fetchedAt"`
	Stale        bool     `json:"stale"`
	Source       string   `json:"source"`
	AnalysisDate string   `json:"analysisDate"`
	Location     Location `json:"location"`
	Points       []Point  `json:"points"`
	NearestIndex int      `json:"nearestIndex"`
	Radar        Radar    `json:"radar"`
}

type bmkgPayload struct {
	Lokasi struct {
		Adm4      string  `json:"adm4"`
		Provinsi  string  `json:"provinsi"`
		Kotkab    string  `json:"kotkab"`
		Kecamatan string  `json:"kecamatan"`
		Desa      string  `json:"desa"`
		Lon       float64 `json:"lon"`
		Lat       float64 `json:"lat"`
		Timezone  string  `json:"timezone"`
	} `json:"lokasi"`
	Data []struct {
		Cuaca [][]struct {
			T             float64  `json:"t"`
			Tcc           *float64 `json:"tcc"`
			Weather       int      `json:"weather"`
			WeatherDesc   string   `json:"weather_desc"`
			WeatherDescEn string   `json:"weather_desc_en"`
			WdDeg         *float64 `json:"wd_deg"`
			Wd            string   `json:"wd"`
			WdTo          string   `json:"wd_to"`
			Ws            *float64 `json:"ws"`
			Hu            *float64 `json:"hu"`
			Vs            *float64 `json:"vs"`
			VsText        *string  `json:"vs_text"`
			AnalysisDate  string   `json:"analysis_date"`
			LocalDatetime string   `json:"local_datetime"`
		} `json:"cuaca"`
	} `json:"data"`
}

type radarPayload struct {
	Generated int64  `json:"generated"`
	Host      string `json:"host"`
	Radar     struct {
		Past []struct {
			Time int64  `json:"time"`
			Path string `json:"path"`
		} `json:"past"`
	} `json:"radar"`
}

type Service struct {
	logger *slog.Logger
	client *http.Client
	now    func() time.Time
	bmkg   string
	radar  string

	mu         sync.Mutex
	cached     *Response
	cachedAt   time.Time
	radarCache *Radar
	radarAt    time.Time
}

func NewService(logger *slog.Logger) *Service {
	return &Service{
		logger: logger,
		now:    time.Now,
		bmkg:   bmkgURL,
		radar:  radarURL,
		client: &http.Client{
			Timeout: 12 * time.Second,
			// Anti-SSRF: hanya host tetap di atas; redirect hanya
			// boleh tetap di host yang sama.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("terlalu banyak redirect")
				}
				if req.URL.Host != via[0].URL.Host || req.URL.Scheme != "https" {
					return fmt.Errorf("redirect ke host lain ditolak: %s", req.URL.Host)
				}
				return nil
			},
		},
	}
}

func (s *Service) fetchJSON(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d dari %s", res.StatusCode, req.URL.Host)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func parseBMKG(p bmkgPayload) (Location, []Point, string, error) {
	if p.Lokasi.Adm4 != Adm4 || p.Lokasi.Desa != Desa {
		return Location{}, nil, "", fmt.Errorf("lokasi BMKG tidak cocok: adm4=%q desa=%q", p.Lokasi.Adm4, p.Lokasi.Desa)
	}
	loc := Location{
		Adm4: p.Lokasi.Adm4, Desa: p.Lokasi.Desa, Kecamatan: p.Lokasi.Kecamatan,
		Kotkab: p.Lokasi.Kotkab, Provinsi: p.Lokasi.Provinsi,
		Lat: p.Lokasi.Lat, Lon: p.Lokasi.Lon, Timezone: p.Lokasi.Timezone,
	}
	var points []Point
	analysis := ""
	for _, d := range p.Data {
		for _, day := range d.Cuaca {
			for _, r := range day {
				t, err := time.ParseInLocation("2006-01-02 15:04:05", r.LocalDatetime, wib)
				if err != nil {
					continue
				}
				if analysis == "" {
					analysis = r.AnalysisDate
				}
				points = append(points, Point{
					LocalDatetime: r.LocalDatetime, Unix: t.Unix(),
					TempC: r.T, CloudCoverPct: r.Tcc,
					WeatherCode: r.Weather, WeatherDesc: r.WeatherDesc, WeatherDescEn: r.WeatherDescEn,
					WindDirDeg: r.WdDeg, WindFrom: r.Wd, WindTo: r.WdTo, WindKmh: r.Ws,
					HumidityPct: r.Hu, VisibilityM: r.Vs, VisibilityTxt: r.VsText,
				})
			}
		}
	}
	if len(points) == 0 {
		return Location{}, nil, "", errors.New("prakiraan BMKG kosong")
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Unix < points[j].Unix })
	return loc, points, analysis, nil
}

func nearestIndex(points []Point, now time.Time) int {
	// Titik terdekat: titik pertama yang belum lewat lebih dari
	// 90 menit (titik bergulir 3 jam); bila semua lewat, titik
	// terakhir.
	threshold := now.Add(-90 * time.Minute).Unix()
	for i, p := range points {
		if p.Unix >= threshold {
			return i
		}
	}
	return len(points) - 1
}

func (s *Service) fetchRadar(ctx context.Context, now time.Time) Radar {
	if s.radarCache != nil && now.Sub(s.radarAt) < radarTTL {
		return *s.radarCache
	}
	var p radarPayload
	if err := s.fetchJSON(ctx, s.radar, &p); err != nil {
		if s.radarCache != nil {
			stale := *s.radarCache
			stale.Stale = true
			stale.Error = "frame radar terakhir, gagal memuat yang baru"
			return stale
		}
		if s.logger != nil {
			s.logger.Warn("cuaca: radar gagal", "error", err)
		}
		return Radar{Host: tileHost, Frames: []RadarFrame{}, Error: "radar tidak bisa dimuat"}
	}
	frames := make([]RadarFrame, 0, len(p.Radar.Past))
	for _, f := range p.Radar.Past {
		if f.Time > 0 && f.Path != "" {
			frames = append(frames, RadarFrame{Unix: f.Time, Path: f.Path})
		}
	}
	if len(frames) > 12 {
		frames = frames[len(frames)-12:]
	}
	host := p.Host
	if host == "" {
		host = tileHost
	}
	r := Radar{GeneratedAt: p.Generated, Host: host, Frames: frames}
	s.radarCache = &r
	s.radarAt = now
	return r
}

// PageData mengembalikan cuaca real Tunggal Jaya. Cache BMKG
// 10 menit; gagal fetch memakai cache terakhir berlabel basi;
// tanpa cache sama sekali adalah error (frontend menampilkan
// status gagal, bukan kondisi karangan).
func (s *Service) PageData(ctx context.Context) (*Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.cached != nil && now.Sub(s.cachedAt) < bmkgTTL {
		out := *s.cached
		out.GeneratedAt = now.Unix()
		out.NearestIndex = nearestIndex(out.Points, now)
		out.Radar = s.fetchRadar(ctx, now)
		return &out, nil
	}
	var p bmkgPayload
	if err := s.fetchJSON(ctx, s.bmkg, &p); err != nil {
		if s.cached != nil {
			out := *s.cached
			out.Stale = true
			out.GeneratedAt = now.Unix()
			out.NearestIndex = nearestIndex(out.Points, now)
			out.Radar = s.fetchRadar(ctx, now)
			if s.logger != nil {
				s.logger.Warn("cuaca: BMKG gagal, pakai cache basi", "error", err)
			}
			return &out, nil
		}
		return nil, fmt.Errorf("BMKG tidak bisa dimuat: %w", err)
	}
	loc, points, analysis, err := parseBMKG(p)
	if err != nil {
		if s.cached != nil {
			out := *s.cached
			out.Stale = true
			out.GeneratedAt = now.Unix()
			out.NearestIndex = nearestIndex(out.Points, now)
			out.Radar = s.fetchRadar(ctx, now)
			return &out, nil
		}
		return nil, err
	}
	resp := &Response{
		GeneratedAt: now.Unix(), FetchedAt: now.Unix(),
		Source: "BMKG", AnalysisDate: analysis,
		Location: loc, Points: points,
		NearestIndex: nearestIndex(points, now),
		Radar:        s.fetchRadar(ctx, now),
	}
	s.cached = resp
	s.cachedAt = now
	return resp, nil
}
