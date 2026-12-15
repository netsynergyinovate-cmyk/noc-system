package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// GuardUser adalah baris "user" sempit untuk guard mutasi: tanpa join
// account dan tanpa coalesce, supaya role NULL tetap terlihat sebagai nil
// (artinya berbeda antara sesi dan api-key, lihat auth.Actor.Can).
type GuardUser struct {
	ID         string
	RawRole    *string
	Banned     bool
	BanExpires *time.Time
}

// IsBannedAt memeriksa penangguhan pada jam yang diberikan: banned dan
// (ban_expires NULL atau masih di masa depan). ban_expires == now berarti
// masa penangguhan sudah lewat.
func (u GuardUser) IsBannedAt(now time.Time) bool {
	if !u.Banned {
		return false
	}
	return u.BanExpires == nil || u.BanExpires.After(now)
}

// APIKeyRecord adalah baris api_keys yang belum dicabut beserta pemiliknya.
type APIKeyRecord struct {
	ID         string
	UserID     string
	Access     string // "read" atau "read-write"
	LastUsedAt *time.Time
	Owner      GuardUser
}

// GuardStore membaca data guard dari PostgreSQL. Tanpa cache: peran dan
// status banned selalu segar dari database pada tiap permintaan.
type GuardStore struct {
	pool *pgxpool.Pool
}

// NewGuardStore membuat GuardStore di atas pool bersama backend.
func NewGuardStore(pool *pgxpool.Pool) *GuardStore {
	return &GuardStore{pool: pool}
}

// LookupSessionUser mencari pemilik sesi berdasarkan id. Tidak ditemukan
// mengembalikan ErrNoRows.
func (s *GuardStore) LookupSessionUser(ctx context.Context, userID string) (*GuardUser, error) {
	if s == nil || s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	var (
		u      GuardUser
		banned *bool
	)
	err := s.pool.QueryRow(ctx,
		`SELECT id, role, banned, ban_expires FROM "user" WHERE id = $1`, userID).
		Scan(&u.ID, &u.RawRole, &banned, &u.BanExpires)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoRows
		}
		return nil, fmt.Errorf("query guard user: %w", err)
	}
	u.Banned = banned != nil && *banned
	return &u, nil
}

// LookupAPIKey mencari API key berdasarkan hash SHA-256 hex yang belum
// dicabut (revoked_at IS NULL), digabung pemiliknya. Key tidak dikenal
// atau sudah dicabut mengembalikan ErrNoRows.
func (s *GuardStore) LookupAPIKey(ctx context.Context, keyHash string) (*APIKeyRecord, error) {
	if s == nil || s.pool == nil {
		return nil, errors.New("database pool nil")
	}
	var (
		rec    APIKeyRecord
		banned *bool
	)
	err := s.pool.QueryRow(ctx, `
		SELECT k.id::text, k.user_id, k.access, k.last_used_at,
		       u.id, u.role, u.banned, u.ban_expires
		FROM api_keys k
		JOIN "user" u ON u.id = k.user_id
		WHERE k.key_hash = $1 AND k.revoked_at IS NULL`, keyHash).
		Scan(&rec.ID, &rec.UserID, &rec.Access, &rec.LastUsedAt,
			&rec.Owner.ID, &rec.Owner.RawRole, &banned, &rec.Owner.BanExpires)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNoRows
		}
		return nil, fmt.Errorf("query guard api key: %w", err)
	}
	rec.Owner.Banned = banned != nil && *banned
	return &rec, nil
}

// TouchAPIKey memperbarui last_used_at API key ke waktu yang diberikan.
// Keputusan kapan menyentuh (NULL atau > 60 detik) ada di guard.
//
// Update bersyarat revoked_at IS NULL dan rows-affected diperiksa, agar
// pencabutan yang terjadi di antara lookup dan touch tidak lolos: 0 baris
// berarti key sudah dicabut (atau hilang) dan mengembalikan ErrNoRows,
// yang guard perlakukan sebagai 401 INVALID_API_KEY, bukan 500.
func (s *GuardStore) TouchAPIKey(ctx context.Context, apiKeyID string, now time.Time) error {
	if s == nil || s.pool == nil {
		return errors.New("database pool nil")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE api_keys SET last_used_at = $2 WHERE id = $1::uuid AND revoked_at IS NULL`,
		apiKeyID, now)
	if err != nil {
		return fmt.Errorf("touch api key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoRows
	}
	return nil
}
