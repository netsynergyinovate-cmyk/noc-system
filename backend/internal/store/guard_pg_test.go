package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"noc-isp/backend/internal/auth"
)

// Tes PostgreSQL sungguhan; dilewati tanpa TEST_DATABASE_URL.
func guardTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diatur; jalankan lewat npm test")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("buka pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestGuardStorePG(t *testing.T) {
	pool := guardTestPool(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	userID := "uji-guard-" + suffix
	// Role NULL dan banned NULL: guard harus melihatnya mentah.
	if _, err := pool.Exec(ctx,
		`INSERT INTO "user" (id, name, email, email_verified, role, banned, ban_expires, created_at, updated_at)
		 VALUES ($1, 'Uji Guard', $2, false, NULL, NULL, NULL, now(), now())`,
		userID, userID+"@uji.local"); err != nil {
		t.Fatalf("buat user uji: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM api_keys WHERE user_id = $1`, userID)
		_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, userID)
	})

	guard := NewGuardStore(pool)
	user, err := guard.LookupSessionUser(ctx, userID)
	if err != nil {
		t.Fatalf("LookupSessionUser: %v", err)
	}
	if user.RawRole != nil {
		t.Errorf("RawRole = %q, want nil (tanpa coalesce)", *user.RawRole)
	}
	if user.Banned || user.IsBannedAt(time.Now()) {
		t.Error("banned NULL harus terbaca tidak banned")
	}
	if _, err := guard.LookupSessionUser(ctx, "tidak-ada-"+suffix); !errors.Is(err, ErrNoRows) {
		t.Errorf("user hilang error = %v, want ErrNoRows", err)
	}

	token := "noc_uji_" + suffix
	var keyID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO api_keys (name, prefix, key_hash, access, user_id)
		 VALUES ('Uji', 'noc_uji', $1, 'read', $2) RETURNING id::text`,
		auth.HashAPIKey(token), userID).Scan(&keyID); err != nil {
		t.Fatalf("buat api key uji: %v", err)
	}
	rec, err := guard.LookupAPIKey(ctx, auth.HashAPIKey(token))
	if err != nil {
		t.Fatalf("LookupAPIKey: %v", err)
	}
	if rec.ID != keyID || rec.Access != "read" || rec.Owner.ID != userID || rec.LastUsedAt != nil {
		t.Errorf("record = %+v", rec)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := guard.TouchAPIKey(ctx, keyID, now); err != nil {
		t.Fatalf("TouchAPIKey: %v", err)
	}
	rec, err = guard.LookupAPIKey(ctx, auth.HashAPIKey(token))
	if err != nil || rec.LastUsedAt == nil || !rec.LastUsedAt.Equal(now) {
		t.Errorf("lastUsedAt sesudah touch = %v, %v", rec.LastUsedAt, err)
	}

	// Key dicabut tidak ditemukan lagi.
	if _, err := pool.Exec(ctx, `UPDATE api_keys SET revoked_at = now() WHERE id = $1::uuid`, keyID); err != nil {
		t.Fatal(err)
	}
	if _, err := guard.LookupAPIKey(ctx, auth.HashAPIKey(token)); !errors.Is(err, ErrNoRows) {
		t.Errorf("key dicabut error = %v, want ErrNoRows", err)
	}
	// Touch sesudah dicabut: update bersyarat revoked_at IS NULL mengenai
	// 0 baris -> ErrNoRows (guard menjawab 401, bukan 500).
	if err := guard.TouchAPIKey(ctx, keyID, time.Now()); !errors.Is(err, ErrNoRows) {
		t.Errorf("touch key dicabut error = %v, want ErrNoRows", err)
	}
	if err := guard.TouchAPIKey(ctx, "6f1b2c3d-0000-4000-8000-000000000099", time.Now()); !errors.Is(err, ErrNoRows) {
		t.Errorf("touch key hilang error = %v, want ErrNoRows", err)
	}
}

func TestGuardUserIsBannedAt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	future := now.Add(time.Hour)
	past := now.Add(-time.Hour)
	cases := []struct {
		user GuardUser
		want bool
	}{
		{GuardUser{Banned: false}, false},
		{GuardUser{Banned: false, BanExpires: &future}, false},
		{GuardUser{Banned: true}, true},
		{GuardUser{Banned: true, BanExpires: &future}, true},
		{GuardUser{Banned: true, BanExpires: &past}, false},
		{GuardUser{Banned: true, BanExpires: &now}, false},
	}
	for i, tc := range cases {
		if got := tc.user.IsBannedAt(now); got != tc.want {
			t.Errorf("kasus %d: IsBannedAt = %v, want %v", i, got, tc.want)
		}
	}
}
