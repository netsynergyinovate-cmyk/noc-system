package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 18 PostgreSQL sungguhan: router ping/test row +
// dekripsi server-side, touch lastSeen, customer + task
// reboot/audit transaksi, finish task, record mikrotik,
// audit service, id non-UUID error cast, canary absen
// audit. Dilewati tanpa TEST_DATABASE_URL (gerbang PG
// efemeral port 55454: nol SKIP target).

func TestBatch18RouterCpeActionsPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	t.Cleanup(pool.Close)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	secret := "secret-sintetis-b18-" + suffix
	enc := b16Encrypt(t, "canary-sandi-router-b18", secret)
	st := NewRouterCpeActionsStore(pool, secret)

	actorID := "user-b18-" + suffix
	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, name, email)
		VALUES ($1,'Admin B18',$2)`, actorID,
		"b18-"+suffix+"@example.test"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var routerID, customerID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status, protocol)
		VALUES ($1,$2,'admin-b18',$3,'aktif','rest') RETURNING id::text`,
		"Router B18 "+suffix, "192.0.2.18", enc).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	pppoe := "1706000" + suffix[len(suffix)-6:] + "@runsnet.id"
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id) VALUES ($1,$2,$3::uuid)
		RETURNING id::text`, "Sintetis B18", pppoe, routerID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM cpe_tasks WHERE customer_id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM device_test_results WHERE host='192.0.2.18'`)
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id=$1`, actorID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, actorID)
	})

	// Ping row: host/status, dekripsi gerbang lolos.
	ping, err := st.RouterPingByID(ctx, routerID)
	if err != nil || ping == nil || ping.Host != "192.0.2.18" ||
		ping.Status != "aktif" || ping.DecryptErrMsg != "" {
		t.Fatalf("RouterPingByID = %+v err=%v", ping, err)
	}
	// Test row: password terdekripsi server-side.
	test, err := st.RouterTestByID(ctx, routerID)
	if err != nil || test == nil || test.Password != "canary-sandi-router-b18" ||
		test.DecryptErr {
		t.Fatalf("RouterTestByID = %+v err=%v", test, err)
	}
	// Router tidak ada = nil, bukan error.
	missing := "550e8400-e29b-41d4-a716-446655440399"
	if row, err := st.RouterPingByID(ctx, missing); row != nil || err != nil {
		t.Errorf("ping missing = %+v err=%v", row, err)
	}
	if row, err := st.RouterTestByID(ctx, missing); row != nil || err != nil {
		t.Errorf("test missing = %+v err=%v", row, err)
	}
	// Secret salah: ping pesan galat, test DecryptErr.
	bad := NewRouterCpeActionsStore(pool, "secret-salah-"+suffix)
	if row, _ := bad.RouterPingByID(ctx, routerID); row == nil || row.DecryptErrMsg == "" {
		t.Errorf("ping dekripsi gagal = %+v", row)
	}
	if row, _ := bad.RouterTestByID(ctx, routerID); row == nil || !row.DecryptErr {
		t.Errorf("test dekripsi gagal = %+v", row)
	}
	// Touch lastSeen.
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.TouchRouterLastSeen(ctx, routerID, now); err != nil {
		t.Fatalf("TouchRouterLastSeen: %v", err)
	}
	var seen *time.Time
	if err := pool.QueryRow(ctx, `SELECT last_seen_at FROM routers
		WHERE id=$1::uuid`, routerID).Scan(&seen); err != nil || seen == nil {
		t.Fatalf("last_seen_at = %v err=%v", seen, err)
	}
	// Customer + id non-UUID error cast (paritas 500).
	customer, err := st.CpeCustomerByID(ctx, customerID)
	if err != nil || customer == nil || customer.PppoeUsername != pppoe {
		t.Fatalf("CpeCustomerByID = %+v err=%v", customer, err)
	}
	if _, err := st.CpeCustomerByID(ctx, "bukan-uuid"); err == nil {
		t.Errorf("id non-UUID wajib error cast")
	}
	if row, err := st.CpeCustomerByID(ctx, missing); row != nil || err != nil {
		t.Errorf("customer missing = %+v err=%v", row, err)
	}
	// Task reboot + audit satu transaksi.
	task, err := st.CreateCpeRebootTask(ctx, actorID, *customer)
	if err != nil || task == nil || task.Status != "pending" ||
		task.Action != "reboot_device" {
		t.Fatalf("CreateCpeRebootTask = %+v err=%v", task, err)
	}
	var payload, auditAction, auditTarget, auditDetail string
	if err := pool.QueryRow(ctx, `SELECT payload::text FROM cpe_tasks
		WHERE id=$1::uuid`, task.ID).Scan(&payload); err != nil {
		t.Fatalf("payload task: %v", err)
	}
	if !strings.Contains(payload, "Sintetis B18") ||
		!strings.Contains(payload, pppoe) {
		t.Errorf("payload awal = %s", payload)
	}
	if err := pool.QueryRow(ctx, `SELECT action, target, detail::text
		FROM audit_log WHERE user_id=$1 AND action='cpe_diagnostic_reboot_device'`,
		actorID).Scan(&auditAction, &auditTarget, &auditDetail); err != nil {
		t.Fatalf("audit task: %v", err)
	}
	if auditTarget != customerID || !strings.Contains(auditDetail, "reboot_device") {
		t.Errorf("audit = %s %s %s", auditAction, auditTarget, auditDetail)
	}
	if strings.Contains(auditDetail, "canary-sandi") {
		t.Errorf("canary bocor audit: %s", auditDetail)
	}
	// Finish task.
	final := json.RawMessage(`{"parameters":{},"resultSummary":"selesai sintetis"}`)
	if err := st.FinishCpeTask(ctx, task.ID, "success", final, now); err != nil {
		t.Fatalf("FinishCpeTask: %v", err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM cpe_tasks
		WHERE id=$1::uuid`, task.ID).Scan(&status); err != nil || status != "success" {
		t.Errorf("status task = %s err=%v", status, err)
	}
	// Record mikrotik + audit service router test.
	port := 80
	if err := st.SaveDeviceTest(ctx, DeviceTestRecord{
		Type: "mikrotik", DeviceID: &routerID, Host: "192.0.2.18",
		Port: port, Username: "admin-b18",
		EndpointTested: "http://192.0.2.18:80", Mode: "real",
		Status: "connected", Code: "OK", Message: "sukses sintetis",
		Details: json.RawMessage(`{"resource":{"board-name":"RB-sintetis"}}`),
		TestedBy: actorID, TestedAt: now,
	}); err != nil {
		t.Fatalf("SaveDeviceTest mikrotik: %v", err)
	}
	var deviceType string
	if err := pool.QueryRow(ctx, `SELECT device_type FROM device_test_results
		WHERE device_id=$1::uuid ORDER BY tested_at DESC LIMIT 1`,
		routerID).Scan(&deviceType); err != nil || deviceType != "mikrotik" {
		t.Errorf("device_type = %s err=%v", deviceType, err)
	}
	if err := st.RecordAuditService(ctx, actorID,
		"router-connection-tested", "/api/routers/"+routerID,
		map[string]any{"code": "OK", "host": "192.0.2.18"}); err != nil {
		t.Fatalf("RecordAuditService: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
		WHERE user_id=$1`, actorID).Scan(&count); err != nil || count != 2 {
		t.Errorf("audit count = %d err=%v, want 2", count, err)
	}
}
