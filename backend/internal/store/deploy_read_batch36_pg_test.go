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

// Batch 36 PostgreSQL sungguhan database efemeral
// sendiri (dibuat+dihapus tes): target/deteksi
// probe mock, meta+dekripsi kredensial, history
// rekonsiliasi run basi + detail + runId bukan
// UUID galat, releases, write-guard logs,
// feature-markers list/stats/search wildcard,
// rollback DDL + fallback mock + event DB,
// health/status cek (DB/seed/router/migrasi),
// audit nol. Dilewati tanpa TEST_DATABASE_URL
// (gerbang PG efemeral nol SKIP).

func TestBatch36DeployReadPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	dbName := "b36test_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("pool admin: %v", err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx,
		`CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatalf("buat db efemeral: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx,
			`DROP DATABASE "`+dbName+`" WITH (FORCE)`)
	}()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	targetID := "11111111-1111-4111-8111-111111111111"
	runStale := "22222222-2222-4222-8222-222222222222"
	runFresh := "33333333-3333-4333-8333-333333333333"
	master := strings.Repeat("m", 32)
	encPassword := encrypt36("sandi-ssh-sintetis", master,
		[]byte("123456789012"))
	stmts := []string{
		`CREATE TABLE deploy_targets (id uuid PRIMARY KEY,
			nama text NOT NULL DEFAULT 'SERVER NATIVE',
			host text NOT NULL, port integer NOT NULL DEFAULT 22,
			ssh_user text NOT NULL, mode text NOT NULL DEFAULT 'lan',
			tailscale_host text, connection_reason text,
			host_key_fingerprint text,
			device_access_level text NOT NULL DEFAULT 'simulator',
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now())`,
		fmt.Sprintf(`INSERT INTO deploy_targets
			(id, host, port, ssh_user, mode, tailscale_host)
			VALUES ('%s','192.0.2.10',22,'operator','lan','100.64.0.10')`,
			targetID),
		`CREATE TABLE ssh_credentials (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), target_id uuid NOT NULL,
			private_key_enc text, passphrase_enc text,
			password_enc text, fingerprint text NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now(),
			rotated_at timestamptz)`,
		fmt.Sprintf(`INSERT INTO ssh_credentials
			(target_id, password_enc, fingerprint)
			VALUES ('%s','%s','PASSWORD')`, targetID, encPassword),
		`CREATE TABLE deploy_runs (id uuid PRIMARY KEY,
			target_id uuid, versi text NOT NULL,
			jenis text NOT NULL, status text NOT NULL
			DEFAULT 'berjalan', titik_balik_versi text,
			otomatis boolean NOT NULL DEFAULT false,
			dijalankan_oleh text NOT NULL DEFAULT 'Operator',
			mulai timestamptz NOT NULL DEFAULT now(),
			selesai timestamptz)`,
		`CREATE TABLE deploy_steps (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), run_id uuid NOT NULL,
			urutan integer NOT NULL, nama text NOT NULL,
			status text NOT NULL DEFAULT 'menunggu',
			keluaran text, mulai timestamptz, selesai timestamptz)`,
		fmt.Sprintf(`INSERT INTO deploy_runs
			(id, target_id, versi, jenis, status, mulai) VALUES
			('%s','%s','v1','deploy','berjalan', now() - interval '2 hours'),
			('%s','%s','v2','deploy','berjalan', now())`,
			runStale, targetID, runFresh, targetID),
		fmt.Sprintf(`INSERT INTO deploy_steps
			(run_id, urutan, nama, status, keluaran) VALUES
			('%s',1,'build','berjalan','log lama'),
			('%s',2,'restart','menunggu',NULL)`, runStale, runStale),
		`CREATE TABLE deploy_releases (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), target_id uuid NOT NULL,
			versi text NOT NULL, path text NOT NULL,
			dipasang_pada timestamptz NOT NULL DEFAULT now(),
			aktif boolean NOT NULL DEFAULT false)`,
		fmt.Sprintf(`INSERT INTO deploy_releases
			(target_id, versi, path, aktif)
			VALUES ('%s','v2','/srv/noc/releases/v2',true)`, targetID),
		`CREATE TABLE deploy_write_guard_logs (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), endpoint text NOT NULL,
			method text NOT NULL, reason text NOT NULL,
			payload_preview text,
			blocked_at timestamptz NOT NULL DEFAULT now())`,
		`INSERT INTO deploy_write_guard_logs
			(endpoint, method, reason, payload_preview)
			VALUES ('/api/deploy/execute','POST','sintetis','pratinjau')`,
		`CREATE TABLE feature_markers (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), user_id text NOT NULL,
			user_email varchar(255) NOT NULL,
			user_role varchar(50) NOT NULL,
			page_path varchar(255) NOT NULL,
			page_title varchar(255) NOT NULL DEFAULT '',
			element_selector varchar(500) NOT NULL DEFAULT '',
			element_text text NOT NULL DEFAULT '',
			feature_name varchar(255) NOT NULL,
			category varchar(50) NOT NULL DEFAULT 'used_frequently',
			frequency varchar(50) NOT NULL DEFAULT 'daily',
			notes text NOT NULL DEFAULT '',
			status varchar(50) NOT NULL DEFAULT 'baru',
			developer_notes text NOT NULL DEFAULT '',
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now())`,
		`INSERT INTO feature_markers
			(user_id, user_email, user_role, page_path,
			 feature_name, category, status) VALUES
			('user-1','user@sintetis.test','user','/app/deploy',
			 'Tombol Deploy','used_frequently','baru'),
			('user-1','user@sintetis.test','user','/app/deploy',
			 'Panel Log','bug_issue','ditinjau')`,
		`CREATE TABLE routers (id integer, status text)`,
		`INSERT INTO routers VALUES (1,'aktif'),(2,'nonaktif')`,
		`CREATE TABLE seed_tracking (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), seed_key text,
			category text, target_table text,
			records_count integer DEFAULT 0, checksum text,
			is_idempotent boolean DEFAULT true, status text,
			seeded_at timestamptz, verified_at timestamptz)`,
		`INSERT INTO seed_tracking (seed_key, status, records_count)
			VALUES ('seed_thresholds_v1','seeded',5)`,
		`CREATE TABLE audit_log (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), user_id text,
			action text, target text, detail jsonb,
			created_at timestamptz DEFAULT now())`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("fixture: %v", err)
		}
	}

	s := NewBatch36Store(pool, func(k string) string {
		return map[string]string{
			"DEPLOY_PAGE_ROLE": "local",
			"DEVICE_SECRET":    master,
			"NODE_ENV":         "production",
		}[k]
	})
	s.probe = func(host string, _ int) bool { return host == "192.0.2.10" }

	// Target + deteksi + meta + dekripsi.
	target, err := s.Target36(ctx)
	if err != nil || target == nil || target.Host != "192.0.2.10" {
		t.Fatalf("target = %+v %v", target, err)
	}
	if mode, _ := s.Detect36(target).Get("resolvedMode"); mode != "lan" {
		t.Errorf("detect = %v", mode)
	}
	meta, err := s.CredentialMeta36(ctx, target.ID)
	if err != nil || meta == nil {
		t.Fatalf("meta = %v %v", meta, err)
	}
	raw, _ := json.Marshal(meta)
	if strings.Contains(string(raw), encPassword) ||
		!strings.Contains(string(raw), `"authType":"password"`) {
		t.Errorf("meta bocor/salah: %s", raw)
	}
	dec, err := s.Decrypted36(ctx, target.ID)
	if err != nil || dec == nil || dec.Password != "sandi-ssh-sintetis" {
		t.Fatalf("decrypted = %+v %v", dec, err)
	}

	// History: rekonsiliasi run basi, run segar utuh.
	runs, err := s.Runs36(ctx)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %d %v", len(runs), err)
	}
	detail, found, err := s.RunDetail36(ctx, runStale)
	if err != nil || !found {
		t.Fatalf("detail basi = %v %v", found, err)
	}
	raw, _ = json.Marshal(detail)
	if !strings.Contains(string(raw), `"status":"gagal"`) ||
		!strings.Contains(string(raw), "melebihi batas waktu 30 menit") {
		t.Errorf("rekonsiliasi tidak tertulis: %s", raw)
	}
	detail, found, err = s.RunDetail36(ctx, runFresh)
	raw, _ = json.Marshal(detail)
	if err != nil || !found ||
		!strings.Contains(string(raw), `"status":"berjalan"`) {
		t.Errorf("run segar berubah: %s %v", raw, err)
	}
	if _, _, err := s.RunDetail36(ctx, "bukan-uuid"); err == nil {
		t.Errorf("runId bukan UUID harus galat PG (500 wrapper)")
	}
	if _, found, _ := s.RunDetail36(ctx,
		"99999999-9999-4999-8999-999999999999"); found {
		t.Errorf("run tidak ada harus found=false")
	}

	// Releases + write-guard + markers.
	releases, err := s.Releases36(ctx)
	if err != nil || len(releases) != 1 {
		t.Fatalf("releases = %d %v", len(releases), err)
	}
	logs, err := s.WriteGuardLogs36(ctx)
	if err != nil || len(logs) != 1 {
		t.Fatalf("write-guard = %d %v", len(logs), err)
	}
	markers, err := s.Markers36(ctx, MarkerQuery36{
		Limit: 50, Search: "Deploy", HasSearch: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(markers)
	if !strings.Contains(string(raw), "Tombol Deploy") ||
		strings.Contains(string(raw), "Panel Log") ||
		!strings.Contains(string(raw), `"total":2`) {
		t.Errorf("markers search/stats = %s", raw)
	}
	// Wildcard search tidak di-escape persis legacy.
	markers, err = s.Markers36(ctx, MarkerQuery36{
		Limit: 50, Search: "%", HasSearch: true})
	raw, _ = json.Marshal(markers)
	if err != nil || !strings.Contains(string(raw), "Panel Log") {
		t.Errorf("markers wildcard = %s %v", raw, err)
	}

	// Rollback: DDL + fallback mock saat kosong,
	// event DB sesudah insert.
	events := s.RollbackHistory36(ctx)
	if len(events) != 3 {
		t.Fatalf("rollback mock = %d", len(events))
	}
	if _, err := pool.Exec(ctx, `INSERT INTO
		"drizzle"."migration_rollback_events"
		(id, migration_file, target_version, reason, status,
		 affected_tables, duration_ms, actor,
		 revert_statements_count)
		VALUES ('rb-db-1','0009_x.sql','0008','alasan db',
		 'success',ARRAY['customers'],10,'operator',1)`); err != nil {
		t.Fatal(err)
	}
	events = s.RollbackHistory36(ctx)
	if len(events) != 1 || events[0].MigrationFile != "0009_x.sql" {
		t.Fatalf("rollback DB = %+v", events)
	}

	// Health checks + overview (cek dua kali di
	// handler; di sini satu putaran + overview).
	checks := s.HealthChecks36(ctx)
	if len(checks) != 5 {
		t.Fatalf("health checks = %d", len(checks))
	}
	raw, _ = json.Marshal(checks)
	for _, want := range []string{"check-postgresql",
		"1 router aktif", "Status seed: ready (1/1"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("health kurang %q: %s", want, raw)
		}
	}
	overview := s.Overview36(ctx)
	raw, _ = json.Marshal(overview)
	if !strings.Contains(string(raw),
		`"targetEnvironment":"production"`) ||
		!strings.Contains(string(raw), `"rollbackReady":true`) {
		t.Errorf("overview = %s", raw)
	}

	// Audit nol persis legacy.
	var auditCount int
	if err := pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM audit_log").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 0 {
		t.Errorf("audit harus nol, dapat %d", auditCount)
	}
}
