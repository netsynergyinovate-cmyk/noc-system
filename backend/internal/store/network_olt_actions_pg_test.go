package store

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 17 PostgreSQL sungguhan: plan sync-names join,
// sinkron description, transaksi apply+audit, stale inputs,
// hapus unbind, probe row dekripsi server-side, record test
// + lastSeen, canary secret absen audit/record. Dilewati
// tanpa TEST_DATABASE_URL (gerbang PG efemeral port 55453:
// nol SKIP target).

func TestBatch17OltActionsPG(t *testing.T) {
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
	secret := "b17-secret-sintetis-" + suffix
	enc := b16Encrypt(t, "canary-sandi-olt-b17", secret)
	st := NewOltActionsStore(pool, secret)

	actorID := "user-b17-" + suffix
	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, name, email)
		VALUES ($1,'Admin B17',$2)`, actorID,
		"b17-"+suffix+"@example.test"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var routerID, oltID, customerID, onuID, staleID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status)
		VALUES ($1,$2,'admin-b17',$3,'aktif') RETURNING id::text`,
		"Router B17 "+suffix, "192.0.2.27-"+suffix, enc).Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olts
		(name, host, brand, driver, username, password_enc, status)
		VALUES ($1,$2,'HSGQ','hsgq','admin-b17',$3,'aktif')
		RETURNING id::text`,
		"OLT B17 "+suffix, "192.0.2.28-"+suffix, enc).Scan(&oltID); err != nil {
		t.Fatalf("insert olt: %v", err)
	}
	pppoe := "1706000" + suffix[len(suffix)-6:] + "@runsnet.id"
	custID := strings.Split(pppoe, "@")[0]
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id) VALUES ($1,$2,$3::uuid)
		RETURNING id::text`, "Sintetis B17", pppoe, routerID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO runsnet_customers
		(cust_id, name, status, connectivity) VALUES ($1,$2,'Aktif',NULL)`,
		custID, "Sintetis B17"); err != nil {
		t.Fatalf("insert billing: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olt_onus
		(olt_id, pon_index, onu_index, customer_id, description,
		 serial_number, status)
		VALUES ($1::uuid,1,2,$2::uuid,'1101-LAMA','AA:BB:CC:DD:EE:17','online')
		RETURNING id::text`, oltID, customerID).Scan(&onuID); err != nil {
		t.Fatalf("insert onu: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO olt_onus
		(olt_id, pon_index, onu_index, description, serial_number,
		 status, offline_since)
		VALUES ($1::uuid,1,3,'1101-LAMA','AA:BB:CC:DD:EE:18','offline',
		 now() - interval '40 days')
		RETURNING id::text`, oltID).Scan(&staleID); err != nil {
		t.Fatalf("insert stale onu: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE target LIKE $1`,
			"%"+oltID+"%")
		_, _ = pool.Exec(ctx, `DELETE FROM device_test_results WHERE host=$1`,
			"192.0.2.28-"+suffix)
		_, _ = pool.Exec(ctx, `DELETE FROM olt_onus WHERE olt_id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM runsnet_customers WHERE cust_id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1::uuid`, customerID)
		_, _ = pool.Exec(ctx, `DELETE FROM olts WHERE id=$1::uuid`, oltID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, actorID)
	})

	if ok, err := st.OltExists(ctx, oltID); err != nil || !ok {
		t.Fatalf("OltExists = %v %v", ok, err)
	}
	rows, billing, err := st.NamePlanData(ctx, oltID)
	if err != nil || len(rows) != 1 || rows[0].OnuID != onuID ||
		len(billing) != 1 || billing[0].CustID != custID ||
		billing[0].Connectivity != nil {
		t.Fatalf("NamePlanData = %+v %+v %v", rows, billing, err)
	}
	// Sinkron description + transaksi apply+audit atomik.
	if err := st.SyncDescriptionDB(ctx, oltID, 1, 2, "1101-BARU"); err != nil {
		t.Fatal(err)
	}
	// S1 canary: from mirip-secret wajib [REDACTED] di audit.
	from := "canarysecretlikeAAAAAAAAAAAAAAAAAAAAAAAA"
	if err := st.ApplyNameSync(ctx, actorID, oltID, true,
		[]NameSyncItem{{OnuID: onuID, Pon: 1, Onu: 2, From: &from,
			To: "1101-Sintetis B17", OK: true}}); err != nil {
		t.Fatal(err)
	}
	var desc string
	var audits int
	if err := pool.QueryRow(ctx, `SELECT description FROM olt_onus
		WHERE id=$1::uuid`, onuID).Scan(&desc); err != nil || desc != "1101-Sintetis B17" {
		t.Fatalf("description sesudah apply = %q %v", desc, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
		WHERE action='onu-name-synced' AND target=$1`,
		"/api/olts/"+oltID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit sync = %d %v", audits, err)
	}
	var syncDetail string
	if err := pool.QueryRow(ctx, `SELECT detail::text FROM audit_log
		WHERE action='onu-name-synced' AND target=$1`,
		"/api/olts/"+oltID).Scan(&syncDetail); err != nil ||
		strings.Contains(syncDetail, "canarysecretlike") ||
		strings.Contains(syncDetail, onuID) ||
		!strings.Contains(syncDetail, "[REDACTED]") {
		t.Fatalf("audit sync belum tersanitasi: %s %v", syncDetail, err)
	}
	// Rollback: audit FK user tak dikenal -> error sesudah
	// update, transaksi batal, audit tak nambah.
	if err := st.ApplyNameSync(ctx, "user-hilang-"+suffix, oltID, true,
		[]NameSyncItem{{OnuID: onuID, Pon: 1, Onu: 2,
			To: "1101-ROLLBACK", OK: true}}); err == nil {
		t.Fatalf("apply onu hilang harus error")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
		WHERE action='onu-name-synced' AND target=$1`,
		"/api/olts/"+oltID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit sesudah rollback = %d %v", audits, err)
	}
	if err := pool.QueryRow(ctx, `SELECT description FROM olt_onus
		WHERE id=$1::uuid`, onuID).Scan(&desc); err != nil ||
		desc != "1101-Sintetis B17" {
		t.Fatalf("description sesudah rollback = %q %v", desc, err)
	}
	// Stale inputs + hapus unbind.
	inputs, err := st.StaleInputs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, in := range inputs {
		if in.ID == staleID && in.OfflineSince != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("stale input %s tidak ditemukan", staleID)
	}
	if err := st.DeleteOnu(ctx, staleID); err != nil {
		t.Fatal(err)
	}
	// Probe row: dekripsi server-side, canary hanya di memori.
	probe, err := st.OltProbeByID(ctx, oltID, true)
	if err != nil || probe == nil || probe.Password != "canary-sandi-olt-b17" {
		t.Fatalf("probe row = %+v %v", probe, err)
	}
	// Record test + lastSeen + audit service tanpa canary.
	latency := 5
	if err := st.SaveDeviceTest(ctx, DeviceTestRecord{
		DeviceID: &oltID, Host: "192.0.2.28-" + suffix, Port: 23,
		Username: "admin-b17", EndpointTested: "TELNET 192.0.2.28-" + suffix,
		Mode: "real", Status: "connected", Code: "OK",
		Message: "Login ke OLT berhasil.", LatencyMs: &latency, OK: true,
		Details: []byte(`{}`), TestedBy: "Admin B17",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchOltLastSeen(ctx, oltID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAuditService(ctx, actorID,
		"olt-connection-tested", "/api/olts/"+oltID,
		map[string]any{"oltId": oltID, "ok": true}); err != nil {
		t.Fatal(err)
	}
	// S1 canary unbind: description mirip-secret teredaksi,
	// target slash utuh, MAC/PPPoE paritas Q4 tetap tercatat.
	if err := st.RecordAuditService(ctx, actorID, "cpe-changed",
		"olt/"+oltID+"/onu/1/3/unbind",
		map[string]any{
			"mac":           "AA:BB:CC:DD:EE:18",
			"description":   "canarysecretlikeAAAAAAAAAAAAAAAAAAAAAAAA",
			"customerPppoe": pppoe,
			"outcome":       "removed",
		}); err != nil {
		t.Fatal(err)
	}
	var unbindDetail string
	if err := pool.QueryRow(ctx, `SELECT detail::text FROM audit_log
		WHERE action='cpe-changed' AND target=$1`,
		"olt/"+oltID+"/onu/1/3/unbind").Scan(&unbindDetail); err != nil ||
		strings.Contains(unbindDetail, "canarysecretlike") ||
		!strings.Contains(unbindDetail, "[REDACTED]") ||
		!strings.Contains(unbindDetail, "AA:BB:CC:DD:EE:18") ||
		!strings.Contains(unbindDetail, pppoe) {
		t.Fatalf("audit unbind belum tersanitasi: %s %v", unbindDetail, err)
	}
	var testedDetail string
	if err := pool.QueryRow(ctx, `SELECT detail::text FROM audit_log
		WHERE action='olt-connection-tested' AND target=$1`,
		"/api/olts/"+oltID).Scan(&testedDetail); err != nil ||
		strings.Contains(testedDetail, oltID) ||
		!strings.Contains(testedDetail, "[REDACTED]") {
		t.Fatalf("audit tested belum tersanitasi: %s %v", testedDetail, err)
	}
	var leaked int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM audit_log WHERE detail::text LIKE '%canary%')
		+ (SELECT count(*) FROM device_test_results
		   WHERE details::text LIKE '%canary%' OR message LIKE '%canary%')`).
		Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("canary bocor audit/record = %d %v", leaked, err)
	}
}
