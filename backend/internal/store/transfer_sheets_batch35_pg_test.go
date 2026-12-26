package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 35 PostgreSQL sungguhan database efemeral
// sendiri (dibuat+dihapus tes): transfer dry-run/
// nyata simulasi kosong (target terbukti tidak
// berubah), tables []/duplikat, tabel hilang di
// tengah (total 0 item parsial), lock sibuk,
// target absen/tak terjangkau, checksum tipe
// kolom node-pg, log data_sync_runs + audit
// sync:transfer userId null + redaksi masked URL,
// sheets mock Gemini/Google lokal. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral nol SKIP).

func TestBatch35TransferSheetsPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	dbName := "b35test_" + suffix[len(suffix)-10:]
	targetName := "b35target_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("pool admin: %v", err)
	}
	defer admin.Close()
	for _, name := range []string{dbName, targetName} {
		if _, err := admin.Exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
			t.Fatalf("buat db efemeral: %v", err)
		}
		defer func(n string) {
			_, _ = admin.Exec(ctx, `DROP DATABASE "`+n+`" WITH (FORCE)`)
		}(name)
	}
	mkPool := func(name string) *pgxpool.Pool {
		cfg, err := pgxpool.ParseConfig(url)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.Database = name
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return pool
	}
	pool := mkPool(dbName)
	defer pool.Close()
	targetPool := mkPool(targetName)
	defer targetPool.Close()

	stmts := []string{
		`CREATE TABLE routers (id integer, name text, enabled boolean,
			created_at timestamptz, amount numeric(10,2), big bigint,
			blob bytea, meta jsonb, note text)`,
		`INSERT INTO routers VALUES
			(1,'router-sintetis',true,'2026-12-21T00:00:00Z',12.30,9007199254740993,'\x0102','{"b":1,"a":"x"}',NULL),
			(2,'router-dua',false,'2026-12-21T01:02:03Z',0.10,-5,'\x','[]','catatan')`,
		`CREATE TABLE olts (id integer)`, `INSERT INTO olts VALUES (1)`,
		`CREATE TABLE olt_pon_ports (id integer)`,
		`CREATE TABLE customers (id integer)`,
		`INSERT INTO customers VALUES (1),(2),(3)`,
		`CREATE TABLE olt_onus (id integer)`,
		`CREATE TABLE alert_thresholds (id integer)`,
		`CREATE TABLE whatsapp_recipients (id integer)`,
		`INSERT INTO whatsapp_recipients VALUES (1)`,
		`CREATE TABLE data_sync_runs (id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			module text NOT NULL, sync_type text NOT NULL, direction text NOT NULL,
			status text NOT NULL, records_processed integer DEFAULT 0 NOT NULL,
			records_inserted integer DEFAULT 0 NOT NULL,
			records_updated integer DEFAULT 0 NOT NULL,
			records_skipped integer DEFAULT 0 NOT NULL, checksum text,
			duration_ms integer DEFAULT 0, actor text DEFAULT 'system',
			summary_message text, error_message text,
			started_at timestamptz DEFAULT now() NOT NULL, completed_at timestamptz)`,
		`CREATE TABLE audit_log (id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id text, action text NOT NULL, target text NOT NULL,
			detail jsonb DEFAULT '{}'::jsonb NOT NULL,
			created_at timestamptz DEFAULT now() NOT NULL)`,
		`CREATE TABLE "user" (id text PRIMARY KEY, name text, email text)`,
		`INSERT INTO "user" VALUES ('admin-1','Admin Sintetis','admin@sintetis.test')`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}
	if _, err := targetPool.Exec(ctx,
		`CREATE TABLE sentinel (id integer); INSERT INTO sentinel VALUES (42)`); err != nil {
		t.Fatal(err)
	}
	// URL target efemeral dari config admin.
	adminCfg, _ := pgxpool.ParseConfig(url)
	cc := adminCfg.ConnConfig
	targetURL := fmt.Sprintf("postgres://%s@%s:%d/%s?sslmode=disable",
		cc.User, cc.Host, cc.Port, targetName)
	sourceURL := fmt.Sprintf("postgres://%s@%s:%d/%s?sslmode=disable",
		cc.User, cc.Host, cc.Port, dbName)

	mkStore := func(vars map[string]string) *Batch35Store {
		base := map[string]string{"DATABASE_URL": sourceURL}
		for k, v := range vars {
			base[k] = v
		}
		s := envStore35(base)
		s.pool = pool
		return s
	}
	count := func(q string) int {
		var n int
		if err := pool.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	boolPtr := func(b bool) *bool { return &b }

	// Target absen + nyata: gagal connection, nol
	// log/audit.
	rep, err := mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(false), Actor: "Admin Sintetis"})
	if err != nil || rep.Success || *rep.ErrorCategory != "connection" ||
		rep.TotalTables != 7 || len(rep.Tables) != 0 {
		t.Fatalf("target absen: %+v %v", rep, err)
	}
	if count(`SELECT count(*) FROM data_sync_runs`) != 0 ||
		count(`SELECT count(*) FROM audit_log`) != 0 {
		t.Fatal("target absen menulis log/audit")
	}

	// Dry-run tanpa target: sukses simulasi, checksum
	// tipe kolom, log+audit.
	rep, err = mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(true), Actor: "Admin Sintetis",
		Tables: []string{"routers", "customers", "olt_pon_ports"}})
	if err != nil || !rep.Success || rep.TotalRecords != 5 ||
		rep.TargetMasked != "Simulasi (Lokal)" {
		t.Fatalf("dry-run: %+v %v", rep, err)
	}
	// Checksum routers = JSON.stringify node-pg.
	expectedJSON := `[{"id":1,"name":"router-sintetis","enabled":true,` +
		`"created_at":"2026-12-21T00:00:00.000Z","amount":"12.30",` +
		`"big":"9007199254740993","blob":{"type":"Buffer","data":[1,2]},` +
		`"meta":{"a":"x","b":1},"note":null},` +
		`{"id":2,"name":"router-dua","enabled":false,` +
		`"created_at":"2026-12-21T01:02:03.000Z","amount":"0.10",` +
		`"big":"-5","blob":{"type":"Buffer","data":[]},` +
		`"meta":[],"note":"catatan"}]`
	sum := sha256.Sum256([]byte(expectedJSON))
	wantChecksum := "sha256-" + hex.EncodeToString(sum[:])[:16]
	if rep.Tables[0].Checksum != wantChecksum {
		t.Errorf("checksum routers = %s, want %s (JSON %s)",
			rep.Tables[0].Checksum, wantChecksum, expectedJSON)
	}
	if rep.Tables[2].Checksum != "sha256-empty" {
		t.Errorf("checksum kosong: %s", rep.Tables[2].Checksum)
	}
	var syncType, status string
	var processed, inserted int
	if err := pool.QueryRow(ctx,
		`SELECT sync_type,status,records_processed,records_inserted
		 FROM data_sync_runs ORDER BY started_at DESC LIMIT 1`).
		Scan(&syncType, &status, &processed, &inserted); err != nil {
		t.Fatal(err)
	}
	if syncType != "transfer_dry_run" || status != "completed" ||
		processed != 5 || inserted != 5 {
		t.Errorf("log dry-run: %s %s %d %d", syncType, status, processed, inserted)
	}
	var userID *string
	var detail string
	if err := pool.QueryRow(ctx,
		`SELECT user_id, detail::text FROM audit_log
		 WHERE action='sync:transfer' ORDER BY created_at DESC LIMIT 1`).
		Scan(&userID, &detail); err != nil {
		t.Fatal(err)
	}
	if userID != nil || !strings.Contains(detail, `"actor": "Admin Sintetis"`) {
		t.Errorf("audit userId/detail: %v %s", userID, detail)
	}
	// Masked URL ber-username teredaksi sanitasi.
	if strings.Contains(detail, cc.User+":***@") {
		t.Errorf("masked URL tidak teredaksi audit: %s", detail)
	}

	// Nyata ke target efemeral: sukses, target tidak
	// berubah sama sekali (simulasi kosong).
	rep, err = mkStore(map[string]string{
		"TARGET_DATABASE_URL": targetURL,
	}).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(false), Actor: "Admin Sintetis"})
	if err != nil || !rep.Success || rep.TotalTables != 7 ||
		rep.TotalRecords != 7 {
		t.Fatalf("nyata: %+v %v", rep, err)
	}
	var sentinel int
	if err := targetPool.QueryRow(ctx,
		`SELECT count(*) FROM sentinel WHERE id=42`).Scan(&sentinel); err != nil || sentinel != 1 {
		t.Errorf("target berubah: %d %v", sentinel, err)
	}
	var targetTables int
	if err := targetPool.QueryRow(ctx,
		`SELECT count(*) FROM information_schema.tables
		 WHERE table_schema='public'`).Scan(&targetTables); err != nil || targetTables != 1 {
		t.Errorf("tabel target bertambah: %d %v", targetTables, err)
	}

	// tables [] sukses total 0 tetap log/audit;
	// duplikat terhitung ganda.
	before := count(`SELECT count(*) FROM data_sync_runs`)
	rep, err = mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(true), Actor: "Admin Sintetis", Tables: []string{}})
	if err != nil || !rep.Success || rep.TotalTables != 0 {
		t.Fatalf("tables kosong: %+v %v", rep, err)
	}
	rep, err = mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(true), Actor: "Admin Sintetis",
		Tables: []string{"customers", "customers"}})
	if err != nil || !rep.Success || rep.TotalRecords != 6 || rep.TotalTables != 2 {
		t.Fatalf("duplikat: %+v %v", rep, err)
	}
	if count(`SELECT count(*) FROM data_sync_runs`) != before+2 {
		t.Fatal("log tables kosong/duplikat hilang")
	}

	// Lock sibuk: gagal lock_contention + log/audit.
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockConn.Exec(ctx,
		`SELECT pg_advisory_lock($1)`, TransferLockKey35); err != nil {
		t.Fatal(err)
	}
	rep, err = mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(true), Actor: "Admin Sintetis"})
	if err != nil || rep.Success || *rep.ErrorCategory != "lock_contention" ||
		rep.TotalRecords != 0 {
		t.Fatalf("lock sibuk: %+v %v", rep, err)
	}
	if _, err := lockConn.Exec(ctx,
		`SELECT pg_advisory_unlock($1)`, TransferLockKey35); err != nil {
		t.Fatal(err)
	}
	lockConn.Release()

	// Target tak terjangkau: gagal + log/audit.
	rep, err = mkStore(map[string]string{
		"TARGET_DATABASE_URL": "postgres://target@127.0.0.1:1/noc?sslmode=disable",
	}).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(false), Actor: "Admin Sintetis",
		Tables: []string{"routers"}})
	if err != nil || rep.Success || rep.Rollback {
		t.Fatalf("target mati: %+v %v", rep, err)
	}

	// Tabel hilang di tengah: item parsial, total 0.
	if _, err := pool.Exec(ctx, `DROP TABLE customers`); err != nil {
		t.Fatal(err)
	}
	rep, err = mkStore(nil).RunTransfer35(ctx, TransferOpts35{
		DryRun: boolPtr(true), Actor: "Admin Sintetis",
		Tables: []string{"routers", "customers", "olts"}})
	if err != nil || rep.Success || rep.TotalRecords != 0 ||
		len(rep.Tables) != 2 || rep.Tables[1].Status != "failed" ||
		rep.Tables[1].Checksum != "sha256-error" ||
		*rep.ErrorCategory != "schema_mismatch" {
		t.Fatalf("tabel hilang: %+v %v", rep, err)
	}

	// ActorName dari user DB.
	s := mkStore(nil)
	if got := s.ActorName35(ctx, "admin-1", "admin-1", true); got != "Admin Sintetis" {
		t.Errorf("actor: %s", got)
	}
	if got := s.ActorName35(ctx, "tidak-ada", "", false); got != "operator" {
		t.Errorf("actor absen: %s", got)
	}

	// Sheets mock lokal di gerbang PG yang sama.
	mock := &mockHTTP35{geminiQueue: []string{
		geminiTool35("search_drive_spreadsheets", `{"queryTitle":"Checklist"}`),
		geminiText35("Ditemukan sintetis."),
	}}
	answer, err := sheetsStore35(mock).SheetsAgent35(ctx, "cari", nil)
	if err != nil || answer != "Ditemukan sintetis." {
		t.Fatalf("sheets mock PG: %q %v", answer, err)
	}
}
