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

// Batch 37 PostgreSQL sungguhan database efemeral
// sendiri: target/credential enkripsi, markers,
// write-guard, rollback DDL, backups checksum,
// dry-run/rollback/execute seam mock (nol jaringan
// keluar), audit nol. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG nol SKIP).

func TestBatch37DeployWritePG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	dbName := "b37test_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE "`+dbName+`" WITH (FORCE)`)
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
	markerID := "22222222-2222-4222-8222-222222222222"
	stmts := []string{
		`CREATE TABLE "user" (id text PRIMARY KEY, email text)`,
		`INSERT INTO "user" VALUES ('admin-1','admin@sintetis.test')`,
		`CREATE TABLE audit_log (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), action text)`,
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
			(id, host, port, ssh_user, mode)
			VALUES ('%s','192.0.2.10',22,'operator','lan')`, targetID),
		`CREATE TABLE ssh_credentials (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), target_id uuid NOT NULL,
			private_key_enc text, passphrase_enc text,
			password_enc text, auth_type text,
			fingerprint text NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now(),
			rotated_at timestamptz)`,
		`CREATE TABLE deploy_runs (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(),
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
		`CREATE TABLE deploy_releases (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), target_id uuid NOT NULL,
			versi text NOT NULL, path text NOT NULL,
			dipasang_pada timestamptz NOT NULL DEFAULT now(),
			aktif boolean NOT NULL DEFAULT false)`,
		fmt.Sprintf(`INSERT INTO deploy_releases
			(target_id, versi, path, aktif)
			VALUES ('%s','v-lama','/srv/noc/releases/v-lama',true)`, targetID),
		`CREATE TABLE deploy_config_syncs (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), run_id uuid,
			tabel text, disisipkan integer, diperbarui integer,
			dilewati integer, status text,
			created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE deploy_write_guard_logs (id uuid PRIMARY KEY
			DEFAULT gen_random_uuid(), endpoint text NOT NULL,
			method text NOT NULL, reason text NOT NULL,
			payload_preview text,
			created_at timestamptz NOT NULL DEFAULT now())`,
		`INSERT INTO deploy_write_guard_logs
			(endpoint, method, reason) VALUES ('/x','POST','uji')`,
		`CREATE TABLE feature_markers (id uuid PRIMARY KEY,
			user_id text NOT NULL DEFAULT '', user_email text NOT NULL DEFAULT '',
			user_role text NOT NULL DEFAULT '', page_path text NOT NULL DEFAULT '',
			page_title text NOT NULL DEFAULT '',
			element_selector text NOT NULL DEFAULT '',
			element_text text NOT NULL DEFAULT '',
			feature_name text NOT NULL DEFAULT '',
			category text NOT NULL DEFAULT '',
			frequency text NOT NULL DEFAULT '',
			notes text NOT NULL DEFAULT '',
			status text NOT NULL DEFAULT 'baru',
			developer_notes text NOT NULL DEFAULT '',
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now())`,
		fmt.Sprintf(`INSERT INTO feature_markers (id) VALUES ('%s')`, markerID),
		`CREATE TABLE routers (id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			host text, name text, username text, password_enc text,
			latitude double precision, longitude double precision)`,
		`INSERT INTO routers (host, name) VALUES ('192.0.2.1','router-sintetis')`,
	}
	for _, stmt := range stmts {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("ddl: %v\n%s", err, stmt)
		}
	}
	master := strings.Repeat("m", 32)
	s := NewBatch36Store(pool, func(k string) string {
		switch k {
		case "SSH_KEY_SECRET", "DEVICE_SECRET":
			return master
		}
		return ""
	})
	s.sleep37 = func(time.Duration) {}
	s.appVersion37 = func() (string, string) { return "1.0.0.0", "1.0.0.0" }

	if got := s.ActorEmail37(ctx, "admin-1"); got != "admin@sintetis.test" {
		t.Errorf("actor email = %q", got)
	}
	// Targets save + device-access.
	saved, err := s.SaveTarget37(ctx, SaveTarget37{
		Host: "192.0.2.20", Port: 22, SSHUser: "operator",
		Mode: "lan", DeviceAccessLevel: "simulator"})
	if err != nil || saved.Host != "192.0.2.20" {
		t.Fatalf("save target = %+v %v", saved, err)
	}
	if _, err := s.UpdateDeviceAccess37(ctx, targetID, "penuh"); err != nil {
		t.Fatalf("device-access: %v", err)
	}
	target, err := s.Target36(ctx)
	if err != nil || target == nil {
		t.Fatalf("target = %+v %v", target, err)
	}
	// Credential password enkripsi + dekripsi balik.
	pw := "sandi-sintetis"
	if _, err := s.SaveCredential37(ctx, target.ID, SaveCredential37{
		AuthType: "password", Password: &pw}); err != nil {
		t.Fatalf("save credential: %v", err)
	}
	dec, err := s.Decrypted36(ctx, target.ID)
	if err != nil || dec == nil || dec.Password != "sandi-sintetis" {
		t.Fatalf("decrypted = %+v %v", dec, err)
	}
	// Markers update/delete.
	status := "selesai"
	obj, err := s.UpdateMarker37(ctx, markerID, &status, nil)
	if err != nil || obj == nil {
		t.Fatalf("marker update = %v %v", obj, err)
	}
	deleted, err := s.DeleteMarker37(ctx, markerID)
	if err != nil || !deleted {
		t.Fatalf("marker delete = %v %v", deleted, err)
	}
	// Write-guard delete semua.
	if err := s.DeleteWriteGuardLogs37(ctx); err != nil {
		t.Fatalf("wg delete: %v", err)
	}
	var wgCount int
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM deploy_write_guard_logs`).Scan(&wgCount)
	if wgCount != 0 {
		t.Errorf("wg sisa = %d", wgCount)
	}
	// Backups checksum + rollback DDL.
	backup := s.CreateBackup37(ctx, "full_snapshot", true, nil, false)
	if v, _ := backup.Get("checksum"); v == nil ||
		!strings.HasPrefix(fmt.Sprint(v), "sha256-") {
		t.Errorf("backup checksum = %v", v)
	}
	event := NewObj().Set("migrationFile", "0001.sql").
		Set("targetVersion", "versi_stabil_sebelumnya").
		Set("reason", "uji").Set("remediationHint", "periksa").
		Set("status", "success").
		Set("affectedTables", []any{"database_schema"}).
		Set("durationMs", float64(150)).
		Set("actor", "system_safeguard").
		Set("executedAt", time.Now().UTC().Format("2006-01-02T15:04:05.000Z")).
		Set("revertStatementsCount", float64(1))
	s.RecordRollback37(ctx, event)
	var rbCount int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM drizzle.migration_rollback_events`).Scan(&rbCount); err != nil || rbCount != 1 {
		t.Errorf("rollback DDL count = %d %v", rbCount, err)
	}
	// Seam SSH mock: dry-run, rollback, execute.
	s.sshTest37 = func(_ context.Context, _ Target36, _ Decrypted36,
		_ string, _ time.Duration) *Obj {
		return NewObj().Set("success", true).
			Set("message", "Koneksi SSH berhasil.").
			Set("latencyMs", int64(3))
	}
	s.sshRun37 = func(_ context.Context, _ Target36, _ Decrypted36,
		_, command string, stdin *string, _ time.Duration,
		onOutput func(string)) (int, string, string, error) {
		out := "ok\n"
		switch {
		case strings.Contains(command, "node -v"):
			out = "v22.0.0\ngo1.23.0\n"
		case strings.Contains(command, "df -m"):
			out = "Filesystem 1M-blocks Used Available Use% Mounted\n/dev/x 10000 1000 9000 10% /\n"
		case strings.Contains(command, "EXISTS"):
			out = "EXISTS\n"
		case strings.Contains(command, "readlink"):
			out = "/srv/noc/releases/v-lama\n"
		case strings.Contains(command, "curl") ||
			strings.Contains(command, "wget"):
			out = "200"
		}
		if onOutput != nil {
			onOutput(out)
		}
		return 0, out, "", nil
	}
	s.build37 = func(_ context.Context, version string,
		onLog func(string)) (string, int64, error) {
		onLog("build sintetis\n")
		return "/tmp/bundle-sintetis.tar.gz", 1234, nil
	}
	s.upload37 = func(_ context.Context, _ Target36, _ Decrypted36,
		_, _, _ string, onLog func(string)) error {
		onLog("upload sintetis\n")
		return nil
	}
	dry, err := s.DryRun37(ctx, target, dec, target.Host)
	if err != nil || dry == nil {
		t.Fatalf("dry-run = %v %v", dry, err)
	}
	ok, msg, err := s.Rollback37(ctx, target, dec, "v-lama",
		"admin@sintetis.test", target.Host)
	if err != nil || !ok {
		t.Fatalf("rollback = %v %q %v", ok, msg, err)
	}
	runID, err := s.InsertRun37(ctx, target.ID, "1.0.0.0",
		"admin@sintetis.test")
	if err != nil || runID == "" {
		t.Fatalf("insert run = %q %v", runID, err)
	}
	ok, gotRun, version, _, message, err := s.ExecuteRun37(ctx, target, dec,
		"admin@sintetis.test", target.Host, runID)
	if err != nil || !ok || gotRun != runID || version == "" {
		t.Fatalf("execute = ok=%v run=%q versi=%q msg=%q err=%v",
			ok, gotRun, version, message, err)
	}
	var steps, releases, syncs, audit int
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM deploy_steps WHERE run_id=$1`, runID).Scan(&steps)
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM deploy_releases WHERE aktif`).Scan(&releases)
	_ = pool.QueryRow(ctx,
		`SELECT count(*) FROM deploy_config_syncs`).Scan(&syncs)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&audit)
	if steps == 0 || releases == 0 || syncs == 0 {
		t.Errorf("steps=%d releases=%d syncs=%d", steps, releases, syncs)
	}
	if audit != 0 {
		t.Errorf("audit harus nol, = %d", audit)
	}
	// Cancel run tidak ada tetap ok; credential delete.
	if err := s.CancelRun37(ctx, runID); err != nil {
		t.Errorf("cancel: %v", err)
	}
	deleted, err = s.DeleteCredential37(ctx, target.ID)
	if err != nil || !deleted {
		t.Errorf("credential delete = %v %v", deleted, err)
	}
}
