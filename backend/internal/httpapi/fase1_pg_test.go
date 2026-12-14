package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noc-isp/backend/internal/auth"
	"noc-isp/backend/internal/fase1"
)

// Integrasi PostgreSQL Fase 1: SQL §3 rencana benar-benar jalan di skema
// proyek. Dilewati bila TEST_DATABASE_URL kosong (dijalankan npm test
// dengan database sekali pakai); laporan menyebutnya dilewati, bukan lulus.
func TestFase1PostgresEndToEnd(t *testing.T) {
	pool := pgTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Second)

	routerID := insertRouter(t, pool, "Uji fase1 "+suffix)
	if _, err := pool.Exec(ctx,
		`UPDATE routers SET status = 'aktif', last_seen_at = $2 WHERE id = $1::uuid`,
		routerID, now); err != nil {
		t.Fatal(err)
	}

	var oltID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO olts (name, host, brand, driver, username, password_enc, status, last_seen_at)
		VALUES ($1, $2, 'hsgq', 'hsgq', 'api', 'enc', 'aktif', $3)
		RETURNING id::text`,
		"OLT fase1 "+suffix, "10.252.0.1-"+suffix, now).Scan(&oltID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM olts WHERE id = $1::uuid`, oltID) })

	userID := "fase1-user-" + suffix
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email) VALUES ($1, 'Penguji Fase1', $2)`,
		userID, "fase1-"+suffix+"@example.id"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID) })

	action := "fase1.uji." + suffix
	if _, err := pool.Exec(ctx, `
		INSERT INTO audit_log (user_id, action, target, detail, created_at)
		VALUES ($1, $2, 'target-uji', '{"summary":"Uji fase1","changes":[]}'::jsonb, $3)`,
		userID, action, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE action = $1`, action) })

	var customerID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO customers (name, pppoe_username, router_id, billing_status, optical_power, is_online)
		VALUES ('Pelanggan Fase1', $1, $2::uuid, 'isolir', -30, true)
		RETURNING id::text`,
		"fase1-"+suffix, routerID).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id = $1::uuid`, customerID) })

	var alertID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO alerts (router_id, customer_id, type, severity, status)
		VALUES ($1::uuid, $2::uuid, 'optical', 'critical', 'active')
		RETURNING id::text`, routerID, customerID).Scan(&alertID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM alerts WHERE id = $1::uuid`, alertID) })

	if _, err := pool.Exec(ctx, `
		INSERT INTO netflow_samples
			(router_id, src_ip, dst_ip, src_port, dst_port, protocol, bytes, packets, captured_at)
		VALUES ($1::uuid, '10.9.9.9', '8.8.8.8', 1234, 443, 'TCP', 100000, 100, $2)`,
		routerID, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM netflow_samples WHERE router_id = $1::uuid`, routerID)
	})

	// Sampel traffic: 3 titik dalam bucket 24h (step 300) terakhir.
	bucketStart := now.Unix() - now.Unix()%300
	for i, rx := range []float64{100, 110, 120} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO traffic_samples (router_id, sampled_at, rx_mbps, tx_mbps)
			VALUES ($1::uuid, $2, $3, 50)
			ON CONFLICT (router_id, sampled_at) DO UPDATE SET rx_mbps = EXCLUDED.rx_mbps`,
			routerID, time.Unix(bucketStart+int64(i), 0).UTC(), rx); err != nil {
			t.Fatal(err)
		}
	}
	// Cleanup traffic_samples ikut terhapus bersama router (cascade).

	tokens, err := auth.NewTokens(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	svc := fase1.NewService(pool, nil, "live", nil)
	handler := NewHandler(Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Verifier: tokens,
		Fase1:    svc,
	})
	token, err := tokens.IssueWithPerms(userID, []string{"fase1:proxy"}, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Dashboard-Mode", "live")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status %d body %s", path, rec.Code, rec.Body)
		}
		return rec
	}

	// Setup: router + OLT uji terhubung (database bersama, jadi >=).
	var setup struct {
		Data fase1.SetupData `json:"data"`
	}
	if err := json.Unmarshal(get("/internal/fase1/setup/status").Body.Bytes(), &setup); err != nil {
		t.Fatal(err)
	}
	if setup.Data.Connected.Routers < 1 || setup.Data.Connected.Olts < 1 || !setup.Data.HasDevices {
		t.Fatalf("setup PG salah: %+v", setup.Data)
	}

	// Audit: filter action unik menemukan baris uji.
	var audit struct {
		Entries []fase1.AuditEntry `json:"entries"`
		Total   int                `json:"total"`
	}
	if err := json.Unmarshal(get("/internal/fase1/audit?action="+action).Body.Bytes(), &audit); err != nil {
		t.Fatal(err)
	}
	if audit.Total != 1 || audit.Entries[0].Actor.Name != "Penguji Fase1" || audit.Entries[0].Summary != "Uji fase1" {
		t.Fatalf("audit PG salah: %+v", audit)
	}
	// Audit export CSV memuat baris uji.
	csvBody := get("/internal/fase1/audit/export?action=" + action).Body.String()
	if !strings.Contains(csvBody, action) || !strings.Contains(csvBody, "Penguji Fase1 <fase1-"+suffix+"@example.id>") {
		t.Fatalf("csv PG salah: %q", csvBody)
	}

	// Netflow flows/history/status untuk router uji.
	var flows struct {
		Data fase1.TopFlowsResult `json:"data"`
	}
	if err := json.Unmarshal(get("/internal/fase1/netflow/flows?range=1h&routerId="+routerID).Body.Bytes(), &flows); err != nil {
		t.Fatal(err)
	}
	if len(flows.Data.Flows) != 1 || flows.Data.Flows[0].App != "HTTPS" || flows.Data.TotalBytes != 100000 {
		t.Fatalf("netflow flows PG salah: %+v", flows.Data)
	}
	var history struct {
		Data fase1.FlowHistory `json:"data"`
	}
	if err := json.Unmarshal(get("/internal/fase1/netflow/history?range=1h&routerId="+routerID).Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	foundTop := false
	for _, p := range history.Data.Points {
		if p.TopApp == "HTTPS" && p.BytesPerSec > 0 {
			foundTop = true
		}
	}
	if !foundTop {
		t.Fatalf("netflow history PG salah: %+v", history.Data.Points)
	}
	var status struct {
		Data fase1.NetflowStatusData `json:"data"`
	}
	if err := json.Unmarshal(get("/internal/fase1/netflow/status").Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Data.TotalSamples < 1 || status.Data.LastCapturedAt == nil {
		t.Fatalf("netflow status PG salah: %+v", status.Data)
	}

	// Metrics: agregat jalan (nilai bersama database lain, cukup bentuk +
	// pelanggan uji ikut terhitung di total).
	var metrics struct {
		Data fase1.DashboardKpiMetrics `json:"data"`
	}
	if err := json.Unmarshal(get("/internal/fase1/dashboard/metrics").Body.Bytes(), &metrics); err != nil {
		t.Fatal(err)
	}
	if metrics.Data.TotalCustomers < 1 || metrics.Data.SourceStatus != "nyata" || metrics.Data.GeneratedAt == "" {
		t.Fatalf("metrics PG salah: %+v", metrics.Data)
	}

	// Traffic histori router uji: bucket terakhir rata-rata rx 110.
	nowParam := bucketStart + 300
	var traffic struct {
		Data fase1.TrafficData `json:"data"`
	}
	path := fmt.Sprintf("/internal/fase1/traffic/trend?range=24h&routerId=%s&now=%d", routerID, nowParam)
	if err := json.Unmarshal(get(path).Body.Bytes(), &traffic); err != nil {
		t.Fatal(err)
	}
	if traffic.Data.SourceStatus != "nyata" || len(traffic.Data.Series) == 0 {
		t.Fatalf("traffic PG salah: %+v", traffic.Data)
	}
	last := traffic.Data.Series[len(traffic.Data.Series)-1]
	if last.Timestamp != bucketStart || last.DownloadMbps != 110 || last.UploadMbps != 50 {
		t.Fatalf("traffic titik terakhir salah: %+v", last)
	}
}
