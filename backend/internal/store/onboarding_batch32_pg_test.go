package store

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 32 PostgreSQL sungguhan: skema efemeral sendiri
// (search_path) agar seed onboarding_steps dari kosong
// dan DDL tutorial_content terbukti tanpa menyentuh
// tabel bersama. Connected routers/olts, routers urut
// created_at tanpa sandi, count integrasi berurutan +
// parsial saat error tengah, seed steps 8 + progres
// user, tips seed registry. Dilewati tanpa
// TEST_DATABASE_URL (gerbang PG efemeral nol SKIP).

func TestBatch32OnboardingPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	schema := "b32test_" + suffix[len(suffix)-10:]
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("buka pool admin: %v", err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, `CREATE SCHEMA "`+schema+`"`); err != nil {
		t.Fatalf("buat skema: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(ctx, `DROP SCHEMA "`+schema+`" CASCADE`)
	}()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET search_path TO "`+schema+`"`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	defer pool.Close()
	ddl := []string{
		`CREATE TABLE routers (id text PRIMARY KEY, name text NOT NULL,
			host text NOT NULL, username text NOT NULL,
			password_enc text NOT NULL, status text NOT NULL DEFAULT 'aktif',
			last_seen_at timestamptz, created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE olts (id text PRIMARY KEY, status text NOT NULL DEFAULT 'aktif',
			last_seen_at timestamptz)`,
		`CREATE TABLE billing_credentials (id text PRIMARY KEY)`,
		`CREATE TABLE onboarding_steps (id text PRIMARY KEY,
			step_number integer NOT NULL, type text NOT NULL, title text NOT NULL,
			description text NOT NULL, target_url text NOT NULL,
			target_label text NOT NULL,
			prerequisite_step_ids text[] NOT NULL DEFAULT '{}',
			estimated_minutes integer NOT NULL DEFAULT 5,
			created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE onboarding_progress (id text PRIMARY KEY,
			step_id text NOT NULL, user_id text NOT NULL,
			status text NOT NULL DEFAULT 'tertunda')`,
	}
	for _, q := range ddl {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	seed := []Tip{{
		PagePath: "/app/sintetis", PageTitle: "Sintetis",
		Summary: "Ringkasan sintetis",
		Metrics: []byte(`[]`), Troubleshooting: []byte(`[]`),
	}}
	s := NewBatch32Store(pool, seed)

	// Belum terhubung, routers kosong.
	if connected, err := s.Connected32(ctx); err != nil || connected {
		t.Fatalf("connected kosong = %v %v", connected, err)
	}
	seen := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(ctx,
		`INSERT INTO routers (id,name,host,username,password_enc,status,last_seen_at,created_at)
		 VALUES ('r2','Cadangan','10.0.0.2','op','enc-sintetis','nonaktif',NULL,'2026-12-20T02:00:00Z'),
		        ('r1','Utama','10.0.0.1','op','enc-sintetis','aktif',$1,'2026-12-20T01:00:00Z')`,
		seen); err != nil {
		t.Fatalf("insert routers: %v", err)
	}
	if connected, err := s.Connected32(ctx); err != nil || !connected {
		t.Fatalf("connected router aktif = %v %v", connected, err)
	}
	rows, err := s.Routers32(ctx)
	if err != nil || len(rows) != 2 || rows[0].Name != "Utama" ||
		rows[0].LastSeenAt == nil || rows[1].LastSeenAt != nil {
		t.Fatalf("routers urut = %+v %v", rows, err)
	}
	// OLT saja juga terhubung (definisi gate/badge).
	if _, err := pool.Exec(ctx,
		`UPDATE routers SET status='nonaktif'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO olts (id,status,last_seen_at) VALUES ('o1','aktif',$1)`,
		seen); err != nil {
		t.Fatal(err)
	}
	if connected, err := s.Connected32(ctx); err != nil || !connected {
		t.Fatalf("connected olt = %v %v", connected, err)
	}

	// Count parsial: whatsapp_recipients belum ada ->
	// error, olt terisi, billing belum diquery.
	counts, err := s.IntegrationCounts32(ctx, true, true, true)
	if err == nil || !counts["opt-olt-hsgq"] || counts["opt-billing-sync"] {
		t.Fatalf("counts parsial = %v %v", counts, err)
	}
	if _, err := pool.Exec(ctx,
		`CREATE TABLE whatsapp_recipients (id text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO whatsapp_recipients VALUES ('w1');
		 INSERT INTO billing_credentials VALUES ('b1')`); err != nil {
		t.Fatal(err)
	}
	counts, err = s.IntegrationCounts32(ctx, true, true, true)
	if err != nil || len(counts) != 3 {
		t.Fatalf("counts penuh = %v %v", counts, err)
	}
	// need=false melewati query (override era handler).
	counts, err = s.IntegrationCounts32(ctx, false, false, false)
	if err != nil || len(counts) != 0 {
		t.Fatalf("counts skip = %v %v", counts, err)
	}

	// Steps: seed 8 dari kosong + progres user.
	if _, err := pool.Exec(ctx,
		`INSERT INTO onboarding_progress VALUES
		 ('p1','step-router-mikrotik','user-sintetis','selesai'),
		 ('p2','step-olt-hsgq','user-sintetis','tertunda'),
		 ('p3','step-test-router-polling','user-lain','selesai')`); err != nil {
		t.Fatal(err)
	}
	completed, err := s.Steps32(ctx, "user-sintetis")
	if err != nil || len(completed) != 1 ||
		completed[0] != "step-router-mikrotik" {
		t.Fatalf("steps progres = %v %v", completed, err)
	}
	var stepCount int64
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM onboarding_steps`).Scan(&stepCount); err != nil ||
		stepCount != 8 {
		t.Fatalf("seed steps = %d %v, want 8", stepCount, err)
	}
	// Seed kedua tidak menggandakan.
	if _, err := s.Steps32(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM onboarding_steps`).Scan(&stepCount); err != nil ||
		stepCount != 8 {
		t.Fatalf("seed steps kedua = %d %v", stepCount, err)
	}

	// Tips: DDL+seed tutorial_content dari store yang sama.
	tip, err := s.GetTip(ctx, "/app/sintetis")
	if err != nil || tip == nil || tip.PageTitle != "Sintetis" {
		t.Fatalf("tip = %+v %v", tip, err)
	}
	tips, err := s.ListTips(ctx)
	if err != nil || len(tips) != 1 {
		t.Fatalf("tips = %d %v", len(tips), err)
	}
	// Gerbang korpus: DDL+seed tiap panggilan persis
	// legacy; tabel hilang sesudah panggilan pertama
	// pulih + ter-seed lagi (bukan ensure sekali proses).
	if _, err := pool.Exec(ctx, `DROP TABLE tutorial_content`); err != nil {
		t.Fatal(err)
	}
	tip, err = s.GetTip(ctx, "/app/sintetis")
	if err != nil || tip == nil || tip.PageTitle != "Sintetis" {
		t.Fatalf("tip sesudah drop = %+v %v", tip, err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE tutorial_content`); err != nil {
		t.Fatal(err)
	}
	tips, err = s.ListTips(ctx)
	if err != nil || len(tips) != 1 {
		t.Fatalf("tips sesudah truncate = %d %v", len(tips), err)
	}
}
