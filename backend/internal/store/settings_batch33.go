package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Batch 33 settings/api-keys/realtime-ticket 9
// endpoint-method (sisa 55->46/370). Store persis
// query legacy: mode SELECT 1 + COUNT routers/olts/
// alerts (gagal per tabel = 0, koneksi gagal =
// databaseConnected false, tidak pernah error naik),
// peran diri/overview "user" LEFT JOIN "account"
// (hanya provider_id), ubah peran/hapus user tanpa
// transaksi (balapan superadmin-terakhir legacy
// dipertahankan, Q), hitung superadmin string_to_array
// tanpa trim, api_keys daftar semua owner termasuk
// tercabut tanpa key_hash, buat simpan hash+prefix
// saja, cabut update bersyarat revoked_at IS NULL.
// Nol skema baru; cascade hapus user persis FK existing.

type SettingsUser33 struct {
	ID        string
	Name      string
	Email     string
	Role      *string
	Providers string
	CreatedAt time.Time
}

type APIKey33 struct {
	ID         string
	Name       string
	Prefix     string
	Access     string
	LastUsedAt *time.Time
	RevokedAt  *time.Time
	CreatedAt  time.Time
	OwnerEmail string
}

type Batch33Store struct {
	pool *pgxpool.Pool
}

func NewBatch33Store(pool *pgxpool.Pool) *Batch33Store {
	return &Batch33Store{pool: pool}
}

// ModeCounts33 meniru getRuntimeModeStatus: satu client,
// SELECT 1 menentukan databaseConnected, tiga COUNT
// gagal sendiri-sendiri menjadi 0. Tidak mengembalikan
// error (mode GET legacy tidak pernah 500 karena DB).
func (s *Batch33Store) ModeCounts33(ctx context.Context) (bool, int64, int64, int64) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, 0, 0, 0
	}
	defer conn.Release()
	var one int
	if err := conn.QueryRow(ctx, `SELECT 1`).Scan(&one); err != nil {
		return false, 0, 0, 0
	}
	count := func(table string) int64 {
		var c int64
		// Nama tabel konstanta internal, bukan input.
		if err := conn.QueryRow(ctx,
			`SELECT COUNT(*) FROM "`+table+`"`).Scan(&c); err != nil {
			return 0
		}
		return c
	}
	return true, count("routers"), count("olts"), count("alerts")
}

// SelfUser33 membaca baris pemanggil untuk role GET
// (name/email/role). found=false bila baris hilang.
func (s *Batch33Store) SelfUser33(ctx context.Context, id string) (string, string, *string, bool, error) {
	var name, email string
	var role *string
	err := s.pool.QueryRow(ctx,
		`SELECT name, email, role FROM "user" WHERE id = $1`, id).
		Scan(&name, &email, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil, false, nil
	}
	if err != nil {
		return "", "", nil, false, err
	}
	return name, email, role, true, nil
}

// Overview33 persis query legacy: semua user, providers
// string_agg DISTINCT provider_id fallback 'credential',
// urut CASE role persis lalu created_at naik.
func (s *Batch33Store) Overview33(ctx context.Context) ([]SettingsUser33, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.name, u.email, u.role, u.created_at,
		       coalesce(string_agg(DISTINCT a.provider_id, ','), 'credential') AS providers
		FROM "user" u
		LEFT JOIN "account" a ON u.id = a.user_id
		GROUP BY u.id, u.name, u.email, u.role, u.created_at
		ORDER BY CASE u.role WHEN 'superadmin' THEN 1 WHEN 'admin' THEN 2
		                     WHEN 'developer' THEN 3 ELSE 4 END, u.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SettingsUser33{}
	for rows.Next() {
		var u SettingsUser33
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role,
			&u.CreatedAt, &u.Providers); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CallerRole33 membaca peran mentah pemanggil (settings
// tulis + perms tiket). found=false bila baris hilang.
func (s *Batch33Store) CallerRole33(ctx context.Context, id string) (*string, bool, error) {
	var role *string
	err := s.pool.QueryRow(ctx,
		`SELECT role FROM "user" WHERE id = $1`, id).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return role, true, nil
}

// TargetUser33 membaca email+peran target settings tulis.
func (s *Batch33Store) TargetUser33(ctx context.Context, id string) (string, *string, bool, error) {
	var email string
	var role *string
	err := s.pool.QueryRow(ctx,
		`SELECT email, role FROM "user" WHERE id = $1`, id).
		Scan(&email, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	return email, role, true, nil
}

// SuperadminCount33 persis legacy: daftar koma tanpa
// trim lewat string_to_array(coalesce(role,”),',').
func (s *Batch33Store) SuperadminCount33(ctx context.Context) (int, error) {
	var c int
	err := s.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM "user"
		 WHERE 'superadmin' = ANY(string_to_array(coalesce(role, ''), ','))`).
		Scan(&c)
	return c, err
}

// UpdateUserRole33 persis legacy termasuk updated_at=NOW().
// found=false bila target hilang di antara cek dan update
// (handler memetakannya 500 persis legacy).
func (s *Batch33Store) UpdateUserRole33(ctx context.Context, id, role string) (string, string, bool, error) {
	var name, email string
	err := s.pool.QueryRow(ctx,
		`UPDATE "user" SET role = $1, updated_at = NOW()
		 WHERE id = $2 RETURNING name, email`, role, id).
		Scan(&name, &email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return name, email, true, nil
}

// DeleteUser33 persis legacy: DELETE tanpa RETURNING,
// 0 baris tetap sukses di handler; cascade FK existing.
func (s *Batch33Store) DeleteUser33(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, id)
	return err
}

// ListAPIKeys33 semua kunci semua owner termasuk tercabut,
// urut created_at turun, tanpa key_hash/plaintext.
func (s *Batch33Store) ListAPIKeys33(ctx context.Context) ([]APIKey33, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT k.id::text, k.name, k.prefix, k.access,
		       k.last_used_at, k.revoked_at, k.created_at, u.email
		FROM api_keys k
		INNER JOIN "user" u ON u.id = k.user_id
		ORDER BY k.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey33{}
	for rows.Next() {
		var k APIKey33
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.Access,
			&k.LastUsedAt, &k.RevokedAt, &k.CreatedAt, &k.OwnerEmail); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// CreateAPIKey33 menyimpan hanya hash SHA-256 + prefix;
// plaintext tidak pernah masuk store/log/audit.
func (s *Batch33Store) CreateAPIKey33(ctx context.Context, ownerID, name, access, prefix, keyHash string) (APIKey33, error) {
	var k APIKey33
	err := s.pool.QueryRow(ctx, `
		INSERT INTO api_keys (name, access, user_id, prefix, key_hash)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id::text, name, prefix, access, last_used_at,
		          revoked_at, created_at`,
		name, access, ownerID, prefix, keyHash).
		Scan(&k.ID, &k.Name, &k.Prefix, &k.Access,
			&k.LastUsedAt, &k.RevokedAt, &k.CreatedAt)
	return k, err
}

// RevokeAPIKey33 update bersyarat belum tercabut; balapan
// dua permintaan = satu true satu false (204 vs 404).
func (s *Batch33Store) RevokeAPIKey33(ctx context.Context, id string) (bool, error) {
	var got string
	err := s.pool.QueryRow(ctx, `
		UPDATE api_keys SET revoked_at = NOW()
		WHERE id = $1 AND revoked_at IS NULL
		RETURNING id::text`, id).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
