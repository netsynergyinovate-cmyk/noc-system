package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Batch 13 PostgreSQL sungguhan: export 4 dataset DB +
// allowlist 30 dataset v1/data terhadap skema termigrasi,
// omit rahasia, order PK, hasMore. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral: nol SKIP target).
func TestExportReportsPG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	now := time.Now().UTC().Truncate(time.Second)

	var routerID, customerID, runID string
	err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc)
		VALUES ($1, $2, 'admin-uji', 'canary-router-enc')
		RETURNING id::text`,
		"Router Uji B13 "+suffix,
		"192.0.2."+suffix[len(suffix)-3:]+".b13").Scan(&routerID)
	if err != nil {
		t.Fatalf("insert router: %v", err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id, address, latitude,
		 longitude, odp_name, billing_status, isolir_router,
		 optical_power)
		VALUES ($1, $2, $3, 'Alamat uji', -2.5, 101.25,
		 'ODP-B13', 'lunas', true, -20.5)
		RETURNING id::text`,
		"Pelanggan B13 "+suffix, "b13-"+suffix,
		routerID).Scan(&customerID)
	if err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO alerts
		(router_id, customer_id, type, severity, started_at,
		 created_at, location_name)
		VALUES ($1, $2, 'offline', 'critical', $3, $3, 'Lokasi B13')`,
		routerID, customerID, now); err != nil {
		t.Fatalf("insert alert: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO network_logs
		(router_id, customer_id, type, severity, started_at,
		 detail)
		VALUES ($1, $2, 'offline', 'critical', $3,
		 '{"sebab":"uji-b13"}'::jsonb)`,
		routerID, customerID, now); err != nil {
		t.Fatalf("insert network log: %v", err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO billing_sync_runs
		(started_at, finished_at, status, invoices_total,
		 matched_exact, matched_normalized, unmatched_unknown,
		 unmatched_duplicate, unmatched_ambiguous,
		 customers_without_invoice, statuses_changed)
		VALUES ($1, $1, 'success', 2, 1, 0, 1, 0, 0, 0, 0)
		RETURNING id::text`, now).Scan(&runID)
	if err != nil {
		t.Fatalf("insert billing run: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_status
		(customer_id, status, invoice_ref, match_kind,
		 billing_name, run_id)
		VALUES ($1, 'isolir', 'INV-B13', 'exact', $2, $3)`,
		customerID, "b13-"+suffix, runID); err != nil {
		t.Fatalf("insert billing status: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_mismatches
		(run_id, invoice_name, invoice_ref, invoice_status,
		 reason, customer_ids)
		VALUES ($1, 'asing-b13', NULL, 'isolir', 'unknown',
		 '{}'::uuid[])`, runID); err != nil {
		t.Fatalf("insert mismatch: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cpe_tasks
		(customer_id, action, payload)
		VALUES ($1, 'change_password', '{"password":"canary-cpe"}'::jsonb)`,
		customerID); err != nil {
		t.Fatalf("insert cpe task: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO runsnet_customers
		(cust_id, name, status, phone)
		VALUES ($1, 'RunsNet B13', 'Active', 'canary-phone-b13')`,
		"b13-"+suffix); err != nil {
		t.Fatalf("insert runsnet customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO traffic_samples
		(router_id, sampled_at, rx_mbps, tx_mbps)
		VALUES ($1, $2, 12.5, 3.25), ($1, $3, 1.5, 0.5)`,
		routerID, now, now.Add(-time.Minute)); err != nil {
		t.Fatalf("insert traffic: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO audit_log
		(action, target, detail, created_at)
		VALUES ('uji-b13', 'target', '{"summary":"Uji B13"}'::jsonb, $1)`,
		now); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx,
			`DELETE FROM audit_log WHERE action = 'uji-b13'`)
		_, _ = pool.Exec(ctx,
			`DELETE FROM runsnet_customers WHERE cust_id = $1`,
			"b13-"+suffix)
		_, _ = pool.Exec(ctx,
			`DELETE FROM billing_sync_runs WHERE id = $1`, runID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM alerts WHERE customer_id = $1`, customerID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM network_logs WHERE customer_id = $1`,
			customerID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM traffic_samples WHERE router_id = $1`,
			routerID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM customers WHERE id = $1`, customerID)
		_, _ = pool.Exec(ctx,
			`DELETE FROM routers WHERE id = $1`, routerID)
	})

	s := NewExportReportsStore(pool)
	since := now.Add(-time.Hour)
	alerts, alertCells, err := s.ExportAlerts(ctx, since)
	if err != nil || len(alerts) == 0 || len(alertCells) == 0 {
		t.Fatalf("ExportAlerts = %d %v", len(alerts), err)
	}
	anomalies, anomalyCells, err := s.ExportAnomalies(ctx, since)
	if err != nil || len(anomalies) == 0 {
		t.Fatalf("ExportAnomalies = %d %v", len(anomalies), err)
	}
	foundDetail := false
	for _, row := range anomalyCells {
		if raw, _ := json.Marshal(row); strings.Contains(
			string(raw), "uji-b13") {
			foundDetail = true
		}
	}
	if !foundDetail {
		t.Errorf("detail anomali csv tidak memuat uji-b13")
	}
	customers, customerCells, err := s.ExportCustomers(ctx)
	if err != nil {
		t.Fatalf("ExportCustomers: %v", err)
	}
	foundCustomer := false
	for i, c := range customers {
		if name, _ := c.Get("name"); name ==
			"Pelanggan B13 "+suffix {
			foundCustomer = true
			// isolir_router true mengalahkan billing lunas.
			if st, _ := c.Get("billingStatus"); st != "isolir" {
				t.Errorf("billingStatus efektif = %v", st)
			}
			if lat, _ := c.Get("latitude"); lat != -2.5 {
				t.Errorf("latitude numeric = %v (%T)", lat, lat)
			}
			if customerCells[i][9] != "isolir" {
				t.Errorf("csv billing = %v", customerCells[i][9])
			}
		}
	}
	if !foundCustomer {
		t.Errorf("pelanggan fixture tidak ada di export")
	}
	overview, billingCells, rowCount, err :=
		s.ExportBillingOverview(ctx, float64(now.Unix()))
	if err != nil || rowCount == 0 || len(billingCells) == 0 {
		t.Fatalf("ExportBillingOverview = %d %v", rowCount, err)
	}
	raw, _ := json.Marshal(overview)
	if !strings.Contains(string(raw), "INV-B13") ||
		!strings.Contains(string(raw), "asing-b13") ||
		!strings.Contains(string(raw), `"invoiceRef":""`) {
		t.Errorf("overview billing = %s", raw)
	}

	// Semua 30 dataset terbaca dari skema termigrasi.
	names := ExternalDatasetNames()
	if len(names) != 30 {
		t.Fatalf("dataset = %d, want 30", len(names))
	}
	for _, name := range names {
		rows, _, err := s.ReadExternalDataset(ctx, name, 5, 0)
		if err != nil {
			t.Errorf("dataset %s: %v", name, err)
			continue
		}
		raw, _ := json.Marshal(rows)
		for _, canary := range []string{
			"canary-router-enc", "canary-cpe", "canary-phone-b13",
			`"passwordEnc"`, `"payload"`,
		} {
			if strings.Contains(string(raw), canary) {
				t.Errorf("dataset %s membocorkan %s", name, canary)
			}
		}
	}
	// runsnet-customers: kolom phone hilang sama sekali.
	rows, hasMore, err := s.ReadExternalDataset(
		ctx, "runsnet-customers", 1000, 0)
	if err != nil {
		t.Fatalf("runsnet-customers: %v", err)
	}
	_ = hasMore
	for _, row := range rows {
		if _, ok := row.Get("phone"); ok {
			t.Errorf("runsnet-customers memuat phone")
		}
	}
	// Order PK + hasMore: customers limit 1.
	page, hasMore, err := s.ReadExternalDataset(ctx, "customers", 1, 0)
	if err != nil || len(page) != 1 {
		t.Fatalf("customers page = %d %v", len(page), err)
	}
	total, _, err := s.ReadExternalDataset(ctx, "customers", 1000, 0)
	if err != nil {
		t.Fatalf("customers total: %v", err)
	}
	if hasMore != (len(total) > 1) {
		t.Errorf("hasMore = %v total %d", hasMore, len(total))
	}
	// Traffic komposit router_id, sampled_at naik.
	traffic, _, err := s.ReadExternalDataset(ctx, "traffic-samples", 1000, 0)
	if err != nil {
		t.Fatalf("traffic: %v", err)
	}
	var stamps []string
	for _, row := range traffic {
		if rid, _ := row.Get("routerId"); rid == routerID {
			at, _ := row.Get("sampledAt")
			stamps = append(stamps, fmt.Sprint(at))
		}
	}
	if len(stamps) != 2 || stamps[0] > stamps[1] {
		t.Errorf("order traffic fixture = %v", stamps)
	}
	// Dataset asing error (handler memetakan 404 lebih dulu).
	if _, _, err := s.ReadExternalDataset(
		ctx, "tidak-ada", 1, 0); err == nil {
		t.Errorf("dataset asing tidak error")
	}
}
