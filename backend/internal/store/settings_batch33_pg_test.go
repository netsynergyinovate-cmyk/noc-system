package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 33 PostgreSQL sungguhan: skema efemeral sendiri
// (search_path) — mode counts + tabel hilang=0, overview
// urutan CASE + providers fallback/agregat, peran koma
// hitung superadmin tanpa trim, ubah peran, hapus user
// cascade account/api_keys + audit_log SET NULL, buat
// kunci hash/prefix saja terbaca guard fondasi
// (LookupAPIKey), daftar semua owner tanpa hash, cabut
// bersyarat + lookup sesudah cabut kosong. Dilewati
// tanpa TEST_DATABASE_URL (gerbang PG efemeral nol SKIP).

func TestBatch33SettingsPG(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat gerbang PG")
	}
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	schema := "b33test_" + suffix[len(suffix)-10:]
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
		`CREATE TABLE "user" (id text PRIMARY KEY, name text NOT NULL,
			email text NOT NULL UNIQUE, role text, banned boolean DEFAULT false,
			ban_expires timestamptz,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE "account" (id text PRIMARY KEY,
			account_id text NOT NULL, provider_id text NOT NULL,
			user_id text NOT NULL REFERENCES "user"(id) ON DELETE CASCADE)`,
		`CREATE TABLE api_keys (id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
			name text NOT NULL, prefix text NOT NULL,
			key_hash text NOT NULL UNIQUE,
			access text NOT NULL DEFAULT 'read'
				CHECK (access IN ('read','read-write')),
			user_id text NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
			last_used_at timestamptz, revoked_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now())`,
		`CREATE TABLE audit_log (id bigserial PRIMARY KEY,
			user_id text REFERENCES "user"(id) ON DELETE SET NULL,
			action text NOT NULL, target text NOT NULL,
			detail jsonb NOT NULL DEFAULT '{}')`,
		`CREATE TABLE routers (id text PRIMARY KEY)`,
		`CREATE TABLE olts (id text PRIMARY KEY)`,
		// alerts sengaja absen dulu: count gagal = 0.
	}
	for _, q := range ddl {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	seed := []string{
		`INSERT INTO routers VALUES ('r1'),('r2')`,
		`INSERT INTO olts VALUES ('o1')`,
		`INSERT INTO "user" (id,name,email,role,created_at) VALUES
			('u-user','User Sintetis','user@sintetis.test','user','2026-12-03T00:00:00Z'),
			('u-super','Super Sintetis','super@sintetis.test','superadmin','2026-12-02T00:00:00Z'),
			('u-admin','Admin Sintetis','admin@sintetis.test','admin','2026-12-01T00:00:00Z'),
			('u-dev','Dev Sintetis','dev@sintetis.test','developer','2026-12-01T12:00:00Z'),
			('u-koma','Koma Sintetis','koma@sintetis.test','admin,developer','2026-12-01T06:00:00Z'),
			('u-null','Null Sintetis','null@sintetis.test',NULL,'2026-12-04T00:00:00Z')`,
		`INSERT INTO "account" (id,account_id,provider_id,user_id) VALUES
			('a1','x','google','u-super'),
			('a2','y','credential','u-super'),
			('a3','z','google','u-super')`,
		`INSERT INTO audit_log (user_id,action,target) VALUES
			('u-null','sintetis','/sintetis')`,
	}
	for _, q := range seed {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	s := NewBatch33Store(pool)

	// Mode: connected, alerts absen = 0.
	connected, routers, olts, alerts := s.ModeCounts33(ctx)
	if !connected || routers != 2 || olts != 1 || alerts != 0 {
		t.Fatalf("mode = %v %d %d %d", connected, routers, olts, alerts)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE alerts (id text PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO alerts VALUES ('al1'),('al2'),('al3')`); err != nil {
		t.Fatal(err)
	}
	if _, _, _, alerts = s.ModeCounts33(ctx); alerts != 3 {
		t.Fatalf("alerts = %d, want 3", alerts)
	}

	// Overview urutan CASE: super, admin, dev, lalu
	// koma/user/null per created_at (koma jatuh kelompok
	// terakhir persis legacy).
	users, err := s.Overview33(ctx)
	if err != nil || len(users) != 6 {
		t.Fatalf("overview = %d %v", len(users), err)
	}
	wantOrder := []string{"u-super", "u-admin", "u-dev", "u-koma", "u-user", "u-null"}
	for i, id := range wantOrder {
		if users[i].ID != id {
			t.Fatalf("overview[%d] = %s, want %s (%+v)", i, users[i].ID, id, users)
		}
	}
	if users[0].Providers != "credential,google" &&
		users[0].Providers != "google,credential" {
		t.Errorf("providers super = %q", users[0].Providers)
	}
	if users[1].Providers != "credential" || users[5].Role != nil {
		t.Errorf("providers fallback/role null = %+v %+v", users[1], users[5])
	}

	// Hitung superadmin: koma tanpa spasi terhitung,
	// " superadmin" (spasi) tidak.
	if n, err := s.SuperadminCount33(ctx); err != nil || n != 1 {
		t.Fatalf("superadmin count = %d %v", n, err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE "user" SET role='user,superadmin' WHERE id='u-user'`); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.SuperadminCount33(ctx); n != 2 {
		t.Fatalf("superadmin koma = %d, want 2", n)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE "user" SET role='user, superadmin' WHERE id='u-user'`); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.SuperadminCount33(ctx); n != 1 {
		t.Fatalf("superadmin spasi = %d, want 1", n)
	}

	// Ubah peran + baca ulang seketika.
	name, email, found, err := s.UpdateUserRole33(ctx, "u-user", "developer")
	if err != nil || !found || name == "" || email != "user@sintetis.test" {
		t.Fatalf("update role = %q %q %v %v", name, email, found, err)
	}
	role, found, err := s.CallerRole33(ctx, "u-user")
	if err != nil || !found || role == nil || *role != "developer" {
		t.Fatalf("caller role = %v %v %v", role, found, err)
	}
	if _, _, found, _ := s.UpdateUserRole33(ctx, "tidak-ada", "admin"); found {
		t.Errorf("update target absen found=true")
	}

	// Buat kunci: hash saja tersimpan, guard fondasi
	// menemukan pemiliknya, daftar tanpa hash.
	plain := "noc_sintetisPlaintextUntukTesPG0123456789ab"
	sum := sha256.Sum256([]byte(plain))
	hash := hex.EncodeToString(sum[:])
	created, err := s.CreateAPIKey33(ctx, "u-admin", "kunci pg",
		"read-write", plain[:12], hash)
	if err != nil || created.ID == "" || created.Prefix != plain[:12] {
		t.Fatalf("create key = %+v %v", created, err)
	}
	var storedHash string
	if err := pool.QueryRow(ctx,
		`SELECT key_hash FROM api_keys WHERE id=$1`, created.ID).
		Scan(&storedHash); err != nil || storedHash != hash {
		t.Fatalf("hash tersimpan = %q %v", storedHash, err)
	}
	guardStore := NewGuardStore(pool)
	rec, err := guardStore.LookupAPIKey(ctx, hash)
	if err != nil || rec.UserID != "u-admin" || rec.Access != "read-write" {
		t.Fatalf("lookup guard kunci era Go = %+v %v", rec, err)
	}
	keys, err := s.ListAPIKeys33(ctx)
	if err != nil || len(keys) != 1 || keys[0].OwnerEmail != "admin@sintetis.test" {
		t.Fatalf("list keys = %+v %v", keys, err)
	}
	// Cabut bersyarat: pertama true, kedua false, lookup
	// guard sesudah cabut kosong (401 permintaan berikut).
	if ok, err := s.RevokeAPIKey33(ctx, created.ID); err != nil || !ok {
		t.Fatalf("revoke = %v %v", ok, err)
	}
	if ok, _ := s.RevokeAPIKey33(ctx, created.ID); ok {
		t.Errorf("revoke ulang ok=true")
	}
	if _, err := guardStore.LookupAPIKey(ctx, hash); err == nil {
		t.Errorf("lookup sesudah cabut masih ketemu")
	}
	keys, _ = s.ListAPIKeys33(ctx)
	if len(keys) != 1 || keys[0].RevokedAt == nil {
		t.Errorf("daftar tercabut tetap tampil = %+v", keys)
	}

	// Hapus user cascade: account + api_keys target
	// hilang, audit_log user_id jadi NULL.
	if _, err := s.CreateAPIKey33(ctx, "u-null", "kunci null",
		"read", "noc_null1234", hex.EncodeToString(func() []byte {
			h := sha256.Sum256([]byte("noc_kunciNullSintetis"))
			return h[:]
		}())); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser33(ctx, "u-null"); err != nil {
		t.Fatal(err)
	}
	var accounts, keysLeft int
	var auditUser *string
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM "account" WHERE user_id='u-null'`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM api_keys WHERE user_id='u-null'`).Scan(&keysLeft); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT user_id FROM audit_log WHERE action='sintetis'`).Scan(&auditUser); err != nil {
		t.Fatal(err)
	}
	if accounts != 0 || keysLeft != 0 || auditUser != nil {
		t.Errorf("cascade = account %d keys %d auditUser %v",
			accounts, keysLeft, auditUser)
	}
	// Hapus 0 baris tetap sukses persis legacy.
	if err := s.DeleteUser33(ctx, "u-null"); err != nil {
		t.Errorf("hapus ulang = %v, want nil", err)
	}
}
