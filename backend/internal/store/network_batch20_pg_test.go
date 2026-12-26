package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/collector"
)

// Batch 20 PostgreSQL sungguhan: CRUD OLT ciphertext jalur
// A, match/onu-change/map transaksi+audit target UUID utuh,
// task CPE wifi/diagnostik payload dibersihkan, ont settings
// kosong vs NULL, DELETE cascade. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral: nol SKIP target).

func TestBatch20WritePG(t *testing.T) {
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
	secret := "kunci-a-sintetis-32-karakter-123"
	st := NewBatch20Store(pool, secret)
	actorID := "user-b20-" + suffix
	if _, err := pool.Exec(ctx, `INSERT INTO "user" (id, name, email)
		VALUES ($1,'Admin B20',$2)`, actorID,
		"b20-"+suffix+"@example.test"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	var routerID, customerID, customer2ID string
	if err := pool.QueryRow(ctx, `INSERT INTO routers
		(name, host, username, password_enc, status, protocol)
		VALUES ($1,$2,'admin-b20','x','aktif','rest') RETURNING id::text`,
		"Router B20 "+suffix, "192.0.2.20").Scan(&routerID); err != nil {
		t.Fatalf("insert router: %v", err)
	}
	for i, dst := range []*string{&customerID, &customer2ID} {
		pppoe := fmt.Sprintf("1706%s%d@runsnet.id", suffix[len(suffix)-5:], i)
		if err := pool.QueryRow(ctx, `INSERT INTO customers
			(name, pppoe_username, router_id) VALUES ($1,$2,$3::uuid)
			RETURNING id::text`, pppoe, pppoe, routerID).Scan(dst); err != nil {
			t.Fatalf("insert customer: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM cpe_tasks WHERE customer_id IN ($1::uuid,$2::uuid)`, customerID, customer2ID)
		_, _ = pool.Exec(ctx, `DELETE FROM audit_log WHERE user_id=$1`, actorID)
		_, _ = pool.Exec(ctx, `DELETE FROM ont_web_settings WHERE id='default'`)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id IN ($1::uuid,$2::uuid)`, customerID, customer2ID)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE id=$1::uuid`, routerID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id=$1`, actorID)
	})

	// CRUD OLT: ciphertext Go terbaca dekripsi jalur A.
	enc, err := collector.EncryptCredential("canary-sandi-olt-b20", secret)
	if err != nil {
		t.Fatal(err)
	}
	olt, err := st.CreateOlt20(ctx, "OLT B20", "192.0.2.21", "HSGQ",
		"hsgq", "admin", enc)
	if err != nil || olt == nil || olt.Status != "aktif" {
		t.Fatalf("CreateOlt20 = %+v err=%v", olt, err)
	}
	creds, err := st.OltCreds20(ctx, olt.ID)
	if err != nil || creds == nil {
		t.Fatalf("OltCreds20 = %+v err=%v", creds, err)
	}
	plain, err := collector.DecryptCredential(creds.PasswordEnc, secret)
	if err != nil || plain != "canary-sandi-olt-b20" {
		t.Errorf("roundtrip ciphertext PG = %q err=%v", plain, err)
	}
	// Host duplikat = error DB mentah (handler 500).
	if _, err := st.CreateOlt20(ctx, "Duplikat", "192.0.2.21", "HSGQ",
		"hsgq", "admin", enc); err == nil {
		t.Errorf("host duplikat wajib error")
	}
	updated, err := st.UpdateOlt20(ctx, olt.ID,
		map[string]string{"name": "OLT B20 Ubah"}, nil)
	if err != nil || updated == nil || updated.Name != "OLT B20 Ubah" {
		t.Fatalf("UpdateOlt20 = %+v err=%v", updated, err)
	}

	// ONU + map transaksi/audit/opticalPower.
	var onuID, onu2ID string
	for i, dst := range []*string{&onuID, &onu2ID} {
		if err := pool.QueryRow(ctx, `INSERT INTO olt_onus
			(olt_id, pon_index, onu_index, rx_power, status, description)
			VALUES ($1::uuid,1,$2,-25.50,'online',$3) RETURNING id::text`,
			olt.ID, i+1, "1101-B20").Scan(dst); err != nil {
			t.Fatalf("insert onu: %v", err)
		}
	}
	if err := st.MapOnu20(ctx, actorID, onuID, &customerID, time.Now()); err != nil {
		t.Fatalf("MapOnu20: %v", err)
	}
	var optical *float64
	var auditTarget string
	if err := pool.QueryRow(ctx, `SELECT optical_power::float8 FROM customers
		WHERE id=$1::uuid`, customerID).Scan(&optical); err != nil ||
		optical == nil || *optical != -25.5 {
		t.Errorf("opticalPower map = %v err=%v", optical, err)
	}
	if err := pool.QueryRow(ctx, `SELECT target FROM audit_log
		WHERE user_id=$1 AND action='onu-mapped'`, actorID).Scan(&auditTarget); err != nil ||
		auditTarget != "/api/onus/"+onuID {
		t.Errorf("audit map target = %q err=%v", auditTarget, err)
	}
	// Sudah terpetakan ke ONU lain = konflik rollback.
	if err := st.MapOnu20(ctx, actorID, onu2ID, &customerID, time.Now()); !errors.Is(err, ErrAlreadyMapped20) {
		t.Errorf("map konflik = %v, want ErrAlreadyMapped20", err)
	}
	if err := st.MapOnu20(ctx, actorID, onuID, nil, time.Now()); err != nil {
		t.Fatalf("unmap: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT optical_power::float8 FROM customers
		WHERE id=$1::uuid`, customerID).Scan(&optical); err != nil || optical != nil {
		t.Errorf("opticalPower lepas = %v, want NULL", optical)
	}

	// Match apply + audit selalu, nama terisi.
	rx := -24.0
	names, err := st.ApplyMatch20(ctx, actorID, olt.ID,
		[]MatchClaim{{OnuID: onuID, CustomerID: customerID, RxPower: &rx,
			DisplayName: "Nama Label B20"}},
		1, 0, 0, []any{}, time.Now())
	if err != nil || names != 1 {
		t.Fatalf("ApplyMatch20 names=%d err=%v", names, err)
	}
	// Onu-change lepas lama + set baru.
	if err := st.ApplyOnuChange20(ctx, actorID, olt.ID, onu2ID, customerID,
		&onuID, map[string]any{"kind": "ont_diganti"}); err != nil {
		t.Fatalf("ApplyOnuChange20: %v", err)
	}
	var mappedOnu string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM olt_onus
		WHERE customer_id=$1::uuid`, customerID).Scan(&mappedOnu); err != nil ||
		mappedOnu != onu2ID {
		t.Errorf("onu terpetakan = %q err=%v", mappedOnu, err)
	}

	// Task wifi: payload password dibersihkan sesudah finish.
	tasks, err := st.CreateWifiTasks20(ctx, actorID, customerID,
		"SSID-B20", "canary-wifi-b20")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("CreateWifiTasks20 = %v err=%v", tasks, err)
	}
	if err := st.FinishWifiTasks20(ctx, tasks, "success"); err != nil {
		t.Fatalf("FinishWifiTasks20: %v", err)
	}
	var payload string
	if err := pool.QueryRow(ctx, `SELECT payload::text FROM cpe_tasks
		WHERE customer_id=$1::uuid AND action='change_password'`,
		customerID).Scan(&payload); err != nil || payload != "{}" {
		t.Errorf("payload password = %q err=%v, want {}", payload, err)
	}
	// Diagnostik + finish.
	cust, err := st.CpeCustomer20(ctx, customerID)
	if err != nil || cust == nil {
		t.Fatalf("CpeCustomer20 = %+v err=%v", cust, err)
	}
	diag, err := st.CreateDiagnosticTask20(ctx, actorID, *cust,
		"ping_test", map[string]any{}, map[string]any{})
	if err != nil || diag == nil {
		t.Fatalf("CreateDiagnosticTask20 = %+v err=%v", diag, err)
	}
	fin, _ := json.Marshal(map[string]any{"resultSummary": "ok"})
	if err := st.FinishCpeTask20(ctx, diag.ID, "success", fin, time.Now()); err != nil {
		t.Fatalf("FinishCpeTask20: %v", err)
	}

	// Ont settings: username absen NULL, password "" NULL,
	// password absen pertahankan.
	web := "web-b20"
	acsEnc, _ := collector.EncryptCredential("canary-acs-b20", secret)
	view, err := st.SaveOntWebSettings20(ctx, actorID, OntWebSave20{
		AcsURL: "http://acs.example.test:7547", InformInterval: 300,
		WebUsername: &web, AcsPassword: &acsEnc, SetAcs: true,
	}, time.Now())
	if err != nil || !view.Configured || !view.HasAcsPassword {
		t.Fatalf("SaveOntWebSettings20 = %+v err=%v", view, err)
	}
	view, err = st.SaveOntWebSettings20(ctx, actorID, OntWebSave20{
		AcsURL: "http://acs.example.test:7547", InformInterval: 600,
	}, time.Now())
	if err != nil || view.WebUsername != "" || !view.HasAcsPassword ||
		view.InformInterval != 600 {
		t.Errorf("ont absen = %+v err=%v", view, err)
	}
	view, err = st.SaveOntWebSettings20(ctx, actorID, OntWebSave20{
		AcsURL: "http://acs.example.test:7547", InformInterval: 600,
		SetAcs: true,
	}, time.Now())
	if err != nil || view.HasAcsPassword {
		t.Errorf("ont password kosong = %+v err=%v", view, err)
	}

	// Audit canary absen.
	var canary int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log
		WHERE user_id=$1 AND detail::text LIKE '%canary%'`, actorID).Scan(&canary); err != nil ||
		canary != 0 {
		t.Errorf("canary audit = %d err=%v", canary, err)
	}
	// DELETE OLT cascade ONU.
	ok, err := st.DeleteOlt20(ctx, olt.ID)
	if err != nil || !ok {
		t.Fatalf("DeleteOlt20 = %v err=%v", ok, err)
	}
	var onuCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM olt_onus
		WHERE olt_id=$1::uuid`, olt.ID).Scan(&onuCount); err != nil || onuCount != 0 {
		t.Errorf("cascade onu = %d err=%v", onuCount, err)
	}
	if !strings.Contains(olt.ID, "-") {
		t.Errorf("id olt bukan uuid: %q", olt.ID)
	}
	_ = customer2ID
}
