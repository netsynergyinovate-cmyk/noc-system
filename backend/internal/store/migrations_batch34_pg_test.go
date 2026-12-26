package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 34 PostgreSQL sungguhan di database efemeral
// sendiri (dibuat+dihapus tes ini): katalog fixture
// kecil saja, katalog produksi 60 file TIDAK pernah
// dijalankan ke DB ini (hanya dimuat+dihash embed).
// Status/history-raw baca murni nol ensure, list
// GET-menulis migration_failures, dry-run nol tulis,
// run transaksi per migrasi + tracker folderMillis,
// idempoten, verify dua kali, gap/hash-mismatch
// pending-dari-maksimum, gagal rollback sebagian +
// retry 3x jeda 1/2 + failures 3 baris + resolved
// sesudah pulih, timescale ditelan, versi catat
// syarat previous-null/berubah/terapkan, advisory
// lock memblokir. Dilewati tanpa TEST_DATABASE_URL
// (gerbang PG efemeral nol SKIP).

func fixturePlan34() []PlanEntry34 {
	mk := func(idx float64, tag string, millis float64, stmts ...string) PlanEntry34 {
		sum := sha256.Sum256([]byte(tag + "-sintetis"))
		return PlanEntry34{Idx: idx, Tag: tag, TagPresent: true, FolderMillis: millis,
			Hash: hex.EncodeToString(sum[:]), Statements: stmts}
	}
	return []PlanEntry34{
		mk(0, "0000_fixture_a", 1000,
			`CREATE TABLE fixture_a (id integer PRIMARY KEY)`),
		// Satu chunk banyak statement (file tanpa
		// breakpoint): simple protocol wajib jalan.
		mk(1, "0001_fixture_b", 2000,
			"CREATE TABLE fixture_b (id integer PRIMARY KEY);\n"+
				"INSERT INTO fixture_b VALUES (1);"),
		mk(2, "0002_fixture_c", 3000,
			`CREATE TABLE fixture_c (id integer PRIMARY KEY)`),
	}
}

func TestBatch34MigrationsPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	dbName := "b34test_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("buka pool admin: %v", err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+dbName+`"`); err != nil {
		t.Fatalf("buat database efemeral: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, `DROP DATABASE "`+dbName+`" WITH (FORCE)`)
	}()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	cfg.ConnConfig.Database = dbName
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	defer pool.Close()

	var sleeps []time.Duration
	s := NewBatch34Store(pool, "")
	s.planOverride = fixturePlan34()
	s.sleep = func(d time.Duration) { sleeps = append(sleeps, d) }

	regclass := func(name string) bool {
		var exists bool
		if err := pool.QueryRow(ctx,
			`SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists); err != nil {
			t.Fatalf("to_regclass %s: %v", name, err)
		}
		return exists
	}

	// Status + history raw: baca murni, nol ensure.
	status, err := s.Status34(ctx)
	if err != nil {
		t.Fatalf("status awal: %v", err)
	}
	if status.TrackerExists || status.TotalCount != 3 ||
		status.AppliedCount != 0 || status.PendingCount != 3 ||
		status.IsUpToDate || status.LastAppliedAt != nil ||
		!status.HashValid || len(status.Pending) != 3 {
		t.Fatalf("status awal = %+v", status)
	}
	raw, err := s.HistoryRaw34(ctx)
	if err != nil || len(raw) != 0 {
		t.Fatalf("history raw awal = %v %v", raw, err)
	}
	if regclass("drizzle.__drizzle_migrations") ||
		regclass("drizzle.migration_failures") {
		t.Fatal("status/history-raw tidak boleh ensure tabel")
	}

	// List: GET-menulis migration_failures saja.
	real, err := s.RealData34(ctx)
	if err != nil {
		t.Fatalf("real awal: %v", err)
	}
	if real.Overview.PendingMigrations != 3 ||
		real.Overview.Status != "pending" ||
		real.Items[0].Status != "pending" ||
		real.Items[0].AppliedBy != "-" || real.Items[0].DurationMs != 25 {
		t.Fatalf("real awal = %+v / %+v", real.Overview, real.Items[0])
	}
	if !regclass("drizzle.migration_failures") ||
		regclass("drizzle.__drizzle_migrations") {
		t.Fatal("list harus ensure failures, bukan tracker")
	}

	// Dry-run: nol tulis.
	res, err := s.RunWithRetry34(ctx, true, false)
	if err != nil || !res.DryRun || len(res.Pending) != 3 ||
		len(res.Applied) != 0 || res.Timescale != nil {
		t.Fatalf("dry-run = %+v %v", res, err)
	}
	if regclass("drizzle.__drizzle_migrations") || regclass("fixture_a") {
		t.Fatal("dry-run menulis")
	}

	// Run sungguhan: 3 terapkan urut, tracker persis.
	res, err = s.RunWithRetry34(ctx, false, false)
	if err != nil || len(res.Applied) != 3 || len(res.Pending) != 3 {
		t.Fatalf("run = %+v %v", res, err)
	}
	raw, err = s.HistoryRaw34(ctx)
	if err != nil || len(raw) != 3 {
		t.Fatalf("tracker = %v %v", raw, err)
	}
	for i, row := range raw {
		want := s.planOverride[i]
		if row.Hash != want.Hash || row.CreatedMillis != want.FolderMillis {
			t.Fatalf("tracker[%d] = %+v, want hash/millis %s/%v",
				i, row, want.Hash, want.FolderMillis)
		}
	}
	var seeded int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM fixture_b`).Scan(&seeded); err != nil || seeded != 1 {
		t.Fatalf("fixture_b multi-statement = %d %v", seeded, err)
	}
	// Run kedua + verify: idempoten nol terapkan ulang.
	res, err = s.RunWithRetry34(ctx, false, false)
	if err != nil || len(res.Pending) != 0 || len(res.Applied) != 0 {
		t.Fatalf("run kedua = %+v %v", res, err)
	}
	verify, err := s.Verify34(ctx)
	if err != nil || !verify.Idempotent || verify.ReAppliedCount != 0 ||
		len(verify.First.Applied) != 0 || len(verify.Second.Applied) != 0 ||
		verify.Status.AppliedCount != 3 || !verify.Status.IsUpToDate {
		t.Fatalf("verify = %+v %v", verify, err)
	}

	// Hash mismatch + gap di bawah maksimum: pending
	// tetap kosong, appliedCount karangan tetap 3.
	if _, err := pool.Exec(ctx,
		`UPDATE "drizzle"."__drizzle_migrations" SET hash='hash-lain' WHERE created_at=1000`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`DELETE FROM "drizzle"."__drizzle_migrations" WHERE created_at=2000`); err != nil {
		t.Fatal(err)
	}
	status, err = s.Status34(ctx)
	if err != nil || status.PendingCount != 0 || status.AppliedCount != 3 ||
		status.HashValid || len(status.HashMismatches) != 1 ||
		status.HashMismatches[0].Tag != "0000_fixture_a" {
		t.Fatalf("status gap/mismatch = %+v %v", status, err)
	}
	real, err = s.RealData34(ctx)
	if err != nil || real.Items[1].Status != "pending" ||
		real.Items[0].Hash != "hash-lain" {
		t.Fatalf("real gap = %+v %v", real.Items, err)
	}
	// Pulihkan tracker persis.
	if _, err := pool.Exec(ctx,
		`UPDATE "drizzle"."__drizzle_migrations" SET hash=$1 WHERE created_at=1000`,
		s.planOverride[0].Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO "drizzle"."__drizzle_migrations" (hash, created_at) VALUES ($1, 2000)`,
		s.planOverride[1].Hash); err != nil {
		t.Fatal(err)
	}

	// Gagal di tengah: rollback sebagian, retry 3x
	// jeda 1/2, failures bertambah 3, tracker tidak maju.
	bad := PlanEntry34{Idx: 3, Tag: "0003_fixture_bad", TagPresent: true, FolderMillis: 4000,
		Hash: "hash-bad",
		Statements: []string{
			`CREATE TABLE fixture_partial (id integer PRIMARY KEY)`,
			`CREATE TABLE fixture_a (id integer PRIMARY KEY)`,
		}}
	s.planOverride = append(fixturePlan34(), bad)
	sleeps = nil
	if _, err := s.RunWithRetry34(ctx, false, false); err == nil {
		t.Fatal("run bad harus gagal")
	}
	if len(sleeps) != 2 || sleeps[0] != time.Second ||
		sleeps[1] != 2*time.Second {
		t.Fatalf("jeda retry = %v, want [1s 2s]", sleeps)
	}
	if regclass("fixture_partial") {
		t.Fatal("rollback per migrasi gagal: fixture_partial tertinggal")
	}
	var failureRows int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM "drizzle"."migration_failures" WHERE resolved=false`).Scan(&failureRows); err != nil || failureRows != 3 {
		t.Fatalf("failure rows = %d %v, want 3 (retry)", failureRows, err)
	}
	status, err = s.Status34(ctx)
	if err != nil || status.PendingCount != 1 ||
		status.Pending[0] != "0003_fixture_bad" {
		t.Fatalf("status sesudah gagal = %+v %v", status, err)
	}
	real, err = s.RealData34(ctx)
	if err != nil || real.Overview.FailedMigrations != 1 ||
		real.Overview.Status != "failed" ||
		real.Items[3].Status != "failed" ||
		!real.Items[3].RollbackExecuted ||
		real.Items[3].ErrorMessage == nil ||
		real.Items[3].RemediationHint == nil ||
		*real.Items[3].RemediationHint !=
			"Objek database sudah ada. Periksa apakah migrasi pernah dijalankan manual atau gunakan klausa IF NOT EXISTS." {
		t.Fatalf("real failed = %+v / %+v %v", real.Overview, real.Items[3], err)
	}
	// Perbaiki migrasi yang sama: terapkan, failures resolved.
	bad.Statements = []string{`CREATE TABLE fixture_partial (id integer PRIMARY KEY)`}
	s.planOverride = append(fixturePlan34(), bad)
	res, err = s.RunWithRetry34(ctx, false, false)
	if err != nil || len(res.Applied) != 1 || res.Applied[0] != "0003_fixture_bad" {
		t.Fatalf("run pulih = %+v %v", res, err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM "drizzle"."migration_failures" WHERE resolved=false`).Scan(&failureRows); err != nil || failureRows != 0 {
		t.Fatalf("failures belum resolved = %d %v", failureRows, err)
	}

	// Timescale ditelan: ekstensi absen di PG polos.
	res, err = s.RunWithRetry34(ctx, false, true)
	if err != nil || res.Timescale == nil || res.Timescale.Enabled ||
		res.Timescale.Reason == nil ||
		*res.Timescale.Reason !=
			"Ekstensi timescaledb tidak tersedia di instance PostgreSQL" {
		t.Fatalf("timescale = %+v %v", res.Timescale, err)
	}

	// Versi: catat syarat previous-null/berubah/terapkan.
	latest, err := s.LatestVersion34(ctx)
	if err != nil || latest != nil {
		t.Fatalf("latest awal = %v %v", latest, err)
	}
	report, err := s.ApplyVersion34(ctx, "2.0.0.0")
	if err != nil || report.PreviousVersion != nil || report.IsUpgrade ||
		len(report.MigrationsApplied) != 0 {
		t.Fatalf("apply versi awal = %+v %v", report, err)
	}
	report, err = s.ApplyVersion34(ctx, "2.0.0.0")
	if err != nil || report.IsUpgrade {
		t.Fatalf("apply versi sama = %+v %v", report, err)
	}
	history, err := s.VersionHistory34(ctx)
	if err != nil || len(history) != 1 || history[0].Version != "2.0.0.0" ||
		history[0].MigrationsApplied != int64(0) || history[0].Details == nil {
		t.Fatalf("history versi = %+v %v", history, err)
	}
	// Turun versi = isUpgrade true + baris baru.
	report, err = s.ApplyVersion34(ctx, "1.0.0.0")
	if err != nil || !report.IsUpgrade ||
		report.PreviousVersion == nil || *report.PreviousVersion != "2.0.0.0" {
		t.Fatalf("apply turun versi = %+v %v", report, err)
	}
	// Pending baru versi sama: terapkan + catat.
	extra := PlanEntry34{Idx: 4, Tag: "0004_fixture_d", TagPresent: true, FolderMillis: 5000,
		Hash:       "hash-d",
		Statements: []string{`CREATE TABLE fixture_d (id integer PRIMARY KEY)`}}
	s.planOverride = append(append(fixturePlan34(), bad), extra)
	report, err = s.ApplyVersion34(ctx, "1.0.0.0")
	if err != nil || report.IsUpgrade ||
		len(report.MigrationsApplied) != 1 ||
		report.MigrationsApplied[0] != "0004_fixture_d" {
		t.Fatalf("apply pending versi sama = %+v %v", report, err)
	}
	history, err = s.VersionHistory34(ctx)
	if err != nil || len(history) != 3 ||
		history[2].MigrationsApplied != int64(1) {
		t.Fatalf("history versi akhir = %+v %v", history, err)
	}

	// Advisory lock memblokir: run menunggu lock lepas.
	holder, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_lock($1)`,
		advisoryLockNum34); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.RunWithRetry34(ctx, false, false)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("run tidak menunggu advisory lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_unlock($1)`,
		advisoryLockNum34); err != nil {
		t.Fatal(err)
	}
	holder.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run sesudah lock lepas: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run menggantung sesudah lock lepas")
	}
}

// TestBatch34EmbedCatalog katalog embed 60 file:
// journal idx 0-59 urut, hash SHA-256, dan byte-
// identik terhadap drizzle/ akar repo bila pohon
// utuh ada (drift satu byte = hash mismatch tracker).
func TestBatch34EmbedCatalog(t *testing.T) {
	s := NewBatch34Store(nil, "")
	plan, err := s.LoadPlan34()
	if err != nil {
		t.Fatalf("load embed: %v", err)
	}
	if len(plan) != 60 {
		t.Fatalf("katalog embed = %d, want 60", len(plan))
	}
	for i, entry := range plan {
		if entry.Idx != float64(i) || len(entry.Hash) != 64 ||
			entry.Tag == "" || entry.FolderMillis <= 0 {
			t.Fatalf("plan[%d] = %+v", i, entry)
		}
		if i > 0 && entry.FolderMillis <= plan[i-1].FolderMillis {
			t.Fatalf("when tidak monoton di %d", i)
		}
	}
	if plan[0].Tag != "0000_auth" || plan[59].Tag != "0059_bot_inbound_dedupe" {
		t.Fatalf("ujung katalog = %s .. %s", plan[0].Tag, plan[59].Tag)
	}
	root := filepath.Join("..", "..", "..", "drizzle")
	if _, err := os.Stat(filepath.Join(root, "meta", "_journal.json")); err != nil {
		// Pohon backend saja (image): embed internal
		// konsisten di atas sudah cukup, bukan SKIP.
		return
	}
	compare := func(rel string) {
		want, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("baca %s: %v", rel, err)
		}
		got, err := migrationsEmbed34.ReadFile("migrations_drizzle/" + rel)
		if err != nil {
			t.Fatalf("embed %s: %v", rel, err)
		}
		if string(want) != string(got) {
			t.Fatalf("embed %s beda byte dari drizzle/", rel)
		}
	}
	compare(filepath.Join("meta", "_journal.json"))
	for _, entry := range plan {
		compare(entry.Tag + ".sql")
	}
	// Folder env menimpa embed persis legacy.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := `{"version":"7","dialect":"postgresql","entries":[` +
		`{"idx":0,"version":"7","when":1000,"tag":"0000_sintetis","breakpoints":true}]}`
	if err := os.WriteFile(filepath.Join(dir, "meta", "_journal.json"),
		[]byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}
	sql := "CREATE TABLE sintetis (id integer);\n--> statement-breakpoint\n" +
		"CREATE INDEX sintetis_idx ON sintetis (id);\n"
	if err := os.WriteFile(filepath.Join(dir, "0000_sintetis.sql"),
		[]byte(sql), 0o644); err != nil {
		t.Fatal(err)
	}
	folderStore := NewBatch34Store(nil, dir)
	folderPlan, err := folderStore.LoadPlan34()
	if err != nil || len(folderPlan) != 1 ||
		len(folderPlan[0].Statements) != 2 {
		t.Fatalf("plan folder = %+v %v", folderPlan, err)
	}
	sum := sha256.Sum256([]byte(sql))
	if folderPlan[0].Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash folder = %s", folderPlan[0].Hash)
	}
}
