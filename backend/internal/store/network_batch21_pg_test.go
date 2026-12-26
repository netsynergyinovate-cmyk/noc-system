package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/collector"
)

// Batch 21 PostgreSQL sungguhan: CRUD routers ciphertext
// jalur A, duplikat host error DB, update parsial/kosong,
// delete 409 tanpa force data utuh + force cascade anak
// pelanggan satu transaksi. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral nol SKIP).

func TestBatch21WritePG(t *testing.T) {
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
	st := NewBatch21Store(pool, secret)
	host := "192.0.2.21"
	enc, err := collector.EncryptCredential("canary-sandi-router-b21", secret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	router, err := st.CreateRouter21(ctx, "Router B21 "+suffix, host,
		"admin-b21", enc, "api", &now)
	if err != nil || router == nil || router.Status != "aktif" ||
		router.Protocol != "api" || router.LastSeenAt == nil {
		t.Fatalf("CreateRouter21 = %+v err=%v", router, err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host=$1`, host)
		_, _ = pool.Exec(ctx, `DELETE FROM routers WHERE host=$1`, "192.0.2.22")
	})
	owner, err := st.RouterHostOwner21(ctx, host)
	if err != nil || owner != router.ID {
		t.Errorf("RouterHostOwner21 = %q err=%v", owner, err)
	}
	if _, err := st.CreateRouter21(ctx, "Duplikat", host,
		"admin", enc, "rest", nil); err == nil {
		t.Errorf("host duplikat wajib error DB (handler 500)")
	}
	existing, err := st.RouterExisting21(ctx, router.ID)
	if err != nil || existing == nil {
		t.Fatalf("RouterExisting21 = %+v err=%v", existing, err)
	}
	plain, err := collector.DecryptCredential(existing.PasswordEnc, secret)
	if err != nil || plain != "canary-sandi-router-b21" {
		t.Errorf("roundtrip ciphertext PG = %q err=%v", plain, err)
	}
	// Update kosong no-op + parsial nama saja.
	updated, err := st.UpdateRouter21(ctx, router.ID, RouterUpdate21{})
	if err != nil || updated == nil || updated.Name != router.Name {
		t.Errorf("update kosong = %+v err=%v", updated, err)
	}
	newName := "Router B21 Ubah"
	updated, err = st.UpdateRouter21(ctx, router.ID,
		RouterUpdate21{Name: &newName})
	if err != nil || updated == nil || updated.Name != newName ||
		updated.Host != host {
		t.Errorf("update parsial = %+v err=%v", updated, err)
	}
	// Anak: pelanggan + billing_status cascade, alert, log.
	var customerID string
	pppoe := fmt.Sprintf("1707%s@runsnet.id", suffix[len(suffix)-5:])
	if err := pool.QueryRow(ctx, `INSERT INTO customers
		(name, pppoe_username, router_id) VALUES ($1,$2,$3::uuid)
		RETURNING id::text`, pppoe, pppoe, router.ID).Scan(&customerID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing_status
		(customer_id, status) VALUES ($1::uuid,'lunas')`, customerID); err != nil {
		t.Fatalf("insert billing_status: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO alerts
		(router_id, customer_id, type, severity)
		VALUES ($1::uuid,$2::uuid,'offline','warning')`,
		router.ID, customerID); err != nil {
		t.Fatalf("insert alert: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO network_logs
		(router_id, customer_id, type, severity)
		VALUES ($1::uuid,$2::uuid,'offline','warning')`,
		router.ID, customerID); err != nil {
		t.Fatalf("insert network_log: %v", err)
	}
	// Tanpa force: inUse, semua utuh.
	usage, inUse, deleted, err := st.DeleteRouter21(ctx, router.ID, false)
	if err != nil || !inUse || deleted ||
		usage.Pelanggan != 1 || usage.Alert != 1 || usage.LogJaringan != 1 {
		t.Fatalf("delete tanpa force = %+v inUse=%v deleted=%v err=%v",
			usage, inUse, deleted, err)
	}
	var n int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM customers WHERE id=$1::uuid`,
		customerID).Scan(&n); err != nil || n != 1 {
		t.Errorf("pelanggan sesudah 409 = %d err=%v, want utuh", n, err)
	}
	// Force: pelanggan+anak cascade+alert+log+router hilang.
	usage, inUse, deleted, err = st.DeleteRouter21(ctx, router.ID, true)
	if err != nil || inUse || !deleted || usage.Pelanggan != 1 {
		t.Fatalf("delete force = %+v inUse=%v deleted=%v err=%v",
			usage, inUse, deleted, err)
	}
	for table, cond := range map[string]string{
		"routers":        "id=$1::uuid",
		"customers":      "id=$1::uuid",
		"billing_status": "customer_id=$1::uuid",
		"alerts":         "router_id=$1::uuid",
		"network_logs":   "router_id=$1::uuid",
	} {
		id := router.ID
		if table == "customers" || table == "billing_status" {
			id = customerID
		}
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM `+table+` WHERE `+cond, id).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s sesudah force = %d err=%v, want 0", table, n, err)
		}
	}
	// Hapus lagi = tidak ditemukan; router tak dipakai hapus.
	if _, _, deleted, err = st.DeleteRouter21(ctx, router.ID, true); err != nil || deleted {
		t.Errorf("delete kedua deleted=%v err=%v, want 404 handler", deleted, err)
	}
	router2, err := st.CreateRouter21(ctx, "Router B21 Kosong",
		"192.0.2.22", "admin", enc, "rest", nil)
	if err != nil || router2 == nil || router2.LastSeenAt != nil {
		t.Fatalf("create tanpa lastSeen = %+v err=%v", router2, err)
	}
	if _, _, deleted, err = st.DeleteRouter21(ctx, router2.ID, false); err != nil || !deleted {
		t.Errorf("delete tak dipakai deleted=%v err=%v", deleted, err)
	}
}
