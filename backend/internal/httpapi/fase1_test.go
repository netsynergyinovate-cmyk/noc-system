package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
)

type fase1FakeRepo struct {
	connectedErr error
	auditQueries []fase1.AuditRowsQuery
	flowQueries  []fase1.NetflowFlowsQuery
}

func (f *fase1FakeRepo) ConnectedDevices(context.Context) (int, int, error) {
	if f.connectedErr != nil {
		return 0, 0, f.connectedErr
	}
	return 1, 0, nil
}
func (f *fase1FakeRepo) AuditRows(_ context.Context, q fase1.AuditRowsQuery) ([]fase1.AuditRow, error) {
	f.auditQueries = append(f.auditQueries, q)
	return []fase1.AuditRow{{
		ID: "a1", Action: "login", Target: "sesi",
		Detail:    json.RawMessage(`{"summary":"Masuk"}`),
		CreatedAt: time.Unix(1_800_000_000, 0).UTC(),
	}}, nil
}
func (f *fase1FakeRepo) NetflowFlows(_ context.Context, q fase1.NetflowFlowsQuery) ([]fase1.NetflowRow, error) {
	f.flowQueries = append(f.flowQueries, q)
	return nil, nil
}
func (f *fase1FakeRepo) NetflowHistoryRows(context.Context, fase1.NetflowHistoryQuery) ([]fase1.NetflowHistoryRow, error) {
	return nil, nil
}
func (f *fase1FakeRepo) NetflowAny(context.Context) (bool, error) { return true, nil }
func (f *fase1FakeRepo) NetflowStatus(context.Context, time.Time) (int, *time.Time, int, error) {
	return 0, nil, 0, nil
}
func (f *fase1FakeRepo) MetricsAggregates(context.Context, time.Time) (fase1.MetricsAggregates, error) {
	return fase1.MetricsAggregates{CustTotal: 2, CustOnline: 1}, nil
}
func (f *fase1FakeRepo) RoutersForCPU(context.Context) ([]fase1.RouterRef, error) { return nil, nil }
func (f *fase1FakeRepo) TrafficHistory(context.Context, fase1.TrafficHistoryQuery) ([]fase1.HistoryPoint, error) {
	return nil, nil
}
func (f *fase1FakeRepo) TrafficRouters(context.Context, string) ([]fase1.RouterRef, error) {
	return nil, nil
}
func (f *fase1FakeRepo) PersistTrafficSample(context.Context, string, time.Time, time.Time, float64, float64) error {
	return nil
}

type fase1Harness struct {
	handler http.Handler
	tokens  *auth.Tokens
	repo    *fase1FakeRepo
	svc     *fase1.Service
}

func newFase1Harness(t *testing.T) *fase1Harness {
	t.Helper()
	tokens, err := auth.NewTokens(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	repo := &fase1FakeRepo{}
	svc := fase1.NewServiceWithRepository(repo, nil, "demo", nil)
	svc.Now = func() time.Time { return time.Unix(1_800_000_000, 0).UTC() }
	svc.Dial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("refused") }
	handler := NewHandler(Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Verifier: tokens,
		Fase1:    svc,
	})
	return &fase1Harness{handler: handler, tokens: tokens, repo: repo, svc: svc}
}

func (h *fase1Harness) ticket(t *testing.T, perms ...string) string {
	t.Helper()
	token, err := h.tokens.IssueWithPerms("user-1", perms, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (h *fase1Harness) request(t *testing.T, method, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func (h *fase1Harness) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return h.request(t, http.MethodGet, path, h.ticket(t, "fase1:proxy"), nil)
}

type fase1ErrorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"details"`
	} `json:"error"`
}

func decodeFase1Error(t *testing.T, rec *httptest.ResponseRecorder) fase1ErrorBody {
	t.Helper()
	var body fase1ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body error bukan JSON bersarang: %v body=%s", err, rec.Body)
	}
	return body
}

func TestFase1AuthNegatives(t *testing.T) {
	h := newFase1Harness(t)
	// Tanpa tiket -> 401 bersarang.
	rec := h.request(t, http.MethodGet, "/internal/fase1/setup/status", "", nil)
	if rec.Code != http.StatusUnauthorized || decodeFase1Error(t, rec).Error.Code != "UNAUTHORIZED" {
		t.Fatalf("tanpa tiket: %d %s", rec.Code, rec.Body)
	}
	// Tiket browser tanpa perm -> 403 (tidak bisa bypass guard Next).
	rec = h.request(t, http.MethodGet, "/internal/fase1/setup/status", h.ticket(t), nil)
	if rec.Code != http.StatusForbidden || decodeFase1Error(t, rec).Error.Code != "FORBIDDEN" {
		t.Fatalf("tiket tanpa perm: %d %s", rec.Code, rec.Body)
	}
	// Perm salah -> 403.
	rec = h.request(t, http.MethodGet, "/internal/fase1/setup/status", h.ticket(t, "alert:handle"), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("perm salah: %d %s", rec.Code, rec.Body)
	}
	// Tiket kedaluwarsa -> 401.
	expired, err := h.tokens.IssueWithPerms("user-1", []string{"fase1:proxy"}, time.Now().Add(-2*time.Minute), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	rec = h.request(t, http.MethodGet, "/internal/fase1/setup/status", expired, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("kedaluwarsa: %d %s", rec.Code, rec.Body)
	}
	// Tiket sah + perm -> 200, header persis.
	rec = h.get(t, "/internal/fase1/setup/status?abaikan=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("sah: %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type %q, mau application/json tanpa charset", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control %q", cc)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff harus ikut")
	}
	var body struct {
		Data fase1.SetupData `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Data.IsDemo || body.Data.Connected.Routers != 1 {
		t.Fatalf("setup body salah: %+v", body.Data)
	}
	// Header mode live menang atas bawaan demo; header aneh -> bawaan.
	rec = h.request(t, http.MethodGet, "/internal/fase1/setup/status", h.ticket(t, "fase1:proxy"),
		map[string]string{"X-Dashboard-Mode": "live"})
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Data.IsDemo {
		t.Fatal("header live harus menang")
	}
	rec = h.request(t, http.MethodGet, "/internal/fase1/setup/status", h.ticket(t, "fase1:proxy"),
		map[string]string{"X-Dashboard-Mode": "aneh"})
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if !body.Data.IsDemo {
		t.Fatal("header aneh harus jatuh ke bawaan demo")
	}
	// Method salah dengan tiket sah -> 405 + Allow.
	rec = h.request(t, http.MethodPost, "/internal/fase1/setup/status", h.ticket(t, "fase1:proxy"), nil)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	if decodeFase1Error(t, rec).Error.Code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("kode 405 salah: %s", rec.Body)
	}
}

func TestFase1NotRegisteredWithoutVerifierOrService(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokens, _ := auth.NewTokens(strings.Repeat("s", 32))
	svc := fase1.NewServiceWithRepository(&fase1FakeRepo{}, nil, "demo", nil)
	for name, opts := range map[string]Options{
		"tanpa verifier":  {Logger: logger, Fase1: svc},
		"tanpa service":   {Logger: logger, Verifier: tokens},
		"keduanya kosong": {Logger: logger},
	} {
		rec := httptest.NewRecorder()
		NewHandler(opts).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/fase1/setup/status", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d, mau 404", name, rec.Code)
		}
	}
}

func TestFase1SetupInternalError(t *testing.T) {
	h := newFase1Harness(t)
	h.repo.connectedErr = errors.New("db mati")
	rec := h.get(t, "/internal/fase1/setup/status")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	body := decodeFase1Error(t, rec)
	if body.Error.Code != "INTERNAL_ERROR" || body.Error.Message != "Terjadi kesalahan. Silakan coba lagi." {
		t.Fatalf("error 500 salah: %+v", body.Error)
	}
	if strings.Contains(rec.Body.String(), "db mati") {
		t.Fatal("pesan internal tidak boleh bocor")
	}
}

func TestFase1AuditParser(t *testing.T) {
	h := newFase1Harness(t)
	// parseInt: 10abc -> 10; before detik; duplikat pertama menang; asing diabaikan.
	rec := h.get(t, "/internal/fase1/audit?limit=10abc&before=1700000000&action=login&action=logout&q=router&bogus=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	q := h.repo.auditQueries[len(h.repo.auditQueries)-1]
	if q.Limit != 10 || q.Before == nil || q.Before.Unix() != 1700000000 || q.Action != "login" || q.Q != "router" {
		t.Fatalf("query audit salah: %+v", q)
	}
	var body struct {
		OK      bool               `json:"ok"`
		Entries []fase1.AuditEntry `json:"entries"`
		Data    []fase1.AuditEntry `json:"data"`
		Total   int                `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.OK || body.Total != 1 || len(body.Entries) != 1 || len(body.Data) != 1 {
		t.Fatalf("body audit salah: %+v", body)
	}
	// limit di luar 1..500 -> default 50, tanpa 422.
	for _, path := range []string{"/internal/fase1/audit?limit=0", "/internal/fase1/audit?limit=501", "/internal/fase1/audit?limit=abc", "/internal/fase1/audit?limit=0x10"} {
		rec = h.get(t, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status %d", path, rec.Code)
		}
	}
	// 0x10 parseInt radix10 -> 0 -> di luar rentang -> 50.
	if q := h.repo.auditQueries[len(h.repo.auditQueries)-1]; q.Limit != 50 {
		t.Fatalf("limit 0x10 harus 50, dapat %d", q.Limit)
	}
}

func TestFase1AuditExportParserAndCSV(t *testing.T) {
	h := newFase1Harness(t)
	// before milidetik (beda dari daftar audit yang detik).
	rec := h.get(t, "/internal/fase1/audit/export?before=1700000000000&limit=1e2")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	q := h.repo.auditQueries[len(h.repo.auditQueries)-1]
	if q.Limit != 100 || q.Before == nil || q.Before.UnixMilli() != 1700000000000 {
		t.Fatalf("query export salah: %+v", q)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Fatalf("Content-Type CSV %q", ct)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, `attachment; filename="audit-log-2027-01-15T08-00-00-000Z.csv"`) {
		t.Fatalf("Content-Disposition %q", cd)
	}
	if !strings.HasPrefix(rec.Body.String(), "\uFEFFWaktu,Aksi,Target,Aktor,Detail\r\n") {
		t.Fatalf("CSV harus BOM + header CRLF: %q", rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control CSV %q", cc)
	}
	// Koersi heksadesimal + duplikat terakhir menang + kosong dibuang.
	rec = h.get(t, "/internal/fase1/audit/export?limit=0x10&q=abc&q=&action=login&action=logout")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	q = h.repo.auditQueries[len(h.repo.auditQueries)-1]
	if q.Limit != 16 || q.Q != "abc" || q.Action != "logout" {
		t.Fatalf("koersi/duplikat salah: %+v", q)
	}
	// before ISO tanggal-saja = UTC; naif dibaca UTC.
	rec = h.get(t, "/internal/fase1/audit/export?before=2024-01-02")
	q = h.repo.auditQueries[len(h.repo.auditQueries)-1]
	if rec.Code != http.StatusOK || q.Before == nil || q.Before.Format(time.RFC3339) != "2024-01-02T00:00:00Z" {
		t.Fatalf("before tanggal salah: %d %+v", rec.Code, q.Before)
	}
	rec = h.get(t, "/internal/fase1/audit/export?before=2024-01-02T03:04:05")
	q = h.repo.auditQueries[len(h.repo.auditQueries)-1]
	if rec.Code != http.StatusOK || q.Before == nil || q.Before.Format(time.RFC3339) != "2024-01-02T03:04:05Z" {
		t.Fatalf("before naif harus UTC: %d %+v", rec.Code, q.Before)
	}
	// Validasi: asing strict, limit pecahan, before rusak -> 422 bersarang.
	rec = h.get(t, "/internal/fase1/audit/export?bogus=1&limit=10.5&before=nope")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	body := decodeFase1Error(t, rec)
	if body.Error.Code != "VALIDATION_ERROR" || body.Error.Message != "Periksa kembali field yang dikirim." {
		t.Fatalf("error validasi salah: %+v", body.Error)
	}
	if len(body.Error.Details) != 3 {
		t.Fatalf("details harus 3: %+v", body.Error.Details)
	}
	// Urutan schema (limit, before) lalu kunci asing field "".
	if body.Error.Details[0].Field != "limit" || body.Error.Details[1].Field != "before" || body.Error.Details[2].Field != "" {
		t.Fatalf("urutan details salah: %+v", body.Error.Details)
	}
	if !strings.Contains(body.Error.Details[2].Message, "bogus") {
		t.Fatalf("pesan asing harus menyebut parameter: %q", body.Error.Details[2].Message)
	}
}

func TestFase1NetflowParser(t *testing.T) {
	h := newFase1Harness(t)
	rec := h.get(t, "/internal/fase1/netflow/flows?range=6h&protocol=TCP&app=%20HTTPS%20&limit=1e2&bogus=x")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	// Demo (bawaan harness) -> mock; parser tetap jalan.
	var body struct {
		Data fase1.TopFlowsResult `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Flows) == 0 {
		t.Fatal("demo flows harus mock")
	}
	// Galat berurutan schema: range, routerId, limit. Kunci asing diabaikan.
	rec = h.get(t, "/internal/fase1/netflow/flows?limit=0&routerId=bukan-uuid&range=9d&bogus=1")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	details := decodeFase1Error(t, rec).Error.Details
	if len(details) != 3 || details[0].Field != "range" || details[1].Field != "routerId" || details[2].Field != "limit" {
		t.Fatalf("details netflow salah: %+v", details)
	}
	// range tidak di-trim; UUID versi 9 ditolak; UUID nil diterima.
	if rec := h.get(t, "/internal/fase1/netflow/flows?range=%201h"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("range spasi harus 422: %d", rec.Code)
	}
	if rec := h.get(t, "/internal/fase1/netflow/history?routerId=550e8400-e29b-91d4-a716-446655440000"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("uuid versi 9 harus 422: %d", rec.Code)
	}
	if rec := h.get(t, "/internal/fase1/netflow/history?routerId=00000000-0000-0000-0000-000000000000"); rec.Code != http.StatusOK {
		t.Fatalf("uuid nil harus diterima: %d %s", rec.Code, rec.Body)
	}
	// History tetap memvalidasi app/q/limit walau tidak dipakai.
	if rec := h.get(t, "/internal/fase1/netflow/history?limit=9999"); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("history limit harus divalidasi: %d", rec.Code)
	}
	// Status: query diabaikan.
	if rec := h.get(t, "/internal/fase1/netflow/status?bogus=1"); rec.Code != http.StatusOK {
		t.Fatalf("status netflow: %d %s", rec.Code, rec.Body)
	}
}

func TestFase1TrafficParser(t *testing.T) {
	h := newFase1Harness(t)
	// Alias router_id + t; now koersi eksponen.
	rec := h.get(t, "/internal/fase1/traffic/trend?router_id=550e8400-e29b-41d4-a716-446655440000&t=1e9")
	if rec.Code != http.StatusOK {
		t.Fatalf("alias: %d %s", rec.Code, rec.Body)
	}
	// routerId kosong jatuh ke alias.
	rec = h.get(t, "/internal/fase1/traffic/trend?routerId=&router_id=550e8400-e29b-41d4-a716-446655440000")
	if rec.Code != http.StatusOK {
		t.Fatalf("routerId kosong ke alias: %d %s", rec.Code, rec.Body)
	}
	// Keduanya kosong -> uuid gagal (persis legacy).
	if rec := h.get(t, "/internal/fase1/traffic/trend?routerId=&router_id="); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("keduanya kosong harus 422: %d", rec.Code)
	}
	// range kosong -> 422; duplikat pertama menang.
	if rec := h.get(t, "/internal/fase1/traffic/trend?range="); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("range kosong 422: %d", rec.Code)
	}
	if rec := h.get(t, "/internal/fase1/traffic/trend?range=1h&range=9d"); rec.Code != http.StatusOK {
		t.Fatalf("duplikat pertama menang: %d %s", rec.Code, rec.Body)
	}
	// now 0 / negatif / di atas 9999-12-31 -> 422.
	for _, path := range []string{
		"/internal/fase1/traffic/trend?now=0",
		"/internal/fase1/traffic/trend?now=-5",
		"/internal/fase1/traffic/trend?now=253402300800",
	} {
		rec := h.get(t, path)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s harus 422: %d", path, rec.Code)
		}
		if d := decodeFase1Error(t, rec).Error.Details; len(d) != 1 || d[0].Field != "now" {
			t.Fatalf("%s details salah: %+v", path, d)
		}
	}
}

func TestFase1LatencyMetricsShapes(t *testing.T) {
	h := newFase1Harness(t)
	rec := h.get(t, "/internal/fase1/network/latency?bogus=1")
	if rec.Code != http.StatusOK {
		t.Fatalf("latency %d %s", rec.Code, rec.Body)
	}
	var latency struct {
		OK   bool              `json:"ok"`
		Data fase1.LatencyData `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &latency); err != nil {
		t.Fatal(err)
	}
	if !latency.OK || latency.Data.TotalCount != 4 || latency.Data.AvgLatencyMs != nil {
		t.Fatalf("latency body salah: %+v", latency)
	}
	rec = h.get(t, "/internal/fase1/dashboard/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics %d %s", rec.Code, rec.Body)
	}
	var metrics struct {
		Data fase1.DashboardKpiMetrics `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &metrics); err != nil {
		t.Fatal(err)
	}
	if metrics.Data.TotalCustomers != 2 || metrics.Data.PercentOnline != 50 || metrics.Data.SourceStatus != "nyata" {
		t.Fatalf("metrics body salah: %+v", metrics.Data)
	}
}
